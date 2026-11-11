-- 0010_invites_console_fields.sql — 邀请码控制台字段补齐（change hive-go-rewrite，切片 D）
--
-- 基线 0001 的 invites 表只保留了兑换所需的最小集合（status/max_uses/used_count/
-- grant_slugs/expires_at），遗漏了 Node 契约里控制台要展示的两个字段：
--   * note        —— 管理员备注（创建对话框可填，列表展示）；
--   * revoked_at  —— 吊销时间戳（api.ts `Invite.revokedAt`；status 只能表达布尔态）。
--
-- greenfield 直接补列，不做数据迁移；已吊销的历史行回填 now() 只为保持展示一致。

-- +goose Up
ALTER TABLE invites ADD COLUMN note text CHECK (note IS NULL OR char_length(note) <= 200);
ALTER TABLE invites ADD COLUMN revoked_at timestamptz;

UPDATE invites SET revoked_at = now() WHERE status = 'revoked' AND revoked_at IS NULL;

-- +goose Down
ALTER TABLE invites DROP COLUMN revoked_at;
ALTER TABLE invites DROP COLUMN note;
