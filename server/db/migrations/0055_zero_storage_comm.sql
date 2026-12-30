-- 0055_zero_storage_comm.sql — 零存储通讯最终清理（Owner 2026-12-31 裁决）
--
-- 原则：服务端只做「内存通讯中继 + 积分账本（唯一写库）」。
--   * 删除旧架构所有持久化表：trade_orders / trade_products / trade_intents /
--     trade_account_keys / message_keys / event_subscriptions / event_log。
--   * points_ledger 增加 memo 列（≤200 字，默认 ''）。
--   * 清理旧架构写入的 audit_events 事实（trade.* / message_key.*）。
--   * 保留 points_ledger、magpie_user_keys、accounts、chat_sessions 及其它系统表。
--
-- Down 重建空表（旧结构最小骨架）并删除 memo 列；已删除的 audit 行不恢复。

-- +goose Up

DROP TABLE IF EXISTS trade_orders;
DROP TABLE IF EXISTS trade_products;
DROP TABLE IF EXISTS trade_intents;
DROP TABLE IF EXISTS trade_account_keys;
DROP TABLE IF EXISTS message_keys;
DROP TABLE IF EXISTS event_subscriptions;
DROP TABLE IF EXISTS event_log;

ALTER TABLE points_ledger
  ADD COLUMN IF NOT EXISTS memo text NOT NULL DEFAULT ''
  CONSTRAINT points_ledger_memo_check CHECK (char_length(memo) <= 200);

DELETE FROM audit_events
WHERE event_type LIKE 'trade.%' OR event_type LIKE 'message_key.%';

-- +goose Down

DROP TABLE IF EXISTS event_log;
DROP TABLE IF EXISTS event_subscriptions;
DROP TABLE IF EXISTS message_keys;
DROP TABLE IF EXISTS trade_account_keys;
DROP TABLE IF EXISTS trade_intents;
DROP TABLE IF EXISTS trade_products;
DROP TABLE IF EXISTS trade_orders;

ALTER TABLE points_ledger DROP CONSTRAINT IF EXISTS points_ledger_memo_check;
ALTER TABLE points_ledger DROP COLUMN IF EXISTS memo;

CREATE TABLE trade_account_keys (
  account_id       uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  public_key_enc   text NOT NULL CHECK (char_length(public_key_enc) BETWEEN 1000 AND 4000),
  public_key_sign  text NOT NULL CHECK (char_length(public_key_sign) BETWEEN 1000 AND 6000),
  key_fingerprint  text NOT NULL CHECK (char_length(key_fingerprint) BETWEEN 16 AND 64),
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE message_keys (
  account_id       uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  kem_public_key   text NOT NULL CHECK (char_length(kem_public_key) BETWEEN 1000 AND 4000),
  sign_public_key  text NOT NULL CHECK (char_length(sign_public_key) BETWEEN 1000 AND 6000),
  key_fingerprint  text NOT NULL CHECK (char_length(key_fingerprint) BETWEEN 16 AND 64),
  algorithm        text NOT NULL DEFAULT 'MLKEM768-MLDSA65-SHA3-AES256GCM',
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
CREATE UNIQUE INDEX trade_intents_one_pending_uq ON trade_intents (from_account_id) WHERE status = 'pending';
CREATE INDEX trade_intents_from_idx ON trade_intents (from_account_id, created_at DESC);
CREATE INDEX trade_intents_to_idx ON trade_intents (to_account_id, created_at DESC);
CREATE INDEX trade_intents_order_idx ON trade_intents (ref_order_id) WHERE ref_order_id IS NOT NULL;
CREATE INDEX trade_intents_created_idx ON trade_intents (created_at DESC);

CREATE TABLE trade_products (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  seller_account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name               text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  description        text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
  price_cents        integer NOT NULL CHECK (price_cents BETWEEN 1 AND 100000000),
  input_schema       jsonb NOT NULL DEFAULT '{}'::jsonb,
  public_key_enc     text NOT NULL CHECK (char_length(public_key_enc) BETWEEN 1000 AND 4000),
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
