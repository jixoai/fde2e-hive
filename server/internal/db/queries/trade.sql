-- Trade points P2P (change trade-points-p2p): keys, intents, ledger, products,
-- orders, event subscriptions/log, and admin points projections.
-- IDs cross the HTTP boundary as text; UUID casts live here.

-- ---------------------------------------------------------------------------
-- trade_account_keys
-- ---------------------------------------------------------------------------

-- name: GetTradeKeyByAccount :one
SELECT account_id::text AS account_id, public_key_enc, public_key_sign, key_fingerprint,
  created_at, updated_at
FROM trade_account_keys
WHERE account_id = sqlc.arg('account_id')::text::uuid;

-- name: InsertTradeKey :one
INSERT INTO trade_account_keys (account_id, public_key_enc, public_key_sign, key_fingerprint)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('public_key_enc')::text,
  sqlc.arg('public_key_sign')::text,
  sqlc.arg('key_fingerprint')::text
)
RETURNING account_id::text AS account_id, public_key_enc, public_key_sign, key_fingerprint,
  created_at, updated_at;

-- name: UpdateTradeKey :one
UPDATE trade_account_keys
SET public_key_enc = sqlc.arg('public_key_enc')::text,
    public_key_sign = sqlc.arg('public_key_sign')::text,
    key_fingerprint = sqlc.arg('key_fingerprint')::text,
    updated_at = now()
WHERE account_id = sqlc.arg('account_id')::text::uuid
RETURNING account_id::text AS account_id, public_key_enc, public_key_sign, key_fingerprint,
  created_at, updated_at;

-- name: LookupTradeAccounts :many
SELECT a.id::text AS account_id, a.username, a.display_name, a.status,
  COALESCE(k.key_fingerprint, '') AS key_fingerprint,
  COALESCE(k.public_key_enc, '') AS public_key_enc,
  (k.account_id IS NOT NULL AND a.status = 'active')::boolean AS trade_ready
FROM accounts a
LEFT JOIN trade_account_keys k ON k.account_id = a.id
WHERE a.username = sqlc.arg('q')::text
   OR a.username LIKE sqlc.arg('q')::text || '%'
   OR a.id::text LIKE sqlc.arg('q')::text || '%'
ORDER BY (a.username = sqlc.arg('q')::text) DESC, a.username
LIMIT 20;

-- ---------------------------------------------------------------------------
-- trade_intents
-- ---------------------------------------------------------------------------

-- name: InsertTradeIntent :one
INSERT INTO trade_intents (
  id, kind, status, from_account_id, to_account_id, amount_cents, memo,
  ref_order_id, confirm_nonce, expires_at, idempotency_key
)
VALUES (
  sqlc.arg('id')::text::uuid,
  sqlc.arg('kind')::text,
  'pending',
  sqlc.arg('from_account_id')::text::uuid,
  sqlc.arg('to_account_id')::text::uuid,
  sqlc.arg('amount_cents')::int,
  sqlc.arg('memo')::text,
  sqlc.narg('ref_order_id')::text::uuid,
  sqlc.arg('confirm_nonce')::text,
  sqlc.arg('expires_at')::timestamptz,
  sqlc.narg('idempotency_key')::text
)
RETURNING id::text AS id, kind, status, from_account_id::text AS from_account_id,
  to_account_id::text AS to_account_id, amount_cents, memo,
  COALESCE(ref_order_id::text, '')::text AS ref_order_id, confirm_nonce, expires_at,
  COALESCE(idempotency_key, '') AS idempotency_key, created_at, completed_at, cancelled_at;

-- name: GetTradeIntentByID :one
SELECT i.id::text AS id, i.kind, i.status,
  i.from_account_id::text AS from_account_id, fa.username AS from_username, fa.display_name AS from_display_name,
  i.to_account_id::text AS to_account_id, ta.username AS to_username, ta.display_name AS to_display_name,
  i.amount_cents, i.memo, COALESCE(i.ref_order_id::text, '')::text AS ref_order_id, i.confirm_nonce,
  i.expires_at, COALESCE(i.idempotency_key, '') AS idempotency_key,
  i.created_at, i.completed_at, i.cancelled_at
FROM trade_intents i
JOIN accounts fa ON fa.id = i.from_account_id
JOIN accounts ta ON ta.id = i.to_account_id
WHERE i.id = sqlc.arg('id')::text::uuid;

-- name: GetTradeIntentByIDForUpdate :one
SELECT i.id::text AS id, i.kind, i.status,
  i.from_account_id::text AS from_account_id, fa.username AS from_username, fa.display_name AS from_display_name,
  i.to_account_id::text AS to_account_id, ta.username AS to_username, ta.display_name AS to_display_name,
  i.amount_cents, i.memo, COALESCE(i.ref_order_id::text, '')::text AS ref_order_id, i.confirm_nonce,
  i.expires_at, COALESCE(i.idempotency_key, '') AS idempotency_key,
  i.created_at, i.completed_at, i.cancelled_at
FROM trade_intents i
JOIN accounts fa ON fa.id = i.from_account_id
JOIN accounts ta ON ta.id = i.to_account_id
WHERE i.id = sqlc.arg('id')::text::uuid
FOR UPDATE OF i;

-- name: GetTradeIntentByIdempotency :one
SELECT i.id::text AS id, i.kind, i.status,
  i.from_account_id::text AS from_account_id, fa.username AS from_username, fa.display_name AS from_display_name,
  i.to_account_id::text AS to_account_id, ta.username AS to_username, ta.display_name AS to_display_name,
  i.amount_cents, i.memo, COALESCE(i.ref_order_id::text, '')::text AS ref_order_id, i.confirm_nonce,
  i.expires_at, COALESCE(i.idempotency_key, '') AS idempotency_key,
  i.created_at, i.completed_at, i.cancelled_at
FROM trade_intents i
JOIN accounts fa ON fa.id = i.from_account_id
JOIN accounts ta ON ta.id = i.to_account_id
WHERE i.from_account_id = sqlc.arg('from_account_id')::text::uuid
  AND i.idempotency_key = sqlc.arg('idempotency_key')::text;

-- name: GetPendingTradeIntentByFrom :one
SELECT i.id::text AS id, i.kind, i.status,
  i.from_account_id::text AS from_account_id, fa.username AS from_username, fa.display_name AS from_display_name,
  i.to_account_id::text AS to_account_id, ta.username AS to_username, ta.display_name AS to_display_name,
  i.amount_cents, i.memo, COALESCE(i.ref_order_id::text, '')::text AS ref_order_id, i.confirm_nonce,
  i.expires_at, COALESCE(i.idempotency_key, '') AS idempotency_key,
  i.created_at, i.completed_at, i.cancelled_at
FROM trade_intents i
JOIN accounts fa ON fa.id = i.from_account_id
JOIN accounts ta ON ta.id = i.to_account_id
WHERE i.from_account_id = sqlc.arg('from_account_id')::text::uuid
  AND i.status = 'pending'
LIMIT 1;

-- name: ExpireStaleTradeIntentsForFrom :execrows
UPDATE trade_intents
SET status = 'expired'
WHERE from_account_id = sqlc.arg('from_account_id')::text::uuid
  AND status = 'pending'
  AND expires_at <= now();

-- name: UpdateTradeIntentCompleted :one
UPDATE trade_intents
SET status = 'completed', completed_at = now()
WHERE id = sqlc.arg('id')::text::uuid AND status = 'pending'
RETURNING id::text AS id, status, completed_at;

-- name: UpdateTradeIntentCancelled :one
UPDATE trade_intents
SET status = 'cancelled', cancelled_at = now()
WHERE id = sqlc.arg('id')::text::uuid AND status = 'pending'
RETURNING id::text AS id, status, cancelled_at;

-- name: UpdateTradeIntentExpired :one
UPDATE trade_intents
SET status = 'expired'
WHERE id = sqlc.arg('id')::text::uuid AND status = 'pending'
RETURNING id::text AS id, status;

-- name: CountTradeIntentsForAccount :one
SELECT count(*)::bigint AS total
FROM trade_intents i
WHERE (i.from_account_id = sqlc.arg('account_id')::text::uuid
    OR i.to_account_id = sqlc.arg('account_id')::text::uuid)
  AND (sqlc.narg('status')::text IS NULL OR i.status = sqlc.narg('status')::text);

-- name: ListTradeIntentsForAccount :many
SELECT i.id::text AS id, i.kind, i.status,
  i.from_account_id::text AS from_account_id, fa.username AS from_username, fa.display_name AS from_display_name,
  i.to_account_id::text AS to_account_id, ta.username AS to_username, ta.display_name AS to_display_name,
  i.amount_cents, i.memo, COALESCE(i.ref_order_id::text, '')::text AS ref_order_id, i.confirm_nonce,
  i.expires_at, COALESCE(i.idempotency_key, '') AS idempotency_key,
  i.created_at, i.completed_at, i.cancelled_at
FROM trade_intents i
JOIN accounts fa ON fa.id = i.from_account_id
JOIN accounts ta ON ta.id = i.to_account_id
WHERE (i.from_account_id = sqlc.arg('account_id')::text::uuid
    OR i.to_account_id = sqlc.arg('account_id')::text::uuid)
  AND (sqlc.narg('status')::text IS NULL OR i.status = sqlc.narg('status')::text)
  AND (
    sqlc.narg('cursor_created_at')::timestamptz IS NULL
    OR (i.created_at, i.id) < (
      sqlc.narg('cursor_created_at')::timestamptz,
      sqlc.narg('cursor_id')::text::uuid
    )
  )
ORDER BY i.created_at DESC, i.id DESC
LIMIT sqlc.arg('limit')::int;

-- ---------------------------------------------------------------------------
-- points_ledger
-- ---------------------------------------------------------------------------

-- name: InsertPointsLedger :one
INSERT INTO points_ledger (
  id, account_id, delta_cents, balance_after_cents,
  counterparty_account_id, counterparty_username, reason, ref_id
)
VALUES (
  sqlc.arg('id')::text::uuid,
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('delta_cents')::int,
  sqlc.arg('balance_after_cents')::int,
  sqlc.narg('counterparty_account_id')::text::uuid,
  sqlc.arg('counterparty_username')::text,
  sqlc.arg('reason')::text,
  sqlc.arg('ref_id')::text
)
RETURNING id::text AS id, account_id::text AS account_id, delta_cents, balance_after_cents,
  COALESCE(counterparty_account_id::text, '')::text AS counterparty_account_id,
  counterparty_username, reason, ref_id, created_at;

-- name: ListPointsLedgerForAccount :many
SELECT l.id::text AS id, l.delta_cents, l.balance_after_cents,
  COALESCE(l.counterparty_account_id::text, '')::text AS counterparty_account_id,
  l.counterparty_username, l.reason, l.ref_id, l.created_at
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
-- trade_products
-- ---------------------------------------------------------------------------

-- name: InsertTradeProduct :one
INSERT INTO trade_products (
  id, seller_account_id, name, description, price_cents, input_schema, public_key_enc, status
)
VALUES (
  sqlc.arg('id')::text::uuid,
  sqlc.arg('seller_account_id')::text::uuid,
  sqlc.arg('name')::text,
  sqlc.arg('description')::text,
  sqlc.arg('price_cents')::int,
  sqlc.arg('input_schema')::jsonb,
  sqlc.arg('public_key_enc')::text,
  sqlc.arg('status')::text
)
RETURNING id::text AS id, seller_account_id::text AS seller_account_id, name, description,
  price_cents, input_schema, public_key_enc, status, created_at, updated_at;

-- name: GetTradeProductByID :one
SELECT p.id::text AS id, p.seller_account_id::text AS seller_account_id,
  a.username AS seller_username, a.display_name AS seller_display_name, a.status AS seller_status,
  p.name, p.description, p.price_cents, p.input_schema, p.public_key_enc, p.status,
  p.created_at, p.updated_at
FROM trade_products p
JOIN accounts a ON a.id = p.seller_account_id
WHERE p.id = sqlc.arg('id')::text::uuid;

-- name: ListTradeProducts :many
SELECT p.id::text AS id, p.seller_account_id::text AS seller_account_id,
  a.username AS seller_username, a.display_name AS seller_display_name, a.status AS seller_status,
  p.name, p.description, p.price_cents, p.input_schema, p.public_key_enc, p.status,
  p.created_at, p.updated_at
FROM trade_products p
JOIN accounts a ON a.id = p.seller_account_id
WHERE (
    p.status = 'active'
    OR (sqlc.arg('include_mine')::boolean AND p.seller_account_id = sqlc.arg('viewer_account_id')::text::uuid)
  )
  AND (
    sqlc.narg('q')::text IS NULL
    OR p.name ILIKE '%' || sqlc.narg('q')::text || '%'
    OR p.description ILIKE '%' || sqlc.narg('q')::text || '%'
  )
ORDER BY p.created_at DESC, p.id DESC
LIMIT 200;

-- name: UpdateTradeProduct :one
UPDATE trade_products
SET name = sqlc.arg('name')::text,
    description = sqlc.arg('description')::text,
    price_cents = sqlc.arg('price_cents')::int,
    input_schema = sqlc.arg('input_schema')::jsonb,
    public_key_enc = sqlc.arg('public_key_enc')::text,
    status = sqlc.arg('status')::text,
    updated_at = now()
WHERE id = sqlc.arg('id')::text::uuid
RETURNING id::text AS id, seller_account_id::text AS seller_account_id, name, description,
  price_cents, input_schema, public_key_enc, status, created_at, updated_at;

-- ---------------------------------------------------------------------------
-- trade_orders
-- ---------------------------------------------------------------------------

-- name: InsertTradeOrder :one
INSERT INTO trade_orders (
  id, product_id, seller_account_id, buyer_account_id, price_cents, status,
  ref_intent_id, buyer_input_cipher, idempotency_key
)
VALUES (
  sqlc.arg('id')::text::uuid,
  sqlc.arg('product_id')::text::uuid,
  sqlc.arg('seller_account_id')::text::uuid,
  sqlc.arg('buyer_account_id')::text::uuid,
  sqlc.arg('price_cents')::int,
  'pending_payment',
  sqlc.narg('ref_intent_id')::text::uuid,
  sqlc.arg('buyer_input_cipher')::jsonb,
  sqlc.narg('idempotency_key')::text
)
RETURNING id::text AS id, product_id::text AS product_id,
  seller_account_id::text AS seller_account_id, buyer_account_id::text AS buyer_account_id,
  price_cents, status, COALESCE(ref_intent_id::text, '')::text AS ref_intent_id,
  buyer_input_cipher, COALESCE(delivery_cipher, 'null'::jsonb)::jsonb AS delivery_cipher, COALESCE(idempotency_key, '') AS idempotency_key,
  created_at, paid_at, delivered_at;

-- name: GetTradeOrderByID :one
SELECT o.id::text AS id, o.product_id::text AS product_id, p.name AS product_name,
  o.seller_account_id::text AS seller_account_id, sa.username AS seller_username, sa.display_name AS seller_display_name,
  o.buyer_account_id::text AS buyer_account_id, ba.username AS buyer_username, ba.display_name AS buyer_display_name,
  o.price_cents, o.status, COALESCE(o.ref_intent_id::text, '')::text AS ref_intent_id,
  o.buyer_input_cipher, COALESCE(o.delivery_cipher, 'null'::jsonb)::jsonb AS delivery_cipher,
  COALESCE(bk.public_key_enc, '') AS buyer_public_key_enc,
  o.created_at, o.paid_at, o.delivered_at
FROM trade_orders o
JOIN trade_products p ON p.id = o.product_id
JOIN accounts sa ON sa.id = o.seller_account_id
JOIN accounts ba ON ba.id = o.buyer_account_id
LEFT JOIN trade_account_keys bk ON bk.account_id = o.buyer_account_id
WHERE o.id = sqlc.arg('id')::text::uuid;

-- name: GetTradeOrderByIDForUpdate :one
SELECT o.id::text AS id, o.product_id::text AS product_id, p.name AS product_name,
  o.seller_account_id::text AS seller_account_id, sa.username AS seller_username, sa.display_name AS seller_display_name,
  o.buyer_account_id::text AS buyer_account_id, ba.username AS buyer_username, ba.display_name AS buyer_display_name,
  o.price_cents, o.status, COALESCE(o.ref_intent_id::text, '')::text AS ref_intent_id,
  o.buyer_input_cipher, COALESCE(o.delivery_cipher, 'null'::jsonb)::jsonb AS delivery_cipher,
  COALESCE(bk.public_key_enc, '') AS buyer_public_key_enc,
  o.created_at, o.paid_at, o.delivered_at
FROM trade_orders o
JOIN trade_products p ON p.id = o.product_id
JOIN accounts sa ON sa.id = o.seller_account_id
JOIN accounts ba ON ba.id = o.buyer_account_id
LEFT JOIN trade_account_keys bk ON bk.account_id = o.buyer_account_id
WHERE o.id = sqlc.arg('id')::text::uuid
FOR UPDATE OF o;

-- name: GetTradeOrderByIdempotency :one
SELECT o.id::text AS id, o.product_id::text AS product_id, p.name AS product_name,
  o.seller_account_id::text AS seller_account_id, sa.username AS seller_username, sa.display_name AS seller_display_name,
  o.buyer_account_id::text AS buyer_account_id, ba.username AS buyer_username, ba.display_name AS buyer_display_name,
  o.price_cents, o.status, COALESCE(o.ref_intent_id::text, '')::text AS ref_intent_id,
  o.buyer_input_cipher, COALESCE(o.delivery_cipher, 'null'::jsonb)::jsonb AS delivery_cipher,
  COALESCE(bk.public_key_enc, '') AS buyer_public_key_enc,
  o.created_at, o.paid_at, o.delivered_at
FROM trade_orders o
JOIN trade_products p ON p.id = o.product_id
JOIN accounts sa ON sa.id = o.seller_account_id
JOIN accounts ba ON ba.id = o.buyer_account_id
LEFT JOIN trade_account_keys bk ON bk.account_id = o.buyer_account_id
WHERE o.buyer_account_id = sqlc.arg('buyer_account_id')::text::uuid
  AND o.idempotency_key = sqlc.arg('idempotency_key')::text;

-- name: ListTradeOrdersForAccount :many
SELECT o.id::text AS id, o.product_id::text AS product_id, p.name AS product_name,
  o.seller_account_id::text AS seller_account_id, sa.username AS seller_username, sa.display_name AS seller_display_name,
  o.buyer_account_id::text AS buyer_account_id, ba.username AS buyer_username, ba.display_name AS buyer_display_name,
  o.price_cents, o.status, COALESCE(o.ref_intent_id::text, '')::text AS ref_intent_id,
  o.buyer_input_cipher, COALESCE(o.delivery_cipher, 'null'::jsonb)::jsonb AS delivery_cipher,
  COALESCE(bk.public_key_enc, '') AS buyer_public_key_enc,
  o.created_at, o.paid_at, o.delivered_at
FROM trade_orders o
JOIN trade_products p ON p.id = o.product_id
JOIN accounts sa ON sa.id = o.seller_account_id
JOIN accounts ba ON ba.id = o.buyer_account_id
LEFT JOIN trade_account_keys bk ON bk.account_id = o.buyer_account_id
WHERE (
    sqlc.arg('role')::text = 'all'
    AND (o.buyer_account_id = sqlc.arg('account_id')::text::uuid
      OR o.seller_account_id = sqlc.arg('account_id')::text::uuid)
  )
  OR (sqlc.arg('role')::text = 'buyer' AND o.buyer_account_id = sqlc.arg('account_id')::text::uuid)
  OR (sqlc.arg('role')::text = 'seller' AND o.seller_account_id = sqlc.arg('account_id')::text::uuid)
ORDER BY o.created_at DESC, o.id DESC
LIMIT 200;

-- name: MarkTradeOrderPaid :one
UPDATE trade_orders
SET status = 'paid', paid_at = now()
WHERE id = sqlc.arg('id')::text::uuid AND status = 'pending_payment'
RETURNING id::text AS id, status, paid_at;

-- name: MarkTradeOrderDelivered :one
UPDATE trade_orders
SET status = 'delivered', delivery_cipher = sqlc.arg('delivery_cipher')::jsonb, delivered_at = now()
WHERE id = sqlc.arg('id')::text::uuid AND status = 'paid'
RETURNING id::text AS id, status, COALESCE(delivery_cipher, 'null'::jsonb)::jsonb AS delivery_cipher, delivered_at;

-- ---------------------------------------------------------------------------
-- event_subscriptions & event_log
-- ---------------------------------------------------------------------------

-- name: InsertEventSubscription :one
INSERT INTO event_subscriptions (id, account_id, subid, from_ref, topic)
VALUES (
  sqlc.arg('id')::text::uuid,
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('subid')::text,
  sqlc.arg('from_ref')::text,
  sqlc.arg('topic')::text
)
RETURNING id::text AS id, account_id::text AS account_id, subid, from_ref, topic, created_at;

-- name: GetEventSubscriptionBySubid :one
SELECT id::text AS id, account_id::text AS account_id, subid, from_ref, topic, created_at
FROM event_subscriptions
WHERE account_id = sqlc.arg('account_id')::text::uuid AND subid = sqlc.arg('subid')::text;

-- name: ListEventSubscriptionsByAccount :many
SELECT id::text AS id, account_id::text AS account_id, subid, from_ref, topic, created_at
FROM event_subscriptions
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND (sqlc.arg('from_ref')::text = '' OR from_ref = sqlc.arg('from_ref')::text)
ORDER BY created_at ASC, id ASC;

-- name: DeleteEventSubscription :execrows
DELETE FROM event_subscriptions
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND subid = sqlc.arg('subid')::text
  AND (sqlc.arg('from_ref')::text = '' OR from_ref = sqlc.arg('from_ref')::text);

-- name: ListSellerOrderTopicSubscriptions :many
SELECT topic
FROM event_subscriptions
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND topic LIKE 'product:%:orders';

-- name: InsertEventLog :one
INSERT INTO event_log (topic, account_scope, data)
VALUES (
  sqlc.arg('topic')::text,
  sqlc.narg('account_scope')::text::uuid,
  sqlc.arg('data')::jsonb
)
RETURNING seq, topic, COALESCE(account_scope::text, '')::text AS account_scope, data, created_at;

-- name: ListEventLogSince :many
SELECT seq, topic, COALESCE(account_scope::text, '')::text AS account_scope, data, created_at
FROM event_log
WHERE seq > sqlc.arg('since')::bigint
  AND (
    topic = ANY(sqlc.arg('topics')::text[])
    OR topic = sqlc.arg('account_topic')::text
  )
  AND (
    account_scope IS NULL
    OR account_scope = sqlc.arg('account_id')::text::uuid
  )
ORDER BY seq ASC
LIMIT 500;

-- name: DeleteOldEventLog :execrows
DELETE FROM event_log WHERE created_at < now() - interval '7 days';

-- name: GetMaxEventLogSeq :one
SELECT COALESCE(MAX(seq), 0)::bigint AS max_seq FROM event_log;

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
  (tk.account_id IS NOT NULL)::boolean AS key_registered,
  COALESCE(tk.key_fingerprint, '') AS key_fingerprint,
  COALESCE((SELECT sum(l.delta_cents) FROM points_ledger l WHERE l.account_id = a.id AND l.delta_cents > 0), 0)::bigint AS transferred_in_cents,
  COALESCE((SELECT -sum(l.delta_cents) FROM points_ledger l WHERE l.account_id = a.id AND l.delta_cents < 0), 0)::bigint AS transferred_out_cents,
  (SELECT count(*) FROM points_ledger l WHERE l.account_id = a.id)::bigint AS transaction_count,
  COALESCE(k.updated_at, a.updated_at) AS updated_at
FROM accounts a
LEFT JOIN magpie_user_keys k ON k.account_id = a.id
LEFT JOIN magpie_groups g ON g.key = k.group_key
LEFT JOIN trade_account_keys tk ON tk.account_id = a.id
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
FROM trade_intents i
JOIN accounts fa ON fa.id = i.from_account_id
JOIN accounts ta ON ta.id = i.to_account_id
WHERE (sqlc.narg('kind')::text IS NULL OR i.kind = sqlc.narg('kind')::text)
  AND (sqlc.narg('status')::text IS NULL OR i.status = sqlc.narg('status')::text)
  AND (
    sqlc.narg('q')::text IS NULL
    OR fa.username ILIKE '%' || sqlc.narg('q')::text || '%'
    OR ta.username ILIKE '%' || sqlc.narg('q')::text || '%'
    OR i.memo ILIKE '%' || sqlc.narg('q')::text || '%'
  );

-- name: ListPointsTransactionsAdmin :many
SELECT i.id::text AS id, i.kind, i.status,
  i.from_account_id::text AS from_account_id, fa.username AS from_username, fa.display_name AS from_display_name,
  i.to_account_id::text AS to_account_id, ta.username AS to_username, ta.display_name AS to_display_name,
  i.amount_cents, i.memo, COALESCE(i.ref_order_id::text, '')::text AS ref_order_id,
  i.created_at, i.completed_at, i.cancelled_at
FROM trade_intents i
JOIN accounts fa ON fa.id = i.from_account_id
JOIN accounts ta ON ta.id = i.to_account_id
WHERE (sqlc.narg('kind')::text IS NULL OR i.kind = sqlc.narg('kind')::text)
  AND (sqlc.narg('status')::text IS NULL OR i.status = sqlc.narg('status')::text)
  AND (
    sqlc.narg('q')::text IS NULL
    OR fa.username ILIKE '%' || sqlc.narg('q')::text || '%'
    OR ta.username ILIKE '%' || sqlc.narg('q')::text || '%'
    OR i.memo ILIKE '%' || sqlc.narg('q')::text || '%'
  )
ORDER BY i.created_at DESC, i.id DESC
LIMIT sqlc.arg('page_size')::int
OFFSET sqlc.arg('offset')::int;

-- name: GetPointsStats :one
SELECT
  (SELECT count(*) FROM accounts)::bigint AS accounts_total,
  (SELECT count(*) FROM magpie_user_keys)::bigint AS accounts_bound,
  COALESCE((SELECT sum(balance_cents) FROM magpie_user_keys), 0)::bigint AS total_points_cents,
  COALESCE((SELECT sum(delta_cents) FROM points_ledger WHERE delta_cents > 0), 0)::bigint AS transferred_in_cents,
  COALESCE((SELECT -sum(delta_cents) FROM points_ledger WHERE delta_cents < 0), 0)::bigint AS transferred_out_cents,
  (SELECT count(*) FROM trade_intents)::bigint AS transactions_total,
  (SELECT count(*) FROM trade_intents WHERE status = 'pending')::bigint AS pending_intents,
  (SELECT count(*) FROM trade_orders WHERE status IN ('paid', 'delivered'))::bigint AS orders_paid,
  (SELECT count(*) FROM trade_orders WHERE status = 'delivered')::bigint AS orders_delivered;

-- name: UpdateTradeOrderRefIntent :one
UPDATE trade_orders
SET ref_intent_id = sqlc.arg('ref_intent_id')::text::uuid
WHERE id = sqlc.arg('id')::text::uuid
RETURNING id::text AS id, ref_intent_id::text AS ref_intent_id;

-- name: ListEventSubscriptionsByTopic :many
SELECT account_id::text AS account_id, subid, from_ref, topic
FROM event_subscriptions
WHERE topic = sqlc.arg('topic')::text
ORDER BY account_id, subid;

-- name: ListProductOrderSubscriptions :many
SELECT account_id::text AS account_id, topic
FROM event_subscriptions
WHERE topic LIKE 'product:%:orders';
