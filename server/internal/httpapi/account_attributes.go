// 账号属性（/api/me/attributes，change account-attributes）：accounts 用户自助面的
// 通用 key/value 属性表 account_attributes。首个属性 key=trade_password 承载客户端
// 计算的 PBKDF2 verifier（绝不存明文/KEK），后续属性按服务端 allowlist 增量开放。
//
// 鉴权（关键）：
//   - accounts 浏览器 cookie 会话（/api/me/* 原有行为，audience=accounts）；
//   - chat Bearer 令牌（chat_sessions 表）：chat.fde2e.com 站点没有 accounts cookie，
//     其登录态是 chat_sessions 令牌；仅 /api/me/attributes 前缀允许 chat Bearer
//     （sessionMiddleware 在无 cookie 会话时解析，enforceSessionAudience 放行），
//     其它 /api/me/* 仍只接受 accounts 会话。
//   - banned / mustChangePassword / 外部应用门：chatRequireSession 同款收紧（banned 401、
//     mustChange 403、external realm 走 chat app 门），cookie 路径由 sessionMiddleware +
//     mustChangeGate 拦截。
//
// 写入边界：
//   - key allowlist：目前仅 trade_password（其它 key 400 E_VALIDATION）；
//   - value shape（trade_password）：{"v":1,"alg":"PBKDF2-HMAC-SHA256","iterations":N,
//     "salt":"fde2e-trade-verifier-v1:<accountId>","hash":"<base64url 43>"}；
//     v==1、alg 精确匹配、iterations 在 100000..2000000（建议 600000）、salt 必须严格
//     绑定当前 accountId（防跨账号复制）、hash 为 43 字符规范 base64url（解码 32 字节
//     且重编码相等，非规范尾比特拒绝）；序列化字节 ≤4096。任何不符 400 E_VALIDATION
//     并带 location；数据库 CHECK 兜底 key 格式与 value 大小。
//   - 审计 account_attribute.set / account_attribute.delete 只记 key 与大小，绝不记
//     value/hash；写操作与审计同事务（审计失败业务回滚）。
package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	attrKeyTradePassword = "trade_password"

	attrMaxValueBytes        = 4096
	attrTradeVerifierVersion = 1
	attrTradeVerifierAlg     = "PBKDF2-HMAC-SHA256"
	attrTradeIterationsMin   = 100000
	attrTradeIterationsMax   = 2000000
	attrTradeSaltPrefix      = "fde2e-trade-verifier-v1:"
	attrTradeHashBytes       = 32
	attrTradeHashChars       = 43
)

// accountAttributeAllowlist is the server-side key allowlist (首个 key 仅 trade_password).
var accountAttributeAllowlist = map[string]bool{
	attrKeyTradePassword: true,
}

// accountAttributeDTO is one attribute as returned to the owner.
type accountAttributeDTO struct {
	Key       string          `json:"key" doc:"属性 key"`
	Value     json.RawMessage `json:"value" doc:"属性值（JSON）"`
	UpdatedAt time.Time       `json:"updatedAt" doc:"最近更新时间"`
}

type accountAttributesListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []accountAttributeDTO `json:"items" doc:"本人全部属性（按 key 排序）"`
	}
}

type accountAttributeGetInput struct {
	Key string `path:"key" doc:"属性 key（allowlist 内）"`
}

type accountAttributeGetOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         accountAttributeDTO
}

type accountAttributePutInput struct {
	Key  string `path:"key" doc:"属性 key（allowlist 内）"`
	Body struct {
		// omitempty keeps the schema optional so a missing value reaches the
		// handler and is reported as 400 E_VALIDATION with location body.value
		// (huma's own required-field check would answer 422 instead).
		Value json.RawMessage `json:"value,omitempty" doc:"属性值（JSON；trade_password 为 verifier 对象，必填）"`
	}
}

type accountAttributePutOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         accountAttributeDTO
}

type accountAttributeDeleteInput struct {
	Key string `path:"key" doc:"属性 key（allowlist 内）"`
}

type accountAttributeDeleteOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK      bool `json:"ok" doc:"删除操作成功（幂等）"`
		Deleted bool `json:"deleted" doc:"是否实际删除了一行；不存在时为 false"`
	}
}

func init() { registerAPISlice("account-attributes", registerAccountAttributes) }

func registerAccountAttributes(humaAPI huma.API, a *api) {
	// hive-cli:ignore: 账号属性是 account.fde2e.com 用户端个人数据面，含 chat 交易密码 verifier；CLI 机器凭据不得代持或读取交易密码校验材料
	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-attributes-list",
		Method:      http.MethodGet,
		Path:        "/api/me/attributes",
		Summary:     "本人账号属性列表",
		Description: "返回当前账号全部属性（按 key 排序）。接受 accounts 会话 cookie 或 chat Bearer；仅本人数据。",
		Tags:        []string{"me", "attributes"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.accountAttributesList)

	// hive-cli:ignore: 账号属性是 account.fde2e.com 用户端个人数据面，含 chat 交易密码 verifier；CLI 机器凭据不得代持或读取交易密码校验材料
	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-attribute-get",
		Method:      http.MethodGet,
		Path:        "/api/me/attributes/{key}",
		Summary:     "读取本人单个账号属性",
		Description: "返回 {key,value,updatedAt}；未设置 404 E_NOT_FOUND。接受 accounts 会话 cookie 或 chat Bearer。",
		Tags:        []string{"me", "attributes"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.accountAttributeGet)

	// hive-cli:ignore: 账号属性是 account.fde2e.com 用户端个人数据面，含 chat 交易密码 verifier；CLI 机器凭据不得代持或读取交易密码校验材料
	huma.Register(humaAPI, huma.Operation{
		OperationID:  "me-attribute-put",
		Method:       http.MethodPut,
		Path:         "/api/me/attributes/{key}",
		Summary:      "设置本人账号属性",
		Description:  "key 须在服务端 allowlist（当前仅 trade_password）；value 按 key 校验 shape（trade_password 为 PBKDF2 verifier，salt 绑定当前 accountId、hash 32 字节 base64url、iterations 100000..2000000、序列化 ≤4096 字节）。upsert 并写审计 account_attribute.set（仅 key/大小）。接受 accounts 会话 cookie 或 chat Bearer。",
		Tags:         []string{"me", "attributes"},
		Middlewares:  noStore,
		MaxBodyBytes: 8192,
		Errors:       []int{400, 401, 403, 404, 413, 500, 503},
	}, a.accountAttributePut)

	// hive-cli:ignore: 账号属性是 account.fde2e.com 用户端个人数据面，含 chat 交易密码 verifier；CLI 机器凭据不得代持或读取交易密码校验材料
	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-attribute-delete",
		Method:      http.MethodDelete,
		Path:        "/api/me/attributes/{key}",
		Summary:     "删除本人账号属性",
		Description: "幂等：属性不存在也返回 200 {ok:true,deleted:false}；删除后 deleted:true。写审计 account_attribute.delete。接受 accounts 会话 cookie 或 chat Bearer。",
		Tags:        []string{"me", "attributes"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.accountAttributeDelete)
}

// requireAttributeOwner resolves the caller for /api/me/attributes: accounts
// cookie session or chat Bearer session (both carry a snapshot). Chat-bearer
// snapshots are re-checked with the chat gates (banned 401, mustChange 403,
// external app gate) so a chat token cannot bypass them; cookie sessions have
// already passed sessionMiddleware + mustChangeGate.
func (a *api) requireAttributeOwner(ctx context.Context) (session.Snapshot, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return snap, apiErr
	}
	// Machine credentials (PAT/CLI tokens) are refused: account attributes are a
	// user-side browser surface (trade_password verifier); a machine credential
	// must not stand in for the browser session (same boundary as
	// requireAccountsHuman in orgs_me.go).
	if snap.Scoped() {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "账号属性仅支持浏览器登录会话").
			WithHint("CLI 机器凭据不得代持账号属性").
			WithAction("请使用 account.fde2e.com 或 chat.fde2e.com 登录")
	}
	if snap.AuthSource == session.AuthSourceChat {
		return a.chatRequireSession(ctx)
	}
	return snap, nil
}

func accountAttributeDTOFromRow(row sqlcgen.GetAccountAttributeRow) accountAttributeDTO {
	return accountAttributeDTO{Key: row.Key, Value: row.Value, UpdatedAt: row.UpdatedAt.Time}
}

func accountAttributeDTOFromListRow(row sqlcgen.ListAccountAttributesRow) accountAttributeDTO {
	return accountAttributeDTO{Key: row.Key, Value: row.Value, UpdatedAt: row.UpdatedAt.Time}
}

func accountAttributeDTOFromUpsertRow(row sqlcgen.UpsertAccountAttributeRow) accountAttributeDTO {
	return accountAttributeDTO{Key: row.Key, Value: row.Value, UpdatedAt: row.UpdatedAt.Time}
}

func (a *api) accountAttributesList(ctx context.Context, _ *struct{}) (*accountAttributesListOutput, error) {
	snap, apiErr := a.requireAttributeOwner(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListAccountAttributes(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "list account attributes", err)
	}
	out := &accountAttributesListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]accountAttributeDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, accountAttributeDTOFromListRow(row))
	}
	return out, nil
}

func (a *api) accountAttributeGet(ctx context.Context, in *accountAttributeGetInput) (*accountAttributeGetOutput, error) {
	snap, apiErr := a.requireAttributeOwner(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	key := strings.TrimSpace(in.Key)
	if !accountAttributeAllowlist[key] {
		return nil, accountAttributeKeyError(key)
	}
	row, err := a.queries.GetAccountAttribute(ctx, sqlcgen.GetAccountAttributeParams{AccountID: snap.AccountID, Key: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该账号属性尚未设置")
	}
	if err != nil {
		return nil, internalError(a.logger, "get account attribute", err)
	}
	return &accountAttributeGetOutput{CacheControl: "no-store", Body: accountAttributeDTOFromRow(row)}, nil
}

func (a *api) accountAttributePut(ctx context.Context, in *accountAttributePutInput) (*accountAttributePutOutput, error) {
	snap, apiErr := a.requireAttributeOwner(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	key := strings.TrimSpace(in.Key)
	if !accountAttributeAllowlist[key] {
		return nil, accountAttributeKeyError(key)
	}
	value, valErr := validateAccountAttributeValue(key, snap.AccountID, in.Body.Value)
	if valErr != nil {
		return nil, valErr
	}
	meta := requestMetaFrom(ctx)
	var saved sqlcgen.UpsertAccountAttributeRow
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		var upsertErr error
		saved, upsertErr = q.UpsertAccountAttribute(ctx, sqlcgen.UpsertAccountAttributeParams{
			AccountID: snap.AccountID, Key: key, Value: value,
		})
		if upsertErr != nil {
			return upsertErr
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "account_attribute.set",
			Summary:    audit.Summary("account_attribute.set", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			TargetKind: "account",
			TargetID:   &snap.AccountID,
			Meta: map[string]any{
				"attributeKey": key,
				"valueBytes":   len(value),
			},
		})
	})
	if txErr != nil {
		return nil, internalError(a.logger, "set account attribute", txErr)
	}
	return &accountAttributePutOutput{CacheControl: "no-store", Body: accountAttributeDTOFromUpsertRow(saved)}, nil
}

func (a *api) accountAttributeDelete(ctx context.Context, in *accountAttributeDeleteInput) (*accountAttributeDeleteOutput, error) {
	snap, apiErr := a.requireAttributeOwner(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	key := strings.TrimSpace(in.Key)
	if !accountAttributeAllowlist[key] {
		return nil, accountAttributeKeyError(key)
	}
	meta := requestMetaFrom(ctx)
	var deleted bool
	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		rows, delErr := q.DeleteAccountAttribute(ctx, sqlcgen.DeleteAccountAttributeParams{AccountID: snap.AccountID, Key: key})
		if delErr != nil {
			return delErr
		}
		deleted = rows > 0
		return audit.Insert(ctx, q, audit.Event{
			AccountID:  &snap.AccountID,
			ActorName:  snap.Account.Username,
			EventType:  "account_attribute.delete",
			Summary:    audit.Summary("account_attribute.delete", ""),
			Severity:   audit.SeverityInfo,
			IP:         meta.IP,
			UserAgent:  meta.UserAgent,
			TargetKind: "account",
			TargetID:   &snap.AccountID,
			Meta: map[string]any{
				"attributeKey": key,
				"deleted":      deleted,
			},
		})
	})
	if txErr != nil {
		return nil, internalError(a.logger, "delete account attribute", txErr)
	}
	out := &accountAttributeDeleteOutput{CacheControl: "no-store"}
	out.Body.OK = true
	out.Body.Deleted = deleted
	return out, nil
}

func accountAttributeKeyError(key string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "不支持的账号属性 key").
		WithHint("当前仅支持 trade_password").
		WithDetails(apierr.Detail{Message: "key 不在服务端 allowlist: " + key, Location: "path.key"})
}

// validateAccountAttributeValue validates the value for key and returns the
// canonical JSON stored in jsonb. Every rejection is 400 E_VALIDATION with a
// field location (or path.key for the key itself).
func validateAccountAttributeValue(key, accountID string, raw json.RawMessage) (json.RawMessage, *apierr.Error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || !json.Valid([]byte(trimmed)) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "属性值必须是合法 JSON").
			WithDetails(apierr.Detail{Message: "value 缺失或不是合法 JSON", Location: "body.value"})
	}
	if len(trimmed) > attrMaxValueBytes {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "属性值过大").
			WithDetails(apierr.Detail{Message: "序列化后不得超过 4096 字节", Location: "body.value"})
	}
	switch key {
	case attrKeyTradePassword:
		return validateTradePasswordVerifier([]byte(trimmed), accountID)
	default:
		return nil, accountAttributeKeyError(key)
	}
}

func validateTradePasswordVerifier(raw []byte, accountID string) (json.RawMessage, *apierr.Error) {
	// Decode with json.Number so non-integer iterations (600000.5 / 6e5 / string)
	// are rejected with a precise message.
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, tradeVerifierError("value 必须是 verifier 对象", "body.value")
	}
	// Unknown members: reject (strict shape keeps the contract future-proof).
	for member := range obj {
		switch member {
		case "v", "alg", "iterations", "salt", "hash":
		default:
			return nil, tradeVerifierError("verifier 含未知字段 "+member, "body.value")
		}
	}
	vRaw, ok := obj["v"]
	if !ok {
		return nil, tradeVerifierError("缺少 v", "body.value.v")
	}
	var v int
	if err := json.Unmarshal(vRaw, &v); err != nil || v != attrTradeVerifierVersion {
		return nil, tradeVerifierError("v 必须为 1", "body.value.v")
	}
	algRaw, ok := obj["alg"]
	if !ok {
		return nil, tradeVerifierError("缺少 alg", "body.value.alg")
	}
	var alg string
	if err := json.Unmarshal(algRaw, &alg); err != nil || alg != attrTradeVerifierAlg {
		return nil, tradeVerifierError("alg 必须为 PBKDF2-HMAC-SHA256", "body.value.alg")
	}
	iterRaw, ok := obj["iterations"]
	if !ok {
		return nil, tradeVerifierError("缺少 iterations", "body.value.iterations")
	}
	iter, iterOK := parseVerifierIterations(iterRaw)
	if !iterOK || iter < attrTradeIterationsMin || iter > attrTradeIterationsMax {
		return nil, tradeVerifierError("iterations 必须是 100000..2000000 的整数（建议 600000）", "body.value.iterations")
	}
	saltRaw, ok := obj["salt"]
	if !ok {
		return nil, tradeVerifierError("缺少 salt", "body.value.salt")
	}
	var salt string
	if err := json.Unmarshal(saltRaw, &salt); err != nil || salt != attrTradeSaltPrefix+accountID {
		return nil, tradeVerifierError("salt 必须为 fde2e-trade-verifier-v1:<当前账号 id>", "body.value.salt")
	}
	hashRaw, ok := obj["hash"]
	if !ok {
		return nil, tradeVerifierError("缺少 hash", "body.value.hash")
	}
	var hash string
	if err := json.Unmarshal(hashRaw, &hash); err != nil || len(hash) != attrTradeHashChars {
		return nil, tradeVerifierError("hash 必须是 43 字符 base64url（32 字节）", "body.value.hash")
	}
	if strings.ContainsAny(hash, "=+/") {
		return nil, tradeVerifierError("hash 必须是 base64url（无 padding、无 +/）", "body.value.hash")
	}
	hashBytes, decErr := base64.RawURLEncoding.DecodeString(hash)
	if decErr != nil || len(hashBytes) != attrTradeHashBytes {
		return nil, tradeVerifierError("hash 必须是 base64url(32 字节)", "body.value.hash")
	}
	// Reject non-canonical trailing bits: a 43-char string can decode to the same
	// 32 bytes while re-encoding to a different text (e.g. ...AAB vs ...AAA).
	if canonicalHash := base64.RawURLEncoding.EncodeToString(hashBytes); hash != canonicalHash {
		return nil, tradeVerifierError("hash 必须是规范 base64url（解码后重编码相等）", "body.value.hash")
	}
	// Re-marshal a canonical object with the validated integer iterations so the
	// stored value has one canonical shape.
	canonical, err := json.Marshal(map[string]any{
		"v":          attrTradeVerifierVersion,
		"alg":        attrTradeVerifierAlg,
		"iterations": iter,
		"salt":       salt,
		"hash":       hash,
	})
	if err != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "服务暂时不可用，请稍后重试")
	}
	if len(canonical) > attrMaxValueBytes {
		return nil, tradeVerifierError("序列化后不得超过 4096 字节", "body.value")
	}
	return canonical, nil
}

func parseVerifierIterations(raw json.RawMessage) (int, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed[0] == '"' || strings.ContainsAny(trimmed, ".eE") {
		return 0, false
	}
	var n int
	if err := json.Unmarshal([]byte(trimmed), &n); err != nil {
		return 0, false
	}
	return n, true
}

func tradeVerifierError(message, location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "trade_password verifier 格式无效").
		WithHint("verifier 必须是 PBKDF2-HMAC-SHA256 的 {v:1,alg,iterations,salt,hash}，salt 绑定当前账号").
		WithDetails(apierr.Detail{Message: message, Location: location})
}

// isAccountAttributesPath is the single source of truth for the
// /api/me/attributes surface: it additionally accepts chat Bearer sessions
// (chat.fde2e.com has no accounts cookie; its login state is a chat_sessions
// token), allows chat origins and is the only /api/me/* prefix admitted for
// chat snapshots. Session auth, audience enforcement, origin guard and CORS
// middleware all share this predicate so the boundary cannot drift.
func isAccountAttributesPath(path string) bool {
	return path == "/api/me/attributes" || strings.HasPrefix(path, "/api/me/attributes/")
}
