-- 0017_mail_password_follows_hive.sql — 邮箱密码默认跟随 Hive 密码
--
-- 产品决策（change feat-hive-email-identity）：
--   同一个人的 Hive 密码与邮箱密码默认一致，换取「记住一个密码」的便利；
--   明确接受「邮箱密码泄露即 Hive 密码泄露」的风险。
--
--   password_follows_hive = true：Hive 密码登录/改密成功后，把已验证的明文
--   Hive 密码同步到 Stalwart；同步失败不影响登录，下次登录重试。
--   random/manual 重置邮箱密码后置 false，Hive 改密不再覆盖；自助 follow_hive
--   或 admin/自助 manual 可恢复/独立控制。
--
-- 注意：本迁移只增加状态位，不存任何密码。

-- +goose Up

ALTER TABLE mailboxes
  ADD COLUMN password_follows_hive boolean NOT NULL DEFAULT true;

-- 存量邮箱已经设置过独立密码（password_set_at 非空）时不要静默覆盖为 Hive
-- 密码，否则既有 IMAP 客户端会在下次登录后失效。新开通邮箱仍默认跟随。
UPDATE mailboxes
SET password_follows_hive = false
WHERE password_set_at IS NOT NULL;

-- +goose Down
ALTER TABLE mailboxes DROP COLUMN IF EXISTS password_follows_hive;
