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
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

// resources slice: unified endpoints (proxy + tunnel) and public TURN
// credentials. The wire DTOs mirror apps/web/src/lib/api.ts; the business rules
// follow the endpoint-unify design (openspec/changes/hive-endpoint-unify).

func init() { registerAPISlice("resources", registerResources) }

const (
	// defaultSiteDomain is the shared SITE_DOMAIN value; FRPS_SUBDOMAIN_HOST
	// overrides it (the same variable internal/config reads).
	defaultSiteDomain = "site.fde2e.com"

	defaultMaxTargetLength = 2048

	defaultEndpointBandwidthKbps = 4000
	minEndpointBandwidthKbps     = 100
	maxEndpointBandwidthKbps     = 10_000_000

	defaultAccountBandwidthKbps = 20_000
	defaultTurnBandwidthKbps    = 2_000

	defaultTunnelTargetHost = "127.0.0.1"
	defaultTunnelTargetPort = 8788
	defaultFrpsServerAddr   = "tunnel.fde2e.com"
	defaultFrpsServerPort   = 13790
	defaultTurnHost         = "webrtc.fde2e.com"
	defaultTurnPort         = 3479
	defaultTurnTTLSeconds   = 3600
	defaultTurnUserQuota    = 12
)

var (
	uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// resourceSettings is the deployment-side business configuration for this
// slice. It intentionally does not touch internal/config: httpapi.Config is a
// frozen shared surface in this wave, so the slice reads the same environment
// variables (and defaults) as the Node services / internal/config.
type resourceSettings struct {
	SiteDomain      string
	MaxTargetLength int
	// HeaderKey is the AES-256 key derived from AUTH_SECRET; nil when the
	// secret is missing (header-bearing endpoints then fail closed).
	HeaderKey []byte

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
	headerKey, _ := endpointcrypto.LoadKeyFromEnv()
	siteDomain := strings.ToLower(strings.TrimSuffix(
		strings.TrimSpace(envString("FRPS_SUBDOMAIN_HOST", defaultSiteDomain)), "."))
	if siteDomain == "" {
		siteDomain = defaultSiteDomain
	}
	return resourceSettings{
		SiteDomain:      siteDomain,
		MaxTargetLength: envInt("TARGET_MAX_LENGTH", defaultMaxTargetLength, 1, 4096),
		HeaderKey:       headerKey,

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
	// onRouteChanged, when set, is invoked after a committed endpoint write
	// that changes public routing. The site gateway normally runs in another
	// process, where the 1s route cache TTL is the durable convergence bound;
	// this hook exists for in-process embedders and tests.
	onRouteChanged func(fqdn string)
}

func (r *resourcesAPI) invalidateRoute(fqdn string) {
	if r.onRouteChanged != nil && fqdn != "" {
		r.onRouteChanged(fqdn)
	}
}

func registerResources(humaAPI huma.API, a *api) {
	res := &resourcesAPI{api: a, cfg: loadResourceSettings(), onRouteChanged: a.cfg.OnEndpointRouteChanged}
	registerEndpointOperations(humaAPI, res)
	registerWebrtcOperations(humaAPI, res)
}

func registerWebrtcOperations(humaAPI huma.API, res *resourcesAPI) {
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

// constraintViolation reports whether err is a PostgreSQL 23514 CHECK
// violation and returns the violated constraint name.
func constraintViolation(err error) (string, bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23514" {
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
//	HMAC-SHA1 = base64(HMAC-SHA1(TURN_SECRET, username))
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

// renderFrpcToml is the one-shot frpc configuration shown on creation/rotation.
// It carries the endpoint token in metadatas.channelToken and must never be
// persisted or logged. The metadata key names and the `tunnel-<id>` proxy name
// are the frps plugin contract (Wave 1b keeps them while switching to
// endpoints), so they are intentionally not renamed here.
func renderFrpcToml(serverAddr string, serverPort int, tls bool, endpointID, proxyName, label, token, targetHost string, targetPort int) string {
	tlsValue := "false"
	if tls {
		tlsValue = "true"
	}
	return strings.Join([]string{
		"# FDE2E 接入点 frpc 配置（令牌仅本次显示，请妥善保存）",
		"serverAddr = " + tomlString(serverAddr),
		fmt.Sprintf("serverPort = %d", serverPort),
		"transport.tls.enable = " + tlsValue,
		"metadatas.channelId = " + tomlString(endpointID),
		"metadatas.channelToken = " + tomlString(token),
		"",
		"[[proxies]]",
		"name = " + tomlString(proxyName),
		`type = "http"`,
		"localIP = " + tomlString(targetHost),
		fmt.Sprintf("localPort = %d", targetPort),
		"subdomain = " + tomlString(label),
		"",
	}, "\n")
}

func endpointProxyName(endpointID string) string { return "tunnel-" + endpointID }
