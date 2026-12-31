// Security & operations slice: personal API tokens (/api/tokens), admin
// invite registrations, the audit read surface, auth settings and CLI browser
// authorization. Shared helpers live here; each domain keeps its handlers in
// security_<domain>.go so the slice stays reviewable without touching shared
// files (see openspec/changes/hive-go-rewrite/slices.md).
package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("security", registerSecurity) }

// Token lifecycle limits (ported from the Node implementation: default 30
// days, hard cap 90 days).
const (
	defaultTokenExpiresDays = 30
	maxTokenExpiresDays     = 90
	minTokenExpiresDays     = 1
)

// tokenPlaintextPrefix marks personal access tokens; the prefix plus the first
// characters of the random body form the non-secret display prefix.
const (
	tokenPlaintextPrefix = "hive_"
	tokenRandomBytes     = 32
	tokenPrefixLength    = 12
	tokenNameMaxLength   = 64
)

// tokenScopeOrder is the v1 whitelist (the single source for default scopes,
// CLI scopes and validation). Keep it aligned with the console token dictionary:
// resource:action. mail:admin is only usable by an admin account (requireAdmin
// still enforces the role); it narrows an admin token, never elevates one.
// The unified tunnel model replaced the domains/tunnels pairs with tunnels:*.
//
// Self-service Webmail is split by blast radius: mail:read is read-only, while
// mail:write (drafts/labels/contacts/attachments) and mail:send (submission)
// are separate grants so a token cannot mail a stranger merely because it may
// save a draft. Scopes only narrow machine credentials; browser sessions still
// derive authority from the capability model.
var tokenScopeOrder = []string{
	"account:read",
	"dive:read",
	"dive:write",
	"models:read",
	"models:write",
	"tokenapi:read",
	"tokenapi:write",
	"tokenapi:reveal",
	"audit:read",
	"mail:read",
	"mail:write",
	"mail:send",
	"mail:admin",
	"sms:read",
	"sms:send",
	"sms:write",
	"domains:read",
	"domains:write",
	"pay:read",
	"pay:operate",
	"pay:secrets",
	"pay:reconcile",
	"pay:admin",
	"tunnels:read",
	"tunnels:write",
	"turn:read",
	"tokens:read",
	"tokens:write",
}

// Mail token scopes shared by the Webmail BFF gates and the admin mail
// handlers. Declared here so a typo cannot create a second spelling.
const (
	mailScopeRead  = "mail:read"
	mailScopeWrite = "mail:write"
	mailScopeSend  = "mail:send"
	mailScopeAdmin = "mail:admin"
)

var tokenScopeSet = func() map[string]bool {
	out := make(map[string]bool, len(tokenScopeOrder))
	for _, scope := range tokenScopeOrder {
		out[scope] = true
	}
	return out
}()

// cliAuthTTL is the one-time authorization code lifetime (the CLI waits ~120s;
// ten minutes leaves room for the browser round trip).
const cliAuthTTL = 10 * time.Minute

// cliTokenExpiresDays matches the personal token default.
const cliTokenExpiresDays = 30

// noStore is attached to every security operation: responses may carry
// one-time credential material (or describe credential state), so neither
// success nor error responses may be cached by an intermediary.
var noStore = huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
	ctx.SetHeader("Cache-Control", "no-store")
	next(ctx)
}}

// auditTypePrefixPattern mirrors the Node contract: only event-type characters,
// no wildcard/injection glyphs.
var auditTypePrefixPattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)

// newOpaqueToken returns a URL-safe random string with the given entropy.
func newOpaqueToken(randomBytes int) (string, error) {
	buf := make([]byte, randomBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// hashSecret is the single hashing convention for token/code material:
// lowercase sha256 hex. Plaintext never reaches the database or the logs.
func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// constantTimeEqual compares two short secrets without leaking their content
// through timing (length differences compare unequal immediately, which is
// public information anyway).
func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// isUniqueViolation maps PostgreSQL 23505 to the conflict branch.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// requireAdminConsole resolves an admin console principal: a browser admin
// session, or a CLI token minted through the browser-approved authorization
// exchange (issued_via=cli) for an admin account. Self-service PATs stay
// refused: the Node adminGuard never allowed a personal token to reach admin
// operations, and keeping that rule means a leaked self-service PAT cannot
// change global policy. CLI tokens are different by construction — the browser
// approval leg requires a live admin session, so the admin already consented
// explicitly and the issuance is audited.
func requireAdminConsole(ctx context.Context) (session.Snapshot, *apierr.Error) {
	snap, err := requireAdmin(ctx)
	if err != nil {
		return snap, err
	}
	if snap.TokenSession() {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "管理员操作不支持 API 令牌").
			WithHint("令牌登录会话不获得管理端权限").WithAction("请使用浏览器管理员会话，或经 `hive auth login` 授权")
	}
	if snap.Scoped() && snap.TokenIssuedVia != session.IssuedViaCLI {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "管理员操作不支持 API 令牌").
			WithHint("自服务 API 令牌只能访问个人资源").WithAction("请使用浏览器管理员会话，或经 `hive auth login` 授权")
	}
	return snap, nil
}

// pickTokenScopes validates and normalizes the requested scope list. An empty
// request means "the whole v1 whitelist"; unknown scopes are rejected (400)
// instead of being silently dropped. The result follows the whitelist order so
// storage and responses are deterministic.
func pickTokenScopes(requested []string) ([]string, *apierr.Error) {
	if len(requested) == 0 {
		out := make([]string, len(tokenScopeOrder))
		copy(out, tokenScopeOrder)
		return out, nil
	}
	seen := make(map[string]bool, len(requested))
	unknown := make([]string, 0)
	for _, scope := range requested {
		if !tokenScopeSet[scope] {
			unknown = append(unknown, scope)
			continue
		}
		seen[scope] = true
	}
	if len(unknown) > 0 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：scope 不在白名单（"+strings.Join(unknown, ", ")+"）").
			WithDetails(apierr.Detail{Message: "允许的 scope：" + strings.Join(tokenScopeOrder, ", "), Location: "body.scopes"})
	}
	out := make([]string, 0, len(seen))
	for _, scope := range tokenScopeOrder {
		if seen[scope] {
			out = append(out, scope)
		}
	}
	return out, nil
}

// validateTokenName applies the same 1..64 rune rule as the database CHECK.
func validateTokenName(raw string) (string, *apierr.Error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：请输入令牌名称").
			WithDetails(apierr.Detail{Message: "名称不能为空", Location: "body.name"})
	}
	if utf8.RuneCountInString(name) > tokenNameMaxLength {
		return "", apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：令牌名称过长").
			WithDetails(apierr.Detail{Message: "名称最多 64 个字符", Location: "body.name"})
	}
	return name, nil
}

// apiTokenDTO is the list/create/revoke projection. It never carries the
// plaintext or the hash: `start` is the non-secret display prefix.
type apiTokenDTO struct {
	ID          string     `json:"id" doc:"令牌 id"`
	Name        string     `json:"name" doc:"令牌名称"`
	Start       string     `json:"start" doc:"可辨识前缀（非凭据）"`
	Scopes      []string   `json:"scopes" doc:"令牌作用域"`
	ExpiresAt   *time.Time `json:"expiresAt" doc:"过期时间（null＝不过期）"`
	CreatedAt   time.Time  `json:"createdAt" doc:"创建时间"`
	LastRequest *time.Time `json:"lastRequest" doc:"最近使用时间（null＝从未使用）"`
}

func newAPITokenDTO(row sqlcgen.CreateAPITokenRow) apiTokenDTO {
	return apiTokenDTO{
		ID:          row.ID,
		Name:        row.Name,
		Start:       row.Prefix,
		Scopes:      nonNilStrings(row.Scopes),
		ExpiresAt:   timePtr(row.ExpiresAt),
		CreatedAt:   row.CreatedAt.Time,
		LastRequest: timePtr(row.LastUsedAt),
	}
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// tokenListSQL returns the caller's full, non-revoked token set. Revoked rows
// stay in the table (soft revoke) but must disappear from the console exactly
// like the Node implementation, where revoke deleted the row. There is no
// pagination by contract.
//
// TODO(sqlc): ListAPITokensForAccount (no revoked rows, no pagination).
const tokenListSQL = `
SELECT id::text, name, prefix, scopes, expires_at, last_used_at, created_at
FROM api_tokens
WHERE account_id = $1::text::uuid
  AND revoked_at IS NULL
  AND attachment_id IS NULL
ORDER BY created_at DESC, id DESC`

// tokenGetForUpdateSQL is the owner-scoped row lock used by revoke so the
// existence/state decision and the write share one transaction.
//
// TODO(sqlc): GetAPITokenForUpdate (owner-scoped).
const tokenGetForUpdateSQL = `
SELECT id::text, name, prefix, scopes, expires_at, last_used_at, revoked_at, created_at
FROM api_tokens
WHERE id = $1::text::uuid
  AND account_id = $2::text::uuid
  AND attachment_id IS NULL
FOR UPDATE`

type tokensListOutput struct {
	CacheControl string `header:"Cache-Control" doc:"一次性凭据相关响应禁止缓存"`
	Body         apiTokensResponse
}

type apiTokensResponse struct {
	Total int           `json:"total" doc:"令牌总数"`
	Items []apiTokenDTO `json:"items" doc:"令牌列表（永不含明文或哈希）"`
}

type tokensCreateInput struct {
	Body struct {
		Name          string   `json:"name" doc:"令牌名称（1-64 字符）"`
		Scopes        []string `json:"scopes,omitempty" doc:"作用域（缺省＝白名单全集）"`
		ExpiresInDays *int     `json:"expiresInDays,omitempty" doc:"有效天数（默认 30，上限 90）"`
	}
}

type tokensCreateResponse struct {
	Token  string      `json:"token" doc:"一次性明文令牌（仅此一次回显，请立即保存）"`
	APIKey apiTokenDTO `json:"apiKey" doc:"令牌元数据（不含明文/哈希）"`
}

type tokensCreateOutput struct {
	Status       int    `status:"201"`
	CacheControl string `header:"Cache-Control"`
	Body         tokensCreateResponse
}

type tokensRevokeInput struct {
	ID string `path:"id" doc:"令牌 id"`
}

type tokensRevokeResponse struct {
	OK      bool         `json:"ok" doc:"请求已处理"`
	Revoked bool         `json:"revoked" doc:"true＝本次吊销生效；false＝此前已吊销/不存在"`
	APIKey  *apiTokenDTO `json:"apiKey" doc:"被吊销的令牌元数据（未命中为 null）"`
}

type tokensRevokeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         tokensRevokeResponse
}

func registerSecurity(humaAPI huma.API, a *api) {
	registerSecurityTokens(humaAPI, a)
	registerSecurityInviteRegistrations(humaAPI, a)
	registerSecurityAudit(humaAPI, a)
	registerSecuritySettings(humaAPI, a)
	registerSecurityCLI(humaAPI, a)
}

func registerSecurityTokens(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "security-tokens-list",
		Method:      http.MethodGet,
		Path:        "/api/tokens",
		Summary:     "列出本人 API 令牌",
		Description: "返回当前账号的全部未吊销令牌（含已过期）。列表永不包含明文或哈希，只回显非敏感前缀。",
		Tags:        []string{"security", "tokens"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.listTokens)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "security-tokens-create",
		Method:      http.MethodPost,
		Path:        "/api/tokens",
		Summary:     "创建本人 API 令牌",
		Description: "生成 hive_ 前缀的一次性明文令牌；库内只存 sha256 哈希、前缀与 scope。明文仅本响应出现一次，创建与审计同事务。",
		Tags:        []string{"security", "tokens"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 409, 500, 503},
	}, a.createToken)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "security-tokens-revoke",
		Method:      http.MethodDelete,
		Path:        "/api/tokens/{id}",
		Summary:     "吊销本人 API 令牌",
		Description: "按属主吊销（软删除）。非属主与不存在统一 404；已吊销时幂等返回 revoked=false。吊销与审计同事务。",
		Tags:        []string{"security", "tokens"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.revokeToken)
}

func (a *api) listTokens(ctx context.Context, _ *struct{}) (*tokensListOutput, error) {
	snap, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if scopeErr := requireScope(ctx, "tokens:read"); scopeErr != nil {
		return nil, scopeErr
	}
	if snap.Account.Realm != "internal" {
		a.auditFailedGate(ctx, snap, "capability.denied", "realm_external", map[string]any{"capability": "tokens:read"})
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该功能仅对内部账号开放").
			WithHint("外部账号不可访问内部资源")
	}

	rows, queryErr := a.pool.Query(ctx, tokenListSQL, snap.AccountID)
	if queryErr != nil {
		return nil, internalError(a.logger, "list api tokens", queryErr)
	}
	defer rows.Close()

	items := make([]apiTokenDTO, 0)
	for rows.Next() {
		var (
			id         string
			name       string
			prefix     string
			scopes     []string
			expiresAt  pgtype.Timestamptz
			lastUsedAt pgtype.Timestamptz
			createdAt  pgtype.Timestamptz
		)
		if scanErr := rows.Scan(&id, &name, &prefix, &scopes, &expiresAt, &lastUsedAt, &createdAt); scanErr != nil {
			return nil, internalError(a.logger, "scan api token", scanErr)
		}
		items = append(items, apiTokenDTO{
			ID:          id,
			Name:        name,
			Start:       prefix,
			Scopes:      nonNilStrings(scopes),
			ExpiresAt:   timePtr(expiresAt),
			CreatedAt:   createdAt.Time,
			LastRequest: timePtr(lastUsedAt),
		})
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, internalError(a.logger, "iterate api tokens", rowsErr)
	}

	return &tokensListOutput{
		CacheControl: "no-store",
		Body:         apiTokensResponse{Total: len(items), Items: items},
	}, nil
}

func (a *api) createToken(ctx context.Context, in *tokensCreateInput) (*tokensCreateOutput, error) {
	snap, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	// Any token-derived principal is refused before scope checks: a token-login
	// browser session or an attachment token (Bearer) must never mint a fresh
	// self_service PAT (which would outlive revocation/rotation and escape the
	// scopes of the origin token). Only interactive browser logins create PATs.
	if snap.TokenSession() {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "令牌会话不能创建新的 API 令牌").
			WithHint("令牌登录会话受原令牌作用域封顶，不能签发新令牌").
			WithAction("请使用 FDE2E 账号或 Passkey 浏览器登录后创建令牌")
	}
	if snap.TokenIssuedVia == session.IssuedViaAttachment {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "挂靠令牌不能创建新的 API 令牌").
			WithHint("挂靠令牌只能经挂靠接口轮换，不能自建自服务令牌").
			WithAction("请联系受托方或管理员经挂靠管理轮换令牌")
	}
	if scopeErr := requireScope(ctx, "tokens:write"); scopeErr != nil {
		return nil, scopeErr
	}
	if snap.Account.Realm != "internal" {
		a.auditFailedGate(ctx, snap, "capability.denied", "realm_external", map[string]any{"capability": "tokens:write"})
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该功能仅对内部账号开放").
			WithHint("外部账号不可访问内部资源")
	}

	name, nameErr := validateTokenName(in.Body.Name)
	if nameErr != nil {
		return nil, nameErr
	}
	scopes, scopeErr := pickTokenScopes(in.Body.Scopes)
	if scopeErr != nil {
		return nil, scopeErr
	}
	days := defaultTokenExpiresDays
	if in.Body.ExpiresInDays != nil {
		days = *in.Body.ExpiresInDays
		if days < minTokenExpiresDays || days > maxTokenExpiresDays {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"参数校验失败：过期天数须在 1–90 天").
				WithDetails(apierr.Detail{Message: "有效期 1-90 天", Location: "body.expiresInDays"})
		}
	}

	plaintext, randErr := newOpaqueToken(tokenRandomBytes)
	if randErr != nil {
		return nil, internalError(a.logger, "generate api token", randErr)
	}
	plaintext = tokenPlaintextPrefix + plaintext
	if len(plaintext) < tokenPrefixLength {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "令牌生成失败，请稍后重试")
	}
	prefix := plaintext[:tokenPrefixLength]
	expiresAt := time.Now().Add(time.Duration(days) * 24 * time.Hour)
	meta := requestMetaFrom(ctx)
	actor := snap.Account

	var created sqlcgen.CreateAPITokenRow
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, createErr := q.CreateAPIToken(ctx, sqlcgen.CreateAPITokenParams{
			AccountID: snap.AccountID,
			Name:      name,
			Prefix:    prefix,
			TokenHash: hashSecret(plaintext),
			Scopes:    scopes,
			ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
			IssuedVia: session.IssuedViaSelfService,
		})
		if createErr != nil {
			return createErr
		}
		created = row
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID,
			ActorName: actor.Username,
			EventType: "token.create",
			Summary:   audit.Summary("token.create", ""),
			Severity:  audit.SeverityInfo,
			IP:        meta.IP,
			UserAgent: meta.UserAgent,
			Meta: map[string]any{
				"tokenId":   row.ID,
				"name":      row.Name,
				"scopes":    scopes,
				"expiresAt": expiresAt,
			},
		})
	})
	if txErr != nil {
		if isUniqueViolation(txErr) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "令牌创建冲突，请重试")
		}
		return nil, internalError(a.logger, "create api token", txErr)
	}

	return &tokensCreateOutput{
		Status:       http.StatusCreated,
		CacheControl: "no-store",
		Body: tokensCreateResponse{
			Token:  plaintext,
			APIKey: newAPITokenDTO(created),
		},
	}, nil
}

func (a *api) revokeToken(ctx context.Context, in *tokensRevokeInput) (*tokensRevokeOutput, error) {
	snap, err := requireSession(ctx)
	if err != nil {
		return nil, err
	}
	if scopeErr := requireScope(ctx, "tokens:write"); scopeErr != nil {
		return nil, scopeErr
	}
	if snap.Account.Realm != "internal" {
		a.auditFailedGate(ctx, snap, "capability.denied", "realm_external", map[string]any{"capability": "tokens:write"})
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该功能仅对内部账号开放").
			WithHint("外部账号不可访问内部资源")
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, tokenNotFound()
	}
	meta := requestMetaFrom(ctx)
	actor := snap.Account

	tx, beginErr := a.pool.Begin(ctx)
	if beginErr != nil {
		return nil, internalError(a.logger, "begin token revoke transaction", beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	qtx := a.queries.WithTx(tx)

	var (
		id         string
		name       string
		prefix     string
		scopes     []string
		expiresAt  pgtype.Timestamptz
		lastUsedAt pgtype.Timestamptz
		revokedAt  pgtype.Timestamptz
		createdAt  pgtype.Timestamptz
	)
	loadErr := tx.QueryRow(ctx, tokenGetForUpdateSQL, in.ID, snap.AccountID).Scan(
		&id, &name, &prefix, &scopes, &expiresAt, &lastUsedAt, &revokedAt, &createdAt,
	)
	if errors.Is(loadErr, pgx.ErrNoRows) {
		return nil, tokenNotFound()
	}
	if loadErr != nil {
		return nil, internalError(a.logger, "load api token for revoke", loadErr)
	}

	revoked := !revokedAt.Valid
	var revokedDTO *apiTokenDTO
	if revoked {
		row, revokeErr := qtx.RevokeAPIToken(ctx, sqlcgen.RevokeAPITokenParams{
			TokenID:   in.ID,
			AccountID: snap.AccountID,
		})
		if errors.Is(revokeErr, pgx.ErrNoRows) {
			// The row changed between the lock and the update: treat it as an
			// idempotent no-op (the caller's target is gone/revoked already).
			revoked = false
		} else if revokeErr != nil {
			return nil, internalError(a.logger, "revoke api token", revokeErr)
		} else {
			dto := apiTokenDTO{
				ID:          row.ID,
				Name:        row.Name,
				Start:       row.Prefix,
				Scopes:      nonNilStrings(scopes),
				ExpiresAt:   timePtr(expiresAt),
				CreatedAt:   createdAt.Time,
				LastRequest: timePtr(lastUsedAt),
			}
			revokedDTO = &dto
		}
	}

	auditMeta := map[string]any{"tokenId": in.ID, "name": name, "revoked": revoked}
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID: &snap.AccountID,
		ActorName: actor.Username,
		EventType: "token.revoke",
		Summary:   audit.Summary("token.revoke", ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      auditMeta,
	}); auditErr != nil {
		a.logger.Error("audit write failed; refusing token revoke", "error", auditErr, "account_id", snap.AccountID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "令牌吊销失败，请稍后重试").
			WithHint("本次吊销未能写入审计，已回滚")
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "commit token revoke", commitErr)
	}

	return &tokensRevokeOutput{
		CacheControl: "no-store",
		Body:         tokensRevokeResponse{OK: true, Revoked: revoked, APIKey: revokedDTO},
	}, nil
}

func tokenNotFound() *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "令牌不存在").
		WithHint("令牌可能已被删除，或不属于当前账号")
}

// encodeJSONValue marshals a settings value for the jsonb column.
func encodeJSONValue(value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

// formatInt64 renders a bigint id as a JSON string (JS precision safety).
func formatInt64(value int64) string { return strconv.FormatInt(value, 10) }
