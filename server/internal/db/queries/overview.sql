-- /api/overview counters. One round trip for the three resource families the
-- workbench shows first.

-- name: GetAccountResourceCounts :one
SELECT
  (
    SELECT count(*) FROM domains d
    WHERE d.account_id = sqlc.arg('account_id')::text::uuid AND d.status = 'active'
  )::bigint AS domains_active,
  (
    SELECT count(*) FROM tunnels t
    WHERE t.account_id = sqlc.arg('account_id')::text::uuid
      AND t.status = 'active' AND t.expires_at > now()
  )::bigint AS tunnels_active,
  (
    SELECT count(*) FROM api_tokens k
    WHERE k.account_id = sqlc.arg('account_id')::text::uuid
      AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at > now())
  )::bigint AS tokens_active;
