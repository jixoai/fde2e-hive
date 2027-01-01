-- 0060_center_registry.sql — Hive 应用中心（center.fde2e.com）公开信息与图标登记表
--
-- 归属：change feat-hive-center-management（Owner 需求 6：Hive 中包含 center 站点管理；
-- account 图标与各应用公开信息统一上传到 center.fde2e.com/icons 与 /api/v1/app-public/）。
--
--   * center_apps：应用公开信息覆盖层（key 为主键）：name/summary/description/category/
--     keywords/kind/publisher_id；与 center 线上 manifest（CI 从主仓 apps-catalog 生成）合并展示，
--     发布时写到 center 静态根 /api/v1/app-public/<key>.json（不改 manifest 本身）。
--   * center_icons：图标母图登记（key 为主键）：1024 级 PNG 母图字节 + 母图/图标集哈希；
--     发布时由 Hive 生成 16/32/64/128/256/512/1024 七档阶梯写入 center 静态根
--     /icons/<key>/<size>.png（名称路由）与 /icons/<sha256>/<size>.png（内容寻址，immutable），
--     并合并 /icons/index.json。
--   * key 约束与主仓 gen-api.mjs 一致：^[a-z0-9][a-z0-9-]{0,63}$ 且不得为 64 位 hex
--     （避免与内容寻址哈希目录冲突）。keywords 逐项长度/数量由写入端校验，SQL 层兜底
--     数组上限 16 与类别/类型枚举。
--   * 图标母图尺寸限制 512..1536 正方形（写入端同校验；主仓现有母图为 1024/1536）：
--     容器 mem_limit 48m；写入端以 capacity-1 门串行化派生并用 8-bit 直接采样控制峰值。
--
-- Down：删除两张表；登记数据不保留（Alpha 零兼容）。

-- +goose Up

CREATE TABLE center_apps (
  key           text PRIMARY KEY,
  name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  summary       text NOT NULL CHECK (char_length(summary) BETWEEN 1 AND 40),
  description   text NOT NULL CHECK (char_length(description) BETWEEN 1 AND 800),
  category      text NOT NULL CHECK (category IN ('hub', 'automation', 'browser', 'desktop', 'dev-tools', 'voice')),
  keywords      text[] NOT NULL DEFAULT '{}' CHECK (coalesce(array_length(keywords, 1), 0) <= 16),
  kind          text NOT NULL CHECK (kind IN ('app', 'plugin', 'tool', 'extension')),
  publisher_id  text NOT NULL DEFAULT 'fde2e' CHECK (publisher_id ~ '^[a-z0-9][a-z0-9-]{0,63}$'),
  updated_by    text NOT NULL DEFAULT '' CHECK (char_length(updated_by) <= 128),
  published_at  timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT center_apps_key_check CHECK (
    char_length(key) <= 64
    AND key ~ '^[a-z0-9][a-z0-9-]{0,63}$'
    AND key !~ '^[0-9a-f]{64}$'
  )
);

CREATE TABLE center_icons (
  key             text PRIMARY KEY,
  name            text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
  master_png      bytea NOT NULL CHECK (octet_length(master_png) BETWEEN 1 AND 8388608),
  preview_png     bytea NOT NULL CHECK (octet_length(preview_png) BETWEEN 1 AND 262144),
  master_sha256   text NOT NULL CHECK (master_sha256 ~ '^[0-9a-f]{64}$'),
  icon_sha256     text NOT NULL CHECK (icon_sha256 ~ '^[0-9a-f]{64}$'),
  width           integer NOT NULL CHECK (width BETWEEN 512 AND 1536),
  height          integer NOT NULL CHECK (height BETWEEN 512 AND 1536),
  CONSTRAINT center_icons_square_check CHECK (width = height),
  sizes           integer[] NOT NULL DEFAULT '{16,32,64,128,256,512,1024}'
                  CHECK (sizes = '{16,32,64,128,256,512,1024}'::integer[]),
  updated_by      text NOT NULL DEFAULT '' CHECK (char_length(updated_by) <= 128),
  published_at    timestamptz,
  published_sha256 text CHECK (published_sha256 IS NULL OR published_sha256 ~ '^[0-9a-f]{64}$'),
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT center_icons_key_check CHECK (
    char_length(key) <= 64
    AND key ~ '^[a-z0-9][a-z0-9-]{0,63}$'
    AND key !~ '^[0-9a-f]{64}$'
  )
);

-- +goose Down

DROP TABLE IF EXISTS center_icons;
DROP TABLE IF EXISTS center_apps;
