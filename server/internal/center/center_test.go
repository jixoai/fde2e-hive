package center

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixturePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x % 256), G: uint8(y % 256), B: 64, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	return buf.Bytes()
}

func TestProcessIconProducesCanonicalLadder(t *testing.T) {
	raw := fixturePNG(t, 1024, 1024)
	gen, err := ProcessIcon(raw)
	if err != nil {
		t.Fatalf("ProcessIcon: %v", err)
	}
	if gen.Width != 1024 || gen.Height != 1024 {
		t.Fatalf("dimensions = %dx%d", gen.Width, gen.Height)
	}
	sum := sha256.Sum256(raw)
	if gen.MasterSha256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("masterSha256 mismatch")
	}
	if len(gen.Sizes) != len(Sizes) {
		t.Fatalf("sizes = %d, want %d", len(gen.Sizes), len(Sizes))
	}
	if len(gen.IconSha256) != 64 {
		t.Fatalf("icon sha256 = %q", gen.IconSha256)
	}
	for _, size := range Sizes {
		data := gen.Sizes[size]
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("size %d: decode config: %v", size, err)
		}
		if cfg.Width != size || cfg.Height != size {
			t.Fatalf("size %d: got %dx%d", size, cfg.Width, cfg.Height)
		}
	}
	// Determinism: processing the same master twice yields identical bytes and hash.
	again, err := ProcessIcon(raw)
	if err != nil {
		t.Fatalf("ProcessIcon again: %v", err)
	}
	if again.IconSha256 != gen.IconSha256 {
		t.Fatalf("icon hash not deterministic")
	}
	for _, size := range Sizes {
		if !bytes.Equal(again.Sizes[size], gen.Sizes[size]) {
			t.Fatalf("size %d not deterministic", size)
		}
	}
	// IconSet hash equals the helper's recomputation.
	if got := IconSetHash(gen.Sizes); got != gen.IconSha256 {
		t.Fatalf("IconSetHash = %s, gen = %s", got, gen.IconSha256)
	}
}

func TestProcessIconRejectsBadInputs(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want error
	}{
		{"empty", nil, ErrIconEmpty},
		{"not-png", []byte("hello world"), ErrIconNotPNG},
		{"too-small", fixturePNG(t, 256, 256), ErrIconDimensions},
		{"non-square", fixturePNG(t, 512, 1024), ErrIconDimensions},
	}
	for _, tc := range cases {
		if _, err := ProcessIcon(tc.raw); err != tc.want {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestValidatePublicInfo(t *testing.T) {
	ok := PublicInfo{Key: "account", Name: "FDE2E 账号", Summary: "统一登录中心与用户端", Description: "账号站是 FDE2E 的统一登录中心与用户端。", Category: "hub", Keywords: []string{" 账号 ", "登录"}}
	if err := ValidatePublicInfo(&ok); err != nil {
		t.Fatalf("valid info rejected: %v", err)
	}
	if ok.Kind != "app" || ok.PublisherID != "fde2e" {
		t.Fatalf("defaults = %q/%q", ok.Kind, ok.PublisherID)
	}
	if len(ok.Keywords) != 2 || ok.Keywords[0] != "账号" {
		t.Fatalf("keywords not trimmed: %v", ok.Keywords)
	}
	bad := []PublicInfo{
		{Key: "Bad_Key", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "bad-path/..", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "", Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: "", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "nope", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", Kind: "nope", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", PublisherID: "other", Keywords: []string{"k"}},
		// Empty keyword list rejected (catalog requires keywords array, but empty
		// list is meaningless for the storefront; whitespace entry is rejected).
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: nil},
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k", "  "}},
		// 17 keywords rejected.
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: make17()},
		// NUL byte rejected at validation (PostgreSQL text cannot store NUL).
		{Key: "account", Name: "x\x00", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k\x00"}},
		// summary > 40 and description > 800 rejected.
		{Key: "account", Name: "x", Summary: strings.Repeat("y", 41), Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: strings.Repeat("z", 801), Category: "hub", Keywords: []string{"k"}},
	}
	for i, info := range bad {
		if err := ValidatePublicInfo(&info); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, info)
		}
	}
	if err := ValidateAppKey("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("64-hex key must be rejected (collides with hash dir)")
	}
}

func make17() []string {
	out := make([]string, 17)
	for i := range out {
		out[i] = "k"
	}
	return out
}

func TestPublisherWritesAdditiveBundle(t *testing.T) {
	root := t.TempDir()
	// Seed an existing CI-generated icons/index.json with a catalog entry.
	if err := os.MkdirAll(filepath.Join(root, "icons"), 0o755); err != nil {
		t.Fatal(err)
	}
	existing := `{"version":1,"sizes":[16,32,64,128,256,512,1024],"apps":{"chat":{"name":"Chat","sha256":"` + repeat64("a") + `","masterSha256":"` + repeat64("b") + `","sizes":[16,32,64,128,256,512,1024]}}}`
	if err := os.WriteFile(filepath.Join(root, "icons", "index.json"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	pub := NewPublisher(root)
	if !pub.Configured() {
		t.Fatal("publisher should be configured")
	}
	doc := PublicAppDocument{Key: "account", Name: "FDE2E 账号", Summary: "统一登录中心与用户端", Description: "账号站。", Category: "hub", Kind: "app", PublisherID: "fde2e", Keywords: []string{"账号", "登录"}}
	appRes, err := pub.PublishApp(doc)
	if err != nil {
		t.Fatalf("PublishApp: %v", err)
	}
	if appRes.Path != "/api/v1/app-public/account.json" {
		t.Fatalf("app path = %q", appRes.Path)
	}
	raw, err := os.ReadFile(filepath.Join(root, "api", "v1", "app-public", "account.json"))
	if err != nil {
		t.Fatalf("read published app: %v", err)
	}
	var round PublicAppDocument
	if err := json.Unmarshal(raw, &round); err != nil || round.Key != "account" || round.Name != "FDE2E 账号" {
		t.Fatalf("published doc = %+v (%v)", round, err)
	}
	var index PublicAppIndex
	idxRaw, _ := os.ReadFile(filepath.Join(root, "api", "v1", "app-public", "index.json"))
	if err := json.Unmarshal(idxRaw, &index); err != nil || len(index.Apps) != 1 || index.Apps[0].Key != "account" {
		t.Fatalf("public index = %+v (%v)", index, err)
	}

	gen, err := ProcessIcon(fixturePNG(t, 512, 512))
	if err != nil {
		t.Fatalf("ProcessIcon: %v", err)
	}
	iconRes, err := pub.PublishIcon("account", "FDE2E 账号", gen)
	if err != nil {
		t.Fatalf("PublishIcon: %v", err)
	}
	if iconRes.Bytes == 0 {
		t.Fatal("icon bytes = 0")
	}
	for _, size := range Sizes {
		namePath := filepath.Join(root, "icons", "account", itoa(size)+".png")
		hashPath := filepath.Join(root, "icons", gen.IconSha256, itoa(size)+".png")
		nameBytes, err := os.ReadFile(namePath)
		if err != nil {
			t.Fatalf("name route %d: %v", size, err)
		}
		hashBytes, err := os.ReadFile(hashPath)
		if err != nil {
			t.Fatalf("hash route %d: %v", size, err)
		}
		if !bytes.Equal(nameBytes, hashBytes) || !bytes.Equal(nameBytes, gen.Sizes[size]) {
			t.Fatalf("size %d bytes mismatch", size)
		}
	}
	// icons/index.json keeps the existing chat entry and adds account.
	var iconIndex IconIndex
	idxRaw, _ = os.ReadFile(filepath.Join(root, "icons", "index.json"))
	if err := json.Unmarshal(idxRaw, &iconIndex); err != nil {
		t.Fatalf("decode icons index: %v", err)
	}
	if _, ok := iconIndex.Apps["chat"]; !ok {
		t.Fatal("existing chat entry dropped from icons/index.json")
	}
	acct, ok := iconIndex.Apps["account"]
	if !ok {
		t.Fatal("account entry missing from icons/index.json")
	}
	if acct.Sha256 != gen.IconSha256 || acct.MasterSha256 != gen.MasterSha256 || acct.Name != "FDE2E 账号" || len(acct.Sizes) != 7 {
		t.Fatalf("account index entry = %+v", acct)
	}
	if acct.Namespace != HiveIconHashNamespace {
		t.Fatalf("account namespace = %q, want %q", acct.Namespace, HiveIconHashNamespace)
	}
	if len(iconIndex.Sizes) != 7 {
		t.Fatalf("index sizes = %v", iconIndex.Sizes)
	}
	// A CI-generated key (chat, no namespace) must NOT be overwritten by Hive.
	if _, err := pub.PublishIcon("chat", "Chat", gen); !errors.Is(err, ErrIconOwnedByCI) {
		t.Fatalf("publish over CI key err = %v, want ErrIconOwnedByCI", err)
	}
	// CI entry untouched after refusal.
	idxRaw, _ = os.ReadFile(filepath.Join(root, "icons", "index.json"))
	if err := json.Unmarshal(idxRaw, &iconIndex); err != nil {
		t.Fatalf("decode icons index after refusal: %v", err)
	}
	if chat := iconIndex.Apps["chat"]; chat.Sha256 != repeat64("a") || chat.Namespace != "" {
		t.Fatalf("chat entry changed after refusal: %+v", chat)
	}
}

func TestPublisherFailClosedAndConcurrency(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "icons"), 0o755); err != nil {
		t.Fatal(err)
	}
	corrupt := "{not json"
	if err := os.WriteFile(filepath.Join(root, "icons", "index.json"), []byte(corrupt), 0o644); err != nil {
		t.Fatal(err)
	}
	pub := NewPublisher(root)
	gen, err := ProcessIcon(fixturePNG(t, 512, 512))
	if err != nil {
		t.Fatalf("ProcessIcon: %v", err)
	}
	if _, err := pub.PublishIcon("account", "FDE2E 账号", gen); err == nil || !errors.Is(err, ErrCorruptPublishState) {
		t.Fatalf("corrupt index err = %v, want ErrCorruptPublishState", err)
	}
	// Corrupt file must be left untouched (fail closed).
	raw, _ := os.ReadFile(filepath.Join(root, "icons", "index.json"))
	if string(raw) != corrupt {
		t.Fatalf("corrupt index was rewritten: %q", raw)
	}

	// Concurrency: parallel publishes for distinct keys must all land in index.
	root2 := t.TempDir()
	pub2 := NewPublisher(root2)
	type result struct {
		key string
		err error
	}
	results := make(chan result, 8)
	for i := 0; i < 8; i++ {
		key := "app-" + itoa(i)
		go func() {
			_, err := pub2.PublishIcon(key, "App "+key, gen)
			results <- result{key: key, err: err}
		}()
	}
	for i := 0; i < 8; i++ {
		r := <-results
		if r.err != nil {
			t.Fatalf("parallel publish %s: %v", r.key, r.err)
		}
	}
	var index IconIndex
	idxRaw, err := os.ReadFile(filepath.Join(root2, "icons", "index.json"))
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	if err := json.Unmarshal(idxRaw, &index); err != nil {
		t.Fatalf("decode index: %v", err)
	}
	if len(index.Apps) != 8 {
		t.Fatalf("parallel publish lost entries: %d, want 8", len(index.Apps))
	}
}

// TestPNGChunkFilterGoldenVector pins FilterPNGForHash: only IHDR/PLTE/IDAT/
// IEND are kept (ancillary iCCP/tEXt/eXIf chunks are dropped), so the hash
// input is stable across encoders that attach different metadata.
func TestPNGChunkFilterGoldenVector(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 0x10, G: 0x20, B: 0x30, A: 0xff})
	img.SetNRGBA(1, 0, color.NRGBA{R: 0x40, G: 0x50, B: 0x60, A: 0xff})
	img.SetNRGBA(0, 1, color.NRGBA{R: 0x70, G: 0x80, B: 0x90, A: 0xff})
	img.SetNRGBA(1, 1, color.NRGBA{R: 0xa0, G: 0xb0, B: 0xc0, A: 0x80})
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatalf("encode: %v", err)
	}
	raw := buf.Bytes()
	const wantRaw = "89504e470d0a1a0a0000000d494844520000000200000002080600000072b60d240000001f49444154789c001200edff04102030ff30303000046060600030303081030025210429d669854a0000000049454e44ae426082"
	if hex.EncodeToString(raw) != wantRaw {
		t.Fatalf("fixture PNG bytes changed; update golden vectors")
	}
	filtered := FilterPNGForHash(raw)
	const wantFilteredLen = 88
	const wantFilteredSha = "b049be39253e62e327142a12c13412302f02a67b3d4a69739040d39085ce41a4"
	if len(filtered) != wantFilteredLen {
		t.Fatalf("filtered len = %d, want %d", len(filtered), wantFilteredLen)
	}
	sum := sha256.Sum256(filtered)
	if hex.EncodeToString(sum[:]) != wantFilteredSha {
		t.Fatalf("filtered sha = %s, want %s", hex.EncodeToString(sum[:]), wantFilteredSha)
	}

	// Inserting an ancillary tEXt chunk must not change the hash input.
	textChunk := make([]byte, 0, 64)
	data := []byte("Comment\x00hello")
	textChunk = append(textChunk, 0, 0, 0, uint8(len(data)))
	textChunk = append(textChunk, 't', 'E', 'X', 't')
	textChunk = append(textChunk, data...)
	textChunk = append(textChunk, 0, 0, 0, 0) // placeholder CRC (filter drops the chunk anyway)
	withText := append([]byte{}, raw[:33]...)
	withText = append(withText, textChunk...)
	withText = append(withText, raw[33:]...)
	if !bytes.Equal(FilterPNGForHash(withText), filtered) {
		t.Fatal("ancillary tEXt chunk leaked into the hash input")
	}
}

func TestPublisherUnconfiguredAndBadRoot(t *testing.T) {
	pub := NewPublisher("")
	if pub.Configured() {
		t.Fatal("empty dir must be unconfigured")
	}
	if _, err := pub.PublishApp(PublicAppDocument{Key: "account"}); err != ErrPublishUnconfigured {
		t.Fatalf("err = %v, want ErrPublishUnconfigured", err)
	}
	missing := NewPublisher(filepath.Join(t.TempDir(), "does-not-exist"))
	if _, err := missing.PublishApp(PublicAppDocument{Key: "account"}); err == nil {
		t.Fatal("missing publish dir must fail")
	}
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	notDir := NewPublisher(file)
	if _, err := notDir.PublishApp(PublicAppDocument{Key: "account"}); err == nil {
		t.Fatal("non-directory publish root must fail")
	}
}

func TestClientFetchesManifestAndIcons(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/manifest", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != UserAgent {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"revision":"abc","generatedAt":"2026-12-20T06:39:44Z","apps":[{"id":"center","name":"FDE2E Center","publisherId":"fde2e","kind":"app","category":"hub","keywords":["center"],"summary":"s","description":"d","icons":{"default":{"sha256":"x","sizes":[16],"fmt":"png"}},"latestVersion":{"version":"0.1.17","releasedAt":"2026-11-03T03:18:46Z","status":"published"},"availability":"available"}]}`))
	})
	mux.HandleFunc("/icons/index.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":1,"sizes":[16,32,64,128,256,512,1024],"apps":{"chat":{"name":"Chat","sha256":"` + repeat64("c") + `","masterSha256":"` + repeat64("d") + `","sizes":[16,32,64,128,256,512,1024]}}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewClient(srv.URL)
	manifest, cErr := client.Manifest(context.Background())
	if cErr != nil {
		t.Fatalf("Manifest: %v", cErr)
	}
	if manifest.Revision != "abc" || len(manifest.Apps) != 1 || manifest.Apps[0].LatestVersion.Version != "0.1.17" {
		t.Fatalf("manifest = %+v", manifest)
	}
	icons, cErr := client.Icons(context.Background())
	if cErr != nil {
		t.Fatalf("Icons: %v", cErr)
	}
	if icons.Apps["chat"].Name != "Chat" || len(icons.Sizes) != 7 {
		t.Fatalf("icons = %+v", icons)
	}

	// 404 maps to KindNotFound.
	notFound := NewClient(srv.URL + "/missing")
	if _, err := notFound.Manifest(context.Background()); err == nil || err.Kind != KindNotFound {
		t.Fatalf("missing path err = %v", err)
	}

	// Unreachable server maps to KindUnavailable, never panics.
	closed := httptest.NewServer(mux)
	origin := closed.URL
	closed.Close()
	down := NewClient(origin)
	if _, err := down.Icons(context.Background()); err == nil || err.Kind != KindUnavailable {
		t.Fatalf("down err = %v", err)
	}
	// Nil client behaves as unavailable.
	var nilClient *Client
	if _, err := nilClient.Manifest(context.Background()); err == nil {
		t.Fatal("nil client must fail")
	}
	if nilClient.Origin() != "" {
		t.Fatal("nil client origin must be empty")
	}
}

func repeat64(s string) string {
	out := ""
	for len(out) < 64 {
		out += s
	}
	return out[:64]
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
