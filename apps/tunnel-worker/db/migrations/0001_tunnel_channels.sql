-- 0001_tunnel_channels.sql — tunnel.worker 通道注册表（change tunnel-worker-service）
-- 说明：tunnel_channels 是通道生命周期的唯一事实源；token_hash 只存 SHA-256，
-- 明文只在创建响应返回一次。本表不使用价格/套餐字段（永久纪律）。
-- tunnel_events 为 append-only 审计（route/配额/plugin 拒绝都落这里）。
-- 迁移记录表：tunnel_schema_migrations（与 hive/site.worker 同库共存不冲突）。

CREATE TABLE tunnel_channels (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id      text NOT NULL,                         -- hive "user".id
  username     text NOT NULL,                         -- 冗余：fqdn/subdomain 可复算
  slug         text NOT NULL,                         -- shared 白名单 service slug
  subdomain    text NOT NULL,                         -- <slug>-<username>（frps subdomain）
  proxy_name   text NOT NULL,                         -- tunnel-<id>（frps proxy 名）
  fqdn         text NOT NULL,                         -- <slug>-<username>.site.fde2e.com
  token_hash   text NOT NULL,                         -- sha256(通道令牌) hex
  target_host  text NOT NULL,                         -- 用户本地服务 host
  target_port  integer NOT NULL CHECK (target_port BETWEEN 1 AND 65535),
  status       text NOT NULL DEFAULT 'active'
               CHECK (status IN ('active','revoked','expired')),
  expires_at   timestamptz NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  revoked_at   timestamptz,
  revoked_by   text,
  CHECK (status <> 'revoked' OR revoked_at IS NOT NULL)
);

-- 同一时刻同一 fqdn / 同一用户同一 service 只能有一个 active 通道
CREATE UNIQUE INDEX tunnel_channels_active_fqdn_uq
  ON tunnel_channels (fqdn) WHERE status = 'active';
CREATE UNIQUE INDEX tunnel_channels_active_user_slug_uq
  ON tunnel_channels (user_id, slug) WHERE status = 'active';

CREATE INDEX tunnel_channels_user_idx ON tunnel_channels (user_id, created_at DESC);
CREATE INDEX tunnel_channels_expiry_idx
  ON tunnel_channels (expires_at) WHERE status = 'active';

CREATE TABLE tunnel_events (                         -- append-only 审计；无价格字段
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  channel_id uuid,
  user_id    text,
  type       text NOT NULL,                          -- tunnel.channel.create/revoke/expire/reject | tunnel.plugin.reject
  meta       jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX tunnel_events_channel_idx ON tunnel_events (channel_id, created_at DESC);
CREATE INDEX tunnel_events_type_idx ON tunnel_events (type, created_at DESC);

COMMENT ON TABLE tunnel_channels IS
  '通道注册表（token_hash 只存 SHA-256；无价格字段；active 部分唯一）';
COMMENT ON TABLE tunnel_events IS
  '通道/插件审计（append-only；meta 不含令牌明文；无价格字段）';
