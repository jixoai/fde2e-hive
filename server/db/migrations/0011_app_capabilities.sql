-- 0011_app_capabilities.sql — 应用集成能力（Bugsink / Skills）
--
-- 归属：hive-app-integrations（B2/B3/S2）。两套外部应用由 Hive 服务端凭据代理，
-- 但「谁能看、谁能处置、谁能看接入信息」必须由 Hive 能力门决定；能力目录是
-- /api/auth/me 与权限选择器的单源（0003 的 9 组 / 22 项保持不变，本迁移只追加
-- 第 10 组与 5 项）。
--
-- 说明：bugtracker:manage / skills:manage 在本期是「治理读」门（DSN、收件箱、
-- 使用记录、对等网络）；后续治理写操作复用同一 slug，不新增第二把钥匙。

-- +goose Up
INSERT INTO capability_groups (key, name, sort_order) VALUES
  ('apps', '应用', 10)
ON CONFLICT (key) DO NOTHING;

INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order) VALUES
  ('bugtracker:read', '查看错误追踪', '浏览 Bugsink 项目、issue、事件、堆栈与时间线', 'apps', 'read', 0),
  ('bugtracker:triage', '处置错误', '解决/静默/取消静默 issue 与发表评论', 'apps', 'write', 1),
  ('bugtracker:manage', '配置错误追踪', '查看项目 DSN 与接入配置（敏感信息）', 'apps', 'danger', 2),
  ('skills:read', '查看技能库', '浏览技能目录、详情、正文、文件并下载技能包', 'apps', 'read', 3),
  ('skills:manage', '治理技能库', '查看治理收件箱、使用记录与对等网络状态', 'apps', 'write', 4)
ON CONFLICT (slug) DO UPDATE SET
  name = EXCLUDED.name,
  description = EXCLUDED.description,
  group_key = EXCLUDED.group_key,
  risk = EXCLUDED.risk,
  sort_order = EXCLUDED.sort_order,
  updated_at = now();

-- +goose Down
DELETE FROM capability_definitions
WHERE slug IN (
  'bugtracker:read', 'bugtracker:triage', 'bugtracker:manage',
  'skills:read', 'skills:manage'
);
DELETE FROM capability_groups WHERE key = 'apps';
