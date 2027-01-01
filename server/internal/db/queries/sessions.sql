-- Opaque session tokens: only the sha256 hex of the token is persisted.

-- name: InsertSession :one
INSERT INTO sessions (token_hash, account_id, ip, user_agent, expires_at, audience)
VALUES (
  sqlc.arg('token_hash')::text,
  sqlc.arg('account_id')::text::uuid,
  sqlc.narg('ip')::text::inet,
  sqlc.narg('user_agent')::text,
  sqlc.arg('expires_at')::timestamptz,
  sqlc.arg('audience')::text
)
RETURNING id::text AS id, expires_at;

-- GetSessionByTokenHash resolves a plain browser session (password/SSO/Passkey).
-- URL-token identities never create session rows: they are re-validated against
-- api_tokens per request by resolveURLTokenLogin.
-- name: GetSessionByTokenHash :one
SELECT
  s.id::text AS id,
  s.token_hash,
  s.account_id::text AS account_id,
  s.expires_at,
  s.created_at,
  a.username,
  a.display_name,
  a.realm,
  a.actor_kind,
  s.audience,
  a.role,
  a.status,
  a.must_change_password,
  a.initial_password_expires_at,
  a.created_via,
  a.created_at AS account_created_at
FROM sessions s
JOIN accounts a ON a.id = s.account_id
WHERE s.token_hash = sqlc.arg('token_hash')::text
  AND s.expires_at > now();

-- name: DeleteSessionByTokenHash :one
DELETE FROM sessions
WHERE token_hash = sqlc.arg('token_hash')::text
RETURNING account_id::text AS account_id;
