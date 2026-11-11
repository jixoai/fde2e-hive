-- 0009_cli_auth_codes.sql — CLI 浏览器授权一次性 code（change hive-go-rewrite，切片 D）
--
-- 归属：安全与运维切片（/api/cli/token 双模式）。基线 0001 按「控制台 + API」领域建表时
-- 遗漏了 Node `0006_cli_auth_codes.sql` 的这张中间凭据表；本文件把它补回 Go 基线，语义与
-- Node 版一致，仅按 Go 基线纪律调整：
--   * account_id 直接引用 accounts(id)（Node 无 FK；greenfield 下更强的引用完整性更好），
--     ON DELETE CASCADE —— 账号删除时未消费的授权码立即失效；
--   * 明文 code **绝不入库**：主键是 sha256(code) 的十六进制（CHECK 把误存明文挡在库层）；
--   * 一次性：consumed_at 由 `UPDATE … WHERE consumed_at IS NULL` 原子裁决；
--   * 短 TTL（默认 10 分钟），过期行由签发路径机会性清理。
--
-- 编号 0009 而非 0004：I 阶段多个处理器切片并行开发，留出 0004–0008 给其它切片的
-- 增量 schema；goose 只要求版本升序，空号合法。集成代理如需重排编号，可无损改名。

-- +goose Up
CREATE TABLE cli_auth_codes (
  code_hash             text PRIMARY KEY CHECK (code_hash ~ '^[0-9a-f]{64}$'),
  account_id            uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  redirect_uri          text NOT NULL,
  state                 text NOT NULL,
  code_challenge        text NOT NULL,
  code_challenge_method text NOT NULL DEFAULT 'S256'
                        CHECK (code_challenge_method = 'S256'),
  device_name           text,
  scopes                text[] NOT NULL CHECK (cardinality(scopes) >= 1),
  expires_at            timestamptz NOT NULL,
  consumed_at           timestamptz,
  created_at            timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX cli_auth_codes_account_idx ON cli_auth_codes (account_id, created_at DESC);
CREATE INDEX cli_auth_codes_expiry_idx ON cli_auth_codes (expires_at);

-- +goose Down
DROP TABLE IF EXISTS cli_auth_codes;
