// Magpie 用户 Key 用量/余额缓存：触发式写路径刷新（H1b）与兜底定时同步（H2/H3）。
//
// 触发式：既有绑定的写路径（管理员调整绑定/分发、trade 结算）在 per-account
// binding advisory lock 内，拿 Magpie 写动作响应里的更新后 AdminKey 顺手刷新
// used_cents / remaining_cents / usage_synced_at。首绑/改绑是新 Key 无历史用量，
// 只写初始列（used=0、remaining=balanceCents、usage_synced_at=NULL）。
//
// 兜底：SyncMagpieUsage 按服务枚举 CallerKeys → 按 magpie_key_id 匹配本地绑定 →
// 更新缓存，并对 quotas=false 的存量 Key 补调 quotas-key=true 自愈。
package httpapi

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
)

const (
	magpieSyncDefaultInterval = 5 * time.Minute
	magpieSyncListTimeout     = 20 * time.Second
	magpieSyncKeyTimeout      = 15 * time.Second
)

// MagpieSyncRunTimeout bounds one background usage-sync round. Exported so the
// serve loop and sync tests share the same timeout contract.
const MagpieSyncRunTimeout = 60 * time.Second

// MagpieSyncInterval resolves the polling interval for the background Magpie
// usage cache sync: a zero or negative configured value falls back to the 5m
// default (config already validates the 30–86400s range).
func MagpieSyncInterval(configured time.Duration) time.Duration {
	if configured > 0 {
		return configured
	}
	return magpieSyncDefaultInterval
}

// magpieRoundCents converts a Magpie USD amount to integer cents, clamped ≥ 0.
func magpieRoundCents(usd float64) int {
	cents := int(math.Round(usd * 100))
	if cents < 0 {
		return 0
	}
	return cents
}

// magpieUsedFromRemote extracts used cents from a Magpie caller-key record:
// preferred is used.cost (when the key has limits), falling back to
// spend.total.cost (Magpie omits `used` for unlimited keys).
func magpieUsedFromRemote(key magpie.AdminKey) (int, bool) {
	if key.Used != nil {
		return magpieRoundCents(key.Used.Cost), true
	}
	if key.Spend != nil {
		return magpieRoundCents(key.Spend.Total.Cost), true
	}
	return 0, false
}

// magpieRemainingFromRemote extracts remaining cents: used.costLeft when the
// key has a cost limit, otherwise nil (unknown / unlimited).
func magpieRemainingFromRemote(key magpie.AdminKey) *int {
	if key.Used == nil || key.Used.CostLimit <= 0 {
		return nil
	}
	cents := magpieRoundCents(key.Used.CostLeft)
	return &cents
}

// magpieUsageCacheFromKey derives the cached usage columns from a write-action
// response record. hasKey is false when Magpie's key list omitted the key, in
// which case the cache must not be overwritten. When Magpie omitted `used`
// (fresh=false), remaining is derived from newCapCents minus the used value
// (spend.total.cost when present, else the previously cached used_cents) and
// usage_synced_at must NOT be bumped.
func magpieUsageCacheFromKey(key magpie.AdminKey, hasKey bool, newCapCents, prevUsedCents int) (usedCents int, remainingCents *int, fresh bool, ok bool) {
	if !hasKey {
		return 0, nil, false, false
	}
	if key.Used != nil {
		used := magpieRoundCents(key.Used.Cost)
		var rem *int
		if key.Used.CostLimit > 0 {
			c := magpieRoundCents(key.Used.CostLeft)
			rem = &c
		}
		return used, rem, true, true
	}
	used := prevUsedCents
	if key.Spend != nil {
		used = magpieRoundCents(key.Spend.Total.Cost)
	}
	remaining := newCapCents - used
	if remaining < 0 {
		remaining = 0
	}
	return used, &remaining, false, true
}

// persistMagpieUsageCache writes the cached usage columns for one binding
// inside the caller's lock and transaction. The update is guarded by
// account_id + magpie_key_id so a stale response cannot overwrite a rebound
// key, and by updated_at < snapshotAt: write-path updates of the cap
// (UpdateMagpieUserBalance / UpdateMagpieUserGroupAndBalance) stamp updated_at
// with clock_timestamp(), so a background sync snapshot taken before such a
// write cannot clobber the fresher cache (its update matches 0 rows and is
// silently skipped). All snapshotAt values come from the database clock
// (GetMagpieClockTime), never the app host clock, so skips are deterministic.
// A write path captures snapshotAt AFTER its own cap update, so its own bump
// never guards out its cache refresh. fresh=true bumps usage_synced_at;
// otherwise only used/remaining change.
func (a *api) persistMagpieUsageCache(ctx context.Context, q *sqlcgen.Queries, accountID, magpieKeyID string, usedCents int, remainingCents *int, fresh bool, snapshotAt time.Time) error {
	if a.persistMagpieUsageCacheFn != nil {
		return a.persistMagpieUsageCacheFn(ctx, q, accountID, magpieKeyID, usedCents, remainingCents, fresh)
	}
	var remaining *int32
	if remainingCents != nil {
		v := int32(*remainingCents)
		remaining = &v
	}
	snapshot := pgtype.Timestamptz{Time: snapshotAt, Valid: true}
	if fresh {
		_, err := q.UpdateMagpieUserUsage(ctx, sqlcgen.UpdateMagpieUserUsageParams{
			UsedCents:      int32(usedCents),
			RemainingCents: remaining,
			AccountID:      accountID,
			MagpieKeyID:    magpieKeyID,
			SnapshotAt:     snapshot,
		})
		return err
	}
	_, err := q.UpdateMagpieUserUsageCached(ctx, sqlcgen.UpdateMagpieUserUsageCachedParams{
		UsedCents:      int32(usedCents),
		RemainingCents: remaining,
		AccountID:      accountID,
		MagpieKeyID:    magpieKeyID,
		SnapshotAt:     snapshot,
	})
	return err
}

// applyMagpieCapChange sets a binding's total cost cap and on/off gate through
// one Magpie service client and returns the updated AdminKey plus whether the
// response contained it, for immediate cache refresh. Caller MUST hold the
// per-account magpie binding advisory lock and MUST be inside the transaction
// that persists the new cap; on error the caller runs its existing rollback.
func (a *api) applyMagpieCapChange(ctx context.Context, client *magpie.Client, keyID string, newCapCents int) (magpie.AdminKey, bool, error) {
	updated, err := client.SetTotalCostLimit(ctx, keyID, magpieCostDollarsFromCents(int32(newCapCents)))
	if err != nil {
		return magpie.AdminKey{}, false, err
	}
	hasKey := updated.ID == keyID
	final, err := client.SetKeyOff(ctx, keyID, newCapCents <= 0)
	if err != nil {
		return magpie.AdminKey{}, false, err
	}
	if final.ID == keyID {
		return final, true, nil
	}
	if hasKey {
		return updated, true, nil
	}
	return magpie.AdminKey{}, false, nil
}

// SyncMagpieUsage refreshes cached usage/quota state for every bound user key
// from its Magpie service and self-heals keys whose `quotas` is false. It is
// the fallback to the write-path refresh. Single-service and single-key
// failures are logged and never abort the rest; no audit rows are written.
// Returns the number of usage rows updated and quotas healed.
func (a *api) SyncMagpieUsage(ctx context.Context) (synced int, healed int) {
	services, err := a.queries.ListMagpieServices(ctx)
	if err != nil {
		a.logger.Warn("magpie sync list services failed", "error", err)
		return 0, 0
	}
	for _, svc := range services {
		if !svc.Enabled {
			continue
		}
		s, h := a.syncMagpieServiceUsage(ctx, svc.ID)
		synced += s
		healed += h
	}
	return synced, healed
}

func (a *api) syncMagpieServiceUsage(ctx context.Context, serviceID string) (synced int, healed int) {
	full, err := a.queries.GetMagpieServiceByID(ctx, serviceID)
	if err != nil {
		a.logger.Warn("magpie sync load service failed", "serviceId", serviceID, "error", err)
		return 0, 0
	}
	webKey, err := a.magpieOpen(full.WebKeySealed, magpieServiceWebKeyAAD(full.ID))
	if err != nil || strings.TrimSpace(webKey) == "" {
		a.logger.Warn("magpie sync open web key failed", "serviceId", serviceID, "error", err)
		return 0, 0
	}
	client := a.magpieClientFor(full.BaseUrl, webKey)
	// Snapshot time is recorded from the DATABASE clock BEFORE reading
	// /api/caller-keys: a write-path cap update stamping updated_at after this
	// instant is newer than this list response, so the guarded UPDATEs below
	// match 0 rows and skip the stale sync instead of clobbering the
	// write-path cache with pre-write data or a fake fresh usage_synced_at.
	snapshotTS, clockErr := a.queries.GetMagpieClockTime(ctx)
	if clockErr != nil {
		a.logger.Warn("magpie sync read database clock failed", "serviceId", serviceID, "error", clockErr)
		return 0, 0
	}
	snapshotTS.Valid = true
	listCtx, cancelList := context.WithTimeout(ctx, magpieSyncListTimeout)
	remoteKeys, err := client.CallerKeys(listCtx)
	cancelList()
	if err != nil {
		a.logger.Warn("magpie sync list caller keys failed", "serviceId", serviceID, "error", err)
		return 0, 0
	}
	bindings, err := a.queries.ListMagpieBindingsForSync(ctx, serviceID)
	if err != nil {
		a.logger.Warn("magpie sync list bindings failed", "serviceId", serviceID, "error", err)
		return 0, 0
	}
	byID := make(map[string]magpie.AdminKey, len(remoteKeys))
	for _, key := range remoteKeys {
		if key.ID != "" {
			byID[key.ID] = key
		}
	}
	for _, binding := range bindings {
		remote, ok := byID[binding.MagpieKeyID]
		if !ok {
			// Remote key absent: skip without clobbering cached values.
			continue
		}
		keyCtx, cancelKey := context.WithTimeout(ctx, magpieSyncKeyTimeout)
		if remote.Quotas {
			if !binding.QuotasEnabled {
				rows, flagErr := a.queries.UpdateMagpieUserQuotasEnabled(keyCtx, sqlcgen.UpdateMagpieUserQuotasEnabledParams{
					QuotasEnabled: true,
					AccountID:     binding.AccountID,
					MagpieKeyID:   binding.MagpieKeyID,
					SnapshotAt:    snapshotTS,
				})
				if flagErr != nil {
					a.logger.Warn("magpie sync persist quotas flag failed", "accountId", binding.AccountID, "error", flagErr)
				} else if rows > 0 {
					healed++
				}
			}
		} else {
			updated, healErr := client.SetQuotas(keyCtx, binding.MagpieKeyID, true)
			if healErr != nil {
				// Single-key heal failure is isolated: warn and keep syncing the
				// remaining keys; the quotas flag stays false for the next round.
				a.logger.Warn("magpie sync heal quotas failed", "serviceId", serviceID, "keyId", binding.MagpieKeyID, "error", healErr)
			} else {
				rows, flagErr := a.queries.UpdateMagpieUserQuotasEnabled(keyCtx, sqlcgen.UpdateMagpieUserQuotasEnabledParams{
					QuotasEnabled: true,
					AccountID:     binding.AccountID,
					MagpieKeyID:   binding.MagpieKeyID,
					SnapshotAt:    snapshotTS,
				})
				if flagErr != nil {
					a.logger.Warn("magpie sync persist healed quotas failed", "accountId", binding.AccountID, "error", flagErr)
				} else if rows > 0 {
					healed++
				}
				if updated.ID == binding.MagpieKeyID {
					remote = updated
				}
			}
		}
		usedCents, hasUsed := magpieUsedFromRemote(remote)
		if !hasUsed {
			cancelKey()
			continue
		}
		remaining := magpieRemainingFromRemote(remote)
		var remainingArg *int32
		if remaining != nil {
			v := int32(*remaining)
			remainingArg = &v
		}
		rows, updateErr := a.queries.UpdateMagpieUserUsage(keyCtx, sqlcgen.UpdateMagpieUserUsageParams{
			UsedCents:      int32(usedCents),
			RemainingCents: remainingArg,
			AccountID:      binding.AccountID,
			MagpieKeyID:    binding.MagpieKeyID,
			SnapshotAt:     snapshotTS,
		})
		cancelKey()
		if updateErr != nil {
			a.logger.Warn("magpie sync update usage failed", "accountId", binding.AccountID, "error", updateErr)
			continue
		}
		// rows == 0 means a write-path update bumped updated_at after our
		// snapshot: the sync is stale, not an error, and must not be counted
		// as a refreshed (synced) row.
		if rows > 0 {
			synced++
		}
	}
	return synced, healed
}
