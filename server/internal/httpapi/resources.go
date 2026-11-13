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
	defaultTurnUserQuota    = 12

	// TCP 隧道端口段（frps allowPorts 同源；未获防火墙批准前不发布宿主端口）。
	defaultTunnelTCPPortMin = 20000
	defaultTunnelTCPPortMax = 20999

	// turnLongCredentialExpiryUnix is 2100-01-01T00:00:00Z. Long-lived TURN
	// credentials embed this expiry in the REST username; allocations remain
	// bounded by RFC 5766 (the client refreshes every <=1h).
	turnLongCredentialExpiryUnix int64 = 4102444800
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
	// TCP tunnel port allocation (frps allowPorts). TCP is advertised only when
	// the operator enabled it and the range is valid.
	TunnelTCPEnabled bool
	TunnelTCPPortMin int
	TunnelTCPPortMax int

	TurnSecret          string
	TurnHost            string
	TurnPort            int
	TurnSTUNURL         string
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

	tcpMin := envInt("TUNNEL_TCP_PORT_MIN", defaultTunnelTCPPortMin, 1024, 65_535)
	tcpMax := envInt("TUNNEL_TCP_PORT_MAX", defaultTunnelTCPPortMax, 1024, 65_535)
	if tcpMax < tcpMin {
		tcpMin, tcpMax = defaultTunnelTCPPortMin, defaultTunnelTCPPortMax
	}

	// TURN_TTL_SECONDS is a legacy compatibility override. Absent/zero means
	// the product default: long-lived credentials (username expiry 2100-01-01).
	turnTTL := 0
	if raw := strings.TrimSpace(os.Getenv("TURN_TTL_SECONDS")); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value >= 300 && value <= 86_400 {
			turnTTL = value
		}
	}

	turnHost := envString("TURN_HOST", defaultTurnHost)
	turnPort := envInt("TURN_PORT", defaultTurnPort, 1, 65_535)
	// Pion's TURN listener also answers STUN Binding requests on the same
	// socket; a separate 3478 default would point at a port nobody listens on.
	stunURL := envString("TURN_STUN_URL", fmt.Sprintf("stun:%s:%d", turnHost, turnPort))

	return resourceSettings{
		SiteDomain:      siteDomain,
		MaxTargetLength: envInt("TARGET_MAX_LENGTH", defaultMaxTargetLength, 1, 4096),
		HeaderKey:       headerKey,

		TunnelFrpsServerAddr:    envString("TUNNEL_FRPS_SERVER_ADDR", defaultFrpsServerAddr),
		TunnelFrpsServerPort:    envInt("TUNNEL_FRPS_SERVER_PORT", defaultFrpsServerPort, 1, 65_535),
		TunnelFrpsTLS:           envBool("TUNNEL_FRPS_TLS", true),
		TunnelDefaultTargetHost: envString("TUNNEL_DEFAULT_TARGET_HOST", defaultTunnelTargetHost),
		TunnelDefaultTargetPort: envInt("TUNNEL_DEFAULT_TARGET_PORT", defaultTunnelTargetPort, 1, 65_535),
		// TCP tunnels are wired end-to-end but stay dark until the host port
		// range is published and allowed through the cloud firewall; enabling
		// the flag without that ops step would advertise a broken protocol.
		TunnelTCPEnabled: envBool("TUNNEL_TCP_ENABLED", false),
		TunnelTCPPortMin: tcpMin,
		TunnelTCPPortMax: tcpMax,

		TurnSecret:          envString("TURN_SECRET", ""),
		TurnHost:            turnHost,
		TurnPort:            turnPort,
		TurnSTUNURL:         stunURL,
		TurnTTLSeconds:      turnTTL,
		TurnDailyLimit:      userQuota,
		TurnConcurrentLimit: envInt("TURN_DEFAULT_CONCURRENT_LIMIT", userQuota, 0, 10_000),
	}
}

// tunnelProtocols is the advertised tunnel protocol set. TCP is omitted when
// the operator disabled it (no frps allowPorts / firewall yet).
func (s resourceSettings) tunnelProtocols() []string {
	if s.TunnelTCPEnabled {
		return []string{"http", "tcp"}
	}
	return []string{"http"}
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
		Summary:     "领取 TURN 长期凭证",
		Description: "为当前登录账号签发长时间有效的 TURN 凭据（默认到 2100 年；只签自己），" +
			"返回 STUN+TURN、有效期、带宽与配额快照；凭据持久化在 turn_credentials（只存密码哈希），" +
			"明码只在本次响应出现。消耗 24h 签发计数；分配并发由数据面执行。",
		Tags:   []string{"resources", "webrtc"},
		Errors: []int{401, 403, 429, 500, 503},
	}, res.webrtcIce)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webrtc-credentials-revoke",
		Method:      http.MethodPost,
		Path:        "/api/webrtc/credentials/revoke",
		Summary:     "吊销当前账号的 TURN 凭据",
		Description: "吊销当前账号所有未失效的 TURN 凭据；数据面在下一次巡检内断开存量 allocation，" +
			"新 Allocate 被拒。下一次领取会生成新凭据。",
		Tags:   []string{"resources", "webrtc"},
		Errors: []int{401, 403, 500, 503},
	}, res.webrtcRevokeCredentials)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "webrtc-usage",
		Method:      http.MethodGet,
		Path:        "/api/webrtc/usage",
		Summary:     "TURN 配额与带宽用量（只读）",
		Description: "只读返回日签发额度、当前有效凭据、TURN 预留带宽与账号带宽分配概览；不签发凭证、不消耗配额。",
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

// renderFrpcToml renders the frpc configuration for a tunnel endpoint. It is
// returned on creation and rotation and can be re-fetched at any time from
// GET /api/endpoints/{id}/credentials (2026-11-13: the token is sealed at rest
// and revealable, so the document is no longer one-shot). It still must never
// be persisted or logged. The metadata key names and the `tunnel-<id>` proxy
// name are the frps plugin contract, so they are intentionally not renamed.
//
// subdomain is the endpoint's public host label (`<label>-<username>`), exactly
// the key frps routes and the site gateway resolves.
func renderFrpcToml(serverAddr string, serverPort int, tls bool, endpointID, proxyName, subdomain, token, targetHost string, targetPort int, protocol string, remotePort int) string {
	tlsValue := "false"
	if tls {
		tlsValue = "true"
	}
	proxyType := "http"
	proxyLines := []string{
		"localIP = " + tomlString(targetHost),
		fmt.Sprintf("localPort = %d", targetPort),
		"subdomain = " + tomlString(subdomain),
	}
	if protocol == "tcp" {
		proxyType = "tcp"
		proxyLines = []string{
			"localIP = " + tomlString(targetHost),
			fmt.Sprintf("localPort = %d", targetPort),
			fmt.Sprintf("remotePort = %d", remotePort),
		}
	}
	lines := []string{
		"# FDE2E 接入点配置（客户端：FRPC；令牌可在控制台详情页重新查看）",
		"serverAddr = " + tomlString(serverAddr),
		fmt.Sprintf("serverPort = %d", serverPort),
		"transport.tls.enable = " + tlsValue,
		// Explicit heartbeat is required because frpc disables the application
		// heartbeat when TCP mux is on (the default). The frps Ping plugin hook
		// uses this heartbeat to drop a revoked/expired client's control
		// connection within one interval (10s).
		"transport.heartbeatInterval = 10",
		"transport.heartbeatTimeout = 60",
		"metadatas.channelId = " + tomlString(endpointID),
		"metadatas.channelToken = " + tomlString(token),
		"",
		"[[proxies]]",
		"name = " + tomlString(proxyName),
		"type = " + tomlString(proxyType),
	}
	lines = append(lines, proxyLines...)
	lines = append(lines, "")
	return strings.Join(lines, "\n")
}

func endpointProxyName(endpointID string) string { return "tunnel-" + endpointID }
