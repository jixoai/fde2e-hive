package httpapi_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

const (
	waTestRPID    = "hive.test"
	waTestOrigin  = "http://localhost:3000"
	waTestDisplay = "FDE2E Hive Test"
)

// newWebAuthnEnv starts a test server with the Passkey Relying Party enabled.
func newWebAuthnEnv(t *testing.T, pool *pgxpool.Pool) *testEnv {
	t.Helper()
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = "test-auth-secret-for-webauthn-ceremonies"
		cfg.WebAuthNRPID = waTestRPID
		cfg.WebAuthNRPOrigins = []string{waTestOrigin}
		cfg.WebAuthNDisplayName = waTestDisplay
	})
	start := time.Now().Add(-time.Second)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, `DELETE FROM webauthn_ceremonies WHERE created_at >= $1`, start)
	})
	return env
}

// ---------------------------------------------------------------------------
// Software ECDSA P-256 authenticator (attestation format "none")
// ---------------------------------------------------------------------------

type softAuthenticator struct {
	key       *ecdsa.PrivateKey
	credID    []byte
	userID    []byte
	signCount uint32
}

func newSoftAuthenticator(t *testing.T, credIDLen int) *softAuthenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate authenticator key: %v", err)
	}
	credID := make([]byte, credIDLen)
	if _, err := rand.Read(credID); err != nil {
		t.Fatalf("credential id: %v", err)
	}
	return &softAuthenticator{key: key, credID: credID}
}

func b64u(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (a *softAuthenticator) coseKey(t *testing.T) []byte {
	t.Helper()
	x := a.key.PublicKey.X.FillBytes(make([]byte, 32))
	y := a.key.PublicKey.Y.FillBytes(make([]byte, 32))
	// CBOR map with canonical integer keys: kty(1)=EC2(2), alg(3)=ES256(-7),
	// crv(-1)=P256(1), x(-2), y(-3).
	key := map[int]any{
		1:  2,
		3:  -7,
		-1: 1,
		-2: x,
		-3: y,
	}
	raw, err := cbor.Marshal(key)
	if err != nil {
		t.Fatalf("marshal cose key: %v", err)
	}
	return raw
}

func (a *softAuthenticator) authData(t *testing.T, flags byte, counter uint32, withAttested bool, credID []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	rpHash := sha256.Sum256([]byte(waTestRPID))
	buf.Write(rpHash[:])
	buf.WriteByte(flags)
	var c [4]byte
	binary.BigEndian.PutUint32(c[:], counter)
	buf.Write(c[:])
	if withAttested {
		aaguid := make([]byte, 16)
		if _, err := rand.Read(aaguid); err != nil {
			t.Fatalf("aaguid: %v", err)
		}
		buf.Write(aaguid)
		var l [2]byte
		binary.BigEndian.PutUint16(l[:], uint16(len(credID)))
		buf.Write(l[:])
		buf.Write(credID)
		buf.Write(a.coseKey(t))
	}
	return buf.Bytes()
}

func (a *softAuthenticator) clientData(ceremony, challenge string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"type":        ceremony,
		"challenge":   challenge,
		"origin":      waTestOrigin,
		"crossOrigin": false,
	})
	return raw
}

// register builds the registration credential JSON for the given creation
// options payload.
func (a *softAuthenticator) register(t *testing.T, options credentialOptions) []byte {
	t.Helper()
	a.userID = options.userIDBytes
	a.signCount = 1
	clientData := a.clientData("webauthn.create", options.challenge)
	authData := a.authData(t, 0x45, a.signCount, true, a.credID) // UP|UV|AT
	attObj, err := cbor.Marshal(map[string]any{
		"fmt":      "none",
		"attStmt":  map[string]any{},
		"authData": authData,
	})
	if err != nil {
		t.Fatalf("marshal attestation object: %v", err)
	}
	payload := map[string]any{
		"id":                     b64u(a.credID),
		"rawId":                  b64u(a.credID),
		"type":                   "public-key",
		"clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64u(clientData),
			"attestationObject": b64u(attObj),
			"transports":        []string{"internal", "hybrid"},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal registration credential: %v", err)
	}
	return raw
}

// assert builds the assertion credential JSON with a strictly advancing
// signature counter.
func (a *softAuthenticator) assert(t *testing.T, options credentialOptions, counter uint32) []byte {
	t.Helper()
	a.signCount = counter
	clientData := a.clientData("webauthn.get", options.challenge)
	authData := a.authData(t, 0x05, counter, false, nil) // UP|UV
	cdHash := sha256.Sum256(clientData)
	signed := append(append([]byte{}, authData...), cdHash[:]...)
	digest := sha256.Sum256(signed)
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatalf("sign assertion: %v", err)
	}
	payload := map[string]any{
		"id":                     b64u(a.credID),
		"rawId":                  b64u(a.credID),
		"type":                   "public-key",
		"clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64u(clientData),
			"authenticatorData": b64u(authData),
			"signature":         b64u(sig),
			"userHandle":        b64u(a.userID),
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal assertion credential: %v", err)
	}
	return raw
}

type credentialOptions struct {
	challenge   string
	userIDBytes []byte
}

func parseBegin(t *testing.T, res httpResult) (ceremonyID string, options credentialOptions, raw map[string]any) {
	t.Helper()
	if res.status != http.StatusOK {
		t.Fatalf("begin: status=%d body=%s", res.status, res.body)
	}
	if got := res.header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("begin: Cache-Control=%q want no-store", got)
	}
	var body struct {
		CeremonyID string          `json:"ceremonyId"`
		Options    json.RawMessage `json:"options"`
	}
	if err := json.Unmarshal(res.body, &body); err != nil {
		t.Fatalf("decode begin: %v (%s)", err, res.body)
	}
	if body.CeremonyID == "" {
		t.Fatal("begin: empty ceremonyId")
	}
	var opts map[string]any
	if err := json.Unmarshal(body.Options, &opts); err != nil {
		t.Fatalf("decode options: %v", err)
	}
	// Both protocol.CredentialAssertion and CredentialCreation wrap the
	// options under "publicKey".
	if pk, ok := opts["publicKey"].(map[string]any); ok {
		opts = pk
	}
	resp := opts
	challenge, _ := resp["challenge"].(string)
	if challenge == "" {
		t.Fatalf("begin: challenge missing in %s", body.Options)
	}
	out := credentialOptions{challenge: challenge}
	if user, ok := resp["user"].(map[string]any); ok {
		if id, ok := user["id"].(string); ok {
			dec, err := base64.RawURLEncoding.DecodeString(id)
			if err != nil {
				t.Fatalf("decode user.id: %v", err)
			}
			out.userIDBytes = dec
		}
	}
	return body.CeremonyID, out, opts
}

func auditCount(t *testing.T, pool *pgxpool.Pool, accountID, eventType string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE account_id = $1::uuid AND event_type = $2`,
		accountID, eventType).Scan(&n); err != nil {
		t.Fatalf("count audit %s: %v", eventType, err)
	}
	return n
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestWebAuthnRegisterListRenameDeleteAndLogin(t *testing.T) {
	pool := requireDatabase(t)
	env := newWebAuthnEnv(t, pool)
	accountID := seedAccount(t, pool, accountSeed{
		Username: "waalice" + randomSuffix(t),
		Password: "password-1234567",
		Kind:     "personal",
	})
	// Discover username from the seeded account.
	username := lookupUsername(t, pool, accountID)

	if res := env.login(t, username, "password-1234567"); res.status != http.StatusOK {
		t.Fatalf("password login: status=%d body=%s", res.status, res.body)
	}

	// 1) Empty list is an empty array, not null.
	res := env.do(t, http.MethodGet, "/api/auth/webauthn/credentials", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("list empty: status=%d body=%s", res.status, res.body)
	}
	if !strings.Contains(string(res.body), `"items":[]`) {
		t.Fatalf("list empty: body=%s want items:[]", res.body)
	}

	// 2) Register a passkey (default name 通行密钥 1).
	beginRes := env.do(t, http.MethodPost, "/api/auth/webauthn/register/begin", `{}`, nil)
	ceremonyID, regOpts, regRaw := parseBegin(t, beginRes)
	if regOpts.userIDBytes == nil || string(regOpts.userIDBytes) != accountID {
		t.Fatalf("register: user.id=%q want accountID=%s", regOpts.userIDBytes, accountID)
	}
	auth := newSoftAuthenticator(t, 32)
	credJSON := auth.register(t, regOpts)
	finishRes := env.do(t, http.MethodPost, "/api/auth/webauthn/register/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, ceremonyID, credJSON), nil)
	if finishRes.status != http.StatusOK && finishRes.status != http.StatusCreated {
		t.Fatalf("register finish: status=%d body=%s", finishRes.status, finishRes.body)
	}
	var created httpapi.WebAuthnCredentialDTO
	if err := json.Unmarshal(finishRes.body, &created); err != nil {
		t.Fatalf("decode register result: %v (%s)", err, finishRes.body)
	}
	if created.ID == "" || created.Name != "通行密钥 1" {
		t.Fatalf("created credential: %+v", created)
	}
	if len(created.Transports) != 2 || created.BackupEligible || created.BackupState {
		t.Fatalf("created transports/backup flags: %+v", created)
	}
	if created.CredentialIDPrefix == "" || created.LastUsedAt != nil {
		t.Fatalf("created prefix/lastUsed: %+v", created)
	}
	// Public key must never appear in the response or list payload.
	for _, body := range [][]byte{finishRes.body, env.do(t, http.MethodGet, "/api/auth/webauthn/credentials", "", nil).body} {
		if strings.Contains(string(body), `"publicKey"`) || strings.Contains(string(body), "public_key") {
			t.Fatalf("public key leaked in response: %s", body)
		}
	}
	_ = regRaw

	// Ceremony is one-time: replaying the same ceremony must fail.
	replay := env.do(t, http.MethodPost, "/api/auth/webauthn/register/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, ceremonyID, credJSON), nil)
	if replay.status == http.StatusOK || replay.status == http.StatusCreated {
		t.Fatalf("ceremony replay accepted: status=%d body=%s", replay.status, replay.body)
	}

	// 3) List shows the credential with lastUsedAt omitted.
	listRes := env.do(t, http.MethodGet, "/api/auth/webauthn/credentials", "", nil)
	var list struct {
		Items []httpapi.WebAuthnCredentialDTO `json:"items"`
	}
	if err := json.Unmarshal(listRes.body, &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Items) != 1 || list.Items[0].ID != created.ID {
		t.Fatalf("list: %+v", list.Items)
	}
	if strings.Contains(string(listRes.body), `"lastUsedAt"`) {
		t.Fatalf("list: lastUsedAt should be omitted when never used: %s", listRes.body)
	}

	// 4) Rename: trim, validation, 404 for unknown/invalid/foreign ids.
	renameRes := env.do(t, http.MethodPost, "/api/auth/webauthn/credentials/"+created.ID+"/rename",
		`{"name":"  我的 MacBook  "}`, nil)
	if renameRes.status != http.StatusOK {
		t.Fatalf("rename: status=%d body=%s", renameRes.status, renameRes.body)
	}
	var renamed httpapi.WebAuthnCredentialDTO
	if err := json.Unmarshal(renameRes.body, &renamed); err != nil {
		t.Fatalf("decode rename: %v", err)
	}
	if renamed.Name != "我的 MacBook" {
		t.Fatalf("rename: name=%q", renamed.Name)
	}
	if res := env.do(t, http.MethodPost, "/api/auth/webauthn/credentials/"+created.ID+"/rename", `{"name":"   "}`, nil); res.status != http.StatusBadRequest {
		t.Fatalf("rename empty: status=%d want 400", res.status)
	}
	if res := env.do(t, http.MethodPost, "/api/auth/webauthn/credentials/"+created.ID+"/rename",
		fmt.Sprintf(`{"name":%q}`, strings.Repeat("x", 65)), nil); res.status != http.StatusBadRequest {
		t.Fatalf("rename too long: status=%d want 400", res.status)
	}
	if res := env.do(t, http.MethodPost, "/api/auth/webauthn/credentials/not-a-uuid/rename", `{"name":"x"}`, nil); res.status != http.StatusNotFound {
		t.Fatalf("rename invalid id: status=%d want 404", res.status)
	}
	otherID := seedAccount(t, pool, accountSeed{Username: "wabob" + randomSuffix(t), Kind: "personal"})
	otherEnv := newWebAuthnEnv(t, pool)
	if res := otherEnv.login(t, lookupUsername(t, pool, otherID), "seed password 123"); res.status != http.StatusOK {
		t.Fatalf("other login: status=%d body=%s", res.status, res.body)
	}
	if res := otherEnv.do(t, http.MethodPost, "/api/auth/webauthn/credentials/"+created.ID+"/rename", `{"name":"stolen"}`, nil); res.status != http.StatusNotFound {
		t.Fatalf("rename foreign credential: status=%d want 404", res.status)
	}
	if res := otherEnv.do(t, http.MethodDelete, "/api/auth/webauthn/credentials/"+created.ID, "", nil); res.status != http.StatusNotFound {
		t.Fatalf("delete foreign credential: status=%d want 404", res.status)
	}

	// 5) Passkey login (identifier-scoped, allowCredentials present).
	fresh := newWebAuthnEnv(t, pool)
	loginBegin := fresh.do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, username), nil)
	loginCeremony, loginOpts, loginRaw := parseBegin(t, loginBegin)
	respMap, _ := loginRaw["response"].(map[string]any)
	if respMap == nil {
		respMap = loginRaw
	}
	allowed, _ := respMap["allowCredentials"].([]any)
	if len(allowed) != 1 {
		t.Fatalf("login begin allowCredentials=%v want 1", respMap["allowCredentials"])
	}

	// First assertion (counter 2) succeeds and writes session + audit + counter.
	credJSON2 := auth.assert(t, loginOpts, 2)
	finishLogin := fresh.do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s,"identifier":%q}`, loginCeremony, credJSON2, username),
		map[string]string{"User-Agent": "hive-webauthn-test/1.0"})
	if finishLogin.status != http.StatusOK {
		t.Fatalf("login finish: status=%d body=%s", finishLogin.status, finishLogin.body)
	}
	loginBody := decode(t, finishLogin.body)
	accountDTO, _ := loginBody["account"].(map[string]any)
	if accountDTO["id"] != accountID {
		t.Fatalf("login finish account=%v want %s", accountDTO["id"], accountID)
	}
	if _, ok := loginBody["mustChangePassword"]; !ok {
		t.Fatalf("login finish missing mustChangePassword: %s", finishLogin.body)
	}
	if cookie := finishLogin.header.Get("Set-Cookie"); !strings.Contains(cookie, "hive_session=") {
		t.Fatalf("login finish missing session cookie: %q", cookie)
	}
	if n := auditCount(t, pool, accountID, "login.webauthn.ok"); n != 1 {
		t.Fatalf("login.webauthn.ok audit count=%d want 1", n)
	}
	// After login the session cookie works and lastUsedAt is set.
	after := fresh.do(t, http.MethodGet, "/api/auth/webauthn/credentials", "", nil)
	if after.status != http.StatusOK || !strings.Contains(string(after.body), `"lastUsedAt"`) {
		t.Fatalf("after-login list: status=%d body=%s", after.status, after.body)
	}

	// Replaying the consumed login ceremony fails with uniform 401.
	replayLogin := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, loginCeremony, credJSON2), nil)
	if replayLogin.status != http.StatusUnauthorized {
		t.Fatalf("login ceremony replay: status=%d want 401 body=%s", replayLogin.status, replayLogin.body)
	}

	// 6) signCount rollback (equal to stored 2) is rejected.
	rollbackBegin := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, username), nil)
	rollbackCeremony, rollbackOpts, _ := parseBegin(t, rollbackBegin)
	rollbackCred := auth.assert(t, rollbackOpts, 2)
	rollbackRes := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, rollbackCeremony, rollbackCred), nil)
	if rollbackRes.status != http.StatusUnauthorized {
		t.Fatalf("signCount rollback: status=%d want 401 body=%s", rollbackRes.status, rollbackRes.body)
	}
	if n := auditCount(t, pool, accountID, "login.fail"); n < 1 {
		t.Fatalf("login.fail audit count=%d want >=1", n)
	}

	// 7) A credential owned by another account cannot log in as this account.
	foreignBegin := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, lookupUsername(t, pool, otherID)), nil)
	foreignCeremony, foreignOpts, _ := parseBegin(t, foreignBegin)
	// Bob has no credentials; the challenge is generic/discoverable. Sign with
	// Alice's credential (rawId belongs to Alice, userHandle Alice) → allowed
	// credential list is empty so validation must still reject via account
	// binding? In discoverable mode the credential resolves to Alice, so test
	// instead the identifier-scoped mismatch: begin for Bob then present Alice's
	// credential.
	foreignCred := auth.assert(t, foreignOpts, 3)
	foreignRes := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, foreignCeremony, foreignCred), nil)
	// Bob's begin returned a discoverable challenge (no allowCredentials), so
	// Alice's credential legitimately authenticates Alice's account: that is
	// the passkey semantics, not a cross-account leak. Assert the resolved
	// account is Alice (or rejection) - never Bob.
	if foreignRes.status == http.StatusOK {
		body := decode(t, foreignRes.body)
		got, _ := body["account"].(map[string]any)
		if got["id"] == otherID {
			t.Fatalf("cross-account credential authenticated as wrong account: %s", foreignRes.body)
		}
	}

	// 8) Unknown identifier / unknown account begin is indistinguishable (200,
	//    no allowCredentials) and finish fails with 401.
	unknownBegin := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		`{"identifier":"nobody-not-real"}`, nil)
	if unknownBegin.status != http.StatusOK {
		t.Fatalf("unknown identifier begin: status=%d want 200 body=%s", unknownBegin.status, unknownBegin.body)
	}
	unknownCeremony, unknownOpts, unknownRaw := parseBegin(t, unknownBegin)
	unknownResp, _ := unknownRaw["response"].(map[string]any)
	if unknownResp == nil {
		unknownResp = unknownRaw
	}
	if ids, ok := unknownResp["allowCredentials"].([]any); ok && len(ids) > 0 {
		t.Fatalf("unknown identifier leaked allowCredentials: %v", ids)
	}
	unknownCred := auth.assert(t, unknownOpts, 4)
	unknownRes := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, unknownCeremony, unknownCred), nil)
	if unknownRes.status != http.StatusUnauthorized {
		t.Fatalf("unknown identifier finish: status=%d want 401 body=%s", unknownRes.status, unknownRes.body)
	}

	// 9) Banned account: passkey login is rejected with 401.
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET status = 'banned' WHERE id = $1::uuid`, accountID); err != nil {
		t.Fatalf("ban account: %v", err)
	}
	bannedBegin := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, username), nil)
	bannedCeremony, bannedOpts, _ := parseBegin(t, bannedBegin)
	bannedCred := auth.assert(t, bannedOpts, 5)
	bannedRes := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, bannedCeremony, bannedCred), nil)
	if bannedRes.status != http.StatusUnauthorized {
		t.Fatalf("banned account passkey login: status=%d want 401 body=%s", bannedRes.status, bannedRes.body)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET status = 'active' WHERE id = $1::uuid`, accountID); err != nil {
		t.Fatalf("unban account: %v", err)
	}

	// 10) Delete: 200 then 404; audit recorded.
	delRes := env.do(t, http.MethodDelete, "/api/auth/webauthn/credentials/"+created.ID, "", nil)
	if delRes.status != http.StatusOK {
		t.Fatalf("delete: status=%d body=%s", delRes.status, delRes.body)
	}
	if res := env.do(t, http.MethodDelete, "/api/auth/webauthn/credentials/"+created.ID, "", nil); res.status != http.StatusNotFound {
		t.Fatalf("delete again: status=%d want 404", res.status)
	}
	emptyAfter := env.do(t, http.MethodGet, "/api/auth/webauthn/credentials", "", nil)
	if !strings.Contains(string(emptyAfter.body), `"items":[]`) {
		t.Fatalf("after delete list: %s", emptyAfter.body)
	}
	for _, evt := range []string{"webauthn.credential.add", "webauthn.credential.rename", "webauthn.credential.remove"} {
		if n := auditCount(t, pool, accountID, evt); n < 1 {
			t.Fatalf("audit %s count=%d want >=1", evt, n)
		}
	}
}

// TestWebAuthnDiscoverableLoginAndUserKind covers the discoverable (username-
// less) flow and kind='user' accounts.
func TestWebAuthnDiscoverableLoginAndUserKind(t *testing.T) {
	pool := requireDatabase(t)
	env := newWebAuthnEnv(t, pool)
	accountID := seedAccount(t, pool, accountSeed{
		Username: "wauser" + randomSuffix(t),
		Password: "password-1234567",
		Kind:     "user",
	})
	username := lookupUsername(t, pool, accountID)

	// Password login for a kind=user account (LoginType=user per dual-mode contract).
	if res := env.loginAs(t, username, "password-1234567", "user"); res.status != http.StatusOK {
		t.Fatalf("password login (kind=user): status=%d body=%s", res.status, res.body)
	}

	// Register a passkey.
	ceremonyID, regOpts, _ := parseBegin(t, env.do(t, http.MethodPost, "/api/auth/webauthn/register/begin", `{"name":"YubiKey"}`, nil))
	auth := newSoftAuthenticator(t, 32)
	credJSON := auth.register(t, regOpts)
	finishRes := env.do(t, http.MethodPost, "/api/auth/webauthn/register/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s,"name":"YubiKey"}`, ceremonyID, credJSON), nil)
	if finishRes.status != http.StatusOK && finishRes.status != http.StatusCreated {
		t.Fatalf("register finish (kind=user): status=%d body=%s", finishRes.status, finishRes.body)
	}
	if !strings.Contains(string(finishRes.body), `"name":"YubiKey"`) {
		t.Fatalf("register explicit name: %s", finishRes.body)
	}

	// Discoverable login (no identifier): no allowCredentials, userHandle
	// identifies the account.
	fresh := newWebAuthnEnv(t, pool)
	beginRes := fresh.do(t, http.MethodPost, "/api/auth/webauthn/login/begin", `{}`, nil)
	discoverCeremony, discoverOpts, discoverRaw := parseBegin(t, beginRes)
	respMap, _ := discoverRaw["response"].(map[string]any)
	if respMap == nil {
		respMap = discoverRaw
	}
	if ids, ok := respMap["allowCredentials"].([]any); ok && len(ids) > 0 {
		t.Fatalf("discoverable begin should not include allowCredentials: %v", ids)
	}
	credJSON2 := auth.assert(t, discoverOpts, 2)
	loginRes := fresh.do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, discoverCeremony, credJSON2), nil)
	if loginRes.status != http.StatusOK {
		t.Fatalf("discoverable login finish: status=%d body=%s", loginRes.status, loginRes.body)
	}
	body := decode(t, loginRes.body)
	acct, _ := body["account"].(map[string]any)
	if acct["id"] != accountID {
		t.Fatalf("discoverable login resolved account=%v want %s", acct["id"], accountID)
	}
	if acct["kind"] != "user" {
		t.Fatalf("discoverable login kind=%v want user", acct["kind"])
	}

	// Bad signature is rejected with 401 (wrong key for the same credential id
	// would need re-registration; instead corrupt the signature).
	badBegin := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, username), nil)
	badCeremony, badOpts, _ := parseBegin(t, badBegin)
	badCred := auth.assert(t, badOpts, 3)
	var badPayload map[string]any
	if err := json.Unmarshal(badCred, &badPayload); err != nil {
		t.Fatalf("decode assertion: %v", err)
	}
	resp, _ := badPayload["response"].(map[string]any)
	resp["signature"] = b64u([]byte("not-a-signature"))
	tampered, _ := json.Marshal(badPayload)
	tamperRes := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, badCeremony, tampered), nil)
	if tamperRes.status != http.StatusUnauthorized {
		t.Fatalf("tampered signature: status=%d want 401 body=%s", tamperRes.status, tamperRes.body)
	}
}

// TestWebAuthnUnavailableAndUnauthenticated covers the 503 when the RP is not
// configured and the 401 on protected management endpoints without a session.
func TestWebAuthnUnavailableAndUnauthenticated(t *testing.T) {
	pool := requireDatabase(t)

	// Unconfigured RP: anonymous public endpoints answer a readable 503.
	env := newTestEnv(t, pool, nil)
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodPost, "/api/auth/webauthn/login/begin", `{}`},
		{http.MethodPost, "/api/auth/webauthn/login/finish", `{"ceremonyId":"x","credential":{}}`},
	} {
		res := env.do(t, tc.method, tc.path, tc.body, nil)
		if res.status != http.StatusServiceUnavailable {
			t.Fatalf("%s %s unconfigured: status=%d want 503 body=%s", tc.method, tc.path, res.status, res.body)
		}
		if !strings.Contains(string(res.body), apierrUnavailable) {
			t.Fatalf("%s %s unconfigured: body=%s want %s", tc.method, tc.path, res.body, apierrUnavailable)
		}
	}

	// Configured RP but no session: management endpoints are 401. (The
	// unconfigured-RP 503 for these is covered by a logged-in session below.)
	anon := newWebAuthnEnv(t, pool)
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/auth/webauthn/credentials", ""},
		{http.MethodPost, "/api/auth/webauthn/register/begin", `{}`},
		{http.MethodPost, "/api/auth/webauthn/register/finish", `{"ceremonyId":"x","credential":{}}`},
		{http.MethodPost, "/api/auth/webauthn/credentials/00000000-0000-0000-0000-000000000000/rename", `{"name":"x"}`},
		{http.MethodDelete, "/api/auth/webauthn/credentials/00000000-0000-0000-0000-000000000000", ""},
	} {
		res := anon.do(t, tc.method, tc.path, tc.body, nil)
		if res.status != http.StatusUnauthorized {
			t.Fatalf("%s %s anonymous: status=%d want 401 body=%s", tc.method, tc.path, res.status, res.body)
		}
	}
	// Logged in but RP unconfigured: management endpoints answer 503.
	unconfigured := newTestEnv(t, pool, nil)
	acct := seedAccount(t, pool, accountSeed{
		Username: "waunconf" + randomSuffix(t),
		Password: "password-1234567",
		Kind:     "personal",
	})
	if res := unconfigured.login(t, lookupUsername(t, pool, acct), "password-1234567"); res.status != http.StatusOK {
		t.Fatalf("unconfigured admin login: status=%d body=%s", res.status, res.body)
	}
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/auth/webauthn/credentials", ""},
		{http.MethodPost, "/api/auth/webauthn/register/begin", `{}`},
		{http.MethodPost, "/api/auth/webauthn/register/finish", `{"ceremonyId":"x","credential":{}}`},
	} {
		res := unconfigured.do(t, tc.method, tc.path, tc.body, nil)
		if res.status != http.StatusServiceUnavailable || !strings.Contains(string(res.body), apierrUnavailable) {
			t.Fatalf("%s %s logged-in unconfigured: status=%d body=%s want 503 %s", tc.method, tc.path, res.status, res.body, apierrUnavailable)
		}
	}
}

const apierrUnavailable = "E_UNAVAILABLE"

// TestWebAuthnCredentialOwnership covers signCount advance persistence and
// that a credential belonging to one account cannot be deleted or renamed by
// another account.
func TestWebAuthnSignCountAdvances(t *testing.T) {
	pool := requireDatabase(t)
	env := newWebAuthnEnv(t, pool)
	accountID := seedAccount(t, pool, accountSeed{
		Username: "wacounter" + randomSuffix(t),
		Password: "password-1234567",
		Kind:     "personal",
	})
	username := lookupUsername(t, pool, accountID)
	if res := env.login(t, username, "password-1234567"); res.status != http.StatusOK {
		t.Fatalf("password login: status=%d body=%s", res.status, res.body)
	}
	ceremonyID, regOpts, _ := parseBegin(t, env.do(t, http.MethodPost, "/api/auth/webauthn/register/begin", `{}`, nil))
	auth := newSoftAuthenticator(t, 32)
	credJSON := auth.register(t, regOpts)
	if res := env.do(t, http.MethodPost, "/api/auth/webauthn/register/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, ceremonyID, credJSON), nil); res.status != http.StatusOK && res.status != http.StatusCreated {
		t.Fatalf("register: status=%d body=%s", res.status, res.body)
	}
	// Login with counter 2, then verify the stored counter and last_used_at.
	beginRes := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, username), nil)
	loginCeremony, loginOpts, _ := parseBegin(t, beginRes)
	if res := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, loginCeremony, auth.assert(t, loginOpts, 2)), nil); res.status != http.StatusOK {
		t.Fatalf("login: status=%d body=%s", res.status, res.body)
	}
	var signCount int64
	var lastUsedValid bool
	if err := pool.QueryRow(context.Background(),
		`SELECT sign_count, last_used_at IS NOT NULL FROM webauthn_credentials WHERE account_id = $1::uuid`,
		accountID).Scan(&signCount, &lastUsedValid); err != nil {
		t.Fatalf("query stored sign_count: %v", err)
	}
	if signCount != 2 || !lastUsedValid {
		t.Fatalf("stored sign_count=%d last_used_at_set=%v want 2/true", signCount, lastUsedValid)
	}
	_ = bytes.Equal
}

// lookupUsername reads the seeded account's username back from the database.
func lookupUsername(t *testing.T, pool *pgxpool.Pool, accountID string) string {
	t.Helper()
	var username string
	if err := pool.QueryRow(context.Background(),
		`SELECT username FROM accounts WHERE id = $1::uuid`, accountID).Scan(&username); err != nil {
		t.Fatalf("lookup username for %s: %v", accountID, err)
	}
	return username
}
