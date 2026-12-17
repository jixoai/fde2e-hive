-- 0027_contact_baseline_sentinel.sql — 持久化“首次基线已完成”
--
-- 0025/0026 用 contact_mail_seen 是否为空推断首次运行。若部署时 Inbox 为空，
-- 首轮不写任何行，下一封真实来信仍会被当作历史而 skipped_initial 吞掉。
-- 本迁移给已有线索补一个 sentinel；全新库不插入，等 worker 首轮扫描后写入。

-- +goose Up

INSERT INTO contact_mail_seen (email_id, outcome)
SELECT '__hive_contact_baseline_done__', 'skipped_initial'
WHERE EXISTS (SELECT 1 FROM contact_mail_seen)
ON CONFLICT (email_id) DO NOTHING;

-- +goose Down

DELETE FROM contact_mail_seen WHERE email_id = '__hive_contact_baseline_done__';
