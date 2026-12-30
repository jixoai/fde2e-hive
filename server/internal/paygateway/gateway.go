// Package paygateway is the independent Hive PAY protocol gateway
// (pay.fde2e.com, `hive serve pay`): native API v1, EasyPay V1/V2, the public
// checkout page and its state/QR endpoints, plus health probes.
//
// The gateway builds its own minimal chi router and middleware stack. It MUST
// NOT share the Hive control plane's session/origin/capability middleware and
// MUST NOT register any control-plane path (/api/pay/*, /api/admin/*, /admin).
package paygateway

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

// Config configures the pay gateway process. Zero values select the production
// defaults; tests override the clock and rate limits to make 429 deterministic.
type Config struct {
	// PublicURL is the public gateway origin used to build checkout links
	// (e.g. https://pay.fde2e.com). Required.
	PublicURL string
	// AllowLocalhostCallbacks permits http/localhost notification/return URLs
	// (development only). It also enables the store flag of the same name.
	AllowLocalhostCallbacks bool
	// TrustProxy reads the last X-Forwarded-For segment as the client IP for
	// per-IP checkout rate limiting (only behind the trusted OpenResty edge).
	TrustProxy bool

	// Now overrides the clock (tests). Defaults to time.Now.
	Now func() time.Time

	// APIRequestsPerSecond / APIBurst bound native API + EasyPay traffic per
	// appid (default 60 req/s, burst 30).
	APIRequestsPerSecond float64
	APIBurst             int
	// PublicRequestsPerSecond / PublicBurst bound public checkout traffic per
	// IP (default 20 req/s, burst 120).
	PublicRequestsPerSecond float64
	PublicBurst             int
}

const (
	defaultAPIRPS       = 60
	defaultAPIBurst     = 30
	defaultPublicRPS    = 20
	defaultPublicBurst  = 120
	maxNativeBodyBytes  = 16 * 1024
	checkoutTokenMinLen = 43
	maxCheckoutTokenLen = 128
)

// Gateway owns the gateway router and its dependencies.
type Gateway struct {
	cfg        Config
	store      *pay.Store
	logger     *slog.Logger
	now        func() time.Time
	publicBase string
	apiLimiter *tokenBucketLimiter
	ipLimiter  *tokenBucketLimiter
}

// New builds the gateway HTTP handler. It validates the public URL and wires
// the minimal isolated router.
func New(cfg Config, store *pay.Store, logger *slog.Logger) (http.Handler, error) {
	g, err := NewGateway(cfg, store, logger)
	if err != nil {
		return nil, err
	}
	return g.Router(), nil
}

// NewGateway is New without the router wrapper (exported for tests that need
// the concrete gateway).
func NewGateway(cfg Config, store *pay.Store, logger *slog.Logger) (*Gateway, error) {
	if store == nil {
		return nil, errInvalidConfig("paygateway: store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	publicURL, err := normalizePublicURL(cfg.PublicURL)
	if err != nil {
		return nil, err
	}
	if cfg.AllowLocalhostCallbacks {
		store.AllowLocalhostCallbacks = true
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	apiRPS := cfg.APIRequestsPerSecond
	if apiRPS <= 0 {
		apiRPS = defaultAPIRPS
	}
	apiBurst := cfg.APIBurst
	if apiBurst <= 0 {
		apiBurst = defaultAPIBurst
	}
	publicRPS := cfg.PublicRequestsPerSecond
	if publicRPS <= 0 {
		publicRPS = defaultPublicRPS
	}
	publicBurst := cfg.PublicBurst
	if publicBurst <= 0 {
		publicBurst = defaultPublicBurst
	}
	return &Gateway{
		cfg:        cfg,
		store:      store,
		logger:     logger,
		now:        now,
		publicBase: publicURL,
		apiLimiter: newTokenBucketLimiter(apiRPS, apiBurst),
		ipLimiter:  newTokenBucketLimiter(publicRPS, publicBurst),
	}, nil
}

type configError string

func (e configError) Error() string { return string(e) }

func errInvalidConfig(msg string) error { return configError(msg) }

func normalizePublicURL(raw string) (string, error) {
	v := strings.TrimRight(strings.TrimSpace(raw), "/")
	if v == "" {
		return "", errInvalidConfig("paygateway: PublicURL is required")
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errInvalidConfig("paygateway: PublicURL must be an absolute http(s) URL")
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", errInvalidConfig("paygateway: PublicURL must not contain userinfo, query or fragment")
	}
	return v, nil
}

// Router builds the minimal chi router (no session/origin/capability
// middleware; only request id, recoverer, security headers and access log).
func (g *Gateway) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(g.requestIDMiddleware)
	r.Use(middleware.Recoverer)
	r.Use(securityHeadersMiddleware)
	r.Use(g.accessLogMiddleware)

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeGatewayError(w, r, http.StatusNotFound, "not_found", "资源不存在", 0)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeGatewayError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "请求方法不支持", 0)
	})

	// Health probes.
	r.Get("/healthz", g.healthz)
	r.Get("/readyz", g.readyz)

	// Native API v1 (per-app HMAC, kit sign).
	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/orders", g.nativeCreateOrder)
		r.Get("/orders/by-merchant-no/{merchantOrderNo}", g.nativeGetOrderByMerchantNo)
		r.Get("/orders/{orderId}", g.nativeGetOrder)
		r.Post("/orders/{orderId}/actions/close", g.nativeCloseOrder)
		r.Get("/events/{eventId}", g.nativeGetEvent)
		r.Get("/system/status", g.nativeSystemStatus)
	})

	// EasyPay V1/V2.
	r.Get("/submit.php", g.epaySubmit)
	r.Post("/submit.php", g.epaySubmit)
	r.Post("/mapi.php", g.epayMapi)
	r.Get("/api.php", g.epayAPI)
	r.Post("/api.php", g.epayAPI)
	r.Post("/api/pay/submit", g.epayV2Submit)
	r.Post("/api/pay/create", g.epayV2Create)
	r.Post("/api/pay/query", g.epayV2Query)
	r.Post("/api/pay/close", g.epayV2Close)
	r.Get("/api/merchant/info", g.epayMerchantInfo)
	r.Post("/api/merchant/info", g.epayMerchantInfo)
	r.Post("/api/merchant/orders", g.epayMerchantOrders)

	// Public checkout page + state API (per-IP rate limited).
	r.Group(func(r chi.Router) {
		r.Use(g.publicRateLimitMiddleware)
		r.Get("/checkout/{token}", g.checkoutPage)
		r.Get("/checkout/{token}/return", g.checkoutReturn)
		r.Get("/api/public/v1/checkouts/{token}", g.publicCheckoutState)
		r.Post("/api/public/v1/checkouts/{token}/check", g.publicCheckoutCheck)
		r.Get("/api/public/v1/checkouts/{token}/qr.svg", g.publicCheckoutQRSVG)
		r.Get("/api/public/v1/checkouts/{token}/logo.png", g.publicCheckoutMissingAsset)
		r.Get("/api/public/v1/checkouts/{token}/assets/{kind}", g.publicCheckoutMissingAsset)
		r.Get("/api/public/v1/checkouts/{token}/return", g.checkoutReturn)
	})

	return r
}

// ---------------------------------------------------------------------------
// middleware
// ---------------------------------------------------------------------------

type requestIDKey struct{}

type requestMeta struct {
	RequestID string
	IP        string
}

func requestMetaFrom(ctx context.Context) requestMeta {
	meta, _ := ctx.Value(requestIDKey{}).(requestMeta)
	return meta
}

func (g *Gateway) requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := sanitizeRequestID(r.Header.Get("X-Request-Id"))
		if id == "" {
			id = newRequestID()
		}
		w.Header().Set("X-Request-Id", id)
		meta := requestMeta{RequestID: id, IP: g.clientIP(r)}
		ctx := context.WithValue(r.Context(), requestIDKey{}, meta)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func sanitizeRequestID(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" || len(v) > 64 {
		return ""
	}
	for _, c := range v {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-' || c == '_' || c == '.') {
			return ""
		}
	}
	return v
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

// statusRecorder captures the response status for the access log without
// buffering the body.
type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wrote {
		s.status = code
		s.wrote = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	if !s.wrote {
		s.status = http.StatusOK
		s.wrote = true
	}
	return s.ResponseWriter.Write(p)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (g *Gateway) accessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		started := time.Now()
		next.ServeHTTP(rec, r)
		meta := requestMetaFrom(r.Context())
		// Only the route path (no query: callback URLs must not be logged).
		g.logger.Info("pay gateway request",
			"request_id", meta.RequestID,
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(started).Milliseconds(),
		)
	})
}

func (g *Gateway) clientIP(r *http.Request) string {
	if g.cfg.TrustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if v := strings.TrimSpace(parts[len(parts)-1]); v != "" {
				return v
			}
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (g *Gateway) publicRateLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		meta := requestMetaFrom(r.Context())
		key := "ip:" + meta.IP
		if ok, retry := g.ipLimiter.allow(key, g.now()); !ok {
			writeGatewayError(w, r, http.StatusTooManyRequests, "rate_limited", "请求过于频繁，请稍后重试", retry)
			return
		}
		next.ServeHTTP(w, r)
	})
}
