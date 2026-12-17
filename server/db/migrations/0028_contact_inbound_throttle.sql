-- 0028_contact_inbound_throttle.sql — 允许入站转发被小时级限流跳过
--
-- 背景：contact@ 的外部来信会转发给全部订阅者。仅靠订阅者数量无法约束
-- 攻击者向 contact@ 投递大量邮件的速率；worker 需要一个可审计的“限流跳过”
-- 结果，而不是把邮件标记为已处理却没有转发，也不能无限重试。
-- Down 前先把 skipped_throttled 归一为 skipped_no_subscribers（语义上都是
-- “本轮不转发”），再恢复 0026 的约束。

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
    'skipped_throttled',
    'failed'
  ));

-- +goose Down

UPDATE contact_mail_seen SET outcome = 'skipped_no_subscribers' WHERE outcome = 'skipped_throttled';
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
