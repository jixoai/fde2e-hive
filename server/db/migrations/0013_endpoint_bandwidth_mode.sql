-- 0013_endpoint_bandwidth_mode.sql — 接入点带宽分配模式：固定预留 / 弹性权重共享
--
-- 归属：2026-11-13 Owner 产品裁决。账号带宽池（accounts.bandwidth_kbps，默认 20000）
-- 先扣 TURN 预留（accounts.turn_bandwidth_kbps），接入点两种分配方式：
--
--   * fixed（固定）：预留 bandwidth_kbps，永远从池中扣除，弹性接入点不可占用；
--     语义与 0004 的单值带宽完全一致，存量行全部落在这个模式。
--   * elastic（弹性）：不预留；配置 weight（1–100，默认 1），共享池
--     = 总额度 − TURN 预留 − 所有 fixed 预留，份额 = 共享池 × weight / Σ(active elastic weight)。
--     elastic 本身不占额度：额度校验只统计 fixed（见内部查询层）。
--
-- 约束（库层兜底）：
--   * fixed   -> bandwidth_kbps 100..10,000,000，且 bandwidth_weight 恒为 1；
--   * elastic -> bandwidth_kbps = 0，bandwidth_weight 1..100。
--   列默认值让存量行与旧客户端（不带新字段的 INSERT）自动成为 fixed。
--
-- 编号 0013：0006–0008/0014+ 留给并行 change（goose 只要求版本唯一）。

-- +goose Up

ALTER TABLE endpoints
  ADD COLUMN bandwidth_mode text NOT NULL DEFAULT 'fixed'
    CHECK (bandwidth_mode IN ('fixed', 'elastic')),
  ADD COLUMN bandwidth_weight integer NOT NULL DEFAULT 1
    CHECK (bandwidth_weight BETWEEN 1 AND 100);

-- 0004 的列内 CHECK（自动命名 endpoints_bandwidth_kbps_check）只描述 fixed
-- 的区间；换成按模式的联合约束，elastic 的 bandwidth_kbps=0 才是合法值。
ALTER TABLE endpoints DROP CONSTRAINT IF EXISTS endpoints_bandwidth_kbps_check;

ALTER TABLE endpoints
  ADD CONSTRAINT endpoints_bandwidth_allocation_check CHECK (
    (bandwidth_mode = 'fixed'
      AND bandwidth_kbps BETWEEN 100 AND 10000000
      AND bandwidth_weight = 1)
    OR
    (bandwidth_mode = 'elastic'
      AND bandwidth_kbps = 0
      AND bandwidth_weight BETWEEN 1 AND 100)
  );

-- +goose Down

ALTER TABLE endpoints DROP CONSTRAINT IF EXISTS endpoints_bandwidth_allocation_check;

-- 回滚到单值固定带宽：弹性行没有可还原的固定值，按列默认（4000 kbps）恢复，
-- 保证旧约束可加回；这是回滚演练的近似还原，不做额度重算。
UPDATE endpoints
SET bandwidth_kbps = 4000
WHERE bandwidth_mode = 'elastic' AND bandwidth_kbps = 0;

ALTER TABLE endpoints
  ADD CONSTRAINT endpoints_bandwidth_kbps_check
    CHECK (bandwidth_kbps BETWEEN 100 AND 10000000);

ALTER TABLE endpoints
  DROP COLUMN bandwidth_weight,
  DROP COLUMN bandwidth_mode;
