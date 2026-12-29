-- Account lookups used by login, /api/auth/me and /api/overview.
-- ids are returned as text: the HTTP layer treats ids as opaque strings and
-- never needs pgtype.UUID values.

-- name: GetAccountByUsername :one
SELECT
  a.id::text AS id,
  a.username,
  a.display_name,
  a.realm,
  a.actor_kind,
  a.contact_name,
  a.contact_email,
  a.contact_phone,
  a.role,
  a.status,
  a.must_change_password,
  a.initial_password_expires_at,
  a.created_via,
  a.created_at,
  a.updated_at,
  c.password_hash,
  c.expires_at AS credential_expires_at
FROM accounts a
JOIN credentials c ON c.account_id = a.id AND c.provider = 'password'
WHERE a.username = sqlc.arg('username')::text;

-- name: GetAccountByID :one
SELECT
  a.id::text AS id,
  a.username,
  a.display_name,
  a.realm,
  a.actor_kind,
  a.contact_name,
  a.contact_email,
  a.contact_phone,
  a.role,
  a.status,
  a.must_change_password,
  a.initial_password_expires_at,
  a.created_via,
  a.created_at,
  a.updated_at
FROM accounts a
WHERE a.id = sqlc.arg('account_id')::text::uuid;

-- name: UsernameExists :one
-- Registration/availability check. Unlike GetAccountByUsername this does not
-- join credentials, so a half-provisioned account still blocks the username.
SELECT EXISTS (
  SELECT 1 FROM accounts a WHERE a.username = sqlc.arg('username')::text
)::boolean AS present;
