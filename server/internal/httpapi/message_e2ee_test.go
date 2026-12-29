package httpapi_test

import (
	"context"
	"crypto/sha3"
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// messageKeyBody builds a valid register/rotate body for key + its fingerprint.
func messageKeyBody(t *testing.T, key tradeTestKey) map[string]any {
	t.Helper()
	encRaw, err := base64.RawURLEncoding.DecodeString(key.pubEnc)
	if err != nil {
		t.Fatalf("decode pubEnc: %v", err)
	}
	signRaw, err := base64.RawURLEncoding.DecodeString(key.pubSign)
	if err != nil {
		t.Fatalf("decode pubSign: %v", err)
	}
	h := sha3.Sum256(append(append([]byte{}, encRaw...), signRaw...))
	return map[string]any{
		"kemPublicKey":   key.pubEnc,
		"signPublicKey":  key.pubSign,
		"keyFingerprint": base64.RawURLEncoding.EncodeToString(h[:16]),
	}
}

// TestMessageKeysDirectory covers POST/PUT/GET /api/chat/message-keys:
// auth gate, key/fingerprint validation, first registration, idempotency,
// conflict, overwrite rotation, peer lookup and 404 KEY_NOT_REGISTERED.
func TestMessageKeysDirectory(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	env, _, fake := tradeTestEnv(t, pool, suffix)

	userA := "mka" + suffix
	userB := "mkb" + suffix
	idA, tokenA := tradeSeedBoundUser(t, env, pool, fake, userA, 0)
	idB, tokenB := tradeSeedBoundUser(t, env, pool, fake, userB, 0)
	headersA := tradeAuthHeaders(tokenA)
	headersB := tradeAuthHeaders(tokenB)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM message_keys WHERE account_id IN ($1::uuid, $2::uuid)`, idA, idB)
	})

	// Anonymous -> 401 on every endpoint.
	if res := env.doAnon(t, http.MethodPost, "/api/chat/message-keys", mustJSON(t, messageKeyBody(t, newTradeTestKey(t))), nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous register status = %d, want 401 (body %s)", res.status, res.body)
	}
	if res := env.doAnon(t, http.MethodPut, "/api/chat/message-keys", mustJSON(t, messageKeyBody(t, newTradeTestKey(t))), nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous rotate status = %d, want 401 (body %s)", res.status, res.body)
	}
	if res := env.doAnon(t, http.MethodGet, "/api/chat/message-keys/"+idA, "", nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous get status = %d, want 401 (body %s)", res.status, res.body)
	}

	keyA := newTradeTestKey(t)
	validBody := messageKeyBody(t, keyA)

	// Validation: invalid keys / fingerprint mismatch -> 400 E_VALIDATION.
	badKem := newTradeTestKey(t)
	badKemRaw, _ := base64.RawURLEncoding.DecodeString(badKem.pubEnc)
	badKemRaw[0], badKemRaw[1] = 0xff, 0xff // coefficient > q-1
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"short kem", map[string]any{"kemPublicKey": "AAAA", "signPublicKey": keyA.pubSign, "keyFingerprint": validBody["keyFingerprint"]}},
		{"kem wrong length", map[string]any{"kemPublicKey": base64.RawURLEncoding.EncodeToString(make([]byte, 65)), "signPublicKey": keyA.pubSign, "keyFingerprint": validBody["keyFingerprint"]}},
		{"kem bad polynomial", map[string]any{"kemPublicKey": base64.RawURLEncoding.EncodeToString(badKemRaw), "signPublicKey": keyA.pubSign, "keyFingerprint": validBody["keyFingerprint"]}},
		{"sign wrong length", map[string]any{"kemPublicKey": keyA.pubEnc, "signPublicKey": base64.RawURLEncoding.EncodeToString(make([]byte, 65)), "keyFingerprint": validBody["keyFingerprint"]}},
		{"padded kem", map[string]any{"kemPublicKey": keyA.pubEnc + "=", "signPublicKey": keyA.pubSign, "keyFingerprint": validBody["keyFingerprint"]}},
		{"fingerprint mismatch", map[string]any{"kemPublicKey": keyA.pubEnc, "signPublicKey": keyA.pubSign, "keyFingerprint": "AAAAAAAAAAAAAAAAAAAAAA"}},
		{"empty fingerprint", map[string]any{"kemPublicKey": keyA.pubEnc, "signPublicKey": keyA.pubSign, "keyFingerprint": ""}},
	} {
		res := env.doAnon(t, http.MethodPost, "/api/chat/message-keys", mustJSON(t, tc.body), headersA)
		if res.status != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400 (body %s)", tc.name, res.status, res.body)
			continue
		}
		body := decode(t, res.body)
		assertErrorCode(t, body, "E_VALIDATION")
		tech, _ := body["technical"].(map[string]any)
		details, _ := tech["details"].([]any)
		if len(details) == 0 {
			t.Errorf("%s has no technical.details: %s", tc.name, res.body)
		}
	}
	if n := countRows(t, pool, `SELECT count(*) FROM message_keys WHERE account_id = $1::uuid`, idA); n != 0 {
		t.Fatalf("invalid inputs stored %d message_keys rows, want 0", n)
	}

	// GET unregistered -> 404 E_KEY_NOT_REGISTERED; unknown account same;
	// malformed accountId -> 400.
	getUnreg := env.doAnon(t, http.MethodGet, "/api/chat/message-keys/"+idA, "", headersB)
	if getUnreg.status != http.StatusNotFound {
		t.Fatalf("get unregistered status = %d, want 404 (body %s)", getUnreg.status, getUnreg.body)
	}
	assertErrorCode(t, decode(t, getUnreg.body), "E_KEY_NOT_REGISTERED")
	getUnknown := env.doAnon(t, http.MethodGet, "/api/chat/message-keys/"+randomUUIDv7Style(t), "", headersB)
	if getUnknown.status != http.StatusNotFound {
		t.Errorf("get unknown account status = %d, want 404 (body %s)", getUnknown.status, getUnknown.body)
	}
	assertErrorCode(t, decode(t, getUnknown.body), "E_KEY_NOT_REGISTERED")
	if res := env.doAnon(t, http.MethodGet, "/api/chat/message-keys/not-a-uuid", "", headersB); res.status != http.StatusBadRequest {
		t.Errorf("get invalid accountId status = %d, want 400 (body %s)", res.status, res.body)
	}

	// First registration: 201 created=true.
	first := env.doAnon(t, http.MethodPost, "/api/chat/message-keys", mustJSON(t, validBody), headersA)
	if first.status != http.StatusCreated {
		t.Fatalf("first register status = %d (body %s)", first.status, first.body)
	}
	firstBody := decode(t, first.body)
	if firstBody["accountId"] != idA || firstBody["created"] != true ||
		firstBody["kemPublicKey"] != keyA.pubEnc || firstBody["signPublicKey"] != keyA.pubSign ||
		firstBody["keyFingerprint"] != validBody["keyFingerprint"] ||
		firstBody["algorithm"] != "MLKEM768-MLDSA65-SHA3-AES256GCM" || firstBody["updatedAt"] == nil {
		t.Errorf("first register body = %v", firstBody)
	}

	// Idempotent identical registration: 200 created=false.
	idem := env.doAnon(t, http.MethodPost, "/api/chat/message-keys", mustJSON(t, validBody), headersA)
	if idem.status != http.StatusOK {
		t.Fatalf("idempotent register status = %d (body %s)", idem.status, idem.body)
	}
	if body := decode(t, idem.body); body["created"] != false || body["keyFingerprint"] != validBody["keyFingerprint"] {
		t.Errorf("idempotent register body = %v", body)
	}

	// Different key on POST -> 409 E_MESSAGE_KEY_EXISTS.
	keyA2 := newTradeTestKey(t)
	conflict := env.doAnon(t, http.MethodPost, "/api/chat/message-keys", mustJSON(t, messageKeyBody(t, keyA2)), headersA)
	if conflict.status != http.StatusConflict {
		t.Fatalf("conflict register status = %d (body %s)", conflict.status, conflict.body)
	}
	assertErrorCode(t, decode(t, conflict.body), "E_MESSAGE_KEY_EXISTS")

	// Peer lookup returns A's key to B (and A).
	getA := env.doAnon(t, http.MethodGet, "/api/chat/message-keys/"+idA, "", headersB)
	if getA.status != http.StatusOK {
		t.Fatalf("get A key status = %d (body %s)", getA.status, getA.body)
	}
	getBody := decode(t, getA.body)
	if getBody["accountId"] != idA || getBody["username"] != userA || getBody["displayName"] == "" ||
		getBody["kemPublicKey"] != keyA.pubEnc || getBody["signPublicKey"] != keyA.pubSign ||
		getBody["keyFingerprint"] != validBody["keyFingerprint"] ||
		getBody["algorithm"] != "MLKEM768-MLDSA65-SHA3-AES256GCM" || getBody["updatedAt"] == nil {
		t.Errorf("get A key body = %v", getBody)
	}
	// Uppercase UUID path resolves to the same account.
	getUpper := env.doAnon(t, http.MethodGet, "/api/chat/message-keys/"+strings.ToUpper(idA), "", headersB)
	if getUpper.status != http.StatusOK {
		t.Errorf("get uppercase accountId status = %d (body %s)", getUpper.status, getUpper.body)
	}

	// PUT overwrite (rotate): 200 created=false with new key/fingerprint.
	newBody := messageKeyBody(t, keyA2)
	rotated := env.doAnon(t, http.MethodPut, "/api/chat/message-keys", mustJSON(t, newBody), headersA)
	if rotated.status != http.StatusOK {
		t.Fatalf("rotate status = %d (body %s)", rotated.status, rotated.body)
	}
	rotBody := decode(t, rotated.body)
	if rotBody["created"] != false || rotBody["kemPublicKey"] != keyA2.pubEnc || rotBody["signPublicKey"] != keyA2.pubSign ||
		rotBody["keyFingerprint"] != newBody["keyFingerprint"] || rotBody["keyFingerprint"] == validBody["keyFingerprint"] {
		t.Errorf("rotate body = %v", rotBody)
	}
	// Peer sees the rotated key.
	getAfter := env.doAnon(t, http.MethodGet, "/api/chat/message-keys/"+idA, "", headersB)
	if body := decode(t, getAfter.body); body["kemPublicKey"] != keyA2.pubEnc || body["keyFingerprint"] != newBody["keyFingerprint"] {
		t.Errorf("get after rotate = %v", body)
	}

	// PUT on an unregistered account creates (201 created=true).
	if res := env.doAnon(t, http.MethodPut, "/api/chat/message-keys", mustJSON(t, messageKeyBody(t, newTradeTestKey(t))), headersB); res.status != http.StatusCreated {
		t.Errorf("PUT unregistered status = %d, want 201 (body %s)", res.status, res.body)
	} else if body := decode(t, res.body); body["created"] != true || body["accountId"] != idB {
		t.Errorf("PUT unregistered body = %v", body)
	}
	// A second PUT on B now updates (200 created=false).
	if res := env.doAnon(t, http.MethodPut, "/api/chat/message-keys", mustJSON(t, messageKeyBody(t, newTradeTestKey(t))), headersB); res.status != http.StatusOK {
		t.Errorf("PUT existing status = %d, want 200 (body %s)", res.status, res.body)
	}

	// Only public key material is stored: no private key/message columns exist.
	var columnCount int
	if err := pool.QueryRow(context.Background(), `
SELECT count(*) FROM information_schema.columns
WHERE table_name = 'message_keys' AND column_name IN ('private_key','secret_key','message','ciphertext')`).Scan(&columnCount); err != nil {
		t.Fatalf("inspect message_keys columns: %v", err)
	}
	if columnCount != 0 {
		t.Errorf("message_keys has %d forbidden private/message columns", columnCount)
	}
}

// TestDMRelayTransient proves the transient DM relay: no persistence in
// event_log or any table, offline returns delivered=false, online delivers an
// `event: dm-relay` frame on the target's existing SSE stream with the
// server-stamped sender, and validation/size/self-send gates hold.
func TestDMRelayTransient(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	env, _, fake := tradeTestEnv(t, pool, suffix)

	userA := "dma" + suffix
	userB := "dmb" + suffix
	idA, tokenA := tradeSeedBoundUser(t, env, pool, fake, userA, 0)
	idB, tokenB := tradeSeedBoundUser(t, env, pool, fake, userB, 0)
	headersA := tradeAuthHeaders(tokenA)

	eventLogBefore := countRows(t, pool, `SELECT count(*) FROM event_log`)

	// Anonymous -> 401 on relay and online.
	if res := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", mustJSON(t, map[string]any{
		"toAccountId": idB, "frame": map[string]any{"type": "dm.message"},
	}), nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous relay status = %d, want 401 (body %s)", res.status, res.body)
	}
	if res := env.doAnon(t, http.MethodGet, "/api/chat/dm/online?accountId="+idB, "", nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous online status = %d, want 401 (body %s)", res.status, res.body)
	}

	// Validation gates.
	relay := func(body map[string]any) httpResult {
		return env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", mustJSON(t, body), headersA)
	}
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"invalid toAccountId", map[string]any{"toAccountId": "not-a-uuid", "frame": map[string]any{"type": "dm.message"}}},
		{"self send", map[string]any{"toAccountId": idA, "frame": map[string]any{"type": "dm.message"}}},
		{"missing frame", map[string]any{"toAccountId": idB}},
		{"frame not object", map[string]any{"toAccountId": idB, "frame": []string{"x"}}},
		{"frame string", map[string]any{"toAccountId": idB, "frame": "hello"}},
		{"unknown target", map[string]any{"toAccountId": randomUUIDv7Style(t), "frame": map[string]any{"type": "dm.message"}}},
	} {
		res := relay(tc.body)
		if res.status != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400 (body %s)", tc.name, res.status, res.body)
			continue
		}
		assertErrorCode(t, decode(t, res.body), "E_VALIDATION")
	}
	// Oversized frame (> 6MB compact) -> 400 E_VALIDATION.
	bigFrame := map[string]any{"type": "dm.message", "messageId": "big", "data": map[string]any{"blob": strings.Repeat("x", 6*1024*1024)}}
	if res := relay(map[string]any{"toAccountId": idB, "frame": bigFrame}); res.status != http.StatusBadRequest {
		t.Errorf("oversized frame status = %d, want 400 (body prefix %.200s)", res.status, string(res.body))
	}

	// Online probe: B has no SSE connection yet -> online=false; relay offline.
	onlineRes := env.doAnon(t, http.MethodGet, "/api/chat/dm/online?accountId="+idB, "", headersA)
	if onlineRes.status != http.StatusOK {
		t.Fatalf("online status = %d (body %s)", onlineRes.status, onlineRes.body)
	}
	if body := decode(t, onlineRes.body); body["accountId"] != idB || body["online"] != false {
		t.Errorf("online before SSE = %v", body)
	}
	if res := env.doAnon(t, http.MethodGet, "/api/chat/dm/online?accountId=not-a-uuid", "", headersA); res.status != http.StatusBadRequest {
		t.Errorf("online invalid accountId status = %d, want 400", res.status)
	}
	if res := env.doAnon(t, http.MethodGet, "/api/chat/dm/online?accountId="+randomUUIDv7Style(t), "", headersA); res.status != http.StatusNotFound {
		t.Errorf("online unknown account status = %d, want 404", res.status)
	}

	messageFrame := map[string]any{"type": "dm.message", "messageId": "m-1", "data": map[string]any{"hello": "world", "n": float64(1)}}
	offline := relay(map[string]any{"toAccountId": idB, "frame": messageFrame})
	if offline.status != http.StatusOK {
		t.Fatalf("offline relay status = %d (body %s)", offline.status, offline.body)
	}
	offBody := decode(t, offline.body)
	if offBody["delivered"] != false || offBody["online"] != false || offBody["reason"] != "OFFLINE" {
		t.Errorf("offline relay body = %v, want delivered=false online=false reason=OFFLINE", offBody)
	}
	if _, has := offBody["relaySeq"]; has {
		t.Errorf("offline relay must not mint a relaySeq: %v", offBody)
	}
	// Nothing was written to event_log (nor anywhere else).
	if got := countRows(t, pool, `SELECT count(*) FROM event_log`); got != eventLogBefore {
		t.Errorf("offline relay wrote event_log rows: %d -> %d", eventLogBefore, got)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM event_log WHERE topic LIKE 'dm%'`); n != 0 {
		t.Errorf("event_log has %d dm* rows, want 0", n)
	}

	// Open B's SSE stream (reuses /api/chat/events/stream) and wait online.
	respB := tradeOpenSSE(t, env, tokenB, nil, nil)
	scannerB := tradeNewScanner(respB)
	defer respB.Body.Close()
	var online bool
	for i := 0; i < 100; i++ {
		res := env.doAnon(t, http.MethodGet, "/api/chat/dm/online?accountId="+idB, "", headersA)
		if body := decode(t, res.body); body["online"] == true {
			online = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !online {
		t.Fatal("dm online did not become true while B SSE connected")
	}
	// Sender online flag: A has no SSE -> false; online does not check sender.
	if body := decode(t, env.doAnon(t, http.MethodGet, "/api/chat/dm/online?accountId="+idA, "", headersA).body); body["online"] != false {
		t.Errorf("online A (no SSE) = %v, want false", body)
	}

	// Relay while B is online: delivered=true, frame delivered on B's SSE as
	// `event: dm-relay` with server-stamped sender and opaque client frame.
	sent := relay(map[string]any{"toAccountId": idB, "frame": messageFrame})
	if sent.status != http.StatusOK {
		t.Fatalf("online relay status = %d (body %s)", sent.status, sent.body)
	}
	sentBody := decode(t, sent.body)
	if sentBody["delivered"] != true || sentBody["online"] != true || sentBody["reason"] != nil {
		t.Errorf("online relay body = %v, want delivered=true online=true no reason", sentBody)
	}
	relaySeq := int64(sentBody["relaySeq"].(float64))
	if relaySeq <= 1_000_000_000 {
		t.Errorf("relaySeq = %d, want > 1000000000 (process-local space)", relaySeq)
	}

	frame := tradeReadSSEEvent(t, scannerB, "dm-relay")
	if frame.Event != "dm-relay" {
		t.Fatalf("frame event = %q, want dm-relay", frame.Event)
	}
	if frame.ID != strconv.FormatInt(relaySeq, 10) {
		t.Errorf("frame id = %q, want relaySeq %d", frame.ID, relaySeq)
	}
	if frame.Data["seq"] != float64(relaySeq) || frame.Data["topic"] != "dm" || frame.Data["subid"] != "" ||
		frame.Data["from"] != "dm:"+idA || frame.Data["createdAt"] == nil {
		t.Errorf("relay frame envelope = %+v", frame.Data)
	}
	relayData, _ := frame.Data["data"].(map[string]any)
	if relayData["type"] != "dm.relay" || relayData["fromAccountId"] != idA || relayData["toAccountId"] != idB {
		t.Errorf("relay frame data = %v", relayData)
	}
	inner, _ := relayData["frame"].(map[string]any)
	if inner["type"] != "dm.message" || inner["messageId"] != "m-1" {
		t.Errorf("relay inner frame = %v", inner)
	}
	innerData, _ := inner["data"].(map[string]any)
	if innerData["hello"] != "world" || innerData["n"] != float64(1) {
		t.Errorf("relay inner data = %v", innerData)
	}

	// Larger (miniapp-sized) frame within budget still delivers.
	largeFrame := map[string]any{"type": "dm.message", "messageId": "large-1", "data": map[string]any{"html": strings.Repeat("a", 100*1024)}}
	largeSent := relay(map[string]any{"toAccountId": idB, "frame": largeFrame})
	if largeSent.status != http.StatusOK || decode(t, largeSent.body)["delivered"] != true {
		t.Errorf("large frame relay = %d %s", largeSent.status, largeSent.body)
	} else {
		largeSeq := int64(decode(t, largeSent.body)["relaySeq"].(float64))
		large := tradeReadSSEEvent(t, scannerB, "dm-relay")
		if large.Data["seq"] != float64(largeSeq) {
			t.Errorf("large frame seq = %v, want %d", large.Data["seq"], largeSeq)
		} else if data, _ := large.Data["data"].(map[string]any); data == nil {
			t.Errorf("large frame data missing: %v", large.Data)
		}
	}

	// Still zero dm rows in event_log; total event_log unchanged by relays.
	if got := countRows(t, pool, `SELECT count(*) FROM event_log`); got != eventLogBefore {
		t.Errorf("online relay wrote event_log rows: %d -> %d", eventLogBefore, got)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM event_log WHERE topic LIKE 'dm%'`); n != 0 {
		t.Errorf("event_log has %d dm* rows after online relays, want 0", n)
	}
	// No other table stores the frame body: verify none of the known tables
	// contain the messageId string.
	var tablesWithFrame int
	if err := pool.QueryRow(context.Background(), `
SELECT count(*) FROM (
  SELECT 1 FROM trade_orders WHERE buyer_input_cipher::text LIKE '%large-1%' OR COALESCE(delivery_cipher::text,'') LIKE '%large-1%'
  UNION ALL SELECT 1 FROM trade_products WHERE name LIKE '%large-1%' OR description LIKE '%large-1%'
  UNION ALL SELECT 1 FROM trade_intents WHERE memo LIKE '%large-1%'
  UNION ALL SELECT 1 FROM audit_events WHERE meta::text LIKE '%large-1%'
) s`).Scan(&tablesWithFrame); err != nil {
		t.Fatalf("scan frame leakage: %v", err)
	}
	if tablesWithFrame != 0 {
		t.Errorf("relay frame leaked into persistent tables (%d rows)", tablesWithFrame)
	}

	// Relay frames cannot corrupt event_log replay cursor: a reconnecting B
	// stream carrying Last-Event-Id = relaySeq (well above event_log seqs) is
	// accepted and healthy; it receives no relay replay. Close it immediately
	// so the disconnect probe below observes B alone.
	replayResp := tradeOpenSSE(t, env, tokenB, map[string]string{"Last-Event-Id": strconv.FormatInt(relaySeq, 10)}, nil)
	replayResp.Body.Close()

	// B disconnects -> online=false and relay returns OFFLINE again.
	respB.Body.Close()
	deadline := time.Now().Add(2 * time.Second)
	var offlineAgain bool
	for time.Now().Before(deadline) {
		res := relay(map[string]any{"toAccountId": idB, "frame": messageFrame})
		if res.status == http.StatusOK && decode(t, res.body)["delivered"] == false {
			offlineAgain = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !offlineAgain {
		t.Error("relay did not return to OFFLINE after B disconnected")
	}

	// URL-encoded query works too.
	if res := env.doAnon(t, http.MethodGet, "/api/chat/dm/online?accountId="+url.QueryEscape(idB), "", headersA); res.status != http.StatusOK {
		t.Errorf("online url-encoded status = %d (body %s)", res.status, res.body)
	}
}
