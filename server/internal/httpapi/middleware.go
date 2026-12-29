package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// optionalSessionPaths resolve the session when present but never reject.
// Logout must clear the cookie even when the session already expired.
var optionalSessionPaths = map[string]bool{
	"/api/auth/logout": true,
	// CLI authorization is dual-mode: the browser approval leg needs a
	// session, while the CLI exchange leg authenticates with the one-time
	// code + PKCE verifier only. The handler enforces which leg was sent.
	"/api/cli/token": true,
}

// publicAPIPaths bypass session resolution entirely. This is the only hand
// maintained list: every other registered /api/* operation is protected by
// default (fail-closed), so a new endpoint cannot forget its session gate.
// Every entry is an operation that is anonymous by contract (login, signup
// discovery, invite registration/open registration).
var publicAPIPaths = map[string]bool{
	"/api/auth/login":                 true,
	"/api/auth/registration-policy":   true,
	"/api/auth/username-available":    true,
	"/api/auth/register/open":         true,
	"/api/auth/register/invite":       true,
	"/api/auth/email/start":           true,
	"/api/auth/email/verify":          true,
	"/api/auth/password/email/start":  true,
	"/api/auth/password/email/verify": true,
	// Passkey login: both legs are anonymous by contract (one-time ceremony,
	// uniform 401 on failure, signCount/ownership checks).
	"/api/auth/webauthn/login/begin":  true,
	"/api/auth/webauthn/login/finish": true,
	// The marketing contact form is anonymous by contract (IP rate limited and
	// validated; the admin surface behind it stays capability-gated).
	"/api/contact": true,
	// Member Token API login is anonymous by contract: members authenticate with
	// their Hive username/password and device identity (rate limited, audited).
	"/api/token-api/member/login": true,
	// Chat 站点面（chat.fde2e.com）：独立 Bearer 会话（chat_sessions），由
	// chatAuthMiddleware 解析，不使用 Hive cookie 会话。
	"/api/chat/auth/oidc/exchange": true,
	"/api/chat/auth/me":            true,
	"/api/chat/auth/logout":        true,
	"/api/chat/config":             true,
	"/api/chat/key/ensure":         true,
	// Trade / events chat 站点面：同样是 chat Bearer 会话（chatAuthMiddleware +
	// chatRequireSession），sessionMiddleware 不能要求 Hive cookie。具体路径与
	// 参数化路径一并在此登记；sessionMiddleware 另对 /api/chat/ 前缀整体放行。
	"/api/chat/trade/me":             true,
	"/api/chat/trade/key":            true,
	"/api/chat/trade/lookup":         true,
	"/api/chat/trade/transfers":      true,
	"/api/chat/trade/intents":        true,
	"/api/chat/trade/ledger":         true,
	"/api/chat/trade/products":       true,
	"/api/chat/trade/orders":         true,
	"/api/chat/events/subscriptions": true,
	"/api/chat/events/publish":       true,
	"/api/chat/events/stream":        true,
}

// routePatterns matches concrete request paths against huma patterns, where a
// "{param}" segment matches any single non-empty segment.
type routePatterns []string

func (r routePatterns) match(path string) bool {
	for _, pattern := range r {
		if matchPattern(pattern, path) {
			return true
		}
	}
	return false
}

func matchPattern(pattern, path string) bool {
	ps := strings.Split(strings.Trim(pattern, "/"), "/")
	xs := strings.Split(strings.Trim(path, "/"), "/")
	if len(ps) != len(xs) {
		return false
	}
	for i, p := range ps {
		if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}") {
			if xs[i] == "" {
				return false
			}
			continue
		}
		if p != xs[i] {
			return false
		}
	}
	return true
}

// mustChangeAllowlist are the only authenticated operations a
// mustChangePassword account may call (accounts spec 首登强改密门).
var mustChangeAllowlist = map[string]bool{
	"/api/auth/login":    true,
	"/api/auth/me":       true,
	"/api/auth/logout":   true,
	"/api/auth/password": true, // reserved for the change-password slice
}

type requestMetaKey struct{}

// requestMeta carries request-scoped facts for auditing without exposing the
// raw *http.Request inside domain code.
type requestMeta struct {
	IP        *string
	UserAgent *string
	RequestID string
	// WebmailMailboxID is the optional admin console "read this mailbox"
	// scope. It only takes effect in webmailMailbox, where non-admin callers
	// are rejected before the id is used.
	WebmailMailboxID string
}

func withRequestMeta(ctx context.Context, meta requestMeta) context.Context {
	return context.WithValue(ctx, requestMetaKey{}, meta)
}

func requestMetaFrom(ctx context.Context) requestMeta {
	if v, ok := ctx.Value(requestMetaKey{}).(requestMeta); ok {
		return v
	}
	return requestMeta{}
}

// requestMetaMiddleware records the client IP and User-Agent once per request.
// It runs before the session middleware so every handler (including public
// login) sees the same sanitized values.
func requestMetaMiddleware(trustProxy bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			meta := requestMeta{
				IP:               clientIP(r, trustProxy),
				UserAgent:        userAgent(r),
				RequestID:        middleware.GetReqID(r.Context()),
				WebmailMailboxID: strings.TrimSpace(r.URL.Query().Get("mailboxId")),
			}
			if len(meta.WebmailMailboxID) > 64 {
				meta.WebmailMailboxID = ""
			}
			next.ServeHTTP(w, r.WithContext(withRequestMeta(r.Context(), meta)))
		})
	}
}

// sessionMiddleware resolves the hive_session cookie into an account snapshot.
// Required paths return 401 when the cookie is missing/invalid/expired; the
// optional logout path proceeds so the handler can clear the cookie.
func (a *api) sessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if publicAPIPaths[path] || strings.HasPrefix(path, "/api/chat/") {
			// Every /api/chat/* endpoint authenticates with its own chat Bearer
			// token (chatAuthMiddleware + chatRequireSession), never the Hive
			// cookie session. Parameterized chat paths (trade intents/products/
			// orders, events subscriptions/stream) therefore bypass the cookie
			// gate by prefix instead of needing a hand-kept entry per pattern.
			next.ServeHTTP(w, r)
			return
		}
		// Only operations that actually exist can demand a session; an unknown
		// /api/* path keeps falling through to the router's 404.
		required := a.protected.match(path)
		optional := optionalSessionPaths[path]
		if !required && !optional {
			next.ServeHTTP(w, r)
			return
		}

		// Cookie first (browser path unchanged): a valid session wins even when
		// a token header is also present. Machine credentials are only a
		// fallback for requests without a usable session.
		var snap session.Snapshot
		var haveSnapshot bool
		if cookie, err := r.Cookie(session.CookieName); err == nil && cookie.Value != "" {
			resolved, lookupErr := a.sessions.Lookup(r.Context(), cookie.Value)
			switch {
			case lookupErr == nil:
				snap, haveSnapshot = resolved, true
			case errors.Is(lookupErr, session.ErrInvalidSession):
				// fall through to the machine credential
			default:
				a.logger.Error("resolve session failed", "error", lookupErr, "request_id", requestMetaFrom(r.Context()).RequestID)
				apierr.Write(w, databaseError(lookupErr))
				return
			}
		}

		if !haveSnapshot && required {
			if raw, ok := readTokenCredential(r.Header); ok {
				resolved, _, tokenErr := a.resolveToken(r.Context(), raw)
				switch {
				case tokenErr == nil:
					snap, haveSnapshot = resolved, true
				case errors.Is(tokenErr, errInvalidToken):
					// uniform 401 below
				default:
					a.logger.Error("resolve token failed", "error", tokenErr, "request_id", requestMetaFrom(r.Context()).RequestID)
					apierr.Write(w, databaseError(tokenErr))
					return
				}
			}
		}

		if !haveSnapshot {
			if !required {
				next.ServeHTTP(w, r)
				return
			}
			apierr.Write(w, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录").
				WithHint("登录状态可能已过期").WithAction("请重新登录"))
			return
		}

		if required && snap.Account.Banned() {
			apierr.Write(w, apierr.New(http.StatusUnauthorized, apierr.CodeAccountBanned, "账号已被禁用，请联系管理员"))
			return
		}

		next.ServeHTTP(w, r.WithContext(withSession(r.Context(), snap)))
	})
}

type sessionKey struct{}

func withSession(ctx context.Context, snap session.Snapshot) context.Context {
	return context.WithValue(ctx, sessionKey{}, snap)
}

// SessionFromContext returns the snapshot attached by sessionMiddleware.
func SessionFromContext(ctx context.Context) (session.Snapshot, bool) {
	v, ok := ctx.Value(sessionKey{}).(session.Snapshot)
	return v, ok
}

// mustChangeGate blocks business operations until an initial password is
// changed. me/logout/password stay reachable (accounts spec).
func mustChangeGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") || mustChangeAllowlist[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		snap, ok := SessionFromContext(r.Context())
		if ok && snap.Account.MustChangePassword {
			apierr.Write(w, apierr.New(http.StatusForbidden, apierr.CodePasswordChangeRequired,
				"首次登录须先修改初始密码，之后才能使用其它功能").
				WithAction("请先修改初始密码"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP resolves the caller address with the same trust boundary as the
// Node services: X-Forwarded-For is only read when TrustProxy is on, and only
// its last segment (appended by the trusted edge) is used. Malformed values
// become nil rather than reaching PostgreSQL's inet column.
func clientIP(r *http.Request, trustProxy bool) *string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			segments := strings.Split(xff, ",")
			if addr, err := netip.ParseAddr(strings.TrimSpace(segments[len(segments)-1])); err == nil {
				v := addr.String()
				return &v
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return nil
	}
	v := addr.String()
	return &v
}

func userAgent(r *http.Request) *string {
	ua := strings.ReplaceAll(r.Header.Get("User-Agent"), "\x00", "")
	if ua == "" {
		return nil
	}
	runeLimit := 512
	runes := []rune(ua)
	if len(runes) > runeLimit {
		ua = string(runes[:runeLimit])
	}
	return &ua
}

// databaseError maps infrastructure failures to 503 (retryable) and everything
// else to a generic 500. Details stay in the log, not the response.
func databaseError(err error) *apierr.Error {
	if isTransientDatabaseError(err) {
		return apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "服务暂时不可用，请稍后重试")
	}
	return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "服务暂时不可用，请稍后重试")
}

func internalError(logger *slog.Logger, msg string, err error) *apierr.Error {
	if logger != nil {
		logger.Error(msg, "error", err)
	}
	return databaseError(err)
}
