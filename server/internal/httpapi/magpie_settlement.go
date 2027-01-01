// Magpie balance settlement sync: shared by points transfers and chat recharge.
//
// settlementGatewaySync applies the INTERNAL derived Magpie total-cost limit
// (balance + used) and the on/off gate (balance <= 0 -> off) for an account's
// binding through the matching Magpie service client, records the previous
// state so a failure can restore it, and refreshes the usage cache inside the
// same transaction. Caller must hold the per-account binding advisory lock.
package httpapi

import (
	"context"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
)

// settlementGateway holds the gateway state applied for a settlement so the
// caller can roll it back on DB failure (mirrors updateMagpieBinding).
type settlementGateway struct {
	applied []settlementGatewayApplied
	clients map[string]*magpie.Client
}

type settlementGatewayApplied struct {
	serviceID   string
	magpieKeyID string
	prevBalance int
	prevLimit   int
	prevOff     bool
	newBalance  int
}

// settlementBindingState is the pre-operation balance state for one binding:
// the fresh gateway costLeft-derived balance/used when the probe succeeded,
// else the local cached row, plus the key's real off flag when readable.
type settlementBindingState struct {
	balance int
	used    int
	off     bool
	offOK   bool
}

// settlementGatewayProbe resolves the gateway client for detail's service and
// reads keyID's live caller-key record once, returning the pre-operation
// balance state. The client is cached in gateway for the follow-up limit/off
// writes. Caller must hold the per-account binding advisory lock.
func (a *api) settlementGatewayProbe(ctx context.Context, q *sqlcgen.Queries, detail sqlcgen.GetMagpieUserKeyDetailByAccountRow, gateway *settlementGateway) (settlementBindingState, *magpie.Client, *apierr.Error) {
	client, ok := gateway.clients[detail.ServiceID]
	if !ok {
		svc, err := q.GetMagpieServiceByID(ctx, detail.ServiceID)
		if err != nil {
			return settlementBindingState{}, nil, internalError(a.logger, "settlement load service", err)
		}
		webKey, err := a.magpieOpen(svc.WebKeySealed, magpieServiceWebKeyAAD(svc.ID))
		if err != nil {
			return settlementBindingState{}, nil, internalError(a.logger, "settlement open magpie web key", err)
		}
		client = a.magpieClientFor(svc.BaseUrl, webKey)
		gateway.clients[detail.ServiceID] = client
	}
	// Fallback semantics when the probe is unavailable or the record has no
	// total limit: use the local row, clamping negatives to 0 (the local
	// balance is the last known spendable amount; used stays the local cache so
	// limit = balance + used never under-skews below 0).
	state := settlementBindingState{balance: int(detail.BalanceCents), used: int(detail.UsedCents)}
	if state.balance < 0 {
		state.balance = 0
	}
	if state.used < 0 {
		state.used = 0
	}
	probeCtx, cancelProbe := context.WithTimeout(ctx, 3*time.Second)
	remote := magpieProbeRemoteKey(probeCtx, client, detail.MagpieKeyID)
	cancelProbe()
	if remote.balanceOK {
		state.balance = remote.balance
	}
	if remote.usedOK {
		state.used = remote.used
	}
	if remote.offOK {
		state.off = remote.off
		state.offOK = true
	}
	return state, client, nil
}

// settlementGatewaySync applies the derived Magpie limit (balance + used) and
// on/off gate (balance <= 0 -> off) for an account's binding through the
// matching Magpie service client, records the previous state so a failure can
// restore it, and refreshes the used-cents cache inside the same transaction.
// state is the pre-operation gateway state from settlementGatewayProbe; the
// new wallet balance is persisted by the caller via UpdateMagpieUserBalance.
// The returned error is already a classified *apierr.Error: Magpie upstream
// failures map to 502 via magpieAdminError, while DB/cache failures map to an
// internal error so callers roll back the transaction and gateway for this
// account. Caller must hold the per-account binding advisory lock.
func (a *api) settlementGatewaySync(ctx context.Context, q *sqlcgen.Queries, detail sqlcgen.GetMagpieUserKeyDetailByAccountRow, state settlementBindingState, newBalanceCents int, gateway *settlementGateway) *apierr.Error {
	client := gateway.clients[detail.ServiceID]
	prevBalance := state.balance
	usedCents := state.used
	prevLimit := magpieLimitCents(prevBalance, usedCents)
	prevOff := prevBalance <= 0
	if state.offOK {
		prevOff = state.off
	}
	limitCents := magpieLimitCents(newBalanceCents, usedCents)
	updatedKey, hasUpdatedKey, err := a.applyMagpieLimitChange(ctx, client, detail.MagpieKeyID, limitCents, newBalanceCents)
	if err != nil {
		// Undo any limit already applied on a best-effort basis.
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_, _ = client.SetTotalCostLimit(undo, detail.MagpieKeyID, magpieCostDollarsFromCents(int32(prevLimit)))
		_, _ = client.SetKeyOff(undo, detail.MagpieKeyID, prevOff)
		cancel()
		return magpieAdminError(err)
	}
	// Register the applied gateway change BEFORE persisting the cache: if the
	// cache write fails the caller rolls back the tx and settlementGatewayRollback
	// restores this account's limit/off too.
	gateway.applied = append(gateway.applied, settlementGatewayApplied{
		serviceID:   detail.ServiceID,
		magpieKeyID: detail.MagpieKeyID,
		prevBalance: prevBalance,
		prevLimit:   prevLimit,
		prevOff:     prevOff,
		newBalance:  newBalanceCents,
	})
	used, fresh, cacheOK := magpieUsedCacheFromKey(updatedKey, hasUpdatedKey, usedCents)
	if !cacheOK {
		return nil
	}
	snapshotAt, clockErr := q.GetMagpieClockTime(ctx)
	if clockErr != nil {
		return internalError(a.logger, "settlement read db clock", clockErr)
	}
	if cacheErr := a.persistMagpieUsageCache(ctx, q, detail.AccountID, detail.MagpieKeyID, used, nil, fresh, snapshotAt.Time); cacheErr != nil {
		return internalError(a.logger, "settlement refresh usage cache", cacheErr)
	}
	return nil
}

// settlementGatewayRollback restores every applied gateway change. Callers must
// release the transaction/advisory locks BEFORE calling this.
func (a *api) settlementGatewayRollback(ctx context.Context, gateway *settlementGateway) {
	base := context.WithoutCancel(ctx)
	for _, item := range gateway.applied {
		client := gateway.clients[item.serviceID]
		if client == nil {
			continue
		}
		itemCtx, cancel := context.WithTimeout(base, 10*time.Second)
		if _, err := client.SetTotalCostLimit(itemCtx, item.magpieKeyID, magpieCostDollarsFromCents(int32(item.prevLimit))); err != nil {
			a.logger.Warn("settlement rollback cost limit failed", "error", err)
		}
		if _, err := client.SetKeyOff(itemCtx, item.magpieKeyID, item.prevOff); err != nil {
			a.logger.Warn("settlement rollback key state failed", "error", err)
		}
		cancel()
	}
}
