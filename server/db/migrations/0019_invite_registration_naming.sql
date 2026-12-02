-- 0019_invite_registration_naming.sql — 邀请码功能 → 邀请注册命名重构
--
-- Owner 2026-12-02：功能/导航/API/CLI/DB 统一为「邀请注册」/「Invite registration」；
-- 单张凭证仍称「邀请码」。本迁移只重命名数据模型对象，不改变核销语义与凭证格式。
--
-- 保留（不在本迁移重命名）：
--   * capability_definitions.slug `invites:read|write|revoke` —— 已落库的授权标识；
--   * capability_grants.source='invite'、accounts.created_via='invite'、注册模式 'invite'
--     —— 既存数据枚举；
--   * audit_events.event_type `invite.*`/`register.invite` —— 历史事实标识。
-- 用户面统一通过展示名「邀请注册」呈现。

-- +goose Up
ALTER TABLE invites RENAME TO invite_registrations;
ALTER TABLE invite_registrations RENAME CONSTRAINT invites_pkey TO invite_registrations_pkey;
ALTER INDEX invites_code_hash_uq RENAME TO invite_registrations_code_hash_uq;
ALTER INDEX invites_status_created_idx RENAME TO invite_registrations_status_created_idx;
ALTER INDEX invites_expiry_idx RENAME TO invite_registrations_expiry_idx;

ALTER TABLE invite_redemptions RENAME TO invite_registration_redemptions;
ALTER TABLE invite_registration_redemptions
  RENAME CONSTRAINT invite_redemptions_pkey TO invite_registration_redemptions_pkey;
ALTER TABLE invite_registration_redemptions
  RENAME CONSTRAINT invite_redemptions_invite_id_fkey TO invite_registration_redemptions_invite_registration_id_fkey;
ALTER TABLE invite_registration_redemptions
  RENAME CONSTRAINT invite_redemptions_account_id_fkey TO invite_registration_redemptions_account_id_fkey;
ALTER TABLE invite_registration_redemptions RENAME COLUMN invite_id TO invite_registration_id;
ALTER INDEX invite_redemptions_account_idx RENAME TO invite_registration_redemptions_account_idx;

UPDATE capability_groups SET name = '邀请注册' WHERE key = 'invites';
UPDATE capability_definitions SET name = '查看邀请注册', description = '查看邀请注册、邀请码与核销状态'
  WHERE slug = 'invites:read';
UPDATE capability_definitions SET name = '发起邀请注册', description = '生成邀请码并发起邀请注册，可预置成员能力'
  WHERE slug = 'invites:write';
UPDATE capability_definitions SET name = '吊销邀请注册', description = '使未使用的邀请码立即失效'
  WHERE slug = 'invites:revoke';

-- +goose Down
UPDATE capability_definitions SET name = '查看邀请', description = '查看邀请码、兑换状态与来源'
  WHERE slug = 'invites:read';
UPDATE capability_definitions SET name = '创建邀请', description = '生成邀请码并预置成员能力'
  WHERE slug = 'invites:write';
UPDATE capability_definitions SET name = '吊销邀请', description = '使未兑换的邀请码立即失效'
  WHERE slug = 'invites:revoke';
UPDATE capability_groups SET name = '邀请' WHERE key = 'invites';

ALTER INDEX invite_registration_redemptions_account_idx RENAME TO invite_redemptions_account_idx;
ALTER TABLE invite_registration_redemptions RENAME COLUMN invite_registration_id TO invite_id;
ALTER TABLE invite_registration_redemptions
  RENAME CONSTRAINT invite_registration_redemptions_account_id_fkey TO invite_redemptions_account_id_fkey;
ALTER TABLE invite_registration_redemptions
  RENAME CONSTRAINT invite_registration_redemptions_invite_registration_id_fkey TO invite_redemptions_invite_id_fkey;
ALTER TABLE invite_registration_redemptions
  RENAME CONSTRAINT invite_registration_redemptions_pkey TO invite_redemptions_pkey;
ALTER TABLE invite_registration_redemptions RENAME TO invite_redemptions;

ALTER INDEX invite_registrations_expiry_idx RENAME TO invites_expiry_idx;
ALTER INDEX invite_registrations_status_created_idx RENAME TO invites_status_created_idx;
ALTER INDEX invite_registrations_code_hash_uq RENAME TO invites_code_hash_uq;
ALTER TABLE invite_registrations RENAME CONSTRAINT invite_registrations_pkey TO invites_pkey;
ALTER TABLE invite_registrations RENAME TO invites;
