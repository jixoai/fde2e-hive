-- 0061_agent_default_owner.sql — 存量 AI 员工回填默认挂靠 HiveOwner
--
-- 归属：change feat-agent-default-quick-access（Owner 需求：HiveOwner 作为超级管理员默认挂靠
-- 所有 AI 员工，AI 员工创建时已默认挂在它名下）。
--
--   * 默认管理员解析：最早创建的 active internal human admin（生产即 hiveowner，created_at 最早）。
--     无任何合格管理员时整段跳过（不失败）。
--   * 对每个 realm='internal' 且 actor_kind='agent' 的账号：若尚无指向该管理员的 active
--     （revoked_at IS NULL）挂靠，则插入一条 agent_attachments（created_by NULL、expires_at NULL）。
--     已有有效对（例如生产 manor2001→hiveowner）不重复；其他受托方的既有挂靠保留；human/external
--     账号不动。
--   * 仅对「本次 INSERT ... RETURNING 实际插入」的行写 agent.attachment.create 审计
--     （actor 'migration:0061'，meta 带 attachmentId/agentAccountId/mentorAccountId/source），
--     既存的手工行（含 created_by IS NULL 的历史行）不会被误归属为迁移行。
--
-- Down：按 migration:0061 审计的 attachmentId 精确找到本次迁移插入的行——先吊销其挂靠令牌，
-- 再删除这些行，最后清理 migration:0061 审计；手工行（含 created_by IS NULL 的历史行）保留。

-- +goose Up

CREATE TEMP TABLE migration_0061_inserted (
  id                uuid PRIMARY KEY,
  agent_account_id  uuid NOT NULL,
  mentor_account_id uuid NOT NULL
) ON COMMIT DROP;

WITH candidates AS (
  SELECT agent.id AS agent_account_id, adm.id AS mentor_account_id
  FROM accounts agent
  CROSS JOIN LATERAL (
    SELECT a.id
    FROM accounts a
    WHERE a.realm = 'internal'
      AND a.actor_kind = 'human'
      AND a.role = 'admin'
      AND a.status = 'active'
    ORDER BY a.created_at ASC, a.id ASC
    LIMIT 1
  ) adm
  WHERE agent.realm = 'internal'
    AND agent.actor_kind = 'agent'
    AND NOT EXISTS (
      SELECT 1 FROM agent_attachments aa
      WHERE aa.agent_account_id = agent.id
        AND aa.mentor_account_id = adm.id
        AND aa.revoked_at IS NULL
    )
),
inserted AS (
  INSERT INTO agent_attachments (agent_account_id, mentor_account_id, expires_at, created_by)
  SELECT agent_account_id, mentor_account_id, NULL, NULL FROM candidates
  ON CONFLICT (agent_account_id, mentor_account_id) WHERE revoked_at IS NULL DO NOTHING
  RETURNING id, agent_account_id, mentor_account_id
)
INSERT INTO migration_0061_inserted (id, agent_account_id, mentor_account_id)
SELECT id, agent_account_id, mentor_account_id FROM inserted;

INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT i.agent_account_id,
       'migration:0061',
       'agent.attachment.create',
       'agent_attachment',
       i.id::text,
       '迁移回填 AI 员工默认挂靠（HiveOwner）',
       'info',
       jsonb_build_object(
         'attachmentId', i.id,
         'agentAccountId', i.agent_account_id,
         'mentorAccountId', i.mentor_account_id,
         'source', 'migration:0061',
         'reason', 'default_owner_backfill'
       )
FROM migration_0061_inserted i;

-- +goose Down

-- 先吊销迁移挂靠的令牌（令牌与挂靠会话随即失效；api_tokens.attachment_id 为 ON DELETE SET NULL）
UPDATE api_tokens
SET revoked_at = now()
WHERE revoked_at IS NULL
  AND attachment_id IN (
    SELECT a.id
    FROM agent_attachments a
    JOIN audit_events e
      ON e.actor_name = 'migration:0061'
     AND e.event_type = 'agent.attachment.create'
     AND e.meta->>'attachmentId' = a.id::text
  );

DELETE FROM agent_attachments a
WHERE EXISTS (
  SELECT 1 FROM audit_events e
  WHERE e.actor_name = 'migration:0061'
    AND e.event_type = 'agent.attachment.create'
    AND e.meta->>'attachmentId' = a.id::text
);

DELETE FROM audit_events WHERE actor_name = 'migration:0061';
