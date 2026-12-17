#!/usr/bin/env bash
# 联系线索旧库迁移：fde2e-core SQLite → Hive PostgreSQL（change 2026-12-17-contact-hub）
#
# 在 fde2e-cloud 宿主执行（需要 docker + sqlite3；脚本自身用 sudo -n 调 docker）：
#   sudo -n bash deploy/hive/migrate-contact-legacy.sh
#
# 行为：
#   1. 冷备份 /opt/fde2e/data/leads.db 为 leads.db.pre-hive-<UTC>（保留原文件不动）；
#   2. 建 staging 表，用 sqlite3 CSV 导出 5 列标量 + payload + 时间；
#   3. COPY 到 staging，再 INSERT ... ON CONFLICT (id) DO NOTHING；
#   4. 校验行数/时间/状态后删除 staging；重复执行幂等。
#
# 注意：SQLite datetime('now') 是 UTC，生产 PG timezone=UTC；脚本不做时区换算。
set -euo pipefail
umask 077

DB=/opt/fde2e/data/leads.db
PG=fde2e-hive-pg
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
BACKUP="${DB}.pre-hive-${STAMP}"
PSQL=(sudo -n docker exec -i "$PG" psql -U hive -d hive -v ON_ERROR_STOP=1)

[ -f "$DB" ] || { echo "missing $DB" >&2; exit 1; }
command -v sqlite3 >/dev/null || { echo "sqlite3 not installed" >&2; exit 1; }

sudo -n cp -p "$DB" "$BACKUP"
sudo -n chmod 600 "$BACKUP"
echo "backup: $BACKUP"
sudo -n sha256sum "$BACKUP"

"${PSQL[@]}" -c "DROP TABLE IF EXISTS contact_legacy_stage; CREATE TABLE contact_legacy_stage (LIKE contact_submissions INCLUDING DEFAULTS);"

sudo -n sqlite3 "$DB" <<'SQL' | "${PSQL[@]}" -c "COPY contact_legacy_stage (id, source, company, industry, contact_name, contact, payload, status, created_at, updated_at) FROM STDIN WITH (FORMAT csv)"
.mode csv
.headers off
SELECT id, 'form', company, industry, contact_name, contact, payload, status, created_at, created_at
FROM submissions ORDER BY created_at;
SQL

"${PSQL[@]}" -c "
INSERT INTO contact_submissions (id, source, company, industry, contact_name, contact, payload, status, created_at, updated_at)
SELECT id, source, company, industry, contact_name, contact, payload, status, created_at, updated_at
FROM contact_legacy_stage
ON CONFLICT (id) DO NOTHING;
SELECT count(*) AS migrated_rows FROM contact_legacy_stage;
SELECT id, status, to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI:SS') AS created_utc
FROM contact_legacy_stage ORDER BY created_at;
DROP TABLE contact_legacy_stage;"
echo "done; old database left untouched at $DB"
