// Package apps holds the external application clients (Bugsink error tracking
// and the Skills catalogue) used by the Hive app BFF.
//
// Design rules (openspec/changes/hive-app-integrations §4 / §4.1):
//   - every integration is optional; a missing URL/token never blocks Hive
//     startup and only makes the corresponding routes answer 503
//     E_APP_NOT_CONFIGURED;
//   - origins come from environment variables, never from hard-coded
//     *.fde2e.com domains, so a self-hosted Hive can point at its own
//     deployments;
//   - credentials stay in this package and are only ever put into request
//     headers. They are never logged, audited, or echoed in responses.
package apps

import (
	"fmt"
	"net/url"
	"os"
	"strings"
)

// Environment variable names. They intentionally match the names documented in
// the change design (§4 凭据与多部署) so deployment tooling does not need a
// translation table.
const (
	EnvBugsinkURL           = "BUGSINK_URL"
	EnvBugsinkToken         = "BUGSINK_TOKEN"
	EnvBugsinkWebhookSecret = "BUGSINK_WEBHOOK_SECRET"

	EnvSkillsPublicURL = "SKILLS_PUBLIC_URL"
	EnvSkillsAdminURL  = "SKILLS_ADMIN_URL"
	EnvSkillsBFFUser   = "SKILLS_BFF_USER"
	EnvSkillsBFFPass   = "SKILLS_BFF_PASS"
	EnvSkillsAdminUser = "SKILLS_ADMIN_USER"
	EnvSkillsAdminPass = "SKILLS_ADMIN_PASS"

	// EnvHiveEnv selects the deployment environment (HIVE_ENV). Plain http
	// upstreams are accepted only for test/dev/development/local, which keeps
	// local httptest fakes possible without weakening production.
	EnvHiveEnv = "HIVE_ENV"
)

// Config is the resolved external application configuration.
type Config struct {
	Bugsink BugsinkConfig
	Skills  SkillsConfig

	// Problems lists configuration entries that were present but rejected
	// (bad URL shape, insecure scheme). Values are never included, only the
	// variable name and a short reason, so the list is safe to log at startup.
	Problems []string
}

// BugsinkConfig is the error-tracking upstream configuration.
type BugsinkConfig struct {
	URL string
	// Token is a Bugsink service token (global, minimal capabilities). It is
	// only used in the Authorization header.
	Token string
	// WebhookSecret is reserved for the webhook ingest route (spike); the v1
	// BFF does not expose that route yet.
	WebhookSecret string
}

// SkillsConfig is the Skills catalogue configuration. The public and admin
// portals are separate origins because Skills dispatches on Host.
type SkillsConfig struct {
	PublicURL string
	AdminURL  string
	// BFFUser/BFFPass is the dedicated "hive-bff" key used for file browsing
	// and downloads (Basic auth on the public origin).
	BFFUser string
	BFFPass string
	// AdminUser/AdminPass is the single Skills admin credential. The BFF logs
	// in lazily and keeps the resulting 12h bearer token in memory.
	AdminUser string
	AdminPass string
}

// LoadConfig reads the process environment through lookup (nil means
// os.LookupEnv). It never returns an error: rejected values are recorded in
// Problems and the affected integration is treated as unconfigured.
func LoadConfig(lookup func(string) (string, bool)) Config {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	read := func(key string) string {
		value, _ := lookup(key)
		return strings.TrimSpace(value)
	}

	env := strings.ToLower(read(EnvHiveEnv))
	allowInsecure := env == "test" || env == "dev" || env == "development" || env == "local"

	cfg := Config{
		Bugsink: BugsinkConfig{
			Token:         read(EnvBugsinkToken),
			WebhookSecret: read(EnvBugsinkWebhookSecret),
		},
		Skills: SkillsConfig{
			BFFUser:   read(EnvSkillsBFFUser),
			BFFPass:   read(EnvSkillsBFFPass),
			AdminUser: read(EnvSkillsAdminUser),
			AdminPass: read(EnvSkillsAdminPass),
		},
	}

	if raw := read(EnvBugsinkURL); raw != "" {
		normalized, err := normalizeOrigin(raw, allowInsecure)
		if err != nil {
			cfg.Problems = append(cfg.Problems, fmt.Sprintf("%s: %v", EnvBugsinkURL, err))
		} else {
			cfg.Bugsink.URL = normalized
		}
	}
	if raw := read(EnvSkillsPublicURL); raw != "" {
		normalized, err := normalizeOrigin(raw, allowInsecure)
		if err != nil {
			cfg.Problems = append(cfg.Problems, fmt.Sprintf("%s: %v", EnvSkillsPublicURL, err))
		} else {
			cfg.Skills.PublicURL = normalized
		}
	}
	if raw := read(EnvSkillsAdminURL); raw != "" {
		normalized, err := normalizeOrigin(raw, allowInsecure)
		if err != nil {
			cfg.Problems = append(cfg.Problems, fmt.Sprintf("%s: %v", EnvSkillsAdminURL, err))
		} else {
			cfg.Skills.AdminURL = normalized
		}
	}
	return cfg
}

// normalizeOrigin validates an https origin and removes a trailing slash.
// Plain http is only accepted when allowInsecure is set (HIVE_ENV test/dev).
// Origins with a path, query, fragment or userinfo are rejected: endpoints are
// appended by the client, and silently accepting an unexpected path would send
// requests somewhere the operator did not intend.
func normalizeOrigin(raw string, allowInsecure bool) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("不是合法 URL")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !allowInsecure {
			return "", fmt.Errorf("必须是 https（本机测试需 HIVE_ENV=test/dev）")
		}
	default:
		return "", fmt.Errorf("仅支持 http(s)")
	}
	if u.Host == "" {
		return "", fmt.Errorf("缺少主机名")
	}
	if u.User != nil {
		return "", fmt.Errorf("不允许在 URL 中携带凭据")
	}
	if strings.Trim(u.Path, "/") != "" {
		return "", fmt.Errorf("只接受 origin，不接受路径前缀")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("不允许查询串或片段")
	}
	return u.Scheme + "://" + u.Host, nil
}

// BugsinkState describes whether the Bugsink integration can serve requests.
type BugsinkState struct {
	Ready  bool
	Reason string
}

// BugsinkState reports readiness without leaking values.
func (c Config) BugsinkState() BugsinkState {
	var missing []string
	if c.Bugsink.URL == "" {
		missing = append(missing, EnvBugsinkURL)
	}
	if c.Bugsink.Token == "" {
		missing = append(missing, EnvBugsinkToken)
	}
	if len(missing) > 0 {
		return BugsinkState{Reason: "缺少配置：" + strings.Join(missing, "、")}
	}
	return BugsinkState{Ready: true}
}

// SkillsPublicState reports whether the anonymous public read surface is
// configured.
func (c Config) SkillsPublicState() BugsinkState {
	if c.Skills.PublicURL == "" {
		return BugsinkState{Reason: "缺少配置：" + EnvSkillsPublicURL}
	}
	return BugsinkState{Ready: true}
}

// SkillsFilesState reports whether file browsing/download (Basic auth on the
// public origin) is configured.
func (c Config) SkillsFilesState() BugsinkState {
	var missing []string
	if c.Skills.PublicURL == "" {
		missing = append(missing, EnvSkillsPublicURL)
	}
	if c.Skills.BFFUser == "" {
		missing = append(missing, EnvSkillsBFFUser)
	}
	if c.Skills.BFFPass == "" {
		missing = append(missing, EnvSkillsBFFPass)
	}
	if len(missing) > 0 {
		return BugsinkState{Reason: "缺少配置：" + strings.Join(missing, "、")}
	}
	return BugsinkState{Ready: true}
}

// SkillsAdminState reports whether governance reads (admin bearer session) are
// configured.
func (c Config) SkillsAdminState() BugsinkState {
	var missing []string
	if c.Skills.AdminURL == "" {
		missing = append(missing, EnvSkillsAdminURL)
	}
	if c.Skills.AdminUser == "" {
		missing = append(missing, EnvSkillsAdminUser)
	}
	if c.Skills.AdminPass == "" {
		missing = append(missing, EnvSkillsAdminPass)
	}
	if len(missing) > 0 {
		return BugsinkState{Reason: "缺少配置：" + strings.Join(missing, "、")}
	}
	return BugsinkState{Ready: true}
}
