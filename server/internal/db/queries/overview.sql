-- /api/overview counters. One round trip for the resource families the
-- workbench shows first. -- Tunnels are counted by mode so the legacy
-- proxy / client tunnel counters replace the old domains/tunnels cards.

-- name: GetAccountResourceCounts :one
SELECT
  (
    SELECT count(*) FROM tunnel_endpoints e
    WHERE e.account_id = sqlc.arg('account_id')::text::uuid
      AND e.mode = 'proxy'
      AND e.status = 'active'
      AND (e.expires_at IS NULL OR e.expires_at > now())
  )::bigint AS proxy_tunnels_active,
  (
    SELECT count(*) FROM tunnel_endpoints e
    WHERE e.account_id = sqlc.arg('account_id')::text::uuid
      AND e.mode = 'tunnel'
      AND e.status = 'active'
      AND (e.expires_at IS NULL OR e.expires_at > now())
  )::bigint AS client_tunnels_active,
  (
    SELECT count(*) FROM api_tokens k
    WHERE k.account_id = sqlc.arg('account_id')::text::uuid
      AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at > now())
  )::bigint AS tokens_active;
