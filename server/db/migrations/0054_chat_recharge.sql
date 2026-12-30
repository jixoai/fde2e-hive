-- 0054_chat_recharge.sql — Chat 积分充值（PAY 联动）
--
--   * chat_recharge_orders：Chat 站点积分充值订单与 PAY 订单（pay_orders.id）的
--     一对一映射；状态 pending → credited 由 PAY PAYMENT_CONFIRMED webhook 驱动，
--     credited 幂等（同一 PAY 订单只入账一次）。
--   * points_ledger 的 reason CHECK 增加 'recharge'（充值入账流水）。
--
-- Rollback policy (Down): the widened reason CHECK is intentionally kept on
-- rollback (expand-only). Narrowing it back to transfer/payment would fail as
-- soon as any recharge ledger row exists, and deleting financial ledger rows to
-- force a rollback is unacceptable. Down drops the recharge table + unique
-- index only; the extra allowed reason is inert once the table is gone.

-- +goose Up

CREATE TABLE chat_recharge_orders (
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
CREATE UNIQUE INDEX chat_recharge_orders_account_idempotency_uq
  ON chat_recharge_orders (account_id, idempotency_key)
  WHERE idempotency_key IS NOT NULL;
CREATE INDEX chat_recharge_orders_account_created_idx
  ON chat_recharge_orders (account_id, created_at DESC);

ALTER TABLE points_ledger DROP CONSTRAINT points_ledger_reason_check;
ALTER TABLE points_ledger ADD CONSTRAINT points_ledger_reason_check
  CHECK (reason IN ('transfer', 'payment', 'recharge'));
CREATE UNIQUE INDEX points_ledger_recharge_ref_uq
  ON points_ledger (ref_id) WHERE reason = 'recharge';

-- +goose Down

DROP INDEX IF EXISTS points_ledger_recharge_ref_uq;
DROP TABLE IF EXISTS chat_recharge_orders;
-- reason CHECK stays widened (see header: data-preserving rollback).
