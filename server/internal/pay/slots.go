package pay

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	kitamount "github.com/jixoai/pay-kit/amount"
)

// slots.go owns tail-slot allocation and release for pay_payment_slots.
//
// Concurrent order creation on the same channel is serialised by locking the
// pay_channels row; the partial unique index
// pay_payment_slots_active_uq (channel_id, payable_cents) WHERE released_at IS NULL
// is the hard backstop.

// allocationResult is the outcome of a slot allocation inside a tx.
type allocationResult struct {
	PayableCents int64
	Slot         kitamount.Slot
	Generation   int
}

// allocateSlotTx picks the smallest available tail slot for requestedCents on
// channelID and inserts the slot row bound to orderID. The caller must hold a
// FOR UPDATE lock on the channel row.
func (s *Store) allocateSlotTx(ctx context.Context, tx pgx.Tx, channelID string, requestedCents int64, orderID string, now time.Time) (allocationResult, error) {
	allocation, err := s.allocatePreviewTx(ctx, tx, channelID, requestedCents, now)
	if err != nil {
		return allocationResult{}, err
	}
	var generation int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(generation), 0) + 1
		  FROM pay_payment_slots
		 WHERE channel_id = $1::uuid AND payable_cents = $2`,
		channelID, allocation.PayableCents).Scan(&generation); err != nil {
		return allocationResult{}, errInternal("计算槽位代数失败")
	}
	slotID, err := NewID()
	if err != nil {
		return allocationResult{}, errInternal("生成槽位 ID 失败")
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO pay_payment_slots (id, channel_id, payable_cents, order_id, generation, occupied_at)
		VALUES ($1::uuid, $2::uuid, $3, $4::uuid, $5, $6)`,
		slotID, channelID, allocation.PayableCents, orderID, generation, now); err != nil {
		if isUniqueViolation(err) {
			return allocationResult{}, errConflict(CodeConflict, "应付金额槽位并发冲突")
		}
		return allocationResult{}, errInternal("占用金额槽位失败")
	}
	return allocationResult{
		PayableCents: allocation.PayableCents,
		Slot:         allocation.Slot,
		Generation:   generation,
	}, nil
}

// releaseOrderSlotsTx releases every active slot of orderID at releasedAt and
// starts the channel cooldown: cooling_until = released_at + channel.cooldown_ms.
// Callers pass the order's actual end time (for expiry: expires_at, not the
// sweep time) so the cooldown is never restarted.
func (s *Store) releaseOrderSlotsTx(ctx context.Context, tx pgx.Tx, orderID string, releasedAt time.Time) error {
	_, err := tx.Exec(ctx, `
		UPDATE pay_payment_slots s
		   SET released_at = $2::timestamptz,
		       cooling_until = $2::timestamptz + (c.cooldown_ms * interval '1 millisecond')
		  FROM pay_channels c
		 WHERE s.order_id = $1::uuid
		   AND s.released_at IS NULL
		   AND c.id = s.channel_id`, orderID, releasedAt)
	if err != nil {
		return errInternal("释放金额槽位失败")
	}
	return nil
}

// probeSlotTx reports whether a tail slot is available for requestedCents on
// channelID without inserting anything. The caller holds the channel FOR UPDATE
// lock, so the result is stable for the rest of the transaction.
func (s *Store) probeSlotTx(ctx context.Context, tx pgx.Tx, channelID string, requestedCents int64, now time.Time) error {
	_, err := s.allocatePreviewTx(ctx, tx, channelID, requestedCents, now)
	return err
}

// allocatePreviewTx is the pure slot selection shared with allocateSlotTx.
func (s *Store) allocatePreviewTx(ctx context.Context, tx pgx.Tx, channelID string, requestedCents int64, now time.Time) (kitamount.Allocation, error) {
	rows, err := tx.Query(ctx, `
		SELECT payable_cents, released_at, cooling_until
		  FROM pay_payment_slots
		 WHERE channel_id = $1::uuid
		   AND payable_cents BETWEEN $2 AND $3
		   AND (released_at IS NULL OR cooling_until > $4)`,
		channelID, requestedCents+1, requestedCents+99, now)
	if err != nil {
		return kitamount.Allocation{}, errInternal("读取金额槽位失败")
	}
	occupied := kitamount.OccupiedSet{}
	for rows.Next() {
		var payable int64
		var releasedAt, coolingUntil *time.Time
		if err := rows.Scan(&payable, &releasedAt, &coolingUntil); err != nil {
			rows.Close()
			return kitamount.Allocation{}, errInternal("读取金额槽位失败")
		}
		offset := payable - requestedCents
		if offset < 1 || offset > 99 {
			continue
		}
		state := kitamount.SlotState{}
		if releasedAt == nil {
			state.InUse = true
		} else if coolingUntil != nil {
			state.CooldownUntil = *coolingUntil
		}
		occupied[kitamount.Slot(offset)] = state
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return kitamount.Allocation{}, errInternal("读取金额槽位失败")
	}
	rows.Close()
	allocation, aerr := kitamount.AssignCandidate(kitamount.AssignInput{
		BaseCents: requestedCents,
		MaxOffset: kitamount.MaxTailSlot,
		Occupied:  occupied,
		Now:       now,
	})
	if aerr != nil {
		var amtErr *kitamount.Error
		if errors.As(aerr, &amtErr) && amtErr.Code == kitamount.CodeNoSlot {
			pe := newError(CodeSlotsExhausted, 503, "应付金额槽位已耗尽，请稍后重试")
			if !amtErr.RetryAfter.IsZero() && amtErr.RetryAfter.After(now) {
				pe.RetryAfter = amtErr.RetryAfter.Sub(now)
			} else {
				pe.RetryAfter = 30 * time.Second
			}
			return kitamount.Allocation{}, pe
		}
		return kitamount.Allocation{}, errInvalid("金额无效")
	}
	return allocation, nil
}
