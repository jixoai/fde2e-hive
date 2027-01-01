-- 0063_test_fixture_runs.sql — 测试夹具 run 与账号映射（change feat-test-fixture-harness）
--
-- 归属：Owner 要求（Shift-Left）——把测试数据生成与清理做成第一等能力：
--   * test_fixture_runs：一次声明式夹具运行的账簿（state 状态机 active → cleaning →
--     cleaned | failed；auto_cleanup + expires_at 供 TTL janitor 自动清理；spec 存场景
--     原文（仅非敏感声明），meta 只存非敏感元数据（key/username/前缀/id），
--     **绝不存密码或令牌明文/哈希**；cleaned_at / error 记录清理结果）。
--   * test_fixture_accounts：(run_id, account_key) → account_id/username 映射；
--     账号被删时行级联消失（ON DELETE CASCADE）。清理按该表列出本 run 拥有的账号。
--   * 索引：state/expires_at 局部索引供 janitor 扫到期 active run；account_id 索引供
--     清理/审计关联查询。
--
-- 说明：编号 0063（0061/0062 由并行 lane 占用）。Down 逆序删两张表（零兼容）。

-- +goose Up

CREATE TABLE test_fixture_runs (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name         text NOT NULL DEFAULT '',
  state        text NOT NULL DEFAULT 'active'
               CHECK (state IN ('active', 'cleaning', 'cleaned', 'failed')),
  auto_cleanup boolean NOT NULL DEFAULT true,
  -- 声明式场景原文（非敏感：只含账号/步骤声明，不含生成的密码或令牌）。
  spec         jsonb NOT NULL DEFAULT '{}',
  created_by   uuid REFERENCES accounts(id) ON DELETE SET NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz,
  cleaned_at   timestamptz,
  error        text NOT NULL DEFAULT '',
  -- 非敏感运行元数据（账号 key/username/id、令牌前缀、邮箱地址等；绝不含秘密）。
  meta         jsonb NOT NULL DEFAULT '{}'
);

CREATE INDEX test_fixture_runs_state_expiry_idx
  ON test_fixture_runs (state, expires_at)
  WHERE state = 'active';

CREATE TABLE test_fixture_accounts (
  run_id      uuid NOT NULL REFERENCES test_fixture_runs(id) ON DELETE CASCADE,
  account_key text NOT NULL,
  account_id  uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  username    text NOT NULL,
  PRIMARY KEY (run_id, account_key)
);

CREATE INDEX test_fixture_accounts_account_idx ON test_fixture_accounts (account_id);

-- +goose Down

DROP TABLE IF EXISTS test_fixture_accounts;
DROP TABLE IF EXISTS test_fixture_runs;
