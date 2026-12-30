package httpapi_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha3"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// relayTestMaxBody mirrors the production relay body cap (raw frame 6MiB +
// 64KiB wrapper slack) for tests in this external package.
const relayTestMaxBody = 6*1024*1024 + 64*1024

// relayTestMaxFrame / relayTestMaxLines mirror the production frame byte cap
// and SSE line-amplification limit for tests in this external package.
const relayTestMaxFrame = 6 * 1024 * 1024
const relayTestMaxLines = 1024
const relayTestRateBurst = 60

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

// mustJSONNoHTMLEscape encodes v like mustJSON but without HTML escaping
// (`<`/`>`/`&` stay literal), used to build large miniapp HTML frames.
func mustJSONNoHTMLEscape(t *testing.T, value any) string {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		t.Fatalf("encode JSON: %v", err)
	}
	return strings.TrimRight(buf.String(), "\n")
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

// tradeOpenSSERetry opens an SSE stream, retrying while a previous connection
// of the same account is still unregistering (per-account SSE connection cap
// returns 429 until the closed stream is cleaned up by the server).
func tradeOpenSSERetry(t *testing.T, env *testEnv, token string, headers map[string]string, query url.Values) *http.Response {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		req, err := http.NewRequest(http.MethodGet, sseURL(env.server.URL+"/api/chat/events/stream", query), nil)
		if err != nil {
			t.Fatalf("build sse request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
		if err != nil {
			t.Fatalf("open trade sse: %v", err)
		}
		if resp.StatusCode == http.StatusOK {
			return resp
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusTooManyRequests || time.Now().After(deadline) {
			t.Fatalf("trade sse retry status = %d, body %s", resp.StatusCode, body)
		}
		time.Sleep(25 * time.Millisecond)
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
		name       string
		body       map[string]any
		wantStatus int
	}{
		{"invalid toAccountId", map[string]any{"toAccountId": "not-a-uuid", "frame": map[string]any{"type": "dm.message"}}, http.StatusBadRequest},
		{"self send", map[string]any{"toAccountId": idA, "frame": map[string]any{"type": "dm.message"}}, http.StatusBadRequest},
		// frame is schema-required + type object: huma rejects before the handler.
		{"missing frame", map[string]any{"toAccountId": idB}, http.StatusUnprocessableEntity},
		{"frame not object", map[string]any{"toAccountId": idB, "frame": []string{"x"}}, http.StatusUnprocessableEntity},
		{"frame string", map[string]any{"toAccountId": idB, "frame": "hello"}, http.StatusUnprocessableEntity},
		{"frame null", map[string]any{"toAccountId": idB, "frame": nil}, http.StatusUnprocessableEntity},
		{"unknown target", map[string]any{"toAccountId": randomUUIDv7Style(t), "frame": map[string]any{"type": "dm.message"}}, http.StatusBadRequest},
	} {
		res := relay(tc.body)
		if res.status != tc.wantStatus {
			t.Errorf("%s status = %d, want %d (body %s)", tc.name, res.status, tc.wantStatus, res.body)
			continue
		}
		assertErrorCode(t, decode(t, res.body), "E_VALIDATION")
	}
	// Malformed JSON body -> 422 E_VALIDATION (handler/huma bounded parse).
	if res := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", `{"toAccountId":"`+idB+`","frame":{bad}}`, headersA); res.status != http.StatusUnprocessableEntity {
		t.Errorf("malformed JSON body status = %d, want 422 (body %.200s)", res.status, string(res.body))
	}
	// SkipValidateBody runtime-boundary cases must match the OpenAPI schema
	// (additionalProperties:false + required object, application/json) and the
	// contract: extra/duplicate top-level fields 422, null body 422, missing
	// toAccountId 422, non-JSON Content-Type 415.
	for _, tc := range []struct {
		name   string
		body   string
		status int
		header map[string]string
	}{
		{"extra top-level field", `{"toAccountId":"` + idB + `","frame":{"type":"dm.message"},"extra":true}`, http.StatusUnprocessableEntity, nil},
		{"duplicate top-level field", `{"toAccountId":"` + idB + `","toAccountId":"` + idB + `","frame":{"type":"dm.message"}}`, http.StatusUnprocessableEntity, nil},
		{"missing toAccountId", `{"frame":{"type":"dm.message"}}`, http.StatusUnprocessableEntity, nil},
		{"null body", `null`, http.StatusUnprocessableEntity, nil},
		{"array body", `[{"toAccountId":"` + idB + `","frame":{}}]`, http.StatusUnprocessableEntity, nil},
		{"text/plain content type", `{"toAccountId":"` + idB + `","frame":{"type":"dm.message"}}`, http.StatusUnsupportedMediaType, map[string]string{"Content-Type": "text/plain"}},
	} {
		res := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", tc.body, headersA)
		if tc.header != nil {
			// doAnon sets application/json first; re-send with the override header.
			req, reqErr := http.NewRequest(http.MethodPost, env.server.URL+"/api/chat/dm/relay", strings.NewReader(tc.body))
			if reqErr != nil {
				t.Fatalf("%s: build request: %v", tc.name, reqErr)
			}
			req.Header.Set("Authorization", headersA["Authorization"])
			for k, v := range tc.header {
				req.Header.Set(k, v)
			}
			resp, doErr := (&http.Client{Timeout: 10 * time.Second}).Do(req)
			if doErr != nil {
				t.Fatalf("%s: request: %v", tc.name, doErr)
			}
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			res = httpResult{status: resp.StatusCode, header: resp.Header, body: raw}
		}
		if res.status != tc.status {
			t.Errorf("%s status = %d, want %d (body %.200s)", tc.name, res.status, tc.status, string(res.body))
			continue
		}
		assertErrorCode(t, decode(t, res.body), "E_VALIDATION")
	}

	// Empty Content-Type is treated as application/json (documented): a valid
	// relay body with no Content-Type header still parses (200 OFFLINE here).
	emptyCTReq, ctErr := http.NewRequest(http.MethodPost, env.server.URL+"/api/chat/dm/relay",
		strings.NewReader(`{"toAccountId":"`+idB+`","frame":{"type":"dm.message","messageId":"no-ct"}}`))
	if ctErr != nil {
		t.Fatalf("build no-content-type request: %v", ctErr)
	}
	emptyCTReq.Header.Set("Authorization", headersA["Authorization"])
	emptyCTReq.Header.Del("Content-Type")
	emptyCTResp, ctDoErr := (&http.Client{Timeout: 10 * time.Second}).Do(emptyCTReq)
	if ctDoErr != nil {
		t.Fatalf("no-content-type request: %v", ctDoErr)
	}
	emptyCTBody, _ := io.ReadAll(emptyCTResp.Body)
	emptyCTResp.Body.Close()
	if emptyCTResp.StatusCode != http.StatusOK || decode(t, emptyCTBody)["reason"] != "OFFLINE" {
		t.Errorf("missing Content-Type status = %d body %.200s, want 200 OFFLINE (treated as application/json)", emptyCTResp.StatusCode, string(emptyCTBody))
	}
	// Unknown top-level key: 422 with a fixed message (must NOT echo the key).
	// (The 6MiB-key memory case lives in message_relay_memory_test.go.)
	unknownKeyResp := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay",
		`{"toAccountId":"`+idB+`","frame":{"type":"dm.message"},"secretKeyName":{"x":1}}`, headersA)
	if unknownKeyResp.status != http.StatusUnprocessableEntity {
		t.Errorf("unknown top-level key status = %d, want 422 (body %.200s)", unknownKeyResp.status, string(unknownKeyResp.body))
	} else {
		assertErrorCode(t, decode(t, unknownKeyResp.body), "E_VALIDATION")
		if strings.Contains(string(unknownKeyResp.body), "secretKeyName") {
			t.Errorf("unknown top-level key response echoed the key name: %.200s", string(unknownKeyResp.body))
		}
	}

	// Anonymous request with an over-cap body must be rejected 401 BEFORE body
	// parsing (auth middleware runs ahead of huma's body read).
	bigRaw := []byte(`{"toAccountId":"` + idB + `","frame":{"type":"dm.message","data":{"x":"` + strings.Repeat("x", relayTestMaxBody+1024) + `"}}}`)
	anonReq, _ := http.NewRequest(http.MethodPost, env.server.URL+"/api/chat/dm/relay", bytes.NewReader(bigRaw))
	anonReq.Header.Set("Content-Type", "application/json")
	start401 := time.Now()
	anonResp, anonErr := (&http.Client{Timeout: 10 * time.Second}).Do(anonReq)
	if anonErr != nil {
		t.Fatalf("anonymous 8MB relay: %v", anonErr)
	}
	anonBody, _ := io.ReadAll(anonResp.Body)
	anonResp.Body.Close()
	if anonResp.StatusCode != http.StatusUnauthorized {
		t.Errorf("anonymous over-cap body status = %d, want 401 (body prefix %.200s)", anonResp.StatusCode, string(anonBody))
	}
	assertErrorCode(t, decode(t, anonBody), "E_UNAUTHENTICATED")
	if elapsed := time.Since(start401); elapsed > 3*time.Second {
		t.Errorf("anonymous over-cap body took %v; body must not be parsed before 401", elapsed)
	}
	// Authenticated body > 6MiB+64KiB read cap -> 413.
	overBody := make([]byte, relayTestMaxBody+1024)
	for i := range overBody {
		overBody[i] = 'x'
	}
	overRes := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", `{"toAccountId":"`+idB+`","frame":{"pad":"`+string(overBody)+`"}}`, headersA)
	if overRes.status != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body status = %d, want 413 (body prefix %.200s)", overRes.status, string(overRes.body))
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
	// dm-relay frames must NOT emit an SSE `id:` line (browser EventSource
	// would store it as lastEventId and poison the event_log replay cursor).
	if frame.ID != "" {
		t.Errorf("dm-relay frame id = %q, want empty (no id line)", frame.ID)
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

	// A pretty-printed (raw JSON newline whitespace) frame must survive SSE
	// framing: the server emits one `data: ` line per payload line and the SSE
	// client reassembles with LF, so the target decodes intact JSON and the
	// sender reports delivered=true. Also verify raw wire bytes.
	prettyFrame := "{\n  \"type\": \"dm.message\",\n  \"messageId\": \"multi-1\",\n  \"data\": {\n    \"text\": \"line-a\\nline-b\",\n    \"n\": 2\n  }\n}"
	prettyBody := `{"toAccountId":"` + idB + `","frame":` + prettyFrame + `}`
	prettyRes := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", prettyBody, headersA)
	if prettyRes.status != http.StatusOK || decode(t, prettyRes.body)["delivered"] != true {
		t.Fatalf("multiline frame relay = %d %.300s", prettyRes.status, prettyRes.body)
	} else {
		prettySeq := int64(decode(t, prettyRes.body)["relaySeq"].(float64))
		pretty := tradeReadSSEEvent(t, scannerB, "dm-relay")
		if pretty.Data["seq"] != float64(prettySeq) {
			t.Fatalf("multiline frame seq = %v, want %d", pretty.Data["seq"], prettySeq)
		}
		if !strings.Contains(pretty.RawData, prettyFrame) {
			t.Errorf("multiline frame wire text did not preserve raw frame bytes; wire=%q", pretty.RawData)
		}
		if strings.Contains(pretty.RawData, "\n\n  \"messageId\"") || !strings.Contains(pretty.RawData, "\n  \"messageId\"") {
			t.Errorf("multiline frame wire line boundaries lost: %q", pretty.RawData)
		}
		pRelay, _ := pretty.Data["data"].(map[string]any)
		pInner, _ := pRelay["frame"].(map[string]any)
		if pInner["type"] != "dm.message" || pInner["messageId"] != "multi-1" {
			t.Errorf("multiline frame inner JSON truncated/corrupt: %v", pInner)
		}
		pData, _ := pInner["data"].(map[string]any)
		if pData["text"] != "line-a\nline-b" || pData["n"] != float64(2) {
			t.Errorf("multiline frame inner data = %v", pData)
		}
	}

	// CR / CRLF / blank-line pretty frames: SSE client reassembles data lines
	// with LF, so the payload's line endings normalize to LF and the JSON stays
	// valid. Wire-level: every payload line is `data: `-prefixed.
	for _, tc := range []struct {
		name  string
		body  string
		msgID string
	}{
		{
			name:  "CR-only pretty frame",
			body:  "{\r\"type\": \"dm.message\",\r\"messageId\": \"cr-1\",\r\"data\": {\r\"n\": 3\r}\r}",
			msgID: "cr-1",
		},
		{
			name:  "CRLF pretty frame",
			body:  "{\r\n\"type\": \"dm.message\",\r\n\"messageId\": \"crlf-1\",\r\n\"data\": {\r\n\"n\": 4\r\n}\r\n}",
			msgID: "crlf-1",
		},
		{
			name:  "blank lines inside pretty frame",
			body:  "{\n\n  \"type\": \"dm.message\",\n\n  \"messageId\": \"blank-1\",\n  \"data\": {\"n\": 5}\n\n}",
			msgID: "blank-1",
		},
	} {
		body := `{"toAccountId":"` + idB + `","frame":` + tc.body + `}`
		res := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", body, headersA)
		if res.status != http.StatusOK || decode(t, res.body)["delivered"] != true {
			t.Fatalf("%s relay = %d %.300s", tc.name, res.status, res.body)
		}
		seq := int64(decode(t, res.body)["relaySeq"].(float64))
		out := tradeReadSSEEvent(t, scannerB, "dm-relay")
		if out.Data["seq"] != float64(seq) {
			t.Fatalf("%s seq = %v, want %d", tc.name, out.Data["seq"], seq)
		}
		if strings.Contains(out.RawData, "\r") {
			t.Errorf("%s wire data still contains CR (must normalize line ends to LF): %q", tc.name, out.RawData)
		}
		pRelay, _ := out.Data["data"].(map[string]any)
		pInner, _ := pRelay["frame"].(map[string]any)
		if pInner["type"] != "dm.message" || pInner["messageId"] != tc.msgID {
			t.Errorf("%s inner frame = %v, want messageId %s", tc.name, pInner, tc.msgID)
		}
	}

	// SSE newline amplification limit: a frame full of newline whitespace would
	// otherwise emit a `data: ` line per line break (~7x wire) and burn CPU.
	// Frames with more than 1024 line breaks (CR/LF/CRLF) are rejected 400
	// E_VALIDATION before JSON validation; the valid 1024-line boundary passes.
	for _, tc := range []struct {
		name   string
		frame  string
		status int
	}{
		{"all LF near 6MiB", "{\"a\":1" + strings.Repeat("\n", relayTestMaxFrame-10) + "}", http.StatusBadRequest},
		{"all CR near 6MiB", "{\"a\":1" + strings.Repeat("\r", relayTestMaxFrame-10) + "}", http.StatusBadRequest},
		{"all CRLF near 6MiB", "{\"a\":1" + strings.Repeat("\r\n", (relayTestMaxFrame-10)/2) + "}", http.StatusBadRequest},
		{"valid JSON over line limit", "{\"a\":1" + strings.Repeat("\n", relayTestMaxLines) + "}", http.StatusBadRequest},
		{"valid JSON at line limit", "{" + strings.Repeat("\n", relayTestMaxLines-2) + "\"type\":\"dm.ping\"}", http.StatusOK},
	} {
		if len(tc.frame) > relayTestMaxFrame {
			t.Fatalf("%s frame len %d exceeds max frame", tc.name, len(tc.frame))
		}
		body := `{"toAccountId":"` + idB + `","frame":` + tc.frame + `}`
		res := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", body, headersA)
		if res.status != tc.status {
			t.Errorf("%s status = %d, want %d (body %.200s)", tc.name, res.status, tc.status, string(res.body))
			continue
		}
		if tc.status == http.StatusBadRequest {
			assertErrorCode(t, decode(t, res.body), "E_VALIDATION")
		}
	}
	// The at-limit frame above returns 200 (B is online) and queues one
	// dm-relay frame on B's stream; later reads filter by messageId/frame
	// content, so the extra queued frame is harmless.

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

	// Even if a stale client sends the relaySeq as Last-Event-Id (an old
	// client that stored the frame id, or a raw EventSource), the stream clamps
	// the cursor to the current event_log head and still receives REAL
	// trade-event frames live afterwards. Also verifies dm-relay frames carry
	// no SSE id line.
	if res := tradeSubscribe(t, env, tokenB, "dm-cursor-sub", "session:dmb", "session:dmb-cursor"); res.status != http.StatusCreated {
		t.Fatalf("B subscribe cursor topic status = %d (body %s)", res.status, res.body)
	}
	pollutedResp := tradeOpenSSERetry(t, env, tokenB, map[string]string{"Last-Event-Id": strconv.FormatInt(relaySeq, 10)}, nil)
	pollutedScanner := tradeNewScanner(pollutedResp)
	defer pollutedResp.Body.Close()
	// Send one relay frame on this connection: it arrives without id, does not
	// change lastEventId.
	if res := relay(map[string]any{"toAccountId": idB, "frame": messageFrame}); res.status != http.StatusOK || decode(t, res.body)["delivered"] != true {
		t.Fatalf("relay on polluted connection = %d %s", res.status, res.body)
	}
	pollutedRelay := tradeReadSSEEvent(t, pollutedScanner, "dm-relay")
	if pollutedRelay.ID != "" {
		t.Errorf("polluted connection dm-relay id = %q, want empty", pollutedRelay.ID)
	}
	pollutedResp.Body.Close()
	// Reopen with the relaySeq as Last-Event-Id and publish a real session
	// event: the clamped cursor must let the trade-event through.
	cursorResp := tradeOpenSSERetry(t, env, tokenB, map[string]string{"Last-Event-Id": strconv.FormatInt(relaySeq, 10)}, nil)
	cursorScanner := tradeNewScanner(cursorResp)
	defer cursorResp.Body.Close()
	pub := tradePublish(t, env, tokenB, "session:dmb-cursor", map[string]any{"cursor": "ok"})
	if pub.status != http.StatusOK {
		t.Fatalf("publish cursor topic status = %d (body %s)", pub.status, pub.body)
	}
	pubSeq := int64(decode(t, pub.body)["event"].(map[string]any)["seq"].(float64))
	cursorFrame := tradeReadSSEEvent(t, cursorScanner, "trade-event")
	if cursorFrame.Data["topic"] != "session:dmb-cursor" || cursorFrame.Data["subid"] != "dm-cursor-sub" {
		t.Errorf("trade-event after polluted cursor = %+v, want session:dmb-cursor", cursorFrame.Data)
	}
	if cursorFrame.ID != strconv.FormatInt(pubSeq, 10) {
		t.Errorf("trade-event id = %q, want %d", cursorFrame.ID, pubSeq)
	}
	// A trade-event published live while the old connection (already open with
	// the polluted cursor) is active is also delivered (not skipped by
	// frame.Seq <= since). Close the cursor connection first to keep B online
	// with one connection only? Not needed; both receive the account/session frames.
	cursorResp.Body.Close()
	// Re-receive live trade-event on the polluted connection opened before the
	// publish? It was closed; use pollutedConn2 opened with relaySeq and
	// publish after connect.
	polluted2 := tradeOpenSSERetry(t, env, tokenB, map[string]string{"Last-Event-Id": strconv.FormatInt(relaySeq, 10)}, nil)
	polluted2Scanner := tradeNewScanner(polluted2)
	defer polluted2.Body.Close()
	pubLive := tradePublish(t, env, tokenB, "session:dmb-cursor", map[string]any{"live": "ok"})
	if pubLive.status != http.StatusOK {
		t.Fatalf("publish live cursor topic status = %d (body %s)", pubLive.status, pubLive.body)
	}
	liveSeq := int64(decode(t, pubLive.body)["event"].(map[string]any)["seq"].(float64))
	liveFrame := tradeReadSSEEvent(t, polluted2Scanner, "trade-event")
	if liveFrame.Data["seq"] != float64(liveSeq) || liveFrame.Data["topic"] != "session:dmb-cursor" {
		t.Errorf("live trade-event after polluted cursor = %+v, want seq %d", liveFrame.Data, liveSeq)
	}
	polluted2.Body.Close()
	// Same clamping for the ?since= query parameter (contract promises both).
	sinceResp := tradeOpenSSERetry(t, env, tokenB, nil, url.Values{"since": {strconv.FormatInt(relaySeq, 10)}})
	sinceScanner := tradeNewScanner(sinceResp)
	defer sinceResp.Body.Close()
	pubSince := tradePublish(t, env, tokenB, "session:dmb-cursor", map[string]any{"since": "ok"})
	if pubSince.status != http.StatusOK {
		t.Fatalf("publish since cursor topic status = %d (body %s)", pubSince.status, pubSince.body)
	}
	sinceSeq := int64(decode(t, pubSince.body)["event"].(map[string]any)["seq"].(float64))
	sinceFrame := tradeReadSSEEvent(t, sinceScanner, "trade-event")
	if sinceFrame.Data["seq"] != float64(sinceSeq) || sinceFrame.Data["topic"] != "session:dmb-cursor" {
		t.Errorf("trade-event after polluted ?since= = %+v, want seq %d", sinceFrame.Data, sinceSeq)
	}
	sinceResp.Body.Close()

	// Persisted trade-event frames keep the baseline json.Marshal HTML escaping
	// (`<` -> \u003c) while dm-relay frames stay raw byte-for-byte.
	escPub := tradePublish(t, env, tokenB, "session:dmb-cursor", map[string]any{"html": "<b>&</b>"})
	if escPub.status != http.StatusOK {
		t.Fatalf("publish html topic status = %d (body %s)", escPub.status, escPub.body)
	}
	// Read the raw SSE data line on a fresh connection: the data JSON must
	// contain the escaped form, not a literal "<b>".
	escResp := tradeOpenSSERetry(t, env, tokenB, nil, url.Values{"since": {strconv.FormatInt(sinceSeq, 10)}})
	escScanner := tradeNewScanner(escResp)
	defer escResp.Body.Close()
	escFrame := tradeReadSSEEvent(t, escScanner, "trade-event")
	// Assert the REAL SSE wire bytes (RawData is the exact data field text read
	// from the response body), not a re-marshaled map: Go's json.Marshal escape
	// call would be tautological.
	if !strings.Contains(escFrame.RawData, `\u003cb\u003e\u0026\u003c/b\u003e`) {
		t.Errorf("persisted trade-event wire data not HTML-escaped: %q", escFrame.RawData)
	}
	if strings.Contains(escFrame.RawData, `<b>&</b>`) {
		t.Errorf("persisted trade-event wire data contains raw HTML: %q", escFrame.RawData)
	}
	escResp.Body.Close()

	// U+2028/U+2029 inside the client frame must pass through byte-exact (3-byte
	// UTF-8), never ballooning to 6-byte \u2028 escapes.
	uSep := "\u2028\u2029"
	uCount := 100000 // 100k * 6 bytes = 600KB raw (under the 1MB test scanner line limit)
	uPad := strings.Repeat(uSep, uCount)
	uFrame := `{"type":"dm.message","messageId":"u-1","data":{"sep":"` + uPad + `"}}`
	uBody := `{"toAccountId":"` + idB + `","frame":` + uFrame + `}`
	uRes := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", uBody, headersA)
	if uRes.status != http.StatusOK || decode(t, uRes.body)["delivered"] != true {
		t.Fatalf("U+2028 frame relay = %d %.300s", uRes.status, uRes.body)
	}
	// B's respB stream received copies of every earlier relay frame too (it
	// was open the whole time): drain until the u-1 frame arrives.
	var uInner string
	var uRawWire string
	foundU := false
	for i := 0; i < 12 && !foundU; i++ {
		uOut := tradeReadSSEEvent(t, scannerB, "dm-relay")
		innerFrame, _ := uOut.Data["data"].(map[string]any)["frame"].(map[string]any)
		if innerFrame["messageId"] != "u-1" {
			continue
		}
		uInner, _ = innerFrame["data"].(map[string]any)["sep"].(string)
		uRawWire = uOut.RawData
		foundU = true
	}
	if !foundU {
		t.Fatal("u-1 dm-relay frame not received on B stream")
	}
	if uInner != uPad {
		t.Errorf("U+2028/U+2029 payload changed: len=%d want=%d (must pass through verbatim)", len(uInner), len(uPad))
	}
	// Wire-level assertion: the raw SSE data text must carry the 3-byte UTF-8
	// U+2028/U+2029 sequences verbatim (never 6-byte \u2028 / \u2029 ASCII
	// escapes, which would double the payload).
	if got := strings.Count(uRawWire, `\u2028`); got != 0 {
		t.Errorf("dm-relay wire contains %d ASCII-escaped \\u2028 sequences, want 0 (must stay raw UTF-8)", got)
	}
	if got := strings.Count(uRawWire, `\u2029`); got != 0 {
		t.Errorf("dm-relay wire contains %d ASCII-escaped \\u2029 sequences, want 0 (must stay raw UTF-8)", got)
	}
	rawCount := strings.Count(uRawWire, uSep)
	if rawCount != uCount {
		t.Errorf("dm-relay wire raw U+2028/U+2029 pair count = %d, want %d (wire len=%d)", rawCount, uCount, len(uRawWire))
	}
	// The frame's wire contribution is 6 bytes per pair (3-byte each); an
	// escaped wire would be 24 bytes per pair. The envelope around the frame
	// is < 512 bytes.
	if wantMax := uCount*len(uSep) + 1024; len(uRawWire) > wantMax {
		t.Errorf("dm-relay wire length = %d, want <= %d (payload inflated/escaped)", len(uRawWire), wantMax)
	}

	// Wait for B's own connection cleanup before the OFFLINE probe.
	// (The probe below loops until relay returns OFFLINE, so no extra wait.)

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

// TestDMRelayRateLimitDroppedAndIsolation covers the operational gaps flagged
// in review: 429 + Retry-After once the per-account budget (600/min, burst 60)
// is exceeded (invalid requests also consume it), the DROPPED path for a slow
// consumer whose relay byte budget is exhausted, and broadcast isolation (a
// third online account never receives a dm-relay addressed to B).
func TestDMRelayRateLimitDroppedAndIsolation(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	env, _, fake := tradeTestEnv(t, pool, suffix)

	userA := "rla" + suffix
	userB := "rlb" + suffix
	userC := "rlc" + suffix
	idA, tokenA := tradeSeedBoundUser(t, env, pool, fake, userA, 0)
	idB, tokenB := tradeSeedBoundUser(t, env, pool, fake, userB, 0)
	idC, tokenC := tradeSeedBoundUser(t, env, pool, fake, userC, 0)
	headersA := tradeAuthHeaders(tokenA)

	// B subscribes to a session topic so a trade-event can be published to it
	// (used below to prove relay queue saturation never drops trade-event).
	if res := tradeSubscribe(t, env, tokenB, "iso-sub", "session:iso", "session:iso-topic"); res.status != http.StatusCreated {
		t.Fatalf("B subscribe iso topic status = %d (body %s)", res.status, res.body)
	}
	// --- Broadcast isolation: B and C both online; relay to B reaches only B.
	respB := tradeOpenSSE(t, env, tokenB, nil, nil)
	defer respB.Body.Close()
	respC := tradeOpenSSE(t, env, tokenC, nil, nil)
	scannerC := tradeNewScanner(respC)
	defer respC.Body.Close()
	// Wait until both connections are registered.
	deadline := time.Now().Add(2 * time.Second)
	for {
		bOnline := decode(t, env.doAnon(t, http.MethodGet, "/api/chat/dm/online?accountId="+idB, "", headersA).body)["online"] == true
		if bOnline {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("B SSE never registered")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Give C's registration a moment too (online probe for C).
	deadline = time.Now().Add(2 * time.Second)
	for {
		cOnline := decode(t, env.doAnon(t, http.MethodGet, "/api/chat/dm/online?accountId="+idC, "", headersA).body)["online"] == true
		if cOnline {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("C SSE never registered")
		}
		time.Sleep(20 * time.Millisecond)
	}
	sent := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", mustJSON(t, map[string]any{
		"toAccountId": idB, "frame": map[string]any{"type": "dm.message", "messageId": "iso-1"},
	}), headersA)
	if sent.status != http.StatusOK || decode(t, sent.body)["delivered"] != true {
		t.Fatalf("isolation relay = %d %s", sent.status, sent.body)
	}
	htmlPad := strings.Repeat("<", 5*1024*1024) // ~5MB compact
	// Use a scanner with a large token limit: the 5MB '<' frame below exceeds
	// bufio.Scanner's default 1MB line limit.
	bigScannerB := bufio.NewScanner(respB.Body)
	bigScannerB.Buffer(make([]byte, 0, 64<<10), len(htmlPad)+2<<20)
	frameB := tradeReadSSEEvent(t, bigScannerB, "dm-relay")
	if frameB.Data["from"] != "dm:"+idA {
		t.Errorf("B dm-relay from = %v, want dm:%s", frameB.Data["from"], idA)
	}
	// C must receive nothing addressed to B within a short window. A raw
	// scanner read runs in a goroutine with a deadline (never calls t.Fatalf
	// from the goroutine); a frame with our messageId fails the test.
	type readResult struct {
		event string
		data  map[string]any
		ok    bool
	}
	ch := make(chan readResult, 1)
	go func() {
		var event string
		var dataLines []string
		for scannerC.Scan() {
			line := scannerC.Text()
			if line == "" {
				if len(dataLines) > 0 {
					raw := strings.Join(dataLines, "\n")
					var parsed map[string]any
					if err := json.Unmarshal([]byte(raw), &parsed); err == nil && event == "dm-relay" {
						ch <- readResult{event: event, data: parsed, ok: true}
						return
					}
				}
				event, dataLines = "", nil
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			if field == "event" {
				event = value
			} else if field == "data" {
				dataLines = append(dataLines, value)
			}
		}
		ch <- readResult{}
	}()
	select {
	case got := <-ch:
		if got.ok {
			t.Fatalf("third account C received a dm-relay addressed to B: %+v", got.data)
		}
	case <-time.After(300 * time.Millisecond):
		// No frame for C: correct (goroutine remains blocked on scannerC and
		// exits when respC.Body closes).
	}

	// --- HTML-escaping budget: a ~5.99MB frame full of `<` must be accepted
	// (no 6x JSON escaping inflation), and a >6MB frame rejected 400.
	htmlFrame := map[string]any{"toAccountId": idB, "frame": map[string]any{"type": "dm.message", "messageId": "html-1", "data": map[string]any{"html": htmlPad}}}
	// Read B's stream in the background? B is online and reading in this test
	// only when we call tradeReadSSEEvent, so its writer may block; to avoid
	// filling B's relay byte budget first drain prior frames (only one frame
	// iso-1 was written and consumed). Send the big HTML frame with a generous
	// client timeout.
	htmlRes := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", mustJSONNoHTMLEscape(t, htmlFrame), headersA)
	if htmlRes.status != http.StatusOK || decode(t, htmlRes.body)["delivered"] != true {
		t.Fatalf("5MB '<' HTML frame relay = %d %.300s", htmlRes.status, htmlRes.body)
	}
	htmlFrameOut := tradeReadSSEEvent(t, bigScannerB, "dm-relay")
	rawInner, _ := htmlFrameOut.Data["data"].(map[string]any)["frame"].(map[string]any)["data"].(map[string]any)["html"].(string)
	if len(rawInner) != len(htmlPad) {
		t.Errorf("HTML payload length after relay = %d, want %d (must not be escaped/expanded)", len(rawInner), len(htmlPad))
	}
	overFrame := map[string]any{"toAccountId": idB, "frame": map[string]any{"type": "dm.message", "messageId": "too-big", "data": map[string]any{"html": strings.Repeat("a", 6*1024*1024)}}}
	if res := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", mustJSON(t, overFrame), headersA); res.status != http.StatusBadRequest {
		t.Errorf(">6MB compact frame status = %d, want 400 (body prefix %.200s)", res.status, string(res.body))
	}

	// --- DROPPED path: B's SSE consumer stops reading (this test writes
	// nothing to respB), so relay frames queue/block; 5MB payloads exhaust the
	// per-connection/global relay byte budget (2x max wrapped frame) ->
	// delivered=false, online=true, reason=DROPPED.
	fill := strings.Repeat("z", 5*1024*1024)
	fillFrame := map[string]any{"type": "dm.message", "messageId": "fill", "data": map[string]any{"blob": fill}}
	var droppedSeen bool
	for i := 0; i < 8; i++ {
		res := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", mustJSON(t, map[string]any{
			"toAccountId": idB, "frame": fillFrame,
		}), headersA)
		if res.status != http.StatusOK {
			t.Fatalf("fill relay %d status = %d (body %.200s)", i, res.status, res.body)
		}
		body := decode(t, res.body)
		if body["delivered"] == false && body["online"] == true && body["reason"] == "DROPPED" {
			if _, hasSeq := body["relaySeq"]; hasSeq {
				t.Errorf("DROPPED response must not carry relaySeq: %v", body)
			}
			droppedSeen = true
			break
		}
	}
	if !droppedSeen {
		t.Fatal("relay never returned DROPPED while B's consumer was blocked")
	}
	// B still online (delivered=false + online=true implies connection exists).
	if online := decode(t, env.doAnon(t, http.MethodGet, "/api/chat/dm/online?accountId="+idB, "", headersA).body)["online"]; online != true {
		t.Errorf("B online after DROPPED = %v, want true", online)
	}
	// E2E: a persisted trade-event published while B's relay queue is saturated
	// must NOT be dropped (separate queue); it arrives after B resumes reading.
	pubIso := tradePublish(t, env, tokenB, "session:iso-topic", map[string]any{"after": "dropped"})
	if pubIso.status != http.StatusOK {
		t.Fatalf("publish during relay saturation status = %d (body %s)", pubIso.status, pubIso.body)
	}
	isoSeq := int64(decode(t, pubIso.body)["event"].(map[string]any)["seq"].(float64))
	foundTrade := false
	for i := 0; i < 12 && !foundTrade; i++ {
		f := tradeReadSSEEvent(t, bigScannerB, "")
		if f.Event == "trade-event" && f.Data["topic"] == "session:iso-topic" && f.Data["seq"] == float64(isoSeq) {
			foundTrade = true
		}
	}
	if !foundTrade {
		t.Fatal("trade-event was lost while relay queue was saturated (queues must be independent)")
	}
	respB.Body.Close()
	respC.Body.Close()

	// --- Rate limit: 600/min burst 60 per sender account. Fire 61 tiny valid
	// requests (to offline target B returns OFFLINE immediately); the 61st
	// (or an earlier one) must be 429 E_RATE_LIMITED + Retry-After.
	rateHeaders := headersA
	// A fresh sender avoids interference with the frames sent above (A already
	// consumed ~10 tokens).
	var got429 bool
	var retryAfter string
	for i := 0; i < 80; i++ {
		res := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", `{"toAccountId":"`+idB+`","frame":{"type":"dm.ping"}}`, rateHeaders)
		if res.status == http.StatusTooManyRequests {
			got429 = true
			retryAfter = res.header.Get("Retry-After")
			assertErrorCode(t, decode(t, res.body), "E_RATE_LIMITED")
			break
		}
	}
	if !got429 {
		t.Fatal("relay did not return 429 after burst budget exhausted")
	}
	if retryAfter == "" || retryAfter == "0" {
		t.Errorf("429 Retry-After = %q, want positive seconds", retryAfter)
	}
	// Invalid requests also consume the budget, and the limiter runs in the
	// auth middleware BEFORE body read/schema validation. The production bucket
	// refills 10 tokens/s (one per 100ms), so a -race run can refill one token
	// between requests: a 429 is deterministic only when the bucket is empty
	// and no token has refilled. Dedicated envs with a slow refill (1/分, burst
	// 60) make the attempt deterministic: once 429 is seen the bucket is empty
	// for ~60s, so every follow-up invalid request MUST be 429.
	slowEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.OIDC = env.oidc
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com", "http://localhost:8090"}
		cfg.DMRelayRateLimitPerMinute = 1
		cfg.DMRelayRateLimitBurst = relayTestRateBurst
	})
	userE := "rle" + suffix
	_, tokenE := tradeSeedBoundUser(t, slowEnv, pool, fake, userE, 0)
	slowHeaders := tradeAuthHeaders(tokenE)
	overBody := strings.Repeat("x", relayTestMaxBody+1024)
	var slow429 bool
	var slowRetryAfter string
	for i := 0; i < relayTestRateBurst+25; i++ {
		res := slowEnv.doAnon(t, http.MethodPost, "/api/chat/dm/relay", `{"toAccountId":"`+idB+`","frame":{"type":"dm.ping"}}`, slowHeaders)
		if res.status == http.StatusTooManyRequests {
			slow429 = true
			slowRetryAfter = res.header.Get("Retry-After")
			assertErrorCode(t, decode(t, res.body), "E_RATE_LIMITED")
			break
		}
		if res.status != http.StatusOK {
			t.Fatalf("slow-limit probe %d status = %d, want 200 or 429 (body %.200s)", i, res.status, string(res.body))
		}
	}
	if !slow429 {
		t.Fatal("slow-refill relay env never returned 429 after burst budget exhausted")
	}
	if slowRetryAfter == "" || slowRetryAfter == "0" {
		t.Errorf("slow-refill 429 Retry-After = %q, want positive seconds", slowRetryAfter)
	}
	// With a 1/min refill the bucket stays empty: after exhaustion even
	// schema-invalid JSON / missing frame / over-cap body get 429 + Retry-After.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"invalid toAccountId", `{"toAccountId":"not-a-uuid","frame":{"type":"dm.ping"}}`},
		{"missing frame", `{"toAccountId":"` + idB + `"}`},
		{"frame string", `{"toAccountId":"` + idB + `","frame":"` + strings.Repeat("a", 6<<20) + `"}`},
		{"frame array", `{"toAccountId":"` + idB + `","frame":[1,2]}`},
		{"malformed json", `{"toAccountId":"` + idB + `","frame":{bad}}`},
		{"over cap body", `{"toAccountId":"` + idB + `","frame":{"pad":"` + overBody + `"}}`},
	} {
		res := slowEnv.doAnon(t, http.MethodPost, "/api/chat/dm/relay", tc.body, slowHeaders)
		if res.status != http.StatusTooManyRequests {
			t.Errorf("%s after budget exhaustion status = %d, want 429 (body %.200s)", tc.name, res.status, string(res.body))
			continue
		}
		assertErrorCode(t, decode(t, res.body), "E_RATE_LIMITED")
		if ra := res.header.Get("Retry-After"); ra == "" || ra == "0" {
			t.Errorf("%s 429 Retry-After = %q, want positive seconds", tc.name, ra)
		}
	}
	// Anonymous requests never consume/consult the account quota and still get
	// 401 (auth runs before rate limiting).
	if res := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", `{"toAccountId":"`+idB+`","frame":{"type":"dm.ping"}}`, nil); res.status != http.StatusUnauthorized {
		t.Errorf("anonymous after sender quota exhaustion status = %d, want 401 (body %s)", res.status, res.body)
	}

	// A fresh sender on the slow-refill env: schema-invalid requests consume the
	// quota BEFORE exhaustion too. Fire invalid "missing frame" requests (burst
	// 60); with a 1/min refill the 61st is deterministically 429 even though
	// every prior one is 422.
	userD := "rld" + suffix
	_, tokenD := tradeSeedBoundUser(t, slowEnv, pool, fake, userD, 0)
	headersD := tradeAuthHeaders(tokenD)
	var invalid429 bool
	for i := 0; i < 75; i++ {
		res := slowEnv.doAnon(t, http.MethodPost, "/api/chat/dm/relay", `{"toAccountId":"`+idB+`"}`, headersD)
		if res.status == http.StatusTooManyRequests {
			invalid429 = true
			if res.header.Get("Retry-After") == "" {
				t.Errorf("invalid-request 429 missing Retry-After")
			}
			break
		}
		if res.status != http.StatusUnprocessableEntity {
			t.Fatalf("invalid request %d status = %d, want 422 or 429 (body %s)", i, res.status, res.body)
		}
	}
	if !invalid429 {
		t.Fatal("schema-invalid requests did not consume/trigger the 600/min quota (never got 429)")
	}

	// --- SSE connection cap: per account 4, process 128. Open 4 streams for B
	// and assert the 5th gets 429 E_RATE_LIMITED.
	var held []*http.Response
	for i := 0; i < 4; i++ {
		held = append(held, tradeOpenSSE(t, env, tokenB, nil, nil))
	}
	req5, _ := http.NewRequest(http.MethodGet, env.server.URL+"/api/chat/events/stream", nil)
	req5.Header.Set("Authorization", "Bearer "+tokenB)
	resp5, err := (&http.Client{Timeout: 5 * time.Second}).Do(req5)
	if err != nil {
		t.Fatalf("5th sse: %v", err)
	}
	body5, _ := io.ReadAll(resp5.Body)
	resp5.Body.Close()
	if resp5.StatusCode != http.StatusTooManyRequests {
		t.Errorf("5th SSE connection status = %d, want 429 (body %s)", resp5.StatusCode, body5)
	} else {
		assertErrorCode(t, decode(t, body5), "E_RATE_LIMITED")
		if ra := resp5.Header.Get("Retry-After"); ra != "1" {
			t.Errorf("5th SSE connection 429 Retry-After = %q, want \"1\"", ra)
		}
	}
	for _, r := range held {
		r.Body.Close()
	}
}

// TestDMRelayGateBusy verifies the single-request relay gate: while one
// authenticated request holds the gate reading a slow body, a concurrent
// authenticated relay request waits ~150ms and gets 429 E_RATE_LIMITED with
// Retry-After: 1; once the slow request finishes, the gate is released.
func TestDMRelayGateBusy(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	env, _, fake := tradeTestEnv(t, pool, suffix)
	userA := "gba" + suffix
	userB := "gbb" + suffix
	_, tokenA := tradeSeedBoundUser(t, env, pool, fake, userA, 0)
	idB, _ := tradeSeedBoundUser(t, env, pool, fake, userB, 0)
	headersA := tradeAuthHeaders(tokenA)

	pr, pw := io.Pipe()
	slowReq, err := http.NewRequest(http.MethodPost, env.server.URL+"/api/chat/dm/relay", pr)
	if err != nil {
		t.Fatalf("build slow relay request: %v", err)
	}
	slowReq.Header.Set("Content-Type", "application/json")
	slowReq.Header.Set("Authorization", headersA["Authorization"])
	slowClient := &http.Client{Timeout: 15 * time.Second}
	type slowResult struct {
		res httpResult
		err error
	}
	slowDone := make(chan slowResult, 1)
	go func() {
		resp, doErr := slowClient.Do(slowReq)
		if doErr != nil {
			slowDone <- slowResult{err: doErr}
			return
		}
		defer resp.Body.Close()
		raw, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			slowDone <- slowResult{err: readErr}
			return
		}
		slowDone <- slowResult{res: httpResult{status: resp.StatusCode, header: resp.Header, body: raw}}
	}()
	// Send the first chunk (headers + partial JSON) so the request reaches the
	// middleware and acquires the gate before huma reads the body.
	if _, err := pw.Write([]byte(`{"toAccountId":"` + idB + `","frame":{"type":"dm.message",`)); err != nil {
		t.Fatalf("write slow body chunk: %v", err)
	}
	// Wait until the slow request holds the gate: a fast request must get 429
	// busy after the 150ms wait. Retry briefly in case the slow request has not
	// reached the middleware yet.
	var busyRes httpResult
	var busyElapsed time.Duration
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		start := time.Now()
		res := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", `{"toAccountId":"`+idB+`","frame":{"type":"dm.message"}}`, headersA)
		busyElapsed = time.Since(start)
		if res.status == http.StatusTooManyRequests {
			busyRes = res
			break
		}
		// The slow request may not have reached the gate yet: loop until it does.
		time.Sleep(10 * time.Millisecond)
	}
	if busyRes.status != http.StatusTooManyRequests {
		t.Fatal("concurrent relay request never observed gate-busy 429")
	}
	assertErrorCode(t, decode(t, busyRes.body), "E_RATE_LIMITED")
	if got := busyRes.header.Get("Retry-After"); got != "1" {
		t.Errorf("gate-busy Retry-After = %q, want \"1\"", got)
	}
	if busyElapsed < 100*time.Millisecond || busyElapsed > 2*time.Second {
		t.Errorf("gate-busy elapsed = %v, want ~150ms wait", busyElapsed)
	}
	// Finish the slow body: the request completes (OFFLINE 200) and releases
	// the gate.
	if _, err := pw.Write([]byte(`"messageId":"slow-1"}}`)); err != nil {
		t.Fatalf("finish slow body: %v", err)
	}
	pw.Close()
	select {
	case got := <-slowDone:
		if got.err != nil {
			t.Fatalf("slow relay request: %v", got.err)
		}
		if got.res.status != http.StatusOK || decode(t, got.res.body)["reason"] != "OFFLINE" {
			t.Errorf("slow relay result = %d %s, want 200 OFFLINE", got.res.status, got.res.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("slow relay request did not complete after body closed")
	}
	// Gate is free again: a normal relay succeeds (200 OFFLINE).
	after := env.doAnon(t, http.MethodPost, "/api/chat/dm/relay", `{"toAccountId":"`+idB+`","frame":{"type":"dm.message","messageId":"after"}}`, headersA)
	if after.status != http.StatusOK || decode(t, after.body)["reason"] != "OFFLINE" {
		t.Errorf("relay after gate release = %d %s, want 200 OFFLINE", after.status, after.body)
	}
}
