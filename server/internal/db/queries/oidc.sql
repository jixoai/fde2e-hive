-- OIDC Provider 查询（change feat-hive-oidc-provider）。
-- 凭据纪律：refresh/code 只存 sha256 hex；access token 由库内 AES-256-GCM 加密，不落明文。

-- name: ListOIDCClients :many
SELECT
  c.id::text AS id,
  c.client_id,
  c.name,
  c.kind,
  c.realm_scope,
  c.redirect_uris,
  c.post_logout_redirect_uris,
  c.backchannel_logout_uri,
  c.scopes,
  c.require_pkce,
  c.disabled,
  c.created_at,
  c.updated_at,
  c.secret_rotated_at,
  (c.secret_hash IS NOT NULL)::bool AS has_secret,
  (COALESCE(u.username, ''))::text AS created_by_username
FROM oidc_clients c
LEFT JOIN accounts u ON u.id = c.created_by
ORDER BY c.created_at DESC, c.client_id;

-- name: GetOIDCClientByClientID :one
SELECT
  c.id::text AS id,
  c.client_id,
  c.name,
  c.kind,
  c.realm_scope,
  c.redirect_uris,
  c.post_logout_redirect_uris,
  c.backchannel_logout_uri,
  c.scopes,
  c.require_pkce,
  c.disabled,
  c.created_at,
  c.updated_at,
  c.secret_rotated_at,
  (COALESCE(c.secret_hash, ''))::text AS secret_hash,
  (c.secret_hash IS NOT NULL)::bool AS has_secret
FROM oidc_clients c
WHERE c.client_id = sqlc.arg('client_id')::text;

-- name: InsertOIDCClient :one
INSERT INTO oidc_clients (
  client_id, name, kind, realm_scope, redirect_uris, post_logout_redirect_uris,
  backchannel_logout_uri, scopes, require_pkce, secret_hash, created_by
)
VALUES (
  sqlc.arg('client_id')::text,
  sqlc.arg('name')::text,
  sqlc.arg('kind')::text,
  sqlc.arg('realm_scope')::text,
  sqlc.arg('redirect_uris')::text[],
  sqlc.arg('post_logout_redirect_uris')::text[],
  sqlc.narg('backchannel_logout_uri')::text,
  sqlc.arg('scopes')::text[],
  sqlc.arg('require_pkce')::bool,
  sqlc.narg('secret_hash')::text,
  sqlc.narg('created_by')::text::uuid
)
RETURNING id::text AS id, client_id, created_at;

-- name: UpdateOIDCClient :execrows
UPDATE oidc_clients
SET name                      = sqlc.arg('name')::text,
    redirect_uris             = sqlc.arg('redirect_uris')::text[],
    post_logout_redirect_uris = sqlc.arg('post_logout_redirect_uris')::text[],
    backchannel_logout_uri    = sqlc.narg('backchannel_logout_uri')::text,
    scopes                    = sqlc.arg('scopes')::text[],
    require_pkce              = sqlc.arg('require_pkce')::bool,
    disabled                  = sqlc.arg('disabled')::bool,
    realm_scope               = sqlc.arg('realm_scope')::text,
    updated_at                = now()
WHERE client_id = sqlc.arg('client_id')::text;

-- name: RotateOIDCClientSecret :execrows
UPDATE oidc_clients
SET secret_hash       = sqlc.arg('secret_hash')::text,
    secret_rotated_at = now(),
    updated_at        = now()
WHERE client_id = sqlc.arg('client_id')::text
  AND kind = 'confidential';

-- name: DisableOIDCClient :execrows
UPDATE oidc_clients
SET disabled   = true,
    updated_at = now()
WHERE client_id = sqlc.arg('client_id')::text;

-- name: DeleteOIDCClientsByClientID :execrows
DELETE FROM oidc_clients WHERE client_id = sqlc.arg('client_id')::text;

-- name: InsertOIDCAuthorizationRequest :one
-- 授权请求落库（绑定当前会话账号）；返回内部 id 供 consent 页使用。
INSERT INTO oidc_authorization_codes (
  client_id, redirect_uri, scopes, state, nonce, response_type, prompt, acr,
  code_challenge, code_challenge_method, session_id, expires_at, issuer
)
VALUES (
  sqlc.arg('client_id')::text,
  sqlc.arg('redirect_uri')::text,
  sqlc.arg('scopes')::text[],
  sqlc.arg('state')::text,
  sqlc.arg('nonce')::text,
  sqlc.arg('response_type')::text,
  sqlc.arg('prompt')::text[],
  sqlc.arg('acr')::text,
  sqlc.narg('code_challenge')::text,
  sqlc.narg('code_challenge_method')::text,
  sqlc.narg('session_id')::text,
  sqlc.arg('expires_at')::timestamptz,
  sqlc.arg('issuer')::text
)
RETURNING id::text AS id;

-- name: GetOIDCAuthorizationRequest :one
SELECT
  r.id::text AS id,
  r.client_id,
  (COALESCE(r.account_id::text, ''))::text AS account_id,
  r.redirect_uri,
  r.scopes,
  r.state,
  r.nonce,
  r.response_type,
  r.prompt,
  r.acr,
  (COALESCE(r.code_challenge, ''))::text AS code_challenge,
  (COALESCE(r.code_challenge_method, ''))::text AS code_challenge_method,
  r.created_at,
  r.expires_at,
  r.approved_at,
  r.auth_time,
  (COALESCE(r.code_hash, ''))::text AS code_hash,
  (COALESCE(r.session_id, ''))::text AS session_id,
  (COALESCE(r.issuer, ''))::text AS issuer,
  r.code_expires_at,
  r.consumed_at
FROM oidc_authorization_codes r
WHERE r.id = sqlc.arg('id')::text::uuid;

-- name: BindOIDCAuthorizationRequest :one
-- consent 通过：把请求绑定到当前登录账号（覆盖旧绑定），只允许一次。
-- auth_time 取浏览器会话的认证时刻（max_age/auth_time 语义），而不是审批时刻。
-- code 由库在 AuthResponse 时生成，随后由 SaveOIDCAuthorizationCode 写入哈希。
UPDATE oidc_authorization_codes
SET account_id  = sqlc.arg('account_id')::text::uuid,
    approved_at = now(),
    auth_time   = sqlc.arg('auth_time')::timestamptz,
    session_id  = COALESCE(sqlc.narg('session_id')::text, session_id)
WHERE id = sqlc.arg('id')::text::uuid
  AND approved_at IS NULL
  AND expires_at > now()
RETURNING id::text AS id, expires_at;

-- name: SaveOIDCAuthorizationCode :execrows
-- 幂等写入单次 code 哈希；已写入则不再覆盖（回调重放不会产生第二个 code）。
UPDATE oidc_authorization_codes
SET code_hash       = sqlc.arg('code_hash')::text,
    code_expires_at = sqlc.arg('code_expires_at')::timestamptz
WHERE id = sqlc.arg('id')::text::uuid
  AND account_id IS NOT NULL
  AND code_hash IS NULL
  AND expires_at > now();

-- name: GetOIDCAuthorizationByCodeHash :one
-- 只读查找（兑换前校验 code/redirect/PKCE）；单次消费由
-- ConsumeOIDCAuthorizationByCodeHash 的条件更新保证。
SELECT
  r.id::text AS id,
  r.client_id,
  r.account_id::text AS account_id,
  r.redirect_uri,
  r.scopes,
  r.state,
  r.nonce,
  r.response_type,
  r.prompt,
  r.acr,
  (COALESCE(r.code_challenge, ''))::text AS code_challenge,
  (COALESCE(r.code_challenge_method, ''))::text AS code_challenge_method,
  r.created_at,
  r.expires_at,
  r.approved_at,
  r.auth_time,
  (COALESCE(r.code_hash, ''))::text AS code_hash,
  (COALESCE(r.session_id, ''))::text AS session_id,
  (COALESCE(r.issuer, ''))::text AS issuer,
  r.code_expires_at,
  r.consumed_at
FROM oidc_authorization_codes r
WHERE r.code_hash = sqlc.arg('code_hash')::text
  AND r.code_expires_at > now();

-- name: ConsumeOIDCAuthorizationByCodeHash :one
-- 单次兑换：条件更新即消费，同一 code 的并发兑换只有一个赢家。
UPDATE oidc_authorization_codes r
SET consumed_at = now()
WHERE r.code_hash = sqlc.arg('code_hash')::text
  AND r.consumed_at IS NULL
  AND r.code_expires_at > now()
RETURNING
  r.id::text AS id,
  r.client_id,
  r.account_id::text AS account_id,
  r.redirect_uri,
  r.scopes,
  r.state,
  r.nonce,
  r.response_type,
  r.prompt,
  r.acr,
  (COALESCE(r.code_challenge, ''))::text AS code_challenge,
  (COALESCE(r.code_challenge_method, ''))::text AS code_challenge_method,
  r.created_at,
  r.expires_at,
  r.approved_at,
  r.auth_time,
  (COALESCE(r.code_hash, ''))::text AS code_hash,
  (COALESCE(r.session_id, ''))::text AS session_id,
  (COALESCE(r.issuer, ''))::text AS issuer,
  r.code_expires_at,
  r.consumed_at;

-- name: ConsumeOIDCAuthorizationCode :execrows
UPDATE oidc_authorization_codes
SET consumed_at = now()
WHERE id = sqlc.arg('id')::text::uuid
  AND consumed_at IS NULL
  AND code_expires_at > now();

-- name: ConsumeOIDCAuthorizationRequest :execrows
-- DeleteAuthRequest keeps the row for audit: mark it consumed, never mint again.
UPDATE oidc_authorization_codes
SET consumed_at = now()
WHERE id = sqlc.arg('id')::text::uuid
  AND consumed_at IS NULL;

-- name: DeleteExpiredOIDCRows :execrows
-- 清理过期授权请求/令牌（只删已过期或已消费的，不触碰活跃行）。
DELETE FROM oidc_authorization_codes
WHERE (expires_at < now() - interval '1 hour')
   OR (consumed_at IS NOT NULL AND consumed_at < now() - interval '1 hour');

-- name: InsertOIDCAccessToken :one
INSERT INTO oidc_access_tokens (client_id, account_id, scopes, expires_at, issuer)
VALUES (
  sqlc.arg('client_id')::text,
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('scopes')::text[],
  sqlc.arg('expires_at')::timestamptz,
  sqlc.arg('issuer')::text
)
RETURNING id::text AS id, expires_at;

-- name: GetOIDCAccessTokenByID :one
SELECT
  t.id::text AS id,
  t.client_id,
  t.account_id::text AS account_id,
  t.scopes,
  (COALESCE(t.issuer, ''))::text AS issuer,
  t.issued_at,
  t.expires_at,
  t.revoked_at
FROM oidc_access_tokens t
WHERE t.id = sqlc.arg('id')::text::uuid;

-- name: RevokeOIDCAccessToken :execrows
UPDATE oidc_access_tokens
SET revoked_at        = COALESCE(revoked_at, now()),
    revocation_reason = sqlc.arg('reason')::text
WHERE id = sqlc.arg('id')::text::uuid
  AND revoked_at IS NULL;

-- name: RevokeOIDCAccessTokensByAccountClient :execrows
UPDATE oidc_access_tokens
SET revoked_at        = COALESCE(revoked_at, now()),
    revocation_reason = sqlc.arg('reason')::text
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND revoked_at IS NULL
  AND (sqlc.narg('client_id')::text IS NULL OR client_id = sqlc.narg('client_id')::text);

-- name: RevokeOIDCAccessTokensByAccount :execrows
UPDATE oidc_access_tokens
SET revoked_at        = COALESCE(revoked_at, now()),
    revocation_reason = sqlc.arg('reason')::text
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND revoked_at IS NULL;

-- name: ConsumeOIDCRefreshTokenForRotation :one
-- 并发轮换单赢家：先条件撤销旧行，赢家再插入新行；输家得到 0 行。
UPDATE oidc_refresh_tokens
SET revoked_at     = now(),
    revoked_reason = 'rotated'
WHERE id = sqlc.arg('id')::text::uuid
  AND revoked_at IS NULL
  AND expires_at > now()
RETURNING
  id::text AS id,
  client_id,
  account_id::text AS account_id,
  scopes,
  (COALESCE(email_at_issue, ''))::text AS email_at_issue,
  auth_time,
  (COALESCE(session_id, ''))::text AS session_id;

-- name: MarkOIDCRefreshTokenRotatedTo :exec
UPDATE oidc_refresh_tokens SET rotated_to = sqlc.arg('rotated_to')::text::uuid
WHERE id = sqlc.arg('id')::text::uuid;

-- name: InsertOIDCRefreshToken :one
INSERT INTO oidc_refresh_tokens (
  client_id, account_id, token_hash, scopes, email_at_issue, auth_time, session_id, expires_at, issuer
)
VALUES (
  sqlc.arg('client_id')::text,
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('token_hash')::text,
  sqlc.arg('scopes')::text[],
  sqlc.narg('email_at_issue')::text,
  sqlc.arg('auth_time')::timestamptz,
  sqlc.narg('session_id')::text,
  sqlc.arg('expires_at')::timestamptz,
  sqlc.arg('issuer')::text
)
RETURNING id::text AS id;

-- name: GetOIDCRefreshTokenByHash :one
SELECT
  t.id::text AS id,
  t.client_id,
  t.account_id::text AS account_id,
  t.token_hash,
  t.scopes,
  (COALESCE(t.email_at_issue, ''))::text AS email_at_issue,
  t.auth_time,
  (COALESCE(t.session_id, ''))::text AS session_id,
  (COALESCE(t.issuer, ''))::text AS issuer,
  t.issued_at,
  t.expires_at,
  t.revoked_at
FROM oidc_refresh_tokens t
WHERE t.token_hash = sqlc.arg('token_hash')::text;

-- name: RotateOIDCRefreshToken :one
-- 并发轮换单赢家：只有未撤销/未过期的旧行能被标记并给出新行。
UPDATE oidc_refresh_tokens
SET revoked_at     = now(),
    revoked_reason = 'rotated',
    rotated_to     = sqlc.arg('rotated_to')::text::uuid
WHERE id = sqlc.arg('id')::text::uuid
  AND revoked_at IS NULL
  AND expires_at > now()
RETURNING id::text AS id;

-- name: RevokeOIDCRefreshToken :execrows
UPDATE oidc_refresh_tokens
SET revoked_at     = COALESCE(revoked_at, now()),
    revoked_reason = sqlc.arg('reason')::text
WHERE id = sqlc.arg('id')::text::uuid
  AND revoked_at IS NULL;

-- name: RevokeOIDCRefreshTokensByAccountClient :execrows
UPDATE oidc_refresh_tokens
SET revoked_at     = COALESCE(revoked_at, now()),
    revoked_reason = sqlc.arg('reason')::text
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND revoked_at IS NULL
  AND (sqlc.narg('client_id')::text IS NULL OR client_id = sqlc.narg('client_id')::text);

-- name: RevokeOIDCRefreshTokensByAccount :execrows
UPDATE oidc_refresh_tokens
SET revoked_at     = COALESCE(revoked_at, now()),
    revoked_reason = sqlc.arg('reason')::text
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND revoked_at IS NULL;

-- name: PruneOIDCTokens :execrows
DELETE FROM oidc_access_tokens WHERE expires_at < now() - interval '1 day';

-- name: GetActiveOIDCConsent :one
SELECT c.scopes
FROM oidc_consents c
WHERE c.account_id = sqlc.arg('account_id')::text::uuid
  AND c.client_id = sqlc.arg('client_id')::text
  AND c.revoked_at IS NULL;

-- name: ListActiveOIDCConsentsByAccount :many
SELECT c.client_id,
       cl.name AS client_name,
       c.scopes,
       c.created_at,
       c.updated_at
FROM oidc_consents c
JOIN oidc_clients cl ON cl.client_id = c.client_id
WHERE c.account_id = sqlc.arg('account_id')::text::uuid
  AND c.revoked_at IS NULL
ORDER BY c.updated_at DESC, c.client_id;

-- name: ListBackchannelLogoutClientsByAccount :many
SELECT DISTINCT cl.client_id, cl.backchannel_logout_uri
FROM oidc_consents c
JOIN oidc_clients cl ON cl.client_id = c.client_id
WHERE c.account_id = sqlc.arg('account_id')::text::uuid
  AND c.revoked_at IS NULL
  AND cl.disabled = false
  AND cl.backchannel_logout_uri IS NOT NULL
ORDER BY cl.client_id;

-- name: UpsertOIDCConsent :exec
INSERT INTO oidc_consents (account_id, client_id, scopes)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('client_id')::text,
  sqlc.arg('scopes')::text[]
)
ON CONFLICT (account_id, client_id) DO UPDATE
SET scopes     = EXCLUDED.scopes,
    updated_at = now(),
    revoked_at = NULL;

-- name: RevokeOIDCConsent :execrows
UPDATE oidc_consents
SET revoked_at = now(), updated_at = now()
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND client_id = sqlc.arg('client_id')::text
  AND revoked_at IS NULL;

-- name: ListActiveOIDCConsents :many
SELECT c.client_id, c.scopes, c.created_at, c.updated_at
FROM oidc_consents c
WHERE c.account_id = sqlc.arg('account_id')::text::uuid
  AND c.revoked_at IS NULL
ORDER BY c.client_id;
