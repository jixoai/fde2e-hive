-- 0005_endpoint_tcp_turn.sql — Wave 1b：TCP 隧道端口分配 + TURN 长凭证持久化
--
-- 归属：change hive-endpoint-unify（Wave 1b：P3/P4/P7/A5）。
--
-- 设计（openspec/changes/hive-endpoint-unify/design.md §3/§4/§5）：
--   * TCP 隧道由 frps 动态分配端口段（默认 20000–20999），active 集合内端口全库唯一；
--     端口只属于 tunnel+protocol=tcp 行，HTTP 行必须为空。
--   * TURN 凭证默认长期有效（username 内嵌 expiry=4102444800，即 2100-01-01），
--     turn_credentials 持久化 username/密码哈希/吊销/归属账号；每个账号同一时刻
--     最多一个未吊销凭证（吊销后下次签发生成新 username）。
--   * turn_credentials 保留旧短 TTL 兼容行（Wave 1b 之前/显式 TURN_TTL_SECONDS），
--     通过 expires_at 区分，不阻塞长凭证索引。
--   * turn_leases 继续承载 24h 签发计数（滥用观测），并发租约不再写入：并发上限由
--     dataplane 的 pion QuotaHandler 按活跃 allocation 执行。
--
-- 编号 0005：0006+ 留给并行 change（0009/0010 已占用，goose 只要求版本唯一）。

-- +goose Up

-- ---------------------------------------------------------------------------
-- TCP 隧道：frps remote_port
-- ---------------------------------------------------------------------------

ALTER TABLE endpoints
  ADD COLUMN remote_port integer
    CHECK (remote_port BETWEEN 1 AND 65535);

-- 只有 tunnel+tcp 行携带 remote_port；proxy 行与 tunnel-http 行必须为 NULL。
ALTER TABLE endpoints
  ADD CONSTRAINT endpoints_remote_port_matches_protocol
  CHECK ((mode = 'tunnel' AND protocol = 'tcp') = (remote_port IS NOT NULL));

-- active 集合（含未清扫的过期行，由创建前 ExpireAllStaleEndpoints 归一）内
-- remote_port 全库唯一；吊销/过期行不再占用端口。
CREATE UNIQUE INDEX endpoints_active_remote_port_uq ON endpoints (remote_port)
  WHERE remote_port IS NOT NULL AND status = 'active';

-- frps 插件按 remote_port 校验，给控制台按端口检索留索引。
CREATE INDEX endpoints_remote_port_idx ON endpoints (remote_port)
  WHERE remote_port IS NOT NULL;

-- ---------------------------------------------------------------------------
-- TURN 长凭证
-- ---------------------------------------------------------------------------

-- 密码只存 SHA-256 hex（username/HMAC 可重算，哈希用于签发事实核对与泄漏自查，
-- 不是认证密钥；认证由 TURN_SECRET + username 重算完成，库内永不见明文）。
ALTER TABLE turn_credentials
  ADD COLUMN password_hash text
    CHECK (password_hash IS NULL OR password_hash ~ '^[0-9a-f]{64}$');

-- 每个账号同一时刻最多一个未吊销凭证；吊销后签发新 username（唯一索引兜底）。
CREATE UNIQUE INDEX turn_credentials_active_account_uq
  ON turn_credentials (account_id)
  WHERE revoked_at IS NULL;

-- 有效凭证/吊销巡检（dataplane AuthHandler 与 watcher 热路径）。
CREATE INDEX turn_credentials_valid_idx
  ON turn_credentials (account_id, expires_at)
  WHERE revoked_at IS NULL;

-- +goose Down

DROP INDEX IF EXISTS turn_credentials_valid_idx;
DROP INDEX IF EXISTS turn_credentials_active_account_uq;
ALTER TABLE turn_credentials DROP COLUMN IF EXISTS password_hash;

DROP INDEX IF EXISTS endpoints_remote_port_idx;
DROP INDEX IF EXISTS endpoints_active_remote_port_uq;
ALTER TABLE endpoints DROP CONSTRAINT IF EXISTS endpoints_remote_port_matches_protocol;
ALTER TABLE endpoints DROP COLUMN IF EXISTS remote_port;
