-- 0048_pay_notify_stream.sql — PAY 通知格式、可重放收银台令牌与控制面变更通知
--
-- 主仓 #27 已占用 0038–0046（pay 主迁移重编号为 0047_pay.sql），后续增量放在新迁移：
--   * pay_orders.sealed_checkout_token：AES-256-GCM 密封的收银台令牌（AAD
--     pay-order/<id>/checkout-token），幂等重放返回同一可用链接，不轮换 token hash。
--     旧库已存在的订单该列为 NULL：仍可按 hash 校验，重放省略收银台链接。
--   * pay_orders.notify_format：由创建入口固定（原生 API=webhook，易支付=epay_v1/epay_v2），
--     不再信任客户端 metadata 里的协议字段。
--   * pay_webhook_deliveries.key_id 可空 + notify_format：易支付通知没有签名密钥。
--   * PostgreSQL NOTIFY pay_events：全部 pay_* 表变更时触发，供控制面 SSE 秒级推送。

-- +goose Up

ALTER TABLE pay_orders
  ADD COLUMN IF NOT EXISTS sealed_checkout_token bytea,
  ADD COLUMN IF NOT EXISTS notify_format text NOT NULL DEFAULT 'webhook'
    CHECK (notify_format IN ('webhook', 'epay_v1', 'epay_v2'));

ALTER TABLE pay_webhook_deliveries
  ALTER COLUMN key_id DROP NOT NULL,
  ADD COLUMN IF NOT EXISTS notify_format text NOT NULL DEFAULT 'webhook'
    CHECK (notify_format IN ('webhook', 'epay_v1', 'epay_v2'));

-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint WHERE conname = 'pay_webhook_deliveries_key_required'
  ) THEN
    ALTER TABLE pay_webhook_deliveries
      ADD CONSTRAINT pay_webhook_deliveries_key_required
      CHECK ((notify_format = 'webhook') = (key_id IS NOT NULL));
  END IF;
END $$;
-- +goose StatementEnd

-- Backfill notify_format for rows created by the earlier EasyPay gateway
-- metadata marker (idempotent; rows with no marker stay 'webhook').
UPDATE pay_orders SET notify_format = 'epay_v2'
 WHERE notify_format = 'webhook' AND metadata->>'epay_protocol' = 'epay_v2';
UPDATE pay_orders SET notify_format = 'epay_v1'
 WHERE notify_format = 'webhook' AND metadata->>'epay_protocol' = 'epay_v1';

CREATE INDEX IF NOT EXISTS pay_orders_notify_format_idx ON pay_orders (notify_format);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION pay_notify_change() RETURNS trigger AS $$
BEGIN
  PERFORM pg_notify('pay_events', TG_TABLE_NAME);
  RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY[
    'pay_apps','pay_channels','pay_app_channels','pay_app_assignments','pay_orders',
    'pay_payment_slots','pay_channel_entries','pay_events','pay_webhook_signing_keys',
    'pay_webhook_deliveries','pay_reconciliations','pay_api_nonces','pay_jobs','pay_scheduler_leases'
  ] LOOP
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgname = t || '_notify') THEN
      EXECUTE format('CREATE TRIGGER %I AFTER INSERT OR UPDATE OR DELETE ON %I FOR EACH STATEMENT EXECUTE FUNCTION pay_notify_change()', t || '_notify', t);
    END IF;
  END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down

-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY[
    'pay_apps','pay_channels','pay_app_channels','pay_app_assignments','pay_orders',
    'pay_payment_slots','pay_channel_entries','pay_events','pay_webhook_signing_keys',
    'pay_webhook_deliveries','pay_reconciliations','pay_api_nonces','pay_jobs','pay_scheduler_leases'
  ] LOOP
    EXECUTE format('DROP TRIGGER IF EXISTS %I ON %I', t || '_notify', t);
  END LOOP;
END $$;
-- +goose StatementEnd
DROP FUNCTION IF EXISTS pay_notify_change();

DROP INDEX IF EXISTS pay_orders_notify_format_idx;
UPDATE pay_webhook_deliveries SET status = 'dead', last_error = 'notify_format_removed'
 WHERE notify_format <> 'webhook';
DELETE FROM pay_webhook_deliveries WHERE key_id IS NULL;
ALTER TABLE pay_webhook_deliveries
  DROP CONSTRAINT IF EXISTS pay_webhook_deliveries_key_required,
  DROP COLUMN IF EXISTS notify_format,
  ALTER COLUMN key_id SET NOT NULL;
ALTER TABLE pay_orders
  DROP COLUMN IF EXISTS notify_format,
  DROP COLUMN IF EXISTS sealed_checkout_token;
