// AI 员工直达（agent-quick-access, change feat-agent-default-quick-access）
//
// Owner 需求：「HiveOwner 作为超级管理员，默认权限上是挂靠了所有的 AI 员工……
// 它可以直接在员工管理的菜单那边，可以直接进行 account、hive、mail 的访问（这个
// 行为和超级管理员没关系，有挂靠关系，菜单中就会有这个东西）」。
//
// 本文件承载两块共享能力：
//   - 默认挂靠解析（defaultMentorID）：HIVE_ADMIN_USERNAME 指定且命中 active
//     internal human admin 时用它，否则回退最早创建的 active internal human admin，
//     都没有则返回空（调用方跳过默认挂靠）；
//   - 可推导挂靠令牌（attachmentTokenPlaintext）：明文由令牌行 id + AUTH_SECRET
//     经 HKDF 隔离标签 + HMAC-SHA256 确定性推导，数据库仍只存 token_hash。因此
//     受托方浏览器会话随时可以重新取得可用的快速登录链接（无需落库明文）。
//
// 新端点 GET /api/agent-quick-access：仅 internal 浏览器会话；按 mentor 关系（而非
// admin 身份）返回有效挂靠，并在同一事务内幂等确保每个挂靠有一枚可推导的有效令牌
// （无则签发、旧随机令牌升级轮换、过期续期）；明文只出现在响应里，绝不写日志/审计。
package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// attachmentTokenDeriveLabel binds the derived plaintext to the attachment-token
// namespace only: a MAC over any other input (or under another label) can never
// equal a token plaintext.
const attachmentTokenDeriveLabel = "attachment-token\x00"

// errAttachmentTokenRace marks a unique-violation on the attachment token
// partial index (a concurrent writer slipped past the row lock); the handler
// retries the transaction once instead of surfacing a 500.
var errAttachmentTokenRace = errors.New("attachment token unique race")

// errAttachmentSkipped marks one attachment that became inactive (expired or
// revoked) between the list read and the row lock. The list loops skips that
// row instead of failing the whole request.
var errAttachmentSkipped = errors.New("attachment inactive during quick access")

// ---------------------------------------------------------------------------
// Default mentor resolution
// ---------------------------------------------------------------------------

// defaultMentorID resolves the default HiveOwner mentor for a new AI employee
// inside the caller's transaction. Preference:
//  1. cfg.AdminUsername (HIVE_ADMIN_USERNAME) when it matches an active
//     internal human admin;
//  2. the earliest created (created_at ASC, id ASC) active internal human admin;
//  3. "" when no qualifying admin exists (caller skips the default attachment).
func (a *api) defaultMentorID(ctx context.Context, q *sqlcgen.Queries) (string, error) {
	if name := normalizeAdminUsername(a.cfg.AdminUsername); name != "" {
		admin, err := q.GetInternalAdminByUsername(ctx, name)
		if err == nil {
			return admin.ID, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
	}
	admin, err := q.GetEarliestInternalAdmin(ctx)
	if err == nil {
		return admin.ID, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return "", err
}

func normalizeAdminUsername(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// attachmentActiveAfterLock is the pure post-lock activity predicate: an
// attachment still active at `now` (not revoked, not expired). Kept as a named
// helper so the quick-access skip behaviour (per-row skip, never a whole-list
// 404) is unit-testable on the exact boundary without a database.
func attachmentActiveAfterLock(expiresAt pgtype.Timestamptz, revoked bool, now time.Time) bool {
	if revoked {
		return false
	}
	if expiresAt.Valid && !expiresAt.Time.After(now) {
		return false
	}
	return true
}

// utcTimePtr renders a nullable timestamp in UTC for the quick-access DTO
// (all DTO timestamps are UTC; created_at/expires_at otherwise keep the pgx
// session local offset).
func utcTimePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

// ---------------------------------------------------------------------------
// Deterministic attachment-token derivation
// ---------------------------------------------------------------------------

// agentQuickTokenKey derives the HMAC key from AUTH_SECRET (isolated HKDF
// label) or returns a readable 503 when the deployment secret is missing or
// too short. The secret must never be replaced by an empty key.
func (a *api) agentQuickTokenKey() ([]byte, *apierr.Error) {
	key, err := endpointcrypto.DeriveAgentQuickTokenKey(a.cfg.AuthSecret)
	if err != nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"服务未配置访问令牌密钥，暂时不能签发或展示快速登录链接").
			WithHint("请联系管理员配置 AUTH_SECRET（至少 32 位）")
	}
	return key, nil
}

// attachmentTokenPlaintext deterministically derives the attachment token
// plaintext from the token row id: "hive_" + base64url(HMAC-SHA256(key,
// "attachment-token\x00"+tokenID)) (32-byte MAC -> 43 chars, 48 total).
func attachmentTokenPlaintext(key []byte, tokenID string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(attachmentTokenDeriveLabel))
	mac.Write([]byte(tokenID))
	return tokenPlaintextPrefix + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// newUUIDv4 returns a random UUIDv4 string (token ids are generated app-side so
// the derivation input is known before the insert).
func newUUIDv4() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	buf[6] = (buf[6] & 0x0f) | 0x40 // version 4
	buf[8] = (buf[8] & 0x3f) | 0x80 // variant RFC 4122
	h := hex.EncodeToString(buf)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32], nil
}

// attachmentTokenExpiry applies the platform rule for attachment tokens: the
// default lifetime (or requested days), never later than the attachment expiry.
// ok=false means the attachment is already expired.
func attachmentTokenExpiry(now time.Time, days int, attachmentExpires pgtype.Timestamptz) (time.Time, bool) {
	expiresAt := now.Add(time.Duration(days) * 24 * time.Hour)
	if attachmentExpires.Valid && attachmentExpires.Time.Before(expiresAt) {
		expiresAt = attachmentExpires.Time
	}
	if !expiresAt.After(now) {
		return time.Time{}, false
	}
	return expiresAt, true
}

// resolveAttachmentScopesTx validates requested scopes against the whitelist
// and the AI employee's current capabilities inside the caller's tx (mirrors
// resolveAttachmentScopes; quick-access passes requested=nil for the default
// capability-bounded set).
func (a *api) resolveAttachmentScopesTx(ctx context.Context, q *sqlcgen.Queries, agentID string, requested []string) ([]string, *apierr.Error) {
	rows, err := q.ListEffectiveCapabilities(ctx, agentID)
	if err != nil {
		return nil, internalError(a.logger, "list AI employee capabilities", err)
	}
	held := make(map[string]bool, len(rows))
	for _, row := range rows {
		held[row.Slug] = true
	}
	if len(requested) == 0 {
		out := make([]string, 0, len(tokenScopeOrder))
		for _, scope := range tokenScopeOrder {
			if attachmentScopeForbidden(scope) {
				continue
			}
			req := scopeRequiredCapability(scope)
			if req == "" || moduleCapabilitySatisfied(held, req) {
				out = append(out, scope)
			}
		}
		if len(out) == 0 {
			out = []string{"account:read"}
		}
		return out, nil
	}
	picked, scopeErr := pickTokenScopes(requested)
	if scopeErr != nil {
		return nil, scopeErr
	}
	for _, scope := range picked {
		if attachmentScopeForbidden(scope) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"参数校验失败：挂靠令牌不能声明 scope "+scope).
				WithDetails(apierr.Detail{Message: "tokens:read / tokens:write 不允许授予挂靠令牌", Location: "body.scopes"})
		}
		req := scopeRequiredCapability(scope)
		if req == "" || moduleCapabilitySatisfied(held, req) {
			continue
		}
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：AI 员工缺少对应能力，不能声明 scope "+scope).
			WithDetails(apierr.Detail{Message: "该 scope 需要 AI 员工当前持有 " + req + " 能力", Location: "body.scopes"})
	}
	return picked, nil
}

// createDerivedAttachmentTokenTx creates the attachment token row with an
// app-side UUIDv4 id and the deterministically derived plaintext. The returned
// plaintext is the only copy; only its sha256 hash is persisted.
func (a *api) createDerivedAttachmentTokenTx(ctx context.Context, q *sqlcgen.Queries, key []byte, agentAccountID, attachmentID string, scopes []string, expiresAt time.Time) (sqlcgen.CreateAttachmentTokenRow, string, error) {
	tokenID, idErr := newUUIDv4()
	if idErr != nil {
		return sqlcgen.CreateAttachmentTokenRow{}, "", idErr
	}
	plaintext := attachmentTokenPlaintext(key, tokenID)
	if len(plaintext) < tokenPrefixLength {
		return sqlcgen.CreateAttachmentTokenRow{}, "", errors.New("derived attachment token too short")
	}
	agent, loadErr := q.GetAccountByID(ctx, agentAccountID)
	if loadErr != nil {
		return sqlcgen.CreateAttachmentTokenRow{}, "", loadErr
	}
	created, createErr := q.CreateAttachmentToken(ctx, sqlcgen.CreateAttachmentTokenParams{
		ID:           tokenID,
		AccountID:    agentAccountID,
		Name:         attachmentTokenName(agent.Username),
		Prefix:       plaintext[:tokenPrefixLength],
		TokenHash:    hashSecret(plaintext),
		Scopes:       scopes,
		ExpiresAt:    pgtype.Timestamptz{Time: expiresAt, Valid: true},
		AttachmentID: attachmentID,
	})
	if createErr != nil {
		if isUniqueViolation(createErr) {
			return sqlcgen.CreateAttachmentTokenRow{}, "", errAttachmentTokenRace
		}
		return sqlcgen.CreateAttachmentTokenRow{}, "", createErr
	}
	return created, plaintext, nil
}

// ---------------------------------------------------------------------------
// GET /api/agent-quick-access
// ---------------------------------------------------------------------------

type agentQuickAccessItemDTO struct {
	ID                     string     `json:"id" doc:"挂靠 id"`
	AgentAccountID         string     `json:"agentAccountId" doc:"被挂靠 AI 员工账号 id"`
	AgentUsername          string     `json:"agentUsername" doc:"被挂靠 AI 员工用户名"`
	AgentDisplayName       string     `json:"agentDisplayName" doc:"被挂靠 AI 员工显示名"`
	CreatedAt              time.Time  `json:"createdAt" doc:"挂靠创建时间"`
	ExpiresAt              *time.Time `json:"expiresAt" nullable:"true" doc:"挂靠到期时间（null＝不过期）"`
	QuickLoginToken        string     `json:"quickLoginToken" doc:"可推导快速登录令牌明文（仅本响应，no-store；不写审计/日志）"`
	QuickLoginTokenPrefix  string     `json:"quickLoginTokenPrefix" doc:"令牌可辨识前缀（非凭据）"`
	QuickLoginTokenExpires *time.Time `json:"quickLoginTokenExpiresAt" nullable:"true" doc:"令牌到期时间"`
}

type agentQuickAccessResponse struct {
	Items []agentQuickAccessItemDTO `json:"items" doc:"当前账号作为受托方的有效挂靠（含可推导快速登录令牌）"`
}

type agentQuickAccessOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         agentQuickAccessResponse
}

func init() { registerAPISlice("agent-quick-access", registerAgentQuickAccess) }

func registerAgentQuickAccess(humaAPI huma.API, a *api) {
	// hive-cli:ignore: AI 员工直达返回可推导的挂靠令牌明文（快速登录链接），仅限受托方浏览器会话（令牌会话与机器凭据 403）；CLI 不得打印 AI 员工明文令牌，管理面用 hive accounts agent-attachments
	huma.Register(humaAPI, huma.Operation{
		OperationID: "agent-quick-access-list",
		Method:      http.MethodGet,
		Path:        "/api/agent-quick-access",
		Summary:     "列出我挂靠的 AI 员工与直达链接令牌",
		Description: "仅 internal 浏览器会话（令牌会话、机器凭据、external 403）：按当前账号的受托关系（mentor_account_id，与是否 admin 无关）返回有效挂靠；同一事务内为每个挂靠幂等确保一枚由令牌 id 确定性推导的有效令牌（无则签发、旧随机令牌升级轮换、过期续期），响应含令牌明文（no-store），明文与完整链接绝不进入审计或日志。",
		Tags:        []string{"agent-attachments"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 409, 500, 503},
	}, a.listAgentQuickAccess)
}

// listAgentQuickAccess returns the caller's active mentor attachments with a
// working derived quick-login token for each.
func (a *api) listAgentQuickAccess(ctx context.Context, _ *struct{}) (*agentQuickAccessOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	// The response carries plaintext tokens: only an ordinary browser session
	// may obtain them. Token-login sessions (scoped) and machine credentials
	// are refused so a token can never re-derive or extend itself.
	if snap.Scoped() {
		return nil, attachmentBrowserOnly()
	}
	if snap.Account.Realm != "internal" {
		a.auditFailedGate(ctx, snap, "capability.denied", "realm_external", map[string]any{"capability": "agent.quick_access"})
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该功能仅对内部账号开放").
			WithHint("外部账号不可访问内部资源")
	}
	key, keyErr := a.agentQuickTokenKey()
	if keyErr != nil {
		return nil, keyErr
	}

	// Bounded retry: only a unique-index race (a concurrent issue outside the
	// attachment row lock) is retried once; every other error returns at once.
	var items []agentQuickAccessItemDTO
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		result, err := a.listAgentQuickAccessOnce(ctx, snap, key)
		if err == nil {
			items = result
			lastErr = nil
			break
		}
		lastErr = err
		if !errors.Is(err, errAttachmentTokenRace) {
			break
		}
	}
	if lastErr != nil {
		if errors.Is(lastErr, errAttachmentTokenRace) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "访问令牌正在被其他操作更新，请稍后重试").
				WithHint("请刷新页面重新获取直达链接")
		}
		var ae *apierr.Error
		if errors.As(lastErr, &ae) {
			return nil, ae
		}
		return nil, internalError(a.logger, "list agent quick access", lastErr)
	}

	return &agentQuickAccessOutput{
		CacheControl: "no-store",
		Body:         agentQuickAccessResponse{Items: items},
	}, nil
}

// listAgentQuickAccessOnce runs the list + ensure pass in one transaction.
func (a *api) listAgentQuickAccessOnce(ctx context.Context, snap session.Snapshot, key []byte) ([]agentQuickAccessItemDTO, error) {
	tx, beginErr := a.pool.Begin(ctx)
	if beginErr != nil {
		return nil, internalError(a.logger, "begin agent quick access", beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	qtx := a.queries.WithTx(tx)

	rows, listErr := qtx.ListActiveAttachmentsForMentor(ctx, snap.AccountID)
	if listErr != nil {
		return nil, listErr
	}
	items := make([]agentQuickAccessItemDTO, 0, len(rows))
	now := time.Now()

	for _, row := range rows {
		// Serialise per attachment inside the tx (same lock every other token
		// mutation takes) so repeated/concurrent calls converge on one token.
		locked, lockErr := qtx.GetAgentAttachmentForUpdate(ctx, row.ID)
		if errors.Is(lockErr, pgx.ErrNoRows) {
			continue
		}
		if lockErr != nil {
			return nil, lockErr
		}
		if !attachmentActiveAfterLock(locked.ExpiresAt, locked.RevokedAt.Valid, now) || locked.MentorAccountID != snap.AccountID {
			continue
		}
		agent, agentErr := qtx.GetAccountByID(ctx, locked.AgentAccountID)
		if errors.Is(agentErr, pgx.ErrNoRows) {
			continue
		}
		if agentErr != nil {
			return nil, agentErr
		}
		if agent.Realm != "internal" || agent.ActorKind != "agent" || agent.Status != "active" {
			continue
		}

		plaintext, prefix, tokenExpiresAt, ensureErr := a.ensureDerivedAttachmentTokenTx(ctx, qtx, snap, key, locked, agent.ID, now)
		if errors.Is(ensureErr, errAttachmentSkipped) {
			continue
		}
		if ensureErr != nil {
			return nil, ensureErr
		}
		items = append(items, agentQuickAccessItemDTO{
			ID:                     locked.ID,
			AgentAccountID:         agent.ID,
			AgentUsername:          agent.Username,
			AgentDisplayName:       agent.DisplayName,
			CreatedAt:              row.CreatedAt.Time.UTC(),
			ExpiresAt:              utcTimePtr(locked.ExpiresAt),
			QuickLoginToken:        plaintext,
			QuickLoginTokenPrefix:  prefix,
			QuickLoginTokenExpires: tokenExpiresAt,
		})
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "commit agent quick access", commitErr)
	}
	return items, nil
}

// ensureDerivedAttachmentTokenTx makes sure the attachment has an active token
// whose plaintext is the deterministic derivation of its row id. Outcomes:
//   - active derived token exists -> reuse (idempotent; no writes, no audit);
//   - active legacy random token -> revoke + re-issue derived (audit rotate,
//     reason quick_access_upgrade);
//   - no active token (missing or expired unrevoked) -> revoke leftovers +
//     issue derived (audit issue, reason quick_access).
func (a *api) ensureDerivedAttachmentTokenTx(
	ctx context.Context,
	qtx *sqlcgen.Queries,
	snap session.Snapshot,
	key []byte,
	row sqlcgen.GetAgentAttachmentForUpdateRow,
	agentID string,
	now time.Time,
) (plaintext string, prefix string, expiresAt *time.Time, err error) {
	existing, getErr := qtx.GetUnrevokedAttachmentTokenForUpdate(ctx, row.ID)
	hasExisting := getErr == nil
	if getErr != nil && !errors.Is(getErr, pgx.ErrNoRows) {
		return "", "", nil, getErr
	}

	if hasExisting && (!existing.ExpiresAt.Valid || existing.ExpiresAt.Time.After(now)) {
		expected := attachmentTokenPlaintext(key, existing.ID)
		if hashSecret(expected) == existing.TokenHash {
			// Active derived token: return it unchanged (idempotent).
			var exp *time.Time
			if existing.ExpiresAt.Valid {
				t := existing.ExpiresAt.Time.UTC()
				exp = &t
			}
			return expected, existing.Prefix, exp, nil
		}
		// Legacy random token (its hash is not the derivation): upgrade by
		// rotating it inside the same tx so the old plaintext stops working.
		exp, ok := attachmentTokenExpiry(now, defaultTokenExpiresDays, row.ExpiresAt)
		if !ok {
			return "", "", nil, errAttachmentSkipped
		}
		scopes, scopeErr := a.resolveAttachmentScopesTx(ctx, qtx, agentID, nil)
		if scopeErr != nil {
			return "", "", nil, scopeErr
		}
		revoked, revokeErr := qtx.RevokeAttachmentTokens(ctx, row.ID)
		if revokeErr != nil {
			return "", "", nil, revokeErr
		}
		revokedIDs := make([]string, 0, len(revoked))
		for _, tok := range revoked {
			revokedIDs = append(revokedIDs, tok.ID)
		}
		created, plain, createErr := a.createDerivedAttachmentTokenTx(ctx, qtx, key, row.AgentAccountID, row.ID, scopes, exp)
		if createErr != nil {
			return "", "", nil, createErr
		}
		if auditErr := audit.Insert(ctx, qtx, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "agent.attachment.token.rotate",
			Summary:    audit.Summary("agent.attachment.token.rotate", ""),
			Severity:   audit.SeverityInfo,
			IP:         requestMetaFrom(ctx).IP,
			UserAgent:  requestMetaFrom(ctx).UserAgent,
			TargetKind: "agent_attachment",
			TargetID:   &row.ID,
			Meta: map[string]any{
				"attachmentId":    row.ID,
				"agentAccountId":  row.AgentAccountID,
				"mentorAccountId": row.MentorAccountID,
				"tokenId":         created.ID,
				"tokenIds":        revokedIDs,
				"tokenPrefix":     created.Prefix,
				"scopes":          scopes,
				"expiresAt":       exp,
				"reason":          "quick_access_upgrade",
			},
		}); auditErr != nil {
			return "", "", nil, auditErr
		}
		t := exp.UTC()
		return plain, created.Prefix, &t, nil
	}

	// No active token: revoke any expired-but-unrevoked rows so the partial
	// unique index does not block the fresh derived token.
	if hasExisting {
		if _, revokeErr := qtx.RevokeAttachmentTokens(ctx, row.ID); revokeErr != nil {
			return "", "", nil, revokeErr
		}
	}
	exp, ok := attachmentTokenExpiry(now, defaultTokenExpiresDays, row.ExpiresAt)
	if !ok {
		return "", "", nil, errAttachmentSkipped
	}
	scopes, scopeErr := a.resolveAttachmentScopesTx(ctx, qtx, agentID, nil)
	if scopeErr != nil {
		return "", "", nil, scopeErr
	}
	created, plain, createErr := a.createDerivedAttachmentTokenTx(ctx, qtx, key, row.AgentAccountID, row.ID, scopes, exp)
	if createErr != nil {
		return "", "", nil, createErr
	}
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "agent.attachment.token.issue",
		Summary:    audit.Summary("agent.attachment.token.issue", ""),
		Severity:   audit.SeverityInfo,
		IP:         requestMetaFrom(ctx).IP,
		UserAgent:  requestMetaFrom(ctx).UserAgent,
		TargetKind: "agent_attachment",
		TargetID:   &row.ID,
		Meta: map[string]any{
			"attachmentId":    row.ID,
			"agentAccountId":  row.AgentAccountID,
			"mentorAccountId": row.MentorAccountID,
			"tokenId":         created.ID,
			"tokenPrefix":     created.Prefix,
			"scopes":          scopes,
			"expiresAt":       exp,
			"reason":          "quick_access",
		},
	}); auditErr != nil {
		return "", "", nil, auditErr
	}
	t := exp.UTC()
	return plain, created.Prefix, &t, nil
}
