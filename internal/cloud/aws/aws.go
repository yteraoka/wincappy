// Package aws resolves AWS credentials from ~/.aws (SSO, access keys, credential_process, ...)
// with the AWS SDK, and signs plain HTTP requests (Bedrock) with SigV4.
package aws

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"time"

	sdk "github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"

	"github.com/yteraoka/wincappy/internal/cloud"
	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

// Session is resolved AWS configuration.
type Session struct {
	Config  sdk.Config
	Profile string
	client  *http.Client
}

// Load resolves the profile and the region. The profile is the one in the config file (profile),
// then AWS_PROFILE, then AWS_DEFAULT_PROFILE, then default; the region is region, then AWS_REGION,
// AWS_DEFAULT_REGION, then the profile's region.
func Load(ctx context.Context, profile, region string) (*Session, error) {
	var opts []func(*awsconfig.LoadOptions) error
	if profile == "" {
		profile = os.Getenv("AWS_PROFILE")
	}
	if profile == "" {
		profile = os.Getenv("AWS_DEFAULT_PROFILE")
	}
	if profile != "" {
		// This also takes precedence over AWS_PROFILE in the SDK.
		opts = append(opts, awsconfig.WithSharedConfigProfile(profile))
	}
	if region != "" {
		opts = append(opts, awsconfig.WithRegion(region))
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, core.Service(l10n.T("Cannot load the AWS configuration: "+err.Error(), "AWS の設定を読み込めません: "+err.Error()),
			l10n.T("Check the profile in ~/.aws/config (for SSO, run `aws sso login`)", "~/.aws/config のプロファイルを確認してください（SSO なら `aws sso login`）"))
	}
	if profile == "" {
		profile = "default"
	}
	return &Session{Config: cfg, Profile: profile, client: cloud.HTTPClient()}, nil
}

// Region returns the resolved region.
func (s *Session) Region() string { return s.Config.Region }

// Credentials retrieves the credentials (doctor shows where they came from).
func (s *Session) Credentials(ctx context.Context) (sdk.Credentials, error) {
	c, err := s.Config.Credentials.Retrieve(ctx)
	if err != nil {
		return c, core.Service(l10n.T("No AWS credentials: "+err.Error(), "AWS の認証情報がありません: "+err.Error()),
			l10n.T("For SSO, run `aws sso login --profile "+s.Profile+"`", "SSO なら `aws sso login --profile "+s.Profile+"` を実行してください"))
	}
	return c, nil
}

// SignedDo signs a request with SigV4 (body is the payload) and sends it.
// For a 200 response with stream set, onLine receives each line; otherwise the body is returned.
func (s *Session) SignedDo(ctx context.Context, method, url, service, region string, body []byte, header map[string]string,
	onLine func(string) error) (*cloud.Response, error) {
	creds, err := s.Credentials(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	sum := sha256.Sum256(body)
	if err := v4.NewSigner().SignHTTP(ctx, creds, req, hex.EncodeToString(sum[:]), service, region, time.Now()); err != nil {
		return nil, err
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	if onLine != nil {
		status, head, err := cloud.StreamLines(s.client, req, onLine)
		if err != nil {
			return nil, err
		}
		if status != 200 {
			return &cloud.Response{Status: status, Body: head}, cloud.ErrorFrom(status, head)
		}
		return &cloud.Response{Status: 200}, nil
	}
	r, err := cloud.Send(s.client, req)
	if err != nil {
		return nil, err
	}
	if r.Status < 200 || r.Status >= 300 {
		return r, cloud.ErrorFrom(r.Status, r.Body)
	}
	return r, nil
}

// HTTPClient returns the HTTP client used for unsigned requests (presigned URLs).
func (s *Session) HTTPClient() *http.Client { return s.client }
