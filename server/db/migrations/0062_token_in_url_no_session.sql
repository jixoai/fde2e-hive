-- 0062_token_in_url_no_session.sql — 移除令牌会话来源列（令牌常留 URL，不写 DB）
--
-- 归属：change feat-token-in-url-auth（Owner 2026-12-31：令牌一直在 URL 中，不写入 DB，
-- 同一浏览器可同时打开多个 AI 员工链接）。
--
-- 旧设计（0059）经 POST /api/auth/token/exchange 把令牌兑换为 sessions 行并记录
-- origin_token_id；新设计令牌保留在 URL 作为每请求凭证，不建会话、不签 Cookie。
-- Alpha 阶段零兼容：Up 直接清理历史令牌会话行并删除列与索引；Down 还原列与索引。

-- +goose Up

DELETE FROM sessions WHERE origin_token_id IS NOT NULL;
DROP INDEX IF EXISTS sessions_origin_token_idx;
ALTER TABLE sessions DROP COLUMN IF EXISTS origin_token_id;

-- +goose Down

ALTER TABLE sessions
  ADD COLUMN IF NOT EXISTS origin_token_id uuid REFERENCES api_tokens(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS sessions_origin_token_idx
  ON sessions (origin_token_id)
  WHERE origin_token_id IS NOT NULL;
