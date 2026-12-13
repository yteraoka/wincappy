package configedit

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// AWSConfigProfile is a profile in ~/.aws/config or ~/.aws/credentials.
type AWSConfigProfile struct {
	Name    string
	Region  string
	UsesSSO bool
}

// GcloudConfiguration is a gcloud configuration ($CLOUDSDK_CONFIG/configurations/config_<name>).
type GcloudConfiguration struct {
	Name     string
	Project  string
	Account  string
	IsActive bool
}

// Environment is where the editor looks for suggestions: the gcloud configurations, ~/.aws/config and
// the environment variables.
type Environment struct {
	// GcloudProject is CLOUDSDK_CORE_PROJECT / GOOGLE_CLOUD_PROJECT, or the project of the active gcloud configuration.
	GcloudProject string
	// GcloudProjectVariable is the variable that set GcloudProject ("" when it came from gcloud).
	GcloudProjectVariable string
	// GcloudConfigDir is CLOUDSDK_CONFIG, or %APPDATA%\gcloud (~/.config/gcloud on other systems).
	GcloudConfigDir string
	// GcloudConfigFromEnvironment reports that CLOUDSDK_CONFIG is set.
	GcloudConfigFromEnvironment bool
	GcloudConfigurations        []GcloudConfiguration

	AWSProfiles []AWSConfigProfile
	// AWSProfileFromEnvironment is AWS_PROFILE, or AWS_DEFAULT_PROFILE.
	AWSProfileFromEnvironment string
	// AWSProfileVariable is the variable that set AWSProfileFromEnvironment.
	AWSProfileVariable string
	// AWSRegionFromEnvironment is AWS_REGION, or AWS_DEFAULT_REGION.
	AWSRegionFromEnvironment string
	AWSConfigPath            string
	AWSCredentialsPath       string
}

// DetectEnvironment reads the environment of this process.
func DetectEnvironment() *Environment {
	home, _ := os.UserHomeDir()
	return Detect(os.Getenv, home, runtime.GOOS)
}

// Detect reads the environment through getenv (for tests).
func Detect(getenv func(string) string, home, goos string) *Environment {
	expand := func(p string) string {
		if p == "~" {
			return home
		}
		if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
			return filepath.Join(home, p[2:])
		}
		return p
	}
	env := &Environment{}
	if v := getenv("CLOUDSDK_CONFIG"); v != "" {
		env.GcloudConfigDir = expand(v)
		env.GcloudConfigFromEnvironment = true
	} else {
		env.GcloudConfigDir = DefaultGcloudConfigDir(getenv, home, goos)
	}
	env.GcloudConfigurations = GcloudConfigurations(env.GcloudConfigDir, getenv("CLOUDSDK_ACTIVE_CONFIG_NAME"))
	switch {
	case getenv("CLOUDSDK_CORE_PROJECT") != "":
		env.GcloudProject, env.GcloudProjectVariable = getenv("CLOUDSDK_CORE_PROJECT"), "CLOUDSDK_CORE_PROJECT"
	case getenv("GOOGLE_CLOUD_PROJECT") != "":
		env.GcloudProject, env.GcloudProjectVariable = getenv("GOOGLE_CLOUD_PROJECT"), "GOOGLE_CLOUD_PROJECT"
	default:
		if c, ok := env.ActiveGcloudConfiguration(); ok {
			env.GcloudProject = c.Project
		}
	}

	env.AWSConfigPath = filepath.Join(home, ".aws", "config")
	if v := getenv("AWS_CONFIG_FILE"); v != "" {
		env.AWSConfigPath = expand(v)
	}
	env.AWSCredentialsPath = filepath.Join(home, ".aws", "credentials")
	if v := getenv("AWS_SHARED_CREDENTIALS_FILE"); v != "" {
		env.AWSCredentialsPath = expand(v)
	}
	env.AWSProfiles = LoadAWSProfiles(env.AWSConfigPath, env.AWSCredentialsPath)
	switch {
	case getenv("AWS_PROFILE") != "":
		env.AWSProfileFromEnvironment, env.AWSProfileVariable = getenv("AWS_PROFILE"), "AWS_PROFILE"
	case getenv("AWS_DEFAULT_PROFILE") != "":
		env.AWSProfileFromEnvironment, env.AWSProfileVariable = getenv("AWS_DEFAULT_PROFILE"), "AWS_DEFAULT_PROFILE"
	}
	env.AWSRegionFromEnvironment = getenv("AWS_REGION")
	if env.AWSRegionFromEnvironment == "" {
		env.AWSRegionFromEnvironment = getenv("AWS_DEFAULT_REGION")
	}
	return env
}

// DefaultGcloudConfigDir is where gcloud keeps its settings without CLOUDSDK_CONFIG.
func DefaultGcloudConfigDir(getenv func(string) string, home, goos string) string {
	if goos == "windows" {
		if appdata := getenv("APPDATA"); appdata != "" {
			return filepath.Join(appdata, "gcloud")
		}
		return filepath.Join(home, "AppData", "Roaming", "gcloud")
	}
	return filepath.Join(home, ".config", "gcloud")
}

// ActiveGcloudConfiguration is the configuration in use.
func (e *Environment) ActiveGcloudConfiguration() (GcloudConfiguration, bool) {
	for _, c := range e.GcloudConfigurations {
		if c.IsActive {
			return c, true
		}
	}
	return GcloudConfiguration{}, false
}

// AWSProfileNamed finds a profile in ~/.aws.
func (e *Environment) AWSProfileNamed(name string) (AWSConfigProfile, bool) {
	for _, p := range e.AWSProfiles {
		if p.Name == name {
			return p, true
		}
	}
	return AWSConfigProfile{}, false
}

// EffectiveAWSProfile is the AWS profile wincappy uses for aws.profile = configured:
// AWS_PROFILE comes first, then aws.profile, then AWS_DEFAULT_PROFILE, then default.
// The second result names where it came from ("" = the config file).
func (e *Environment) EffectiveAWSProfile(configured string) (string, string) {
	if e.AWSProfileVariable == "AWS_PROFILE" {
		return e.AWSProfileFromEnvironment, "AWS_PROFILE"
	}
	if configured != "" {
		return configured, ""
	}
	if e.AWSProfileFromEnvironment != "" {
		return e.AWSProfileFromEnvironment, e.AWSProfileVariable
	}
	return "default", "default"
}

// AWSRegionOfProfile is the region of the profile that is used for aws.profile = configured.
func (e *Environment) AWSRegionOfProfile(configured string) string {
	name, _ := e.EffectiveAWSProfile(configured)
	p, _ := e.AWSProfileNamed(name)
	return p.Region
}

// ImplicitAWSRegion is the region used without aws.region: AWS_REGION, AWS_DEFAULT_REGION, then the profile's region.
func (e *Environment) ImplicitAWSRegion(configured string) string {
	if e.AWSRegionFromEnvironment != "" {
		return e.AWSRegionFromEnvironment
	}
	return e.AWSRegionOfProfile(configured)
}

// GcloudConfigurations lists the gcloud configurations by name. The active one is
// CLOUDSDK_ACTIVE_CONFIG_NAME, the name in active_config, or default.
func GcloudConfigurations(configDir, active string) []GcloudConfiguration {
	if active == "" {
		if b, err := os.ReadFile(filepath.Join(configDir, "active_config")); err == nil {
			active = strings.TrimSpace(string(b))
		}
		if active == "" {
			active = "default"
		}
	}
	dir := filepath.Join(configDir, "configurations")
	entries, _ := os.ReadDir(dir)
	var out []GcloudConfiguration
	for _, ent := range entries {
		name, ok := strings.CutPrefix(ent.Name(), "config_")
		if !ok || name == "" || ent.IsDir() {
			continue
		}
		b, _ := os.ReadFile(filepath.Join(dir, ent.Name()))
		core := INISections(string(b))["core"]
		out = append(out, GcloudConfiguration{Name: name, Project: core["project"], Account: core["account"], IsActive: name == active})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// LoadAWSProfiles reads the profile names from ~/.aws/config ([default], [profile x]) and
// ~/.aws/credentials ([x]), sorted by name.
func LoadAWSProfiles(configPath, credentialsPath string) []AWSConfigProfile {
	byName := map[string]*AWSConfigProfile{}
	get := func(name string) *AWSConfigProfile {
		if p, ok := byName[name]; ok {
			return p
		}
		p := &AWSConfigProfile{Name: name}
		byName[name] = p
		return p
	}
	if b, err := os.ReadFile(configPath); err == nil {
		for sec, kv := range INISections(string(b)) {
			name := ""
			if sec == "default" {
				name = "default"
			} else if rest, ok := strings.CutPrefix(sec, "profile "); ok {
				name = strings.TrimSpace(rest)
			}
			if name == "" {
				continue
			}
			p := get(name)
			p.Region = kv["region"]
			p.UsesSSO = kv["sso_session"] != "" || kv["sso_start_url"] != ""
		}
	}
	if b, err := os.ReadFile(credentialsPath); err == nil {
		for sec := range INISections(string(b)) {
			if sec != "" && !strings.Contains(sec, " ") {
				get(sec)
			}
		}
	}
	out := make([]AWSConfigProfile, 0, len(byName))
	for _, p := range byName {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// INISections reads an INI file: section → key → value (empty values are left out; keys before the
// first section are under "").
func INISections(text string) map[string]map[string]string {
	out := map[string]map[string]string{}
	sec := ""
	sc := bufio.NewScanner(strings.NewReader(strings.TrimPrefix(text, "\xef\xbb\xbf")))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec = strings.TrimSpace(line[1 : len(line)-1])
			if out[sec] == nil {
				out[sec] = map[string]string{}
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k == "" || v == "" {
			continue
		}
		if out[sec] == nil {
			out[sec] = map[string]string{}
		}
		out[sec][k] = v
	}
	return out
}
