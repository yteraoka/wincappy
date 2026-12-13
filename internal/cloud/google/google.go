// Package google authenticates with Application Default Credentials and talks to
// Cloud Storage and Vertex AI.
package google

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/oauth2"
	googleauth "golang.org/x/oauth2/google"

	"github.com/yteraoka/wincappy/internal/cloud"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

const scope = "https://www.googleapis.com/auth/cloud-platform"

// Auth gives access tokens from Application Default Credentials
// (gcloud auth application-default login, or GOOGLE_APPLICATION_CREDENTIALS).
type Auth struct {
	ts oauth2.TokenSource
	// Type is authorized_user, service_account, impersonated_service_account, ...
	Type string
	// UserProject is sent as x-goog-user-project (the billing project for user credentials).
	UserProject string
	client      *http.Client
}

// ADCFile is the Application Default Credentials file and where its path came from:
// GOOGLE_APPLICATION_CREDENTIALS, $CLOUDSDK_CONFIG/application_default_credentials.json ("CLOUDSDK_CONFIG"),
// or the gcloud default (%APPDATA%\gcloud on Windows, ~/.config/gcloud elsewhere; "").
func ADCFile() (string, string) {
	const name = "application_default_credentials.json"
	if v := os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"); v != "" {
		return v, "GOOGLE_APPLICATION_CREDENTIALS"
	}
	if v := os.Getenv("CLOUDSDK_CONFIG"); v != "" {
		return filepath.Join(core.ExpandHome(v), name), "CLOUDSDK_CONFIG"
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("APPDATA"), "gcloud", name), ""
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "gcloud", name), ""
}

// findCredentials is FindDefaultCredentials, plus the gcloud directory in CLOUDSDK_CONFIG
// (golang.org/x/oauth2 looks only in the default directory).
func findCredentials(ctx context.Context) (*googleauth.Credentials, error) {
	if path, from := ADCFile(); from == "CLOUDSDK_CONFIG" {
		data, err := os.ReadFile(path)
		if err == nil {
			var f struct {
				Type string `json:"type"`
			}
			if err := json.Unmarshal(data, &f); err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			creds, err := googleauth.CredentialsFromJSONWithTypeAndParams(ctx, data, googleauth.CredentialsType(f.Type),
				googleauth.CredentialsParams{Scopes: []string{scope}})
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			return creds, nil
		}
		if !os.IsNotExist(err) {
			return nil, err
		}
	}
	return googleauth.FindDefaultCredentials(ctx, scope)
}

// LoadADC loads Application Default Credentials (GOOGLE_APPLICATION_CREDENTIALS, the gcloud directory in
// CLOUDSDK_CONFIG or the default one, or the metadata server).
func LoadADC(ctx context.Context, userProject string) (*Auth, error) {
	creds, err := findCredentials(ctx)
	if err != nil {
		return nil, core.Service(l10n.T("Google Cloud Application Default Credentials are not set up: "+err.Error(),
			"Google Cloud の Application Default Credentials が設定されていません: "+err.Error()),
			l10n.T("Run `gcloud auth application-default login`, or set GOOGLE_APPLICATION_CREDENTIALS to a service account key",
				"`gcloud auth application-default login` を実行するか、GOOGLE_APPLICATION_CREDENTIALS にサービスアカウントキーを指定してください"))
	}
	typ := credentialType(creds.JSON)
	return &Auth{ts: creds.TokenSource, Type: typ, UserProject: userProject, client: cloud.HTTPClient()}, nil
}

func credentialType(data []byte) string {
	if len(data) == 0 {
		return "metadata"
	}
	s := string(data)
	for _, t := range []string{"authorized_user", "impersonated_service_account", "service_account", "external_account"} {
		if strings.Contains(s, `"`+t+`"`) {
			return t
		}
	}
	return "unknown"
}

// Token returns an access token.
func (a *Auth) Token() (string, error) {
	t, err := a.ts.Token()
	if err != nil {
		return "", core.Service(l10n.T("Cannot get a Google Cloud access token: "+err.Error(), "Google Cloud のアクセストークンを取得できません: "+err.Error()),
			l10n.T("Sign in again with `gcloud auth application-default login`", "`gcloud auth application-default login` で認証し直してください"))
	}
	return t.AccessToken, nil
}

// Authorize sets the Authorization and x-goog-user-project headers.
func (a *Auth) Authorize(req *http.Request) error {
	tok, err := a.Token()
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if a.UserProject != "" && a.Type == "authorized_user" {
		req.Header.Set("x-goog-user-project", a.UserProject)
	}
	return nil
}

// Client is the HTTP client.
func (a *Auth) Client() *http.Client { return a.client }

// Do sends a request with authorization and reads the response; non-2xx becomes an APIError.
func (a *Auth) Do(req *http.Request) (*cloud.Response, error) {
	if err := a.Authorize(req); err != nil {
		return nil, err
	}
	r, err := cloud.Send(a.client, req)
	if err != nil {
		return nil, err
	}
	if r.Status < 200 || r.Status >= 300 {
		return r, cloud.ErrorFrom(r.Status, r.Body)
	}
	return r, nil
}

// VertexHost is aiplatform.googleapis.com for global, the multi-region host for us / eu, and the regional host otherwise.
func VertexHost(region string) string {
	switch region {
	case "global":
		return "aiplatform.googleapis.com"
	case "us", "eu":
		return "aiplatform." + region + ".rep.googleapis.com"
	}
	return region + "-aiplatform.googleapis.com"
}

// Object is gs://bucket/name.
type Object struct {
	Bucket, Name string
}

// URI is gs://bucket/name.
func (o Object) URI() string { return "gs://" + o.Bucket + "/" + o.Name }

// ParseObject parses gs://bucket/name.
func ParseObject(uri string) (Object, bool) {
	rest, ok := strings.CutPrefix(uri, "gs://")
	if !ok {
		return Object{}, false
	}
	b, n, ok := strings.Cut(rest, "/")
	if !ok || b == "" || n == "" {
		return Object{}, false
	}
	return Object{b, n}, true
}

// Upload uploads a file (media upload; the file is streamed).
func (a *Auth) Upload(ctx context.Context, path string, obj Object, contentType string) error {
	_, err := cloud.Do(ctx, cloud.DefaultRetry, l10n.T("Upload to Cloud Storage", "Cloud Storage へのアップロード"), func() (struct{}, error) {
		f, err := os.Open(path)
		if err != nil {
			return struct{}{}, err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return struct{}{}, err
		}
		u := "https://storage.googleapis.com/upload/storage/v1/b/" + url.PathEscape(obj.Bucket) + "/o?uploadType=media&name=" + url.QueryEscape(obj.Name)
		req, err := http.NewRequestWithContext(ctx, "POST", u, f)
		if err != nil {
			return struct{}{}, err
		}
		req.ContentLength = st.Size()
		req.Header.Set("Content-Type", contentType)
		_, err = a.Do(req)
		return struct{}{}, err
	})
	return err
}

// Delete deletes an object (a missing object is not an error).
func (a *Auth) Delete(ctx context.Context, obj Object) error {
	_, err := cloud.Do(ctx, cloud.DefaultRetry, "Cloud Storage delete", func() (struct{}, error) {
		u := "https://storage.googleapis.com/storage/v1/b/" + url.PathEscape(obj.Bucket) + "/o/" + url.PathEscape(obj.Name)
		req, err := http.NewRequestWithContext(ctx, "DELETE", u, nil)
		if err != nil {
			return struct{}{}, err
		}
		_, err = a.Do(req)
		if e, ok := cloud.AsAPIError(err); ok && e.Status == 404 {
			return struct{}{}, nil
		}
		return struct{}{}, err
	})
	return err
}

// CheckBucket checks that the bucket can be read (doctor).
func (a *Auth) CheckBucket(ctx context.Context, bucket string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", "https://storage.googleapis.com/storage/v1/b/"+url.PathEscape(bucket)+"/o?maxResults=1&prefix=wincappy/", nil)
	if err != nil {
		return err
	}
	_, err = a.Do(req)
	return err
}

// Hint for an API error.
func Hint(err error) string {
	e, ok := cloud.AsAPIError(err)
	if !ok {
		return ""
	}
	switch e.Status {
	case 401:
		return l10n.T("Sign in again with `gcloud auth application-default login`", "`gcloud auth application-default login` で認証し直してください")
	case 403:
		return l10n.T("Check the credentials and permissions (`cappy doctor`)", "認証情報と権限を確認してください（`cappy doctor`）")
	case 429:
		return l10n.T("The quota may be exceeded", "クォータを超えている可能性があります")
	}
	return ""
}

// ErrorString formats an error for messages.
func ErrorString(err error) string { return fmt.Sprint(err) }
