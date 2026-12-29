-- 0041_account_realm_orgs.sql — 账号 realm/actor_kind、组织模型与存量回填（change hive-account-domains）
--
-- 归属：change hive-account-domains（tasks 1.1 / 1.4 回填 / 1.5 / 1.7 / 3.3 schema 部分）。
--
--   * accounts 新增 realm（internal/external，NOT NULL 无默认）与 actor_kind（human/agent，
--     NOT NULL 无默认）；按 design §2 回填矩阵回填，并备份旧 kind/parent_id/created_via/role
--     到 accounts_kind_backup 供 Down 使用。
--   * 新增 orgs / org_members / org_capability_grants / org_invitations（含 dissolved 生命周期
--     字段与 owner 真源约束）。
--   * 存量 kind='sub' + parent_id 迁移为组织：每个有子账号的父账号生成 org（父为 owner），
--     sub 入 org_members(role=member,status=active)；父账号 external 可授予的直接 grants 复制到
--     org_capability_grants；internal-only grants 留在父账号并写差异审计。
--   * 转 external 的账号：停用/删除 mailbox、撤销 active account_emails、写审计并断言无残留；
--     约束层拒绝 external 账号持有非 deleted mailbox / active account_emails。
--   * 存量 internal human 回填「内部员工默认」模板能力（source='template'，写审计）。
--   * 删除旧 kind / parent_id 列与约束。
--
-- 编号说明：origin/main 已占用 0036/0037，共享 dev 库已应用 0036/0038/0039，本切片从 0040 起。

-- +goose Up

-- ---------------------------------------------------------------------------
-- 1) 备份旧账号分类与回填 realm / actor_kind
-- ---------------------------------------------------------------------------

CREATE TABLE accounts_kind_backup (
  id          uuid PRIMARY KEY,
  kind        text NOT NULL,
  parent_id   uuid,
  created_via text NOT NULL,
  role        text NOT NULL
);

INSERT INTO accounts_kind_backup (id, kind, parent_id, created_via, role)
SELECT id, kind, parent_id, created_via, role FROM accounts;

ALTER TABLE accounts
  ADD COLUMN realm         text,
  ADD COLUMN actor_kind    text,
  ADD COLUMN contact_name  text CHECK (contact_name IS NULL OR char_length(contact_name) BETWEEN 1 AND 128),
  ADD COLUMN contact_email text CHECK (contact_email IS NULL OR char_length(contact_email) BETWEEN 3 AND 254),
  ADD COLUMN contact_phone text CHECK (contact_phone IS NULL OR char_length(contact_phone) BETWEEN 3 AND 64);

-- design §2 回填矩阵（显式，不依赖默认值）：
--   role='admin'                              → internal human（保留 admin）
--   kind='user'                               → external human
--   kind='sub'                                → external human（并加入所属组织，见第 4 节）
--   kind='personal' 且被 parent_id 引用        → external human（企业主账号 → org owner）
--   kind='personal' 且 created_via open/invite → external human
--   kind='personal' 且 created_via='internal'（非 admin、无子账号）→ internal human
--   其余/不确定                                → 保守 external human
UPDATE accounts a
SET realm = CASE
      WHEN a.role = 'admin' THEN 'internal'
      WHEN a.kind = 'user' THEN 'external'
      WHEN a.kind = 'sub' THEN 'external'
      WHEN a.kind = 'personal' AND EXISTS (SELECT 1 FROM accounts c WHERE c.parent_id = a.id) THEN 'external'
      WHEN a.kind = 'personal' AND a.created_via IN ('open', 'invite') THEN 'external'
      WHEN a.kind = 'personal' AND a.created_via = 'internal' AND NOT EXISTS (SELECT 1 FROM accounts c WHERE c.parent_id = a.id) THEN 'internal'
      ELSE 'external'
    END,
    actor_kind = 'human';

INSERT INTO audit_events (actor_name, event_type, target_kind, summary, severity, meta)
SELECT 'migration:0041', 'migration.accounts_realm', 'system',
       '迁移账号 realm / actor_kind 回填', 'info',
       jsonb_build_object(
         'total', count(*),
         'internal', count(*) FILTER (WHERE realm = 'internal'),
         'external', count(*) FILTER (WHERE realm = 'external'),
         'human', count(*) FILTER (WHERE actor_kind = 'human'),
         'adminInternal', count(*) FILTER (WHERE role = 'admin' AND realm = 'internal'),
         'source', 'design §2 backfill matrix'
       )
FROM accounts;

ALTER TABLE accounts
  ALTER COLUMN realm SET NOT NULL,
  ALTER COLUMN actor_kind SET NOT NULL,
  ADD CONSTRAINT accounts_realm_check CHECK (realm IN ('internal', 'external')),
  ADD CONSTRAINT accounts_actor_kind_check CHECK (actor_kind IN ('human', 'agent')),
  -- role=admin 仅 internal human；external / agent 均不得为 admin。
  ADD CONSTRAINT accounts_admin_internal_human
    CHECK (role <> 'admin' OR (realm = 'internal' AND actor_kind = 'human'));

CREATE INDEX accounts_realm_created_idx ON accounts (realm, actor_kind, created_at DESC);

-- ---------------------------------------------------------------------------
-- 2) 组织模型（design §6 + 生命周期 delta：dissolved / dissolved_at / dissolved_by）
-- ---------------------------------------------------------------------------

CREATE TABLE orgs (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name            text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  slug            text CHECK (slug IS NULL OR slug ~ '^[a-z0-9][a-z0-9-]{1,62}$'),
  status          text NOT NULL DEFAULT 'active'
                  CHECK (status IN ('active', 'suspended', 'dissolved')),
  owner_account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
  seat_limit      integer CHECK (seat_limit IS NULL OR seat_limit BETWEEN 1 AND 100),
  created_by      uuid REFERENCES accounts(id) ON DELETE SET NULL,
  dissolved_at    timestamptz,
  dissolved_by    uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT orgs_dissolved_shape CHECK ((status = 'dissolved') = (dissolved_at IS NOT NULL)),
  CONSTRAINT orgs_slug_lower CHECK (slug IS NULL OR slug = lower(slug))
);

-- slug 可复用：只约束非 dissolved 组织；解散后历史 slug 由审计保留。
CREATE UNIQUE INDEX orgs_slug_live_uq ON orgs (slug)
  WHERE slug IS NOT NULL AND status <> 'dissolved';
CREATE INDEX orgs_owner_idx ON orgs (owner_account_id);
CREATE INDEX orgs_status_created_idx ON orgs (status, created_at DESC, id DESC);

CREATE TABLE org_members (
  org_id     uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
  account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  role       text NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
  status     text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended')),
  invited_by uuid REFERENCES accounts(id) ON DELETE SET NULL,
  joined_at  timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (org_id, account_id)
);

CREATE INDEX org_members_account_idx ON org_members (account_id, status);
CREATE INDEX org_members_org_status_idx ON org_members (org_id, status, role);

-- owner 只能是 external human；成员也只能是 external human。
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION orgs_validate_owner_human() RETURNS trigger AS $$
DECLARE
  owner_realm text;
  owner_kind text;
BEGIN
  SELECT realm, actor_kind INTO owner_realm, owner_kind
  FROM accounts WHERE id = NEW.owner_account_id;
  IF owner_realm IS DISTINCT FROM 'external' OR owner_kind IS DISTINCT FROM 'human' THEN
    RAISE EXCEPTION 'orgs: owner_account_id % must be an external human account', NEW.owner_account_id
      USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER orgs_validate_owner_human_trg
  BEFORE INSERT OR UPDATE OF owner_account_id ON orgs
  FOR EACH ROW EXECUTE FUNCTION orgs_validate_owner_human();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION org_members_validate_account() RETURNS trigger AS $$
DECLARE
  member_realm text;
  member_kind text;
  org_status text;
  org_owner uuid;
BEGIN
  SELECT realm, actor_kind INTO member_realm, member_kind
  FROM accounts WHERE id = NEW.account_id;
  IF member_realm IS DISTINCT FROM 'external' OR member_kind IS DISTINCT FROM 'human' THEN
    RAISE EXCEPTION 'org_members: account % must be an external human account', NEW.account_id
      USING ERRCODE = '23514';
  END IF;

  SELECT status, owner_account_id INTO org_status, org_owner
  FROM orgs WHERE id = NEW.org_id;
  IF org_status = 'dissolved' THEN
    RAISE EXCEPTION 'org_members: organization % is dissolved', NEW.org_id
      USING ERRCODE = '23514';
  END IF;
  IF NEW.role = 'owner' AND NEW.account_id IS DISTINCT FROM org_owner THEN
    RAISE EXCEPTION 'org_members: owner row must match orgs.owner_account_id'
      USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER org_members_validate_account_trg
  BEFORE INSERT OR UPDATE ON org_members
  FOR EACH ROW EXECUTE FUNCTION org_members_validate_account();

-- owner 唯一真源一致性：orgs.owner_account_id 与恰好一行 role='owner' 成员行同事务一致。
-- 约束触发器延迟到事务提交校验，使「创建 org + owner 行」「转移 owner」可在同一事务完成。
-- dissolved 组织成员已被清空，跳过校验。
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION org_owner_consistency() RETURNS trigger AS $$
DECLARE
  target_org uuid;
  org_status text;
  org_owner uuid;
  owner_rows int;
  all_owner_rows int;
BEGIN
  IF TG_TABLE_NAME = 'orgs' THEN
    target_org := NEW.id;
  ELSE
    target_org := COALESCE(NEW.org_id, OLD.org_id);
  END IF;
  SELECT status, owner_account_id INTO org_status, org_owner
  FROM orgs WHERE id = target_org;
  IF NOT FOUND THEN
    RETURN NULL;
  END IF;
  IF org_status = 'dissolved' THEN
    RETURN NULL;
  END IF;
  SELECT count(*) FILTER (WHERE role = 'owner' AND account_id = org_owner),
         count(*) FILTER (WHERE role = 'owner')
    INTO owner_rows, all_owner_rows
  FROM org_members WHERE org_id = target_org;
  IF owner_rows <> 1 OR all_owner_rows <> 1 THEN
    RAISE EXCEPTION 'orgs: owner_account_id % must match exactly one owner org_members row', org_owner
      USING ERRCODE = '23514';
  END IF;
  RETURN NULL;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE CONSTRAINT TRIGGER orgs_owner_consistency_trg
  AFTER INSERT OR UPDATE OF owner_account_id ON orgs
  DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION org_owner_consistency();

CREATE CONSTRAINT TRIGGER org_members_owner_consistency_trg
  AFTER INSERT OR UPDATE OR DELETE ON org_members
  DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION org_owner_consistency();

CREATE TABLE org_capability_grants (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  org_id          uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
  capability_slug text NOT NULL REFERENCES capability_definitions(slug) ON DELETE RESTRICT,
  source          text NOT NULL DEFAULT 'manual'
                  CHECK (source IN ('manual', 'template', 'app')),
  template_id     uuid REFERENCES permission_templates(id) ON DELETE SET NULL,
  expires_at      timestamptz,
  granted_by      uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  UNIQUE (org_id, capability_slug)
);

CREATE INDEX org_capability_grants_org_idx ON org_capability_grants (org_id, created_at);
CREATE INDEX org_capability_grants_slug_idx ON org_capability_grants (capability_slug);

-- 组织能力继承边界：internal-only 能力不得进入 org_capability_grants；dissolved 组织不可再授予。
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION org_capability_grants_validate() RETURNS trigger AS $$
DECLARE
  scope text;
  org_status text;
BEGIN
  SELECT realm_scope INTO scope FROM capability_definitions WHERE slug = NEW.capability_slug;
  IF scope = 'internal' THEN
    RAISE EXCEPTION 'org_capability_grants: capability % is internal-only and cannot be granted to an organization', NEW.capability_slug
      USING ERRCODE = '23514';
  END IF;
  SELECT status INTO org_status FROM orgs WHERE id = NEW.org_id;
  IF org_status = 'dissolved' THEN
    RAISE EXCEPTION 'org_capability_grants: organization % is dissolved', NEW.org_id
      USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER org_capability_grants_validate_trg
  BEFORE INSERT OR UPDATE OF org_id, capability_slug ON org_capability_grants
  FOR EACH ROW EXECUTE FUNCTION org_capability_grants_validate();

CREATE TABLE org_invitations (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  org_id          uuid NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
  code_hash       text NOT NULL UNIQUE CHECK (code_hash ~ '^[0-9a-f]{64}$'),
  code_hint       text NOT NULL CHECK (char_length(code_hint) BETWEEN 2 AND 16),
  target_username text CHECK (target_username IS NULL OR char_length(target_username) BETWEEN 1 AND 64),
  target_email    text CHECK (target_email IS NULL OR char_length(target_email) BETWEEN 3 AND 254),
  role            text NOT NULL DEFAULT 'member' CHECK (role IN ('owner', 'admin', 'member')),
  template_id     uuid REFERENCES permission_templates(id) ON DELETE RESTRICT,
  expires_at      timestamptz NOT NULL,
  status          text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
  used_count      integer NOT NULL DEFAULT 0 CHECK (used_count >= 0),
  max_uses        integer NOT NULL DEFAULT 1 CHECK (max_uses >= 1),
  created_by      uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT org_invitations_used_within_max CHECK (used_count <= max_uses)
);

CREATE INDEX org_invitations_org_status_idx ON org_invitations (org_id, status, created_at DESC);
CREATE INDEX org_invitations_expiry_idx ON org_invitations (expires_at) WHERE status = 'active';

-- ---------------------------------------------------------------------------
-- 3) 旧子账号 → 组织迁移
-- ---------------------------------------------------------------------------

CREATE TEMP TABLE migration_org_map ON COMMIT DROP AS
SELECT a.id AS parent_id, gen_random_uuid() AS org_id
FROM accounts a
WHERE a.realm = 'external'
  AND a.actor_kind = 'human'
  AND EXISTS (SELECT 1 FROM accounts c WHERE c.parent_id = a.id);

-- 管理员若有子账号：admin 必须保持 internal human，不能成为 org owner；显式记录跳过的父账号。
INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT a.id, 'migration:0041', 'org.migrate.parent_skipped', 'account', a.id::text,
       '父账号为 internal admin，不能成为组织 owner，未生成组织', 'warning',
       jsonb_build_object('accountId', a.id, 'username', a.username, 'role', a.role,
                          'reason', 'internal admin cannot be org owner')
FROM accounts a
WHERE a.role = 'admin'
  AND EXISTS (SELECT 1 FROM accounts c WHERE c.parent_id = a.id)
  AND NOT EXISTS (SELECT 1 FROM migration_org_map m WHERE m.parent_id = a.id);

INSERT INTO orgs (id, name, slug, status, owner_account_id, created_by, created_at, updated_at)
SELECT m.org_id, a.display_name, NULL, 'active', a.id, a.id, now(), now()
FROM migration_org_map m
JOIN accounts a ON a.id = m.parent_id;

INSERT INTO org_members (org_id, account_id, role, status, invited_by, joined_at, created_at, updated_at)
SELECT m.org_id, m.parent_id, 'owner', 'active', NULL::uuid, now(), now(), now()
FROM migration_org_map m
UNION ALL
SELECT m.org_id, c.id, 'member', 'active', NULL::uuid, now(), now(), now()
FROM accounts c
JOIN migration_org_map m ON m.parent_id = c.parent_id;

-- 父账号 external 可授予的直接 grants（realm_scope external/both）复制为组织能力。
INSERT INTO org_capability_grants (org_id, capability_slug, source, template_id, expires_at, granted_by, created_at)
SELECT m.org_id,
       g.capability_slug,
       CASE WHEN g.source = 'template' THEN 'template' ELSE 'manual' END,
       CASE WHEN g.source = 'template' THEN g.template_id ELSE NULL END,
       g.expires_at,
       g.granted_by,
       g.created_at
FROM capability_grants g
JOIN migration_org_map m ON m.parent_id = g.account_id
JOIN capability_definitions d ON d.slug = g.capability_slug
WHERE d.realm_scope IN ('external', 'both')
ON CONFLICT (org_id, capability_slug) DO NOTHING;

-- internal-only grants 留在父账号 direct grants（运行时裁剪），并记差异审计。
INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT g.account_id, 'migration:0041', 'org.migrate.grant_difference', 'org', m.org_id::text,
       '迁移差异：internal-only 能力留在父账号 direct grants，未复制到组织', 'warning',
       jsonb_build_object('accountId', g.account_id, 'orgId', m.org_id,
                          'capability', g.capability_slug, 'expiresAt', g.expires_at,
                          'reason', 'internal-only capability kept on parent direct grants')
FROM capability_grants g
JOIN migration_org_map m ON m.parent_id = g.account_id
JOIN capability_definitions d ON d.slug = g.capability_slug
WHERE d.realm_scope = 'internal';

-- 迁移成员审计（保留 account.sub.create 语义映射）与组织迁移事件。
INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT c.id, 'migration:0041', 'account.sub.create', 'account', c.id::text,
       '迁移旧子账号为组织成员：' || c.username, 'info',
       jsonb_build_object('username', c.username, 'parentAccountId', c.parent_id,
                          'orgId', m.org_id, 'role', 'member', 'status', 'active',
                          'migrated', true, 'legacyKind', 'sub')
FROM accounts c
JOIN migration_org_map m ON m.parent_id = c.parent_id;

INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT m.parent_id, 'migration:0041', 'org.migrate', 'org', m.org_id::text,
       '由旧父子子账号关系迁移生成组织', 'info',
       jsonb_build_object('orgId', m.org_id, 'ownerAccountId', m.parent_id,
                          'memberCount', (SELECT count(*) - 1 FROM org_members om WHERE om.org_id = m.org_id),
                          'orgGrantCount', (SELECT count(*) FROM org_capability_grants og WHERE og.org_id = m.org_id))
FROM migration_org_map m;

-- ---------------------------------------------------------------------------
-- 4) 转 external 账号的邮箱/邮箱身份清理（design §2 / §10 / mail-service）
-- ---------------------------------------------------------------------------

CREATE TABLE accounts_mail_cleanup_backup (
  kind                       text NOT NULL CHECK (kind IN ('mailbox', 'alias', 'account_email')),
  row_id                     uuid NOT NULL,
  previous_status            text NOT NULL,
  previous_suspended_by_ban  boolean,
  previous_is_primary        boolean,
  mailbox_id                 uuid,
  PRIMARY KEY (kind, row_id)
);

INSERT INTO accounts_mail_cleanup_backup (kind, row_id, previous_status, previous_suspended_by_ban, mailbox_id)
SELECT 'mailbox', m.id, m.status, m.suspended_by_ban, m.id
FROM mailboxes m
JOIN accounts a ON a.id = m.owner_account_id
WHERE a.realm = 'external' AND m.status <> 'deleted';

INSERT INTO accounts_mail_cleanup_backup (kind, row_id, previous_status, mailbox_id)
SELECT 'alias', al.id, al.status, al.mailbox_id
FROM mail_aliases al
JOIN mailboxes m ON m.id = al.mailbox_id
JOIN accounts a ON a.id = m.owner_account_id
WHERE a.realm = 'external' AND al.status = 'active' AND m.status <> 'deleted';

INSERT INTO accounts_mail_cleanup_backup (kind, row_id, previous_status, previous_is_primary)
SELECT 'account_email', e.id, e.status, e.is_primary
FROM account_emails e
JOIN accounts a ON a.id = e.account_id
WHERE a.realm = 'external' AND e.status = 'active';

INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT m.owner_account_id, 'migration:0041', 'mail.migrate.external_cleanup', 'mailbox', m.id::text,
       '迁移停用外部账号工作邮箱：' || m.address, 'warning',
       jsonb_build_object('mailboxId', m.id, 'address', m.address, 'accountId', m.owner_account_id,
                          'previousStatus', m.status, 'action', 'deleted', 'reason', 'account realm external')
FROM mailboxes m
JOIN accounts_mail_cleanup_backup b ON b.kind = 'mailbox' AND b.row_id = m.id;

INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT e.account_id, 'migration:0041', 'account.migrate.email_cleanup', 'account', e.account_id::text,
       '迁移撤销外部账号邮箱身份：' || e.address, 'warning',
       jsonb_build_object('emailId', e.id, 'address', e.address, 'accountId', e.account_id,
                          'previousStatus', e.status, 'action', 'disabled', 'reason', 'account realm external')
FROM account_emails e
JOIN accounts_mail_cleanup_backup b ON b.kind = 'account_email' AND b.row_id = e.id;

UPDATE mailboxes m
SET status = 'deleted', suspended_by_ban = false, updated_at = now()
FROM accounts_mail_cleanup_backup b
WHERE b.kind = 'mailbox' AND m.id = b.row_id;

UPDATE mail_aliases al
SET status = 'deleted', updated_at = now()
FROM accounts_mail_cleanup_backup b
WHERE b.kind = 'alias' AND al.id = b.row_id;

UPDATE account_emails e
SET status = 'disabled', is_primary = false, updated_at = now()
FROM accounts_mail_cleanup_backup b
WHERE b.kind = 'account_email' AND e.id = b.row_id;

-- 为被停用的邮箱入队引擎删除任务（像正常删除一样等引擎销毁后再释放地址）。
INSERT INTO mail_jobs (action, mailbox_id, payload, status, next_attempt_at)
SELECT 'delete', b.row_id,
       jsonb_build_object('source', 'migration_0041', 'reason', 'external_realm'),
       'pending', now()
FROM accounts_mail_cleanup_backup b
WHERE b.kind = 'mailbox'
  AND NOT EXISTS (
    SELECT 1 FROM mail_jobs j
    WHERE j.mailbox_id = b.row_id AND j.action = 'delete' AND j.status IN ('pending', 'running')
  );

-- 被撤销邮箱身份/停用邮箱对应的验证码立即失效。
UPDATE email_login_codes
SET consumed_at = now()
WHERE consumed_at IS NULL
  AND (
    account_id IN (SELECT id FROM accounts WHERE realm = 'external')
    OR address IN (SELECT address FROM account_emails WHERE status = 'disabled' AND is_primary = false)
    OR address IN (SELECT address FROM mailboxes WHERE status = 'deleted' AND owner_account_id IN (SELECT id FROM accounts WHERE realm = 'external'))
  );

-- +goose StatementBegin
DO $$
DECLARE remaining int;
BEGIN
  SELECT count(*) INTO remaining
  FROM accounts a
  WHERE a.realm = 'external'
    AND (
      EXISTS (SELECT 1 FROM mailboxes m WHERE m.owner_account_id = a.id AND m.status <> 'deleted')
      OR EXISTS (SELECT 1 FROM account_emails e WHERE e.account_id = a.id AND e.status = 'active')
    );
  IF remaining > 0 THEN
    RAISE EXCEPTION 'migration 0041: % external account(s) still hold an active mailbox or account_emails', remaining;
  END IF;
END $$;
-- +goose StatementEnd

-- 约束层拒绝 external 账号持有 mailbox / account_emails（软删除历史与 disabled 历史允许保留）。
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION mailboxes_validate_account_realm() RETURNS trigger AS $$
DECLARE
  account_realm text;
BEGIN
  IF NEW.status = 'deleted' OR NEW.owner_account_id IS NULL THEN
    RETURN NEW;
  END IF;
  SELECT realm INTO account_realm FROM accounts WHERE id = NEW.owner_account_id;
  IF account_realm IS DISTINCT FROM 'internal' THEN
    RAISE EXCEPTION 'mailboxes: account % must be in realm internal to hold a work mailbox', NEW.owner_account_id
      USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER mailboxes_validate_account_realm_trg
  BEFORE INSERT OR UPDATE OF owner_account_id, status ON mailboxes
  FOR EACH ROW EXECUTE FUNCTION mailboxes_validate_account_realm();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION account_emails_validate_account_realm() RETURNS trigger AS $$
DECLARE
  account_realm text;
BEGIN
  IF NEW.status <> 'active' THEN
    RETURN NEW;
  END IF;
  SELECT realm INTO account_realm FROM accounts WHERE id = NEW.account_id;
  IF account_realm IS DISTINCT FROM 'internal' THEN
    RAISE EXCEPTION 'account_emails: account % must be in realm internal to hold an active email identity', NEW.account_id
      USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER account_emails_validate_account_realm_trg
  BEFORE INSERT OR UPDATE OF account_id, status ON account_emails
  FOR EACH ROW EXECUTE FUNCTION account_emails_validate_account_realm();

-- 账号转 external 前必须先清理 mailbox / active account_emails（拒绝「保留」）。
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION accounts_guard_external_realm() RETURNS trigger AS $$
BEGIN
  IF NEW.realm = 'external' THEN
    IF EXISTS (SELECT 1 FROM mailboxes WHERE owner_account_id = NEW.id AND status <> 'deleted')
       OR EXISTS (SELECT 1 FROM account_emails WHERE account_id = NEW.id AND status = 'active') THEN
      RAISE EXCEPTION 'accounts: cannot move account % to external while it holds an active mailbox or account_emails', NEW.id
        USING ERRCODE = '23514';
    END IF;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER accounts_guard_external_realm_trg
  BEFORE UPDATE OF realm ON accounts
  FOR EACH ROW EXECUTE FUNCTION accounts_guard_external_realm();

-- ---------------------------------------------------------------------------
-- 5) 存量 internal human 回填「内部员工默认」模板能力（source='template'，写审计）
-- ---------------------------------------------------------------------------

CREATE TABLE accounts_template_grant_backup (
  account_id      uuid NOT NULL,
  capability_slug text NOT NULL,
  existed         boolean NOT NULL,
  prev_source     text,
  prev_template_id uuid,
  PRIMARY KEY (account_id, capability_slug)
);

INSERT INTO accounts_template_grant_backup (account_id, capability_slug, existed, prev_source, prev_template_id)
SELECT a.id, s.slug, (g.id IS NOT NULL), g.source, g.template_id
FROM accounts a
CROSS JOIN permission_templates t
CROSS JOIN LATERAL unnest(t.slugs) AS s(slug)
LEFT JOIN capability_grants g ON g.account_id = a.id AND g.capability_slug = s.slug
WHERE a.realm = 'internal' AND a.actor_kind = 'human'
  AND t.id = 'c0000000-0000-4000-8000-000000000003';

CREATE TEMP TABLE migration_internal_applied ON COMMIT DROP AS
SELECT a.id AS account_id,
       COALESCE(array_agg(DISTINCT s.slug) FILTER (
         WHERE g.id IS NULL OR (g.source = 'plan' AND g.template_id IS NULL)
       ), '{}'::text[]) AS slugs
FROM accounts a
CROSS JOIN permission_templates t
CROSS JOIN LATERAL unnest(t.slugs) AS s(slug)
LEFT JOIN capability_grants g ON g.account_id = a.id AND g.capability_slug = s.slug
WHERE a.realm = 'internal' AND a.actor_kind = 'human'
  AND t.id = 'c0000000-0000-4000-8000-000000000003'
GROUP BY a.id;

INSERT INTO capability_grants (account_id, capability_slug, source, template_id, granted_by, created_at)
SELECT a.id, s.slug, 'template', t.id, NULL, now()
FROM accounts a
CROSS JOIN permission_templates t
CROSS JOIN LATERAL unnest(t.slugs) AS s(slug)
WHERE a.realm = 'internal' AND a.actor_kind = 'human'
  AND t.id = 'c0000000-0000-4000-8000-000000000003'
ON CONFLICT (account_id, capability_slug) DO NOTHING;

UPDATE capability_grants g
SET source = 'template', template_id = t.id
FROM accounts a, permission_templates t
WHERE g.account_id = a.id
  AND a.realm = 'internal' AND a.actor_kind = 'human'
  AND t.id = 'c0000000-0000-4000-8000-000000000003'
  AND g.source = 'plan' AND g.template_id IS NULL
  AND g.capability_slug = ANY (t.slugs);

INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT a.id, 'migration:0041', 'permission-template.apply', 'account', a.id::text,
       '迁移回填内部员工默认能力：' || a.username, 'info',
       jsonb_build_object('templateId', 'c0000000-0000-4000-8000-000000000003',
                          'templateName', '内部员工默认', 'accountId', a.id,
                          'addedSlugs', COALESCE(x.slugs, '{}'::text[]),
                          'source', 'migration',
                          'reason', 'internal human default capability backfill')
FROM accounts a
LEFT JOIN migration_internal_applied x ON x.account_id = a.id
WHERE a.realm = 'internal' AND a.actor_kind = 'human';

-- ---------------------------------------------------------------------------
-- 6) 删除旧 kind / parent_id 模型
-- ---------------------------------------------------------------------------

ALTER TABLE accounts
  DROP CONSTRAINT IF EXISTS accounts_kind_check,
  DROP CONSTRAINT IF EXISTS accounts_sub_has_parent,
  DROP CONSTRAINT IF EXISTS accounts_no_self_parent,
  DROP CONSTRAINT IF EXISTS accounts_parent_id_fkey;

DROP INDEX IF EXISTS accounts_parent_idx;

ALTER TABLE accounts
  DROP COLUMN parent_id,
  DROP COLUMN kind;

-- +goose Down

-- 6') 恢复旧 kind / parent_id
ALTER TABLE accounts
  DROP CONSTRAINT IF EXISTS accounts_admin_internal_human,
  DROP CONSTRAINT IF EXISTS accounts_actor_kind_check,
  DROP CONSTRAINT IF EXISTS accounts_realm_check;

DROP INDEX IF EXISTS accounts_realm_created_idx;

ALTER TABLE accounts
  ADD COLUMN kind text,
  ADD COLUMN parent_id uuid;

UPDATE accounts a
SET kind = COALESCE(
      (SELECT b.kind FROM accounts_kind_backup b WHERE b.id = a.id),
      CASE WHEN a.realm = 'internal' THEN 'personal' ELSE 'user' END
    ),
    parent_id = (SELECT b.parent_id FROM accounts_kind_backup b WHERE b.id = a.id);

ALTER TABLE accounts ALTER COLUMN kind SET NOT NULL;

ALTER TABLE accounts
  ADD CONSTRAINT accounts_kind_check CHECK (kind IN ('personal', 'sub', 'user')),
  ADD CONSTRAINT accounts_sub_has_parent CHECK ((kind = 'sub') = (parent_id IS NOT NULL)),
  ADD CONSTRAINT accounts_no_self_parent CHECK (parent_id IS NULL OR parent_id <> id),
  ADD CONSTRAINT accounts_parent_id_fkey FOREIGN KEY (parent_id) REFERENCES accounts(id) ON DELETE RESTRICT;

CREATE INDEX accounts_parent_idx ON accounts (parent_id) WHERE parent_id IS NOT NULL;

-- 5') 回退模板能力回填
DELETE FROM capability_grants g
USING accounts_template_grant_backup b
WHERE b.existed = false
  AND g.account_id = b.account_id
  AND g.capability_slug = b.capability_slug;

UPDATE capability_grants g
SET source = b.prev_source, template_id = b.prev_template_id
FROM accounts_template_grant_backup b
WHERE b.existed = true
  AND g.account_id = b.account_id
  AND g.capability_slug = b.capability_slug
  AND (g.source IS DISTINCT FROM b.prev_source OR g.template_id IS DISTINCT FROM b.prev_template_id);

DROP TABLE IF EXISTS accounts_template_grant_backup;

-- 4') 回退邮箱清理并移除约束守卫
DROP TRIGGER IF EXISTS accounts_guard_external_realm_trg ON accounts;
DROP FUNCTION IF EXISTS accounts_guard_external_realm();
DROP TRIGGER IF EXISTS account_emails_validate_account_realm_trg ON account_emails;
DROP FUNCTION IF EXISTS account_emails_validate_account_realm();
DROP TRIGGER IF EXISTS mailboxes_validate_account_realm_trg ON mailboxes;
DROP FUNCTION IF EXISTS mailboxes_validate_account_realm();

DELETE FROM mail_jobs
WHERE action = 'delete' AND payload->>'source' = 'migration_0041';

UPDATE mailboxes m
SET status = b.previous_status,
    suspended_by_ban = COALESCE(b.previous_suspended_by_ban, false),
    updated_at = now()
FROM accounts_mail_cleanup_backup b
WHERE b.kind = 'mailbox' AND m.id = b.row_id;

UPDATE mail_aliases al
SET status = b.previous_status, updated_at = now()
FROM accounts_mail_cleanup_backup b
WHERE b.kind = 'alias' AND al.id = b.row_id;

UPDATE account_emails e
SET status = b.previous_status,
    is_primary = COALESCE(b.previous_is_primary, false),
    updated_at = now()
FROM accounts_mail_cleanup_backup b
WHERE b.kind = 'account_email' AND e.id = b.row_id;

DROP TABLE IF EXISTS accounts_mail_cleanup_backup;

-- 3') 回退组织
DROP TABLE IF EXISTS org_invitations;
DROP TABLE IF EXISTS org_capability_grants;
DROP TABLE IF EXISTS org_members;
DROP TABLE IF EXISTS orgs;
DROP FUNCTION IF EXISTS org_capability_grants_validate();
DROP FUNCTION IF EXISTS org_owner_consistency();
DROP FUNCTION IF EXISTS org_members_validate_account();
DROP FUNCTION IF EXISTS orgs_validate_owner_human();

-- 1') 删除新增列与迁移审计
ALTER TABLE accounts
  DROP COLUMN IF EXISTS contact_phone,
  DROP COLUMN IF EXISTS contact_email,
  DROP COLUMN IF EXISTS contact_name,
  DROP COLUMN IF EXISTS actor_kind,
  DROP COLUMN IF EXISTS realm;

DELETE FROM audit_events WHERE actor_name = 'migration:0041';

DROP TABLE IF EXISTS accounts_kind_backup;
