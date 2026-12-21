-- Personal API tokens. Only sha256 hashes are stored; these queries never
-- return `token_hash` to read paths (validation is the sole hash consumer).

-- name: ListAPITokens :many
SELECT
  k.id::text AS id,
  k.name,
  k.prefix,
  k.scopes,
  k.expires_at,
  k.last_used_at,
  k.revoked_at,
  k.created_at,
  CASE
    WHEN k.revoked_at IS NOT NULL THEN 'revoked'
    WHEN k.expires_at IS NOT NULL AND k.expires_at <= now() THEN 'expired'
    ELSE 'active'
  END::text AS derived_status
FROM api_tokens k
WHERE (
    sqlc.narg('account_id')::text IS NULL
    OR k.account_id = sqlc.narg('account_id')::text::uuid
  )
  AND (
    sqlc.narg('status')::text IS NULL
    OR (CASE
          WHEN k.revoked_at IS NOT NULL THEN 'revoked'
          WHEN k.expires_at IS NOT NULL AND k.expires_at <= now() THEN 'expired'
          ELSE 'active'
        END) = sqlc.narg('status')::text
  )
  AND (
    sqlc.narg('search')::text IS NULL
    OR k.name ILIKE '%' || sqlc.narg('search')::text || '%'
    OR k.prefix ILIKE '%' || sqlc.narg('search')::text || '%'
  )
ORDER BY k.created_at DESC, k.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET ((GREATEST(sqlc.arg('page')::int, 1) - 1) * sqlc.arg('page_size')::int);

-- name: CountAPITokens :one
SELECT count(*)::bigint AS total
FROM api_tokens k
WHERE (
    sqlc.narg('account_id')::text IS NULL
    OR k.account_id = sqlc.narg('account_id')::text::uuid
  )
  AND (
    sqlc.narg('status')::text IS NULL
    OR (CASE
          WHEN k.revoked_at IS NOT NULL THEN 'revoked'
          WHEN k.expires_at IS NOT NULL AND k.expires_at <= now() THEN 'expired'
          ELSE 'active'
        END) = sqlc.narg('status')::text
  )
  AND (
    sqlc.narg('search')::text IS NULL
    OR k.name ILIKE '%' || sqlc.narg('search')::text || '%'
    OR k.prefix ILIKE '%' || sqlc.narg('search')::text || '%'
  );

-- name: CreateAPIToken :one
-- issued_via distinguishes self-service PATs from CLI browser-approved tokens
-- (migration 0014). It gates console-only admin operations and never appears in
-- a response body.
INSERT INTO api_tokens (
  account_id, name, prefix, token_hash, scopes, expires_at, issued_via, created_at
)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('name')::text,
  sqlc.arg('prefix')::text,
  sqlc.arg('token_hash')::text,
  sqlc.arg('scopes')::text[],
  sqlc.narg('expires_at')::timestamptz,
  sqlc.arg('issued_via')::text,
  now()
)
RETURNING
  id::text AS id,
  name,
  prefix,
  scopes,
  expires_at,
  last_used_at,
  revoked_at,
  created_at;

-- name: RevokeAPIToken :one
-- Owner-scoped: the account id is part of the predicate so a caller cannot use
-- this query to revoke somebody else's token. Already-revoked rows yield none.
UPDATE api_tokens
SET revoked_at = now()
WHERE id = sqlc.arg('token_id')::text::uuid
  AND account_id = sqlc.arg('account_id')::text::uuid
  AND revoked_at IS NULL
RETURNING id::text AS id, name, prefix, revoked_at;

-- name: GetAPITokenByHash :one
-- Bearer authentication: hash lookup plus the account snapshot, in one round
-- trip. Revoked/expired/account-banned rows are returned (not filtered) so the
-- handler can pick the precise error code and write the right audit fact.
SELECT
  k.id::text AS id,
  k.account_id::text AS account_id,
  k.name,
  k.prefix,
  k.scopes,
  k.expires_at,
  k.revoked_at,
  k.last_used_at,
  k.created_at,
  CASE
    WHEN k.expires_at IS NOT NULL AND k.expires_at <= now() THEN 'expired'
    ELSE 'active'
  END::text AS token_status,
  a.username,
  a.display_name,
  a.kind,
  (COALESCE(a.parent_id::text, ''))::text AS parent_account_id,
  a.role,
  a.status AS account_status,
  a.must_change_password,
  a.initial_password_expires_at
FROM api_tokens k
JOIN accounts a ON a.id = k.account_id
WHERE k.token_hash = sqlc.arg('token_hash')::text;

-- name: TouchAPITokenLastUsed :execrows
UPDATE api_tokens
SET last_used_at = now()
WHERE id = sqlc.arg('token_id')::text::uuid
  AND revoked_at IS NULL;

-- name: RevokeAllAPITokensForAccount :execrows
-- Password changes revoke every PAT (accounts spec: credential rotation must
-- invalidate machine credentials too).
UPDATE api_tokens
SET revoked_at = now()
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND revoked_at IS NULL;

-- name: DeleteTokenAPIMemberTokensByAccount :execrows
-- Credential rotation (password reset/change/email reset) invalidates every
-- hm_ member device token issued to the account; otherwise a stolen token
-- survives the rotation for its 30-day TTL.
DELETE FROM token_api_member_tokens
WHERE member_account_id = sqlc.arg('account_id')::text::uuid;
