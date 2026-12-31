-- 账号头像（change feat-account-avatar-upload）。
-- 每个账号一行；三档 WebP 字节与源图元信息。读取路径按 account_id 取回
-- 三档字节后由 HTTP 层按 size 选择；/me 只读 updated_at 判空与时间展示。

-- name: UpsertAccountAvatar :one
INSERT INTO account_avatars (
  account_id, image_64, image_128, image_256, width, height, source_format, bytes
)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('image_64')::bytea,
  sqlc.arg('image_128')::bytea,
  sqlc.arg('image_256')::bytea,
  sqlc.arg('width')::int,
  sqlc.arg('height')::int,
  sqlc.arg('source_format')::text,
  sqlc.arg('bytes')::int
)
ON CONFLICT (account_id) DO UPDATE SET
  image_64 = EXCLUDED.image_64,
  image_128 = EXCLUDED.image_128,
  image_256 = EXCLUDED.image_256,
  width = EXCLUDED.width,
  height = EXCLUDED.height,
  source_format = EXCLUDED.source_format,
  bytes = EXCLUDED.bytes,
  updated_at = now()
RETURNING updated_at;

-- name: GetAccountAvatar :one
SELECT
  image_64,
  image_128,
  image_256,
  width,
  height,
  source_format,
  bytes,
  updated_at
FROM account_avatars
WHERE account_id = sqlc.arg('account_id')::text::uuid;

-- name: GetAccountAvatarUpdatedAt :one
SELECT updated_at
FROM account_avatars
WHERE account_id = sqlc.arg('account_id')::text::uuid;

-- name: DeleteAccountAvatar :execrows
DELETE FROM account_avatars
WHERE account_id = sqlc.arg('account_id')::text::uuid;
