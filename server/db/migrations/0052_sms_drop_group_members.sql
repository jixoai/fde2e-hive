-- 0052_sms_drop_group_members.sql — 删除短信分组成员角色系统
-- （change fix-hive-sms-provider-first-review）
--
-- 短信权限只按独立能力（sms:read/send/write/admin）授予，不再有按组角色阶梯；
-- 删除 sms_group_members 表。Down 重建 0034 原表结构、约束与索引（不恢复成员行）。

-- +goose Up

DROP TABLE IF EXISTS sms_group_members;

-- +goose Down

CREATE TABLE sms_group_members (
  group_id   uuid NOT NULL REFERENCES sms_groups(id) ON DELETE CASCADE,
  account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  role       text NOT NULL CHECK (role IN ('viewer', 'operator', 'manager')),
  created_by uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (group_id, account_id)
);
CREATE INDEX sms_group_members_account_idx ON sms_group_members (account_id);
