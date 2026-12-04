-- 每邮箱每日出站计数（feat-hive-mail-hardening 1.1）

-- name: ReserveMailDailySend :one
INSERT INTO mail_daily_send (address, day, sent)
VALUES ($1, CURRENT_DATE, 1)
ON CONFLICT (address, day) DO UPDATE
SET sent = mail_daily_send.sent + 1, updated_at = now()
WHERE mail_daily_send.sent < $2
RETURNING sent;

-- name: ReleaseMailDailySend :exec
UPDATE mail_daily_send
SET sent = GREATEST(sent - 1, 0), updated_at = now()
WHERE address = $1 AND day = CURRENT_DATE;

-- name: GetMailDailySend :one
SELECT COALESCE(
  (SELECT sent FROM mail_daily_send WHERE address = $1 AND day = CURRENT_DATE),
  0
)::int AS sent;
