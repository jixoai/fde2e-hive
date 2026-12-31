-- 通用账号属性（change account-attributes）：每账号 key/value 属性，主键 (account_id, key)。
-- 写入端在应用层做 key allowlist 与 value shape 校验（trade_password verifier 等），
-- 本层只做持久化与按 key 排序读取。

-- name: ListAccountAttributes :many
SELECT key, value, updated_at
FROM account_attributes
WHERE account_id = sqlc.arg('account_id')::text::uuid
ORDER BY key;

-- name: GetAccountAttribute :one
SELECT key, value, updated_at
FROM account_attributes
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND key = sqlc.arg('key')::text;

-- name: UpsertAccountAttribute :one
INSERT INTO account_attributes (account_id, key, value, updated_at)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('key')::text,
  sqlc.arg('value')::jsonb,
  now()
)
ON CONFLICT (account_id, key) DO UPDATE
  SET value = EXCLUDED.value,
      updated_at = now()
RETURNING key, value, updated_at;

-- name: DeleteAccountAttribute :execrows
DELETE FROM account_attributes
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND key = sqlc.arg('key')::text;
