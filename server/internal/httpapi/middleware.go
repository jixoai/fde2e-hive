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

// protectedPaths are the operations that require a valid session cookie. The
// list is explicit so an unknown /api/* path keeps returning 404 (instead of
// 401) and new protected endpoints are a conscious addition.
var protectedPaths = map[string]bool{
	"/api/auth/me":  true,
	"/api/overview": true,
}

// optionalSessionPaths resolve the session when present but never reject.
// Logout must clear the cookie even when the session already expired.
var optionalSessionPaths = map[string]bool{
	"/api/auth/logout": true,
}

// publicAPIPaths bypass session resolution entirely.
var publicAPIPaths = map[string]bool{
	"/api/auth/login": true,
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
				IP:        clientIP(r, trustProxy),
				UserAgent: userAgent(r),
				RequestID: middleware.GetReqID(r.Context()),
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
		if publicAPIPaths[path] {
			next.ServeHTTP(w, r)
			return
		}
		required, optional := protectedPaths[path], optionalSessionPaths[path]
		if !required && !optional {
			next.ServeHTTP(w, r)
			return
		}

		cookie, err := r.Cookie(session.CookieName)
		if err != nil || cookie.Value == "" {
			if !required {
				next.ServeHTTP(w, r)
				return
			}
			apierr.Write(w, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录").
				WithHint("登录状态可能已过期").WithAction("请重新登录"))
			return
		}

		snap, err := a.sessions.Lookup(r.Context(), cookie.Value)
		if errors.Is(err, session.ErrInvalidSession) {
			if !required {
				next.ServeHTTP(w, r)
				return
			}
			apierr.Write(w, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "登录状态已失效，请重新登录"))
			return
		}
		if err != nil {
			a.logger.Error("resolve session failed", "error", err, "request_id", requestMetaFrom(r.Context()).RequestID)
			apierr.Write(w, databaseError(err))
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
