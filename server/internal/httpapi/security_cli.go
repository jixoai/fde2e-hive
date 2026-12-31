// CLI browser authorization: one operation, two mutually exclusive legs.
//
//   - issue (browser, session required): the console approves a CLI login and
//     receives a one-time code bound to state / PKCE challenge / loopback
//     redirect / device name; only the sha256 of the code is stored.
//   - exchange (no session): the CLI trades code + PKCE verifier for a personal
//     access token. The code is consumed atomically, replay is 401, and the
//     issued token + audit commit together (audit failure rolls everything
//     back, leaving the code unconsumed).
package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	cliStateMaxLength        = 512
	cliRedirectMaxLength     = 2048
	cliDeviceNameMaxLength   = 64
	cliCodeMinLength         = 16
	cliCodeMaxLength         = 256
	cliTokenNameMaxLength    = 64
	cliTokenNameDeviceLength = 48
)

var (
	cliChallengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43,128}$`)
	cliVerifierPattern  = regexp.MustCompile(`^[A-Za-z0-9._~-]{32,128}$`)
	cliDeviceSanitizer  = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// TODO(sqlc): InsertCLIAuthCode / GetCLIAuthCodeForUpdate / ConsumeCLIAuthCode /
// PruneCLIAuthCodes — sliced D storage; fold into internal/db/queries later.
const (
	cliInsertCodeSQL = `
INSERT INTO cli_auth_codes (
  code_hash, account_id, redirect_uri, state, code_challenge, code_challenge_method,
  device_name, scopes, expires_at
)
VALUES ($1::text, $2::text::uuid, $3::text, $4::text, $5::text, 'S256', $6::text, $7::text[], $8::timestamptz)
RETURNING expires_at`

	cliSelectActiveCodeSQL = `
SELECT code_hash, account_id::text, redirect_uri, state, code_challenge, device_name, scopes, expires_at
FROM cli_auth_codes
WHERE code_hash = $1::text
  AND consumed_at IS NULL
  AND expires_at > now()
FOR UPDATE`

	cliConsumeCodeSQL = `
UPDATE cli_auth_codes
SET consumed_at = now()
WHERE code_hash = $1::text
  AND consumed_at IS NULL
  AND expires_at > now()
RETURNING code_hash`

	cliPruneCodesSQL = `DELETE FROM cli_auth_codes WHERE expires_at < now() - interval '1 day'`
)

type cliTokenBody struct {
	// Issue leg.
	State         *string `json:"state,omitempty" doc:"CSRF nonce（原样回跳）"`
	CodeChallenge *string `json:"codeChallenge,omitempty" doc:"PKCE S256 challenge（43-128 位 base64url）"`
	Method        *string `json:"method,omitempty" doc:"PKCE 方法（仅支持 S256）"`
	RedirectURI   *string `json:"redirectUri,omitempty" doc:"回环回跳地址（http://127.0.0.1:<port>/… 或 http://localhost:<port>/…）"`
	DeviceName    *string `json:"deviceName,omitempty" doc:"设备展示名（≤64）"`
	Decision      *string `json:"decision,omitempty" doc:"批准或拒绝（approve|deny）"`

	// Exchange leg.
	Code         *string `json:"code,omitempty" doc:"一次性授权码"`
	CodeVerifier *string `json:"codeVerifier,omitempty" doc:"PKCE code_verifier（32-128 位）"`
}

type cliTokenInput struct {
	Body cliTokenBody
}

// cliTokenResponse models both legs. The custom marshaller emits exactly the
// shape of the sent leg: issue responses always carry decision/code/error/
// redirectUri/state/expiresAt (nulls included), exchange responses carry
// token/tokenId/name/scopes/expiresAt.
type cliTokenResponse struct {
	Decision    string     `json:"decision,omitempty" enum:"approve,deny" doc:"批准结果（issue 腿）"`
	Code        *string    `json:"code,omitempty" doc:"一次性授权码（approve 时出现）"`
	Error       *string    `json:"error,omitempty" doc:"拒绝错误码（deny 时 access_denied）"`
	RedirectURI string     `json:"redirectUri,omitempty" doc:"规范化回跳地址（issue 腿）"`
	State       string     `json:"state,omitempty" doc:"原样回显的 state（issue 腿）"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty" doc:"授权码到期时间 / 令牌到期时间"`
	Token       string     `json:"token,omitempty" doc:"一次性明文令牌（exchange 腿）"`
	TokenID     string     `json:"tokenId,omitempty" doc:"签发的令牌 id（exchange 腿）"`
	Name        string     `json:"name,omitempty" doc:"令牌名称（exchange 腿）"`
	Scopes      []string   `json:"scopes,omitempty" doc:"令牌 scope（exchange 腿）"`

	leg string
}

func (r cliTokenResponse) MarshalJSON() ([]byte, error) {
	if r.leg == "exchange" {
		return json.Marshal(struct {
			Token     string     `json:"token"`
			TokenID   string     `json:"tokenId"`
			Name      string     `json:"name"`
			Scopes    []string   `json:"scopes"`
			ExpiresAt *time.Time `json:"expiresAt"`
		}{r.Token, r.TokenID, r.Name, r.Scopes, r.ExpiresAt})
	}
	return json.Marshal(struct {
		Decision    string     `json:"decision"`
		Code        *string    `json:"code"`
		Error       *string    `json:"error"`
		RedirectURI string     `json:"redirectUri"`
		State       string     `json:"state"`
		ExpiresAt   *time.Time `json:"expiresAt"`
	}{r.Decision, r.Code, r.Error, r.RedirectURI, r.State, r.ExpiresAt})
}

type cliTokenOutput struct {
	CacheControl string `header:"Cache-Control" doc:"授权码/令牌响应禁止缓存"`
	Body         cliTokenResponse
}

func registerSecurityCLI(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "security-cli-token",
		Method:      http.MethodPost,
		Path:        "/api/cli/token",
		Summary:     "CLI 浏览器授权（批准 / 换票）",
		Description: "双模式单一操作：带 state/codeChallenge 的批准腿需要浏览器会话并签发一次性 code；带 code/codeVerifier 的换票腿无需会话，校验 PKCE S256 后原子消费 code 并签发 CLI 令牌。两腿互斥。",
		Tags:        []string{"security", "cli"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.cliToken)
}

func (a *api) cliToken(ctx context.Context, in *cliTokenInput) (*cliTokenOutput, error) {
	body := in.Body
	hasExchangeFields := body.Code != nil || body.CodeVerifier != nil
	// redirectUri/deviceName are shared by both schemas; only the issue-only
	// fields participate in the mutual-exclusion check.
	hasIssueFields := body.State != nil || body.CodeChallenge != nil || body.Method != nil ||
		body.Decision != nil

	if hasExchangeFields && hasIssueFields {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：批准与换票字段不能同时出现").
			WithDetails(apierr.Detail{Message: "一次请求只能是批准腿或换票腿", Location: "body"})
	}

	snap, hasSession := SessionFromContext(ctx)
	if hasExchangeFields {
		if hasSession {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"参数校验失败：换票请求不能携带浏览器会话").
				WithDetails(apierr.Detail{Message: "换票只使用 code + codeVerifier", Location: "body"})
		}
		return a.cliExchange(ctx, body)
	}
	// Issue leg: the browser approval must come from a real console session.
	// Machine credentials are never resolved for this optional-session path.
	if !hasSession {
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "请先登录").
			WithHint("CLI 授权需要浏览器登录会话").WithAction("请重新登录后再授权")
	}
	// 令牌快速登录会话与机器凭据一样受令牌作用域封顶：CLI 授权会签发全作用域
	// issued_via=cli 令牌，令牌会话不得借它放大作用域（防提权）。
	if snap.TokenSession() {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "令牌登录会话不能授权 CLI 登录").
			WithHint("请在浏览器以 FDE2E 账号登录后执行 CLI 授权").
			WithAction("请重新登录 FDE2E 账号后再授权")
	}
	return a.cliIssue(ctx, snap, body)
}

func (a *api) cliIssue(ctx context.Context, snap session.Snapshot, body cliTokenBody) (*cliTokenOutput, error) {
	state := ""
	if body.State != nil {
		state = *body.State
	}
	if state == "" || utf8.RuneCountInString(state) > cliStateMaxLength {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：缺少或过长的 state").
			WithDetails(apierr.Detail{Message: "state 长度 1-512", Location: "body.state"})
	}
	challenge := ""
	if body.CodeChallenge != nil {
		challenge = *body.CodeChallenge
	}
	if !cliChallengePattern.MatchString(challenge) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：code_challenge 须为 43-128 位 base64url（PKCE S256）").
			WithDetails(apierr.Detail{Message: "请使用 S256 challenge", Location: "body.codeChallenge"})
	}
	if body.Method != nil && *body.Method != "S256" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：仅支持 PKCE S256").
			WithDetails(apierr.Detail{Message: "method 只能是 S256", Location: "body.method"})
	}
	if body.RedirectURI == nil {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：缺少 redirectUri").
			WithDetails(apierr.Detail{Message: "示例：http://127.0.0.1:53682/callback", Location: "body.redirectUri"})
	}
	redirectURI, redirectOK := parseLoopbackRedirectURI(*body.RedirectURI)
	if !redirectOK {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"回调地址必须为本机回环（http://127.0.0.1:<端口>/… 或 http://localhost:<端口>/…）").
			WithDetails(apierr.Detail{Message: "禁止开放重定向", Location: "body.redirectUri"})
	}
	var deviceName *string
	if body.DeviceName != nil {
		name := strings.TrimSpace(*body.DeviceName)
		if utf8.RuneCountInString(name) > cliDeviceNameMaxLength {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：设备名过长").
				WithDetails(apierr.Detail{Message: "设备名最多 64 个字符", Location: "body.deviceName"})
		}
		if name != "" {
			deviceName = &name
		}
	}
	decision := "approve"
	if body.Decision != nil {
		decision = *body.Decision
	}
	if decision != "approve" && decision != "deny" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：decision 非法").
			WithDetails(apierr.Detail{Message: "decision 只能是 approve / deny", Location: "body.decision"})
	}

	meta := requestMetaFrom(ctx)
	actor := snap.Account
	parsedRedirect, _ := url.Parse(redirectURI)
	auditMeta := map[string]any{
		"decision":     decision,
		"redirectHost": parsedRedirect.Host,
		"deviceName":   deviceName,
		"scopes":       append([]string(nil), tokenScopeOrder...),
	}

	if decision == "deny" {
		if auditErr := audit.Insert(ctx, a.queries, audit.Event{
			AccountID: &snap.AccountID,
			ActorName: actor.Username,
			EventType: "cli.authorize",
			Summary:   audit.Summary("cli.authorize", ""),
			Severity:  audit.SeverityInfo,
			IP:        meta.IP,
			UserAgent: meta.UserAgent,
			Meta:      auditMeta,
		}); auditErr != nil {
			a.logger.Error("audit write failed; refusing CLI denial response", "error", auditErr, "account_id", snap.AccountID)
			return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "授权失败，请稍后重试").
				WithHint("本次授权结果未能写入审计")
		}
		denied := "access_denied"
		return &cliTokenOutput{
			CacheControl: "no-store",
			Body: cliTokenResponse{
				Decision:    "deny",
				Code:        nil,
				Error:       &denied,
				RedirectURI: redirectURI,
				State:       state,
				ExpiresAt:   nil,
				leg:         "issue",
			},
		}, nil
	}

	// Opportunistic cleanup never blocks issuing (same as Node); an error in a
	// statement inside a transaction would abort it, so it runs outside.
	if _, pruneErr := a.pool.Exec(ctx, cliPruneCodesSQL); pruneErr != nil {
		a.logger.Warn("prune expired CLI auth codes failed", "error", pruneErr)
	}

	code, codeErr := newOpaqueToken(32)
	if codeErr != nil {
		return nil, internalError(a.logger, "generate CLI auth code", codeErr)
	}
	codeHash := hashSecret(code)
	expiresAt := time.Now().Add(cliAuthTTL)
	scopes := append([]string(nil), tokenScopeOrder...)

	tx, beginErr := a.pool.Begin(ctx)
	if beginErr != nil {
		return nil, internalError(a.logger, "begin CLI issue transaction", beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	qtx := a.queries.WithTx(tx)

	var storedExpiry time.Time
	if insertErr := tx.QueryRow(ctx, cliInsertCodeSQL,
		codeHash, snap.AccountID, redirectURI, state, challenge,
		deviceName, scopes, expiresAt,
	).Scan(&storedExpiry); insertErr != nil {
		if isUniqueViolation(insertErr) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "授权码生成冲突，请重试")
		}
		return nil, internalError(a.logger, "store CLI auth code", insertErr)
	}
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID: &snap.AccountID,
		ActorName: actor.Username,
		EventType: "cli.authorize",
		Summary:   audit.Summary("cli.authorize", ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta:      auditMeta,
	}); auditErr != nil {
		a.logger.Error("audit write failed; refusing CLI authorization", "error", auditErr, "account_id", snap.AccountID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "授权失败，请稍后重试").
			WithHint("本次授权未能写入审计，授权码未签发")
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "commit CLI authorization", commitErr)
	}

	return &cliTokenOutput{
		CacheControl: "no-store",
		Body: cliTokenResponse{
			Decision:    "approve",
			Code:        &code,
			Error:       nil,
			RedirectURI: redirectURI,
			State:       state,
			ExpiresAt:   &storedExpiry,
			leg:         "issue",
		},
	}, nil
}

func (a *api) cliExchange(ctx context.Context, body cliTokenBody) (*cliTokenOutput, error) {
	code := ""
	if body.Code != nil {
		code = *body.Code
	}
	if len(code) < cliCodeMinLength || len(code) > cliCodeMaxLength {
		return nil, cliCodeInvalid()
	}
	verifier := ""
	if body.CodeVerifier != nil {
		verifier = *body.CodeVerifier
	}
	if !cliVerifierPattern.MatchString(verifier) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：code_verifier 须为 32-128 位 PKCE 字符").
			WithDetails(apierr.Detail{Message: "字符集 A-Z a-z 0-9 . _ ~ -", Location: "body.codeVerifier"})
	}

	meta := requestMetaFrom(ctx)
	tx, beginErr := a.pool.Begin(ctx)
	if beginErr != nil {
		return nil, internalError(a.logger, "begin CLI exchange transaction", beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	qtx := a.queries.WithTx(tx)

	var (
		codeHash      string
		accountID     string
		redirectURI   string
		state         string
		challenge     string
		deviceName    pgtype.Text
		scopes        []string
		codeExpiresAt time.Time
	)
	loadErr := tx.QueryRow(ctx, cliSelectActiveCodeSQL, hashSecret(code)).Scan(
		&codeHash, &accountID, &redirectURI, &state, &challenge, &deviceName, &scopes, &codeExpiresAt,
	)
	if errors.Is(loadErr, pgx.ErrNoRows) {
		return nil, cliCodeInvalid()
	}
	if loadErr != nil {
		return nil, internalError(a.logger, "load CLI auth code", loadErr)
	}

	computed := sha256.Sum256([]byte(verifier))
	actual := base64.RawURLEncoding.EncodeToString(computed[:])
	if !constantTimeEqual(actual, challenge) {
		// Do not consume on a wrong verifier: a 256-bit code is not guessable
		// and a typo must not burn the legitimate user's authorization.
		return nil, cliCodeInvalid()
	}

	if body.RedirectURI != nil {
		normalized, ok := parseLoopbackRedirectURI(*body.RedirectURI)
		if !ok || normalized != redirectURI {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "redirect_uri 与授权时不一致").
				WithDetails(apierr.Detail{Message: "必须使用授权时的回跳地址", Location: "body.redirectUri"})
		}
	}

	var accountStatus, accountUsername string
	var mustChange bool
	accountErr := tx.QueryRow(ctx,
		`SELECT status, must_change_password, username FROM accounts WHERE id = $1::text::uuid`, accountID,
	).Scan(&accountStatus, &mustChange, &accountUsername)
	if errors.Is(accountErr, pgx.ErrNoRows) {
		return nil, cliCodeInvalid()
	}
	if accountErr != nil {
		return nil, internalError(a.logger, "load CLI exchange account", accountErr)
	}
	if accountStatus == "banned" {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeAccountBanned, "账号已被禁用，请联系管理员")
	}
	if mustChange {
		return nil, apierr.New(http.StatusForbidden, apierr.CodePasswordChangeRequired,
			"首次登录须先修改初始密码，之后才能使用命令行").WithAction("请先在网页端修改初始密码")
	}

	// Atomic single-use: only the winner of this update may mint a token.
	var consumedHash string
	if consumeErr := tx.QueryRow(ctx, cliConsumeCodeSQL, codeHash).Scan(&consumedHash); consumeErr != nil {
		if errors.Is(consumeErr, pgx.ErrNoRows) {
			return nil, cliCodeInvalid()
		}
		return nil, internalError(a.logger, "consume CLI auth code", consumeErr)
	}

	effectiveScopes := make([]string, 0, len(scopes))
	for _, scope := range tokenScopeOrder {
		for _, stored := range scopes {
			if stored == scope {
				effectiveScopes = append(effectiveScopes, scope)
				break
			}
		}
	}
	if len(effectiveScopes) == 0 {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal,
			"授权范围配置异常，请联系管理员")
	}

	requestedDevice := ""
	if body.DeviceName != nil {
		requestedDevice = strings.TrimSpace(*body.DeviceName)
		if utf8.RuneCountInString(requestedDevice) > cliDeviceNameMaxLength {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：设备名过长")
		}
	}
	if requestedDevice == "" && deviceName.Valid {
		requestedDevice = deviceName.String
	}
	tokenName := cliTokenName(requestedDevice)

	plaintext, randErr := newOpaqueToken(tokenRandomBytes)
	if randErr != nil {
		return nil, internalError(a.logger, "generate CLI token", randErr)
	}
	plaintext = tokenPlaintextPrefix + plaintext
	prefix := plaintext[:tokenPrefixLength]
	expiresAt := time.Now().Add(cliTokenExpiresDays * 24 * time.Hour)

	created, createErr := qtx.CreateAPIToken(ctx, sqlcgen.CreateAPITokenParams{
		AccountID: accountID,
		Name:      tokenName,
		Prefix:    prefix,
		TokenHash: hashSecret(plaintext),
		Scopes:    effectiveScopes,
		ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
		IssuedVia: session.IssuedViaCLI,
	})
	if createErr != nil {
		if isUniqueViolation(createErr) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "令牌兑换冲突，请重试")
		}
		return nil, internalError(a.logger, "create CLI token", createErr)
	}

	auditDevice := any(nil)
	if requestedDevice != "" {
		auditDevice = requestedDevice
	}
	redirectHost := ""
	if parsed, parseErr := url.Parse(redirectURI); parseErr == nil {
		redirectHost = parsed.Host
	}
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID: &accountID,
		ActorName: accountUsername,
		EventType: "cli.token.exchange",
		Summary:   audit.Summary("cli.token.exchange", ""),
		Severity:  audit.SeverityInfo,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Meta: map[string]any{
			"tokenId":      created.ID,
			"name":         created.Name,
			"scopes":       effectiveScopes,
			"expiresAt":    expiresAt,
			"deviceName":   auditDevice,
			"redirectHost": redirectHost,
		},
	}); auditErr != nil {
		a.logger.Error("audit write failed; refusing CLI token exchange", "error", auditErr, "account_id", accountID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "令牌兑换失败，请重试").
			WithHint("本次兑换未能写入审计，授权码未被消费")
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, internalError(a.logger, "commit CLI token exchange", commitErr)
	}

	return &cliTokenOutput{
		CacheControl: "no-store",
		Body: cliTokenResponse{
			Token:     plaintext,
			TokenID:   created.ID,
			Name:      created.Name,
			Scopes:    effectiveScopes,
			ExpiresAt: &expiresAt,
			leg:       "exchange",
		},
	}, nil
}

func cliCodeInvalid() *apierr.Error {
	return apierr.New(http.StatusUnauthorized, apierr.CodeUnauthenticated, "授权码无效或已过期").
		WithHint("授权码只能使用一次，且 10 分钟内有效").WithAction("请重新执行 hive auth login")
}

// parseLoopbackRedirectURI enforces the open-redirect defence: only plain
// http://127.0.0.1:<port> or http://localhost:<port> with an explicit port,
// no userinfo/query/fragment. Returns the normalized form stored in the code row.
func parseLoopbackRedirectURI(raw string) (string, bool) {
	if raw == "" || len(raw) > cliRedirectMaxLength {
		return "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	if parsed.Scheme != "http" || parsed.User != nil {
		return "", false
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "127.0.0.1" && host != "localhost" {
		return "", false
	}
	portText := parsed.Port()
	if portText == "" {
		return "", false
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", false
	}
	return parsed.String(), true
}

// cliTokenName builds `cli-<hostname>` with the Node sanitization rules and a
// `cli-local` fallback.
func cliTokenName(deviceName string) string {
	cleaned := strings.Trim(cliDeviceSanitizer.ReplaceAllString(strings.TrimSpace(deviceName), "-"), "-")
	if utf8.RuneCountInString(cleaned) > cliTokenNameDeviceLength {
		cleaned = string([]rune(cleaned)[:cliTokenNameDeviceLength])
	}
	if cleaned == "" {
		cleaned = "local"
	}
	name := "cli-" + cleaned
	if utf8.RuneCountInString(name) > cliTokenNameMaxLength {
		name = string([]rune(name)[:cliTokenNameMaxLength])
	}
	return name
}
