-- 0057_account_avatars.sql — 账号头像（change feat-account-avatar-upload）
--
-- 每个账号至多一张头像：客户端遮罩裁剪并输出 256×256 WebP（≤50 KiB）上传，
-- 服务端校验尺寸/体积后统一转码并派生 64/128/256 三档 WebP 存入 bytea。
-- width/height 记录源图尺寸（1..256，超限的上传在 HTTP 层即被拒绝）；
-- bytes 为 image_256 的字节数（质量阶梯保证 ≤51200）。
--
-- +goose Up

CREATE TABLE account_avatars (
  account_id    uuid PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
  image_64      bytea NOT NULL,
  image_128     bytea NOT NULL,
  image_256     bytea NOT NULL,
  width         integer NOT NULL CHECK (width BETWEEN 1 AND 256),
  height        integer NOT NULL CHECK (height BETWEEN 1 AND 256),
  source_format text NOT NULL CHECK (source_format IN ('webp', 'png', 'jpeg', 'gif')),
  bytes         integer NOT NULL CHECK (bytes BETWEEN 1 AND 51200),
  updated_at    timestamptz NOT NULL DEFAULT now()
);

-- +goose Down

DROP TABLE IF EXISTS account_avatars;
