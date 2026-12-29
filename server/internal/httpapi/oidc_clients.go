// OIDC consent and client-management API (change feat-hive-oidc-provider).
//
// Consent endpoints are browser-session-only (CLI projection: none; the CLI
// cannot approve an OAuth authorization on a user's behalf). Client management
// is admin + CLI by default. Client secrets are returned exactly once (create /
// rotate); every read exposes only hasSecret.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/oidc"
)

// ---------------------------------------------------------------------------
// Consent (browser-only)
// ---------------------------------------------------------------------------

type oidcConsentGetInput struct {
	RequestID string `path:"requestId" maxLength:"64" doc:"授权请求 id（/oauth/authorize 302 时携带）"`
}

type oidcConsentViewResponse struct {
	RequestID       string     `json:"requestId"`
	ClientID        string     `json:"clientId"`
	ClientName      string     `json:"clientName"`
	RedirectURI     string     `json:"redirectUri"`
	Scopes          []ScopeDTO `json:"scopes"`
	ExpiresAt       time.Time  `json:"expiresAt"`
	AlreadyApproved bool       `json:"alreadyApproved" doc:"当前账号是否已覆盖这些 scope（同意页仍可强制展示）"`
}

// ScopeDTO names a scope plus its human label so the consent page never
// hardcodes English scope names.
type ScopeDTO struct {
	Scope       string `json:"scope"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

type oidcConsentGetOutput struct {
	Body oidcConsentViewResponse
}

type oidcConsentDecisionInput struct {
	RequestID string `path:"requestId" maxLength:"64"`
	Body      struct {
		Decision string `json:"decision" enum:"approve,deny" doc:"approve 或 deny"`
	}
}

type oidcConsentDecisionResponse struct {
	RedirectURL string `json:"redirectUrl" doc:"批准后带 code&state 的回跳地址；拒绝后带 error=access_denied&state"`
	Decision    string `json:"decision" enum:"approve,deny"`
}

type oidcConsentDecisionOutput struct {
	CacheControl string `header:"Cache-Control" doc:"授权结果禁止缓存"`
	Body         oidcConsentDecisionResponse
}

func init() { registerAPISlice("oidc", registerOIDC) }

func registerOIDC(humaAPI huma.API, a *api) {
	registerOIDCConsent(humaAPI, a)
	registerOIDCAdminClients(humaAPI, a)
}

func registerOIDCConsent(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "oauth-consent-get",
		Method:      http.MethodGet,
		Path:        "/api/oauth/consent/{requestId}",
		Summary:     "读取待授权的 OIDC 请求（同意页）",
		Description: "浏览器会话面：返回客户端名、redirect、scopes 与过期时间；不返回任何 token。",
		Tags:        []string{"oidc"},
		Errors:      []int{401, 404, 409, 500, 503},
	}, a.oidcConsentGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "oauth-consent-decide",
		Method:      http.MethodPost,
		Path:        "/api/oauth/consent/{requestId}",
		Summary:     "批准或拒绝 OIDC 授权（同意页）",
		Description: "批准：绑定账号、记录 consent、签发单次 code，返回带 code&state 的回跳地址；拒绝：返回 error=access_denied&state，不签发 code。两者都写审计。",
		Tags:        []string{"oidc"},
		Errors:      []int{400, 401, 404, 409, 500, 503},
		Middlewares: noStore,
	}, a.oidcConsentDecide)
}

func (a *api) oidcConsentGet(ctx context.Context, in *oidcConsentGetInput) (*oidcConsentGetOutput, error) {
	provider, err := a.oidcProviderOrErr()
	if err != nil {
		return nil, err
	}
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if snap.Machine() {
		return nil, consentBrowserOnly()
	}
	if !isAccountID(strings.TrimSpace(in.RequestID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "授权请求不存在或已过期")
	}
	view, loadErr := provider.LoadConsentView(ctx, strings.TrimSpace(in.RequestID), snap.AccountID)
	if loadErr != nil {
		return nil, oidcConsentLookupError(loadErr)
	}
	covered, coverErr := provider.HiveStorage().ConsentCovers(ctx, snap.AccountID, view.ClientID, view.Scopes)
	if coverErr != nil {
		return nil, internalError(a.logger, "load oidc consent coverage", coverErr)
	}
	return &oidcConsentGetOutput{Body: oidcConsentViewResponse{
		RequestID:       view.RequestID,
		ClientID:        view.ClientID,
		ClientName:      view.ClientName,
		RedirectURI:     view.RedirectURI,
		Scopes:          scopeDTOs(view.Scopes),
		ExpiresAt:       view.ExpiresAt,
		AlreadyApproved: covered,
	}}, nil
}

func (a *api) oidcConsentDecide(ctx context.Context, in *oidcConsentDecisionInput) (*oidcConsentDecisionOutput, error) {
	provider, err := a.oidcProviderOrErr()
	if err != nil {
		return nil, err
	}
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if snap.Machine() {
		return nil, consentBrowserOnly()
	}
	if !isAccountID(strings.TrimSpace(in.RequestID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "授权请求不存在或已过期")
	}
	// Consent writes are browser-only, so budget per account+IP (task 3.6) to
	// stop a scripted click-loop from minting codes in bulk.
	if a.oidcLimiters != nil {
		meta := requestMetaFrom(ctx)
		ip := ""
		if meta.IP != nil {
			ip = *meta.IP
		}
		if allowed, wait := a.oidcLimiters.management.allow(rateLimitKey("consent", snap.AccountID, ip)); !allowed {
			return nil, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "授权操作过于频繁，请稍后再试").
				WithHint(fmt.Sprintf("请在 %d 秒后重试", int(wait.Seconds()))).
				WithAction("请稍后再试")
		}
	}
	decision := strings.ToLower(strings.TrimSpace(in.Body.Decision))
	var (
		redirect string
		decErr   error
	)
	switch decision {
	case "approve":
		redirect, decErr = provider.ApproveConsent(ctx, strings.TrimSpace(in.RequestID), snap.AccountID, snap.SessionID, snap.CreatedAt)
	case "deny":
		redirect, decErr = provider.DenyConsent(ctx, strings.TrimSpace(in.RequestID), snap.AccountID)
	default:
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "decision 只能是 approve 或 deny").
			WithDetails(apierr.Detail{Message: "示例：{\"decision\":\"approve\"}", Location: "body.decision"})
	}
	if decErr != nil {
		return nil, oidcConsentLookupError(decErr)
	}
	return &oidcConsentDecisionOutput{
		CacheControl: "no-store",
		Body: oidcConsentDecisionResponse{
			RedirectURL: redirect,
			Decision:    decision,
		},
	}, nil
}

// consentBrowserOnly enforces the product rule that an OAuth consent decision
// is a user's browser action. A PAT/CLI token must never mint a user grant.
func consentBrowserOnly() *apierr.Error {
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "授权同意必须由用户在浏览器中完成").
		WithHint("机器凭据不能替用户批准 OAuth 授权").
		WithAction("请在浏览器打开授权页并确认")
}

// oidcConsentLookupError maps the provider's request-state errors to readable
// API errors: unknown/used/expired tickets are 404/409, everything else 500.
func oidcConsentLookupError(err error) *apierr.Error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "not found"):
		return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "授权请求不存在或已过期").
			WithAction("请回到原应用重新发起登录")
	case strings.Contains(msg, "no longer pending"), strings.Contains(msg, "already used"),
		strings.Contains(msg, "already issued"), strings.Contains(msg, "expired"):
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "授权请求已处理或已过期").
			WithAction("请回到原应用重新发起登录")
	case strings.Contains(msg, "another account"):
		return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该授权请求属于其它账号").
			WithAction("请用发起授权的账号登录")
	default:
		return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "授权处理失败，请稍后重试")
	}
}

// scopeDTOs renders the OIDC scope catalogue in human language.
func scopeDTOs(scopes []string) []ScopeDTO {
	labels := map[string]ScopeDTO{
		"openid":         {Scope: "openid", Title: "确认你的身份", Description: "返回 Hive 账号的唯一标识（sub）"},
		"profile":        {Scope: "profile", Title: "基础资料", Description: "显示名与用户名"},
		"email":          {Scope: "email", Title: "邮箱地址", Description: "主邮箱与是否已验证"},
		"offline_access": {Scope: "offline_access", Title: "离线访问", Description: "允许在你不操作时刷新令牌"},
	}
	out := make([]ScopeDTO, 0, len(scopes))
	for _, scope := range scopes {
		dto, ok := labels[scope]
		if !ok {
			dto = ScopeDTO{Scope: scope, Title: scope, Description: ""}
		}
		out = append(out, dto)
	}
	return out
}

// ---------------------------------------------------------------------------
// Admin client management (admin + CLI)
// ---------------------------------------------------------------------------

type oidcClientDTO struct {
	ClientID               string    `json:"clientId"`
	Name                   string    `json:"name"`
	Kind                   string    `json:"kind" enum:"public,confidential"`
	RealmScope             string    `json:"realmScope" enum:"internal,external,both"`
	RedirectURIs           []string  `json:"redirectUris"`
	PostLogoutRedirectURIs []string  `json:"postLogoutRedirectUris"`
	BackchannelLogoutURI   string    `json:"backchannelLogoutUri,omitempty" doc:"OIDC Back-Channel Logout 通知地址（仅 HTTPS；空表示不通知）"`
	Scopes                 []string  `json:"scopes"`
	RequirePKCE            bool      `json:"requirePkce"`
	HasSecret              bool      `json:"hasSecret" doc:"是否已设置 client secret（secret 本身永不回显）"`
	Disabled               bool      `json:"disabled"`
	CreatedAt              time.Time `json:"createdAt"`
	UpdatedAt              time.Time `json:"updatedAt"`
	CreatedBy              *string   `json:"createdBy,omitempty" doc:"创建者用户名"`
	SecretRotatedAt        *string   `json:"secretRotatedAt,omitempty"`
}

func clientDTO(c oidc.Client) oidcClientDTO {
	dto := oidcClientDTO{
		ClientID:               c.ClientID,
		Name:                   c.Name,
		Kind:                   c.Kind,
		RealmScope:             c.RealmScope,
		RedirectURIs:           append([]string(nil), c.RegisteredRedirects...),
		PostLogoutRedirectURIs: append([]string(nil), c.PostLogoutRedirects...),
		BackchannelLogoutURI:   c.BackchannelLogoutURI,
		Scopes:                 append([]string(nil), c.Scopes...),
		RequirePKCE:            c.RequirePKCE,
		HasSecret:              c.HasSecret,
		Disabled:               c.Disabled,
		CreatedAt:              c.CreatedAt,
		UpdatedAt:              c.UpdatedAt,
	}
	if c.CreatedByUsername != "" {
		v := c.CreatedByUsername
		dto.CreatedBy = &v
	}
	if !c.SecretRotatedAt.IsZero() {
		v := c.SecretRotatedAt.UTC().Format(time.RFC3339)
		dto.SecretRotatedAt = &v
	}
	return dto
}

type oidcClientsListResponse struct {
	Total int             `json:"total"`
	Items []oidcClientDTO `json:"items"`
}

type oidcClientsListOutput struct {
	Body oidcClientsListResponse
}

type oidcClientsCreateInput struct {
	Body struct {
		ClientID               string   `json:"clientId" minLength:"2" maxLength:"64" doc:"client_id（小写字母数字 . _ -）"`
		Name                   string   `json:"name" minLength:"1" maxLength:"64" doc:"展示名"`
		Kind                   string   `json:"kind" enum:"public,confidential" doc:"public 用 PKCE；confidential 需要 client secret"`
		RealmScope             string   `json:"realmScope,omitempty" enum:"internal,external,both" doc:"realm 可见范围（缺省 internal）"`
		RedirectURIs           []string `json:"redirectUris" minItems:"1" maxItems:"10" doc:"精确匹配的 redirect_uri"`
		PostLogoutRedirectURIs []string `json:"postLogoutRedirectUris,omitempty" maxItems:"10" doc:"RP-initiated logout 允许的回跳地址"`
		BackchannelLogoutURI   string   `json:"backchannelLogoutUri,omitempty" doc:"Back-Channel Logout 通知地址（仅 HTTPS）"`
		Scopes                 []string `json:"scopes,omitempty" doc:"允许的 scope；缺省 openid"`
		RequirePKCE            bool     `json:"requirePkce,omitempty" doc:"默认 true；public client 强制 true"`
	}
}

type oidcClientSecretResponse struct {
	Client oidcClientDTO `json:"client"`
	Secret *string       `json:"secret,omitempty" doc:"client secret（只在创建/轮换响应出现一次）"`
}

type oidcClientCreateOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         oidcClientSecretResponse
}

type oidcClientsGetInput struct {
	ClientID string `path:"clientId" maxLength:"64"`
}

type oidcClientGetOutput struct {
	Body oidcClientDTO
}

type oidcClientsUpdateInput struct {
	ClientID string `path:"clientId" maxLength:"64"`
	Body     struct {
		Name                   *string   `json:"name,omitempty" maxLength:"64"`
		RedirectURIs           *[]string `json:"redirectUris,omitempty" maxItems:"10"`
		PostLogoutRedirectURIs *[]string `json:"postLogoutRedirectUris,omitempty" maxItems:"10"`
		BackchannelLogoutURI   *string   `json:"backchannelLogoutUri,omitempty" doc:"传空字符串表示清除"`
		RealmScope             *string   `json:"realmScope,omitempty" enum:"internal,external,both"`
		Scopes                 *[]string `json:"scopes,omitempty"`
		RequirePKCE            *bool     `json:"requirePkce,omitempty"`
		Disabled               *bool     `json:"disabled,omitempty"`
	}
}

type oidcClientsDisableInput struct {
	ClientID string `path:"clientId" maxLength:"64"`
}

type oidcClientOKResponse struct {
	OK bool `json:"ok"`
}

type oidcClientOKOutput struct {
	Body oidcClientOKResponse
}

type oidcClientsRotateInput struct {
	ClientID string `path:"clientId" maxLength:"64"`
}

func registerOIDCAdminClients(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-oauth-clients-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/oauth/clients",
		Summary:     "列出 OIDC 客户端",
		Description: "管理员查看已注册客户端；secret 永不回显（只暴露 hasSecret）。",
		Tags:        []string{"admin", "oidc"},
		Errors:      []int{401, 403, 500, 503},
	}, a.oidcClientsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-oauth-client-create",
		Method:      http.MethodPost,
		Path:        "/api/admin/oauth/clients",
		Summary:     "注册 OIDC 客户端",
		Description: "confidential 客户端响应里带一次性 client secret；public 客户端不带 secret 且强制 PKCE。",
		Tags:        []string{"admin", "oidc"},
		Errors:      []int{400, 401, 403, 409, 422, 500, 503},
		Middlewares: noStore,
	}, a.oidcClientCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-oauth-client-get",
		Method:      http.MethodGet,
		Path:        "/api/admin/oauth/clients/{clientId}",
		Summary:     "查看 OIDC 客户端",
		Tags:        []string{"admin", "oidc"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.oidcClientGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-oauth-client-update",
		Method:      http.MethodPatch,
		Path:        "/api/admin/oauth/clients/{clientId}",
		Summary:     "更新 OIDC 客户端",
		Description: "只允许改展示名/redirect/scopes/PKCE/停用；client_id 与 kind 创建后不可变。",
		Tags:        []string{"admin", "oidc"},
		Errors:      []int{400, 401, 403, 404, 422, 500, 503},
	}, a.oidcClientUpdate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-oauth-client-disable",
		Method:      http.MethodPost,
		Path:        "/api/admin/oauth/clients/{clientId}/disable",
		Summary:     "停用 OIDC 客户端",
		Description: "停用后立即拒绝 authorize/token/refresh（已签发 access token 到期前仍可用，可另行撤销）。",
		Tags:        []string{"admin", "oidc"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.oidcClientDisable)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-oauth-client-rotate-secret",
		Method:      http.MethodPost,
		Path:        "/api/admin/oauth/clients/{clientId}/rotate-secret",
		Summary:     "轮换 OIDC client secret",
		Description: "仅 confidential 客户端；新 secret 只在本响应出现一次，旧 secret 立即失效。",
		Tags:        []string{"admin", "oidc"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
		Middlewares: noStore,
	}, a.oidcClientRotateSecret)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "oauth-consents-list",
		Method:      http.MethodGet,
		Path:        "/api/oauth/consents",
		Summary:     "列出当前账号的 OIDC 授权",
		Description: "只返回当前账号 active 的授权应用（client 名称、scopes、授权时间），不含 secret/token。",
		Tags:        []string{"oidc"},
		Errors:      []int{401, 403, 500, 503},
	}, a.oidcConsentsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "oauth-consent-revoke",
		Method:      http.MethodDelete,
		Path:        "/api/oauth/consents/{clientId}",
		Summary:     "撤销 OIDC 授权（当前账号）",
		Description: "删除该账号对该客户端的授权记忆，并撤销该组合下的全部 access/refresh token。",
		Tags:        []string{"oidc"},
		Errors:      []int{401, 404, 500, 503},
	}, a.oidcConsentRevoke)
}

type oauthConsentItemDTO struct {
	ClientID   string    `json:"clientId"`
	ClientName string    `json:"clientName"`
	Scopes     []string  `json:"scopes"`
	GrantedAt  time.Time `json:"grantedAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type oauthConsentsListOutput struct {
	Body struct {
		Items []oauthConsentItemDTO `json:"items"`
	}
}

func (a *api) oidcConsentsList(ctx context.Context, _ *struct{}) (*oauthConsentsListOutput, error) {
	if _, err := a.oidcProviderOrErr(); err != nil {
		return nil, err
	}
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := requireScope(ctx, "account:read"); apiErr != nil {
		return nil, apiErr
	}
	rows, listErr := a.queries.ListActiveOIDCConsentsByAccount(ctx, snap.AccountID)
	if listErr != nil {
		return nil, internalError(a.logger, "list oidc consents", listErr)
	}
	items := make([]oauthConsentItemDTO, 0, len(rows))
	for _, row := range rows {
		items = append(items, oauthConsentItemDTO{
			ClientID:   row.ClientID,
			ClientName: row.ClientName,
			Scopes:     append([]string(nil), row.Scopes...),
			GrantedAt:  row.CreatedAt.Time,
			UpdatedAt:  row.UpdatedAt.Time,
		})
	}
	out := &oauthConsentsListOutput{}
	out.Body.Items = items
	return out, nil
}

func (a *api) oidcClientsList(ctx context.Context, _ *struct{}) (*oidcClientsListOutput, error) {
	provider, err := a.oidcProviderOrErr()
	if err != nil {
		return nil, err
	}
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	rows, listErr := a.queries.ListOIDCClients(ctx)
	if listErr != nil {
		return nil, internalError(a.logger, "list oidc clients", listErr)
	}
	items := make([]oidcClientDTO, 0, len(rows))
	for _, row := range rows {
		items = append(items, clientDTO(oidc.ClientFromListRow(row)))
	}
	_ = provider
	return &oidcClientsListOutput{Body: oidcClientsListResponse{Total: len(items), Items: items}}, nil
}

func (a *api) oidcClientCreate(ctx context.Context, in *oidcClientsCreateInput) (*oidcClientCreateOutput, error) {
	if _, err := a.oidcProviderOrErr(); err != nil {
		return nil, err
	}
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	input, validErr := oidc.NormalizeClientInput(oidc.ClientInput{
		ClientID:             in.Body.ClientID,
		Name:                 in.Body.Name,
		Kind:                 in.Body.Kind,
		RealmScope:           in.Body.RealmScope,
		RedirectURIs:         in.Body.RedirectURIs,
		PostLogoutRedirects:  in.Body.PostLogoutRedirectURIs,
		BackchannelLogoutURI: in.Body.BackchannelLogoutURI,
		Scopes:               in.Body.Scopes,
		RequirePKCE:          in.Body.RequirePKCE,
	})
	if validErr != nil {
		return nil, oidcClientValidationError(validErr)
	}
	clientID, idErr := oidc.ValidateClientID(input.ClientID)
	if idErr != nil {
		return nil, oidcClientValidationError(idErr)
	}
	input.ClientID = clientID
	if _, existsErr := a.queries.GetOIDCClientByClientID(ctx, clientID); existsErr == nil {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "client_id 已存在").
			WithHint("client_id 全局唯一，请换一个标识")
	}

	var secret *string
	var secretHash *string
	if input.Kind == "confidential" {
		plain, randErr := oidc.NewClientSecret()
		if randErr != nil {
			return nil, internalError(a.logger, "generate client secret", randErr)
		}
		hash := oidc.HashSecretHex(plain)
		secret, secretHash = &plain, &hash
	}
	meta := requestMetaFrom(ctx)

	var created sqlcgen.InsertOIDCClientRow
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, insErr := q.InsertOIDCClient(ctx, sqlcgen.InsertOIDCClientParams{
			ClientID:               input.ClientID,
			Name:                   input.Name,
			Kind:                   input.Kind,
			RealmScope:             input.RealmScope,
			RedirectUris:           input.RedirectURIs,
			PostLogoutRedirectUris: input.PostLogoutRedirects,
			BackchannelLogoutUri:   optionalString(input.BackchannelLogoutURI),
			Scopes:                 input.Scopes,
			RequirePkce:            input.RequirePKCE,
			SecretHash:             secretHash,
			CreatedBy:              stringPtr(snap.AccountID),
		})
		if insErr != nil {
			return insErr
		}
		created = row
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  stringPtr(snap.AccountID),
			ActorName:  snap.Account.Username,
			EventType:  "oauth.client.create",
			Summary:    audit.Summary("oauth.client.create", ""),
			Severity:   audit.SeverityInfo,
			TargetKind: "oidc_client",
			TargetID:   stringPtr(input.ClientID),
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"clientId":     input.ClientID,
				"name":         input.Name,
				"kind":         input.Kind,
				"realmScope":   input.RealmScope,
				"scopes":       input.Scopes,
				"requirePkce":  input.RequirePKCE,
				"redirectUris": input.RedirectURIs,
			},
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "client_id 已存在")
		}
		return nil, internalError(a.logger, "create oidc client", err)
	}
	dto := oidcClientDTO{
		ClientID:               input.ClientID,
		Name:                   input.Name,
		Kind:                   input.Kind,
		RealmScope:             input.RealmScope,
		RedirectURIs:           input.RedirectURIs,
		PostLogoutRedirectURIs: input.PostLogoutRedirects,
		BackchannelLogoutURI:   input.BackchannelLogoutURI,
		Scopes:                 input.Scopes,
		RequirePKCE:            input.RequirePKCE,
		HasSecret:              secretHash != nil,
		CreatedAt:              created.CreatedAt.Time,
		UpdatedAt:              created.CreatedAt.Time,
	}
	creator := snap.Account.Username
	dto.CreatedBy = &creator
	return &oidcClientCreateOutput{
		CacheControl: "no-store",
		Body: oidcClientSecretResponse{
			Client: dto,
			Secret: secret,
		},
	}, nil
}

func (a *api) oidcClientGet(ctx context.Context, in *oidcClientsGetInput) (*oidcClientGetOutput, error) {
	if _, err := a.oidcProviderOrErr(); err != nil {
		return nil, err
	}
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	client, loadErr := a.loadOIDCClient(ctx, in.ClientID)
	if loadErr != nil {
		return nil, loadErr
	}
	return &oidcClientGetOutput{Body: clientDTO(client)}, nil
}

func (a *api) oidcClientUpdate(ctx context.Context, in *oidcClientsUpdateInput) (*oidcClientGetOutput, error) {
	if _, err := a.oidcProviderOrErr(); err != nil {
		return nil, err
	}
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	current, loadErr := a.loadOIDCClient(ctx, in.ClientID)
	if loadErr != nil {
		return nil, loadErr
	}
	input := oidc.ClientInput{
		ClientID:             current.ClientID,
		Name:                 current.Name,
		Kind:                 current.Kind,
		RealmScope:           current.RealmScope,
		RedirectURIs:         current.RegisteredRedirects,
		PostLogoutRedirects:  current.PostLogoutRedirects,
		BackchannelLogoutURI: current.BackchannelLogoutURI,
		Scopes:               current.Scopes,
		RequirePKCE:          current.RequirePKCE,
	}
	if in.Body.Name != nil {
		input.Name = *in.Body.Name
	}
	if in.Body.RedirectURIs != nil {
		input.RedirectURIs = *in.Body.RedirectURIs
	}
	if in.Body.PostLogoutRedirectURIs != nil {
		input.PostLogoutRedirects = *in.Body.PostLogoutRedirectURIs
	}
	if in.Body.BackchannelLogoutURI != nil {
		input.BackchannelLogoutURI = *in.Body.BackchannelLogoutURI
	}
	if in.Body.RealmScope != nil {
		input.RealmScope = *in.Body.RealmScope
	}
	if in.Body.Scopes != nil {
		input.Scopes = *in.Body.Scopes
	}
	if in.Body.RequirePKCE != nil {
		input.RequirePKCE = *in.Body.RequirePKCE
	}
	disabled := current.Disabled
	if in.Body.Disabled != nil {
		disabled = *in.Body.Disabled
	}
	normalized, validErr := oidc.NormalizeClientInput(input)
	if validErr != nil {
		return nil, oidcClientValidationError(validErr)
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		updated, updErr := q.UpdateOIDCClient(ctx, sqlcgen.UpdateOIDCClientParams{
			Name:                   normalized.Name,
			RedirectUris:           normalized.RedirectURIs,
			PostLogoutRedirectUris: normalized.PostLogoutRedirects,
			BackchannelLogoutUri:   optionalString(normalized.BackchannelLogoutURI),
			Scopes:                 normalized.Scopes,
			RequirePkce:            normalized.RequirePKCE,
			Disabled:               disabled,
			RealmScope:             normalized.RealmScope,
			ClientID:               current.ClientID,
		})
		if updErr != nil {
			return updErr
		}
		if updated == 0 {
			return errOIDCClientNotFound
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  stringPtr(snap.AccountID),
			ActorName:  snap.Account.Username,
			EventType:  "oauth.client.update",
			Summary:    audit.Summary("oauth.client.update", ""),
			Severity:   audit.SeverityInfo,
			TargetKind: "oidc_client",
			TargetID:   stringPtr(current.ClientID),
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta: map[string]any{
				"clientId":     current.ClientID,
				"realmScope":   normalized.RealmScope,
				"scopes":       normalized.Scopes,
				"requirePkce":  normalized.RequirePKCE,
				"disabled":     disabled,
				"redirectUris": normalized.RedirectURIs,
			},
		})
	})
	if err != nil {
		if errors.Is(err, errOIDCClientNotFound) {
			return nil, oidcClientNotFoundError()
		}
		return nil, internalError(a.logger, "update oidc client", err)
	}
	updated, loadErr := a.loadOIDCClient(ctx, current.ClientID)
	if loadErr != nil {
		return nil, loadErr
	}
	return &oidcClientGetOutput{Body: clientDTO(updated)}, nil
}

func (a *api) oidcClientDisable(ctx context.Context, in *oidcClientsDisableInput) (*oidcClientOKOutput, error) {
	if _, err := a.oidcProviderOrErr(); err != nil {
		return nil, err
	}
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	client, loadErr := a.loadOIDCClient(ctx, in.ClientID)
	if loadErr != nil {
		return nil, loadErr
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, updErr := q.DisableOIDCClient(ctx, client.ClientID); updErr != nil {
			return updErr
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  stringPtr(snap.AccountID),
			ActorName:  snap.Account.Username,
			EventType:  "oauth.client.disable",
			Summary:    audit.Summary("oauth.client.disable", ""),
			Severity:   audit.SeverityWarning,
			TargetKind: "oidc_client",
			TargetID:   stringPtr(client.ClientID),
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta:       map[string]any{"clientId": client.ClientID},
		})
	})
	if err != nil {
		return nil, internalError(a.logger, "disable oidc client", err)
	}
	return &oidcClientOKOutput{Body: oidcClientOKResponse{OK: true}}, nil
}

func (a *api) oidcClientRotateSecret(ctx context.Context, in *oidcClientsRotateInput) (*oidcClientCreateOutput, error) {
	if _, err := a.oidcProviderOrErr(); err != nil {
		return nil, err
	}
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	client, loadErr := a.loadOIDCClient(ctx, in.ClientID)
	if loadErr != nil {
		return nil, loadErr
	}
	if client.Kind != "confidential" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "public 客户端没有 client secret").
			WithHint("public 客户端只用 PKCE 认证")
	}
	plain, randErr := oidc.NewClientSecret()
	if randErr != nil {
		return nil, internalError(a.logger, "generate client secret", randErr)
	}
	hash := oidc.HashSecretHex(plain)
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, updErr := q.RotateOIDCClientSecret(ctx, sqlcgen.RotateOIDCClientSecretParams{
			SecretHash: hash,
			ClientID:   client.ClientID,
		}); updErr != nil {
			return updErr
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  stringPtr(snap.AccountID),
			ActorName:  snap.Account.Username,
			EventType:  "oauth.client.rotate_secret",
			Summary:    audit.Summary("oauth.client.rotate_secret", ""),
			Severity:   audit.SeverityWarning,
			TargetKind: "oidc_client",
			TargetID:   stringPtr(client.ClientID),
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			Meta:       map[string]any{"clientId": client.ClientID},
		})
	})
	if err != nil {
		return nil, internalError(a.logger, "rotate oidc client secret", err)
	}
	rotated, loadErr := a.loadOIDCClient(ctx, client.ClientID)
	if loadErr != nil {
		return nil, loadErr
	}
	dto := clientDTO(rotated)
	return &oidcClientCreateOutput{
		CacheControl: "no-store",
		Body:         oidcClientSecretResponse{Client: dto, Secret: &plain},
	}, nil
}

func (a *api) oidcConsentRevoke(ctx context.Context, in *oidcClientsDisableInput) (*oidcClientOKOutput, error) {
	provider, err := a.oidcProviderOrErr()
	if err != nil {
		return nil, err
	}
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	clientID := strings.TrimSpace(in.ClientID)
	if clientID == "" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "clientId 不能为空")
	}
	if _, revokeErr := provider.RevokeConsent(ctx, snap.AccountID, clientID); revokeErr != nil {
		return nil, internalError(a.logger, "revoke oidc consent", revokeErr)
	}
	// The consent row is gone, so the account-wide target query would no
	// longer include this client; notify it explicitly. Revoking consent ends
	// the authorization itself, so the RP must terminate every session for this
	// subject (sub-only, no sid).
	provider.NotifyBackchannelLogoutClient(snap.AccountID, clientID, "")
	return &oidcClientOKOutput{Body: oidcClientOKResponse{OK: true}}, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

var errOIDCClientNotFound = errors.New("httpapi: oidc client not found")

func (a *api) loadOIDCClient(ctx context.Context, clientID string) (oidc.Client, *apierr.Error) {
	id := strings.TrimSpace(clientID)
	if id == "" {
		return oidc.Client{}, oidcClientNotFoundError()
	}
	row, err := a.queries.GetOIDCClientByClientID(ctx, id)
	if isNoRows(err) {
		return oidc.Client{}, oidcClientNotFoundError()
	}
	if err != nil {
		return oidc.Client{}, internalError(a.logger, "load oidc client", err)
	}
	client := oidc.ClientFromRow(row)
	return client, nil
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func oidcClientNotFoundError() *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "OIDC 客户端不存在")
}

func oidcClientValidationError(err error) *apierr.Error {
	field, message := "", err.Error()
	var ve *oidc.ValidationError
	if errors.As(err, &ve) {
		field, message = ve.Field, ve.Message
	}
	e := apierr.New(http.StatusBadRequest, apierr.CodeValidation, "OIDC 客户端参数不合法："+message)
	if field != "" {
		e = e.WithDetails(apierr.Detail{Message: message, Location: "body." + field})
	}
	return e
}

// notConfiguredError is the readable 503 for OIDC endpoints on a Hive without
// a configured provider.
func notConfiguredError() *apierr.Error {
	return apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "OIDC Provider 未配置").
		WithHint("请在服务端配置 OIDC_SIGNING_KEY 与 OIDC_ISSUER").
		WithAction("请联系管理员启用 OIDC")
}

func (a *api) oidcProviderOrErr() (*oidc.Provider, *apierr.Error) {
	if a.oidc == nil {
		return nil, notConfiguredError()
	}
	return a.oidc, nil
}

func stringPtr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
