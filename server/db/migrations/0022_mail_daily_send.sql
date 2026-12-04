-- 0022_mail_daily_send.sql — 每邮箱每日出站限额（change feat-hive-mail-hardening 1.1）
--
-- 发送前原子预占一个名额；提交失败时释放。按 UTC 日期分桶，跨日自动从 0 开始，
-- 旧行不清理（每天每邮箱至多一行，体积可忽略；后续可加归档任务）。

-- +goose Up

CREATE TABLE mail_daily_send (
  address    text        NOT NULL,
  day        date        NOT NULL,
  sent       integer     NOT NULL DEFAULT 0,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (address, day),
  CONSTRAINT mail_daily_send_count_non_negative CHECK (sent >= 0)
);

-- +goose Down

DROP TABLE mail_daily_send;
