-- 0034_trade_points_p2p.sql — 积分交易协议（change trade-points-p2p）
--
-- 归属：积分复用 magpie_user_keys.balance_cents（不新建钱包）；本迁移新增：
--   * trade_account_keys：账户交易公钥（P-256 未压缩点 base64url）+ 指纹；
--     服务端不存交易密码/私钥。
--   * trade_intents：转账/支付意图（唯一 pending 由部分唯一索引保证）。
--   * points_ledger：积分流水（delta/balance_after/counterparty/reason/ref）。
--   * trade_products / trade_orders：商品快照与订单（只存密文信封）。
--   * event_subscriptions / event_log：订阅 ACL 与全局单调 seq 事件日志（SSE 补发）。
--
-- 边界：所有密文/签名/公钥均为客户端产物，服务端只存与校验形状；审计不落密文/签名原文。

-- +goose Up

CREATE TABLE trade_account_keys (
  account_id       uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  public_key_enc   text NOT NULL CHECK (char_length(public_key_enc) BETWEEN 80 AND 120),
  public_key_sign  text NOT NULL CHECK (char_length(public_key_sign) BETWEEN 80 AND 120),
  key_fingerprint  text NOT NULL CHECK (char_length(key_fingerprint) BETWEEN 16 AND 64),
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE trade_intents (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  kind             text NOT NULL CHECK (kind IN ('transfer', 'payment')),
  status           text NOT NULL CHECK (status IN ('pending', 'completed', 'cancelled', 'expired')),
  from_account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  to_account_id    uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  amount_cents     integer NOT NULL CHECK (amount_cents BETWEEN 1 AND 100000000),
  memo             text NOT NULL DEFAULT '' CHECK (char_length(memo) <= 200),
  ref_order_id     uuid,
  confirm_nonce    text NOT NULL CHECK (char_length(confirm_nonce) BETWEEN 16 AND 128),
  expires_at       timestamptz NOT NULL,
  idempotency_key  text CHECK (char_length(idempotency_key) BETWEEN 1 AND 128),
  created_at       timestamptz NOT NULL DEFAULT now(),
  completed_at     timestamptz,
  cancelled_at     timestamptz,
  UNIQUE (from_account_id, idempotency_key)
);

-- 同一发起方同时只能存在一笔 pending 意图（并发创建由索引兜底）。
CREATE UNIQUE INDEX trade_intents_one_pending_uq ON trade_intents (from_account_id) WHERE status = 'pending';
CREATE INDEX trade_intents_from_idx ON trade_intents (from_account_id, created_at DESC);
CREATE INDEX trade_intents_to_idx ON trade_intents (to_account_id, created_at DESC);
CREATE INDEX trade_intents_order_idx ON trade_intents (ref_order_id) WHERE ref_order_id IS NOT NULL;
CREATE INDEX trade_intents_created_idx ON trade_intents (created_at DESC);

CREATE TABLE points_ledger (
  id                       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id               uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  delta_cents              integer NOT NULL,
  balance_after_cents      integer NOT NULL CHECK (balance_after_cents >= 0),
  counterparty_account_id  uuid REFERENCES accounts(id) ON DELETE SET NULL,
  counterparty_username    text NOT NULL DEFAULT '',
  reason                   text NOT NULL CHECK (reason IN ('transfer', 'payment')),
  ref_id                   text NOT NULL DEFAULT '',
  created_at               timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX points_ledger_account_idx ON points_ledger (account_id, created_at DESC);
CREATE INDEX points_ledger_ref_idx ON points_ledger (reason, ref_id);

CREATE TABLE trade_products (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  seller_account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name               text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  description        text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
  price_cents        integer NOT NULL CHECK (price_cents BETWEEN 1 AND 100000000),
  input_schema       jsonb NOT NULL DEFAULT '{}'::jsonb,
  public_key_enc     text NOT NULL CHECK (char_length(public_key_enc) BETWEEN 80 AND 120),
  status             text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'unlisted')),
  created_at         timestamptz NOT NULL DEFAULT now(),
  updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX trade_products_seller_idx ON trade_products (seller_account_id, created_at DESC);
CREATE INDEX trade_products_status_idx ON trade_products (status, created_at DESC);

CREATE TABLE trade_orders (
  id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  product_id        uuid NOT NULL REFERENCES trade_products(id) ON DELETE RESTRICT,
  seller_account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  buyer_account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  price_cents       integer NOT NULL CHECK (price_cents BETWEEN 1 AND 100000000),
  status            text NOT NULL DEFAULT 'pending_payment'
                    CHECK (status IN ('pending_payment', 'paid', 'delivered', 'cancelled')),
  ref_intent_id     uuid REFERENCES trade_intents(id) ON DELETE SET NULL,
  buyer_input_cipher jsonb NOT NULL,
  delivery_cipher   jsonb,
  idempotency_key   text CHECK (char_length(idempotency_key) BETWEEN 1 AND 128),
  created_at        timestamptz NOT NULL DEFAULT now(),
  paid_at           timestamptz,
  delivered_at      timestamptz,
  UNIQUE (buyer_account_id, idempotency_key)
);
CREATE INDEX trade_orders_product_idx ON trade_orders (product_id, created_at DESC);
CREATE INDEX trade_orders_buyer_idx ON trade_orders (buyer_account_id, created_at DESC);
CREATE INDEX trade_orders_seller_idx ON trade_orders (seller_account_id, created_at DESC);

CREATE TABLE event_subscriptions (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  subid       text NOT NULL CHECK (char_length(subid) BETWEEN 1 AND 64 AND subid ~ '^[A-Za-z0-9._:-]+$'),
  from_ref    text NOT NULL CHECK (char_length(from_ref) BETWEEN 1 AND 128),
  topic       text NOT NULL CHECK (char_length(topic) BETWEEN 1 AND 200 AND topic ~ '^[A-Za-z0-9._:-]+$'),
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (account_id, subid)
);
CREATE INDEX event_subscriptions_topic_idx ON event_subscriptions (topic);
CREATE INDEX event_subscriptions_account_topic_idx ON event_subscriptions (account_id, topic);

CREATE TABLE event_log (
  seq            bigserial PRIMARY KEY,
  topic          text NOT NULL CHECK (char_length(topic) BETWEEN 1 AND 200),
  account_scope  uuid REFERENCES accounts(id) ON DELETE SET NULL,
  data           jsonb NOT NULL,
  created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX event_log_topic_seq_idx ON event_log (topic, seq);
CREATE INDEX event_log_scope_seq_idx ON event_log (account_scope, seq);
CREATE INDEX event_log_created_idx ON event_log (created_at);

-- +goose Down

DROP TABLE IF EXISTS event_log;
DROP TABLE IF EXISTS event_subscriptions;
DROP TABLE IF EXISTS trade_orders;
DROP TABLE IF EXISTS trade_products;
DROP TABLE IF EXISTS points_ledger;
DROP TABLE IF EXISTS trade_intents;
DROP TABLE IF EXISTS trade_account_keys;
