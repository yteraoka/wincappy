package cloud

import (
	"context"
	"testing"
	"time"
)

func TestErrorFrom(t *testing.T) {
	e := ErrorFrom(403, []byte(`{"error":{"code":403,"status":"PERMISSION_DENIED","message":"denied"}}`))
	if e.Code != "PERMISSION_DENIED" || e.Message != "denied" {
		t.Fatalf("%+v", e)
	}
	e = ErrorFrom(400, []byte(`{"__type":"com.amazonaws#BadRequestException","Message":"bad"}`))
	if e.Code != "BadRequestException" || e.Message != "bad" {
		t.Fatalf("%+v", e)
	}
	e = ErrorFrom(502, []byte(""))
	if e.Message != "Bad Gateway" || !e.Transient() {
		t.Fatalf("%+v", e)
	}
}

func TestRetry(t *testing.T) {
	n := 0
	v, err := Do(context.Background(), Retry{Attempts: 3, Initial: time.Millisecond, Max: time.Millisecond}, "x", func() (int, error) {
		n++
		if n < 3 {
			return 0, &APIError{Status: 503}
		}
		return 7, nil
	})
	if err != nil || v != 7 || n != 3 {
		t.Fatal(v, err, n)
	}
	n = 0
	_, err = Do(context.Background(), Retry{Attempts: 3, Initial: time.Millisecond}, "x", func() (int, error) {
		n++
		return 0, &APIError{Status: 403}
	})
	if err == nil || n != 1 {
		t.Fatal(err, n)
	}
}
