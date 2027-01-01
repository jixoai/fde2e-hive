-- AI 员工挂靠（agent_attachments）+ 挂靠令牌（api_tokens issued_via=attachment）。
-- 令牌明文/哈希永不出现在这些读路径；挂靠令牌不进属主自服务 /api/tokens。

-- 挂靠 + 令牌元数据列表：管理面（可按 agent/mentor 过滤，分页）或受托人自助（mentor 固定）。
-- token 取该挂靠最新一枚令牌（含已吊销，供 UI 展示状态/前缀）。
-- name: ListAgentAttachments :many
SELECT
  aa.id::text AS id,
  aa.agent_account_id::text AS agent_account_id,
  ag.username AS agent_username,
  ag.display_name AS agent_display_name,
  aa.mentor_account_id::text AS mentor_account_id,
  me.username AS mentor_username,
  me.display_name AS mentor_display_name,
  me.actor_kind AS mentor_actor_kind,
  aa.expires_at,
  aa.revoked_at,
  aa.created_at,
  CASE
    WHEN aa.revoked_at IS NOT NULL THEN 'revoked'
    WHEN aa.expires_at IS NOT NULL AND aa.expires_at <= now() THEN 'expired'
    ELSE 'active'
  END::text AS derived_status,
  COALESCE(tk.id::text, '')::text AS token_id,
  COALESCE(tk.prefix, '')::text AS token_prefix,
  COALESCE(tk.scopes, ARRAY[]::text[])::text[] AS token_scopes,
  tk.expires_at AS token_expires_at,
  tk.last_used_at AS token_last_used_at,
  tk.revoked_at AS token_revoked_at,
  tk.created_at AS token_created_at,
  CASE
    WHEN tk.id IS NULL THEN ''
    WHEN tk.revoked_at IS NOT NULL THEN 'revoked'
    WHEN tk.expires_at IS NOT NULL AND tk.expires_at <= now() THEN 'expired'
    ELSE 'active'
  END::text AS token_status
FROM agent_attachments aa
JOIN accounts ag ON ag.id = aa.agent_account_id
JOIN accounts me ON me.id = aa.mentor_account_id
LEFT JOIN LATERAL (
  SELECT k.id, k.prefix, k.scopes, k.expires_at, k.last_used_at, k.revoked_at, k.created_at
  FROM api_tokens k
  WHERE k.attachment_id = aa.id
  ORDER BY k.created_at DESC, k.id DESC
  LIMIT 1
) tk ON true
WHERE (
    sqlc.narg('agent_account_id')::text IS NULL
    OR aa.agent_account_id = sqlc.narg('agent_account_id')::text::uuid
  )
  AND (
    sqlc.narg('mentor_account_id')::text IS NULL
    OR aa.mentor_account_id = sqlc.narg('mentor_account_id')::text::uuid
  )
  AND (
    sqlc.arg('active_only')::boolean = false
    OR (aa.revoked_at IS NULL AND (aa.expires_at IS NULL OR aa.expires_at > now()))
  )
ORDER BY aa.created_at DESC, aa.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET ((GREATEST(sqlc.arg('page')::int, 1) - 1) * sqlc.arg('page_size')::int);

-- name: CountAgentAttachments :one
SELECT count(*)::bigint AS total
FROM agent_attachments aa
WHERE (
    sqlc.narg('agent_account_id')::text IS NULL
    OR aa.agent_account_id = sqlc.narg('agent_account_id')::text::uuid
  )
  AND (
    sqlc.narg('mentor_account_id')::text IS NULL
    OR aa.mentor_account_id = sqlc.narg('mentor_account_id')::text::uuid
  )
  AND (
    sqlc.arg('active_only')::boolean = false
    OR (aa.revoked_at IS NULL AND (aa.expires_at IS NULL OR aa.expires_at > now()))
  );

-- name: GetAgentAttachmentForUpdate :one
SELECT id::text AS id, agent_account_id::text AS agent_account_id, mentor_account_id::text AS mentor_account_id,
       expires_at, revoked_at
FROM agent_attachments
WHERE id = sqlc.arg('id')::text::uuid
FOR UPDATE;

-- name: CreateAgentAttachment :one
INSERT INTO agent_attachments (agent_account_id, mentor_account_id, expires_at, created_by)
VALUES (
  sqlc.arg('agent_account_id')::text::uuid,
  sqlc.arg('mentor_account_id')::text::uuid,
  sqlc.narg('expires_at')::timestamptz,
  sqlc.narg('created_by')::text::uuid
)
RETURNING id::text AS id, created_at;

-- name: RevokeAgentAttachment :one
UPDATE agent_attachments
SET revoked_at = now(), revoked_by = sqlc.narg('revoked_by')::text::uuid
WHERE id = sqlc.arg('id')::text::uuid
  AND revoked_at IS NULL
RETURNING id::text AS id, revoked_at;

-- name: RevokeAttachmentTokens :many
UPDATE api_tokens
SET revoked_at = now()
WHERE attachment_id = sqlc.arg('attachment_id')::text::uuid
  AND revoked_at IS NULL
RETURNING id::text AS id, name, prefix;

-- name: CreateAttachmentToken :one
INSERT INTO api_tokens (
  id, account_id, name, prefix, token_hash, scopes, expires_at, issued_via, attachment_id, created_at
)
VALUES (
  sqlc.arg('id')::text::uuid,
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('name')::text,
  sqlc.arg('prefix')::text,
  sqlc.arg('token_hash')::text,
  sqlc.arg('scopes')::text[],
  sqlc.narg('expires_at')::timestamptz,
  'attachment',
  sqlc.arg('attachment_id')::text::uuid,
  now()
)
RETURNING id::text AS id, name, prefix, scopes, expires_at, last_used_at, revoked_at, created_at;

-- 有效（active）挂靠令牌：未吊销且未过期。已过期未吊销的令牌不算 active，
-- 允许自然过期后重新签发（不必先轮换）。
-- name: CountActiveAttachmentTokens :one
SELECT count(*)::bigint AS total
FROM api_tokens
WHERE attachment_id = sqlc.arg('attachment_id')::text::uuid
  AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > now());

-- 令牌快速登录：按哈希查令牌 + 属主账号 + 挂靠有效性（不区分失败原因，
-- 由应用层分型审计）。只返回可区分状态的字段。
-- name: GetTokenLoginCandidate :one
SELECT
  t.id::text AS id,
  t.account_id::text AS account_id,
  t.prefix,
  t.scopes,
  t.expires_at,
  t.revoked_at,
  t.issued_via,
  COALESCE(t.attachment_id::text, '')::text AS attachment_id,
  a.username,
  a.display_name,
  a.realm,
  a.actor_kind,
  a.role,
  a.status,
  a.must_change_password,
  a.initial_password_expires_at,
  a.created_via,
  a.created_at AS account_created_at,
  (t.attachment_id IS NOT NULL AND (aa.id IS NULL OR aa.revoked_at IS NOT NULL OR (aa.expires_at IS NOT NULL AND aa.expires_at <= now())))::boolean AS attachment_inactive
FROM api_tokens t
JOIN accounts a ON a.id = t.account_id
LEFT JOIN agent_attachments aa ON aa.id = t.attachment_id
WHERE t.token_hash = sqlc.arg('token_hash')::text;

-- name: TouchAPITokenLastUsedByID :execrows
UPDATE api_tokens
SET last_used_at = now()
WHERE id = sqlc.arg('token_id')::text::uuid
  AND revoked_at IS NULL;

-- 受托方有效挂靠列表（AI 员工直达页）：只含 active 未过期挂靠且 AI 员工仍为
-- internal active agent；按挂靠创建时间倒序。
-- name: ListActiveAttachmentsForMentor :many
SELECT
  aa.id::text AS id,
  aa.agent_account_id::text AS agent_account_id,
  ag.username AS agent_username,
  ag.display_name AS agent_display_name,
  aa.expires_at,
  aa.created_at
FROM agent_attachments aa
JOIN accounts ag ON ag.id = aa.agent_account_id
WHERE aa.mentor_account_id = sqlc.arg('mentor_account_id')::text::uuid
  AND aa.revoked_at IS NULL
  AND (aa.expires_at IS NULL OR aa.expires_at > now())
  AND ag.realm = 'internal'
  AND ag.actor_kind = 'agent'
  AND ag.status = 'active'
ORDER BY aa.created_at DESC, aa.id DESC;

-- 挂靠当前未吊销令牌（至多一枚，由 api_tokens_attachment_active_uq 部分唯一索引
-- 保证）加行锁读取，用于 AI 员工直达的幂等确保/升级判定（是否过期由应用层按
-- expires_at 判断）。
-- name: GetUnrevokedAttachmentTokenForUpdate :one
SELECT
  id::text AS id,
  token_hash,
  prefix,
  expires_at,
  created_at
FROM api_tokens
WHERE attachment_id = sqlc.arg('attachment_id')::text::uuid
  AND revoked_at IS NULL
ORDER BY created_at DESC, id DESC
LIMIT 1
FOR UPDATE;
