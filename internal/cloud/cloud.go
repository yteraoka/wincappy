// Package cloud holds what the Google, AWS and Azure clients share: API errors, retries and
// line-by-line reading of streamed (Server-Sent Events) responses.
package cloud

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

// APIError is an error response of a cloud API.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("HTTP %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message)
}

// Transient reports an error worth retrying.
func (e *APIError) Transient() bool {
	switch e.Status {
	case 408, 429, 500, 502, 503, 504, 529:
		return true
	}
	return false
}

// AsAPIError unwraps an APIError.
func AsAPIError(err error) (*APIError, bool) {
	var e *APIError
	ok := errors.As(err, &e)
	return e, ok
}

// ErrorFrom reads an error response: {"error": {"code", "status", "message"}}, {"message"}, {"__type", "Message"}.
func ErrorFrom(status int, body []byte) *APIError {
	e := &APIError{Status: status}
	var obj map[string]any
	if json.Unmarshal(body, &obj) == nil {
		inner := obj
		if m, ok := obj["error"].(map[string]any); ok {
			inner = m
			if ie, ok := m["innererror"].(map[string]any); ok {
				if c, ok := ie["code"].(string); ok {
					e.Code = c
				}
			}
		} else if s, ok := obj["error"].(string); ok {
			e.Message = s
		}
		for _, k := range []string{"status", "code", "type", "__type"} {
			if s, ok := inner[k].(string); ok && e.Code == "" {
				e.Code = s
				if i := strings.LastIndexByte(s, '#'); i >= 0 {
					e.Code = s[i+1:]
				}
			}
		}
		for _, k := range []string{"message", "Message"} {
			if s, ok := inner[k].(string); ok && e.Message == "" {
				e.Message = s
			}
		}
	}
	if e.Message == "" {
		t := strings.TrimSpace(string(body))
		if len(t) > 500 {
			t = t[:500]
		}
		if t == "" {
			t = http.StatusText(status)
		}
		e.Message = t
	}
	return e
}

// Retry runs fn up to attempts times with exponential backoff while the error is transient.
type Retry struct {
	Attempts int
	Initial  time.Duration
	Max      time.Duration
}

// DefaultRetry tries 5 times starting at 2 seconds.
var DefaultRetry = Retry{Attempts: 5, Initial: 2 * time.Second, Max: 60 * time.Second}

// NoRetry tries once.
var NoRetry = Retry{Attempts: 1}

// IsTransient reports API errors worth retrying and network errors.
func IsTransient(err error) bool {
	if e, ok := AsAPIError(err); ok {
		return e.Transient()
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || strings.Contains(err.Error(), "connection reset")
}

// Do runs fn with retries.
func Do[T any](ctx context.Context, r Retry, what string, fn func() (T, error)) (T, error) {
	var zero T
	delay := r.Initial
	attempts := max(1, r.Attempts)
	for i := 1; ; i++ {
		v, err := fn()
		if err == nil {
			return v, nil
		}
		if i >= attempts || !IsTransient(err) || ctx.Err() != nil {
			return zero, err
		}
		wait := delay + time.Duration(rand.Int64N(int64(delay/2)+1))
		core.Log.Info(fmt.Sprintf("%s: %v (retry %d/%d in %s)", what, err, i, attempts-1, wait.Round(time.Second)))
		core.Console.Status(l10n.T(fmt.Sprintf("%s: retrying in %s…", what, wait.Round(time.Second)), fmt.Sprintf("%s: %s 後に再試行します…", what, wait.Round(time.Second))))
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return zero, ctx.Err()
		}
		delay = min(r.Max, delay*2)
	}
}

// Response is a fully read response.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// Send sends a request and reads the whole response.
func Send(client *http.Client, req *http.Request) (*Response, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return &Response{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

// StreamLines sends a request and calls onLine for each line of a 200 response.
// For other statuses it returns the status and the start of the body (for the error message).
func StreamLines(client *http.Client, req *http.Request, onLine func(string) error) (int, []byte, error) {
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return resp.StatusCode, body, nil
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<16), 16<<20)
	for sc.Scan() {
		if err := onLine(strings.TrimRight(sc.Text(), "\r")); err != nil {
			return 200, nil, err
		}
	}
	return 200, nil, sc.Err()
}

// HTTPClient is a client without an overall timeout (long recognitions and streams);
// idle reads are limited by the transport.
func HTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 15 * time.Minute
	return &http.Client{Transport: t}
}
