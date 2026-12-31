package httpapi_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/mldsa"
	"crypto/sha3"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// ---------------------------------------------------------------------------
// fixtures
// ---------------------------------------------------------------------------

type commKey struct {
	pubSign  string
	signPriv *mldsa.PrivateKey
}

func newCommSignKey(t *testing.T) commKey {
	t.Helper()
	priv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("mldsa generate: %v", err)
	}
	return commKey{
		pubSign:  base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()),
		signPriv: priv,
	}
}

func (k commKey) channelID(t *testing.T) string {
	t.Helper()
	raw, ok := base64RawURL(k.pubSign)
	if !ok {
		t.Fatalf("decode pub sign")
	}
	sum := sha3.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func base64RawURL(v string) ([]byte, bool) {
	if v == "" || strings.ContainsRune(v, '=') {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(v)
	return raw, err == nil
}

func (k commKey) buildFrame(t *testing.T, payloadRaw string, seq, ts int64) []byte {
	t.Helper()
	channel := k.channelID(t)
	payloadBytes := []byte(payloadRaw)
	if !json.Valid(payloadBytes) {
		t.Fatalf("payload not valid JSON: %s", payloadRaw)
	}
	payloadHash := sha3.Sum256(payloadBytes)
	canonical := "fde2e-channel-v1\n" + channel + "\n" +
		itoa64(seq) + "\n" + itoa64(ts) + "\n" +
		base64.RawURLEncoding.EncodeToString(payloadHash[:])
	sig, err := k.signPriv.Sign(nil, []byte(canonical), nil)
	if err != nil {
		t.Fatalf("sign channel frame: %v", err)
	}
	frame := map[string]any{
		"v": 1, "channel": channel, "seq": seq, "ts": ts,
		"payload":    json.RawMessage(payloadRaw),
		"signPubKey": k.pubSign,
		"sig":        base64.RawURLEncoding.EncodeToString(sig),
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	return raw
}

type commUser struct {
	id        string
	token     string
	username  string
	fakeKeyID string
}

type commFixture struct {
	pool     *pgxpool.Pool
	env      *testEnv
	adminEnv *testEnv
	fake     *fakeMagpieAdmin
}

func newCommFixture(t *testing.T, suffix string) *commFixture {
	t.Helper()
	pool := requireDatabase(t)
	resetPointsTables(t, pool)
	resetMagpieTables(t, pool)
	env := commEnv(t, pool)
	adminEnv := commEnv(t, pool)
	_, _ = chatAdminLogin(t, pool, adminEnv, suffix)
	fake := newFakeMagpieAdmin(t)
	_, _ = chatSeedService(t, adminEnv, fake, "comm"+suffix)
	return &commFixture{pool: pool, env: env, adminEnv: adminEnv, fake: fake}
}

// resetPointsTables clears the zero-storage points ledger and the audit rows
// written by this slice (chat.login.* and points.transfer.* — the only types
// the zero-storage comm and points tests produce) so assertions on audit
// readback see only the test's own events.
func resetPointsTables(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	cleanup := func() {
		ctx := context.Background()
		if _, err := pool.Exec(ctx, "DELETE FROM points_ledger"); err != nil {
			t.Errorf("reset points_ledger: %v", err)
		}
		if _, err := pool.Exec(ctx, "DELETE FROM audit_events WHERE event_type LIKE 'points.transfer.%'"); err != nil {
			t.Errorf("reset points.transfer audit_events: %v", err)
		}
	}
	cleanup()
	t.Cleanup(cleanup)
}

// commEnv is magpieEnv with the local E2E host gateway suffix configured.
func commEnv(t *testing.T, pool *pgxpool.Pool) *testEnv {
	t.Helper()
	t.Setenv("AUTH_SECRET", testAuthSecret)
	provider := testChatOIDCProvider(t, pool)
	return newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com", "http://localhost:8090"}
		cfg.OIDC = provider
		cfg.HostGatewaySuffix = ".user.chat.fde2e.localhost"
	})
}

// seedCommUser creates a chat-authorized external account bound to a Magpie
// key with the given balance and returns its chat Bearer token.
func seedCommUser(t *testing.T, f *commFixture, username string, balance int) commUser {
	t.Helper()
	id := seedExternalChatAccount(t, f.pool, accountSeed{Username: username, Password: "comm user password 123"})
	keyID := "mk-" + username
	cost := float64(balance) / 100
	if cost <= 0 {
		cost = 0.0001
	}
	if _, err := f.pool.Exec(context.Background(), `
INSERT INTO magpie_user_keys (account_id, service_id, magpie_key_id, magpie_key_name, magpie_key_masked, magpie_key_secret_sealed, group_key, balance_cents)
SELECT $1::uuid, s.id, $2, $2, $3, '\x01', 'normal', $4 FROM magpie_services s LIMIT 1`,
		id, keyID, "sk-magpie-key-…"+keyID[len(keyID)-4:], balance); err != nil {
		t.Fatalf("seed magpie binding %s: %v", username, err)
	}
	f.fake.mu.Lock()
	f.fake.keys = append(f.fake.keys, fakeMagpieKey{
		ID: keyID, Name: keyID, Masked: "sk-magpie-key-…" + keyID[len(keyID)-4:],
		Off: balance <= 0, Limit: &fakeLimit{Period: "total", Cost: cost}, Quotas: true,
	})
	f.fake.mu.Unlock()
	token := chatLoginForAccount(t, f.env, id)
	return commUser{id: id, token: token, username: username, fakeKeyID: keyID}
}

// wsURL turns the httptest server URL into ws://... for a path.
func wsURL(serverURL, path string) string {
	return "ws" + strings.TrimPrefix(serverURL, "http") + path
}

type wsClient struct {
	t       *testing.T
	conn    *websocket.Conn
	mu      sync.Mutex
	stashed [][]byte
	read    chan []byte
	errc    chan error
	stop    chan struct{}
}

func dialChatWS(t *testing.T, env *testEnv, token string) (*wsClient, *websocket.Conn, int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, wsURL(env.server.URL, "/api/chat/ws"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {"https://chat.fde2e.com"}},
	})
	if err != nil {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, nil, resp.StatusCode, string(body)
	}
	conn.SetReadLimit(8 << 20)
	hello := mustJSON(t, map[string]any{"type": "hello", "token": token})
	if err := conn.Write(ctx, websocket.MessageText, []byte(hello)); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	typ, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read hello reply: %v", err)
	}
	if typ != websocket.MessageText {
		t.Fatalf("hello reply type = %v", typ)
	}
	var reply map[string]any
	if err := json.Unmarshal(data, &reply); err != nil {
		t.Fatalf("hello reply JSON: %v (%s)", err, data)
	}
	if reply["type"] != "hello.ok" {
		t.Fatalf("hello reply = %v", reply)
	}
	c := &wsClient{t: t, conn: conn, read: make(chan []byte, 64), errc: make(chan error, 1), stop: make(chan struct{})}
	go func() {
		for {
			_, msg, readErr := conn.Read(context.Background())
			if readErr != nil {
				select {
				case c.errc <- readErr:
				default:
				}
				return
			}
			select {
			case c.read <- msg:
			case <-c.stop:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(c.stop)
		_ = conn.Close(websocket.StatusNormalClosure, "")
	})
	return c, conn, resp.StatusCode, ""
}

func (c *wsClient) send(v any) {
	c.t.Helper()
	payload, err := json.Marshal(v)
	if err != nil {
		c.t.Fatalf("marshal ws frame: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.conn.Write(ctx, websocket.MessageText, payload); err != nil {
		c.t.Fatalf("write ws frame: %v", err)
	}
}

func (c *wsClient) sendRaw(raw []byte) {
	c.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.conn.Write(ctx, websocket.MessageText, raw); err != nil {
		c.t.Fatalf("write raw ws frame: %v", err)
	}
}

// next returns the next message whose "type" matches (or any when wantType is
// ""). Non-matching messages are stashed so later waits can still see them.
func (c *wsClient) next(wantType string, timeout time.Duration) map[string]any {
	c.t.Helper()
	deadline := time.After(timeout)
	for {
		// Check stashed messages first.
		c.mu.Lock()
		for i, msg := range c.stashed {
			var obj map[string]any
			if err := json.Unmarshal(msg, &obj); err != nil {
				c.mu.Unlock()
				c.t.Fatalf("ws message JSON: %v (%s)", err, msg)
			}
			if obj["type"] == wantType || wantType == "" {
				c.stashed = append(c.stashed[:i], c.stashed[i+1:]...)
				c.mu.Unlock()
				return obj
			}
		}
		c.mu.Unlock()
		select {
		case msg := <-c.read:
			var obj map[string]any
			if err := json.Unmarshal(msg, &obj); err != nil {
				c.t.Fatalf("ws message JSON: %v (%s)", err, msg)
			}
			if obj["type"] == wantType || wantType == "" {
				return obj
			}
			c.mu.Lock()
			c.stashed = append(c.stashed, msg)
			c.mu.Unlock()
		case err := <-c.errc:
			c.t.Fatalf("ws closed while waiting for %q: %v", wantType, err)
		case <-deadline:
			c.t.Fatalf("timeout waiting for ws message type %q", wantType)
		}
	}
}

// waitWSClosed waits until the server-side hub no longer reports any live
// connection for accountID by polling a relay probe until it reports OFFLINE.
func waitWSClosed(t *testing.T, sender *wsClient, targetID string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for i := 0; time.Now().Before(deadline); i++ {
		reqID := fmt.Sprintf("probe-off-%d", i)
		sender.send(map[string]any{"type": "relay", "reqId": reqID, "toAccountId": targetID, "frame": map[string]any{"type": "x"}})
		res := sender.next("relay.result", 2*time.Second)
		if res["reqId"] == reqID && res["online"] == false && res["reason"] == "OFFLINE" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("account %s still online after close", targetID)
}

// ---------------------------------------------------------------------------
// WS handshake + relay
// ---------------------------------------------------------------------------

func TestChatWSHandshakeAuth(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	user := seedCommUser(t, f, "wsa"+randomSuffix(t)[:4], 0)

	// Bad token: close 4401.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL(f.env.server.URL, "/api/chat/ws"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {"https://chat.fde2e.com"}},
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	hello := mustJSON(t, map[string]any{"type": "hello", "token": "not-a-token"})
	if err := conn.Write(ctx, websocket.MessageText, []byte(hello)); err != nil {
		t.Fatalf("write bad hello: %v", err)
	}
	_, _, readErr := conn.Read(ctx)
	if status := websocket.CloseStatus(readErr); status != 4401 {
		t.Errorf("bad-token close status = %v, want 4401 (err %v)", status, readErr)
	}

	// Good token: hello.ok with account.
	c, _, status, _ := dialChatWS(t, f.env, user.token)
	if status != http.StatusSwitchingProtocols {
		t.Fatalf("unexpected dial status %d", status)
	}
	if c == nil {
		t.Fatal("ws client nil")
	}
}

// ---------------------------------------------------------------------------
// Relay: online / offline / self / invalid / rate limit / oversized
// ---------------------------------------------------------------------------

func TestChatWSRelay(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	a := seedCommUser(t, f, "rela"+randomSuffix(t)[:4], 0)
	b := seedCommUser(t, f, "relb"+randomSuffix(t)[:4], 0)
	wsA, _, _, _ := dialChatWS(t, f.env, a.token)
	wsB, _, _, _ := dialChatWS(t, f.env, b.token)

	// Unknown account -> relay.result delivered=false online=false E_VALIDATION.
	offlineID := randomUUIDv7Style(t)
	wsA.send(map[string]any{
		"type": "relay", "reqId": "r-offline", "toAccountId": offlineID,
		"frame": map[string]any{"type": "dm.message", "text": "hi"},
	})
	res := wsA.next("relay.result", 3*time.Second)
	if res["reqId"] != "r-offline" || res["delivered"] != false || res["reason"] != "E_VALIDATION" {
		t.Fatalf("relay to unknown account result = %v", res)
	}

	// Online target receives the frame and sender gets delivered=true.
	wsA.send(map[string]any{
		"type": "relay", "reqId": "r-online", "toAccountId": b.id,
		"frame": map[string]any{"type": "contact.hello", "nonce": "n1"},
	})
	got := wsB.next("relay", 3*time.Second)
	if got["fromAccountId"] != a.id {
		t.Errorf("relay fromAccountId = %v, want %s", got["fromAccountId"], a.id)
	}
	frameObj, _ := got["frame"].(map[string]any)
	if frameObj["type"] != "contact.hello" || frameObj["nonce"] != "n1" {
		t.Errorf("relayed frame = %v", got["frame"])
	}
	result := wsA.next("relay.result", 3*time.Second)
	if result["delivered"] != true || result["online"] != true {
		t.Errorf("online relay result = %v", result)
	}

	// Target connected then closed -> offline result (poll until unregistered).
	_ = wsB.conn.Close(websocket.StatusNormalClosure, "")
	waitWSClosed(t, wsA, b.id)
	wsA.send(map[string]any{
		"type": "relay", "reqId": "r-gone", "toAccountId": b.id,
		"frame": map[string]any{"type": "x"},
	})
	gone := wsA.next("relay.result", 3*time.Second)
	if gone["delivered"] != false || gone["online"] != false || gone["reason"] != "OFFLINE" {
		t.Errorf("offline relay result = %v", gone)
	}

	// Self relay -> E_VALIDATION result.
	wsA.send(map[string]any{
		"type": "relay", "reqId": "r-self", "toAccountId": a.id,
		"frame": map[string]any{"type": "x"},
	})
	self := wsA.next("relay.result", 3*time.Second)
	if self["delivered"] != false || self["reason"] != "E_VALIDATION" {
		t.Errorf("self relay result = %v", self)
	}

	// Malformed JSON message -> error frame E_VALIDATION.
	wsA.sendRaw([]byte(`{"type":"relay","reqId":"r-bad",`))
	bad := wsA.next("error", 3*time.Second)
	if bad["code"] != "E_VALIDATION" {
		t.Errorf("malformed relay message error = %v", bad)
	}
}

func TestChatWSRelayOversizedFrame(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	a := seedCommUser(t, f, "ovsa"+randomSuffix(t)[:4], 0)
	b := seedCommUser(t, f, "ovsb"+randomSuffix(t)[:4], 0)
	wsA, _, _, _ := dialChatWS(t, f.env, a.token)
	wsB, _, _, _ := dialChatWS(t, f.env, b.token)
	_ = wsB
	// A 6MiB+ frame exceeds the 6MiB frame cap -> E_VALIDATION (frame also stays
	// under the 8MiB read limit so the socket stays open).
	oversized := strings.Repeat("a", 6*1024*1024+128)
	wsA.send(map[string]any{
		"type": "relay", "reqId": "r-big", "toAccountId": b.id,
		"frame": map[string]any{"type": "dm.message", "data": oversized},
	})
	res := wsA.next("relay.result", 10*time.Second)
	if res["delivered"] != false || res["reason"] != "E_VALIDATION" {
		t.Errorf("oversized relay result = %v", res)
	}
}

func TestChatWSRelayRateLimit(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	a := seedCommUser(t, f, "rlta"+randomSuffix(t)[:4], 0)
	b := seedCommUser(t, f, "rltb"+randomSuffix(t)[:4], 0)
	env := f.env
	// Use a custom env with a tiny burst so the limiter trips deterministically.
	// Config is read at handler construction; rebuild a new env pointing at the
	// same DB with the same OIDC provider.
	limitedEnv := newTestEnv(t, f.pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com", "http://localhost:8090"}
		cfg.OIDC = env.oidc
		cfg.HostGatewaySuffix = ".user.chat.fde2e.localhost"
		cfg.CommRelayRateLimitPerMinute = 1
		cfg.CommRelayRateLimitBurst = 2
	})
	wsA, _, _, _ := dialChatWS(t, limitedEnv, a.token)
	wsB, _, _, _ := dialChatWS(t, limitedEnv, b.token)
	_ = wsB
	// Burst 2: two sends allowed, third hits the rate limit.
	for i := 0; i < 2; i++ {
		wsA.send(map[string]any{
			"type": "relay", "reqId": fmt.Sprintf("rl-%d", i), "toAccountId": b.id,
			"frame": map[string]any{"type": "x"},
		})
		res := wsA.next("relay.result", 3*time.Second)
		if res["reqId"] != fmt.Sprintf("rl-%d", i) {
			t.Fatalf("relay result %d = %v", i, res)
		}
	}
	wsA.send(map[string]any{
		"type": "relay", "reqId": "rl-2", "toAccountId": b.id,
		"frame": map[string]any{"type": "x"},
	})
	errObj := wsA.next("error", 3*time.Second)
	if errObj["code"] != "E_RATE_LIMITED" {
		t.Errorf("rate-limited relay error = %v, want E_RATE_LIMITED", errObj)
	}
}

// ---------------------------------------------------------------------------
// Channel: WS verification + subscribe fan-out + REST publish + SSE
// ---------------------------------------------------------------------------

func TestChatWSChannelPublishAndSubscribe(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	a := seedCommUser(t, f, "chca"+randomSuffix(t)[:4], 0)
	b := seedCommUser(t, f, "chcb"+randomSuffix(t)[:4], 0)
	c := seedCommUser(t, f, "chcc"+randomSuffix(t)[:4], 0)
	key := newCommSignKey(t)
	channel := key.channelID(t)

	wsA, _, _, _ := dialChatWS(t, f.env, a.token)
	wsB, _, _, _ := dialChatWS(t, f.env, b.token)
	wsC, _, _, _ := dialChatWS(t, f.env, c.token)

	wsB.send(map[string]any{"type": "channel.subscribe", "reqId": "s1", "channel": channel})
	subRes := wsB.next("channel.subscribe.result", 3*time.Second)
	if subRes["ok"] != true || subRes["online"] != true {
		t.Errorf("subscribe result = %v", subRes)
	}

	ts := time.Now().UnixMilli()
	frame := key.buildFrame(t, `{"type":"chat.message","body":"hello"}`, 1, ts)
	wsA.send(map[string]any{"type": "channel.publish", "reqId": "p1", "frame": json.RawMessage(frame)})
	pubRes := wsA.next("channel.publish.result", 3*time.Second)
	if pubRes["delivered"] != true || pubRes["online"] != true {
		t.Errorf("publish result = %v", pubRes)
	}
	pushed := wsB.next("channel.frame", 3*time.Second)
	if pushed["frame"] == nil {
		t.Errorf("channel.frame missing frame: %v", pushed)
	}
	// Non-subscriber C must NOT receive the channel.frame (short-window check).
	select {
	case msg := <-wsC.read:
		var obj map[string]any
		if err := json.Unmarshal(msg, &obj); err == nil && obj["type"] == "channel.frame" {
			t.Errorf("non-subscriber C received channel.frame: %v", obj)
		}
	default:
	}
	time.Sleep(150 * time.Millisecond)
	select {
	case msg := <-wsC.read:
		var obj map[string]any
		if err := json.Unmarshal(msg, &obj); err == nil && obj["type"] == "channel.frame" {
			t.Errorf("non-subscriber C received channel.frame: %v", obj)
		}
	default:
	}

	// Unsubscribe stops further fan-out.
	wsB.send(map[string]any{"type": "channel.unsubscribe", "reqId": "u1", "channel": channel})
	unsub := wsB.next("channel.unsubscribe.result", 3*time.Second)
	if unsub["ok"] != true {
		t.Errorf("unsubscribe result = %v", unsub)
	}
	wsA.send(map[string]any{"type": "channel.publish", "reqId": "p2", "frame": json.RawMessage(key.buildFrame(t, `{"n":2}`, 2, time.Now().UnixMilli()))})
	pub2 := wsA.next("channel.publish.result", 3*time.Second)
	if pub2["online"] != false || pub2["delivered"] != false {
		t.Errorf("publish after unsubscribe = %v", pub2)
	}
}

func TestChatWSChannelVerifyErrors(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	a := seedCommUser(t, f, "chva"+randomSuffix(t)[:4], 0)
	wsA, _, _, _ := dialChatWS(t, f.env, a.token)
	key := newCommSignKey(t)
	now := time.Now().UnixMilli()

	// Tampered payload -> signature invalid.
	frame := key.buildFrame(t, `{"body":"original"}`, 1, now)
	tampered := bytes.Replace(frame, []byte("original"), []byte("tampered"), 1)
	wsA.send(map[string]any{"type": "channel.publish", "reqId": "e1", "frame": json.RawMessage(tampered)})
	if errObj := wsA.next("error", 3*time.Second); errObj["code"] != "E_CHANNEL_SIGNATURE_INVALID" {
		t.Errorf("tampered frame error = %v, want E_CHANNEL_SIGNATURE_INVALID", errObj)
	}

	// Wrong channel derivation (valid signature for a different key's channel).
	other := newCommSignKey(t)
	wrong := key.buildFrame(t, `{"body":"x"}`, 1, now)
	wrong = bytes.Replace(wrong, []byte(key.channelID(t)), []byte(other.channelID(t)), 1)
	wsA.send(map[string]any{"type": "channel.publish", "reqId": "e2", "frame": json.RawMessage(wrong)})
	if errObj := wsA.next("error", 3*time.Second); errObj["code"] != "E_VALIDATION" {
		t.Errorf("channel derivation mismatch error = %v, want E_VALIDATION", errObj)
	}

	// Expired ts (>5min).
	old := key.buildFrame(t, `{"body":"x"}`, 1, now-6*60*1000)
	wsA.send(map[string]any{"type": "channel.publish", "reqId": "e3", "frame": json.RawMessage(old)})
	if errObj := wsA.next("error", 3*time.Second); errObj["code"] != "E_VALIDATION" {
		t.Errorf("expired ts error = %v, want E_VALIDATION", errObj)
	}

	// Broadcast/settings frame is a normal signed frame routed to subscribers.
	wsA.send(map[string]any{"type": "channel.subscribe", "reqId": "s", "channel": key.channelID(t)})
	wsA.next("channel.subscribe.result", 3*time.Second)
	settings := key.buildFrame(t, `{"type":"channel.settings","allow":["`+key.pubSign+`"],"ts":`+itoa64(now)+`}`, 2, now)
	wsA.send(map[string]any{"type": "channel.publish", "reqId": "p", "frame": json.RawMessage(settings)})
	wsA.next("channel.publish.result", 3*time.Second)
	settingsFrame := wsA.next("channel.frame", 3*time.Second)
	frameObj, _ := settingsFrame["frame"].(map[string]any)
	if frameObj["v"] != float64(1) {
		t.Errorf("settings frame = %v", settingsFrame["frame"])
	}
}

func TestChannelRESTAndSSE(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	a := seedCommUser(t, f, "resta"+randomSuffix(t)[:4], 0)
	b := seedCommUser(t, f, "restb"+randomSuffix(t)[:4], 0)
	key := newCommSignKey(t)
	channel := key.channelID(t)
	otherKey := newCommSignKey(t)
	otherChannel := otherKey.channelID(t)

	// SSE subscriber (B) for channel.
	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	req, err := http.NewRequestWithContext(sseCtx, http.MethodGet,
		f.env.server.URL+"/api/chat/channel/"+channel+"/subscribe", nil)
	if err != nil {
		t.Fatalf("build sse req: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("sse open: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("sse status = %d (%s)", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("sse content-type = %q", ct)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	readEvents := make(chan string, 16)
	go func() {
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "data:") || strings.HasPrefix(line, "id:") {
				readEvents <- line
			}
		}
	}()
	// Wait for initial comment flush and subscribe registration.
	time.Sleep(80 * time.Millisecond)

	// REST publish with matching publicKey succeeds and delivers to SSE.
	ts := time.Now().UnixMilli()
	frame := key.buildFrame(t, `{"type":"chat.message","body":"sse-hello"}`, 1, ts)
	pub := f.env.doAnon(t, http.MethodPost, "/api/chat/channel/"+channel, string(frame), tradeAuthHeaders(a.token))
	if pub.status != http.StatusOK {
		t.Fatalf("channel publish status = %d (body %s)", pub.status, pub.body)
	}
	pubBody := decode(t, pub.body)
	if pubBody["delivered"] != true || pubBody["online"] != true {
		t.Errorf("channel publish body = %v", pubBody)
	}

	// SSE receives event: channel-frame and its data (no id line).
	var eventName, dataLine string
	deadline := time.After(3 * time.Second)
	for eventName == "" || dataLine == "" {
		select {
		case line := <-readEvents:
			if strings.HasPrefix(line, "id:") {
				t.Errorf("channel SSE must not emit id lines, got %q", line)
			}
			if strings.HasPrefix(line, "event:") {
				eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			}
			if strings.HasPrefix(line, "data:") {
				dataLine = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			}
		case <-deadline:
			t.Fatalf("timeout waiting for channel SSE event (event=%q data=%q)", eventName, dataLine)
		}
	}
	if eventName != "channel-frame" {
		t.Errorf("event name = %q, want channel-frame", eventName)
	}
	var envelope struct {
		Frame struct {
			Channel string `json:"channel"`
		} `json:"frame"`
	}
	if err := json.Unmarshal([]byte(dataLine), &envelope); err != nil || envelope.Frame.Channel != channel {
		t.Errorf("channel SSE data = %q (err %v)", dataLine, err)
	}

	// REST publish with a different path publicKey than frame.channel -> 400.
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/channel/"+otherChannel, string(frame), tradeAuthHeaders(a.token)); res.status != http.StatusBadRequest {
		t.Errorf("mismatched publicKey status = %d, want 400 (body %s)", res.status, res.body)
	}
	// Tampered signature -> 401 E_CHANNEL_SIGNATURE_INVALID.
	badSig, _ := json.Marshal(map[string]any{
		"v": 1, "channel": channel, "seq": 2, "ts": ts,
		"payload":    json.RawMessage(`{"body":"tampered"}`),
		"signPubKey": key.pubSign,
		"sig":        base64.RawURLEncoding.EncodeToString(make([]byte, mldsa.MLDSA65SignatureSize)),
	})
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/channel/"+channel, string(badSig), tradeAuthHeaders(a.token)); res.status != http.StatusUnauthorized {
		t.Errorf("bad signature status = %d, want 401 (body %s)", res.status, res.body)
	}
	// Expired ts -> 400.
	expired := key.buildFrame(t, `{"body":"old"}`, 3, time.Now().Add(-10*time.Minute).UnixMilli())
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/channel/"+channel, string(expired), tradeAuthHeaders(a.token)); res.status != http.StatusBadRequest {
		t.Errorf("expired REST frame status = %d, want 400", res.status)
	}
	// Anonymous REST publish -> 401.
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/channel/"+channel, string(frame), nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous channel publish status = %d, want 401", res.status)
	}
	// A frame for another channel is not delivered to this SSE subscriber.
	otherFrame := otherKey.buildFrame(t, `{"body":"other"}`, 4, time.Now().UnixMilli())
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/channel/"+otherChannel, string(otherFrame), tradeAuthHeaders(a.token)); res.status != http.StatusOK {
		t.Fatalf("other channel publish status = %d", res.status)
	}
	select {
	case line := <-readEvents:
		if strings.HasPrefix(line, "data:") && strings.Contains(line, "other") {
			t.Errorf("SSE subscriber received frame for other channel: %q", line)
		}
	case <-time.After(200 * time.Millisecond):
	}
}

// ---------------------------------------------------------------------------
// Host gateway
// ---------------------------------------------------------------------------

func TestHostGateway(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	seller := seedCommUser(t, f, "host"+randomSuffix(t)[:4], 0)
	ghostUsername := "ghost" + randomSuffix(t)[:3]

	// No account -> 404 JSON with CORS.
	req404 := hostGatewayRequest(t, f.env, ghostUsername+".user.chat.fde2e.localhost", http.MethodGet, "/goods/", map[string]string{"Origin": "https://chat.fde2e.com"})
	doHostReq(t, f.env, req404)
	if req404.status != http.StatusNotFound {
		t.Errorf("unknown account status = %d (body %s)", req404.status, req404.body)
	}
	if req404.header.Get("Access-Control-Allow-Origin") != "https://chat.fde2e.com" {
		t.Errorf("404 ACAO = %q", req404.header.Get("Access-Control-Allow-Origin"))
	}

	// Account exists but no host connection -> 503 HOST_OFFLINE.
	offline := hostGatewayRequest(t, f.env, seller.username+".user.chat.fde2e.localhost", http.MethodGet, "/goods/", map[string]string{"Origin": "https://chat.fde2e.com"})
	doHostReq(t, f.env, offline)
	if offline.status != http.StatusServiceUnavailable || !strings.Contains(string(offline.body), "HOST_OFFLINE") {
		t.Errorf("offline host status = %d (body %s)", offline.status, offline.body)
	}
	if offline.header.Get("Access-Control-Allow-Origin") != "https://chat.fde2e.com" {
		t.Errorf("503 ACAO = %q", offline.header.Get("Access-Control-Allow-Origin"))
	}

	// OPTIONS preflight -> 204 without forwarding.
	pre := hostGatewayRequest(t, f.env, seller.username+".user.chat.fde2e.localhost", http.MethodOptions, "/goods/", map[string]string{"Origin": "https://chat.fde2e.com"})
	doHostReq(t, f.env, pre)
	if pre.status != http.StatusNoContent {
		t.Errorf("preflight status = %d, want 204", pre.status)
	}
	if pre.header.Get("Access-Control-Allow-Methods") == "" {
		t.Errorf("preflight missing allow-methods")
	}

	// Connect host client (seller) and register as host.
	ws, _, _, _ := dialChatWS(t, f.env, seller.token)
	ws.send(map[string]any{"type": "host.register"})
	reg := ws.next("host.register.result", 3*time.Second)
	if reg["ok"] != true {
		t.Fatalf("host.register result = %v", reg)
	}

	// Online: gateway forwards host.request; client responds with headers+body.
	var seenReq map[string]any
	var reqMu sync.Mutex
	go func() {
		for {
			msg := ws.next("host.request", 5*time.Second)
			reqMu.Lock()
			seenReq = msg
			reqMu.Unlock()
			reqID, _ := msg["reqId"].(string)
			body := base64.StdEncoding.EncodeToString([]byte(`{"items":[{"id":"p1","name":"Coffee","priceCents":500}],"total":1}`))
			ws.send(map[string]any{
				"type": "host.response", "reqId": reqID, "status": 200,
				"headers": map[string]any{
					"Content-Type":                "application/json",
					"Access-Control-Allow-Origin": "https://chat.fde2e.com",
					"Set-Cookie":                  "evil=1",
				},
				"bodyBase64": body,
			})
			return
		}
	}()
	online := hostGatewayRequest(t, f.env, seller.username+".user.chat.fde2e.localhost", http.MethodGet, "/goods/", map[string]string{
		"Origin": "https://chat.fde2e.com", "Accept": "application/json",
		"Cookie": "hive_session=secret", "Authorization": "Bearer secret",
	})
	doHostReq(t, f.env, online)
	if online.status != http.StatusOK {
		t.Fatalf("online host status = %d (body %s)", online.status, online.body)
	}
	if !strings.Contains(string(online.body), `"Coffee"`) {
		t.Errorf("online host body = %s", online.body)
	}
	if online.header.Get("Set-Cookie") != "" {
		t.Errorf("gateway forwarded Set-Cookie: %q", online.header.Get("Set-Cookie"))
	}
	if online.header.Get("Access-Control-Allow-Origin") != "https://chat.fde2e.com" {
		t.Errorf("online ACAO = %q", online.header.Get("Access-Control-Allow-Origin"))
	}
	reqMu.Lock()
	if seenReq != nil {
		headers, _ := seenReq["headers"].(map[string]any)
		for _, forbidden := range []string{"cookie", "authorization"} {
			if _, ok := headers[forbidden]; ok {
				t.Errorf("host.request leaked %s header: %v", forbidden, headers)
			}
		}
		if headers["accept"] != "application/json" {
			t.Errorf("host.request accept = %v", headers["accept"])
		}
		for _, required := range []string{"content-type", "origin", "accept"} {
			if _, ok := headers[required]; !ok {
				t.Errorf("host.request missing guaranteed header %q: %v", required, headers)
			}
		}
	}
	reqMu.Unlock()

	// Request body > 1MiB -> 413.
	big := strings.Repeat("x", 1<<20+16)
	tooBig := hostGatewayRequest(t, f.env, seller.username+".user.chat.fde2e.localhost", http.MethodPost, "/goods/1/orders", map[string]string{
		"Origin": "https://chat.fde2e.com", "Content-Type": "application/json",
	})
	tooBig.reqBody = big
	doHostReq(t, f.env, tooBig)
	if tooBig.status != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized host request status = %d, want 413", tooBig.status)
	}
}

func TestHostGatewayTimeout(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	seller := seedCommUser(t, f, "htmo"+randomSuffix(t)[:4], 0)
	// Env with short host timeout so the test is fast.
	shortEnv := newTestEnv(t, f.pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com", "http://localhost:8090"}
		cfg.OIDC = f.env.oidc
		cfg.HostGatewaySuffix = ".user.chat.fde2e.localhost"
		cfg.HostGatewayTimeout = 300 * time.Millisecond
	})
	ws, _, _, _ := dialChatWS(t, shortEnv, seller.token)
	ws.send(map[string]any{"type": "host.register"})
	ws.next("host.register.result", 3*time.Second)
	// Do not answer: gateway should time out 504 HOST_TIMEOUT.
	req := hostGatewayRequest(t, shortEnv, seller.username+".user.chat.fde2e.localhost", http.MethodGet, "/goods/", map[string]string{"Origin": "https://chat.fde2e.com"})
	doHostReq(t, shortEnv, req)
	if req.status != http.StatusGatewayTimeout || !strings.Contains(string(req.body), "HOST_TIMEOUT") {
		t.Errorf("timeout host status = %d (body %s)", req.status, req.body)
	}
	if req.header.Get("Access-Control-Allow-Origin") != "https://chat.fde2e.com" {
		t.Errorf("timeout ACAO = %q", req.header.Get("Access-Control-Allow-Origin"))
	}
}

type hostReqBuilder struct {
	host    string
	method  string
	path    string
	headers map[string]string
	reqBody string
	status  int
	header  http.Header
	body    []byte
}

// hostGatewayRequest builds a raw HTTP request whose Host header points at the
// user subdomain (httptest server URL uses 127.0.0.1, so the Host header is set
// explicitly).
func hostGatewayRequest(t *testing.T, env *testEnv, host, method, path string, headers map[string]string) *hostReqBuilder {
	t.Helper()
	return &hostReqBuilder{host: host, method: method, path: path, headers: headers}
}

func doHostReq(t *testing.T, env *testEnv, b *hostReqBuilder) {
	t.Helper()
	var reader io.Reader
	if b.reqBody != "" {
		reader = strings.NewReader(b.reqBody)
	}
	req, err := http.NewRequest(b.method, env.server.URL+b.path, reader)
	if err != nil {
		t.Fatalf("build host req: %v", err)
	}
	req.Host = b.host
	if b.reqBody != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range b.headers {
		req.Header.Set(k, v)
	}
	resp, err := env.client.Do(req)
	if err != nil {
		t.Fatalf("host req %s %s: %v", b.method, b.path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	b.status = resp.StatusCode
	b.header = resp.Header
	b.body = data
}

// ---------------------------------------------------------------------------
// Points ledger
// ---------------------------------------------------------------------------

func TestPointsMeAndUsers(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	alice := seedCommUser(t, f, "ptsa"+randomSuffix(t)[:4], 500)
	bob := seedCommUser(t, f, "ptsb"+randomSuffix(t)[:4], 0)

	res := f.env.doAnon(t, http.MethodGet, "/api/chat/points/me", "", tradeAuthHeaders(alice.token))
	if res.status != http.StatusOK {
		t.Fatalf("points/me status = %d (body %s)", res.status, res.body)
	}
	body := decode(t, res.body)
	points, _ := body["points"].(map[string]any)
	if points["balanceCents"] != float64(500) {
		t.Errorf("points/me balance = %v", points)
	}
	if _, has := body["trade"]; has {
		t.Error("points/me must not carry trade key fields")
	}
	if res := f.env.doAnon(t, http.MethodGet, "/api/chat/points/me", "", nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous points/me status = %d, want 401", res.status)
	}

	// users search by username prefix returns both accounts (active).
	search := f.env.doAnon(t, http.MethodGet, "/api/chat/users?q="+bob.username, "", tradeAuthHeaders(alice.token))
	if search.status != http.StatusOK {
		t.Fatalf("users search status = %d (body %s)", search.status, search.body)
	}
	searchBody := decode(t, search.body)
	items, _ := searchBody["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("users search items = %v", items)
	}
	item := items[0].(map[string]any)
	if item["accountId"] != bob.id || item["username"] != bob.username {
		t.Errorf("users search item = %v", item)
	}
	if res := f.env.doAnon(t, http.MethodGet, "/api/chat/users?q=", "", tradeAuthHeaders(alice.token)); res.status != http.StatusBadRequest {
		t.Errorf("empty q status = %d, want 400", res.status)
	}
}

func TestPointsTransferConfirmAtomic(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	alice := seedCommUser(t, f, "ptta"+suffix, 500)
	bob := seedCommUser(t, f, "pttb"+suffix, 0)

	// Create transfer.
	create := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 120, "memo": "coffee", "refId": "order-42",
		"idempotencyKey": "idem-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if create.status != http.StatusCreated {
		t.Fatalf("transfer create status = %d (body %s)", create.status, create.body)
	}
	intent := objectField(t, decode(t, create.body), "intent")
	intentID := stringField(t, intent, "id")
	if intent["status"] != "pending" || intent["memo"] != "coffee" || intent["refId"] != "order-42" {
		t.Errorf("created intent = %v", intent)
	}

	// Idempotency: same key returns same intent (200).
	replay := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 120, "memo": "coffee", "refId": "order-42",
		"idempotencyKey": "idem-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if replay.status != http.StatusOK {
		t.Fatalf("idempotent replay status = %d (body %s)", replay.status, replay.body)
	}
	if got := stringField(t, objectField(t, decode(t, replay.body), "intent"), "id"); got != intentID {
		t.Errorf("idempotent replay intent id = %q, want %q", got, intentID)
	}

	// A second, different pending transfer is refused 409 E_TRADE_ACTIVE_PENDING.
	pending := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 1, "idempotencyKey": "other-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if pending.status != http.StatusConflict {
		t.Errorf("second pending status = %d, want 409 (body %s)", pending.status, pending.body)
	}
	if code := stringField(t, decode(t, pending.body), "code"); code != "E_TRADE_ACTIVE_PENDING" {
		t.Errorf("second pending code = %q", code)
	}

	// Cancel it.
	cancel := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/cancel", "{}", tradeAuthHeaders(alice.token))
	if cancel.status != http.StatusOK {
		t.Fatalf("cancel status = %d (body %s)", cancel.status, cancel.body)
	}
	if got := objectField(t, decode(t, cancel.body), "intent")["status"]; got != "cancelled" {
		t.Errorf("cancel status field = %v", got)
	}
	// Confirming a cancelled intent -> 409 E_TRADE_INVALID_STATE.
	badState := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if badState.status != http.StatusConflict || stringField(t, decode(t, badState.body), "code") != "E_TRADE_INVALID_STATE" {
		t.Errorf("confirm cancelled status = %d (body %s)", badState.status, badState.body)
	}

	// New transfer and confirm.
	create2 := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 120, "memo": "coffee2", "kind": "payment", "refId": "order-43",
		"idempotencyKey": "idem2-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if create2.status != http.StatusCreated {
		t.Fatalf("second create status = %d (body %s)", create2.status, create2.body)
	}
	intent2 := objectField(t, decode(t, create2.body), "intent")
	intent2ID := stringField(t, intent2, "id")
	// Only the sender can confirm (bob gets 404).
	if res := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intent2ID+"/confirm", "{}", tradeAuthHeaders(bob.token)); res.status != http.StatusNotFound {
		t.Errorf("non-sender confirm status = %d, want 404", res.status)
	}
	confirm := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intent2ID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if confirm.status != http.StatusOK {
		t.Fatalf("confirm status = %d (body %s)", confirm.status, confirm.body)
	}
	confirmBody := decode(t, confirm.body)
	confirmedIntent := objectField(t, confirmBody, "intent")
	if confirmedIntent["status"] != "completed" || confirmedIntent["completedAt"] == nil {
		t.Errorf("confirmed intent = %v", confirmedIntent)
	}
	if pointsObj, _ := confirmBody["points"].(map[string]any); pointsObj["balanceCents"] != float64(380) {
		t.Errorf("confirm points = %v", confirmBody["points"])
	}
	ledger, _ := confirmBody["ledger"].([]any)
	if len(ledger) != 1 {
		t.Fatalf("confirm ledger = %v", confirmBody["ledger"])
	}
	ledgerEntry := ledger[0].(map[string]any)
	if ledgerEntry["deltaCents"] != float64(-120) || ledgerEntry["memo"] != "coffee2" || ledgerEntry["refId"] != "order-43" ||
		ledgerEntry["reason"] != "payment" || ledgerEntry["counterpartyAccountId"] != bob.id {
		t.Errorf("confirm ledger entry = %v", ledgerEntry)
	}

	// Balances in DB.
	if bal := tradeBalance(t, f.pool, alice.id); bal != 380 {
		t.Errorf("alice balance = %d, want 380", bal)
	}
	if bal := tradeBalance(t, f.pool, bob.id); bal != 120 {
		t.Errorf("bob balance = %d, want 120", bal)
	}
	// Two ledger rows with memo.
	if n := countRows(t, f.pool, `SELECT count(*) FROM points_ledger WHERE ref_id = $1 AND memo = 'coffee2'`, "order-43"); n != 2 {
		t.Errorf("ledger rows with memo = %d, want 2", n)
	}
	// Gateway synced: alice cap 3.80, bob cap 1.20 on.
	if key, ok := tradeFakeKey(t, f.fake, alice.fakeKeyID); !ok || key.Limit == nil || key.Limit.Cost != 3.80 {
		t.Errorf("alice gateway key after confirm = %+v", key)
	}
	if key, ok := tradeFakeKey(t, f.fake, bob.fakeKeyID); !ok || key.Limit == nil || key.Limit.Cost != 1.20 {
		t.Errorf("bob gateway key after confirm = %+v", key)
	}

	// Duplicate confirm -> 409 and no double debit.
	dup := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intent2ID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if dup.status != http.StatusConflict {
		t.Errorf("duplicate confirm status = %d, want 409", dup.status)
	}
	if bal := tradeBalance(t, f.pool, alice.id); bal != 380 {
		t.Errorf("alice balance after duplicate confirm = %d, want 380", bal)
	}

	// Ledger endpoint pagination: alice sees 1 entry with memo/counterparty.
	ledgerRes := f.env.doAnon(t, http.MethodGet, "/api/chat/points/ledger?limit=10", "", tradeAuthHeaders(alice.token))
	if ledgerRes.status != http.StatusOK {
		t.Fatalf("ledger status = %d (body %s)", ledgerRes.status, ledgerRes.body)
	}
	ledgerBody := decode(t, ledgerRes.body)
	ledgerItems, _ := ledgerBody["items"].([]any)
	if len(ledgerItems) != 1 {
		t.Fatalf("ledger items = %v", ledgerItems)
	}
	item := ledgerItems[0].(map[string]any)
	if item["memo"] != "coffee2" || item["refId"] != "order-43" || item["counterpartyUsername"] != bob.username {
		t.Errorf("ledger item = %v", item)
	}
	if ledgerBody["total"] != float64(1) {
		t.Errorf("ledger total = %v", ledgerBody["total"])
	}

	// Intents list is empty after confirm.
	intentsRes := f.env.doAnon(t, http.MethodGet, "/api/chat/points/intents", "", tradeAuthHeaders(alice.token))
	if intentsRes.status != http.StatusOK {
		t.Fatalf("intents status = %d", intentsRes.status)
	}
	if items, _ := decode(t, intentsRes.body)["items"].([]any); len(items) != 0 {
		t.Errorf("intents after confirm = %v", items)
	}
}

func TestPointsTransferInsufficientAndExpired(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	alice := seedCommUser(t, f, "ptia"+suffix, 10)
	bob := seedCommUser(t, f, "ptib"+suffix, 0)

	create := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 500, "idempotencyKey": "ins-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d (body %s)", create.status, create.body)
	}
	intentID := stringField(t, objectField(t, decode(t, create.body), "intent"), "id")
	res := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if res.status != http.StatusBadRequest || stringField(t, decode(t, res.body), "code") != "E_INSUFFICIENT_POINTS" {
		t.Errorf("insufficient confirm = %d (body %s), want 400 E_INSUFFICIENT_POINTS", res.status, res.body)
	}
	if bal := tradeBalance(t, f.pool, alice.id); bal != 10 {
		t.Errorf("alice balance after failed confirm = %d, want 10", bal)
	}

	// After an insufficient confirm the intent stays pending: it still blocks a
	// second transfer and can be cancelled.
	second := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 1, "idempotencyKey": "ins2-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if second.status != http.StatusConflict {
		t.Errorf("second pending after failed confirm status = %d, want 409", second.status)
	}
	cancel := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/cancel", "{}", tradeAuthHeaders(alice.token))
	if cancel.status != http.StatusOK {
		t.Fatalf("cancel status = %d (body %s)", cancel.status, cancel.body)
	}
	if r := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+randomUUIDv7Style(t)+"/cancel", "{}", tradeAuthHeaders(alice.token)); r.status != http.StatusNotFound {
		t.Errorf("cancel unknown status = %d, want 404", r.status)
	}
}

// TestPointsTransferExpired uses a short CommIntentTTL so the pending intent
// expires before confirm: confirm returns 409 E_TRADE_INTENT_EXPIRED, no debit,
// and the expired intent no longer blocks a new transfer.
func TestPointsTransferExpired(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	alice := seedCommUser(t, f, "ptea"+suffix, 100)
	bob := seedCommUser(t, f, "pteb"+suffix, 0)
	env := newTestEnv(t, f.pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com", "http://localhost:8090"}
		cfg.OIDC = f.env.oidc
		cfg.CommIntentTTL = 40 * time.Millisecond
	})
	create := env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 10, "idempotencyKey": "exp-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d (body %s)", create.status, create.body)
	}
	intentID := stringField(t, objectField(t, decode(t, create.body), "intent"), "id")
	time.Sleep(80 * time.Millisecond)
	confirm := env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if confirm.status != http.StatusConflict || stringField(t, decode(t, confirm.body), "code") != "E_TRADE_INTENT_EXPIRED" {
		t.Errorf("expired confirm = %d (body %s), want 409 E_TRADE_INTENT_EXPIRED", confirm.status, confirm.body)
	}
	if bal := tradeBalance(t, f.pool, alice.id); bal != 100 {
		t.Errorf("alice balance after expired confirm = %d, want 100", bal)
	}
	if n := countRows(t, f.pool, `SELECT count(*) FROM points_ledger WHERE account_id = $1::uuid`, alice.id); n != 0 {
		t.Errorf("ledger rows after expired confirm = %d, want 0", n)
	}
	// A new transfer is accepted because the expired one no longer blocks.
	next := env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 10, "idempotencyKey": "exp2-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if next.status != http.StatusCreated {
		t.Errorf("new transfer after expiry status = %d, want 201 (body %s)", next.status, next.body)
	}
}

// ---------------------------------------------------------------------------
// Admin points API new shape
// ---------------------------------------------------------------------------

func TestPointsAdminAPINewShape(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	alice := seedCommUser(t, f, "adma"+suffix, 300)
	bob := seedCommUser(t, f, "admb"+suffix, 0)
	create := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 100, "memo": "admin-memo", "idempotencyKey": "adm-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d (body %s)", create.status, create.body)
	}
	intentID := stringField(t, objectField(t, decode(t, create.body), "intent"), "id")
	confirm := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if confirm.status != http.StatusOK {
		t.Fatalf("confirm status = %d (body %s)", confirm.status, confirm.body)
	}

	// Admin console session is the adminEnv's cookie jar after chatAdminLogin.
	accounts := f.adminEnv.do(t, http.MethodGet, "/api/apps/points/accounts?q="+alice.username, "", nil)
	if accounts.status != http.StatusOK {
		t.Fatalf("admin accounts status = %d (body %s)", accounts.status, accounts.body)
	}
	acctBody := decode(t, accounts.body)
	acctItems, _ := acctBody["items"].([]any)
	if len(acctItems) != 1 {
		t.Fatalf("admin accounts items = %v", acctItems)
	}
	acct := acctItems[0].(map[string]any)
	for _, required := range []string{"accountId", "username", "displayName", "role", "status", "groupKey", "groupName",
		"balanceCents", "transferredInCents", "transferredOutCents", "transactionCount", "updatedAt"} {
		if _, ok := acct[required]; !ok {
			t.Errorf("admin accounts item missing %q: %v", required, acct)
		}
	}
	for _, removed := range []string{"keyRegistered", "keyFingerprint"} {
		if _, ok := acct[removed]; ok {
			t.Errorf("admin accounts item still carries %q", removed)
		}
	}

	txRes := f.adminEnv.do(t, http.MethodGet, "/api/apps/points/transactions?q=admin-memo", "", nil)
	if txRes.status != http.StatusOK {
		t.Fatalf("admin transactions status = %d (body %s)", txRes.status, txRes.body)
	}
	txBody := decode(t, txRes.body)
	txItems, _ := txBody["items"].([]any)
	if len(txItems) != 2 {
		t.Fatalf("admin transaction items (alice+bob rows) = %v", txItems)
	}
	tx := txItems[0].(map[string]any)
	for _, required := range []string{"id", "accountId", "accountUsername", "accountDisplayName", "deltaCents",
		"balanceAfterCents", "counterpartyAccountId", "counterpartyUsername", "reason", "refId", "memo", "createdAt"} {
		if _, ok := tx[required]; !ok {
			t.Errorf("admin transactions item missing %q: %v", required, tx)
		}
	}
	if tx["memo"] != "admin-memo" {
		t.Errorf("admin transactions memo = %v", tx["memo"])
	}
	// accountId + reason filters.
	filtered := f.adminEnv.do(t, http.MethodGet, "/api/apps/points/transactions?accountId="+alice.id+"&reason=transfer", "", nil)
	if filtered.status != http.StatusOK {
		t.Fatalf("filtered transactions status = %d", filtered.status)
	}
	if items, _ := decode(t, filtered.body)["items"].([]any); len(items) != 1 {
		t.Errorf("filtered items = %v", items)
	}
	if bad := f.adminEnv.do(t, http.MethodGet, "/api/apps/points/transactions?reason=bogus", "", nil); bad.status != http.StatusBadRequest {
		t.Errorf("bogus reason status = %d, want 400", bad.status)
	}

	stats := f.adminEnv.do(t, http.MethodGet, "/api/apps/points/stats", "", nil)
	if stats.status != http.StatusOK {
		t.Fatalf("stats status = %d (body %s)", stats.status, stats.body)
	}
	statsBody := decode(t, stats.body)
	for _, removed := range []string{"pendingIntents", "ordersPaid", "ordersDelivered"} {
		if _, ok := statsBody[removed]; ok {
			t.Errorf("stats still carries %q", removed)
		}
	}
	for _, required := range []string{"accountsTotal", "accountsBound", "totalPointsCents", "transferredInCents", "transferredOutCents", "transactionsTotal"} {
		if _, ok := statsBody[required]; !ok {
			t.Errorf("stats missing %q", required)
		}
	}
}

// ---------------------------------------------------------------------------
// Old routes removed (Alpha zero compatibility)
// ---------------------------------------------------------------------------

func TestOldChatRoutesRemoved(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	user := seedCommUser(t, f, "oldr"+randomSuffix(t)[:4], 0)
	headers := tradeAuthHeaders(user.token)
	removed := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/chat/trade/me"},
		{http.MethodGet, "/api/chat/trade/lookup?q=x"},
		{http.MethodPost, "/api/chat/trade/transfers"},
		{http.MethodGet, "/api/chat/trade/intents"},
		{http.MethodGet, "/api/chat/trade/products"},
		{http.MethodGet, "/api/chat/trade/orders"},
		{http.MethodGet, "/api/chat/events/subscriptions"},
		{http.MethodPost, "/api/chat/events/publish"},
		{http.MethodPost, "/api/chat/message-keys"},
		{http.MethodPost, "/api/chat/dm/relay"},
		{http.MethodGet, "/api/chat/dm/online?accountId=" + user.id},
	}
	for _, tc := range removed {
		res := f.env.doAnon(t, tc.method, tc.path, "{}", headers)
		if res.status != http.StatusNotFound {
			t.Errorf("%s %s status = %d, want 404 (old route must be removed)", tc.method, tc.path, res.status)
		}
	}
}

var _ = net.SplitHostPort
var _ = httptest.NewServer

// TestPointsStatsDailySeries covers GET /api/apps/points/stats?bucket=day:
// cross-day UTC buckets (ascending, empty days omitted), bucket sums ==
// rangeSummary, empty window -> series [], validation 400s, and admin-only
// 403 for non-admin callers (including bucket=day).
func TestPointsStatsDailySeries(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	alice := seedCommUser(t, f, "ptda"+suffix, 400)
	bob := seedCommUser(t, f, "ptdb"+suffix, 0)

	// One transfer = two ledger rows (alice -100, bob +100) on the same day.
	create := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 100, "memo": "stats-day", "idempotencyKey": "pst-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d (body %s)", create.status, create.body)
	}
	intentID := stringField(t, objectField(t, decode(t, create.body), "intent"), "id")
	confirm := f.env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/confirm", "{}", tradeAuthHeaders(alice.token))
	if confirm.status != http.StatusOK {
		t.Fatalf("confirm status = %d (body %s)", confirm.status, confirm.body)
	}
	// Spread the two ledger rows onto two non-adjacent UTC days (12-20 and
	// 12-22) so the series must split them and omit the empty 12-21 day.
	rows, err := f.pool.Query(context.Background(), `SELECT id::text, delta_cents FROM points_ledger WHERE memo = $1 ORDER BY delta_cents ASC LIMIT 2`, "stats-day")
	if err != nil {
		t.Fatalf("read ledger rows: %v", err)
	}
	ledgerIDs := make([]string, 0, 2)
	for rows.Next() {
		var id string
		var delta int
		if err := rows.Scan(&id, &delta); err != nil {
			t.Fatalf("scan ledger row: %v", err)
		}
		ledgerIDs = append(ledgerIDs, id)
	}
	rows.Close()
	if len(ledgerIDs) != 2 {
		t.Fatalf("ledger rows = %d, want 2", len(ledgerIDs))
	}
	for i, day := range []string{"2026-12-20T12:00:00Z", "2026-12-22T12:00:00Z"} {
		if _, err := f.pool.Exec(context.Background(),
			`UPDATE points_ledger SET created_at = $2::timestamptz WHERE id = $1::uuid`, ledgerIDs[i], day); err != nil {
			t.Fatalf("backdate ledger row %s: %v", ledgerIDs[i], err)
		}
	}

	// Non-admin session: 403 on bucket=day as well.
	plainEnv := commEnv(t, f.pool)
	plainName := "ptdp" + suffix
	plainPassword := "points plain password 123"
	seedAccount(t, f.pool, accountSeed{Username: plainName, Password: plainPassword})
	loginOK(t, plainEnv, plainName, plainPassword)
	if res := plainEnv.do(t, http.MethodGet, "/api/apps/points/stats?bucket=day", "", nil); res.status != http.StatusForbidden {
		t.Errorf("non-admin bucket=day status = %d, want 403 (body %s)", res.status, res.body)
	}

	// Validation 400s: bad bucket / bad from / from>to.
	for _, query := range []string{
		"bucket=week",
		"bucket=day&from=not-a-date",
		"bucket=day&from=2026-12-20T00:00:00Z&to=2026-12-19T00:00:00Z",
	} {
		res := f.adminEnv.do(t, http.MethodGet, "/api/apps/points/stats?"+query, "", nil)
		if res.status != http.StatusBadRequest {
			t.Errorf("stats %s status = %d, want 400 (body %s)", query, res.status, res.body)
		}
	}

	// Window spanning both rows: cross-day buckets ascending, sums == rangeSummary.
	statsPath := "/api/apps/points/stats?bucket=day&from=2026-12-19T00:00:00Z&to=2026-12-23T00:00:00Z"
	res := f.adminEnv.do(t, http.MethodGet, statsPath, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("stats status = %d (body %s)", res.status, res.body)
	}
	body := decode(t, res.body)
	// Old zero-storage fields still present; removed trade fields must not come back.
	for _, removed := range []string{"pendingIntents", "ordersPaid", "ordersDelivered"} {
		if _, ok := body[removed]; ok {
			t.Errorf("stats bucket=day resurrected removed field %q", removed)
		}
	}
	seriesRaw, ok := body["series"].([]any)
	if !ok {
		t.Fatalf("series missing: %s", res.body)
	}
	if len(seriesRaw) != 2 {
		t.Fatalf("series buckets = %d, want 2 (one row on 2026-12-20, one on 2026-12-22): %s", len(seriesRaw), res.body)
	}
	days := []string{seriesRaw[0].(map[string]any)["day"].(string), seriesRaw[1].(map[string]any)["day"].(string)}
	if days[0] != "2026-12-20" || days[1] != "2026-12-22" {
		t.Fatalf("series days = %v, want 2026-12-20 and 2026-12-22 ascending (empty 12-21 omitted)", days)
	}
	// One ledger row per day: 12-20 is the outgoing row (-100), 12-22 the incoming (+100).
	firstDay := seriesRaw[0].(map[string]any)
	lastDay := seriesRaw[1].(map[string]any)
	if firstDay["outflowCents"] != float64(100) || firstDay["inflowCents"] != float64(0) ||
		lastDay["inflowCents"] != float64(100) || lastDay["outflowCents"] != float64(0) {
		t.Errorf("per-day totals = first %v last %v, want out-only on 12-20 and in-only on 12-22", firstDay, lastDay)
	}
	var sumCount, sumIn, sumOut int64
	for _, raw := range seriesRaw {
		b := raw.(map[string]any)
		if _, isDay := b["day"]; !isDay {
			t.Fatalf("bucket missing day: %v", b)
		}
		sumCount += int64(b["count"].(float64))
		sumIn += int64(b["inflowCents"].(float64))
		sumOut += int64(b["outflowCents"].(float64))
	}
	rs, ok := body["rangeSummary"].(map[string]any)
	if !ok {
		t.Fatalf("rangeSummary missing: %s", res.body)
	}
	if int64(rs["count"].(float64)) != sumCount || int64(rs["inflowCents"].(float64)) != sumIn || int64(rs["outflowCents"].(float64)) != sumOut {
		t.Errorf("rangeSummary %v != bucket sums count=%d in=%d out=%d", rs, sumCount, sumIn, sumOut)
	}
	if sumCount != 2 || sumIn != 100 || sumOut != 100 {
		t.Errorf("window totals count/in/out = %d/%d/%d, want 2/100/100", sumCount, sumIn, sumOut)
	}

	// Empty window -> series: [] (present, not null/missing).
	emptyRes := f.adminEnv.do(t, http.MethodGet,
		"/api/apps/points/stats?bucket=day&from=2020-01-01T00:00:00Z&to=2020-01-02T00:00:00Z", "", nil)
	if emptyRes.status != http.StatusOK {
		t.Fatalf("empty window stats status = %d", emptyRes.status)
	}
	emptyBody := decode(t, emptyRes.body)
	emptySeries, ok := emptyBody["series"].([]any)
	if !ok || len(emptySeries) != 0 {
		t.Errorf("empty window series = %T %v (present empty array expected)", emptyBody["series"], emptyBody["series"])
	}

	// No bucket: legacy shape without series/rangeSummary.
	plainRes := f.adminEnv.do(t, http.MethodGet, "/api/apps/points/stats", "", nil)
	if plainRes.status != http.StatusOK {
		t.Fatalf("stats without bucket status = %d", plainRes.status)
	}
	plainBody := decode(t, plainRes.body)
	if _, has := plainBody["series"]; has {
		t.Errorf("no-bucket stats must not carry series: %s", plainRes.body)
	}
	if _, has := plainBody["rangeSummary"]; has {
		t.Errorf("no-bucket stats must not carry rangeSummary: %s", plainRes.body)
	}
}
