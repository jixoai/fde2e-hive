-- 0025_contact_hub.sql — 联系表单 / 线索 / 订阅（change 2026-12-17-contact-hub）
--
-- 归属：官网 contact-us 表单与 contact@ 收件箱从 fde2e-core（SQLite）迁入 Hive。
-- 本库只存控制面事实：
--   * contact_submissions：线索原文（8 基础键 + 3 画像键；payload 白名单原样保存）；
--   * contact_subscriptions：收通知/转发的活跃订阅邮箱（小写唯一）；
--   * contact_mail_seen：JMAP email id 去重与处理结果（含首次基线）；
--   * contact_mail_jobs：表单通知 outbox（异步重试；发送失败不回滚线索）。
--
-- 边界：不存任何邮件密码/密钥；附件一期不转发（只转发正文与原始头信息）。

-- +goose Up

CREATE TABLE contact_submissions (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  source           text NOT NULL DEFAULT 'form' CHECK (source IN ('form', 'email')),
  company          text NOT NULL DEFAULT '',
  industry         text NOT NULL DEFAULT '',
  contact_name     text NOT NULL DEFAULT '',
  contact          text NOT NULL DEFAULT '',
  payload          jsonb NOT NULL DEFAULT '{}'::jsonb,
  status           text NOT NULL DEFAULT 'new' CHECK (status IN ('new', 'reached', 'won', 'archived')),
  -- 入站邮件去重（form 来源为 null）；unique 自带索引。
  email_message_id text UNIQUE,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT contact_submissions_payload_object CHECK (jsonb_typeof(payload) = 'object')
);

-- 后台列表与导出：状态筛选 + 时间倒序；全量时间倒序。
CREATE INDEX contact_submissions_status_created_idx ON contact_submissions (status, created_at DESC, id DESC);
CREATE INDEX contact_submissions_created_idx ON contact_submissions (created_at DESC, id DESC);
-- 联系方式搜索（lower(contact) 前缀/等值）。
CREATE INDEX contact_submissions_contact_lower_idx ON contact_submissions (lower(contact));

CREATE TABLE contact_subscriptions (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  email      text NOT NULL,
  active     boolean NOT NULL DEFAULT true,
  created_by uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT contact_subscriptions_email_lower CHECK (email = lower(email)),
  CONSTRAINT contact_subscriptions_email_format
    CHECK (email ~ '^[a-z0-9._%+-]+@[a-z0-9-]+(\.[a-z0-9-]+)+$')
);

-- 邮箱全局唯一：重复添加即重新激活同一行（不产生第二个订阅）。
CREATE UNIQUE INDEX contact_subscriptions_email_uq ON contact_subscriptions (email);
CREATE INDEX contact_subscriptions_active_idx ON contact_subscriptions (active, created_at DESC, id DESC);

CREATE TABLE contact_mail_seen (
  email_id    text PRIMARY KEY,
  from_email  text NOT NULL DEFAULT '',
  subject     text NOT NULL DEFAULT '',
  received_at timestamptz,
  outcome     text NOT NULL CHECK (outcome IN (
    'forwarded',
    'skipped_subscriber',
    'skipped_initial',
    'skipped_no_subscribers',
    'skipped_self',
    'failed'
  )),
  created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX contact_mail_seen_created_idx ON contact_mail_seen (created_at DESC);

CREATE TABLE contact_mail_jobs (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  submission_id   uuid REFERENCES contact_submissions(id) ON DELETE CASCADE,
  kind            text NOT NULL CHECK (kind IN ('form', 'inbound')),
  status          text NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'running', 'done', 'failed')),
  attempts        integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  last_error      text,
  next_attempt_at timestamptz NOT NULL DEFAULT now(),
  payload         jsonb NOT NULL DEFAULT '{}'::jsonb,
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX contact_mail_jobs_due_idx ON contact_mail_jobs (status, next_attempt_at);
-- 每条线索最多一个表单通知任务（幂等入队）。
CREATE UNIQUE INDEX contact_mail_jobs_submission_uq
  ON contact_mail_jobs (submission_id) WHERE kind = 'form' AND submission_id IS NOT NULL;

-- 能力目录：联系线索模块（contact:read / contact:write / contact:manage）。
INSERT INTO capability_groups (key, name, sort_order) VALUES ('contact', '联系线索', 11)
ON CONFLICT (key) DO NOTHING;

INSERT INTO capability_definitions (slug, name, description, group_key, risk, sort_order) VALUES
  ('contact:read', '查看联系线索', '查看/搜索联系表单线索并导出 CSV，可看到订阅邮箱', 'contact', 'read', 0),
  ('contact:write', '跟进联系线索', '流转线索状态（未处理/已跟进/已成交/归档）', 'contact', 'write', 1),
  ('contact:manage', '管理联系订阅', '新增/停用订阅邮箱，管理 contact@ 收件通知', 'contact', 'write', 2)
ON CONFLICT (slug) DO NOTHING;

-- +goose Down

-- Grants reference definitions with ON DELETE RESTRICT; drop them first so a
-- rollback never fails on an account that was granted contact:*.
DELETE FROM capability_grants
 WHERE capability_slug IN ('contact:read', 'contact:write', 'contact:manage');
-- Invite presets embed slugs as text[]; leaving contact:* there would make a
-- later invite redemption hit the capability_definitions FK after rollback.
UPDATE invite_registrations
SET grant_slugs = array_remove(array_remove(array_remove(
  grant_slugs, 'contact:read'), 'contact:write'), 'contact:manage')
WHERE grant_slugs && ARRAY['contact:read', 'contact:write', 'contact:manage']::text[];
DELETE FROM capability_definitions WHERE group_key = 'contact';
DELETE FROM capability_groups WHERE key = 'contact';
DROP TABLE IF EXISTS contact_mail_jobs;
DROP TABLE IF EXISTS contact_mail_seen;
DROP TABLE IF EXISTS contact_subscriptions;
DROP TABLE IF EXISTS contact_submissions;
