package tunnel

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
)

const defaultTunnelTestDatabaseURL = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"

type tunnelFixture struct {
	AccountID string
	Username  string
	TunnelID  string
	Subdomain string
	Token     string
}

func requireTunnelDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	explicit := url != ""
	if url == "" {
		url = defaultTunnelTestDatabaseURL
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 4, ApplicationName: "hive-tunnel-test"})
	if err != nil {
		if explicit {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("tunnel DB integration tests skipped: cannot reach %s (%v)", url, err)
	}
	t.Cleanup(pool.Close)

	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

func randomHex(t *testing.T, bytesLen int) string {
	t.Helper()
	raw := make([]byte, bytesLen)
	if _, err := rand.Read(raw); err != nil {
		t.Fatalf("random: %v", err)
	}
	return hex.EncodeToString(raw)
}

func newChannelToken(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatalf("random token: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func seedTunnelFixture(t *testing.T, pool *pgxpool.Pool) *tunnelFixture {
	t.Helper()
	suffix := randomHex(t, 5)
	fixture := &tunnelFixture{
		Username:  "tw" + suffix,
		Subdomain: "app-tw" + suffix,
		Token:     newChannelToken(t),
	}

	ctx := context.Background()
	if err := pool.QueryRow(ctx,
		`INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		 VALUES ($1, $1, 'internal', 'human', 'user', 'active', 'internal')
		 RETURNING id::text`,
		fixture.Username,
	).Scan(&fixture.AccountID); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	t.Cleanup(func() {
		cleanup := context.Background()
		_, _ = pool.Exec(cleanup, `DELETE FROM audit_events WHERE account_id = $1::uuid OR target_id = $1::text`, fixture.AccountID)
		_, _ = pool.Exec(cleanup, `DELETE FROM accounts WHERE id = $1::uuid`, fixture.AccountID)
	})

	if err := pool.QueryRow(ctx,
		`INSERT INTO tunnel_endpoints
		   (account_id, label, fqdn, mode, protocol, target_host, target_port,
		    token_hash, bandwidth_kbps, status, expires_at)
		 VALUES ($1::uuid, $2, $2 || '.site.fde2e.com', 'tunnel', 'http', '127.0.0.1', 8788,
		         $3, 4000, 'active', now() + interval '1 hour')
		 RETURNING id::text`,
		fixture.AccountID, fixture.Subdomain, hashToken(fixture.Token),
	).Scan(&fixture.TunnelID); err != nil {
		t.Fatalf("seed tunnel: %v", err)
	}
	return fixture
}

func newPgTestServer(t *testing.T, pool *pgxpool.Pool) *Server {
	t.Helper()
	return newTestServer(t, NewPgStore(pool))
}

func expireTunnel(t *testing.T, pool *pgxpool.Pool, tunnelID string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`UPDATE tunnel_endpoints SET expires_at = now() - interval '1 minute' WHERE id = $1::uuid`, tunnelID); err != nil {
		t.Fatalf("expire tunnel: %v", err)
	}
}

func revokeTunnel(t *testing.T, pool *pgxpool.Pool, tunnelID string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`UPDATE tunnel_endpoints SET status = 'revoked', revoked_at = now() WHERE id = $1::uuid`, tunnelID); err != nil {
		t.Fatalf("revoke tunnel: %v", err)
	}
}

func banAccount(t *testing.T, pool *pgxpool.Pool, accountID string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET status = 'banned' WHERE id = $1::uuid`, accountID); err != nil {
		t.Fatalf("ban account: %v", err)
	}
}

type auditRow struct {
	ID         int64
	AccountID  string
	ActorName  string
	EventType  string
	TargetID   string
	Summary    string
	Severity   string
	Meta       string
	OccurredAt time.Time
}

func loadAuditRows(t *testing.T, pool *pgxpool.Pool, targetID string) []auditRow {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT id,
		        COALESCE(account_id::text, ''),
		        actor_name,
		        event_type,
		        COALESCE(target_id, ''),
		        summary,
		        severity,
		        meta::text,
		        created_at
		   FROM audit_events
		  WHERE target_id = $1
		  ORDER BY id`,
		targetID,
	)
	if err != nil {
		t.Fatalf("load audit rows: %v", err)
	}
	defer rows.Close()

	var out []auditRow
	for rows.Next() {
		var row auditRow
		if err := rows.Scan(&row.ID, &row.AccountID, &row.ActorName, &row.EventType,
			&row.TargetID, &row.Summary, &row.Severity, &row.Meta, &row.OccurredAt); err != nil {
			t.Fatalf("scan audit row: %v", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate audit rows: %v", err)
	}
	return out
}

func lastSeenAt(t *testing.T, pool *pgxpool.Pool, tunnelID string) *time.Time {
	t.Helper()
	var ts pgtype.Timestamptz
	if err := pool.QueryRow(context.Background(),
		`SELECT last_seen_at FROM tunnel_endpoints WHERE id = $1::uuid`, tunnelID).Scan(&ts); err != nil {
		t.Fatalf("read last_seen_at: %v", err)
	}
	if !ts.Valid {
		return nil
	}
	value := ts.Time
	return &value
}

func auditMeta(t *testing.T, row auditRow) map[string]any {
	t.Helper()
	var meta map[string]any
	if err := json.Unmarshal([]byte(row.Meta), &meta); err != nil {
		t.Fatalf("decode audit meta %q: %v", row.Meta, err)
	}
	return meta
}

func TestPgStoreTouchRollsBackAuditWhenInactive(t *testing.T) {
	pool := requireTunnelDatabase(t)
	fixture := seedTunnelFixture(t, pool)
	expireTunnel(t, pool, fixture.TunnelID)
	store := NewPgStore(pool)

	record := AuditRecord{
		EventType: EventLoginOK,
		Summary:   "隧道登录成功：不应落库",
		Severity:  audit.SeverityInfo,
		TunnelID:  fixture.TunnelID,
		AccountID: &fixture.AccountID,
		ActorName: fixture.Username,
		Meta:      map[string]any{"op": "Login"},
		Touch:     true,
	}
	err := store.Record(context.Background(), record)
	if !errors.Is(err, ErrTunnelInactive) {
		t.Fatalf("Record() error = %v, want ErrTunnelInactive", err)
	}
	if rows := loadAuditRows(t, pool, fixture.TunnelID); len(rows) != 0 {
		t.Fatalf("inactive touch left %d audit rows behind", len(rows))
	}
}

func TestPgPluginLoginAuditAndLastSeen(t *testing.T) {
	pool := requireTunnelDatabase(t)
	fixture := seedTunnelFixture(t, pool)
	server := newPgTestServer(t, pool)

	ready := httptest.NewRecorder()
	server.Handler().ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if ready.Code != http.StatusOK {
		t.Fatalf("readyz = %d %s", ready.Code, ready.Body.String())
	}

	recorder, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(fixture.TunnelID, fixture.Token))
	if recorder.Code != http.StatusOK || response.Reject {
		t.Fatalf("login = %d %+v", recorder.Code, response)
	}

	rows := loadAuditRows(t, pool, fixture.TunnelID)
	if len(rows) != 1 {
		t.Fatalf("audit rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.EventType != EventLoginOK || row.AccountID != fixture.AccountID || row.ActorName != fixture.Username {
		t.Fatalf("audit row = %+v", row)
	}
	if row.Severity != "info" || row.Summary == "" {
		t.Fatalf("audit presentation = %+v", row)
	}
	if strings.Contains(row.Meta, fixture.Token) || strings.Contains(row.Meta, hashToken(fixture.Token)) {
		t.Fatalf("audit meta leaked credentials: %s", row.Meta)
	}
	if !strings.Contains(row.Meta, `"reasonLabel"`) && !strings.Contains(row.Meta, `"targetHost"`) {
		t.Fatalf("audit meta lacks tunnel facts: %s", row.Meta)
	}
	if lastSeenAt(t, pool, fixture.TunnelID) == nil {
		t.Fatal("last_seen_at was not updated")
	}
}

func TestPgPluginLoginExpiredRejectedAudited(t *testing.T) {
	pool := requireTunnelDatabase(t)
	fixture := seedTunnelFixture(t, pool)
	expireTunnel(t, pool, fixture.TunnelID)
	server := newPgTestServer(t, pool)

	_, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(fixture.TunnelID, fixture.Token))
	if !response.Reject || response.RejectReason != "隧道已过期" {
		t.Fatalf("response = %+v", response)
	}

	rows := loadAuditRows(t, pool, fixture.TunnelID)
	if len(rows) != 1 || rows[0].EventType != EventLoginFail {
		t.Fatalf("audit rows = %+v", rows)
	}
	if got := auditMeta(t, rows[0])["reason"]; got != "channel_expired" {
		t.Fatalf("audit reason = %v, want channel_expired", got)
	}
	if strings.Contains(rows[0].Meta, fixture.Token) {
		t.Fatalf("audit meta leaked token: %s", rows[0].Meta)
	}
	if lastSeenAt(t, pool, fixture.TunnelID) != nil {
		t.Fatal("rejected login must not update last_seen_at")
	}
}

func TestPgPluginRevokedAndBannedRejectedAudited(t *testing.T) {
	pool := requireTunnelDatabase(t)
	server := newPgTestServer(t, pool)

	t.Run("revoked tunnel", func(t *testing.T) {
		fixture := seedTunnelFixture(t, pool)
		revokeTunnel(t, pool, fixture.TunnelID)
		_, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(fixture.TunnelID, fixture.Token))
		if !response.Reject || response.RejectReason != "隧道已停用" {
			t.Fatalf("response = %+v", response)
		}
		rows := loadAuditRows(t, pool, fixture.TunnelID)
		if len(rows) != 1 || auditMeta(t, rows[0])["reason"] != "channel_inactive" {
			t.Fatalf("audit rows = %+v", rows)
		}
	})

	t.Run("banned account", func(t *testing.T) {
		fixture := seedTunnelFixture(t, pool)
		banAccount(t, pool, fixture.AccountID)
		_, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(fixture.TunnelID, fixture.Token))
		if !response.Reject || response.RejectReason != "账号已停用" {
			t.Fatalf("response = %+v", response)
		}
		rows := loadAuditRows(t, pool, fixture.TunnelID)
		if len(rows) != 1 || auditMeta(t, rows[0])["reason"] != "account_disabled" {
			t.Fatalf("audit rows = %+v", rows)
		}
	})
}

func TestPgPluginNewProxyChangeAndAudit(t *testing.T) {
	pool := requireTunnelDatabase(t)
	fixture := seedTunnelFixture(t, pool)
	server := newPgTestServer(t, pool)

	body := newProxyBody(fixture.TunnelID, fixture.Token)
	body["content"].(map[string]any)["subdomain"] = fixture.Subdomain
	_, response := postPlugin(t, server, testConfig().PluginSecret, body)
	if response.Reject || response.Unchange {
		t.Fatalf("response = %+v, want a change response", response)
	}
	content, ok := response.Content.(map[string]any)
	if !ok {
		t.Fatalf("content type = %T", response.Content)
	}
	if content["proxy_name"] != TunnelProxyName(fixture.TunnelID) || content["subdomain"] != fixture.Subdomain {
		t.Fatalf("canonical content = %+v", content)
	}
	metas, _ := content["metas"].(map[string]any)
	if metas["targetHost"] != "127.0.0.1" || metas["targetPort"] != "8788" {
		t.Fatalf("canonical target metas = %+v", metas)
	}
	if strings.Contains(fmt.Sprint(content), fixture.Token) {
		t.Fatalf("change content leaked the channel token: %+v", content)
	}

	rows := loadAuditRows(t, pool, fixture.TunnelID)
	if len(rows) != 1 || rows[0].EventType != EventProxyOpen {
		t.Fatalf("audit rows = %+v", rows)
	}
	if strings.Contains(rows[0].Meta, fixture.Token) {
		t.Fatalf("audit meta leaked token: %s", rows[0].Meta)
	}
	if lastSeenAt(t, pool, fixture.TunnelID) == nil {
		t.Fatal("last_seen_at was not updated for NewProxy")
	}
}

func TestPgPluginNewProxySubdomainMismatchAudited(t *testing.T) {
	pool := requireTunnelDatabase(t)
	fixture := seedTunnelFixture(t, pool)
	server := newPgTestServer(t, pool)

	body := newProxyBody(fixture.TunnelID, fixture.Token)
	content := body["content"].(map[string]any)
	content["subdomain"] = "web-other"
	_, response := postPlugin(t, server, testConfig().PluginSecret, body)
	if !response.Reject || response.RejectReason != "子域与隧道不匹配" {
		t.Fatalf("response = %+v", response)
	}

	rows := loadAuditRows(t, pool, fixture.TunnelID)
	if len(rows) != 1 || rows[0].EventType != EventProxyReject {
		t.Fatalf("audit rows = %+v", rows)
	}
	if got := auditMeta(t, rows[0])["reason"]; got != "subdomain_mismatch" {
		t.Fatalf("audit reason = %v, want subdomain_mismatch", got)
	}
	if strings.Contains(rows[0].Meta, fixture.Token) {
		t.Fatalf("audit meta leaked token: %s", rows[0].Meta)
	}
}

func TestPgPluginUnknownChannelAudited(t *testing.T) {
	pool := requireTunnelDatabase(t)
	server := newPgTestServer(t, pool)

	unknownID := "99999999-9999-4999-8999-999999999999"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM audit_events WHERE target_id = $1`, unknownID)
	})
	_, response := postPlugin(t, server, testConfig().PluginSecret, loginBody(unknownID, "token"))
	if !response.Reject || response.RejectReason != "隧道不存在" {
		t.Fatalf("response = %+v", response)
	}

	rows := loadAuditRows(t, pool, unknownID)
	if len(rows) != 1 || rows[0].EventType != EventLoginFail || rows[0].AccountID != "" {
		t.Fatalf("audit rows = %+v", rows)
	}
	if got := auditMeta(t, rows[0])["reason"]; got != "unknown_channel" {
		t.Fatalf("audit reason = %v, want unknown_channel", got)
	}
}

func TestPgPluginConcurrentLoginsDoNotMix(t *testing.T) {
	pool := requireTunnelDatabase(t)
	first := seedTunnelFixture(t, pool)
	second := seedTunnelFixture(t, pool)
	server := newPgTestServer(t, pool)

	const attempts = 10
	type loginResult struct {
		fixture *tunnelFixture
		err     error
	}
	results := make(chan loginResult, attempts*2)
	var wg sync.WaitGroup
	for _, fixture := range []*tunnelFixture{first, second} {
		for i := 0; i < attempts; i++ {
			wg.Add(1)
			go func(fixture *tunnelFixture) {
				defer wg.Done()
				raw := fmt.Sprintf(`{"version":"0.62.1","op":"Login","content":{"user":"","run_id":"run-%s","metas":{"channelId":%q,"channelToken":%q},"client_address":"203.0.113.7:5000"}}`,
					fixture.TunnelID, fixture.TunnelID, fixture.Token)
				request := httptest.NewRequest(http.MethodPost, "/frps/plugin/"+testConfig().PluginSecret, strings.NewReader(raw))
				request.Header.Set("Content-Type", "application/json")
				recorder := httptest.NewRecorder()
				server.Handler().ServeHTTP(recorder, request)
				var response pluginResponse
				if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
					results <- loginResult{fixture: fixture, err: err}
					return
				}
				if recorder.Code != http.StatusOK || response.Reject {
					results <- loginResult{fixture: fixture, err: fmt.Errorf("status=%d response=%+v", recorder.Code, response)}
					return
				}
				results <- loginResult{fixture: fixture}
			}(fixture)
		}
	}
	wg.Wait()
	close(results)
	for result := range results {
		if result.err != nil {
			t.Fatalf("concurrent login for %s: %v", result.fixture.TunnelID, result.err)
		}
	}

	for _, fixture := range []*tunnelFixture{first, second} {
		rows := loadAuditRows(t, pool, fixture.TunnelID)
		if len(rows) != attempts {
			t.Fatalf("audit rows for %s = %d, want %d", fixture.TunnelID, len(rows), attempts)
		}
		for _, row := range rows {
			if row.EventType != EventLoginOK || row.AccountID != fixture.AccountID {
				t.Fatalf("cross-account audit row: %+v (want %s)", row, fixture.AccountID)
			}
			if strings.Contains(row.Meta, fixture.Token) {
				t.Fatalf("audit meta leaked token: %s", row.Meta)
			}
		}
		if lastSeenAt(t, pool, fixture.TunnelID) == nil {
			t.Fatalf("last_seen_at missing for %s", fixture.TunnelID)
		}
	}
}
