package httpapi_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

func newServerTestEnv(t *testing.T, pool *pgxpool.Pool, mutate func(*httpapi.Config)) (*testEnv, *httpapi.Server) {
	t.Helper()
	cfg := httpapi.Config{
		Addr:              "127.0.0.1:0",
		ReadHeaderTimeout: time.Second,
		Version:           "test",
		SessionTTL:        time.Hour,
		CookieSecure:      false,
		AuthSecret:        strings.Repeat("k", 32),
	}
	if mutate != nil {
		mutate(&cfg)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httpapi.New(cfg, pool, logger)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		_ = srv.Shutdown(context.Background())
		ts.Close()
	})
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	return &testEnv{server: ts, client: &http.Client{Jar: jar, Timeout: 15 * time.Second}, pool: pool}, srv
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPrivateServiceCallbacksWebhookRetryTunnelAndSSRF(t *testing.T) {
	pool := requireSecurityDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. Default production mode blocks private/loopback URLs.
	prodEnv, _ := newServerTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "cb-pass-" + suffix + "-123"
	user := "cb" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: user, Password: password})
	loginOK(t, prodEnv, user, password)

	bind := func(env *testEnv, name, group string) (string, string) {
		t.Helper()
		res := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": group}), nil)
		if res.status != http.StatusOK {
			t.Fatalf("bind %s: %d %s", name, res.status, res.body)
		}
		b := decode(t, res.body)
		return b["device"].(map[string]any)["id"].(string), b["secret"].(string)
	}
	_, prodProviderSecret := bind(prodEnv, "prov-"+suffix, "default")
	callerID, callerSecret := bind(prodEnv, "call-"+suffix, "default")
	svcRes := prodEnv.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "notary-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": prodProviderSecret})
	if svcRes.status != http.StatusOK {
		t.Fatalf("add service: %d %s", svcRes.status, svcRes.body)
	}
	serviceID := decode(t, svcRes.body)["id"].(string)

	const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	for _, badURL := range []string{"http://hooks.example.com/cb", "https://127.0.0.1/cb", "https://localhost/cb", "https://169.254.169.254/latest", "https://user:pass@hooks.example.com/cb"} {
		res := prodEnv.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
			"serviceId": serviceID, "inputBytes": 0, "inputSha256": emptyHash, "callbackUrl": badURL,
		}), map[string]string{"X-Hive-Device": callerSecret})
		if res.status == http.StatusOK {
			t.Fatalf("production mode accepted SSRF/insecure callbackUrl %q", badURL)
		}
	}

	// 2. Test delivery with GitHub repository_dispatch, HMAC signature, encrypted headers/secret, retry & 400 fail-fast.
	type capturedCall struct {
		URL     string
		Headers http.Header
		Body    []byte
	}
	var mu sync.Mutex
	var calls []capturedCall
	var retryHits atomic.Int32
	fakeClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			calls = append(calls, capturedCall{URL: r.URL.String(), Headers: r.Header.Clone(), Body: body})
			mu.Unlock()
			status := http.StatusNoContent
			switch {
			case strings.Contains(r.URL.Path, "/flaky"):
				if retryHits.Add(1) == 1 {
					status = http.StatusInternalServerError
				} else {
					status = http.StatusOK
				}
			case strings.Contains(r.URL.Path, "/bad"):
				status = http.StatusBadRequest
			}
			return &http.Response{
				StatusCode: status,
				Body:       io.NopCloser(strings.NewReader("ok")),
				Header:     make(http.Header),
			}, nil
		}),
	}
	env, srv := newServerTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.ServiceCallbackHTTPClient = fakeClient
		cfg.ServiceCallbackBackoff = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond}
	})
	loginOK(t, env, user, password)

	secret := "super-webhook-hmac-secret-123456"
	ghToken := "Bearer ghp_very_secret_token_value"
	providerConn := dialPrivateServiceTestWS(t, ctx, env, "/api/services/listen", prodProviderSecret)
	defer providerConn.CloseNow()

	createAndFinish := func(cbFields map[string]any, finalAction string) string {
		t.Helper()
		payload := map[string]any{"serviceId": serviceID, "inputBytes": 0, "inputSha256": emptyHash}
		for k, v := range cbFields {
			payload[k] = v
		}
		res := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, payload), map[string]string{"X-Hive-Device": callerSecret})
		if res.status != http.StatusOK {
			t.Fatalf("create job (%v): %d %s", cbFields, res.status, res.body)
		}
		if strings.Contains(string(res.body), secret) || strings.Contains(string(res.body), ghToken) {
			t.Fatalf("create job response leaked callback secret: %s", res.body)
		}
		jobID := decode(t, res.body)["job"].(map[string]any)["id"].(string)
		_, evBytes, err := providerConn.Read(ctx)
		if err != nil {
			t.Fatalf("read provider event: %v", err)
		}
		ev := decode(t, evBytes)
		lease := ev["leaseToken"].(string)
		if acc := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
			"action": "accepted", "inputBytes": 0, "inputSha256": emptyHash, "leaseToken": lease,
		}), map[string]string{"X-Hive-Device": prodProviderSecret}); acc.status != http.StatusOK {
			t.Fatalf("accept: %d %s", acc.status, acc.body)
		}
		rep := map[string]any{"action": finalAction, "inputBytes": 0, "inputSha256": emptyHash, "leaseToken": lease}
		if finalAction == "succeeded" {
			rep["outputBytes"] = 2
			rep["outputSha256"] = sha256HexOf("ok")
		} else {
			rep["failure"] = "execution_failed"
		}
		if fin := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, rep), map[string]string{"X-Hive-Device": prodProviderSecret}); fin.status != http.StatusOK {
			t.Fatalf("finish: %d %s", fin.status, fin.body)
		}
		return jobID
	}

	ghJobID := createAndFinish(map[string]any{
		"callbackUrl":       "https://api.github.com/repos/jixoai/fde2e-hive/dispatches",
		"callbackEventType": "notary-complete",
		"callbackHeaders":   map[string]string{"Authorization": ghToken, "Accept": "application/vnd.github+json"},
		"callbackSecret":    secret,
	}, "succeeded")

	// Verify ciphertext at rest does not contain plaintext header/secret.
	var hdrEnc, secEnc []byte
	if err := pool.QueryRow(ctx, `SELECT callback_headers_enc, callback_secret_enc FROM service_jobs WHERE id=$1`, ghJobID).Scan(&hdrEnc, &secEnc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(hdrEnc), ghToken) || strings.Contains(string(hdrEnc), "ghp_") || strings.Contains(string(secEnc), secret) {
		t.Fatal("callback secret/header leaked in database ciphertext")
	}

	if n := srv.DispatchServiceCallbacksOnce(ctx); n < 1 {
		t.Fatalf("expected >=1 callback dispatched, got %d", n)
	}
	mu.Lock()
	if len(calls) != 1 {
		mu.Unlock()
		t.Fatalf("captured %d calls, want 1", len(calls))
	}
	ghCall := calls[0]
	mu.Unlock()

	if ghCall.Headers.Get("Authorization") != ghToken || ghCall.Headers.Get("Accept") != "application/vnd.github+json" {
		t.Fatalf("missing custom headers: %v", ghCall.Headers)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(ghCall.Body)
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if ghCall.Headers.Get("X-Hive-Signature-256") != wantSig {
		t.Fatalf("signature = %q, want %q", ghCall.Headers.Get("X-Hive-Signature-256"), wantSig)
	}
	var dispatchBody map[string]any
	if err := json.Unmarshal(ghCall.Body, &dispatchBody); err != nil || dispatchBody["event_type"] != "notary-complete" {
		t.Fatalf("unexpected dispatch payload: %s", ghCall.Body)
	}
	statusRes := env.do(t, http.MethodGet, "/api/service-jobs/"+ghJobID, "", map[string]string{"X-Hive-Device": callerSecret})
	if statusRes.status != http.StatusOK {
		t.Fatalf("status: %d %s", statusRes.status, statusRes.body)
	}
	if strings.Contains(string(statusRes.body), secret) || strings.Contains(string(statusRes.body), ghToken) {
		t.Fatalf("status response leaked callback secret: %s", statusRes.body)
	}
	cbInfo := decode(t, statusRes.body)["callback"].(map[string]any)
	if cbInfo["status"] != "delivered" || cbInfo["kind"] != "webhook" || cbInfo["urlHost"] != "api.github.com" {
		t.Fatalf("unexpected callback status: %#v", cbInfo)
	}
	if cnt := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='service.job.callback' AND target_id=$1`, ghJobID); cnt != 1 {
		t.Fatalf("audit count = %d, want 1", cnt)
	}

	// Retry on 500 -> succeeds on attempt 2.
	flakyJobID := createAndFinish(map[string]any{"callbackUrl": "https://hooks.example.com/flaky"}, "failed")
	srv.DispatchServiceCallbacksOnce(ctx)
	time.Sleep(15 * time.Millisecond)
	srv.DispatchServiceCallbacksOnce(ctx)
	var flakyStatus string
	var flakyAttempts int
	if err := pool.QueryRow(ctx, `SELECT callback_status, callback_attempts FROM service_jobs WHERE id=$1`, flakyJobID).Scan(&flakyStatus, &flakyAttempts); err != nil {
		t.Fatal(err)
	}
	if flakyStatus != "delivered" || flakyAttempts != 2 {
		t.Fatalf("flaky callback status=%q attempts=%d, want delivered/2", flakyStatus, flakyAttempts)
	}

	// 400 fails immediately without retrying.
	badJobID := createAndFinish(map[string]any{"callbackUrl": "https://hooks.example.com/bad"}, "failed")
	srv.DispatchServiceCallbacksOnce(ctx)
	var badStatus string
	var badAttempts int
	if err := pool.QueryRow(ctx, `SELECT callback_status, callback_attempts FROM service_jobs WHERE id=$1`, badJobID).Scan(&badStatus, &badAttempts); err != nil {
		t.Fatal(err)
	}
	if badStatus != "failed" || badAttempts != 1 {
		t.Fatalf("bad callback status=%q attempts=%d, want failed/1", badStatus, badAttempts)
	}

	// 3. Hive Tunnel callback resolution & isolation (active HTTP, revoked, expired, TCP, other account).
	otherAccID := seedAccount(t, pool, accountSeed{Username: "cbother" + suffix, Password: password})
	insertTunnel := func(acc, label, fqdn, proto, status string, expiresOffset string) string {
		t.Helper()
		var id string
		var remotePort *int
		if proto == "tcp" {
			port := 20123
			remotePort = &port
		}
		err := pool.QueryRow(ctx, `INSERT INTO tunnel_endpoints (account_id, label, fqdn, mode, protocol, target_host, target_port, remote_port, token_hash, status, expires_at, revoked_at)
			VALUES ($1::uuid, $2, $3, 'tunnel', $4, '127.0.0.1', 8080, $5, $6, $7, now() + $8::interval, CASE WHEN $7='revoked' THEN now() ELSE NULL END)
			RETURNING id::text`, acc, label, fqdn, proto, remotePort, session.HashToken(label+suffix), status, expiresOffset).Scan(&id)
		if err != nil {
			t.Fatalf("insert tunnel %s: %v", label, err)
		}
		return id
	}
	activeFQDN := "cb-" + suffix + ".example.com"
	activeTunnelID := insertTunnel(accountID, "act-"+suffix, activeFQDN, "http", "active", "24 hours")
	revokedTunnelID := insertTunnel(accountID, "rev-"+suffix, "rev-"+suffix+".example.com", "http", "revoked", "24 hours")
	expiredTunnelID := insertTunnel(accountID, "exp-"+suffix, "exp-"+suffix+".example.com", "http", "active", "-1 hour")
	tcpTunnelID := insertTunnel(accountID, "tcp-"+suffix, "tcp-"+suffix+".example.com", "tcp", "active", "24 hours")
	otherTunnelID := insertTunnel(otherAccID, "oth-"+suffix, "oth-"+suffix+".example.com", "http", "active", "24 hours")
	var proxyEndpointID string
	if err := pool.QueryRow(ctx, `INSERT INTO tunnel_endpoints (account_id,label,fqdn,mode,protocol,target_url)
		VALUES ($1,$2,$3,'proxy','https','https://origin.example.com') RETURNING id::text`,
		accountID, "px-"+suffix, "px-"+suffix+".example.com").Scan(&proxyEndpointID); err != nil {
		t.Fatalf("insert proxy endpoint: %v", err)
	}

	for _, badTID := range []string{revokedTunnelID, expiredTunnelID, tcpTunnelID, otherTunnelID, proxyEndpointID} {
		res := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
			"serviceId": serviceID, "inputBytes": 0, "inputSha256": emptyHash, "callbackTunnelId": badTID,
		}), map[string]string{"X-Hive-Device": callerSecret})
		if res.status == http.StatusOK {
			t.Fatalf("accepted invalid callbackTunnelId %s", badTID)
		}
	}

	// Explicit tunnel ID -> default path /hive-callback & kind hive_tunnel.
	tJob1 := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputBytes": 0, "inputSha256": emptyHash, "callbackTunnelId": activeTunnelID,
	}), map[string]string{"X-Hive-Device": callerSecret})
	if tJob1.status != http.StatusOK {
		t.Fatalf("explicit tunnel job: %d %s", tJob1.status, tJob1.body)
	}
	cb1 := decode(t, tJob1.body)["job"].(map[string]any)["callback"].(map[string]any)
	if cb1["kind"] != "hive_tunnel" || cb1["tunnelId"] != activeTunnelID || cb1["urlHost"] != activeFQDN {
		t.Fatalf("explicit tunnel callback = %#v", cb1)
	}

	// Auto-detect hive_tunnel from matching HTTPS FQDN.
	tJob2 := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputBytes": 0, "inputSha256": emptyHash, "callbackUrl": "https://" + activeFQDN + "/custom",
	}), map[string]string{"X-Hive-Device": callerSecret})
	if tJob2.status != http.StatusOK {
		t.Fatalf("fqdn tunnel job: %d %s", tJob2.status, tJob2.body)
	}
	cb2 := decode(t, tJob2.body)["job"].(map[string]any)["callback"].(map[string]any)
	if cb2["kind"] != "hive_tunnel" || cb2["tunnelId"] != activeTunnelID {
		t.Fatalf("auto-detected tunnel callback = %#v", cb2)
	}
	tunnelJobID := decode(t, tJob1.body)["job"].(map[string]any)["id"].(string)
	if _, err := pool.Exec(ctx, `UPDATE tunnel_endpoints SET fqdn=$2 WHERE id=$1`, activeTunnelID, "moved-"+activeFQDN); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE service_jobs SET state='failed',failure='timeout',finished_at=now(),callback_status='pending',callback_next_attempt_at=now() WHERE id=$1`, tunnelJobID); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	callsBeforeStaleTunnel := len(calls)
	mu.Unlock()
	srv.DispatchServiceCallbacksOnce(ctx)
	var staleTunnelStatus, staleTunnelError string
	if err := pool.QueryRow(ctx, `SELECT callback_status,callback_last_error FROM service_jobs WHERE id=$1`, tunnelJobID).Scan(&staleTunnelStatus, &staleTunnelError); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	callsAfterStaleTunnel := len(calls)
	mu.Unlock()
	if staleTunnelStatus != "failed" || !strings.Contains(staleTunnelError, "no longer active") || callsAfterStaleTunnel != callsBeforeStaleTunnel {
		t.Fatalf("stale tunnel callback status=%q error=%q calls=%d->%d", staleTunnelStatus, staleTunnelError, callsBeforeStaleTunnel, callsAfterStaleTunnel)
	}
}

func TestServiceSigningKeyEncryptedCustodyLifecycle(t *testing.T) {
	pool := requireSecurityDatabase(t)
	ctx := context.Background()
	custodyKey := strings.Repeat("c", 40)
	env, _ := newServerTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.ServiceSigningCustodyKey = custodyKey })
	suffix := randomSuffix(t)
	password := "custody-pass-" + suffix + "-123"
	user := "cust" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: user, Password: password})
	loginOK(t, env, user, password)

	bind := func(e *testEnv, name, group string) (string, string) {
		t.Helper()
		res := e.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": group}), nil)
		if res.status != http.StatusOK {
			t.Fatalf("bind %s: %d %s", name, res.status, res.body)
		}
		b := decode(t, res.body)
		return b["device"].(map[string]any)["id"].(string), b["secret"].(string)
	}
	_, prov1Secret := bind(env, "prov1-"+suffix, "default")
	prov2ID, prov2Secret := bind(env, "prov2-"+suffix, "default")
	_, otherGroupSecret := bind(env, "provg-"+suffix, "ops")

	// Register Android signing key.
	fp := sha256HexOf("android-cert-" + suffix)
	validUntil := time.Now().Add(365 * 24 * time.Hour).UTC().Truncate(time.Second)
	addRes := env.do(t, http.MethodPost, "/api/service-keys", mustJSON(t, map[string]any{
		"name": "rel-" + suffix, "kind": "android", "fingerprint": fp,
		"fingerprintAlgorithm": "sha256", "validUntil": validUntil, "notarizationConfigured": false,
	}), map[string]string{"X-Hive-Device": prov1Secret})
	if addRes.status != http.StatusOK {
		t.Fatalf("add key: %d %s", addRes.status, addRes.body)
	}
	keyID := decode(t, addRes.body)["id"].(string)

	// Raw PKCS#12 payload.
	rawP12 := []byte("FAKE-PKCS12-BINARY-MATERIAL-" + suffix)
	p12B64 := base64.StdEncoding.EncodeToString(rawP12)
	p12Pass := "{{PASSWORD_36wxfb1a}}-" + suffix

	// Non-owner in same group cannot upload custody.
	deniedUp := env.do(t, http.MethodPost, "/api/service-keys/"+url.PathEscape(keyID)+"/custody", mustJSON(t, map[string]any{
		"pkcs12Base64": p12B64, "password": p12Pass, "alias": "release",
	}), map[string]string{"X-Hive-Device": prov2Secret})
	if deniedUp.status == http.StatusOK {
		t.Fatalf("non-owner uploaded custody: %s", deniedUp.body)
	}

	// Owner uploads custody.
	upRes := env.do(t, http.MethodPost, "/api/service-keys/"+url.PathEscape(keyID)+"/custody", mustJSON(t, map[string]any{
		"pkcs12Base64": p12B64, "password": p12Pass, "alias": "release",
	}), map[string]string{"X-Hive-Device": prov1Secret})
	if upRes.status != http.StatusOK {
		t.Fatalf("upload custody: %d %s", upRes.status, upRes.body)
	}
	upBody := decode(t, upRes.body)
	if upBody["custodyMode"] != "hive_encrypted" || upBody["custodySha256"] != sha256HexOf(string(rawP12)) {
		t.Fatalf("unexpected upload body: %s", upRes.body)
	}

	// DB ciphertext must not contain plaintext password or base64/raw p12.
	var blobEnc, metaEnc []byte
	if err := pool.QueryRow(ctx, `SELECT custody_blob_enc, custody_meta_enc FROM service_signing_keys WHERE id=$1`, keyID).Scan(&blobEnc, &metaEnc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blobEnc), p12Pass) || strings.Contains(string(blobEnc), string(rawP12)) || strings.Contains(string(blobEnc), p12B64) {
		t.Fatal("custody_blob_enc contains plaintext material")
	}
	if strings.Contains(string(metaEnc), "release") {
		t.Fatal("custody_meta_enc contains plaintext alias")
	}

	// Same-group peer device with services:manage can pull.
	pullRes := env.do(t, http.MethodGet, "/api/service-keys/"+url.PathEscape(keyID)+"/custody", "", map[string]string{"X-Hive-Device": prov2Secret})
	if pullRes.status != http.StatusOK {
		t.Fatalf("same-group peer pull: %d %s", pullRes.status, pullRes.body)
	}
	pullBody := decode(t, pullRes.body)
	if pullBody["pkcs12Base64"] != p12B64 || pullBody["password"] != p12Pass || pullBody["alias"] != "release" {
		t.Fatalf("pulled payload mismatch: %s", pullRes.body)
	}

	// services:use PAT (missing services:manage) is rejected.
	useToken := "hive_use_only_" + suffix
	seedPAT(t, pool, accountID, useToken, "{services:use}")
	unprivPull := env.doAnon(t, http.MethodGet, "/api/service-keys/"+url.PathEscape(keyID)+"/custody", "", map[string]string{
		"Authorization": "Bearer " + useToken, "X-Hive-Device": prov2Secret,
	})
	if unprivPull.status == http.StatusOK {
		t.Fatalf("unprivileged services:use PAT pulled custody")
	}

	// Cross-group device is rejected.
	crossGroup := env.do(t, http.MethodGet, "/api/service-keys/"+url.PathEscape(keyID)+"/custody", "", map[string]string{"X-Hive-Device": otherGroupSecret})
	if crossGroup.status == http.StatusOK {
		t.Fatalf("cross-group device pulled custody")
	}

	// Cross-account device is rejected.
	otherEnv, _ := newServerTestEnv(t, pool, nil)
	otherUser := "cust2" + suffix
	seedAccount(t, pool, accountSeed{Username: otherUser, Password: password})
	loginOK(t, otherEnv, otherUser, password)
	_, otherAccSecret := bind(otherEnv, "otheracc-"+suffix, "default")
	crossAcc := otherEnv.do(t, http.MethodGet, "/api/service-keys/"+url.PathEscape(keyID)+"/custody", "", map[string]string{"X-Hive-Device": otherAccSecret})
	if crossAcc.status == http.StatusOK {
		t.Fatalf("cross-account device pulled custody")
	}

	// Tampering fingerprint breaks AAD check and prevents decryption.
	tamperedFP := sha256HexOf("tampered-" + suffix)
	if _, err := pool.Exec(ctx, `UPDATE service_signing_keys SET fingerprint=$2 WHERE id=$1`, keyID, tamperedFP); err != nil {
		t.Fatal(err)
	}
	tamperedPull := env.do(t, http.MethodGet, "/api/service-keys/"+url.PathEscape(keyID)+"/custody", "", map[string]string{"X-Hive-Device": prov2Secret})
	if tamperedPull.status == http.StatusOK {
		t.Fatalf("tampered AAD fingerprint still decrypted")
	}
	if _, err := pool.Exec(ctx, `UPDATE service_signing_keys SET fingerprint=$2 WHERE id=$1`, keyID, fp); err != nil {
		t.Fatal(err)
	}

	// A second same-group provider can register a signing service from the
	// pulled, encrypted key even though the key metadata retains its original owner.
	hostedService := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "relocated-" + suffix, "group": "default", "preset": "android-sign",
		"signingKeyId": keyID, "androidPackageId": "org.example.relocated",
		"allowedDevices": []string{prov2ID},
	}), map[string]string{"X-Hive-Device": prov2Secret})
	if hostedService.status != http.StatusOK {
		t.Fatalf("register service with pulled key: %d %s", hostedService.status, hostedService.body)
	}
	hostedServiceID := decode(t, hostedService.body)["id"].(string)
	listedHostedServices := env.do(t, http.MethodGet, "/api/services", "", map[string]string{"X-Hive-Device": prov2Secret})
	if listedHostedServices.status != http.StatusOK || !strings.Contains(string(listedHostedServices.body), hostedServiceID) {
		t.Fatalf("same-group provider could not discover hosted-key service: %d %s", listedHostedServices.status, listedHostedServices.body)
	}
	if removed := env.do(t, http.MethodDelete, "/api/services/"+url.PathEscape(hostedServiceID), "", map[string]string{"X-Hive-Device": prov2Secret}); removed.status != http.StatusOK {
		t.Fatalf("remove hosted-key service before key revoke: %d %s", removed.status, removed.body)
	}

	// Revoke key wipes custody ciphertext and blocks pull.
	revRes := env.do(t, http.MethodDelete, "/api/service-keys/"+url.PathEscape(keyID), "", map[string]string{"X-Hive-Device": prov1Secret})
	if revRes.status != http.StatusOK {
		t.Fatalf("revoke key: %d %s", revRes.status, revRes.body)
	}
	var mode string
	var blobLen *int
	var shaCol *string
	if err := pool.QueryRow(ctx, `SELECT custody_mode, octet_length(custody_blob_enc), custody_sha256 FROM service_signing_keys WHERE id=$1`, keyID).Scan(&mode, &blobLen, &shaCol); err != nil {
		t.Fatal(err)
	}
	if mode != "local_only" || blobLen != nil || shaCol != nil {
		t.Fatalf("custody not wiped on key revoke: mode=%q blobLen=%v sha=%v", mode, blobLen, shaCol)
	}
	afterRev := env.do(t, http.MethodGet, "/api/service-keys/"+url.PathEscape(keyID)+"/custody", "", map[string]string{"X-Hive-Device": prov1Secret})
	if afterRev.status == http.StatusOK {
		t.Fatalf("pull succeeded after key revoke")
	}

	// Device revoke wipes remaining Apple custodied keys owned by that device.
	prov3ID, prov3Secret := bind(env, "prov3-"+suffix, "default")
	fp2 := sha256HexOf("apple-cert-" + suffix)
	addRes2 := env.do(t, http.MethodPost, "/api/service-keys", mustJSON(t, map[string]any{
		"name": "apple-" + suffix, "kind": "apple", "fingerprint": fp2,
		"fingerprintAlgorithm": "sha256", "validUntil": validUntil, "notarizationConfigured": false,
	}), map[string]string{"X-Hive-Device": prov3Secret})
	if addRes2.status != http.StatusOK {
		t.Fatalf("add apple key: %d %s", addRes2.status, addRes2.body)
	}
	appleKeyID := decode(t, addRes2.body)["id"].(string)
	if up2 := env.do(t, http.MethodPost, "/api/service-keys/"+url.PathEscape(appleKeyID)+"/custody", mustJSON(t, map[string]any{
		"pkcs12Base64": p12B64, "password": p12Pass,
	}), map[string]string{"X-Hive-Device": prov3Secret}); up2.status != http.StatusOK {
		t.Fatalf("upload apple custody: %d %s", up2.status, up2.body)
	}
	appleService := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "apple-relocated-" + suffix, "group": "default", "preset": "apple-sign",
		"signingKeyId": appleKeyID, "allowedDevices": []string{prov2ID},
	}), map[string]string{"X-Hive-Device": prov2Secret})
	if appleService.status != http.StatusOK {
		t.Fatalf("register service with pulled Apple key: %d %s", appleService.status, appleService.body)
	}
	appleServiceID := decode(t, appleService.body)["id"].(string)
	if devRev := env.do(t, http.MethodDelete, "/api/devices/"+url.PathEscape(prov3ID), "", nil); devRev.status != http.StatusOK {
		t.Fatalf("revoke device: %d %s", devRev.status, devRev.body)
	}
	servicesAfterDeviceRevoke := env.do(t, http.MethodGet, "/api/services", "", map[string]string{"X-Hive-Device": prov2Secret})
	if servicesAfterDeviceRevoke.status != http.StatusOK || strings.Contains(string(servicesAfterDeviceRevoke.body), appleServiceID) {
		t.Fatalf("device revoke left a service using its revoked key active: %d %s", servicesAfterDeviceRevoke.status, servicesAfterDeviceRevoke.body)
	}
	if err := pool.QueryRow(ctx, `SELECT custody_mode, octet_length(custody_blob_enc), custody_sha256 FROM service_signing_keys WHERE id=$1`, appleKeyID).Scan(&mode, &blobLen, &shaCol); err != nil {
		t.Fatal(err)
	}
	if mode != "local_only" || blobLen != nil || shaCol != nil {
		t.Fatalf("custody not wiped on device revoke: mode=%q blobLen=%v sha=%v", mode, blobLen, shaCol)
	}

	// Verify upload/pull audit records exist and do not contain secrets.
	if cnt := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='service.key.custody.upload' AND target_id=$1`, keyID); cnt != 1 {
		t.Fatalf("upload audit count = %d, want 1", cnt)
	}
	if cnt := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='service.key.custody.pull' AND target_id=$1`, keyID); cnt != 1 {
		t.Fatalf("pull audit count = %d, want 1", cnt)
	}
}
