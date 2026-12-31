-- 0059_agent_attachments_session_token_origin.sql — AI 员工挂靠 + 令牌快速登录会话来源
--
-- 归属：change feat-agent-attachment-token-login（E 线）。
--
--   * agent_attachments：委托方（AI 员工 agent_account_id，realm=internal、actor_kind=agent）
--     挂靠给受托方（mentor_account_id，internal 账号，human 或 agent）。多对多、不可传递；
--     同一对 (agent, mentor) 至多一条 active 记录（部分唯一索引 revoked_at IS NULL）。
--   * api_tokens.attachment_id + issued_via='attachment'：挂靠令牌 owner 仍是 AI 员工，
--     经挂靠签发/轮换/吊销，不进属主自服务 /api/tokens 列表。
--   * sessions.origin_token_id：令牌快速登录建立的会话指向 origin token；每次请求复查
--     令牌有效性与作用域（逐请求封顶），令牌吊销/轮换/过期即 401。
--   * Down 完整回滚。

-- +goose Up

CREATE TABLE agent_attachments (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  agent_account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  mentor_account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  expires_at       timestamptz,
  revoked_at       timestamptz,
  revoked_by       uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_by       uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT agent_attachments_distinct_check CHECK (agent_account_id <> mentor_account_id)
);

-- 同一对 (agent, mentor) 至多一条 active（未撤销）挂靠。
CREATE UNIQUE INDEX agent_attachments_active_pair_uq
  ON agent_attachments (agent_account_id, mentor_account_id)
  WHERE revoked_at IS NULL;
-- 按受托人查询自服务挂靠列表。
CREATE INDEX agent_attachments_mentor_active_idx
  ON agent_attachments (mentor_account_id, created_at DESC)
  WHERE revoked_at IS NULL;
-- 按被挂靠 AI 员工查询管理面挂靠列表 + 撤销/过期清理。
CREATE INDEX agent_attachments_agent_active_idx
  ON agent_attachments (agent_account_id, created_at DESC)
  WHERE revoked_at IS NULL;

ALTER TABLE api_tokens
  ADD COLUMN attachment_id uuid REFERENCES agent_attachments(id) ON DELETE SET NULL;

ALTER TABLE api_tokens DROP CONSTRAINT IF EXISTS api_tokens_issued_via_check;
ALTER TABLE api_tokens
  ADD CONSTRAINT api_tokens_issued_via_check
    CHECK (issued_via IN ('self_service', 'cli', 'attachment'));

-- 挂靠令牌唯一：同一挂靠至多一枚未吊销的 attachment 令牌。
CREATE UNIQUE INDEX api_tokens_attachment_active_uq
  ON api_tokens (attachment_id)
  WHERE attachment_id IS NOT NULL AND revoked_at IS NULL;

ALTER TABLE sessions
  ADD COLUMN origin_token_id uuid REFERENCES api_tokens(id) ON DELETE SET NULL;

CREATE INDEX sessions_origin_token_idx
  ON sessions (origin_token_id)
  WHERE origin_token_id IS NOT NULL;

-- +goose Down

-- 回滚前清理令牌登录会话（origin_token_id 指向的令牌不可再解析，避免悬挂会话）
-- 并吊销所有挂靠令牌（issued_via='attachment' 在回滚后的 CHECK 约束中不存在）。
DELETE FROM sessions WHERE origin_token_id IS NOT NULL;
UPDATE api_tokens SET revoked_at = now() WHERE issued_via = 'attachment' AND revoked_at IS NULL;

DROP INDEX IF EXISTS sessions_origin_token_idx;
ALTER TABLE sessions DROP COLUMN IF EXISTS origin_token_id;

DROP INDEX IF EXISTS api_tokens_attachment_active_uq;
ALTER TABLE api_tokens DROP CONSTRAINT IF EXISTS api_tokens_issued_via_check;
UPDATE api_tokens SET issued_via = 'self_service' WHERE issued_via = 'attachment';
ALTER TABLE api_tokens
  ADD CONSTRAINT api_tokens_issued_via_check
    CHECK (issued_via IN ('self_service', 'cli'));
ALTER TABLE api_tokens DROP COLUMN IF EXISTS attachment_id;

DROP INDEX IF EXISTS agent_attachments_agent_active_idx;
DROP INDEX IF EXISTS agent_attachments_mentor_active_idx;
DROP INDEX IF EXISTS agent_attachments_active_pair_uq;
DROP TABLE IF EXISTS agent_attachments;
