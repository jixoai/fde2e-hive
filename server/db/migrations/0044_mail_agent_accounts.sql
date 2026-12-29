-- 0044_mail_agent_accounts.sql — 遗留 agent 邮箱升级为标准 AI 员工账号（change hive-account-domains task 5.3 schema）
--
-- 归属：change hive-account-domains（tasks 5.3 / design §10）。
--   * 遗留无账号的 owner_type='agent' 邮箱（含 contact@ 等集成服务邮箱）建立标准 AI 员工账号：
--     realm='internal'、actor_kind='agent'、role='user'、created_via='internal'、
--     must_change_password=true（初始密码已过期，无凭证行→不可密码登录；管理员重置后下发一次性初始密码）。
--   * owner_ref 归一化为合法 username（小写、去非法字符、截 30；不足 3 或冲突加 agent/数字后缀；
--     仍冲突写入人工处理清单 audit 并追加唯一后缀）；保持邮箱地址与邮箱 id 不变。
--   * 邮箱转 owner_type='account' 关联新账号；owner_type CHECK 收口为 'account'，移除 owner_ref 列。
--
-- 边界：本迁移不写任何明文密码；新账号无 credentials 行 + 初始密码已过期，首次登录前须管理员重置。

-- +goose Up

CREATE TABLE mailboxes_agent_migration_backup (
  mailbox_id      uuid PRIMARY KEY,
  owner_ref       text NOT NULL,
  account_id      uuid NOT NULL,
  account_created boolean NOT NULL
);

CREATE TEMP TABLE migration_agent_owner_refs ON COMMIT DROP AS
SELECT DISTINCT owner_ref
FROM mailboxes
WHERE owner_type = 'agent';

-- 归一化用户名：小写去非字母数字、截 30；不足 3 追加 agent；保留字/冲突加 agent 或数字后缀。
-- 仍冲突（极端情况）追加确定性 md5 后缀并写 manual_review 审计。
CREATE TEMP TABLE migration_agent_accounts ON COMMIT DROP AS
WITH normalized AS (
  SELECT owner_ref,
         left(regexp_replace(lower(owner_ref), '[^a-z0-9]', '', 'g'), 30) AS raw
  FROM migration_agent_owner_refs
),
based AS (
  SELECT owner_ref,
         CASE
           WHEN char_length(raw) >= 3 THEN raw
           WHEN char_length(raw || 'agent') >= 3 THEN raw || 'agent'
           ELSE 'agent'
         END AS base
  FROM normalized
),
reserved(name) AS (
  VALUES ('auth'), ('site'), ('tunnel'), ('webrtc'), ('report'), ('worker'),
         ('www'), ('api'), ('admin'), ('root'), ('system'), ('hive'),
         ('support'), ('mail'), ('smtp'), ('ns'), ('dns'), ('cdn'), ('static'),
         ('app'), ('billing'), ('blog'), ('cache'), ('cloud'), ('console'),
         ('dashboard'), ('db'), ('dev'), ('docs'), ('edge'), ('ftp'),
         ('gateway'), ('git'), ('help'), ('imap'), ('internal'), ('localhost'),
         ('login'), ('media'), ('monitor'), ('mysql'), ('noreply'), ('pay'), ('contact'),
         ('pop'), ('postgres'), ('prod'), ('proxy'), ('redis'), ('register'),
         ('security'), ('server'), ('shop'), ('sso'), ('staging'), ('status'),
         ('store'), ('test'), ('vpn'), ('web'), ('ws'), ('wss')
),
candidates AS (
  SELECT b.owner_ref,
         b.base,
         left(b.base, 25) || 'agent' AS suffixed_agent,
         b.base || gs.n::text AS numbered,
         gs.n
  FROM based b
  CROSS JOIN generate_series(2, 100) AS gs(n)
),
picked AS (
  SELECT b.owner_ref,
         b.base,
         CASE
           WHEN NOT EXISTS (SELECT 1 FROM accounts a WHERE a.username = b.base)
            AND NOT EXISTS (SELECT 1 FROM reserved r WHERE r.name = b.base)
             THEN b.base
           WHEN NOT EXISTS (SELECT 1 FROM accounts a WHERE a.username = left(b.base, 25) || 'agent')
            AND NOT EXISTS (SELECT 1 FROM reserved r WHERE r.name = left(b.base, 25) || 'agent')
             THEN left(b.base, 25) || 'agent'
           ELSE COALESCE(
             (SELECT c.numbered
              FROM candidates c
              WHERE c.owner_ref = b.owner_ref
                AND char_length(c.numbered) <= 30
                AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.username = c.numbered)
                AND NOT EXISTS (SELECT 1 FROM reserved r WHERE r.name = c.numbered)
              ORDER BY c.n
              LIMIT 1),
             left(b.base, 16) || 'agent' || substr(md5(b.owner_ref), 1, 8)
           )
         END AS username
  FROM based b
)
SELECT p.owner_ref,
       p.username,
       (p.username <> p.base
        AND p.username <> left(p.base, 25) || 'agent'
        AND p.username <> p.base || '2') AS manual_review
FROM picked p;

CREATE TEMP TABLE migration_agent_new_accounts ON COMMIT DROP AS
SELECT m.owner_ref,
       m.username,
       m.manual_review,
       gen_random_uuid() AS account_id
FROM migration_agent_accounts m;

INSERT INTO accounts (id, username, display_name, realm, actor_kind, role, status,
                      must_change_password, initial_password_expires_at, created_via, created_by,
                      created_at, updated_at)
SELECT n.account_id, n.username,
       left(COALESCE(NULLIF(m.display_name, ''), n.username), 64),
       'internal', 'agent', 'user', 'active',
       true, now() - interval '1 second', 'internal', NULL, now(), now()
FROM migration_agent_new_accounts n
JOIN LATERAL (
  SELECT mb.display_name FROM mailboxes mb
  WHERE mb.owner_type = 'agent' AND mb.owner_ref = n.owner_ref
  ORDER BY (mb.status <> 'deleted') DESC, mb.created_at
  LIMIT 1
) m ON true;

INSERT INTO mailboxes_agent_migration_backup (mailbox_id, owner_ref, account_id, account_created)
SELECT mb.id, mb.owner_ref, n.account_id, true
FROM mailboxes mb
JOIN migration_agent_new_accounts n ON n.owner_ref = mb.owner_ref
WHERE mb.owner_type = 'agent';

UPDATE mailboxes mb
SET owner_account_id = b.account_id,
    owner_type = 'account',
    owner_ref = NULL,
    updated_at = now()
FROM mailboxes_agent_migration_backup b
WHERE mb.id = b.mailbox_id;

INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT b.account_id, 'migration:0044', 'account.migrate.agent_mailbox', 'account', b.account_id::text,
       '遗留 agent 邮箱迁移为标准 AI 员工账号：' || mb.address, 'info',
       jsonb_build_object('accountId', b.account_id, 'username', a.username,
                          'mailboxId', mb.id, 'address', mb.address,
                          'ownerRef', b.owner_ref, 'realm', a.realm, 'actorKind', a.actor_kind,
                          'mustChangePassword', true, 'manualReview', n.manual_review)
FROM mailboxes_agent_migration_backup b
JOIN mailboxes mb ON mb.id = b.mailbox_id
JOIN accounts a ON a.id = b.account_id
JOIN migration_agent_new_accounts n ON n.account_id = b.account_id;

INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT n.account_id, 'migration:0044', 'mail.migrate.manual_review', 'account', n.account_id::text,
       'agent 邮箱 username 归一化仍冲突，已自动加后缀，需人工复核', 'warning',
       jsonb_build_object('ownerRef', n.owner_ref, 'username', n.username,
                          'accountId', n.account_id, 'reason', 'username_conflict_after_normalization')
FROM migration_agent_new_accounts n
WHERE n.manual_review;

-- 约束收口：mailboxes.owner_type 仅允许 account，移除 owner_ref。
DROP INDEX IF EXISTS mailboxes_agent_uq;
ALTER TABLE mailboxes DROP CONSTRAINT IF EXISTS mailboxes_owner_ref_format;
ALTER TABLE mailboxes DROP CONSTRAINT IF EXISTS mailboxes_owner_type_check;
ALTER TABLE mailboxes DROP CONSTRAINT IF EXISTS mailboxes_owner_shape;
ALTER TABLE mailboxes DROP COLUMN owner_ref;

ALTER TABLE mailboxes
  ADD CONSTRAINT mailboxes_owner_type_check CHECK (owner_type = 'account'),
  ADD CONSTRAINT mailboxes_owner_shape
    CHECK (owner_type = 'account' AND owner_account_id IS NOT NULL);

-- 邮箱只能属于 internal 账号（AI 员工/内部员工），不能属于 external 客户。
-- 0041 已安装 mailboxes_validate_account_realm_trg（检查 owner_account_id 的 realm=internal）。

-- +goose Down

-- 恢复 owner_ref 列与 agent 形态
ALTER TABLE mailboxes DROP CONSTRAINT IF EXISTS mailboxes_owner_shape;
ALTER TABLE mailboxes DROP CONSTRAINT IF EXISTS mailboxes_owner_type_check;
ALTER TABLE mailboxes ADD COLUMN owner_ref text;
ALTER TABLE mailboxes
  ADD CONSTRAINT mailboxes_owner_ref_format
    CHECK (owner_ref IS NULL OR owner_ref ~ '^[a-z0-9][a-z0-9._-]{1,62}$'),
  ADD CONSTRAINT mailboxes_owner_type_check CHECK (owner_type IN ('account', 'agent')),
  ADD CONSTRAINT mailboxes_owner_shape
    CHECK ((owner_type = 'account' AND owner_account_id IS NOT NULL AND owner_ref IS NULL)
        OR (owner_type = 'agent' AND owner_account_id IS NULL AND owner_ref IS NOT NULL));

UPDATE mailboxes mb
SET owner_type = 'agent',
    owner_ref = b.owner_ref,
    owner_account_id = NULL,
    updated_at = now()
FROM mailboxes_agent_migration_backup b
WHERE mb.id = b.mailbox_id;

CREATE UNIQUE INDEX mailboxes_agent_uq
  ON mailboxes (owner_ref) WHERE owner_type = 'agent' AND status <> 'deleted';

DELETE FROM accounts a
USING mailboxes_agent_migration_backup b
WHERE a.id = b.account_id AND b.account_created
  AND NOT EXISTS (SELECT 1 FROM mailboxes mb WHERE mb.owner_account_id = a.id);

DELETE FROM audit_events WHERE actor_name = 'migration:0044';
DROP TABLE IF EXISTS mailboxes_agent_migration_backup;
