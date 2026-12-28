-- Admin account management (list/detail/ban/unban/reset/role/create) and the
-- sub-account views. IDs cross the HTTP boundary as text; UUID casts live here.
--
-- Authorization is intentionally NOT encoded in these queries: handlers decide
-- whether the caller may admin/view the row (design: "业务判断在处理器层").

-- name: ListAccountsAdmin :many
SELECT
  a.id::text AS id,
  a.username,
  a.display_name,
  a.kind,
  (COALESCE(a.parent_id::text, ''))::text AS parent_account_id,
  p.username AS parent_username,
  a.role,
  a.status,
  a.must_change_password,
  a.initial_password_expires_at,
  a.created_via,
  (COALESCE(a.created_by::text, ''))::text AS created_by,
  a.created_at,
  a.updated_at,
  c.expires_at AS credential_expires_at
FROM accounts a
LEFT JOIN accounts p ON p.id = a.parent_id
LEFT JOIN credentials c ON c.account_id = a.id AND c.provider = 'password'
WHERE a.kind IN ('personal', 'sub')
  AND (
    sqlc.narg('search')::text IS NULL
    OR a.username ILIKE '%' || sqlc.narg('search')::text || '%'
    OR a.display_name ILIKE '%' || sqlc.narg('search')::text || '%'
  )
  AND (sqlc.narg('role')::text IS NULL OR a.role = sqlc.narg('role')::text)
  AND (sqlc.narg('status')::text IS NULL OR a.status = sqlc.narg('status')::text)
  AND (sqlc.narg('kind')::text IS NULL OR a.kind = sqlc.narg('kind')::text)
  AND (
    sqlc.narg('parent_account_id')::text IS NULL
    OR a.parent_id = sqlc.narg('parent_account_id')::text::uuid
  )
ORDER BY a.created_at DESC, a.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET ((GREATEST(sqlc.arg('page')::int, 1) - 1) * sqlc.arg('page_size')::int);

-- name: CountAccountsAdmin :one
SELECT count(*)::bigint AS total
FROM accounts a
WHERE a.kind IN ('personal', 'sub')
  AND (
    sqlc.narg('search')::text IS NULL
    OR a.username ILIKE '%' || sqlc.narg('search')::text || '%'
    OR a.display_name ILIKE '%' || sqlc.narg('search')::text || '%'
  )
  AND (sqlc.narg('role')::text IS NULL OR a.role = sqlc.narg('role')::text)
  AND (sqlc.narg('status')::text IS NULL OR a.status = sqlc.narg('status')::text)
  AND (sqlc.narg('kind')::text IS NULL OR a.kind = sqlc.narg('kind')::text)
  AND (
    sqlc.narg('parent_account_id')::text IS NULL
    OR a.parent_id = sqlc.narg('parent_account_id')::text::uuid
  );

-- name: GetAccountAdminByID :one
SELECT
  a.id::text AS id,
  a.username,
  a.display_name,
  a.kind,
  (COALESCE(a.parent_id::text, ''))::text AS parent_account_id,
  p.username AS parent_username,
  a.role,
  a.status,
  a.must_change_password,
  a.initial_password_expires_at,
  a.created_via,
  (COALESCE(a.created_by::text, ''))::text AS created_by,
  a.created_at,
  a.updated_at,
  c.expires_at AS credential_expires_at
FROM accounts a
LEFT JOIN accounts p ON p.id = a.parent_id
LEFT JOIN credentials c ON c.account_id = a.id AND c.provider = 'password'
WHERE a.id = sqlc.arg('account_id')::text::uuid;

-- name: CreateAccount :one
-- One round trip: account row + password credential. `created_via` is an input
-- so open/invite/internal registration can share the statement. The optional
-- initial password expiry is mirrored onto the credential row (expired initial
-- passwords must be rejected at login).
WITH created AS (
  INSERT INTO accounts (
    username, display_name, kind, parent_id, role, status,
    must_change_password, initial_password_expires_at, created_via, created_by,
    created_at, updated_at
  )
  VALUES (
    sqlc.arg('username')::text,
    sqlc.arg('display_name')::text,
    sqlc.arg('kind')::text,
    sqlc.narg('parent_account_id')::text::uuid,
    sqlc.arg('role')::text,
    'active',
    sqlc.arg('must_change_password')::boolean,
    sqlc.narg('initial_password_expires_at')::timestamptz,
    sqlc.arg('created_via')::text,
    sqlc.narg('created_by')::text::uuid,
    now(), now()
  )
  RETURNING id, username, display_name, kind, parent_id, role, status,
            must_change_password, initial_password_expires_at, created_via,
            created_by, created_at, updated_at
),
credential AS (
  INSERT INTO credentials (account_id, provider, password_hash, expires_at, created_at, updated_at)
  SELECT c.id, 'password', sqlc.arg('password_hash')::text,
         sqlc.narg('initial_password_expires_at')::timestamptz, now(), now()
  FROM created c
)
SELECT
  c.id::text AS id,
  c.username,
  c.display_name,
  c.kind,
  (COALESCE(c.parent_id::text, ''))::text AS parent_account_id,
  c.role,
  c.status,
  c.must_change_password,
  c.initial_password_expires_at,
  c.created_via,
  (COALESCE(c.created_by::text, ''))::text AS created_by,
  c.created_at,
  c.updated_at
FROM created c;

-- name: BanAccount :one
UPDATE accounts
SET status = 'banned', updated_at = now()
WHERE id = sqlc.arg('account_id')::text::uuid
  AND status = 'active'
RETURNING id::text AS id, username, role, status, updated_at;

-- name: UnbanAccount :one
UPDATE accounts
SET status = 'active', updated_at = now()
WHERE id = sqlc.arg('account_id')::text::uuid
  AND status = 'banned'
RETURNING id::text AS id, username, role, status, updated_at;

-- name: DeleteSessionsByAccount :execrows
-- Ban and password reset revoke every live session in the same transaction.
DELETE FROM sessions
WHERE account_id = sqlc.arg('account_id')::text::uuid;

-- name: DeleteOtherSessionsByAccount :execrows
-- Self-service password change keeps the current session and revokes the rest.
DELETE FROM sessions
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND token_hash <> sqlc.arg('keep_token_hash')::text;

-- name: GetPasswordCredential :one
SELECT account_id::text AS account_id, password_hash, expires_at, updated_at
FROM credentials
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND provider = 'password';

-- name: UpdatePassword :one
-- Self-service rotation: replaces the hash, clears the initial-password expiry,
-- and leaves the forced-change flow. Returns no row when the account/credential
-- is missing (handler decides 401/500).
WITH updated_credential AS (
  UPDATE credentials
  SET password_hash = sqlc.arg('password_hash')::text,
      expires_at = NULL,
      updated_at = now()
  WHERE account_id = sqlc.arg('account_id')::text::uuid
    AND provider = 'password'
  RETURNING account_id
)
UPDATE accounts a
SET must_change_password = false,
    initial_password_expires_at = NULL,
    updated_at = now()
WHERE a.id = sqlc.arg('account_id')::text::uuid
  AND EXISTS (SELECT 1 FROM updated_credential)
RETURNING a.id::text AS id, a.username, a.must_change_password, a.updated_at;

-- name: ResetInitialPassword :one
-- Upserts the password credential and flips the account back into the forced
-- password-change flow. Returns no row when the account does not exist.
WITH updated_credential AS (
  INSERT INTO credentials (account_id, provider, password_hash, expires_at, created_at, updated_at)
  SELECT a.id, 'password', sqlc.arg('password_hash')::text,
         sqlc.arg('initial_password_expires_at')::timestamptz, now(), now()
  FROM accounts a
  WHERE a.id = sqlc.arg('account_id')::text::uuid
  ON CONFLICT (account_id, provider) DO UPDATE
    SET password_hash = EXCLUDED.password_hash,
        expires_at = EXCLUDED.expires_at,
        updated_at = now()
  RETURNING account_id
)
UPDATE accounts a
SET must_change_password = true,
    initial_password_expires_at = sqlc.arg('initial_password_expires_at')::timestamptz,
    updated_at = now()
WHERE a.id = sqlc.arg('account_id')::text::uuid
  AND EXISTS (SELECT 1 FROM updated_credential)
RETURNING a.id::text AS id, a.username, a.must_change_password,
          a.initial_password_expires_at, a.updated_at;

-- name: UpdateAccountRole :one
UPDATE accounts
SET role = sqlc.arg('role')::text, updated_at = now()
WHERE id = sqlc.arg('account_id')::text::uuid
RETURNING id::text AS id, username, role, status, updated_at;

-- name: ListSubAccounts :many
SELECT
  a.id::text AS id,
  a.username,
  a.display_name,
  (COALESCE(a.parent_id::text, ''))::text AS parent_account_id,
  p.username AS parent_username,
  a.role,
  a.status,
  a.must_change_password,
  a.initial_password_expires_at,
  a.created_via,
  (COALESCE(a.created_by::text, ''))::text AS created_by,
  a.created_at,
  a.updated_at
FROM accounts a
LEFT JOIN accounts p ON p.id = a.parent_id
WHERE a.kind = 'sub'
  AND (
    sqlc.narg('parent_account_id')::text IS NULL
    OR a.parent_id = sqlc.narg('parent_account_id')::text::uuid
  )
  AND (
    sqlc.narg('search')::text IS NULL
    OR a.username ILIKE '%' || sqlc.narg('search')::text || '%'
    OR a.display_name ILIKE '%' || sqlc.narg('search')::text || '%'
  )
ORDER BY a.created_at DESC, a.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET ((GREATEST(sqlc.arg('page')::int, 1) - 1) * sqlc.arg('page_size')::int);

-- name: CountSubAccounts :one
SELECT count(*)::bigint AS total
FROM accounts a
WHERE a.kind = 'sub'
  AND (
    sqlc.narg('parent_account_id')::text IS NULL
    OR a.parent_id = sqlc.narg('parent_account_id')::text::uuid
  )
  AND (
    sqlc.narg('search')::text IS NULL
    OR a.username ILIKE '%' || sqlc.narg('search')::text || '%'
    OR a.display_name ILIKE '%' || sqlc.narg('search')::text || '%'
  );

-- name: AcquireSubAccountQuotaLock :exec
-- Serializes "count children then create" for one parent account. Transaction
-- scoped; callers must already be inside db.WithTx.
SELECT pg_advisory_xact_lock(hashtext(sqlc.arg('parent_account_id')::text));

-- name: ListDirectCapabilityGrants :many
-- Direct (non-inherited) grants, including expired rows: the admin capability
-- editor must show what is stored, not only what is effective.
SELECT
  g.capability_slug AS slug,
  d.name,
  d.description,
  d.group_key,
  g.source,
  g.expires_at,
  (COALESCE(g.granted_by::text, ''))::text AS granted_by,
  g.created_at
FROM capability_grants g
JOIN capability_definitions d ON d.slug = g.capability_slug
WHERE g.account_id = sqlc.arg('account_id')::text::uuid
ORDER BY d.group_key, g.capability_slug;

-- name: ListDirectCapabilityGrantsForAccounts :many
-- Batch variant for the admin account list (avoids N+1 when rendering the
-- capability badges of a page of accounts). Includes expired rows.
SELECT
  g.account_id::text AS account_id,
  g.capability_slug AS slug,
  d.name,
  d.group_key,
  g.source,
  g.expires_at
FROM capability_grants g
JOIN capability_definitions d ON d.slug = g.capability_slug
WHERE g.account_id::text = ANY (sqlc.arg('account_ids')::text[])
ORDER BY g.account_id, d.group_key, g.capability_slug;

-- name: UpsertCapabilityGrants :many
-- Batch upsert for "replace the whole set" semantics. `grants` is a JSON array
-- of {slug, source, expiresAt} records; the unique (account_id, slug) row makes
-- repeated puts idempotent. Capability existence is enforced by the FK.
INSERT INTO capability_grants (
  account_id, capability_slug, source, expires_at, granted_by, created_at
)
SELECT
  sqlc.arg('account_id')::text::uuid,
  g.slug,
  COALESCE(g.source, 'manual'),
  g.expires_at,
  sqlc.narg('granted_by')::text::uuid,
  now()
FROM jsonb_to_recordset(sqlc.arg('grants')::jsonb)
  AS g(slug text, source text, expires_at timestamptz)
ON CONFLICT (account_id, capability_slug) DO UPDATE
  SET source = EXCLUDED.source,
      expires_at = EXCLUDED.expires_at,
      granted_by = EXCLUDED.granted_by
RETURNING capability_slug AS slug, source, expires_at;

-- name: DeleteCapabilityGrantsNotIn :execrows
-- Removes direct grants absent from the desired set. An empty keep list removes
-- every direct grant (the caller decides whether that is allowed).
DELETE FROM capability_grants
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND NOT (capability_slug = ANY (sqlc.arg('keep_slugs')::text[]));

-- name: DeleteCapabilityGrant :execrows
DELETE FROM capability_grants
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND capability_slug = sqlc.arg('capability_slug')::text;
