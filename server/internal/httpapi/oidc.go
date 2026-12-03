// OIDC protocol surface (change feat-hive-oidc-provider).
//
// The protocol endpoints are mounted on the chi router, not registered through
// huma: they are not part of the /api/* CLI contract and must not be projected
// into the CLI operation table. The management/consent endpoints are huma
// operations and follow the usual x-hive-* contract.
//
// CSRF: authorize is a GET that only reads. token/revoke/introspect are client
// calls authenticated by client credentials (never ambient cookies). The
// consent writes are same-site browser POSTs already covered by originGuard and
// the session cookie.
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	httphelper "github.com/zitadel/oidc/v3/pkg/http"

	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// mountOIDCRoutes attaches the protocol endpoints when a provider is
// configured. Without a signing key the provider stays off and those paths keep
// returning the router's 404, so an unconfigured Hive behaves as before.
func (a *api) mountOIDCRoutes(router chi.Router) {
	if a.oidc == nil {
		return
	}
	provider := a.oidc
	limiter := a.oidcLimiters
	noStore := func(h http.HandlerFunc) http.HandlerFunc {
		handler := provider.IssuerMiddleware(h)
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Pragma", "no-cache")
			handler.ServeHTTP(w, r)
		}
	}
	// authorize/token/revoke/introspect per client+IP budgets (task 3.6). The IP
	// comes from requestMetaMiddleware (never from a query parameter).
	limited := func(bucket *oidcRateLimiter, prefix string, h http.HandlerFunc) http.HandlerFunc {
		handler := provider.IssuerMiddleware(h)
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Pragma", "no-cache")
			meta := requestMetaFrom(r.Context())
			ip := ""
			if meta.IP != nil {
				ip = *meta.IP
			}
			clientID := r.FormValue("client_id")
			if clientID == "" {
				if id, _, ok := r.BasicAuth(); ok {
					clientID = id
				}
			}
			// Only a registered client gets its own bucket. Random client_id
			// values would otherwise let an anonymous flood fill the bounded
			// map and 429 every new client.
			if clientID != "" {
				if _, err := provider.Storage().GetClientByClientID(r.Context(), clientID); err != nil {
					clientID = ""
				}
			}
			allowed, wait := bucket.allow(rateLimitKey(prefix, clientID, ip))
			if !allowed {
				writeRateLimited(w, wait)
				return
			}
			handler.ServeHTTP(w, r)
		}
	}

	router.Get("/.well-known/openid-configuration", noStore(func(w http.ResponseWriter, r *http.Request) {
		httphelper.MarshalJSON(w, provider.Discovery())
	}))
	router.Get("/.well-known/jwks.json", noStore(provider.KeysHandler))
	authorizeLimited := limited(limiter.authorize, "authorize", func(w http.ResponseWriter, r *http.Request) {
		a.oidcCleanup()
		accountID, sessionID, authTime := a.oidcSessionAccount(r)
		provider.AuthorizeHandler(w, r, accountID, sessionID, authTime)
	})
	router.Get("/oauth/authorize", authorizeLimited)
	router.Post("/oauth/authorize", authorizeLimited)
	router.Post("/oauth/token", limited(limiter.token, "token", provider.TokenHandler))
	userinfo := noStore(provider.UserinfoHandler)
	router.Get("/oauth/userinfo", userinfo)
	router.Post("/oauth/userinfo", userinfo)
	router.Post("/oauth/revoke", limited(limiter.token, "revoke", provider.RevokeHandler))
	router.Post("/oauth/introspect", limited(limiter.token, "introspect", provider.IntrospectHandler))
	logout := noStore(func(w http.ResponseWriter, r *http.Request) {
		a.oidcClearSession(r.Context(), w, r)
		provider.LogoutHandler(w, r)
	})
	router.Get("/oauth/logout", logout)
	router.Post("/oauth/logout", logout)
}

// oidcCleanup prunes expired protocol rows in the background of an authorize
// request (throttled inside the store). It must never delay or fail the request.
func (a *api) oidcCleanup() {
	if a.oidc == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		a.oidc.HiveStorage().Cleanup(ctx)
	}()
}

// oidcSessionAccount resolves the browser cookie to an account id and its
// authentication time without ever rejecting the protocol request. An absent or
// expired cookie means "not logged in"; a database error is logged and treated
// the same, so the library answers login_required rather than Hive inventing a
// 500.
func (a *api) oidcSessionAccount(r *http.Request) (string, string, time.Time) {
	cookie, err := r.Cookie(session.CookieName)
	if err != nil || cookie.Value == "" {
		return "", "", time.Time{}
	}
	snap, lookupErr := a.sessions.Lookup(r.Context(), cookie.Value)
	if lookupErr != nil {
		if !errors.Is(lookupErr, session.ErrInvalidSession) {
			a.logger.Error("oidc: resolve session failed", "error", lookupErr)
		}
		return "", "", time.Time{}
	}
	if snap.Account.Banned() || snap.Account.MustChangePassword {
		// A banned or must-change-password account cannot complete an OIDC
		// authorize; the SPA routes it to the login/change-password page.
		return "", "", time.Time{}
	}
	return snap.AccountID, snap.SessionID, snap.CreatedAt
}

// oidcClearSession clears the Hive session cookie before RP-initiated logout
// redirects back to the client.
func (a *api) oidcClearSession(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if _, err := r.Cookie(session.CookieName); err != nil {
		return
	}
	w.Header().Add("Set-Cookie", a.sessions.ClearCookie())
	cookie, err := r.Cookie(session.CookieName)
	if err != nil || cookie.Value == "" {
		return
	}
	snap, lookupErr := a.sessions.Lookup(ctx, cookie.Value)
	if lookupErr != nil {
		return
	}
	if _, _, delErr := a.sessions.DeleteByHash(ctx, a.queries, snap.TokenHash); delErr != nil {
		a.logger.Warn("oidc: delete session on logout failed", "error", delErr)
	}
	// After the session row is gone, tell every consented RP which browser
	// session ended. Delivery is asynchronous and never affects the redirect.
	if a.oidc != nil {
		a.oidc.NotifyBackchannelLogout(snap.AccountID, snap.SessionID)
	}
}
