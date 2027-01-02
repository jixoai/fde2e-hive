// Package httpapi wires the HTTP surface: huma operations over chi, the opaque
// cookie session middleware, and the BFF endpoints (login/me/logout/overview).
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/cloud"
	"github.com/jixoai/fde2e-hive/server/internal/contact"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/dns"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/oidc"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
	"github.com/jixoai/fde2e-hive/server/internal/session"
	"github.com/jixoai/fde2e-hive/server/internal/sms"
	"github.com/jixoai/fde2e-hive/server/internal/systemmail"
	"github.com/jixoai/fde2e-hive/server/internal/webmail"
)

// SpecVersion is the contract version published in the OpenAPI document. It is
// intentionally independent of the build version so `hive spec check` is
// reproducible across builds.
const SpecVersion = "0.1.0"

// Config describes the listener and the session transport policy.
type Config struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	Version           string

	// SessionTTL is the absolute session lifetime (SESSION_TTL_HOURS).
	SessionTTL time.Duration
	// AuthSecret keys the email-code HMAC (AUTH_SECRET). Email codes are
	// unrecoverable without it, so it never appears in logs or responses.
	AuthSecret string
	// AdminUsername is HIVE_ADMIN_USERNAME: the preferred default mentor for
	// newly created AI employees (falls back to the earliest active internal
	// human admin when unset or not matching).
	AdminUsername string
	// CookieSecure adds the Secure attribute. Local development over plain
	// http sets this false; every other environment must keep it true.
	CookieSecure bool
	// SMSAllowLoopback permits plain-http / loopback SMS provider endpoints.
	// Set only when HIVE_ENV=development (local stubs); production rejects them.
	SMSAllowLoopback bool
	// AliyunSTSEndpoint overrides the STS endpoint used for RAM account
	// credential validation (tests point it at an httptest stub). Empty uses
	// the public https://sts.aliyuncs.com/ endpoint.
	AliyunSTSEndpoint string
	// TrustProxy enables the last X-Forwarded-For segment as the client IP.
	// Only enable when the process is exclusively reachable through the
	// trusted OpenResty edge.
	TrustProxy bool

	// WebOrigins is the WEB_ORIGINS allowlist used by the CSRF origin guard.
	// Same-Host requests always pass, so production needs no entry.
	WebOrigins []string

	// ChatClientOrigins is the allowlist for anonymous GET /api/chat/public-config
	// CORS (chat.fde2e.com and preview origins). Empty uses chatDefaultOrigins.
	ChatClientOrigins []string

	// OnEndpointRouteChanged is an optional in-process hook fired after an
	// endpoint write that changes public routing (create/update/revoke/release/
	// rotate). The site gateway is normally a separate process, where the 1s
	// route cache TTL is the convergence bound; this lets embedded gateways
	// invalidate immediately. It must not block.
	OnEndpointRouteChanged func(fqdn string)

	// Mail is the work-mail control plane. nil (or a disabled service) makes
	// the mail APIs return a readable 503 without affecting the rest of Hive.
	Mail *mail.Service

	// MailDomain is the domain used for username@domain identities and email
	// validation (MAIL_DOMAIN, default fde2e.com).
	MailDomain string

	// SystemMailer delivers login codes and password resets. nil means the
	// endpoints keep their anti-enumeration 202 response but no mail is sent.
	SystemMailer systemmail.Mailer

	// Webmail optionally injects the Webmail BFF service (tests). When nil and
	// Mail is enabled, NewHandler builds it from the mail configuration.
	Webmail *webmail.Service

	// Contact is the contact-hub service (form submissions, subscriptions,
	// contact@ worker). nil or a disabled service makes the contact APIs return
	// a readable 503 without affecting the rest of Hive.
	Contact *contact.Service

	// HiveOrigin is HIVE_ORIGIN (default https://hive.fde2e.com): the only
	// origin the accounts SSO redirectTo allowlist accepts.
	HiveOrigin string

	// OIDC is the OpenID Provider. nil keeps the /oauth and /.well-known
	// endpoints unregistered (an unconfigured Hive behaves exactly as before).
	OIDC *oidc.Provider

	// Magpie queries Magpie usage for Token API. nil falls back to
	// MAGPIE_WEB_URL / MAGPIE_WEB_KEY from the process environment (tests
	// inject a fake client here).
	Magpie *magpie.Client

	// PayPublicURL is HIVE_PAY_PUBLIC_URL (default https://pay.fde2e.com):
	// the public PAY gateway origin used by chat recharge orders to build the
	// checkout link handed to the chat client.
	PayPublicURL string

	// TokenAPIUsagePushInterval is how often a WebSocket usage subscription
	// refreshes Magpie data (default 5s; tests shorten it).
	TokenAPIUsagePushInterval time.Duration

	// OIDCRateLimits configures the protocol endpoint budgets (zero = defaults
	// in oidc_ratelimit.go).
	OIDCRateLimits OIDCRateLimitConfig

	// CommRelayRateLimitPerMinute / CommRelayRateLimitBurst configure the
	// WebSocket relay per-sender budget. Zero uses the production defaults
	// (600/min, burst 60).
	CommRelayRateLimitPerMinute int
	CommRelayRateLimitBurst     int

	// HostGatewaySuffix is HOST_GATEWAY_SUFFIX (default .user.chat.fde2e.com):
	// Host suffix that routes to the user-subdomain host gateway.
	HostGatewaySuffix string

	// HostGatewayTimeout overrides the host-request wait (default 10s; tests
	// shorten it).
	HostGatewayTimeout time.Duration

	// CommIntentTTL overrides the in-memory pending transfer TTL (default
	// 10 minutes; tests shorten it to exercise expiry).
	CommIntentTTL time.Duration

	// CommHelloTimeout overrides the WebSocket hello handshake deadline
	// (default 10s; tests shorten it).
	CommHelloTimeout time.Duration

	// CommChannelHeartbeat overrides the SSE keep-alive interval (default
	// 15s; tests shorten it).
	CommChannelHeartbeat time.Duration

	// CommBodyTimeout overrides the WebSocket message-body read timeout
	// (default 60s; tests shorten it). The wait for a message header is
	// intentionally unbounded so idle connections stay open.
	CommBodyTimeout time.Duration

	// CommHostRespRateLimitPerMinute / CommHostRespRateLimitBurst configure
	// the per-account host.response budget (zero uses production defaults
	// 600/min, burst 120).
	CommHostRespRateLimitPerMinute int
	CommHostRespRateLimitBurst     int

	// PointsAuditTestHook is a test-only audit failure injection point
	// (nil in production). When non-nil, points.transfer audit writes call
	// the hook with the event type and return its error instead of writing.
	PointsAuditTestHook func(ctx context.Context, eventType, intentID string) error

	// CenterOrigin is CENTER_ORIGIN (default https://center.fde2e.com): the
	// static FDE2E 应用中心 root read by the center admin BFF.
	CenterOrigin string
	// CenterPublishDir is CENTER_PUBLISH_DIR (optional; empty = read-only
	// center management). Existing directory mounted from the center site root
	// that the publish adapter writes the additive public-info/icon bundle to.
	CenterPublishDir string
	// CenterIconProcessHook is a test-only hook invoked while the capacity-1
	// icon gate is held (nil in production). Tests use it to prove a concurrent
	// second upload answers 429.
	CenterIconProcessHook func(ctx context.Context) error
	// CenterIconGateTimeout overrides how long an upload waits for the
	// capacity-1 icon gate before answering 429 (default 2s; tests shorten it).
	CenterIconGateTimeout time.Duration

	// WebAuthN configures the Relying Party for Passkeys. WebAuthNRPID empty
	// (or an unusable config, or an empty AuthSecret) disables the passkey
	// endpoints (readable 503 E_UNAVAILABLE).
	WebAuthNRPID        string
	WebAuthNRPOrigins   []string
	WebAuthNDisplayName string

	// TestFixtures configures the Shift-Left test fixture harness
	// (change feat-test-fixture-harness). Zero value keeps every
	// /api/admin/test-fixtures/* endpoint at 404 E_NOT_FOUND.
	TestFixtures TestFixturesConfig

	// UCloud configures the UCloud cloud-resource provider (change
	// feat-cloud-resource-ucloud). Empty credentials keep the provider
	// disabled: /api/cloud/providers reports configured=false and the
	// instances endpoint answers 503 with configuration guidance.
	UCloud cloud.UCloudConfig

	// CloudProviders overrides the provider registry (tests inject fakes or
	// an httptest-backed UCloud provider). Empty builds the UCloud provider
	// from UCloud.
	CloudProviders []cloud.Provider
}

// Server owns the net/http server and its handler graph.
type Server struct {
	srv       *http.Server
	payEvents *payEventHub
	api       *api
}

// api bundles the dependencies shared by the huma handlers.
type api struct {
	cfg      Config
	pool     *pgxpool.Pool
	queries  *sqlcgen.Queries
	sessions *session.Manager
	logger   *slog.Logger
	mail     *mail.Service
	webmail  *webmail.Service
	contact  *contact.Service
	sms      *sms.Store
	dns      *dns.Store
	// pay is the PAY domain store (nil when AUTH_SECRET is unset, e.g. spec
	// emission; PAY control-plane handlers then answer 503 pay_not_configured).
	pay *payStore
	// recharge is the in-process WebSocket hub for chat recharge queue state.
	recharge *rechargeWSHub
	// rechargeMu serialises chat recharge create/cancel per account in-process.
	rechargeMu keyedMutex

	// smsProviderFactory is a test hook replacing sms.New for upstream
	// signature/template selector operations (nil in production).
	smsProviderFactory func(name string) (sms.Provider, error)

	// mailDomain backs username@domain email identities; systemMailer is nil
	// when system mail delivery is not configured.
	mailDomain   string
	systemMailer systemmail.Mailer

	// passwordVerify is the single argon2 gate shared by every request path
	// that hashes or verifies a password (login, registration, self-service
	// and email-code password changes, admin create/reset, sub-account
	// creation, mail self-reset): each argon2 call is ~19 MiB and the API
	// container is capped at 48 MiB. Capacity 1; waits are bounded in
	// acquirePasswordVerify.
	passwordVerify chan struct{}

	// hashPasswordFn / verifyPasswordFn replace auth.HashPassword /
	// auth.VerifyPassword when set. Both run inside the acquired slot; tests
	// inject wrappers to observe in-flight argon2 work or to pin a busy
	// second verification. Production leaves both nil.
	hashPasswordFn   func(string) (string, error)
	verifyPasswordFn func(password, encoded string) (bool, error)

	// persistMagpieUsageCacheFn replaces persistMagpieUsageCache when set;
	// tests inject a failing writer to prove write-path cache failures roll
	// back the gateway and map to an internal error. Production leaves it nil.
	persistMagpieUsageCacheFn func(context.Context, *sqlcgen.Queries, string, string, int, bool) error

	// Mail admin write budgets (change feat-hive-mail-hardening task 1.3):
	// mailbox/alias creation per admin+IP and password resets per admin+IP.
	mailAdminWriteLimiter *oidcRateLimiter
	mailAdminResetLimiter *oidcRateLimiter

	// oidc is the OpenID Provider (nil when not configured). oidcLimiters holds
	// the protocol endpoint budgets (authorize/token/consent).
	oidc         *oidc.Provider
	oidcLimiters *oidcRateLimiters
	// webauthn is the Relying Party for Passkeys (nil when WebAuthNRPID is
	// empty; the endpoints then answer a readable 503 E_UNAVAILABLE).
	webauthn *webauthn.WebAuthn
	// webauthnCeremonyCleanupMu guards webauthnCeremonyLastCleanup, the
	// opportunistic throttle for pruning expired WebAuthn ceremonies.
	webauthnCeremonyCleanupMu   sync.Mutex
	webauthnCeremonyLastCleanup time.Time

	// Webmail write budgets are per account so one mailbox cannot exhaust the
	// shared JMAP/upload worker pool (review P2).
	webmailSendLimiter   *oidcRateLimiter
	webmailDraftLimiter  *oidcRateLimiter
	webmailUploadLimiter *oidcRateLimiter
	webmailImageLimiter  *oidcRateLimiter
	webmailImageSem      chan struct{}

	// protected is derived from the registered operations after wiring, so a
	// new /api/* endpoint is session-gated by default.
	protected routePatterns

	// contactSubmitLimiter is the anonymous POST /api/contact budget
	// (20 requests/hour per IP).
	contactSubmitLimiter *oidcRateLimiter

	// webauthnLoginLimiter bounds anonymous Passkey login begin/finish per IP
	// (30/min, burst 10): ceremony rows are written per begin, so the budget
	// caps DB write amplification and challenge minting.
	webauthnLoginLimiter *oidcRateLimiter

	// ssoExchangeLimiter bounds anonymous POST /api/auth/sso/exchange per IP.
	ssoExchangeLimiter *oidcRateLimiter
	// tokenLoginLimiter bounds anonymous GET /api/auth/token/validate per IP
	// and per token display prefix bucket.
	tokenLoginLimiter *oidcRateLimiter
	// orgInviteLimiter bounds org invitation creation per account.
	orgInviteLimiter *oidcRateLimiter
	// avatarLimiter bounds avatar upload/removal per account (20/min, burst 10).
	avatarLimiter *oidcRateLimiter
	// centerIconGate is the capacity-1 gate serialising icon ladder derivation
	// (upload + publish re-derive): a single 1536px PNG derivation peaks at
	// ~20-30 MiB heap, so two concurrent runs would exceed the 48 MiB api
	// container cap. Occupied slot answers 429 E_RATE_LIMITED with Retry-After.
	centerIconGate chan struct{}
	// centerIconLimiter bounds center icon uploads per admin account
	// (10/min, burst 4).
	centerIconLimiter *oidcRateLimiter
	// centerPublishLimiter bounds center publish actions per admin account
	// (20/min, burst 8).
	centerPublishLimiter *oidcRateLimiter

	// chatExchangeLimiter bounds anonymous POST /api/chat/auth/oidc/exchange
	// per IP (30/min, burst 10). Every failure writes a chat.login.fail audit
	// row, so an unthrottled endpoint is a DB write amplifier.
	chatExchangeLimiter *oidcRateLimiter

	// tokenAPIHub tracks live Token API WebSocket sessions (online counts,
	// seat/config broadcasts, forced disconnects).
	tokenAPIHub *tokenAPIHub
	// tokenAPIUsageLimiter bounds Magpie usage queries per account/code.
	tokenAPIUsageLimiter *oidcRateLimiter
	// tokenAPIMagpieMu guards tokenAPIMagpieClients, the per-template Magpie
	// web clients keyed by origin + web key (never logged or exposed).
	tokenAPIMagpieMu      sync.Mutex
	tokenAPIMagpieClients map[string]*magpie.Client
	// tokenAPIWSLimiter bounds Token API WebSocket handshakes per client IP.
	tokenAPIWSLimiter *oidcRateLimiter

	// commHub is the zero-storage in-memory WebSocket hub (relay, channel
	// pub/sub, host gateway request/response).
	commHub *commHub
	// commRelayLimiter bounds WS relay and channel.publish frames (WS + REST)
	// per sender account (per-minute, burst). nil in directly constructed
	// test api values.
	commRelayLimiter *oidcRateLimiter
	// commGateSlots / commGateSlotsLarge are the eagerly-initialized
	// process-wide capacity-1 gates for heavy relay/channel.publish and
	// large host.response handling respectively.
	commGateSlots      chan struct{}
	commGateSlotsLarge chan struct{}
	// commHostRespLimiter bounds host.response frames per host account
	// (separate from relay/channel.publish so page resources cannot starve it).
	commHostRespLimiter *oidcRateLimiter
	// pointsIntents is the in-memory pending transfer store (one per sender,
	// 10-minute TTL, lost on process restart).
	pointsIntents *pointsIntentStore
	// pointsRefreshMu guards pointsRefreshAt, the per-account time of the last
	// on-demand usage refresh (2s throttle for
	// POST /api/chat/points/refresh).
	pointsRefreshMu sync.Mutex
	pointsRefreshAt map[string]time.Time
	// pointsRefreshLock serialises the whole refresh (throttle check + upstream
	// call + cache write) per account so concurrent callers cannot both hit
	// Magpie inside one throttle window.
	pointsRefreshLock keyedMutex
	// pointsRefreshNow is a test clock override for the refresh throttle
	// (nil = time.Now in production).
	pointsRefreshNow func() time.Time
	// pointsAuditHook is a test-only audit failure injection point (nil in
	// production). When set, pointsAudit calls it instead of audit.Insert.
	pointsAuditHook func(ctx context.Context, eventType, intentID string) error
	// payEvents is the shared LISTEN hub for /api/pay/events/stream (one DB
	// connection per API process, fanned out to all browser streams).
	payEvents *payEventHub

	// clouds is the cloud-resource provider registry (V1: UCloud) and
	// cloudCache the 60s per-provider inventory cache.
	clouds     *cloudProviders
	cloudCache *cloudCache
}

// New builds the HTTP server. A nil pool is only acceptable for OpenAPI
// generation (handlers are never invoked); tests and serve always pass one.
func New(cfg Config, pool *pgxpool.Pool, logger *slog.Logger) *Server {
	handler, payEvents, apiRef := newHandler(cfg, pool, logger)
	return &Server{
		srv: &http.Server{
			Addr:              cfg.Addr,
			Handler:           handler,
			ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		},
		payEvents: payEvents,
		api:       apiRef,
	}
}

// NewHandler builds the router graph. It is exported for httptest-based
// integration tests.
func NewHandler(cfg Config, pool *pgxpool.Pool, logger *slog.Logger) http.Handler {
	handler, _, _ := newHandler(cfg, pool, logger)
	return handler
}

// SyncMagpieUsage runs one usage/quota refresh round across enabled Magpie
// services (the same routine the serve process runs at startup and on its
// interval). Exposed on Server so serve can own the lifecycle.
func (s *Server) SyncMagpieUsage(ctx context.Context) (synced int, healed int) {
	if s == nil || s.api == nil {
		return 0, 0
	}
	return s.api.SyncMagpieUsage(ctx)
}

// newHandler also returns the PAY event hub so Server.Shutdown can stop its
// LISTEN connection and terminate open SSE streams, and the internal api for
// server-owned background loops.
func newHandler(cfg Config, pool *pgxpool.Pool, logger *slog.Logger) (http.Handler, *payEventHub, *api) {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 168 * time.Hour
	}
	if cfg.MailDomain == "" {
		cfg.MailDomain = "fde2e.com"
	}
	if cfg.Magpie == nil {
		cfg.Magpie = magpie.New(os.Getenv("MAGPIE_WEB_URL"), os.Getenv("MAGPIE_WEB_KEY"))
	}
	webmailSvc := cfg.Webmail
	if webmailSvc == nil && cfg.Mail != nil && cfg.Mail.Enabled() {
		webmailSvc = webmail.New(pool, cfg.Mail, logger)
	}
	var payDomain *pay.Store
	if pool != nil && cfg.AuthSecret != "" {
		if store, err := pay.NewStore(pool, cfg.AuthSecret); err == nil {
			store.AllowLocalhostCallbacks = cfg.SMSAllowLoopback
			payDomain = store
		} else {
			logger.Warn("pay store initialization failed; PAY APIs answer 503", "error", err)
		}
	}
	a := &api{
		cfg:            cfg,
		pool:           pool,
		queries:        sqlcgen.New(pool),
		sessions:       session.NewManager(pool, session.Config{TTL: cfg.SessionTTL, Secure: cfg.CookieSecure}),
		logger:         logger,
		mail:           cfg.Mail,
		webmail:        webmailSvc,
		contact:        cfg.Contact,
		sms:            sms.NewStore(pool),
		dns:            dns.NewStore(pool),
		pay:            payDomain,
		passwordVerify: make(chan struct{}, 1),
		centerIconGate: make(chan struct{}, 1),
		mailDomain:     cfg.MailDomain,
		systemMailer:   cfg.SystemMailer,
		oidc:           cfg.OIDC,
		// Eager gate initialization: concurrent first requests must never
		// race on lazy channel creation (P2-N1/P2-N18).
		commGateSlots:      make(chan struct{}, 1),
		commGateSlotsLarge: make(chan struct{}, 1),
	}
	a.tokenAPIHub = newTokenAPIHub()
	a.payEvents = newPayEventHub()
	a.commHub = newCommHub()
	a.pointsIntents = newPointsIntentStore()
	a.pointsAuditHook = cfg.PointsAuditTestHook
	a.clouds = buildCloudProviders(cfg)
	a.cloudCache = &cloudCache{entries: map[string]cloudCacheEntry{}, ttl: cloudDefaultCacheTTL}
	relayPerMinute, relayBurst := cfg.CommRelayRateLimitPerMinute, cfg.CommRelayRateLimitBurst
	a.recharge = newRechargeWSHub()
	if relayPerMinute <= 0 {
		relayPerMinute = commMaxRatePerMinute
	}
	if relayBurst <= 0 {
		relayBurst = commMaxRateBurst
	}
	a.commRelayLimiter = newOIDCRateLimiter(relayPerMinute, relayBurst)
	hostRespPerMinute, hostRespBurst := cfg.CommHostRespRateLimitPerMinute, cfg.CommHostRespRateLimitBurst
	if hostRespPerMinute <= 0 {
		hostRespPerMinute = commHostRespRatePerMinute
	}
	if hostRespBurst <= 0 {
		hostRespBurst = commHostRespRateBurst
	}
	a.commHostRespLimiter = newOIDCRateLimiter(hostRespPerMinute, hostRespBurst)
	a.tokenAPIUsageLimiter = newOIDCRateLimiter(120, 20)
	a.tokenAPIMagpieClients = map[string]*magpie.Client{}
	a.tokenAPIWSLimiter = newOIDCRateLimiter(600, 60)
	a.contactSubmitLimiter = newContactSubmitLimiter()
	a.webauthnLoginLimiter = newOIDCRateLimiter(30, 10)
	a.chatExchangeLimiter = newOIDCRateLimiter(30, 10)
	a.avatarLimiter = newOIDCRateLimiter(20, 10)
	// Center icon uploads are buttery heavy (600ms-1s CPU each): budget 20/min
	// burst 10, matching avatar; publish actions 30/min burst 10.
	a.centerIconLimiter = newOIDCRateLimiter(20, 10)
	a.centerPublishLimiter = newOIDCRateLimiter(30, 10)
	a.mailAdminWriteLimiter, a.mailAdminResetLimiter = newMailAdminRateLimiters()
	if cfg.OIDC != nil {
		a.oidcLimiters = newOIDCRateLimiters(cfg.OIDCRateLimits)
	}
	if cfg.WebAuthNRPID != "" {
		if cfg.AuthSecret == "" {
			// Fail closed: the ceremony sealing key derives from AUTH_SECRET;
			// an empty secret would make the AES key a public constant.
			logger.Error("webauthn relying party requires AUTH_SECRET; passkey endpoints disabled")
		} else {
			displayName := cfg.WebAuthNDisplayName
			if displayName == "" {
				displayName = "FDE2E Hive"
			}
			rp, rpErr := webauthn.New(&webauthn.Config{
				RPID:          cfg.WebAuthNRPID,
				RPDisplayName: displayName,
				RPOrigins:     cfg.WebAuthNRPOrigins,
			})
			if rpErr != nil {
				logger.Error("webauthn relying party configuration invalid; passkey endpoints disabled", "error", rpErr)
			} else {
				a.webauthn = rp
			}
		}
	}
	if webmailSvc != nil {
		// 30 sends/min (burst 10) and 20 uploads/min (burst 10) per account.
		// These are abuse ceilings, not product quotas: the mailbox quota and
		// nginx body limit still bound each individual request.
		a.webmailSendLimiter = newOIDCRateLimiter(30, 10)
		a.webmailUploadLimiter = newOIDCRateLimiter(20, 10)
		// Autosave writes a new snapshot (JMAP content is immutable), so the
		// budget leaves room for a 2s debounce without letting a stuck client
		// hammer the engine.
		a.webmailDraftLimiter = newOIDCRateLimiter(60, 20)
		// Remote images are read-only but can be numerous; 120/min per account
		// keeps a mail with many trackers from becoming a proxy amplifier.
		a.webmailImageLimiter = newOIDCRateLimiter(120, 30)
		// Two concurrent 8 MiB images keep peak memory under the 48 MiB cap.
		a.webmailImageSem = make(chan struct{}, 2)
	}

	router := chi.NewMux()
	router.Use(middleware.RequestID)
	router.Use(middleware.Recoverer)
	router.Use(requestMetaMiddleware(cfg.TrustProxy))
	// Encoded slashes / dot segments are rejected before originGuard/session:
	// chi routes on RawPath while middlewares inspect decoded Path.
	router.Use(rejectUnsafeAPIPathsMiddleware)
	// Test fixture harness closed surface: when TEST_FIXTURES_ENABLED=false the
	// /api/admin/test-fixtures/* endpoints answer 404 E_NOT_FOUND for EVERY
	// caller (anonymous, non-admin, admin) BEFORE the session/audience gates so
	// the disabled surface is not an auth oracle (change feat-test-fixture-harness).
	router.Use(a.testFixturesGateMiddleware)
	// User-subdomain host gateway runs before originGuard/session: those
	// requests are anonymous public data-plane calls that never carry cookies
	// (forwarded headers strip cookie/authorization; responses never set
	// cookies), so they cannot be CSRF-driven even though chat origins POST
	// cross-origin to {username}.user.chat.fde2e.com.
	router.Use(a.hostGatewayMiddleware)
	router.Use(originGuard(cfg.WebOrigins, chatOriginsFor(cfg.ChatClientOrigins), cfg.TrustProxy))
	router.Use(a.chatCORSMiddleware)
	// Skill names are category trees (a/b/c); fold raw multi-segment names into
	// one encoded segment before the fail-closed session gate sees the path.
	router.Use(canonicalizeAppSkillPaths)
	router.Use(a.sessionMiddleware)
	router.Use(mustChangeGate)
	router.Use(a.chatAuthMiddleware)
	// Webmail upload must bypass huma's body buffering (50 MB attachments are
	// streamed to JMAP); the account-id guard rejects client-selected accounts
	// on every webmail route.
	router.Use(a.webmailAccountParamGuard)
	router.Use(a.webmailUploadMiddleware)

	// Protocol endpoints live outside /api/* and are intentionally not huma
	// operations (no CLI projection). They must be mounted before huma's
	// catch-all registrations.
	a.mountOIDCRoutes(router)

	// Token API WebSocket authenticates in its first frame; it is not a huma
	// operation and must be mounted before huma's catch-all registrations.
	router.HandleFunc("/api/token-api/ws", a.tokenAPIWebSocket)
	// Model manager WebSocket: revision-change notification for devices; same
	// mount-before-huma rule (not an OpenAPI operation).
	router.HandleFunc("/api/models/ws", a.modelsWebSocket)
	// Chat 前端公共运行时配置：匿名只读 + 来源白名单 CORS；不是 huma 操作，
	// 不进入会话门/OpenAPI（与 ws 路由同一 mount-before-huma 规则）。
	router.Get("/api/chat/public-config", a.chatPublicConfig)
	router.Options("/api/chat/public-config", a.chatPublicConfigPreflight)
	// Chat 积分充值 PAY 回调：匿名 + perpay:webhook:v1 验签，必须读取原始
	// 请求字节并返回逐字节精确的 ACK JSON（不经 huma 封装），因此走 raw 路由。
	router.Post("/api/chat/recharge/pay-webhook", a.chatRechargePayWebhook)
	// Chat 零存储通讯 WebSocket（hello 帧 Bearer 认证；不是 huma 操作，不进入
	// OpenAPI/会话门，同 token-api ws 的 mount-before-huma 规则）。
	router.HandleFunc("/api/chat/ws", a.chatWebSocket)
	// Chat 充值队列 WebSocket：首帧 hello 自带 chat Bearer 鉴权，不走 Hive cookie 会话；
	// 不是 huma 操作（OpenAPI 不可描述），mount-before-huma。
	router.Get("/api/chat/recharge/ws", a.chatRechargeWS)

	// huma derives the OpenAPI document from the real registrations, so the
	// committed spec cannot describe endpoints that do not exist.
	humaConfig := huma.DefaultConfig("FDE2E Hive API", SpecVersion)
	humaConfig.Info.Description = "FDE2E Hive control plane BFF (Go). Human-readable fields with a technical sub-object; unified errors."
	// Skip huma's schema-link create hook: it injects a "$schema" field into
	// every response body, but the health contracts are exactly {"ok":true|false}.
	humaConfig.CreateHooks = nil
	apierr.InstallHuma()
	humaAPI := humachi.New(router, humaConfig)

	registerHealth(humaAPI, pool, logger)
	registerAuth(humaAPI, a)
	registerOverview(humaAPI, a)
	// Per-domain slices self-register (see slices.go) so parallel work never
	// edits this file and the registration order stays deterministic.
	registerSlices(humaAPI, a)

	// CLI projection: stamp x-hive-* onto every operation (the CLI's generated
	// operation table reads these). Runtime stays tolerant so a metadata gap
	// cannot take the API down; `hive spec check` is the build gate.
	if err := applyCLIOperations(humaAPI.OpenAPI()); err != nil {
		logger.Error("CLI operation metadata incomplete", "error", err)
	}

	// Fail-closed session policy: every registered /api/* operation requires a
	// session unless it is explicitly public or optional. Deriving this from
	// huma (instead of a hand-kept list) keeps new endpoints safe by default
	// and leaves unknown paths on the router's 404.
	for path := range humaAPI.OpenAPI().Paths {
		if !strings.HasPrefix(path, "/api/") || publicAPIPaths[path] || optionalSessionPaths[path] {
			continue
		}
		a.protected = append(a.protected, path)
	}

	// Publish the error-code catalog (derived from apierr.AllCodes) on the
	// Error schema after every operation has contributed its error responses.
	apierr.DropChatConfigValidationError422(humaAPI.OpenAPI())
	apierr.ApplyOpenAPIEnum(humaAPI.OpenAPI())

	return router, a.payEvents, a
}

func registerHealth(humaAPI huma.API, pool *pgxpool.Pool, logger *slog.Logger) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "healthz",
		Method:      http.MethodGet,
		Path:        "/healthz",
		Summary:     "Process liveness",
		Tags:        []string{"health"},
	}, func(_ context.Context, _ *struct{}) (*healthOutput, error) {
		return &healthOutput{Status: http.StatusOK, Body: healthBody{OK: true}}, nil
	})

	huma.Register(humaAPI, huma.Operation{
		OperationID: "readyz",
		Method:      http.MethodGet,
		Path:        "/v1/healthz",
		Summary:     "Dependency readiness (database)",
		Tags:        []string{"health"},
	}, func(ctx context.Context, _ *struct{}) (*healthOutput, error) {
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := db.Ping(pingCtx, pool); err != nil {
			logger.Warn("readiness probe failed", "error", err)
			return &healthOutput{Status: http.StatusServiceUnavailable, Body: healthBody{OK: false}}, nil
		}
		return &healthOutput{Status: http.StatusOK, Body: healthBody{OK: true}}, nil
	})
}

// OpenAPIDocument renders the committed contract bytes (indented JSON plus a
// trailing newline). It is deterministic: huma is built from the same
// registrations used by serve, and encoding/json sorts map keys.
func OpenAPIDocument() ([]byte, error) {
	router := chi.NewMux()
	humaConfig := huma.DefaultConfig("FDE2E Hive API", SpecVersion)
	humaConfig.Info.Description = "FDE2E Hive control plane BFF (Go). Human-readable fields with a technical sub-object; unified errors."
	humaConfig.CreateHooks = nil
	apierr.InstallHuma()
	humaAPI := humachi.New(router, humaConfig)

	deps := &api{
		sessions:      session.NewManager(nil, session.Config{}),
		logger:        slog.Default(),
		commHub:       newCommHub(),
		pointsIntents: newPointsIntentStore(),
	}
	registerHealth(humaAPI, nil, deps.logger)
	registerAuth(humaAPI, deps)
	registerOverview(humaAPI, deps)
	// Slices contribute the business operations; without this the emitted
	// document would silently omit every endpoint added after D2.
	registerSlices(humaAPI, deps)
	if err := applyCLIOperations(humaAPI.OpenAPI()); err != nil {
		return nil, err
	}
	apierr.DropChatConfigValidationError422(humaAPI.OpenAPI())
	apierr.ApplyOpenAPIEnum(humaAPI.OpenAPI())

	return marshalDocument(humaAPI.OpenAPI())
}

func marshalDocument(doc *huma.OpenAPI) ([]byte, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	// Re-indent (encoding/json already sorts map keys, so the bytes are
	// deterministic) and keep a trailing newline for clean diffs.
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

type healthBody struct {
	OK bool `json:"ok"`
}

// healthOutput uses huma's conventional Status/Body fields. Status must be set
// on every return path: huma writes the field value directly, so a zero value
// becomes an invalid WriteHeader(0) panic.
type healthOutput struct {
	Status int
	Body   healthBody
}

// Start blocks until the server stops. A clean Shutdown is reported as nil.
func (s *Server) Start() error {
	if err := s.srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Shutdown gracefully stops the server.
func (s *Server) Shutdown(ctx context.Context) error {
	if s.api != nil && s.api.recharge != nil {
		s.api.recharge.shutdown()
	}
	if s.payEvents != nil {
		s.payEvents.shutdown()
	}
	return s.srv.Shutdown(ctx)
}

// Handler exposes the server's root handler (tests that need both HTTP and
// server-owned sweeps).
func (s *Server) Handler() http.Handler {
	if s == nil || s.srv == nil {
		return nil
	}
	return s.srv.Handler
}

// RunRechargeQueueSweeper runs the chat recharge queue maintenance loop on
// the serve process (default 1s; tests call RunRechargeQueueSweep directly).
func (s *Server) RunRechargeQueueSweeper(ctx context.Context) {
	if s == nil || s.api == nil || s.api.pay == nil {
		return
	}
	s.api.StartRechargeSweeper(ctx)
}

// RunRechargeQueueSweepOnce runs one queue maintenance round (used by tests
// and operations that need a synchronous catch-up).
func (s *Server) RunRechargeQueueSweepOnce(ctx context.Context, now time.Time) {
	if s == nil || s.api == nil {
		return
	}
	s.api.RunRechargeQueueSweep(ctx, now)
}
