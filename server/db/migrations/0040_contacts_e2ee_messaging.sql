-- 0040_contacts_e2ee_messaging.sql — 联系人与抗量子端到端消息通讯
-- (change chat-contacts-e2ee-messaging)
--
-- 归属：
--   * message_keys：账号消息公钥目录（ML-KEM-768 ek + ML-DSA-65 pub + 指纹）；
--     公钥是公开信息，可存服务端；服务端不存私钥、消息正文或联系人关系。
--   * trade_account_keys / trade_products：破坏性迁移到抗量子公钥尺寸
--     （ML-KEM-768 ek 1184B -> ~1579 chars；ML-DSA-65 pub 1952B -> ~2603 chars）；
--     旧 P-256 公钥不再兼容（Alpha 零兼容）。
--   * 积分余额（magpie_user_keys.balance_cents）与既有 points_ledger 账目保留不动；
--     依赖旧 P-256 公钥/信封的待确认意图、商品与订单清除（历史已完成意图保留）。
--   * 临时 DM 中继不建表：服务端不存储消息。

-- +goose Up

CREATE TABLE message_keys (
  account_id       uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  kem_public_key   text NOT NULL CHECK (char_length(kem_public_key) BETWEEN 1000 AND 4000),
  sign_public_key  text NOT NULL CHECK (char_length(sign_public_key) BETWEEN 1000 AND 6000),
  key_fingerprint  text NOT NULL CHECK (char_length(key_fingerprint) BETWEEN 16 AND 64),
  algorithm        text NOT NULL DEFAULT 'MLKEM768-MLDSA65-SHA3-AES256GCM',
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);

-- 破坏性迁移：旧 P-256 信封/公钥语义失效。
-- 先删订单（trade_orders.product_id -> trade_products ON DELETE RESTRICT），再删商品与
-- 待确认意图；completed/cancelled/expired 意图是历史账目参照，保留。
DELETE FROM trade_orders;
DELETE FROM trade_products;
DELETE FROM trade_intents WHERE status = 'pending';

DROP TABLE trade_account_keys;
CREATE TABLE trade_account_keys (
  account_id       uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  public_key_enc   text NOT NULL CHECK (char_length(public_key_enc) BETWEEN 1000 AND 4000),
  public_key_sign  text NOT NULL CHECK (char_length(public_key_sign) BETWEEN 1000 AND 6000),
  key_fingerprint  text NOT NULL CHECK (char_length(key_fingerprint) BETWEEN 16 AND 64),
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE trade_products DROP CONSTRAINT trade_products_public_key_enc_check;
ALTER TABLE trade_products
  ADD CONSTRAINT trade_products_public_key_enc_check
  CHECK (char_length(public_key_enc) BETWEEN 1000 AND 4000);

-- +goose Down

-- 破坏性回滚：先清空依赖旧 CHECK 的商品/订单行（trade_orders -> trade_products
-- 为 ON DELETE RESTRICT，且旧 CHECK 80..120 无法容纳 v2 公钥），否则 ADD CONSTRAINT
-- 会校验既有行并失败，导致 Down 事务回滚、schema 卡在 0040。
DELETE FROM trade_orders;
DELETE FROM trade_products;
ALTER TABLE trade_products DROP CONSTRAINT trade_products_public_key_enc_check;
ALTER TABLE trade_products
  ADD CONSTRAINT trade_products_public_key_enc_check
  CHECK (char_length(public_key_enc) BETWEEN 80 AND 120);

DROP TABLE trade_account_keys;
CREATE TABLE trade_account_keys (
  account_id       uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  public_key_enc   text NOT NULL CHECK (char_length(public_key_enc) BETWEEN 80 AND 120),
  public_key_sign  text NOT NULL CHECK (char_length(public_key_sign) BETWEEN 80 AND 120),
  key_fingerprint  text NOT NULL CHECK (char_length(key_fingerprint) BETWEEN 16 AND 64),
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);

DROP TABLE message_keys;
