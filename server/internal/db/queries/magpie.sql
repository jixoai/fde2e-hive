-- Hive Magpie 服务管理：实例 / 分组 / 用户专属 key。

-- name: ListMagpieServices :many
SELECT s.id::text AS id, s.slug, s.name, s.base_url, s.enabled, s.is_default,
  s.created_at, s.updated_at,
  (octet_length(s.web_key_sealed) > 0) AS web_key_configured,
  (SELECT count(*)::int FROM magpie_user_keys k WHERE k.service_id = s.id) AS user_key_count
FROM magpie_services s
ORDER BY s.is_default DESC, s.slug;

-- name: CountMagpieServices :one
SELECT count(*)::int FROM magpie_services;

-- name: GetMagpieServiceByID :one
SELECT id::text, slug, name, base_url, web_key_sealed, enabled, is_default, created_by::text, created_at, updated_at
FROM magpie_services
WHERE id = sqlc.arg('id')::text::uuid;

-- name: GetMagpieServiceBySlug :one
SELECT id::text, slug, name, base_url, web_key_sealed, enabled, is_default, created_by::text, created_at, updated_at
FROM magpie_services
WHERE slug = sqlc.arg('slug')::text;

-- name: GetDefaultMagpieService :one
SELECT id::text, slug, name, base_url, web_key_sealed, enabled, is_default, created_by::text, created_at, updated_at
FROM magpie_services
WHERE is_default AND enabled
LIMIT 1;

-- name: InsertMagpieService :one
INSERT INTO magpie_services (id, slug, name, base_url, web_key_sealed, enabled, is_default, created_by)
VALUES (
  sqlc.arg('id')::text::uuid,
  sqlc.arg('slug')::text,
  sqlc.arg('name')::text,
  sqlc.arg('base_url')::text,
  sqlc.arg('web_key_sealed')::bytea,
  sqlc.arg('enabled')::bool,
  sqlc.arg('is_default')::bool,
  sqlc.narg('created_by')::text::uuid
)
RETURNING id::text, slug, name, base_url, enabled, is_default, created_at, updated_at;

-- name: UpdateMagpieService :one
UPDATE magpie_services
SET name = sqlc.arg('name')::text,
    base_url = sqlc.arg('base_url')::text,
    web_key_sealed = sqlc.arg('web_key_sealed')::bytea,
    enabled = sqlc.arg('enabled')::bool,
    is_default = sqlc.arg('is_default')::bool,
    updated_at = now()
WHERE id = sqlc.arg('id')::text::uuid
RETURNING id::text, updated_at;

-- name: ClearDefaultMagpieService :exec
UPDATE magpie_services
SET is_default = false, updated_at = now()
WHERE is_default AND id <> sqlc.arg('id')::text::uuid;

-- name: DeleteMagpieService :execrows
DELETE FROM magpie_services WHERE id = sqlc.arg('id')::text::uuid;

-- name: CountMagpieUserKeysByService :one
SELECT count(*)::int FROM magpie_user_keys WHERE service_id = sqlc.arg('service_id')::text::uuid;

-- name: ListMagpieGroups :many
SELECT g.key, g.name, g.default_balance_cents, g.concurrency, g.sort_order, g.created_at, g.updated_at,
  (SELECT count(*)::int FROM magpie_user_keys k WHERE k.group_key = g.key) AS member_count
FROM magpie_groups g
ORDER BY g.sort_order, g.key;

-- name: GetMagpieGroup :one
SELECT g.key, g.name, g.default_balance_cents, g.concurrency, g.sort_order, g.created_at, g.updated_at,
  (SELECT count(*)::int FROM magpie_user_keys k WHERE k.group_key = g.key) AS member_count
FROM magpie_groups g
WHERE g.key = sqlc.arg('key')::text;

-- name: UpdateMagpieGroup :one
UPDATE magpie_groups
SET name = sqlc.arg('name')::text,
    default_balance_cents = sqlc.arg('default_balance_cents')::int,
    concurrency = sqlc.arg('concurrency')::int,
    updated_at = now()
WHERE key = sqlc.arg('key')::text
RETURNING key, name, default_balance_cents, concurrency, sort_order, created_at, updated_at;

-- name: AcquireMagpieBindingLock :exec
SELECT pg_advisory_xact_lock(hashtext(sqlc.arg('key')::text));

-- name: GetMagpieUserKeyByAccount :one
SELECT account_id::text, service_id::text, magpie_key_id, magpie_key_name, magpie_key_masked,
  magpie_key_secret_sealed, group_key, balance_cents, created_at, updated_at
FROM magpie_user_keys
WHERE account_id = sqlc.arg('account_id')::text::uuid;

-- name: InsertMagpieUserKey :execrows
INSERT INTO magpie_user_keys (
  account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked,
  magpie_key_secret_sealed, group_key, balance_cents, quotas_enabled, used_cents
)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('service_id')::text::uuid,
  sqlc.arg('magpie_key_id')::text,
  sqlc.arg('magpie_key_name')::text,
  sqlc.arg('magpie_key_masked')::text,
  sqlc.arg('magpie_key_secret_sealed')::bytea,
  sqlc.arg('group_key')::text,
  sqlc.arg('balance_cents')::int,
  sqlc.arg('quotas_enabled')::bool,
  sqlc.arg('used_cents')::int
)
ON CONFLICT (account_id) DO NOTHING;

-- name: ListMagpieBindings :many
SELECT k.account_id::text AS account_id, a.username, a.display_name,
  k.service_id::text AS service_id, s.name AS service_name, s.slug AS service_slug, s.base_url,
  k.magpie_key_id, k.magpie_key_name, k.magpie_key_masked,
  k.group_key, g.name AS group_name, g.concurrency, k.balance_cents,
  k.quotas_enabled, k.used_cents, k.usage_synced_at,
  k.created_at, k.updated_at
FROM magpie_user_keys k
JOIN accounts a ON a.id = k.account_id
JOIN magpie_services s ON s.id = k.service_id
JOIN magpie_groups g ON g.key = k.group_key
ORDER BY k.updated_at DESC, a.username;

-- name: ListMagpieBindingsForGroup :many
SELECT k.account_id::text AS account_id, a.username, a.display_name,
  k.service_id::text AS service_id, s.name AS service_name, s.base_url,
  k.magpie_key_id, k.magpie_key_name, k.magpie_key_masked,
  k.group_key, k.balance_cents, k.used_cents, k.created_at, k.updated_at
FROM magpie_user_keys k
JOIN accounts a ON a.id = k.account_id
JOIN magpie_services s ON s.id = k.service_id
WHERE k.group_key = sqlc.arg('group_key')::text
ORDER BY a.username;

-- name: ListMagpieBindingsByAccounts :many
SELECT k.account_id::text AS account_id, a.username, a.display_name,
  k.service_id::text AS service_id, s.name AS service_name, s.base_url,
  k.magpie_key_id, k.magpie_key_name, k.magpie_key_masked,
  k.group_key, k.balance_cents, k.quotas_enabled, k.used_cents, k.usage_synced_at,
  k.created_at, k.updated_at
FROM magpie_user_keys k
JOIN accounts a ON a.id = k.account_id
JOIN magpie_services s ON s.id = k.service_id
WHERE k.account_id::text = ANY(sqlc.arg('account_ids')::text[])
ORDER BY a.username;

-- name: UpdateMagpieUserKeyService :execrows
UPDATE magpie_user_keys
SET service_id = sqlc.arg('service_id')::text::uuid,
    magpie_key_id = sqlc.arg('magpie_key_id')::text,
    magpie_key_name = sqlc.arg('magpie_key_name')::text,
    magpie_key_masked = sqlc.arg('magpie_key_masked')::text,
    magpie_key_secret_sealed = sqlc.arg('magpie_key_secret_sealed')::bytea,
    quotas_enabled = true,
    used_cents = 0,
    usage_synced_at = NULL,
    updated_at = clock_timestamp()
WHERE account_id = sqlc.arg('account_id')::text::uuid;

-- name: UpdateMagpieUserGroup :execrows
UPDATE magpie_user_keys
SET group_key = sqlc.arg('group_key')::text, updated_at = now()
WHERE account_id = sqlc.arg('account_id')::text::uuid;

-- name: UpdateMagpieUserGroupAndBalance :execrows
-- clock_timestamp() (not the transaction's now()) records the actual write
-- time so a concurrent usage-sync snapshot taken before this write is guarded
-- out by the updated_at < snapshot_at checks on the cache updates below.
UPDATE magpie_user_keys
SET group_key = sqlc.arg('group_key')::text,
    balance_cents = sqlc.arg('balance_cents')::int,
    updated_at = clock_timestamp()
WHERE account_id = sqlc.arg('account_id')::text::uuid;

-- name: UpdateMagpieUserBalance :execrows
UPDATE magpie_user_keys
SET balance_cents = sqlc.arg('balance_cents')::int, updated_at = clock_timestamp()
WHERE account_id = sqlc.arg('account_id')::text::uuid;

-- name: DeleteMagpieUserKey :execrows
DELETE FROM magpie_user_keys WHERE account_id = sqlc.arg('account_id')::text::uuid;

-- name: GetMagpieServiceSecretsByIDs :many
SELECT id::text, base_url, web_key_sealed FROM magpie_services
WHERE id::text = ANY(sqlc.arg('ids')::text[])
;

-- name: InsertChatSession :exec
INSERT INTO chat_sessions (token_hash, account_id, ip, user_agent, expires_at)
VALUES (
  sqlc.arg('token_hash')::text,
  sqlc.arg('account_id')::text::uuid,
  sqlc.narg('ip')::text::inet,
  sqlc.narg('user_agent')::text,
  sqlc.arg('expires_at')::timestamptz
);

-- name: GetChatSessionByTokenHash :one
SELECT s.id::text AS id, s.account_id::text AS account_id, s.token_hash, s.expires_at, s.created_at,
  a.username, a.display_name, a.realm, a.actor_kind,
  a.role, a.status, a.must_change_password, a.initial_password_expires_at, a.created_via,
  a.created_at AS account_created_at
FROM chat_sessions s
JOIN accounts a ON a.id = s.account_id
WHERE s.token_hash = sqlc.arg('token_hash')::text
  AND s.expires_at > now()
  AND s.revoked_at IS NULL;

-- name: RevokeChatSessionByTokenHash :execrows
UPDATE chat_sessions
SET revoked_at = now()
WHERE token_hash = sqlc.arg('token_hash')::text
  AND revoked_at IS NULL;

-- name: RevokeChatSessionsByAccount :execrows
UPDATE chat_sessions
SET revoked_at = now()
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND revoked_at IS NULL;

-- name: ListAccountsBrief :many
SELECT id::text AS id, username, display_name, role, status
FROM accounts
ORDER BY username;

-- name: GetAccountsByIDs :many
SELECT id::text AS id, username, display_name, role, status
FROM accounts
WHERE id::text = ANY(sqlc.arg('ids')::text[])
ORDER BY username;

-- name: SetMagpieServiceUpdated :exec
UPDATE magpie_services SET updated_at = now() WHERE id = sqlc.arg('id')::text::uuid;

-- name: GetMagpieServiceForUpdate :one
SELECT id::text, slug, name, base_url, web_key_sealed, enabled, is_default, created_at, updated_at
FROM magpie_services
WHERE id = sqlc.arg('id')::text::uuid
FOR UPDATE;

-- name: GetMagpieGroupForUpdate :one
SELECT key, name, default_balance_cents, concurrency, sort_order, created_at, updated_at
FROM magpie_groups
WHERE key = sqlc.arg('key')::text
FOR UPDATE;

-- name: GetMagpieUserKeyDetailByAccount :one
SELECT k.account_id::text AS account_id, a.username, a.display_name,
  k.service_id::text AS service_id,
  s.slug AS service_slug, s.name AS service_name, s.base_url, s.enabled AS service_enabled,
  k.magpie_key_id, k.magpie_key_name, k.magpie_key_masked, k.magpie_key_secret_sealed,
  k.group_key, g.name AS group_name, g.concurrency, g.default_balance_cents,
  k.balance_cents, k.quotas_enabled, k.used_cents, k.usage_synced_at,
  k.created_at, k.updated_at
FROM magpie_user_keys k
JOIN accounts a ON a.id = k.account_id
JOIN magpie_services s ON s.id = k.service_id
JOIN magpie_groups g ON g.key = k.group_key
WHERE k.account_id = sqlc.arg('account_id')::text::uuid;

-- name: GetAccountIDByUsername :one
SELECT id::text AS id, username FROM accounts WHERE username = sqlc.arg('username')::text;


-- name: GetMagpieClockTime :one
SELECT clock_timestamp()::timestamptz AS now;

-- name: ListMagpieBindingsForSync :many
SELECT k.account_id::text AS account_id, k.service_id::text AS service_id,
  k.magpie_key_id, k.magpie_key_name, k.quotas_enabled
FROM magpie_user_keys k
WHERE k.service_id = sqlc.arg('service_id')::text::uuid
ORDER BY k.account_id;

-- name: UpdateMagpieUserUsage :execrows
-- updated_at guard: a write-path update (balance/group change) bumps updated_at;
-- a sync snapshot taken before that write must not clobber the fresher cache.
-- usage_synced_at guard: a fresh sync/refresh does not bump updated_at, so
-- without this second guard two concurrent fresh writers (background sync and
-- POST /api/chat/points/refresh in another process) could land the older
-- snapshot last and overwrite the newer cache.
-- balance_cents is the wallet balance derived from Magpie costLeft (sync /
-- refresh); pass NULL from write paths that persist balance separately.
UPDATE magpie_user_keys
SET used_cents = sqlc.arg('used_cents')::int,
    balance_cents = COALESCE(sqlc.narg('balance_cents')::int, balance_cents),
    usage_synced_at = sqlc.arg('snapshot_at')::timestamptz
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND magpie_key_id = sqlc.arg('magpie_key_id')::text
  AND updated_at < sqlc.arg('snapshot_at')::timestamptz
  AND (usage_synced_at IS NULL OR usage_synced_at < sqlc.arg('snapshot_at')::timestamptz);

-- name: UpdateMagpieUserUsageCached :execrows
UPDATE magpie_user_keys
SET used_cents = sqlc.arg('used_cents')::int
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND magpie_key_id = sqlc.arg('magpie_key_id')::text
  AND updated_at < sqlc.arg('snapshot_at')::timestamptz;

-- name: UpdateMagpieUserQuotasEnabled :execrows
UPDATE magpie_user_keys
SET quotas_enabled = sqlc.arg('quotas_enabled')::bool
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND magpie_key_id = sqlc.arg('magpie_key_id')::text
  AND updated_at < sqlc.arg('snapshot_at')::timestamptz;
