-- 0014_api_tokens_issued_via.sql — 令牌签发来源：自服务 / CLI 浏览器授权
--
-- 归属：hive-cli-admin-ops（2026-11-14）。CLI 唯一凭据是 PKCE 换票签发的 PAT；
-- invites/settings 由 requireAdminConsole 守护（拒绝一切机器凭据以保留
-- 「泄露的自助 PAT 不能改全局策略」语义），导致 CLI 永远 403。本列把「经管理员
-- 浏览器会话明文批准 + 全程审计」的 CLI 令牌与自服务 PAT 区分开：
-- requireAdminConsole 对 admin 角色的 cli 来源令牌放行，self_service 维持拒绝。
--
-- 语义（库层兜底）：
--   * self_service：POST /api/tokens 等自服务通道创建（默认，存量行自动落此值）；
--   * cli：POST /api/cli/token 换票腿签发。
--   该列不进入任何响应体（DTO 零变更）。

-- +goose Up

ALTER TABLE api_tokens
  ADD COLUMN issued_via text NOT NULL DEFAULT 'self_service'
    CHECK (issued_via IN ('self_service', 'cli'));

-- +goose Down

ALTER TABLE api_tokens DROP COLUMN IF EXISTS issued_via;
