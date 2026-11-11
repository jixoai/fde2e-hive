-- Tunnel channel queries. A channel row is active only while
-- status = 'active' AND expires_at > now(); the list exposes that derivation as
-- `effective_status` so the console never shows a stale "active" badge.
--
-- Quota *limits*, default expiry days and frps TLS ports are deployment config
-- (env), not database rows; only the usage counters are queried here.

-- name: ListTunnels :many
SELECT
  t.id::text AS id,
  t.account_id::text AS account_id,
  a.username,
  t.name,
  t.subdomain,
  t.target_host,
  t.target_port,
  t.status,
  CASE
    WHEN t.status = 'active' AND t.expires_at <= now() THEN 'expired'
    ELSE t.status
  END::text AS effective_status,
  t.expires_at,
  t.last_seen_at,
  t.created_at,
  t.revoked_at
FROM tunnels t
JOIN accounts a ON a.id = t.account_id
WHERE (
    sqlc.narg('account_id')::text IS NULL
    OR t.account_id = sqlc.narg('account_id')::text::uuid
  )
  AND (
    sqlc.narg('status')::text IS NULL
    OR (CASE
          WHEN t.status = 'active' AND t.expires_at <= now() THEN 'expired'
          ELSE t.status
        END) = sqlc.narg('status')::text
  )
  AND (
    sqlc.narg('search')::text IS NULL
    OR t.name ILIKE '%' || sqlc.narg('search')::text || '%'
    OR t.subdomain ILIKE '%' || sqlc.narg('search')::text || '%'
  )
ORDER BY t.created_at DESC, t.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET ((GREATEST(sqlc.arg('page')::int, 1) - 1) * sqlc.arg('page_size')::int);

-- name: CountTunnels :one
SELECT count(*)::bigint AS total
FROM tunnels t
WHERE (
    sqlc.narg('account_id')::text IS NULL
    OR t.account_id = sqlc.narg('account_id')::text::uuid
  )
  AND (
    sqlc.narg('status')::text IS NULL
    OR (CASE
          WHEN t.status = 'active' AND t.expires_at <= now() THEN 'expired'
          ELSE t.status
        END) = sqlc.narg('status')::text
  )
  AND (
    sqlc.narg('search')::text IS NULL
    OR t.name ILIKE '%' || sqlc.narg('search')::text || '%'
    OR t.subdomain ILIKE '%' || sqlc.narg('search')::text || '%'
  );

-- name: GetTunnelByID :one
-- Returns the row without authorization filters; the handler enforces
-- owner-or-admin visibility before rendering it.
SELECT
  t.id::text AS id,
  t.account_id::text AS account_id,
  a.username,
  t.name,
  t.subdomain,
  t.target_host,
  t.target_port,
  t.status,
  CASE
    WHEN t.status = 'active' AND t.expires_at <= now() THEN 'expired'
    ELSE t.status
  END::text AS effective_status,
  t.expires_at,
  t.last_seen_at,
  t.created_at,
  t.revoked_at
FROM tunnels t
JOIN accounts a ON a.id = t.account_id
WHERE t.id = sqlc.arg('tunnel_id')::text::uuid;

-- name: CreateTunnel :one
-- The active-subdomain and active-(account, name) partial unique indexes are the
-- authoritative conflict guards (23505 -> E_TUNNEL_CONFLICT).
INSERT INTO tunnels (
  account_id, name, subdomain, token_hash, target_host, target_port,
  status, expires_at, created_at
)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('name')::text,
  sqlc.arg('subdomain')::text,
  sqlc.arg('token_hash')::text,
  sqlc.arg('target_host')::text,
  sqlc.arg('target_port')::int,
  'active',
  sqlc.arg('expires_at')::timestamptz,
  now()
)
RETURNING
  id::text AS id,
  account_id::text AS account_id,
  name,
  subdomain,
  target_host,
  target_port,
  status,
  CASE
    WHEN status = 'active' AND expires_at <= now() THEN 'expired'
    ELSE status
  END::text AS effective_status,
  expires_at,
  last_seen_at,
  created_at,
  revoked_at;

-- name: RevokeTunnel :one
-- Idempotence is a handler decision: an already revoked row yields no row here.
UPDATE tunnels
SET status = 'revoked', revoked_at = now()
WHERE id = sqlc.arg('tunnel_id')::text::uuid
  AND status = 'active'
RETURNING
  id::text AS id,
  account_id::text AS account_id,
  name,
  subdomain,
  target_host,
  target_port,
  status,
  'revoked'::text AS effective_status,
  expires_at,
  last_seen_at,
  created_at,
  revoked_at;

-- name: GetTunnelQuotaUsage :one
-- Counters used by both GET /api/tunnels/options and the create-time quota
-- check (inside the same transaction as CreateTunnel).
SELECT
  (
    SELECT count(*) FROM tunnels t
    WHERE t.account_id = sqlc.arg('account_id')::text::uuid
      AND t.status = 'active' AND t.expires_at > now()
  )::bigint AS active_count,
  (
    SELECT count(*) FROM tunnels t
    WHERE t.account_id = sqlc.arg('account_id')::text::uuid
      AND t.created_at > now() - interval '24 hours'
  )::bigint AS created_last_24h;
