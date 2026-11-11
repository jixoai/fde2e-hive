-- Runtime settings (registration policy / initial password TTL). Values are
-- jsonb by design so new keys do not need migrations; the two auth keys have
-- typed accessors for handler convenience.

-- name: GetSetting :one
SELECT key, value, updated_at
FROM settings
WHERE key = sqlc.arg('key')::text;

-- name: ListSettings :many
SELECT key, value, updated_at
FROM settings
ORDER BY key;

-- name: UpsertSetting :one
INSERT INTO settings (key, value, updated_at)
VALUES (
  sqlc.arg('key')::text,
  sqlc.arg('value')::jsonb,
  now()
)
ON CONFLICT (key) DO UPDATE
  SET value = EXCLUDED.value,
      updated_at = now()
RETURNING key, value, updated_at;

-- name: GetAuthSettings :one
-- Single round trip for the auth settings pair, with the baseline defaults
-- applied when a row is missing. Handlers still validate the enum before use.
SELECT
  COALESCE(
    (SELECT value #>> '{}' FROM settings WHERE key = 'auth.registration_mode'),
    'open'
  )::text AS registration_mode,
  COALESCE(
    (SELECT (value #>> '{}')::int FROM settings WHERE key = 'auth.initial_password_ttl_hours'),
    72
  )::int AS initial_password_ttl_hours;
