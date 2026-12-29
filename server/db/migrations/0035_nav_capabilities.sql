-- 0035_nav_capabilities.sql — 导航与能力系统一致（change fix-hive-nav-capability-gating）
--
-- 为原本缺少能力定义的模块补齐能力目录（Dive 远程配置、模型管理、Token API），
-- 使左侧导航、页面能力门与服务端校验使用同一套能力标识；并给现有非 admin 账号
-- 回填自助模块的默认能力（plan 来源），保持升级前可用性（管理员可随时回收）。

-- +goose Up

INSERT INTO capability_groups (key, name, sort_order) VALUES
  ('dive', 'Dive 远程配置', 13),
  ('models', '模型管理', 14),
  ('tokenapi', 'Token API', 15)
ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name, sort_order = EXCLUDED.sort_order;

INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order) VALUES
  ('dive:read', '查看 Dive 配置', '读取 Dive 配置档、设备与同步快照', 'dive', 'read', 0),
  ('dive:write', '管理 Dive 配置', '创建/修改/删除 Dive 配置档、设备选档与保存', 'dive', 'write', 1),
  ('models:read', '查看模型配置', '读取模型配置档、设备与同步快照', 'models', 'read', 0),
  ('models:write', '管理模型配置', '创建/修改/删除模型配置档、设备选档与另存副本', 'models', 'write', 1),
  ('tokenapi:read', '查看 Token API', '读取 Token API 模板、授权码与设备', 'tokenapi', 'read', 0),
  ('tokenapi:write', '管理 Token API', '管理 Token API 模板、授权码、成员与设备', 'tokenapi', 'write', 1),
  ('tokenapi:reveal', '查看 Token API 授权码明文', '查看 Token API 授权码明文（敏感操作）', 'tokenapi', 'write', 2)
ON CONFLICT (slug) DO UPDATE SET
  name = EXCLUDED.name,
  description = EXCLUDED.description,
  group_key = EXCLUDED.group_key,
  risk = EXCLUDED.risk,
  sort_order = EXCLUDED.sort_order,
  updated_at = now();

-- 现有非 admin 账号回填自助模块默认能力（保持升级前可用性；管理员可随后回收）。
INSERT INTO capability_grants (account_id, capability_slug, source, expires_at, granted_by)
SELECT a.id, c.slug, 'plan', NULL, NULL
FROM accounts a
CROSS JOIN (VALUES
  ('tunnels:read'), ('tunnels:write'), ('tunnels:release'),
  ('webrtc:read'), ('webrtc:issue'),
  ('dive:read'), ('dive:write'),
  ('models:read'), ('models:write'),
  ('tokenapi:read'), ('tokenapi:write'), ('tokenapi:reveal')
) AS c(slug)
WHERE a.status = 'active' AND a.role <> 'admin'
ON CONFLICT (account_id, capability_slug) DO NOTHING;

-- +goose Down

DELETE FROM capability_grants
 WHERE capability_slug IN (
   'dive:read', 'dive:write',
   'models:read', 'models:write',
   'tokenapi:read', 'tokenapi:write', 'tokenapi:reveal'
 );
UPDATE invite_registrations
SET grant_slugs = array_remove(array_remove(array_remove(array_remove(array_remove(array_remove(array_remove(
  grant_slugs,
  'dive:read'), 'dive:write'), 'models:read'), 'models:write'),
  'tokenapi:read'), 'tokenapi:write'), 'tokenapi:reveal')
WHERE grant_slugs && ARRAY['dive:read', 'dive:write', 'models:read', 'models:write',
  'tokenapi:read', 'tokenapi:write', 'tokenapi:reveal']::text[];
DELETE FROM capability_definitions
 WHERE slug IN ('dive:read', 'dive:write', 'models:read', 'models:write',
                'tokenapi:read', 'tokenapi:write', 'tokenapi:reveal');
DELETE FROM capability_groups WHERE key IN ('dive', 'models', 'tokenapi');
