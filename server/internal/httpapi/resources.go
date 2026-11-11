package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
)

// resources slice: tenant domains, official tunnel channels and public TURN
// credentials. The wire DTOs mirror apps/web/src/lib/api.ts exactly; the
// business rules mirror the Node services (apps/api routes + packages/shared)
// unless the Go baseline deliberately changed the model (see the notes on
// channel domains below).

func init() { registerAPISlice("resources", registerResources) }

// Service slug whitelist (packages/shared/src/site.ts SERVICE_SLUGS). It is a
// code constant by design: the UI must not invent product-facing service names.
var serviceSlugs = []string{
	"app", "web", "docs", "portal", "console", "chat", "blog", "shop", "status",
}

var targetKinds = []string{"channel", "upstream"}

const (
	// siteHostMaxLabelLength mirrors packages/shared/src/site.ts.
	siteHostMaxLabelLength = 63
	// defaultSiteDomain is the shared SITE_DOMAIN value; FRPS_SUBDOMAIN_HOST
	// overrides it (the same variable internal/config reads).
	defaultSiteDomain = "site.fde2e.com"

	defaultDomainCooldownDays = 30
	defaultMaxTargetLength    = 255
	defaultTunnelMaxActive    = 5
	defaultTunnelDailyCreate  = 10
	defaultTunnelExpiresDays  = 30
	defaultTunnelTargetHost   = "127.0.0.1"
	defaultTunnelTargetPort   = 8788
	defaultFrpsServerAddr     = "tunnel.fde2e.com"
	defaultFrpsServerPort     = 13790
	defaultTurnHost           = "webrtc.fde2e.com"
	defaultTurnPort           = 3479
	defaultTurnTTLSeconds     = 3600
	defaultTurnUserQuota      = 12
)

var (
	serviceSlugPattern = regexp.MustCompile(`^[a-z][a-z0-9]{1,19}$`)
	usernamePattern    = regexp.MustCompile(`^[a-z0-9]{3,30}$`)
	uuidPattern        = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// reservedHostLabels is the hyphenated subset of packages/shared's
// RESERVED_HOST_LABELS. Labels are always `<service>-<username>` (both halves
// hyphen-free), so only reserved words containing '-' can ever match.
var reservedHostLabels = map[string]bool{
	"site-worker": true,
	"registry-ui": true,
}

// resourceSettings is the deployment-side business configuration for this
// slice. It intentionally does not touch internal/config: httpapi.Config is a
// frozen shared surface in this wave, so the slice reads the same environment
// variables (and defaults) as the Node services / internal/config.
type resourceSettings struct {
	SiteDomain string

	DomainCooldownDays int
	MaxTargetLength    int

	TunnelMaxActiveChannels int
	TunnelDailyCreateLimit  int
	TunnelDefaultExpires    int
	TunnelFrpsServerAddr    string
	TunnelFrpsServerPort    int
	TunnelFrpsTLS           bool
	TunnelDefaultTargetHost string
	TunnelDefaultTargetPort int

	TurnSecret          string
	TurnHost            string
	TurnPort            int
	TurnTTLSeconds      int
	TurnDailyLimit      int
	TurnConcurrentLimit int
}

// loadResourceSettings reads environment variables on every NewHandler call
// (not package init) so tests can vary limits with t.Setenv.
func loadResourceSettings() resourceSettings {
	userQuota := envInt("TURN_USER_QUOTA", defaultTurnUserQuota, 0, 10_000)
	return resourceSettings{
		SiteDomain: envString("FRPS_SUBDOMAIN_HOST", defaultSiteDomain),

		DomainCooldownDays: envInt("DOMAIN_COOLDOWN_DAYS", defaultDomainCooldownDays, 0, 365),
		MaxTargetLength:    envInt("TARGET_MAX_LENGTH", defaultMaxTargetLength, 1, 4096),

		TunnelMaxActiveChannels: envInt("TUNNEL_MAX_ACTIVE_CHANNELS", defaultTunnelMaxActive, 1, 100),
		TunnelDailyCreateLimit:  envInt("TUNNEL_DAILY_CREATE_LIMIT", defaultTunnelDailyCreate, 1, 100),
		TunnelDefaultExpires:    envInt("TUNNEL_DEFAULT_EXPIRES_DAYS", defaultTunnelExpiresDays, 1, 365),
		TunnelFrpsServerAddr:    envString("TUNNEL_FRPS_SERVER_ADDR", defaultFrpsServerAddr),
		TunnelFrpsServerPort:    envInt("TUNNEL_FRPS_SERVER_PORT", defaultFrpsServerPort, 1, 65_535),
		TunnelFrpsTLS:           envBool("TUNNEL_FRPS_TLS", true),
		TunnelDefaultTargetHost: envString("TUNNEL_DEFAULT_TARGET_HOST", defaultTunnelTargetHost),
		TunnelDefaultTargetPort: envInt("TUNNEL_DEFAULT_TARGET_PORT", defaultTunnelTargetPort, 1, 65_535),

		TurnSecret:          envString("TURN_SECRET", ""),
		TurnHost:            envString("TURN_HOST", defaultTurnHost),
		TurnPort:            envInt("TURN_PORT", defaultTurnPort, 1, 65_535),
		TurnTTLSeconds:      envInt("TURN_TTL_SECONDS", defaultTurnTTLSeconds, 300, 86_400),
		TurnDailyLimit:      userQuota,
		TurnConcurrentLimit: envInt("TURN_DEFAULT_CONCURRENT_LIMIT", userQuota, 0, 10_000),
	}
}

func envString(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback, minValue, maxValue int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < minValue {
		return fallback
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

func envBool(key string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "true", "1":
		return true
	case "false", "0":
		return false
	default:
		return fallback
	}
}

// resourcesAPI binds the slice handlers to the shared api deps and the
// deployment settings captured at registration time.
type resourcesAPI struct {
	api *api
	cfg resourceSettings
}

func registerResources(humaAPI huma.API, a *api) {
	res := &resourcesAPI{api: a, cfg: loadResourceSettings()}

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-options",
		Method:      http.MethodGet,
		Path:        "/api/domains/options",
		Summary:     "域名申请选项（单一信源）",
		Description: "返回站点根域、服务白名单、目标类型、冷却天数与 fqdn 预览，前端不得硬编码这些规则。",
		Tags:        []string{"resources", "domains"},
		Errors:      []int{401, 403, 500, 503},
	}, res.domainOptions)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-list",
		Method:      http.MethodGet,
		Path:        "/api/domains",
		Summary:     "域名列表（作用域受控）",
		Description: "普通账号只看自己的域名；admin 可用 all=true 看全库、userId 按账号过滤。",
		Tags:        []string{"resources", "domains"},
		Errors:      []int{400, 401, 403, 500, 503},
	}, res.listDomains)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-apply",
		Method:      http.MethodPost,
		Path:        "/api/domains",
		Summary:     "申请租户域名",
		Description: "upstream 域名必须携带 http(s) 目标；channel 域名转发到同名通道（目标由通道派生）。唯一冲突 409，冷却期 409。",
		Tags:        []string{"resources", "domains"},
		Errors:      []int{400, 401, 403, 409, 500, 503},
	}, res.applyDomain)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "domains-release",
		Method:      http.MethodPost,
		Path:        "/api/domains/{id}/release",
		Summary:     "释放域名",
		Description: "仅属主或 admin；释放写入冷却截止，重复释放 409。",
		Tags:        []string{"resources", "domains"},
		Errors:      []int{401, 403, 404, 409, 500, 503},
	}, res.releaseDomain)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tunnels-options",
		Method:      http.MethodGet,
		Path:        "/api/tunnels/options",
		Summary:     "通道创建选项（单一信源）",
		Description: "返回服务白名单、配额、默认到期/目标与官方 frps 连接信息。",
		Tags:        []string{"resources", "tunnels"},
		Errors:      []int{401, 403, 500, 503},
	}, res.tunnelOptions)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tunnels-list",
		Method:      http.MethodGet,
		Path:        "/api/tunnels",
		Summary:     "通道列表（作用域受控）",
		Description: "普通账号只看自己的通道；admin 可用 all=true 看全库、userId 按账号过滤。",
		Tags:        []string{"resources", "tunnels"},
		Errors:      []int{400, 401, 403, 500, 503},
	}, res.listTunnels)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "tunnels-create",
		Method:        http.MethodPost,
		Path:          "/api/tunnels",
		Summary:       "创建官方通道",
		Description:   "校验配额与子域唯一，落一条 active 通道并返回一次性令牌与 frpc 配置（列表永不回显令牌）。",
		Tags:          []string{"resources", "tunnels"},
		DefaultStatus: http.StatusCreated,
		Errors:        []int{400, 401, 403, 409, 500, 503},
	}, res.createTunnel)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tunnels-get",
		Method:      http.MethodGet,
		Path:        "/api/tunnels/{id}",
		Summary:     "通道详情",
		Description: "属主或 admin 可见；无权限与不存在统一 404，响应永不含通道令牌。",
		Tags:        []string{"resources", "tunnels"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, res.getTunnel)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "tunnels-delete",
		Method:      http.MethodDelete,
		Path:        "/api/tunnels/{id}",
		Summary:     "吊销通道（幂等）",
		Description: "属主或 admin；已吊销的通道返回 revoked=false，不产生重复审计。",
		Tags:        []string{"resources", "tunnels"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, res.revokeTunnel)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webrtc-ice",
		Method:      http.MethodGet,
		Path:        "/api/webrtc/ice",
		Summary:     "领取 TURN 临时凭证",
		Description: "为当前登录账号签发 coturn REST 凭证（只签自己），消耗日额度与并发额度；凭证不落库、不进审计。",
		Tags:        []string{"resources", "webrtc"},
		Errors:      []int{401, 403, 429, 500, 503},
	}, res.webrtcIce)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webrtc-usage",
		Method:      http.MethodGet,
		Path:        "/api/webrtc/usage",
		Summary:     "TURN 配额用量（只读）",
		Description: "只读返回当前账号的日额度与并发额度用量；不签发凭证、不消耗配额。",
		Tags:        []string{"resources", "webrtc"},
		Errors:      []int{401, 403, 500, 503},
	}, res.webrtcUsage)
}

// ---------------------------------------------------------------------------
// validation helpers
// ---------------------------------------------------------------------------

func normalizeServiceSlug(raw string) (string, bool) {
	slug := strings.ToLower(strings.TrimSpace(raw))
	if !serviceSlugPattern.MatchString(slug) {
		return "", false
	}
	for _, allowed := range serviceSlugs {
		if slug == allowed {
			return slug, true
		}
	}
	return "", false
}

// validateTargetURL mirrors packages/shared/src/site.ts validateTargetUrl:
// http(s) only, host required, no userinfo/fragment, length bounded, cloud
// metadata endpoints refused.
func validateTargetURL(raw string, maxLength int) (string, bool) {
	value := strings.TrimSpace(raw)
	if value == "" || len(value) > maxLength {
		return "", false
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", false
	}
	if parsed.User != nil || parsed.Fragment != "" {
		return "", false
	}
	if host == "169.254.169.254" || host == "metadata.google.internal" {
		return "", false
	}
	return value, true
}

// validateTunnelTargetHost mirrors packages/shared/src/tunnel.ts.
func validateTunnelTargetHost(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if value == "" || len(value) > 253 {
		return "", false
	}
	if strings.ContainsAny(value, " \t\r\n/?#@:") {
		return "", false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '.' || r == '-':
		default:
			return "", false
		}
	}
	if strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") || strings.Contains(value, "..") {
		return "", false
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 {
			return "", false
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", false
		}
	}
	return strings.ToLower(value), true
}

func validateTunnelTargetPort(value int) bool { return value >= 1 && value <= 65_535 }

// ---------------------------------------------------------------------------
// generic helpers
// ---------------------------------------------------------------------------

func validationError(message, location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, message).
		WithDetails(apierr.Detail{Message: message, Location: location})
}

func conflictError(message string) *apierr.Error {
	return apierr.New(http.StatusConflict, apierr.CodeConflict, message)
}

func notFoundError(message string) *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, message)
}

// uniqueViolation reports whether err is a PostgreSQL 23505 and returns the
// violated constraint name (empty when the server did not report one).
func uniqueViolation(err error) (string, bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return pgErr.ConstraintName, true
	}
	return "", false
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func isValidUUID(value string) bool { return uuidPattern.MatchString(value) }

func randomToken(bytes int) (string, error) {
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("read random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// mintTurnCredential derives coturn REST credentials:
//
//	username = "<expiryUnixSeconds>:<accountId>"
//	credential = base64(HMAC-SHA1(TURN_SECRET, username))
//
// coturn validates the same formula with its static-auth-secret, so no account
// table is shared with the TURN server.
func mintTurnCredential(secret, accountID string, now time.Time, ttlSeconds int) (username, credential string, expiresAt time.Time) {
	expiry := now.Unix() + int64(ttlSeconds)
	username = fmt.Sprintf("%d:%s", expiry, accountID)
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write([]byte(username))
	credential = base64.StdEncoding.EncodeToString(mac.Sum(nil))
	expiresAt = time.Unix(expiry, 0).UTC()
	return username, credential, expiresAt
}

// rowQuerier is implemented by *pgxpool.Pool and pgx.Tx; it lets the quota
// helpers run inside and outside a transaction.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func utcDayWindow(now time.Time) string { return now.UTC().Format("2006-01-02") }

func nextUTCMidnight(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day()+1, 0, 0, 0, 0, time.UTC)
}

// turnQuotaUsage reads the turn_leases counters. `used` is the current UTC
// day's bucket; `concurrent` counts live leases.
//
// TODO(sqlc): TurnQuotaUsage — fold these two reads into the query layer.
func turnQuotaUsage(ctx context.Context, q rowQuerier, accountID string, now time.Time) (used, concurrent int64, err error) {
	err = q.QueryRow(ctx, `
		SELECT COALESCE(sum(used), 0)::bigint
		FROM turn_leases
		WHERE account_id = $1::text::uuid AND kind = 'daily' AND quota_window = $2`,
		accountID, utcDayWindow(now),
	).Scan(&used)
	if err != nil {
		return 0, 0, err
	}
	err = q.QueryRow(ctx, `
		SELECT count(*)::bigint
		FROM turn_leases
		WHERE account_id = $1::text::uuid AND kind = 'concurrent' AND expires_at > now()`,
		accountID,
	).Scan(&concurrent)
	if err != nil {
		return 0, 0, err
	}
	return used, concurrent, nil
}

// tomlString encodes a TOML basic string exactly like the Node renderer.
func tomlString(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 && r != 0x09 && r != 0x0a && r != 0x0d {
				b.WriteString(fmt.Sprintf(`\u%04x`, r))
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// renderFrpcToml is the one-shot frpc configuration shown on creation. It
// carries the channel token in metadatas.channelToken and must never be
// persisted or logged.
func renderFrpcToml(serverAddr string, serverPort int, tls bool, channelID, proxyName, subdomain, token, targetHost string, targetPort int) string {
	tlsValue := "false"
	if tls {
		tlsValue = "true"
	}
	return strings.Join([]string{
		"# FDE2E 官方通道 frpc 配置（令牌仅本次显示，请妥善保存）",
		"serverAddr = " + tomlString(serverAddr),
		fmt.Sprintf("serverPort = %d", serverPort),
		"transport.tls.enable = " + tlsValue,
		"metadatas.channelId = " + tomlString(channelID),
		"metadatas.channelToken = " + tomlString(token),
		"",
		"[[proxies]]",
		"name = " + tomlString(proxyName),
		`type = "http"`,
		"localIP = " + tomlString(targetHost),
		fmt.Sprintf("localPort = %d", targetPort),
		"subdomain = " + tomlString(subdomain),
		"",
	}, "\n")
}
