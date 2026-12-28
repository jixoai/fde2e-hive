-- 0033_hive_auth_phase2.sql — Hive 登录/Auth 重构（change phase2-hive-auth）
--
-- 归属：Owner 2026-12-28 最新要求：
--   * 账号分两类：kind='user' 为普通用户（无邮箱能力，只做基本应用登录）；
--     现有 personal/sub 为企业账号（管理员「账号管理」面）。
--   * chat 站点（chat.fde2e.com）不再收密码，改走 Hive OIDC 授权（公共客户端
--     chat-web）。
--   * WebAuthn / Passkeys：webauthn_credentials 与一次性 ceremony 存储（webauthn_ceremonies）。
--
-- 边界：不存任何 token/device_code/user_code 明文；客户端 seed 幂等（ON CONFLICT DO NOTHING）。

-- +goose Up

-- 1. accounts.kind 扩为 personal|sub|user（sub-parent 约束不变）。
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_kind_check;
ALTER TABLE accounts
  ADD CONSTRAINT accounts_kind_check CHECK (kind IN ('personal', 'sub', 'user'));

-- 2. 公共 OIDC 客户端 seed：chat-web（chat.fde2e.com 浏览器站）。
--    kind=public＝native（PKCE 必填，无需 secret）；redirect_uris 精确匹配。
INSERT INTO oidc_clients (
  client_id, name, kind, redirect_uris, post_logout_redirect_uris,
  scopes, require_pkce, disabled
)
VALUES
  (
    'chat-web',
    'FDE2E Chat',
    'public',
    ARRAY[
      'https://chat.fde2e.com/',
      'https://alpha-chat.fde2e.com/',
      'http://localhost:8090/',
      'http://127.0.0.1:8090/'
    ]::text[],
    ARRAY[]::text[],
    ARRAY['openid', 'profile']::text[],
    true,
    false
  )
ON CONFLICT (client_id) DO NOTHING;

-- 3. WebAuthn / Passkeys。
CREATE TABLE webauthn_credentials (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id       uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  -- credential id 原字节（base64url 编码展示/入库均可）；唯一。
  credential_id    bytea NOT NULL,
  public_key       bytea NOT NULL,
  sign_count       bigint NOT NULL DEFAULT 0 CHECK (sign_count >= 0),
  rp_id            text NOT NULL CHECK (char_length(rp_id) BETWEEN 1 AND 253),
  -- authenticator aaguid（16 字节）；不提供时为空 bytea。
  aaguid           bytea NOT NULL DEFAULT '\x'::bytea,
  name             text NOT NULL DEFAULT '' CHECK (char_length(name) <= 64),
  -- 认证器登记的 transports（usb/nfc/ble/hybrid），用于后续 allowCredentials 提示。
  transports       text[] NOT NULL DEFAULT '{}',
  backup_eligible  boolean NOT NULL DEFAULT false,
  backup_state     boolean NOT NULL DEFAULT false,
  created_at       timestamptz NOT NULL DEFAULT now(),
  last_used_at     timestamptz,
  CONSTRAINT webauthn_credentials_credential_id_len CHECK (octet_length(credential_id) BETWEEN 1 AND 1023),
  CONSTRAINT webauthn_credentials_public_key_len CHECK (octet_length(public_key) BETWEEN 1 AND 4096),
  CONSTRAINT webauthn_credentials_transports_values
    CHECK (transports <@ ARRAY['usb', 'nfc', 'ble', 'hybrid', 'internal']::text[])
);

CREATE UNIQUE INDEX webauthn_credentials_credential_id_uq ON webauthn_credentials (credential_id);
CREATE INDEX webauthn_credentials_account_idx ON webauthn_credentials (account_id, created_at DESC);

-- ceremony（challenge）一次性消费：ceremonyId 明文只在 begin 响应出现，库里只存 sha256；
-- 库的 SessionData 经服务端 AES-GCM 封装后落库（由 AUTH_SECRET 派生密钥），多副本共享且不可读。
CREATE TABLE webauthn_ceremonies (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  ceremony_hash   text NOT NULL CHECK (ceremony_hash ~ '^[0-9a-f]{64}$'),
  purpose         text NOT NULL CHECK (purpose IN ('login', 'register')),
  account_id      uuid REFERENCES accounts(id) ON DELETE CASCADE,
  session_data_sealed bytea NOT NULL,
  expires_at      timestamptz NOT NULL,
  consumed_at     timestamptz,
  created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX webauthn_ceremonies_hash_uq ON webauthn_ceremonies (ceremony_hash);
CREATE INDEX webauthn_ceremonies_expiry_idx ON webauthn_ceremonies (expires_at);

-- +goose Down
DROP TABLE IF EXISTS webauthn_ceremonies;
DROP TABLE IF EXISTS webauthn_credentials;

UPDATE accounts SET kind = 'personal' WHERE kind = 'user';
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_kind_check;
ALTER TABLE accounts
  ADD CONSTRAINT accounts_kind_check CHECK (kind IN ('personal', 'sub'));
