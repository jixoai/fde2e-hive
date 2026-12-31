-- Opaque session tokens: only the sha256 hex of the token is persisted.

-- name: InsertSession :one
INSERT INTO sessions (token_hash, account_id, ip, user_agent, expires_at, audience, origin_token_id)
VALUES (
  sqlc.arg('token_hash')::text,
  sqlc.arg('account_id')::text::uuid,
  sqlc.narg('ip')::text::inet,
  sqlc.narg('user_agent')::text,
  sqlc.arg('expires_at')::timestamptz,
  sqlc.arg('audience')::text,
  sqlc.narg('origin_token_id')::text::uuid
)
RETURNING id::text AS id, expires_at;

-- GetSessionByTokenHash resolves a browser session and, for a token-login
-- session (origin_token_id NOT NULL), re-checks the origin API token on every
-- request: the token must still exist, belong to the same account, be
-- unrevoked, unexpired, and (for attachment tokens) its attachment must still
-- be active and unexpired. Revoked/rotated/expired tokens make the session
-- invalid (ErrInvalidSession -> 401) immediately. The origin token's scopes are
-- returned so token sessions stay scope-capped per request.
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
  a.created_at AS account_created_at,
  COALESCE(s.origin_token_id::text, '')::text AS origin_token_id,
  orig.scopes AS origin_token_scopes,
  orig.issued_via AS origin_token_issued_via
FROM sessions s
JOIN accounts a ON a.id = s.account_id
LEFT JOIN api_tokens orig ON orig.id = s.origin_token_id AND orig.account_id = s.account_id
WHERE s.token_hash = sqlc.arg('token_hash')::text
  AND s.expires_at > now()
  AND (
    s.origin_token_id IS NULL
    OR (
      orig.id IS NOT NULL
      AND orig.revoked_at IS NULL
      AND (orig.expires_at IS NULL OR orig.expires_at > now())
      AND (
        orig.attachment_id IS NULL
        OR EXISTS (
          SELECT 1 FROM agent_attachments aa
          WHERE aa.id = orig.attachment_id
            AND aa.revoked_at IS NULL
            AND (aa.expires_at IS NULL OR aa.expires_at > now())
        )
      )
    )
  );

-- name: DeleteSessionByTokenHash :one
DELETE FROM sessions
WHERE token_hash = sqlc.arg('token_hash')::text
RETURNING account_id::text AS account_id;
