-- 0012_endpoint_token_sealed.sql — 令牌可回显（加密存储）+ FQDN 携带账号用户名
--
-- 归属：2026-11-13 Owner 产品裁决（同一批两条）：
--
--   1) 「令牌与配置只显示这一次」的限制取消：隧道令牌与 frpc 配置必须能在详情页
--      再次查看/复制。明文仍不得可逆地躺在库里：token_hash（sha256 hex）继续作为
--      frps 鉴权真值，token_sealed 存 AES-256-GCM 密文（与自定义请求头同一
--      endpointcrypto；AAD = endpointID + "\x00" + "tunnel-token"，与 header AAD
--      不混用）。回显走受控接口 GET /api/endpoints/{id}/credentials + 审计。
--
--   2) 公网地址回到旧域名模型的 `<service>-<username>` 约定：
--      新 fqdn = `<label>-<username>.<root>`（label 仍是用户输入段，2–31 位规则
--      不变；账号用户名由服务端拼接，frps subdomain 同步为 `<label>-<username>`）。
--      历史非 TCP 行（proxy + tunnel/http）按下述规则改写：
--        * 正常行：fqdn 首段替换为 `<label>-<username>`；
--        * 冲突行（目标地址已被任何现存行占用，或拼接后单级 label > 63 / 总长
--          > 253）：保留旧 fqdn，并在 audit_events 记一条
--          `endpoint.fqdn.migrate_skipped`（warning），迁移日志同时 RAISE NOTICE。
--      冲突判定按「任何状态」的现存行（fqdn 是全局命名空间；吊销行仍占用历史地址）。
--      TCP 隧道行不参与：它们的公网入口是 remote_port，fqdn 不参与路由。
--
-- 旧行：token_sealed 为 NULL（历史接入点没有密文），回显接口对这类行返回
-- 409 E_CREDENTIAL_NOT_REVEALABLE，用户轮换一次令牌即可回显。

-- +goose Up

-- ---------------------------------------------------------------------------
-- 1) 隧道令牌密文（可回显，不可逆读）
-- ---------------------------------------------------------------------------

ALTER TABLE endpoints
  ADD COLUMN token_sealed bytea
    CHECK (token_sealed IS NULL OR octet_length(token_sealed) >= 28);

-- proxy 行没有令牌：不得携带密文（tunnel 行历史值允许 NULL）。
ALTER TABLE endpoints
  ADD CONSTRAINT endpoints_token_sealed_tunnel_only
  CHECK (mode <> 'proxy' OR token_sealed IS NULL);

-- ---------------------------------------------------------------------------
-- 2) FQDN 携带账号用户名
-- ---------------------------------------------------------------------------

-- 改写期间暂时放开 active 集合的地址唯一索引（改写目标本身两两唯一，
-- 但「A 的目标 = B 的现址」这类链式搬家会把索引当成时序约束误伤）。
DROP INDEX IF EXISTS endpoints_active_fqdn_uq;

-- +goose StatementBegin
DO $$
DECLARE
  applied       int;
  blocked_count int;
BEGIN
  CREATE TEMP TABLE endpoint_fqdn_candidate ON COMMIT DROP AS
  SELECT
    e.id                                       AS id,
    e.fqdn                                     AS old_fqdn,
    -- 保留原根域：把 fqdn 的第一段替换为 <label>-<username>。
    regexp_replace(e.fqdn, '^[^.]*', e.label || '-' || a.username) AS new_fqdn
  FROM endpoints e
  JOIN accounts a ON a.id = e.account_id
  WHERE e.protocol <> 'tcp';

  CREATE TEMP TABLE endpoint_fqdn_blocked (id uuid PRIMARY KEY) ON COMMIT DROP;

  -- 迭代到稳定：被阻断的行保留旧 fqdn，因此它的旧 fqdn 也继续占用命名空间，
  -- 可能继续阻断别的候选行（链式冲突）。
  LOOP
    WITH occupied AS (
      -- 所有保持现址的行：非候选行（TCP 行等）+ 已判定阻断的候选行。
      SELECT e.id, e.fqdn
      FROM endpoints e
      WHERE NOT EXISTS (SELECT 1 FROM endpoint_fqdn_candidate c WHERE c.id = e.id)
      UNION ALL
      SELECT b.id, c.old_fqdn
      FROM endpoint_fqdn_blocked b
      JOIN endpoint_fqdn_candidate c ON c.id = b.id
    ),
    duplicated AS (
      -- 候选行之间的目标重名（理论上不会发生：username 全局唯一；兜底）。
      SELECT new_fqdn
      FROM endpoint_fqdn_candidate c
      WHERE NOT EXISTS (SELECT 1 FROM endpoint_fqdn_blocked b WHERE b.id = c.id)
      GROUP BY new_fqdn
      HAVING count(*) > 1
    )
    INSERT INTO endpoint_fqdn_blocked (id)
    SELECT c.id
    FROM endpoint_fqdn_candidate c
    WHERE NOT EXISTS (SELECT 1 FROM endpoint_fqdn_blocked b WHERE b.id = c.id)
      AND (
        length(split_part(c.new_fqdn, '.', 1)) > 63
        OR length(c.new_fqdn) > 253
        OR c.new_fqdn IN (SELECT new_fqdn FROM duplicated)
        OR EXISTS (SELECT 1 FROM occupied o WHERE o.fqdn = c.new_fqdn)
      );
    GET DIAGNOSTICS applied = ROW_COUNT;
    EXIT WHEN applied = 0;
  END LOOP;

  UPDATE endpoints e
  SET fqdn = c.new_fqdn
  FROM endpoint_fqdn_candidate c
  WHERE e.id = c.id
    AND NOT EXISTS (SELECT 1 FROM endpoint_fqdn_blocked b WHERE b.id = c.id);
  GET DIAGNOSTICS applied = ROW_COUNT;
  RAISE NOTICE '0012: endpoint fqdn rewritten to <label>-<username>: % row(s)', applied;

  SELECT count(*) INTO blocked_count FROM endpoint_fqdn_blocked;
  IF blocked_count > 0 THEN
    RAISE NOTICE '0012: endpoint fqdn kept the legacy value for % row(s): %', blocked_count,
      (SELECT string_agg(c.id::text || ' = ' || c.old_fqdn || ' (target ' || c.new_fqdn || ')', '; '
                         ORDER BY c.id)
       FROM endpoint_fqdn_blocked b
       JOIN endpoint_fqdn_candidate c ON c.id = b.id);

    -- 持久记录：迁移决策进审计流（控制台可见），不只留在迁移日志里。
    -- 不含任何凭据：仅 id / 旧地址 / 目标地址 / 原因。
    INSERT INTO audit_events (
      account_id, actor_name, event_type, target_kind, target_id, summary, severity, meta
    )
    SELECT
      e.account_id,
      'system',
      'endpoint.fqdn.migrate_skipped',
      'endpoint',
      e.id::text,
      '接入点地址迁移跳过：目标地址已被占用或超长，保留原地址',
      'warning',
      jsonb_build_object(
        'endpointId', e.id::text,
        'oldFqdn', c.old_fqdn,
        'newFqdn', c.new_fqdn,
        'reason', CASE
          WHEN length(split_part(c.new_fqdn, '.', 1)) > 63 OR length(c.new_fqdn) > 253
            THEN 'too_long'
          ELSE 'target_conflict'
        END
      )
    FROM endpoint_fqdn_blocked b
    JOIN endpoint_fqdn_candidate c ON c.id = b.id
    JOIN endpoints e ON e.id = c.id;
  END IF;
END $$;
-- +goose StatementEnd

-- 地址唯一语义不变：active 集合内 fqdn 全库唯一（值现在是 <label>-<username>.<root>）。
CREATE UNIQUE INDEX endpoints_active_fqdn_uq ON endpoints (fqdn)
  WHERE status = 'active';

-- +goose Down

DROP INDEX IF EXISTS endpoints_active_fqdn_uq;

-- +goose StatementBegin
DO $$
DECLARE
  applied int;
BEGIN
  -- 回滚演练用的尽力还原：<label>-<username>.<root> -> <label>.<root>。
  -- 只有首段恰好等于 label-username 的行可还原；若目标地址与现存行冲突
  -- （多账号同 label 的历史行），保留当前值并通过 NOTICE 报告。
  CREATE TEMP TABLE endpoint_fqdn_candidate ON COMMIT DROP AS
  SELECT
    e.id AS id,
    e.label || '.' || substring(e.fqdn FROM position('.' IN e.fqdn) + 1) AS new_fqdn
  FROM endpoints e
  JOIN accounts a ON a.id = e.account_id
  WHERE e.protocol <> 'tcp'
    AND split_part(e.fqdn, '.', 1) = e.label || '-' || a.username;

  WITH occupied AS (
    SELECT e.id, e.fqdn
    FROM endpoints e
    WHERE NOT EXISTS (SELECT 1 FROM endpoint_fqdn_candidate c WHERE c.id = e.id)
  ),
  duplicated AS (
    SELECT new_fqdn FROM endpoint_fqdn_candidate GROUP BY new_fqdn HAVING count(*) > 1
  )
  UPDATE endpoints e
  SET fqdn = c.new_fqdn
  FROM endpoint_fqdn_candidate c
  WHERE e.id = c.id
    AND c.new_fqdn NOT IN (SELECT new_fqdn FROM duplicated)
    AND NOT EXISTS (SELECT 1 FROM occupied o WHERE o.fqdn = c.new_fqdn);
  GET DIAGNOSTICS applied = ROW_COUNT;
  RAISE NOTICE '0012 down: endpoint fqdn restored to <label>.<root>: % row(s)', applied;
END $$;
-- +goose StatementEnd

CREATE UNIQUE INDEX endpoints_active_fqdn_uq ON endpoints (fqdn)
  WHERE status = 'active';

ALTER TABLE endpoints DROP CONSTRAINT IF EXISTS endpoints_token_sealed_tunnel_only;
ALTER TABLE endpoints DROP COLUMN IF EXISTS token_sealed;
