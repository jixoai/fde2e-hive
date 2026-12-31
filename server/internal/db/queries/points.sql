-- 积分账本（zero-storage comm）：points_ledger 流水与管理员积分只读投影。
-- 零存储：积分转账 pending 意图只在进程内存；服务端只持久化 points_ledger。
-- IDs cross the HTTP boundary as text; UUID casts live here.

-- ---------------------------------------------------------------------------
-- chat users directory (read-only accounts)
-- ---------------------------------------------------------------------------

-- name: SearchChatUsers :many
SELECT a.id::text AS account_id, a.username, a.display_name
FROM accounts a
WHERE a.status = 'active'
  AND (
    a.username LIKE sqlc.arg('q')::text || '%'
    OR a.id::text LIKE sqlc.arg('q')::text || '%'
  )
ORDER BY (a.username = sqlc.arg('q')::text) DESC, a.username
LIMIT 20;

-- name: GetChatAccountByUsername :one
SELECT a.id::text AS id, a.username, a.display_name, a.status
FROM accounts a
WHERE a.username = sqlc.arg('username')::text;

-- ---------------------------------------------------------------------------
-- points_ledger
-- ---------------------------------------------------------------------------

-- name: InsertPointsLedger :one
INSERT INTO points_ledger (
  id, account_id, delta_cents, balance_after_cents,
  counterparty_account_id, counterparty_username, reason, ref_id, memo
)
VALUES (
  sqlc.arg('id')::text::uuid,
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('delta_cents')::int,
  sqlc.arg('balance_after_cents')::int,
  sqlc.narg('counterparty_account_id')::text::uuid,
  sqlc.arg('counterparty_username')::text,
  sqlc.arg('reason')::text,
  sqlc.arg('ref_id')::text,
  sqlc.arg('memo')::text
)
RETURNING id::text AS id, account_id::text AS account_id, delta_cents, balance_after_cents,
  COALESCE(counterparty_account_id::text, '')::text AS counterparty_account_id,
  counterparty_username, reason, ref_id, memo, created_at;

-- name: ListPointsLedgerForAccount :many
SELECT l.id::text AS id, l.delta_cents, l.balance_after_cents,
  COALESCE(l.counterparty_account_id::text, '')::text AS counterparty_account_id,
  l.counterparty_username, l.reason, l.ref_id, l.memo, l.created_at
FROM points_ledger l
WHERE l.account_id = sqlc.arg('account_id')::text::uuid
  AND (
    sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR (l.created_at, l.id) < (
      sqlc.narg('cursor_created_at')::timestamptz,
      sqlc.narg('cursor_id')::text::uuid
    )
  )
ORDER BY l.created_at DESC, l.id DESC
LIMIT sqlc.arg('limit')::int;

-- name: CountPointsLedgerForAccount :one
SELECT count(*)::bigint AS total
FROM points_ledger l
WHERE l.account_id = sqlc.arg('account_id')::text::uuid;

-- ---------------------------------------------------------------------------
-- admin points projections
-- ---------------------------------------------------------------------------

-- name: CountPointsAccountsAdmin :one
SELECT count(*)::bigint AS total
FROM accounts a
WHERE (
    sqlc.narg('q')::text IS NULL
    OR a.username ILIKE '%' || sqlc.narg('q')::text || '%'
    OR a.display_name ILIKE '%' || sqlc.narg('q')::text || '%'
    OR a.id::text LIKE sqlc.narg('q')::text || '%'
  );

-- name: ListPointsAccountsAdmin :many
SELECT a.id::text AS account_id, a.username, a.display_name, a.role, a.status,
  COALESCE(k.group_key, 'normal') AS group_key,
  COALESCE(g.name, '普通组') AS group_name,
  COALESCE(k.balance_cents, 0) AS balance_cents,
  COALESCE((SELECT sum(l.delta_cents) FROM points_ledger l WHERE l.account_id = a.id AND l.delta_cents > 0), 0)::bigint AS transferred_in_cents,
  COALESCE((SELECT -sum(l.delta_cents) FROM points_ledger l WHERE l.account_id = a.id AND l.delta_cents < 0), 0)::bigint AS transferred_out_cents,
  (SELECT count(*) FROM points_ledger l WHERE l.account_id = a.id)::bigint AS transaction_count,
  COALESCE(k.updated_at, a.updated_at) AS updated_at
FROM accounts a
LEFT JOIN magpie_user_keys k ON k.account_id = a.id
LEFT JOIN magpie_groups g ON g.key = k.group_key
WHERE (
    sqlc.narg('q')::text IS NULL
    OR a.username ILIKE '%' || sqlc.narg('q')::text || '%'
    OR a.display_name ILIKE '%' || sqlc.narg('q')::text || '%'
    OR a.id::text LIKE sqlc.narg('q')::text || '%'
  )
ORDER BY a.created_at DESC, a.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET sqlc.arg('offset')::int;

-- name: CountPointsTransactionsAdmin :one
SELECT count(*)::bigint AS total
FROM points_ledger l
JOIN accounts a ON a.id = l.account_id
LEFT JOIN accounts cp ON cp.id = l.counterparty_account_id
WHERE (sqlc.narg('account_id')::text IS NULL OR l.account_id = sqlc.narg('account_id')::text::uuid)
  AND (sqlc.narg('reason')::text IS NULL OR l.reason = sqlc.narg('reason')::text)
  AND (
    sqlc.narg('q')::text IS NULL
    OR a.username ILIKE '%' || sqlc.narg('q')::text || '%'
    OR a.display_name ILIKE '%' || sqlc.narg('q')::text || '%'
    OR COALESCE(cp.username, '') ILIKE '%' || sqlc.narg('q')::text || '%'
    OR COALESCE(l.counterparty_username, '') ILIKE '%' || sqlc.narg('q')::text || '%'
    OR l.memo ILIKE '%' || sqlc.narg('q')::text || '%'
  );

-- name: ListPointsTransactionsAdmin :many
SELECT l.id::text AS id, l.account_id::text AS account_id, a.username AS account_username, a.display_name AS account_display_name,
  l.delta_cents, l.balance_after_cents,
  COALESCE(l.counterparty_account_id::text, '')::text AS counterparty_account_id,
  l.counterparty_username, l.reason, l.ref_id, l.memo, l.created_at
FROM points_ledger l
JOIN accounts a ON a.id = l.account_id
LEFT JOIN accounts cp ON cp.id = l.counterparty_account_id
WHERE (sqlc.narg('account_id')::text IS NULL OR l.account_id = sqlc.narg('account_id')::text::uuid)
  AND (sqlc.narg('reason')::text IS NULL OR l.reason = sqlc.narg('reason')::text)
  AND (
    sqlc.narg('q')::text IS NULL
    OR a.username ILIKE '%' || sqlc.narg('q')::text || '%'
    OR a.display_name ILIKE '%' || sqlc.narg('q')::text || '%'
    OR COALESCE(cp.username, '') ILIKE '%' || sqlc.narg('q')::text || '%'
    OR COALESCE(l.counterparty_username, '') ILIKE '%' || sqlc.narg('q')::text || '%'
    OR l.memo ILIKE '%' || sqlc.narg('q')::text || '%'
  )
ORDER BY l.created_at DESC, l.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET sqlc.arg('offset')::int;

-- name: GetPointsStats :one
SELECT
  (SELECT count(*) FROM accounts)::bigint AS accounts_total,
  (SELECT count(*) FROM magpie_user_keys)::bigint AS accounts_bound,
  COALESCE((SELECT sum(balance_cents) FROM magpie_user_keys), 0)::bigint AS total_points_cents,
  COALESCE((SELECT sum(delta_cents) FROM points_ledger WHERE delta_cents > 0), 0)::bigint AS transferred_in_cents,
  COALESCE((SELECT -sum(delta_cents) FROM points_ledger WHERE delta_cents < 0), 0)::bigint AS transferred_out_cents,
  (SELECT count(*) FROM points_ledger)::bigint AS transactions_total;
