// Trade account public keys directory (contract §1):
//
//	GET  /api/chat/trade/me
//	POST /api/chat/trade/key            first registration (201/200 idempotent)
//	PUT  /api/chat/trade/key            rotate with old-key signature
//	GET  /api/chat/trade/lookup?q=      username/accountId lookup (no points)
package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

func init() { registerAPISlice("trade-keys", registerTradeKeyOperations) }

func registerTradeKeyOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-me",
		Method:      http.MethodGet,
		Path:        "/api/chat/trade/me",
		Summary:     "交易账户信息（积分/公钥状态）",
		Description: "返回当前 chat 登录账号的基础信息、积分（magpie_user_keys.balance_cents，未绑定默认 0 与 normal 组）以及交易公钥注册状态与指纹。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.chatTradeMe)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-key-register",
		Method:      http.MethodPost,
		Path:        "/api/chat/trade/key",
		Summary:     "注册交易公钥",
		Description: "提交抗量子公钥对：publicKeyEnc = ML-KEM-768 封装公钥（1184B base64url 无 padding），publicKeySign = ML-DSA-65 公钥（1952B base64url 无 padding）。首次 201 created=true；已存在且两公钥相同 200 created=false（幂等）；不同 409 E_TRADE_KEY_EXISTS；非法公钥 400 E_VALIDATION。keyFingerprint = base64url(sha3-256(kemRaw||signRaw))[:16]。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 409, 500, 503},
	}, a.chatTradeKeyRegister)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-key-rotate",
		Method:      http.MethodPut,
		Path:        "/api/chat/trade/key",
		Summary:     "轮换交易公钥",
		Description: "提交新抗量子公钥对及 previousSignature（对 fde2e-trade-rotate-v2 规范串用旧 ML-DSA-65 sign 私钥签名，签名 3309 字节 base64url 无 padding）。无既有公钥 409 E_TRADE_KEY_NOT_SET；验签失败 401 E_TRADE_SIGNATURE_INVALID。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 409, 500, 503},
	}, a.chatTradeKeyRotate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-lookup",
		Method:      http.MethodGet,
		Path:        "/api/chat/trade/lookup",
		Summary:     "查询交易对象",
		Description: "按用户名精确优先/前缀或账号 id 前缀查找（limit 20，q 长度 1..64）；返回 tradeReady 与已注册公钥，不返回对方积分或其他隐私。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatTradeLookup)
}

// ---------------------------------------------------------------------------
// DTOs / inputs
// ---------------------------------------------------------------------------

type chatTradeMeOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Account tradeAccountRefDTO `json:"account"`
		Points  tradePointsDTO     `json:"points"`
		Trade   tradeKeyInfoDTO    `json:"trade"`
	}
}

type chatTradeKeyInput struct {
	Body struct {
		PublicKeyEnc  string `json:"publicKeyEnc" doc:"ML-KEM-768 封装公钥（1184 字节 base64url 无 padding）"`
		PublicKeySign string `json:"publicKeySign" doc:"ML-DSA-65 签名公钥（1952 字节 base64url 无 padding）"`
	}
}

type chatTradeKeyRotateInput struct {
	Body struct {
		PublicKeyEnc      string `json:"publicKeyEnc" doc:"新 ML-KEM-768 封装公钥（1184 字节 base64url 无 padding）"`
		PublicKeySign     string `json:"publicKeySign" doc:"新 ML-DSA-65 签名公钥（1952 字节 base64url 无 padding）"`
		PreviousSignature string `json:"previousSignature" doc:"旧 ML-DSA-65 sign 私钥对轮换规范串的签名（3309 字节 base64url 无 padding）"`
	}
}

type chatTradeKeyOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		KeyRegistered  bool   `json:"keyRegistered"`
		KeyFingerprint string `json:"keyFingerprint"`
		PublicKeyEnc   string `json:"publicKeyEnc"`
		PublicKeySign  string `json:"publicKeySign"`
		Created        bool   `json:"created"`
	}
}

type chatTradeLookupInput struct {
	Q string `query:"q" doc:"用户名或账号 id（长度 1..64）"`
}

type chatTradeLookupOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []tradeLookupItemDTO `json:"items"`
		Total int                  `json:"total"`
	}
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (a *api) chatTradeMe(ctx context.Context, _ *struct{}) (*chatTradeMeOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	out := &chatTradeMeOutput{CacheControl: "no-store"}
	out.Body.Account = tradeAccountRefDTO{
		ID:          snap.AccountID,
		Username:    snap.Account.Username,
		DisplayName: snap.Account.DisplayName,
	}
	out.Body.Points = tradePointsDTO{
		BalanceCents: 0,
		GroupKey:     tradeDefaultGroupKey,
		GroupName:    tradeDefaultGroupName,
		Concurrency:  tradeDefaultConcurrency,
	}
	detail, err := a.queries.GetMagpieUserKeyDetailByAccount(ctx, snap.AccountID)
	switch {
	case err == nil:
		out.Body.Points.BalanceCents = int(detail.BalanceCents)
		if key := strings.TrimSpace(detail.GroupKey); key != "" {
			out.Body.Points.GroupKey = key
		}
		if name := strings.TrimSpace(detail.GroupName); name != "" {
			out.Body.Points.GroupName = name
		}
		if detail.Concurrency > 0 {
			out.Body.Points.Concurrency = int(detail.Concurrency)
		}
	case errors.Is(err, pgx.ErrNoRows):
		// Unbound account: defaults above.
	default:
		return nil, internalError(a.logger, "trade me load magpie binding", err)
	}
	out.Body.Trade = tradeKeyInfoDTO{KeyRegistered: false}
	keyRow, keyErr := a.queries.GetTradeKeyByAccount(ctx, snap.AccountID)
	switch {
	case keyErr == nil:
		fp := keyRow.KeyFingerprint
		enc := keyRow.PublicKeyEnc
		sign := keyRow.PublicKeySign
		out.Body.Trade = tradeKeyInfoDTO{
			KeyRegistered:  true,
			KeyFingerprint: &fp,
			PublicKeyEnc:   &enc,
			PublicKeySign:  &sign,
		}
	case errors.Is(keyErr, pgx.ErrNoRows):
	default:
		return nil, internalError(a.logger, "trade me load key", keyErr)
	}
	return out, nil
}

func tradeValidateKeyPair(publicKeyEnc, publicKeySign string) *apierr.Error {
	if _, ok := tradeValidateKemPublicKey(publicKeyEnc); !ok {
		return tradeValidationError("publicKeyEnc 必须是 ML-KEM-768 封装公钥（1184 字节 base64url 无 padding）", "body.publicKeyEnc")
	}
	if _, ok := tradeValidateSignPublicKey(publicKeySign); !ok {
		return tradeValidationError("publicKeySign 必须是 ML-DSA-65 公钥（1952 字节 base64url 无 padding）", "body.publicKeySign")
	}
	return nil
}

func (a *api) chatTradeKeyRegister(ctx context.Context, in *chatTradeKeyInput) (*chatTradeKeyOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	enc := strings.TrimSpace(in.Body.PublicKeyEnc)
	sign := strings.TrimSpace(in.Body.PublicKeySign)
	if validationErr := tradeValidateKeyPair(enc, sign); validationErr != nil {
		return nil, validationErr
	}
	fingerprint := tradeKeyFingerprint(enc, sign)
	existing, err := a.queries.GetTradeKeyByAccount(ctx, snap.AccountID)
	switch {
	case err == nil:
		if existing.PublicKeyEnc == enc && existing.PublicKeySign == sign {
			out := &chatTradeKeyOutput{Status: http.StatusOK, CacheControl: "no-store"}
			out.Body.KeyRegistered = true
			out.Body.KeyFingerprint = existing.KeyFingerprint
			out.Body.PublicKeyEnc = existing.PublicKeyEnc
			out.Body.PublicKeySign = existing.PublicKeySign
			out.Body.Created = false
			return out, nil
		}
		return nil, tradeConflict("交易公钥已存在且与提交值不同；如需更换请使用轮换接口（PUT）", apierr.CodeTradeKeyExists).
			WithHint("首次注册后只能通过旧私钥签名轮换公钥")
	case errors.Is(err, pgx.ErrNoRows):
		// First registration.
	default:
		return nil, internalError(a.logger, "trade key lookup", err)
	}
	row, err := a.queries.InsertTradeKey(ctx, sqlcgen.InsertTradeKeyParams{
		AccountID:      snap.AccountID,
		PublicKeyEnc:   enc,
		PublicKeySign:  sign,
		KeyFingerprint: fingerprint,
	})
	if err != nil {
		if isUniqueViolation(err) {
			// Lost a race with a concurrent registration: re-read and apply the
			// same idempotent/conflict rule.
			existing, lookupErr := a.queries.GetTradeKeyByAccount(ctx, snap.AccountID)
			if lookupErr == nil {
				if existing.PublicKeyEnc == enc && existing.PublicKeySign == sign {
					out := &chatTradeKeyOutput{Status: http.StatusOK, CacheControl: "no-store"}
					out.Body.KeyRegistered = true
					out.Body.KeyFingerprint = existing.KeyFingerprint
					out.Body.PublicKeyEnc = existing.PublicKeyEnc
					out.Body.PublicKeySign = existing.PublicKeySign
					out.Body.Created = false
					return out, nil
				}
				return nil, tradeConflict("交易公钥已存在且与提交值不同", apierr.CodeTradeKeyExists)
			}
		}
		return nil, internalError(a.logger, "trade key insert", err)
	}
	if err := a.tradeAudit(ctx, a.queries, buildTradeAudit(ctx, snap, "trade.key.register", snap.AccountID, "注册交易公钥", map[string]any{
		"accountId":      snap.AccountID,
		"keyFingerprint": row.KeyFingerprint,
		"created":        true,
	})); err != nil {
		return nil, internalError(a.logger, "trade key audit", err)
	}
	out := &chatTradeKeyOutput{Status: http.StatusCreated, CacheControl: "no-store"}
	out.Body.KeyRegistered = true
	out.Body.KeyFingerprint = row.KeyFingerprint
	out.Body.PublicKeyEnc = row.PublicKeyEnc
	out.Body.PublicKeySign = row.PublicKeySign
	out.Body.Created = true
	return out, nil
}

func (a *api) chatTradeKeyRotate(ctx context.Context, in *chatTradeKeyRotateInput) (*chatTradeKeyOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	enc := strings.TrimSpace(in.Body.PublicKeyEnc)
	sign := strings.TrimSpace(in.Body.PublicKeySign)
	// State check before new-key validation: an account with no registered key
	// cannot rotate at all (409 E_TRADE_KEY_NOT_SET), regardless of the payload.
	existing, err := a.queries.GetTradeKeyByAccount(ctx, snap.AccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeConflict("尚未注册交易公钥，无法轮换", apierr.CodeTradeKeyNotSet).
			WithAction("请先用 POST /api/chat/trade/key 注册公钥")
	}
	if err != nil {
		return nil, internalError(a.logger, "trade key rotate lookup", err)
	}
	if validationErr := tradeValidateKeyPair(enc, sign); validationErr != nil {
		return nil, validationErr
	}
	canonical := tradeRotateCanonical(snap.AccountID, enc, sign)
	if !tradeVerifySignature(existing.PublicKeySign, canonical, in.Body.PreviousSignature) {
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeTradeSignatureInvalid,
			"旧公钥签名校验失败，无法轮换交易公钥").
			WithHint("previousSignature 必须对轮换规范串用当前 sign 私钥签名").
			WithAction("请确认交易密码与设备私钥后重试")
	}
	fingerprint := tradeKeyFingerprint(enc, sign)
	row, err := a.queries.UpdateTradeKey(ctx, sqlcgen.UpdateTradeKeyParams{
		AccountID:      snap.AccountID,
		PublicKeyEnc:   enc,
		PublicKeySign:  sign,
		KeyFingerprint: fingerprint,
	})
	if err != nil {
		return nil, internalError(a.logger, "trade key rotate update", err)
	}
	if err := a.tradeAudit(ctx, a.queries, buildTradeAudit(ctx, snap, "trade.key.rotate", snap.AccountID, "轮换交易公钥", map[string]any{
		"accountId":           snap.AccountID,
		"keyFingerprint":      row.KeyFingerprint,
		"previousFingerprint": existing.KeyFingerprint,
	})); err != nil {
		return nil, internalError(a.logger, "trade key rotate audit", err)
	}
	out := &chatTradeKeyOutput{Status: http.StatusOK, CacheControl: "no-store"}
	out.Body.KeyRegistered = true
	out.Body.KeyFingerprint = row.KeyFingerprint
	out.Body.PublicKeyEnc = row.PublicKeyEnc
	out.Body.PublicKeySign = row.PublicKeySign
	out.Body.Created = false
	return out, nil
}

func (a *api) chatTradeLookup(ctx context.Context, in *chatTradeLookupInput) (*chatTradeLookupOutput, error) {
	if _, apiErr := a.chatRequireSession(ctx); apiErr != nil {
		return nil, apiErr
	}
	q := strings.TrimSpace(in.Q)
	if q == "" || utf8.RuneCountInString(q) > 64 {
		return nil, tradeValidationError("q 长度必须在 1 到 64 之间", "query.q")
	}
	rows, err := a.queries.LookupTradeAccounts(ctx, q)
	if err != nil {
		return nil, internalError(a.logger, "trade lookup", err)
	}
	out := &chatTradeLookupOutput{CacheControl: "no-store"}
	out.Body.Items = make([]tradeLookupItemDTO, 0, len(rows))
	for _, row := range rows {
		item := tradeLookupItemDTO{
			AccountID:   row.AccountID,
			Username:    row.Username,
			DisplayName: row.DisplayName,
			TradeReady:  row.TradeReady,
		}
		if row.TradeReady {
			item.KeyFingerprint = row.KeyFingerprint
			item.PublicKeyEnc = row.PublicKeyEnc
		}
		out.Body.Items = append(out.Body.Items, item)
	}
	out.Body.Total = len(out.Body.Items)
	return out, nil
}
