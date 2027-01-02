-- 0065_cloud_resource_ucloud.sql — 云资源（UCloud V1）能力目录（change feat-cloud-resource-ucloud）
--
--   * capability_groups 新增 'cloud'（云资源），紧随 pay(17) 之后为 18。
--   * capability_definitions 新增两项（realm_scope=internal，仅内部员工可授予）：
--       cloud:read    查看云资源（只读盘点 UCloud ULightHost / UHost）
--       cloud:operate 操作云资源（仅 start/stop/reboot，需管理员确认并写审计）
--   * 不做任何 grant 回填：非 admin 账号须由管理员显式授予；admin 直通。
--   * V1 未纳入的能力（破坏性操作权限）不建 slug，避免误授予。
--
-- 说明：编号 0065（origin/main 最新迁移为 0064）。

-- +goose Up

INSERT INTO capability_groups (key, name, sort_order) VALUES ('cloud', '云资源', 18)
ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name, sort_order = EXCLUDED.sort_order;

INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order, realm_scope) VALUES
  ('cloud:read', '查看云资源', '只读盘点云主机（UCloud ULightHost / UHost）跨地域列表、规格与 IP', 'cloud', 'read', 0, 'internal'),
  ('cloud:operate', '操作云资源', '对云主机执行 start / stop / reboot 生命周期操作（需确认并写审计）', 'cloud', 'write', 1, 'internal')
ON CONFLICT (slug) DO UPDATE SET
  name = EXCLUDED.name,
  description = EXCLUDED.description,
  group_key = EXCLUDED.group_key,
  risk = EXCLUDED.risk,
  sort_order = EXCLUDED.sort_order,
  realm_scope = EXCLUDED.realm_scope,
  updated_at = now();

-- +goose Down

DELETE FROM capability_grants
 WHERE capability_slug IN ('cloud:read', 'cloud:operate');
DELETE FROM org_capability_grants
 WHERE capability_slug IN ('cloud:read', 'cloud:operate');
UPDATE invite_registrations
SET grant_slugs = array_remove(array_remove(grant_slugs, 'cloud:read'), 'cloud:operate')
WHERE grant_slugs && ARRAY['cloud:read', 'cloud:operate']::text[];
DELETE FROM capability_definitions WHERE group_key = 'cloud';
DELETE FROM capability_groups WHERE key = 'cloud';
