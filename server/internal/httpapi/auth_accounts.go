// Accounts multi-account mount/switch surface (Google-style): the
// hive_accounts cookie holds a comma-separated list of mounted accounts
// session tokens (opaque only, most recently active first) while hive_session
// points at the active one.
//
// /api/auth/accounts and /api/auth/switch are in publicAPIPaths so the
// single-session sessionMiddleware never resolves (or 401s on) them: a
// request can carry an expired hive_session while hive_accounts still holds
// valid mounted accounts. Both handlers therefore authenticate themselves:
// every token is resolved through session.Manager.Lookup and must be an
// audience=accounts, non-banned session. No SessionFromContext is read here.
package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

type accountsListResponse struct {
	Items []accountListItem `json:"items" doc:"已挂载且仍有效的 accounts 账户（按最近活跃优先排序）"`
}

// accountListItem is the public profile of one mounted account. It never
// carries tokens, emails or capabilities.
type accountListItem struct {
	AccountID   string `json:"accountId" doc:"账号 id"`
	Username    string `json:"username" doc:"登录用户名"`
	DisplayName string `json:"displayName" doc:"展示名"`
	Active      bool   `json:"active" doc:"是否当前活跃账户（hive_session 指向该账户的有效会话）"`
}

type accountsListOutput struct {
	CacheControl string `header:"Cache-Control" doc:"no-store"`
	Body         accountsListResponse
}

type switchAccountInput struct {
	Body struct {
		AccountID string `json:"accountId" minLength:"1" maxLength:"64" doc:"目标挂载账号 id（仅可切换到 hive_accounts 内的有效账户）"`
	}
}

type switchAccountResponse struct {
	OK bool `json:"ok" doc:"切换总是成功（切到当前活跃账户幂等）"`
}

type switchAccountOutput struct {
	CacheControl string   `header:"Cache-Control" doc:"no-store"`
	SetCookies   []string `header:"Set-Cookie" doc:"新的 hive_session 与重排后的 hive_accounts Cookie"`
	Body         switchAccountResponse
}

func init() { registerAPISlice("auth-accounts", registerAuthAccounts) }

func registerAuthAccounts(humaAPI huma.API, a *api) {
	// hive-cli:ignore: 已挂载 accounts 账户列表只存在于 accounts 浏览器会话的 hive_accounts Cookie 中，CLI 无多账户浏览器挂载等价面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-accounts-list",
		Method:      http.MethodGet,
		Path:        "/api/auth/accounts",
		Summary:     "已挂载的 accounts 账户列表",
		Description: "匿名端点（仅按请求的 hive_accounts Cookie 自校验）：逐个 sessions.Lookup 过滤出仍有效（audience=accounts、未过期、未吊销、未封禁）的挂载账户，返回公开档案 {accountId, username, displayName, active}；无 Cookie 或全部无效返回 {items:[]}；no-store；不返回 token/邮箱/能力。",
		Tags:        []string{"auth"},
		Middlewares: noStore,
		Errors:      []int{500, 503},
	}, a.authAccountsList)

	// hive-cli:ignore: 切换当前活跃 accounts 账户依赖浏览器 hive_accounts Cookie 与 hive_session Cookie 的联动，CLI 登录态用 hive auth login 管理单一账号
	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-account-switch",
		Method:      http.MethodPost,
		Path:        "/api/auth/switch",
		Summary:     "切换当前活跃的 accounts 账户",
		Description: "匿名端点但自校验 hive_accounts Cookie：目标 accountId 必须对应挂载列表内仍有效的 accounts 会话（否则 404 E_NOT_FOUND，不泄露账号是否存在）；成功时把目标会话 token 写入 hive_session Cookie 并重排 hive_accounts，写 session.switch 审计；无有效挂载返回 401 E_UNAUTHENTICATED；不接受客户端提交的 token。",
		Tags:        []string{"auth"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 404, 422, 500, 503},
	}, a.authAccountSwitch)
}

// mountedAccount pairs a mounted raw token with its resolved snapshot.
type mountedAccount struct {
	token string
	snap  session.Snapshot
}

// mountedAccounts resolves the hive_accounts cookie into valid mounted
// accounts: Lookup succeeds, the session is audience=accounts, the account is
// not banned. Invalid/expired/revoked/foreign-audience tokens are dropped
// silently; duplicate accounts keep the first (most recent) entry, except the
// currently active token wins over an older token of the same account.
func (a *api) mountedAccounts(ctx context.Context, raw string, activeToken string) ([]mountedAccount, *apierr.Error) {
	tokens := session.ParseAccountsCookie(raw)
	out := make([]mountedAccount, 0, len(tokens))
	indexByAccount := make(map[string]int, len(tokens))
	for _, token := range tokens {
		snap, err := a.sessions.Lookup(ctx, token)
		if err != nil {
			if errors.Is(err, session.ErrInvalidSession) {
				continue
			}
			return nil, internalError(a.logger, "resolve mounted account session", err)
		}
		if snap.Audience != session.AudienceAccounts || snap.Account.Banned() {
			continue
		}
		if idx, seen := indexByAccount[snap.AccountID]; seen {
			if token == activeToken && activeToken != "" {
				out[idx] = mountedAccount{token: token, snap: snap}
			}
			continue
		}
		indexByAccount[snap.AccountID] = len(out)
		out = append(out, mountedAccount{token: token, snap: snap})
	}
	return out, nil
}

// activeMountedAccount returns the account id of the currently active
// hive_session cookie when it resolves to a valid accounts session, else "".
func (a *api) activeMountedAccount(ctx context.Context, meta requestMeta) string {
	if meta.SessionCookie == "" {
		return ""
	}
	snap, err := a.sessions.Lookup(ctx, meta.SessionCookie)
	if err != nil || snap.Audience != session.AudienceAccounts || snap.Account.Banned() {
		return ""
	}
	return snap.AccountID
}

// mountedTokensAfterLogin computes the hive_accounts list for a fresh accounts
// login: existing valid mounted tokens are kept (stale tokens dropped, the
// same account's older token removed so one account appears once), and the new
// token is placed at the front.
func (a *api) mountedTokensAfterLogin(ctx context.Context, meta requestMeta, accountID, newToken string) []string {
	existing, apiErr := a.mountedAccounts(ctx, meta.AccountsCookie, meta.SessionCookie)
	tokens := make([]string, 0, len(existing)+1)
	if apiErr != nil {
		// A lookup failure must not block login: mount only the freshly issued
		// token rather than carrying unverified entries from the cookie.
		return session.AppendAccountToken(nil, newToken)
	}
	for _, mounted := range existing {
		if mounted.snap.AccountID == accountID {
			continue
		}
		tokens = append(tokens, mounted.token)
	}
	return session.AppendAccountToken(tokens, newToken)
}

// accountsLoginCookies returns the Set-Cookie list for a successful accounts
// login: hive_session for the new token plus hive_accounts with the token at
// the front.
func (a *api) accountsLoginCookies(ctx context.Context, meta requestMeta, prepared session.PreparedSession, accountID string) []string {
	tokens := a.mountedTokensAfterLogin(ctx, meta, accountID, prepared.Token)
	return []string{
		a.sessions.Cookie(prepared.Token, prepared.ExpiresAt),
		a.sessions.AccountsCookie(tokens, prepared.ExpiresAt),
	}
}

func (a *api) authAccountsList(ctx context.Context, _ *struct{}) (*accountsListOutput, error) {
	meta := requestMetaFrom(ctx)
	mounted, apiErr := a.mountedAccounts(ctx, meta.AccountsCookie, meta.SessionCookie)
	if apiErr != nil {
		return nil, apiErr
	}
	activeAccountID := a.activeMountedAccount(ctx, meta)
	items := make([]accountListItem, 0, len(mounted))
	for _, entry := range mounted {
		items = append(items, accountListItem{
			AccountID:   entry.snap.AccountID,
			Username:    entry.snap.Account.Username,
			DisplayName: entry.snap.Account.DisplayName,
			Active:      activeAccountID != "" && entry.snap.AccountID == activeAccountID,
		})
	}
	return &accountsListOutput{CacheControl: "no-store", Body: accountsListResponse{Items: items}}, nil
}

func (a *api) authAccountSwitch(ctx context.Context, in *switchAccountInput) (*switchAccountOutput, error) {
	meta := requestMetaFrom(ctx)
	mounted, apiErr := a.mountedAccounts(ctx, meta.AccountsCookie, meta.SessionCookie)
	if apiErr != nil {
		return nil, apiErr
	}
	if len(mounted) == 0 {
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录").
			WithHint("没有可用的已挂载账号").WithAction("请重新登录")
	}
	fromAccountID := a.activeMountedAccount(ctx, meta)

	var target *mountedAccount
	for i := range mounted {
		if mounted[i].snap.AccountID == in.Body.AccountID {
			target = &mounted[i]
			break
		}
	}
	if target == nil {
		// Same 404 for unknown, un-mounted and invalid tokens: account
		// existence and mount state are not observable.
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在或未挂载").
			WithAction("请返回账号选择页重新选择")
	}

	// Normalize the cookie: keep only valid mounted tokens (one per account)
	// in their current order, then move the target to the front.
	ordered := make([]string, 0, len(mounted))
	maxExpires := target.snap.ExpiresAt
	for _, entry := range mounted {
		ordered = append(ordered, entry.token)
		if entry.snap.ExpiresAt.After(maxExpires) {
			maxExpires = entry.snap.ExpiresAt
		}
	}
	newTokens := session.MoveToFront(ordered, target.token)

	eventMeta := map[string]any{
		"toAccountId":   target.snap.AccountID,
		"username":      target.snap.Account.Username,
		"realm":         target.snap.Account.Realm,
		"actorKind":     target.snap.Account.ActorKind,
		"activeAccount": target.snap.AccountID,
	}
	if fromAccountID != "" {
		eventMeta["fromAccountId"] = fromAccountID
	}
	if err := audit.Insert(ctx, a.queries, audit.Event{
		AccountID:  &target.snap.AccountID,
		ActorName:  target.snap.Account.Username,
		EventType:  "session.switch",
		Summary:    audit.Summary("session.switch", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		TargetKind: "account",
		TargetID:   &target.snap.AccountID,
		Meta:       eventMeta,
	}); err != nil {
		return nil, internalError(a.logger, "write session.switch audit", err)
	}

	setCookies := []string{
		a.sessions.Cookie(target.token, target.snap.ExpiresAt),
		a.sessions.AccountsCookie(newTokens, maxExpires),
	}
	return &switchAccountOutput{
		CacheControl: "no-store",
		SetCookies:   setCookies,
		Body:         switchAccountResponse{OK: true},
	}, nil
}
