-- 0033_sms_service.sql — Hive 短信服务（change feat-hive-sms-service）
--
-- 归属：Hive 自有短信标准层（分组/频道 → 上游通道 → 签名 → 模板 → 消息 → 计量），
-- 上游厂商（首个为阿里云）只作为适配器接入。分组即「频道」：授权按分组授予账号
-- （sms_group_members.role ∈ viewer|operator|manager），实现按组授权不同的人管理。
--
-- 边界：
--   * 价格/金额永不入 schema；只做客观计量（sms_usage_events append-only）。
--   * 通道密钥、号码、正文、模板参数一律 AES-256-GCM 密文落库（AAD 绑定行/用途），
--     读接口只回掩码；审计/日志永不出现明文。
--   * 模板规范与厂商方言在服务端统一校验（{{var}} 方言），模板 approved 后才可发送。

-- +goose Up

-- ── 能力目录：短信服务组 ────────────────────────────────────────────────────
INSERT INTO capability_groups (key, name, sort_order) VALUES ('sms', '短信服务', 12)
ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name, sort_order = EXCLUDED.sort_order;

INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order) VALUES
  ('sms:read', '查看短信', '进入短信服务并查看所属分组的通道、签名、模板、发送记录与用量', 'sms', 'read', 0),
  ('sms:send', '发送短信', '通过已审核模板向号码发送短信（按分组授权）', 'sms', 'write', 1),
  ('sms:write', '编辑短信模板', '新建/修改/停用短信模板与签名（分组内）', 'sms', 'write', 2),
  ('sms:admin', '管理短信频道', '管理短信分组（频道）、上游通道与分组成员', 'sms', 'danger', 3)
ON CONFLICT (slug) DO UPDATE SET
  name = EXCLUDED.name,
  description = EXCLUDED.description,
  group_key = EXCLUDED.group_key,
  risk = EXCLUDED.risk,
  sort_order = EXCLUDED.sort_order,
  updated_at = now();

-- ── 分组（频道） ────────────────────────────────────────────────────────────
CREATE TABLE sms_groups (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  slug        text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9_-]{1,31}$'),
  name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
  created_by  uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);

-- 分组授权：按组（频道）授权给不同的人管理。role 阶梯 viewer < operator < manager；
-- 全局 admin 或持有 sms:admin 能力的账号为全局管理员（等价所有组 manager）。
CREATE TABLE sms_group_members (
  group_id   uuid NOT NULL REFERENCES sms_groups(id) ON DELETE CASCADE,
  account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  role       text NOT NULL CHECK (role IN ('viewer', 'operator', 'manager')),
  created_by uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (group_id, account_id)
);
CREATE INDEX sms_group_members_account_idx ON sms_group_members (account_id);

-- ── 上游通道（provider 适配器实例） ──────────────────────────────────────────
CREATE TABLE sms_channels (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  group_id       uuid NOT NULL REFERENCES sms_groups(id) ON DELETE CASCADE,
  name           text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  provider       text NOT NULL CHECK (provider IN ('aliyun')),
  region         text NOT NULL DEFAULT 'cn-hangzhou' CHECK (char_length(region) <= 64),
  -- config 只存非敏感配置（如默认签名 signName、允许的模板场景等）。
  config         jsonb NOT NULL DEFAULT '{}'::jsonb,
  -- secrets_sealed：AccessKeyId/AccessKeySecret 等敏感字段的 AES-256-GCM 密文。
  secrets_sealed bytea,
  status         text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'active', 'disabled')),
  priority       integer NOT NULL DEFAULT 100 CHECK (priority BETWEEN 0 AND 10000),
  created_by     uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  UNIQUE (group_id, name),
  CONSTRAINT sms_channels_config_object CHECK (jsonb_typeof(config) = 'object')
);
CREATE INDEX sms_channels_group_idx ON sms_channels (group_id, status, priority);

-- ── 签名（按组登记，状态跟随厂商审核） ──────────────────────────────────────
CREATE TABLE sms_signatures (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  group_id   uuid NOT NULL REFERENCES sms_groups(id) ON DELETE CASCADE,
  name       text NOT NULL CHECK (char_length(name) BETWEEN 2 AND 25),
  provider   text NOT NULL DEFAULT 'aliyun' CHECK (provider IN ('aliyun')),
  status     text NOT NULL DEFAULT 'draft'
             CHECK (status IN ('draft', 'submitted', 'approved', 'rejected', 'disabled')),
  notes      text NOT NULL DEFAULT '' CHECK (char_length(notes) <= 500),
  created_by uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (group_id, name)
);
CREATE INDEX sms_signatures_group_idx ON sms_signatures (group_id, status);

-- ── 模板（Hive 标准方言 {{var}}；provider_refs 保存各厂商映射） ─────────────
CREATE TABLE sms_templates (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  group_id      uuid NOT NULL REFERENCES sms_groups(id) ON DELETE CASCADE,
  name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  description   text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
  category      text NOT NULL DEFAULT 'notification'
                CHECK (category IN ('otp', 'notification', 'marketing')),
  content       text NOT NULL CHECK (char_length(content) BETWEEN 1 AND 500),
  -- variables：[{"key":"code","required":true,"maxLength":6}]
  variables     jsonb NOT NULL DEFAULT '[]'::jsonb,
  status        text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'approved', 'disabled')),
  -- provider_refs：{"aliyun":{"templateCode":"SMS_xxx","signName":"签名"}}
  provider_refs jsonb NOT NULL DEFAULT '{}'::jsonb,
  version       integer NOT NULL DEFAULT 1 CHECK (version >= 1),
  created_by    uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (group_id, name),
  CONSTRAINT sms_templates_variables_array CHECK (jsonb_typeof(variables) = 'array'),
  CONSTRAINT sms_templates_provider_refs_object CHECK (jsonb_typeof(provider_refs) = 'object')
);
CREATE INDEX sms_templates_group_idx ON sms_templates (group_id, status, category);

-- ── 消息（转发路径上的发送记录；号码/正文/参数密文落库） ────────────────────
CREATE TABLE sms_messages (
  id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  group_id            uuid NOT NULL REFERENCES sms_groups(id) ON DELETE CASCADE,
  channel_id          uuid REFERENCES sms_channels(id) ON DELETE SET NULL,
  signature_id        uuid REFERENCES sms_signatures(id) ON DELETE SET NULL,
  template_id         uuid REFERENCES sms_templates(id) ON DELETE SET NULL,
  provider            text NOT NULL,
  provider_message_id text,
  provider_request_id text,
  to_masked           text NOT NULL,
  to_hash             text NOT NULL CHECK (to_hash ~ '^[0-9a-f]{64}$'),
  to_sealed           bytea,
  body_masked         text NOT NULL DEFAULT '',
  body_sealed         bytea,
  params_sealed       bytea,
  status              text NOT NULL DEFAULT 'sent'
                      CHECK (status IN ('sent', 'delivered', 'failed', 'delivery_failed')),
  error_code          text,
  error_message       text,
  request_id          text CHECK (request_id IS NULL OR char_length(request_id) BETWEEN 1 AND 128),
  created_by          uuid REFERENCES accounts(id) ON DELETE SET NULL,
  sent_at             timestamptz,
  delivered_at        timestamptz,
  created_at          timestamptz NOT NULL DEFAULT now(),
  updated_at          timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX sms_messages_request_uq
  ON sms_messages (group_id, request_id) WHERE request_id IS NOT NULL;
CREATE INDEX sms_messages_group_created_idx ON sms_messages (group_id, created_at DESC, id DESC);
CREATE INDEX sms_messages_provider_msg_idx
  ON sms_messages (provider, provider_message_id) WHERE provider_message_id IS NOT NULL;
CREATE INDEX sms_messages_created_idx ON sms_messages (created_at DESC, id DESC);

CREATE TABLE sms_message_attempts (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  message_id    uuid NOT NULL REFERENCES sms_messages(id) ON DELETE CASCADE,
  attempt       integer NOT NULL CHECK (attempt >= 1),
  channel_id    uuid REFERENCES sms_channels(id) ON DELETE SET NULL,
  provider      text NOT NULL,
  status        text NOT NULL CHECK (status IN ('sent', 'failed')),
  error_code    text,
  error_message text,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (message_id, attempt)
);

-- ── 计量事件（append-only；只记条数与结果，永不记价格） ─────────────────────
CREATE TABLE sms_usage_events (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  group_id   uuid NOT NULL REFERENCES sms_groups(id) ON DELETE CASCADE,
  channel_id uuid REFERENCES sms_channels(id) ON DELETE SET NULL,
  message_id uuid REFERENCES sms_messages(id) ON DELETE SET NULL,
  provider   text NOT NULL,
  segments   integer NOT NULL DEFAULT 1 CHECK (segments >= 1),
  outcome    text NOT NULL CHECK (outcome IN ('sent', 'failed', 'delivered', 'delivery_failed')),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sms_usage_group_idx ON sms_usage_events (group_id, created_at DESC);

-- +goose Down

DELETE FROM capability_grants
 WHERE capability_slug IN ('sms:read', 'sms:send', 'sms:write', 'sms:admin');
UPDATE invite_registrations
SET grant_slugs = array_remove(array_remove(array_remove(array_remove(
  grant_slugs, 'sms:read'), 'sms:send'), 'sms:write'), 'sms:admin')
WHERE grant_slugs && ARRAY['sms:read', 'sms:send', 'sms:write', 'sms:admin']::text[];
DELETE FROM capability_definitions WHERE group_key = 'sms';
DELETE FROM capability_groups WHERE key = 'sms';
DROP TABLE IF EXISTS sms_usage_events;
DROP TABLE IF EXISTS sms_message_attempts;
DROP TABLE IF EXISTS sms_messages;
DROP TABLE IF EXISTS sms_templates;
DROP TABLE IF EXISTS sms_signatures;
DROP TABLE IF EXISTS sms_channels;
DROP TABLE IF EXISTS sms_group_members;
DROP TABLE IF EXISTS sms_groups;
