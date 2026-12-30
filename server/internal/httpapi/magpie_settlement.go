// Magpie balance settlement sync: shared by points transfers and chat recharge.
//
// settlementGatewaySync applies SetTotalCostLimit + SetKeyOff for an account's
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
	prevCents   int
	prevOff     bool
	newCents    int
}

// settlementGatewaySync applies SetTotalCostLimit + SetKeyOff for an account's
// binding through the matching Magpie service client, records the previous
// state so a failure can restore it, and refreshes the usage cache inside the
// same transaction. The returned error is already a classified *apierr.Error:
// Magpie upstream failures map to 502 via magpieAdminError, while DB/cache
// failures map to an internal error so callers roll back the transaction and
// gateway for this account. Caller must hold the per-account binding advisory
// lock.
func (a *api) settlementGatewaySync(ctx context.Context, q *sqlcgen.Queries, detail sqlcgen.GetMagpieUserKeyDetailByAccountRow, newCents int, gateway *settlementGateway) *apierr.Error {
	client, ok := gateway.clients[detail.ServiceID]
	if !ok {
		svc, err := q.GetMagpieServiceByID(ctx, detail.ServiceID)
		if err != nil {
			return internalError(a.logger, "settlement load service", err)
		}
		webKey, err := a.magpieOpen(svc.WebKeySealed, magpieServiceWebKeyAAD(svc.ID))
		if err != nil {
			return internalError(a.logger, "settlement open magpie web key", err)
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
	// cache write fails the caller rolls back the tx and settlementGatewayRollback
	// restores this account's cap/off too.
	gateway.applied = append(gateway.applied, settlementGatewayApplied{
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
		return internalError(a.logger, "settlement read db clock", clockErr)
	}
	if cacheErr := a.persistMagpieUsageCache(ctx, q, detail.AccountID, detail.MagpieKeyID, usedCents, remainingCents, fresh, snapshotAt.Time); cacheErr != nil {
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
		if _, err := client.SetTotalCostLimit(itemCtx, item.magpieKeyID, magpieCostDollarsFromCents(int32(item.prevCents))); err != nil {
			a.logger.Warn("settlement rollback cost limit failed", "error", err)
		}
		if _, err := client.SetKeyOff(itemCtx, item.magpieKeyID, item.prevOff); err != nil {
			a.logger.Warn("settlement rollback key state failed", "error", err)
		}
		cancel()
	}
}
