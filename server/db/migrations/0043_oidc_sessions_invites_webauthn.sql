-- 0043_oidc_sessions_invites_webauthn.sql — OIDC realm_scope/issuer、会话受众、邀请 realm、Passkey 旧凭据
-- （change hive-account-domains：tasks 1.2 schema / 6.1 schema / 6.2 schema）
--
-- 归属：change hive-account-domains。
--   * oidc_clients 增加 realm_scope（internal/external/both）：chat-web=both，其余存量=internal
--     并逐个写审计；导出 client 清单到审计。
--   * oidc_access_tokens / oidc_refresh_tokens / oidc_authorization_codes 增加 issuer 列，
--     一次性吊销/消费全部旧（issuer 为 NULL 或旧 hive issuer）token 并写审计。
--     新 token 由应用写入当前 issuer（accounts 域）；非当前 issuer 的 token 校验拒绝。
--   * sessions 增加 audience（accounts/hive，默认 accounts 回填）。
--   * webauthn_credentials 增加 unusable_at / unusable_reason；rp_id='hive.fde2e.com'
--     存量凭据标记不可用（列表过滤 + 登录拒绝）。
--   * invite_registrations 增加 realm / template_id / org_id：旧未使用邀请不默认 internal——
--     旧未使用邀请吊销（status='revoked'）并写审计；已核销的历史邀请按核销账号 realm 回填。
--   * 邀请 realm 约束：realm NOT NULL，应用层显式声明；历史 revoked 行按来源回填 realm。

-- +goose Up

-- ── 1) oidc_clients.realm_scope ─────────────────────────────────────────────
ALTER TABLE oidc_clients
  ADD COLUMN realm_scope text NOT NULL DEFAULT 'internal'
  CHECK (realm_scope IN ('internal', 'external', 'both'));

INSERT INTO audit_events (actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT 'migration:0043', 'oidc.client.realm_scope', 'oidc_client', c.client_id,
       '迁移回填 OIDC client realm_scope：' || c.client_id || ' = ' || c.realm_scope, 'info',
       jsonb_build_object('clientId', c.client_id, 'realmScope', CASE WHEN c.client_id = 'chat-web' THEN 'both' ELSE 'internal' END,
                          'reason', CASE WHEN c.client_id = 'chat-web' THEN 'chat-web serves internal and external' ELSE 'conservative default internal; admin may change to external|both' END)
FROM oidc_clients c;

UPDATE oidc_clients
SET realm_scope = 'both', updated_at = now()
WHERE client_id = 'chat-web';

-- ── 2) OIDC token 表增加 issuer，旧 token 一次性作废 ────────────────────────
ALTER TABLE oidc_authorization_codes ADD COLUMN issuer text;
ALTER TABLE oidc_access_tokens ADD COLUMN issuer text;
ALTER TABLE oidc_refresh_tokens ADD COLUMN issuer text;

CREATE INDEX oidc_access_tokens_issuer_idx ON oidc_access_tokens (issuer) WHERE issuer IS NOT NULL;
CREATE INDEX oidc_refresh_tokens_issuer_idx ON oidc_refresh_tokens (issuer) WHERE issuer IS NOT NULL;

UPDATE oidc_access_tokens
SET revoked_at = COALESCE(revoked_at, now()),
    revocation_reason = COALESCE(revocation_reason, 'issuer_migration_accounts')
WHERE revoked_at IS NULL;

UPDATE oidc_refresh_tokens
SET revoked_at = COALESCE(revoked_at, now()),
    revoked_reason = COALESCE(revoked_reason, 'issuer_migration_accounts')
WHERE revoked_at IS NULL;

UPDATE oidc_authorization_codes
SET consumed_at = COALESCE(consumed_at, now())
WHERE consumed_at IS NULL;

INSERT INTO audit_events (actor_name, event_type, target_kind, summary, severity, meta)
SELECT 'migration:0043', 'oidc.issuer.migrate', 'system', 'OIDC issuer 切换到 accounts 域：一次性吊销全部旧 token 与授权码', 'warning',
       jsonb_build_object('revokedAccessTokens', (SELECT count(*) FROM oidc_access_tokens WHERE revocation_reason = 'issuer_migration_accounts'),
                          'revokedRefreshTokens', (SELECT count(*) FROM oidc_refresh_tokens WHERE revoked_reason = 'issuer_migration_accounts'),
                          'consumedAuthorizationCodes', (SELECT count(*) FROM oidc_authorization_codes WHERE consumed_at IS NOT NULL),
                          'newIssuer', 'https://accounts.fde2e.com');

-- ── 3) sessions.audience ────────────────────────────────────────────────────
ALTER TABLE sessions
  ADD COLUMN audience text NOT NULL DEFAULT 'accounts'
  CHECK (audience IN ('accounts', 'hive'));

-- 旧会话全部视为 accounts 域会话（hive 管理端需重新经 accounts 登录换取 host-only hive 会话）。
UPDATE sessions SET audience = 'accounts';

CREATE INDEX sessions_audience_account_idx ON sessions (audience, account_id, expires_at DESC);

-- ── 4) webauthn_credentials 旧 RP 凭据标记不可用 ───────────────────────────
ALTER TABLE webauthn_credentials
  ADD COLUMN unusable_at     timestamptz,
  ADD COLUMN unusable_reason text CHECK (unusable_reason IS NULL OR char_length(unusable_reason) <= 128);

UPDATE webauthn_credentials
SET unusable_at = now(), unusable_reason = 'rp_migrated_to_accounts'
WHERE rp_id = 'hive.fde2e.com' AND unusable_at IS NULL;

INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT w.account_id, 'migration:0043', 'webauthn.credential.unusable', 'account', w.account_id::text,
       '迁移标记旧 hive RP 的 Passkey 凭据不可用', 'warning',
       jsonb_build_object('accountId', w.account_id, 'credentialId', w.id, 'rpId', w.rp_id,
                          'reason', 'rp_migrated_to_accounts')
FROM webauthn_credentials w
WHERE w.unusable_at IS NOT NULL AND w.unusable_reason = 'rp_migrated_to_accounts';

CREATE INDEX webauthn_credentials_usable_idx
  ON webauthn_credentials (account_id, created_at DESC)
  WHERE unusable_at IS NULL;

-- ── 5) invite_registrations.realm/template_id/org_id ────────────────────────
ALTER TABLE invite_registrations
  ADD COLUMN realm       text,
  ADD COLUMN template_id uuid REFERENCES permission_templates(id) ON DELETE RESTRICT,
  ADD COLUMN org_id      uuid REFERENCES orgs(id) ON DELETE SET NULL;

-- 已核销的历史邀请：按核销账号的 realm 回填（无核销记录的历史邀请按未使用处理）。
UPDATE invite_registrations i
SET realm = a.realm
FROM (
  SELECT DISTINCT ON (r.invite_registration_id) r.invite_registration_id, a.realm
  FROM invite_registration_redemptions r
  JOIN accounts a ON a.id = r.account_id
  ORDER BY r.invite_registration_id, r.redeemed_at DESC
) a
WHERE a.invite_registration_id = i.id;

-- 旧未使用邀请不默认 internal（tasks 1.2 / design §3）：全部吊销并写审计；realm 置 external 仅作
-- 历史标注，实际不可再核销（status='revoked'）。
INSERT INTO audit_events (actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT 'migration:0043', 'invite.revoke', 'invite_registration', i.id::text,
       '迁移吊销未使用的历史邀请（不默认 internal）', 'warning',
       jsonb_build_object('inviteId', i.id, 'codeHint', i.code_hint,
                          'usedCount', i.used_count, 'maxUses', i.max_uses,
                          'previousStatus', i.status, 'reason', 'legacy_invite_not_internal_default')
FROM invite_registrations i
WHERE i.used_count = 0 AND i.status = 'active';

UPDATE invite_registrations
SET status = 'revoked', realm = COALESCE(realm, 'external')
WHERE used_count = 0 AND status = 'active';

UPDATE invite_registrations
SET realm = COALESCE(realm, 'external')
WHERE realm IS NULL;

ALTER TABLE invite_registrations
  ALTER COLUMN realm SET NOT NULL,
  ADD CONSTRAINT invite_registrations_realm_check CHECK (realm IN ('internal', 'external'));

CREATE INDEX invite_registrations_realm_idx ON invite_registrations (realm, status, created_at DESC);
CREATE INDEX invite_registrations_template_idx ON invite_registrations (template_id) WHERE template_id IS NOT NULL;
CREATE INDEX invite_registrations_org_idx ON invite_registrations (org_id) WHERE org_id IS NOT NULL;

INSERT INTO audit_events (actor_name, event_type, target_kind, summary, severity, meta)
SELECT 'migration:0043', 'invite.migrate', 'system', '迁移邀请注册 realm/template_id/org_id 回填', 'info',
       jsonb_build_object('total', count(*),
                          'revokedUnused', count(*) FILTER (WHERE status = 'revoked' AND used_count = 0),
                          'internal', count(*) FILTER (WHERE realm = 'internal'),
                          'external', count(*) FILTER (WHERE realm = 'external'))
FROM invite_registrations;

-- +goose Down

DROP INDEX IF EXISTS invite_registrations_org_idx;
DROP INDEX IF EXISTS invite_registrations_template_idx;
DROP INDEX IF EXISTS invite_registrations_realm_idx;
ALTER TABLE invite_registrations
  DROP CONSTRAINT IF EXISTS invite_registrations_realm_check,
  DROP COLUMN IF EXISTS org_id,
  DROP COLUMN IF EXISTS template_id,
  DROP COLUMN IF EXISTS realm;

DROP INDEX IF EXISTS webauthn_credentials_usable_idx;
ALTER TABLE webauthn_credentials
  DROP COLUMN IF EXISTS unusable_reason,
  DROP COLUMN IF EXISTS unusable_at;

DROP INDEX IF EXISTS sessions_audience_account_idx;
ALTER TABLE sessions DROP COLUMN IF EXISTS audience;

DROP INDEX IF EXISTS oidc_refresh_tokens_issuer_idx;
DROP INDEX IF EXISTS oidc_access_tokens_issuer_idx;
ALTER TABLE oidc_refresh_tokens DROP COLUMN IF EXISTS issuer;
ALTER TABLE oidc_access_tokens DROP COLUMN IF EXISTS issuer;
ALTER TABLE oidc_authorization_codes DROP COLUMN IF EXISTS issuer;

UPDATE oidc_clients SET realm_scope = 'internal' WHERE realm_scope = 'both';
ALTER TABLE oidc_clients DROP COLUMN IF EXISTS realm_scope;

DELETE FROM audit_events WHERE actor_name = 'migration:0043';
