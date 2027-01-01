// Magpie 用户 Key 用量/余额缓存：触发式写路径刷新（H1b）与兜底定时同步（H2/H3）。
//
// 语义：积分＝Hive 钱包余额（magpie_user_keys.balance_cents）。Magpie total cost
// 上限仅内部派生为 balance + used 下发（balance = costLeft，used = cost）。
//   - 同步/按需刷新：从 Magpie 记录写 used_cents 与 balance_cents（costLeft）
//     及 usage_synced_at；无 total limit 时只更新 used（balance 不变）。
//   - 写路径（管理员调整绑定/分发、积分转账结算、充值）：先探针读网关最新
//     costLeft 作为操作前余额（缺则用本地余额），再按 余额 ± 金额 计算新余额并
//     下发 limit = 新余额 + used；写路径的用量缓存刷新只写 used（余额由
//     UpdateMagpieUserBalance 单独写）。
//   - 首绑/改绑是新 Key 无历史用量：used=0、balance=初始余额、usage_synced_at=NULL。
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

// magpieLimitCents is the INTERNAL Magpie total-cost limit derived from the
// Hive wallet balance and the cached used amount: balance + used. Users and
// admin surfaces never see this number — Hive treats Magpie as a new-api
// replacement and only exposes the spendable balance (plus concurrency).
func magpieLimitCents(balanceCents, usedCents int) int {
	if balanceCents < 0 {
		balanceCents = 0
	}
	if usedCents < 0 {
		usedCents = 0
	}
	return balanceCents + usedCents
}

// magpieUsedFromRemote extracts used cents from a Magpie caller-key record.
func magpieUsedFromRemote(key magpie.AdminKey) (int, bool) {
	if key.Used != nil {
		return magpieRoundCents(key.Used.Cost), true
	}
	if key.Spend != nil {
		return magpieRoundCents(key.Spend.Total.Cost), true
	}
	return 0, false
}

// magpieBalanceFromRemote extracts the spendable wallet balance (cents) from a
// Magpie caller-key record: the total-period limit's costLeft when the key has
// a positive total cost limit. nil when the record carries no usable limit
// (balance stays unchanged). Negative costLeft clamps to 0.
func magpieBalanceFromRemote(key magpie.AdminKey) *int {
	if key.Used == nil || key.Used.CostLimit <= 0 {
		return nil
	}
	cents := magpieRoundCents(key.Used.CostLeft)
	return &cents
}

// magpieRemoteSnapshot is the fresh gateway state read from /api/caller-keys
// before a write path computes a balance change: the real off flag (if
// readable) plus the latest costLeft-derived balance and used amounts. Any
// field with ok=false falls back to the local DB row.
type magpieRemoteSnapshot struct {
	off       bool
	offOK     bool
	balance   int
	balanceOK bool
	used      int
	usedOK    bool
}

// magpieRemoteSnapshotFromKey derives the fresh gateway state from one
// AdminKey record (pure helper shared with tests).
func magpieRemoteSnapshotFromKey(key magpie.AdminKey) magpieRemoteSnapshot {
	snap := magpieRemoteSnapshot{off: key.Off, offOK: true}
	if balance := magpieBalanceFromRemote(key); balance != nil {
		snap.balance = *balance
		snap.balanceOK = true
	}
	if used, ok := magpieUsedFromRemote(key); ok {
		snap.used = used
		snap.usedOK = true
	}
	return snap
}

// magpieProbeRemoteKey reads keyID's live gateway record and extracts its off
// state, costLeft-derived balance and used amount in one CallerKeys probe.
func magpieProbeRemoteKey(ctx context.Context, client *magpie.Client, keyID string) magpieRemoteSnapshot {
	keys, err := client.CallerKeys(ctx)
	if err != nil {
		return magpieRemoteSnapshot{}
	}
	for _, key := range keys {
		if key.ID == keyID {
			return magpieRemoteSnapshotFromKey(key)
		}
	}
	return magpieRemoteSnapshot{}
}

// magpieUsedCacheFromKey derives used_cents/fresh from a write-action response
// record. hasKey is false when Magpie's key list omitted the key, in which case
// the cache must not be overwritten. When Magpie omitted `used` (fresh=false),
// used falls back to spend.total.cost when present, else the previously cached
// used_cents, and usage_synced_at is not bumped. The wallet balance is never
// derived from Magpie responses.
func magpieUsedCacheFromKey(key magpie.AdminKey, hasKey bool, prevUsedCents int) (usedCents int, fresh bool, ok bool) {
	if !hasKey {
		return 0, false, false
	}
	if key.Used != nil {
		return magpieRoundCents(key.Used.Cost), true, true
	}
	used := prevUsedCents
	if key.Spend != nil {
		used = magpieRoundCents(key.Spend.Total.Cost)
	}
	return used, false, true
}

// persistMagpieUsageCache writes the cached usage columns for one binding
// inside the caller's lock and transaction. The update is guarded by
// account_id + magpie_key_id so a stale response cannot overwrite a rebound
// key, and by updated_at < snapshotAt: write-path updates of the balance
// (UpdateMagpieUserBalance / UpdateMagpieUserGroupAndBalance) stamp updated_at
// with clock_timestamp(), so a background sync snapshot taken before such a
// write cannot clobber the fresher cache (its update matches 0 rows and is
// silently skipped). All snapshotAt values come from the database clock
// (GetMagpieClockTime), never the app host clock, so skips are deterministic.
// A write path captures snapshotAt AFTER its own balance update, so its own bump
// never guards out its cache refresh. Fresh writers do not bump updated_at, so
// the fresh update additionally requires usage_synced_at < snapshotAt and stamps
// usage_synced_at = snapshotAt: two concurrent fresh writers (background sync vs
// POST /api/chat/points/refresh in another process) can then never land the
// older snapshot last.
//
// balanceCents: nil = used-only update (write paths persist balance separately
// via UpdateMagpieUserBalance, and fresh=false responses never touch balance);
// non-nil = also write balance_cents (sync / refresh deriving costLeft).
// fresh=true writes usage_synced_at = snapshotAt; otherwise only used (and
// balance when provided) change.
func (a *api) persistMagpieUsageCache(ctx context.Context, q *sqlcgen.Queries, accountID, magpieKeyID string, usedCents int, balanceCents *int, fresh bool, snapshotAt time.Time) error {
	if a.persistMagpieUsageCacheFn != nil {
		return a.persistMagpieUsageCacheFn(ctx, q, accountID, magpieKeyID, usedCents, fresh)
	}
	snapshot := pgtype.Timestamptz{Time: snapshotAt, Valid: true}
	if fresh {
		params := sqlcgen.UpdateMagpieUserUsageParams{
			UsedCents:   int32(usedCents),
			AccountID:   accountID,
			MagpieKeyID: magpieKeyID,
			SnapshotAt:  snapshot,
		}
		if balanceCents != nil {
			b := int32(*balanceCents)
			params.BalanceCents = &b
		}
		_, err := q.UpdateMagpieUserUsage(ctx, params)
		return err
	}
	_, err := q.UpdateMagpieUserUsageCached(ctx, sqlcgen.UpdateMagpieUserUsageCachedParams{
		UsedCents:   int32(usedCents),
		AccountID:   accountID,
		MagpieKeyID: magpieKeyID,
		SnapshotAt:  snapshot,
	})
	return err
}

// applyMagpieLimitChange pushes the INTERNAL derived Magpie total-cost limit
// (balance + used) and the on/off gate (balance <= 0 -> off) through one
// Magpie service client. The limit is Hive-internal plumbing — never a user
// concept. Returns the updated AdminKey plus whether the response contained
// it, for immediate usage-cache refresh. Caller MUST hold the per-account
// magpie binding advisory lock and MUST be inside the transaction that
// persists the balance; on error the caller runs its existing rollback.
func (a *api) applyMagpieLimitChange(ctx context.Context, client *magpie.Client, keyID string, limitCents int, balanceCents int) (magpie.AdminKey, bool, error) {
	updated, err := client.SetTotalCostLimit(ctx, keyID, magpieCostDollarsFromCents(int32(limitCents)))
	if err != nil {
		return magpie.AdminKey{}, false, err
	}
	hasKey := updated.ID == keyID
	final, err := client.SetKeyOff(ctx, keyID, balanceCents <= 0)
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
		// Sync never forces off-key: when the remote costLeft reaches 0 the
		// derived limit already equals used, so Magpie rejects further spend on
		// the gateway. This refresh only writes the usage/balance cache.
		usedCents, hasUsed := magpieUsedFromRemote(remote)
		if !hasUsed {
			cancelKey()
			continue
		}
		params := sqlcgen.UpdateMagpieUserUsageParams{
			UsedCents:   int32(usedCents),
			AccountID:   binding.AccountID,
			MagpieKeyID: binding.MagpieKeyID,
			SnapshotAt:  snapshotTS,
		}
		if balanceCents := magpieBalanceFromRemote(remote); balanceCents != nil {
			b := int32(*balanceCents)
			params.BalanceCents = &b
		}
		rows, updateErr := a.queries.UpdateMagpieUserUsage(keyCtx, params)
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
