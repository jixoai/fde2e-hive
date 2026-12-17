-- 0026_contact_mail_seen_auto.sql — 允许自动生成邮件被标记为 skipped_auto
--
-- 背景：0025 的 outcome CHECK 只覆盖 forwarded/skipped_*/failed。入站转发必须
-- 跳过 DSN、退信与自动回复，否则退信会以新 JMAP id 再次进入并形成循环。
-- 本迁移只扩展 CHECK 枚举，不改数据；Down 前先把 skipped_auto 归一为
-- skipped_self（语义上都是“不转发”），再恢复 0025 的约束。

-- +goose Up

ALTER TABLE contact_mail_seen
  DROP CONSTRAINT contact_mail_seen_outcome_check;
ALTER TABLE contact_mail_seen
  ADD CONSTRAINT contact_mail_seen_outcome_check CHECK (outcome IN (
    'forwarded',
    'skipped_subscriber',
    'skipped_initial',
    'skipped_no_subscribers',
    'skipped_self',
    'skipped_auto',
    'failed'
  ));

-- +goose Down

UPDATE contact_mail_seen SET outcome = 'skipped_self' WHERE outcome = 'skipped_auto';
ALTER TABLE contact_mail_seen
  DROP CONSTRAINT contact_mail_seen_outcome_check;
ALTER TABLE contact_mail_seen
  ADD CONSTRAINT contact_mail_seen_outcome_check CHECK (outcome IN (
    'forwarded',
    'skipped_subscriber',
    'skipped_initial',
    'skipped_no_subscribers',
    'skipped_self',
    'failed'
  ));
