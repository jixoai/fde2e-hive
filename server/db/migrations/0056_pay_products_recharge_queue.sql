-- 0056_pay_products_recharge_queue.sql — 商品货架 + 充值订单队列（幸运红包/锁单/回收）
--
--   * pay_products：可上架商品（归属交易应用；分类/名称/描述/缩略图/价格/可选到账积分/状态）。
--     商品不存二维码池字段：商品二维码池由应用绑定启用渠道的统一按金额收款码
--     （amountQrCodes）按 [price-10, price+10] 区间动态过滤。
--   * pay_orders / pay_payment_slots 金额 CHECK 改为有符号尾数（1..9999999999）：
--     payable 可小于 requested（幸运红包 -0.01..-0.10）。
--   * chat_recharge_orders 重建为充值订单状态机 queued → pending → credited|cancelled|expired；
--     每账号最多一个充值中（queued/pending）订单（部分唯一索引兜底）；积分包由
--     chat.recharge_config.packs 迁移为 pay_products（category=chat-points），配置 JSON 去掉 packs；
--     旧 pending 充值单（Alpha 零兼容、未入账）清空。
--
-- Rollback policy (Down): 金额 CHECK 保持放宽（与 0054 的 reason CHECK 同一 expand-only
-- 策略：负尾数订单存在时把 payable>=requested 窄回去会让回滚失败）；Down 删除
-- pay_products 与重建的 chat_recharge_orders 并恢复 0054 形状的空表；Up 已迁移的商品
-- 与旧充值单不恢复（Alpha 零兼容，旧 packs 数据已转入 pay_products）。

-- +goose Up

-- 0047 的内联 CHECK (payable_cents >= requested_cents) 自动命名为 pay_orders_check。
ALTER TABLE pay_orders DROP CONSTRAINT IF EXISTS pay_orders_check;
ALTER TABLE pay_orders DROP CONSTRAINT IF EXISTS pay_orders_payable_cents_check;
ALTER TABLE pay_orders ADD CONSTRAINT pay_orders_payable_cents_check
  CHECK (payable_cents BETWEEN 1 AND 9999999999);
ALTER TABLE pay_payment_slots DROP CONSTRAINT IF EXISTS pay_payment_slots_payable_cents_check;
ALTER TABLE pay_payment_slots ADD CONSTRAINT pay_payment_slots_payable_cents_check
  CHECK (payable_cents BETWEEN 1 AND 9999999999);

DROP TABLE IF EXISTS pay_products;
CREATE TABLE pay_products (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  app_id          uuid NOT NULL REFERENCES pay_apps(id) ON DELETE RESTRICT,
  category        text NOT NULL CHECK (category ~ '^[a-z0-9][a-z0-9_-]{0,39}$'),
  name            text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  description     text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
  thumbnail_url   text CHECK (thumbnail_url IS NULL OR (char_length(thumbnail_url) BETWEEN 8 AND 500 AND thumbnail_url ~ '^https://')),
  price_cents     bigint NOT NULL CHECK (price_cents BETWEEN 11 AND 9999999998),
  credits_cents   integer CHECK (credits_cents IS NULL OR credits_cents BETWEEN 1 AND 100000000),
  status          text NOT NULL DEFAULT 'listed' CHECK (status IN ('listed', 'unlisted')),
  sort_order      integer NOT NULL DEFAULT 0 CHECK (sort_order BETWEEN -1000000 AND 1000000),
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  UNIQUE (app_id, category, name)
);
CREATE INDEX pay_products_app_category_idx ON pay_products (app_id, category, sort_order, created_at DESC);

DROP TABLE IF EXISTS chat_recharge_orders;

CREATE TABLE chat_recharge_orders (
  id                             uuid PRIMARY KEY,
  account_id                     uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  product_id                     uuid NOT NULL REFERENCES pay_products(id) ON DELETE RESTRICT,
  product_name                   text NOT NULL CHECK (char_length(product_name) BETWEEN 1 AND 80),
  product_category               text NOT NULL CHECK (char_length(product_category) BETWEEN 1 AND 40),
  credits_cents                  integer NOT NULL CHECK (credits_cents BETWEEN 1 AND 100000000),
  price_cents                    bigint NOT NULL CHECK (price_cents BETWEEN 1 AND 9999999998),
  requested_amount_cents         bigint CHECK (requested_amount_cents IS NULL OR requested_amount_cents BETWEEN 1 AND 9999999999),
  payable_cents                  bigint CHECK (payable_cents IS NULL OR payable_cents BETWEEN 1 AND 9999999999),
  pay_order_id                   uuid UNIQUE REFERENCES pay_orders(id) ON DELETE RESTRICT,
  pay_app_id                     uuid NOT NULL REFERENCES pay_apps(id) ON DELETE RESTRICT,
  channel_id                     uuid REFERENCES pay_channels(id) ON DELETE RESTRICT,
  merchant_order_no              text UNIQUE CHECK (merchant_order_no IS NULL OR char_length(merchant_order_no) BETWEEN 8 AND 128),
  status                         text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'pending', 'credited', 'cancelled', 'expired')),
  idempotency_key                text CHECK (idempotency_key IS NULL OR char_length(idempotency_key) BETWEEN 1 AND 128),
  created_at                     timestamptz NOT NULL DEFAULT now(),
  activated_at                   timestamptz,
  expires_at                     timestamptz,
  cancelled_at                   timestamptz,
  closed_reason                  text CHECK (closed_reason IS NULL OR closed_reason IN ('user_cancelled', 'replaced', 'recycled', 'expired')),
  credited_at                    timestamptz,
  credited_balance_after_cents   integer CHECK (credited_balance_after_cents IS NULL OR credited_balance_after_cents >= 0),
  CONSTRAINT chat_recharge_orders_pending_fields CHECK (
    status <> 'pending' OR (pay_order_id IS NOT NULL AND payable_cents IS NOT NULL AND activated_at IS NOT NULL AND expires_at IS NOT NULL)
  ),
  CONSTRAINT chat_recharge_orders_credited_fields CHECK (
    status <> 'credited' OR (pay_order_id IS NOT NULL AND payable_cents IS NOT NULL AND credited_at IS NOT NULL)
  )
);
CREATE UNIQUE INDEX chat_recharge_orders_account_active_uq
  ON chat_recharge_orders (account_id) WHERE status IN ('queued', 'pending');
CREATE UNIQUE INDEX chat_recharge_orders_account_idempotency_uq
  ON chat_recharge_orders (account_id, idempotency_key)
  WHERE idempotency_key IS NOT NULL;
CREATE INDEX chat_recharge_orders_account_created_idx
  ON chat_recharge_orders (account_id, created_at DESC);
CREATE INDEX chat_recharge_orders_product_queue_idx
  ON chat_recharge_orders (product_id, status, created_at)
  WHERE status IN ('queued', 'pending');

-- Migrate existing chat pack config into products (category chat-points) and
-- drop the packs array from the stored config. The CASE guard keeps the uuid
-- cast safe when payAppId is missing/invalid (Alpha zero-compat: skip).
INSERT INTO pay_products (app_id, category, name, description, price_cents, credits_cents, status, sort_order)
SELECT s.app_id, 'chat-points', s.title, '', s.price_cents, s.credits_cents, 'listed', s.ord
  FROM (
    SELECT CASE
             WHEN (st.value->>'payAppId') ~ '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
             THEN (st.value->>'payAppId')::uuid END AS app_id,
           p->>'title' AS title,
           (p->>'priceCents')::bigint AS price_cents,
           (p->>'creditsCents')::integer AS credits_cents,
           (row_number() OVER (ORDER BY (p->>'title'), (p->>'priceCents')))::int AS ord
      FROM settings st, jsonb_array_elements(st.value->'packs') p
     WHERE st.key = 'chat.recharge_config'
       AND jsonb_typeof(st.value->'packs') = 'array'
       AND char_length(coalesce(p->>'title', '')) BETWEEN 1 AND 80
       AND (p->>'priceCents') ~ '^[0-9]+$'
       AND (p->>'creditsCents') ~ '^[0-9]+$'
  ) s
 WHERE s.app_id IS NOT NULL
   AND NOT EXISTS (
     SELECT 1 FROM pay_products existing
      WHERE existing.app_id = s.app_id AND existing.category = 'chat-points' AND existing.name = s.title
   );

UPDATE settings
   SET value = value - 'packs', updated_at = now()
 WHERE key = 'chat.recharge_config' AND value ? 'packs';

-- +goose Down

DROP TABLE IF EXISTS chat_recharge_orders;
DROP TABLE IF EXISTS pay_products;
-- Signed-tail amount CHECKs stay widened (expand-only, see header): narrowing
-- pay_orders.payable_cents >= requested_cents would fail as soon as a
-- negative-tail order exists.
CREATE TABLE IF NOT EXISTS chat_recharge_orders (
  id                             uuid PRIMARY KEY,
  account_id                     uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  pack_id                        text NOT NULL CHECK (char_length(pack_id) BETWEEN 2 AND 32),
  pack_title                     text NOT NULL CHECK (char_length(pack_title) BETWEEN 1 AND 80),
  credits_cents                  integer NOT NULL CHECK (credits_cents BETWEEN 1 AND 100000000),
  price_cents                    bigint NOT NULL CHECK (price_cents BETWEEN 1 AND 9999999998),
  pay_order_id                   uuid NOT NULL UNIQUE REFERENCES pay_orders(id) ON DELETE RESTRICT,
  pay_app_id                     uuid NOT NULL REFERENCES pay_apps(id) ON DELETE RESTRICT,
  merchant_order_no              text NOT NULL UNIQUE CHECK (char_length(merchant_order_no) BETWEEN 8 AND 128),
  status                         text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'credited')),
  idempotency_key                text CHECK (idempotency_key IS NULL OR char_length(idempotency_key) BETWEEN 1 AND 128),
  created_at                     timestamptz NOT NULL DEFAULT now(),
  credited_at                    timestamptz,
  credited_balance_after_cents   integer CHECK (credited_balance_after_cents IS NULL OR credited_balance_after_cents >= 0)
);
