package pay

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
)

const (
	testAuthSecret = "pay-test-auth-secret-0123456789abcdef"
	defaultTestURL = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev_pay"
	testChannelQR  = "https://qr.alipay.com/fkx1234567890"
	testNotifyHost = "https://notify.example.com"
)

func testDatabaseURL() string {
	if v := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL")); v != "" {
		return v
	}
	return defaultTestURL
}

// requireDatabase mirrors the repo's requireDatabase convention: when the
// default database is unreachable the test skips; an explicit TEST_DATABASE_URL
// makes unreachability fatal.
func requireDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := testDatabaseURL()
	explicit := os.Getenv("TEST_DATABASE_URL") != ""
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 8, ApplicationName: "hive-pay-test"})
	if err != nil {
		if explicit {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("pay DB tests skipped: cannot reach %s (%v); set TEST_DATABASE_URL to run them", url, err)
	}
	t.Cleanup(pool.Close)
	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

type testEnv struct {
	pool  *pgxpool.Pool
	store *Store
	now   time.Time
	actor Actor
	acctA string
	acctB string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	pool := requireDatabase(t)
	store, err := NewStore(pool, testAuthSecret)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	env := &testEnv{
		pool:  pool,
		store: store,
		now:   time.Now().UTC().Truncate(time.Second),
	}
	store.Now = func() time.Time { return env.now }
	store.OrderTTL = 5 * time.Minute
	store.AllowLocalhostCallbacks = true
	env.acctA = createTestAccount(t, pool, "payA")
	env.acctB = createTestAccount(t, pool, "payB")
	env.actor = Actor{AccountID: &env.acctA, Name: "tester", IP: strPtr("127.0.0.1")}
	t.Cleanup(func() {
		// Rows are isolated per test through fresh accounts. Delete pay rows
		// explicitly (RESTRICT FKs block account deletion) in dependency order.
		ctx := context.Background()
		cleanupPayData(ctx, pool, env.acctA, env.acctB)
	})
	return env
}

func strPtr(s string) *string { return &s }

func createTestAccount(t *testing.T, pool *pgxpool.Pool, prefix string) string {
	t.Helper()
	suffix := randomHexTest(t, 6)
	username := fmt.Sprintf("%s%s", strings.ToLower(prefix), suffix)
	var id string
	err := pool.QueryRow(context.Background(), `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'internal', 'human', 'user', 'active', 'internal')
		RETURNING id::text`, username).Scan(&id)
	if err != nil {
		t.Fatalf("create test account: %v", err)
	}
	return id
}

func randomHexTest(t *testing.T, n int) string {
	t.Helper()
	const digits = "0123456789abcdef"
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	for i := range b {
		b[i] = digits[int(b[i])%16]
	}
	return string(b)
}

// testRSAKeyPair generates and PEM-encodes an RSA key pair for channel configs.
func testRSAKeyPair(t *testing.T) (privatePEM, publicPEM string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	priv := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	return string(priv), string(pub)
}

func testChannelConfig(t *testing.T) ChannelConfig {
	t.Helper()
	priv, pub := testRSAKeyPair(t)
	return ChannelConfig{
		AlipayAppID:        "2026000000000001",
		PrivateKeyPEM:      priv,
		AlipayPublicKeyPEM: pub,
		QRCodePayload:      testChannelQR,
		Endpoint:           "https://openapi.alipay.com",
	}
}

func (e *testEnv) createChannel(t *testing.T, owner, label string) Channel {
	t.Helper()
	ch, err := e.store.CreateChannel(context.Background(), ChannelCreateInput{
		OwnerAccountID: owner,
		Kind:           ChannelKindStaticQRAlipay,
		Label:          label,
		Config:         testChannelConfig(t),
	}, e.actor)
	if err != nil {
		t.Fatalf("CreateChannel(%s): %v", label, err)
	}
	return ch
}

func (e *testEnv) createApp(t *testing.T, owner, name string) AppCreated {
	t.Helper()
	origin := "https://example.com"
	created, err := e.store.CreateApp(context.Background(), AppCreateInput{
		Name:               name,
		OwnerAccountID:     owner,
		NotificationOrigin: &origin,
	}, e.actor)
	if err != nil {
		t.Fatalf("CreateApp(%s): %v", name, err)
	}
	return created
}

func (e *testEnv) bind(t *testing.T, appID, channelID string) {
	t.Helper()
	if _, err := e.store.BindChannel(context.Background(), appID, channelID, "fixed", 1, true, e.actor, true); err != nil {
		t.Fatalf("BindChannel: %v", err)
	}
}

func (e *testEnv) createOrder(t *testing.T, appID string, requested int64, merchantNo string, idem *string) OrderCreated {
	t.Helper()
	created, _, err := e.store.CreateOrder(context.Background(), OrderCreateInput{
		AppRowID:        appID,
		MerchantOrderNo: merchantNo,
		IdempotencyKey:  idem,
		RequestedCents:  requested,
	}, e.actor)
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	return created
}

// entry builds an EntryInput for tests.
func testEntry(txnID string, amount int64, occurred time.Time) EntryInput {
	return EntryInput{
		ExternalTxnID: txnID,
		AmountCents:   amount,
		OccurredAt:    occurred,
		Direction:     "income",
		Payer:         "13800138000",
		Memo:          "test payment",
		RawRef:        map[string]any{"accountLogId": txnID},
	}
}

// fakeLedgerProvider is an injectable LedgerProvider for tests.
type fakeLedgerProvider struct {
	entries  []LedgerEntry
	pageSize int
	err      error
	queries  int
}

func (f *fakeLedgerProvider) QueryPage(ctx context.Context, req LedgerQueryRequest) (LedgerPage, error) {
	f.queries++
	if f.err != nil {
		return LedgerPage{}, f.err
	}
	pageSize := req.PageSize
	if pageSize <= 0 || pageSize > 2000 {
		pageSize = 2000
	}
	start := (req.PageNo - 1) * pageSize
	if start >= len(f.entries) {
		return LedgerPage{PageNo: req.PageNo, PageSize: pageSize, TotalSize: len(f.entries)}, nil
	}
	end := start + pageSize
	if end > len(f.entries) {
		end = len(f.entries)
	}
	return LedgerPage{
		PageNo:    req.PageNo,
		PageSize:  pageSize,
		TotalSize: len(f.entries),
		Entries:   f.entries[start:end],
		HasMore:   end < len(f.entries),
	}, nil
}

func (e *testEnv) auditCount(t *testing.T, eventType, targetID string) int {
	t.Helper()
	var n int
	err := e.pool.QueryRow(context.Background(), `
		SELECT COUNT(*) FROM audit_events
		 WHERE event_type = $1 AND ($2 = '' OR target_id = $2)`, eventType, targetID).Scan(&n)
	if err != nil {
		t.Fatalf("count audit: %v", err)
	}
	return n
}

func assertCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %s, got nil", code)
	}
	if !IsCode(err, code) {
		t.Fatalf("error = %v, want code %s", err, code)
	}
	var pe *Error
	if ok := asPayError(err, &pe); ok && pe.Status == 0 {
		t.Fatalf("error %v has zero HTTP status", err)
	}
}

func asPayError(err error, target **Error) bool {
	for err != nil {
		if pe, ok := err.(*Error); ok {
			*target = pe
			return true
		}
		unwrapper, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = unwrapper.Unwrap()
	}
	return false
}

func marshalJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// cleanupPayData removes every pay row owned by or referencing the given test
// accounts so repeated test runs stay deterministic.
func cleanupPayData(ctx context.Context, pool *pgxpool.Pool, accountIDs ...string) {
	for _, id := range accountIDs {
		_, _ = pool.Exec(ctx, `DELETE FROM pay_webhook_deliveries WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid) OR order_id IN (SELECT o.id FROM pay_orders o JOIN pay_apps a ON a.id = o.app_id WHERE a.owner_account_id = $1::uuid)`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_events WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_reconciliations WHERE order_id IN (SELECT o.id FROM pay_orders o JOIN pay_apps a ON a.id = o.app_id WHERE a.owner_account_id = $1::uuid)`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_payment_slots WHERE order_id IN (SELECT o.id FROM pay_orders o JOIN pay_apps a ON a.id = o.app_id WHERE a.owner_account_id = $1::uuid)`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_channel_entries WHERE channel_id IN (SELECT id FROM pay_channels WHERE owner_account_id = $1::uuid)`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_orders WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_app_channels WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid) OR channel_id IN (SELECT id FROM pay_channels WHERE owner_account_id = $1::uuid)`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_app_assignments WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid) OR account_id = $1::uuid`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_webhook_signing_keys WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_jobs WHERE requested_by = $1::uuid OR channel_id IN (SELECT id FROM pay_channels WHERE owner_account_id = $1::uuid)`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_apps WHERE owner_account_id = $1::uuid`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_channels WHERE owner_account_id = $1::uuid`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_reconciliations WHERE reversed_by = $1::uuid OR actor_account_id = $1::uuid`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM pay_orders WHERE id IN (SELECT id FROM pay_orders WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid))`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE id = $1::uuid`, id)
	}
}

func TestAmountQRCodesValidation(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	cfg := testChannelConfig(t)
	cfg.AmountQRCodes = map[string]string{
		"1000":  "https://qr.alipay.com/fkx199408nxiqtix9svw5a6",
		"01003": "https://qr.alipay.com/fkx12439wgql77xurttpl4d",
	}
	ch, err := env.store.CreateChannel(ctx, ChannelCreateInput{
		OwnerAccountID: env.acctA, Kind: ChannelKindStaticQRAlipay, Label: "按金额码渠道", Config: cfg,
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateChannel amountQrCodes: %v", err)
	}
	if got := ch.ConfigMeta["amountQrCount"]; got != float64(2) && got != 2 {
		t.Fatalf("amountQrCount = %v, want 2", got)
	}
	if raw, _ := json.Marshal(ch.ConfigMeta); strings.Contains(string(raw), "qr.alipay.com") {
		t.Fatalf("config meta leaked payload: %s", raw)
	}
	payload, err := env.store.ChannelCodePayloadForAmount(ctx, ch.ID, 1000)
	if err != nil || payload != "https://qr.alipay.com/fkx199408nxiqtix9svw5a6" {
		t.Fatalf("payload for 1000 = %q, %v", payload, err)
	}
	payload, err = env.store.ChannelCodePayloadForAmount(ctx, ch.ID, 1003)
	if err != nil || payload != "https://qr.alipay.com/fkx12439wgql77xurttpl4d" {
		t.Fatalf("canonical key 01003 payload = %q, %v", payload, err)
	}
	payload, err = env.store.ChannelCodePayloadForAmount(ctx, ch.ID, 2000)
	if err != nil || payload != testChannelQR {
		t.Fatalf("fallback payload = %q, %v; want default %q", payload, err, testChannelQR)
	}

	badCases := []map[string]string{
		{"0": testChannelQR},
		{"-1": testChannelQR},
		{"abc": testChannelQR},
		{"1001": "https://example.com/not-alipay"},
		{"1001": "   "},
		{"01003": "https://qr.alipay.com/fkx199408nxiqtix9svw5a6", "1003": "https://qr.alipay.com/fkx12439wgql77xurttpl4d"},
		{" 1003 ": "https://qr.alipay.com/fkx199408nxiqtix9svw5a6", "1003": "https://qr.alipay.com/fkx12439wgql77xurttpl4d"},
	}
	for i, bad := range badCases {
		cfg := testChannelConfig(t)
		cfg.AmountQRCodes = bad
		_, err := env.store.CreateChannel(ctx, ChannelCreateInput{
			OwnerAccountID: env.acctA, Kind: ChannelKindStaticQRAlipay, Label: fmt.Sprintf("非法金额码 %d", i), Config: cfg,
		}, env.actor)
		if err == nil || !IsCode(err, CodeInvalid) {
			t.Fatalf("bad case %d (%v): err = %v, want validation error", i, bad, err)
		}
	}
	tooMany := make(map[string]string, amountQRCodesMaxCount+1)
	for i := 1; i <= amountQRCodesMaxCount+1; i++ {
		tooMany[strconv.Itoa(i)] = testChannelQR
	}
	cfgTooMany := testChannelConfig(t)
	cfgTooMany.AmountQRCodes = tooMany
	if _, err := env.store.CreateChannel(ctx, ChannelCreateInput{
		OwnerAccountID: env.acctA, Kind: ChannelKindStaticQRAlipay, Label: "超上限", Config: cfgTooMany,
	}, env.actor); err == nil {
		t.Fatalf("more than %d codes accepted", amountQRCodesMaxCount)
	}
}

func TestUpdateChannelPartialConfigMerge(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	cfg := testChannelConfig(t)
	ch, err := env.store.CreateChannel(ctx, ChannelCreateInput{
		OwnerAccountID: env.acctA, Kind: ChannelKindStaticQRAlipay, Label: "局部配置渠道", Config: cfg,
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	original, err := env.store.channelConfig(ctx, ch.ID)
	if err != nil {
		t.Fatalf("channelConfig: %v", err)
	}

	// Only amountQrCodes supplied: existing four credentials + default payload stay.
	amountOnly := ChannelConfig{AmountQRCodes: map[string]string{"1003": "https://qr.alipay.com/fkx12439wgql77xurttpl4d"}}
	if _, err := env.store.UpdateChannel(ctx, ch.ID, ChannelPatch{Config: &amountOnly}, env.actor); err != nil {
		t.Fatalf("UpdateChannel amount only: %v", err)
	}
	merged, err := env.store.channelConfig(ctx, ch.ID)
	if err != nil {
		t.Fatalf("channelConfig after amount only: %v", err)
	}
	if merged.AlipayAppID != original.AlipayAppID || merged.PrivateKeyPEM != original.PrivateKeyPEM ||
		merged.AlipayPublicKeyPEM != original.AlipayPublicKeyPEM || merged.QRCodePayload != original.QRCodePayload {
		t.Fatalf("partial update leaked/replaced stored credentials: %+v", merged)
	}
	if merged.AmountQRCodes["1003"] != "https://qr.alipay.com/fkx12439wgql77xurttpl4d" {
		t.Fatalf("amount library not saved: %+v", merged.AmountQRCodes)
	}
	if payload, err := env.store.ChannelCodePayloadForAmount(ctx, ch.ID, 1000); err != nil || payload != original.QRCodePayload {
		t.Fatalf("fallback payload = %q, %v; want preserved default", payload, err)
	}

	// Only qrCodePayload supplied: credentials and amount library stay.
	newPayload := "https://qr.alipay.com/fkx199408nxiqtix9svw5a6"
	qrOnly := ChannelConfig{QRCodePayload: newPayload}
	if _, err := env.store.UpdateChannel(ctx, ch.ID, ChannelPatch{Config: &qrOnly}, env.actor); err != nil {
		t.Fatalf("UpdateChannel qr only: %v", err)
	}
	merged, err = env.store.channelConfig(ctx, ch.ID)
	if err != nil {
		t.Fatalf("channelConfig after qr only: %v", err)
	}
	if merged.PrivateKeyPEM != original.PrivateKeyPEM || merged.AlipayAppID != original.AlipayAppID {
		t.Fatalf("qr-only update replaced credentials: %+v", merged)
	}
	if merged.QRCodePayload != newPayload || merged.AmountQRCodes["1003"] != "https://qr.alipay.com/fkx12439wgql77xurttpl4d" {
		t.Fatalf("qr-only update = %+v", merged)
	}

	// Explicit empty amount map clears the library while keeping everything else.
	clearOnly := ChannelConfig{AmountQRCodes: map[string]string{}}
	if _, err := env.store.UpdateChannel(ctx, ch.ID, ChannelPatch{Config: &clearOnly}, env.actor); err != nil {
		t.Fatalf("UpdateChannel clear only: %v", err)
	}
	merged, err = env.store.channelConfig(ctx, ch.ID)
	if err != nil {
		t.Fatalf("channelConfig after clear: %v", err)
	}
	if len(merged.AmountQRCodes) != 0 || merged.QRCodePayload != newPayload || merged.PrivateKeyPEM != original.PrivateKeyPEM {
		t.Fatalf("clear-only update = %+v", merged)
	}

	// An all-empty config patch is a no-op merge (keeps every stored value).
	empty := ChannelConfig{}
	if _, err := env.store.UpdateChannel(ctx, ch.ID, ChannelPatch{Config: &empty}, env.actor); err != nil {
		t.Fatalf("UpdateChannel empty config: %v", err)
	}
	merged, err = env.store.channelConfig(ctx, ch.ID)
	if err != nil {
		t.Fatalf("channelConfig after empty: %v", err)
	}
	if merged.AlipayAppID != original.AlipayAppID || merged.QRCodePayload != newPayload {
		t.Fatalf("empty config patch mutated stored values: %+v", merged)
	}
}

func TestUpdateChannelAmountQRCodeLibrary(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	cfg := testChannelConfig(t)
	cfg.AmountQRCodes = map[string]string{"1003": "https://qr.alipay.com/fkx12439wgql77xurttpl4d"}
	ch, err := env.store.CreateChannel(ctx, ChannelCreateInput{
		OwnerAccountID: env.acctA, Kind: ChannelKindStaticQRAlipay, Label: "更新金额码渠道", Config: cfg,
	}, env.actor)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	// Omitted amountQrCodes (nil) preserves the existing library on config edit.
	updatedCfg := testChannelConfig(t)
	updatedCfg.QRCodePayload = testChannelQR
	if _, err := env.store.UpdateChannel(ctx, ch.ID, ChannelPatch{Config: &updatedCfg}, env.actor); err != nil {
		t.Fatalf("UpdateChannel preserve: %v", err)
	}
	payload, err := env.store.ChannelCodePayloadForAmount(ctx, ch.ID, 1003)
	if err != nil || payload != "https://qr.alipay.com/fkx12439wgql77xurttpl4d" {
		t.Fatalf("preserve payload = %q, %v", payload, err)
	}
	got, err := env.store.GetChannel(ctx, ch.ID)
	if err != nil || got.ConfigMeta["amountQrCount"] != float64(1) {
		t.Fatalf("preserve meta = %v, %v", got.ConfigMeta, err)
	}

	// Non-empty amountQrCodes replaces the library.
	replacedCfg := testChannelConfig(t)
	replacedCfg.AmountQRCodes = map[string]string{"1000": "https://qr.alipay.com/fkx199408nxiqtix9svw5a6"}
	if _, err := env.store.UpdateChannel(ctx, ch.ID, ChannelPatch{Config: &replacedCfg}, env.actor); err != nil {
		t.Fatalf("UpdateChannel replace: %v", err)
	}
	if payload, err = env.store.ChannelCodePayloadForAmount(ctx, ch.ID, 1003); err != nil || payload != testChannelQR {
		t.Fatalf("replace old key payload = %q, %v; want fallback", payload, err)
	}
	if payload, err = env.store.ChannelCodePayloadForAmount(ctx, ch.ID, 1000); err != nil || payload != "https://qr.alipay.com/fkx199408nxiqtix9svw5a6" {
		t.Fatalf("replace new key payload = %q, %v", payload, err)
	}

	// Explicit empty map ({}) clears the library.
	clearedCfg := testChannelConfig(t)
	clearedCfg.AmountQRCodes = map[string]string{}
	if _, err := env.store.UpdateChannel(ctx, ch.ID, ChannelPatch{Config: &clearedCfg}, env.actor); err != nil {
		t.Fatalf("UpdateChannel clear: %v", err)
	}
	if payload, err = env.store.ChannelCodePayloadForAmount(ctx, ch.ID, 1000); err != nil || payload != testChannelQR {
		t.Fatalf("clear payload = %q, %v; want fallback", payload, err)
	}
	got, err = env.store.GetChannel(ctx, ch.ID)
	if err != nil || got.ConfigMeta["amountQrCount"] != float64(0) {
		t.Fatalf("clear meta = %v, %v", got.ConfigMeta, err)
	}
}
