-- 0018_oidc_provider.sql — Hive 标准 OIDC Provider（change feat-hive-oidc-provider）
--
-- 归属：change feat-hive-oidc-provider。
--   * oidc_clients：管理员注册的 OAuth/OIDC 客户端（public/confidential、精确 redirect、
--     post-logout redirect、允许的 scopes、PKCE 要求、secret 哈希、停用开关）。
--   * oidc_authorization_codes：授权请求 + 授权码一体表（一行先承载 pending 授权请求，
--     consent 通过后写入单次 code 哈希；过期/消费后不可再用）。
--   * oidc_access_tokens / oidc_refresh_tokens：opaque token 的数据库记录。token 明文
--     永不落库：access token 由 OIDC 库用 AES-256-GCM 加密携带 tokenID:sub，refresh token
--     只存 sha256 hex；轮换与撤销按行条件更新，保证并发单赢家。
--   * oidc_consents：账号对 client 的授权记忆；撤销即删除授权记忆并连带撤销该对组合的 token。
--
-- 边界：issuer 为固定值（OIDC_ISSUER），客户端由 admin API/CLI 注册，不做动态注册；
-- 不存任何 token/secret 明文，不把邮箱当作 sub（sub 恒为 accounts.id）。

-- +goose Up

CREATE TABLE oidc_clients (
  id                        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  client_id                 text NOT NULL UNIQUE,
  name                      text NOT NULL,
  kind                      text NOT NULL CHECK (kind IN ('public', 'confidential')),
  -- 精确匹配集合（不做通配/前缀匹配）；至少一个。
  redirect_uris             text[] NOT NULL DEFAULT '{}',
  post_logout_redirect_uris text[] NOT NULL DEFAULT '{}',
  -- 允许的 scope 白名单；openid 必选。
  scopes                    text[] NOT NULL DEFAULT '{openid,profile,email,offline_access}',
  require_pkce              boolean NOT NULL DEFAULT true,
  -- confidential client 的 sha256 hex；public client 恒为 NULL。
  secret_hash               text,
  disabled                  boolean NOT NULL DEFAULT false,
  created_by                uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at                timestamptz NOT NULL DEFAULT now(),
  updated_at                timestamptz NOT NULL DEFAULT now(),
  secret_rotated_at         timestamptz,
  CONSTRAINT oidc_clients_client_id_format
    CHECK (client_id ~ '^[a-z0-9][a-z0-9._-]{1,63}$'),
  CONSTRAINT oidc_clients_redirect_required CHECK (cardinality(redirect_uris) >= 1),
  CONSTRAINT oidc_clients_scope_openid CHECK ('openid' = ANY (scopes)),
  CONSTRAINT oidc_clients_scope_values CHECK (scopes <@ ARRAY['openid', 'profile', 'email', 'offline_access']::text[]),
  CONSTRAINT oidc_clients_secret_shape CHECK (
    (kind = 'public' AND secret_hash IS NULL)
    OR (kind = 'confidential' AND secret_hash ~ '^[0-9a-f]{64}$')
  ),
  CONSTRAINT oidc_clients_public_pkce CHECK (kind <> 'public' OR require_pkce)
);

CREATE INDEX oidc_clients_created_idx ON oidc_clients (created_at DESC);

CREATE TABLE oidc_authorization_codes (
  id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  client_id             text NOT NULL REFERENCES oidc_clients(client_id) ON DELETE CASCADE,
  -- 通过 consent 后绑定；未登录时先为 NULL。
  account_id            uuid REFERENCES accounts(id) ON DELETE CASCADE,
  redirect_uri          text NOT NULL,
  scopes                text[] NOT NULL,
  state                 text NOT NULL DEFAULT '',
  nonce                 text NOT NULL DEFAULT '',
  response_type         text NOT NULL DEFAULT 'code',
  prompt                text[] NOT NULL DEFAULT '{}',
  acr                   text NOT NULL DEFAULT '',
  code_challenge        text,
  code_challenge_method text CHECK (code_challenge_method IS NULL OR code_challenge_method IN ('S256')),
  -- 授权请求存活期（15 分钟）；consent 通过后计入 code_expires_at（5 分钟）。
  created_at            timestamptz NOT NULL DEFAULT now(),
  expires_at            timestamptz NOT NULL,
  approved_at           timestamptz,
  auth_time             timestamptz,
  -- sha256 hex；同一时刻只有一个有效 code。
  code_hash             text CHECK (code_hash IS NULL OR code_hash ~ '^[0-9a-f]{64}$'),
  code_expires_at       timestamptz,
  consumed_at           timestamptz,
  CONSTRAINT oidc_auth_codes_prompt_values CHECK (prompt <@ ARRAY['none', 'login', 'consent', 'select_account']::text[])
);

CREATE UNIQUE INDEX oidc_auth_codes_code_hash_uq
  ON oidc_authorization_codes (code_hash) WHERE code_hash IS NOT NULL;
CREATE INDEX oidc_auth_codes_expiry_idx ON oidc_authorization_codes (expires_at);
CREATE INDEX oidc_auth_codes_client_idx ON oidc_authorization_codes (client_id, created_at DESC);
CREATE INDEX oidc_auth_codes_account_idx
  ON oidc_authorization_codes (account_id, created_at DESC) WHERE account_id IS NOT NULL;

CREATE TABLE oidc_access_tokens (
  id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  client_id         text NOT NULL REFERENCES oidc_clients(client_id) ON DELETE CASCADE,
  account_id        uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  scopes            text[] NOT NULL,
  issued_at         timestamptz NOT NULL DEFAULT now(),
  expires_at        timestamptz NOT NULL,
  revoked_at        timestamptz,
  revocation_reason text
);

CREATE INDEX oidc_access_tokens_account_idx ON oidc_access_tokens (account_id, issued_at DESC);
CREATE INDEX oidc_access_tokens_client_idx ON oidc_access_tokens (client_id, issued_at DESC);
CREATE INDEX oidc_access_tokens_expiry_idx ON oidc_access_tokens (expires_at);

CREATE TABLE oidc_refresh_tokens (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  client_id      text NOT NULL REFERENCES oidc_clients(client_id) ON DELETE CASCADE,
  account_id     uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  -- 只存 sha256 hex；明文只出现在 token 响应。
  token_hash     text NOT NULL CHECK (token_hash ~ '^[0-9a-f]{64}$'),
  scopes         text[] NOT NULL,
  -- 签发时使用的主邮箱；刷新时该地址不再是 active 身份 → 撤销并要求重新授权。
  email_at_issue text,
  auth_time      timestamptz NOT NULL,
  issued_at      timestamptz NOT NULL DEFAULT now(),
  expires_at     timestamptz NOT NULL,
  revoked_at     timestamptz,
  revoked_reason text,
  -- 轮换去向（old → new）；审计与排障用。
  rotated_to     uuid
);

CREATE UNIQUE INDEX oidc_refresh_tokens_hash_uq ON oidc_refresh_tokens (token_hash);
CREATE INDEX oidc_refresh_tokens_account_idx ON oidc_refresh_tokens (account_id, issued_at DESC);
CREATE INDEX oidc_refresh_tokens_client_idx ON oidc_refresh_tokens (client_id, issued_at DESC);
CREATE INDEX oidc_refresh_tokens_expiry_idx ON oidc_refresh_tokens (expires_at);

CREATE TABLE oidc_consents (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  client_id  text NOT NULL REFERENCES oidc_clients(client_id) ON DELETE CASCADE,
  scopes     text[] NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  revoked_at timestamptz
);

CREATE UNIQUE INDEX oidc_consents_account_client_uq ON oidc_consents (account_id, client_id);
CREATE INDEX oidc_consents_revoked_idx ON oidc_consents (revoked_at) WHERE revoked_at IS NOT NULL;

-- +goose Down
DROP TABLE IF EXISTS oidc_consents;
DROP TABLE IF EXISTS oidc_refresh_tokens;
DROP TABLE IF EXISTS oidc_access_tokens;
DROP TABLE IF EXISTS oidc_authorization_codes;
DROP TABLE IF EXISTS oidc_clients;
