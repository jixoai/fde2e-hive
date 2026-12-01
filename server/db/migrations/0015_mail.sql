-- 0015_mail.sql — 工作邮箱（Hive 控制面）
--
-- 归属：change feat-hive-mail-service。邮件数据面是 Stalwart；本库只存控制面事实：
-- 邮箱/别名/开通任务/配额镜像。价格永不入 schema。
--
-- 关键约束：
--   * 地址在 active 集合内全局唯一（mailboxes + mail_aliases 通过 mail_addresses 登记）；
--   * 账号型邮箱每个账号同时最多一个非 deleted 行；agent 型按 owner_ref 唯一；
--   * 开通/停用/删除一律经 mail_jobs outbox，邮件引擎故障不阻塞账号侧；
--   * 邮箱密码不落库（只在重置响应中一次性出现），password_set_at 仅作状态提示。

-- +goose Up

CREATE TABLE mail_domains (
  domain     text PRIMARY KEY,
  provider   text NOT NULL DEFAULT 'stalwart',
  active     boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT mail_domains_lower CHECK (domain = lower(domain))
);

INSERT INTO mail_domains (domain, provider) VALUES ('fde2e.com', 'stalwart')
ON CONFLICT (domain) DO NOTHING;

CREATE TABLE mailboxes (
  id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  address             text NOT NULL,
  local_part          text NOT NULL,
  domain              text NOT NULL REFERENCES mail_domains(domain) ON DELETE RESTRICT,
  owner_type          text NOT NULL CHECK (owner_type IN ('account', 'agent')),
  owner_account_id    uuid REFERENCES accounts(id) ON DELETE CASCADE,
  owner_ref           text,
  display_name        text NOT NULL DEFAULT '',
  status              text NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending', 'active', 'suspended', 'deleted')),
  -- true 表示 suspended 由账号封禁触发；解封扫描只恢复这类行，不误恢复管理员手动停用。
  suspended_by_ban    boolean NOT NULL DEFAULT false,
  quota_bytes         bigint NOT NULL DEFAULT 536870912 CHECK (quota_bytes > 0),
  used_bytes          bigint NOT NULL DEFAULT 0 CHECK (used_bytes >= 0),
  provider_account_id text,
  password_set_at     timestamptz,
  created_by          uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at          timestamptz NOT NULL DEFAULT now(),
  updated_at          timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT mailboxes_address_format
    CHECK (address = local_part || '@' || domain),
  CONSTRAINT mailboxes_address_lower CHECK (address = lower(address)),
  CONSTRAINT mailboxes_local_part_format
    CHECK (local_part ~ '^[a-z0-9][a-z0-9._-]{1,62}[a-z0-9]$'),
  CONSTRAINT mailboxes_owner_shape
    CHECK ((owner_type = 'account' AND owner_account_id IS NOT NULL AND owner_ref IS NULL)
        OR (owner_type = 'agent' AND owner_account_id IS NULL AND owner_ref IS NOT NULL)),
  CONSTRAINT mailboxes_owner_ref_format
    CHECK (owner_ref IS NULL OR owner_ref ~ '^[a-z0-9][a-z0-9._-]{1,62}$')
);

-- active 集合内地址唯一；deleted 行保留历史。
CREATE UNIQUE INDEX mailboxes_address_uq ON mailboxes (address) WHERE status <> 'deleted';
-- 一个账号同时最多一个非 deleted 邮箱。
CREATE UNIQUE INDEX mailboxes_account_uq
  ON mailboxes (owner_account_id) WHERE owner_type = 'account' AND status <> 'deleted';
-- 一个 agent 同时最多一个非 deleted 邮箱。
CREATE UNIQUE INDEX mailboxes_agent_uq
  ON mailboxes (owner_ref) WHERE owner_type = 'agent' AND status <> 'deleted';
CREATE INDEX mailboxes_status_idx ON mailboxes (status, created_at DESC);
CREATE INDEX mailboxes_account_idx ON mailboxes (owner_account_id, created_at DESC);

CREATE TABLE mail_aliases (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  address    text NOT NULL,
  local_part text NOT NULL,
  domain     text NOT NULL REFERENCES mail_domains(domain) ON DELETE RESTRICT,
  mailbox_id uuid NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
  status     text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'deleted')),
  created_by uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT mail_aliases_address_format CHECK (address = local_part || '@' || domain),
  CONSTRAINT mail_aliases_address_lower CHECK (address = lower(address)),
  CONSTRAINT mail_aliases_local_part_format
    CHECK (local_part ~ '^[a-z0-9][a-z0-9._-]{1,62}[a-z0-9]$')
);

CREATE UNIQUE INDEX mail_aliases_address_uq ON mail_aliases (address) WHERE status <> 'deleted';
CREATE INDEX mail_aliases_mailbox_idx ON mail_aliases (mailbox_id, created_at DESC);

-- 地址登记表：mailboxes 与 mail_aliases 的全局唯一性（跨表并发也由部分唯一索引兜底）。
CREATE TABLE mail_addresses (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  address    text NOT NULL,
  owner_kind text NOT NULL CHECK (owner_kind IN ('mailbox', 'alias')),
  owner_id   uuid NOT NULL,
  status     text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'deleted')),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT mail_addresses_lower CHECK (address = lower(address))
);

CREATE UNIQUE INDEX mail_addresses_active_uq ON mail_addresses (address) WHERE status = 'active';
CREATE INDEX mail_addresses_owner_idx ON mail_addresses (owner_kind, owner_id);

CREATE TABLE mail_jobs (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  action          text NOT NULL
                  CHECK (action IN ('provision', 'update', 'suspend', 'resume', 'delete', 'alias_sync')),
  mailbox_id      uuid REFERENCES mailboxes(id) ON DELETE CASCADE,
  payload         jsonb NOT NULL DEFAULT '{}',
  status          text NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'running', 'done', 'failed')),
  attempts        integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  last_error      text,
  next_attempt_at timestamptz NOT NULL DEFAULT now(),
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX mail_jobs_due_idx ON mail_jobs (status, next_attempt_at);
-- 同一邮箱同一动作同时最多一个 pending/running 任务（幂等入队的兜底）。
CREATE UNIQUE INDEX mail_jobs_inflight_uq
  ON mail_jobs (mailbox_id, action) WHERE status IN ('pending', 'running') AND mailbox_id IS NOT NULL;

-- 能力目录：工作邮箱开关（can('mail.basic')）。
INSERT INTO capability_groups (key, name, sort_order) VALUES ('mail', '工作邮箱', 9)
ON CONFLICT (key) DO NOTHING;

INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order)
VALUES ('mail.basic', '工作邮箱', '查看与使用自己的工作邮箱（收发、客户端配置、重置邮箱密码）', 'mail', 'write', 0)
ON CONFLICT (slug) DO NOTHING;

-- +goose Down
DELETE FROM capability_definitions WHERE slug = 'mail.basic';
DELETE FROM capability_groups WHERE key = 'mail';
DROP TABLE IF EXISTS mail_jobs;
DROP TABLE IF EXISTS mail_addresses;
DROP TABLE IF EXISTS mail_aliases;
DROP TABLE IF EXISTS mailboxes;
DROP TABLE IF EXISTS mail_domains;
