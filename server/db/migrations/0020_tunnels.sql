-- 0020_tunnels.sql — 接入点（endpoints）统一改名为隧道（tunnels）
--
-- 归属：change feat-hive-cli-tunnel（Owner 2026-12-02 产品裁决：接入点→隧道，
-- 参考 Cloudflare Tunnel 命名；Hive 未正式发布，Alpha 零兼容，不做旧名兼容层）。
--
-- 表名选择（design.md §2）：`endpoints` → `tunnel_endpoints`，刻意**不复用** `tunnels`：
--   * `tunnels` 是 0001 baseline 的 legacy「内网穿透通道」表名（0004 已删除，Down 段与
--     migrate_test 都断言它必须不存在）；复用会让「legacy 已删除」门禁失去判别力，
--     并让旧备份/旧审计引用产生歧义。
--   * `tunnel_endpoints` 既贴合新词又与历史名可区分；首行仍 DROP legacy 名做幂等保险。
--
-- 同时完成：
--   * endpoint_headers → tunnel_endpoint_headers（列 endpoint_id → tunnel_id）；
--   * 索引/约束前缀 `endpoints_*` → `tunnel_endpoints_*`；
--   * 能力目录：legacy 通道能力 `tunnels:revoke` 与 `endpoints:*` 清退；`tunnels` 组接管
--     （tunnels:read/write/release，与旧 endpoints 三项逐一对应）；
--   * 历史审计换词：endpoint.* → tunnel.*、target_kind=endpoint → tunnel。
--
-- 编号 0020（0019 已被并行 change 占用；goose 只要求版本唯一）。

-- +goose Up

-- ---------------------------------------------------------------------------
-- 0) legacy 名冲突保险（幂等：正常情况下 0004 已删除）
-- ---------------------------------------------------------------------------

DROP TABLE IF EXISTS tunnels;

-- ---------------------------------------------------------------------------
-- 1) 表与列改名
-- ---------------------------------------------------------------------------

ALTER TABLE endpoints RENAME TO tunnel_endpoints;

ALTER TABLE endpoint_headers RENAME TO tunnel_endpoint_headers;
ALTER TABLE tunnel_endpoint_headers RENAME COLUMN endpoint_id TO tunnel_id;

-- ---------------------------------------------------------------------------
-- 2) 索引 / 约束改名（同名可读；用目录循环避免写死不存在的约束）
-- ---------------------------------------------------------------------------

-- +goose StatementBegin
DO $$
DECLARE
  rec record;
BEGIN
  -- 独立索引（CREATE INDEX 产物）保留原名，逐个改前缀。
  FOR rec IN
    SELECT c.relname
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = current_schema()
      AND c.relkind = 'i'
      AND c.relname LIKE 'endpoints@_%' ESCAPE '@'
  LOOP
    EXECUTE format('ALTER INDEX %I RENAME TO %I',
      rec.relname, 'tunnel_endpoints' || substr(rec.relname, length('endpoints') + 1));
  END LOOP;

  FOR rec IN
    SELECT c.relname
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = current_schema()
      AND c.relkind = 'i'
      AND c.relname LIKE 'endpoint_headers@_%' ESCAPE '@'
  LOOP
    EXECUTE format('ALTER INDEX %I RENAME TO %I',
      rec.relname, 'tunnel_endpoint_headers' || substr(rec.relname, length('endpoint_headers') + 1));
  END LOOP;

  -- 表约束（CHECK / 外键 / 主键）前缀。
  FOR rec IN
    SELECT con.conname
    FROM pg_constraint con
    WHERE con.conrelid = 'tunnel_endpoints'::regclass
      AND con.conname LIKE 'endpoints@_%' ESCAPE '@'
  LOOP
    EXECUTE format('ALTER TABLE tunnel_endpoints RENAME CONSTRAINT %I TO %I',
      rec.conname, 'tunnel_endpoints' || substr(rec.conname, length('endpoints') + 1));
  END LOOP;

  FOR rec IN
    SELECT con.conname
    FROM pg_constraint con
    WHERE con.conrelid = 'tunnel_endpoint_headers'::regclass
      AND con.conname LIKE 'endpoint_headers@_%' ESCAPE '@'
  LOOP
    EXECUTE format('ALTER TABLE tunnel_endpoint_headers RENAME CONSTRAINT %I TO %I',
      rec.conname, 'tunnel_endpoint_headers' || substr(rec.conname, length('endpoint_headers') + 1));
  END LOOP;
END $$;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- 3) 能力目录：清退旧词，接管新词
-- ---------------------------------------------------------------------------
-- capability_grants 与 invite_registrations.grant_slugs 都引用 capability_definitions(slug)；
-- 先迁移引用再删除定义，避免 RESTRICT 外键失败。

-- 3a) 组先存在（capability_definitions.group_key 有外键）。
--     `tunnels` 组在 0003 以「通道」名存在；此处改名接管，排序沿用 1。
INSERT INTO capability_groups (key, name, sort_order) VALUES ('tunnels', '隧道', 1)
ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name, sort_order = EXCLUDED.sort_order;

-- 3b) `tunnels:read` / `tunnels:write` 与旧通道同名：就地改写语义与组，
--     `tunnels:revoke`（旧「吊销通道」）迁移到 `tunnels:release` 后删除。
INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order)
VALUES
  ('tunnels:read', '查看隧道', '读取隧道列表、详情、连接配置与带宽分配', 'tunnels', 'read', 0),
  ('tunnels:write', '管理隧道', '创建/修改隧道、轮换令牌与调整带宽分配', 'tunnels', 'write', 1),
  ('tunnels:release', '释放隧道', '停用并释放隧道的公网地址与凭据，操作不可恢复', 'tunnels', 'danger', 2)
ON CONFLICT (slug) DO UPDATE SET
  name = EXCLUDED.name,
  description = EXCLUDED.description,
  group_key = EXCLUDED.group_key,
  risk = EXCLUDED.risk,
  sort_order = EXCLUDED.sort_order,
  updated_at = now();

-- 3c) 旧通道授权：tunnels:revoke → tunnels:release（同账号已存在目标时保留已有行）。
INSERT INTO capability_grants (account_id, capability_slug, source, expires_at, granted_by, created_at)
SELECT g.account_id, 'tunnels:release', g.source, g.expires_at, g.granted_by, g.created_at
FROM capability_grants g
WHERE g.capability_slug = 'tunnels:revoke'
ON CONFLICT (account_id, capability_slug) DO NOTHING;

DELETE FROM capability_grants WHERE capability_slug = 'tunnels:revoke';
DELETE FROM capability_definitions WHERE slug = 'tunnels:revoke';

-- 3d) 旧 endpoints 三项 → 新 tunnels 三项（逐一对应）。
INSERT INTO capability_grants (account_id, capability_slug, source, expires_at, granted_by, created_at)
SELECT g.account_id,
       CASE g.capability_slug
         WHEN 'endpoints:read' THEN 'tunnels:read'
         WHEN 'endpoints:write' THEN 'tunnels:write'
         WHEN 'endpoints:release' THEN 'tunnels:release'
       END,
       g.source, g.expires_at, g.granted_by, g.created_at
FROM capability_grants g
WHERE g.capability_slug IN ('endpoints:read', 'endpoints:write', 'endpoints:release')
ON CONFLICT (account_id, capability_slug) DO NOTHING;

DELETE FROM capability_grants
WHERE capability_slug IN ('endpoints:read', 'endpoints:write', 'endpoints:release');

DELETE FROM capability_definitions
WHERE slug IN ('endpoints:read', 'endpoints:write', 'endpoints:release');

-- 3e) API 令牌作用域数组换词：`api_tokens.scopes` 存 scope 快照，白名单从 endpoints:* 改为
--     tunnels:*；旧令牌不迁移就会在 requireScope 处 403（Alpha 零兼容允许重建令牌，但
--     同一账号的既有令牌不该因改名而失效）。
UPDATE api_tokens
SET scopes = sub.rebuilt
FROM (
  SELECT k.id,
         array_agg(
           CASE scope
             WHEN 'endpoints:read' THEN 'tunnels:read'
             WHEN 'endpoints:write' THEN 'tunnels:write'
             ELSE scope
           END
           ORDER BY ordinality
         ) AS rebuilt
  FROM api_tokens k,
       unnest(k.scopes) WITH ORDINALITY AS t(scope, ordinality)
  WHERE k.scopes && ARRAY['endpoints:read', 'endpoints:write']::text[]
  GROUP BY k.id
) sub
WHERE api_tokens.id = sub.id;

-- 3f) 邀请预置能力数组换词（无外键，按 slug 映射重建数组，保持顺序）。
UPDATE invite_registrations
SET grant_slugs = sub.rebuilt
FROM (
  SELECT i.id,
         array_agg(
           CASE slug
             WHEN 'endpoints:read' THEN 'tunnels:read'
             WHEN 'endpoints:write' THEN 'tunnels:write'
             WHEN 'endpoints:release' THEN 'tunnels:release'
             WHEN 'tunnels:revoke' THEN 'tunnels:release'
             ELSE slug
           END
           ORDER BY ordinality
         ) AS rebuilt
  FROM invite_registrations i,
       unnest(i.grant_slugs) WITH ORDINALITY AS t(slug, ordinality)
  WHERE i.grant_slugs && ARRAY[
    'endpoints:read', 'endpoints:write', 'endpoints:release', 'tunnels:revoke'
  ]::text[]
  GROUP BY i.id
) sub
WHERE invite_registrations.id = sub.id;

-- 3g) 旧 endpoints 组清退（定义已全部删除）。
DELETE FROM capability_groups WHERE key = 'endpoints';

-- ---------------------------------------------------------------------------
-- 4) 历史审计换词
-- ---------------------------------------------------------------------------

UPDATE audit_events
SET event_type = replace(event_type, 'endpoint.', 'tunnel.')
WHERE event_type LIKE 'endpoint.%';

UPDATE audit_events
SET target_kind = 'tunnel'
WHERE target_kind = 'endpoint';

-- +goose Down

-- ---------------------------------------------------------------------------
-- 逆向：能力目录与审计先回滚，再改回表/索引名。
-- Down 只用于本地 reset；生产回滚以部署前 pg_dump 为准。能力授权数组经过
-- 多代同名 slug（tunnels:read/write 曾是 legacy 通道）合并后无法区分来源，
-- 因此升级/回滚都不保证逐行精确；审计则只回滚本迁移已知的 endpoint 事件类型，
-- 不会误改 legacy tunnel.* 事件。
-- ---------------------------------------------------------------------------

-- 审计换回 endpoint.* / endpoint：仅限本迁移 Up 会改写的 7 类事件。
UPDATE audit_events
SET event_type = replace(event_type, 'tunnel.', 'endpoint.'),
    target_kind = CASE WHEN target_kind = 'tunnel' THEN 'endpoint' ELSE target_kind END
WHERE event_type IN (
  'tunnel.create', 'tunnel.update', 'tunnel.revoke', 'tunnel.release',
  'tunnel.token.rotate', 'tunnel.credentials.reveal', 'tunnel.bandwidth.update'
);

-- 能力目录：恢复 endpoints 组与三项；tunnels 组回到 0003 的「通道」语义。
INSERT INTO capability_groups (key, name, sort_order) VALUES ('endpoints', '接入点', 9)
ON CONFLICT (key) DO UPDATE SET name = EXCLUDED.name, sort_order = EXCLUDED.sort_order;

INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order)
VALUES
  ('endpoints:read', '查看接入点', '读取接入点列表、详情与带宽分配', 'endpoints', 'read', 0),
  ('endpoints:write', '管理接入点', '创建/修改/停用接入点、轮换令牌与调整带宽', 'endpoints', 'write', 1),
  ('endpoints:release', '释放接入点', '释放接入点的公网地址与凭据，操作不可恢复', 'endpoints', 'danger', 2),
  ('tunnels:read', '查看通道', '查看隧道状态、连接与流量统计', 'tunnels', 'read', 3),
  ('tunnels:write', '管理通道', '创建隧道、修改路由与鉴权配置', 'tunnels', 'write', 4),
  ('tunnels:revoke', '吊销通道', '立即断开连接并吊销隧道凭据', 'tunnels', 'danger', 5)
ON CONFLICT (slug) DO UPDATE SET
  name = EXCLUDED.name,
  description = EXCLUDED.description,
  group_key = EXCLUDED.group_key,
  risk = EXCLUDED.risk,
  sort_order = EXCLUDED.sort_order,
  updated_at = now();

-- 授权回迁：Up 把 endpoints:* 搬到了 tunnels:*，Down 搬回（先复制再删，避免丢授权）。
-- 注意：Up 已把旧通道时代同名 slug（tunnels:read/write）的语义接管，Down 无法区分
-- 一条 tunnels:read 原本来自哪一代；这里统一迁回 endpoints:read，历史通道授权语义
-- 只保留定义（0003 目录）供可读，不回填授权行。
INSERT INTO capability_grants (account_id, capability_slug, source, expires_at, granted_by, created_at)
SELECT g.account_id,
       CASE g.capability_slug
         WHEN 'tunnels:read' THEN 'endpoints:read'
         WHEN 'tunnels:write' THEN 'endpoints:write'
         WHEN 'tunnels:release' THEN 'endpoints:release'
       END,
       g.source, g.expires_at, g.granted_by, g.created_at
FROM capability_grants g
WHERE g.capability_slug IN ('tunnels:read', 'tunnels:write', 'tunnels:release')
ON CONFLICT (account_id, capability_slug) DO NOTHING;

DELETE FROM capability_grants
WHERE capability_slug IN ('tunnels:read', 'tunnels:write', 'tunnels:release');

DELETE FROM capability_definitions WHERE slug = 'tunnels:release';

-- 表格内容回滚：令牌 scope 快照与邀请预置能力数组。
UPDATE api_tokens
SET scopes = sub.rebuilt
FROM (
  SELECT k.id,
         array_agg(
           CASE scope
             WHEN 'tunnels:read' THEN 'endpoints:read'
             WHEN 'tunnels:write' THEN 'endpoints:write'
             ELSE scope
           END
           ORDER BY ordinality
         ) AS rebuilt
  FROM api_tokens k,
       unnest(k.scopes) WITH ORDINALITY AS t(scope, ordinality)
  WHERE k.scopes && ARRAY['tunnels:read', 'tunnels:write']::text[]
  GROUP BY k.id
) sub
WHERE api_tokens.id = sub.id;

UPDATE invite_registrations
SET grant_slugs = sub.rebuilt
FROM (
  SELECT i.id,
         array_agg(
           CASE slug
             WHEN 'tunnels:read' THEN 'endpoints:read'
             WHEN 'tunnels:write' THEN 'endpoints:write'
             WHEN 'tunnels:release' THEN 'endpoints:release'
             ELSE slug
           END
           ORDER BY ordinality
         ) AS rebuilt
  FROM invite_registrations i,
       unnest(i.grant_slugs) WITH ORDINALITY AS t(slug, ordinality)
  WHERE i.grant_slugs && ARRAY['tunnels:read', 'tunnels:write', 'tunnels:release']::text[]
  GROUP BY i.id
) sub
WHERE invite_registrations.id = sub.id;

DELETE FROM capability_groups WHERE key = 'endpoints' AND NOT EXISTS (
  SELECT 1 FROM capability_definitions d WHERE d.group_key = 'endpoints'
);

-- 表与列名回滚。
ALTER TABLE tunnel_endpoint_headers RENAME COLUMN tunnel_id TO endpoint_id;
ALTER TABLE tunnel_endpoint_headers RENAME TO endpoint_headers;
ALTER TABLE tunnel_endpoints RENAME TO endpoints;

-- +goose StatementBegin
DO $$
DECLARE
  rec record;
BEGIN
  FOR rec IN
    SELECT c.relname
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = current_schema()
      AND c.relkind = 'i'
      AND c.relname LIKE 'tunnel_endpoints@_%' ESCAPE '@'
  LOOP
    EXECUTE format('ALTER INDEX %I RENAME TO %I',
      rec.relname, 'endpoints' || substr(rec.relname, length('tunnel_endpoints') + 1));
  END LOOP;

  FOR rec IN
    SELECT c.relname
    FROM pg_class c
    JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = current_schema()
      AND c.relkind = 'i'
      AND c.relname LIKE 'tunnel_endpoint_headers@_%' ESCAPE '@'
  LOOP
    EXECUTE format('ALTER INDEX %I RENAME TO %I',
      rec.relname, 'endpoint_headers' || substr(rec.relname, length('tunnel_endpoint_headers') + 1));
  END LOOP;

  FOR rec IN
    SELECT con.conname
    FROM pg_constraint con
    WHERE con.conrelid = 'endpoints'::regclass
      AND con.conname LIKE 'tunnel_endpoints@_%' ESCAPE '@'
  LOOP
    EXECUTE format('ALTER TABLE endpoints RENAME CONSTRAINT %I TO %I',
      rec.conname, 'endpoints' || substr(rec.conname, length('tunnel_endpoints') + 1));
  END LOOP;

  FOR rec IN
    SELECT con.conname
    FROM pg_constraint con
    WHERE con.conrelid = 'endpoint_headers'::regclass
      AND con.conname LIKE 'tunnel_endpoint_headers@_%' ESCAPE '@'
  LOOP
    EXECUTE format('ALTER TABLE endpoint_headers RENAME CONSTRAINT %I TO %I',
      rec.conname, 'endpoint_headers' || substr(rec.conname, length('tunnel_endpoint_headers') + 1));
  END LOOP;
END $$;
-- +goose StatementEnd
