// Admin invite registrations: list / create / revoke. The redeemable plaintext is
// shown exactly once at creation; the database stores only its sha256 plus a
// short, non-secret display hint, so the console can never leak a usable code
// after the fact.
package httpapi

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
)

const (
	inviteCodeLength     = 16
	inviteMaxUsesCap     = 100
	inviteGrantsCap      = 50
	inviteNoteMaxLength  = 200
	inviteCodeHintLength = 4
)

// crockfordAlphabet is the uppercase, ambiguity-free base32 alphabet (no
// I/L/O/U) used by the Node invite codes. 256 is divisible by 32, so a random
// byte modulo len(alphabet) is unbiased.
const crockfordAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// inviteRegistrationDTO matches apps/web/src/lib/api.ts `InviteRegistration`. `code` is the one-time
// plaintext in the create response and the display hint (`****a1b2`) in every
// later read; the database only ever stores the hint, never the plaintext.
type inviteRegistrationDTO struct {
	ID        string     `json:"id" doc:"邀请注册 id"`
	Code      string     `json:"code" doc:"展示码：创建响应为一次性明文；列表/详情为不可兑换的提示码"`
	CreatedBy *string    `json:"createdBy" doc:"创建者账号 id（系统创建为 null）"`
	Note      *string    `json:"note" doc:"备注"`
	MaxUses   int        `json:"maxUses" doc:"最大可兑换次数"`
	UsedCount int        `json:"usedCount" doc:"已兑换次数"`
	Grants    []string   `json:"grants" doc:"兑换时预置的能力 slug"`
	ExpiresAt *time.Time `json:"expiresAt" doc:"过期时间（null＝不过期）"`
	RevokedAt *time.Time `json:"revokedAt" doc:"吊销时间（null＝未吊销）"`
	CreatedAt time.Time  `json:"createdAt" doc:"创建时间"`
	Status    string     `json:"status" enum:"active,revoked,expired,exhausted" doc:"派生状态"`
}

type inviteRegistrationsListInput struct {
	Page     int `query:"page" doc:"页码（从 1 开始）"`
	PageSize int `query:"pageSize" doc:"每页条数（1-100）"`
}

// inviteRegistrationsListResponse spells the pagination envelope out explicitly: huma's
// schema registry skips anonymous embedded structs, so embedding pageEnvelope
// would silently drop total/page/pageSize from the published contract.
type inviteRegistrationsListResponse struct {
	Total    int64                   `json:"total" doc:"符合条件的总条数"`
	Page     int                     `json:"page" doc:"当前页码（从 1 开始）"`
	PageSize int                     `json:"pageSize" doc:"每页条数（默认 20，上限 100）"`
	Items    []inviteRegistrationDTO `json:"items" doc:"邀请注册列表"`
}

type inviteRegistrationsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         inviteRegistrationsListResponse
}

type inviteRegistrationsCreateInput struct {
	Body struct {
		Note      *string  `json:"note,omitempty" doc:"备注（≤200 字）"`
		MaxUses   *int     `json:"maxUses,omitempty" doc:"最大兑换次数（1-100，默认 1）"`
		ExpiresAt *string  `json:"expiresAt,omitempty" doc:"过期时间（ISO 8601，必须是将来的时间）"`
		Grants    []string `json:"grants,omitempty" doc:"预置能力 slug（必须存在于能力目录）"`
	}
}

type inviteRegistrationsCreateResponse struct {
	InviteRegistration inviteRegistrationDTO `json:"inviteRegistration" doc:"新建的邀请注册（code 为展示提示，明文已随功能移除）"`
}

type inviteRegistrationsCreateOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         inviteRegistrationsCreateResponse
}

type inviteRegistrationsRevokeInput struct {
	ID string `path:"id" doc:"邀请注册 id"`
}

type inviteRegistrationsRevokeResponse struct {
	OK                 bool                  `json:"ok" doc:"请求已处理"`
	InviteRegistration inviteRegistrationDTO `json:"inviteRegistration" doc:"吊销后的邀请注册"`
}

type inviteRegistrationsRevokeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         inviteRegistrationsRevokeResponse
}

// inviteListSQL reads the console projection, including revoked_at (the sqlc
// read queries only expose a derived status, but the contract has a revokedAt
// field).
//
// TODO(sqlc): ListInviteRegistrationsForConsole (revoked_at included).
const inviteListSQL = `
SELECT
  i.id::text,
  i.code_hint,
  (COALESCE(i.created_by::text, ''))::text AS created_by,
  i.note,
  i.max_uses,
  i.used_count,
  i.grant_slugs,
  i.expires_at,
  i.revoked_at,
  i.created_at
FROM invite_registrations i
ORDER BY i.created_at DESC, i.id DESC
LIMIT $1::int
OFFSET $2::int`

// inviteInsertSQL writes the console-visible note in the same statement (the
// sqlc CreateInviteRegistration query predates the note column; migration 0010).
//
// TODO(sqlc): CreateInviteRegistrationWithNote.
const inviteInsertSQL = `
INSERT INTO invite_registrations (
  code_hash, code_hint, created_by, note, status, max_uses, grant_slugs, expires_at, created_at, realm
)
VALUES (
  $1::text, $2::text, $3::text::uuid, $4::text, 'active', $5::int, $6::text[], $7::timestamptz, now(), 'internal'
)
RETURNING
  id::text,
  code_hint,
  (COALESCE(created_by::text, ''))::text AS created_by,
  note,
  max_uses,
  used_count,
  grant_slugs,
  expires_at,
  revoked_at,
  created_at`

// inviteGetForUpdateSQL is the row lock used by revoke.
//
// TODO(sqlc): GetInviteRegistrationForUpdate (revoked_at included).
const inviteGetForUpdateSQL = `
SELECT
  i.id::text,
  i.code_hint,
  (COALESCE(i.created_by::text, ''))::text AS created_by,
  i.note,
  i.max_uses,
  i.used_count,
  i.grant_slugs,
  i.expires_at,
  i.revoked_at,
  i.created_at
FROM invite_registrations i
WHERE i.id = $1::text::uuid
FOR UPDATE`

func registerSecurityInviteRegistrations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "security-admin-invite-registrations-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/invite-registrations",
		Summary:     "列出邀请注册（管理员）",
		Description: "分页返回邀请注册；status 由吊销/过期/用尽派生。列表只回显展示提示码，绝不回显可兑换明文。",
		Tags:        []string{"security", "admin"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.listInviteRegistrations)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "security-admin-invite-registrations-create",
		Method:      http.MethodPost,
		Path:        "/api/admin/invite-registrations",
		Summary:     "创建邀请注册（管理员）",
		Description: "发起邀请注册并生成高熵邀请码（库内只存 sha256 与展示提示）；grants 必须是能力目录内的 slug。创建与审计同事务。",
		Tags:        []string{"security", "admin"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 409, 500, 503},
	}, a.createInviteRegistration)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "security-admin-invite-registrations-revoke",
		Method:      http.MethodPost,
		Path:        "/api/admin/invite-registrations/{id}/revoke",
		Summary:     "吊销邀请注册（管理员）",
		Description: "吊销未吊销的邀请注册；已吊销返回 409，不存在返回 404。吊销与审计同事务。",
		Tags:        []string{"security", "admin"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 500, 503},
	}, a.revokeInviteRegistration)
}

func (a *api) listInviteRegistrations(ctx context.Context, in *inviteRegistrationsListInput) (*inviteRegistrationsListOutput, error) {
	if _, err := requireAdminConsole(ctx); err != nil {
		return nil, err
	}
	page, pageSize, offset := normalizePage(in.Page, in.PageSize)

	total, countErr := a.queries.CountInviteRegistrations(ctx, nil)
	if countErr != nil {
		return nil, internalError(a.logger, "count invite registrations", countErr)
	}
	rows, queryErr := a.pool.Query(ctx, inviteListSQL, pageSize, offset)
	if queryErr != nil {
		return nil, internalError(a.logger, "list invite registrations", queryErr)
	}
	defer rows.Close()

	now := time.Now()
	items := make([]inviteRegistrationDTO, 0)
	for rows.Next() {
		dto, scanErr := scanInviteRegistrationRow(rows.Scan)
		if scanErr != nil {
			return nil, internalError(a.logger, "scan invite registration", scanErr)
		}
		dto.Status = deriveInviteRegistrationStatus(dto, now)
		items = append(items, dto)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, internalError(a.logger, "iterate invite registrations", rowsErr)
	}

	return &inviteRegistrationsListOutput{
		CacheControl: "no-store",
		Body: inviteRegistrationsListResponse{
			Total:    total,
			Page:     page,
			PageSize: pageSize,
			Items:    items,
		},
	}, nil
}

func (a *api) createInviteRegistration(ctx context.Context, in *inviteRegistrationsCreateInput) (*inviteRegistrationsCreateOutput, error) {
	snap, err := requireAdminConsole(ctx)
	if err != nil {
		return nil, err
	}

	var note *string
	if in.Body.Note != nil {
		trimmed := strings.TrimSpace(*in.Body.Note)
		if utf8.RuneCountInString(trimmed) > inviteNoteMaxLength {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：备注过长").
				WithDetails(apierr.Detail{Message: "备注最多 200 个字符", Location: "body.note"})
		}
		if trimmed != "" {
			note = &trimmed
		}
	}

	maxUses := 1
	if in.Body.MaxUses != nil {
		maxUses = *in.Body.MaxUses
		if maxUses < 1 || maxUses > inviteMaxUsesCap {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：使用次数须在 1-100 之间").
				WithDetails(apierr.Detail{Message: "最大兑换次数 1-100", Location: "body.maxUses"})
		}
	}

	var expiresAt *time.Time
	if in.Body.ExpiresAt != nil {
		parsed, ok := parseTimestampValue(*in.Body.ExpiresAt)
		if !ok {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：expiresAt 须为 ISO 8601 时间").
				WithDetails(apierr.Detail{Message: "示例：2026-12-01T00:00:00Z", Location: "body.expiresAt"})
		}
		if !parsed.After(time.Now()) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：expiresAt 必须是未来时间").
				WithDetails(apierr.Detail{Message: "请选择将来的过期时间", Location: "body.expiresAt"})
		}
		expiresAt = &parsed
	}

	grants, grantsErr := a.validateInviteRegistrationGrants(ctx, in.Body.Grants)
	if grantsErr != nil {
		return nil, grantsErr
	}

	code, codeErr := newInviteCode()
	if codeErr != nil {
		return nil, internalError(a.logger, "generate invite code", codeErr)
	}
	// Hash the same canonical form slice A computes when redeeming (see
	// normalizeInviteCode); for generated codes this is the identity transform.
	normalized, normalizeOK := normalizeInviteCode(code)
	if !normalizeOK {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "邀请码生成失败，请稍后重试")
	}
	hint := inviteCodeHint(normalized)

	meta := requestMetaFrom(ctx)
	operator := snap.Account
	var expiresParam pgtype.Timestamptz
	if expiresAt != nil {
		expiresParam = pgtype.Timestamptz{Time: *expiresAt, Valid: true}
	}
	createdBy := snap.AccountID

	tx, beginErr := a.pool.Begin(ctx)
	if beginErr != nil {
		return nil, internalError(a.logger, "begin invite registration create transaction", beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	qtx := a.queries.WithTx(tx)

	created, scanErr := scanInviteRegistrationRow(tx.QueryRow(ctx, inviteInsertSQL,
		hashSecret(normalized), hint, &createdBy, note, maxUses, grants, expiresParam,
	).Scan)
	if scanErr != nil {
		if isUniqueViolation(scanErr) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "邀请注册生成冲突，请重试")
		}
		return nil, internalError(a.logger, "create invite registration", scanErr)
	}

	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID: &snap.AccountID,
		ActorName: operator.Username,
		EventType: "invite.create",
		Summary:   audit.Summary("invite.create", ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta: map[string]any{
			"inviteId": created.ID,
			"maxUses":  created.MaxUses,
			"grants":   grants,
		},
	}); auditErr != nil {
		a.logger.Error("audit write failed; refusing invite registration create", "error", auditErr, "account_id", snap.AccountID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "邀请注册创建失败，请稍后重试").
			WithHint("本次创建未能写入审计，已回滚")
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "commit invite registration create", commitErr)
	}

	created.Status = "active"
	// Plaintext code: this response is the only place it ever appears. The row
	// (and every later read) carries only code_hint.
	created.Code = normalized
	return &inviteRegistrationsCreateOutput{
		CacheControl: "no-store",
		Body:         inviteRegistrationsCreateResponse{InviteRegistration: created},
	}, nil
}

func (a *api) revokeInviteRegistration(ctx context.Context, in *inviteRegistrationsRevokeInput) (*inviteRegistrationsRevokeOutput, error) {
	snap, err := requireAdminConsole(ctx)
	if err != nil {
		return nil, err
	}
	if !uuidPattern.MatchString(in.ID) {
		return nil, inviteRegistrationNotFound()
	}
	meta := requestMetaFrom(ctx)
	operator := snap.Account

	tx, beginErr := a.pool.Begin(ctx)
	if beginErr != nil {
		return nil, internalError(a.logger, "begin invite registration revoke transaction", beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	qtx := a.queries.WithTx(tx)

	var (
		id          string
		codeHint    string
		createdByID string
		note        pgtype.Text
		maxUses     int32
		usedCount   int32
		grants      []string
		expiresAt   pgtype.Timestamptz
		revokedAt   pgtype.Timestamptz
		createdAt   pgtype.Timestamptz
	)
	loadErr := tx.QueryRow(ctx, inviteGetForUpdateSQL, in.ID).Scan(
		&id, &codeHint, &createdByID, &note, &maxUses, &usedCount, &grants,
		&expiresAt, &revokedAt, &createdAt,
	)
	if errors.Is(loadErr, pgx.ErrNoRows) {
		return nil, inviteRegistrationNotFound()
	}
	if loadErr != nil {
		return nil, internalError(a.logger, "load invite registration for revoke", loadErr)
	}
	if revokedAt.Valid {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "邀请注册已吊销").
			WithHint("吊销是一次性动作，无需重复执行")
	}

	var revokedAtValue time.Time
	updateErr := tx.QueryRow(ctx,
		`UPDATE invite_registrations SET status = 'revoked', revoked_at = now()
		  WHERE id = $1::text::uuid AND status = 'active'
		  RETURNING revoked_at`, in.ID).Scan(&revokedAtValue)
	if errors.Is(updateErr, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "邀请注册已吊销")
	}
	if updateErr != nil {
		return nil, internalError(a.logger, "revoke invite registration", updateErr)
	}

	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID: &snap.AccountID,
		ActorName: operator.Username,
		EventType: "invite.revoke",
		Summary:   audit.Summary("invite.revoke", ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      map[string]any{"inviteId": id},
	}); auditErr != nil {
		a.logger.Error("audit write failed; refusing invite registration revoke", "error", auditErr, "account_id", snap.AccountID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "邀请注册吊销失败，请稍后重试").
			WithHint("本次吊销未能写入审计，已回滚")
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "commit invite registration revoke", commitErr)
	}

	dto := inviteRegistrationDTO{
		ID:        id,
		Code:      codeHint,
		CreatedBy: stringPtrOrNil(createdByID),
		Note:      textPtr(note),
		MaxUses:   int(maxUses),
		UsedCount: int(usedCount),
		Grants:    nonNilStrings(grants),
		ExpiresAt: timePtr(expiresAt),
		RevokedAt: &revokedAtValue,
		CreatedAt: createdAt.Time,
		Status:    "revoked",
	}
	return &inviteRegistrationsRevokeOutput{
		CacheControl: "no-store",
		Body:         inviteRegistrationsRevokeResponse{OK: true, InviteRegistration: dto},
	}, nil
}

// validateInviteRegistrationGrants requires every preset slug to exist in the capability
// catalog and dedupes while preserving the requested order.
func (a *api) validateInviteRegistrationGrants(ctx context.Context, requested []string) ([]string, *apierr.Error) {
	if len(requested) == 0 {
		return []string{}, nil
	}
	if len(requested) > inviteGrantsCap {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：预置能力过多").
			WithDetails(apierr.Detail{Message: "最多 50 项", Location: "body.grants"})
	}
	definitions, err := a.queries.ListCapabilityDefinitions(ctx)
	if err != nil {
		return nil, internalError(a.logger, "load capability catalog", err)
	}
	known := make(map[string]bool, len(definitions))
	for _, definition := range definitions {
		known[definition.Slug] = true
	}
	seen := make(map[string]bool, len(requested))
	out := make([]string, 0, len(requested))
	for _, slug := range requested {
		if !known[slug] {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"参数校验失败：能力不在目录内（"+slug+"）").
				WithDetails(apierr.Detail{Message: "grants 只能使用能力目录中的 slug", Location: "body.grants"})
		}
		if seen[slug] {
			continue
		}
		seen[slug] = true
		out = append(out, slug)
	}
	return out, nil
}

func inviteRegistrationNotFound() *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "邀请注册不存在")
}

func deriveInviteRegistrationStatus(invite inviteRegistrationDTO, now time.Time) string {
	switch {
	case invite.RevokedAt != nil:
		return "revoked"
	case invite.ExpiresAt != nil && !invite.ExpiresAt.After(now):
		return "expired"
	case invite.UsedCount >= invite.MaxUses:
		return "exhausted"
	default:
		return "active"
	}
}

// newInviteCode builds a canonical `XXXX-XXXX-XXXX-XXXX` Crockford base32
// code (80 bits of entropy). The canonical form is what gets hashed; callers
// redeeming a code must normalize case/separators with normalizeInviteCode.
func newInviteCode() (string, error) {
	buf := make([]byte, inviteCodeLength)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	var builder strings.Builder
	for i, b := range buf {
		if i > 0 && i%4 == 0 {
			builder.WriteByte('-')
		}
		builder.WriteByte(crockfordAlphabet[int(b)%len(crockfordAlphabet)])
	}
	return builder.String(), nil
}

// normalizeInviteCode is the canonical redeem/create normalization. It is a
// verbatim port of the Node reference (`apps/api/src/auth/tokens.ts`
// normalizeInviteCode: trim → upper → [\s_] → '-' → collapse '-' → trim '-')
// and MUST stay identical to slice A's authFlowNormalizeInviteCode: both sides
// hash this exact string, so any drift makes redemption silently miss.
//
// Control characters are rejected outright (they are never valid in a
// transcribed code and would otherwise survive as invisible bytes).
func normalizeInviteCode(raw string) (string, bool) {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	var builder strings.Builder
	previousHyphen := false
	for _, r := range upper {
		// Whitespace is a separator (the Node reference maps JS \s to '-');
		// non-whitespace control characters are never valid in a code.
		if unicode.IsSpace(r) || r == '_' {
			r = '-'
		} else if unicode.IsControl(r) {
			return "", false
		}
		if r == '-' {
			if previousHyphen {
				continue
			}
			previousHyphen = true
		} else {
			previousHyphen = false
		}
		builder.WriteRune(r)
	}
	normalized := strings.Trim(builder.String(), "-")
	if normalized == "" {
		return "", false
	}
	return normalized, true
}

// inviteCodeHint is the non-secret identifier shown in the console. The schema
// comment specifies the `****abcd` shape (8 chars, within the 2..16 limit).
func inviteCodeHint(code string) string {
	raw := strings.ReplaceAll(code, "-", "")
	if len(raw) < inviteCodeHintLength {
		return "****"
	}
	return "****" + strings.ToLower(raw[len(raw)-inviteCodeHintLength:])
}

// scanInviteRegistrationRow adapts a rows.Scan callable to the invite registration projection.
func scanInviteRegistrationRow(scan func(dest ...any) error) (inviteRegistrationDTO, error) {
	var (
		dto       inviteRegistrationDTO
		createdBy string
		note      pgtype.Text
		expiresAt pgtype.Timestamptz
		revokedAt pgtype.Timestamptz
		createdAt pgtype.Timestamptz
		grants    []string
	)
	if err := scan(
		&dto.ID, &dto.Code, &createdBy, &note, &dto.MaxUses, &dto.UsedCount,
		&grants, &expiresAt, &revokedAt, &createdAt,
	); err != nil {
		return inviteRegistrationDTO{}, err
	}
	dto.CreatedBy = stringPtrOrNil(createdBy)
	dto.Note = textPtr(note)
	dto.Grants = nonNilStrings(grants)
	dto.ExpiresAt = timePtr(expiresAt)
	dto.RevokedAt = timePtr(revokedAt)
	dto.CreatedAt = createdAt.Time
	return dto, nil
}

// stringPtrOrNil turns the sqlc empty-string sentinel into JSON null.
func stringPtrOrNil(value string) *string {
	if value == "" {
		return nil
	}
	v := value
	return &v
}

// textPtr converts a nullable text column into the JSON null/string contract.
func textPtr(value pgtype.Text) *string {
	if !value.Valid {
		return nil
	}
	v := value.String
	return &v
}
