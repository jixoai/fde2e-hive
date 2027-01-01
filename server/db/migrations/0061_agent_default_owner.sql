-- 0061_agent_default_owner.sql — 存量 AI 员工回填默认挂靠 HiveOwner
--
-- 归属：change feat-agent-default-quick-access（Owner 需求：HiveOwner 作为超级管理员默认挂靠
-- 所有 AI 员工，AI 员工创建时已默认挂靠在它名下）。
--
--   * 默认管理员解析：最早创建的 active internal human admin（生产即 hiveowner，created_at 最早）。
--     无任何合格管理员时整段跳过（不失败）。
--   * 对每个 realm='internal' 且 actor_kind='agent' 的账号：若尚无指向该管理员的 active
--     （revoked_at IS NULL）挂靠，则插入一条 agent_attachments（created_by NULL 标记迁移行，
--     expires_at NULL）。已有有效对（例如生产 manor2001→hiveowner）不重复；其他受托方的既有
--     挂靠保留；human/external 账号不动。
--   * 每条插入写一条 agent.attachment.create 审计（actor 'migration:0061'，中文 summary，
--     target 为 AI 员工账号）。
--
-- Down：删除 created_by IS NULL 的迁移行并清理 migration:0061 审计；手动创建的挂靠保留。

-- +goose Up

INSERT INTO agent_attachments (agent_account_id, mentor_account_id, expires_at, created_by)
SELECT agent.id, adm.id, NULL, NULL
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
ON CONFLICT (agent_account_id, mentor_account_id) WHERE revoked_at IS NULL DO NOTHING;

INSERT INTO audit_events (account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta)
SELECT aa.agent_account_id,
       'migration:0061',
       'agent.attachment.create',
       'agent_attachment',
       aa.id::text,
       '迁移回填 AI 员工默认挂靠（HiveOwner）',
       'info',
       jsonb_build_object(
         'attachmentId', aa.id,
         'agentAccountId', aa.agent_account_id,
         'mentorAccountId', aa.mentor_account_id,
         'source', 'migration:0061',
         'reason', 'default_owner_backfill'
       )
FROM agent_attachments aa
WHERE aa.created_by IS NULL
  AND aa.revoked_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM audit_events ae
    WHERE ae.actor_name = 'migration:0061'
      AND ae.event_type = 'agent.attachment.create'
      AND ae.target_id = aa.id::text
  );

-- +goose Down

DELETE FROM audit_events WHERE actor_name = 'migration:0061';
DELETE FROM agent_attachments WHERE created_by IS NULL;
