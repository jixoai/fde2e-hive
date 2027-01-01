-- 0061_points_wallet_balance.sql — 积分＝Hive 钱包余额；删除 remaining_cents（change chat-points-wallet-balance）
--
-- Owner 2027-01-02：Magpie 的 total cost「上限」是 Magpie 私有概念，不得暴露给用户/管理端。
-- Hive 只把 Magpie 当 new-api 替代品，积分对用户就是可花费余额（唯一可感知限制是并发数）。
--
--   * balance_cents 语义从「Magpie total cost 上限」改为「可花费积分余额」：
--     存量行取旧剩余值 remaining_cents（无剩余时按 max(balance_cents - used_cents, 0) 兜底）。
--   * 删除 remaining_cents 列；used_cents / usage_synced_at 保留为用量缓存（只读自 Magpie used.cost）。
--   * 之后所有写路径：充值到账 = balance += credits；转账 = 付方 -= amount、收方 += amount；
--     管理分发 add/set = 改余额。Magpie total cost 上限仅由 Hive 内部派生为 balance + used 下发。
--
-- Down：恢复 remaining_cents = max(balance_cents - used_cents, 0)；balance_cents 回写为上限近似
-- （balance + used），仅用于本地回滚。

-- +goose Up

UPDATE magpie_user_keys
   SET balance_cents = COALESCE(remaining_cents, GREATEST(balance_cents - used_cents, 0));

ALTER TABLE magpie_user_keys
  DROP COLUMN remaining_cents;

-- +goose Down

ALTER TABLE magpie_user_keys
  ADD COLUMN remaining_cents integer CHECK (remaining_cents IS NULL OR remaining_cents >= 0);

UPDATE magpie_user_keys
   SET remaining_cents = GREATEST(balance_cents - used_cents, 0),
       balance_cents = LEAST(balance_cents + used_cents, 100000000);
