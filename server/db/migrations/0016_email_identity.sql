-- 0016_email_identity.sql — 邮箱身份内核（change feat-hive-email-identity）
--
-- 归属：change feat-hive-email-identity。
--   * account_emails：账号的邮箱身份，大小写不敏感，active 集合内全局唯一；
--     每个账号最多一个 active primary；登录接受 username 或 active 邮箱。
--   * email_login_codes：邮箱验证码（login/reset）。只存 HMAC，绝不明文落库；
--     单次消费、10 分钟有效、最多 5 次尝试、每邮箱+IP 每小时最多 5 次。
--
-- 边界：邮箱身份独立于 mailbox 生命周期——删除 mailbox 不删除 account_emails；
-- 邮箱客户端密码永远不是 Hive 登录密码。

-- +goose Up

CREATE TABLE account_emails (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  address     text NOT NULL,
  -- mailbox：来自工作邮箱；username：username@域名的初始身份；manual：管理员添加。
  source      text NOT NULL DEFAULT 'manual'
              CHECK (source IN ('mailbox', 'username', 'manual', 'registration')),
  is_primary  boolean NOT NULL DEFAULT false,
  -- 验证时间：邮箱验证码通过或邮箱开通成功即视为已验证；username 回填为 NULL。
  verified_at timestamptz,
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT account_emails_address_lower CHECK (address = lower(address)),
  CONSTRAINT account_emails_address_len CHECK (char_length(address) BETWEEN 3 AND 254),
  CONSTRAINT account_emails_address_format
    CHECK (address ~ '^[^@[:space:]]+@[^@[:space:]]+\.[^@[:space:]]+$')
);

-- active 集合内地址全局唯一；disabled 行保留历史但仍占账号归属。
CREATE UNIQUE INDEX account_emails_address_active_uq
  ON account_emails (address) WHERE status = 'active';
-- 每个账号最多一个 active primary 邮箱。
CREATE UNIQUE INDEX account_emails_primary_active_uq
  ON account_emails (account_id) WHERE is_primary AND status = 'active';
CREATE INDEX account_emails_account_idx ON account_emails (account_id, created_at);

CREATE TABLE email_login_codes (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  -- NULL：请求的地址尚无 active 账号身份；仍写入用于统一限流（start 始终 202）。
  account_id  uuid REFERENCES accounts(id) ON DELETE CASCADE,
  address     text NOT NULL,
  purpose     text NOT NULL CHECK (purpose IN ('login', 'reset')),
  -- HMAC-SHA256(secret, purpose || address || code) 的小写 hex；不可逆。
  code_hash   text NOT NULL CHECK (code_hash ~ '^[0-9a-f]{64}$'),
  expires_at  timestamptz NOT NULL,
  attempts    integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  consumed_at timestamptz,
  ip          inet,
  user_agent  text,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT email_login_codes_address_lower CHECK (address = lower(address))
);

-- verify 只取该地址/用途下最新的未消费未过期码。
CREATE INDEX email_login_codes_lookup_idx
  ON email_login_codes (address, purpose, created_at DESC) WHERE consumed_at IS NULL;
-- 每邮箱+IP 的小时限额。
CREATE INDEX email_login_codes_rate_idx ON email_login_codes (address, ip, created_at DESC);
CREATE INDEX email_login_codes_account_idx
  ON email_login_codes (account_id, created_at DESC) WHERE account_id IS NOT NULL;
-- 过期码清理。
CREATE INDEX email_login_codes_expiry_idx ON email_login_codes (expires_at);

-- ---------------------------------------------------------------------------
-- 回填 1：非 deleted 的账号工作邮箱成为 primary（active 优先）。
-- ---------------------------------------------------------------------------
INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
SELECT m.owner_account_id, m.address, 'mailbox', true,
       CASE WHEN m.status = 'active' THEN m.updated_at ELSE NULL END
FROM mailboxes m
WHERE m.owner_type = 'account'
  AND m.owner_account_id IS NOT NULL
  AND m.status <> 'deleted'
  AND NOT EXISTS (
    SELECT 1 FROM account_emails e WHERE e.address = m.address AND e.status = 'active'
  )
ORDER BY (m.status = 'active') DESC, m.created_at
ON CONFLICT DO NOTHING;

-- ---------------------------------------------------------------------------
-- 回填 2：没有 primary 的账号按 username@<域名> 补齐，仅在地址空闲时。
--   * 地址不得已被其它 active account_email 占用；
--   * 也不得被 mail_addresses（邮箱/别名）占用，避免身份串号。
-- 域名取 active mail_domains，优先 fde2e.com。
-- ---------------------------------------------------------------------------
INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
SELECT a.id, a.username || '@' || d.domain, 'username', true, NULL
FROM accounts a
CROSS JOIN LATERAL (
  SELECT COALESCE(
    (SELECT domain FROM mail_domains
      WHERE active
      ORDER BY (domain = 'fde2e.com') DESC, domain
      LIMIT 1),
    'fde2e.com'
  ) AS domain
) d
WHERE NOT EXISTS (
    SELECT 1 FROM account_emails p
    WHERE p.account_id = a.id AND p.is_primary AND p.status = 'active'
  )
  AND NOT EXISTS (
    SELECT 1 FROM account_emails e
    WHERE e.address = a.username || '@' || d.domain AND e.status = 'active'
  )
  AND NOT EXISTS (
    SELECT 1 FROM mail_addresses ma
    WHERE ma.address = a.username || '@' || d.domain AND ma.status = 'active'
  )
ON CONFLICT DO NOTHING;

-- ---------------------------------------------------------------------------
-- 回填 3：hiveowner 必须可解析到 hiveowner@fde2e.com。
-- 若上面两步因地址被占用而跳过，这里仍只在地址空闲时补；已有主邮箱不回退。
-- ---------------------------------------------------------------------------
INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
SELECT a.id, 'hiveowner@fde2e.com', 'username', true, NULL
FROM accounts a
WHERE a.username = 'hiveowner'
  AND NOT EXISTS (
    SELECT 1 FROM account_emails p
    WHERE p.account_id = a.id AND p.is_primary AND p.status = 'active'
  )
  AND NOT EXISTS (
    SELECT 1 FROM account_emails e
    WHERE e.address = 'hiveowner@fde2e.com' AND e.status = 'active'
  )
  AND NOT EXISTS (
    SELECT 1 FROM mail_addresses ma
    WHERE ma.address = 'hiveowner@fde2e.com' AND ma.status = 'active'
  )
ON CONFLICT DO NOTHING;

-- +goose Down
DROP TABLE IF EXISTS email_login_codes;
DROP TABLE IF EXISTS account_emails;
