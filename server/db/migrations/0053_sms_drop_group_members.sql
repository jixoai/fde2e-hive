-- 0053_sms_drop_group_members.sql — 删除短信分组成员角色系统
-- （change fix-hive-sms-provider-first-review）
--
-- 短信权限只按独立能力（sms:read/send/write/admin）授予，不再有按组角色阶梯；
-- 删除 sms_group_members 表。Down 重建 0034 原表结构、约束与索引（不恢复成员行）。

-- +goose Up

DROP TABLE IF EXISTS sms_group_members;

-- 能力目录描述去掉分组成员/按分组授权措辞（0034 原描述是历史口径；能力本身保留，只改文案）。
UPDATE capability_definitions
   SET description = '进入短信服务并查看全部短信分组的通道、签名、模板、发送记录与用量', updated_at = now()
 WHERE slug = 'sms:read';
UPDATE capability_definitions
   SET description = '通过阿里云已审核通过（approved）模板向号码发送短信', updated_at = now()
 WHERE slug = 'sms:send';
UPDATE capability_definitions
   SET description = '配置短信模板与签名、提交阿里云审核、从阿里云同步列表', updated_at = now()
 WHERE slug = 'sms:write';
UPDATE capability_definitions
   SET description = '管理短信分组（频道）与上游通道、选择绑定的 RAM 账户', updated_at = now()
 WHERE slug = 'sms:admin';

-- +goose Down

UPDATE capability_definitions
   SET description = '进入短信服务并查看所属分组的通道、签名、模板、发送记录与用量', updated_at = now()
 WHERE slug = 'sms:read';
UPDATE capability_definitions
   SET description = '通过已审核模板向号码发送短信（按分组授权）', updated_at = now()
 WHERE slug = 'sms:send';
UPDATE capability_definitions
   SET description = '新建/修改/停用短信模板与签名（分组内）', updated_at = now()
 WHERE slug = 'sms:write';
UPDATE capability_definitions
   SET description = '管理短信分组（频道）、上游通道与分组成员', updated_at = now()
 WHERE slug = 'sms:admin';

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
