-- 0049_domain_scope_grants.sql — 域名范围授权（**.子树）底座（change feat-domain-scope-grants）
--
-- 归属：change feat-domain-scope-grants（M1）。
--
--   * 新增 capability_grant_domain_scopes(grant_id → capability_grants ON DELETE CASCADE,
--     domain_scope) 与 org_capability_grant_domain_scopes(grant_id → org_capability_grants
--     ON DELETE CASCADE, domain_scope)，主键 (grant_id, domain_scope)。
--   * domain_scope 为 ISO 主机名小写、无通配符的根/子树域（如 example.com、qaq.example.com），
--     匹配时覆盖该根域及任意层级子域（**.example.com 语义）；CHECK 约束长度 ≤253、
--     点分标签合法（每标签 1–63、LDH、不以连字符起止、至少 2 标签、小写、无 */空白/路径）。
--   * 触发器保证只有 capability_slug LIKE 'domains:%' 的授权行可挂范围；「无范围行」= 不限定
--     （现有全部授权行为不变）；「≥1 条范围行」= 仅限所授子树并集。
--   * 选独立关联表而非给授权表加列：不破坏既有 UNIQUE(account_id, capability_slug) 与
--     UNIQUE(org_id, capability_slug) 以及几十处 ON CONFLICT 查询；授权行删除（回收/模板整替/
--     组织解散）自动级联清范围；未来分配 API 只需写 grant 行 + 范围行。
--   * Down 清理触发器、函数与两张表。

-- +goose Up

CREATE TABLE capability_grant_domain_scopes (
  grant_id     uuid NOT NULL REFERENCES capability_grants(id) ON DELETE CASCADE,
  domain_scope text NOT NULL,
  PRIMARY KEY (grant_id, domain_scope),
  CONSTRAINT capability_grant_domain_scopes_scope_valid CHECK (
    char_length(domain_scope) <= 253
    AND domain_scope ~ '^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'
  )
);

CREATE TABLE org_capability_grant_domain_scopes (
  grant_id     uuid NOT NULL REFERENCES org_capability_grants(id) ON DELETE CASCADE,
  domain_scope text NOT NULL,
  PRIMARY KEY (grant_id, domain_scope),
  CONSTRAINT org_capability_grant_domain_scopes_scope_valid CHECK (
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

-- +goose Down

DROP TRIGGER IF EXISTS capability_grant_domain_scopes_validate_trg ON capability_grant_domain_scopes;
DROP TRIGGER IF EXISTS org_capability_grant_domain_scopes_validate_trg ON org_capability_grant_domain_scopes;
DROP FUNCTION IF EXISTS capability_grant_domain_scopes_validate();
DROP FUNCTION IF EXISTS org_capability_grant_domain_scopes_validate();
DROP TABLE IF EXISTS capability_grant_domain_scopes;
DROP TABLE IF EXISTS org_capability_grant_domain_scopes;
