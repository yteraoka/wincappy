// Package azure resolves the Azure Speech endpoint and credentials:
// AZURE_SPEECH_KEY, then the Windows Credential Manager, then a Microsoft Entra ID token from the Azure CLI.
package azure

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yteraoka/wincappy/internal/core"
	"github.com/yteraoka/wincappy/internal/l10n"
)

// KeyVariable is the environment variable for the API key.
const KeyVariable = "AZURE_SPEECH_KEY"

// CredentialTarget is the prefix of the Windows Credential Manager entry: wincappy-azure-speech:<endpoint host>.
const CredentialTarget = "wincappy-azure-speech"

var regionRe = regexp.MustCompile(`^[a-z0-9]+$`)

// Endpoint returns https://<host> from azure.endpoint, or https://<region>.api.cognitive.microsoft.com.
func Endpoint(endpoint, region, profile string) (string, error) {
	if e := strings.TrimSpace(endpoint); e != "" {
		u, err := url.Parse(strings.TrimRight(e, "/"))
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return "", core.Usage(l10n.T("Invalid profiles."+profile+".azure.endpoint: "+e+" (e.g. https://<resource>.cognitiveservices.azure.com)",
				"profiles."+profile+".azure.endpoint が不正です: "+e+"（例: https://<リソース名>.cognitiveservices.azure.com）"))
		}
		// Foundry のプロジェクトのエンドポイント（…/api/projects/<名前>）を貼っても使えるようにパスは捨てる
		return "https://" + u.Host, nil
	}
	if r := strings.TrimSpace(region); r != "" {
		if !regionRe.MatchString(r) {
			return "", core.Usage(l10n.T("Invalid profiles."+profile+".azure.region: "+r+" (e.g. eastus)", "profiles."+profile+".azure.region が不正です: "+r+"（例: eastus）"))
		}
		return "https://" + r + ".api.cognitive.microsoft.com", nil
	}
	return "", core.Usage(l10n.T("The Azure Speech endpoint is not set", "Azure Speech のエンドポイントが設定されていません"),
		l10n.T("Set endpoint (https://<resource>.cognitiveservices.azure.com) or region in [profiles."+profile+".azure]",
			"[profiles."+profile+".azure] に endpoint（https://<リソース名>.cognitiveservices.azure.com）か region を書いてください"))
}

// Credential gives the headers for Azure Speech requests.
type Credential struct {
	endpoint string
	mu       sync.Mutex
	key      string
	source   string
	resolved bool
	token    string
	expiry   time.Time
}

// NewCredential finds the credentials on first use.
func NewCredential(endpoint string) *Credential { return &Credential{endpoint: endpoint} }

// readCredentialManager is set by the Windows build.
var readCredentialManager func(target string) (string, bool)

func (c *Credential) resolve() {
	if c.resolved {
		return
	}
	c.resolved = true
	if k := strings.TrimSpace(os.Getenv(KeyVariable)); k != "" {
		c.key, c.source = k, l10n.T("API key ("+KeyVariable+")", "API キー（"+KeyVariable+"）")
		return
	}
	host := strings.TrimPrefix(c.endpoint, "https://")
	if readCredentialManager != nil {
		target := CredentialTarget + ":" + host
		if k, ok := readCredentialManager(target); ok && strings.TrimSpace(k) != "" {
			c.key, c.source = strings.TrimSpace(k), l10n.T("API key (Credential Manager "+target+")", "API キー（資格情報マネージャー "+target+"）")
			return
		}
	}
	c.source = l10n.T("Microsoft Entra ID (Azure CLI)", "Microsoft Entra ID（Azure CLI）")
}

// Source describes where the credentials come from.
func (c *Credential) Source() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resolve()
	return c.source
}

// Headers returns Ocp-Apim-Subscription-Key or Authorization.
func (c *Credential) Headers(ctx context.Context) (map[string]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resolve()
	if c.key != "" {
		return map[string]string{"Ocp-Apim-Subscription-Key": c.key}, nil
	}
	if c.token != "" && time.Until(c.expiry) > 5*time.Minute {
		return map[string]string{"Authorization": "Bearer " + c.token}, nil
	}
	out, err := exec.CommandContext(ctx, "az", "account", "get-access-token", "--resource", "https://cognitiveservices.azure.com", "--output", "json").Output()
	if err != nil {
		detail := err.Error()
		if ee := (*exec.ExitError)(nil); errors.As(err, &ee) && len(ee.Stderr) > 0 {
			detail = strings.TrimSpace(string(ee.Stderr))
		}
		return nil, notAvailable(detail, c.endpoint)
	}
	var tok struct {
		AccessToken string   `json:"accessToken"`
		ExpiresOn   *float64 `json:"expires_on"`
	}
	if json.Unmarshal(out, &tok) != nil || tok.AccessToken == "" {
		return nil, notAvailable(l10n.T("unexpected output of az account get-access-token", "az account get-access-token の出力が不正です"), c.endpoint)
	}
	c.token = tok.AccessToken
	c.expiry = time.Now().Add(time.Hour)
	if tok.ExpiresOn != nil {
		c.expiry = time.Unix(int64(*tok.ExpiresOn), 0)
	}
	return map[string]string{"Authorization": "Bearer " + c.token}, nil
}

func notAvailable(detail, endpoint string) error {
	host := strings.TrimPrefix(endpoint, "https://")
	return core.Service(
		l10n.T("No credentials for Azure Speech ("+KeyVariable+" is not set, no key in the Credential Manager, and the Azure CLI could not get a token: "+detail+")",
			"Azure Speech の認証情報がありません（"+KeyVariable+" が未設定、資格情報マネージャーにキーがなく、Azure CLI でもトークンを取得できません: "+detail+"）"),
		l10n.T("Store the resource key with `cmdkey /generic:"+CredentialTarget+":"+host+" /user:key /pass:<key>`, set "+KeyVariable+", or run `az login`",
			"`cmdkey /generic:"+CredentialTarget+":"+host+" /user:key /pass:<キー>` でリソースのキーを保存するか、"+KeyVariable+" を設定するか、`az login` を実行してください"))
}
