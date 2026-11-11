-- Read-only audit feed. Cursor pagination is (created_at, id) descending, which
-- matches the three indexes in the baseline; a partial cursor (only one half)
-- is ignored instead of matching nothing.
--
-- `summary` is written by the producer (audit.Summary) and returned verbatim;
-- `meta` is the already-sanitized jsonb document. The read path never joins
-- sessions/tokens/credentials, so no credential material can leak through it.

-- name: ListAuditEventsRead :many
SELECT
  e.id,
  (COALESCE(e.account_id::text, ''))::text AS account_id,
  e.actor_name,
  e.event_type,
  e.target_kind,
  (COALESCE(e.target_id, ''))::text AS target_id,
  e.summary,
  e.severity,
  e.meta,
  COALESCE(e.ip::text, '')::text AS ip,
  e.created_at
FROM audit_events e
WHERE (
    sqlc.narg('account_id')::text IS NULL
    OR e.account_id = sqlc.narg('account_id')::text::uuid
  )
  AND (
    sqlc.narg('event_type_prefix')::text IS NULL
    OR starts_with(e.event_type, sqlc.narg('event_type_prefix')::text)
  )
  AND (
    sqlc.narg('actor_name')::text IS NULL
    OR e.actor_name ILIKE '%' || sqlc.narg('actor_name')::text || '%'
  )
  AND (
    sqlc.narg('since')::timestamptz IS NULL
    OR e.created_at >= sqlc.narg('since')::timestamptz
  )
  AND (
    sqlc.narg('until')::timestamptz IS NULL
    OR e.created_at < sqlc.narg('until')::timestamptz
  )
  AND (
    sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR sqlc.narg('cursor_id')::bigint IS NULL
    OR (e.created_at, e.id) < (
      sqlc.narg('cursor_created_at')::timestamptz,
      sqlc.narg('cursor_id')::bigint
    )
  )
ORDER BY e.created_at DESC, e.id DESC
LIMIT sqlc.arg('page_size')::int;

-- name: GetAuditEventReadByID :one
SELECT
  e.id,
  (COALESCE(e.account_id::text, ''))::text AS account_id,
  e.actor_name,
  e.event_type,
  e.target_kind,
  (COALESCE(e.target_id, ''))::text AS target_id,
  e.summary,
  e.severity,
  e.meta,
  COALESCE(e.ip::text, '')::text AS ip,
  e.created_at
FROM audit_events e
WHERE e.id = sqlc.arg('event_id')::bigint;
