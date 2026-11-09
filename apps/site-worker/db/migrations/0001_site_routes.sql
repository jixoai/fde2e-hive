-- 0001_site_routes.sql — site.worker 路由注册表（change tenant-domains-and-site-worker）
-- 说明：site_routes 是 hive user_domains 的派生态（由 hive 同步驱动，可重建）；
-- 本表不使用价格/套餐字段。site_schema_migrations 为本站独立的迁移记录表，
-- 与 hive 共享同一数据库时互不冲突。

CREATE TABLE site_routes (
  host        text PRIMARY KEY,                      -- 规范化小写 fqdn（<service>-<username>.site.fde2e.com）
  target_kind text NOT NULL CHECK (target_kind IN ('channel','upstream')),
  target      text NOT NULL,                         -- http(s)://...
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active','revoked')),
  version     bigint NOT NULL DEFAULT 1,             -- 每次内容变更 +1（网关回传版本便于排障）
  domain_id   uuid,                                  -- hive user_domains.id（不建跨库外键）
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  revoked_at  timestamptz,
  CHECK (status <> 'revoked' OR revoked_at IS NOT NULL)
);

CREATE INDEX site_routes_status_idx ON site_routes (status, updated_at DESC);
CREATE INDEX site_routes_domain_idx ON site_routes (domain_id);

CREATE TABLE site_route_events (                     -- 路由管理/网关错误审计（append-only）
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  host       text,
  type       text NOT NULL,                          -- route.create|route.update|route.revoke|route.conflict|gateway.404|gateway.502|gateway.504
  meta       jsonb NOT NULL DEFAULT '{}',
  ip         inet,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX site_route_events_type_time_idx ON site_route_events (type, created_at DESC);
CREATE INDEX site_route_events_host_time_idx ON site_route_events (host, created_at DESC);

COMMENT ON TABLE site_routes IS '站点路由注册表（hive 域名同步的派生态；无价格字段）';
