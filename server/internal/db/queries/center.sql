-- 应用中心登记（change feat-hive-center-management）：center_apps 公开信息覆盖层 +
-- center_icons 图标母图登记。key 校验在写入端与数据库 CHECK 双向兜底；读取一律按 key 排序。

-- name: ListCenterApps :many
SELECT key, name, summary, description, category, keywords, kind, publisher_id,
       updated_by, published_at, created_at, updated_at
FROM center_apps
ORDER BY key;

-- name: GetCenterApp :one
SELECT key, name, summary, description, category, keywords, kind, publisher_id,
       updated_by, published_at, created_at, updated_at
FROM center_apps
WHERE key = sqlc.arg('key')::text;

-- name: UpsertCenterApp :one
INSERT INTO center_apps (key, name, summary, description, category, keywords, kind, publisher_id, updated_by, updated_at)
VALUES (
  sqlc.arg('key')::text,
  sqlc.arg('name')::text,
  sqlc.arg('summary')::text,
  sqlc.arg('description')::text,
  sqlc.arg('category')::text,
  sqlc.arg('keywords')::text[],
  sqlc.arg('kind')::text,
  sqlc.arg('publisher_id')::text,
  sqlc.arg('updated_by')::text,
  now()
)
ON CONFLICT (key) DO UPDATE
  SET name = EXCLUDED.name,
      summary = EXCLUDED.summary,
      description = EXCLUDED.description,
      category = EXCLUDED.category,
      keywords = EXCLUDED.keywords,
      kind = EXCLUDED.kind,
      publisher_id = EXCLUDED.publisher_id,
      updated_by = EXCLUDED.updated_by,
      updated_at = now()
RETURNING key, name, summary, description, category, keywords, kind, publisher_id,
          updated_by, published_at, created_at, updated_at;

-- name: ListCenterIcons :many
SELECT key, name, master_sha256, icon_sha256, width, height, sizes,
       updated_by, published_at, published_sha256, created_at, updated_at
FROM center_icons
ORDER BY key;

-- name: GetCenterIconMaster :one
SELECT key, name, master_png, preview_png, master_sha256, icon_sha256, width, height, sizes,
       updated_by, published_at, published_sha256, created_at, updated_at
FROM center_icons
WHERE key = sqlc.arg('key')::text;

-- name: GetCenterIconPreview :one
SELECT preview_png
FROM center_icons
WHERE key = sqlc.arg('key')::text;

-- name: UpsertCenterIcon :one
INSERT INTO center_icons (key, name, master_png, preview_png, master_sha256, icon_sha256, width, height, updated_by, updated_at)
VALUES (
  sqlc.arg('key')::text,
  sqlc.arg('name')::text,
  sqlc.arg('master_png')::bytea,
  sqlc.arg('preview_png')::bytea,
  sqlc.arg('master_sha256')::text,
  sqlc.arg('icon_sha256')::text,
  sqlc.arg('width')::integer,
  sqlc.arg('height')::integer,
  sqlc.arg('updated_by')::text,
  now()
)
ON CONFLICT (key) DO UPDATE
  SET name = EXCLUDED.name,
      master_png = EXCLUDED.master_png,
      preview_png = EXCLUDED.preview_png,
      master_sha256 = EXCLUDED.master_sha256,
      icon_sha256 = EXCLUDED.icon_sha256,
      width = EXCLUDED.width,
      height = EXCLUDED.height,
      updated_by = EXCLUDED.updated_by,
      updated_at = now()
RETURNING key, name, master_sha256, icon_sha256, width, height, sizes,
          updated_by, published_at, published_sha256, created_at, updated_at;

-- name: SetCenterAppsPublished :exec
UPDATE center_apps
SET published_at = now()
WHERE key = ANY(sqlc.arg('keys')::text[]);

-- name: SetCenterIconPublished :one
UPDATE center_icons
SET published_at = now(),
    published_sha256 = sqlc.arg('icon_sha256')::text
WHERE key = sqlc.arg('key')::text
RETURNING key, name, master_sha256, icon_sha256, width, height, sizes,
          updated_by, published_at, published_sha256, created_at, updated_at;

-- name: UpsertCenterIconMeta :one
-- Writes every center_icons column with the FIRST master chunk (≥1 byte so
-- the octet_length CHECK holds); remaining master chunks are appended with
-- AppendCenterIconMaster so a ≤8 MiB bytea never becomes a single pgx query
-- parameter (pgx's cached param buffer would grow to 16 MiB on the 48 MiB api
-- container).
INSERT INTO center_icons (key, name, master_png, preview_png, master_sha256, icon_sha256, width, height, updated_by, updated_at)
VALUES (
  sqlc.arg('key')::text,
  sqlc.arg('name')::text,
  sqlc.arg('master_chunk')::bytea,
  sqlc.arg('preview_png')::bytea,
  sqlc.arg('master_sha256')::text,
  sqlc.arg('icon_sha256')::text,
  sqlc.arg('width')::integer,
  sqlc.arg('height')::integer,
  sqlc.arg('updated_by')::text,
  now()
)
ON CONFLICT (key) DO UPDATE
  SET name = EXCLUDED.name,
      master_png = EXCLUDED.master_png,
      preview_png = EXCLUDED.preview_png,
      master_sha256 = EXCLUDED.master_sha256,
      icon_sha256 = EXCLUDED.icon_sha256,
      width = EXCLUDED.width,
      height = EXCLUDED.height,
      updated_by = EXCLUDED.updated_by,
      updated_at = now()
RETURNING key, name, master_sha256, icon_sha256, width, height, sizes,
          updated_by, published_at, published_sha256, created_at, updated_at;

-- name: AppendCenterIconMaster :exec
UPDATE center_icons
SET master_png = master_png || sqlc.arg('chunk')::bytea
WHERE key = sqlc.arg('key')::text;

-- name: GetCenterIconMeta :one
-- center_icons metadata without the master bytes: publish reads master_png in
-- 1 MiB chunks (GetCenterIconMasterChunk) so pgx never buffers an 8 MiB
-- DataRow (pgx's chunk reader pools a large message buffer per big row).
SELECT key, name, preview_png, master_sha256, icon_sha256, width, height, sizes,
       updated_by, published_at, published_sha256, created_at, updated_at
FROM center_icons
WHERE key = sqlc.arg('key')::text;

-- name: GetCenterIconMasterLength :one
SELECT octet_length(master_png)::bigint
FROM center_icons
WHERE key = sqlc.arg('key')::text;

-- name: GetCenterIconMasterChunk :one
-- Reads a byte range of master_png. Publish streams the master in ~1 MiB
-- chunks straight into the spooled decoder.
SELECT (substring(master_png from sqlc.arg('start')::int + 1 for sqlc.arg('length')::int))::bytea AS chunk
FROM center_icons
WHERE key = sqlc.arg('key')::text;

-- name: UpdateCenterIconDerived :one
-- Heal path: rewrites the derived columns (hashes/preview/name/dimensions)
-- after a derivation change WITHOUT touching master_png, so the ≤8 MiB master
-- is never re-read or copied by SQL or Go.
UPDATE center_icons
SET name = sqlc.arg('name')::text,
    preview_png = sqlc.arg('preview_png')::bytea,
    master_sha256 = sqlc.arg('master_sha256')::text,
    icon_sha256 = sqlc.arg('icon_sha256')::text,
    width = sqlc.arg('width')::integer,
    height = sqlc.arg('height')::integer,
    updated_by = sqlc.arg('updated_by')::text,
    updated_at = now()
WHERE key = sqlc.arg('key')::text
RETURNING key, name, master_sha256, icon_sha256, width, height, sizes,
          updated_by, published_at, published_sha256, created_at, updated_at;
