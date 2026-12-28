-- 邮箱身份查询（change feat-hive-email-identity）。
-- address 一律由应用层 lower/trim 后传入；库层 CHECK 兜底「只存小写」。

-- name: GetAccountByIdentifier :one
-- 登录标识解析：username（无 @）或 active account_email（大小写不敏感）。
-- 两个参数互斥；空串表示该形态未使用。
SELECT
  a.id::text AS id,
  a.username,
  a.display_name,
  a.kind,
  (COALESCE(a.parent_id::text, ''))::text AS parent_account_id,
  a.role,
  a.status,
  a.must_change_password,
  a.initial_password_expires_at,
  a.created_via,
  a.created_at,
  a.updated_at,
  c.password_hash,
  c.expires_at AS credential_expires_at
FROM accounts a
JOIN credentials c ON c.account_id = a.id AND c.provider = 'password'
WHERE (sqlc.arg('username')::text <> '' AND a.username = sqlc.arg('username')::text)
   OR (
     -- Ordinary users (kind='user') have no mailbox features: an email
     -- identifier must never resolve to them, even if a legacy active
     -- account_emails row exists.
     a.kind <> 'user'
     AND sqlc.arg('email')::text <> ''
     AND EXISTS (
       SELECT 1 FROM account_emails e
       WHERE e.account_id = a.id
         AND e.address = sqlc.arg('email')::text
         AND e.status = 'active'
     )
   );

-- name: GetActiveAccountEmailByAddress :one
-- 地址解析到账号；status='active' 的 account_email 才参与登录/找回。
SELECT
  e.id::text AS id,
  e.account_id::text AS account_id,
  e.address,
  e.source,
  e.is_primary,
  e.verified_at,
  e.status,
  a.username,
  a.kind AS account_kind,
  a.status AS account_status
FROM account_emails e
JOIN accounts a ON a.id = e.account_id
WHERE e.address = sqlc.arg('address')::text
  AND e.status = 'active';

-- name: GetAccountEmailByID :one
SELECT
  e.id::text AS id,
  e.account_id::text AS account_id,
  e.address,
  e.source,
  e.is_primary,
  e.verified_at,
  e.status,
  a.username,
  a.kind AS account_kind,
  a.status AS account_status
FROM account_emails e
JOIN accounts a ON a.id = e.account_id
WHERE e.id = sqlc.arg('id')::text::uuid;

-- name: ListAccountEmails :many
SELECT
  e.id::text AS id,
  e.account_id::text AS account_id,
  e.address,
  e.source,
  e.is_primary,
  e.verified_at,
  e.status
FROM account_emails e
WHERE e.account_id = sqlc.arg('account_id')::text::uuid
  AND e.status = 'active'
ORDER BY e.is_primary DESC, e.created_at, e.id;

-- name: ListAccountEmailsAll :many
-- 管理面/审计读取：包含 disabled 行。
SELECT
  e.id::text AS id,
  e.account_id::text AS account_id,
  e.address,
  e.source,
  e.is_primary,
  e.verified_at,
  e.status
FROM account_emails e
WHERE e.account_id = sqlc.arg('account_id')::text::uuid
ORDER BY e.is_primary DESC, e.created_at, e.id;

-- name: InsertAccountEmail :execrows
-- 调用方保证 is_primary 不会与同一账号的 active primary 冲突。
INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('address')::text,
  sqlc.arg('source')::text,
  sqlc.arg('is_primary')::bool,
  sqlc.narg('verified_at')::timestamptz
)
ON CONFLICT DO NOTHING;

-- name: InsertAccountEmailReturning :one
-- 管理面新增身份：冲突必须冒泡为 23505（由 handler 映射 409），
-- 因此不能沿用 ON CONFLICT DO NOTHING 的静默形态。
INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
VALUES (
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('address')::text,
  sqlc.arg('source')::text,
  sqlc.arg('is_primary')::bool,
  sqlc.narg('verified_at')::timestamptz
)
RETURNING id::text AS id;

-- name: ListAccountEmailsByAddressAnyStatus :many
-- 管理面冲突预检：一个地址在任意账号、任意状态下是否已有历史行。
SELECT
  e.id::text AS id,
  e.account_id::text AS account_id,
  e.address,
  e.source,
  e.is_primary,
  e.verified_at,
  e.status
FROM account_emails e
WHERE e.address = sqlc.arg('address')::text
ORDER BY e.created_at, e.id;

-- name: CountActiveMailAddressesByAddress :one
-- 管理面新增身份前的跨表占用检查：mail_addresses（邮箱/别名）仍 active
-- 意味着该地址的投递落在另一个实体上，不能同时成为登录身份。
SELECT count(*)::int AS count
FROM mail_addresses
WHERE address = sqlc.arg('address')::text
  AND status = 'active';

-- name: LockAccountEmailMutations :exec
-- 串行化同一账号的身份写操作。FOR UPDATE 只锁已存在的行，挡不住两个
-- 「首个身份」并发新增时都判定「尚无 primary」；咨询锁补齐这个空档。
-- hashtextextended 的种子与验证码锁不同（账号 id 不含 @，不会互撞）。
SELECT pg_advisory_xact_lock(hashtextextended('account_emails:' || sqlc.arg('account_id')::text, 0));

-- name: LockAccountEmails :many
-- 管理面写操作串行化：同一账号的身份集合在任何写事务开始时整体加锁。
SELECT
  e.id::text AS id,
  e.address,
  e.source,
  e.is_primary,
  e.verified_at,
  e.status
FROM account_emails e
WHERE e.account_id = sqlc.arg('account_id')::text::uuid
ORDER BY e.created_at, e.id
FOR UPDATE;

-- name: DisableAccountEmailIfNotLast :execrows
-- 软停用身份：同一条语句里判定「不能停用最后 active 邮箱」。
-- 子查询按语句快照执行，因此 > 1 表示停用后仍至少保留一个 active 身份。
UPDATE account_emails
SET status = 'disabled', is_primary = false, updated_at = now()
WHERE id = sqlc.arg('id')::text::uuid
  AND account_id = sqlc.arg('account_id')::text::uuid
  AND status = 'active'
  AND (
    SELECT count(*) FROM account_emails e
    WHERE e.account_id = sqlc.arg('account_id')::text::uuid
      AND e.status = 'active'
  ) > 1;

-- name: ActivateAccountEmail :execrows
-- 重新启用一个 disabled 身份；地址在 active 集合中已被占用时由唯一索引
-- 抛出 23505（handler 映射 409）。
UPDATE account_emails
SET status = 'active', updated_at = now()
WHERE id = sqlc.arg('id')::text::uuid
  AND account_id = sqlc.arg('account_id')::text::uuid
  AND status = 'disabled';

-- name: ClearAccountPrimaryEmails :execrows
-- 主邮箱切换的第一步：先清掉该账号全部 active primary，再设置目标行。
-- 两条语句必须同事务，才能不依赖单条 UPDATE 的行处理顺序（部分唯一索引
-- 在语句执行中即时校验，先处理目标行会撞 23505）。
UPDATE account_emails
SET is_primary = false, updated_at = now()
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND status = 'active'
  AND is_primary;

-- name: InsertAccountEmailIfFree :execrows
-- 注册时写入 username@域名：仅当地址既未被 account_emails 也未被
-- mail_addresses（邮箱/别名）占用时成功。
INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
SELECT
  sqlc.arg('account_id')::text::uuid,
  sqlc.arg('address')::text,
  sqlc.arg('source')::text,
  sqlc.arg('is_primary')::bool,
  sqlc.narg('verified_at')::timestamptz
WHERE NOT EXISTS (
    SELECT 1 FROM account_emails e
    WHERE e.address = sqlc.arg('address')::text AND e.status = 'active'
  )
  AND NOT EXISTS (
    SELECT 1 FROM mail_addresses ma
    WHERE ma.address = sqlc.arg('address')::text AND ma.status = 'active'
  )
ON CONFLICT DO NOTHING;

-- name: SetAccountEmailPrimary :exec
-- 先清掉该账号其它 primary，再设置目标行，保证部分唯一索引不冲突。
UPDATE account_emails
SET is_primary = (id = sqlc.arg('id')::text::uuid),
    updated_at = now()
WHERE account_id = sqlc.arg('account_id')::text::uuid
  AND status = 'active';

-- name: MarkAccountEmailVerified :exec
UPDATE account_emails
SET verified_at = now(), updated_at = now()
WHERE id = sqlc.arg('id')::text::uuid;

-- name: CountRecentEmailCodes :one
-- 每邮箱+IP 每小时最多 5 次（login 与 reset 共用预算）。
SELECT count(*)::int AS count
FROM email_login_codes
WHERE address = sqlc.arg('address')::text
  AND ip IS NOT DISTINCT FROM sqlc.narg('ip')::text::inet
  AND created_at > now() - interval '1 hour';

-- name: LockEmailCodeAddress :exec
-- 串行化同一地址的验证码发送：count+insert 与旧码失效必须在同一事务内完成。
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg('address')::text, 0));

-- name: InvalidateEmailLoginCodes :execrows
-- 新码发出/成功兑换时，旧码立即失效，避免早先泄露的 OTP 被重放。
UPDATE email_login_codes
SET consumed_at = now()
WHERE address = sqlc.arg('address')::text
  AND purpose = sqlc.arg('purpose')::text
  AND consumed_at IS NULL;

-- name: ConsumeEmailLoginCodesForAccount :execrows
-- 密码轮换必须吊销该账号所有未使用的邮箱验证码（含绑定前写入的未知地址行）。
UPDATE email_login_codes
SET consumed_at = now()
WHERE consumed_at IS NULL
  AND (
    account_id = sqlc.arg('account_id')::text::uuid
    OR (
      account_id IS NULL
      AND address IN (
        SELECT address FROM account_emails
        WHERE account_id = sqlc.arg('account_id')::text::uuid
      )
    )
  );

-- name: InsertEmailLoginCode :one
-- 原子限额：调用方必须先在同一事务内 LockEmailCodeAddress；超过 5 次/小时/邮箱+IP
-- 时不插入、返回 0 行（handler 映射 429）。
INSERT INTO email_login_codes (account_id, address, purpose, code_hash, expires_at, ip, user_agent)
SELECT
  sqlc.narg('account_id')::text::uuid,
  sqlc.arg('address')::text,
  sqlc.arg('purpose')::text,
  sqlc.arg('code_hash')::text,
  sqlc.arg('expires_at')::timestamptz,
  sqlc.narg('ip')::text::inet,
  sqlc.narg('user_agent')::text
WHERE (
    SELECT count(*) FROM email_login_codes
    WHERE address = sqlc.arg('address')::text
      AND ip IS NOT DISTINCT FROM sqlc.narg('ip')::text::inet
      AND created_at > now() - interval '1 hour'
  ) < 5
RETURNING id::text AS id;

-- name: GetLatestEmailLoginCodeForUpdate :one
SELECT
  id::text AS id,
  (COALESCE(account_id::text, ''))::text AS account_id,
  address,
  purpose,
  code_hash,
  attempts,
  expires_at,
  consumed_at
FROM email_login_codes
WHERE address = sqlc.arg('address')::text
  AND purpose = sqlc.arg('purpose')::text
  AND consumed_at IS NULL
  AND expires_at > now()
ORDER BY created_at DESC, id DESC
LIMIT 1
FOR UPDATE;

-- name: GetLatestEmailLoginCode :one
-- Non-locking read used for the wrong-code/attempts precheck.
SELECT
  id::text AS id,
  (COALESCE(account_id::text, ''))::text AS account_id,
  address,
  purpose,
  code_hash,
  attempts,
  expires_at,
  consumed_at
FROM email_login_codes
WHERE address = sqlc.arg('address')::text
  AND purpose = sqlc.arg('purpose')::text
  AND consumed_at IS NULL
  AND expires_at > now()
ORDER BY created_at DESC, id DESC
LIMIT 1;

-- name: IncrementEmailCodeAttempts :execrows
UPDATE email_login_codes
SET attempts = attempts + 1
WHERE id = sqlc.arg('id')::text::uuid
  AND consumed_at IS NULL;

-- name: ConsumeEmailLoginCode :execrows
UPDATE email_login_codes
SET consumed_at = now(), attempts = attempts + 1
WHERE id = sqlc.arg('id')::text::uuid
  AND consumed_at IS NULL;

-- name: CountRecentLoginFailures :one
-- Login 限流：15 分钟内同一标识（username 或归一化邮箱）+ IP 的失败次数。
SELECT count(*)::int AS count
FROM audit_events
WHERE event_type IN ('login.fail', 'chat.login.fail')
  AND actor_name = sqlc.arg('identifier')::text
  AND ip IS NOT DISTINCT FROM sqlc.narg('ip')::text::inet
  AND created_at > now() - interval '15 minutes';
