package pay

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
)

// Entry states (pay_channel_entries.state).
const (
	EntryStateUnassigned = "unassigned"
	EntryStateCandidate  = "candidate"
	EntryStateAllocated  = "allocated"
	EntryStateConflict   = "conflict"
	EntryStateIgnored    = "ignored"
)

// Reconciliation basis values.
const (
	ReconBasisInferred = "inferred"
	ReconBasisManual   = "manual"
)

// ChannelEntry is the projection of a pay_channel_entries row.
type ChannelEntry struct {
	ID            string            `json:"id"`
	ChannelID     string            `json:"channelId"`
	ExternalTxnID string            `json:"externalTxnId"`
	AmountCents   int64             `json:"amountCents"`
	OccurredAt    time.Time         `json:"occurredAt"`
	Direction     *string           `json:"direction,omitempty"`
	Payer         *string           `json:"payer,omitempty"`
	Memo          *string           `json:"memo,omitempty"`
	RawRef        map[string]string `json:"rawRef"`
	State         string            `json:"state"`
	FirstSeenAt   time.Time         `json:"firstSeenAt"`
	LastSeenAt    time.Time         `json:"lastSeenAt"`
}

// Reconciliation is the projection of a pay_reconciliations row.
type Reconciliation struct {
	ID                 string     `json:"id"`
	OrderID            string     `json:"orderId"`
	EntryID            string     `json:"entryId"`
	Basis              string     `json:"basis"`
	ActorAccountID     *string    `json:"actorAccountId,omitempty"`
	ResolvedAt         time.Time  `json:"resolvedAt"`
	OperationID        *string    `json:"operationId,omitempty"`
	ReverseOperationID *string    `json:"reverseOperationId,omitempty"`
	DisputeReason      *string    `json:"disputeReason,omitempty"`
	Status             string     `json:"status"`
	ReversedBy         *string    `json:"reversedBy,omitempty"`
	ReversedAt         *time.Time `json:"reversedAt,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
}

const entryColumns = `id::text, channel_id::text, external_txn_id, amount_cents, occurred_at, direction, payer, memo,
	raw_ref::text, state, first_seen_at, last_seen_at`

func scanEntry(row pgx.Row) (ChannelEntry, error) {
	var e ChannelEntry
	var direction, payer, memo pgtype.Text
	var rawRef string
	if err := row.Scan(&e.ID, &e.ChannelID, &e.ExternalTxnID, &e.AmountCents, &e.OccurredAt, &direction, &payer, &memo,
		&rawRef, &e.State, &e.FirstSeenAt, &e.LastSeenAt); err != nil {
		return ChannelEntry{}, err
	}
	e.Direction = textPtr(direction)
	e.Payer = textPtr(payer)
	e.Memo = textPtr(memo)
	e.RawRef = map[string]string{}
	if rawRef != "" {
		_ = json.Unmarshal([]byte(rawRef), &e.RawRef)
	}
	return e, nil
}

// EntryInput is one fetched ledger row passed to UpsertChannelEntries.
type EntryInput struct {
	ExternalTxnID string
	AmountCents   int64
	OccurredAt    time.Time
	Direction     string
	Payer         string
	Memo          string
	RawRef        map[string]any
}

// UpsertChannelEntries inserts/refreshes entries for one channel. Entries are
// deduplicated by (channel_id, external_txn_id); a repeat with different
// amount/time marks the row conflict. Expense rows are stored as ignored.
// Returns the entries touched.
func (s *Store) UpsertChannelEntries(ctx context.Context, channelID string, entries []EntryInput, now time.Time) ([]ChannelEntry, error) {
	if !isUUID(channelID) {
		return nil, errNotFound("渠道")
	}
	if now.IsZero() {
		now = s.now()
	}
	out := make([]ChannelEntry, 0, len(entries))
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		for _, in := range entries {
			txnID := strings.TrimSpace(in.ExternalTxnID)
			if txnID == "" || len(txnID) > 128 {
				continue
			}
			state := EntryStateUnassigned
			var direction any
			if in.Direction == "expense" {
				state = EntryStateIgnored
				direction = "expense"
			} else if in.Direction == "income" {
				direction = "income"
			}
			rawRef := map[string]any{}
			for k, v := range in.RawRef {
				rawRef[k] = v
			}
			rawJSON, _ := json.Marshal(rawRef)
			if rawJSON == nil {
				rawJSON = []byte("{}")
			}
			var payer, memo any
			if strings.TrimSpace(in.Payer) != "" {
				payer = maskPayer(in.Payer)
			}
			if strings.TrimSpace(in.Memo) != "" {
				memo = truncateRunes(in.Memo, 256)
			}
			// Insert or refresh. Conflicting amount/time flips the row to conflict.
			var entry ChannelEntry
			row := tx.QueryRow(ctx, `
				INSERT INTO pay_channel_entries (
					channel_id, external_txn_id, amount_cents, occurred_at, direction, payer, memo, raw_ref, state, first_seen_at, last_seen_at
				) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8::jsonb, $9, $10, $10)
				ON CONFLICT (channel_id, external_txn_id) DO UPDATE SET
					last_seen_at = EXCLUDED.last_seen_at,
					state = CASE
						WHEN pay_channel_entries.state IN ('allocated', 'conflict') THEN pay_channel_entries.state
						WHEN pay_channel_entries.amount_cents <> EXCLUDED.amount_cents
						  OR pay_channel_entries.occurred_at <> EXCLUDED.occurred_at THEN 'conflict'
						ELSE pay_channel_entries.state
					END
				RETURNING `+entryColumns,
				channelID, txnID, in.AmountCents, in.OccurredAt.UTC(), direction, payer, memo, string(rawJSON), state, now)
			entry, err := scanEntry(row)
			if err != nil {
				return errInternal("写入渠道流水失败")
			}
			out = append(out, entry)
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	return out, nil
}

// ListChannelEntries lists entries for one channel (or all channels) ordered
// by occurred_at desc.
func (s *Store) ListChannelEntries(ctx context.Context, channelID *string, state *string, limit int) ([]ChannelEntry, error) {
	where := []string{"TRUE"}
	args := []any{}
	add := func(clause string, val any) {
		args = append(args, val)
		where = append(where, strings.ReplaceAll(clause, "?", "$"+itoa(len(args))))
	}
	if channelID != nil && isUUID(*channelID) {
		add("channel_id = ?::uuid", *channelID)
	}
	if state != nil && *state != "" {
		add("state = ?", *state)
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	args = append(args, limit)
	rows, err := s.pool.Query(ctx, `SELECT `+entryColumns+` FROM pay_channel_entries WHERE `+strings.Join(where, " AND ")+
		` ORDER BY occurred_at DESC, id DESC LIMIT $`+itoa(len(args)), args...)
	if err != nil {
		return nil, errInternal("读取渠道流水失败")
	}
	defer rows.Close()
	out := make([]ChannelEntry, 0)
	for rows.Next() {
		e, serr := scanEntry(rows)
		if serr != nil {
			return nil, errInternal("读取渠道流水失败")
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取渠道流水失败")
	}
	return out, nil
}

// GetEntry reads one channel entry by id.
func (s *Store) GetEntry(ctx context.Context, id string) (ChannelEntry, error) {
	if !isUUID(id) {
		return ChannelEntry{}, errNotFound("流水")
	}
	e, err := scanEntry(s.pool.QueryRow(ctx, `SELECT `+entryColumns+` FROM pay_channel_entries WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ChannelEntry{}, errNotFound("流水")
	}
	if err != nil {
		return ChannelEntry{}, errInternal("读取渠道流水失败")
	}
	return e, nil
}

// matchCandidate is one order that could be settled by an entry.
type matchCandidate struct {
	OrderID   string
	Payable   int64
	AppID     string
	ChannelID string
}

// MatchEntries runs automatic amount/time matching for a channel's unassigned
// income entries. One entry → 0/1/many open orders; a unique match settles in
// the same tx.
func (s *Store) MatchEntries(ctx context.Context, channelID string) (int, error) {
	if !isUUID(channelID) {
		return 0, nil
	}
	var matched int
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var payWindowSeconds int
		err := tx.QueryRow(ctx, `SELECT pay_window_seconds FROM pay_channels WHERE id = $1::uuid`, channelID).Scan(&payWindowSeconds)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return errInternal("读取渠道失败")
		}
		rows, err := tx.Query(ctx, `
			SELECT `+entryColumns+`
			  FROM pay_channel_entries
			 WHERE channel_id = $1::uuid
			   AND state IN ('unassigned', 'candidate')
			   AND direction = 'income'
			   AND amount_cents > 0
			 ORDER BY occurred_at, id
			 FOR UPDATE SKIP LOCKED`, channelID)
		if err != nil {
			return errInternal("读取待匹配流水失败")
		}
		entries := make([]ChannelEntry, 0)
		for rows.Next() {
			e, serr := scanEntry(rows)
			if serr != nil {
				rows.Close()
				return errInternal("读取待匹配流水失败")
			}
			entries = append(entries, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return errInternal("读取待匹配流水失败")
		}

		for _, entry := range entries {
			rows, err := tx.Query(ctx, `
				SELECT id::text, payable_cents, app_id::text, channel_id::text
				  FROM pay_orders
				 WHERE channel_id = $1::uuid
				   AND payable_cents = $2
				   AND payment_status = 'UNPAID'
				   AND checkout_status = 'OPEN'
				   -- Provider timestamps have second precision; an entry at second T
				   -- covers [T, T+1), so it overlaps an order created within that
				   -- second even when order.created_at has sub-second precision.
				   AND created_at < $3::timestamptz + interval '1 second'
				   AND $4::timestamptz <= expires_at + make_interval(secs => $5)
				   AND EXISTS (
				       SELECT 1 FROM pay_channels c
				        WHERE c.id = pay_orders.channel_id AND c.status = 'active'
				   )
				 ORDER BY created_at
				 FOR UPDATE SKIP LOCKED`,
				channelID, entry.AmountCents, entry.OccurredAt, entry.OccurredAt, float64(payWindowSeconds))
			if err != nil {
				return errInternal("读取匹配候选订单失败")
			}
			candidates := make([]matchCandidate, 0, 2)
			for rows.Next() {
				var c matchCandidate
				if err := rows.Scan(&c.OrderID, &c.Payable, &c.AppID, &c.ChannelID); err != nil {
					rows.Close()
					return errInternal("读取匹配候选订单失败")
				}
				candidates = append(candidates, c)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return errInternal("读取匹配候选订单失败")
			}
			switch len(candidates) {
			case 0:
				// No order yet; leave unassigned for a later scan. Only write when
				// the state actually changes: an UPDATE that touches no row still
				// fires the statement-level pay_events trigger, which would emit a
				// change frame on every idle scheduler tick.
				if entry.State != EntryStateUnassigned {
					if _, err := tx.Exec(ctx, `UPDATE pay_channel_entries SET state = 'unassigned' WHERE id = $1::uuid AND state = 'candidate'`, entry.ID); err != nil {
						return errInternal("更新流水状态失败")
					}
				}
			case 1:
				// Re-check: the order may already have an active confirmation.
				if _, err := s.settleOrderTx(ctx, tx, settleParams{
					orderID:     candidates[0].OrderID,
					entryID:     entry.ID,
					basis:       ReconBasisInferred,
					received:    entry.AmountCents,
					actor:       SystemActor(),
					now:         s.now(),
					operationID: nil,
				}); err != nil {
					if IsCode(err, CodeReconcileConflict) {
						if _, uerr := tx.Exec(ctx, `UPDATE pay_channel_entries SET state = 'conflict' WHERE id = $1::uuid`, entry.ID); uerr != nil {
							return errInternal("更新流水状态失败")
						}
						continue
					}
					return err
				}
				matched++
			default:
				// Multiple candidates → manual queue (conflict).
				if _, err := tx.Exec(ctx, `UPDATE pay_channel_entries SET state = 'conflict' WHERE id = $1::uuid`, entry.ID); err != nil {
					return errInternal("更新流水状态失败")
				}
			}
		}
		return nil
	})
	if txErr != nil {
		return 0, txErr
	}
	return matched, nil
}

type settleParams struct {
	orderID           string
	entryID           string
	basis             string
	received          int64
	receivedFromEntry bool // use the linked entry's amount as received (manual default)
	actor             Actor
	now               time.Time
	operationID       *string
	expectedVer       *int
}

// settleOrderTx performs the confirm transition shared by auto-matching and
// manual reconciliation. The order row must be locked by the caller.
func (s *Store) settleOrderTx(ctx context.Context, tx pgx.Tx, p settleParams) (Order, error) {
	if p.now.IsZero() {
		p.now = s.now()
	}
	order, _, err := scanOrderWithFingerprint(tx.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE id = $1::uuid FOR UPDATE`, p.orderID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, errNotFound("订单")
	}
	if err != nil {
		return Order{}, errInternal("读取订单失败")
	}
	if p.expectedVer != nil && order.Version != *p.expectedVer {
		return Order{}, errConflict(CodeReconcileConflict, "订单版本已变化")
	}
	if order.PaymentStatus == PaymentStatusConfirmed {
		return Order{}, errConflict(CodeReconcileConflict, "订单已确认")
	}
	// Auto-matching only targets OPEN orders; manual reconciliation may confirm a
	// late payment on an EXPIRED/CLOSED unpaid order (人工认款).
	if p.basis != ReconBasisManual && order.PaymentStatus == PaymentStatusUnpaid && order.CheckoutStatus != CheckoutStatusOpen {
		return Order{}, errConflict(CodeReconcileConflict, "订单未处于待支付状态")
	}
	// Validate the entry against channel and availability.
	entry, err := scanEntry(tx.QueryRow(ctx, `SELECT `+entryColumns+` FROM pay_channel_entries WHERE id = $1::uuid FOR UPDATE`, p.entryID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, errNotFound("流水")
	}
	if err != nil {
		return Order{}, errInternal("读取流水失败")
	}
	if entry.ChannelID != order.ChannelID {
		return Order{}, errConflict(CodeReconcileConflict, "流水与订单渠道不一致")
	}
	if entry.Direction != nil && *entry.Direction == "expense" {
		return Order{}, errConflict(CodeReconcileConflict, "支出流水不能确认收款")
	}
	if p.receivedFromEntry {
		// Manual reconcile with omitted receivedCents records the linked entry's
		// actual amount (supports partial payments), not the order's payable.
		p.received = entry.AmountCents
	}
	if p.received < 0 {
		return Order{}, errInvalid("实收金额无效")
	}
	var activeForEntry bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pay_reconciliations WHERE entry_id = $1::uuid AND status = 'active')`, p.entryID).Scan(&activeForEntry); err != nil {
		return Order{}, errInternal("读取确认记录失败")
	}
	if activeForEntry {
		return Order{}, errConflict(CodeReconcileConflict, "该流水已确认其他订单")
	}
	var activeForOrder bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pay_reconciliations WHERE order_id = $1::uuid AND status = 'active')`, p.orderID).Scan(&activeForOrder); err != nil {
		return Order{}, errInternal("读取确认记录失败")
	}
	if activeForOrder {
		return Order{}, errConflict(CodeReconcileConflict, "订单已有有效确认")
	}

	reconID, err := NewID()
	if err != nil {
		return Order{}, errInternal("生成确认记录 ID 失败")
	}
	if p.operationID != nil && strings.TrimSpace(*p.operationID) == "" {
		p.operationID = nil
	}
	var actorID *string
	if p.basis == ReconBasisManual {
		actorID = p.actor.AccountID
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO pay_reconciliations (id, order_id, entry_id, basis, actor_account_id, resolved_at, operation_id, status, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5::uuid, $6, $7, 'active', $6, $6)`,
		reconID, order.ID, p.entryID, p.basis, actorID, p.now, p.operationID); err != nil {
		if isUniqueViolation(err) {
			return Order{}, errConflict(CodeReconcileConflict, "流水或订单已被其他确认占用")
		}
		return Order{}, errInternal("写入确认记录失败")
	}
	if _, err := tx.Exec(ctx, `UPDATE pay_channel_entries SET state = 'allocated', last_seen_at = $2 WHERE id = $1::uuid`, p.entryID, p.now); err != nil {
		return Order{}, errInternal("更新流水状态失败")
	}
	newVersion := order.Version + 1
	basisValue := BasisInferred
	if p.basis == ReconBasisManual {
		basisValue = BasisManual
	}
	row := tx.QueryRow(ctx, `
		UPDATE pay_orders
		   SET payment_status = 'CONFIRMED', received_cents = $2, basis = $3, version = $4,
		       paid_at = $5, confirmed_at = $5
		 WHERE id = $1::uuid
		RETURNING `+orderColumns, order.ID, p.received, basisValue, newVersion, p.now)
	updated, err := scanOrder(row)
	if err != nil {
		return Order{}, errInternal("更新订单失败")
	}
	if err := s.releaseOrderSlotsTx(ctx, tx, order.ID, p.now); err != nil {
		return Order{}, err
	}
	payload := EventPayload{
		Schema:               "perpay:outbox-event:v2",
		EventType:            EventPaymentConfirmed,
		FinancialOperationID: reconID,
		OrderID:              updated.ID,
		MerchantOrderNo:      updated.MerchantOrderNo,
		ProductName:          derefStringPtr(updated.ProductName),
		Note:                 updated.Note,
		RequestedAmountCents: updated.RequestedCents,
		PayableAmountCents:   updated.PayableCents,
		ReceivedAmountCents:  p.received,
		Currency:             "CNY",
		PaymentStatus:        updated.PaymentStatus,
		PaymentBasis:         updated.Basis,
		RefundStatus:         "NONE",
		EventDetails:         map[string]any{},
		OrderVersion:         int64(newVersion),
		OccurredAt:           p.now.UnixMilli(),
	}
	eventID, err := s.insertEventTx(ctx, tx, updated.AppID, updated.ID, EventPaymentConfirmed, newVersion, payload, p.now)
	if err != nil {
		return Order{}, err
	}
	if err := s.createFirstDeliveryTx(ctx, tx, eventID, updated.AppID, updated.ID, p.now); err != nil {
		return Order{}, err
	}
	eventType := "pay.order.reconciled"
	summary := "人工确认收款"
	if p.basis == ReconBasisInferred {
		eventType = "pay.order.reconciled"
		summary = "自动匹配确认收款"
	}
	if err := s.auditTx(ctx, tx, p.actor, eventType, summary, "pay_order", order.ID, audit.SeverityInfo, map[string]any{
		"orderId": updated.ID, "appId": updated.AppID, "merchantOrderNo": updated.MerchantOrderNo,
		"entryId": p.entryID, "reconciliationId": reconID, "basis": basisValue, "payableCents": updated.PayableCents,
		"receivedCents": p.received, "version": newVersion, "eventId": eventID,
	}); err != nil {
		return Order{}, err
	}
	return updated, nil
}

func derefStringPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ReconcileResult is returned by manual reconcile / reverse / reconfirm.
type ReconcileResult struct {
	Order          Order          `json:"order"`
	Reconciliation Reconciliation `json:"reconciliation"`
	EventID        string         `json:"eventId,omitempty"`
	Replayed       bool           `json:"replayed"`
}

// ReconcileInput is the manual reconciliation request.
type ReconcileInput struct {
	OrderID         string
	EntryID         string
	OperationID     string
	ExpectedVersion int
	ReceivedCents   *int64
	Actor           Actor
}

// ReconcileOrder manually confirms an order against a channel entry.
// operation_id is idempotent; expected version is an optimistic lock.
// UNPAID/OPEN and DISPUTED orders can be confirmed (the latter creates a new
// version and new PAYMENT_CONFIRMED event).
func (s *Store) ReconcileOrder(ctx context.Context, in ReconcileInput) (ReconcileResult, error) {
	if !isUUID(in.OrderID) {
		return ReconcileResult{}, errNotFound("订单")
	}
	if !isUUID(in.EntryID) {
		return ReconcileResult{}, errNotFound("流水")
	}
	opID := strings.TrimSpace(in.OperationID)
	if opID == "" || len(opID) > 128 {
		return ReconcileResult{}, errInvalid("缺少幂等操作号")
	}
	var result ReconcileResult
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		// Idempotent replay: same operation id returns the recorded reconciliation.
		var existingRecon Reconciliation
		err := scanReconciliation(tx.QueryRow(ctx, `SELECT `+reconciliationColumns+` FROM pay_reconciliations WHERE operation_id = $1`, opID), &existingRecon)
		if err == nil {
			if existingRecon.OrderID != in.OrderID {
				return errConflict(CodeReconcileConflict, "幂等操作号已用于其他订单")
			}
			if existingRecon.Status != "active" {
				return errConflict(CodeReconcileConflict, "该确认操作已被撤销")
			}
			order, oerr := s.getOrderTx(ctx, tx, in.OrderID)
			if oerr != nil {
				return oerr
			}
			result = ReconcileResult{Order: order, Reconciliation: existingRecon, Replayed: true}
			return nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return errInternal("读取确认记录失败")
		}

		// Lock order before validating version.
		order, _, err := scanOrderWithFingerprint(tx.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE id = $1::uuid FOR UPDATE`, in.OrderID))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("订单")
		}
		if err != nil {
			return errInternal("读取订单失败")
		}
		if order.Version != in.ExpectedVersion {
			return errConflict(CodeReconcileConflict, "订单版本已变化，请刷新后重试")
		}
		if order.PaymentStatus != PaymentStatusUnpaid && order.PaymentStatus != PaymentStatusDisputed {
			return errConflict(CodeReconcileConflict, "订单当前状态不可确认")
		}
		receivedFromEntry := in.ReceivedCents == nil
		received := int64(0)
		if in.ReceivedCents != nil {
			received = *in.ReceivedCents
		}
		updated, serr := s.settleOrderTx(ctx, tx, settleParams{
			orderID:           in.OrderID,
			entryID:           in.EntryID,
			basis:             ReconBasisManual,
			received:          received,
			receivedFromEntry: receivedFromEntry,
			actor:             in.Actor,
			now:               s.now(),
			operationID:       &opID,
			expectedVer:       &in.ExpectedVersion,
		})
		if serr != nil {
			return serr
		}
		var recon Reconciliation
		if err := scanReconciliation(tx.QueryRow(ctx, `SELECT `+reconciliationColumns+` FROM pay_reconciliations WHERE order_id = $1::uuid AND status = 'active'`, in.OrderID), &recon); err != nil {
			return errInternal("读取确认记录失败")
		}
		result = ReconcileResult{Order: updated, Reconciliation: recon}
		return nil
	})
	if txErr != nil {
		var pe *Error
		if errors.As(txErr, &pe) && pe.Code == CodeReconcileConflict {
			s.recordFailureAudit(ctx, in.Actor, "pay.order.reconciled", "人工确认失败", "pay_order", in.OrderID, map[string]any{
				"orderId": in.OrderID, "entryId": in.EntryID, "reason": pe.Code,
			})
		}
		return ReconcileResult{}, txErr
	}
	return result, nil
}

// ReverseInput is the request to reverse a confirmed order.
type ReverseInput struct {
	OrderID     string
	Reason      string
	OperationID string
	Actor       Actor
}

// ReverseOrder reverses the active confirmation: the reconciliation row becomes
// 'reversed', the order becomes DISPUTED, a PAYMENT_DISPUTED event and first
// delivery are written in the same tx. The original PAYMENT_CONFIRMED event
// becomes revoked (no retry/resend).
func (s *Store) ReverseOrder(ctx context.Context, in ReverseInput) (ReconcileResult, error) {
	if !isUUID(in.OrderID) {
		return ReconcileResult{}, errNotFound("订单")
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return ReconcileResult{}, errInvalid("缺少撤销原因")
	}
	if len(reason) > 512 {
		reason = truncateRunes(reason, 512)
	}
	opID := strings.TrimSpace(in.OperationID)
	var result ReconcileResult
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		// Idempotent replay: the reversal stores its operation id in
		// reverse_operation_id, so a repeated call returns the same result
		// without clobbering the original confirmation's operation_id.
		if opID != "" {
			if len(opID) > 128 {
				return errInvalid("幂等操作号过长")
			}
			var existing Reconciliation
			err := scanReconciliation(tx.QueryRow(ctx, `SELECT `+reconciliationColumns+` FROM pay_reconciliations WHERE reverse_operation_id = $1`, opID), &existing)
			if err == nil {
				if existing.OrderID != in.OrderID || existing.Status != "reversed" {
					return errConflict(CodeReconcileConflict, "幂等操作号已用于其他操作")
				}
				order, oerr := s.getOrderTx(ctx, tx, in.OrderID)
				if oerr != nil {
					return oerr
				}
				result = ReconcileResult{Order: order, Reconciliation: existing, Replayed: true}
				return nil
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return errInternal("读取确认记录失败")
			}
			// Reject reuse of a confirmation operation id as a reversal id.
			var otherOwner string
			err = tx.QueryRow(ctx, `SELECT order_id::text FROM pay_reconciliations WHERE operation_id = $1`, opID).Scan(&otherOwner)
			if err == nil {
				return errConflict(CodeReconcileConflict, "幂等操作号已用于其他操作")
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return errInternal("读取确认记录失败")
			}
		}
		order, _, err := scanOrderWithFingerprint(tx.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE id = $1::uuid FOR UPDATE`, in.OrderID))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("订单")
		}
		if err != nil {
			return errInternal("读取订单失败")
		}
		if order.PaymentStatus != PaymentStatusConfirmed {
			return errConflict(CodeReconcileConflict, "仅已确认订单可以撤销")
		}
		var recon Reconciliation
		err = scanReconciliation(tx.QueryRow(ctx, `SELECT `+reconciliationColumns+` FROM pay_reconciliations WHERE order_id = $1::uuid AND status = 'active' FOR UPDATE`, in.OrderID), &recon)
		if errors.Is(err, pgx.ErrNoRows) {
			return errConflict(CodeReconcileConflict, "订单缺少有效确认记录")
		}
		if err != nil {
			return errInternal("读取确认记录失败")
		}
		now := s.now()
		var reversedBy any
		if in.Actor.AccountID != nil {
			reversedBy = *in.Actor.AccountID
		}
		var disputeReason any
		disputeReason = reason
		if len(opID) > 128 {
			return errInvalid("幂等操作号过长")
		}
		var opValue any
		if opID != "" {
			opValue = opID
		}
		if _, err := tx.Exec(ctx, `
			UPDATE pay_reconciliations
			   SET status = 'reversed', reversed_by = $2::uuid, reversed_at = $3, dispute_reason = $4,
			       reverse_operation_id = $5, updated_at = $3
			 WHERE id = $1::uuid`, recon.ID, reversedBy, now, disputeReason, opValue); err != nil {
			if isUniqueViolation(err) {
				return errConflict(CodeReconcileConflict, "幂等操作号冲突")
			}
			return errInternal("撤销确认失败")
		}
		newVersion := order.Version + 1
		row := tx.QueryRow(ctx, `
			UPDATE pay_orders
			   SET payment_status = 'DISPUTED', version = $2
			 WHERE id = $1::uuid
			RETURNING `+orderColumns, order.ID, newVersion)
		updated, err := scanOrder(row)
		if err != nil {
			return errInternal("更新订单失败")
		}
		received := int64(0)
		if updated.ReceivedCents != nil {
			received = *updated.ReceivedCents
		}
		payload := EventPayload{
			Schema:               "perpay:outbox-event:v2",
			EventType:            EventPaymentDisputed,
			FinancialOperationID: recon.ID,
			OrderID:              updated.ID,
			MerchantOrderNo:      updated.MerchantOrderNo,
			ProductName:          derefStringPtr(updated.ProductName),
			Note:                 updated.Note,
			RequestedAmountCents: updated.RequestedCents,
			PayableAmountCents:   updated.PayableCents,
			ReceivedAmountCents:  received,
			Currency:             "CNY",
			PaymentStatus:        updated.PaymentStatus,
			PaymentBasis:         updated.Basis,
			RefundStatus:         "NONE",
			EventDetails:         map[string]any{"reason": reason},
			OrderVersion:         int64(newVersion),
			OccurredAt:           now.UnixMilli(),
		}
		eventID, err := s.insertEventTx(ctx, tx, updated.AppID, updated.ID, EventPaymentDisputed, newVersion, payload, now)
		if err != nil {
			return err
		}
		if err := s.createFirstDeliveryTx(ctx, tx, eventID, updated.AppID, updated.ID, now); err != nil {
			return err
		}
		updatedRecon := recon
		if opID != "" {
			updatedRecon.ReverseOperationID = &opID
		}
		updatedRecon.Status = "reversed"
		updatedRecon.ReversedAt = &now
		updatedRecon.DisputeReason = &reason
		updatedRecon.UpdatedAt = now
		if in.Actor.AccountID != nil {
			updatedRecon.ReversedBy = in.Actor.AccountID
		}
		if err := s.auditTx(ctx, tx, in.Actor, "pay.order.reversed", "撤销订单确认", "pay_order", order.ID, audit.SeverityWarning, map[string]any{
			"orderId": updated.ID, "appId": updated.AppID, "merchantOrderNo": updated.MerchantOrderNo,
			"reconciliationId": recon.ID, "entryId": recon.EntryID, "reason": reason,
			"version": newVersion, "eventId": eventID,
		}); err != nil {
			return err
		}
		result = ReconcileResult{Order: updated, Reconciliation: updatedRecon, EventID: eventID}
		return nil
	})
	if txErr != nil {
		var pe *Error
		if errors.As(txErr, &pe) && pe.Code == CodeReconcileConflict {
			s.recordFailureAudit(ctx, in.Actor, "pay.order.reversed", "撤销确认失败", "pay_order", in.OrderID, map[string]any{
				"orderId": in.OrderID, "reason": pe.Code,
			})
		}
		return ReconcileResult{}, txErr
	}
	return result, nil
}

const reconciliationColumns = `id::text, order_id::text, entry_id::text, basis, actor_account_id::text, resolved_at,
	operation_id, reverse_operation_id, dispute_reason, status, reversed_by::text, reversed_at, created_at, updated_at`

func scanReconciliation(row pgx.Row, out *Reconciliation) error {
	var actorID, operationID, reverseOperationID, disputeReason, reversedBy pgtype.Text
	var reversedAt pgtype.Timestamptz
	if err := row.Scan(&out.ID, &out.OrderID, &out.EntryID, &out.Basis, &actorID, &out.ResolvedAt,
		&operationID, &reverseOperationID, &disputeReason, &out.Status, &reversedBy, &reversedAt, &out.CreatedAt, &out.UpdatedAt); err != nil {
		return err
	}
	out.ActorAccountID = textPtr(actorID)
	out.OperationID = textPtr(operationID)
	out.ReverseOperationID = textPtr(reverseOperationID)
	out.DisputeReason = textPtr(disputeReason)
	out.ReversedBy = textPtr(reversedBy)
	out.ReversedAt = tsPtr(reversedAt)
	return nil
}

func (s *Store) getOrderTx(ctx context.Context, tx pgx.Tx, id string) (Order, error) {
	order, _, err := scanOrderWithFingerprint(tx.QueryRow(ctx, `SELECT `+orderSelectColumns+` FROM pay_orders WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, errNotFound("订单")
	}
	if err != nil {
		return Order{}, errInternal("读取订单失败")
	}
	return order, nil
}
