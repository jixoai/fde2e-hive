// Trade intents / settlement (contract §1):
//
//	POST /api/chat/trade/transfers
//	POST /api/chat/trade/intents/{id}/confirm
//	POST /api/chat/trade/intents/{id}/cancel
//	GET  /api/chat/trade/intents?status=&limit=&cursor=
//	GET  /api/chat/trade/intents/{id}
//	GET  /api/chat/trade/ledger?limit=&cursor=
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
)

func init() { registerAPISlice("trade-intents", registerTradeIntentOperations) }

func registerTradeIntentOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID:   "chat-trade-transfer-create",
		Method:        http.MethodPost,
		Path:          "/api/chat/trade/transfers",
		Summary:       "创建转账意图",
		Description:   "创建 kind=transfer 的 pending 意图：校验对方存在/非本人/active/已注册公钥、发起方余额充足且已注册公钥、金额 1..100000000；已有 pending 意图返回 409 E_TRADE_ACTIVE_PENDING（details.existingIntentId + existingIntent）；同 idempotencyKey 重复请求返回同一意图。响应含 confirmNonce 与 canonicalString。",
		Tags:          []string{"chat", "trade"},
		Middlewares:   noStore,
		DefaultStatus: http.StatusCreated,
		Errors:        []int{400, 401, 403, 404, 409, 500, 503},
	}, a.chatTradeTransferCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-intent-confirm",
		Method:      http.MethodPost,
		Path:        "/api/chat/trade/intents/{id}/confirm",
		Summary:     "确认交易意图（验签并结算）",
		Description: "仅发起方可确认 pending 未过期意图；用发起方 publicKeySign（ML-DSA-65）验证对 canonicalString（fde2e-trade-confirm-v2 规范串）的签名（3309 字节 base64url 无 padding）。成功后原子更新双方积分、写两条 points_ledger、同步 Magpie limit/off-key、写审计并在提交后发布事件；payment 同事务置订单 paid。重复确认 409 不重复扣款。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 502, 503},
	}, a.chatTradeIntentConfirm)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-intent-cancel",
		Method:      http.MethodPost,
		Path:        "/api/chat/trade/intents/{id}/cancel",
		Summary:     "取消 pending 意图",
		Description: "仅发起方可取消 pending 意图；非 pending 返回 409 E_TRADE_INVALID_STATE；非参与方/非本人 404。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.chatTradeIntentCancel)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-intents-list",
		Method:      http.MethodGet,
		Path:        "/api/chat/trade/intents",
		Summary:     "列出本人相关交易意图",
		Description: "返回 from 或 to 为当前账号的意图（按 createdAt desc，游标分页），不含 confirmNonce 与签名；可按 status 过滤。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatTradeIntentsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-intent-get",
		Method:      http.MethodGet,
		Path:        "/api/chat/trade/intents/{id}",
		Summary:     "读取单个交易意图",
		Description: "仅参与方（from 或 to）可见，否则 404；不含 confirmNonce。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.chatTradeIntentGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-trade-ledger-list",
		Method:      http.MethodGet,
		Path:        "/api/chat/trade/ledger",
		Summary:     "当前账号积分流水",
		Description: "返回当前账号 points_ledger（按 createdAt desc，游标分页）。",
		Tags:        []string{"chat", "trade"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.chatTradeLedgerList)
}

// ---------------------------------------------------------------------------
// inputs / outputs
// ---------------------------------------------------------------------------

type chatTradeTransferInput struct {
	Body struct {
		ToAccountID    string `json:"toAccountId" doc:"收款方账号 id"`
		AmountCents    int    `json:"amountCents" doc:"金额（分），1..100000000"`
		Memo           string `json:"memo,omitempty" doc:"备注（≤200 字）"`
		IdempotencyKey string `json:"idempotencyKey" doc:"幂等键（1..128）"`
	}
}

type chatTradeTransferOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Intent       tradeIntentFullDTO   `json:"intent"`
		Counterparty tradeCounterpartyDTO `json:"counterparty"`
	}
}

type chatTradeIntentIDInput struct {
	ID string `path:"id" doc:"意图 id"`
}

type chatTradeIntentConfirmInput struct {
	ID string `path:"id" doc:"意图 id"`
	// Signature is optional at the schema level so a missing signature reaches
	// the handler and returns the contract's 401 E_TRADE_SIGNATURE_INVALID
	// (instead of huma's 422 validation error).
	Body struct {
		Signature string `json:"signature,omitempty" doc:"对 canonicalString 的 ML-DSA-65 签名（3309 字节 base64url 无 padding）；缺失或不可验返回 401 E_TRADE_SIGNATURE_INVALID"`
	}
}

type chatTradeConfirmOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Intent tradeIntentDTO `json:"intent"`
		Points struct {
			BalanceCents int `json:"balanceCents"`
		} `json:"points"`
		Ledger []tradeLedgerEntryDTO `json:"ledger"`
		Order  *tradeOrderDTO        `json:"order"`
	}
}

type chatTradeCancelOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Intent tradeIntentDTO `json:"intent"`
	}
}

type chatTradeIntentsListInput struct {
	Status string `query:"status,omitempty" doc:"状态过滤：pending|completed|cancelled|expired"`
	Limit  int    `query:"limit,omitempty" doc:"每页数量（默认 20，上限 100）"`
	Cursor string `query:"cursor,omitempty" doc:"游标（上一页 nextCursor）"`
}

type chatTradeIntentsListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items      []tradeIntentDTO `json:"items"`
		Total      int              `json:"total"`
		NextCursor string           `json:"nextCursor,omitempty"`
	}
}

type chatTradeIntentGetInput struct {
	ID string `path:"id" doc:"意图 id"`
}

type chatTradeIntentGetOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Intent tradeIntentDTO `json:"intent"`
	}
}

type chatTradeLedgerListInput struct {
	Limit  int    `query:"limit,omitempty" doc:"每页数量（默认 20，上限 100）"`
	Cursor string `query:"cursor,omitempty" doc:"游标（上一页 nextCursor）"`
}

type chatTradeLedgerListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items      []tradeLedgerEntryDTO `json:"items"`
		Total      int                   `json:"total"`
		NextCursor string                `json:"nextCursor,omitempty"`
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func (a *api) chatTradeKeyFor(ctx context.Context, accountID string) (*sqlcgen.GetTradeKeyByAccountRow, *apierr.Error) {
	row, err := a.queries.GetTradeKeyByAccount(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, internalError(a.logger, "trade load key", err)
	}
	return &row, nil
}

func (a *api) chatTradeRequireKey(ctx context.Context, accountID string) (*sqlcgen.GetTradeKeyByAccountRow, *apierr.Error) {
	row, apiErr := a.chatTradeKeyFor(ctx, accountID)
	if apiErr != nil {
		return nil, apiErr
	}
	if row == nil {
		return nil, tradeConflict("该账号尚未注册交易公钥", apierr.CodeTradeKeyNotSet).
			WithAction("请先设置交易密码并注册公钥")
	}
	return row, nil
}

// ---------------------------------------------------------------------------
// transfers create
// ---------------------------------------------------------------------------

func existingIntentError(intent tradeIntentDTO) *apierr.Error {
	return apierr.New(http.StatusConflict, apierr.CodeTradeActivePending,
		"已有未完成的交易，请先确认或取消后再发起新交易").
		WithHint("同一发起方同时只能存在一笔 pending 交易").
		WithDetails(apierr.Detail{Message: "existingIntentId=" + intent.ID, Location: "existingIntentId"}).
		WithDetailsObject(map[string]any{
			"existingIntentId": intent.ID,
			"existingIntent":   intent,
		})
}

func (a *api) chatTradeTransferCreate(ctx context.Context, in *chatTradeTransferInput) (*chatTradeTransferOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	fromID := snap.AccountID
	toID := strings.ToLower(strings.TrimSpace(in.Body.ToAccountID))
	amount := in.Body.AmountCents
	memo := strings.TrimSpace(in.Body.Memo)
	idemKey := strings.TrimSpace(in.Body.IdempotencyKey)

	if !tradeIDPattern.MatchString(toID) {
		return nil, tradeValidationError("toAccountId 必须是账号 id", "body.toAccountId")
	}
	if toID == fromID {
		return nil, tradeValidationError("不能向自己转账", "body.toAccountId")
	}
	if amount < 1 || amount > tradeMaxAmountCents {
		return nil, tradeValidationError("amountCents 必须在 1 到 100000000 之间", "body.amountCents")
	}
	if utf8.RuneCountInString(memo) > tradeMaxMemoRunes {
		return nil, tradeValidationError("memo 最长 200 字", "body.memo")
	}
	if idemKey == "" || utf8.RuneCountInString(idemKey) > 128 {
		return nil, tradeValidationError("idempotencyKey 必填且最长 128 字符", "body.idempotencyKey")
	}

	// Idempotency first: the same key returns the same intent without creating
	// a new one (even if the intent is no longer pending).
	if existing, err := a.queries.GetTradeIntentByIdempotency(ctx, sqlcgen.GetTradeIntentByIdempotencyParams{
		FromAccountID:  fromID,
		IdempotencyKey: idemKey,
	}); err == nil {
		out := &chatTradeTransferOutput{Status: http.StatusOK, CacheControl: "no-store"}
		out.Body.Intent = a.tradeIntentFullFromRow(existingRowFromIdempotency(existing))
		cp, cpErr := a.chatTradeCounterpartyFor(ctx, existing.ToAccountID)
		if cpErr != nil {
			return nil, cpErr
		}
		out.Body.Counterparty = cp
		return out, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, internalError(a.logger, "trade transfer idempotency lookup", err)
	}

	// Recipient must exist, be active, have a registered trade key and a
	// points binding (balance lives in magpie_user_keys).
	toAccount, toErr := a.queries.GetAccountByID(ctx, toID)
	if errors.Is(toErr, pgx.ErrNoRows) {
		return nil, tradeValidationError("收款方账号不存在", "body.toAccountId")
	}
	if toErr != nil {
		return nil, internalError(a.logger, "trade transfer load recipient", toErr)
	}
	if toAccount.Status != "active" {
		return nil, tradeValidationError("收款方账号不可用", "body.toAccountId")
	}
	toKey, keyErr := a.chatTradeKeyFor(ctx, toID)
	if keyErr != nil {
		return nil, keyErr
	}
	if toKey == nil {
		return nil, tradeValidationError("收款方尚未注册交易公钥，无法接收转账", "body.toAccountId")
	}
	if _, boundErr := a.queries.GetMagpieUserKeyDetailByAccount(ctx, toID); errors.Is(boundErr, pgx.ErrNoRows) {
		return nil, tradeValidationError("收款方尚未绑定积分账户", "body.toAccountId")
	} else if boundErr != nil {
		return nil, internalError(a.logger, "trade transfer load recipient binding", boundErr)
	}

	// Sender must have a registered key and sufficient points.
	if _, requireErr := a.chatTradeRequireKey(ctx, fromID); requireErr != nil {
		return nil, requireErr
	}
	fromBinding, bindErr := a.queries.GetMagpieUserKeyDetailByAccount(ctx, fromID)
	if errors.Is(bindErr, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeInsufficientPoints, "积分不足，无法发起转账").
			WithHint("当前账号尚未绑定积分账户（余额 0）").
			WithDetails(apierr.Detail{Message: "当前账号尚未绑定积分账户", Location: "body.amountCents"})
	}
	if bindErr != nil {
		return nil, internalError(a.logger, "trade transfer load sender binding", bindErr)
	}
	if int(fromBinding.BalanceCents) < amount {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeInsufficientPoints, "积分不足，无法发起转账").
			WithHint("当前可用积分不足以支付该金额").
			WithDetails(apierr.Detail{
				Message:  "balanceCents=" + itoa64(int64(fromBinding.BalanceCents)) + " < amountCents=" + itoa64(int64(amount)),
				Location: "body.amountCents",
			})
	}

	// One pending intent per sender (any kind): return the existing one.
	if pending, err := a.queries.GetPendingTradeIntentByFrom(ctx, fromID); err == nil {
		if pending.ExpiresAt.Valid && !pending.ExpiresAt.Time.After(time.Now()) {
			// Expired pending blocks the unique index; mark it expired and continue.
			if _, expErr := a.queries.ExpireStaleTradeIntentsForFrom(ctx, fromID); expErr != nil {
				return nil, internalError(a.logger, "trade transfer expire stale intents", expErr)
			}
		} else {
			return nil, existingIntentError(a.tradeIntentDTOFromRow(pendingRowFromPending(pending)))
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, internalError(a.logger, "trade transfer pending lookup", err)
	}

	nonce, nonceErr := tradeRandomNonce()
	if nonceErr != nil {
		return nil, internalError(a.logger, "trade transfer nonce", nonceErr)
	}
	intentID := randomUUIDv4()
	expiresAt := time.Now().Add(tradeIntentTTL)
	row, err := a.queries.InsertTradeIntent(ctx, sqlcgen.InsertTradeIntentParams{
		ID:             intentID,
		Kind:           "transfer",
		FromAccountID:  fromID,
		ToAccountID:    toID,
		AmountCents:    int32(amount),
		Memo:           memo,
		ConfirmNonce:   nonce,
		ExpiresAt:      pgtype.Timestamptz{Time: expiresAt, Valid: true},
		IdempotencyKey: &idemKey,
	})
	if err != nil {
		if isUniqueViolation(err) {
			// Either a concurrent pending or a concurrent idempotent request.
			if existing, lookupErr := a.queries.GetTradeIntentByIdempotency(ctx, sqlcgen.GetTradeIntentByIdempotencyParams{
				FromAccountID:  fromID,
				IdempotencyKey: idemKey,
			}); lookupErr == nil {
				out := &chatTradeTransferOutput{Status: http.StatusOK, CacheControl: "no-store"}
				out.Body.Intent = a.tradeIntentFullFromRow(existingRowFromIdempotency(existing))
				cp, cpErr := a.chatTradeCounterpartyFor(ctx, existing.ToAccountID)
				if cpErr != nil {
					return nil, cpErr
				}
				out.Body.Counterparty = cp
				return out, nil
			}
			if pending, pendingErr := a.queries.GetPendingTradeIntentByFrom(ctx, fromID); pendingErr == nil {
				return nil, existingIntentError(a.tradeIntentDTOFromRow(pendingRowFromPending(pending)))
			}
		}
		return nil, internalError(a.logger, "trade transfer insert intent", err)
	}
	if err := a.tradeAudit(ctx, a.queries, buildTradeAudit(ctx, snap, "trade.transfer.create", row.ID, "发起转账意图", map[string]any{
		"intentId":    row.ID,
		"kind":        row.Kind,
		"toAccountId": row.ToAccountID,
		"amountCents": int(row.AmountCents),
	})); err != nil {
		return nil, internalError(a.logger, "trade transfer audit", err)
	}
	full, err := a.queries.GetTradeIntentByID(ctx, row.ID)
	if err != nil {
		return nil, internalError(a.logger, "trade transfer reload intent", err)
	}
	cp, cpErr := a.chatTradeCounterpartyFor(ctx, toID)
	if cpErr != nil {
		return nil, cpErr
	}
	out := &chatTradeTransferOutput{Status: http.StatusCreated, CacheControl: "no-store"}
	out.Body.Intent = a.tradeIntentFullFromRow(full)
	out.Body.Counterparty = cp
	return out, nil
}

func (a *api) chatTradeCounterpartyFor(ctx context.Context, accountID string) (tradeCounterpartyDTO, *apierr.Error) {
	account, err := a.queries.GetAccountByID(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return tradeCounterpartyDTO{}, tradeValidationError("对方账号不存在", "body.toAccountId")
	}
	if err != nil {
		return tradeCounterpartyDTO{}, internalError(a.logger, "trade counterparty account", err)
	}
	key, err := a.queries.GetTradeKeyByAccount(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return tradeCounterpartyDTO{}, tradeValidationError("对方尚未注册交易公钥", "body.toAccountId")
	}
	if err != nil {
		return tradeCounterpartyDTO{}, internalError(a.logger, "trade counterparty key", err)
	}
	return tradeCounterpartyDTO{
		AccountID:      account.ID,
		Username:       account.Username,
		DisplayName:    account.DisplayName,
		PublicKeyEnc:   key.PublicKeyEnc,
		PublicKeySign:  key.PublicKeySign,
		KeyFingerprint: key.KeyFingerprint,
	}, nil
}

// row adapters: sqlc generates a distinct row struct per query, so copy into
// the canonical GetTradeIntentByIDRow shape for shared DTO mapping.
func pendingRowFromPending(row sqlcgen.GetPendingTradeIntentByFromRow) sqlcgen.GetTradeIntentByIDRow {
	return sqlcgen.GetTradeIntentByIDRow{
		ID: row.ID, Kind: row.Kind, Status: row.Status,
		FromAccountID: row.FromAccountID, FromUsername: row.FromUsername, FromDisplayName: row.FromDisplayName,
		ToAccountID: row.ToAccountID, ToUsername: row.ToUsername, ToDisplayName: row.ToDisplayName,
		AmountCents: row.AmountCents, Memo: row.Memo, RefOrderID: row.RefOrderID,
		ConfirmNonce: row.ConfirmNonce, ExpiresAt: row.ExpiresAt, IdempotencyKey: row.IdempotencyKey,
		CreatedAt: row.CreatedAt, CompletedAt: row.CompletedAt, CancelledAt: row.CancelledAt,
	}
}

func existingRowFromIdempotency(row sqlcgen.GetTradeIntentByIdempotencyRow) sqlcgen.GetTradeIntentByIDRow {
	return sqlcgen.GetTradeIntentByIDRow{
		ID: row.ID, Kind: row.Kind, Status: row.Status,
		FromAccountID: row.FromAccountID, FromUsername: row.FromUsername, FromDisplayName: row.FromDisplayName,
		ToAccountID: row.ToAccountID, ToUsername: row.ToUsername, ToDisplayName: row.ToDisplayName,
		AmountCents: row.AmountCents, Memo: row.Memo, RefOrderID: row.RefOrderID,
		ConfirmNonce: row.ConfirmNonce, ExpiresAt: row.ExpiresAt, IdempotencyKey: row.IdempotencyKey,
		CreatedAt: row.CreatedAt, CompletedAt: row.CompletedAt, CancelledAt: row.CancelledAt,
	}
}

func listRowToIntentRow(row sqlcgen.ListTradeIntentsForAccountRow) sqlcgen.GetTradeIntentByIDRow {
	return sqlcgen.GetTradeIntentByIDRow{
		ID: row.ID, Kind: row.Kind, Status: row.Status,
		FromAccountID: row.FromAccountID, FromUsername: row.FromUsername, FromDisplayName: row.FromDisplayName,
		ToAccountID: row.ToAccountID, ToUsername: row.ToUsername, ToDisplayName: row.ToDisplayName,
		AmountCents: row.AmountCents, Memo: row.Memo, RefOrderID: row.RefOrderID,
		ConfirmNonce: row.ConfirmNonce, ExpiresAt: row.ExpiresAt, IdempotencyKey: row.IdempotencyKey,
		CreatedAt: row.CreatedAt, CompletedAt: row.CompletedAt, CancelledAt: row.CancelledAt,
	}
}

// ---------------------------------------------------------------------------
// confirm (settlement)
// ---------------------------------------------------------------------------

// tradeSettlement is the result of the atomic confirm transaction.
type tradeSettlement struct {
	ledger []tradeLedgerEntryDTO
	order  *tradeOrderDTO
	events []tradeEventEnvelope
}

// tradeSettlementGateway holds the gateway state applied for a settlement so
// the caller can roll it back on DB failure (mirrors updateMagpieBinding).
type tradeSettlementGateway struct {
	applied []tradeGatewayApplied
	clients map[string]*magpie.Client
}

type tradeGatewayApplied struct {
	serviceID   string
	magpieKeyID string
	prevCents   int
	prevOff     bool
	newCents    int
}

// tradeGatewaySync applies SetTotalCostLimit + SetKeyOff for an account's
// binding through the matching Magpie service client, records the previous
// state so a failure can restore it, and refreshes the usage cache inside the
// same transaction. The returned error is already a classified *apierr.Error:
// Magpie upstream failures map to 502 via magpieAdminError, while DB/cache
// failures map to an internal error so callers roll back the transaction and
// gateway for this account. Caller must hold the per-account binding advisory
// lock.
func (a *api) tradeGatewaySync(ctx context.Context, q *sqlcgen.Queries, detail sqlcgen.GetMagpieUserKeyDetailByAccountRow, newCents int, gateway *tradeSettlementGateway) *apierr.Error {
	client, ok := gateway.clients[detail.ServiceID]
	if !ok {
		svc, err := q.GetMagpieServiceByID(ctx, detail.ServiceID)
		if err != nil {
			return internalError(a.logger, "trade confirm load sender service", err)
		}
		webKey, err := a.magpieOpen(svc.WebKeySealed, magpieServiceWebKeyAAD(svc.ID))
		if err != nil {
			return internalError(a.logger, "trade confirm open magpie web key", err)
		}
		client = a.magpieClientFor(svc.BaseUrl, webKey)
		gateway.clients[detail.ServiceID] = client
	}
	prevCents := int(detail.BalanceCents)
	prevOff := prevCents <= 0
	probeCtx, cancelProbe := context.WithTimeout(ctx, 3*time.Second)
	actualOff, probeOK := magpieKeyOffState(probeCtx, client, detail.MagpieKeyID)
	cancelProbe()
	if probeOK {
		prevOff = actualOff
	}
	updatedKey, hasUpdatedKey, err := a.applyMagpieCapChange(ctx, client, detail.MagpieKeyID, newCents)
	if err != nil {
		// Undo any cap already applied on a best-effort basis.
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_, _ = client.SetTotalCostLimit(undo, detail.MagpieKeyID, magpieCostDollarsFromCents(int32(prevCents)))
		_, _ = client.SetKeyOff(undo, detail.MagpieKeyID, prevOff)
		cancel()
		return magpieAdminError(err)
	}
	// Register the applied gateway change BEFORE persisting the cache: if the
	// cache write fails the caller rolls back the tx and tradeGatewayRollback
	// restores this account's cap/off too (previously an unrecorded applied
	// change was left on the gateway while the DB stayed unchanged).
	gateway.applied = append(gateway.applied, tradeGatewayApplied{
		serviceID:   detail.ServiceID,
		magpieKeyID: detail.MagpieKeyID,
		prevCents:   prevCents,
		prevOff:     prevOff,
		newCents:    newCents,
	})
	usedCents, remainingCents, fresh, cacheOK := magpieUsageCacheFromKey(updatedKey, hasUpdatedKey, newCents, int(detail.UsedCents))
	if !cacheOK {
		return nil
	}
	snapshotAt, clockErr := q.GetMagpieClockTime(ctx)
	if clockErr != nil {
		// Cache/DB error (not a Magpie upstream failure): map to internal
		// error so the caller rolls back tx + gateway for this account.
		return internalError(a.logger, "trade confirm read db clock", clockErr)
	}
	if cacheErr := a.persistMagpieUsageCache(ctx, q, detail.AccountID, detail.MagpieKeyID, usedCents, remainingCents, fresh, snapshotAt.Time); cacheErr != nil {
		return internalError(a.logger, "trade confirm refresh usage cache", cacheErr)
	}
	return nil
}

// tradeGatewayRollback restores every applied gateway change. Callers must
// release the transaction/advisory locks BEFORE calling this.
func (a *api) tradeGatewayRollback(ctx context.Context, gateway *tradeSettlementGateway) {
	base := context.WithoutCancel(ctx)
	for _, item := range gateway.applied {
		client := gateway.clients[item.serviceID]
		if client == nil {
			continue
		}
		itemCtx, cancel := context.WithTimeout(base, 10*time.Second)
		if _, err := client.SetTotalCostLimit(itemCtx, item.magpieKeyID, magpieCostDollarsFromCents(int32(item.prevCents))); err != nil {
			a.logger.Warn("trade settlement rollback cost limit failed", "error", err)
		}
		if _, err := client.SetKeyOff(itemCtx, item.magpieKeyID, item.prevOff); err != nil {
			a.logger.Warn("trade settlement rollback key state failed", "error", err)
		}
		cancel()
	}
}

func (a *api) chatTradeIntentConfirm(ctx context.Context, in *chatTradeIntentConfirmInput) (*chatTradeConfirmOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	intentID := strings.ToLower(strings.TrimSpace(in.ID))
	if !tradeIDPattern.MatchString(intentID) {
		return nil, tradeNotFound("交易意图不存在")
	}
	signature := strings.TrimSpace(in.Body.Signature)
	if signature == "" {
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeTradeSignatureInvalid, "缺少确认签名").
			WithHint("请对 canonicalString 签名后提交 signature")
	}

	// Serialize settlement per involved accounts with the same advisory lock
	// keys used by Magpie binding/grant/rebind (sorted to avoid deadlocks).
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "trade confirm begin tx", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)

	// Read intent first without a lock to identify the account pair for lock ordering.
	preIntent, err := qtx.GetTradeIntentByID(ctx, intentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeNotFound("交易意图不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "trade confirm load intent", err)
	}
	if preIntent.FromAccountID != snap.AccountID {
		// Non-sender callers cannot even observe the intent; do not leak existence.
		return nil, tradeNotFound("交易意图不存在")
	}

	lockAccounts := []string{preIntent.FromAccountID, preIntent.ToAccountID}
	sort.Strings(lockAccounts)
	for _, accountID := range lockAccounts {
		if err := qtx.AcquireMagpieBindingLock(ctx, "magpie-binding:"+strings.ToLower(accountID)); err != nil {
			return nil, internalError(a.logger, "trade confirm acquire lock", err)
		}
	}

	// Re-read under the row lock for the authoritative state.
	intent, err := qtx.GetTradeIntentByIDForUpdate(ctx, intentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeNotFound("交易意图不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "trade confirm lock intent", err)
	}
	if intent.FromAccountID != snap.AccountID {
		return nil, tradeNotFound("交易意图不存在")
	}
	if intent.Status != "pending" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeTradeInvalidState, "交易意图当前状态不可确认").
			WithHint("状态为 " + intent.Status + " 的意图不能再次确认").
			WithAction("如需新交易请发起一笔新的意图")
	}
	if intent.ExpiresAt.Valid && !intent.ExpiresAt.Time.After(time.Now()) {
		if _, expErr := qtx.UpdateTradeIntentExpired(ctx, intent.ID); expErr != nil {
			return nil, internalError(a.logger, "trade confirm expire intent", expErr)
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return nil, internalError(a.logger, "trade confirm expire commit", commitErr)
		}
		return nil, apierr.New(http.StatusConflict, apierr.CodeTradeIntentExpired, "交易意图已过期，请重新发起").
			WithAction("请发起一笔新的交易意图")
	}

	// Signature check: canonical string recomputed server-side from the row.
	fromKey, keyErr := qtx.GetTradeKeyByAccount(ctx, snap.AccountID)
	if errors.Is(keyErr, pgx.ErrNoRows) {
		return nil, tradeConflict("尚未注册交易公钥，无法确认交易", apierr.CodeTradeKeyNotSet)
	}
	if keyErr != nil {
		return nil, internalError(a.logger, "trade confirm load key", keyErr)
	}
	canonical := tradeConfirmCanonical(intent.ID, intent.Kind, intent.FromAccountID, intent.ToAccountID, int64(intent.AmountCents), intent.ConfirmNonce)
	if !tradeVerifySignature(fromKey.PublicKeySign, canonical, signature) {
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeTradeSignatureInvalid,
			"确认签名校验失败，交易未执行").
			WithHint("签名必须对服务端下发的 canonicalString 用当前 sign 私钥签名").
			WithAction("请重新输入交易密码确认")
	}

	amount := int64(intent.AmountCents)
	fromDetail, fromErr := qtx.GetMagpieUserKeyDetailByAccount(ctx, intent.FromAccountID)
	if errors.Is(fromErr, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeInsufficientPoints, "积分不足，无法完成交易").
			WithDetails(apierr.Detail{Message: "发起方尚未绑定积分账户", Location: "intent"})
	}
	if fromErr != nil {
		return nil, internalError(a.logger, "trade confirm load sender binding", fromErr)
	}
	toDetail, toErr := qtx.GetMagpieUserKeyDetailByAccount(ctx, intent.ToAccountID)
	if errors.Is(toErr, pgx.ErrNoRows) {
		return nil, tradeValidationError("收款方尚未绑定积分账户，无法完成结算", "intent")
	}
	if toErr != nil {
		return nil, internalError(a.logger, "trade confirm load recipient binding", toErr)
	}
	if int64(fromDetail.BalanceCents) < amount {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeInsufficientPoints, "积分不足，无法完成交易").
			WithHint("发起方当前积分小于交易金额").
			WithDetails(apierr.Detail{
				Message:  "balanceCents=" + itoa64(int64(fromDetail.BalanceCents)) + " < amountCents=" + itoa64(amount),
				Location: "intent.amountCents",
			})
	}
	newFrom := int64(fromDetail.BalanceCents) - amount
	newTo := int64(toDetail.BalanceCents) + amount
	if newTo > tradeMaxAmountCents {
		return nil, tradeConflict("收款方积分将超过上限", apierr.CodePointsCapExceeded).
			WithHint("单账号积分上限为 100000000 分（$1,000,000.00）")
	}

	// Payment intents must be tied to a pending_payment order; mark it paid in
	// the same transaction.
	var orderRow *sqlcgen.GetTradeOrderByIDForUpdateRow
	if intent.Kind == "payment" {
		orderID := strings.TrimSpace(intent.RefOrderID)
		if orderID == "" {
			return nil, apierr.New(http.StatusConflict, apierr.CodeTradeInvalidState, "支付意图缺少关联订单")
		}
		row, orderErr := qtx.GetTradeOrderByIDForUpdate(ctx, orderID)
		if errors.Is(orderErr, pgx.ErrNoRows) {
			return nil, tradeNotFound("关联订单不存在")
		}
		if orderErr != nil {
			return nil, internalError(a.logger, "trade confirm load order", orderErr)
		}
		if row.Status != "pending_payment" {
			return nil, apierr.New(http.StatusConflict, apierr.CodeOrderInvalidState, "订单当前状态不可支付").
				WithHint("订单状态为 " + row.Status)
		}
		if row.BuyerAccountID != intent.FromAccountID || row.SellerAccountID != intent.ToAccountID {
			return nil, apierr.New(http.StatusConflict, apierr.CodeTradeInvalidState, "支付意图与订单参与方不一致")
		}
		if int64(row.PriceCents) != amount {
			return nil, apierr.New(http.StatusConflict, apierr.CodeTradeInvalidState, "支付意图金额与订单金额不一致")
		}
		orderRow = &row
	}

	// Apply gateway limits first while holding the locks (same ordering as
	// updateMagpieBinding): failure rolls back gateway to prior state and the
	// DB transaction, leaving the intent pending.
	gateway := &tradeSettlementGateway{clients: map[string]*magpie.Client{}}
	if syncErr := a.tradeGatewaySync(ctx, qtx, fromDetail, int(newFrom), gateway); syncErr != nil {
		_ = tx.Rollback(ctx)
		a.tradeGatewayRollback(ctx, gateway)
		return nil, syncErr
	}
	if syncErr := a.tradeGatewaySync(ctx, qtx, toDetail, int(newTo), gateway); syncErr != nil {
		_ = tx.Rollback(ctx)
		a.tradeGatewayRollback(ctx, gateway)
		return nil, syncErr
	}

	failAfterGateway := func(msg string, failure error) (*chatTradeConfirmOutput, error) {
		_ = tx.Rollback(ctx)
		a.tradeGatewayRollback(ctx, gateway)
		return nil, internalError(a.logger, msg, failure)
	}

	if _, err := qtx.UpdateMagpieUserBalance(ctx, sqlcgen.UpdateMagpieUserBalanceParams{
		BalanceCents: int32(newFrom), AccountID: intent.FromAccountID,
	}); err != nil {
		return failAfterGateway("trade confirm update sender balance", err)
	}
	if _, err := qtx.UpdateMagpieUserBalance(ctx, sqlcgen.UpdateMagpieUserBalanceParams{
		BalanceCents: int32(newTo), AccountID: intent.ToAccountID,
	}); err != nil {
		return failAfterGateway("trade confirm update recipient balance", err)
	}
	reason := intent.Kind // "transfer" | "payment"
	now := time.Now()
	toCounter := intent.ToAccountID
	fromCounter := intent.FromAccountID
	fromLedger, err := qtx.InsertPointsLedger(ctx, sqlcgen.InsertPointsLedgerParams{
		ID:                    randomUUIDv4(),
		AccountID:             intent.FromAccountID,
		DeltaCents:            int32(-amount),
		BalanceAfterCents:     int32(newFrom),
		CounterpartyAccountID: &toCounter,
		CounterpartyUsername:  intent.ToUsername,
		Reason:                reason,
		RefID:                 intent.ID,
	})
	if err != nil {
		return failAfterGateway("trade confirm insert sender ledger", err)
	}
	_, err = qtx.InsertPointsLedger(ctx, sqlcgen.InsertPointsLedgerParams{
		ID:                    randomUUIDv4(),
		AccountID:             intent.ToAccountID,
		DeltaCents:            int32(amount),
		BalanceAfterCents:     int32(newTo),
		CounterpartyAccountID: &fromCounter,
		CounterpartyUsername:  intent.FromUsername,
		Reason:                reason,
		RefID:                 intent.ID,
	})
	if err != nil {
		return failAfterGateway("trade confirm insert recipient ledger", err)
	}
	completed, err := qtx.UpdateTradeIntentCompleted(ctx, intent.ID)
	if err != nil {
		return failAfterGateway("trade confirm mark completed", err)
	}

	settlement := tradeSettlement{
		// Only the sender's ledger row is returned in the confirm response
		// (the sender's own balance view, matching points.balanceCents).
		ledger: []tradeLedgerEntryDTO{tradeLedgerEntryFromInsert(fromLedger)},
	}

	if intent.Kind == "payment" && orderRow != nil {
		paid, paidErr := qtx.MarkTradeOrderPaid(ctx, orderRow.ID)
		if paidErr != nil {
			return failAfterGateway("trade confirm mark order paid", paidErr)
		}
		orderRow.PaidAt = paid.PaidAt
		orderRow.Status = paid.Status
		orderDTO := a.tradeOrderDTOFromRows(*orderRow, intent.FromAccountID)
		settlement.order = &orderDTO
	}

	// Audit (no ciphertext / signature bytes; lengths only).
	auditMeta := map[string]any{
		"intentId":      intent.ID,
		"kind":          intent.Kind,
		"fromAccountId": intent.FromAccountID,
		"toAccountId":   intent.ToAccountID,
		"amountCents":   int(amount),
		"newFromCents":  int(newFrom),
		"newToCents":    int(newTo),
		"signatureLen":  len(signature),
		"memoLen":       utf8.RuneCountInString(intent.Memo),
	}
	if err := a.tradeAudit(ctx, qtx, buildTradeAudit(ctx, snap, "trade.intent.confirm", intent.ID, "确认交易并结算积分", auditMeta)); err != nil {
		return failAfterGateway("trade confirm audit", err)
	}

	// Events are inserted in the same transaction (monotonic global seq) and
	// broadcast only after commit.
	events, eventErr := tradeConfirmEvents(ctx, qtx, intent, orderRow, now)
	if eventErr != nil {
		return failAfterGateway("trade confirm events", eventErr)
	}
	settlement.events = events

	if err := tx.Commit(ctx); err != nil {
		a.tradeGatewayRollback(ctx, gateway)
		return nil, internalError(a.logger, "trade confirm commit", err)
	}
	a.tradeBroadcastEvents(ctx, settlement.events)

	// Build the response intent DTO from the locked row + completion.
	intentDTO := a.tradeIntentDTOFromRow(intentRowWithTime(intent, completed.CompletedAt))
	out := &chatTradeConfirmOutput{CacheControl: "no-store"}
	out.Body.Intent = intentDTO
	out.Body.Points.BalanceCents = int(newFrom)
	out.Body.Ledger = settlement.ledger
	out.Body.Order = settlement.order
	return out, nil
}

func intentRowWithTime(row sqlcgen.GetTradeIntentByIDForUpdateRow, completedAt pgtype.Timestamptz) sqlcgen.GetTradeIntentByIDRow {
	return sqlcgen.GetTradeIntentByIDRow{
		ID: row.ID, Kind: row.Kind, Status: "completed",
		FromAccountID: row.FromAccountID, FromUsername: row.FromUsername, FromDisplayName: row.FromDisplayName,
		ToAccountID: row.ToAccountID, ToUsername: row.ToUsername, ToDisplayName: row.ToDisplayName,
		AmountCents: row.AmountCents, Memo: row.Memo, RefOrderID: row.RefOrderID,
		ConfirmNonce: row.ConfirmNonce, ExpiresAt: row.ExpiresAt, IdempotencyKey: row.IdempotencyKey,
		CreatedAt: row.CreatedAt, CompletedAt: completedAt, CancelledAt: row.CancelledAt,
	}
}

// tradeOrderDTOFromRows maps the FOR UPDATE order row (which carries
// buyer_input_cipher / delivery_cipher) to the response DTO.
func (a *api) tradeOrderDTOFromRows(row sqlcgen.GetTradeOrderByIDForUpdateRow, viewer string) tradeOrderDTO {
	base := sqlcgen.GetTradeOrderByIDRow{
		ID: row.ID, ProductID: row.ProductID, ProductName: row.ProductName,
		SellerAccountID: row.SellerAccountID, SellerUsername: row.SellerUsername, SellerDisplayName: row.SellerDisplayName,
		BuyerAccountID: row.BuyerAccountID, BuyerUsername: row.BuyerUsername, BuyerDisplayName: row.BuyerDisplayName,
		PriceCents: row.PriceCents, Status: row.Status, RefIntentID: row.RefIntentID,
		BuyerInputCipher: row.BuyerInputCipher, DeliveryCipher: row.DeliveryCipher,
		BuyerPublicKeyEnc: row.BuyerPublicKeyEnc,
		CreatedAt:         row.CreatedAt, PaidAt: row.PaidAt, DeliveredAt: row.DeliveredAt,
	}
	return a.tradeOrderDTOFromRow(base, viewer)
}

// tradeConfirmEvents builds the §3 settlement events for a completed intent.
func tradeConfirmEvents(ctx context.Context, q *sqlcgen.Queries, intent sqlcgen.GetTradeIntentByIDForUpdateRow, order *sqlcgen.GetTradeOrderByIDForUpdateRow, createdAt time.Time) ([]tradeEventEnvelope, error) {
	amount := int(intent.AmountCents)
	if intent.Kind == "transfer" {
		payload, _ := json.Marshal(map[string]any{
			"type":          "trade.transfer.completed",
			"intentId":      intent.ID,
			"fromAccountId": intent.FromAccountID,
			"fromUsername":  intent.FromUsername,
			"toAccountId":   intent.ToAccountID,
			"amountCents":   amount,
			"memo":          intent.Memo,
		})
		events := make([]tradeEventEnvelope, 0, 2)
		toEv, err := tradeInsertEvent(ctx, q, "account:"+intent.ToAccountID, intent.ToAccountID, payload)
		if err != nil {
			return nil, err
		}
		events = append(events, toEv)
		fromEv, err := tradeInsertEvent(ctx, q, "account:"+intent.FromAccountID, intent.FromAccountID, payload)
		if err != nil {
			return nil, err
		}
		events = append(events, fromEv)
		return events, nil
	}
	if order == nil {
		return nil, nil
	}
	orderPayload, _ := json.Marshal(map[string]any{
		"type":             "order.paid",
		"orderId":          order.ID,
		"productId":        order.ProductID,
		"productName":      order.ProductName,
		"priceCents":       int(order.PriceCents),
		"buyerAccountId":   order.BuyerAccountID,
		"buyerUsername":    order.BuyerUsername,
		"buyerInputCipher": json.RawMessage(order.BuyerInputCipher),
		"createdAt":        order.CreatedAt.Time.UTC().Format(time.RFC3339Nano),
	})
	buyerPayload, _ := json.Marshal(map[string]any{
		"type":        "trade.payment.completed",
		"intentId":    intent.ID,
		"orderId":     order.ID,
		"amountCents": amount,
	})
	events := make([]tradeEventEnvelope, 0, 4)
	specs := []struct {
		topic string
		scope string
		data  json.RawMessage
	}{
		{"product:" + order.ProductID + ":orders", "", orderPayload},
		{"account:" + order.SellerAccountID, order.SellerAccountID, orderPayload},
		{"order:" + order.ID, "", orderPayload},
		{"account:" + order.BuyerAccountID, order.BuyerAccountID, buyerPayload},
	}
	for _, spec := range specs {
		ev, err := tradeInsertEvent(ctx, q, spec.topic, spec.scope, spec.data)
		if err != nil {
			return nil, err
		}
		events = append(events, ev)
	}
	return events, nil
}

// ---------------------------------------------------------------------------
// cancel
// ---------------------------------------------------------------------------

func (a *api) chatTradeIntentCancel(ctx context.Context, in *chatTradeIntentIDInput) (*chatTradeCancelOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	intentID := strings.ToLower(strings.TrimSpace(in.ID))
	if !tradeIDPattern.MatchString(intentID) {
		return nil, tradeNotFound("交易意图不存在")
	}
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return nil, internalError(a.logger, "trade cancel begin tx", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := a.queries.WithTx(tx)
	intent, err := qtx.GetTradeIntentByIDForUpdate(ctx, intentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeNotFound("交易意图不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "trade cancel lock intent", err)
	}
	if intent.FromAccountID != snap.AccountID {
		return nil, tradeNotFound("交易意图不存在")
	}
	if intent.Status != "pending" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeTradeInvalidState, "交易意图当前状态不可取消").
			WithHint("仅 pending 状态可以取消（当前 " + intent.Status + "）")
	}
	cancelled, err := qtx.UpdateTradeIntentCancelled(ctx, intentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeTradeInvalidState, "交易意图当前状态不可取消")
		}
		return nil, internalError(a.logger, "trade cancel update intent", err)
	}
	if err := a.tradeAudit(ctx, qtx, buildTradeAudit(ctx, snap, "trade.intent.cancel", intentID, "取消交易意图", map[string]any{
		"intentId": intentID,
		"kind":     intent.Kind,
	})); err != nil {
		return nil, internalError(a.logger, "trade cancel audit", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(a.logger, "trade cancel commit", err)
	}
	row := sqlcgen.GetTradeIntentByIDRow{
		ID: intent.ID, Kind: intent.Kind, Status: "cancelled",
		FromAccountID: intent.FromAccountID, FromUsername: intent.FromUsername, FromDisplayName: intent.FromDisplayName,
		ToAccountID: intent.ToAccountID, ToUsername: intent.ToUsername, ToDisplayName: intent.ToDisplayName,
		AmountCents: intent.AmountCents, Memo: intent.Memo, RefOrderID: intent.RefOrderID,
		ConfirmNonce: intent.ConfirmNonce, ExpiresAt: intent.ExpiresAt, IdempotencyKey: intent.IdempotencyKey,
		CreatedAt: intent.CreatedAt, CompletedAt: intent.CompletedAt, CancelledAt: cancelled.CancelledAt,
	}
	out := &chatTradeCancelOutput{CacheControl: "no-store"}
	out.Body.Intent = a.tradeIntentDTOFromRow(row)
	return out, nil
}

// ---------------------------------------------------------------------------
// list / get / ledger
// ---------------------------------------------------------------------------

func (a *api) chatTradeIntentsList(ctx context.Context, in *chatTradeIntentsListInput) (*chatTradeIntentsListOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	status := strings.TrimSpace(in.Status)
	switch status {
	case "", "pending", "completed", "cancelled", "expired":
	default:
		return nil, tradeValidationError("status 只能是 pending/completed/cancelled/expired", "query.status")
	}
	limit := tradeClampLimit(in.Limit)
	cursorAt, cursorID, cursorErr := tradeDecodeCursor(in.Cursor)
	if cursorErr != nil {
		return nil, cursorErr
	}
	params := sqlcgen.ListTradeIntentsForAccountParams{
		AccountID:       snap.AccountID,
		Status:          stringPtrIf(status),
		CursorCreatedAt: cursorAt,
		CursorID:        cursorID,
		Limit:           int32(limit),
	}
	rows, err := a.queries.ListTradeIntentsForAccount(ctx, params)
	if err != nil {
		return nil, internalError(a.logger, "trade list intents", err)
	}
	total, err := a.queries.CountTradeIntentsForAccount(ctx, sqlcgen.CountTradeIntentsForAccountParams{
		AccountID: snap.AccountID,
		Status:    stringPtrIf(status),
	})
	if err != nil {
		return nil, internalError(a.logger, "trade count intents", err)
	}
	out := &chatTradeIntentsListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]tradeIntentDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, a.tradeIntentDTOFromRow(listRowToIntentRow(row)))
	}
	out.Body.Total = int(total)
	if len(rows) == limit {
		last := rows[len(rows)-1]
		out.Body.NextCursor = tradeEncodeCursor(last.CreatedAt.Time, last.ID)
	}
	return out, nil
}

func (a *api) chatTradeIntentGet(ctx context.Context, in *chatTradeIntentGetInput) (*chatTradeIntentGetOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	intentID := strings.ToLower(strings.TrimSpace(in.ID))
	if !tradeIDPattern.MatchString(intentID) {
		return nil, tradeNotFound("交易意图不存在")
	}
	row, err := a.queries.GetTradeIntentByID(ctx, intentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tradeNotFound("交易意图不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "trade get intent", err)
	}
	if row.FromAccountID != snap.AccountID && row.ToAccountID != snap.AccountID {
		return nil, tradeNotFound("交易意图不存在")
	}
	out := &chatTradeIntentGetOutput{CacheControl: "no-store"}
	out.Body.Intent = a.tradeIntentDTOFromRow(row)
	return out, nil
}

func (a *api) chatTradeLedgerList(ctx context.Context, in *chatTradeLedgerListInput) (*chatTradeLedgerListOutput, error) {
	snap, apiErr := a.chatRequireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	limit := tradeClampLimit(in.Limit)
	cursorAt, cursorID, cursorErr := tradeDecodeCursor(in.Cursor)
	if cursorErr != nil {
		return nil, cursorErr
	}
	rows, err := a.queries.ListPointsLedgerForAccount(ctx, sqlcgen.ListPointsLedgerForAccountParams{
		AccountID:       snap.AccountID,
		CursorCreatedAt: cursorAt,
		CursorID:        cursorID,
		Limit:           int32(limit),
	})
	if err != nil {
		return nil, internalError(a.logger, "trade list ledger", err)
	}
	total, err := a.queries.CountPointsLedgerForAccount(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "trade count ledger", err)
	}
	out := &chatTradeLedgerListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]tradeLedgerEntryDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, tradeLedgerEntryFromRow(row))
	}
	out.Body.Total = int(total)
	if len(rows) == limit {
		last := rows[len(rows)-1]
		out.Body.NextCursor = tradeEncodeCursor(last.CreatedAt.Time, last.ID)
	}
	return out, nil
}
