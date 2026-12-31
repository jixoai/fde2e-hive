package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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
	// hits counts manifest/icons requests (atomic) and revision lets a test
	// change the upstream revision to observe cache refresh.
	manifestHits atomic.Int32
	iconsHits    atomic.Int32
	revision     atomic.Value // string
}

func newFakeCenter(t *testing.T) *fakeCenter {
	t.Helper()
	fc := &fakeCenter{}
	fc.revision.Store("rev-center-1")
	fc.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/manifest":
			fc.manifestHits.Add(1)
			if fc.manifestFail {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
			  "revision":"` + fc.revision.Load().(string) + `",
			  "generatedAt":"2026-12-20T06:39:44Z",
			  "marketplace":{"id":"official","name":"FDE2E 应用中心","website":"https://center.fde2e.com"},
			  "publishers":[{"id":"fde2e","name":"FDE2E（米薯科技）","verified":true}],
			  "apps":[
			    {"id":"center","name":"FDE2E Center","publisherId":"fde2e","kind":"app","category":"hub","keywords":["center","中心"],"summary":"安装、升级与管理 FDE2E 全家应用的本机软件中心。","description":"FDE2E Center 是驻留本机的软件中心。","icons":{"default":{"sha256":"` + strings.Repeat("1", 64) + `","sizes":[16,32,64,128,256,512,1024],"fmt":"png"}},"latestVersion":{"version":"0.1.17","releasedAt":"2026-11-03T03:18:46Z","status":"published"},"availability":"available"},
			    {"id":"browser","name":"FDE2E Browser","publisherId":"fde2e","kind":"app","category":"browser","keywords":["浏览器"],"summary":"面向人机协作的 AI 浏览器。","description":"AI 浏览器。","icons":{"default":{"sha256":"` + strings.Repeat("2", 64) + `","sizes":[16,32,64,128,256,512,1024],"fmt":"png"}},"latestVersion":{"version":"0.2.24","releasedAt":"2026-11-23T13:57:56Z","status":"published"},"availability":"available"}
			  ]
			}`))
		case "/icons/index.json":
			fc.iconsHits.Add(1)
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

func centerTestPNG16(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA64(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA64(x, y, color.NRGBA64{R: uint16(x * 37), G: uint16(y * 53), B: 0x8888, A: 0xffff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png16: %v", err)
	}
	return buf.Bytes()
}

func centerTestNoisePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	state := uint32(0x1234567)
	next := func() uint8 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		return uint8(state)
	}
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w; x++ {
			row[4*x] = next()
			row[4*x+1] = next()
			row[4*x+2] = next()
			row[4*x+3] = 0xff
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatalf("encode noise png: %v", err)
	}
	return buf.Bytes()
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
		// Every write/preview operation must be admin-gated too (removing
		// requireAdminConsole in any of them turns this red).
		nonAdminChecks := []struct {
			method string
			path   string
			body   string
			ct     string
		}{
			{http.MethodGet, "/api/admin/center/icons", "", ""},
			{http.MethodPut, "/api/admin/center/apps/account", `{"name":"n","summary":"s","description":"d","category":"hub","keywords":["k"]}`, ""},
			{http.MethodPost, "/api/admin/center/apps/account/publish", "", ""},
			{http.MethodPost, "/api/admin/center/icons/account", "\x89PNG\r\n\x1a\n", "image/png"},
			{http.MethodPost, "/api/admin/center/icons/account/publish", "", ""},
			{http.MethodGet, "/api/admin/center/icons/account/preview", "", ""},
		}
		for _, check := range nonAdminChecks {
			var r httpResult
			if check.ct == "" {
				r = nonAdmin.do(t, check.method, check.path, check.body, nil)
			} else {
				r = nonAdmin.doRaw(t, check.method, check.path, []byte(check.body), map[string]string{"Content-Type": check.ct})
			}
			if r.status != http.StatusForbidden {
				t.Fatalf("non-admin %s %s status = %d, body %s", check.method, check.path, r.status, r.body)
			}
		}
		// A self-service PAT (issued_via=self_service, even for an admin) must be
		// refused on upload by the middleware and the handler's requireAdminConsole.
		patToken := "hive_centerpat_" + randomSuffix(t)
		seedPATWithIssuedVia(t, pool, adminID, patToken, "{account:read}", "self_service")
		machineEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.CenterOrigin = fc.URL; cfg.CenterPublishDir = publishRoot })
		r := machineEnv.doRaw(t, http.MethodPost, "/api/admin/center/icons/account", centerTestPNG(t, 512, 512),
			map[string]string{"Content-Type": "image/png", "Authorization": "Bearer " + patToken})
		if r.status != http.StatusForbidden {
			t.Fatalf("self-service PAT upload status = %d, body %s", r.status, r.body)
		}
		r = machineEnv.do(t, http.MethodGet, "/api/admin/center/apps", "", map[string]string{"Authorization": "Bearer " + patToken})
		if r.status != http.StatusForbidden {
			t.Fatalf("self-service PAT list status = %d, body %s", r.status, r.body)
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
		// Fresh env: the 5s manifest/icons memo belongs to the first env.
		downEnv := centerEnv(fc.URL, publishRoot)
		loginOK(t, downEnv, seededAdminUsername, adminPassword)
		res := downEnv.do(t, http.MethodGet, "/api/admin/center/apps", "", nil)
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
			{"/api/admin/center/apps/account", `{"name":"n","summary":"s","description":"d","category":"hub","keywords":[]}`},
			{"/api/admin/center/apps/account", `{"name":"n","summary":"s","description":"d","category":"hub","keywords":["ok"],"publisherId":"other"}`},
			{"/api/admin/center/apps/account", `{"name":"n","summary":"s","description":"d","category":"hub","keywords":["ok","  "]}`},
			{"/api/admin/center/apps/account", `{"name":"n\u0000x","summary":"s","description":"d","category":"hub","keywords":["ok"]}`},
			{"/api/admin/center/apps/account", `{"name":"n","summary":"` + strings.Repeat("s", 41) + `","description":"d","category":"hub","keywords":["ok"]}`},
			{"/api/admin/center/apps/account", `{"name":"n","summary":"s","description":"` + strings.Repeat("d", 801) + `","category":"hub","keywords":["ok"]}`},
		}
		for i, tc := range cases {
			res := env.do(t, http.MethodPut, tc.path, tc.body, nil)
			if res.status != http.StatusBadRequest {
				t.Fatalf("case %d status = %d, body %s", i, res.status, res.body)
			}
			payload := centerJSON(t, res)
			if code := payload["code"]; code != "E_VALIDATION" {
				t.Fatalf("case %d code = %v", i, code)
			}
			if i == 3 {
				// Bad key path error must point at path.key, not body.key.
				loc := payload["technical"].(map[string]any)["details"].([]any)[0].(map[string]any)["location"]
				if loc != "path.key" {
					t.Fatalf("bad key location = %v, want path.key", loc)
				}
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
		body := `{"name":"FDE2E 账号","summary":"统一登录中心与用户端","description":"账号站描述已更新。","category":"hub","keywords":["账号"]}`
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
		// Content-Type must be exactly image/png (octet-stream rejected 400).
		res = env.doRaw(t, http.MethodPost, "/api/admin/center/icons/account", centerTestPNG(t, 512, 512), map[string]string{"Content-Type": "application/octet-stream"})
		if res.status != http.StatusBadRequest {
			t.Fatalf("octet-stream status = %d, body %s", res.status, res.body)
		}
		// Body >1 MiB (still <= 8 MiB) must not be rejected by huma's 1 MiB
		// default; a 1024px noise-ish PNG plus padding (~1.5 MiB) must reach
		// the handler's validation (400 for non-PNG payload, not 413/422).
		big := append(bytes.Repeat([]byte{0x41}, 1<<20), centerTestPNG(t, 512, 512)...)
		res = env.doRaw(t, http.MethodPost, "/api/admin/center/icons/account", big, map[string]string{"Content-Type": "image/png"})
		if res.status == http.StatusRequestEntityTooLarge || res.status == http.StatusUnprocessableEntity {
			t.Fatalf("1MiB+ body status = %d, body %s", res.status, res.body)
		}
		if res.status != http.StatusBadRequest {
			t.Fatalf("1MiB+ non-png body status = %d, body %s", res.status, res.body)
		}
		// Over 8 MiB: typed 413 E_CENTER_ICON_TOO_LARGE from the upload middleware.
		tooBig := bytes.Repeat([]byte{0x89}, 8*1024*1024+16)
		res = env.doRaw(t, http.MethodPost, "/api/admin/center/icons/account", tooBig, map[string]string{"Content-Type": "image/png"})
		if res.status != http.StatusRequestEntityTooLarge {
			t.Fatalf("8MiB+ status = %d, body %s", res.status, res.body)
		}
		if code := centerJSON(t, res)["code"]; code != "E_CENTER_ICON_TOO_LARGE" {
			t.Fatalf("8MiB+ code = %v", code)
		}
		// 16-bit PNG master: rejected before decode with a readable 400
		// (decode of 1536² RGBA64 alone is 18.9 MiB, over the 48 MiB budget).
		res = env.doRaw(t, http.MethodPost, "/api/admin/center/icons/account", centerTestPNG16(t, 1024, 1024), map[string]string{"Content-Type": "image/png"})
		if res.status != http.StatusBadRequest {
			t.Fatalf("16-bit status = %d, body %s", res.status, res.body)
		}
		payload16 := centerJSON(t, res)
		if payload16["code"] != "E_VALIDATION" || !strings.Contains(fmt.Sprint(payload16["message"]), "8-bit") {
			t.Fatalf("16-bit payload = %v", payload16)
		}
		// Non-interlaced 8-bit master of the same dimensions is accepted.
		res = env.doRaw(t, http.MethodPost, "/api/admin/center/icons/sixteen-ok", centerTestPNG(t, 1024, 1024), map[string]string{"Content-Type": "image/png"})
		if res.status != http.StatusOK {
			t.Fatalf("8-bit 1024 status = %d, body %s", res.status, res.body)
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
		if got := res.header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("preview nosniff = %q", got)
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

	t.Run("publish icon heals drifted hash inside the tx", func(t *testing.T) {
		// Corrupt the stored row hash to simulate a drifted derivation; publish
		// must re-derive, heal the row in the same tx, and write the audit.
		if _, err := pool.Exec(context.Background(),
			`UPDATE center_icons SET icon_sha256 = repeat('f', 64) WHERE key = 'account'`); err != nil {
			t.Fatalf("corrupt icon hash: %v", err)
		}
		res := env.do(t, http.MethodPost, "/api/admin/center/icons/account/publish", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("heal publish status = %d, body %s", res.status, res.body)
		}
		var healedSha, publishedSha string
		if err := pool.QueryRow(context.Background(),
			`SELECT icon_sha256, published_sha256 FROM center_icons WHERE key = 'account'`).Scan(&healedSha, &publishedSha); err != nil {
			t.Fatalf("read healed row: %v", err)
		}
		if healedSha == strings.Repeat("f", 64) || healedSha != publishedSha {
			t.Fatalf("row not healed/published: sha=%s pub=%s", healedSha, publishedSha)
		}
		var healedMeta int
		if err := pool.QueryRow(context.Background(),
			`SELECT count(*) FROM audit_events WHERE event_type = 'center.icon.publish' AND meta->>'healed' = 'true'`).Scan(&healedMeta); err != nil {
			t.Fatalf("read heal audit: %v", err)
		}
		if healedMeta == 0 {
			t.Fatal("heal publish did not record healed=true in audit meta")
		}
	})

	t.Run("publish icon over CI-generated key returns 409", func(t *testing.T) {
		// chat is a CI-generated entry in the fake center icons/index.json and
		// the seeded publish root icons/index.json (no namespace).
		master := centerTestPNG(t, 512, 512)
		res := env.doRaw(t, http.MethodPost, "/api/admin/center/icons/chat", master, map[string]string{"Content-Type": "image/png"})
		if res.status != http.StatusOK {
			t.Fatalf("upload chat status = %d, body %s", res.status, res.body)
		}
		before, err := os.ReadFile(publishRoot + "/icons/index.json")
		if err != nil {
			t.Fatalf("read index before: %v", err)
		}
		res = env.do(t, http.MethodPost, "/api/admin/center/icons/chat/publish", "", nil)
		if res.status != http.StatusConflict {
			t.Fatalf("publish chat status = %d, body %s", res.status, res.body)
		}
		if code := centerJSON(t, res)["code"]; code != "E_CENTER_ICON_OWNED_BY_CI" {
			t.Fatalf("code = %v", code)
		}
		after, err := os.ReadFile(publishRoot + "/icons/index.json")
		if err != nil {
			t.Fatalf("read index after: %v", err)
		}
		if !bytes.Equal(before, after) {
			t.Fatal("CI-owned index entry was modified by a refused publish")
		}
		if _, err := os.Stat(publishRoot + "/icons/chat/16.png"); err == nil {
			t.Fatal("name route files were written for a refused CI key")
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

// TestCenterIconGateAndRateLimit proves P1-1: the capacity-1 icon gate makes a
// concurrent second derivation answer 429 E_RATE_LIMITED with Retry-After, and
// the per-admin upload budget answers 429 E_RATE_LIMITED.
func TestCenterIconGateAndRateLimit(t *testing.T) {
	pool := centerTempDB(t)
	fc := newFakeCenter(t)
	adminPassword := "center gate admin password 123"
	adminID := seedAdminAccount(t, pool, "gadmin"+randomSuffix(t), adminPassword)
	var username string
	if err := pool.QueryRow(context.Background(), `SELECT username FROM accounts WHERE id = $1::text::uuid`, adminID).Scan(&username); err != nil {
		t.Fatalf("lookup admin username: %v", err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	hook := func(ctx context.Context) error {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.CenterOrigin = fc.URL
		cfg.CenterPublishDir = t.TempDir()
		cfg.CenterIconProcessHook = hook
		cfg.CenterIconGateTimeout = 50 * time.Millisecond
	})
	loginOK(t, env, username, adminPassword)
	master := centerTestPNG(t, 512, 512)

	// First upload acquires the gate and parks inside the hook.
	firstDone := make(chan httpResult, 1)
	go func() {
		firstDone <- env.doRaw(t, http.MethodPost, "/api/admin/center/icons/first", master, map[string]string{"Content-Type": "image/png"})
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first upload never reached the process hook")
	}

	// Second upload while the gate is held: 429 with Retry-After: 1.
	second := env.doRaw(t, http.MethodPost, "/api/admin/center/icons/second", master, map[string]string{"Content-Type": "image/png"})
	if second.status != http.StatusTooManyRequests {
		t.Fatalf("concurrent upload status = %d, body %s", second.status, second.body)
	}
	if code := centerJSON(t, second)["code"]; code != "E_RATE_LIMITED" {
		t.Fatalf("concurrent upload code = %v", code)
	}
	if got := second.header.Get("Retry-After"); got != "1" {
		t.Fatalf("concurrent upload Retry-After = %q, want 1", got)
	}
	close(release)
	first := <-firstDone
	if first.status != http.StatusOK {
		t.Fatalf("first upload status = %d, body %s", first.status, first.body)
	}

	// Per-admin upload rate limit (20/min, burst 10): keep uploading until the
	// budget is exhausted; the first refused upload must be 429 E_RATE_LIMITED
	// with a Retry-After header.
	var limited httpResult
	for i := 0; i < 20; i++ {
		res := env.doRaw(t, http.MethodPost, "/api/admin/center/icons/rate-"+string(rune('a'+i)), master, map[string]string{"Content-Type": "image/png"})
		if res.status == http.StatusTooManyRequests {
			limited = res
			break
		}
		if res.status != http.StatusOK {
			t.Fatalf("rate upload %d status = %d, body %s", i, res.status, res.body)
		}
	}
	if limited.status != http.StatusTooManyRequests {
		t.Fatal("upload budget never refused a request")
	}
	if code := centerJSON(t, limited)["code"]; code != "E_RATE_LIMITED" {
		t.Fatalf("rate-limited code = %v", code)
	}
	if got := limited.header.Get("Retry-After"); got == "" {
		t.Fatalf("rate-limited Retry-After missing")
	}
}

// TestCenterFetchCacheAndInvalidate pins the 5s manifest/icons memo:
//   - two list calls inside the TTL issue one manifest + one icons upstream
//     request (shared between the apps and icons tabs);
//   - a degraded read is never memoised (recovery is immediate);
//   - publishing invalidates the memo so the next read sees the new upstream
//     revision without waiting for the TTL.
func TestCenterFetchCacheAndInvalidate(t *testing.T) {
	pool := centerTempDB(t)
	fc := newFakeCenter(t)
	publishRoot := t.TempDir()
	adminPassword := "center cache admin password 123"
	adminID := seedAdminAccount(t, pool, "cacheadmin"+randomSuffix(t), adminPassword)
	var username string
	if err := pool.QueryRow(context.Background(), `SELECT username FROM accounts WHERE id = $1::text::uuid`, adminID).Scan(&username); err != nil {
		t.Fatalf("lookup admin username: %v", err)
	}
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.CenterOrigin = fc.URL
		cfg.CenterPublishDir = publishRoot
	})
	loginOK(t, env, username, adminPassword)

	// First read: one manifest + one icons call.
	if res := env.do(t, http.MethodGet, "/api/admin/center/apps", "", nil); res.status != http.StatusOK {
		t.Fatalf("apps status = %d, body %s", res.status, res.body)
	}
	if fc.manifestHits.Load() != 1 || fc.iconsHits.Load() != 1 {
		t.Fatalf("after first read hits manifest=%d icons=%d, want 1/1", fc.manifestHits.Load(), fc.iconsHits.Load())
	}
	// Second read (both endpoints) inside the 5s TTL: no new upstream calls.
	if res := env.do(t, http.MethodGet, "/api/admin/center/apps", "", nil); res.status != http.StatusOK {
		t.Fatalf("apps2 status = %d, body %s", res.status, res.body)
	}
	if res := env.do(t, http.MethodGet, "/api/admin/center/icons", "", nil); res.status != http.StatusOK {
		t.Fatalf("icons status = %d, body %s", res.status, res.body)
	}
	if fc.manifestHits.Load() != 1 || fc.iconsHits.Load() != 1 {
		t.Fatalf("within TTL hits manifest=%d icons=%d, want 1/1", fc.manifestHits.Load(), fc.iconsHits.Load())
	}

	// Publish invalidates: change the upstream revision, publish an app row,
	// and expect the next list to fetch again and see the new revision.
	fc.revision.Store("rev-center-2")
	if res := env.do(t, http.MethodPut, "/api/admin/center/apps/cache-app",
		`{"name":"Cache App","summary":"缓存测试","description":"缓存测试描述。","category":"hub","keywords":["cache"]}`, nil); res.status != http.StatusOK {
		t.Fatalf("put status = %d, body %s", res.status, res.body)
	}
	if res := env.do(t, http.MethodPost, "/api/admin/center/apps/cache-app/publish", "", nil); res.status != http.StatusOK {
		t.Fatalf("publish status = %d, body %s", res.status, res.body)
	}
	res := env.do(t, http.MethodGet, "/api/admin/center/apps", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("apps after publish status = %d, body %s", res.status, res.body)
	}
	if fc.manifestHits.Load() != 2 || fc.iconsHits.Load() != 2 {
		t.Fatalf("after publish hits manifest=%d icons=%d, want 2/2", fc.manifestHits.Load(), fc.iconsHits.Load())
	}
	if payload := centerJSON(t, res); payload["revision"] != "rev-center-2" {
		t.Fatalf("revision after invalidate = %v, want rev-center-2", payload["revision"])
	}

	// Degraded reads are not memoised: a failing upstream must be retried on
	// the very next request (even inside the 5s window).
	fc.manifestFail = true
	downEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.CenterOrigin = fc.URL; cfg.CenterPublishDir = publishRoot })
	loginOK(t, downEnv, username, adminPassword)
	if res := downEnv.do(t, http.MethodGet, "/api/admin/center/apps", "", nil); res.status != http.StatusOK {
		t.Fatalf("degraded status = %d, body %s", res.status, res.body)
	}
	before := fc.manifestHits.Load()
	fc.manifestFail = false
	res = downEnv.do(t, http.MethodGet, "/api/admin/center/apps", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("recovered status = %d, body %s", res.status, res.body)
	}
	if fc.manifestHits.Load() <= before {
		t.Fatal("degraded read was memoised; recovery after upstream heals requires a new fetch")
	}
	if payload := centerJSON(t, res); len(payload["degraded"].([]any)) != 0 {
		t.Fatalf("recovered degraded = %v, want empty", payload["degraded"])
	}
}

// TestCenterChunkedMasterRoundTrip exercises the >1MiB chunked master write
// (UpsertCenterIconMeta first chunk + AppendCenterIconMaster rest), chunked
// publish read (GetCenterIconMasterChunk) and derived-column-only heal on a
// standalone admin env (own rate-limiter budget), using a ~3 MiB noise master
// that spans at least three 1 MiB chunks.
func TestCenterChunkedMasterRoundTrip(t *testing.T) {
	pool := centerTempDB(t)
	fc := newFakeCenter(t)
	publishRoot := t.TempDir()
	adminPassword := "center chunk admin password 123"
	adminID := seedAdminAccount(t, pool, "chunkadmin"+randomSuffix(t), adminPassword)
	var adminUser string
	if err := pool.QueryRow(context.Background(), `SELECT username FROM accounts WHERE id = $1::text::uuid`, adminID).Scan(&adminUser); err != nil {
		t.Fatalf("lookup admin username: %v", err)
	}
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.CenterOrigin = fc.URL
		cfg.CenterPublishDir = publishRoot
	})
	loginOK(t, env, adminUser, adminPassword)

	// A ~2.5-3 MiB noise master spans at least three 1 MiB DB chunks
	// (UpsertCenterIconMeta first chunk + AppendCenterIconMaster rest).
	// This guards the chunked write/read/heal path: skipping a byte or a
	// middle chunk would change the stored sha256 and fail the round-trip.
	master := centerTestNoisePNG(t, 1024, 1024)
	if len(master) < 2<<20 {
		t.Fatalf("noise master only %d bytes; need >= 2 MiB to span >1 chunks", len(master))
	}
	wantSum := sha256.Sum256(master)
	res := env.doRaw(t, http.MethodPost, "/api/admin/center/icons/chunked-app", master, map[string]string{"Content-Type": "image/png"})
	if res.status != http.StatusOK {
		t.Fatalf("upload status = %d, body %s", res.status, res.body)
	}
	var storedMaster []byte
	var storedWidth, storedHeight int
	var masterSha, iconSha string
	if err := pool.QueryRow(context.Background(),
		`SELECT master_png, master_sha256, icon_sha256, width, height FROM center_icons WHERE key = 'chunked-app'`).
		Scan(&storedMaster, &masterSha, &iconSha, &storedWidth, &storedHeight); err != nil {
		t.Fatalf("read chunked row: %v", err)
	}
	if len(storedMaster) != len(master) {
		t.Fatalf("stored master len = %d, want %d", len(storedMaster), len(master))
	}
	if !bytes.Equal(storedMaster, master) {
		t.Fatal("stored master bytes differ from uploaded bytes (chunk append dropped/reordered bytes)")
	}
	gotSum := sha256.Sum256(storedMaster)
	if gotSum != wantSum || masterSha != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("stored master sha = %s, want %s", masterSha, hex.EncodeToString(wantSum[:]))
	}
	// Publish reads the master back in 1 MiB chunks and streams the ladder
	// to disk; the published hash must equal the upload hash.
	pubRes := env.do(t, http.MethodPost, "/api/admin/center/icons/chunked-app/publish", "", nil)
	if pubRes.status != http.StatusOK {
		t.Fatalf("publish status = %d, body %s", pubRes.status, pubRes.body)
	}
	var publishedSha sql.NullString
	if err := pool.QueryRow(context.Background(),
		`SELECT published_sha256 FROM center_icons WHERE key = 'chunked-app'`).Scan(&publishedSha); err != nil {
		t.Fatalf("read published hash: %v", err)
	}
	if !publishedSha.Valid || publishedSha.String != iconSha {
		t.Fatalf("published sha = %v, want %s", publishedSha, iconSha)
	}
	// Published indexed bytes round-trip: icons/index.json entry + files.
	idxRaw, err := os.ReadFile(filepath.Join(publishRoot, "icons", "index.json"))
	if err != nil {
		t.Fatalf("read icons index: %v", err)
	}
	var idx center.IconIndex
	if err := json.Unmarshal(idxRaw, &idx); err != nil {
		t.Fatalf("decode icons index: %v", err)
	}
	entry, ok := idx.Apps["chunked-app"]
	if !ok || entry.Sha256 != iconSha || entry.MasterSha256 != masterSha {
		t.Fatalf("index entry = %+v", entry)
	}
	for _, size := range center.Sizes {
		b, readErr := os.ReadFile(filepath.Join(publishRoot, "icons", "chunked-app", fmt.Sprintf("%d.png", size)))
		if readErr != nil || len(b) == 0 {
			t.Fatalf("published %d.png missing: %v", size, readErr)
		}
	}
	// Heal path with a >1 MiB master: corrupt the stored hash, publish
	// again, and confirm the SQL chunk-copy heal restores the row without
	// changing the master bytes.
	if _, err := pool.Exec(context.Background(),
		`UPDATE center_icons SET icon_sha256 = repeat('0', 64) WHERE key = 'chunked-app'`); err != nil {
		t.Fatalf("corrupt chunked hash: %v", err)
	}
	healRes := env.do(t, http.MethodPost, "/api/admin/center/icons/chunked-app/publish", "", nil)
	if healRes.status != http.StatusOK {
		t.Fatalf("heal status = %d, body %s", healRes.status, healRes.body)
	}
	var healedMaster []byte
	var healedSha string
	if err := pool.QueryRow(context.Background(),
		`SELECT master_png, icon_sha256 FROM center_icons WHERE key = 'chunked-app'`).Scan(&healedMaster, &healedSha); err != nil {
		t.Fatalf("read healed chunked row: %v", err)
	}
	if healedSha != iconSha {
		t.Fatalf("healed sha = %s, want %s", healedSha, iconSha)
	}
	if !bytes.Equal(healedMaster, master) {
		t.Fatal("healed master bytes differ after SQL chunk-copy heal")
	}

}
