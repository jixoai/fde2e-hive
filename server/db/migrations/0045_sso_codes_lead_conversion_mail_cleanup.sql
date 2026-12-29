-- 0045_sso_codes_lead_conversion_mail_cleanup.sql — SSO 一次性 code、线索转客户关联、
-- 移除邮箱密码跟随 FDE2E 密码（change hive-account-domains：tasks 2.1 / 3.2 / 5.2）
--
--   * sso_codes：accounts 登录后签发的一次性 sso_code（库内只存 sha256，绑定
--     accountId+redirectTo+target=hive，TTL 60s，单次消费）。
--   * contact_submissions 增加客户关联字段（线索转客户；不改 contact-hub 收件箱/订阅）：
--     customer_account_id / customer_converted_at / customer_created_via。
--   * mailboxes.password_follows_hive 移除（邮箱密码为独立 app password，不再跟随）。

-- +goose Up

CREATE TABLE sso_codes (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code_hash   text NOT NULL UNIQUE CHECK (code_hash ~ '^[0-9a-f]{64}$'),
  account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  redirect_to text NOT NULL CHECK (char_length(redirect_to) BETWEEN 1 AND 2048),
  target      text NOT NULL DEFAULT 'hive' CHECK (target IN ('hive')),
  expires_at  timestamptz NOT NULL,
  consumed_at timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX sso_codes_account_idx ON sso_codes (account_id, expires_at DESC);
CREATE INDEX sso_codes_expiry_idx ON sso_codes (expires_at);

ALTER TABLE contact_submissions
  ADD COLUMN customer_account_id  uuid REFERENCES accounts(id) ON DELETE SET NULL,
  ADD COLUMN customer_converted_at timestamptz,
  ADD COLUMN customer_created_via text CHECK (customer_created_via IS NULL OR customer_created_via IN ('created', 'linked', 'invited'));

CREATE INDEX contact_submissions_customer_idx ON contact_submissions (customer_account_id)
  WHERE customer_account_id IS NOT NULL;

ALTER TABLE mailboxes DROP COLUMN IF EXISTS password_follows_hive;

ALTER TABLE org_capability_grants ADD COLUMN app_key text;
CREATE INDEX org_capability_grants_app_key_idx ON org_capability_grants (app_key);


-- +goose Down

DROP INDEX IF EXISTS org_capability_grants_app_key_idx;
ALTER TABLE org_capability_grants DROP COLUMN IF EXISTS app_key;

ALTER TABLE mailboxes
  ADD COLUMN password_follows_hive boolean NOT NULL DEFAULT false;

DROP INDEX IF EXISTS contact_submissions_customer_idx;
ALTER TABLE contact_submissions
  DROP COLUMN IF EXISTS customer_created_via,
  DROP COLUMN IF EXISTS customer_converted_at,
  DROP COLUMN IF EXISTS customer_account_id;

DROP TABLE IF EXISTS sso_codes;
