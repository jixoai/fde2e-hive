-- WebAuthn / Passkeys 查询（change phase2-hive-auth）。
-- 凭据纪律：credential public key 公开安全；ceremony session data 只存加密字节，clash 明文不落库。

-- name: ListWebAuthnCredentialsByAccount :many
SELECT
  id::text AS id,
  account_id::text AS account_id,
  credential_id,
  public_key,
  sign_count,
  rp_id,
  aaguid,
  name,
  transports,
  backup_eligible,
  backup_state,
  created_at,
  last_used_at
FROM webauthn_credentials
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND unusable_at IS NULL
ORDER BY created_at DESC, id DESC;

-- name: GetWebAuthnCredentialByCredentialID :one
SELECT
  id::text AS id,
  account_id::text AS account_id,
  credential_id,
  public_key,
  sign_count,
  rp_id,
  aaguid,
  name,
  transports,
  backup_eligible,
  backup_state,
  created_at,
  last_used_at
FROM webauthn_credentials
WHERE credential_id = sqlc.arg('credential_id')::bytea
  AND unusable_at IS NULL;

-- name: InsertWebAuthnCredential :one
INSERT INTO webauthn_credentials (
  account_id, credential_id, public_key, sign_count, rp_id, aaguid, name, transports,
  backup_eligible, backup_state
)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('credential_id')::bytea,
  sqlc.arg('public_key')::bytea,
  sqlc.arg('sign_count')::bigint,
  sqlc.arg('rp_id')::text,
  sqlc.arg('aaguid')::bytea,
  sqlc.arg('name')::text,
  sqlc.arg('transports')::text[],
  sqlc.arg('backup_eligible')::bool,
  sqlc.arg('backup_state')::bool
)
RETURNING id::text AS id, created_at;

-- name: UpdateWebAuthnCredentialSignCount :execrows
-- 登录成功后原子推进计数器：仅当存量计数为 0（未启用计数）或新值严格大于存量时才更新。
-- 返回 0 行表示并发轮次已抢先推进（或回退），调用方必须按 sign_count_rollback 拒绝并回滚。
UPDATE webauthn_credentials
SET sign_count   = sqlc.arg('sign_count')::bigint,
    last_used_at = now()
WHERE id = sqlc.arg('id')::text::uuid
  AND (sign_count = 0 OR sqlc.arg('sign_count')::bigint > sign_count);

-- name: RenameWebAuthnCredential :execrows
UPDATE webauthn_credentials
SET name = sqlc.arg('name')::text
WHERE id = sqlc.arg('id')::text::uuid
  AND account_id = sqlc.arg('account_id')::text::uuid;

-- name: DeleteWebAuthnCredential :execrows
DELETE FROM webauthn_credentials
WHERE id = sqlc.arg('id')::text::uuid
  AND account_id = sqlc.arg('account_id')::text::uuid;

-- name: InsertWebAuthnCeremony :exec
INSERT INTO webauthn_ceremonies (ceremony_hash, purpose, account_id, session_data_sealed, expires_at)
VALUES (
  sqlc.arg('ceremony_hash')::text,
  sqlc.arg('purpose')::text,
  sqlc.narg('account_id')::text::uuid,
  sqlc.arg('session_data_sealed')::bytea,
  sqlc.arg('expires_at')::timestamptz
);

-- name: ConsumeWebAuthnCeremony :one
-- 单次消费：条件更新即唯一赢家门槛；purpose/account 不匹配也失败。
UPDATE webauthn_ceremonies
SET consumed_at = now()
WHERE ceremony_hash = sqlc.arg('ceremony_hash')::text
  AND purpose = sqlc.arg('purpose')::text
  AND consumed_at IS NULL
  AND expires_at > now()
  AND (sqlc.narg('account_id')::text IS NULL OR account_id = sqlc.narg('account_id')::text::uuid)
  AND (sqlc.narg('account_id')::text IS NOT NULL OR account_id IS NULL)
RETURNING
  id::text AS id,
  purpose,
  (COALESCE(account_id::text, ''))::text AS account_id,
  session_data_sealed,
  expires_at;

-- name: DeleteExpiredWebAuthnCeremonies :execrows
DELETE FROM webauthn_ceremonies
WHERE expires_at < now() - interval '1 hour';
