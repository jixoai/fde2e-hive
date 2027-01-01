package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5"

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
	"/api/auth/login":        true,
	"/api/auth/sso/exchange": true,
	// URL token quick-login validation is anonymous by contract: the request
	// header X-Hive-Token carries the AI employee API token, the handler
	// validates it (header only, never query/body) and enforces rate limits.
	"/api/auth/token/validate":        true,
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
	// Multi-account surface: these handlers authenticate themselves from the
	// hive_accounts cookie (a comma-separated list of mounted accounts session
	// tokens), never from the single hive_session snapshot. They stay out of
	// the single-session sessionMiddleware on purpose: a request can have an
	// expired hive_session yet still carry valid mounted accounts, and
	// /api/auth/switch must stay reachable after that. Every token is still
	// resolved through session.Manager.Lookup with audience=accounts checks in
	// the handlers (see auth_accounts.go); no SessionFromContext is read.
	"/api/auth/accounts": true,
	"/api/auth/switch":   true,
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
	// 零存储通讯 chat 站点面（积分账本 / 用户查询 / 频道）：同样是 chat Bearer
	// 会话（chatAuthMiddleware + chatRequireSession），sessionMiddleware 不能要求
	// Hive cookie。参数化路径由 /api/chat/ 前缀整体放行。
	"/api/chat/points/me":        true,
	"/api/chat/users":            true,
	"/api/chat/points/transfers": true,
	"/api/chat/points/intents":   true,
	"/api/chat/points/ledger":    true,
	// 积分充值：下单是 chat Bearer 站点面（/api/chat/ 前缀已整体放行 cookie 门）；
	// 支付回调是匿名 POST（perpay:webhook:v1 验签），必须登记为 public。
	"/api/chat/recharge/pay-webhook": true,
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
	// Consent/deny must reach their handlers so a mustChangePassword account
	// gets the unified 403 + sso.issue.fail audit (reason
	// password_change_required) and an explicit deny stays auditable; neither
	// issues an sso_code for a mustChange account.
	"/api/auth/sso/consent":      true,
	"/api/auth/sso/consent/deny": true,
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
	// SessionCookie is the raw hive_session cookie value (empty when absent).
	// Multi-account handlers read it to pick the active account without
	// trusting SessionFromContext (public paths skip session resolution).
	SessionCookie string
	// AccountsCookie is the raw hive_accounts cookie value (empty when absent):
	// a comma-separated list of mounted accounts session tokens.
	AccountsCookie string
	// Host is the normalized request host (X-Forwarded-Host from the trusted
	// edge when TrustProxy is on, else r.Host), lowercased, without port.
	Host string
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
				Host:             requestHost(r, trustProxy),
			}
			if cookie, err := r.Cookie(session.CookieName); err == nil {
				meta.SessionCookie = cookie.Value
			}
			if cookie, err := r.Cookie(session.AccountsCookieName); err == nil {
				meta.AccountsCookie = cookie.Value
			}
			if len(meta.WebmailMailboxID) > 64 {
				meta.WebmailMailboxID = ""
			}
			next.ServeHTTP(w, r.WithContext(withRequestMeta(r.Context(), meta)))
		})
	}
}

// rejectUnsafeAPIPathsMiddleware refuses /api/* requests whose path carries an
// encoded slash (%2f/%5c) or a dot-dot segment (.. or %2e%2e). chi routes on
// RawPath while the session/origin middlewares inspect the decoded Path, so an
// encoded separator can make them disagree. Rejecting at the entry keeps one
// path semantics for every middleware and handler.
//
// The canonical skill-name route is the one intentional encoded-slash exception:
// /api/apps/skills/skills/{name} accepts a/b/c as a single %2F-encoded segment
// (see canonicalizeAppSkillPaths and the OpenAPI description); dot segments and
// encoded backslashes are still rejected there.
func rejectUnsafeAPIPathsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isUnsafeAPIPath(r.URL.Path, r.URL.RawPath) {
			next.ServeHTTP(w, r)
			return
		}
		apierr.Write(w, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "请求路径包含非法路径段").
			WithHint("路径不得包含编码斜杠（%2f/%5c）或 .. 段").
			WithAction("请使用正常路径重新请求").
			WithDetails(apierr.Detail{Message: "路径包含编码斜杠或 .. 段", Location: "path"}))
	})
}

// isUnsafeAPIPath reports whether a /api path must be rejected at the entry.
// path is r.URL.Path (decoded once by net/http) and rawPath is r.URL.RawPath
// (raw, may be empty when the decoded path needs no escaping).
//
// The skill-name prefix is the single documented exception for an encoded
// slash (%2F in a/b/c as one path parameter); dot segments are still rejected
// there after decoding.
func isUnsafeAPIPath(path, rawPath string) bool {
	if path != "/api" && !strings.HasPrefix(path, "/api/") {
		return false
	}
	if isUnsafeDecodedPath(path) {
		return true
	}
	raw := rawPath
	if raw == "" {
		raw = path
	}
	lowerRaw := strings.ToLower(raw)
	if strings.Contains(lowerRaw, "%5c") {
		return true
	}
	if !strings.HasPrefix(raw, appSkillsPrefix) && strings.Contains(lowerRaw, "%2f") {
		return true
	}
	// Walk percent-decoding rounds so double-encoded separators and dot
	// segments (%252e%252e, mixed %2e.%2e, a%2F..%2Fb under the skill prefix)
	// cannot hide behind the single decode net/http already did.
	decoded := raw
	for round := 0; round < 3; round++ {
		next, err := url.PathUnescape(decoded)
		if err != nil || next == decoded {
			return false
		}
		decoded = next
		if isUnsafeDecodedPath(decoded) {
			return true
		}
	}
	return false
}

// isUnsafeDecodedPath reports whether a decoded path has a ".." segment or a
// backslash (which browsers/proxies may treat as a separator).
func isUnsafeDecodedPath(path string) bool {
	if strings.Contains(path, "\\") {
		return true
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == ".." {
			return true
		}
	}
	return false
}

// urlTokenKey carries the raw URL token of an authenticated URL-token request
// for server-side HTML rewriting only. It is never logged, audited or placed
// in a response.
type urlTokenKey struct{}

// withURLToken stores the raw URL token in the request context (HTML rewrite
// only). Callers must never log or audit the value.
func withURLToken(ctx context.Context, raw string) context.Context {
	return context.WithValue(ctx, urlTokenKey{}, raw)
}

// requestURLTokenFrom returns the raw URL token when the request was
// authenticated by a URL-token credential, else "". Never log this value.
func requestURLTokenFrom(ctx context.Context) string {
	v, _ := ctx.Value(urlTokenKey{}).(string)
	return v
}

// urlTokenIdentityStillValid re-validates the identity behind a long-lived
// stream (SSE/WS) without writing the database. URL-token identities have no
// session row: they are re-checked against their api_tokens row by TokenHash
// (revoked/rotated/expired/attachment inactive/banned/owner invalid -> false)
// and must still resolve to the same token id and account. Cookie sessions
// keep the sessions-table lookup path.
func (a *api) urlTokenIdentityStillValid(ctx context.Context, snap session.Snapshot) bool {
	_, ok := a.revalidatedStreamIdentity(ctx, snap)
	return ok
}

// revalidatedStreamIdentity re-reads the identity behind a long-lived stream
// and returns a fresh snapshot for capability/role checks. URL-token identities
// rebuild the snapshot from their api_tokens candidate row; cookie sessions use
// the sessions-table lookup. ok=false means the credential is no longer valid.
func (a *api) revalidatedStreamIdentity(ctx context.Context, snap session.Snapshot) (session.Snapshot, bool) {
	if snap.TokenHash == "" {
		return session.Snapshot{}, false
	}
	if snap.TokenSession() {
		if snap.OriginTokenID == "" {
			return session.Snapshot{}, false
		}
		candidate, err := a.queries.GetTokenLoginCandidate(ctx, snap.TokenHash)
		if err != nil {
			return session.Snapshot{}, false
		}
		if tokenLoginFailureReason(candidate) != "" {
			return session.Snapshot{}, false
		}
		if candidate.ID != snap.OriginTokenID || candidate.AccountID != snap.AccountID {
			return session.Snapshot{}, false
		}
		return buildURLTokenSnapshotWithAudience(candidate, snap.TokenHash, snap.Audience), true
	}
	fresh, lookupErr := a.sessions.LookupByHash(ctx, snap.TokenHash)
	if lookupErr != nil || fresh.AccountID != snap.AccountID || fresh.Account.Banned() {
		return session.Snapshot{}, false
	}
	return fresh, true
}

// readURLTokenCredential extracts the per-request URL-token credential:
// the X-Hive-Token header always wins; when absent, GET/HEAD requests may use
// the `token` query parameter (resource channels such as <img src>, SSE and
// attachment downloads cannot set headers). Non-GET/HEAD query tokens never
// authenticate. HEAD is accepted here for future HEAD-capable resources: chi's
// Get routes do not auto-register HEAD (a GET-only Huma op still answers 405 to
// HEAD), so the query-token HEAD allowance only takes effect on routes that
// explicitly serve HEAD. The caller must never log the returned value.
func readURLTokenCredential(r *http.Request) (string, bool) {
	if header := strings.TrimSpace(r.Header.Get(urlTokenHeader)); header != "" {
		return header, true
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if query := strings.TrimSpace(r.URL.Query().Get("token")); query != "" {
			return query, true
		}
	}
	return "", false
}

// sessionMiddleware resolves the request identity into an account snapshot.
// Resolution precedence:
//  1. URL-token credential (X-Hive-Token header, or `token` query on GET/HEAD):
//     resolves the AI employee API token per request with no DB session; it
//     wins over any cookie (so a token tab in a browser that also has the
//     owner's cookie acts as the AI employee). A present-but-invalid token
//     fails closed 401 E_INVALID_CREDENTIALS and never falls back to the cookie.
//  2. hive_session cookie (ordinary browser session).
//  3. machine credentials (Authorization: Bearer / x-api-key) on required paths.
//
// Required paths return 401 when no identity resolves; the optional logout path
// proceeds so the handler can clear the cookie (or no-op for token identities).
func (a *api) sessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if publicAPIPaths[path] || strings.HasPrefix(path, "/api/chat/") {
			// Every /api/chat/* endpoint authenticates with its own chat Bearer
			// token (chatAuthMiddleware + chatRequireSession), never the Hive
			// cookie session. Parameterized chat paths (points transfers, channel
			// publish/subscribe) therefore bypass the cookie gate by prefix
			// instead of needing a hand-kept entry per pattern.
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

		var snap session.Snapshot
		var haveSnapshot bool
		var ctxWithURLToken context.Context

		// URL token first: it wins over cookies and never falls back to them.
		if raw, ok := readURLTokenCredential(r); ok {
			resolved, _, _, _, tokenErr := a.resolveURLTokenLogin(r.Context(), raw, requestMetaFrom(r.Context()).Host)
			switch {
			case tokenErr == nil:
				snap, haveSnapshot = resolved, true
				ctxWithURLToken = withURLToken(r.Context(), raw)
			case errors.Is(tokenErr, errInvalidURLToken):
				// Fail closed: an explicit URL token (even invalid/revoked) must
				// never silently fall through to the browser owner's cookie.
				apierr.Write(w, invalidURLTokenError())
				return
			default:
				a.logger.Error("resolve url token failed", "error", tokenErr, "request_id", requestMetaFrom(r.Context()).RequestID)
				apierr.Write(w, databaseError(tokenErr))
				return
			}
		}

		// Cookie next: ordinary browser session (password/SSO/Passkey).
		if !haveSnapshot {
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
		}

		// Machine credentials are only a fallback on required paths.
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

		// /api/me/attributes additionally accepts chat Bearer sessions: the
		// chat site (chat.fde2e.com) has no accounts cookie; its login state is
		// a chat_sessions token. This fallback runs ONLY for that path and ONLY
		// when no cookie session (and no PAT/CLI token) resolved; every other
		// /api/me/* stays cookie/token only.
		if !haveSnapshot && required && isAccountAttributesPath(path) {
			if raw, ok := readChatBearer(r); ok {
				row, chatErr := a.queries.GetChatSessionByTokenHash(r.Context(), session.HashToken(raw))
				if chatErr == nil {
					snap = chatSessionSnapshot(row)
					snap.AuthSource = session.AuthSourceChat
					haveSnapshot = true
				} else if !errors.Is(chatErr, pgx.ErrNoRows) {
					a.logger.Error("resolve chat bearer for /api/me/attributes failed", "error", chatErr, "request_id", requestMetaFrom(r.Context()).RequestID)
					apierr.Write(w, databaseError(chatErr))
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

		// Session audience enforcement: hive management APIs only accept
		// audience='hive' sessions (internal admin); accounts user APIs only
		// accept audience='accounts' sessions. A copied cookie from the other
		// host is rejected (design §3 / tasks 1.3).
		//
		// Machine credentials on /api/admin/* must also be an internal admin
		// AND a CLI-issued token (issued_via=cli, browser-approved admin
		// consent). Every refusal writes an admin.access.denied failed audit
		// fact with a readable reason before the handler gate runs, so a
		// self-service PAT probing the console is always observable.
		if required && snap.Scoped() && strings.HasPrefix(r.URL.Path, "/api/admin/") {
			reason := ""
			switch {
			case !isInternalAdminSnapshot(snap):
				reason = "not_internal_admin"
			case snap.TokenIssuedVia != session.IssuedViaCLI:
				reason = "wrong_token_issuance"
			}
			if reason != "" {
				a.auditFailedGate(r.Context(), snap, "admin.access.denied", reason, map[string]any{"path": r.URL.Path, "method": r.Method})
			}
		}
		if required && !snap.Machine() {
			if err := enforceSessionAudience(r.URL.Path, snap); err != nil {
				reason := "audience_or_role_denied"
				if strings.HasPrefix(r.URL.Path, "/api/admin/") && snap.Audience != session.AudienceHive {
					reason = "wrong_session_audience"
				}
				a.auditFailedGate(r.Context(), snap, "admin.access.denied", reason, map[string]any{"path": r.URL.Path, "method": r.Method})
				apierr.Write(w, err)
				return
			}
		}

		reqCtx := r.Context()
		if ctxWithURLToken != nil {
			reqCtx = ctxWithURLToken
		}
		next.ServeHTTP(w, r.WithContext(withSession(reqCtx, snap)))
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

// mustChangeExempt reports whether a principal skips the forced
// password-change gate: URL-token identities (scoped, cannot change a
// password) and attachment-issued machine Bearer tokens (the same provisioned
// credential). Every other principal —
// browser sessions, self-service PATs, CLI tokens — stays gated. Shared by
// mustChangeGate and the standalone /api/models/ws handler.
func mustChangeExempt(snap session.Snapshot) bool {
	return snap.TokenSession() || (snap.Machine() && snap.TokenIssuedVia == session.IssuedViaAttachment)
}

// mustChangeGate blocks business operations until an initial password is
// changed. me/logout/password stay reachable (accounts spec). Exempt
// principals are defined once in mustChangeExempt.
func mustChangeGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") || mustChangeAllowlist[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		snap, ok := SessionFromContext(r.Context())
		if ok && snap.Account.MustChangePassword && !mustChangeExempt(snap) {
			apierr.Write(w, apierr.New(http.StatusForbidden, apierr.CodePasswordChangeRequired,
				"首次登录须先修改初始密码，之后才能使用其它功能").
				WithAction("请先修改初始密码"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// enforceSessionAudience applies the host-audience + realm boundary:
//   - /api/admin/* requires a hive audience session AND internal admin.
//   - accounts user APIs (/api/auth/me excepted: both hosts keep it, /api/me/*,
//     /api/chat/*, /api/oauth/consent/*, /api/cli/*, /api/auth/* self-service)
//     require an accounts audience session.
//   - dual-audience resource-governance APIs (tunnels, webrtc, domains, tokens,
//     audit, models, apps, token-api, dive, contact, mail admin, /api/mail/me*)
//     accept either host audience; each handler enforces realm + capability.
//
// Machine credentials (PAT/CLI) are not host-bound: they carry scopes and the
// internal admin check applies to console-only operations.
func enforceSessionAudience(path string, snap session.Snapshot) *apierr.Error {
	// chat Bearer snapshots are only admitted on the /api/me/attributes surface
	// (chat.fde2e.com's login state is a chat_sessions token, not an accounts
	// cookie). They are not machine credentials (Machine() false) and carry no
	// accounts audience, so without this explicit exception the accounts-audience
	// rule below would reject them.
	if snap.AuthSource == session.AuthSourceChat {
		if isAccountAttributesPath(path) {
			return nil
		}
		return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该接口只接受 accounts 用户端会话").
			WithHint("chat 令牌仅可用于 /api/me/attributes").
			WithAction("请使用 account.fde2e.com 登录")
	}
	if snap.Machine() {
		if strings.HasPrefix(path, "/api/admin/") && !isInternalAdminSnapshot(snap) {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此操作需要管理员权限").
				WithHint("当前账号不是内部管理员")
		}
		return nil
	}
	if snap.TokenSession() {
		// URL-token identities are browser identities for audience purposes (hive
		// or accounts per Host). /api/admin/* lands here: the token belongs to an
		// AI employee account at most, never an internal human admin.
		if strings.HasPrefix(path, "/api/admin/") {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此操作需要管理员权限").
				WithHint("令牌登录身份不获得管理端权限")
		}
		if isAccountsAudiencePath(path) && snap.Audience != session.AudienceAccounts {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该接口只接受 accounts 用户端会话").
				WithHint("当前会话属于 hive 管理端").
				WithAction("请使用 account.fde2e.com 登录")
		}
		return nil
	}
	if isAgentAttachmentAdminPath(path) && snap.Account.Realm == "internal" {
		// Admin-or-mentor attachment surface: the handler decides per operation
		// (admin-only list/create, admin-or-mentor revoke/token ops) and both
		// hosts reach it; the standard /api/admin/* audience/role gate would
		// refuse the mentor before the handler runs.
		return nil
	}
	if strings.HasPrefix(path, "/api/admin/") {
		if snap.Audience != session.AudienceHive {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "管理接口只接受 hive 管理端会话").
				WithHint("请在 hive 管理端经统一登录换取会话").
				WithAction("请重新登录 hive.fde2e.com")
		}
		if !isInternalAdminSnapshot(snap) {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此操作需要管理员权限").
				WithHint("当前账号不是内部管理员")
		}
		return nil
	}
	if isAccountsAudiencePath(path) {
		if snap.Audience != session.AudienceAccounts {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该接口只接受 accounts 用户端会话").
				WithHint("当前会话属于 hive 管理端").
				WithAction("请使用 account.fde2e.com 登录")
		}
		// External accounts must never reach internal-only resource surfaces;
		// individual handlers also gate per capability/app state.
		return nil
	}
	return nil
}

// isAccountsAudiencePath reports whether path belongs to the accounts host
// exclusive surface: the unified login/self-service account APIs, webmail,
// OAuth consent decisions and CLI authorization. These accept only
// audience='accounts' sessions (a hive-audience cookie is rejected).
//
// Dual-audience resource-governance API (authoritative policy — see the
// hive-account-domains design §3 note): the internal admin console (hive host)
// also calls the resource governance APIs (tunnels, webrtc, domains, tokens,
// audit, models, apps, token-api, dive, contact, mail admin) and reads OAuth
// consents. /api/mail/me* is also dual-audience: the hive console's 工作邮箱
// page (feat-accounts-hive-app) reads it under a hive session; both handlers
// stay gated by requireInternalOnlyCapability(mail.basic) so external accounts
// are refused, and mailResetOwnPassword also stays browser-only. The endpoints
// above are NOT listed here and therefore accept both host audiences (accounts
// user sessions and hive sessions); each handler still enforces realm,
// capability, app status/authorization and, for console-only operations,
// internal admin via requireAdminConsole. The standalone WebSockets
// (/api/models/ws, /api/token-api/ws) bypass this middleware and enforce the
// same dual-audience rule inline (browser cookie must be accounts-audience for
// models WS; token-api WS is first-frame authenticated).
func isAccountsAudiencePath(path string) bool {
	if path == "/api/auth/me" || path == "/api/auth/logout" || path == "/api/auth/password" ||
		strings.HasPrefix(path, "/api/auth/sso/") || strings.HasPrefix(path, "/api/auth/webrtc") ||
		path == "/api/auth/login" || path == "/api/auth/register" || strings.HasPrefix(path, "/api/auth/register/") ||
		strings.HasPrefix(path, "/api/auth/password") || strings.HasPrefix(path, "/api/auth/email/") ||
		strings.HasPrefix(path, "/api/auth/webauthn/") || strings.HasPrefix(path, "/api/auth/username") ||
		path == "/api/auth/registration-policy" || strings.HasPrefix(path, "/api/auth/invite") ||
		// /api/agent-attachments is the dual-audience mentor self-service surface:
		// reachable from both hosts (accounts or hive said), gated by the mentor
		// relation itself. /api/admin/agent-attachments stays under /api/admin/*.
		strings.HasPrefix(path, "/api/agent-attachments") {
		return false
	}
	for _, prefix := range []string{
		"/api/me/",
		"/api/chat/",
		"/api/oauth/consent/",
		"/api/cli/",
	} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	// /api/auth/* that is not explicitly public/login-host-only is account
	// self-service: accounts audience only.
	if strings.HasPrefix(path, "/api/auth/") {
		return true
	}
	return false
}

// requestHost plans the normalized request host used for host-based decisions
// (URL-token identity audience). X-Forwarded-Host is only read when
// TrustProxy is on (set by the trusted OpenResty edge); the first comma segment
// wins, then port is stripped and the value lowercased + trailing dots removed.
func requestHost(r *http.Request, trustProxy bool) string {
	raw := ""
	if trustProxy {
		if forwarded := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); forwarded != "" {
			raw = strings.TrimSpace(strings.Split(forwarded, ",")[0])
		}
	}
	if raw == "" {
		raw = r.Host
	}
	host := strings.ToLower(strings.TrimSpace(raw))
	if host == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else if strings.HasPrefix(host, "[") {
		host = strings.Trim(host, "[]")
	}
	return strings.TrimRight(host, ".")
}

// audienceForHost maps a normalized request host to the audience a URL-token
// identity carries: account.fde2e.com / accounts.* (and alpha/local
// prefixed variants) -> accounts; hive.fde2e.com and local/dev hosts -> hive.
// This mirrors apps/web/src/lib/entry.ts resolveEntry so both sides agree.
func audienceForHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return session.AudienceHive
	}
	first := strings.Split(h, ".")[0]
	switch {
	case first == "account" || strings.HasSuffix(first, "-account"),
		first == "accounts" || strings.HasSuffix(first, "-accounts"):
		return session.AudienceAccounts
	default:
		return session.AudienceHive
	}
}

func isInternalAdminSnapshot(snap session.Snapshot) bool {
	return snap.Account.Realm == "internal" && snap.Account.Role == "admin" && snap.Account.ActorKind == "human"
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
