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
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/contact"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/oidc"
	"github.com/jixoai/fde2e-hive/server/internal/session"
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
	// ServiceSigningCustodyKey is the active AES-GCM key for signing custody.
	ServiceSigningCustodyKey string
	// ServiceSigningCustodyPreviousKeys are decryption-only keys retained while
	// migrating existing custody ciphertext after key rotation.
	ServiceSigningCustodyPreviousKeys []string
	// CookieSecure adds the Secure attribute. Local development over plain
	// http sets this false; every other environment must keep it true.
	CookieSecure bool
	// TrustProxy enables the last X-Forwarded-For segment as the client IP.
	// Only enable when the process is exclusively reachable through the
	// trusted OpenResty edge.
	TrustProxy bool

	// WebOrigins is the WEB_ORIGINS allowlist used by the CSRF origin guard.
	// Same-Host requests always pass, so production needs no entry.
	WebOrigins []string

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

	// OIDC is the OpenID Provider. nil keeps the /oauth and /.well-known
	// endpoints unregistered (an unconfigured Hive behaves exactly as before).
	OIDC *oidc.Provider

	// OIDCRateLimits configures the protocol endpoint budgets (zero = defaults
	// in oidc_ratelimit.go).
	OIDCRateLimits OIDCRateLimitConfig

	// ServiceCallbackHTTPClient overrides the outbound HTTP client used to deliver
	// asynchronous private-service job callbacks (tests).
	ServiceCallbackHTTPClient *http.Client
	// ServiceCallbackAllowPrivate permits loopback/private callback URLs and plain
	// http:// in local tests. Keep false in production so netguard blocks SSRF.
	ServiceCallbackAllowPrivate bool
	// ServiceCallbackBackoff overrides the retry schedule between failed callback
	// delivery attempts (tests).
	ServiceCallbackBackoff []time.Duration
}

// Server owns the net/http server and its handler graph.
type Server struct {
	srv               *http.Server
	privateServices   *serviceAPI
	maintenanceCtx    context.Context
	cancelMaintenance context.CancelFunc
	maintenanceStart  sync.Once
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

	// Mail admin write budgets (change feat-hive-mail-hardening task 1.3):
	// mailbox/alias creation per admin+IP and password resets per admin+IP.
	mailAdminWriteLimiter *oidcRateLimiter
	mailAdminResetLimiter *oidcRateLimiter

	// oidc is the OpenID Provider (nil when not configured). oidcLimiters holds
	// the protocol endpoint budgets (authorize/token/consent).
	oidc         *oidc.Provider
	oidcLimiters *oidcRateLimiters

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

	// Private service state-changing requests are bounded per account/device.
	serviceJobLimiter   *oidcRateLimiter
	serviceFetchLimiter *oidcRateLimiter
	privateServices     *serviceAPI
}

// New builds the HTTP server. A nil pool is only acceptable for OpenAPI
// generation (handlers are never invoked); tests and serve always pass one.
func New(cfg Config, pool *pgxpool.Pool, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	handler, deps := newHandler(cfg, pool, logger)
	maintenanceCtx, cancelMaintenance := context.WithCancel(context.Background())
	return &Server{
		srv: &http.Server{
			Addr:              cfg.Addr,
			Handler:           handler,
			ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		},
		privateServices:   deps.privateServices,
		maintenanceCtx:    maintenanceCtx,
		cancelMaintenance: cancelMaintenance,
	}
}

// NewHandler builds the router graph. It is exported for httptest-based
// integration tests.
func NewHandler(cfg Config, pool *pgxpool.Pool, logger *slog.Logger) http.Handler {
	handler, _ := newHandler(cfg, pool, logger)
	return handler
}

func newHandler(cfg Config, pool *pgxpool.Pool, logger *slog.Logger) (http.Handler, *api) {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 168 * time.Hour
	}
	if cfg.MailDomain == "" {
		cfg.MailDomain = "fde2e.com"
	}
	webmailSvc := cfg.Webmail
	if webmailSvc == nil && cfg.Mail != nil && cfg.Mail.Enabled() {
		webmailSvc = webmail.New(pool, cfg.Mail, logger)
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
		passwordVerify: make(chan struct{}, 1),
		mailDomain:     cfg.MailDomain,
		systemMailer:   cfg.SystemMailer,
		oidc:           cfg.OIDC,
	}
	a.contactSubmitLimiter = newContactSubmitLimiter()
	a.serviceJobLimiter = newOIDCRateLimiter(60, 10)
	a.serviceFetchLimiter = newOIDCRateLimiter(120, 20)
	a.mailAdminWriteLimiter, a.mailAdminResetLimiter = newMailAdminRateLimiters()
	if cfg.OIDC != nil {
		a.oidcLimiters = newOIDCRateLimiters(cfg.OIDCRateLimits)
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
	router.Use(originGuard(cfg.WebOrigins, cfg.TrustProxy))
	// Skill names are category trees (a/b/c); fold raw multi-segment names into
	// one encoded segment before the fail-closed session gate sees the path.
	router.Use(canonicalizeAppSkillPaths)
	router.Use(a.sessionMiddleware)
	router.Use(mustChangeGate)
	// Webmail upload must bypass huma's body buffering (50 MB attachments are
	// streamed to JMAP); the account-id guard rejects client-selected accounts
	// on every webmail route.
	router.Use(a.webmailAccountParamGuard)
	router.Use(a.webmailUploadMiddleware)

	// Protocol endpoints live outside /api/* and are intentionally not huma
	// operations (no CLI projection). They must be mounted before huma's
	// catch-all registrations.
	a.mountOIDCRoutes(router)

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
	apierr.ApplyOpenAPIEnum(humaAPI.OpenAPI())

	return router, a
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
		sessions: session.NewManager(nil, session.Config{}),
		logger:   slog.Default(),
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
	s.maintenanceStart.Do(func() {
		if s.privateServices != nil {
			go s.privateServices.runMaintenance(s.maintenanceCtx)
			go s.privateServices.runCallbackDispatcher(s.maintenanceCtx)
		}
	})
	if err := s.srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		if s.cancelMaintenance != nil {
			s.cancelMaintenance()
		}
		return err
	}
	if s.cancelMaintenance != nil {
		s.cancelMaintenance()
	}
	return nil
}

// Handler returns the configured root HTTP handler (useful with httptest).
func (s *Server) Handler() http.Handler {
	return s.srv.Handler
}

// DispatchServiceCallbacksOnce claims and delivers due asynchronous private
// service callbacks once. Exported for deterministic integration tests.
func (s *Server) DispatchServiceCallbacksOnce(ctx context.Context) int {
	if s.privateServices == nil {
		return 0
	}
	return s.privateServices.dispatchPendingCallbacks(ctx)
}

// Shutdown gracefully stops the server.
func (s *Server) Shutdown(ctx context.Context) error {
	if s.cancelMaintenance != nil {
		s.cancelMaintenance()
	}
	return s.srv.Shutdown(ctx)
}
