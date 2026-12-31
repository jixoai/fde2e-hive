package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gen2brain/webp"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/avatar"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// avatarRaw sends a raw binary request with the env's browser cookie jar.
func avatarRaw(t *testing.T, env *testEnv, method, path string, body []byte, headers map[string]string) httpResult {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, env.server.URL+path, reader)
	if err != nil {
		t.Fatalf("build raw request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "image/webp")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := env.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read raw response: %v", err)
	}
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}
}

// avatarPNG encodes an opaque gradient square PNG of side x side pixels.
func avatarPNG(t *testing.T, side int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 255) / max(1, side-1)),
				G: uint8((y * 255) / max(1, side-1)),
				B: 96,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if buf.Len() > avatar.MaxBytes {
		t.Fatalf("test png %dx%d is %d bytes (> 50 KiB)", side, side, buf.Len())
	}
	return buf.Bytes()
}

// avatarMsg returns the readable message or error code of a JSON response.
func avatarCode(t *testing.T, body []byte) string {
	t.Helper()
	var out struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode error body %q: %v", string(body), err)
	}
	return out.Code
}

// avatarMeAccount fetches /api/auth/me and returns its account object.
func avatarMeAccount(t *testing.T, env *testEnv) map[string]any {
	t.Helper()
	res := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("/me status = %d, body %s", res.status, res.body)
	}
	return objectField(t, decode(t, res.body), "account")
}

// avatarRow reads the stored avatar row for an account.
type avatarStored struct {
	Image64      []byte
	Image128     []byte
	Image256     []byte
	Width        int
	Height       int
	SourceFormat string
	Bytes        int
}

func avatarReadRow(t *testing.T, pool *pgxpool.Pool, accountID string) (avatarStored, bool) {
	t.Helper()
	var row avatarStored
	err := pool.QueryRow(context.Background(), `
		SELECT image_64, image_128, image_256, width, height, source_format, bytes
		FROM account_avatars WHERE account_id = $1::uuid`, accountID).
		Scan(&row.Image64, &row.Image128, &row.Image256, &row.Width, &row.Height, &row.SourceFormat, &row.Bytes)
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return avatarStored{}, false
		}
		t.Fatalf("read account_avatars row: %v", err)
	}
	return row, true
}

func avatarWebPDims(t *testing.T, data []byte) (int, int) {
	t.Helper()
	cfg, err := webp.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("webp decode config: %v", err)
	}
	return cfg.Width, cfg.Height
}

// avatarSeedAccount seeds an external human account and logs it in on the
// accounts session.
func avatarSeedAccount(t *testing.T, env *testEnv, pool *pgxpool.Pool, password string) (string, string) {
	t.Helper()
	username := "av" + randomSuffix(t)
	id := seedAccount(t, pool, accountSeed{Username: username, Password: password, Realm: "external"})
	return id, username
}

// ---------------------------------------------------------------------------
// upload / me / read flow
// ---------------------------------------------------------------------------

func TestAvatarUploadMeAndReadFlow(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	password := "avatar password 123"
	accountID, username := avatarSeedAccount(t, env, pool, password)
	loginAccountsSession(t, env, username, password)

	input := avatarPNG(t, 200)
	put := avatarRaw(t, env, http.MethodPut, "/api/me/avatar", input, nil)
	body := assertStatus(t, put, http.StatusOK)
	if body["ok"] != true {
		t.Errorf("PUT body ok = %v, want true (%s)", body["ok"], put.body)
	}
	wantURL := "/api/avatars/" + accountID
	if got := stringField(t, body, "avatarUrl"); got != wantURL {
		t.Errorf("PUT avatarUrl = %q, want %q", got, wantURL)
	}
	updatedRaw, ok := body["avatarUpdatedAt"].(string)
	if !ok {
		t.Fatalf("PUT avatarUpdatedAt = %v (%T), want RFC3339 string", body["avatarUpdatedAt"], body["avatarUpdatedAt"])
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, updatedRaw)
	if err != nil {
		t.Fatalf("PUT avatarUpdatedAt %q not RFC3339: %v", updatedRaw, err)
	}
	if put.header.Get("Cache-Control") != "no-store" {
		t.Errorf("PUT Cache-Control = %q, want no-store", put.header.Get("Cache-Control"))
	}

	// Stored row holds three WebP variants with the expected geometry + source metadata.
	stored, found := avatarReadRow(t, pool, accountID)
	if !found {
		t.Fatal("account_avatars row missing after successful PUT")
	}
	if stored.Width != 200 || stored.Height != 200 {
		t.Errorf("stored source dims = %dx%d, want 200x200", stored.Width, stored.Height)
	}
	if stored.SourceFormat != "png" {
		t.Errorf("stored source_format = %q, want png", stored.SourceFormat)
	}
	if stored.Bytes != len(stored.Image256) || stored.Bytes > avatar.MaxBytes {
		t.Errorf("stored bytes = %d, len(image_256) = %d, want equal and <= %d", stored.Bytes, len(stored.Image256), avatar.MaxBytes)
	}
	for name, tc := range map[string]struct {
		data []byte
		dim  int
	}{
		"64":  {stored.Image64, 64},
		"128": {stored.Image128, 128},
		"256": {stored.Image256, 256},
	} {
		w, h := avatarWebPDims(t, tc.data)
		if w != tc.dim || h != tc.dim {
			t.Errorf("stored image_%s = %dx%d, want %dx%d", name, w, h, tc.dim, tc.dim)
		}
	}

	// /api/auth/me reflects the avatar and keeps passwordUpdatedAt working.
	account := avatarMeAccount(t, env)
	if got, _ := account["avatarUrl"].(string); got != wantURL {
		t.Errorf("/me avatarUrl = %v, want %q", account["avatarUrl"], wantURL)
	}
	meUpdatedRaw, ok := account["avatarUpdatedAt"].(string)
	if !ok {
		t.Fatalf("/me avatarUpdatedAt = %v (%T), want RFC3339 string", account["avatarUpdatedAt"], account["avatarUpdatedAt"])
	}
	meUpdatedAt, err := time.Parse(time.RFC3339Nano, meUpdatedRaw)
	if err != nil {
		t.Fatalf("/me avatarUpdatedAt %q not RFC3339: %v", meUpdatedRaw, err)
	}
	if !meUpdatedAt.Equal(updatedAt) && meUpdatedAt.Sub(updatedAt).Abs() > time.Millisecond {
		t.Errorf("/me avatarUpdatedAt = %v, PUT returned %v", meUpdatedAt, updatedAt)
	}
	if raw, present := account["passwordUpdatedAt"]; !present || raw == nil {
		t.Errorf("/me passwordUpdatedAt = %v (present %v), want non-null RFC3339", raw, present)
	}

	// GET /256: image/webp + cache/security headers + bytes equal image_256.
	get256 := env.do(t, http.MethodGet, wantURL+"/256", "", nil)
	if get256.status != http.StatusOK {
		t.Fatalf("GET /256 status = %d, body %s", get256.status, get256.body)
	}
	if ct := get256.header.Get("Content-Type"); ct != "image/webp" {
		t.Errorf("GET /256 Content-Type = %q, want image/webp", ct)
	}
	if cc := get256.header.Get("Cache-Control"); cc != "private, max-age=300" {
		t.Errorf("GET /256 Cache-Control = %q, want private, max-age=300", cc)
	}
	if nosniff := get256.header.Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Errorf("GET /256 X-Content-Type-Options = %q, want nosniff", nosniff)
	}
	etag := get256.header.Get("ETag")
	if etag == "" {
		t.Fatal("GET /256 ETag missing")
	}
	if !bytes.Equal(get256.body, stored.Image256) {
		t.Errorf("GET /256 bytes differ from stored image_256 (got %d, stored %d)", len(get256.body), len(stored.Image256))
	}

	// If-None-Match replay returns 304 with no body.
	get304 := env.do(t, http.MethodGet, wantURL+"/256", "", map[string]string{"If-None-Match": etag})
	if get304.status != http.StatusNotModified {
		t.Fatalf("GET /256 with If-None-Match status = %d, want 304 (body %s)", get304.status, get304.body)
	}
	if len(get304.body) != 0 {
		t.Errorf("304 body = %d bytes, want empty", len(get304.body))
	}
	if get304.header.Get("ETag") != etag {
		t.Errorf("304 ETag = %q, want %q", get304.header.Get("ETag"), etag)
	}

	// /128 and /64 are served as WebP too with the expected dimensions.
	for _, size := range []string{"128", "64"} {
		res := env.do(t, http.MethodGet, wantURL+"/"+size, "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("GET /%s status = %d, body %s", size, res.status, res.body)
		}
		if ct := res.header.Get("Content-Type"); ct != "image/webp" {
			t.Errorf("GET /%s Content-Type = %q, want image/webp", size, ct)
		}
		wantDim := 128
		if size == "64" {
			wantDim = 64
		}
		w, h := avatarWebPDims(t, res.body)
		if w != wantDim || h != wantDim {
			t.Errorf("GET /%s dims = %dx%d, want %dx%d", size, w, h, wantDim, wantDim)
		}
	}

	// Audit row: avatar.update with the source metadata (no credentials).
	var metaRaw []byte
	var summary string
	if err := pool.QueryRow(context.Background(), `
		SELECT summary, meta FROM audit_events
		WHERE event_type = 'avatar.update' AND account_id = $1::uuid AND target_id = $1::text
		ORDER BY created_at DESC LIMIT 1`, accountID).Scan(&summary, &metaRaw); err != nil {
		t.Fatalf("load avatar.update audit row: %v", err)
	}
	if summary != "更新头像" {
		t.Errorf("audit summary = %q, want 更新头像", summary)
	}
	var meta map[string]any
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		t.Fatalf("decode audit meta: %v", err)
	}
	if meta["sourceFormat"] != "png" {
		t.Errorf("audit meta sourceFormat = %v, want png", meta["sourceFormat"])
	}
	if meta["width"] != float64(200) || meta["height"] != float64(200) {
		t.Errorf("audit meta width/height = %v/%v, want 200/200", meta["width"], meta["height"])
	}
	if meta["bytes"] != float64(len(stored.Image256)) {
		t.Errorf("audit meta bytes = %v, want %d", meta["bytes"], len(stored.Image256))
	}

	// The read-side allowlist keeps these facts visible; that is unit-tested in
	// audit_allowlist_test.go (the external realm cannot call /api/audit itself).
}

func TestAvatarReadNotFoundAndAuthorization(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	password := "avatar read password 123"
	accountID, username := avatarSeedAccount(t, env, pool, password)
	loginAccountsSession(t, env, username, password)

	// No avatar yet: /me reports null for both avatar fields.
	account := avatarMeAccount(t, env)
	if raw, present := account["avatarUrl"]; !present || raw != nil {
		t.Errorf("/me avatarUrl = %v (present %v), want null", raw, present)
	}
	if raw, present := account["avatarUpdatedAt"]; !present || raw != nil {
		t.Errorf("/me avatarUpdatedAt = %v (present %v), want null", raw, present)
	}

	// No avatar set: 404.
	res := env.do(t, http.MethodGet, "/api/avatars/"+accountID+"/64", "", nil)
	if res.status != http.StatusNotFound {
		t.Fatalf("GET avatar for account without avatar status = %d, want 404 (body %s)", res.status, res.body)
	}
	assertErrorCode(t, decode(t, res.body), "E_NOT_FOUND")

	// Illegal size, illegal id and unknown uuid all collapse to the same 404.
	for _, path := range []string{
		"/api/avatars/" + accountID + "/32",
		"/api/avatars/" + accountID + "/abc",
		"/api/avatars/not-a-uuid/64",
		"/api/avatars/00000000-0000-4000-8000-000000000000/64",
	} {
		res := env.do(t, http.MethodGet, path, "", nil)
		if res.status != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404 (body %s)", path, res.status, res.body)
		} else {
			assertErrorCode(t, decode(t, res.body), "E_NOT_FOUND")
		}
	}

	// Anonymous request: 401.
	anon := env.doAnon(t, http.MethodGet, "/api/avatars/"+accountID+"/64", "", nil)
	if anon.status != http.StatusUnauthorized {
		t.Fatalf("anonymous GET avatar status = %d, want 401 (body %s)", anon.status, anon.body)
	}
	assertErrorCode(t, decode(t, anon.body), "E_UNAUTHENTICATED")

	// Anonymous PUT: 401 (fail-closed session middleware runs first).
	anonPut := env.doAnon(t, http.MethodPut, "/api/me/avatar", "", map[string]string{"Content-Type": "image/webp"})
	if anonPut.status != http.StatusUnauthorized {
		t.Fatalf("anonymous PUT avatar status = %d, want 401 (body %s)", anonPut.status, anonPut.body)
	}
}

func TestAvatarUploadValidation(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	password := "avatar validation 123"
	accountID, username := avatarSeedAccount(t, env, pool, password)
	loginAccountsSession(t, env, username, password)

	try := func(name string, body []byte, wantStatus int, wantCode string) {
		t.Helper()
		res := avatarRaw(t, env, http.MethodPut, "/api/me/avatar", body, nil)
		if res.status != wantStatus {
			t.Errorf("%s: status = %d, want %d (body %s)", name, res.status, wantStatus, res.body)
			return
		}
		if got := avatarCode(t, res.body); got != wantCode {
			t.Errorf("%s: code = %q, want %q (body %s)", name, got, wantCode, res.body)
		}
	}

	// 51201 bytes (one over the 50 KiB hard limit) -> 413 E_AVATAR_TOO_LARGE, no row.
	tooBig := bytes.Repeat([]byte{0xAB}, avatar.MaxBytes+1)
	try("oversized", tooBig, http.StatusRequestEntityTooLarge, "E_AVATAR_TOO_LARGE")
	if n := countRows(t, pool, `SELECT count(*) FROM account_avatars WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Fatalf("account_avatars rows after 413 = %d, want 0", n)
	}

	// 300x300 PNG under 50 KiB -> 400 E_VALIDATION (dimensions), no row.
	try("oversized dims", avatarPNG(t, 300), http.StatusBadRequest, "E_VALIDATION")
	if n := countRows(t, pool, `SELECT count(*) FROM account_avatars WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Fatalf("account_avatars rows after 300x300 = %d, want 0", n)
	}

	// Text bytes and empty body -> 400 E_VALIDATION.
	try("text", []byte("hello"), http.StatusBadRequest, "E_VALIDATION")
	try("empty", nil, http.StatusBadRequest, "E_VALIDATION")

	// Corrupt image claiming valid header -> 400.
	corrupt := append(avatarPNG(t, 32)[:24], []byte("garbage-garbage-garbage")...)
	try("corrupt", corrupt, http.StatusBadRequest, "E_VALIDATION")
	if n := countRows(t, pool, `SELECT count(*) FROM account_avatars WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Fatalf("account_avatars rows after invalid uploads = %d, want 0", n)
	}
	// None of the failed uploads may append an avatar.update audit fact (P2-2).
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'avatar.update' AND account_id = $1::uuid`, accountID); n != 0 {
		t.Fatalf("avatar.update audit rows after failed uploads = %d, want 0", n)
	}

	// Establish a valid avatar, then prove failed uploads leave it untouched.
	valid := avatarRaw(t, env, http.MethodPut, "/api/me/avatar", avatarPNG(t, 128), nil)
	assertStatus(t, valid, http.StatusOK)
	storedBefore, found := avatarReadRow(t, pool, accountID)
	if !found {
		t.Fatal("avatar row missing after valid upload")
	}

	try("oversized keeps old avatar", tooBig, http.StatusRequestEntityTooLarge, "E_AVATAR_TOO_LARGE")
	try("oversized dims keeps old avatar", avatarPNG(t, 300), http.StatusBadRequest, "E_VALIDATION")
	try("text keeps old avatar", []byte("hello"), http.StatusBadRequest, "E_VALIDATION")

	storedAfter, found := avatarReadRow(t, pool, accountID)
	if !found {
		t.Fatal("avatar row disappeared after failed uploads")
	}
	if !bytes.Equal(storedBefore.Image256, storedAfter.Image256) {
		t.Error("failed uploads overwrote the existing avatar image_256")
	}
	if storedAfter.Width != 128 || storedAfter.Height != 128 {
		t.Errorf("source dims after failed uploads = %dx%d, want 128x128", storedAfter.Width, storedAfter.Height)
	}
	// A failed replacement must not append another avatar.update audit row.
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'avatar.update' AND account_id = $1::uuid`, accountID); n != 1 {
		t.Errorf("avatar.update audit rows after failed replacements = %d, want 1", n)
	}
}

func TestAvatarDeleteIdempotent(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	password := "avatar delete 123"
	accountID, username := avatarSeedAccount(t, env, pool, password)
	loginAccountsSession(t, env, username, password)

	put := avatarRaw(t, env, http.MethodPut, "/api/me/avatar", avatarPNG(t, 96), nil)
	assertStatus(t, put, http.StatusOK)
	base := "/api/avatars/" + accountID
	if res := env.do(t, http.MethodGet, base+"/64", "", nil); res.status != http.StatusOK {
		t.Fatalf("GET before delete status = %d, want 200", res.status)
	}

	for i := 0; i < 2; i++ {
		del := env.do(t, http.MethodDelete, "/api/me/avatar", "", nil)
		if del.status != http.StatusOK {
			t.Fatalf("DELETE #%d status = %d, want 200 (body %s)", i+1, del.status, del.body)
		}
		body := decode(t, del.body)
		if body["ok"] != true {
			t.Errorf("DELETE #%d ok = %v, want true", i+1, body["ok"])
		}
		if raw, present := body["avatarUrl"]; !present || raw != nil {
			t.Errorf("DELETE #%d avatarUrl = %v (present %v), want null", i+1, raw, present)
		}
		if raw, present := body["avatarUpdatedAt"]; !present || raw != nil {
			t.Errorf("DELETE #%d avatarUpdatedAt = %v (present %v), want null", i+1, raw, present)
		}
	}

	// /me back to null; GET now 404.
	account := avatarMeAccount(t, env)
	if raw := account["avatarUrl"]; raw != nil {
		t.Errorf("/me avatarUrl after delete = %v, want null", raw)
	}
	if raw := account["avatarUpdatedAt"]; raw != nil {
		t.Errorf("/me avatarUpdatedAt after delete = %v, want null", raw)
	}
	if res := env.do(t, http.MethodGet, base+"/64", "", nil); res.status != http.StatusNotFound {
		t.Errorf("GET after delete status = %d, want 404 (body %s)", res.status, res.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM account_avatars WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("account_avatars rows after delete = %d, want 0", n)
	}

	// Both DELETE calls wrote avatar.remove audit rows.
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'avatar.remove' AND account_id = $1::uuid`, accountID); n != 2 {
		t.Errorf("avatar.remove audit rows = %d, want 2", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type = 'avatar.update' AND account_id = $1::uuid`, accountID); n != 1 {
		t.Errorf("avatar.update audit rows = %d, want 1", n)
	}
}

func TestAvatarMachineCredentialForbidden(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	password := "avatar pat 123"
	accountID, _ := avatarSeedAccount(t, env, pool, password)

	patToken := "hvt_pat_" + randomSuffix(t)
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes)
		VALUES ($1::uuid, 'avatar test', $2, $3, ARRAY['tokens:read'])`,
		accountID, "hvt_pat_"+randomSuffix(t)[:6], session.HashToken(patToken)); err != nil {
		t.Fatalf("insert api token: %v", err)
	}

	put := doBearerHeaders(t, env, http.MethodPut, "/api/me/avatar", "not-an-image", patToken,
		map[string]string{"Content-Type": "image/webp"})
	if put.status != http.StatusForbidden {
		t.Errorf("PAT PUT status = %d, want 403 (body %s)", put.status, put.body)
	} else {
		assertErrorCode(t, decode(t, put.body), "E_FORBIDDEN")
	}
	del := doBearerHeaders(t, env, http.MethodDelete, "/api/me/avatar", "", patToken, nil)
	if del.status != http.StatusForbidden {
		t.Errorf("PAT DELETE status = %d, want 403 (body %s)", del.status, del.body)
	} else {
		assertErrorCode(t, decode(t, del.body), "E_FORBIDDEN")
	}
	get := doBearerHeaders(t, env, http.MethodGet, "/api/avatars/"+accountID+"/64", "", patToken, nil)
	if get.status != http.StatusForbidden {
		t.Errorf("PAT GET avatar status = %d, want 403 (body %s)", get.status, get.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM account_avatars WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("account_avatars rows after PAT attempts = %d, want 0", n)
	}
}

func TestAvatarUploadRateLimited(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	password := "avatar rate 123"
	_, username := avatarSeedAccount(t, env, pool, password)
	loginAccountsSession(t, env, username, password)

	// Burst is 10 per account: small invalid bodies do not get transcoded but
	// still consume the middleware budget. The 11th request must be 429 with
	// Retry-After.
	limited := false
	for i := 0; i < 12; i++ {
		res := avatarRaw(t, env, http.MethodPut, "/api/me/avatar", []byte("x"), nil)
		if res.status == http.StatusTooManyRequests {
			if got := avatarCode(t, res.body); got != "E_RATE_LIMITED" {
				t.Fatalf("429 code = %q, want E_RATE_LIMITED", got)
			}
			if res.header.Get("Retry-After") == "" {
				t.Errorf("429 response missing Retry-After header")
			}
			limited = true
			break
		}
		if res.status != http.StatusBadRequest {
			t.Fatalf("request #%d status = %d, want 400 or 429 (body %s)", i+1, res.status, res.body)
		}
	}
	if !limited {
		t.Fatal("avatar upload rate limit never triggered within 12 requests")
	}
}

// TestAvatarAcceptWebPInputAndConvertPNG proves a non-WebP body is transcoded
// and a WebP body is accepted unchanged in format (source_format recorded).
func TestAvatarAcceptWebPInputAndConvertPNG(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	password := "avatar formats 123"
	accountID, username := avatarSeedAccount(t, env, pool, password)
	loginAccountsSession(t, env, username, password)

	// WebP input (non-square 256x128) -> center cropped to 256x256, source_format=webp.
	img := image.NewNRGBA(image.Rect(0, 0, 256, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 256; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 30, G: 120, B: 200, A: 255})
		}
	}
	var wb bytes.Buffer
	if err := webp.Encode(&wb, img, webp.Options{Quality: 85, Method: 4}); err != nil {
		t.Fatalf("encode webp fixture: %v", err)
	}
	put := avatarRaw(t, env, http.MethodPut, "/api/me/avatar", wb.Bytes(), nil)
	assertStatus(t, put, http.StatusOK)
	stored, found := avatarReadRow(t, pool, accountID)
	if !found {
		t.Fatal("avatar row missing after WebP upload")
	}
	if stored.SourceFormat != "webp" {
		t.Errorf("source_format = %q, want webp", stored.SourceFormat)
	}
	if stored.Width != 256 || stored.Height != 128 {
		t.Errorf("source dims = %dx%d, want 256x128", stored.Width, stored.Height)
	}
	if w, h := avatarWebPDims(t, stored.Image256); w != 256 || h != 256 {
		t.Errorf("image_256 = %dx%d, want 256x256 (center crop + upscale)", w, h)
	}

	// PNG input then replaces it; source_format flips to png.
	put2 := avatarRaw(t, env, http.MethodPut, "/api/me/avatar", avatarPNG(t, 64), nil)
	assertStatus(t, put2, http.StatusOK)
	stored, _ = avatarReadRow(t, pool, accountID)
	if stored.SourceFormat != "png" {
		t.Errorf("source_format after PNG upload = %q, want png", stored.SourceFormat)
	}
	if stored.Width != 64 || stored.Height != 64 {
		t.Errorf("source dims after PNG upload = %dx%d, want 64x64", stored.Width, stored.Height)
	}
}

// TestAvatarUploadReplacesAtomically proves a second upload upserts the single
// account_avatars row (three variants replaced) and appends one audit fact.
func TestAvatarUploadReplacesAtomically(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	password := "avatar atomic 123"
	accountID, username := avatarSeedAccount(t, env, pool, password)
	loginAccountsSession(t, env, username, password)

	assertStatus(t, avatarRaw(t, env, http.MethodPut, "/api/me/avatar", avatarPNG(t, 80), nil), http.StatusOK)
	first, _ := avatarReadRow(t, pool, accountID)

	// A second valid upload replaces all three variants and advances updated_at.
	time.Sleep(2 * time.Millisecond)
	assertStatus(t, avatarRaw(t, env, http.MethodPut, "/api/me/avatar", avatarPNG(t, 120), nil), http.StatusOK)
	second, _ := avatarReadRow(t, pool, accountID)
	if second.Width != 120 || second.Height != 120 {
		t.Errorf("replaced row dims = %dx%d, want 120x120", second.Width, second.Height)
	}
	if bytes.Equal(first.Image256, second.Image256) {
		t.Error("second upload did not replace image_256")
	}
	var count int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM account_avatars WHERE account_id = $1::uuid`, accountID).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != 1 {
		t.Errorf("account_avatars rows = %d, want 1 (upsert, not append)", count)
	}
	var updates int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE event_type = 'avatar.update' AND account_id = $1::uuid`, accountID).Scan(&updates); err != nil {
		t.Fatalf("count audit rows: %v", err)
	}
	if updates != 2 {
		t.Errorf("avatar.update audit rows = %d, want 2", updates)
	}
	if second.SourceFormat != "png" {
		t.Errorf("source_format = %q, want png", second.SourceFormat)
	}
}

// TestAvatarMustChangePasswordGate proves the first-login forced password
// change gate covers PUT /api/me/avatar (not in the allowlist): the avatar
// cannot be uploaded before the initial password is rotated.
func TestAvatarMustChangePasswordGate(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	password := "avatar gate password 123"
	username := "avg" + randomSuffix(t)
	seedAccount(t, pool, accountSeed{
		Username:           username,
		Password:           password,
		Realm:              "external",
		MustChangePassword: true,
	})
	loginAccountsSession(t, env, username, password)

	put := avatarRaw(t, env, http.MethodPut, "/api/me/avatar", avatarPNG(t, 64), nil)
	if put.status != http.StatusForbidden {
		t.Fatalf("PUT before password change status = %d, want 403 (body %s)", put.status, put.body)
	}
	assertErrorCode(t, decode(t, put.body), "E_PASSWORD_CHANGE_REQUIRED")
}

// TestAvatarReadableByHiveAudience proves GET /api/avatars/{id}/{size} accepts
// both session audiences: an accounts session uploads; a hive-audience admin
// session can read the same avatar.
// TestAvatarWriteForbiddenForHiveAudience proves PUT/DELETE /api/me/avatar are
// accounts-only: a hive-audience admin session is rejected by the accounts
// audience gate (403 E_FORBIDDEN) before touching the avatar row, while
// GET /api/avatars/{id}/{size} remains dual-audience.
func TestAvatarWriteForbiddenForHiveAudience(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	password := "avatar audience write 123"
	accountID, username := avatarSeedAccount(t, env, pool, password)
	loginAccountsSession(t, env, username, password)

	adminName := "avhw" + randomSuffix(t)
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: password, Realm: "internal"})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")

	put := avatarRaw(t, adminEnv, http.MethodPut, "/api/me/avatar", avatarPNG(t, 64), nil)
	if put.status != http.StatusForbidden {
		t.Fatalf("hive-audience PUT avatar status = %d, want 403 (body %s)", put.status, put.body)
	}
	assertErrorCode(t, decode(t, put.body), "E_FORBIDDEN")
	del := adminEnv.do(t, http.MethodDelete, "/api/me/avatar", "", nil)
	if del.status != http.StatusForbidden {
		t.Fatalf("hive-audience DELETE avatar status = %d, want 403 (body %s)", del.status, del.body)
	}
	assertErrorCode(t, decode(t, del.body), "E_FORBIDDEN")
	if n := countRows(t, pool, `SELECT count(*) FROM account_avatars WHERE account_id = $1::uuid`, accountID); n != 0 {
		t.Errorf("account_avatars rows after hive-audience writes = %d, want 0", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type IN ('avatar.update','avatar.remove')`, accountID); n != 0 {
		t.Errorf("avatar audit rows after hive-audience writes = %d, want 0", n)
	}
}

func TestAvatarReadableByHiveAudience(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	password := "avatar audience 123"
	accountID, username := avatarSeedAccount(t, env, pool, password)
	loginAccountsSession(t, env, username, password)
	assertStatus(t, avatarRaw(t, env, http.MethodPut, "/api/me/avatar", avatarPNG(t, 64), nil), http.StatusOK)

	// A separate hive-audience admin session (login + SSO exchange sets AudienceHive).
	adminName := "avha" + randomSuffix(t)
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: password, Realm: "internal"})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")

	res := adminEnv.do(t, http.MethodGet, "/api/avatars/"+accountID+"/64", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("hive-audience GET avatar status = %d, want 200 (body %s)", res.status, res.body)
	}
	if res.header.Get("Content-Type") != "image/webp" {
		t.Errorf("hive-audience GET Content-Type = %q, want image/webp", res.header.Get("Content-Type"))
	}
}
