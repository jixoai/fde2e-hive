// Message public key directory (change chat-contacts-e2ee-messaging):
//
//	POST /api/chat/message-keys          first registration (201; idempotent 200; conflict 409)
//	PUT  /api/chat/message-keys          overwrite/rotate own key (200; first create 201)
//	GET  /api/chat/message-keys/{accountId}  lookup a peer's key (404 E_KEY_NOT_REGISTERED)
//
// 边界：只存公开的抗量子消息公钥（ML-KEM-768 封装公钥 + ML-DSA-65 签名公钥）与
// 指纹；不存私钥、消息正文或联系人关系。服务端只做公钥形状/长度/指纹校验。
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// messageKeyAlgorithm is the fixed algorithm suite identifier for message keys.
const messageKeyAlgorithm = "MLKEM768-MLDSA65-SHA3-AES256GCM"

// messageKeyCreatedResponse documents the first-registration 201 response
// (same body schema as the default 200 response).
var messageKeyCreatedResponse = &huma.Response{
	Description: "Created（首次注册/首次 PUT 创建）",
	Headers: map[string]*huma.Param{
		"Cache-Control": {Schema: &huma.Schema{Type: huma.TypeString}},
	},
	Content: map[string]*huma.MediaType{
		"application/json": {Schema: &huma.Schema{Ref: "#/components/schemas/MessageKeyMutationBody"}},
	},
}

func init() { registerAPISlice("message-keys", registerMessageKeyOperations) }

func registerMessageKeyOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-message-keys-register",
		Method:      http.MethodPost,
		Path:        "/api/chat/message-keys",
		Summary:     "注册消息公钥",
		Description: "上传本人抗量子消息公钥：kemPublicKey = ML-KEM-768 封装公钥（1184B base64url 无 padding），signPublicKey = ML-DSA-65 公钥（1952B base64url 无 padding），keyFingerprint = base64url(sha3-256(kemRaw||signRaw))[:16]（必须等于服务端计算）。algorithm 固定 MLKEM768-MLDSA65-SHA3-AES256GCM。首次 201 created=true；已存在且两公钥相同 200 created=false（幂等）；不同 409 E_MESSAGE_KEY_EXISTS（轮换请用 PUT）。非法公钥/指纹不匹配 400 E_VALIDATION。",
		Tags:        []string{"chat", "message-keys"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 409, 500, 503},
		Responses: map[string]*huma.Response{
			"201": messageKeyCreatedResponse,
		},
	}, a.chatMessageKeyRegister)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-message-keys-rotate",
		Method:      http.MethodPut,
		Path:        "/api/chat/message-keys",
		Summary:     "覆盖/轮换消息公钥",
		Description: "用已登录 chat 会话直接覆盖本人消息公钥（无旧钥签名要求：消息公钥仅用于加密与验签的公钥目录，身份由 chat Bearer 会话保证；登录者即本人）。body 同 POST；首次调用也创建（created=true, 201），已存在则更新（created=false, 200）。非法公钥/指纹不匹配 400 E_VALIDATION。",
		Tags:        []string{"chat", "message-keys"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
		Responses: map[string]*huma.Response{
			"201": messageKeyCreatedResponse,
		},
	}, a.chatMessageKeyRotate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-message-keys-get",
		Method:      http.MethodGet,
		Path:        "/api/chat/message-keys/{accountId}",
		Summary:     "查询账号消息公钥",
		Description: "按 accountId 读取对端消息公钥目录项：{accountId, username, displayName, kemPublicKey, signPublicKey, keyFingerprint, algorithm, updatedAt}。账号未注册消息公钥或账号不存在 404 E_KEY_NOT_REGISTERED；accountId 非 UUID 400 E_VALIDATION。",
		Tags:        []string{"chat", "message-keys"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.chatMessageKeyGet)
}

// ---------------------------------------------------------------------------
// inputs / outputs
// ---------------------------------------------------------------------------

type chatMessageKeyInput struct {
	Body struct {
		KemPublicKey   string `json:"kemPublicKey" doc:"ML-KEM-768 封装公钥（1184 字节 base64url 无 padding）"`
		SignPublicKey  string `json:"signPublicKey" doc:"ML-DSA-65 签名公钥（1952 字节 base64url 无 padding）"`
		KeyFingerprint string `json:"keyFingerprint" doc:"base64url(sha3-256(kemRaw||signRaw))[:16]（22 字符）"`
	}
}

type messageKeyMutationBody struct {
	AccountID      string    `json:"accountId"`
	KemPublicKey   string    `json:"kemPublicKey"`
	SignPublicKey  string    `json:"signPublicKey"`
	KeyFingerprint string    `json:"keyFingerprint"`
	Algorithm      string    `json:"algorithm"`
	Created        bool      `json:"created"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

type chatMessageKeyMutationOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         messageKeyMutationBody
}

type chatMessageKeyGetInput struct {
	AccountID string `path:"accountId" doc:"账号 id（UUID）"`
}

type chatMessageKeyGetOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		AccountID      string    `json:"accountId"`
		Username       string    `json:"username"`
		DisplayName    string    `json:"displayName"`
		KemPublicKey   string    `json:"kemPublicKey"`
		SignPublicKey  string    `json:"signPublicKey"`
		KeyFingerprint string    `json:"keyFingerprint"`
		Algorithm      string    `json:"algorithm"`
		UpdatedAt      time.Time `json:"updatedAt"`
	}
}

// ---------------------------------------------------------------------------
// validation / handlers
// ---------------------------------------------------------------------------

// messageKeyValidateInput validates the key pair and fingerprint. It returns
// the normalized values (trimmed) or a 400 E_VALIDATION with field detail.
func messageKeyValidateInput(kemPublicKey, signPublicKey, keyFingerprint string) (string, string, string, *apierr.Error) {
	kem := strings.TrimSpace(kemPublicKey)
	sign := strings.TrimSpace(signPublicKey)
	fp := strings.TrimSpace(keyFingerprint)
	if _, ok := tradeValidateKemPublicKey(kem); !ok {
		return "", "", "", tradeValidationError("kemPublicKey 必须是 ML-KEM-768 封装公钥（1184 字节 base64url 无 padding）", "body.kemPublicKey")
	}
	if _, ok := tradeValidateSignPublicKey(sign); !ok {
		return "", "", "", tradeValidationError("signPublicKey 必须是 ML-DSA-65 公钥（1952 字节 base64url 无 padding）", "body.signPublicKey")
	}
	computed := tradeKeyFingerprint(kem, sign)
	if fp != computed {
		return "", "", "", tradeValidationError("keyFingerprint 必须等于 base64url(sha3-256(kemPublicKeyRaw||signPublicKeyRaw))[:16]", "body.keyFingerprint")
	}
	return kem, sign, fp, nil
}

func (a *api) chatMessageKeyRegister(ctx context.Context, in *chatMessageKeyInput) (*chatMessageKeyMutationOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	kem, sign, fp, validationErr := messageKeyValidateInput(in.Body.KemPublicKey, in.Body.SignPublicKey, in.Body.KeyFingerprint)
	if validationErr != nil {
		return nil, validationErr
	}
	existing, err := a.queries.GetMessageKeyByAccount(ctx, snap.AccountID)
	switch {
	case err == nil:
		if existing.KemPublicKey == kem && existing.SignPublicKey == sign {
			out := &chatMessageKeyMutationOutput{Status: http.StatusOK, CacheControl: "no-store"}
			out.Body.AccountID = existing.AccountID
			out.Body.KemPublicKey = existing.KemPublicKey
			out.Body.SignPublicKey = existing.SignPublicKey
			out.Body.KeyFingerprint = existing.KeyFingerprint
			out.Body.Algorithm = existing.Algorithm
			out.Body.Created = false
			out.Body.UpdatedAt = existing.UpdatedAt.Time.UTC()
			return out, nil
		}
		return nil, tradeConflict("消息公钥已存在且与提交值不同；如需更换请使用 PUT /api/chat/message-keys", apierr.CodeMessageKeyExists).
			WithHint("首次注册后如需更换消息公钥请用 PUT 覆盖轮换")
	case errors.Is(err, pgx.ErrNoRows):
		// First registration.
	default:
		return nil, internalError(a.logger, "message key lookup", err)
	}
	row, err := a.queries.InsertMessageKey(ctx, sqlcgen.InsertMessageKeyParams{
		AccountID:      snap.AccountID,
		KemPublicKey:   kem,
		SignPublicKey:  sign,
		KeyFingerprint: fp,
		Algorithm:      messageKeyAlgorithm,
	})
	if err != nil {
		if isUniqueViolation(err) {
			existing, lookupErr := a.queries.GetMessageKeyByAccount(ctx, snap.AccountID)
			if lookupErr == nil {
				if existing.KemPublicKey == kem && existing.SignPublicKey == sign {
					out := &chatMessageKeyMutationOutput{Status: http.StatusOK, CacheControl: "no-store"}
					out.Body.AccountID = existing.AccountID
					out.Body.KemPublicKey = existing.KemPublicKey
					out.Body.SignPublicKey = existing.SignPublicKey
					out.Body.KeyFingerprint = existing.KeyFingerprint
					out.Body.Algorithm = existing.Algorithm
					out.Body.Created = false
					out.Body.UpdatedAt = existing.UpdatedAt.Time.UTC()
					return out, nil
				}
				return nil, tradeConflict("消息公钥已存在且与提交值不同", apierr.CodeMessageKeyExists)
			}
		}
		return nil, internalError(a.logger, "message key insert", err)
	}
	if err := a.tradeAudit(ctx, a.queries, buildTradeAudit(ctx, snap, "message_key.register", snap.AccountID, "注册消息公钥", map[string]any{
		"accountId":      snap.AccountID,
		"keyFingerprint": row.KeyFingerprint,
		"created":        true,
	})); err != nil {
		return nil, internalError(a.logger, "message key audit", err)
	}
	out := &chatMessageKeyMutationOutput{Status: http.StatusCreated, CacheControl: "no-store"}
	out.Body.AccountID = row.AccountID
	out.Body.KemPublicKey = row.KemPublicKey
	out.Body.SignPublicKey = row.SignPublicKey
	out.Body.KeyFingerprint = row.KeyFingerprint
	out.Body.Algorithm = row.Algorithm
	out.Body.Created = true
	out.Body.UpdatedAt = row.UpdatedAt.Time.UTC()
	return out, nil
}

func (a *api) chatMessageKeyRotate(ctx context.Context, in *chatMessageKeyInput) (*chatMessageKeyMutationOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	kem, sign, fp, validationErr := messageKeyValidateInput(in.Body.KemPublicKey, in.Body.SignPublicKey, in.Body.KeyFingerprint)
	if validationErr != nil {
		return nil, validationErr
	}
	existing, err := a.queries.GetMessageKeyByAccount(ctx, snap.AccountID)
	created := false
	var row sqlcgen.UpdateMessageKeyRow
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		inserted, insErr := a.queries.InsertMessageKey(ctx, sqlcgen.InsertMessageKeyParams{
			AccountID:      snap.AccountID,
			KemPublicKey:   kem,
			SignPublicKey:  sign,
			KeyFingerprint: fp,
			Algorithm:      messageKeyAlgorithm,
		})
		if insErr != nil {
			if isUniqueViolation(insErr) {
				// Lost a race with a concurrent create: fall through to update.
				existing, err = a.queries.GetMessageKeyByAccount(ctx, snap.AccountID)
				if err != nil {
					return nil, internalError(a.logger, "message key rotate reload", err)
				}
				break
			}
			return nil, internalError(a.logger, "message key rotate insert", insErr)
		}
		row = sqlcgen.UpdateMessageKeyRow{
			AccountID: inserted.AccountID, KemPublicKey: inserted.KemPublicKey,
			SignPublicKey: inserted.SignPublicKey, KeyFingerprint: inserted.KeyFingerprint,
			Algorithm: inserted.Algorithm, CreatedAt: inserted.CreatedAt, UpdatedAt: inserted.UpdatedAt,
		}
		created = true
	case err != nil:
		return nil, internalError(a.logger, "message key rotate lookup", err)
	}
	if !created {
		row, err = a.queries.UpdateMessageKey(ctx, sqlcgen.UpdateMessageKeyParams{
			AccountID:      snap.AccountID,
			KemPublicKey:   kem,
			SignPublicKey:  sign,
			KeyFingerprint: fp,
			Algorithm:      messageKeyAlgorithm,
		})
		if err != nil {
			return nil, internalError(a.logger, "message key rotate update", err)
		}
	}
	auditMeta := map[string]any{
		"accountId":      snap.AccountID,
		"keyFingerprint": row.KeyFingerprint,
	}
	if existing.KeyFingerprint != "" {
		auditMeta["previousFingerprint"] = existing.KeyFingerprint
	}
	if err := a.tradeAudit(ctx, a.queries, buildTradeAudit(ctx, snap, "message_key.rotate", snap.AccountID, "轮换消息公钥", auditMeta)); err != nil {
		return nil, internalError(a.logger, "message key rotate audit", err)
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	out := &chatMessageKeyMutationOutput{Status: status, CacheControl: "no-store"}
	out.Body.AccountID = row.AccountID
	out.Body.KemPublicKey = row.KemPublicKey
	out.Body.SignPublicKey = row.SignPublicKey
	out.Body.KeyFingerprint = row.KeyFingerprint
	out.Body.Algorithm = row.Algorithm
	out.Body.Created = created
	out.Body.UpdatedAt = row.UpdatedAt.Time.UTC()
	return out, nil
}

func (a *api) chatMessageKeyGet(ctx context.Context, in *chatMessageKeyGetInput) (*chatMessageKeyGetOutput, error) {
	if _, apiErr := a.chatRequireSession(ctx); apiErr != nil {
		return nil, apiErr
	}
	accountID := strings.ToLower(strings.TrimSpace(in.AccountID))
	if !tradeIDPattern.MatchString(accountID) {
		return nil, tradeValidationError("accountId 必须是账号 id（UUID）", "path.accountId")
	}
	row, err := a.queries.GetMessageKeyByAccount(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeKeyNotRegistered, "该账号尚未注册消息公钥").
			WithHint("对方首次使用通讯功能后会自动注册消息公钥").
			WithAction("请等待对方打开 chat 通讯功能后再添加")
	}
	if err != nil {
		return nil, internalError(a.logger, "message key get", err)
	}
	out := &chatMessageKeyGetOutput{CacheControl: "no-store"}
	out.Body.AccountID = row.AccountID
	out.Body.Username = row.Username
	out.Body.DisplayName = row.DisplayName
	out.Body.KemPublicKey = row.KemPublicKey
	out.Body.SignPublicKey = row.SignPublicKey
	out.Body.KeyFingerprint = row.KeyFingerprint
	out.Body.Algorithm = row.Algorithm
	out.Body.UpdatedAt = row.UpdatedAt.Time.UTC()
	return out, nil
}
