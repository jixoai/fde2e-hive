-- 0004_endpoints.sql — 统一接入点（endpoints）取代 domains + tunnels
--
-- 归属：change hive-endpoint-unify（Wave 1，schema/API/site 网关）。
--
-- 设计（openspec/changes/hive-endpoint-unify/design.md §1）：
--   * 一个资源同时表达「代理转发（proxy）」与「隧道接入（tunnel）」；
--   * 带宽是唯一硬限制：账号带宽池（accounts.bandwidth_kbps，默认 20 Mbps）
--     由 active endpoints 与本账号 TURN 预留（accounts.turn_bandwidth_kbps）瓜分；
--   * 过期默认不过期：expires_at NULL = 永久；状态只存 active|revoked|expired，
--     数据面按 `expires_at` 派生行判断（不依赖后台任务）；
--   * 凭据只存哈希：endpoints.token_hash = sha256 hex（隧道令牌明文仅响应一次）；
--   * 自定义请求头只存 AES-256-GCM 密文（密钥由 AUTH_SECRET 经 HKDF 派生），
--     API 只回显 header 名。
--
-- 破坏性：domains / tunnels 直接删除（生产刚切 Go，Owner 已授权数据可丢）。
-- turn_credentials 本波只建表（TURN 签发/吊销接线属 Wave 1b），旧 turn_leases
-- 保留给现有 TURN 配额逻辑，待 1b 切换后删除。
--
-- 编号 0004：0005 预留给其它并行 change；0009/0010 已占用（goose 只要求版本唯一）。

-- +goose Up

-- ---------------------------------------------------------------------------
-- 账号带宽池
-- ---------------------------------------------------------------------------

ALTER TABLE accounts
  ADD COLUMN bandwidth_kbps integer NOT NULL DEFAULT 20000
    CHECK (bandwidth_kbps BETWEEN 0 AND 10000000),
  ADD COLUMN turn_bandwidth_kbps integer NOT NULL DEFAULT 2000
    CHECK (turn_bandwidth_kbps BETWEEN 0 AND 10000000);

-- ---------------------------------------------------------------------------
-- 接入点
-- ---------------------------------------------------------------------------

CREATE TABLE endpoints (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id         uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  -- 公网 DNS label（v1 只支持 <label>.<FRPS_SUBDOMAIN_HOST>；自有域名 v2）。
  label              text NOT NULL
                     CHECK (label ~ '^[a-z0-9][a-z0-9-]{1,30}$'),
  fqdn               text NOT NULL,
  mode               text NOT NULL CHECK (mode IN ('proxy', 'tunnel')),
  protocol           text NOT NULL DEFAULT 'http'
                     CHECK (protocol IN ('http', 'https', 'tcp')),
  -- proxy 模式：公网 http(s) URL（可含 path；禁 query/fragment，应用层校验）。
  target_url         text,
  upstream_path_mode text NOT NULL DEFAULT 'prefix'
                     CHECK (upstream_path_mode IN ('prefix', 'strip')),
  -- tunnel 模式：客户端本地服务地址（frpc 侧 dial）。
  target_host        text,
  target_port        integer CHECK (target_port BETWEEN 1 AND 65535),
  -- 隧道令牌只存 sha256 hex；明文只在创建/轮换响应出现一次。
  token_hash         text CHECK (token_hash ~ '^[0-9a-f]{64}$'),
  bandwidth_kbps     integer NOT NULL DEFAULT 4000
                     CHECK (bandwidth_kbps BETWEEN 100 AND 10000000),
  -- NULL = 永不过期（产品默认）。
  expires_at         timestamptz,
  status             text NOT NULL DEFAULT 'active'
                     CHECK (status IN ('active', 'revoked', 'expired')),
  created_at         timestamptz NOT NULL DEFAULT now(),
  revoked_at         timestamptz,
  last_seen_at       timestamptz,
  CONSTRAINT endpoints_fqdn_lower CHECK (fqdn = lower(fqdn)),
  CONSTRAINT endpoints_revoked_at_matches_status
    CHECK ((status = 'revoked') = (revoked_at IS NOT NULL)),
  -- proxy 行不得携带隧道字段；tunnel 行必须有完整目标与令牌。
  CONSTRAINT endpoints_proxy_fields CHECK (mode <> 'proxy' OR (
    target_url IS NOT NULL
    AND target_host IS NULL
    AND target_port IS NULL
    AND token_hash IS NULL
    AND protocol IN ('http', 'https')
  )),
  CONSTRAINT endpoints_tunnel_fields CHECK (mode <> 'tunnel' OR (
    target_url IS NULL
    AND target_host IS NOT NULL
    AND target_port IS NOT NULL
    AND token_hash IS NOT NULL
  ))
);

-- active 集合内 fqdn 全库唯一（并发双申请兜底成 409）。
CREATE UNIQUE INDEX endpoints_active_fqdn_uq ON endpoints (fqdn)
  WHERE status = 'active';
-- 同一账号同一 label 同时只能有一个 active 接入点。
CREATE UNIQUE INDEX endpoints_active_account_label_uq ON endpoints (account_id, label)
  WHERE status = 'active';
-- 令牌按哈希查找/去重（proxy 行无令牌）。
CREATE UNIQUE INDEX endpoints_token_hash_uq ON endpoints (token_hash)
  WHERE token_hash IS NOT NULL;
-- 控制台列表：按账号 + 状态 + 创建时间倒序。
CREATE INDEX endpoints_account_status_idx ON endpoints (account_id, status, created_at DESC);
-- 控制台列表按 mode 过滤。
CREATE INDEX endpoints_account_mode_idx ON endpoints (account_id, mode, created_at DESC);
-- active 集合按 fqdn 解析（site 网关热路径）。
CREATE INDEX endpoints_active_fqdn_idx ON endpoints (fqdn)
  WHERE status = 'active';
-- 到期清扫（只扫仍 active 的有限期行）。
CREATE INDEX endpoints_expiry_idx ON endpoints (expires_at)
  WHERE status = 'active' AND expires_at IS NOT NULL;

-- ---------------------------------------------------------------------------
-- 自定义请求头（值加密；API 只回显 name）
-- ---------------------------------------------------------------------------

CREATE TABLE endpoint_headers (
  endpoint_id uuid NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
  -- 小写归一；RFC 7230 token 的保守子集（字母/数字/连字符），杜绝 CRLF/注入字形。
  name        text NOT NULL
              CHECK (name = lower(name) AND name ~ '^[a-z0-9][a-z0-9-]{0,63}$'),
  -- AES-256-GCM：nonce(12) || ciphertext || tag(16)，应用层封装，库内永不见明文。
  value_enc   bytea NOT NULL CHECK (octet_length(value_enc) >= 28),
  created_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (endpoint_id, name)
);

-- ---------------------------------------------------------------------------
-- TURN 凭证（Wave 1 只建表；签发/吊销逻辑在 Wave 1b 接线）
-- ---------------------------------------------------------------------------

CREATE TABLE turn_credentials (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  username   text NOT NULL CHECK (char_length(username) BETWEEN 1 AND 128),
  revoked_at timestamptz,
  expires_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX turn_credentials_username_uq ON turn_credentials (username);
CREATE INDEX turn_credentials_account_idx ON turn_credentials (account_id, created_at DESC);

-- ---------------------------------------------------------------------------
-- 能力目录：接入点 scope（旧 domains/tunnels 定义保留给历史审计可读）
-- ---------------------------------------------------------------------------

INSERT INTO capability_groups (key, name, sort_order) VALUES
  ('endpoints', '接入点', 9);

INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order) VALUES
  ('endpoints:read', '查看接入点', '读取接入点列表、详情与带宽分配', 'endpoints', 'read', 0),
  ('endpoints:write', '管理接入点', '创建/修改/停用接入点、轮换令牌与调整带宽', 'endpoints', 'write', 1),
  ('endpoints:release', '释放接入点', '释放接入点的公网地址与凭据，操作不可恢复', 'endpoints', 'danger', 2)
ON CONFLICT (slug) DO NOTHING;

-- ---------------------------------------------------------------------------
-- 移除旧模型（greenfield 破坏性更新；turn_leases 留给 Wave 1b）
-- ---------------------------------------------------------------------------

DROP TABLE IF EXISTS tunnels;
DROP TABLE IF EXISTS domains;

-- +goose Down

-- 恢复 domains / tunnels（0001 基线 + 0002 target 列），供本地回滚演练使用。
-- 生产回滚窗口内不得接受新的 endpoint 写入（见 design §8.5）。

DELETE FROM capability_definitions WHERE slug IN
  ('endpoints:read', 'endpoints:write', 'endpoints:release');
DELETE FROM capability_groups WHERE key = 'endpoints';

DROP TABLE IF EXISTS turn_credentials;
DROP TABLE IF EXISTS endpoint_headers;
DROP TABLE IF EXISTS endpoints;

ALTER TABLE accounts
  DROP COLUMN turn_bandwidth_kbps,
  DROP COLUMN bandwidth_kbps;

CREATE TABLE domains (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id     uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  kind           text NOT NULL CHECK (kind IN ('channel', 'upstream')),
  service_slug   text NOT NULL CHECK (service_slug ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
  fqdn           text NOT NULL,
  status         text NOT NULL DEFAULT 'active'
                 CHECK (status IN ('active', 'released')),
  cooldown_until timestamptz,
  created_at     timestamptz NOT NULL DEFAULT now(),
  released_at    timestamptz,
  released_by    uuid REFERENCES accounts(id) ON DELETE SET NULL,
  target         text,
  CONSTRAINT domains_fqdn_lower CHECK (fqdn = lower(fqdn)),
  CONSTRAINT domains_released_at_matches_status
    CHECK ((status = 'released') = (released_at IS NOT NULL)),
  CONSTRAINT domains_target_matches_kind
    CHECK ((kind = 'upstream') = (target IS NOT NULL))
);

CREATE UNIQUE INDEX domains_active_fqdn_uq ON domains (fqdn) WHERE status = 'active';
CREATE UNIQUE INDEX domains_active_service_uq ON domains (account_id, service_slug)
  WHERE status = 'active';
CREATE INDEX domains_account_created_idx ON domains (account_id, created_at DESC);
CREATE INDEX domains_fqdn_cooldown_idx ON domains (fqdn, cooldown_until DESC)
  WHERE status = 'released';

CREATE TABLE tunnels (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id   uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name         text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 32),
  subdomain    text NOT NULL CHECK (subdomain ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
  token_hash   text NOT NULL CHECK (token_hash ~ '^[0-9a-f]{64}$'),
  target_host  text NOT NULL CHECK (char_length(target_host) BETWEEN 1 AND 255),
  target_port  integer NOT NULL CHECK (target_port BETWEEN 1 AND 65535),
  status       text NOT NULL DEFAULT 'active'
               CHECK (status IN ('active', 'revoked', 'expired')),
  expires_at   timestamptz NOT NULL,
  last_seen_at timestamptz,
  created_at   timestamptz NOT NULL DEFAULT now(),
  revoked_at   timestamptz,
  CONSTRAINT tunnels_revoked_at_matches_status
    CHECK ((status = 'revoked') = (revoked_at IS NOT NULL))
);

CREATE UNIQUE INDEX tunnels_token_hash_uq ON tunnels (token_hash);
CREATE UNIQUE INDEX tunnels_active_subdomain_uq ON tunnels (subdomain) WHERE status = 'active';
CREATE UNIQUE INDEX tunnels_active_account_name_uq ON tunnels (account_id, name)
  WHERE status = 'active';
CREATE INDEX tunnels_account_status_idx ON tunnels (account_id, status, created_at DESC);
CREATE INDEX tunnels_expiry_idx ON tunnels (expires_at) WHERE status = 'active';
