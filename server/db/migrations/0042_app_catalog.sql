-- 0042_app_catalog.sql — 应用目录、尝鲜名单与应用授权（change hive-account-domains）
--
-- 归属：change hive-account-domains（tasks 4.1 / 4.4 schema 部分）。
--   * applications：应用一等实体（key、名称、分类、入口、可见 realm、默认模板、
--     可授予能力白名单、发布状态 internal_only|beta|public_on|public_off）。
--   * app_state_subjects：beta 尝鲜名单（主体 account 或组织 org）。
--   * app_authorizations：应用授权（account_id / org_id 二选一）。
--   * 初始归类：Chat / TokenAPI = public_on；Dive / Bugsink / Skills / Magpie / 模型管理 /
--     联系线索 / 隧道 / 域名 / WebRTC = internal_only。
--   * 存量外部 Chat 用户（Phase 2 kind='user'）回填 active app_authorizations + chat.basic
--     （source='app', app_key='chat'）。

-- +goose Up

CREATE TABLE applications (
  id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  key                    text NOT NULL UNIQUE CHECK (key ~ '^[a-z][a-z0-9_-]{1,31}$'),
  name                   text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  description            text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
  category               text NOT NULL
                         CHECK (category IN ('product', 'integration', 'module', 'access')),
  entry_route            text NOT NULL DEFAULT '' CHECK (char_length(entry_route) <= 256),
  visible_realms         text[] NOT NULL DEFAULT ARRAY['internal']::text[]
                         CHECK (cardinality(visible_realms) >= 1
                                AND visible_realms <@ ARRAY['internal', 'external']::text[]),
  default_template_id    uuid REFERENCES permission_templates(id) ON DELETE RESTRICT,
  allowed_capabilities   text[] NOT NULL DEFAULT '{}'::text[],
  status                 text NOT NULL DEFAULT 'internal_only'
                         CHECK (status IN ('internal_only', 'beta', 'public_on', 'public_off')),
  created_by             uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at             timestamptz NOT NULL DEFAULT now(),
  updated_at             timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX applications_category_idx ON applications (category, key);
CREATE INDEX applications_status_idx ON applications (status);

CREATE TABLE app_state_subjects (
  app_id       uuid NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
  subject_type text NOT NULL CHECK (subject_type IN ('account', 'org')),
  subject_id   uuid NOT NULL,
  created_by   uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (app_id, subject_type, subject_id)
);

CREATE INDEX app_state_subjects_subject_idx ON app_state_subjects (subject_type, subject_id);

CREATE TABLE app_authorizations (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  app_id      uuid NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
  account_id  uuid REFERENCES accounts(id) ON DELETE CASCADE,
  org_id      uuid REFERENCES orgs(id) ON DELETE CASCADE,
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
  source      text NOT NULL CHECK (source IN ('admin', 'register', 'org')),
  template_id uuid REFERENCES permission_templates(id) ON DELETE SET NULL,
  granted_by  uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  revoked_at  timestamptz,
  CONSTRAINT app_authorizations_single_subject
    CHECK ((account_id IS NOT NULL) <> (org_id IS NOT NULL)),
  CONSTRAINT app_authorizations_revoked_at_matches_status
    CHECK ((status = 'revoked') = (revoked_at IS NOT NULL))
);

CREATE UNIQUE INDEX app_authorizations_active_account_uq
  ON app_authorizations (app_id, account_id)
  WHERE status = 'active' AND account_id IS NOT NULL;
CREATE UNIQUE INDEX app_authorizations_active_org_uq
  ON app_authorizations (app_id, org_id)
  WHERE status = 'active' AND org_id IS NOT NULL;
CREATE INDEX app_authorizations_account_idx ON app_authorizations (account_id, created_at DESC);
CREATE INDEX app_authorizations_org_idx ON app_authorizations (org_id, created_at DESC);
CREATE INDEX app_authorizations_app_status_idx ON app_authorizations (app_id, status);

-- 初始应用归类与发布状态（design §7 / tasks 4.4）。
INSERT INTO applications (key, name, description, category, entry_route, visible_realms,
                          default_template_id, allowed_capabilities, status) VALUES
  ('chat', 'Chat', '团队对话与编程助手', 'product', '/apps/chat',
   ARRAY['internal', 'external']::text[],
   'c0000000-0000-4000-8000-000000000001',
   ARRAY['chat.basic']::text[], 'public_on'),
  ('tokenapi', 'TokenAPI', '模型调用接入服务', 'product', '/apps/token-api',
   ARRAY['internal', 'external']::text[],
   'c0000000-0000-4000-8000-000000000002',
   ARRAY['tokenapi:read', 'tokenapi:write', 'tokenapi:reveal']::text[], 'public_on'),
  ('dive', 'Dive 远程配置', '远程配置设备注册与同步', 'product', '/apps/dive',
   ARRAY['internal', 'external']::text[], NULL,
   ARRAY['dive:read', 'dive:write']::text[], 'internal_only'),
  ('bugsink', 'Bugsink', '错误追踪与事件归集', 'integration', '/apps/bugsink',
   ARRAY['internal']::text[], NULL,
   ARRAY['bugtracker:read', 'bugtracker:triage', 'bugtracker:manage']::text[], 'internal_only'),
  ('skills', 'Skills', '技能库管理', 'integration', '/apps/skills',
   ARRAY['internal']::text[], NULL,
   ARRAY['skills:read', 'skills:manage']::text[], 'internal_only'),
  ('magpie', 'Magpie 服务', 'AI 服务绑定与转发', 'integration', '/apps/magpie',
   ARRAY['internal']::text[], NULL, ARRAY[]::text[], 'internal_only'),
  ('models', '模型管理', '模型配置档管理', 'integration', '/apps/models',
   ARRAY['internal']::text[], NULL,
   ARRAY['models:read', 'models:write']::text[], 'internal_only'),
  ('contact', '联系线索', '官网联系表单与线索收件箱', 'module', '/contact',
   ARRAY['internal']::text[], NULL,
   ARRAY['contact:read', 'contact:write', 'contact:manage']::text[], 'internal_only'),
  ('tunnels', '隧道', '隧道自助接入', 'access', '/tunnels',
   ARRAY['internal']::text[], NULL,
   ARRAY['tunnels:read', 'tunnels:write', 'tunnels:release']::text[], 'internal_only'),
  ('domains', '域名', '域名自助接入', 'access', '/domains',
   ARRAY['internal']::text[], NULL,
   ARRAY['domains:read', 'domains:write', 'domains:release']::text[], 'internal_only'),
  ('webrtc', 'WebRTC', '实时音视频自助接入', 'access', '/webrtc',
   ARRAY['internal']::text[], NULL,
   ARRAY['webrtc:read', 'webrtc:issue']::text[], 'internal_only')
ON CONFLICT (key) DO NOTHING;

-- 存量外部 Chat 用户（原 kind='user'）保留 Chat 访问：
--   * 写 active app_authorizations（source='register'，模板=客户默认）
--   * 写 chat.basic 直接能力（source='app'，app_key='chat'）
INSERT INTO app_authorizations (app_id, account_id, status, source, template_id, granted_by, created_at)
SELECT app.id, a.id, 'active', 'register',
       'c0000000-0000-4000-8000-000000000001', NULL, now()
FROM accounts a
JOIN accounts_kind_backup b ON b.id = a.id
JOIN applications app ON app.key = 'chat'
WHERE b.kind = 'user' AND a.realm = 'external'
ON CONFLICT (app_id, account_id) WHERE status = 'active' AND account_id IS NOT NULL DO NOTHING;

CREATE TEMP TABLE migration_chat_user_backfill ON COMMIT DROP AS
SELECT a.id AS account_id
FROM accounts a
JOIN accounts_kind_backup b ON b.id = a.id
WHERE b.kind = 'user' AND a.realm = 'external';

INSERT INTO capability_grants (account_id, capability_slug, source, template_id, app_key, granted_by, created_at)
SELECT x.account_id, 'chat.basic', 'app',
       'c0000000-0000-4000-8000-000000000001', 'chat', NULL, now()
FROM migration_chat_user_backfill x
ON CONFLICT (account_id, capability_slug) DO NOTHING;

INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT x.account_id, 'migration:0042', 'app.authorize', 'account', x.account_id::text,
       '迁移回填外部 Chat 用户应用授权与 chat.basic', 'info',
       jsonb_build_object('appKey', 'chat', 'accountId', x.account_id,
                          'templateId', 'c0000000-0000-4000-8000-000000000001',
                          'capability', 'chat.basic', 'source', 'migration',
                          'reason', 'legacy kind=user chat user')
FROM migration_chat_user_backfill x;

CREATE TEMP TABLE migration_app_audit ON COMMIT DROP AS
SELECT key, status FROM applications;

INSERT INTO audit_events (actor_name, event_type, target_kind, summary, severity, meta)
SELECT 'migration:0042', 'app.catalog.seed', 'system',
       '初始化应用目录与初始发布状态', 'info',
       jsonb_build_object('apps', (SELECT jsonb_agg(jsonb_build_object('key', key, 'status', status) ORDER BY key) FROM migration_app_audit));

-- +goose Down

DELETE FROM capability_grants
WHERE source = 'app' AND app_key = 'chat'
  AND account_id IN (SELECT id FROM accounts_kind_backup WHERE kind = 'user');

DELETE FROM audit_events WHERE actor_name = 'migration:0042';
DROP TABLE IF EXISTS app_authorizations;
DROP TABLE IF EXISTS app_state_subjects;
DROP TABLE IF EXISTS applications;
