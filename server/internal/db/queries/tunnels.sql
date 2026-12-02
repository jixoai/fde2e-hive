-- Tunnel queries. A row is "effectively active" only while status='active'
-- AND (expires_at IS NULL OR expires_at > now()); list/detail expose that as
-- `effective_status`, and the resolver/bandwidth sums use the same predicate.
--
-- Uniqueness is enforced by partial unique indexes on the active set; INSERT /
-- UPDATE conflicts surface as PostgreSQL 23505 and the handler maps them to
-- E_CONFLICT (no pre-check race is relied upon).
--
-- Wave 1b: tunnel TCP rows carry a frps `remote_port` (active-set unique); the
-- site gateway query excludes protocol='tcp' because TCP never traverses the
-- HTTP vhost.

-- name: ListTunnels :many
-- effective_bandwidth_kbps mirrors internal/bandwidth.Pool.EffectiveKbps: fixed
-- rows expose their reservation; elastic rows expose their current share of the
-- account's shared pool (max(0, total - turn - Σ fixed) × weight / Σ weights),
-- recomputed on every read so a list always reflects the current allocation.
SELECT
  e.id::text AS id,
  e.account_id::text AS account_id,
  a.username,
  e.label,
  e.fqdn,
  e.mode,
  e.protocol,
  e.target_url,
  e.upstream_path_mode,
  e.target_host,
  e.target_port,
  e.remote_port,
  e.bandwidth_kbps,
  e.bandwidth_mode,
  e.bandwidth_weight,
  (CASE
    WHEN e.bandwidth_mode = 'fixed' THEN e.bandwidth_kbps
    WHEN pool.elastic_weight_total IS NULL OR pool.elastic_weight_total = 0 THEN 0
    ELSE (
      GREATEST(0, a.bandwidth_kbps - a.turn_bandwidth_kbps - COALESCE(pool.fixed_kbps, 0))
      * e.bandwidth_weight
      / pool.elastic_weight_total
    )::int
  END)::int AS effective_bandwidth_kbps,
  e.expires_at,
  e.status,
  (CASE
    WHEN e.status = 'active' AND e.expires_at IS NOT NULL AND e.expires_at <= now() THEN 'expired'
    ELSE e.status
  END)::text AS effective_status,
  e.created_at,
  e.revoked_at,
  e.last_seen_at
FROM tunnel_endpoints e
JOIN accounts a ON a.id = e.account_id
JOIN LATERAL (
  SELECT
    COALESCE(sum(x.bandwidth_kbps) FILTER (WHERE x.bandwidth_mode = 'fixed'), 0)::bigint AS fixed_kbps,
    COALESCE(sum(x.bandwidth_weight) FILTER (WHERE x.bandwidth_mode = 'elastic'), 0)::bigint AS elastic_weight_total
  FROM tunnel_endpoints x
  WHERE x.account_id = e.account_id
    AND x.status = 'active'
    AND (x.expires_at IS NULL OR x.expires_at > now())
) pool ON TRUE
WHERE (
    sqlc.narg('account_id')::text IS NULL
    OR e.account_id = sqlc.narg('account_id')::text::uuid
  )
  AND (
    sqlc.narg('status')::text IS NULL
    OR (CASE
          WHEN e.status = 'active' AND e.expires_at IS NOT NULL AND e.expires_at <= now() THEN 'expired'
          ELSE e.status
        END) = sqlc.narg('status')::text
  )
  AND (sqlc.narg('mode')::text IS NULL OR e.mode = sqlc.narg('mode')::text)
  AND (
    sqlc.narg('search')::text IS NULL
    OR e.label ILIKE '%' || sqlc.narg('search')::text || '%'
    OR e.fqdn ILIKE '%' || sqlc.narg('search')::text || '%'
    OR COALESCE(e.target_url, '') ILIKE '%' || sqlc.narg('search')::text || '%'
    OR COALESCE(e.target_host, '') ILIKE '%' || sqlc.narg('search')::text || '%'
    OR COALESCE(e.remote_port::text, '') ILIKE '%' || sqlc.narg('search')::text || '%'
  )
ORDER BY e.created_at DESC, e.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET ((GREATEST(sqlc.arg('page')::int, 1) - 1) * sqlc.arg('page_size')::int);

-- name: CountTunnels :one
SELECT count(*)::bigint AS total
FROM tunnel_endpoints e
WHERE (
    sqlc.narg('account_id')::text IS NULL
    OR e.account_id = sqlc.narg('account_id')::text::uuid
  )
  AND (
    sqlc.narg('status')::text IS NULL
    OR (CASE
          WHEN e.status = 'active' AND e.expires_at IS NOT NULL AND e.expires_at <= now() THEN 'expired'
          ELSE e.status
        END) = sqlc.narg('status')::text
  )
  AND (sqlc.narg('mode')::text IS NULL OR e.mode = sqlc.narg('mode')::text)
  AND (
    sqlc.narg('search')::text IS NULL
    OR e.label ILIKE '%' || sqlc.narg('search')::text || '%'
    OR e.fqdn ILIKE '%' || sqlc.narg('search')::text || '%'
    OR COALESCE(e.target_url, '') ILIKE '%' || sqlc.narg('search')::text || '%'
    OR COALESCE(e.target_host, '') ILIKE '%' || sqlc.narg('search')::text || '%'
    OR COALESCE(e.remote_port::text, '') ILIKE '%' || sqlc.narg('search')::text || '%'
  );

-- name: GetTunnelByID :one
-- Returns the row without authorization filters; the handler enforces
-- owner-or-admin visibility before rendering it.
SELECT
  e.id::text AS id,
  e.account_id::text AS account_id,
  a.username,
  e.label,
  e.fqdn,
  e.mode,
  e.protocol,
  e.target_url,
  e.upstream_path_mode,
  e.target_host,
  e.target_port,
  e.remote_port,
  e.bandwidth_kbps,
  e.bandwidth_mode,
  e.bandwidth_weight,
  (CASE
    WHEN e.bandwidth_mode = 'fixed' THEN e.bandwidth_kbps
    WHEN pool.elastic_weight_total IS NULL OR pool.elastic_weight_total = 0 THEN 0
    ELSE (
      GREATEST(0, a.bandwidth_kbps - a.turn_bandwidth_kbps - COALESCE(pool.fixed_kbps, 0))
      * e.bandwidth_weight
      / pool.elastic_weight_total
    )::int
  END)::int AS effective_bandwidth_kbps,
  e.expires_at,
  e.status,
  (CASE
    WHEN e.status = 'active' AND e.expires_at IS NOT NULL AND e.expires_at <= now() THEN 'expired'
    ELSE e.status
  END)::text AS effective_status,
  e.created_at,
  e.revoked_at,
  e.last_seen_at
FROM tunnel_endpoints e
JOIN accounts a ON a.id = e.account_id
JOIN LATERAL (
  SELECT
    COALESCE(sum(x.bandwidth_kbps) FILTER (WHERE x.bandwidth_mode = 'fixed'), 0)::bigint AS fixed_kbps,
    COALESCE(sum(x.bandwidth_weight) FILTER (WHERE x.bandwidth_mode = 'elastic'), 0)::bigint AS elastic_weight_total
  FROM tunnel_endpoints x
  WHERE x.account_id = e.account_id
    AND x.status = 'active'
    AND (x.expires_at IS NULL OR x.expires_at > now())
) pool ON TRUE
WHERE e.id = sqlc.arg('tunnel_id')::text::uuid;

-- name: GetActiveTunnelByFQDN :one
-- Site-gateway hot path: one row per public host, only when both the tunnel
-- and its owning account are active and the tunnel is not expired. TCP
-- tunnel rows are excluded: they are exposed by frps remote_port, not the
-- HTTP vhost.
SELECT
  e.id::text AS id,
  e.account_id::text AS account_id,
  e.mode,
  COALESCE(e.target_url, '')::text AS target_url,
  e.upstream_path_mode,
  COALESCE(e.target_host, '')::text AS target_host,
  COALESCE(e.target_port, 0)::int AS target_port
FROM tunnel_endpoints e
JOIN accounts a ON a.id = e.account_id
WHERE e.fqdn = sqlc.arg('fqdn')::text
  AND e.status = 'active'
  AND e.protocol <> 'tcp'
  AND (e.expires_at IS NULL OR e.expires_at > now())
  AND a.status = 'active';

-- name: GetTunnelAuthByID :one
-- frps plugin auth snapshot: only tunnel-mode rows carry a token + local target.
-- The canonical frps subdomain is the first label of the stored fqdn
-- (`<label>-<username>`), so the data plane never re-derives the naming
-- convention and always agrees with the site gateway's routing key.
--
-- effective_bandwidth_kbps is what the plugin hands frps as bandwidth_limit:
-- fixed rows advertise their reservation, elastic rows advertise the share that
-- is valid at proxy registration time (frps rebuilds the limiter on reconnect,
-- so weight/reservation changes take effect on the next frpc connection).
-- The arithmetic and predicate are the same as ListTunnels/GetTunnelByID
-- and internal/bandwidth.Pool.EffectiveKbps.
SELECT
  e.id::text AS id,
  e.account_id::text AS account_id,
  a.username,
  e.label,
  split_part(e.fqdn, '.', 1)::text AS subdomain,
  e.fqdn,
  e.mode,
  e.protocol,
  e.token_hash,
  COALESCE(e.target_host, '')::text AS target_host,
  COALESCE(e.target_port, 0)::int AS target_port,
  COALESCE(e.remote_port, 0)::int AS remote_port,
  e.bandwidth_kbps,
  e.bandwidth_mode,
  e.bandwidth_weight,
  (CASE
    WHEN e.bandwidth_mode = 'fixed' THEN e.bandwidth_kbps
    WHEN pool.elastic_weight_total IS NULL OR pool.elastic_weight_total = 0 THEN 0
    ELSE (
      GREATEST(0, a.bandwidth_kbps - a.turn_bandwidth_kbps - COALESCE(pool.fixed_kbps, 0))
      * e.bandwidth_weight
      / pool.elastic_weight_total
    )::int
  END)::int AS effective_bandwidth_kbps,
  e.status,
  e.expires_at,
  a.status AS account_status
FROM tunnel_endpoints e
JOIN accounts a ON a.id = e.account_id
JOIN LATERAL (
  SELECT
    COALESCE(sum(x.bandwidth_kbps) FILTER (WHERE x.bandwidth_mode = 'fixed'), 0)::bigint AS fixed_kbps,
    COALESCE(sum(x.bandwidth_weight) FILTER (WHERE x.bandwidth_mode = 'elastic'), 0)::bigint AS elastic_weight_total
  FROM tunnel_endpoints x
  WHERE x.account_id = e.account_id
    AND x.status = 'active'
    AND (x.expires_at IS NULL OR x.expires_at > now())
) pool ON TRUE
WHERE e.id = sqlc.arg('tunnel_id')::text::uuid
  AND e.mode = 'tunnel';

-- name: GetActiveTunnelByAccountLabel :one
-- Friendly pre-check for "same account already owns this label"; the partial
-- unique index remains the authoritative conflict guard.
SELECT e.id::text AS id, e.status
FROM tunnel_endpoints e
WHERE e.account_id = sqlc.arg('account_id')::text::uuid
  AND e.label = sqlc.arg('label')::text
  AND e.status = 'active';

-- name: ListActiveTunnelTCPPorts :many
-- TCP port allocator: the caller holds a global advisory lock and picks the
-- lowest free port in the configured range. The partial unique index remains
-- the authoritative race guard.
SELECT remote_port
FROM tunnel_endpoints
WHERE status = 'active'
  AND remote_port IS NOT NULL
ORDER BY remote_port;

-- name: CreateTunnel :one
INSERT INTO tunnel_endpoints (
  account_id, label, fqdn, mode, protocol, target_url, upstream_path_mode,
  target_host, target_port, remote_port, token_hash, token_sealed,
  bandwidth_kbps, bandwidth_mode, bandwidth_weight, expires_at, status, created_at
)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('label')::text,
  sqlc.arg('fqdn')::text,
  sqlc.arg('mode')::text,
  sqlc.arg('protocol')::text,
  sqlc.narg('target_url')::text,
  sqlc.arg('upstream_path_mode')::text,
  sqlc.narg('target_host')::text,
  sqlc.narg('target_port')::int,
  sqlc.narg('remote_port')::int,
  sqlc.narg('token_hash')::text,
  sqlc.narg('token_sealed')::bytea,
  sqlc.arg('bandwidth_kbps')::int,
  sqlc.arg('bandwidth_mode')::text,
  sqlc.arg('bandwidth_weight')::int,
  sqlc.narg('expires_at')::timestamptz,
  'active',
  now()
)
RETURNING
  id::text AS id,
  account_id::text AS account_id,
  label,
  fqdn,
  mode,
  protocol,
  target_url,
  upstream_path_mode,
  target_host,
  target_port,
  remote_port,
  bandwidth_kbps,
  bandwidth_mode,
  bandwidth_weight,
  expires_at,
  status,
  created_at,
  revoked_at,
  last_seen_at;

-- name: UpdateTunnel :one
-- Mutable fields only (label/fqdn/mode are immutable: rename = revoke+create).
-- A stored 'expired' row can be revived by moving expires_at to NULL/future.
-- Revoked rows are never updated (handler + predicate both refuse).
-- bandwidth_mode/weight/kbps move together: the handler validates the merged
-- triple against the mode constraints and the account's fixed quota before
-- calling this.
UPDATE tunnel_endpoints
SET protocol = sqlc.arg('protocol')::text,
    target_url = sqlc.narg('target_url')::text,
    upstream_path_mode = sqlc.arg('upstream_path_mode')::text,
    target_host = sqlc.narg('target_host')::text,
    target_port = sqlc.narg('target_port')::int,
    remote_port = sqlc.narg('remote_port')::int,
    bandwidth_kbps = sqlc.arg('bandwidth_kbps')::int,
    bandwidth_mode = sqlc.arg('bandwidth_mode')::text,
    bandwidth_weight = sqlc.arg('bandwidth_weight')::int,
    expires_at = sqlc.narg('expires_at')::timestamptz,
    status = CASE
      WHEN status = 'expired'
       AND (sqlc.narg('expires_at')::timestamptz IS NULL OR sqlc.narg('expires_at')::timestamptz > now())
      THEN 'active'
      ELSE status
    END
WHERE id = sqlc.arg('tunnel_id')::text::uuid
  AND status <> 'revoked'
RETURNING
  id::text AS id,
  account_id::text AS account_id,
  label,
  fqdn,
  mode,
  protocol,
  target_url,
  upstream_path_mode,
  target_host,
  target_port,
  remote_port,
  bandwidth_kbps,
  bandwidth_mode,
  bandwidth_weight,
  expires_at,
  status,
  created_at,
  revoked_at,
  last_seen_at;

-- name: UpdateTunnelToken :one
-- Rotation replaces the authentication hash AND the sealed copy in one write:
-- a rotated token must never leave a revealable stale ciphertext behind.
UPDATE tunnel_endpoints
SET token_hash = sqlc.arg('token_hash')::text,
    token_sealed = sqlc.arg('token_sealed')::bytea
WHERE id = sqlc.arg('tunnel_id')::text::uuid
  AND mode = 'tunnel'
  AND status = 'active'
RETURNING
  id::text AS id,
  account_id::text AS account_id,
  label,
  fqdn,
  mode,
  protocol,
  target_host,
  target_port,
  remote_port,
  bandwidth_kbps,
  bandwidth_mode,
  bandwidth_weight,
  expires_at,
  status,
  created_at,
  revoked_at,
  last_seen_at;

-- name: GetTunnelTokenSealed :one
-- Controlled reveal (GET /api/tunnels/{id}/credentials). Returns ONLY the
-- AES-256-GCM ciphertext for a tunnel row: the hash stays on the auth path and
-- the plaintext is decrypted in-process with the AAD bound to this tunnel.
-- A NULL value means a legacy row created before sealing existed (409).
SELECT token_sealed
FROM tunnel_endpoints
WHERE id = sqlc.arg('tunnel_id')::text::uuid
  AND mode = 'tunnel';

-- name: RevokeTunnel :one
-- Idempotence is a handler decision: an already revoked row yields no row.
-- Expired rows are revoked too (explicit user decision closes the label).
UPDATE tunnel_endpoints
SET status = 'revoked', revoked_at = now()
WHERE id = sqlc.arg('tunnel_id')::text::uuid
  AND status <> 'revoked'
RETURNING
  id::text AS id,
  account_id::text AS account_id,
  label,
  fqdn,
  mode,
  protocol,
  target_url,
  upstream_path_mode,
  target_host,
  target_port,
  remote_port,
  bandwidth_kbps,
  bandwidth_mode,
  bandwidth_weight,
  expires_at,
  status,
  created_at,
  revoked_at,
  last_seen_at;

-- name: ExpireStaleTunnels :execrows
-- Account-scoped normalisation before a create: an expired-but-still-'active'
-- row must not hold the partial unique indexes forever.
UPDATE tunnel_endpoints
SET status = 'expired'
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND status = 'active'
  AND expires_at IS NOT NULL
  AND expires_at <= now();

-- name: ExpireAllStaleTunnels :execrows
-- Global sweep before a create: the active-fqdn and active-remote-port unique
-- indexes are global, so another account's expired row must not block a new
-- registration.
UPDATE tunnel_endpoints
SET status = 'expired'
WHERE status = 'active'
  AND expires_at IS NOT NULL
  AND expires_at <= now();

-- name: TouchTunnelLastSeen :execrows
-- Tunnel data plane: a successful frps login/proxy registration. The predicate
-- re-checks lifecycle so a revoked/expired/banned row can never be touched.
UPDATE tunnel_endpoints e
SET last_seen_at = now()
FROM accounts a
WHERE e.id = sqlc.arg('tunnel_id')::text::uuid
  AND a.id = e.account_id
  AND e.mode = 'tunnel'
  AND a.status = 'active'
  AND e.status = 'active'
  AND (e.expires_at IS NULL OR e.expires_at > now());

-- name: GetAccountBandwidth :one
SELECT bandwidth_kbps, turn_bandwidth_kbps
FROM accounts
WHERE id = sqlc.arg('account_id')::text::uuid;

-- name: GetAccountTunnelBandwidthUsage :one
-- Quota aggregation for one account. Only fixed tunnels reserve from the pool;
-- elastic tunnels reserve nothing and instead contribute weight to the shared
-- remainder. The predicate is the same "effective active" set used by the
-- effective-share arithmetic and the API snapshot.
SELECT
  COALESCE(sum(e.bandwidth_kbps) FILTER (WHERE e.bandwidth_mode = 'fixed'), 0)::bigint AS fixed_kbps,
  COALESCE(sum(e.bandwidth_weight) FILTER (WHERE e.bandwidth_mode = 'elastic'), 0)::bigint AS elastic_weight_total
FROM tunnel_endpoints e
WHERE e.account_id = sqlc.arg('account_id')::text::uuid
  AND e.status = 'active'
  AND (e.expires_at IS NULL OR e.expires_at > now());

-- name: UpdateAccountTurnBandwidth :one
UPDATE accounts
SET turn_bandwidth_kbps = sqlc.arg('turn_bandwidth_kbps')::int,
    updated_at = now()
WHERE id = sqlc.arg('account_id')::text::uuid
RETURNING bandwidth_kbps, turn_bandwidth_kbps;

-- name: ListTunnelHeaderNames :many
SELECT name
FROM tunnel_endpoint_headers
WHERE tunnel_id = sqlc.arg('tunnel_id')::text::uuid
ORDER BY name;

-- name: ListTunnelHeaderNamesForTunnels :many
-- Console list batching: one read for the whole page instead of N+1.
SELECT tunnel_id::text AS tunnel_id, name
FROM tunnel_endpoint_headers
WHERE tunnel_id IN (SELECT unnest(sqlc.arg('tunnel_ids')::text[])::uuid)
ORDER BY tunnel_id, name;

-- name: ListTunnelHeaders :many
-- Site gateway only: returns ciphertext; decryption happens in-process.
SELECT name, value_enc
FROM tunnel_endpoint_headers
WHERE tunnel_id = sqlc.arg('tunnel_id')::text::uuid
ORDER BY name;

-- name: DeleteTunnelHeaders :exec
DELETE FROM tunnel_endpoint_headers
WHERE tunnel_id = sqlc.arg('tunnel_id')::text::uuid;

-- name: InsertTunnelHeader :exec
INSERT INTO tunnel_endpoint_headers (tunnel_id, name, value_enc)
VALUES (
  sqlc.arg('tunnel_id')::text::uuid,
  sqlc.arg('name')::text,
  sqlc.arg('value_enc')::bytea
);
