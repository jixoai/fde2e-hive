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
	"io"
	"net/http"
	"net/http/cookiejar"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/session"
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
	// Upper-case UUID path parameter is valid and must return the canonical DTO
	// (not a zero-value record).
	upperRes := env.do(t, http.MethodPost, "/api/auth/webauthn/credentials/"+strings.ToUpper(created.ID)+"/rename",
		`{"name":"Upper Case"}`, nil)
	if upperRes.status != http.StatusOK {
		t.Fatalf("rename upper-case id: status=%d body=%s", upperRes.status, upperRes.body)
	}
	var upperDTO httpapi.WebAuthnCredentialDTO
	if err := json.Unmarshal(upperRes.body, &upperDTO); err != nil {
		t.Fatalf("decode upper rename: %v", err)
	}
	if upperDTO.ID != created.ID || upperDTO.Name != "Upper Case" {
		t.Fatalf("rename upper-case DTO = %+v, want id=%s name=Upper Case", upperDTO, created.ID)
	}
	// Whitespace collapses and control/format characters are rejected.
	collapseRes := env.do(t, http.MethodPost, "/api/auth/webauthn/credentials/"+created.ID+"/rename",
		`{"name":"  My   Passkey  "}`, nil)
	if collapseRes.status != http.StatusOK || !strings.Contains(string(collapseRes.body), `"name":"My Passkey"`) {
		t.Fatalf("rename collapse: status=%d body=%s", collapseRes.status, collapseRes.body)
	}
	for _, badName := range []string{"a\tb", "a\nb", "a\u202eb"} {
		if res := env.do(t, http.MethodPost, "/api/auth/webauthn/credentials/"+created.ID+"/rename",
			fmt.Sprintf(`{"name":%q}`, badName), nil); res.status != http.StatusBadRequest {
			t.Fatalf("rename control/format %q: status=%d want 400", badName, res.status)
		}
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

	// 7) Identifier binding rejects a credential owned by another account on
	// both paths: begin-bound identifier (finish omits identifier) and
	// discoverable begin + explicit finish identifier.
	bobUsername := lookupUsername(t, pool, otherID)
	foreignBegin := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, bobUsername), nil)
	foreignCeremony, foreignOpts, _ := parseBegin(t, foreignBegin)
	foreignCred := auth.assert(t, foreignOpts, 3)
	foreignRes := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, foreignCeremony, foreignCred), nil)
	if foreignRes.status != http.StatusUnauthorized {
		t.Fatalf("begin-bound cross-account identifier: status=%d want 401 body=%s", foreignRes.status, foreignRes.body)
	}
	discoverBegin := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin", `{}`, nil)
	discoverCeremony, discoverOpts, _ := parseBegin(t, discoverBegin)
	discoverCred := auth.assert(t, discoverOpts, 4)
	discoverRes := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s,"identifier":%q}`, discoverCeremony, discoverCred, bobUsername), nil)
	if discoverRes.status != http.StatusUnauthorized {
		t.Fatalf("discoverable begin + foreign finish identifier: status=%d want 401 body=%s", discoverRes.status, discoverRes.body)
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
	ceremonyID, regOpts, _ := parseBegin(t, env.do(t, http.MethodPost, "/api/auth/webauthn/register/begin", `{}`, nil))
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
	if acct["realm"] != "external" {
		t.Fatalf("discoverable login realm=%v want external", acct["realm"])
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

// TestWebAuthnMachineCredentialsForbidden proves API tokens (machine
// credentials) cannot manage passkeys even for their own account.
func TestWebAuthnMachineCredentialsForbidden(t *testing.T) {
	pool := requireDatabase(t)
	env := newWebAuthnEnv(t, pool)
	suffix := randomSuffix(t)
	accountID := seedAccount(t, pool, accountSeed{
		Username: "wapat" + suffix,
		Password: "password-1234567",
		Kind:     "personal",
	})
	rawToken := "hvt_" + suffix + "0123456789"
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes)
		VALUES ($1::uuid, 'webauthn machine test', $2, $3, ARRAY['tokens:read'])`,
		accountID, "hvt_"+suffix, session.HashToken(rawToken)); err != nil {
		t.Fatalf("insert api token: %v", err)
	}
	headers := map[string]string{"Authorization": "Bearer " + rawToken}
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/auth/webauthn/credentials", ""},
		{http.MethodPost, "/api/auth/webauthn/register/begin", `{}`},
		{http.MethodPost, "/api/auth/webauthn/register/finish", `{"ceremonyId":"x","credential":{}}`},
		{http.MethodPost, "/api/auth/webauthn/credentials/00000000-0000-0000-0000-000000000000/rename", `{"name":"x"}`},
		{http.MethodDelete, "/api/auth/webauthn/credentials/00000000-0000-0000-0000-000000000000", ""},
	} {
		res := env.doAnon(t, tc.method, tc.path, tc.body, headers)
		if res.status != http.StatusForbidden {
			t.Fatalf("%s %s machine credential: status=%d want 403 body=%s", tc.method, tc.path, res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != "E_FORBIDDEN" {
			t.Fatalf("%s %s machine credential code=%v want E_FORBIDDEN", tc.method, tc.path, code)
		}
	}
}

// TestWebAuthnExpiredInitialPasswordRejected proves a passkey cannot bypass
// the expired-initial-password gate.
func TestWebAuthnExpiredInitialPasswordRejected(t *testing.T) {
	pool := requireDatabase(t)
	env := newWebAuthnEnv(t, pool)
	accountID := seedAccount(t, pool, accountSeed{
		Username: "waexpired" + randomSuffix(t),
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
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, ceremonyID, credJSON), nil); res.status != http.StatusOK {
		t.Fatalf("register: status=%d body=%s", res.status, res.body)
	}
	// Expire the initial password after the passkey exists.
	if _, err := pool.Exec(context.Background(),
		`UPDATE credentials SET expires_at = now() - interval '1 hour' WHERE account_id = $1::uuid AND provider = 'password'`,
		accountID); err != nil {
		t.Fatalf("expire initial password: %v", err)
	}
	beforeSessions := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID)
	loginBegin := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, username), nil)
	loginCeremony, loginOpts, _ := parseBegin(t, loginBegin)
	finish := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, loginCeremony, auth.assert(t, loginOpts, 2)), nil)
	if finish.status != http.StatusForbidden {
		t.Fatalf("expired-password passkey login: status=%d want 403 body=%s", finish.status, finish.body)
	}
	if code := decode(t, finish.body)["code"]; code != "E_INITIAL_PASSWORD_EXPIRED" {
		t.Fatalf("expired-password passkey login code=%v want E_INITIAL_PASSWORD_EXPIRED", code)
	}
	if afterSessions := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, accountID); afterSessions != beforeSessions {
		t.Fatalf("sessions after rejected login=%d want %d", afterSessions, beforeSessions)
	}
	if auditCount(t, pool, accountID, "login.fail") < 1 {
		t.Fatal("expired-password passkey login did not write login.fail audit")
	}
}

// TestWebAuthnConcurrentSignCountSingleWinner proves the conditional counter
// update lets exactly one of two concurrent assertions with the same counter
// succeed.
func TestWebAuthnConcurrentSignCountSingleWinner(t *testing.T) {
	pool := requireDatabase(t)
	env := newWebAuthnEnv(t, pool)
	accountID := seedAccount(t, pool, accountSeed{
		Username: "warace" + randomSuffix(t),
		Password: "password-1234567",
		Kind:     "personal",
	})
	username := lookupUsername(t, pool, accountID)
	if res := env.login(t, username, "password-1234567"); res.status != http.StatusOK {
		t.Fatalf("password login: status=%d body=%s", res.status, res.body)
	}
	ceremonyID, regOpts, _ := parseBegin(t, env.do(t, http.MethodPost, "/api/auth/webauthn/register/begin", `{}`, nil))
	auth := newSoftAuthenticator(t, 32)
	if res := env.do(t, http.MethodPost, "/api/auth/webauthn/register/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, ceremonyID, auth.register(t, regOpts)), nil); res.status != http.StatusOK {
		t.Fatalf("register: status=%d body=%s", res.status, res.body)
	}
	// Advance stored counter to 2 first.
	c2, o2, _ := parseBegin(t, newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, username), nil))
	if res := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, c2, auth.assert(t, o2, 2)), nil); res.status != http.StatusOK {
		t.Fatalf("counter 2 login: status=%d body=%s", res.status, res.body)
	}
	// Two independent ceremonies, same next counter 3, submitted concurrently.
	c3a, o3a, _ := parseBegin(t, newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, username), nil))
	c3b, o3b, _ := parseBegin(t, newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, username), nil))
	credA := auth.assert(t, o3a, 3)
	credB := auth.assert(t, o3b, 3)
	envA := newWebAuthnEnv(t, pool)
	envB := newWebAuthnEnv(t, pool)
	results := make([]int, 2)
	bodies := make([][]byte, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	for i, p := range []struct {
		env      *testEnv
		ceremony string
		cred     []byte
	}{{envA, c3a, credA}, {envB, c3b, credB}} {
		go func(idx int, e *testEnv, ceremony string, cred []byte) {
			defer wg.Done()
			// Do not call t.Fatalf from a goroutine: record the result and
			// assert on the test goroutine after wg.Wait().
			res, err := e.doAnonRaw(http.MethodPost, "/api/auth/webauthn/login/finish",
				fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, ceremony, cred), nil)
			if err != nil {
				errs[idx] = err
				return
			}
			results[idx] = res.status
			bodies[idx] = res.body
		}(i, p.env, p.ceremony, p.cred)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent finish #%d: %v", i, err)
		}
	}
	statuses := append([]int{}, results...)
	sort.Ints(statuses)
	if statuses[0] != http.StatusOK || statuses[1] != http.StatusUnauthorized {
		t.Fatalf("concurrent signCount results=%v bodies=%s / %s want one 200 and one 401", statuses, bodies[0], bodies[1])
	}
	var stored int64
	if err := pool.QueryRow(context.Background(),
		`SELECT sign_count FROM webauthn_credentials WHERE account_id = $1::uuid`, accountID).Scan(&stored); err != nil {
		t.Fatalf("read stored sign_count: %v", err)
	}
	if stored != 3 {
		t.Fatalf("stored sign_count=%d want 3", stored)
	}
}

// TestWebAuthnSignCountLosersDoNotSelfDeadlockSmallPool proves the sign-count
// rollback path releases its transaction before writing the failure audit: with
// DB_POOL_MAX=4, four losing racers holding transactions must not each block
// waiting for a fifth connection to audit login.fail.
func TestWebAuthnSignCountLosersDoNotSelfDeadlockSmallPool(t *testing.T) {
	url := testDatabaseURL()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	smallPool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 4, ApplicationName: "hive-httpapi-webAuthn-pool-test"})
	if err != nil {
		t.Skipf("small-pool test skipped: cannot reach %s (%v)", url, err)
	}
	t.Cleanup(smallPool.Close)

	// Each stage uses a fresh env: every handler owns its own per-IP login
	// rate limiter, while all share the four-connection pool.
	env := newWebAuthnEnv(t, smallPool)
	accountID := seedAccount(t, smallPool, accountSeed{
		Username: "wapool" + randomSuffix(t),
		Password: "password-1234567",
		Kind:     "personal",
	})
	username := lookupUsername(t, smallPool, accountID)
	if res := env.login(t, username, "password-1234567"); res.status != http.StatusOK {
		t.Fatalf("password login: status=%d body=%s", res.status, res.body)
	}
	regCeremony, regOpts, _ := parseBegin(t, env.do(t, http.MethodPost, "/api/auth/webauthn/register/begin", `{}`, nil))
	auth := newSoftAuthenticator(t, 32)
	if res := env.do(t, http.MethodPost, "/api/auth/webauthn/register/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, regCeremony, auth.register(t, regOpts)), nil); res.status != http.StatusOK {
		t.Fatalf("register: status=%d body=%s", res.status, res.body)
	}
	// Advance the stored counter to 2 so the racers all present counter 3.
	advanceEnv := newWebAuthnEnv(t, smallPool)
	advanceCeremony, advanceOpts, _ := parseBegin(t, advanceEnv.do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
		fmt.Sprintf(`{"identifier":%q}`, username), nil))
	if res := advanceEnv.do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, advanceCeremony, auth.assert(t, advanceOpts, 2)), nil); res.status != http.StatusOK {
		t.Fatalf("counter 2 login: status=%d body=%s", res.status, res.body)
	}

	// Five racers with the same counter: one wins, four hit updated==0 while
	// holding the four pool connections.
	const workers = 5
	ceremonies := make([]string, workers)
	creds := make([][]byte, workers)
	racers := make([]*testEnv, workers)
	for i := 0; i < workers; i++ {
		envI := newWebAuthnEnv(t, smallPool)
		ceremony, opts, _ := parseBegin(t, envI.do(t, http.MethodPost, "/api/auth/webauthn/login/begin",
			fmt.Sprintf(`{"identifier":%q}`, username), nil))
		ceremonies[i] = ceremony
		creds[i] = auth.assert(t, opts, 3)
		racers[i] = envI
	}
	statuses := make([]int, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			res, reqErr := racers[idx].doAnonRaw(http.MethodPost, "/api/auth/webauthn/login/finish",
				fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, ceremonies[idx], creds[idx]), nil)
			if reqErr != nil {
				errs[idx] = reqErr
				return
			}
			statuses[idx] = res.status
		}(i)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("sign-count losers deadlocked with MaxConns=4 (tx held while auditing via pool)")
	}
	okCount, unauthorizedCount := 0, 0
	for i := range statuses {
		if errs[i] != nil {
			t.Fatalf("racer %d error: %v", i, errs[i])
		}
		switch statuses[i] {
		case http.StatusOK:
			okCount++
		case http.StatusUnauthorized:
			unauthorizedCount++
		}
	}
	if okCount != 1 || unauthorizedCount != workers-1 {
		t.Fatalf("statuses=%v want 1x200 and %dx401", statuses, workers-1)
	}
}

// TestWebAuthnRegisterCeremonyCannotCompleteLogin proves a registration
// ceremony id is rejected by login/finish and stays unconsumed for its real
// registration finish.
func TestWebAuthnRegisterCeremonyCannotCompleteLogin(t *testing.T) {
	pool := requireDatabase(t)
	env := newWebAuthnEnv(t, pool)
	accountID := seedAccount(t, pool, accountSeed{
		Username: "wapurpose" + randomSuffix(t),
		Password: "password-1234567",
		Kind:     "personal",
	})
	if res := env.login(t, lookupUsername(t, pool, accountID), "password-1234567"); res.status != http.StatusOK {
		t.Fatalf("login: status=%d body=%s", res.status, res.body)
	}
	regCeremony, regOpts, _ := parseBegin(t, env.do(t, http.MethodPost, "/api/auth/webauthn/register/begin", `{}`, nil))
	auth := newSoftAuthenticator(t, 32)
	credJSON := auth.register(t, regOpts)
	// Trying to consume the register ceremony on login/finish must fail 401.
	cross := newWebAuthnEnv(t, pool).do(t, http.MethodPost, "/api/auth/webauthn/login/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, regCeremony, credJSON), nil)
	if cross.status != http.StatusUnauthorized {
		t.Fatalf("register ceremony on login finish: status=%d want 401 body=%s", cross.status, cross.body)
	}
	// The same ceremony still completes its real registration.
	finish := env.do(t, http.MethodPost, "/api/auth/webauthn/register/finish",
		fmt.Sprintf(`{"ceremonyId":%q,"credential":%s}`, regCeremony, credJSON), nil)
	if finish.status != http.StatusOK {
		t.Fatalf("register finish after cross-purpose attempt: status=%d body=%s", finish.status, finish.body)
	}
}

// TestWebAuthnLoginRateLimited proves the anonymous login begin budget returns
// 429 with Retry-After instead of unbounded ceremony writes.
func TestWebAuthnLoginRateLimited(t *testing.T) {
	pool := requireDatabase(t)
	env := newWebAuthnEnv(t, pool)
	var limited int
	var sawRetryAfter bool
	for i := 0; i < 20; i++ {
		res := env.doAnon(t, http.MethodPost, "/api/auth/webauthn/login/begin", `{}`, nil)
		if res.status == http.StatusTooManyRequests {
			limited++
			if res.header.Get("Retry-After") != "" {
				sawRetryAfter = true
			}
			if code := decode(t, res.body)["code"]; code != "E_RATE_LIMITED" {
				t.Fatalf("429 code=%v want E_RATE_LIMITED", code)
			}
			break
		}
		if res.status != http.StatusOK {
			t.Fatalf("begin #%d: status=%d want 200 body=%s", i, res.status, res.body)
		}
	}
	if limited == 0 {
		t.Fatal("login begin was never rate limited within 20 rapid requests")
	}
	if !sawRetryAfter {
		t.Fatal("429 response missing Retry-After header")
	}
}

// TestWebAuthnEmptyAuthSecretFailsClosed proves NewHandler never builds a
// relying party without an AUTH_SECRET (the sealing key would be public).
func TestWebAuthnEmptyAuthSecretFailsClosed(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = ""
		cfg.WebAuthNRPID = waTestRPID
		cfg.WebAuthNRPOrigins = []string{waTestOrigin}
	})
	res := env.do(t, http.MethodPost, "/api/auth/webauthn/login/begin", `{}`, nil)
	if res.status != http.StatusServiceUnavailable {
		t.Fatalf("empty AUTH_SECRET passkey begin: status=%d want 503 body=%s", res.status, res.body)
	}
}

// doAnonRaw mirrors testEnv.doAnon without touching *testing.T, so it is safe
// to call from a goroutine; the caller asserts on the test goroutine.
func (e *testEnv) doAnonRaw(method, path, body string, headers map[string]string) (httpResult, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		return httpResult{}, err
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return httpResult{}, err
	}
	client := &http.Client{Jar: jar, Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return httpResult{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return httpResult{}, err
	}
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}, nil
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
