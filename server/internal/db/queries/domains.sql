-- Tenant domain queries. Uniqueness is enforced by partial unique indexes on
-- the `active` set; INSERT/UPDATE conflicts surface as PostgreSQL 23505 so the
-- handler can map them to E_DOMAIN_CONFLICT (no pre-check race is relied upon).

-- name: ListDomains :many
SELECT
  d.id::text AS id,
  d.account_id::text AS account_id,
  a.username,
  d.kind AS target_kind,
  d.target,
  d.service_slug,
  d.fqdn,
  d.status,
  d.cooldown_until,
  d.created_at,
  d.released_at,
  (COALESCE(d.released_by::text, ''))::text AS released_by,
  COALESCE(r.username, '')::text AS released_by_username
FROM domains d
JOIN accounts a ON a.id = d.account_id
LEFT JOIN accounts r ON r.id = d.released_by
WHERE (
    sqlc.narg('account_id')::text IS NULL
    OR d.account_id = sqlc.narg('account_id')::text::uuid
  )
  AND (sqlc.narg('status')::text IS NULL OR d.status = sqlc.narg('status')::text)
ORDER BY d.created_at DESC, d.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET ((GREATEST(sqlc.arg('page')::int, 1) - 1) * sqlc.arg('page_size')::int);

-- name: CountDomains :one
SELECT count(*)::bigint AS total
FROM domains d
WHERE (
    sqlc.narg('account_id')::text IS NULL
    OR d.account_id = sqlc.narg('account_id')::text::uuid
  )
  AND (sqlc.narg('status')::text IS NULL OR d.status = sqlc.narg('status')::text);

-- name: GetDomainByID :one
SELECT
  d.id::text AS id,
  d.account_id::text AS account_id,
  a.username,
  d.kind AS target_kind,
  d.target,
  d.service_slug,
  d.fqdn,
  d.status,
  d.cooldown_until,
  d.created_at,
  d.released_at,
  (COALESCE(d.released_by::text, ''))::text AS released_by,
  COALESCE(r.username, '')::text AS released_by_username
FROM domains d
JOIN accounts a ON a.id = d.account_id
LEFT JOIN accounts r ON r.id = d.released_by
WHERE d.id = sqlc.arg('domain_id')::text::uuid;

-- name: GetActiveDomainByFQDN :one
-- Friendly pre-check for "which account already owns this fqdn"; the unique
-- index remains the authoritative conflict guard.
SELECT
  d.id::text AS id,
  d.account_id::text AS account_id,
  a.username,
  d.fqdn,
  d.status,
  d.created_at
FROM domains d
JOIN accounts a ON a.id = d.account_id
WHERE d.fqdn = sqlc.arg('fqdn')::text
  AND d.status = 'active';

-- name: CreateDomain :one
INSERT INTO domains (account_id, kind, service_slug, fqdn, target, status, created_at)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('target_kind')::text,
  sqlc.arg('service_slug')::text,
  sqlc.arg('fqdn')::text,
  sqlc.narg('target')::text,
  'active',
  now()
)
RETURNING
  id::text AS id,
  account_id::text AS account_id,
  kind AS target_kind,
  target,
  service_slug,
  fqdn,
  status,
  cooldown_until,
  created_at,
  released_at,
  (COALESCE(released_by::text, ''))::text AS released_by;

-- name: ReleaseDomain :one
-- Only an active row can transition; a second release returns no row (handler
-- maps that to E_CONFLICT). The cooldown deadline is written at release time so
-- the cooldown check is a single indexed read.
UPDATE domains
SET status = 'released',
    released_at = now(),
    released_by = sqlc.narg('released_by')::text::uuid,
    cooldown_until = now() + (sqlc.arg('cooldown_days')::int * interval '1 day')
WHERE id = sqlc.arg('domain_id')::text::uuid
  AND status = 'active'
RETURNING
  id::text AS id,
  account_id::text AS account_id,
  kind AS target_kind,
  target,
  service_slug,
  fqdn,
  status,
  cooldown_until,
  created_at,
  released_at,
  (COALESCE(released_by::text, ''))::text AS released_by;

-- name: RevertDomainRelease :execrows
-- Gateway-sync compensation (fail-closed release): restore the active row.
UPDATE domains
SET status = 'active',
    released_at = NULL,
    released_by = NULL,
    cooldown_until = NULL
WHERE id = sqlc.arg('domain_id')::text::uuid
  AND status = 'released';

-- name: GetDomainCooldown :one
-- Latest release fact for a fqdn. No row = never released. The handler compares
-- `cooldown_until` with now() to derive `availableAt`.
SELECT
  d.fqdn,
  max(d.released_at)::timestamptz AS last_released_at,
  max(d.cooldown_until)::timestamptz AS cooldown_until
FROM domains d
WHERE d.fqdn = sqlc.arg('fqdn')::text
  AND d.status = 'released'
GROUP BY d.fqdn;

-- name: ListDomainServiceSlugs :many
-- Distinct service slugs that have ever been registered. This is usage data
-- for filter pickers; the *policy* whitelist stays a code/config constant
-- (packages/shared/src/site.ts SERVICE_SLUGS) and is not stored in the DB.
SELECT DISTINCT d.service_slug
FROM domains d
ORDER BY d.service_slug;
