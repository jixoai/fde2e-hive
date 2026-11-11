-- Usage curve placeholder. There is no traffic meter in the schema yet, so the
-- only honest daily series is "resource lifecycle facts per day" derived from
-- append-only audit_events. Days with no relevant fact are omitted (empty set
-- when the window has no data) instead of fabricating zeros.
--
-- Endpoint creation replaced domain.apply / tunnel.channel.create; historical
-- events are still counted so the curve keeps its history across the migration.
--
-- Replacement trigger: when a traffic/usage meter lands, swap the FROM clause
-- and keep the {day, domains, tunnels, credentials} response shape.
--
-- Buckets are UTC days.

-- name: ListDailyUsageEvents :many
SELECT
  to_char(date_trunc('day', e.created_at AT TIME ZONE 'UTC'), 'YYYY-MM-DD') AS day,
  (
    count(*) FILTER (WHERE e.event_type = 'domain.apply')
    + count(*) FILTER (WHERE e.event_type = 'endpoint.create' AND e.meta->>'mode' = 'proxy')
  )::bigint AS domains,
  (
    count(*) FILTER (WHERE e.event_type = 'tunnel.channel.create')
    + count(*) FILTER (WHERE e.event_type = 'endpoint.create' AND e.meta->>'mode' = 'tunnel')
  )::bigint AS tunnels,
  count(*) FILTER (WHERE e.event_type = 'webrtc.credential.issue')::bigint AS credentials
FROM audit_events e
WHERE e.created_at >= now() - (sqlc.arg('days')::int * interval '1 day')
  AND e.event_type IN (
    'domain.apply',
    'tunnel.channel.create',
    'endpoint.create',
    'webrtc.credential.issue'
  )
  AND (
    sqlc.narg('account_id')::text IS NULL
    OR e.account_id = sqlc.narg('account_id')::text::uuid
  )
GROUP BY 1
ORDER BY 1 ASC;
