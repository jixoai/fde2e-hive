-- 0049_domain_scope_grants.sql — 域名范围授权（**.子树）底座（change feat-domain-scope-grants）
--
-- 归属：change feat-domain-scope-grants（M1）。
--
--   * 域名管理保持内部专用：`domains:*` 的 realm_scope 回填为 internal，并清理
--     external 账号（及组织，因 org_capability_grants_validate 只允许 external/both）
--     的存量 `domains:*` 授权；org_capability_grants_validate() 触发器（0041）因此
--     永远拒绝 domains:*，组织范围表不存在（本迁移不再创建，Down 为回滚对称性重建）。
--   * 新增 capability_grant_domain_scopes(grant_id → capability_grants ON DELETE CASCADE,
--     domain_scope)，主键 (grant_id, domain_scope)。
--   * domain_scope 为 ISO 主机名小写、无通配符的根/子树域（如 example.com、qaq.example.com），
--     匹配时覆盖该根域及任意层级子域（**.example.com 语义）；CHECK 约束长度 ≤253、
--     点分标签合法（每标签 1–63、LDH、不以连字符起止、至少 2 标签、小写、无 */空白/路径）。
--   * 触发器保证只有 capability_slug LIKE 'domains:%' 的授权行可挂范围；「无范围行」= 不限定
--     （现有全部授权行为不变）；「≥1 条范围行」= 仅限所授子树并集。
--   * 防御触发器：已有范围行的 capability_grants 行不得把 capability_slug 改为非 domains:*
--     （防未来代码误改 slug 留下悬空范围行；当前代码不改 capability_slug）。
--   * 选独立关联表而非给授权表加列：不破坏既有 UNIQUE(account_id, capability_slug) 以及
--     几十处 ON CONFLICT 查询；授权行删除（回收/模板整替）自动级联清范围；未来分配 API
--     只需写 grant 行 + 范围行。
--   * Down 恢复 realm_scope='both'、清理新增触发器/函数/表，并重建原组织范围表/触发器/函数
--     （镜像原始 0049 Up 定义，保持回滚路径与迁移历史对称；再次 Up 会先移除它）。

-- +goose Up

-- 0) 防御性移除已删除的组织范围关联表（也允许 Down 重建后再 Up 的往返）。
DROP TABLE IF EXISTS org_capability_grant_domain_scopes;
DROP FUNCTION IF EXISTS org_capability_grant_domain_scopes_validate();

-- 1) 域名管理 internal-only：能力定义回填 internal，清理 external 存量授权。
UPDATE capability_definitions
SET realm_scope = 'internal', updated_at = now()
WHERE slug LIKE 'domains:%';

DELETE FROM capability_grants
WHERE capability_slug LIKE 'domains:%'
  AND account_id IN (SELECT id FROM accounts WHERE realm <> 'internal');

-- 组织授权只面向 external，且 0041 触发器只允许 external/both 能力；清理 0041 回填留下的
-- domains:* 组织授权行（0049 之后 org_capability_grants_validate 会拒绝新写入）。
DELETE FROM org_capability_grants
WHERE capability_slug LIKE 'domains:%';

-- 2) 直接授权范围关联表。
CREATE TABLE capability_grant_domain_scopes (
  grant_id     uuid NOT NULL REFERENCES capability_grants(id) ON DELETE CASCADE,
  domain_scope text NOT NULL,
  PRIMARY KEY (grant_id, domain_scope),
  CONSTRAINT capability_grant_domain_scopes_scope_valid CHECK (
    char_length(domain_scope) <= 253
    AND domain_scope ~ '^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'
  )
);

-- 只有 domains:* 能力授权行可挂范围；匹配现有 org_capability_grants_validate() 的 trigger 风格。
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION capability_grant_domain_scopes_validate() RETURNS trigger AS $$
DECLARE
  grant_slug text;
BEGIN
  SELECT capability_slug INTO grant_slug FROM capability_grants WHERE id = NEW.grant_id;
  IF grant_slug IS NULL THEN
    RAISE EXCEPTION 'capability_grant_domain_scopes: grant % does not exist', NEW.grant_id
      USING ERRCODE = '23514';
  END IF;
  IF grant_slug NOT LIKE 'domains:%' THEN
    RAISE EXCEPTION 'capability_grant_domain_scopes: capability % does not support domain scopes', grant_slug
      USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER capability_grant_domain_scopes_validate_trg
  BEFORE INSERT OR UPDATE OF grant_id ON capability_grant_domain_scopes
  FOR EACH ROW EXECUTE FUNCTION capability_grant_domain_scopes_validate();

-- 防御触发器：已有范围行的授权行不能把 capability_slug 改成非 domains:*（否则范围行悬空）。
-- 当前代码不更新 capability_slug；此触发器作为 database-level defense-in-depth。
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION capability_grants_guard_domain_scopes() RETURNS trigger AS $$
BEGIN
  IF NEW.capability_slug NOT LIKE 'domains:%'
     AND EXISTS (SELECT 1 FROM capability_grant_domain_scopes s WHERE s.grant_id = NEW.id) THEN
    RAISE EXCEPTION 'capability_grants: grant % carries domain scopes and cannot change capability to %',
      NEW.id, NEW.capability_slug
      USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER capability_grants_guard_domain_scopes_trg
  BEFORE UPDATE OF capability_slug ON capability_grants
  FOR EACH ROW EXECUTE FUNCTION capability_grants_guard_domain_scopes();

-- +goose Down

DROP TRIGGER IF EXISTS capability_grants_guard_domain_scopes_trg ON capability_grants;
DROP FUNCTION IF EXISTS capability_grants_guard_domain_scopes();
DROP TRIGGER IF EXISTS capability_grant_domain_scopes_validate_trg ON capability_grant_domain_scopes;
DROP FUNCTION IF EXISTS capability_grant_domain_scopes_validate();
DROP TABLE IF EXISTS capability_grant_domain_scopes;

UPDATE capability_definitions
SET realm_scope = 'both', updated_at = now()
WHERE slug LIKE 'domains:%';

-- 重建原组织范围表/触发器/函数（镜像原始 0049 Up 定义）以保持回滚路径对称。
CREATE TABLE org_capability_grant_domain_scopes (
  grant_id     uuid NOT NULL REFERENCES org_capability_grants(id) ON DELETE CASCADE,
  domain_scope text NOT NULL,
  PRIMARY KEY (grant_id, domain_scope),
  CONSTRAINT org_capability_grant_domain_scopes_scope_valid CHECK (
    char_length(domain_scope) <= 253
    AND domain_scope ~ '^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'
  )
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION org_capability_grant_domain_scopes_validate() RETURNS trigger AS $$
DECLARE
  grant_slug text;
BEGIN
  SELECT capability_slug INTO grant_slug FROM org_capability_grants WHERE id = NEW.grant_id;
  IF grant_slug IS NULL THEN
    RAISE EXCEPTION 'org_capability_grant_domain_scopes: grant % does not exist', NEW.grant_id
      USING ERRCODE = '23514';
  END IF;
  IF grant_slug NOT LIKE 'domains:%' THEN
    RAISE EXCEPTION 'org_capability_grant_domain_scopes: capability % does not support domain scopes', grant_slug
      USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER org_capability_grant_domain_scopes_validate_trg
  BEFORE INSERT OR UPDATE OF grant_id ON org_capability_grant_domain_scopes
  FOR EACH ROW EXECUTE FUNCTION org_capability_grant_domain_scopes_validate();
