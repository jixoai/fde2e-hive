-- 0003_tenant_domains.sql — 租户域名注册表（change tenant-domains-and-site-worker）
-- 归属：Hive 自建域表。价格永不入 schema（只做审计与计量事实）。
--
-- 唯一性语义：**active 集合内 fqdn 全库唯一**（部分唯一索引）；released 行保留历史，
-- 不参与唯一约束，冷却期由 released_at + DOMAIN_COOLDOWN_DAYS 推导（见 design §1.4）。

CREATE TABLE user_domains (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id      text NOT NULL,                         -- 归属账号（"user".id）
  service_slug text NOT NULL,                        -- 白名单内的服务名（shared 常量）
  fqdn         text NOT NULL,                        -- <service>-<username>.site.fde2e.com
  target_kind  text NOT NULL CHECK (target_kind IN ('channel','upstream')),
  target       text NOT NULL,                        -- http(s)://...
  status       text NOT NULL DEFAULT 'active' CHECK (status IN ('active','released')),
  created_by   text,                                 -- 操作者 user.id（自申请即本人）
  created_at   timestamptz NOT NULL DEFAULT now(),
  released_at  timestamptz,
  released_by  text,
  CHECK (status <> 'released' OR released_at IS NOT NULL)
);

-- 同一时刻一个 fqdn 只能有一个 active 域名（并发双申请由该索引兜底成 409）
CREATE UNIQUE INDEX user_domains_active_fqdn_uq ON user_domains (fqdn) WHERE status = 'active';
-- 同一用户同一 service 只能有一个 active 域名
CREATE UNIQUE INDEX user_domains_active_service_uq
  ON user_domains (user_id, service_slug) WHERE status = 'active';

CREATE INDEX user_domains_user_idx ON user_domains (user_id, created_at DESC);
-- 冷却查询：同一 fqdn 最近一次释放时间
CREATE INDEX user_domains_released_idx
  ON user_domains (fqdn, released_at DESC) WHERE status = 'released';

COMMENT ON TABLE user_domains IS
  '租户域名注册表（active 部分唯一；released 历史保留用于审计与冷却防抢注；无价格字段）';
