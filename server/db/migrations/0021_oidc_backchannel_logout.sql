-- 0021_oidc_backchannel_logout.sql — OIDC Back-Channel Logout（change feat-hive-oidc-backchannel-logout）
--
-- 为 client 增加可选的 RP 登出通知 URI；仅允许 HTTPS，管理员通过 admin API 配置。
-- token 不落库，本列只保存目标地址。

-- +goose Up

ALTER TABLE oidc_clients
  ADD COLUMN backchannel_logout_uri text;

-- 浏览器会话 id（sessions.id，uuid 文本）随授权请求/刷新令牌保存，用于在
-- ID token 与 logout_token 之间传递 OIDC sid；未登录发起的请求为 NULL。
ALTER TABLE oidc_authorization_codes
  ADD COLUMN session_id text;

ALTER TABLE oidc_authorization_codes
  ADD CONSTRAINT oidc_auth_codes_session_id_format
  CHECK (session_id IS NULL OR session_id ~ '^[0-9a-fA-F-]{36}$');

ALTER TABLE oidc_refresh_tokens
  ADD COLUMN session_id text;

ALTER TABLE oidc_refresh_tokens
  ADD CONSTRAINT oidc_refresh_tokens_session_id_format
  CHECK (session_id IS NULL OR session_id ~ '^[0-9a-fA-F-]{36}$');

ALTER TABLE oidc_clients
  ADD CONSTRAINT oidc_clients_backchannel_logout_https
  CHECK (backchannel_logout_uri IS NULL OR backchannel_logout_uri ~ '^https://');

CREATE INDEX oidc_clients_backchannel_idx
  ON oidc_clients (client_id)
  WHERE backchannel_logout_uri IS NOT NULL;

-- +goose Down

DROP INDEX IF EXISTS oidc_clients_backchannel_idx;

ALTER TABLE oidc_clients
  DROP CONSTRAINT IF EXISTS oidc_clients_backchannel_logout_https;

ALTER TABLE oidc_authorization_codes
  DROP CONSTRAINT IF EXISTS oidc_auth_codes_session_id_format;
ALTER TABLE oidc_authorization_codes
  DROP COLUMN IF EXISTS session_id;

ALTER TABLE oidc_refresh_tokens
  DROP CONSTRAINT IF EXISTS oidc_refresh_tokens_session_id_format;
ALTER TABLE oidc_refresh_tokens
  DROP COLUMN IF EXISTS session_id;

ALTER TABLE oidc_clients
  DROP COLUMN IF EXISTS backchannel_logout_uri;
