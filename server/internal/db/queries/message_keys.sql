-- Message keys directory (change chat-contacts-e2ee-messaging): account message
-- public keys (ML-KEM-768 + ML-DSA-65); never private keys or messages.

-- name: GetMessageKeyByAccount :one
SELECT mk.account_id::text AS account_id, a.username, a.display_name,
  mk.kem_public_key, mk.sign_public_key, mk.key_fingerprint, mk.algorithm,
  mk.created_at, mk.updated_at
FROM message_keys mk
JOIN accounts a ON a.id = mk.account_id
WHERE mk.account_id = sqlc.arg('account_id')::text::uuid;

-- name: InsertMessageKey :one
INSERT INTO message_keys (account_id, kem_public_key, sign_public_key, key_fingerprint, algorithm)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('kem_public_key')::text,
  sqlc.arg('sign_public_key')::text,
  sqlc.arg('key_fingerprint')::text,
  sqlc.arg('algorithm')::text
)
RETURNING account_id::text AS account_id, kem_public_key, sign_public_key,
  key_fingerprint, algorithm, created_at, updated_at;

-- name: UpdateMessageKey :one
UPDATE message_keys
SET kem_public_key = sqlc.arg('kem_public_key')::text,
    sign_public_key = sqlc.arg('sign_public_key')::text,
    key_fingerprint = sqlc.arg('key_fingerprint')::text,
    algorithm = sqlc.arg('algorithm')::text,
    updated_at = now()
WHERE account_id = sqlc.arg('account_id')::text::uuid
RETURNING account_id::text AS account_id, kem_public_key, sign_public_key,
  key_fingerprint, algorithm, created_at, updated_at;
