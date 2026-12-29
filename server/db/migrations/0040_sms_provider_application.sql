-- 0040_sms_provider_application.sql — 短信签名/模板上游申请与审核同步
-- （change feat-hive-sms-provider-application）
--
-- 模板状态从 ('draft','approved','disabled') 扩展为
-- ('draft','submitted','approved','rejected','disabled')，与签名状态对齐：
-- 提交申请后为 submitted，状态同步映射 0→submitted/1→approved/2→rejected/10→disabled。

-- +goose Up

ALTER TABLE sms_templates DROP CONSTRAINT sms_templates_status_check;
ALTER TABLE sms_templates ADD CONSTRAINT sms_templates_status_check
  CHECK (status IN ('draft', 'submitted', 'approved', 'rejected', 'disabled'));

-- +goose Down

UPDATE sms_templates SET status = 'draft' WHERE status IN ('submitted', 'rejected');
ALTER TABLE sms_templates DROP CONSTRAINT sms_templates_status_check;
ALTER TABLE sms_templates ADD CONSTRAINT sms_templates_status_check
  CHECK (status IN ('draft', 'approved', 'disabled'));
