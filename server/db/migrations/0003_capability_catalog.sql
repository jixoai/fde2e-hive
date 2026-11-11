-- 0003_capability_catalog.sql — 能力目录与分组（PermissionPicker 的单源）
--
-- 归属：hive-go-rewrite（I2 能力域）+ hive-console-ux-v2 W2.7。目录由 22 项能力 / 9 个资源组
-- 构成，风险分级 read|write|danger 是产品元数据（决定选择器徽章与破坏性门）。
-- 数据与前端 `apps/web/src/lib/capability-catalog.ts` 同源；接口上线后前端改为读本表。

-- +goose Up
CREATE TABLE capability_groups (
  key        text PRIMARY KEY CHECK (key ~ '^[a-z][a-z0-9-]{1,31}$'),
  name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 32),
  sort_order int  NOT NULL
);

ALTER TABLE capability_definitions
  ADD COLUMN risk       text NOT NULL DEFAULT 'read' CHECK (risk IN ('read', 'write', 'danger')),
  ADD COLUMN sort_order int  NOT NULL DEFAULT 0;

ALTER TABLE capability_definitions
  ADD CONSTRAINT capability_definitions_group_fk
  FOREIGN KEY (group_key) REFERENCES capability_groups(key);

INSERT INTO capability_groups (key, name, sort_order) VALUES
  ('domains', '域名', 0),
  ('tunnels', '通道', 1),
  ('tokens', '令牌', 2),
  ('accounts', '账户', 3),
  ('audit', '审计', 4),
  ('webrtc', '实时音视频', 5),
  ('invites', '邀请', 6),
  ('capabilities', '能力管理', 7),
  ('settings', '设置', 8)
;

INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order) VALUES
  ('domains:read', '查看域名', '读取域名列表、DNS 记录与到期时间', 'domains', 'read', 0),
  ('domains:write', '申请与修改', '新增域名、修改解析与回源配置', 'domains', 'write', 1),
  ('domains:release', '释放域名', '将域名从组织中彻底移除，解析立即失效', 'domains', 'danger', 2),
  ('tunnels:read', '查看通道', '查看隧道状态、连接与流量统计', 'tunnels', 'read', 3),
  ('tunnels:write', '管理通道', '创建隧道、修改路由与鉴权配置', 'tunnels', 'write', 4),
  ('tunnels:revoke', '吊销通道', '立即断开连接并吊销隧道凭据', 'tunnels', 'danger', 5),
  ('tokens:read', '查看令牌', '查看令牌列表、权限范围与最近使用', 'tokens', 'read', 6),
  ('tokens:write', '管理令牌', '签发新令牌或撤销现有令牌', 'tokens', 'write', 7),
  ('accounts:read', '查看账号', '读取成员资料、角色与登录记录', 'accounts', 'read', 8),
  ('accounts:write', '修改账号', '调整角色、资料与所属组织', 'accounts', 'write', 9),
  ('accounts:ban', '封禁账号', '禁止登录并断开全部活动会话', 'accounts', 'danger', 10),
  ('accounts:reset', '重置凭据', '强制重置密码与二次验证设备', 'accounts', 'danger', 11),
  ('audit:read', '查看审计日志', '检索操作记录、来源 IP 与设备指纹', 'audit', 'read', 12),
  ('webrtc:read', '查看音视频', '查看房间、参与者与用量统计', 'webrtc', 'read', 13),
  ('webrtc:issue', '签发音视频凭证', '为客户端签发实时音视频访问 Token', 'webrtc', 'write', 14),
  ('invites:read', '查看邀请', '查看邀请码、兑换状态与来源', 'invites', 'read', 15),
  ('invites:write', '创建邀请', '生成邀请码并预置成员能力', 'invites', 'write', 16),
  ('invites:revoke', '吊销邀请', '使未兑换的邀请码立即失效', 'invites', 'danger', 17),
  ('capabilities:read', '查看能力分配', '读取账号的能力清单与继承关系', 'capabilities', 'read', 18),
  ('capabilities:write', '修改能力分配', '调整任意账号的能力，等同权限管理员', 'capabilities', 'danger', 19),
  ('settings:read', '查看设置', '读取组织、项目与安全设置', 'settings', 'read', 20),
  ('settings:write', '修改设置', '修改组织级配置与安全策略', 'settings', 'write', 21)
;

-- +goose Down
DELETE FROM capability_definitions;
DELETE FROM capability_groups;
ALTER TABLE capability_definitions DROP CONSTRAINT capability_definitions_group_fk;
ALTER TABLE capability_definitions DROP COLUMN risk, DROP COLUMN sort_order;
DROP TABLE capability_groups;
