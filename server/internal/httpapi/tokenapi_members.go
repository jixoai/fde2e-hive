package httpapi

// Token API member access (change feat-token-api-member-login).
//
// Members share the authorization-code substrate (token_api_codes rows with
// kind='member' + member_account_id, device seats, templates, WebSocket hub,
// usage/service proxy). The differences:
//   - the owner enables an existing enterprise member account by username;
//   - members log in with their own Hive credentials on the public
//     POST /api/token-api/member/login endpoint and receive a 30-day hm_ device
//     token (stored only as sha256);
//   - the WebSocket hello carries memberToken instead of the TK code;
//   - reveal refuses member rows (there is no usable authorization code).

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/auth"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	tokenAPIMemberTokenPrefix = "hm_"
	tokenAPIMemberTokenTTL    = 30 * 24 * time.Hour
)

// tokenAPILoadGuestCode is tokenAPILoadCode narrowed to kind='guest' for the
// code-scoped /codes/{id} endpoints (member rows live under /members/{id}).
func (a *api) tokenAPILoadGuestCode(ctx context.Context, snap session.Snapshot, id string) (tokenAPICodeRow, *apierr.Error) {
	row, apiErr := a.tokenAPILoadCode(ctx, snap, id)
	if apiErr != nil {
		return tokenAPICodeRow{}, apiErr
	}
	if row.Kind != "guest" {
		return tokenAPICodeRow{}, tokenAPINotFound("授权码不存在")
	}
	return row, nil
}

func (a *api) tokenAPILoadMember(ctx context.Context, snap session.Snapshot, id string) (tokenAPICodeRow, *apierr.Error) {
	row, apiErr := a.tokenAPILoadCode(ctx, snap, id)
	if apiErr != nil {
		if apiErr.Code == apierr.CodeNotFound {
			return tokenAPICodeRow{}, tokenAPINotFound("成员账号不存在")
		}
		return tokenAPICodeRow{}, apiErr
	}
	if row.Kind != "member" {
		return tokenAPICodeRow{}, tokenAPINotFound("成员账号不存在")
	}
	return row, nil
}

func (a *api) tokenAPIMemberDTO(ctx context.Context, row tokenAPICodeRow) (tokenAPICodeDTO, *apierr.Error) {
	devices, err := a.tokenAPILoadDevices(ctx, row.ID)
	if err != nil {
		return tokenAPICodeDTO{}, internalError(a.logger, "token-api: load member devices", err)
	}
	return a.tokenAPICodeDTO(ctx, row, devices)
}

func newTokenAPIMemberOutput(dto tokenAPICodeDTO) *tokenAPIMemberOutput {
	out := &tokenAPIMemberOutput{CacheControl: "no-store"}
	out.Body.Member = dto
	return out
}

func tokenAPIGenerateMemberToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return tokenAPIMemberTokenPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

func tokenAPIMemberTokenHash(token string) string {
	return hashSecret(token)
}

// ---------------------------------------------------------------------------
// member management handlers
// ---------------------------------------------------------------------------

func (a *api) tokenAPIListMembers(ctx context.Context, in *tokenAPIListInput) (*tokenAPICodesOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	accountID, apiErr := a.tokenAPIListAccountFilter(snap, in.All)
	if apiErr != nil {
		return nil, apiErr
	}
	var rows pgx.Rows
	var err error
	if accountID == "" {
		rows, err = a.pool.Query(ctx, `SELECT `+tokenAPICodeColumns+`
`+tokenAPICodeFrom+`
WHERE c.kind = 'member'
ORDER BY c.created_at DESC, c.id DESC`)
	} else {
		rows, err = a.pool.Query(ctx, `SELECT `+tokenAPICodeColumns+`
`+tokenAPICodeFrom+`
WHERE c.kind = 'member' AND c.account_id = $1::text::uuid
ORDER BY c.created_at DESC, c.id DESC`, accountID)
	}
	if err != nil {
		return nil, internalError(a.logger, "token-api: list members", err)
	}
	defer rows.Close()
	items := make([]tokenAPICodeDTO, 0)
	for rows.Next() {
		row, scanErr := tokenAPIScanCode(rows, false)
		if scanErr != nil {
			return nil, internalError(a.logger, "token-api: scan member", scanErr)
		}
		dto, dtoErr := a.tokenAPICodeDTO(ctx, row, nil)
		if dtoErr != nil {
			return nil, dtoErr
		}
		items = append(items, dto)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, internalError(a.logger, "token-api: iterate members", rowsErr)
	}
	out := &tokenAPICodesOutput{CacheControl: "no-store"}
	out.Body.Items = items
	return out, nil
}

type tokenAPIMemberTarget struct {
	ID          string
	Username    string
	DisplayName string
	Realm       string
	ActorKind   string
	Status      string
	InOrg       bool
}

func (a *api) tokenAPICreateMember(ctx context.Context, in *tokenAPIMemberCreateInput) (*tokenAPIMemberOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	username := auth.NormalizeUsername(in.Body.Username)
	if username == "" {
		return nil, tokenAPIValidation("请输入要启用的成员账号用户名", "body.username")
	}
	var target tokenAPIMemberTarget
	err := a.pool.QueryRow(ctx, `
SELECT a.id::text, a.username, a.display_name, a.realm, a.actor_kind, a.status,
       EXISTS (
         SELECT 1 FROM org_members om
         JOIN orgs o ON o.id = om.org_id
         JOIN org_members actor ON actor.org_id = o.id
         WHERE om.account_id = a.id AND om.status = 'active'
           AND o.status = 'active'
           AND actor.account_id = $2::text::uuid
           AND actor.status = 'active'
           AND actor.role IN ('owner', 'admin')
       )
FROM accounts a WHERE a.username = $1::text`, username, snap.AccountID).Scan(
		&target.ID, &target.Username, &target.DisplayName, &target.Realm, &target.ActorKind, &target.Status, &target.InOrg)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tokenAPIValidation("成员账号不存在：请检查用户名", "body.username")
	}
	if err != nil {
		return nil, internalError(a.logger, "token-api: load member target", err)
	}
	if target.ActorKind != "human" {
		return nil, tokenAPIValidation("只能启用人类账号作为 Token API 成员", "body.username").
			WithHint("AI 员工/agent 账号不能作为 Token API 成员")
	}
	if !tokenAPIAdminConsole(snap) {
		if target.Realm != "external" || target.ActorKind != "human" || !target.InOrg {
			return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能启用所属组织的企业成员账号").
				WithHint("目标账号不是当前账号所属组织的成员").
				WithAction("请选择所属组织的成员账号")
		}
	}
	if target.Status != "active" {
		return nil, tokenAPIValidation("只能启用处于启用状态的成员账号", "body.username").
			WithHint("该账号已被封禁，请先解除封禁")
	}

	name := strings.TrimSpace(in.Body.Name)
	if name == "" {
		name = strings.TrimSpace(target.DisplayName)
	}
	if name == "" {
		name = target.Username
	}
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
		return nil, tokenAPIValidation("成员显示名称须为 1–64 个字符", "body.name")
	}
	maxDevices := in.Body.MaxDevices
	if maxDevices == 0 {
		maxDevices = tokenAPIDefaultMaxDevices
	}
	maxDevices, apiErr = tokenAPIValidateMaxDevices(maxDevices)
	if apiErr != nil {
		return nil, apiErr
	}

	plaintext, err := tokenAPIGenerateCode()
	if err != nil {
		return nil, internalError(a.logger, "token-api: generate member code", err)
	}
	id, err := tokenAPINewUUID()
	if err != nil {
		return nil, internalError(a.logger, "token-api: uuid", err)
	}
	sealed, apiErr := tokenAPISealString(a, tokenAPICodeAADPrefix+id, plaintext)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var existingStatus string
	err = tx.QueryRow(ctx, `
SELECT status FROM token_api_codes WHERE kind = 'member' AND member_account_id = $1::text::uuid FOR UPDATE`,
		target.ID).Scan(&existingStatus)
	switch {
	case err == nil:
		return nil, memberAlreadyEnabledError(existingStatus)
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, internalError(a.logger, "token-api: check existing member", err)
	}
	var createdAt, updatedAt time.Time
	if err := tx.QueryRow(ctx, `
INSERT INTO token_api_codes (id, account_id, name, code_hash, code_sealed, max_devices, kind, member_account_id)
VALUES ($1::text::uuid, $2::text::uuid, $3, $4, $5, $6, 'member', $7::text::uuid)
RETURNING created_at, updated_at`,
		id, snap.AccountID, name, tokenAPICodeHash(plaintext), sealed, maxDevices, target.ID).Scan(&createdAt, &updatedAt); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, memberAlreadyEnabledError("")
		}
		return nil, internalError(a.logger, "token-api: insert member", err)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.member.create", id, map[string]any{
		"name": name, "maxDevices": maxDevices,
		"memberAccountId": target.ID, "memberUsername": target.Username,
	}); err != nil {
		return nil, internalError(a.logger, "token-api: audit member create", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit member create", err)
	}
	row := tokenAPICodeRow{
		ID: id, AccountID: snap.AccountID, Kind: "member",
		MemberAccountID: &target.ID, MemberUsername: &target.Username, MemberDisplayName: &target.DisplayName,
		Name: name, CodeSealed: sealed, Status: "active", MaxDevices: maxDevices,
		Params: map[string]string{}, CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
	dto, dtoErr := a.tokenAPICodeDTO(ctx, row, []tokenAPIDeviceDTO{})
	if dtoErr != nil {
		return nil, dtoErr
	}
	return newTokenAPIMemberOutput(dto), nil
}

func memberAlreadyEnabledError(status string) *apierr.Error {
	hint := "一个成员账号全局只能在一个工作区启用 Token API"
	if status == "revoked" {
		hint = "该成员账号存在已注销的 Token API 记录，请恢复原记录"
	}
	return apierr.New(http.StatusConflict, apierr.CodeConflict, "该成员账号已启用 Token API").
		WithHint(hint).WithAction("请刷新列表或恢复已有记录")
}

func (a *api) tokenAPIGetMember(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPIMemberOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadMember(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	dto, apiErr := a.tokenAPIMemberDTO(ctx, row)
	if apiErr != nil {
		return nil, apiErr
	}
	return newTokenAPIMemberOutput(dto), nil
}

func (a *api) tokenAPIUpdateMember(ctx context.Context, in *tokenAPIMemberUpdateInput) (*tokenAPIMemberOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadMember(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	name := row.Name
	if in.Body.Name != nil {
		candidate := strings.TrimSpace(*in.Body.Name)
		if n := utf8.RuneCountInString(candidate); n < 1 || n > 64 {
			return nil, tokenAPIValidation("成员显示名称须为 1–64 个字符", "body.name")
		}
		name = candidate
	}
	maxDevices := row.MaxDevices
	if in.Body.MaxDevices != nil {
		maxDevices, apiErr = tokenAPIValidateMaxDevices(*in.Body.MaxDevices)
		if apiErr != nil {
			return nil, apiErr
		}
		if maxDevices < row.DeviceCount {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
				fmt.Sprintf("已绑定 %d 台设备，席位上限不能低于 %d", row.DeviceCount, row.DeviceCount)).
				WithHint("请先解绑多余设备再降低上限")
		}
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := tx.QueryRow(ctx, `
SELECT max_devices FROM token_api_codes WHERE id = $1::text::uuid FOR UPDATE`, row.ID).Scan(new(int)); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, tokenAPINotFound("成员账号不存在")
		}
		return nil, internalError(a.logger, "token-api: lock member for update", err)
	}
	var boundDevices int
	if err := tx.QueryRow(ctx, `
SELECT count(*) FROM token_api_devices WHERE code_id = $1::text::uuid`, row.ID).Scan(&boundDevices); err != nil {
		return nil, internalError(a.logger, "token-api: count member devices", err)
	}
	if in.Body.MaxDevices != nil && maxDevices < boundDevices {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
			fmt.Sprintf("已绑定 %d 台设备，席位上限不能低于 %d", boundDevices, boundDevices)).
			WithHint("请先解绑多余设备再降低上限")
	}
	if _, err := tx.Exec(ctx, `
UPDATE token_api_codes SET name = $2, max_devices = $3, updated_at = now()
WHERE id = $1::text::uuid`, row.ID, name, maxDevices); err != nil {
		return nil, internalError(a.logger, "token-api: update member", err)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.member.update", row.ID, map[string]any{
		"name": name, "maxDevices": maxDevices,
	}); err != nil {
		return nil, internalError(a.logger, "token-api: audit member update", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit member update", err)
	}
	row, apiErr = a.tokenAPILoadMember(ctx, snap, row.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	a.tokenAPIHub.broadcastSeats(ctx, a, row.ID, nil)
	dto, apiErr := a.tokenAPIMemberDTO(ctx, row)
	if apiErr != nil {
		return nil, apiErr
	}
	return newTokenAPIMemberOutput(dto), nil
}

func (a *api) tokenAPISetMemberStatus(ctx context.Context, snap session.Snapshot, id, status string) (*tokenAPIMemberOutput, error) {
	row, apiErr := a.tokenAPILoadMember(ctx, snap, id)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if status == "revoked" {
		if _, err := tx.Exec(ctx, `
UPDATE token_api_codes SET status = 'revoked', revoked_at = now(), updated_at = now()
WHERE id = $1::text::uuid`, row.ID); err != nil {
			return nil, internalError(a.logger, "token-api: revoke member", err)
		}
		if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.member.revoke", row.ID, map[string]any{
			"name": row.Name,
		}); err != nil {
			return nil, internalError(a.logger, "token-api: audit member revoke", err)
		}
	} else {
		if _, err := tx.Exec(ctx, `
UPDATE token_api_codes SET status = 'active', revoked_at = NULL, updated_at = now()
WHERE id = $1::text::uuid`, row.ID); err != nil {
			return nil, internalError(a.logger, "token-api: restore member", err)
		}
		if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.member.restore", row.ID, map[string]any{
			"name": row.Name,
		}); err != nil {
			return nil, internalError(a.logger, "token-api: audit member restore", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit member status", err)
	}
	if status == "revoked" {
		a.tokenAPIHub.closeCode(row.ID, "revoked")
	}
	row, apiErr = a.tokenAPILoadMember(ctx, snap, row.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	dto, apiErr := a.tokenAPIMemberDTO(ctx, row)
	if apiErr != nil {
		return nil, apiErr
	}
	return newTokenAPIMemberOutput(dto), nil
}

func (a *api) tokenAPIRevokeMember(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPIMemberOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	return a.tokenAPISetMemberStatus(ctx, snap, in.ID, "revoked")
}

func (a *api) tokenAPIRestoreMember(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPIMemberOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	return a.tokenAPISetMemberStatus(ctx, snap, in.ID, "active")
}

func (a *api) tokenAPIDeleteMember(ctx context.Context, in *tokenAPICodeIDInput) (*tokenAPICodeDeleteOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadMember(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM token_api_codes WHERE id = $1::text::uuid`, row.ID); err != nil {
		return nil, internalError(a.logger, "token-api: delete member", err)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.member.delete", row.ID, map[string]any{
		"name": row.Name,
	}); err != nil {
		return nil, internalError(a.logger, "token-api: audit member delete", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit member delete", err)
	}
	a.tokenAPIHub.closeCode(row.ID, "revoked")
	out := &tokenAPICodeDeleteOutput{CacheControl: "no-store"}
	out.Body.OK = true
	return out, nil
}

func (a *api) tokenAPIUnbindMemberDevice(ctx context.Context, in *tokenAPIDeviceIDInput) (*tokenAPIDeviceDeleteOutput, error) {
	snap, apiErr := a.tokenAPIRequireScope(ctx, tokenAPIScopeWrite)
	if apiErr != nil {
		return nil, apiErr
	}
	row, apiErr := a.tokenAPILoadMember(ctx, snap, in.ID)
	if apiErr != nil {
		return nil, apiErr
	}
	deviceID := strings.TrimSpace(in.DeviceID)
	if !tokenAPIDeviceIDPattern.MatchString(deviceID) {
		return nil, tokenAPIValidation("设备 id 不合法", "path.deviceId")
	}
	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
DELETE FROM token_api_devices WHERE code_id = $1::text::uuid AND device_id = $2::text`, row.ID, deviceID)
	if err != nil {
		return nil, internalError(a.logger, "token-api: unbind member device", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, tokenAPINotFound("设备不存在")
	}
	if _, err := tx.Exec(ctx, `
DELETE FROM token_api_member_tokens WHERE access_id = $1::text::uuid AND device_id = $2::text`, row.ID, deviceID); err != nil {
		return nil, internalError(a.logger, "token-api: delete member device token", err)
	}
	if err := a.tokenAPIAudit(ctx, qtx, snap, "token-api.member.unbind", row.ID, map[string]any{
		"name": row.Name, "deviceId": deviceID,
	}); err != nil {
		return nil, internalError(a.logger, "token-api: audit member unbind", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit member unbind", err)
	}
	a.tokenAPIHub.closeDevice(row.ID, deviceID, "unbound")
	a.tokenAPIHub.broadcastSeats(ctx, a, row.ID, nil)
	out := &tokenAPIDeviceDeleteOutput{CacheControl: "no-store"}
	out.Body.OK = true
	return out, nil
}

// ---------------------------------------------------------------------------
// public member login
// ---------------------------------------------------------------------------

func (a *api) tokenAPIMemberLogin(ctx context.Context, in *tokenAPIMemberLoginInput) (*tokenAPIMemberLoginOutput, error) {
	meta := requestMetaFrom(ctx)
	ident, apiErr := parseLoginIdentifier(in.Body.Identifier)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.enforceLoginRateLimit(ctx, ident.normalized, meta); apiErr != nil {
		return nil, apiErr
	}
	deviceID := strings.TrimSpace(in.Body.DeviceID)
	deviceSecret := in.Body.DeviceSecret
	if !tokenAPIDeviceIDPattern.MatchString(deviceID) {
		return nil, tokenAPIValidation("设备 id 不合法（8–128 位字母数字 . _ : -）", "body.deviceId")
	}
	if len(deviceSecret) < 8 || len(deviceSecret) > 256 {
		return nil, tokenAPIValidation("设备凭据缺失或不合法（8–256 字符）", "body.deviceSecret")
	}
	name := tokenAPITruncateRunes(tokenAPICleanText(in.Body.Name, 64), 64)
	platform := tokenAPITruncateRunes(tokenAPICleanText(in.Body.Platform, 32), 32)
	appVersion := tokenAPITruncateRunes(tokenAPICleanText(in.Body.AppVersion, 64), 64)

	fail := func(accountID *string, reason string) *apierr.Error {
		if auditErr := a.auditLoginFailure(ctx, accountID, ident.normalized, "member", reason, meta); auditErr != nil {
			return auditErr
		}
		return apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "账号或密码错误")
	}

	row, err := a.queries.GetAccountByIdentifier(ctx, sqlcgen.GetAccountByIdentifierParams{
		Username: ident.username,
		Email:    ident.email,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		if verifyErr := a.verifyDummyPassword(ctx, in.Body.Password); errors.Is(verifyErr, errPasswordVerifyBusy) {
			return nil, passwordVerifyBusyError("登录请求过于频繁，请稍后再试")
		}
		return nil, fail(nil, "invalid_credentials")
	}
	if err != nil {
		return nil, internalError(a.logger, "load account for member login", err)
	}
	valid, verifyErr := a.verifyPassword(ctx, in.Body.Password, row.PasswordHash)
	if errors.Is(verifyErr, errPasswordVerifyBusy) {
		return nil, passwordVerifyBusyError("登录请求过于频繁，请稍后再试")
	}
	if verifyErr != nil {
		a.logger.Error("stored password hash is malformed", "error", verifyErr, "account_id", row.ID)
		valid = false
	}
	if !valid {
		return nil, fail(&row.ID, "invalid_credentials")
	}
	// Banned accounts share the credential-failure response, matching the
	// normal Hive login semantics.
	if row.Status != "active" {
		return nil, fail(&row.ID, "banned")
	}
	// TokenAPI is a product app: enforce the full app-catalog status matrix
	// (public_off stop-service, internal_only, beta list, public_on auth/cap)
	// for external accounts. Internal accounts keep managing/iterating.
	if denial, gateErr := a.tokenAPIAppGateForExternal(ctx, row.ID, row.Realm, row.Username, "member-login"); gateErr != nil {
		return nil, gateErr
	} else if denial != nil {
		return nil, denial.apiError()
	}
	if row.CredentialExpiresAt.Valid && row.CredentialExpiresAt.Time.Before(time.Now()) {
		if auditErr := a.auditLoginFailure(ctx, &row.ID, ident.normalized, "member", "initial_password_expired", meta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusForbidden, apierr.CodeInitialPasswordExpired,
			"初始密码已过期，请联系管理员重置").WithAction("请联系管理员重置初始密码")
	}
	if row.MustChangePassword {
		if auditErr := a.auditLoginFailure(ctx, &row.ID, ident.normalized, "member", "password_change_required", meta); auditErr != nil {
			return nil, auditErr
		}
		return nil, apierr.New(http.StatusForbidden, apierr.CodePasswordChangeRequired,
			"首次登录须先在 account.fde2e.com 修改初始密码").
			WithAction("请先在 account.fde2e.com 完成首次改密，再登录 Token API")
	}

	tx, qtx, apiErr := a.tokenAPIBegin(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var accessID, codeStatus, ownerStatus, memberStatus, codeKind, memberRealm, memberActorKind string
	var maxDevices int
	var memberID string
	var memberInOwnerOrg bool
	// External members stay valid only while they are active, unexpired members
	// of an active organization owned/administered by the enabling account.
	// Internal human members (enabled by an admin) are checked without an org
	// requirement by tokenAPIMemberAccountAllowed.
	err = tx.QueryRow(ctx, `
SELECT c.id::text, c.kind, c.status, c.max_devices, c.member_account_id::text, a.status, m.status, m.realm, m.actor_kind,
       EXISTS (
         SELECT 1 FROM org_members om
         JOIN orgs o ON o.id = om.org_id
         WHERE om.account_id = c.member_account_id
           AND om.status = 'active'
           AND o.status = 'active'
           AND (om.expires_at IS NULL OR om.expires_at > now())
           AND (
             o.owner_account_id = c.account_id
             OR EXISTS (
               SELECT 1 FROM org_members actor
               WHERE actor.org_id = o.id
                 AND actor.account_id = c.account_id
                 AND actor.status = 'active'
                 AND (actor.expires_at IS NULL OR actor.expires_at > now())
                 AND actor.role IN ('owner', 'admin')
             )
             OR EXISTS (SELECT 1 FROM accounts ea WHERE ea.id = c.account_id AND ea.realm = 'internal' AND ea.role = 'admin')
           )
       ) AS member_in_owner_org
FROM token_api_codes c
JOIN accounts a ON a.id = c.account_id
JOIN accounts m ON m.id = c.member_account_id
WHERE c.kind = 'member' AND c.member_account_id = $1::text::uuid
FOR UPDATE OF c`, row.ID).Scan(&accessID, &codeKind, &codeStatus, &maxDevices, &memberID, &ownerStatus, &memberStatus, &memberRealm, &memberActorKind, &memberInOwnerOrg)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, memberNotEnabledError()
	}
	if err != nil {
		return nil, internalError(a.logger, "token-api: load member access for login", err)
	}
	if codeKind != "member" || memberID != row.ID {
		return nil, memberNotEnabledError()
	}
	if ownerStatus != "active" || memberStatus != "active" {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "账号已被禁用，请联系管理员")
	}
	if codeStatus == "revoked" {
		return nil, memberNotEnabledError()
	}
	if codeStatus != "active" {
		return nil, memberNotEnabledError()
	}
	// The member access stays valid for internal human accounts (admin-enabled)
	// or external human accounts that are still active members of an active
	// organization owned/administered by the access owner.
	if !tokenAPIMemberAccountAllowed(memberRealm, memberActorKind, memberInOwnerOrg) {
		a.auditTokenAPIMemberGate(ctx, row.ID, row.Username, accessID, "org_membership_invalid")
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden,
			"成员账号已不再属于该组织或组织已停用，Token API 访问已失效").
			WithHint("外部成员账号必须仍是组织所有者名下 active 组织的有效成员").
			WithAction("请联系管理员重新启用成员访问")
	}

	// Device seat binding (same semantics as tokenAPIBindDevice).
	digest := hashSecret(deviceSecret)
	var stored string
	err = tx.QueryRow(ctx, `
SELECT secret_hash FROM token_api_devices
WHERE code_id = $1::text::uuid AND device_id = $2::text`, accessID, deviceID).Scan(&stored)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		var count int
		if err := tx.QueryRow(ctx, `
SELECT count(*) FROM token_api_devices WHERE code_id = $1::text::uuid`, accessID).Scan(&count); err != nil {
			return nil, internalError(a.logger, "token-api: count member devices for login", err)
		}
		if count >= maxDevices {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
				fmt.Sprintf("设备席位已满（%d/%d）：请在后台解绑旧设备或提高席位上限后重试", count, maxDevices)).
				WithHint("达到设备上限").WithAction("请联系管理员解绑旧设备或提高席位上限")
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO token_api_devices (code_id, device_id, name, platform, app_version, secret_hash, last_seen_at)
VALUES ($1::text::uuid, $2::text, $3, $4, $5, $6, now())`,
			accessID, deviceID, name, platform, appVersion, digest); err != nil {
			return nil, internalError(a.logger, "token-api: insert member device", err)
		}
	case err != nil:
		return nil, internalError(a.logger, "token-api: load member device", err)
	default:
		if !constantTimeEqual(stored, digest) {
			return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden,
				"设备凭据不匹配：请检查设备身份或联系管理员解绑后重试")
		}
		if _, err := tx.Exec(ctx, `
UPDATE token_api_devices
SET name = $3, platform = $4, app_version = $5, last_seen_at = now(), updated_at = now()
WHERE code_id = $1::text::uuid AND device_id = $2::text`,
			accessID, deviceID, name, platform, appVersion); err != nil {
			return nil, internalError(a.logger, "token-api: update member device", err)
		}
	}

	plaintext, err := tokenAPIGenerateMemberToken()
	if err != nil {
		return nil, internalError(a.logger, "token-api: generate member token", err)
	}
	tokenHash := tokenAPIMemberTokenHash(plaintext)
	expiresAt := time.Now().Add(tokenAPIMemberTokenTTL)
	if _, err := tx.Exec(ctx, `
INSERT INTO token_api_member_tokens (access_id, member_account_id, device_id, token_hash, expires_at, last_used_at)
VALUES ($1::text::uuid, $2::text::uuid, $3::text, $4::text, $5::timestamptz, now())
ON CONFLICT (access_id, device_id) DO UPDATE
SET token_hash = EXCLUDED.token_hash, expires_at = EXCLUDED.expires_at,
    created_at = now(), last_used_at = now()`,
		accessID, row.ID, deviceID, tokenHash, expiresAt); err != nil {
		return nil, internalError(a.logger, "token-api: store member token", err)
	}
	accessTarget := accessID
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &row.ID,
		ActorName:  row.Username,
		EventType:  "token-api.member.login",
		TargetKind: "token-api",
		TargetID:   &accessTarget,
		Summary:    audit.Summary("token-api.member.login", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"accessId": accessID, "memberAccountId": row.ID, "deviceId": deviceID,
			"deviceName": name, "platform": platform, "appVersion": appVersion,
		},
	}); err != nil {
		a.logger.Error("audit write failed; refusing member login", "error", err, "account_id", row.ID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试").
			WithHint("本次登录未能写入审计，未签发令牌")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "token-api: commit member login", err)
	}
	// Best effort: keep a following mailbox password in step with Hive.

	accessRow, err := a.tokenAPILoadCodeByID(ctx, accessID)
	if err != nil {
		return nil, internalError(a.logger, "token-api: load member login access", err)
	}
	dto, apiErr := a.tokenAPIMemberDTO(ctx, accessRow)
	if apiErr != nil {
		return nil, apiErr
	}
	out := &tokenAPIMemberLoginOutput{CacheControl: "no-store"}
	out.Body.Token = plaintext
	out.Body.ExpiresAt = expiresAt
	out.Body.Access = dto
	return out, nil
}

// tokenAPIAppGateDenial describes a failed app-catalog status gate for an
// external account on the tokenapi product app. It is shared by the anonymous
// member login, the guest WebSocket handshake and the member WebSocket bind so
// every entry point applies the same status x realm matrix and audit fact.
type tokenAPIAppGateDenial struct {
	Reason  string
	WSCode  string
	Message string
	Hint    string
	Action  string
}

func (d *tokenAPIAppGateDenial) apiError() *apierr.Error {
	apiErr := apierr.New(http.StatusForbidden, apierr.CodeForbidden, d.Message)
	if d.Hint != "" {
		apiErr = apiErr.WithHint(d.Hint)
	}
	if d.Action != "" {
		apiErr = apiErr.WithAction(d.Action)
	}
	return apiErr
}

func (d *tokenAPIAppGateDenial) wsError() *tokenAPIWSError {
	return &tokenAPIWSError{Code: d.WSCode, Message: d.Message}
}

// tokenAPIAppGateForExternal evaluates the app-catalog matrix for an external
// account: public_off -> stop; internal_only -> 403; beta -> beta list (account
// or active unexpired org membership); public_on -> active app authorization or
// a granted allowed capability. Internal accounts bypass the gate (they keep
// managing/iterating in public_off per the app-catalog matrix). Every denial
// writes an app.access.denied failed audit fact.
func (a *api) tokenAPIAppGateForExternal(ctx context.Context, accountID, realm, actorName, scene string) (*tokenAPIAppGateDenial, *apierr.Error) {
	if realm == "internal" {
		return nil, nil
	}
	app, err := a.queries.GetApplicationByKey(ctx, "tokenapi")
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, internalError(a.logger, "token-api: load app status for gate", err)
	}
	deny := func(reason, wsCode, message, hint, action string) (*tokenAPIAppGateDenial, *apierr.Error) {
		meta := requestMetaFrom(ctx)
		accountPtr := accountID
		var target *string
		key := app.Key
		target = &key
		_ = audit.Insert(ctx, a.queries, audit.Event{
			AccountID: &accountPtr, ActorName: actorName, EventType: "app.access.denied",
			Summary: "TokenAPI 访问被拒绝：" + reason, Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed,
			TargetKind: "application", TargetID: target,
			Meta: map[string]any{"appKey": app.Key, "reason": reason, "realm": realm, "accountId": accountID, "scene": scene},
		})
		return &tokenAPIAppGateDenial{Reason: reason, WSCode: wsCode, Message: message, Hint: hint, Action: action}, nil
	}
	if !containsString(app.VisibleRealms, "external") {
		return deny("app_not_visible_realm", "app_unavailable", "该应用未对当前账号开放", "应用未声明对当前账号类型可见", "请联系管理员")
	}
	switch app.Status {
	case "public_off":
		return deny("app_status_public_off", "app_stopped", "TokenAPI 已停止服务", "应用当前停止对用户开放", "请联系管理员")
	case "internal_only":
		return deny("app_status_internal_only", "app_unavailable", "该应用未对当前账号开放", "应用当前仅对内部账号开放", "请联系管理员")
	case "beta":
		var inList bool
		err := a.pool.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM app_state_subjects s
  JOIN applications ap ON ap.id = s.app_id
  WHERE ap.key = 'tokenapi' AND (
    (s.subject_type = 'account' AND s.subject_id = $1::text::uuid)
    OR (s.subject_type = 'org' AND EXISTS (
      SELECT 1 FROM org_members om JOIN orgs o ON o.id = om.org_id
      WHERE om.org_id = s.subject_id AND om.account_id = $1::text::uuid
        AND om.status = 'active' AND o.status = 'active'
        AND (om.expires_at IS NULL OR om.expires_at > now())
    ))
  )
)`, accountID).Scan(&inList)
		if err != nil {
			return nil, internalError(a.logger, "token-api: beta list check", err)
		}
		if !inList {
			return deny("not_in_beta_list", "not_in_beta_list", "TokenAPI 仅对名单内客户开放", "当前账号或所属组织不在尝鲜名单内", "请联系管理员加入名单")
		}
	case "public_on":
		var authorized bool
		err := a.pool.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM app_authorizations z
  JOIN applications ap ON ap.id = z.app_id
  WHERE ap.key = 'tokenapi' AND z.status = 'active' AND (
    z.account_id = $1::text::uuid
    OR (z.org_id IS NOT NULL AND EXISTS (
      SELECT 1 FROM org_members om JOIN orgs o ON o.id = om.org_id
      WHERE om.org_id = z.org_id AND om.account_id = $1::text::uuid
        AND om.status = 'active' AND o.status = 'active'
        AND (om.expires_at IS NULL OR om.expires_at > now())
    ))
  )
)`, accountID).Scan(&authorized)
		if err != nil {
			return nil, internalError(a.logger, "token-api: app authorization check", err)
		}
		if !authorized {
			err := a.pool.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM applications ap
  WHERE ap.key = 'tokenapi' AND (
    EXISTS (
      SELECT 1 FROM capability_grants g
      WHERE g.account_id = $1::text::uuid
        AND g.capability_slug = ANY(ap.allowed_capabilities)
        AND (g.expires_at IS NULL OR g.expires_at > now())
    )
    OR EXISTS (
      SELECT 1 FROM org_capability_grants og
      JOIN orgs o ON o.id = og.org_id AND o.status = 'active'
      JOIN org_members om ON om.org_id = o.id AND om.account_id = $1::text::uuid
        AND om.status = 'active' AND (om.expires_at IS NULL OR om.expires_at > now())
      WHERE og.capability_slug = ANY(ap.allowed_capabilities)
        AND (og.expires_at IS NULL OR og.expires_at > now())
    )
  )
)`, accountID).Scan(&authorized)
			if err != nil {
				return nil, internalError(a.logger, "token-api: capability authorization check", err)
			}
		}
		if !authorized {
			return deny("app_not_authorized", "not_authorized", "尚未获得 TokenAPI 使用授权", "TokenAPI 需要应用授权或对应能力", "请联系管理员开通")
		}
	default:
		return deny("app_status_unavailable", "app_unavailable", "该应用未对当前账号开放", "", "请联系管理员")
	}
	return nil, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// auditTokenAPIMemberGate records a failed member access gate (org membership
// or realm change) for both the login and WebSocket paths.
func (a *api) auditTokenAPIMemberGate(ctx context.Context, memberAccountID, username, accessID, reason string) {
	meta := requestMetaFrom(ctx)
	fields := map[string]any{"reason": reason, "memberAccountId": memberAccountID, "appKey": "tokenapi"}
	var target *string
	if accessID != "" {
		fields["accessId"] = accessID
		target = &accessID
	}
	_ = audit.Insert(ctx, a.queries, audit.Event{
		AccountID: &memberAccountID, ActorName: username, EventType: "token-api.member.gate.denied",
		Summary: "Token API 成员访问被拒绝：" + reason, Severity: audit.SeverityWarning,
		IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed,
		TargetKind: "token-api", TargetID: target, Meta: fields,
	})
}

func memberNotEnabledError() *apierr.Error {
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden,
		"该成员账号尚未启用 Token API 或已注销，请联系管理员").
		WithHint("管理员需在 Token API 后台启用成员账号并保持状态为 active").
		WithAction("请联系管理员启用或恢复 Token API 成员访问")
}

// tokenAPIMemberAccountAllowed reports whether the account behind a member
// access may use Token API. Internal human accounts enabled by an admin are
// allowed without an organization membership (internal staff/self-use
// accounts predate the external-org model); external human members must still
// be an active, unexpired member of an active organization owned/administered
// by the access owner. Agents and unknown realms are rejected.
func tokenAPIMemberAccountAllowed(realm, actorKind string, memberInOwnerOrg bool) bool {
	if actorKind != "human" {
		return false
	}
	if realm == "internal" {
		return true
	}
	return realm == "external" && memberInOwnerOrg
}
