-- /api/overview counters. One round trip for the resource families the
-- workbench shows first. Endpoints are counted by mode so the legacy
-- domains/tunnels cards keep working until the console merge ships (Wave 2).

-- name: GetAccountResourceCounts :one
SELECT
  (
    SELECT count(*) FROM endpoints e
    WHERE e.account_id = sqlc.arg('account_id')::text::uuid
      AND e.mode = 'proxy'
      AND e.status = 'active'
      AND (e.expires_at IS NULL OR e.expires_at > now())
  )::bigint AS domains_active,
  (
    SELECT count(*) FROM endpoints e
    WHERE e.account_id = sqlc.arg('account_id')::text::uuid
      AND e.mode = 'tunnel'
      AND e.status = 'active'
      AND (e.expires_at IS NULL OR e.expires_at > now())
  )::bigint AS tunnels_active,
  (
    SELECT count(*) FROM api_tokens k
    WHERE k.account_id = sqlc.arg('account_id')::text::uuid
      AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at > now())
  )::bigint AS tokens_active;
