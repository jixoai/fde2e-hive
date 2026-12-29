-- 0046_org_creation_requests.sql — 组织创建改为「申请 → Hive 管理员审核」
-- （change hive-account-domains delta, Owner 2026-12-29 反馈）
--
--   * org_creation_requests：外部人类账号申请创建组织；管理员审核通过后建 active org
--     （owner_account_id=申请人、created_by=管理员、seat_limit 默认 5）。同账号至多一条 pending。
--   * orgs.seat_limit 默认 5（已有列保持 1-100 范围约束）。

-- +goose Up

ALTER TABLE orgs ALTER COLUMN seat_limit SET DEFAULT 5;

-- 切片 2 HTTP 层需要的辅助列（0045 保持不变）：
--   * audit_events.result：管理动作失败审计（ok/failed）
ALTER TABLE audit_events
  ADD COLUMN result text NOT NULL DEFAULT 'ok' CHECK (result IN ('ok', 'failed'));

CREATE TABLE org_creation_requests (
  id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  requester_account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  name                  text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  note                  text CHECK (note IS NULL OR char_length(note) <= 500),
  status                text NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'approved', 'rejected', 'withdrawn')),
  reviewed_by           uuid REFERENCES accounts(id) ON DELETE SET NULL,
  reviewed_at           timestamptz,
  reject_reason         text CHECK (reject_reason IS NULL OR char_length(reject_reason) <= 500),
  org_id                uuid REFERENCES orgs(id) ON DELETE SET NULL,
  created_at            timestamptz NOT NULL DEFAULT now(),
  updated_at            timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX org_creation_requests_pending_uq
  ON org_creation_requests (requester_account_id) WHERE status = 'pending';
CREATE INDEX org_creation_requests_status_created_idx
  ON org_creation_requests (status, created_at DESC, id DESC);
CREATE INDEX org_creation_requests_requester_idx
  ON org_creation_requests (requester_account_id, created_at DESC, id DESC);

-- +goose Down

ALTER TABLE audit_events DROP COLUMN IF EXISTS result;

DROP INDEX IF EXISTS org_creation_requests_requester_idx;
DROP INDEX IF EXISTS org_creation_requests_status_created_idx;
DROP INDEX IF EXISTS org_creation_requests_pending_uq;
DROP TABLE IF EXISTS org_creation_requests;
ALTER TABLE orgs ALTER COLUMN seat_limit DROP DEFAULT;
