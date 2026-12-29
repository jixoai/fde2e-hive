-- 0040_capability_realm_and_templates.sql — 能力 realm_scope 与权限模板（change hive-account-domains）
--
-- 归属：change hive-account-domains（tasks 1.4 / 4.1 schema 部分）。
--   * capability_definitions 增加 realm_scope（internal/external/both），按 design §9 回填；
--     补齐 chat.basic 定义与 chat 分组。
--   * permission_templates（scope internal/external/both、slugs、builtin）与 4 个种子模板：
--     客户默认 / 企业席位 / 内部员工默认 / 管理员。
--   * capability_grants 来源扩展 template/app，增加 template_id 与 app_key。
--
-- 说明：迁移编号从 0040 起——origin/main 已占用 0036（aliyun_ram）/0037（trade），
-- 共享 dev 库已应用 0036/0038/0039（aliyun-ram v2 / domain-dns）。

-- +goose Up

-- ── 1) 能力可授予范围 ───────────────────────────────────────────────────────
ALTER TABLE capability_definitions
  ADD COLUMN realm_scope text NOT NULL DEFAULT 'internal'
  CHECK (realm_scope IN ('internal', 'external', 'both'));

INSERT INTO capability_groups (key, name, sort_order) VALUES ('chat', '对话', 16)
ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name, sort_order = EXCLUDED.sort_order;

-- chat.basic 此前只存在于文档/前端标签，目录缺失；本次补齐定义（both：内外部均可用）。
INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order, realm_scope)
VALUES ('chat.basic', '基础对话', '使用 FDE2E Chat 对话与模型调用能力', 'chat', 'write', 0, 'both')
ON CONFLICT (slug) DO UPDATE SET
  name = EXCLUDED.name,
  description = EXCLUDED.description,
  group_key = EXCLUDED.group_key,
  risk = EXCLUDED.risk,
  sort_order = EXCLUDED.sort_order,
  updated_at = now();

-- design §9：tunnels:* / webrtc:* / domains:* / chat.basic / dive:* / tokenapi:* → both；
-- 其余（accounts/audit/capabilities/invites/settings/tokens/mail/bugtracker/skills/models/contact/sms/endpoints）→ internal。
UPDATE capability_definitions
SET realm_scope = 'both', updated_at = now()
WHERE slug LIKE 'tunnels:%'
   OR slug LIKE 'webrtc:%'
   OR slug LIKE 'domains:%'
   OR slug LIKE 'dive:%'
   OR slug LIKE 'tokenapi:%'
   OR slug = 'chat.basic';

UPDATE capability_definitions
SET realm_scope = 'internal', updated_at = now()
WHERE realm_scope NOT IN ('both');

-- ── 2) 权限模板 ─────────────────────────────────────────────────────────────
CREATE TABLE permission_templates (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name        text NOT NULL UNIQUE CHECK (char_length(name) BETWEEN 1 AND 64),
  description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
  scope       text NOT NULL CHECK (scope IN ('internal', 'external', 'both')),
  slugs       text[] NOT NULL DEFAULT '{}',
  builtin     boolean NOT NULL DEFAULT false,
  created_by  uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX permission_templates_scope_idx ON permission_templates (scope, name);

-- 模板 slugs 必须存在于能力目录且不超过 scope 可授予范围（external 模板只能含 external/both；
-- internal 模板不得含 external-only）。管理员模板可含全部 internal/both slug。
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION permission_templates_validate_slugs() RETURNS trigger AS $$
DECLARE
  unknown_slug text;
  bad_slug text;
BEGIN
  SELECT s INTO unknown_slug
  FROM unnest(NEW.slugs) AS s
  LEFT JOIN capability_definitions d ON d.slug = s
  WHERE d.slug IS NULL
  LIMIT 1;
  IF unknown_slug IS NOT NULL THEN
    RAISE EXCEPTION 'permission_templates: unknown capability slug %', unknown_slug
      USING ERRCODE = '23514';
  END IF;

  IF NEW.scope = 'external' THEN
    SELECT d.slug INTO bad_slug
    FROM capability_definitions d
    WHERE d.slug = ANY (NEW.slugs) AND d.realm_scope = 'internal'
    LIMIT 1;
    IF bad_slug IS NOT NULL THEN
      RAISE EXCEPTION 'permission_templates: external template cannot include internal-only slug %', bad_slug
        USING ERRCODE = '23514';
    END IF;
  ELSIF NEW.scope = 'internal' THEN
    SELECT d.slug INTO bad_slug
    FROM capability_definitions d
    WHERE d.slug = ANY (NEW.slugs) AND d.realm_scope = 'external'
    LIMIT 1;
    IF bad_slug IS NOT NULL THEN
      RAISE EXCEPTION 'permission_templates: internal template cannot include external-only slug %', bad_slug
        USING ERRCODE = '23514';
    END IF;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER permission_templates_validate
  BEFORE INSERT OR UPDATE ON permission_templates
  FOR EACH ROW EXECUTE FUNCTION permission_templates_validate_slugs();

-- 种子模板（固定 id，便于迁移回填与测试引用）：
--   c0000000-0000-4000-8000-000000000001 客户默认
--   c0000000-0000-4000-8000-000000000002 企业席位
--   c0000000-0000-4000-8000-000000000003 内部员工默认
--   c0000000-0000-4000-8000-000000000004 管理员
INSERT INTO permission_templates (id, name, description, scope, slugs, builtin) VALUES
  ('c0000000-0000-4000-8000-000000000001', '客户默认', '外部客户默认能力包', 'external', ARRAY['chat.basic']::text[], true),
  ('c0000000-0000-4000-8000-000000000002', '企业席位', '企业组织席位成员能力包', 'external', ARRAY['chat.basic']::text[], true),
  ('c0000000-0000-4000-8000-000000000003', '内部员工默认', '内部员工默认自助能力包', 'internal',
   ARRAY['mail.basic', 'chat.basic', 'tunnels:read', 'tunnels:write', 'webrtc:read', 'webrtc:issue']::text[], true),
  ('c0000000-0000-4000-8000-000000000004', '管理员', '管理员能力包（全部 internal-only + both 能力）', 'internal',
   ARRAY(SELECT slug FROM capability_definitions ORDER BY slug), true)
ON CONFLICT (id) DO NOTHING;

-- ── 3) capability_grants 来源扩展与模板/应用引用 ───────────────────────────
ALTER TABLE capability_grants
  ADD COLUMN template_id uuid REFERENCES permission_templates(id) ON DELETE SET NULL,
  ADD COLUMN app_key text;

ALTER TABLE capability_grants DROP CONSTRAINT capability_grants_source_check;
ALTER TABLE capability_grants
  ADD CONSTRAINT capability_grants_source_check
  CHECK (source IN ('manual', 'invite', 'plan', 'template', 'app'));

CREATE INDEX capability_grants_template_idx ON capability_grants (template_id) WHERE template_id IS NOT NULL;
CREATE INDEX capability_grants_app_key_idx ON capability_grants (app_key) WHERE app_key IS NOT NULL;

-- +goose Down

DROP INDEX IF EXISTS capability_grants_app_key_idx;
DROP INDEX IF EXISTS capability_grants_template_idx;
ALTER TABLE capability_grants DROP CONSTRAINT IF EXISTS capability_grants_source_check;
ALTER TABLE capability_grants
  ADD CONSTRAINT capability_grants_source_check
  CHECK (source IN ('manual', 'invite', 'plan'));
ALTER TABLE capability_grants DROP COLUMN IF EXISTS app_key;
ALTER TABLE capability_grants DROP COLUMN IF EXISTS template_id;

DROP TRIGGER IF EXISTS permission_templates_validate ON permission_templates;
DROP FUNCTION IF EXISTS permission_templates_validate_slugs();
DROP TABLE IF EXISTS permission_templates;

DELETE FROM capability_definitions WHERE slug = 'chat.basic';
DELETE FROM capability_groups WHERE key = 'chat';
ALTER TABLE capability_definitions DROP COLUMN IF EXISTS realm_scope;
