-- 0006_cli_auth_codes.sql — CLI 浏览器授权一次性 code（change hive-cli §5.3 路径 A）
--
-- 用途：`hive auth login` 浏览器授权回环流程的中间凭据。
--   1. CLI 生成 state + PKCE S256 challenge，打开网页 /cli/authorize?port&state&challenge&method=S256；
--   2. 用户在网页（已登录会话）批准 → 本表落一行（code 只存 sha256 哈希，明文仅回跳 URL 一次）；
--   3. CLI 回环端收到 code 后调 `POST /api/cli/token` 以 code+verifier 换长期 API 令牌
--      （PKCE 校验通过才创建；code 原子消费，重放即 401）。
--
-- 纪律（对齐 users/apikey 既有口径）：
--   - code 明文**不入库**（code_hash 主键；明文只在批准响应与回跳 URL 出现一次）；
--   - 无 FK（user 行缺失时按「授权码失效」收口，与 apikey.referenceId 同款）；
--   - consumed_at 一次性消费标记（UPDATE … WHERE consumed_at IS NULL 原子保证）；
--   - expires_at 短 TTL（5 分钟，CLI 侧等待默认 120s），过期行由签发路径机会性清理。
--
-- 与操作目录呼应：签发（会话）与换票（公开）共用 `POST /api/cli/token` 一个操作
-- （change hive-cli tasks A6 的「43 操作」口径：token + capabilities + tunnels show）。

CREATE TABLE cli_auth_codes (
  code_hash             text PRIMARY KEY,              -- sha256(code) 十六进制；明文不入库
  user_id               text NOT NULL,                 -- 批准授权的账号
  redirect_uri          text NOT NULL,                 -- 回跳地址（已校验：仅 127.0.0.1/localhost）
  state                 text NOT NULL,                 -- CSRF nonce（原样回跳）
  code_challenge        text NOT NULL,                 -- PKCE S256 challenge
  code_challenge_method text NOT NULL DEFAULT 'S256'
                        CHECK (code_challenge_method = 'S256'),
  device_name           text,                          -- 设备展示名（网页/CLI 可选上报，≤64）
  scopes                text[] NOT NULL,               -- 签发令牌的 scope 白名单快照
  expires_at            timestamptz NOT NULL,
  consumed_at           timestamptz,                   -- 一次性消费标记
  created_at            timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX cli_auth_codes_user_idx ON cli_auth_codes (user_id, created_at DESC);
CREATE INDEX cli_auth_codes_expiry_idx ON cli_auth_codes (expires_at);
