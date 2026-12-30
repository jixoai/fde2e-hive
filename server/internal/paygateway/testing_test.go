package paygateway

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
)

const testAuthSecret = "paygateway-test-auth-secret-0123456789"

func testDatabaseURL() string {
	if v := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL")); v != "" {
		return v
	}
	return "postgres://hive:hive@127.0.0.1:15432/hive_go_dev_pay"
}

func requireDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: testDatabaseURL(), MaxConns: 6, ApplicationName: "hive-paygateway-test"})
	if err != nil {
		if os.Getenv("TEST_DATABASE_URL") != "" {
			t.Fatalf("cannot reach test database: %v", err)
		}
		t.Skipf("paygateway DB tests skipped: cannot reach %s (%v); set TEST_DATABASE_URL to run them", testDatabaseURL(), err)
	}
	t.Cleanup(pool.Close)
	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, testDatabaseURL()); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

type gwEnv struct {
	pool  *pgxpool.Pool
	store *pay.Store
	now   time.Time
	acct  string
	actor pay.Actor
}

func newGWEnv(t *testing.T) *gwEnv {
	t.Helper()
	pool := requireDatabase(t)
	store, err := pay.NewStore(pool, testAuthSecret)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	env := &gwEnv{pool: pool, store: store, now: time.Now().UTC().Truncate(time.Second)}
	store.Now = func() time.Time { return env.now }
	store.OrderTTL = 5 * time.Minute
	store.AllowLocalhostCallbacks = true
	env.acct = gwCreateAccount(t, pool, "gw")
	env.actor = pay.Actor{AccountID: &env.acct, Name: "tester", IP: gwStr("127.0.0.1")}
	t.Cleanup(func() { gwCleanup(t, pool, env.acct) })
	return env
}

func gwStr(s string) *string { return &s }

func gwCreateAccount(t *testing.T, pool *pgxpool.Pool, prefix string) string {
	t.Helper()
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	username := prefix + fmt.Sprintf("%x", buf)
	var id string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'internal', 'human', 'user', 'active', 'internal') RETURNING id::text`, username).Scan(&id); err != nil {
		t.Fatalf("create account: %v", err)
	}
	return id
}

func gwCleanup(t *testing.T, pool *pgxpool.Pool, accountID string) {
	ctx := context.Background()
	stmts := []string{
		`DELETE FROM pay_webhook_deliveries WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
		`DELETE FROM pay_events WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
		`DELETE FROM pay_reconciliations WHERE order_id IN (SELECT o.id FROM pay_orders o JOIN pay_apps a ON a.id = o.app_id WHERE a.owner_account_id = $1::uuid)`,
		`DELETE FROM pay_payment_slots WHERE order_id IN (SELECT o.id FROM pay_orders o JOIN pay_apps a ON a.id = o.app_id WHERE a.owner_account_id = $1::uuid)`,
		`DELETE FROM pay_channel_entries WHERE channel_id IN (SELECT id FROM pay_channels WHERE owner_account_id = $1::uuid)`,
		`DELETE FROM pay_orders WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
		`DELETE FROM pay_app_channels WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid) OR channel_id IN (SELECT id FROM pay_channels WHERE owner_account_id = $1::uuid)`,
		`DELETE FROM pay_app_assignments WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid) OR account_id = $1::uuid`,
		`DELETE FROM pay_webhook_signing_keys WHERE app_id IN (SELECT id FROM pay_apps WHERE owner_account_id = $1::uuid)`,
		`DELETE FROM pay_jobs WHERE channel_id IN (SELECT id FROM pay_channels WHERE owner_account_id = $1::uuid)`,
		`DELETE FROM pay_apps WHERE owner_account_id = $1::uuid`,
		`DELETE FROM pay_channels WHERE owner_account_id = $1::uuid`,
		`DELETE FROM pay_api_nonces WHERE appid LIKE 'app_%'`,
		`DELETE FROM accounts WHERE id = $1::uuid`,
	}
	for _, stmt := range stmts {
		_, _ = pool.Exec(ctx, stmt, accountID)
	}
}

func gwRSAKeys(t *testing.T) (privPEM, pubPEM string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	priv := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	pub := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	return string(priv), string(pub)
}

func (e *gwEnv) createChannel(t *testing.T, label string) pay.Channel {
	t.Helper()
	priv, pub := gwRSAKeys(t)
	ch, err := e.store.CreateChannel(context.Background(), pay.ChannelCreateInput{
		OwnerAccountID: e.acct,
		Kind:           pay.ChannelKindStaticQRAlipay,
		Label:          label,
		Config: pay.ChannelConfig{
			AlipayAppID:        "2026000000000001",
			PrivateKeyPEM:      priv,
			AlipayPublicKeyPEM: pub,
			QRCodePayload:      "https://qr.alipay.com/fkx1234567890",
			Endpoint:           "https://openapi.alipay.com",
		},
	}, e.actor)
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	return ch
}

func (e *gwEnv) createApp(t *testing.T, name string) pay.AppCreated {
	t.Helper()
	origin := "https://notify.example.com"
	ret := "https://notify.example.com"
	created, err := e.store.CreateApp(context.Background(), pay.AppCreateInput{
		Name: name, OwnerAccountID: e.acct,
		NotificationOrigin: &origin, ReturnOrigin: &ret,
	}, e.actor)
	if err != nil {
		t.Fatalf("CreateApp: %v", err)
	}
	return created
}

func (e *gwEnv) bind(t *testing.T, appID, channelID string) {
	t.Helper()
	if _, err := e.store.BindChannel(context.Background(), appID, channelID, "fixed", 1, true, e.actor, true); err != nil {
		t.Fatalf("BindChannel: %v", err)
	}
}

func (e *gwEnv) gateway(t *testing.T, mutate func(*Config)) *Gateway {
	t.Helper()
	cfg := Config{
		PublicURL:               "https://pay.fde2e.com",
		AllowLocalhostCallbacks: true,
		Now:                     func() time.Time { return e.now },
	}
	if mutate != nil {
		mutate(&cfg)
	}
	g, err := NewGateway(cfg, e.store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewGateway: %v", err)
	}
	return g
}

// secretKey decodes the display api secret for HMAC signing.
func appSecretKey(t *testing.T, created pay.AppCreated) []byte {
	t.Helper()
	raw, err := pay.DecodeAPISecret(created.APISecret)
	if err != nil {
		t.Fatalf("DecodeAPISecret: %v", err)
	}
	return raw
}

// setEpay installs epay config (v1 md5 key + v2 app public key) on the app.
func (e *gwEnv) setEpay(t *testing.T, appRowID, pid, v1Key, v2AppPub string) *rsa.PrivateKey {
	t.Helper()
	cfg := map[string]string{epayV1KeyName: v1Key}
	if v2AppPub != "" {
		cfg[epayV2AppPublicKeyName] = v2AppPub
	}
	if err := e.store.SetEpayConfig(context.Background(), appRowID, pid, cfg, e.actor); err != nil {
		t.Fatalf("SetEpayConfig: %v", err)
	}
	return nil
}

func mustContain(t *testing.T, body, needle string) {
	t.Helper()
	if !strings.Contains(body, needle) {
		t.Fatalf("body missing %q: %s", needle, body)
	}
}

func testSilentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
