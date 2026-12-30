-- 0050_magpie_usage_sync.sql — Magpie Key 可看额度（quotas）与用量/余额本地缓存
-- （change fix-magpie-balance-sync）
--
--   * quotas_enabled：Hive 是否已为该用户 Key 开启 Magpie 可看额度（quotas-key）；
--     存量绑定默认 false，由定时同步补设自愈。
--   * used_cents：已用金额（分），同步自 Magpie used.cost / spend.total.cost。
--   * remaining_cents：剩余额度（分），同步自 Magpie used.costLeft；NULL＝未知/无限。
--   * usage_synced_at：用量缓存最近一次同步时间；尚未同步为 NULL。
--
-- balance_cents 仍是下发给 Magpie 的 total cost 上限（不是余额），四列只做缓存。

-- +goose Up

ALTER TABLE magpie_user_keys
  ADD COLUMN quotas_enabled boolean NOT NULL DEFAULT false,
  ADD COLUMN used_cents integer NOT NULL DEFAULT 0 CHECK (used_cents >= 0),
  ADD COLUMN remaining_cents integer CHECK (remaining_cents IS NULL OR remaining_cents >= 0),
  ADD COLUMN usage_synced_at timestamptz;

-- +goose Down

ALTER TABLE magpie_user_keys
  DROP COLUMN IF EXISTS usage_synced_at,
  DROP COLUMN IF EXISTS remaining_cents,
  DROP COLUMN IF EXISTS used_cents,
  DROP COLUMN IF EXISTS quotas_enabled;
