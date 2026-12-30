-- 0047_pay.sql — Hive 收款（PAY）领域模型（change feat-hive-pay）
--
-- 归属：应用（appid + appsecret）绑定 1..N 个收款渠道；渠道查账得到原始流水，
-- 按「渠道 + 应付金额尾数 + 时间窗」匹配订单并生成事件/通知投递。
--
-- 边界：
--   * 渠道配置、应用 api_secret、易支付配置、通知签名密钥一律 AES-256-GCM 密文落库
--     （AAD 绑定行 id 与用途，见 endpointcrypto.DerivePayKey）；列表/日志/审计只存掩码与指纹。
--   * pay_orders 三金额字段：requested_cents（下单原价）/ payable_cents（原价 + 尾数）/
--     received_cents（实收）。
--   * pay_channel_entries 是渠道查账原始流水，避免与 pay-kit ledger 复式记账混淆。
--   * 能力目录只注册定义，**不做 grant 回填**（pay:secrets / pay:admin 不默认授予任何非 admin）。
--   * Down 段先清 capability_grants 与 invite_registrations.grant_slugs，再删目录，再逆序 DROP 表。

-- +goose Up

-- ── 能力目录：收款组 ───────────────────────────────────────────────────────
-- main #27 的 chat 组已是 sort_order 16；pay 紧随其后为 17。
INSERT INTO capability_groups (key, name, sort_order) VALUES ('pay', '收款', 17)
ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name, sort_order = EXCLUDED.sort_order;

-- realm_scope：企业/外部客户可用自己的收款码与应用（external 可授予自助写能力、
-- 可被分配应用角色），但全局视图/系统任务/全局管理（pay:admin）仅内部员工可取。
INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order, realm_scope) VALUES
  ('pay:read', '查看收款', '进入收款模块并查看应用、渠道、订单、流水与通知', 'pay', 'read', 0, 'both'),
  ('pay:operate', '操作收款', '创建/关闭订单、测试渠道、重试与补发通知', 'pay', 'write', 1, 'both'),
  ('pay:reconcile', '人工对账', '人工认款、撤销确认与争议登记（需与 pay:operate 同持或 pay:admin）', 'pay', 'write', 2, 'both'),
  ('pay:secrets', '查看收款密钥', '查看与轮换应用 API 密钥、通知签名密钥明文（敏感操作）', 'pay', 'danger', 3, 'both'),
  ('pay:admin', '管理收款', '全局收款视图、系统任务、渠道停用恢复与管理员级操作', 'pay', 'danger', 4, 'internal')
ON CONFLICT (slug) DO UPDATE SET
  name = EXCLUDED.name,
  description = EXCLUDED.description,
  group_key = EXCLUDED.group_key,
  risk = EXCLUDED.risk,
  sort_order = EXCLUDED.sort_order,
  realm_scope = EXCLUDED.realm_scope,
  updated_at = now();

-- ── 应用目录：收款（业务模块） ────────────────────────────────────────────────
-- 与主仓 #27 应用目录同源：hive 管理端「应用」组可见，accounts「我的应用」按状态×realm 裁剪；
-- public_on + visible both：企业 external 账号须有 pay:* 能力或 active 应用授权才可见可用，
-- allowed_capabilities 不含 pay:admin（internal-only）。
INSERT INTO applications (key, name, description, category, entry_route, visible_realms,
                          default_template_id, allowed_capabilities, status)
VALUES ('pay', '收款', '应用、渠道、订单、对账与通知收款模块', 'module', '/pay',
        ARRAY['internal', 'external']::text[],
        NULL,
        ARRAY['pay:read', 'pay:operate', 'pay:reconcile', 'pay:secrets']::text[],
        'public_on')
ON CONFLICT (key) DO NOTHING;

-- ── 收款渠道 ────────────────────────────────────────────────────────────────
CREATE TABLE pay_channels (
  id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  owner_account_id      uuid NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
  kind                  text NOT NULL CHECK (kind IN ('static_qr_alipay', 'alipay_merchant')),
  label                 text NOT NULL CHECK (char_length(label) BETWEEN 1 AND 80),
  status                text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused', 'disabled')),
  -- 渠道配置密文（AAD = pay-channel/<id>/config；含支付宝 app_id / 私钥 / 支付宝公钥 / 收款码 payload）
  sealed_config         bytea NOT NULL,
  -- 非敏感摘要：appId、endpoint、label、收款码指纹等
  config_meta           jsonb NOT NULL DEFAULT '{}'::jsonb,
  scan_interval_seconds int NOT NULL DEFAULT 60 CHECK (scan_interval_seconds BETWEEN 1 AND 3600),
  cooldown_ms           bigint NOT NULL DEFAULT 300000 CHECK (cooldown_ms >= 0),
  pay_window_seconds    int NOT NULL DEFAULT 600 CHECK (pay_window_seconds >= 0),
  revision              int NOT NULL DEFAULT 0,
  -- 查询健康
  last_scan_at          timestamptz,
  last_scan_ok          boolean,
  last_scan_error       text,
  last_scan_attempt_at  timestamptz,
  created_at            timestamptz NOT NULL DEFAULT now(),
  updated_at            timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT pay_channels_config_meta_object CHECK (jsonb_typeof(config_meta) = 'object')
);
-- 同一 owner 同一类型下活跃渠道不得同名（disabled 可重名）
CREATE UNIQUE INDEX pay_channels_owner_kind_label_uq
  ON pay_channels (owner_account_id, kind, label) WHERE status <> 'disabled';
CREATE INDEX pay_channels_owner_created_idx ON pay_channels (owner_account_id, created_at DESC);
CREATE INDEX pay_channels_active_idx ON pay_channels (status, last_scan_attempt_at)
  WHERE status = 'active';

-- ── 应用 ────────────────────────────────────────────────────────────────────
CREATE TABLE pay_apps (
  id                       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  appid                    text NOT NULL UNIQUE CHECK (appid ~ '^app_[A-Za-z0-9]{16,32}$'),
  name                     text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  owner_account_id         uuid NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
  status                   text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused', 'disabled')),
  -- api_secret 明文格式 ^pp_api_[A-Za-z0-9_-]{43}$；落库仅密文 + 掩码 + 指纹
  sealed_api_secret        bytea NOT NULL,
  api_secret_fingerprint   text NOT NULL CHECK (api_secret_fingerprint ~ '^[0-9a-f]{64}$'),
  api_secret_prefix        text NOT NULL CHECK (api_secret_prefix ~ '^pp_api_[A-Za-z0-9_-]{2,8}$'),
  -- 冗余自 active pay_webhook_signing_keys（真源仍是该表）
  webhook_key_fingerprint  text NOT NULL CHECK (webhook_key_fingerprint ~ '^[0-9a-f]{64}$'),
  notification_origin      text,
  return_origin            text,
  epay_pid                 text UNIQUE,
  sealed_epay_config       bytea,
  brand                    jsonb NOT NULL DEFAULT '{}'::jsonb,
  revision                 int NOT NULL DEFAULT 0,
  created_at               timestamptz NOT NULL DEFAULT now(),
  updated_at               timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT pay_apps_brand_object CHECK (jsonb_typeof(brand) = 'object')
);
CREATE INDEX pay_apps_owner_created_idx ON pay_apps (owner_account_id, created_at DESC);

-- ── 应用 ↔ 渠道绑定与分配策略 ───────────────────────────────────────────────
CREATE TABLE pay_app_channels (
  app_id     uuid NOT NULL REFERENCES pay_apps(id) ON DELETE CASCADE,
  channel_id uuid NOT NULL REFERENCES pay_channels(id) ON DELETE RESTRICT,
  mode       text NOT NULL DEFAULT 'fixed' CHECK (mode IN ('fixed', 'random', 'weighted')),
  weight     int NOT NULL DEFAULT 1 CHECK (weight BETWEEN 0 AND 1000),
  enabled    boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (app_id, channel_id)
);
CREATE INDEX pay_app_channels_channel_idx ON pay_app_channels (channel_id);

-- ── 应用分配给个人账号 ──────────────────────────────────────────────────────
CREATE TABLE pay_app_assignments (
  app_id     uuid NOT NULL REFERENCES pay_apps(id) ON DELETE CASCADE,
  account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  role       text NOT NULL CHECK (role IN ('read', 'operate', 'manage')),
  granted_by uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (app_id, account_id)
);
CREATE INDEX pay_app_assignments_account_idx ON pay_app_assignments (account_id);

-- ── 订单 ────────────────────────────────────────────────────────────────────
CREATE TABLE pay_orders (
  id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  app_id               uuid NOT NULL REFERENCES pay_apps(id) ON DELETE RESTRICT,
  channel_id           uuid NOT NULL REFERENCES pay_channels(id) ON DELETE RESTRICT,
  channel_kind         text NOT NULL CHECK (channel_kind IN ('static_qr_alipay', 'alipay_merchant')),
  merchant_order_no    text NOT NULL CHECK (char_length(merchant_order_no) BETWEEN 1 AND 128),
  idempotency_key      text CHECK (idempotency_key IS NULL OR char_length(idempotency_key) BETWEEN 1 AND 128),
  requested_cents      bigint NOT NULL CHECK (requested_cents BETWEEN 1 AND 9999999998),
  payable_cents        bigint NOT NULL CHECK (payable_cents >= requested_cents),
  received_cents       bigint CHECK (received_cents IS NULL OR received_cents >= 0),
  payment_status       text NOT NULL DEFAULT 'UNPAID'
                       CHECK (payment_status IN ('UNPAID', 'CONFIRMED', 'DISPUTED')),
  checkout_status      text NOT NULL DEFAULT 'OPEN'
                       CHECK (checkout_status IN ('OPEN', 'EXPIRED', 'CLOSED')),
  basis                text NOT NULL DEFAULT 'NONE'
                       CHECK (basis IN ('NONE', 'INFERRED', 'MANUAL')),
  version              int NOT NULL DEFAULT 0 CHECK (version >= 0),
  created_at           timestamptz NOT NULL DEFAULT now(),
  expires_at           timestamptz NOT NULL,
  closed_at            timestamptz,
  paid_at              timestamptz,
  confirmed_at         timestamptz,
  product_name         text,
  note                 text,
  notify_url           text,
  return_url           text,
  checkout_token_hash  text NOT NULL UNIQUE CHECK (checkout_token_hash ~ '^[0-9a-f]{64}$'),
  request_fingerprint  text NOT NULL CHECK (request_fingerprint ~ '^[0-9a-f]{64}$'),
  metadata             jsonb NOT NULL DEFAULT '{}'::jsonb,
  UNIQUE (app_id, merchant_order_no),
  CONSTRAINT pay_orders_metadata_object CHECK (jsonb_typeof(metadata) = 'object')
);
CREATE UNIQUE INDEX pay_orders_idempotency_uq
  ON pay_orders (app_id, idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX pay_orders_app_created_idx ON pay_orders (app_id, created_at DESC, id DESC);
CREATE INDEX pay_orders_channel_status_idx ON pay_orders (channel_id, payment_status, checkout_status);
CREATE INDEX pay_orders_expiry_idx ON pay_orders (expires_at) WHERE checkout_status = 'OPEN';

-- ── 应付金额尾数槽位 ────────────────────────────────────────────────────────
-- 同一渠道同一应付金额同一时刻只能有一个活跃占用；released_at 后进入 cooling_until 冷却。
CREATE TABLE pay_payment_slots (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  channel_id    uuid NOT NULL REFERENCES pay_channels(id) ON DELETE CASCADE,
  payable_cents bigint NOT NULL CHECK (payable_cents BETWEEN 2 AND 9999999999),
  order_id      uuid NOT NULL REFERENCES pay_orders(id) ON DELETE CASCADE,
  generation    int NOT NULL DEFAULT 1 CHECK (generation >= 1),
  occupied_at   timestamptz NOT NULL DEFAULT now(),
  released_at   timestamptz,
  cooling_until timestamptz,
  CONSTRAINT pay_payment_slots_release_pair
    CHECK ((released_at IS NULL) = (cooling_until IS NULL))
);
CREATE UNIQUE INDEX pay_payment_slots_active_uq
  ON pay_payment_slots (channel_id, payable_cents) WHERE released_at IS NULL;
CREATE INDEX pay_payment_slots_channel_payable_idx
  ON pay_payment_slots (channel_id, payable_cents, occupied_at DESC);
CREATE INDEX pay_payment_slots_order_idx ON pay_payment_slots (order_id) WHERE released_at IS NULL;

-- ── 渠道查账原始流水 ────────────────────────────────────────────────────────
CREATE TABLE pay_channel_entries (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  channel_id      uuid NOT NULL REFERENCES pay_channels(id) ON DELETE RESTRICT,
  external_txn_id text NOT NULL CHECK (char_length(external_txn_id) BETWEEN 1 AND 128),
  -- 有符号金额：收入为正、支出为负（与 pay-kit channel.LedgerEntry 一致）
  amount_cents    bigint NOT NULL,
  occurred_at     timestamptz NOT NULL,
  direction       text CHECK (direction IN ('income', 'expense')),
  payer           text,
  memo            text,
  -- 脱敏原始证据摘要（不含凭据/完整账号）
  raw_ref         jsonb NOT NULL DEFAULT '{}'::jsonb,
  state           text NOT NULL DEFAULT 'unassigned'
                  CHECK (state IN ('unassigned', 'candidate', 'allocated', 'conflict', 'ignored')),
  first_seen_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (channel_id, external_txn_id),
  CONSTRAINT pay_channel_entries_raw_ref_object CHECK (jsonb_typeof(raw_ref) = 'object')
);
CREATE INDEX pay_channel_entries_match_idx
  ON pay_channel_entries (channel_id, amount_cents, occurred_at DESC)
  WHERE state IN ('unassigned', 'candidate', 'conflict');
CREATE INDEX pay_channel_entries_channel_occurred_idx
  ON pay_channel_entries (channel_id, occurred_at DESC, id DESC);

-- ── 收款确认 / 撤销 / 人工对账 ──────────────────────────────────────────────
CREATE TABLE pay_reconciliations (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  order_id        uuid NOT NULL REFERENCES pay_orders(id) ON DELETE RESTRICT,
  entry_id        uuid NOT NULL REFERENCES pay_channel_entries(id) ON DELETE RESTRICT,
  basis           text NOT NULL CHECK (basis IN ('inferred', 'manual')),
  actor_account_id uuid REFERENCES accounts(id) ON DELETE SET NULL,
  resolved_at     timestamptz NOT NULL DEFAULT now(),
  -- 幂等键：同一 operation_id 重放返回同一结果
  operation_id    text CHECK (operation_id IS NULL OR char_length(operation_id) BETWEEN 1 AND 128),
  -- 撤销操作的幂等键（保留原确认的 operation_id 不被覆盖）
  reverse_operation_id text CHECK (reverse_operation_id IS NULL OR char_length(reverse_operation_id) BETWEEN 1 AND 128),
  dispute_reason  text,
  status          text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'reversed')),
  reversed_by     uuid REFERENCES accounts(id) ON DELETE SET NULL,
  reversed_at     timestamptz,
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT pay_reconciliations_reversed_pair
    CHECK ((status = 'reversed') = (reversed_at IS NOT NULL))
);
-- 一笔流水只确认一单；一笔订单只有一条有效确认
CREATE UNIQUE INDEX pay_reconciliations_active_entry_uq
  ON pay_reconciliations (entry_id) WHERE status = 'active';
CREATE UNIQUE INDEX pay_reconciliations_active_order_uq
  ON pay_reconciliations (order_id) WHERE status = 'active';
CREATE UNIQUE INDEX pay_reconciliations_operation_uq
  ON pay_reconciliations (operation_id) WHERE operation_id IS NOT NULL;
CREATE UNIQUE INDEX pay_reconciliations_reverse_operation_uq
  ON pay_reconciliations (reverse_operation_id) WHERE reverse_operation_id IS NOT NULL;
CREATE INDEX pay_reconciliations_order_idx ON pay_reconciliations (order_id, created_at DESC);
CREATE INDEX pay_reconciliations_entry_idx ON pay_reconciliations (entry_id, created_at DESC);

-- ── 事件 ────────────────────────────────────────────────────────────────────
CREATE TABLE pay_events (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  app_id        uuid NOT NULL REFERENCES pay_apps(id) ON DELETE RESTRICT,
  order_id      uuid NOT NULL REFERENCES pay_orders(id) ON DELETE RESTRICT,
  event_type    text NOT NULL
                CHECK (event_type IN ('PAYMENT_CONFIRMED', 'PAYMENT_DISPUTED', 'REFUND_UPDATED')),
  order_version int NOT NULL CHECK (order_version >= 1),
  payload       jsonb NOT NULL,
  occurred_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (order_id, event_type, order_version)
);
CREATE INDEX pay_events_order_idx ON pay_events (order_id, order_version DESC);

-- ── 通知签名密钥版本（通知签名密钥唯一真源） ─────────────────────────────────
CREATE TABLE pay_webhook_signing_keys (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  app_id      uuid NOT NULL REFERENCES pay_apps(id) ON DELETE CASCADE,
  key_id      uuid NOT NULL UNIQUE,
  version     int NOT NULL CHECK (version >= 1),
  sealed_secret bytea NOT NULL,
  fingerprint text NOT NULL CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'retired')),
  created_at  timestamptz NOT NULL DEFAULT now(),
  retired_at  timestamptz,
  expires_at  timestamptz,
  UNIQUE (app_id, version),
  CONSTRAINT pay_webhook_signing_keys_retired_pair
    CHECK ((status = 'retired') = (retired_at IS NOT NULL))
);
-- 每个应用仅一个 active 签名 key
CREATE UNIQUE INDEX pay_webhook_signing_keys_active_uq
  ON pay_webhook_signing_keys (app_id) WHERE status = 'active';

-- ── 通知投递（outbox） ──────────────────────────────────────────────────────
CREATE TABLE pay_webhook_deliveries (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  event_id        uuid NOT NULL REFERENCES pay_events(id) ON DELETE RESTRICT,
  app_id          uuid NOT NULL REFERENCES pay_apps(id) ON DELETE RESTRICT,
  order_id        uuid NOT NULL REFERENCES pay_orders(id) ON DELETE RESTRICT,
  delivery_no     int NOT NULL DEFAULT 1 CHECK (delivery_no >= 1),
  key_id          uuid NOT NULL REFERENCES pay_webhook_signing_keys(key_id) ON DELETE RESTRICT,
  -- 创建时快照通知目标（应用通知域或订单 notify_url）
  target_url      text NOT NULL,
  status          text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'leased', 'succeeded', 'dead')),
  attempt         int NOT NULL DEFAULT 0 CHECK (attempt >= 0),
  next_attempt_at timestamptz NOT NULL DEFAULT now(),
  leased_until    timestamptz,
  last_status     int,
  last_error      text,
  ack             jsonb,
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  UNIQUE (event_id, delivery_no)
);
CREATE INDEX pay_webhook_deliveries_due_idx
  ON pay_webhook_deliveries (next_attempt_at)
  WHERE status IN ('queued', 'leased');
CREATE INDEX pay_webhook_deliveries_app_created_idx
  ON pay_webhook_deliveries (app_id, created_at DESC, id DESC);
CREATE INDEX pay_webhook_deliveries_event_idx
  ON pay_webhook_deliveries (event_id, delivery_no);

-- ── 原生 API 防重放 ─────────────────────────────────────────────────────────
CREATE TABLE pay_api_nonces (
  appid      text NOT NULL CHECK (char_length(appid) BETWEEN 1 AND 64),
  nonce      text NOT NULL CHECK (char_length(nonce) BETWEEN 16 AND 128),
  expires_at timestamptz NOT NULL,
  PRIMARY KEY (appid, nonce)
);
CREATE INDEX pay_api_nonces_expiry_idx ON pay_api_nonces (expires_at);

-- ── 手动任务请求（如手动查账） ──────────────────────────────────────────────
CREATE TABLE pay_jobs (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  kind         text NOT NULL CHECK (kind IN ('scan_channel')),
  channel_id   uuid REFERENCES pay_channels(id) ON DELETE SET NULL,
  requested_by uuid REFERENCES accounts(id) ON DELETE SET NULL,
  status       text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'failed')),
  created_at   timestamptz NOT NULL DEFAULT now(),
  started_at   timestamptz,
  finished_at  timestamptz,
  error        text
);
CREATE INDEX pay_jobs_queue_idx ON pay_jobs (status, created_at) WHERE status IN ('queued', 'running');
CREATE INDEX pay_jobs_created_idx ON pay_jobs (created_at DESC, id DESC);

-- ── 单实例调度租约 ──────────────────────────────────────────────────────────
CREATE TABLE pay_scheduler_leases (
  name       text PRIMARY KEY CHECK (char_length(name) BETWEEN 1 AND 64),
  holder     text NOT NULL CHECK (char_length(holder) BETWEEN 1 AND 200),
  expires_at timestamptz NOT NULL
);

-- +goose Down

DELETE FROM capability_grants WHERE app_key = 'pay' AND source = 'app';
DELETE FROM applications WHERE key = 'pay';
DELETE FROM org_capability_grants
 WHERE capability_slug IN ('pay:read', 'pay:operate', 'pay:reconcile', 'pay:secrets', 'pay:admin');
DELETE FROM capability_grants
 WHERE capability_slug IN ('pay:read', 'pay:operate', 'pay:reconcile', 'pay:secrets', 'pay:admin');
UPDATE invite_registrations
SET grant_slugs = array_remove(array_remove(array_remove(array_remove(array_remove(
  grant_slugs, 'pay:read'), 'pay:operate'), 'pay:reconcile'), 'pay:secrets'), 'pay:admin')
WHERE grant_slugs && ARRAY['pay:read', 'pay:operate', 'pay:reconcile', 'pay:secrets', 'pay:admin']::text[];
DELETE FROM capability_definitions WHERE group_key = 'pay';
DELETE FROM capability_groups WHERE key = 'pay';

DROP TABLE IF EXISTS pay_scheduler_leases;
DROP TABLE IF EXISTS pay_jobs;
DROP TABLE IF EXISTS pay_api_nonces;
DROP TABLE IF EXISTS pay_webhook_deliveries;
DROP TABLE IF EXISTS pay_webhook_signing_keys;
DROP TABLE IF EXISTS pay_events;
DROP TABLE IF EXISTS pay_reconciliations;
DROP TABLE IF EXISTS pay_channel_entries;
DROP TABLE IF EXISTS pay_payment_slots;
DROP TABLE IF EXISTS pay_orders;
DROP TABLE IF EXISTS pay_app_assignments;
DROP TABLE IF EXISTS pay_app_channels;
DROP TABLE IF EXISTS pay_apps;
DROP TABLE IF EXISTS pay_channels;
