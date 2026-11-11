-- 0002_domains_target.sql — upstream 域名缺目标地址
--
-- 归属：hive-go-rewrite（I4 域名域）。基线 0001 只保留了 kind/service_slug/fqdn，
-- 遗漏了 Node 契约里的 `target`：kind='upstream' 时必须有一个 http(s) 目标，
-- 而 kind='channel' 的目标由同名通道派生、不落库。
--
-- 纪律：greenfield 直接补列，不做数据迁移（本 change 尚未切换生产）。

-- +goose Up
ALTER TABLE domains ADD COLUMN target text;

ALTER TABLE domains ADD CONSTRAINT domains_target_matches_kind
  CHECK ((kind = 'upstream') = (target IS NOT NULL));

-- +goose Down
ALTER TABLE domains DROP CONSTRAINT domains_target_matches_kind;
ALTER TABLE domains DROP COLUMN target;
