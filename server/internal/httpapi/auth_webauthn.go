// WebAuthn / Passkeys slice: passkey credential management (list / register /
// rename / delete) and passkey login (discoverable or identifier-scoped).
//
// Contract:
//   - Every ceremony is one-time: the plaintext ceremonyId is returned once by
//     begin; PostgreSQL stores only its sha256 hex. The webauthn SessionData is
//     sealed with AES-256-GCM (key derived from AUTH_SECRET) before storage.
//   - login/begin never reveals whether an identifier exists: unknown accounts
//     and accounts without passkeys get the same discoverable challenge shape.
//   - login/finish fails uniformly with 401 + login.fail audit; signCount
//     rollback (stored > 0 && new <= stored) is rejected. Success writes
//     session + login.webauthn.ok audit in one transaction (fail-closed).
//   - Credential management is strictly self-service (the caller's own
//     account); every write commits with its audit fact.
package httpapi

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func init() { registerAPISlice("auth-webauthn", registerAuthWebAuthn) }

const (
	webauthnCeremonyTTL     = 5 * time.Minute
	webauthnCeremonyPurpose = "login"
	webauthnPurposeRegister = "register"
	webauthnNameMaxRunes    = 64
)

func registerAuthWebAuthn(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-webauthn-login-begin",
		Method:      http.MethodPost,
		Path:        "/api/auth/webauthn/login/begin",
		Summary:     "开始 Passkey 登录（challenge）",
		Description: "公开端点：返回一次性 ceremony 与 CredentialAssertion options。未知账号/无凭据也返回同形 discoverable 挑战，防枚举。",
		Tags:        []string{"auth", "webauthn"},
		Errors:      []int{400, 429, 500, 503},
	}, a.webauthnLoginBegin)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-webauthn-login-finish",
		Method:      http.MethodPost,
		Path:        "/api/auth/webauthn/login/finish",
		Summary:     "完成 Passkey 登录",
		Description: "校验断言、凭据归属、初始密码有效期与 signCount 不回退；成功时同事务写会话与 login.webauthn.ok 审计；凭据/断言/归属失败统一 401 并写 login.fail（字段缺失 400，初始密码过期 403）。",
		Tags:        []string{"auth", "webauthn"},
		Errors:      []int{400, 401, 403, 429, 500, 503},
	}, a.webauthnLoginFinish)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-webauthn-credentials-list",
		Method:      http.MethodGet,
		Path:        "/api/auth/webauthn/credentials",
		Summary:     "当前账号的 Passkey 凭据列表",
		Description: "仅返回本人账号的凭据元数据（不含公钥）。",
		Tags:        []string{"auth", "webauthn"},
		Errors:      []int{401, 403, 500, 503},
	}, a.webauthnCredentialsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-webauthn-register-begin",
		Method:      http.MethodPost,
		Path:        "/api/auth/webauthn/register/begin",
		Summary:     "开始注册 Passkey（challenge）",
		Description: "需会话；返回一次性 ceremony 与 CredentialCreation options，已有凭据列入 exclusions。",
		Tags:        []string{"auth", "webauthn"},
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.webauthnRegisterBegin)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-webauthn-register-finish",
		Method:      http.MethodPost,
		Path:        "/api/auth/webauthn/register/finish",
		Summary:     "完成注册 Passkey",
		Description: "校验证明与一次性 ceremony；name 缺省为「通行密钥 N」；凭据唯一冲突 409；凭据入库与 webauthn.credential.add 审计同事务。",
		Tags:        []string{"auth", "webauthn"},
		Errors:      []int{400, 401, 403, 409, 500, 503},
	}, a.webauthnRegisterFinish)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-webauthn-credential-rename",
		Method:      http.MethodPost,
		Path:        "/api/auth/webauthn/credentials/{id}/rename",
		Summary:     "重命名 Passkey 凭据",
		Description: "名称 trim 后 1..64 字符；非本人凭据统一 404；写 webauthn.credential.rename 审计。",
		Tags:        []string{"auth", "webauthn"},
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.webauthnCredentialRename)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "auth-webauthn-credential-remove",
		Method:      http.MethodDelete,
		Path:        "/api/auth/webauthn/credentials/{id}",
		Summary:     "删除 Passkey 凭据",
		Description: "仅能删除本人凭据（非本人或不存在统一 404）；写 webauthn.credential.remove 审计。",
		Tags:        []string{"auth", "webauthn"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.webauthnCredentialRemove)
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

// WebAuthnCredentialDTO is one passkey credential as the account security page
// renders it. Public keys are never returned.
type WebAuthnCredentialDTO struct {
	ID                 string     `json:"id" doc:"凭据记录 id（uuid）"`
	Name               string     `json:"name" doc:"用户可读名称"`
	CreatedAt          time.Time  `json:"createdAt" doc:"注册时间"`
	LastUsedAt         *time.Time `json:"lastUsedAt,omitempty" doc:"最近一次登录使用时间（从未使用则不返回）"`
	Transports         []string   `json:"transports" nullable:"false" doc:"认证器登记的 transports（usb/nfc/ble/hybrid/internal）"`
	BackupEligible     bool       `json:"backupEligible" doc:"认证器声明凭据可备份/同步"`
	BackupState        bool       `json:"backupState" doc:"凭据当前是否已备份/同步"`
	AAGUID             *string    `json:"aaguid,omitempty" doc:"认证器 AAGUID（16 字节 hex；无则省略）"`
	CredentialIDPrefix string     `json:"credentialIdPrefix" doc:"credentialId 前缀（base64url，用于辨认）"`
}

type webauthnCredentialsResponse struct {
	Items []WebAuthnCredentialDTO `json:"items" doc:"当前账号的凭据列表（空数组，非 null）"`
}

type webauthnCredentialsOutput struct {
	Body webauthnCredentialsResponse
}

type webauthnLoginBeginInput struct {
	Body struct {
		Identifier *string `json:"identifier,omitempty" maxLength:"254" doc:"可选：用户名或邮箱；缺省走 discoverable（设备内选择通行密钥）"`
	}
}

type webauthnCeremonyResponse struct {
	CeremonyID string          `json:"ceremonyId" doc:"一次性 ceremony id（仅本次响应出现）"`
	Options    json.RawMessage `json:"options" doc:"WebAuthn options（CredentialAssertion 或 CredentialCreation JSON）"`
}

type webauthnLoginBeginOutput struct {
	CacheControl string `header:"Cache-Control" doc:"no-store"`
	Body         webauthnCeremonyResponse
}

type webauthnRegisterBeginInput struct {
	Body *struct{} `json:"body,omitempty"`
}

// Login finish body: credential is an arbitrary PublicKeyCredential JSON kept
// raw so the library's parser sees the exact browser payload.
type webauthnLoginFinishInput struct {
	Body struct {
		CeremonyID string          `json:"ceremonyId" doc:"begin 返回的一次性 ceremony id"`
		Credential json.RawMessage `json:"credential" doc:"navigator.credentials.get() 的 JSON 序列化结果"`
		Identifier *string         `json:"identifier,omitempty" doc:"可选：用户名或邮箱；必须与 begin 相同的标识一致，否则 401"`
	}
}

type webauthnLoginFinishOutput struct {
	SetCookies []string `header:"Set-Cookie" doc:"hive_session 会话 Cookie（HttpOnly; SameSite=Lax; Secure）及多账户 hive_accounts Cookie"`
	Body       loginResponse
}

type webauthnRegisterFinishInput struct {
	Body struct {
		CeremonyID string          `json:"ceremonyId" doc:"begin 返回的一次性 ceremony id"`
		Credential json.RawMessage `json:"credential" doc:"navigator.credentials.create() 的 JSON 序列化结果"`
		Name       *string         `json:"name,omitempty" doc:"可选：凭据名称（缺省为「通行密钥 N」）"`
	}
}

type webauthnRegisterFinishOutput struct {
	Body WebAuthnCredentialDTO
}

type webauthnCredentialRenameInput struct {
	ID   string `path:"id" doc:"凭据记录 id（uuid）"`
	Body struct {
		Name string `json:"name" doc:"新名称（trim 后 1..64 字符）"`
	}
}

type webauthnCredentialRenameOutput struct {
	Body WebAuthnCredentialDTO
}

type webauthnCredentialRemoveInput struct {
	ID string `path:"id" doc:"凭据记录 id（uuid）"`
}

type webauthnCredentialRemoveOutput struct {
	Body struct {
		OK bool `json:"ok" doc:"删除成功"`
	}
}

// ---------------------------------------------------------------------------
// Ceremony sealing helpers
// ---------------------------------------------------------------------------

func webauthnCeremonyKey(secret string) []byte {
	sum := sha256.Sum256([]byte("hive-webauthn-ceremony-v1:" + secret))
	return sum[:]
}

// webauthnSealedPayload binds the webauthn SessionData to the login
// identifier the ceremony was started with (empty for discoverable logins).
// finish verifies the credential account matches it, so an identifier-scoped
// begin can never be completed by another account's passkey.
type webauthnSealedPayload struct {
	Session    webauthn.SessionData `json:"session"`
	Identifier string               `json:"identifier,omitempty"`
}

func sealWebAuthnSession(secret string, data webauthn.SessionData, identifier string) ([]byte, error) {
	plain, err := json.Marshal(webauthnSealedPayload{Session: data, Identifier: identifier})
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(webauthnCeremonyKey(secret))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nonce, nonce, plain, nil)
	return sealed, nil
}

func unsealWebAuthnSession(secret string, sealed []byte) (webauthnSealedPayload, error) {
	var data webauthnSealedPayload
	block, err := aes.NewCipher(webauthnCeremonyKey(secret))
	if err != nil {
		return data, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return data, err
	}
	if len(sealed) < gcm.NonceSize() {
		return data, errors.New("sealed session too short")
	}
	nonce, ciphertext := sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return data, err
	}
	if err := json.Unmarshal(plain, &data); err != nil {
		return data, err
	}
	return data, nil
}

func newWebAuthnCeremonyID() (id string, hash string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	id = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(id))
	return id, hex.EncodeToString(sum[:]), nil
}

func webauthnCeremonyHash(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

// webauthnCeremonyCleanupInterval throttles opportunistic pruning of expired
// WebAuthn ceremony rows so a Passkey begin burst does not run a delete per
// request. Mirrors the OIDC store's cleanup cadence.
const webauthnCeremonyCleanupInterval = 10 * time.Minute

// webauthnCleanupCeremonies deletes expired ceremony rows in the background,
// at most once per interval. It runs from the login/register begin paths (the
// single API process has no scheduler) and never fails or delays the request.
func (a *api) webauthnCleanupCeremonies() {
	a.webauthnCeremonyCleanupMu.Lock()
	now := time.Now()
	if now.Sub(a.webauthnCeremonyLastCleanup) < webauthnCeremonyCleanupInterval {
		a.webauthnCeremonyCleanupMu.Unlock()
		return
	}
	a.webauthnCeremonyLastCleanup = now
	a.webauthnCeremonyCleanupMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := a.queries.DeleteExpiredWebAuthnCeremonies(ctx); err != nil {
			a.logger.Warn("webauthn: prune expired ceremonies failed", "error", err)
		}
	}()
}

// ---------------------------------------------------------------------------
// WebAuthn user adapter
// ---------------------------------------------------------------------------

type webauthnUser struct {
	id          []byte
	name        string
	displayName string
	credentials []webauthn.Credential
}

func (u *webauthnUser) WebAuthnID() []byte                         { return u.id }
func (u *webauthnUser) WebAuthnName() string                       { return u.name }
func (u *webauthnUser) WebAuthnDisplayName() string                { return u.displayName }
func (u *webauthnUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

func webauthnUserFromAccount(accountID, username, displayName string, rows []sqlcgen.ListWebAuthnCredentialsByAccountRow) *webauthnUser {
	creds := make([]webauthn.Credential, 0, len(rows))
	for _, row := range rows {
		creds = append(creds, webauthnCredentialFromRow(row))
	}
	if displayName == "" {
		displayName = username
	}
	return &webauthnUser{
		id:          []byte(accountID),
		name:        username,
		displayName: displayName,
		credentials: creds,
	}
}

func webauthnCredentialFromRow(row sqlcgen.ListWebAuthnCredentialsByAccountRow) webauthn.Credential {
	transports := make([]protocol.AuthenticatorTransport, 0, len(row.Transports))
	for _, t := range row.Transports {
		transports = append(transports, protocol.AuthenticatorTransport(t))
	}
	var rawFlags protocol.AuthenticatorFlags
	if row.BackupEligible {
		rawFlags |= protocol.FlagBackupEligible
	}
	if row.BackupState {
		rawFlags |= protocol.FlagBackupState
	}
	flags := webauthn.NewCredentialFlags(rawFlags)
	return webauthn.Credential{
		ID:        row.CredentialID,
		PublicKey: row.PublicKey,
		Transport: transports,
		Flags:     flags,
		Authenticator: webauthn.Authenticator{
			AAGUID:       row.Aaguid,
			SignCount:    uint32(row.SignCount),
			CloneWarning: false,
		},
	}
}

func webauthnCredentialDTO(row sqlcgen.ListWebAuthnCredentialsByAccountRow) WebAuthnCredentialDTO {
	transports := row.Transports
	if transports == nil {
		transports = []string{}
	}
	prefix := base64.RawURLEncoding.EncodeToString(row.CredentialID)
	if len(prefix) > 12 {
		prefix = prefix[:12]
	}
	dto := WebAuthnCredentialDTO{
		ID:                 row.ID,
		Name:               row.Name,
		CreatedAt:          row.CreatedAt.Time,
		Transports:         transports,
		BackupEligible:     row.BackupEligible,
		BackupState:        row.BackupState,
		CredentialIDPrefix: prefix,
	}
	if row.LastUsedAt.Valid {
		t := row.LastUsedAt.Time
		dto.LastUsedAt = &t
	}
	if len(row.Aaguid) > 0 {
		hexStr := hex.EncodeToString(row.Aaguid)
		dto.AAGUID = &hexStr
	}
	return dto
}

func webauthnUnavailable() *apierr.Error {
	return apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "Passkey 登录未启用").
		WithHint("服务端未配置 WebAuthn 依赖方（WEBAUTHN_RP_ID）").
		WithAction("请联系管理员配置后重试")
}

func webauthnValidationError(message, location string) *apierr.Error {
	e := apierr.New(http.StatusBadRequest, apierr.CodeValidation, message)
	if location != "" {
		e = e.WithDetails(apierr.Detail{Message: message, Location: location})
	}
	return e
}

// normalizeWebAuthnName trims and validates a user-visible passkey label:
// control and Unicode format characters (including line breaks and bidi
// overrides) are rejected, inner whitespace runs collapse to one space, and
// the result is bounded to webauthnNameMaxRunes runes.
func normalizeWebAuthnName(raw string) (string, *apierr.Error) {
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", webauthnValidationError("名称不能包含控制字符或格式字符", "body.name")
		}
	}
	name := strings.Join(strings.Fields(raw), " ")
	if name == "" {
		return "", webauthnValidationError("名称不能为空", "body.name")
	}
	if utf8.RuneCountInString(name) > webauthnNameMaxRunes {
		return "", webauthnValidationError("名称不能超过 64 个字符", "body.name")
	}
	return name, nil
}

// normalizeWebAuthnUUID canonicalizes a uuid path parameter: isValidUUID
// accepts upper-case hex and PostgreSQL accepts it too, but stored ids are
// returned lower-case, so comparisons and responses need the canonical form.
func normalizeWebAuthnUUID(raw string) (string, bool) {
	if !isValidUUID(raw) {
		return "", false
	}
	return strings.ToLower(raw), true
}

func filterWebAuthnTransports(raw []string) []string {
	allowed := map[string]bool{"usb": true, "nfc": true, "ble": true, "hybrid": true, "internal": true}
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, t := range raw {
		t = strings.ToLower(strings.TrimSpace(t))
		if !allowed[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// ---------------------------------------------------------------------------
// Login: begin / finish
// ---------------------------------------------------------------------------

func (a *api) webauthnLoginBegin(ctx context.Context, in *webauthnLoginBeginInput) (*webauthnLoginBeginOutput, error) {
	if a.webauthn == nil {
		return nil, webauthnUnavailable()
	}
	if apiErr := a.enforceWebAuthnLoginRateLimitByMeta(requestMetaFrom(ctx)); apiErr != nil {
		return nil, apiErr
	}
	a.webauthnCleanupCeremonies()

	var (
		options    *protocol.CredentialAssertion
		sess       *webauthn.SessionData
		user       *webauthnUser
		boundIdent string
	)
	if in.Body.Identifier != nil && strings.TrimSpace(*in.Body.Identifier) != "" {
		boundIdent = strings.TrimSpace(*in.Body.Identifier)
		ident, apiErr := parseLoginIdentifier(*in.Body.Identifier)
		if apiErr != nil {
			return nil, apiErr
		}
		row, err := a.queries.GetAccountByIdentifier(ctx, sqlcgen.GetAccountByIdentifierParams{
			Username: ident.username,
			Email:    ident.email,
		})
		switch {
		case err == nil:
			rows, listErr := a.queries.ListWebAuthnCredentialsByAccount(ctx, row.ID)
			if listErr != nil {
				return nil, internalError(a.logger, "list credentials for login begin", listErr)
			}
			if len(rows) > 0 {
				user = webauthnUserFromAccount(row.ID, row.Username, row.DisplayName, rows)
			}
		case errors.Is(err, pgx.ErrNoRows):
			// fall through: same generic discoverable challenge, no enumeration
		default:
			return nil, internalError(a.logger, "resolve identifier for webauthn login", err)
		}
	}

	var err error
	if user != nil {
		options, sess, err = a.webauthn.BeginLogin(user)
	} else {
		options, sess, err = a.webauthn.BeginDiscoverableLogin()
	}
	if err != nil {
		return nil, internalError(a.logger, "begin webauthn login", err)
	}

	sealed, err := sealWebAuthnSession(a.cfg.AuthSecret, *sess, boundIdent)
	if err != nil {
		return nil, internalError(a.logger, "seal webauthn login session", err)
	}
	ceremonyID, hash, err := newWebAuthnCeremonyID()
	if err != nil {
		return nil, internalError(a.logger, "generate webauthn ceremony id", err)
	}
	if err := a.queries.InsertWebAuthnCeremony(ctx, sqlcgen.InsertWebAuthnCeremonyParams{
		CeremonyHash:      hash,
		Purpose:           webauthnCeremonyPurpose,
		AccountID:         nil,
		SessionDataSealed: sealed,
		ExpiresAt:         pgtype.Timestamptz{Time: time.Now().Add(webauthnCeremonyTTL), Valid: true},
	}); err != nil {
		return nil, internalError(a.logger, "insert webauthn ceremony", err)
	}

	rawOptions, err := json.Marshal(options)
	if err != nil {
		return nil, internalError(a.logger, "marshal webauthn login options", err)
	}
	return &webauthnLoginBeginOutput{
		CacheControl: "no-store",
		Body: webauthnCeremonyResponse{
			CeremonyID: ceremonyID,
			Options:    rawOptions,
		},
	}, nil
}

func (a *api) webauthnLoginFinish(ctx context.Context, in *webauthnLoginFinishInput) (*webauthnLoginFinishOutput, error) {
	meta := requestMetaFrom(ctx)
	if a.webauthn == nil {
		return nil, webauthnUnavailable()
	}
	if apiErr := a.enforceWebAuthnLoginRateLimitByMeta(meta); apiErr != nil {
		return nil, apiErr
	}
	identifier := "unknown"
	if in.Body.Identifier != nil && strings.TrimSpace(*in.Body.Identifier) != "" {
		identifier = strings.TrimSpace(*in.Body.Identifier)
	}
	ceremonyID := strings.TrimSpace(in.Body.CeremonyID)
	if ceremonyID == "" {
		return nil, webauthnValidationError("缺少 ceremonyId", "body.ceremonyId")
	}
	if len(in.Body.Credential) == 0 {
		return nil, webauthnValidationError("缺少 credential", "body.credential")
	}

	ceremony, err := a.queries.ConsumeWebAuthnCeremony(ctx, sqlcgen.ConsumeWebAuthnCeremonyParams{
		CeremonyHash: webauthnCeremonyHash(ceremonyID),
		Purpose:      webauthnCeremonyPurpose,
		AccountID:    nil,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a.webauthnLoginFailure(ctx, nil, identifier, "ceremony_invalid", meta)
	}
	if err != nil {
		return nil, internalError(a.logger, "consume webauthn login ceremony", err)
	}
	sealedPayload, err := unsealWebAuthnSession(a.cfg.AuthSecret, ceremony.SessionDataSealed)
	if err != nil {
		a.logger.Error("unseal webauthn session failed", "error", err)
		return nil, a.webauthnLoginFailure(ctx, nil, identifier, "ceremony_invalid", meta)
	}
	storedSession := sealedPayload.Session
	// Audit attribution: the identifier the ceremony was bound to wins over
	// whatever finish supplied; failures before/after this point record it.
	if sealedPayload.Identifier != "" {
		identifier = sealedPayload.Identifier
	}

	parsed, err := protocol.ParseCredentialRequestResponseBytes(in.Body.Credential)
	if err != nil {
		return nil, a.webauthnLoginFailure(ctx, nil, identifier, "assertion_invalid", meta)
	}

	credRow, err := a.queries.GetWebAuthnCredentialByCredentialID(ctx, parsed.RawID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a.webauthnLoginFailure(ctx, nil, identifier, "unknown_credential", meta)
	}
	if err != nil {
		return nil, internalError(a.logger, "look up webauthn credential", err)
	}

	accountRow, err := a.queries.GetAccountByID(ctx, credRow.AccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a.webauthnLoginFailure(ctx, nil, identifier, "unknown_credential", meta)
	}
	if err != nil {
		return nil, internalError(a.logger, "load account for webauthn login", err)
	}

	// When the ceremony was started with an identifier (or finish supplies
	// one), the credential must belong to that identity. An unknown identifier
	// resolves to no account, so the login fails uniformly.
	attempted := sealedPayload.Identifier
	if attempted == "" && in.Body.Identifier != nil {
		attempted = strings.TrimSpace(*in.Body.Identifier)
	}
	if attempted != "" {
		ident, apiErr := parseLoginIdentifier(attempted)
		if apiErr != nil {
			return nil, a.webauthnLoginFailure(ctx, &accountRow.ID, identifier, "identifier_mismatch", meta)
		}
		bound, bindErr := a.queries.GetAccountByIdentifier(ctx, sqlcgen.GetAccountByIdentifierParams{
			Username: ident.username,
			Email:    ident.email,
		})
		if bindErr != nil || bound.ID != accountRow.ID {
			return nil, a.webauthnLoginFailure(ctx, &accountRow.ID, identifier, "identifier_mismatch", meta)
		}
	}

	// Build the user with all credentials owned by that account so ownership
	// checks (allowCredentials / user handle) see the full picture.
	allRows, err := a.queries.ListWebAuthnCredentialsByAccount(ctx, accountRow.ID)
	if err != nil {
		return nil, internalError(a.logger, "list credentials for webauthn finish", err)
	}
	user := webauthnUserFromAccount(accountRow.ID, accountRow.Username, accountRow.DisplayName, allRows)

	var validated *webauthn.Credential
	if len(storedSession.UserID) > 0 {
		if string(storedSession.UserID) != accountRow.ID {
			return nil, a.webauthnLoginFailure(ctx, &accountRow.ID, identifier, "credential_mismatch", meta)
		}
		validated, err = a.webauthn.ValidateLogin(user, storedSession, parsed)
	} else {
		handler := func(rawID, userHandle []byte) (webauthn.User, error) {
			if string(userHandle) != accountRow.ID {
				return nil, errors.New("user handle mismatch")
			}
			if string(rawID) != string(credRow.CredentialID) {
				return nil, errors.New("credential mismatch")
			}
			return user, nil
		}
		_, validated, err = a.webauthn.ValidatePasskeyLogin(handler, storedSession, parsed)
	}
	if err != nil || validated == nil {
		return nil, a.webauthnLoginFailure(ctx, &accountRow.ID, identifier, "assertion_invalid", meta)
	}

	// Credential must belong to the resolved account.
	if string(validated.ID) != string(credRow.CredentialID) {
		return nil, a.webauthnLoginFailure(ctx, &accountRow.ID, identifier, "credential_mismatch", meta)
	}

	// Account state gate (same uniform 401 as password login).
	if accountRow.Status != "active" {
		return nil, a.webauthnLoginFailure(ctx, &accountRow.ID, identifier, "banned", meta)
	}
	// An expired initial password must not be bypassed by a Passkey: mirror the
	// password-login check (403 E_INITIAL_PASSWORD_EXPIRED + failure audit).
	if cred, credErr := a.queries.GetPasswordCredential(ctx, accountRow.ID); credErr == nil {
		if cred.ExpiresAt.Valid && cred.ExpiresAt.Time.Before(time.Now()) {
			if auditErr := a.auditLoginFailure(ctx, &accountRow.ID, identifier, "webauthn", "initial_password_expired", meta); auditErr != nil {
				return nil, auditErr
			}
			return nil, apierr.New(http.StatusForbidden, apierr.CodeInitialPasswordExpired,
				"初始密码已过期，请联系管理员重置").WithAction("请联系管理员重置初始密码")
		}
	} else if !errors.Is(credErr, pgx.ErrNoRows) {
		return nil, internalError(a.logger, "load password credential for webauthn login", credErr)
	}

	// Signature counter must strictly advance when a counter is in use.
	newCounter := int64(parsed.Response.AuthenticatorData.Counter)
	if credRow.SignCount > 0 && newCounter <= credRow.SignCount {
		return nil, a.webauthnLoginFailure(ctx, &accountRow.ID, identifier, "sign_count_rollback", meta)
	}

	prepared, err := a.sessions.Prepare()
	if err != nil {
		return nil, internalError(a.logger, "mint webauthn login session", err)
	}

	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "begin webauthn login transaction", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)

	// The conditional UPDATE is the single-winner gate: a concurrent assertion
	// with the same or older counter updates 0 rows and is rejected as a
	// rollback, so two concurrent logins can never both pass on a stale
	// counter.
	updated, updateErr := qtx.UpdateWebAuthnCredentialSignCount(ctx, sqlcgen.UpdateWebAuthnCredentialSignCountParams{
		SignCount: newCounter,
		ID:        credRow.ID,
	})
	if updateErr != nil {
		return nil, internalError(a.logger, "update webauthn sign count", updateErr)
	}
	if updated == 0 {
		// Release the transaction (and its pooled connection) before writing
		// the failure audit: auditLoginFailure uses the pool, so holding the
		// tx while requesting a second connection self-deadlocks when all
		// DB_POOL_MAX connections are held by losing racers.
		_ = tx.Rollback(ctx)
		return nil, a.webauthnLoginFailure(ctx, &accountRow.ID, identifier, "sign_count_rollback", meta)
	}
	if _, err := qtx.InsertSession(ctx, session.InsertParams(prepared, accountRow.ID, meta.IP, meta.UserAgent)); err != nil {
		return nil, internalError(a.logger, "insert webauthn login session", err)
	}
	if err := audit.Insert(ctx, qtx, audit.Event{
		AccountID: &accountRow.ID,
		ActorName: accountRow.Username,
		EventType: "login.webauthn.ok",
		Summary:   audit.Summary("login.webauthn.ok", ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta: map[string]any{
			"identifier":      identifier,
			"via":             "webauthn",
			"username":        accountRow.Username,
			"credential_id":   credRow.ID,
			"credential_name": credRow.Name,
		},
	}); err != nil {
		a.logger.Error("audit write failed; refusing to issue a webauthn session", "error", err, "account_id", accountRow.ID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "登录失败，请稍后重试").
			WithHint("本次登录未能写入审计，未建立会话")
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "commit webauthn login transaction", err)
	}

	account := accountFromGetRow(accountRow)
	return &webauthnLoginFinishOutput{
		SetCookies: a.accountsLoginCookies(ctx, meta, prepared, accountRow.ID),
		Body: loginResponse{
			Account:            accountDTO(account),
			MustChangePassword: account.MustChangePassword,
		},
	}, nil
}

func (a *api) webauthnLoginFailure(ctx context.Context, accountID *string, identifier, reason string, meta requestMeta) *apierr.Error {
	if auditErr := a.auditLoginFailure(ctx, accountID, identifier, "webauthn", reason, meta); auditErr != nil {
		return auditErr
	}
	return apierr.New(http.StatusUnauthorized, apierr.CodeInvalidCredentials, "通行密钥验证失败").
		WithAction("请重试或改用其他登录方式")
}

// enforceWebAuthnLoginRateLimitByMeta bounds anonymous Passkey login begin and
// finish per client IP. Ceremony minting writes a DB row per begin, so the
// budget caps write amplification and challenge flooding; the 429 is keyed on
// the request IP only and therefore reveals nothing about accounts.
func (a *api) enforceWebAuthnLoginRateLimitByMeta(meta requestMeta) error {
	key := "unknown"
	if meta.IP != nil && *meta.IP != "" {
		key = *meta.IP
	}
	allowed, wait := a.webauthnLoginLimiter.allow(key)
	if allowed {
		return nil
	}
	seconds := int(wait.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	limitErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "通行密钥请求过于频繁").
		WithAction("请稍后再试或改用其他登录方式")
	return huma.ErrorWithHeaders(limitErr, http.Header{"Retry-After": {strconv.Itoa(seconds)}})
}

// ---------------------------------------------------------------------------
// Credential management
// ---------------------------------------------------------------------------

// requireWebAuthnBrowserSession rejects machine credentials (API tokens) for
// Passkey management: these endpoints are browser-session-only account
// security operations, so a PAT must never list, register, rename or delete
// passkeys (a narrow read token could otherwise mint a passwordless login).
func requireWebAuthnBrowserSession(ctx context.Context) (session.Snapshot, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return snap, apiErr
	}
	if snap.Scoped() {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "API 令牌不能管理通行密钥").
			WithHint("通行密钥管理只接受浏览器登录会话").
			WithAction("请在控制台「账户」页管理通行密钥")
	}
	if snap.Audience != session.AudienceAccounts {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "通行密钥管理只接受 accounts 域会话").
			WithHint("hive 域会话不能管理通行密钥").
			WithAction("请在 account.fde2e.com 登录后管理")
	}
	return snap, nil
}

func (a *api) webauthnCredentialsList(ctx context.Context, _ *struct{}) (*webauthnCredentialsOutput, error) {
	if a.webauthn == nil {
		return nil, webauthnUnavailable()
	}
	snap, apiErr := requireWebAuthnBrowserSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListWebAuthnCredentialsByAccount(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "list webauthn credentials", err)
	}
	items := make([]WebAuthnCredentialDTO, 0, len(rows))
	for _, row := range rows {
		items = append(items, webauthnCredentialDTO(row))
	}
	return &webauthnCredentialsOutput{Body: webauthnCredentialsResponse{Items: items}}, nil
}

func (a *api) webauthnRegisterBegin(ctx context.Context, in *webauthnRegisterBeginInput) (*webauthnLoginBeginOutput, error) {
	if a.webauthn == nil {
		return nil, webauthnUnavailable()
	}
	a.webauthnCleanupCeremonies()
	snap, apiErr := requireWebAuthnBrowserSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListWebAuthnCredentialsByAccount(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "list credentials for registration", err)
	}
	user := webauthnUserFromAccount(snap.AccountID, snap.Account.Username, snap.Account.DisplayName, rows)
	exclusions := make([]protocol.CredentialDescriptor, 0, len(rows))
	for _, cred := range user.credentials {
		d := cred.Descriptor()
		exclusions = append(exclusions, d)
	}
	options, sess, err := a.webauthn.BeginRegistration(
		user,
		webauthn.WithExclusions(exclusions),
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationPreferred,
		}),
	)
	if err != nil {
		return nil, internalError(a.logger, "begin webauthn registration", err)
	}
	sealed, err := sealWebAuthnSession(a.cfg.AuthSecret, *sess, "")
	if err != nil {
		return nil, internalError(a.logger, "seal webauthn registration session", err)
	}
	ceremonyID, hash, err := newWebAuthnCeremonyID()
	if err != nil {
		return nil, internalError(a.logger, "generate webauthn ceremony id", err)
	}
	accountID := snap.AccountID
	if err := a.queries.InsertWebAuthnCeremony(ctx, sqlcgen.InsertWebAuthnCeremonyParams{
		CeremonyHash:      hash,
		Purpose:           webauthnPurposeRegister,
		AccountID:         &accountID,
		SessionDataSealed: sealed,
		ExpiresAt:         pgtype.Timestamptz{Time: time.Now().Add(webauthnCeremonyTTL), Valid: true},
	}); err != nil {
		return nil, internalError(a.logger, "insert webauthn registration ceremony", err)
	}
	rawOptions, err := json.Marshal(options)
	if err != nil {
		return nil, internalError(a.logger, "marshal webauthn registration options", err)
	}
	return &webauthnLoginBeginOutput{
		CacheControl: "no-store",
		Body: webauthnCeremonyResponse{
			CeremonyID: ceremonyID,
			Options:    rawOptions,
		},
	}, nil
}

func (a *api) webauthnRegisterFinish(ctx context.Context, in *webauthnRegisterFinishInput) (*webauthnRegisterFinishOutput, error) {
	if a.webauthn == nil {
		return nil, webauthnUnavailable()
	}
	snap, apiErr := requireWebAuthnBrowserSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	ceremonyID := strings.TrimSpace(in.Body.CeremonyID)
	if ceremonyID == "" {
		return nil, webauthnValidationError("缺少 ceremonyId", "body.ceremonyId")
	}
	if len(in.Body.Credential) == 0 {
		return nil, webauthnValidationError("缺少 credential", "body.credential")
	}
	var requestedName string
	if in.Body.Name != nil && strings.TrimSpace(*in.Body.Name) != "" {
		n, nameErr := normalizeWebAuthnName(*in.Body.Name)
		if nameErr != nil {
			return nil, nameErr
		}
		requestedName = n
	}

	accountID := snap.AccountID
	ceremony, err := a.queries.ConsumeWebAuthnCeremony(ctx, sqlcgen.ConsumeWebAuthnCeremonyParams{
		CeremonyHash: webauthnCeremonyHash(ceremonyID),
		Purpose:      webauthnPurposeRegister,
		AccountID:    &accountID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, webauthnValidationError("注册会话已失效，请重新开始", "body.ceremonyId")
	}
	if err != nil {
		return nil, internalError(a.logger, "consume webauthn registration ceremony", err)
	}
	sealedPayload, err := unsealWebAuthnSession(a.cfg.AuthSecret, ceremony.SessionDataSealed)
	if err != nil {
		a.logger.Error("unseal webauthn registration session failed", "error", err)
		return nil, webauthnValidationError("注册会话已失效，请重新开始", "body.ceremonyId")
	}
	storedSession := sealedPayload.Session

	parsed, err := protocol.ParseCredentialCreationResponseBytes(in.Body.Credential)
	if err != nil {
		return nil, webauthnValidationError("通行密钥注册响应不合法", "body.credential")
	}

	rows, err := a.queries.ListWebAuthnCredentialsByAccount(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "list credentials for registration finish", err)
	}
	user := webauthnUserFromAccount(snap.AccountID, snap.Account.Username, snap.Account.DisplayName, rows)

	cred, err := a.webauthn.CreateCredential(user, storedSession, parsed)
	if err != nil {
		return nil, webauthnValidationError("通行密钥注册校验失败", "body.credential")
	}

	name := requestedName
	if name == "" {
		name = "通行密钥 " + itoa(len(rows)+1)
	}
	if utf8.RuneCountInString(name) > webauthnNameMaxRunes {
		name = string([]rune(name)[:webauthnNameMaxRunes])
	}

	transports := filterWebAuthnTransports(parsed.Raw.AttestationResponse.Transports)
	if len(transports) == 0 && len(cred.Transport) > 0 {
		raw := make([]string, 0, len(cred.Transport))
		for _, t := range cred.Transport {
			raw = append(raw, string(t))
		}
		transports = filterWebAuthnTransports(raw)
	}
	aaguid := cred.Authenticator.AAGUID
	if len(aaguid) == 0 {
		aaguid = []byte{}
	}

	meta := requestMetaFrom(ctx)
	var created sqlcgen.InsertWebAuthnCredentialRow
	var dto WebAuthnCredentialDTO
	err = func() error {
		tx, err := a.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		qtx := a.queries.WithTx(tx)

		created, err = qtx.InsertWebAuthnCredential(ctx, sqlcgen.InsertWebAuthnCredentialParams{
			AccountID:      snap.AccountID,
			CredentialID:   cred.ID,
			PublicKey:      cred.PublicKey,
			SignCount:      int64(cred.Authenticator.SignCount),
			RpID:           a.cfg.WebAuthNRPID,
			Aaguid:         aaguid,
			Name:           name,
			Transports:     transports,
			BackupEligible: cred.Flags.BackupEligible,
			BackupState:    cred.Flags.BackupState,
		})
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return errWebAuthnCredentialConflict
			}
			return err
		}
		if err := audit.Insert(ctx, qtx, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "webauthn.credential.add",
			Summary:    audit.Summary("webauthn.credential.add", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			TargetKind: "webauthn_credential",
			TargetID:   &created.ID,
			Meta: map[string]any{
				"name":            name,
				"transports":      transports,
				"backup_eligible": cred.Flags.BackupEligible,
				"backup_state":    cred.Flags.BackupState,
			},
		}); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		dto = webauthnCredentialDTO(sqlcgen.ListWebAuthnCredentialsByAccountRow{
			ID:             created.ID,
			AccountID:      snap.AccountID,
			CredentialID:   cred.ID,
			PublicKey:      cred.PublicKey,
			SignCount:      int64(cred.Authenticator.SignCount),
			RpID:           a.cfg.WebAuthNRPID,
			Aaguid:         aaguid,
			Name:           name,
			Transports:     transports,
			BackupEligible: cred.Flags.BackupEligible,
			BackupState:    cred.Flags.BackupState,
			CreatedAt:      created.CreatedAt,
		})
		return nil
	}()
	if errors.Is(err, errWebAuthnCredentialConflict) {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "该通行密钥已注册").
			WithHint("该认证器凭据已绑定到其他账号或已存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "insert webauthn credential", err)
	}
	return &webauthnRegisterFinishOutput{Body: dto}, nil
}

var errWebAuthnCredentialConflict = errors.New("webauthn credential already registered")

func (a *api) webauthnCredentialRename(ctx context.Context, in *webauthnCredentialRenameInput) (*webauthnCredentialRenameOutput, error) {
	if a.webauthn == nil {
		return nil, webauthnUnavailable()
	}
	snap, apiErr := requireWebAuthnBrowserSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	credentialID, ok := normalizeWebAuthnUUID(in.ID)
	if !ok {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "未找到该通行密钥")
	}
	name, nameErr := normalizeWebAuthnName(in.Body.Name)
	if nameErr != nil {
		return nil, nameErr
	}
	meta := requestMetaFrom(ctx)
	var dto WebAuthnCredentialDTO
	notFound := false
	err := func() error {
		tx, err := a.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		qtx := a.queries.WithTx(tx)
		affected, err := qtx.RenameWebAuthnCredential(ctx, sqlcgen.RenameWebAuthnCredentialParams{
			Name:      name,
			ID:        credentialID,
			AccountID: snap.AccountID,
		})
		if err != nil {
			return err
		}
		if affected == 0 {
			notFound = true
			return nil
		}
		rows, err := qtx.ListWebAuthnCredentialsByAccount(ctx, snap.AccountID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.ID == credentialID {
				dto = webauthnCredentialDTO(row)
				break
			}
		}
		if err := audit.Insert(ctx, qtx, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "webauthn.credential.rename",
			Summary:    audit.Summary("webauthn.credential.rename", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			TargetKind: "webauthn_credential",
			TargetID:   &credentialID,
			Meta:       map[string]any{"name": name},
		}); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}()
	if err != nil {
		return nil, internalError(a.logger, "rename webauthn credential", err)
	}
	if notFound {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "未找到该通行密钥")
	}
	return &webauthnCredentialRenameOutput{Body: dto}, nil
}

func (a *api) webauthnCredentialRemove(ctx context.Context, in *webauthnCredentialRemoveInput) (*webauthnCredentialRemoveOutput, error) {
	if a.webauthn == nil {
		return nil, webauthnUnavailable()
	}
	snap, apiErr := requireWebAuthnBrowserSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	credentialID, ok := normalizeWebAuthnUUID(in.ID)
	if !ok {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "未找到该通行密钥")
	}
	meta := requestMetaFrom(ctx)
	notFound := false
	err := func() error {
		tx, err := a.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		qtx := a.queries.WithTx(tx)
		affected, err := qtx.DeleteWebAuthnCredential(ctx, sqlcgen.DeleteWebAuthnCredentialParams{
			ID:        credentialID,
			AccountID: snap.AccountID,
		})
		if err != nil {
			return err
		}
		if affected == 0 {
			notFound = true
			return nil
		}
		if err := audit.Insert(ctx, qtx, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "webauthn.credential.remove",
			Summary:    audit.Summary("webauthn.credential.remove", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			TargetKind: "webauthn_credential",
			TargetID:   &credentialID,
			Meta:       map[string]any{"credential_id": credentialID},
		}); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}()
	if err != nil {
		return nil, internalError(a.logger, "remove webauthn credential", err)
	}
	if notFound {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "未找到该通行密钥")
	}
	var out webauthnCredentialRemoveOutput
	out.Body.OK = true
	return &out, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
