package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/jixoai/fde2e-hive/server/db/migrations"
)

// TestMigration0060CenterRegistry pins migration 0060: it creates the
// center_apps/center_icons registry tables with key-format, slug-collision and
// enum CHECK constraints; its Down drops both tables.
func TestMigration0060CenterRegistry(t *testing.T) {
	dbURL := migrationTestDB(t, 58)
	pool, err := openPool(dbURL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	ctx := context.Background()

	if tableExists(t, pool, "center_apps") || tableExists(t, pool, "center_icons") {
		t.Fatal("center registry tables exist before 0060")
	}

	applyMigrationsAfter(t, dbURL, 60)
	for _, table := range []string{"center_apps", "center_icons"} {
		if !tableExists(t, pool, table) {
			t.Fatalf("%s missing after 0060 Up", table)
		}
	}

	// Valid center_apps insert.
	mustExec(t, pool, `
		INSERT INTO center_apps (key, name, summary, description, category, keywords, kind)
		VALUES ('account', 'FDE2E 账号', '统一登录中心与用户端', '账号站描述。', 'hub', ARRAY['账号','登录'], 'app')`)
	if got := queryInt(t, pool, `SELECT count(*) FROM center_apps WHERE key = 'account'`); got != 1 {
		t.Errorf("center_apps rows = %d, want 1", got)
	}

	// Invalid keys rejected by CHECK (bad slug, path, or 64-hex hash collision).
	hashKey := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for _, key := range []string{"Account", "-bad", "a/b", "a..b", hashKey} {
		if _, err := pool.Exec(ctx, `
			INSERT INTO center_apps (key, name, summary, description, category, keywords, kind)
			VALUES ($1, 'x', 'y', 'z', 'hub', ARRAY[]::text[], 'app')`, key); err == nil {
			t.Errorf("invalid center_apps key %q accepted", key)
		} else if !isVersionViolation(err) {
			t.Errorf("invalid center_apps key %q error = %v, want check violation", key, err)
		}
	}
	// Invalid category/kind/summary length rejected.
	badApps := []struct {
		name, summary, desc, category, kind string
		keywords                            int
	}{
		{"x", "y", "z", "nope", "app", 0},
		{"x", "y", "z", "hub", "nope", 0},
		{"x", "", "z", "hub", "app", 0},
		{"x", "这是一个超过四十个字的简介用来验证数据库的CHECK约束会拒绝超过四十字符的摘要内容", "z", "hub", "app", 0},
		{"x", "y", "", "hub", "app", 0},
	}
	for i, bad := range badApps {
		if _, err := pool.Exec(ctx, `
			INSERT INTO center_apps (key, name, summary, description, category, keywords, kind)
			VALUES ($1, $2, $3, $4, $5, ARRAY[]::text[], $6)`, "bad-"+string(rune('a'+i)), bad.name, bad.summary, bad.desc, bad.category, bad.kind); err == nil {
			t.Errorf("bad center_apps case %d accepted", i)
		}
	}
	// keywords > 16 rejected.
	tooMany := make([]string, 17)
	for i := range tooMany {
		tooMany[i] = "k"
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO center_apps (key, name, summary, description, category, keywords, kind)
		VALUES ('manys', 'x', 'y', 'z', 'hub', $1, 'app')`, tooMany); err == nil {
		t.Error("17 keywords accepted")
	}

	// Valid center_icons insert.
	mustExec(t, pool, `
		INSERT INTO center_icons (key, name, master_png, preview_png, master_sha256, icon_sha256, width, height)
		VALUES ('account', 'FDE2E 账号', '\x89504e47'::bytea, '\x89504e47'::bytea, repeat('a', 64), repeat('b', 64), 1024, 1024)`)
	if got := queryInt(t, pool, `SELECT count(*) FROM center_icons WHERE key = 'account'`); got != 1 {
		t.Errorf("center_icons rows = %d, want 1", got)
	}
	// Non-square, too-small, and malformed hashes rejected.
	if _, err := pool.Exec(ctx, `
		INSERT INTO center_icons (key, name, master_png, preview_png, master_sha256, icon_sha256, width, height)
		VALUES ('squarex', 'x', '\x89504e47'::bytea, '\x89504e47'::bytea, repeat('a', 64), repeat('b', 64), 1024, 512)`); err == nil {
		t.Error("non-square icon accepted")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO center_icons (key, name, master_png, preview_png, master_sha256, icon_sha256, width, height)
		VALUES ('smallx', 'x', '\x89504e47'::bytea, '\x89504e47'::bytea, repeat('a', 64), repeat('b', 64), 256, 256)`); err == nil {
		t.Error("too-small icon accepted")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO center_icons (key, name, master_png, preview_png, master_sha256, icon_sha256, width, height)
		VALUES ('badhx', 'x', '\x89504e47'::bytea, '\x89504e47'::bytea, 'not-a-sha', repeat('b', 64), 1024, 1024)`); err == nil {
		t.Error("bad hash icon accepted")
	}

	// Down 0060 (goose Down section, not a manual DROP) removes both tables;
	// re-applying Up restores them.
	conn, err := sql.Open("pgx", dbURL)
	if err != nil {
		t.Fatalf("open isolated db: %v", err)
	}
	defer conn.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, migrations.FS,
		goose.WithTableName("hive_schema_migrations"), goose.WithAllowOutofOrder(true))
	if err != nil {
		t.Fatalf("build goose provider: %v", err)
	}
	if _, err := provider.DownTo(ctx, 58); err != nil {
		t.Fatalf("down to 58: %v", err)
	}
	for _, table := range []string{"center_apps", "center_icons"} {
		if tableExists(t, pool, table) {
			t.Fatalf("%s still exists after Down 0060", table)
		}
	}
	if _, err := provider.UpTo(ctx, 60); err != nil {
		t.Fatalf("re-apply 0060: %v", err)
	}
	for _, table := range []string{"center_apps", "center_icons"} {
		if !tableExists(t, pool, table) {
			t.Fatalf("%s missing after re-apply 0060", table)
		}
	}
}
