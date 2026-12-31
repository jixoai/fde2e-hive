package httpapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/jixoai/fde2e-hive/server/internal/center"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// centerTempDB creates an isolated temporary database, migrates it, and drops
// it when the test finishes (never touches the shared hive_go_dev database).
func centerTempDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base, err := url.Parse(testDatabaseURL())
	if err != nil {
		t.Fatalf("parse test database url: %v", err)
	}
	adminURL := *base
	adminURL.Path = "/postgres"
	adminDB, err := sql.Open("pgx", adminURL.String())
	if err != nil {
		t.Fatalf("open admin connection: %v", err)
	}
	if err := adminDB.Ping(); err != nil {
		_ = adminDB.Close()
		if os.Getenv("TEST_DATABASE_URL") != "" {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("DB integration tests skipped: cannot reach %s (%v)", testDatabaseURL(), err)
	}
	name := "hive_center_reg_" + randomSuffix(t)
	if _, err := adminDB.Exec(`CREATE DATABASE ` + name); err != nil {
		_ = adminDB.Close()
		t.Fatalf("create isolated database %s: %v", name, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = adminDB.ExecContext(ctx,
			`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, name)
		if _, dropErr := adminDB.ExecContext(ctx, `DROP DATABASE IF EXISTS `+name); dropErr != nil {
			t.Logf("drop temp database %s: %v", name, dropErr)
		}
		_ = adminDB.Close()
	})
	target := *base
	target.Path = "/" + name
	dbURL := target.String()
	if _, err := db.Migrate(context.Background(), dbURL); err != nil {
		t.Fatalf("migrate temp database: %v", err)
	}
	pool, err := db.Open(context.Background(), db.Options{URL: dbURL, MaxConns: 6, ApplicationName: "hive-center-test"})
	if err != nil {
		t.Fatalf("open temp database pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type fakeCenter struct {
	*httptest.Server
	manifestFail bool
	iconsFail    bool
}

func newFakeCenter(t *testing.T) *fakeCenter {
	t.Helper()
	fc := &fakeCenter{}
	fc.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/manifest":
			if fc.manifestFail {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
			  "revision":"rev-center-1",
			  "generatedAt":"2026-12-20T06:39:44Z",
			  "marketplace":{"id":"official","name":"FDE2E 应用中心","website":"https://center.fde2e.com"},
			  "publishers":[{"id":"fde2e","name":"FDE2E（米薯科技）","verified":true}],
			  "apps":[
			    {"id":"center","name":"FDE2E Center","publisherId":"fde2e","kind":"app","category":"hub","keywords":["center","中心"],"summary":"安装、升级与管理 FDE2E 全家应用的本机软件中心。","description":"FDE2E Center 是驻留本机的软件中心。","icons":{"default":{"sha256":"` + strings.Repeat("1", 64) + `","sizes":[16,32,64,128,256,512,1024],"fmt":"png"}},"latestVersion":{"version":"0.1.17","releasedAt":"2026-11-03T03:18:46Z","status":"published"},"availability":"available"},
			    {"id":"browser","name":"FDE2E Browser","publisherId":"fde2e","kind":"app","category":"browser","keywords":["浏览器"],"summary":"面向人机协作的 AI 浏览器。","description":"AI 浏览器。","icons":{"default":{"sha256":"` + strings.Repeat("2", 64) + `","sizes":[16,32,64,128,256,512,1024],"fmt":"png"}},"latestVersion":{"version":"0.2.24","releasedAt":"2026-11-23T13:57:56Z","status":"published"},"availability":"available"}
			  ]
			}`))
		case "/icons/index.json":
			if fc.iconsFail {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
			  "version":1,
			  "sizes":[16,32,64,128,256,512,1024],
			  "apps":{
			    "center":{"name":"FDE2E Center","sha256":"` + strings.Repeat("1", 64) + `","masterSha256":"` + strings.Repeat("a", 64) + `","sizes":[16,32,64,128,256,512,1024]},
			    "chat":{"name":"Chat","sha256":"` + strings.Repeat("c", 64) + `","masterSha256":"` + strings.Repeat("d", 64) + `","sizes":[16,32,64,128,256,512,1024]}
			  }
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(fc.Close)
	return fc
}

func centerTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x % 256), G: uint8(y % 256), B: 0x66, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func centerJSON(t *testing.T, res httpResult) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(res.body, &payload); err != nil {
		t.Fatalf("decode body %q: %v", res.body, err)
	}
	return payload
}

func TestCenterAdminContract(t *testing.T) {
	pool := centerTempDB(t)
	fc := newFakeCenter(t)
	publishRoot := t.TempDir()

	adminPassword := "center admin password 123"
	adminID := seedAdminAccount(t, pool, "cadmin"+randomSuffix(t), adminPassword)
	userPassword := "center user password 123"
	userID := seedAccount(t, pool, accountSeed{Username: "cuser" + randomSuffix(t), Password: userPassword})

	centerEnv := func(origin, publishDir string) *testEnv {
		return newTestEnv(t, pool, func(cfg *httpapi.Config) {
			cfg.CenterOrigin = origin
			cfg.CenterPublishDir = publishDir
		})
	}
	env := centerEnv(fc.URL, publishRoot)
	// Look up the seeded admin username for login.
	var seededAdminUsername string
	if err := pool.QueryRow(context.Background(), `SELECT username FROM accounts WHERE id = $1::text::uuid`, adminID).Scan(&seededAdminUsername); err != nil {
		t.Fatalf("lookup admin username: %v", err)
	}
	var seededUserUsername string
	if err := pool.QueryRow(context.Background(), `SELECT username FROM accounts WHERE id = $1::text::uuid`, userID).Scan(&seededUserUsername); err != nil {
		t.Fatalf("lookup user username: %v", err)
	}
	loginOK(t, env, seededAdminUsername, adminPassword)

	t.Run("admin console gate: unauthenticated 401 and non-admin 403", func(t *testing.T) {
		anon := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.CenterOrigin = fc.URL; cfg.CenterPublishDir = publishRoot })
		res := anon.do(t, http.MethodGet, "/api/admin/center/apps", "", nil)
		if res.status != http.StatusUnauthorized {
			t.Fatalf("anon status = %d, body %s", res.status, res.body)
		}
		nonAdmin := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.CenterOrigin = fc.URL; cfg.CenterPublishDir = publishRoot })
		loginOK(t, nonAdmin, seededUserUsername, userPassword)
		res = nonAdmin.do(t, http.MethodGet, "/api/admin/center/apps", "", nil)
		if res.status != http.StatusForbidden {
			t.Fatalf("non-admin status = %d, body %s", res.status, res.body)
		}
	})

	t.Run("apps list merges center manifest, icon library and local registry", func(t *testing.T) {
		res := env.do(t, http.MethodGet, "/api/admin/center/apps", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		if got := res.header.Get("Cache-Control"); got != "no-store" {
			t.Fatalf("cache-control = %q", got)
		}
		payload := centerJSON(t, res)
		if payload["centerOrigin"] != fc.URL || payload["publishConfigured"] != true {
			t.Fatalf("meta = %+v", payload)
		}
		if payload["revision"] != "rev-center-1" {
			t.Fatalf("revision = %v", payload["revision"])
		}
		degraded, _ := payload["degraded"].([]any)
		if len(degraded) != 0 {
			t.Fatalf("degraded = %v", degraded)
		}
		items := payload["items"].([]any)
		byKey := map[string]map[string]any{}
		for _, raw := range items {
			item := raw.(map[string]any)
			byKey[item["key"].(string)] = item
		}
		for _, key := range []string{"center", "browser", "chat"} {
			if _, ok := byKey[key]; !ok {
				t.Fatalf("key %q missing from list: %v", key, byKey)
			}
		}
		centerApp := byKey["center"]
		if centerApp["inCenter"] != true || centerApp["inIconLibrary"] != true || centerApp["latestVersion"] != "0.1.17" {
			t.Fatalf("center app = %+v", centerApp)
		}
		if centerApp["iconSha256"] != strings.Repeat("1", 64) {
			t.Fatalf("icon sha = %v", centerApp["iconSha256"])
		}
		chat := byKey["chat"]
		if chat["inCenter"] != false || chat["inIconLibrary"] != true || chat["name"] != "Chat" {
			t.Fatalf("chat = %+v", chat)
		}
	})

	t.Run("center unreachable degrades instead of failing", func(t *testing.T) {
		fc.manifestFail = true
		fc.iconsFail = true
		defer func() { fc.manifestFail = false; fc.iconsFail = false }()
		res := env.do(t, http.MethodGet, "/api/admin/center/apps", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		payload := centerJSON(t, res)
		degraded := fmt.Sprint(payload["degraded"])
		if !strings.Contains(degraded, "manifest") || !strings.Contains(degraded, "icons") {
			t.Fatalf("degraded = %v", degraded)
		}
	})

	t.Run("app public info validation rejects bad fields", func(t *testing.T) {
		cases := []struct {
			path string
			body string
		}{
			{"/api/admin/center/apps/account", `{"name":"","summary":"s","description":"d","category":"hub"}`},
			{"/api/admin/center/apps/account", `{"name":"n","summary":"","description":"d","category":"hub"}`},
			{"/api/admin/center/apps/account", `{"name":"n","summary":"s","description":"d","category":"nope"}`},
			{"/api/admin/center/apps/Bad_Key", `{"name":"n","summary":"s","description":"d","category":"hub"}`},
			{"/api/admin/center/apps/account", `{"name":"n","summary":"s","description":"d","category":"hub","kind":"nope"}`},
		}
		for i, tc := range cases {
			res := env.do(t, http.MethodPut, tc.path, tc.body, nil)
			if res.status != http.StatusBadRequest {
				t.Fatalf("case %d status = %d, body %s", i, res.status, res.body)
			}
			if code := centerJSON(t, res)["code"]; code != "E_VALIDATION" {
				t.Fatalf("case %d code = %v", i, code)
			}
		}
	})

	var accountIconSha string
	t.Run("upsert app public info writes registry row and audit", func(t *testing.T) {
		body := `{"name":"FDE2E 账号","summary":"统一登录中心与用户端","description":"账号站是 FDE2E 的统一登录中心与用户端。","category":"hub","keywords":["账号","登录"]}`
		res := env.do(t, http.MethodPut, "/api/admin/center/apps/account", body, nil)
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		payload := centerJSON(t, res)
		if payload["ok"] != true {
			t.Fatalf("payload = %+v", payload)
		}
		app := payload["app"].(map[string]any)
		if app["key"] != "account" || app["name"] != "FDE2E 账号" || app["kind"] != "app" || app["publisherId"] != "fde2e" {
			t.Fatalf("app = %+v", app)
		}
		if _, ok := app["publishedAt"]; ok {
			t.Fatalf("unpublished row must not carry publishedAt: %+v", app)
		}
		waitForAudit(t, pool, adminID, "center.app.update", 1)

		res = env.do(t, http.MethodGet, "/api/admin/center/apps", "", nil)
		payload = centerJSON(t, res)
		items := payload["items"].([]any)
		var account map[string]any
		for _, raw := range items {
			item := raw.(map[string]any)
			if item["key"] == "account" {
				account = item
			}
		}
		if account == nil {
			t.Fatal("account missing after upsert")
		}
		if account["hasLocal"] != true || account["publishState"] != "unpublished" {
			t.Fatalf("account = %+v", account)
		}
		if account["inCenter"] != false {
			t.Fatalf("account inCenter = %v", account["inCenter"])
		}
	})

	t.Run("publish app writes static public json and audit", func(t *testing.T) {
		res := env.do(t, http.MethodPost, "/api/admin/center/apps/account/publish", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		payload := centerJSON(t, res)
		if payload["ok"] != true || payload["key"] != "account" || payload["publishPath"] != "/api/v1/app-public/account.json" {
			t.Fatalf("payload = %+v", payload)
		}
		if payload["bytes"].(float64) <= 0 {
			t.Fatalf("bytes = %v", payload["bytes"])
		}
		waitForAudit(t, pool, adminID, "center.app.publish", 1)

		raw, err := os.ReadFile(publishRoot + "/api/v1/app-public/account.json")
		if err != nil {
			t.Fatalf("read published file: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("decode published doc: %v", err)
		}
		if doc["key"] != "account" || doc["name"] != "FDE2E 账号" || doc["category"] != "hub" {
			t.Fatalf("doc = %+v", doc)
		}
		var index map[string]any
		idxRaw, err := os.ReadFile(publishRoot + "/api/v1/app-public/index.json")
		if err != nil {
			t.Fatalf("read public index: %v", err)
		}
		if err := json.Unmarshal(idxRaw, &index); err != nil {
			t.Fatalf("decode public index: %v", err)
		}
		apps := index["apps"].([]any)
		if len(apps) != 1 || apps[0].(map[string]any)["key"] != "account" {
			t.Fatalf("index apps = %+v", apps)
		}

		// Editing after publish marks the row stale until re-published.
		body := `{"name":"FDE2E 账号","summary":"统一登录中心与用户端","description":"账号站描述已更新。","category":"hub"}`
		res = env.do(t, http.MethodPut, "/api/admin/center/apps/account", body, nil)
		if res.status != http.StatusOK {
			t.Fatalf("update status = %d, body %s", res.status, res.body)
		}
		res = env.do(t, http.MethodGet, "/api/admin/center/apps", "", nil)
		payload = centerJSON(t, res)
		for _, raw := range payload["items"].([]any) {
			item := raw.(map[string]any)
			if item["key"] == "account" {
				if item["publishState"] != "stale" {
					t.Fatalf("publishState after edit = %v, want stale", item["publishState"])
				}
			}
		}
	})

	t.Run("publish app without local registry row returns 404", func(t *testing.T) {
		res := env.do(t, http.MethodPost, "/api/admin/center/apps/nope-not-registered/publish", "", nil)
		if res.status != http.StatusNotFound {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
	})

	t.Run("icon upload rejects bad images and dimensions", func(t *testing.T) {
		res := env.doRaw(t, http.MethodPost, "/api/admin/center/icons/account", []byte("not a png"), map[string]string{"Content-Type": "image/png"})
		if res.status != http.StatusBadRequest {
			t.Fatalf("bad png status = %d, body %s", res.status, res.body)
		}
		if code := centerJSON(t, res)["code"]; code != "E_VALIDATION" {
			t.Fatalf("bad png code = %v", code)
		}
		small := centerTestPNG(t, 256, 256)
		res = env.doRaw(t, http.MethodPost, "/api/admin/center/icons/account", small, map[string]string{"Content-Type": "image/png"})
		if res.status != http.StatusBadRequest {
			t.Fatalf("small png status = %d, body %s", res.status, res.body)
		}
		res = env.doRaw(t, http.MethodPost, "/api/admin/center/icons/Bad_Key", centerTestPNG(t, 512, 512), map[string]string{"Content-Type": "image/png"})
		if res.status != http.StatusBadRequest {
			t.Fatalf("bad key status = %d, body %s", res.status, res.body)
		}
	})

	t.Run("icon upload stores master, preview, hash and audit", func(t *testing.T) {
		master := centerTestPNG(t, 512, 512)
		// Name falls back to the local app registry row (FDE2E 账号).
		res := env.doRaw(t, http.MethodPost, "/api/admin/center/icons/account", master, map[string]string{"Content-Type": "image/png"})
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		payload := centerJSON(t, res)
		if payload["ok"] != true {
			t.Fatalf("payload = %+v", payload)
		}
		icon := payload["icon"].(map[string]any)
		if icon["name"] != "FDE2E 账号" {
			t.Fatalf("icon name = %v", icon["name"])
		}
		if icon["hasLocal"] != true || icon["publishState"] != "unpublished" {
			t.Fatalf("icon = %+v", icon)
		}
		if icon["width"].(float64) != 512 || icon["height"].(float64) != 512 {
			t.Fatalf("icon dims = %v x %v", icon["width"], icon["height"])
		}
		accountIconSha = icon["localSha256"].(string)
		if len(accountIconSha) != 64 {
			t.Fatalf("icon sha = %q", accountIconSha)
		}
		if icon["sizes"].([]any)[0].(float64) != 16 || len(icon["sizes"].([]any)) != 7 {
			t.Fatalf("icon sizes = %v", icon["sizes"])
		}
		waitForAudit(t, pool, adminID, "center.icon.update", 1)

		// Preview endpoint returns PNG bytes with no-store.
		res = env.do(t, http.MethodGet, "/api/admin/center/icons/account/preview", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("preview status = %d, body %s", res.status, res.body)
		}
		if !strings.HasPrefix(res.header.Get("Content-Type"), "image/png") {
			t.Fatalf("preview content-type = %q", res.header.Get("Content-Type"))
		}
		if got := res.header.Get("Cache-Control"); got != "no-store" {
			t.Fatalf("preview cache-control = %q", got)
		}
		if !bytes.HasPrefix(res.body, []byte("\x89PNG\r\n\x1a\n")) {
			t.Fatal("preview is not a PNG")
		}
		if _, err := png.DecodeConfig(bytes.NewReader(res.body)); err != nil {
			t.Fatalf("preview not decodable: %v", err)
		}

		// Icon library list shows local entry merged.
		res = env.do(t, http.MethodGet, "/api/admin/center/icons", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("icons list status = %d, body %s", res.status, res.body)
		}
		payload = centerJSON(t, res)
		var accountIcon map[string]any
		for _, raw := range payload["items"].([]any) {
			item := raw.(map[string]any)
			if item["key"] == "account" {
				accountIcon = item
			}
		}
		if accountIcon == nil || accountIcon["hasLocal"] != true || accountIcon["previewUrl"] != "/api/admin/center/icons/account/preview" {
			t.Fatalf("account icon list entry = %+v", accountIcon)
		}
		// Existing center icon entries remain listed.
		foundChat := false
		for _, raw := range payload["items"].([]any) {
			item := raw.(map[string]any)
			if item["key"] == "chat" && item["inCenter"] == true {
				foundChat = true
			}
		}
		if !foundChat {
			t.Fatalf("chat missing from icon library: %+v", payload["items"])
		}
	})

	t.Run("publish icon writes seven-size ladder and merges icon index", func(t *testing.T) {
		// Pre-seed a CI-generated icons/index.json to prove merge keeps it.
		if err := os.MkdirAll(publishRoot+"/icons", 0o755); err != nil {
			t.Fatal(err)
		}
		seed := `{"version":1,"sizes":[16,32,64,128,256,512,1024],"apps":{"chat":{"name":"Chat","sha256":"` + strings.Repeat("c", 64) + `","masterSha256":"` + strings.Repeat("d", 64) + `","sizes":[16,32,64,128,256,512,1024]}}}`
		if err := os.WriteFile(publishRoot+"/icons/index.json", []byte(seed), 0o644); err != nil {
			t.Fatal(err)
		}
		res := env.do(t, http.MethodPost, "/api/admin/center/icons/account/publish", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		payload := centerJSON(t, res)
		if payload["ok"] != true || payload["key"] != "account" || payload["bytes"].(float64) <= 0 {
			t.Fatalf("payload = %+v", payload)
		}
		waitForAudit(t, pool, adminID, "center.icon.publish", 1)

		for _, size := range center.Sizes {
			namePath := fmt.Sprintf("%s/icons/account/%d.png", publishRoot, size)
			hashPath := fmt.Sprintf("%s/icons/%s/%d.png", publishRoot, accountIconSha, size)
			nameBytes, err := os.ReadFile(namePath)
			if err != nil {
				t.Fatalf("name route %d: %v", size, err)
			}
			hashBytes, err := os.ReadFile(hashPath)
			if err != nil {
				t.Fatalf("hash route %d: %v", size, err)
			}
			if !bytes.Equal(nameBytes, hashBytes) {
				t.Fatalf("size %d name/hash bytes differ", size)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(nameBytes))
			if err != nil || cfg.Width != size || cfg.Height != size {
				t.Fatalf("size %d invalid: %v %+v", size, err, cfg)
			}
		}
		var index center.IconIndex
		raw, err := os.ReadFile(publishRoot + "/icons/index.json")
		if err != nil {
			t.Fatalf("read icons index: %v", err)
		}
		if err := json.Unmarshal(raw, &index); err != nil {
			t.Fatalf("decode icons index: %v", err)
		}
		if _, ok := index.Apps["chat"]; !ok {
			t.Fatal("existing chat entry dropped from icons/index.json")
		}
		account, ok := index.Apps["account"]
		if !ok || account.Sha256 != accountIconSha || len(account.Sizes) != 7 || account.Name != "FDE2E 账号" {
			t.Fatalf("account icon index = %+v", account)
		}

		// Icon list now reports the icon as published.
		res = env.do(t, http.MethodGet, "/api/admin/center/icons", "", nil)
		payload = centerJSON(t, res)
		for _, raw := range payload["items"].([]any) {
			item := raw.(map[string]any)
			if item["key"] == "account" && item["publishState"] != "published" {
				t.Fatalf("account icon publishState = %v, want published", item["publishState"])
			}
		}
	})

	t.Run("publish icon without local icon row returns 404", func(t *testing.T) {
		res := env.do(t, http.MethodPost, "/api/admin/center/icons/nope-not-registered/publish", "", nil)
		if res.status != http.StatusNotFound {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
	})

	t.Run("unconfigured publish dir returns typed 503", func(t *testing.T) {
		readOnly := centerEnv(fc.URL, "")
		loginOK(t, readOnly, seededAdminUsername, adminPassword)
		res := readOnly.do(t, http.MethodPost, "/api/admin/center/apps/account/publish", "", nil)
		if res.status != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		if code := centerJSON(t, res)["code"]; code != "E_CENTER_PUBLISH_UNCONFIGURED" {
			t.Fatalf("code = %v", code)
		}
		res = readOnly.do(t, http.MethodPost, "/api/admin/center/icons/account/publish", "", nil)
		if res.status != http.StatusServiceUnavailable || centerJSON(t, res)["code"] != "E_CENTER_PUBLISH_UNCONFIGURED" {
			t.Fatalf("icon publish = %d %s", res.status, res.body)
		}
	})

	t.Run("unconfigured center origin returns typed 503", func(t *testing.T) {
		noOrigin := centerEnv("", publishRoot)
		loginOK(t, noOrigin, seededAdminUsername, adminPassword)
		res := noOrigin.do(t, http.MethodGet, "/api/admin/center/apps", "", nil)
		if res.status != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		if code := centerJSON(t, res)["code"]; code != "E_APP_NOT_CONFIGURED" {
			t.Fatalf("code = %v", code)
		}
	})

	t.Run("unconfigured center session is still admin gated", func(t *testing.T) {
		nonAdmin := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.CenterOrigin = "" })
		loginOK(t, nonAdmin, seededUserUsername, userPassword)
		res := nonAdmin.do(t, http.MethodGet, "/api/admin/center/icons", "", nil)
		if res.status != http.StatusForbidden {
			t.Fatalf("non-admin status = %d", res.status)
		}
	})
}
