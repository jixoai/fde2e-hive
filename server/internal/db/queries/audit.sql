-- Append-only audit events. Writers pass an already-sanitized meta document
-- (no cookies/tokens/passwords, no NUL code points).

-- name: InsertAuditEvent :exec
INSERT INTO audit_events (
  account_id, actor_name, event_type, target_kind, target_id, summary, ip, severity, meta, result
)
VALUES (
  sqlc.narg('account_id')::text::uuid,
  sqlc.arg('actor_name')::text,
  sqlc.arg('event_type')::text,
  sqlc.arg('target_kind')::text,
  sqlc.narg('target_id')::text,
  sqlc.arg('summary')::text,
  sqlc.narg('ip')::text::inet,
  sqlc.arg('severity')::text,
  sqlc.arg('meta')::jsonb,
  sqlc.arg('result')::text
);

-- name: ListAuditEvents :many
SELECT
  e.id,
  (COALESCE(e.account_id::text, ''))::text AS account_id,
  e.actor_name,
  e.event_type,
  e.target_kind,
  e.target_id,
  e.summary,
  e.severity,
  e.meta,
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
    sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR (e.created_at, e.id) < (
      sqlc.narg('cursor_created_at')::timestamptz,
      sqlc.narg('cursor_id')::bigint
    )
  )
ORDER BY e.created_at DESC, e.id DESC
LIMIT sqlc.arg('page_size')::int;
