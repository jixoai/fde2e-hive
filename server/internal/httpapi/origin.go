package httpapi

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
)

// originGuard is the second CSRF line behind SameSite=Lax: every state-changing
// request must come from an allowlisted origin or from the same Host. Requests
// with no Origin/Referer (CLI, CI, curl) pass, matching the Node contract.
func originGuard(allowedOrigins []string, chatOrigins []string, trustProxy bool) func(http.Handler) http.Handler {
	allowed := make(map[string]bool, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		if trimmed := strings.TrimSuffix(strings.TrimSpace(origin), "/"); trimmed != "" {
			allowed[trimmed] = true
		}
	}
	chatAllowed := make(map[string]bool, len(chatOrigins))
	for _, origin := range chatOrigins {
		if trimmed := strings.TrimSuffix(strings.TrimSpace(origin), "/"); trimmed != "" {
			chatAllowed[trimmed] = true
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			scheme := requestScheme(r, trustProxy)
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}
			allowedForPath := allowed
			if len(chatAllowed) > 0 && chatPathAllowsChatOrigins(r.URL.Path) {
				merged := make(map[string]bool, len(allowed)+len(chatAllowed))
				for k := range allowed {
					merged[k] = true
				}
				for k := range chatAllowed {
					merged[k] = true
				}
				allowedForPath = merged
			}
			if !originValueAllowed(r.Header.Get("Origin"), allowedForPath, r.Host, scheme) ||
				!originValueAllowed(r.Header.Get("Referer"), allowedForPath, r.Host, scheme) {
				apierr.Write(w, apierr.New(http.StatusForbidden, apierr.CodeOriginForbidden, "跨源请求被拒绝").
					WithHint("请求来源不在允许列表").
					WithAction("请从控制台重新操作"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// chatPathAllowsChatOrigins reports whether the request path belongs to the
// chat-site cross-origin surface: /api/chat/* and the OIDC protocol endpoints
// the public browser client chat-web calls (token/userinfo/revoke). The OIDC
// endpoints are authenticated by client/PKCE, never by ambient cookies.
func chatPathAllowsChatOrigins(path string) bool {
	if strings.HasPrefix(path, "/api/chat/") {
		return true
	}
	// /api/me/attributes is called cross-origin from chat.fde2e.com (state-changing
	// PUT/DELETE with a chat Bearer token); only that /api/me/ surface accepts
	// chat origins, other /api/me/* stay same-origin/accounts-only.
	if path == "/api/me/attributes" || strings.HasPrefix(path, "/api/me/attributes/") {
		return true
	}
	switch path {
	case "/oauth/token", "/oauth/userinfo", "/oauth/revoke":
		return true
	}
	return false
}

// originValueAllowed accepts an empty value (non-browser client), an exact
// allowlisted origin, or the request's own Host.
func originValueAllowed(value string, allowed map[string]bool, host, scheme string) bool {
	if value == "" {
		return true
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return false
	}
	if allowed[parsed.Scheme+"://"+parsed.Host] {
		return true
	}
	// Same-Host fallback must also match the request scheme, otherwise an
	// http origin could authorize a state-changing request on the https host.
	return host != "" && parsed.Host == host && strings.EqualFold(parsed.Scheme, scheme)
}

// requestScheme resolves the browser-facing scheme. Behind the trusted
// OpenResty proxy the request to the API is plain HTTP, so X-Forwarded-Proto
// is the only accurate signal; without trust we never read the header.
func requestScheme(r *http.Request, trustProxy bool) string {
	if trustProxy {
		first := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
		if first == "http" || first == "https" {
			return first
		}
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}
