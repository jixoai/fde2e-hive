-- TURN long-lived credentials (Wave 1b).
--
-- A credential row is the revocation unit: username is globally unique and the
-- REST password is re-derived from TURN_SECRET + username, so the DB never
-- needs the plaintext key for authentication. password_hash is an issuance
-- fact (SHA-256 hex) used for consistency checks and leak triage only.
--
-- At most one unrevoked credential exists per account (partial unique index
-- turn_credentials_active_account_uq); revoking it and issuing again produces
-- a new username.

-- name: LockTurnAccount :one
-- Issuance serialisation: one row lock per account covers credentials, daily
-- quota and bandwidth reservation reads.
SELECT status, bandwidth_kbps, turn_bandwidth_kbps
FROM accounts
WHERE id = sqlc.arg('account_id')::text::uuid
FOR UPDATE;

-- name: GetActiveTurnCredential :one
SELECT
  id::text AS id,
  account_id::text AS account_id,
  username,
  password_hash,
  expires_at,
  created_at
FROM turn_credentials
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > now())
ORDER BY created_at DESC
LIMIT 1;

-- name: InsertTurnCredential :one
INSERT INTO turn_credentials (account_id, username, password_hash, expires_at)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('username')::text,
  sqlc.narg('password_hash')::text,
  sqlc.narg('expires_at')::timestamptz
)
RETURNING
  id::text AS id,
  account_id::text AS account_id,
  username,
  password_hash,
  expires_at,
  created_at;

-- name: CountActiveTurnCredentials :one
SELECT count(*)::int AS active_credentials
FROM turn_credentials
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > now());

-- name: RevokeAccountTurnCredentials :execrows
-- Account ban hook: every live TURN credential stops authenticating at once.
UPDATE turn_credentials
SET revoked_at = now()
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND revoked_at IS NULL;

-- name: GetTurnCredentialAuth :one
-- Dataplane AuthHandler read: credential lifecycle + account lifecycle + the
-- current bandwidth reservation. A missing row is a denial.
SELECT
  c.account_id::text AS account_id,
  c.username,
  c.revoked_at,
  c.expires_at,
  a.status AS account_status,
  a.bandwidth_kbps,
  a.turn_bandwidth_kbps,
  COALESCE((
    SELECT sum(e.bandwidth_kbps)
    FROM endpoints e
    WHERE e.account_id = a.id
      AND e.status = 'active'
      AND (e.expires_at IS NULL OR e.expires_at > now())
  ), 0)::bigint AS allocated_kbps
FROM turn_credentials c
JOIN accounts a ON a.id = c.account_id
WHERE c.username = sqlc.arg('username')::text;

-- name: ListTurnCredentialStates :many
-- Dataplane revocation watcher: batched read for the usernames currently
-- backing live allocations. Missing usernames are treated as revoked.
SELECT
  c.username,
  c.revoked_at,
  c.expires_at,
  a.id::text AS account_id,
  a.status AS account_status,
  a.turn_bandwidth_kbps
FROM turn_credentials c
JOIN accounts a ON a.id = c.account_id
WHERE c.username IN (SELECT unnest(sqlc.arg('usernames')::text[]));

-- name: UpsertTurnDailyLease :one
-- 24h issuance counter (abuse observation). The old concurrent lease is no
-- longer written: allocation concurrency is enforced by the dataplane
-- QuotaHandler instead.
INSERT INTO turn_leases (account_id, kind, quota_window, used, expires_at)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  'daily',
  sqlc.arg('quota_window')::text,
  1,
  sqlc.arg('expires_at')::timestamptz
)
ON CONFLICT (account_id, kind, quota_window)
DO UPDATE SET used = turn_leases.used + 1, expires_at = EXCLUDED.expires_at, updated_at = now()
RETURNING used;

-- name: GetTurnDailyUsed :one
SELECT COALESCE(sum(used), 0)::int AS daily_used
FROM turn_leases
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND kind = 'daily'
  AND quota_window = sqlc.arg('quota_window')::text;

-- name: GetTurnUsageSnapshot :one
SELECT
  a.bandwidth_kbps,
  a.turn_bandwidth_kbps,
  COALESCE((
    SELECT sum(e.bandwidth_kbps)
    FROM endpoints e
    WHERE e.account_id = a.id
      AND e.status = 'active'
      AND (e.expires_at IS NULL OR e.expires_at > now())
  ), 0)::bigint AS allocated_kbps,
  (
    SELECT count(*)::int
    FROM turn_credentials c
    WHERE c.account_id = a.id
      AND c.revoked_at IS NULL
      AND (c.expires_at IS NULL OR c.expires_at > now())
  ) AS active_credentials,
  COALESCE((
    SELECT sum(l.used)
    FROM turn_leases l
    WHERE l.account_id = a.id
      AND l.kind = 'daily'
      AND l.quota_window = sqlc.arg('quota_window')::text
  ), 0)::int AS daily_used
FROM accounts a
WHERE a.id = sqlc.arg('account_id')::text::uuid;
