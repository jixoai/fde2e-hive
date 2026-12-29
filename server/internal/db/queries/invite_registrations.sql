-- Invite registration lifecycle and redemption. The persisted status is only
-- active|revoked; expiry and exhaustion are derived from timestamps/counters so
-- the console never needs a sweep job to show the truth.

-- name: ListInviteRegistrations :many
SELECT
  i.id::text AS id,
  i.code_hint,
  (COALESCE(i.created_by::text, ''))::text AS created_by,
  COALESCE(c.username, '')::text AS created_by_username,
  i.status AS stored_status,
  CASE
    WHEN i.status = 'revoked' THEN 'revoked'
    WHEN i.expires_at IS NOT NULL AND i.expires_at <= now() THEN 'expired'
    WHEN i.used_count >= i.max_uses THEN 'exhausted'
    ELSE 'active'
  END::text AS derived_status,
  i.max_uses,
  i.used_count,
  i.grant_slugs,
  i.expires_at,
  i.created_at
FROM invite_registrations i
LEFT JOIN accounts c ON c.id = i.created_by
WHERE (
    sqlc.narg('status')::text IS NULL
    OR (CASE
          WHEN i.status = 'revoked' THEN 'revoked'
          WHEN i.expires_at IS NOT NULL AND i.expires_at <= now() THEN 'expired'
          WHEN i.used_count >= i.max_uses THEN 'exhausted'
          ELSE 'active'
        END) = sqlc.narg('status')::text
  )
ORDER BY i.created_at DESC, i.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET ((GREATEST(sqlc.arg('page')::int, 1) - 1) * sqlc.arg('page_size')::int);

-- name: CountInviteRegistrations :one
SELECT count(*)::bigint AS total
FROM invite_registrations i
WHERE (
    sqlc.narg('status')::text IS NULL
    OR (CASE
          WHEN i.status = 'revoked' THEN 'revoked'
          WHEN i.expires_at IS NOT NULL AND i.expires_at <= now() THEN 'expired'
          WHEN i.used_count >= i.max_uses THEN 'exhausted'
          ELSE 'active'
        END) = sqlc.narg('status')::text
  );

-- name: CreateInviteRegistration :one
INSERT INTO invite_registrations (
  code_hash, code_hint, created_by, status, max_uses, grant_slugs, expires_at, created_at,
  realm, template_id, org_id
)
VALUES (
  sqlc.arg('code_hash')::text,
  sqlc.arg('code_hint')::text,
  sqlc.narg('created_by')::text::uuid,
  'active',
  sqlc.arg('max_uses')::int,
  COALESCE(sqlc.arg('grant_slugs')::text[], '{}'::text[]),
  sqlc.narg('expires_at')::timestamptz,
  now(),
  sqlc.arg('realm')::text,
  sqlc.narg('template_id')::text::uuid,
  sqlc.narg('org_id')::text::uuid
)
RETURNING
  id::text AS id,
  code_hint,
  (COALESCE(created_by::text, ''))::text AS created_by,
  status AS stored_status,
  'active'::text AS derived_status,
  max_uses,
  used_count,
  grant_slugs,
  expires_at,
  created_at,
  realm;

-- name: GetInviteRegistrationByID :one
SELECT
  i.id::text AS id,
  i.code_hint,
  (COALESCE(i.created_by::text, ''))::text AS created_by,
  COALESCE(c.username, '')::text AS created_by_username,
  i.status AS stored_status,
  CASE
    WHEN i.status = 'revoked' THEN 'revoked'
    WHEN i.expires_at IS NOT NULL AND i.expires_at <= now() THEN 'expired'
    WHEN i.used_count >= i.max_uses THEN 'exhausted'
    ELSE 'active'
  END::text AS derived_status,
  i.max_uses,
  i.used_count,
  i.grant_slugs,
  i.expires_at,
  i.created_at,
  i.realm,
  (COALESCE(i.template_id::text, ''))::text AS template_id,
  (COALESCE(i.org_id::text, ''))::text AS org_id
FROM invite_registrations i
LEFT JOIN accounts c ON c.id = i.created_by
WHERE i.id = sqlc.arg('invite_registration_id')::text::uuid;

-- name: RevokeInviteRegistration :one
UPDATE invite_registrations
SET status = 'revoked'
WHERE id = sqlc.arg('invite_registration_id')::text::uuid
  AND status = 'active'
RETURNING
  id::text AS id,
  code_hint,
  (COALESCE(created_by::text, ''))::text AS created_by,
  status AS stored_status,
  'revoked'::text AS derived_status,
  max_uses,
  used_count,
  grant_slugs,
  expires_at,
  created_at;

-- name: GetInviteRegistrationByCodeHashForUpdate :one
-- Row lock for redemption. The caller validates derived status after acquiring
-- the lock, then increments used_count and inserts the redemption record inside
-- the same transaction; concurrent redemptions serialize here.
SELECT
  i.id::text AS id,
  i.code_hash,
  i.code_hint,
  (COALESCE(i.created_by::text, ''))::text AS created_by,
  i.status AS stored_status,
  CASE
    WHEN i.status = 'revoked' THEN 'revoked'
    WHEN i.expires_at IS NOT NULL AND i.expires_at <= now() THEN 'expired'
    WHEN i.used_count >= i.max_uses THEN 'exhausted'
    ELSE 'active'
  END::text AS derived_status,
  i.max_uses,
  i.used_count,
  i.grant_slugs,
  i.expires_at,
  i.created_at,
  i.realm,
  (COALESCE(i.template_id::text, ''))::text AS template_id,
  (COALESCE(i.org_id::text, ''))::text AS org_id
FROM invite_registrations i
WHERE i.code_hash = sqlc.arg('code_hash')::text
FOR UPDATE;

-- name: IncrementInviteRegistrationUsedCount :one
-- Conditional increment: even if a caller skipped the lock, the used_count
-- guard plus the redemption primary key prevent over-redemption.
UPDATE invite_registrations
SET used_count = used_count + 1
WHERE id = sqlc.arg('invite_registration_id')::text::uuid
  AND status = 'active'
  AND (expires_at IS NULL OR expires_at > now())
  AND used_count < max_uses
RETURNING id::text AS id, used_count, max_uses;

-- name: InsertInviteRegistrationRedemption :exec
INSERT INTO invite_registration_redemptions (invite_registration_id, account_id, ip)
VALUES (
  sqlc.arg('invite_registration_id')::text::uuid,
  sqlc.arg('account_id')::text::uuid,
  sqlc.narg('ip')::text::inet
);

-- name: InsertInviteRegistrationGrants :execrows
-- Materializes the invite registration's preset capability slugs onto the new account.
-- Existing direct grants (e.g. a manual grant) are preserved, never downgraded.
INSERT INTO capability_grants (
  account_id, capability_slug, source, expires_at, granted_by, created_at
)
SELECT
  sqlc.arg('account_id')::text::uuid,
  slug,
  'invite',
  NULL,
  NULL,
  now()
FROM invite_registrations i
CROSS JOIN LATERAL unnest(i.grant_slugs) AS slug
WHERE i.id = sqlc.arg('invite_registration_id')::text::uuid
ON CONFLICT (account_id, capability_slug) DO NOTHING;
