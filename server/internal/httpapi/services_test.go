package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

func TestPrivateServicesDeviceRegistryAndJobIsolation(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "private services " + suffix + " 123"
	username := "svc" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	bind := func(name string) (id, secret string) {
		t.Helper()
		res := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{
			"name": name, "group": "default",
		}), nil)
		if res.status != http.StatusOK {
			t.Fatalf("bind %s status = %d, body %s", name, res.status, res.body)
		}
		body := decode(t, res.body)
		device, ok := body["device"].(map[string]any)
		if !ok {
			t.Fatalf("bind %s missing device object: %s", name, res.body)
		}
		id, _ = device["id"].(string)
		secret, _ = body["secret"].(string)
		if id == "" || secret == "" {
			t.Fatalf("bind %s missing id or one-time secret: %s", name, res.body)
		}
		return id, secret
	}

	_, providerSecret := bind("provider-" + suffix)
	callerID, callerSecret := bind("caller-" + suffix)
	_, otherCallerSecret := bind("other-" + suffix)

	devices := env.do(t, http.MethodGet, "/api/devices", "", nil)
	if devices.status != http.StatusOK {
		t.Fatalf("device list status = %d, body %s", devices.status, devices.body)
	}
	if strings.Contains(string(devices.body), providerSecret) || strings.Contains(string(devices.body), callerSecret) || strings.Contains(string(devices.body), otherCallerSecret) {
		t.Fatalf("device list leaked one-time credentials: %s", devices.body)
	}
	listedDevices := findItems(t, devices.body, "items")
	if len(listedDevices) < 3 {
		t.Fatalf("listed %d devices, want the three just bound: %s", len(listedDevices), devices.body)
	}

	serviceResponse := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name":           "signing-" + suffix,
		"group":          "default",
		"preset":         "command",
		"allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceResponse.status != http.StatusOK {
		t.Fatalf("register service status = %d, body %s", serviceResponse.status, serviceResponse.body)
	}
	service := decode(t, serviceResponse.body)
	serviceID, _ := service["id"].(string)
	if serviceID == "" {
		t.Fatalf("registered service missing id: %s", serviceResponse.body)
	}

	callerServices := env.do(t, http.MethodGet, "/api/services", "", map[string]string{"X-Hive-Device": callerSecret})
	if callerServices.status != http.StatusOK {
		t.Fatalf("authorized caller service list status = %d, body %s", callerServices.status, callerServices.body)
	}
	items := findItems(t, callerServices.body, "items")
	if len(items) != 1 || items[0]["id"] != serviceID || items[0]["name"] != service["name"] {
		t.Fatalf("authorized caller services = %v, want registered service %s", items, serviceID)
	}
	if _, leaked := items[0]["command"]; leaked {
		t.Fatalf("service discovery exposed a local command: %v", items[0])
	}
	if _, leaked := items[0]["secret"]; leaked {
		t.Fatalf("service discovery exposed a device credential: %v", items[0])
	}
	otherCallerServices := env.do(t, http.MethodGet, "/api/services", "", map[string]string{"X-Hive-Device": otherCallerSecret})
	if otherCallerServices.status != http.StatusOK || len(findItems(t, otherCallerServices.body, "items")) != 0 {
		t.Fatalf("same-group unlisted device discovered service status=%d body=%s", otherCallerServices.status, otherCallerServices.body)
	}

	input := []byte("artifact bytes remain outside the control plane")
	inputHash := sha256HexOf(string(input))
	jobResponse := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputBytes": len(input), "inputSha256": inputHash,
	}), map[string]string{"X-Hive-Device": callerSecret})
	if jobResponse.status != http.StatusOK {
		t.Fatalf("create job status = %d, body %s", jobResponse.status, jobResponse.body)
	}
	jobBody := decode(t, jobResponse.body)
	job, ok := jobBody["job"].(map[string]any)
	if !ok {
		t.Fatalf("create job missing job object: %s", jobResponse.body)
	}
	jobID, _ := job["id"].(string)
	transferID, _ := jobBody["uploadTransferId"].(string)
	if jobID == "" || transferID == "" || job["state"] != "uploading" {
		t.Fatalf("created job = %v, transfer = %q", job, transferID)
	}
	if strings.Contains(string(jobResponse.body), string(input)) {
		t.Fatalf("job control-plane response leaked artifact bytes: %s", jobResponse.body)
	}

	otherStatus := env.do(t, http.MethodGet, "/api/service-jobs/"+jobID, "", map[string]string{"X-Hive-Device": otherCallerSecret})
	if otherStatus.status != http.StatusNotFound {
		t.Errorf("another device status = %d, want 404 (body %s)", otherStatus.status, otherStatus.body)
	}

	acceptedTooEarly := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
		"action": "accepted", "inputBytes": len(input), "inputSha256": inputHash, "leaseToken": "not-the-provider-lease",
	}), map[string]string{"X-Hive-Device": providerSecret})
	if acceptedTooEarly.status != http.StatusConflict {
		t.Errorf("provider accepted before upload completion = %d, want 409 (body %s)", acceptedTooEarly.status, acceptedTooEarly.body)
	}

	revoked := env.do(t, http.MethodDelete, "/api/devices/"+callerID, "", nil)
	if revoked.status != http.StatusOK {
		t.Fatalf("revoke caller device status = %d, body %s", revoked.status, revoked.body)
	}
	denied := env.do(t, http.MethodGet, "/api/services", "", map[string]string{"X-Hive-Device": callerSecret})
	if denied.status != http.StatusForbidden {
		t.Errorf("revoked caller service list = %d, want 403 (body %s)", denied.status, denied.body)
	}

}

// TestPrivateServiceAcceptedReportIsIdempotentForSameLease covers the server
// half of acceptance retries: if the first accepted response is lost, the
// provider resends accepted and must succeed without counting a new attempt
// or writing duplicate audit rows.
func TestPrivateServiceAcceptedReportIsIdempotentForSameLease(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "accept idem " + suffix + " 123"
	username := "acceptidem" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	bind := func(name string) (string, string) {
		t.Helper()
		res := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": "default"}), nil)
		if res.status != http.StatusOK {
			t.Fatalf("bind device status=%d body=%s", res.status, res.body)
		}
		body := decode(t, res.body)
		return body["device"].(map[string]any)["id"].(string), body["secret"].(string)
	}
	_, providerSecret := bind("provider-" + suffix)
	callerID, callerSecret := bind("caller-" + suffix)
	serviceRes := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "acceptidem-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceRes.status != http.StatusOK {
		t.Fatalf("register service status=%d body=%s", serviceRes.status, serviceRes.body)
	}
	serviceID := decode(t, serviceRes.body)["id"].(string)
	const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	providerWS := dialPrivateServiceTestWS(t, ctx, env, "/api/services/listen", providerSecret)
	defer providerWS.CloseNow()
	jobRes := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputPresent": false, "inputBytes": 0, "inputSha256": emptyHash, "inputFormat": "bin",
	}), map[string]string{"X-Hive-Device": callerSecret})
	if jobRes.status != http.StatusOK {
		t.Fatalf("create job status=%d body=%s", jobRes.status, jobRes.body)
	}
	jobID := decode(t, jobRes.body)["job"].(map[string]any)["id"].(string)
	_, evData, err := providerWS.Read(ctx)
	if err != nil {
		t.Fatalf("read provider event: %v", err)
	}
	var ev struct {
		LeaseToken string `json:"leaseToken"`
	}
	if err := json.Unmarshal(evData, &ev); err != nil || ev.LeaseToken == "" {
		t.Fatalf("provider event=%s err=%v", evData, err)
	}
	reportBody := mustJSON(t, map[string]any{
		"action": "accepted", "inputBytes": 0, "inputSha256": emptyHash, "leaseToken": ev.LeaseToken,
	})
	first := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", reportBody, map[string]string{"X-Hive-Device": providerSecret})
	if first.status != http.StatusOK {
		t.Fatalf("first accepted status=%d body=%s", first.status, first.body)
	}
	var attempts int
	if err := pool.QueryRow(ctx, `SELECT attempts FROM service_jobs WHERE id=$1`, jobID).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 {
		t.Fatalf("attempts=%d want 1 after first accepted", attempts)
	}
	second := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", reportBody, map[string]string{"X-Hive-Device": providerSecret})
	if second.status != http.StatusOK {
		t.Fatalf("retried accepted status=%d body=%s", second.status, second.body)
	}
	if err := pool.QueryRow(ctx, `SELECT attempts FROM service_jobs WHERE id=$1`, jobID).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 {
		t.Fatalf("attempts=%d want 1 after retried accepted", attempts)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='service.job.report' AND target_id=$1`, jobID); got != 1 {
		t.Fatalf("service.job.report audit rows=%d want 1", got)
	}
	// A different lease cannot reuse the idempotent acceptance path.
	stale := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
		"action": "accepted", "inputBytes": 0, "inputSha256": emptyHash, "leaseToken": "stale-lease-" + suffix,
	}), map[string]string{"X-Hive-Device": providerSecret})
	if stale.status != http.StatusConflict {
		t.Fatalf("stale lease accepted status=%d body=%s, want 409", stale.status, stale.body)
	}
}

func TestPrivateServicesRejectsCommandWithoutExplicitAllowlist(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "allowlist " + suffix + " 123"
	username := "allow" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	response := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": "provider-" + suffix, "group": "default"}), nil)
	if response.status != http.StatusOK {
		t.Fatalf("bind provider status=%d body=%s", response.status, response.body)
	}
	providerSecret := decode(t, response.body)["secret"].(string)
	service := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "open-command-" + suffix, "group": "default", "preset": "command",
	}), map[string]string{"X-Hive-Device": providerSecret})
	if service.status != http.StatusBadRequest && service.status != http.StatusUnprocessableEntity {
		t.Fatalf("command without allowlist status=%d body=%s", service.status, service.body)
	}
}

func TestPrivateServiceManageTokenCanReconcileProviderServiceBindings(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "service manage list " + suffix + " 123"
	username := "svcmanagelist" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	provider := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{
		"name": "provider-" + suffix, "group": "default",
	}), nil)
	if provider.status != http.StatusOK {
		t.Fatalf("bind provider status=%d body=%s", provider.status, provider.body)
	}
	providerSecret := decode(t, provider.body)["secret"].(string)
	service := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "manage-list-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{decode(t, provider.body)["device"].(map[string]any)["id"].(string)},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if service.status != http.StatusOK {
		t.Fatalf("register provider service status=%d body=%s", service.status, service.body)
	}
	token := "hive_service_manage_" + suffix
	seedPAT(t, pool, accountID, token, "{services:manage}")
	listed := env.doAnon(t, http.MethodGet, "/api/services", "", map[string]string{"Authorization": "Bearer " + token, "X-Hive-Device": providerSecret})
	if listed.status != http.StatusOK || !strings.Contains(string(listed.body), decode(t, service.body)["id"].(string)) {
		t.Fatalf("services:manage token could not read current provider bindings: status=%d body=%s", listed.status, listed.body)
	}
}

func TestPrivateServicesRejectsAndroidServiceWithoutPackageID(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "android package " + suffix + " 123"
	username := "androidpkg" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	bind := func(name string) (string, string) {
		t.Helper()
		response := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name + suffix, "group": "default"}), nil)
		if response.status != http.StatusOK {
			t.Fatalf("bind device status=%d body=%s", response.status, response.body)
		}
		body := decode(t, response.body)
		return body["device"].(map[string]any)["id"].(string), body["secret"].(string)
	}
	callerID, _ := bind("caller-")
	_, providerSecret := bind("provider-")
	key := env.do(t, http.MethodPost, "/api/service-keys", mustJSON(t, map[string]any{
		"name": "key-" + suffix, "kind": "android", "fingerprint": strings.Repeat("a", 64),
		"fingerprintAlgorithm": "sha256", "validUntil": time.Now().AddDate(2, 0, 0),
	}), map[string]string{"X-Hive-Device": providerSecret})
	if key.status != http.StatusOK {
		t.Fatalf("register key status=%d body=%s", key.status, key.body)
	}
	withoutPackage := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "android-no-package-" + suffix, "group": "default", "preset": "android-sign",
		"signingKeyId": decode(t, key.body)["id"], "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if withoutPackage.status != http.StatusBadRequest && withoutPackage.status != http.StatusUnprocessableEntity {
		t.Fatalf("Android service without package ID status=%d body=%s", withoutPackage.status, withoutPackage.body)
	}
}

func TestServiceDeviceCredentialRotationExpiresAndHasShortOverlap(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "device credential " + suffix + " 123"
	username := "devcred" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	bind := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": "provider-" + suffix, "group": "default"}), nil)
	if bind.status != http.StatusOK {
		t.Fatalf("bind provider status=%d body=%s", bind.status, bind.body)
	}
	bindBody := decode(t, bind.body)
	deviceID := bindBody["device"].(map[string]any)["id"].(string)
	oldSecret := bindBody["secret"].(string)
	if bindBody["device"].(map[string]any)["secretExpiresAt"] == nil {
		t.Fatalf("device bind response omitted credential expiration: %s", bind.body)
	}

	const rotationKey = "device-rotation-retry-0123456789"
	rotate := env.do(t, http.MethodPost, "/api/devices/"+url.PathEscape(deviceID)+"/rotate-secret", "{}", map[string]string{"Idempotency-Key": rotationKey})
	if rotate.status != http.StatusOK {
		t.Fatalf("rotate device credential status=%d body=%s", rotate.status, rotate.body)
	}
	rotateBody := decode(t, rotate.body)
	newSecret := rotateBody["secret"].(string)
	deviceInfo := rotateBody["device"].(map[string]any)
	if newSecret == oldSecret || deviceInfo["secretExpiresAt"] == nil || deviceInfo["previousSecretExpiresAt"] == nil {
		t.Fatalf("rotated device response did not expose a new bounded credential and overlap: %s", rotate.body)
	}
	replayedRotation := env.do(t, http.MethodPost, "/api/devices/"+url.PathEscape(deviceID)+"/rotate-secret", "{}", map[string]string{"Idempotency-Key": rotationKey})
	if replayedRotation.status != http.StatusOK || decode(t, replayedRotation.body)["secret"] != newSecret {
		t.Fatalf("lost-response credential rotation did not return the same secret: status=%d body=%s", replayedRotation.status, replayedRotation.body)
	}
	if countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='service.device.secret.rotate' AND target_id=$1`, deviceID) != 1 {
		t.Fatal("replayed credential rotation duplicated its audit record")
	}
	concurrentRotation := env.do(t, http.MethodPost, "/api/devices/"+url.PathEscape(deviceID)+"/rotate-secret", "{}", map[string]string{"Idempotency-Key": "device-rotation-second-012345"})
	if concurrentRotation.status != http.StatusConflict {
		t.Fatalf("different credential rotation overlapped the grace period: status=%d body=%s", concurrentRotation.status, concurrentRotation.body)
	}
	if listed := env.do(t, http.MethodGet, "/api/devices", "", nil); listed.status != http.StatusOK || strings.Contains(string(listed.body), oldSecret) || strings.Contains(string(listed.body), newSecret) {
		t.Fatalf("device list leaked credential material or failed: status=%d body=%s", listed.status, listed.body)
	}
	for label, secret := range map[string]string{"current": newSecret, "overlap": oldSecret} {
		response := env.do(t, http.MethodGet, "/api/services", "", map[string]string{"X-Hive-Device": secret})
		if response.status != http.StatusOK {
			t.Fatalf("%s credential rejected during rotation overlap: status=%d body=%s", label, response.status, response.body)
		}
	}
	if _, err := pool.Exec(context.Background(), `UPDATE service_devices SET previous_secret_expires_at=now()-interval '1 second' WHERE id=$1`, deviceID); err != nil {
		t.Fatal(err)
	}
	oldExpired := env.do(t, http.MethodGet, "/api/services", "", map[string]string{"X-Hive-Device": oldSecret})
	if oldExpired.status != http.StatusForbidden {
		t.Fatalf("expired previous credential status=%d body=%s, want 403", oldExpired.status, oldExpired.body)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE service_devices SET secret_expires_at=now()-interval '1 second' WHERE id=$1`, deviceID); err != nil {
		t.Fatal(err)
	}
	currentExpired := env.do(t, http.MethodGet, "/api/services", "", map[string]string{"X-Hive-Device": newSecret})
	if currentExpired.status != http.StatusForbidden {
		t.Fatalf("expired current credential status=%d body=%s, want 403", currentExpired.status, currentExpired.body)
	}
}

func TestPrivateServiceJobIdempotencyReturnsExistingJobWithoutDuplicateAudit(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "service idempotency " + suffix + " 123"
	username := "svcidem" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	bind := func(name string) (string, string) {
		t.Helper()
		response := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name + suffix, "group": "default"}), nil)
		if response.status != http.StatusOK {
			t.Fatalf("bind device status=%d body=%s", response.status, response.body)
		}
		body := decode(t, response.body)
		return body["device"].(map[string]any)["id"].(string), body["secret"].(string)
	}
	_, providerSecret := bind("provider-")
	callerID, callerSecret := bind("caller-")
	service := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "idempotent-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if service.status != http.StatusOK {
		t.Fatalf("register command service status=%d body=%s", service.status, service.body)
	}
	serviceID := decode(t, service.body)["id"].(string)
	const idempotencyKey = "job-retry-0123456789"
	request := map[string]any{
		"serviceId": serviceID, "inputPresent": false, "inputBytes": 0,
		"inputSha256": "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"inputFormat": "bin", "args": []string{"--target", "linux"}, "idempotencyKey": idempotencyKey,
	}
	create := func(body map[string]any) httpResult {
		t.Helper()
		return env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, body), map[string]string{"X-Hive-Device": callerSecret})
	}
	first := create(request)
	if first.status != http.StatusOK {
		t.Fatalf("first idempotent job create status=%d body=%s", first.status, first.body)
	}
	second := create(request)
	if second.status != http.StatusOK {
		t.Fatalf("replayed idempotent job create status=%d body=%s", second.status, second.body)
	}
	firstID := decode(t, first.body)["job"].(map[string]any)["id"].(string)
	secondID := decode(t, second.body)["job"].(map[string]any)["id"].(string)
	if firstID != secondID {
		t.Fatalf("idempotent retry created a new job: first=%s second=%s", firstID, secondID)
	}
	if countRows(t, pool, `SELECT count(*) FROM service_jobs WHERE id=$1`, firstID) != 1 || countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='service.job.create' AND target_id=$1`, firstID) != 1 {
		t.Fatal("idempotent retry duplicated the service job or its audit/measurement event")
	}
	differentRequest := map[string]any{}
	for key, value := range request {
		differentRequest[key] = value
	}
	differentRequest["args"] = []string{"--target", "macos"}
	reusedKey := create(differentRequest)
	if reusedKey.status != http.StatusConflict {
		t.Fatalf("same idempotency key with different payload status=%d body=%s", reusedKey.status, reusedKey.body)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE service_jobs SET state='succeeded',finished_at=now(),output_bytes=0,output_hash=$2 WHERE id=$1`, firstID, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"); err != nil {
		t.Fatal(err)
	}
	fetch := func() httpResult {
		t.Helper()
		return env.do(t, http.MethodPost, "/api/service-jobs/"+url.PathEscape(firstID)+"/downloads", "{}", map[string]string{
			"X-Hive-Device": callerSecret, "Idempotency-Key": "fetch-retry-0123456789",
		})
	}
	firstFetch, secondFetch := fetch(), fetch()
	if firstFetch.status != http.StatusOK || secondFetch.status != http.StatusOK {
		t.Fatalf("idempotent fetch responses = %d/%d, bodies %s / %s", firstFetch.status, secondFetch.status, firstFetch.body, secondFetch.body)
	}
	firstTransfer := decode(t, firstFetch.body)["downloadTransferId"].(string)
	secondTransfer := decode(t, secondFetch.body)["downloadTransferId"].(string)
	if firstTransfer != secondTransfer || countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE job_id=$1 AND direction='download' AND requester_id=$2`, firstID, callerID) != 1 {
		t.Fatalf("idempotent fetch created duplicate transfers: %s / %s", firstTransfer, secondTransfer)
	}
	foreignDevice := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{
		"name": "foreign-group-" + suffix, "group": "other-group",
	}), nil)
	if foreignDevice.status != http.StatusOK {
		t.Fatalf("bind cross-group requester status=%d body=%s", foreignDevice.status, foreignDevice.body)
	}
	foreignRequesterID := decode(t, foreignDevice.body)["device"].(map[string]any)["id"].(string)
	if _, err := pool.Exec(context.Background(), `UPDATE service_transfers SET requester_id=$1 WHERE id=$2`, foreignRequesterID, firstTransfer); err == nil {
		t.Fatal("database allowed a download requester from another group")
	}
	if countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='service.job.fetch' AND target_id=$1`, firstID) != 1 {
		t.Fatal("idempotent fetch retry duplicated its audit/measurement event")
	}
	if _, err := pool.Exec(context.Background(), `UPDATE service_jobs SET expires_at=now()-interval '1 second' WHERE id=$1`, firstID); err != nil {
		t.Fatal(err)
	}
	expiredFetch := env.do(t, http.MethodPost, "/api/service-jobs/"+url.PathEscape(firstID)+"/downloads", "{}", map[string]string{
		"X-Hive-Device": callerSecret, "Idempotency-Key": "fetch-expired-012345",
	})
	if expiredFetch.status != http.StatusNotFound && expiredFetch.status != http.StatusConflict {
		t.Fatalf("expired fetch status=%d body=%s, want 404 or 409", expiredFetch.status, expiredFetch.body)
	}
	if countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE job_id=$1 AND direction='download'`, firstID) != 1 {
		t.Fatal("expired fetch created an unusable download transfer")
	}
}

func TestPrivateServiceJobAndFetchRateLimitsAreBounded(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "service rate limit " + suffix + " 123"
	username := "svcrate" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	device := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": "caller-" + suffix, "group": "default"}), nil)
	if device.status != http.StatusOK {
		t.Fatalf("bind caller status=%d body=%s", device.status, device.body)
	}
	deviceSecret := decode(t, device.body)["secret"].(string)
	validNoInput := mustJSON(t, map[string]any{
		"serviceId": "11111111-2222-4333-8444-555555555555", "inputPresent": false,
		"inputBytes": 0, "inputSha256": "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
	})
	lastJob := httpResult{}
	for i := 0; i < 11; i++ {
		lastJob = env.do(t, http.MethodPost, "/api/service-jobs", validNoInput, map[string]string{"X-Hive-Device": deviceSecret})
	}
	if lastJob.status != http.StatusTooManyRequests || lastJob.header.Get("Retry-After") == "" {
		t.Fatalf("job create over-limit status=%d retry-after=%q body=%s", lastJob.status, lastJob.header.Get("Retry-After"), lastJob.body)
	}
	lastFetch := httpResult{}
	for i := 0; i < 21; i++ {
		lastFetch = env.do(t, http.MethodPost, "/api/service-jobs/11111111-2222-4333-8444-555555555555/downloads", "{}", map[string]string{"X-Hive-Device": deviceSecret})
	}
	if lastFetch.status != http.StatusTooManyRequests || lastFetch.header.Get("Retry-After") == "" {
		t.Fatalf("fetch over-limit status=%d retry-after=%q body=%s", lastFetch.status, lastFetch.header.Get("Retry-After"), lastFetch.body)
	}
}

func TestPrivateServiceNoInputExecutionAndWebSocketResultRoundTrip(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "private service no-input " + suffix + " 123"
	username := "nsi" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	bind := func(name string) (string, string) {
		t.Helper()
		res := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": "default"}), nil)
		if res.status != http.StatusOK {
			t.Fatalf("bind %s status = %d, body %s", name, res.status, res.body)
		}
		response := decode(t, res.body)
		device := response["device"].(map[string]any)
		return device["id"].(string), response["secret"].(string)
	}
	_, providerSecret := bind("provider-" + suffix)
	callerID, callerSecret := bind("caller-" + suffix)
	followupID, followupSecret := bind("followup-" + suffix)
	_, unauthorizedSecret := bind("unauthorized-" + suffix)
	serviceRes := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "argv-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID, followupID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceRes.status != http.StatusOK {
		t.Fatalf("register service status = %d, body %s", serviceRes.status, serviceRes.body)
	}
	serviceID := decode(t, serviceRes.body)["id"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	providerConn := dialPrivateServiceTestWS(t, ctx, env, "/api/services/listen", providerSecret)
	defer providerConn.CloseNow()

	args := []string{"--repository", "owner/project with spaces", ";$(touch /tmp/hive-should-not-expand)"}
	const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	createRes := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputBytes": 0, "inputSha256": emptyHash, "inputFormat": "bin", "inputPresent": false, "args": args,
	}), map[string]string{"X-Hive-Device": callerSecret})
	if createRes.status != http.StatusOK {
		t.Fatalf("create no-input service job status = %d, body %s", createRes.status, createRes.body)
	}
	created := decode(t, createRes.body)
	job := created["job"].(map[string]any)
	jobID := job["id"].(string)
	followupStatus := env.do(t, http.MethodGet, "/api/service-jobs/"+jobID, "", map[string]string{"X-Hive-Device": followupSecret})
	if followupStatus.status != http.StatusOK {
		t.Fatalf("authorized follow-up device status = %d, body %s", followupStatus.status, followupStatus.body)
	}
	unauthorizedStatus := env.do(t, http.MethodGet, "/api/service-jobs/"+jobID, "", map[string]string{"X-Hive-Device": unauthorizedSecret})
	if unauthorizedStatus.status != http.StatusNotFound {
		t.Fatalf("unauthorized follow-up device status = %d, want 404, body %s", unauthorizedStatus.status, unauthorizedStatus.body)
	}
	if _, exists := created["uploadTransferId"]; exists {
		t.Fatalf("no-input request created a fake upload transfer: %s", createRes.body)
	}
	if job["inputPresent"] != false || job["inputBytes"] != float64(0) || job["inputSha256"] != emptyHash {
		t.Fatalf("no-input job metadata = %v", job)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE job_id=$1 AND direction='upload'`, jobID); got != 0 {
		t.Fatalf("no-input job recorded %d upload transfers, want 0", got)
	}
	statusRes := env.do(t, http.MethodGet, "/api/service-jobs/"+jobID, "", map[string]string{"X-Hive-Device": callerSecret})
	if statusRes.status != http.StatusOK {
		t.Fatalf("query no-input job status = %d, body %s", statusRes.status, statusRes.body)
	}
	statusBody := decode(t, statusRes.body)
	statusJob, ok := statusBody["job"].(map[string]any)
	if !ok {
		statusJob = statusBody
	}
	if statusJob["inputPresent"] != false || statusJob["inputBytes"] != float64(0) {
		t.Fatalf("no-input status metadata = %v", statusJob)
	}
	var encryptedArgs []byte
	if err := pool.QueryRow(context.Background(), `SELECT input_args_enc FROM service_jobs WHERE id=$1`, jobID).Scan(&encryptedArgs); err != nil {
		t.Fatal(err)
	}
	for _, argument := range args {
		if strings.Contains(string(encryptedArgs), argument) {
			t.Fatalf("argv %q appears in stored ciphertext", argument)
		}
	}

	_, eventData, err := providerConn.Read(ctx)
	if err != nil {
		t.Fatalf("read provider job: %v", err)
	}
	var event struct {
		Type         string   `json:"type"`
		JobID        string   `json:"jobId"`
		TransferID   string   `json:"transferId"`
		InputPresent bool     `json:"inputPresent"`
		InputBytes   int64    `json:"inputBytes"`
		InputSHA256  string   `json:"inputSha256"`
		Args         []string `json:"args"`
		LeaseToken   string   `json:"leaseToken"`
	}
	if err := json.Unmarshal(eventData, &event); err != nil {
		t.Fatalf("decode provider event: %v", err)
	}
	if event.Type != "job" || event.JobID != jobID || event.TransferID != "" || event.InputPresent || event.InputBytes != 0 || event.InputSHA256 != emptyHash || event.LeaseToken == "" || strings.Join(event.Args, "\x00") != strings.Join(args, "\x00") {
		t.Fatalf("provider received invalid no-input event: %+v", event)
	}
	acceptedRes := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
		"action": "accepted", "inputBytes": 0, "inputSha256": emptyHash, "leaseToken": event.LeaseToken,
	}), map[string]string{"X-Hive-Device": providerSecret})
	if acceptedRes.status != http.StatusOK {
		t.Fatalf("provider accept no-input task status = %d, body %s", acceptedRes.status, acceptedRes.body)
	}

	output := []byte("local stdout result")
	outputHash := sha256HexOf(string(output))
	succeededRes := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
		"action": "succeeded", "inputBytes": 0, "inputSha256": emptyHash,
		"outputBytes": len(output), "outputSha256": outputHash, "leaseToken": event.LeaseToken,
	}), map[string]string{"X-Hive-Device": providerSecret})
	if succeededRes.status != http.StatusOK {
		t.Fatalf("provider complete no-input task status = %d, body %s", succeededRes.status, succeededRes.body)
	}
	unauthorizedFetch := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/downloads", "{}", map[string]string{"X-Hive-Device": unauthorizedSecret})
	if unauthorizedFetch.status != http.StatusNotFound {
		t.Fatalf("unauthorized follow-up device fetch = %d, want 404, body %s", unauthorizedFetch.status, unauthorizedFetch.body)
	}
	followupFetchRes := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/downloads", "{}", map[string]string{"X-Hive-Device": followupSecret})
	if followupFetchRes.status != http.StatusOK {
		t.Fatalf("authorized follow-up device fetch = %d, body %s", followupFetchRes.status, followupFetchRes.body)
	}
	followupTransferID := decode(t, followupFetchRes.body)["downloadTransferId"].(string)
	if got := countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE id=$1 AND requester_id=$2`, followupTransferID, followupID); got != 1 {
		t.Fatalf("follow-up download transfer requester rows = %d, want 1", got)
	}
	wrongTransferDevice := env.do(t, http.MethodGet, "/api/service-transfers/"+url.PathEscape(followupTransferID)+"?side=caller", "", map[string]string{"X-Hive-Device": callerSecret})
	if wrongTransferDevice.status != http.StatusNotFound {
		t.Fatalf("different authorized device joined another device's transfer = %d, want 404, body %s", wrongTransferDevice.status, wrongTransferDevice.body)
	}
	_, followupDownloadEvent, err := providerConn.Read(ctx)
	if err != nil {
		t.Fatalf("read follow-up provider download event: %v", err)
	}
	var followupEvent struct {
		Type       string `json:"type"`
		JobID      string `json:"jobId"`
		TransferID string `json:"transferId"`
	}
	if err := json.Unmarshal(followupDownloadEvent, &followupEvent); err != nil {
		t.Fatal(err)
	}
	if followupEvent.Type != "download" || followupEvent.JobID != jobID || followupEvent.TransferID != followupTransferID {
		t.Fatalf("follow-up provider download event = %+v", followupEvent)
	}
	providerFollowup := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(followupTransferID)+"?side=provider&transport=ws", providerSecret)
	defer providerFollowup.CloseNow()
	callerFollowup := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(followupTransferID)+"?side=caller&transport=ws", followupSecret)
	defer callerFollowup.CloseNow()
	if err := providerFollowup.Write(ctx, websocket.MessageBinary, output); err != nil {
		t.Fatalf("send follow-up result bytes: %v", err)
	}
	if err := providerFollowup.Close(websocket.StatusNormalClosure, "complete"); err != nil {
		t.Fatalf("finish follow-up result transfer: %v", err)
	}
	if typ, received, err := callerFollowup.Read(ctx); err != nil || typ != websocket.MessageBinary || string(received) != string(output) {
		t.Fatalf("follow-up received result type=%v payload=%q error=%v", typ, received, err)
	}
	if _, _, err := callerFollowup.Read(ctx); err == nil || websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("follow-up relay did not close normally after integrity verification: %v", err)
	}

	fetchRes := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/downloads", "{}", map[string]string{"X-Hive-Device": callerSecret})
	if fetchRes.status != http.StatusOK {
		t.Fatalf("request result download status = %d, body %s", fetchRes.status, fetchRes.body)
	}
	fetch := decode(t, fetchRes.body)
	transferID := fetch["downloadTransferId"].(string)
	_, downloadEventData, err := providerConn.Read(ctx)
	if err != nil {
		t.Fatalf("read provider download event: %v", err)
	}
	var downloadEvent struct {
		Type       string `json:"type"`
		JobID      string `json:"jobId"`
		TransferID string `json:"transferId"`
	}
	if err := json.Unmarshal(downloadEventData, &downloadEvent); err != nil {
		t.Fatal(err)
	}
	if downloadEvent.Type != "download" || downloadEvent.JobID != jobID || downloadEvent.TransferID != transferID {
		t.Fatalf("provider download event = %+v", downloadEvent)
	}
	providerTransfer := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=ws", providerSecret)
	defer providerTransfer.CloseNow()
	callerTransfer := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller&transport=ws", callerSecret)
	defer callerTransfer.CloseNow()
	if err := providerTransfer.Write(ctx, websocket.MessageBinary, output); err != nil {
		t.Fatalf("send result bytes: %v", err)
	}
	if err := providerTransfer.Close(websocket.StatusNormalClosure, "complete"); err != nil {
		t.Fatalf("finish result transfer: %v", err)
	}
	typ, received, err := callerTransfer.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || string(received) != string(output) {
		t.Fatalf("received result frame type=%v payload=%q error=%v", typ, received, err)
	}
	if _, _, err := callerTransfer.Read(ctx); err == nil || websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("result relay did not close normally after integrity verification: %v", err)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE id=$1 AND direction='download' AND transport='ws' AND transferred_bytes=$2 AND completed_at IS NOT NULL`, transferID, len(output)); got != 1 {
		t.Fatalf("completed metered download rows = %d, want 1", got)
	}

	// A second authorized result claim negotiates P2P. The server sees only
	// signaling and matching endpoint completion reports, while relay bytes stay
	// zero. The separate CLI Pion test covers the actual local DataChannel.
	fetchP2PRes := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/downloads", "{}", map[string]string{"X-Hive-Device": followupSecret})
	if fetchP2PRes.status != http.StatusOK {
		t.Fatalf("request P2P result download status = %d, body %s", fetchP2PRes.status, fetchP2PRes.body)
	}
	p2pTransferID := decode(t, fetchP2PRes.body)["downloadTransferId"].(string)
	if _, _, err := providerConn.Read(ctx); err != nil {
		t.Fatalf("read second provider download event: %v", err)
	}
	providerP2P := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(p2pTransferID)+"?side=provider&transport=p2p", providerSecret)
	defer providerP2P.CloseNow()
	callerP2P := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(p2pTransferID)+"?side=caller&transport=p2p", followupSecret)
	defer callerP2P.CloseNow()
	readSignal := func(conn *websocket.Conn, wantType string) map[string]any {
		t.Helper()
		frameType, data, readErr := conn.Read(ctx)
		if readErr != nil || frameType != websocket.MessageText {
			t.Fatalf("read P2P %s frame type=%v error=%v", wantType, frameType, readErr)
		}
		var frame map[string]any
		if err := json.Unmarshal(data, &frame); err != nil {
			t.Fatalf("decode P2P signaling frame: %v", err)
		}
		if frame["type"] != wantType {
			t.Fatalf("P2P frame = %v, want type %q", frame, wantType)
		}
		return frame
	}
	readSignal(providerP2P, "p2p_config")
	readSignal(callerP2P, "p2p_config")
	readyFrame := []byte(`{"type":"p2p_ready"}`)
	if err := callerP2P.Write(ctx, websocket.MessageText, readyFrame); err != nil {
		t.Fatal(err)
	}
	if err := providerP2P.Write(ctx, websocket.MessageText, readyFrame); err != nil {
		t.Fatal(err)
	}
	readSignal(providerP2P, "p2p_ready")
	readSignal(callerP2P, "p2p_ready")
	if err := callerP2P.Write(ctx, websocket.MessageText, []byte(`{"type":"p2p_signal","kind":"offer","data":"offer-sdp"}`)); err != nil {
		t.Fatal(err)
	}
	if got := readSignal(providerP2P, "p2p_signal"); got["data"] != "offer-sdp" {
		t.Fatalf("relayed offer = %v", got)
	}
	if err := providerP2P.Write(ctx, websocket.MessageText, []byte(`{"type":"p2p_signal","kind":"answer","data":"answer-sdp"}`)); err != nil {
		t.Fatal(err)
	}
	if got := readSignal(callerP2P, "p2p_signal"); got["data"] != "answer-sdp" {
		t.Fatalf("relayed answer = %v", got)
	}
	completeFrame, _ := json.Marshal(map[string]any{"type": "p2p_complete", "bytes": len(output), "sha256": outputHash})
	if err := callerP2P.Write(ctx, websocket.MessageText, completeFrame); err != nil {
		t.Fatal(err)
	}
	if err := providerP2P.Write(ctx, websocket.MessageText, completeFrame); err != nil {
		t.Fatal(err)
	}
	readSignal(providerP2P, "p2p_committed")
	readSignal(callerP2P, "p2p_committed")
	if got := countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE id=$1 AND direction='download' AND transport='p2p' AND relayed_bytes=0 AND transferred_bytes=$2 AND completed_at IS NOT NULL`, p2pTransferID, len(output)); got != 1 {
		t.Fatalf("P2P completion report rows = %d, want 1", got)
	}

	fetchRemoveRes := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/downloads", "{}", map[string]string{"X-Hive-Device": callerSecret})
	if fetchRemoveRes.status != http.StatusOK {
		t.Fatalf("request removal-check download status = %d, body %s", fetchRemoveRes.status, fetchRemoveRes.body)
	}
	removeTransferID := decode(t, fetchRemoveRes.body)["downloadTransferId"].(string)
	if _, _, err := providerConn.Read(ctx); err != nil {
		t.Fatalf("read service-removal provider event: %v", err)
	}
	providerRemoval := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(removeTransferID)+"?side=provider&transport=p2p", providerSecret)
	defer providerRemoval.CloseNow()
	callerRemoval := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(removeTransferID)+"?side=caller&transport=p2p", callerSecret)
	defer callerRemoval.CloseNow()
	for _, conn := range []*websocket.Conn{providerRemoval, callerRemoval} {
		typ, frame, readErr := conn.Read(ctx)
		if readErr != nil || typ != websocket.MessageText || !bytes.Contains(frame, []byte(`"type":"p2p_config"`)) {
			t.Fatalf("read P2P config before service removal: type=%v frame=%s error=%v", typ, frame, readErr)
		}
	}
	removeService := env.do(t, http.MethodDelete, "/api/services/"+url.PathEscape(serviceID), "", map[string]string{"X-Hive-Device": providerSecret})
	if removeService.status != http.StatusOK {
		t.Fatalf("remove service during output transfer status = %d, body %s", removeService.status, removeService.body)
	}
	for _, conn := range []*websocket.Conn{providerRemoval, callerRemoval} {
		closed := false
		for !closed {
			typ, frame, err := conn.Read(ctx)
			if err != nil {
				closed = true
				continue
			}
			if typ != websocket.MessageText || !bytes.Contains(frame, []byte(`"type":"p2p_fallback"`)) {
				t.Fatalf("unexpected P2P application signaling after service removal: %s", frame)
			}
		}
	}
	if got := countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE id=$1 AND completed_at IS NOT NULL`, removeTransferID); got != 0 {
		t.Fatalf("removed service P2P transfer completed %d times", got)
	}

}

func TestPrivateServiceUploadReadyEventRetainsInputMetadataAndArgs(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "upload event " + suffix + " 123"
	username := "up" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	bind := func(name string) (string, string) {
		t.Helper()
		response := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": "default"}), nil)
		if response.status != http.StatusOK {
			t.Fatalf("bind device status=%d body=%s", response.status, response.body)
		}
		body := decode(t, response.body)
		device := body["device"].(map[string]any)
		return device["id"].(string), body["secret"].(string)
	}
	_, providerSecret := bind("provider-" + suffix)
	callerID, callerSecret := bind("caller-" + suffix)
	serviceResponse := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "upload-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceResponse.status != http.StatusOK {
		t.Fatalf("register service status=%d body=%s", serviceResponse.status, serviceResponse.body)
	}
	serviceID := decode(t, serviceResponse.body)["id"].(string)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	providerJobs := dialPrivateServiceTestWS(t, ctx, env, "/api/services/listen", providerSecret)
	defer providerJobs.CloseNow()
	input := []byte("unsigned apk bytes")
	inputHash := sha256.Sum256(input)
	args := []string{"--channel", "release candidate"}
	jobResponse := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputPresent": true, "inputBytes": len(input), "inputSha256": hex.EncodeToString(inputHash[:]),
		"inputFormat": "apk", "args": args,
	}), map[string]string{"X-Hive-Device": callerSecret})
	if jobResponse.status != http.StatusOK {
		t.Fatalf("create upload job status=%d body=%s", jobResponse.status, jobResponse.body)
	}
	responseBody := decode(t, jobResponse.body)
	job := responseBody["job"].(map[string]any)
	jobID := job["id"].(string)
	transferID := responseBody["uploadTransferId"].(string)
	_, initialData, err := providerJobs.Read(ctx)
	if err != nil {
		t.Fatalf("read initial provider job event: %v", err)
	}
	var initial serviceEventTestJSON
	if err := json.Unmarshal(initialData, &initial); err != nil || initial.Type != "job" || initial.JobID != jobID || initial.TransferID != transferID {
		t.Fatalf("initial provider event=%+v err=%v", initial, err)
	}
	callerUpload := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller", callerSecret)
	providerUpload := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider", providerSecret, initial.LeaseToken)
	defer callerUpload.CloseNow()
	defer providerUpload.CloseNow()
	if err := callerUpload.Write(ctx, websocket.MessageBinary, input); err != nil {
		t.Fatalf("send upload input: %v", err)
	}
	if err := callerUpload.Close(websocket.StatusNormalClosure, "complete"); err != nil {
		t.Fatalf("close completed upload source: %v", err)
	}
	messageType, receivedInput, err := providerUpload.Read(ctx)
	if err != nil || messageType != websocket.MessageBinary || !bytes.Equal(receivedInput, input) {
		t.Fatalf("provider upload frame type=%v bytes=%q err=%v", messageType, receivedInput, err)
	}
	if _, _, err := providerUpload.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("provider upload completion status error=%v", err)
	}
	_, readyData, err := providerJobs.Read(ctx)
	if err != nil {
		t.Fatalf("read upload-ready event: %v", err)
	}
	var ready serviceEventTestJSON
	if err := json.Unmarshal(readyData, &ready); err != nil {
		t.Fatal(err)
	}
	if ready.Type != "input_ready" || ready.JobID != jobID || ready.TransferID != transferID || ready.InputFormat != "apk" || !ready.InputPresent || ready.InputBytes != int64(len(input)) || ready.InputSHA256 != hex.EncodeToString(inputHash[:]) || strings.Join(ready.Args, "\x00") != strings.Join(args, "\x00") || ready.LeaseToken != initial.LeaseToken {
		t.Fatalf("upload-ready event did not retain complete job metadata: initial=%+v ready=%+v", initial, ready)
	}
}

type serviceEventTestJSON struct {
	Type         string   `json:"type"`
	JobID        string   `json:"jobId"`
	TransferID   string   `json:"transferId"`
	InputBytes   int64    `json:"inputBytes"`
	InputSHA256  string   `json:"inputSha256"`
	InputFormat  string   `json:"inputFormat"`
	InputPresent bool     `json:"inputPresent"`
	Args         []string `json:"args"`
	LeaseToken   string   `json:"leaseToken"`
}

func dialPrivateServiceTestWS(t *testing.T, ctx context.Context, env *testEnv, path, deviceSecret string, executionLease ...string) *websocket.Conn {
	t.Helper()
	base, err := url.Parse(env.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if base.Scheme == "http" {
		base.Scheme = "ws"
	} else {
		base.Scheme = "wss"
	}
	relative, err := url.Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	base.Path = relative.Path
	base.RawQuery = relative.RawQuery
	header := make(http.Header)
	header.Set("X-Hive-Device", deviceSecret)
	if len(executionLease) > 0 && executionLease[0] != "" {
		header.Set("X-Hive-Execution-Lease", executionLease[0])
	}
	conn, response, err := websocket.Dial(ctx, base.String(), &websocket.DialOptions{HTTPClient: env.client, HTTPHeader: header})
	if err != nil {
		if response != nil {
			body, _ := io.ReadAll(response.Body)
			t.Fatalf("dial internal service WebSocket: %v (HTTP %d body=%s)", err, response.StatusCode, body)
		}
		t.Fatalf("dial internal service WebSocket: %v", err)
	}
	return conn
}

func TestPrivateServiceP2PFailureAllowsWebSocketFallback(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "fallback " + suffix + " 123"
	username := "fallback" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	bind := func(name string) (string, string) {
		t.Helper()
		response := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": "default"}), nil)
		if response.status != http.StatusOK {
			t.Fatalf("bind status=%d body=%s", response.status, response.body)
		}
		body := decode(t, response.body)
		return body["device"].(map[string]any)["id"].(string), body["secret"].(string)
	}
	providerID, providerSecret := bind("provider-" + suffix)
	callerID, callerSecret := bind("caller-" + suffix)
	serviceResponse := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{"name": "fallback-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID}}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceResponse.status != http.StatusOK {
		t.Fatalf("register service status=%d body=%s", serviceResponse.status, serviceResponse.body)
	}
	serviceID := decode(t, serviceResponse.body)["id"].(string)
	jobResponse := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{"serviceId": serviceID, "inputPresent": true, "inputBytes": 4, "inputSha256": sha256HexOf("data"), "inputFormat": "bin"}), map[string]string{"X-Hive-Device": callerSecret})
	if jobResponse.status != http.StatusOK {
		t.Fatalf("create job status=%d body=%s", jobResponse.status, jobResponse.body)
	}
	body := decode(t, jobResponse.body)
	transferID := body["uploadTransferId"].(string)
	providerCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	providerJobs := dialPrivateServiceTestWS(t, providerCtx, env, "/api/services/listen", providerSecret)
	defer providerJobs.CloseNow()
	_, jobEventData, err := providerJobs.Read(providerCtx)
	if err != nil {
		t.Fatalf("read provider job lease: %v", err)
	}
	var jobEvent struct {
		JobID      string `json:"jobId"`
		LeaseToken string `json:"leaseToken"`
	}
	if err := json.Unmarshal(jobEventData, &jobEvent); err != nil || jobEvent.LeaseToken == "" {
		t.Fatalf("provider job event=%s error=%v", jobEventData, err)
	}
	p2pProvider := dialPrivateServiceTestWS(t, providerCtx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=p2p", providerSecret, jobEvent.LeaseToken)
	defer p2pProvider.CloseNow()
	p2pCaller := dialPrivateServiceTestWS(t, providerCtx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller&transport=p2p", callerSecret)
	defer p2pCaller.CloseNow()
	for _, conn := range []*websocket.Conn{p2pProvider, p2pCaller} {
		typ, frame, readErr := conn.Read(providerCtx)
		if readErr != nil || typ != websocket.MessageText || !bytes.Contains(frame, []byte(`"type":"p2p_config"`)) {
			t.Fatalf("read P2P fallback config type=%v frame=%s error=%v", typ, frame, readErr)
		}
	}
	// Close one P2P peer after both sides joined. The server's signaling reader
	// records a controlled fallback reason and the same transfer can be reopened
	// over WebSocket.
	_ = p2pProvider.Close(websocket.StatusNormalClosure, "force fallback")
	var fallbackFrame []byte
	if _, fallbackFrame, err = p2pCaller.Read(providerCtx); err != nil || !bytes.Contains(fallbackFrame, []byte(`"type":"p2p_fallback"`)) {
		t.Fatalf("read P2P fallback frame=%s error=%v", fallbackFrame, err)
	}
	var leaseState, leaseHash, transferFailure string
	var leaseExpiry *time.Time
	if err := pool.QueryRow(context.Background(), `SELECT j.state,j.execution_lease_hash,j.execution_lease_expires_at,t.failure
		FROM service_jobs j JOIN service_transfers t ON t.job_id=j.id WHERE j.id=$1`, jobEvent.JobID).Scan(&leaseState, &leaseHash, &leaseExpiry, &transferFailure); err != nil {
		t.Fatal(err)
	}
	if leaseHash != sha256HexOf(jobEvent.LeaseToken) {
		t.Fatalf("P2P fallback changed execution lease state=%s hash=%s expiry=%v failure=%s want=%s", leaseState, leaseHash, leaseExpiry, transferFailure, sha256HexOf(jobEvent.LeaseToken))
	}
	if leaseState != "uploading" || transferFailure != "signaling_disconnected" {
		t.Fatalf("recoverable P2P fallback changed job/transfer state: job=%s transfer=%s leaseExpiry=%v", leaseState, transferFailure, leaseExpiry)
	}
	var routeAllowed bool
	if err := pool.QueryRow(context.Background(), `SELECT EXISTS(
		SELECT 1 FROM service_transfers t JOIN service_jobs j ON j.id=t.job_id
		JOIN private_services p ON p.id=j.service_id
		JOIN service_devices d ON d.id=$2 AND d.revoked_at IS NULL
		JOIN service_devices provider_device ON provider_device.id=p.provider_id AND provider_device.revoked_at IS NULL
		WHERE t.id=$1 AND d.account_id=j.account_id AND d.group_name=j.group_name AND p.removed_at IS NULL
		AND ((t.direction='upload' AND j.state='uploading') OR (t.direction='download' AND j.state='succeeded'))
		AND (($3='provider' AND d.id=p.provider_id) OR ($3='caller' AND ((t.direction='upload' AND d.id=j.caller_id) OR
			(t.direction='download' AND t.requester_id=d.id AND (d.id::text=ANY(p.allowed_devices) OR p.provider_id=d.id)))))
		AND ($3<>'provider' OR t.direction<>'upload' OR EXISTS(SELECT 1 FROM service_jobs leased WHERE leased.id=j.id
			AND leased.execution_lease_hash=$5 AND leased.execution_lease_expires_at>now() AND leased.finished_at IS NULL AND leased.state='uploading'))
		AND t.completed_at IS NULL AND (t.failure='' OR ($4='ws' AND t.failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal')))
		AND j.expires_at>now())`, transferID, providerID, "provider", "ws", sha256HexOf(jobEvent.LeaseToken)).Scan(&routeAllowed); err != nil {
		t.Fatal(err)
	}
	if !routeAllowed {
		t.Fatal("recoverable P2P failure did not leave the same transfer eligible for WebSocket fallback")
	}
	wsProvider := dialPrivateServiceTestWS(t, providerCtx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=ws", providerSecret, jobEvent.LeaseToken)
	defer wsProvider.CloseNow()
	wsCaller := dialPrivateServiceTestWS(t, providerCtx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller&transport=ws", callerSecret)
	defer wsCaller.CloseNow()
	if err := wsCaller.Write(providerCtx, websocket.MessageBinary, []byte("data")); err != nil {
		t.Fatalf("write fallback input: %v", err)
	}
	if err := wsCaller.Close(websocket.StatusNormalClosure, "complete"); err != nil {
		t.Fatalf("close fallback input: %v", err)
	}
	typ, data, err := wsProvider.Read(providerCtx)
	if err != nil || typ != websocket.MessageBinary || string(data) != "data" {
		t.Fatalf("fallback provider frame type=%v data=%q err=%v", typ, data, err)
	}
	_ = providerID
}

func TestPrivateServiceReportAndRemovalSerialize(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "service report removal " + suffix + " 123"
	username := "rmr" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	bind := func(name string) (string, string) {
		t.Helper()
		res := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": "default"}), nil)
		if res.status != http.StatusOK {
			t.Fatalf("bind device status=%d body=%s", res.status, res.body)
		}
		body := decode(t, res.body)
		return body["device"].(map[string]any)["id"].(string), body["secret"].(string)
	}
	_, providerSecret := bind("provider-" + suffix)
	callerID, callerSecret := bind("caller-" + suffix)
	providerCtx, providerCancel := context.WithCancel(context.Background())
	defer providerCancel()
	providerWS := dialPrivateServiceTestWS(t, providerCtx, env, "/api/services/listen", providerSecret)
	defer providerWS.CloseNow()
	const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	for i := range 8 {
		serviceRes := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
			"name": fmt.Sprintf("race-%s-%d", suffix, i), "group": "default", "preset": "command", "allowedDevices": []string{callerID},
		}), map[string]string{"X-Hive-Device": providerSecret})
		if serviceRes.status != http.StatusOK {
			t.Fatalf("register race service %d status=%d body=%s", i, serviceRes.status, serviceRes.body)
		}
		serviceID := decode(t, serviceRes.body)["id"].(string)
		jobRes := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
			"serviceId": serviceID, "inputPresent": false, "inputBytes": 0, "inputSha256": emptyHash, "inputFormat": "bin",
		}), map[string]string{"X-Hive-Device": callerSecret})
		if jobRes.status != http.StatusOK {
			t.Fatalf("create race job %d status=%d body=%s", i, jobRes.status, jobRes.body)
		}
		jobID := decode(t, jobRes.body)["job"].(map[string]any)["id"].(string)
		var event struct {
			Type       string `json:"type"`
			JobID      string `json:"jobId"`
			LeaseToken string `json:"leaseToken"`
		}
		deadline, cancelRead := context.WithTimeout(providerCtx, 5*time.Second)
		for {
			_, data, err := providerWS.Read(deadline)
			if err != nil {
				cancelRead()
				t.Fatalf("read race job %d event: %v", i, err)
			}
			if err := json.Unmarshal(data, &event); err != nil {
				continue
			}
			if event.Type == "job" && event.JobID == jobID {
				break
			}
		}
		cancelRead()
		accepted := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
			"action": "accepted", "inputBytes": 0, "inputSha256": emptyHash, "leaseToken": event.LeaseToken,
		}), map[string]string{"X-Hive-Device": providerSecret})
		if accepted.status != http.StatusOK {
			t.Fatalf("accept race job %d status=%d body=%s", i, accepted.status, accepted.body)
		}
		barrier := make(chan struct{})
		reportPayload := mustJSON(t, map[string]any{
			"action": "succeeded", "inputBytes": 0, "inputSha256": emptyHash,
			"outputBytes": 0, "outputSha256": emptyHash, "leaseToken": event.LeaseToken,
		})
		var wait sync.WaitGroup
		wait.Add(2)
		type endpointResult struct {
			name string
			res  httpResult
		}
		results := make(chan endpointResult, 2)
		go func() {
			defer wait.Done()
			<-barrier
			results <- endpointResult{name: "report", res: env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", reportPayload, map[string]string{"X-Hive-Device": providerSecret})}
		}()
		go func() {
			defer wait.Done()
			<-barrier
			results <- endpointResult{name: "remove", res: env.do(t, http.MethodDelete, "/api/services/"+serviceID, "", map[string]string{"X-Hive-Device": providerSecret})}
		}()
		close(barrier)
		wait.Wait()
		close(results)
		var reportStatus, removeStatus int
		for result := range results {
			if result.name == "report" {
				reportStatus = result.res.status
				if reportStatus != http.StatusOK && reportStatus != http.StatusNotFound {
					t.Fatalf("concurrent report status=%d body=%s", reportStatus, result.res.body)
				}
			} else {
				removeStatus = result.res.status
				if removeStatus != http.StatusOK {
					t.Fatalf("concurrent remove status=%d body=%s", removeStatus, result.res.body)
				}
			}
		}
		if reportStatus == 0 || removeStatus == 0 {
			t.Fatalf("missing concurrent endpoint result: report=%d remove=%d", reportStatus, removeStatus)
		}
		var state string
		if err := pool.QueryRow(context.Background(), `SELECT state FROM service_jobs WHERE id=$1`, jobID).Scan(&state); err != nil {
			t.Fatal(err)
		}
		if state != "succeeded" && state != "failed" {
			t.Fatalf("serialized report/removal produced state %q", state)
		}
	}
}

func TestPrivateServiceDeviceRevocationSerializesWithTransferHandshake(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "service transfer revoke " + suffix + " 123"
	username := "svcrevoke" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	bind := func(name string) (string, string) {
		t.Helper()
		response := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name + suffix, "group": "default"}), nil)
		if response.status != http.StatusOK {
			t.Fatalf("bind device status=%d body=%s", response.status, response.body)
		}
		body := decode(t, response.body)
		return body["device"].(map[string]any)["id"].(string), body["secret"].(string)
	}
	providerID, providerSecret := bind("provider-")
	callerID, callerSecret := bind("caller-")
	serviceRes := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "transfer-race-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceRes.status != http.StatusOK {
		t.Fatalf("register service status=%d body=%s", serviceRes.status, serviceRes.body)
	}
	serviceID := decode(t, serviceRes.body)["id"].(string)
	jobRes := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputPresent": true, "inputBytes": 4, "inputSha256": sha256HexOf("data"), "inputFormat": "bin",
	}), map[string]string{"X-Hive-Device": callerSecret})
	if jobRes.status != http.StatusOK {
		t.Fatalf("create upload job status=%d body=%s", jobRes.status, jobRes.body)
	}
	transferID := decode(t, jobRes.body)["uploadTransferId"].(string)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	providerJobs := dialPrivateServiceTestWS(t, ctx, env, "/api/services/listen", providerSecret)
	defer providerJobs.CloseNow()
	_, data, err := providerJobs.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var event struct {
		LeaseToken string `json:"leaseToken"`
	}
	if err := json.Unmarshal(data, &event); err != nil || event.LeaseToken == "" {
		t.Fatalf("provider job lease=%s error=%v", data, err)
	}
	barrier := make(chan struct{})
	var group sync.WaitGroup
	group.Add(2)
	var transferResult, revokeResult httpResult
	go func() {
		defer group.Done()
		<-barrier
		transferResult = env.do(t, http.MethodGet, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=ws", "", map[string]string{
			"X-Hive-Device": providerSecret, "X-Hive-Execution-Lease": event.LeaseToken,
		})
	}()
	go func() {
		defer group.Done()
		<-barrier
		revokeResult = env.do(t, http.MethodDelete, "/api/devices/"+url.PathEscape(providerID), "", nil)
	}()
	close(barrier)
	group.Wait()
	if revokeResult.status != http.StatusOK {
		t.Fatalf("revoke provider status=%d body=%s", revokeResult.status, revokeResult.body)
	}
	if transferResult.status == http.StatusSwitchingProtocols {
		t.Fatalf("transfer handshake upgraded while concurrent provider revocation completed: %#v", transferResult)
	}
	if countRows(t, pool, `SELECT count(*) FROM service_devices WHERE id=$1 AND revoked_at IS NOT NULL`, providerID) != 1 {
		t.Fatal("provider device did not reach revoked state")
	}
}

func TestPrivateServiceDeviceRevocationSerializesWithListenHandshake(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "service listen revoke " + suffix + " 123"
	username := "svclistenrevoke" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	provider := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{
		"name": "provider-" + suffix, "group": "default",
	}), nil)
	if provider.status != http.StatusOK {
		t.Fatalf("bind provider status=%d body=%s", provider.status, provider.body)
	}
	providerID := decode(t, provider.body)["device"].(map[string]any)["id"].(string)
	providerSecret := decode(t, provider.body)["secret"].(string)
	base, err := url.Parse(env.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	base.Scheme = "ws"
	base.Path = "/api/services/listen"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := make(chan struct{})
	type listenResult struct {
		conn *websocket.Conn
		err  error
		resp *http.Response
	}
	connected := make(chan listenResult, 1)
	go func() {
		<-start
		conn, response, dialErr := websocket.Dial(ctx, base.String(), &websocket.DialOptions{
			HTTPClient: env.client,
			HTTPHeader: http.Header{"X-Hive-Device": []string{providerSecret}},
		})
		connected <- listenResult{conn: conn, err: dialErr, resp: response}
	}()
	type revokeResult struct{ response httpResult }
	revoked := make(chan revokeResult, 1)
	go func() {
		<-start
		revoked <- revokeResult{response: env.do(t, http.MethodDelete, "/api/devices/"+url.PathEscape(providerID), "", nil)}
	}()
	close(start)
	revoke := <-revoked
	if revoke.response.status != http.StatusOK {
		t.Fatalf("revoke provider status=%d body=%s", revoke.response.status, revoke.response.body)
	}
	result := <-connected
	if result.conn != nil {
		defer result.conn.CloseNow()
		readCtx, readCancel := context.WithTimeout(context.Background(), time.Second)
		defer readCancel()
		if _, _, err := result.conn.Read(readCtx); err == nil {
			t.Fatal("listen connection stayed active after device revocation")
		}
	} else if result.resp != nil && result.resp.StatusCode == http.StatusSwitchingProtocols {
		t.Fatalf("listen handshake returned 101 without a usable connection: %v", result.err)
	}
	if countRows(t, pool, `SELECT count(*) FROM service_devices WHERE id=$1 AND revoked_at IS NOT NULL`, providerID) != 1 {
		t.Fatal("provider device did not reach revoked state")
	}
}

func TestPrivateServicesRejectsInvalidSigningAllowlist(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := fmt.Sprintf("signing services %s 123", suffix)
	username := "sgn" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	bound := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{
		"name": "provider-" + suffix, "group": "default",
	}), nil)
	if bound.status != http.StatusOK {
		t.Fatalf("bind provider status = %d, body %s", bound.status, bound.body)
	}
	device := decode(t, bound.body)
	secret, _ := device["secret"].(string)
	if secret == "" {
		t.Fatalf("bind response missing secret: %s", bound.body)
	}

	res := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "apple-notary-" + suffix, "group": "default", "preset": "apple-notarize",
	}), map[string]string{"X-Hive-Device": secret})
	if res.status != http.StatusBadRequest {
		t.Errorf("signing preset without allowlist = %d, want 400 (body %s)", res.status, res.body)
	}
}

func TestServiceSigningKeyRegistryAndServiceRotation(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "service keys " + suffix + " 123"
	username := "key" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	bind := func(name string, groups ...string) (string, string) {
		t.Helper()
		group := "default"
		if len(groups) > 0 {
			group = groups[0]
		}
		res := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": group}), nil)
		if res.status != http.StatusOK {
			t.Fatalf("bind %s status=%d body=%s", name, res.status, res.body)
		}
		body := decode(t, res.body)
		device := body["device"].(map[string]any)
		return device["id"].(string), body["secret"].(string)
	}
	providerID, providerSecret := bind("provider-" + suffix)
	callerID, callerSecret := bind("caller-" + suffix)
	registerKey := func(name, kind, fingerprint string, notarizationConfigured bool) string {
		t.Helper()
		algorithm := "sha256"
		res := env.do(t, http.MethodPost, "/api/service-keys", mustJSON(t, map[string]any{
			"name": name, "kind": kind, "fingerprint": fingerprint, "fingerprintAlgorithm": algorithm,
			"validUntil": time.Now().AddDate(5, 0, 0), "notarizationConfigured": notarizationConfigured,
		}), map[string]string{"X-Hive-Device": providerSecret})
		if res.status != http.StatusOK {
			t.Fatalf("register key %s status=%d body=%s", name, res.status, res.body)
		}
		if strings.Contains(string(res.body), "privateKey") || strings.Contains(string(res.body), "password") || strings.Contains(string(res.body), "localPath") {
			t.Fatalf("key registry response leaked secret or path: %s", res.body)
		}
		return decode(t, res.body)["id"].(string)
	}
	registerForeignKey := func(deviceSecret, name, fingerprint string) string {
		t.Helper()
		res := env.do(t, http.MethodPost, "/api/service-keys", mustJSON(t, map[string]any{
			"name": name, "kind": "android", "fingerprint": fingerprint, "fingerprintAlgorithm": "sha256",
			"validUntil": time.Now().AddDate(5, 0, 0),
		}), map[string]string{"X-Hive-Device": deviceSecret})
		if res.status != http.StatusOK {
			t.Fatalf("register foreign provider key %s status=%d body=%s", name, res.status, res.body)
		}
		return decode(t, res.body)["id"].(string)
	}
	firstKeyID := registerKey("android-release-"+suffix, "android", strings.Repeat("a", 64), false)
	secondKeyID := registerKey("android-release-v2-"+suffix, "android", strings.Repeat("b", 64), false)
	thirdKeyID := registerKey("android-release-v3-"+suffix, "android", strings.Repeat("e", 64), false)
	appleKeyID := registerKey("apple-identity-"+suffix, "apple", strings.Repeat("c", 64), false)
	appleNotaryKeyID := registerKey("apple-notary-"+suffix, "apple", strings.Repeat("d", 64), true)
	duplicateFingerprint := env.do(t, http.MethodPost, "/api/service-keys", mustJSON(t, map[string]any{
		"name": "duplicate-fingerprint-" + suffix, "kind": "android", "fingerprint": strings.Repeat("a", 64),
		"fingerprintAlgorithm": "sha256", "validUntil": time.Now().AddDate(5, 0, 0),
	}), map[string]string{"X-Hive-Device": providerSecret})
	if duplicateFingerprint.status != http.StatusConflict {
		t.Fatalf("duplicate active certificate fingerprint status=%d body=%s, want 409", duplicateFingerprint.status, duplicateFingerprint.body)
	}
	var auditedTarget, auditSummary, auditMeta string
	if err := pool.QueryRow(context.Background(), `SELECT target_id,summary,meta::text FROM audit_events
		WHERE event_type='service.key.register' AND target_id=$1 ORDER BY id DESC LIMIT 1`, firstKeyID).
		Scan(&auditedTarget, &auditSummary, &auditMeta); err != nil {
		t.Fatalf("read signing key audit: %v", err)
	}
	if auditedTarget != firstKeyID {
		t.Fatalf("signing key audit target=%q want %q", auditedTarget, firstKeyID)
	}
	for _, localSecret := range []string{"privateKey", "password", "keystore", "notary", "localPath", "private-key-marker"} {
		if strings.Contains(strings.ToLower(auditSummary+auditMeta), strings.ToLower(localSecret)) {
			t.Fatalf("signing key audit contains secret/local-data marker %q: summary=%q meta=%s", localSecret, auditSummary, auditMeta)
		}
	}

	listed := env.do(t, http.MethodGet, "/api/service-keys", "", map[string]string{"X-Hive-Device": callerSecret})
	if listed.status != http.StatusOK {
		t.Fatalf("list signing keys status=%d body=%s", listed.status, listed.body)
	}
	keyItems := findItems(t, listed.body, "items")
	if len(keyItems) != 5 {
		t.Fatalf("listed signing keys=%d want 5 body=%s", len(keyItems), listed.body)
	}
	for _, item := range keyItems {
		if item["providerId"] != providerID {
			t.Fatalf("key inventory provider=%v want %s", item["providerId"], providerID)
		}
	}
	wrongDeviceRevoke := env.do(t, http.MethodDelete, "/api/service-keys/"+url.PathEscape(firstKeyID), "", map[string]string{"X-Hive-Device": callerSecret})
	if wrongDeviceRevoke.status != http.StatusForbidden {
		t.Fatalf("non-provider device revoked a signing key status=%d body=%s", wrongDeviceRevoke.status, wrongDeviceRevoke.body)
	}
	_, foreignGroupSecret := bind("other-group-"+suffix, "other")
	foreignKey := env.do(t, http.MethodGet, "/api/service-keys/"+url.PathEscape(firstKeyID), "", map[string]string{"X-Hive-Device": foreignGroupSecret})
	if foreignKey.status != http.StatusNotFound {
		t.Fatalf("cross-group signing key inspection status=%d body=%s", foreignKey.status, foreignKey.body)
	}
	otherEnv := newTestEnv(t, pool, nil)
	otherSuffix := randomSuffix(t)
	otherUsername := "foreign" + otherSuffix
	otherPassword := "foreign key " + otherSuffix + " 123"
	seedAccount(t, pool, accountSeed{Username: otherUsername, Password: otherPassword})
	loginOK(t, otherEnv, otherUsername, otherPassword)
	foreignAccountBind := otherEnv.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": "foreign-provider", "group": "default"}), nil)
	if foreignAccountBind.status != http.StatusOK {
		t.Fatalf("bind foreign account device status=%d body=%s", foreignAccountBind.status, foreignAccountBind.body)
	}
	foreignAccountSecret := decode(t, foreignAccountBind.body)["secret"].(string)
	foreignAccountKey := otherEnv.do(t, http.MethodGet, "/api/service-keys/"+url.PathEscape(firstKeyID), "", map[string]string{"X-Hive-Device": foreignAccountSecret})
	if foreignAccountKey.status != http.StatusNotFound {
		t.Fatalf("cross-account signing key inspection status=%d body=%s", foreignAccountKey.status, foreignAccountKey.body)
	}
	malformedFingerprint := env.do(t, http.MethodPost, "/api/service-keys", mustJSON(t, map[string]any{
		"name": "malformed-" + suffix, "kind": "android", "fingerprint": strings.Repeat("a", 40),
		"fingerprintAlgorithm": "sha256", "validUntil": time.Now().AddDate(5, 0, 0),
	}), map[string]string{"X-Hive-Device": providerSecret})
	if malformedFingerprint.status != http.StatusBadRequest && malformedFingerprint.status != http.StatusUnprocessableEntity {
		t.Fatalf("malformed signing fingerprint status=%d body=%s", malformedFingerprint.status, malformedFingerprint.body)
	}
	missingValidity := env.do(t, http.MethodPost, "/api/service-keys", mustJSON(t, map[string]any{
		"name": "no-validity-" + suffix, "kind": "android", "fingerprint": strings.Repeat("a", 64), "fingerprintAlgorithm": "sha256",
	}), map[string]string{"X-Hive-Device": providerSecret})
	if missingValidity.status != http.StatusBadRequest && missingValidity.status != http.StatusUnprocessableEntity {
		t.Fatalf("missing signing validity status=%d body=%s", missingValidity.status, missingValidity.body)
	}
	expiredKey := env.do(t, http.MethodPost, "/api/service-keys", mustJSON(t, map[string]any{
		"name": "expired-" + suffix, "kind": "android", "fingerprint": strings.Repeat("a", 64),
		"fingerprintAlgorithm": "sha256", "validUntil": time.Now().Add(-time.Hour),
	}), map[string]string{"X-Hive-Device": providerSecret})
	if expiredKey.status != http.StatusBadRequest && expiredKey.status != http.StatusUnprocessableEntity {
		t.Fatalf("expired signing validity status=%d body=%s", expiredKey.status, expiredKey.body)
	}
	androidServiceResponse := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "android-" + suffix, "group": "default", "preset": "android-sign",
		"signingKeyId": firstKeyID, "androidPackageId": "org.example.old", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if androidServiceResponse.status != http.StatusOK {
		t.Fatalf("register Android signing service status=%d body=%s", androidServiceResponse.status, androidServiceResponse.body)
	}
	serviceID := decode(t, androidServiceResponse.body)["id"].(string)
	inspected := env.do(t, http.MethodGet, "/api/service-keys/"+url.PathEscape(firstKeyID), "", map[string]string{"X-Hive-Device": callerSecret})
	if inspected.status != http.StatusOK || decode(t, inspected.body)["id"] != firstKeyID {
		t.Fatalf("inspect signing key status=%d body=%s", inspected.status, inspected.body)
	}
	var storedKeyID string
	var storedPackageID *string
	if err := pool.QueryRow(context.Background(), `SELECT signing_key_id::text,android_package_id FROM private_services WHERE id=$1`, serviceID).Scan(&storedKeyID, &storedPackageID); err != nil || storedKeyID != firstKeyID || storedPackageID == nil || *storedPackageID != "org.example.old" {
		t.Fatalf("stored service key id=%q package=%v err=%v want %q and org.example.old", storedKeyID, storedPackageID, err, firstKeyID)
	}
	wrongKind := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "wrong-kind-" + suffix, "group": "default", "preset": "android-sign",
		"signingKeyId": appleKeyID, "androidPackageId": "org.example.old", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if wrongKind.status != http.StatusUnprocessableEntity && wrongKind.status != http.StatusBadRequest {
		t.Fatalf("register wrong-kind key service status=%d body=%s", wrongKind.status, wrongKind.body)
	}
	missingNotary := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "missing-notary-" + suffix, "group": "default", "preset": "apple-notarize",
		"signingKeyId": appleKeyID, "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if missingNotary.status != http.StatusUnprocessableEntity && missingNotary.status != http.StatusBadRequest {
		t.Fatalf("register Apple notarization without local profile status=%d body=%s", missingNotary.status, missingNotary.body)
	}
	pendingJobResponse := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputPresent": true, "inputBytes": 8,
		"inputSha256": sha256HexOf("rotation"), "inputFormat": "apk",
	}), map[string]string{"X-Hive-Device": callerSecret})
	if pendingJobResponse.status != http.StatusOK {
		t.Fatalf("create pending signed job status=%d body=%s", pendingJobResponse.status, pendingJobResponse.body)
	}
	pendingJob := decode(t, pendingJobResponse.body)["job"].(map[string]any)["id"].(string)
	blockedRotation := env.do(t, http.MethodPost, "/api/services/"+url.PathEscape(serviceID)+"/signing-key", mustJSON(t, map[string]any{
		"previousKeyId": firstKeyID, "signingKeyId": secondKeyID, "androidRotationMode": "lineage", "androidLineageKeyIds": []string{firstKeyID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if blockedRotation.status != http.StatusConflict {
		t.Fatalf("rotation with pending signing job status=%d body=%s", blockedRotation.status, blockedRotation.body)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE service_jobs SET state='failed',failure='test',finished_at=now() WHERE id=$1`, pendingJob); err != nil {
		t.Fatal(err)
	}

	rotate := env.do(t, http.MethodPost, "/api/services/"+url.PathEscape(serviceID)+"/signing-key", mustJSON(t, map[string]any{
		"previousKeyId": firstKeyID, "signingKeyId": secondKeyID, "androidRotationMode": "lineage", "androidLineageKeyIds": []string{firstKeyID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if rotate.status != http.StatusOK {
		t.Fatalf("rotate service key status=%d body=%s", rotate.status, rotate.body)
	}
	var storedLineageRoot *string
	var storedLineageKeyIDs []string
	if err := pool.QueryRow(context.Background(), `SELECT signing_key_id::text,lineage_root_id::text,lineage_key_ids::text[] FROM private_services WHERE id=$1`, serviceID).Scan(&storedKeyID, &storedLineageRoot, &storedLineageKeyIDs); err != nil || storedKeyID != secondKeyID || storedLineageRoot == nil || *storedLineageRoot != firstKeyID || len(storedLineageKeyIDs) != 1 || storedLineageKeyIDs[0] != firstKeyID {
		t.Fatalf("rotated service key id=%q lineageRoot=%v err=%v want %q and root %q", storedKeyID, storedLineageRoot, err, secondKeyID, firstKeyID)
	}
	var rotationAuditMeta string
	if err := pool.QueryRow(context.Background(), `SELECT meta::text FROM audit_events WHERE event_type='service.key.rotate' AND target_id=$1 ORDER BY id DESC LIMIT 1`, serviceID).Scan(&rotationAuditMeta); err != nil {
		t.Fatalf("read signing key rotation audit: %v", err)
	}
	for _, keyID := range []string{firstKeyID, secondKeyID} {
		if !strings.Contains(rotationAuditMeta, keyID) {
			t.Fatalf("rotation audit omitted key ID %q: %s", keyID, rotationAuditMeta)
		}
	}
	for _, localSecret := range []string{"privateKey", "password", "keystore", "notaryProfile", "localPath"} {
		if strings.Contains(strings.ToLower(rotationAuditMeta), strings.ToLower(localSecret)) {
			t.Fatalf("rotation audit contains secret/local-data marker %q: %s", localSecret, rotationAuditMeta)
		}
	}
	revokeLineageRoot := env.do(t, http.MethodDelete, "/api/service-keys/"+url.PathEscape(firstKeyID), "", map[string]string{"X-Hive-Device": providerSecret})
	if revokeLineageRoot.status != http.StatusConflict {
		t.Fatalf("revoke key retained by Android lineage status=%d body=%s", revokeLineageRoot.status, revokeLineageRoot.body)
	}
	omittedHistoryRotation := env.do(t, http.MethodPost, "/api/services/"+url.PathEscape(serviceID)+"/signing-key", mustJSON(t, map[string]any{
		"previousKeyId": secondKeyID, "signingKeyId": thirdKeyID, "androidRotationMode": "lineage", "androidLineageKeyIds": []string{secondKeyID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if omittedHistoryRotation.status != http.StatusBadRequest && omittedHistoryRotation.status != http.StatusUnprocessableEntity && omittedHistoryRotation.status != http.StatusConflict {
		t.Fatalf("Android lineage rotation omitted an earlier historical key status=%d body=%s", omittedHistoryRotation.status, omittedHistoryRotation.body)
	}
	rotateAgain := env.do(t, http.MethodPost, "/api/services/"+url.PathEscape(serviceID)+"/signing-key", mustJSON(t, map[string]any{
		"previousKeyId": secondKeyID, "signingKeyId": thirdKeyID, "androidRotationMode": "lineage", "androidLineageKeyIds": []string{firstKeyID, secondKeyID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if rotateAgain.status != http.StatusOK {
		t.Fatalf("extend Android lineage rotation status=%d body=%s", rotateAgain.status, rotateAgain.body)
	}
	if err := pool.QueryRow(context.Background(), `SELECT signing_key_id::text,lineage_root_id::text,lineage_key_ids::text[] FROM private_services WHERE id=$1`, serviceID).Scan(&storedKeyID, &storedLineageRoot, &storedLineageKeyIDs); err != nil || storedKeyID != thirdKeyID || storedLineageRoot == nil || *storedLineageRoot != firstKeyID || len(storedLineageKeyIDs) != 2 || storedLineageKeyIDs[1] != secondKeyID {
		t.Fatalf("extended lineage service key=%q root=%v keys=%v err=%v", storedKeyID, storedLineageRoot, storedLineageKeyIDs, err)
	}
	revokeLineageIntermediate := env.do(t, http.MethodDelete, "/api/service-keys/"+url.PathEscape(secondKeyID), "", map[string]string{"X-Hive-Device": providerSecret})
	if revokeLineageIntermediate.status != http.StatusConflict {
		t.Fatalf("revoke key retained by Android signing lineage status=%d body=%s", revokeLineageIntermediate.status, revokeLineageIntermediate.body)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE service_signing_keys SET revoked_at=now() WHERE id=$1`, firstKeyID); err == nil {
		t.Fatal("database allowed revoking an active Android lineage key")
	}
	otherProviderID, otherProviderSecret := bind("other-provider-" + suffix)
	foreignLineageKey := registerForeignKey(otherProviderSecret, "foreign-lineage-"+suffix, strings.Repeat("f", 64))
	if _, err := pool.Exec(context.Background(), `UPDATE private_services SET lineage_key_ids=$1 WHERE id=$2`, []string{firstKeyID, foreignLineageKey}, serviceID); err == nil {
		t.Fatalf("database allowed cross-provider Android lineage key from %s", otherProviderID)
	}
	missingRotationMode := env.do(t, http.MethodPost, "/api/services/"+url.PathEscape(serviceID)+"/signing-key", mustJSON(t, map[string]any{
		"previousKeyId": thirdKeyID, "signingKeyId": secondKeyID,
	}), map[string]string{"X-Hive-Device": providerSecret})
	if missingRotationMode.status != http.StatusUnprocessableEntity && missingRotationMode.status != http.StatusBadRequest {
		t.Fatalf("Android key rotation without explicit lineage mode status=%d body=%s", missingRotationMode.status, missingRotationMode.body)
	}
	staleRotation := env.do(t, http.MethodPost, "/api/services/"+url.PathEscape(serviceID)+"/signing-key", mustJSON(t, map[string]any{
		"previousKeyId": secondKeyID, "signingKeyId": firstKeyID, "androidRotationMode": "new-package", "previousAndroidPackageId": "org.example.old", "androidPackageId": "org.example.new",
	}), map[string]string{"X-Hive-Device": providerSecret})
	if staleRotation.status != http.StatusConflict {
		t.Fatalf("stale Android rotation version status=%d body=%s", staleRotation.status, staleRotation.body)
	}
	samePackageRotation := env.do(t, http.MethodPost, "/api/services/"+url.PathEscape(serviceID)+"/signing-key", mustJSON(t, map[string]any{
		"previousKeyId": thirdKeyID, "signingKeyId": secondKeyID, "androidRotationMode": "new-package", "previousAndroidPackageId": "org.example.old", "androidPackageId": "org.example.old",
	}), map[string]string{"X-Hive-Device": providerSecret})
	if samePackageRotation.status != http.StatusConflict {
		t.Fatalf("same Android package new-package rotation status=%d body=%s", samePackageRotation.status, samePackageRotation.body)
	}
	wrongPreviousPackage := env.do(t, http.MethodPost, "/api/services/"+url.PathEscape(serviceID)+"/signing-key", mustJSON(t, map[string]any{
		"previousKeyId": thirdKeyID, "signingKeyId": secondKeyID, "androidRotationMode": "new-package", "previousAndroidPackageId": "org.example.forged", "androidPackageId": "org.example.new",
	}), map[string]string{"X-Hive-Device": providerSecret})
	if wrongPreviousPackage.status != http.StatusConflict {
		t.Fatalf("forged previous Android package status=%d body=%s", wrongPreviousPackage.status, wrongPreviousPackage.body)
	}
	newPackageRotation := env.do(t, http.MethodPost, "/api/services/"+url.PathEscape(serviceID)+"/signing-key", mustJSON(t, map[string]any{
		"previousKeyId": thirdKeyID, "signingKeyId": secondKeyID, "androidRotationMode": "new-package", "previousAndroidPackageId": "org.example.old", "androidPackageId": "org.example.new",
	}), map[string]string{"X-Hive-Device": providerSecret})
	if newPackageRotation.status != http.StatusOK {
		t.Fatalf("explicit new package rotation status=%d body=%s", newPackageRotation.status, newPackageRotation.body)
	}
	if err := pool.QueryRow(context.Background(), `SELECT signing_key_id::text,lineage_root_id::text,lineage_key_ids::text[],android_package_id FROM private_services WHERE id=$1`, serviceID).Scan(&storedKeyID, &storedLineageRoot, &storedLineageKeyIDs, &storedPackageID); err != nil || storedKeyID != secondKeyID || storedLineageRoot != nil || len(storedLineageKeyIDs) != 0 || storedPackageID == nil || *storedPackageID != "org.example.new" {
		t.Fatalf("new-package rotation stored key=%q lineage=%v package=%v err=%v", storedKeyID, storedLineageRoot, storedPackageID, err)
	}
	appleService := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "apple-notary-" + suffix, "group": "default", "preset": "apple-notarize",
		"signingKeyId": appleNotaryKeyID, "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if appleService.status != http.StatusOK {
		t.Fatalf("register Apple notarization service status=%d body=%s", appleService.status, appleService.body)
	}
	revokeOld := env.do(t, http.MethodDelete, "/api/service-keys/"+url.PathEscape(firstKeyID), "", map[string]string{"X-Hive-Device": providerSecret})
	if revokeOld.status != http.StatusOK {
		t.Fatalf("revoke old unused key status=%d body=%s", revokeOld.status, revokeOld.body)
	}
	revokeUnbound := env.do(t, http.MethodDelete, "/api/service-keys/"+url.PathEscape(thirdKeyID), "", map[string]string{"X-Hive-Device": providerSecret})
	if revokeUnbound.status != http.StatusOK {
		t.Fatalf("revoke unbound intermediate signing key status=%d body=%s", revokeUnbound.status, revokeUnbound.body)
	}
	revokedKeyService := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "revoked-key-" + suffix, "group": "default", "preset": "android-sign",
		"signingKeyId": thirdKeyID, "androidPackageId": "org.example.revoked", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if revokedKeyService.status != http.StatusUnprocessableEntity && revokedKeyService.status != http.StatusBadRequest {
		t.Fatalf("service creation accepted a revoked signing key status=%d body=%s", revokedKeyService.status, revokedKeyService.body)
	}
	revokeActive := env.do(t, http.MethodDelete, "/api/service-keys/"+url.PathEscape(secondKeyID), "", map[string]string{"X-Hive-Device": providerSecret})
	if revokeActive.status != http.StatusConflict {
		t.Fatalf("revoke key bound to active service status=%d body=%s", revokeActive.status, revokeActive.body)
	}
}

func TestPrivateServiceUploadCallerFirstEnforcesLeaseAndRejectsTextFrames(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "callerfirst " + suffix + " 123"
	username := "callerfirst" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	bind := func(name string) (string, string) {
		t.Helper()
		response := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": "default"}), nil)
		if response.status != http.StatusOK {
			t.Fatalf("bind status=%d body=%s", response.status, response.body)
		}
		body := decode(t, response.body)
		return body["device"].(map[string]any)["id"].(string), body["secret"].(string)
	}
	_, providerSecret := bind("provider-" + suffix)
	callerID, callerSecret := bind("caller-" + suffix)
	serviceRes := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "caller-first-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceRes.status != http.StatusOK {
		t.Fatalf("register service status=%d body=%s", serviceRes.status, serviceRes.body)
	}
	serviceID := decode(t, serviceRes.body)["id"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	providerJobs := dialPrivateServiceTestWS(t, ctx, env, "/api/services/listen", providerSecret)
	defer providerJobs.CloseNow()

	// Case 1: Caller connects BEFORE provider; lease expires mid-transfer -> commit MUST fail (never skipped by empty lease hash).
	// The stale attempt must not finalize the transfer or fail the job without a live lease.
	payload := make([]byte, 8192)
	for i := range payload {
		payload[i] = byte('a' + (i % 26))
	}
	job1Res := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputPresent": true, "inputBytes": len(payload), "inputSha256": sha256HexOf(string(payload)), "inputFormat": "bin",
	}), map[string]string{"X-Hive-Device": callerSecret})
	if job1Res.status != http.StatusOK {
		t.Fatalf("create job1 status=%d body=%s", job1Res.status, job1Res.body)
	}
	job1Body := decode(t, job1Res.body)
	job1ID := job1Body["job"].(map[string]any)["id"].(string)
	transfer1ID := job1Body["uploadTransferId"].(string)
	_, ev1Data, err := providerJobs.Read(ctx)
	if err != nil {
		t.Fatalf("read job1 event: %v", err)
	}
	var ev1 struct {
		LeaseToken string `json:"leaseToken"`
	}
	if err := json.Unmarshal(ev1Data, &ev1); err != nil || ev1.LeaseToken == "" {
		t.Fatalf("job1 event=%s err=%v", ev1Data, err)
	}

	// Connect caller FIRST and let it wait on pair.ready before provider connects.
	wsCaller1 := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transfer1ID)+"?side=caller&transport=ws", callerSecret)
	defer wsCaller1.CloseNow()
	time.Sleep(50 * time.Millisecond)
	wsProvider1 := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transfer1ID)+"?side=provider&transport=ws", providerSecret, ev1.LeaseToken)
	defer wsProvider1.CloseNow()

	// Send first half so relay starts with paired leaseTokenHash, then invalidate the lease in DB before closing.
	if err := wsCaller1.Write(ctx, websocket.MessageBinary, payload[:4096]); err != nil {
		t.Fatalf("write first chunk: %v", err)
	}
	if typ, chunk, err := wsProvider1.Read(ctx); err != nil || typ != websocket.MessageBinary || len(chunk) != 4096 {
		t.Fatalf("read first chunk type=%v len=%d err=%v", typ, len(chunk), err)
	}
	if _, err := pool.Exec(ctx, `UPDATE service_jobs SET execution_lease_expires_at=now()-interval '1 second' WHERE id=$1`, job1ID); err != nil {
		t.Fatalf("expire execution lease: %v", err)
	}
	if err := wsCaller1.Write(ctx, websocket.MessageBinary, payload[4096:]); err != nil {
		t.Fatalf("write second chunk: %v", err)
	}
	if err := wsCaller1.Close(websocket.StatusNormalClosure, "complete"); err != nil {
		t.Fatalf("close caller1: %v", err)
	}
	// Provider should observe non-normal close or failure, and transfer1 must NOT commit.
	for {
		_, _, readErr := wsProvider1.Read(ctx)
		if readErr != nil {
			if websocket.CloseStatus(readErr) == websocket.StatusNormalClosure {
				t.Fatal("upload committed with NormalClosure despite expired execution lease when caller connected first")
			}
			break
		}
	}
	if got := countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE id=$1 AND completed_at IS NULL AND failure='' AND attempt_generation=1`, transfer1ID); got != 1 {
		t.Fatalf("expected upload with expired lease to stay recoverable after stale failure, matching rows=%d", got)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM service_jobs WHERE id=$1 AND state='uploading' AND finished_at IS NULL AND execution_lease_hash IS NOT NULL`, job1ID); got != 1 {
		t.Fatalf("expected stale upload failure after lease expiry to leave the job reclaimable, matching rows=%d", got)
	}

	// Case 2: Source sends an unexpected MessageText frame on WS binary relay -> rejected with invalid_frame.
	job2Res := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputPresent": true, "inputBytes": 4, "inputSha256": sha256HexOf("data"), "inputFormat": "bin",
	}), map[string]string{"X-Hive-Device": callerSecret})
	if job2Res.status != http.StatusOK {
		t.Fatalf("create job2 status=%d body=%s", job2Res.status, job2Res.body)
	}
	job2Body := decode(t, job2Res.body)
	transfer2ID := job2Body["uploadTransferId"].(string)
	_, ev2Data, err := providerJobs.Read(ctx)
	if err != nil {
		t.Fatalf("read job2 event: %v", err)
	}
	var ev2 struct {
		LeaseToken string `json:"leaseToken"`
	}
	if err := json.Unmarshal(ev2Data, &ev2); err != nil || ev2.LeaseToken == "" {
		t.Fatalf("job2 event=%s err=%v", ev2Data, err)
	}
	wsCaller2 := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transfer2ID)+"?side=caller&transport=ws", callerSecret)
	defer wsCaller2.CloseNow()
	wsProvider2 := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transfer2ID)+"?side=provider&transport=ws", providerSecret, ev2.LeaseToken)
	defer wsProvider2.CloseNow()
	if err := wsCaller2.Write(ctx, websocket.MessageText, []byte(`{"unexpected":"frame"}`)); err != nil {
		t.Fatalf("write unexpected text frame: %v", err)
	}
	typ, errFrame, err := wsProvider2.Read(ctx)
	if err != nil || typ != websocket.MessageText || !bytes.Contains(errFrame, []byte(`"failure":"invalid_frame"`)) {
		t.Fatalf("expected invalid_frame error frame on provider, got type=%v frame=%s err=%v", typ, errFrame, err)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE id=$1 AND completed_at IS NULL AND failure='invalid_frame'`, transfer2ID); got != 1 {
		t.Fatalf("expected transfer2 failure=invalid_frame, rows=%d", got)
	}
}

func TestPrivateServiceDownloadP2PFallbackAndTransportIsolation(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "dlfallback " + suffix + " 123"
	username := "dlfallback" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	bind := func(name string) (string, string) {
		t.Helper()
		response := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": "default"}), nil)
		if response.status != http.StatusOK {
			t.Fatalf("bind status=%d body=%s", response.status, response.body)
		}
		body := decode(t, response.body)
		return body["device"].(map[string]any)["id"].(string), body["secret"].(string)
	}
	_, providerSecret := bind("provider-" + suffix)
	callerID, callerSecret := bind("caller-" + suffix)
	serviceRes := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "dl-fallback-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceRes.status != http.StatusOK {
		t.Fatalf("register service status=%d body=%s", serviceRes.status, serviceRes.body)
	}
	serviceID := decode(t, serviceRes.body)["id"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	providerJobs := dialPrivateServiceTestWS(t, ctx, env, "/api/services/listen", providerSecret)
	defer providerJobs.CloseNow()

	emptyHash := sha256HexOf("")
	jobRes := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputPresent": false, "inputBytes": 0, "inputSha256": emptyHash, "inputFormat": "bin",
	}), map[string]string{"X-Hive-Device": callerSecret})
	if jobRes.status != http.StatusOK {
		t.Fatalf("create no-input job status=%d body=%s", jobRes.status, jobRes.body)
	}
	jobID := decode(t, jobRes.body)["job"].(map[string]any)["id"].(string)
	_, jobEvData, err := providerJobs.Read(ctx)
	if err != nil {
		t.Fatalf("read job event: %v", err)
	}
	var jobEv struct {
		LeaseToken string `json:"leaseToken"`
	}
	if err := json.Unmarshal(jobEvData, &jobEv); err != nil || jobEv.LeaseToken == "" {
		t.Fatalf("job event=%s err=%v", jobEvData, err)
	}
	output := []byte("signed-download-artifact")
	outputHash := sha256HexOf(string(output))
	for _, report := range []map[string]any{
		{"action": "accepted", "inputBytes": 0, "inputSha256": emptyHash, "leaseToken": jobEv.LeaseToken},
		{"action": "succeeded", "inputBytes": 0, "inputSha256": emptyHash, "outputBytes": len(output), "outputSha256": outputHash, "leaseToken": jobEv.LeaseToken},
	} {
		repRes := env.do(t, http.MethodPost, "/api/service-jobs/"+url.PathEscape(jobID)+"/report", mustJSON(t, report), map[string]string{"X-Hive-Device": providerSecret})
		if repRes.status != http.StatusOK {
			t.Fatalf("report %v status=%d body=%s", report["action"], repRes.status, repRes.body)
		}
	}

	fetchRes := env.do(t, http.MethodPost, "/api/service-jobs/"+url.PathEscape(jobID)+"/downloads", "", map[string]string{"X-Hive-Device": callerSecret})
	if fetchRes.status != http.StatusOK {
		t.Fatalf("fetch status=%d body=%s", fetchRes.status, fetchRes.body)
	}
	transferID := decode(t, fetchRes.body)["downloadTransferId"].(string)

	// Start P2P download pair, then force signaling disconnect so transfer enters recoverable fallback.
	p2pCaller := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller&transport=p2p", callerSecret)
	defer p2pCaller.CloseNow()
	p2pProvider := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=p2p", providerSecret)
	defer p2pProvider.CloseNow()
	for _, conn := range []*websocket.Conn{p2pCaller, p2pProvider} {
		typ, frame, readErr := conn.Read(ctx)
		if readErr != nil || typ != websocket.MessageText || !bytes.Contains(frame, []byte(`"type":"p2p_config"`)) {
			t.Fatalf("read download P2P config type=%v frame=%s err=%v", typ, frame, readErr)
		}
	}
	_ = p2pProvider.Close(websocket.StatusNormalClosure, "force download fallback")
	if _, fallbackFrame, err := p2pCaller.Read(ctx); err != nil || !bytes.Contains(fallbackFrame, []byte(`"type":"p2p_fallback"`)) {
		t.Fatalf("read download p2p_fallback frame=%s err=%v", fallbackFrame, err)
	}
	_ = p2pCaller.CloseNow()

	// Caller reconnects on WS first; failure must stay recoverable until provider also connects on WS,
	// so a late transport=p2p retry from provider must be rejected (404), never paired with the WS caller!
	wsCaller := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller&transport=ws", callerSecret)
	defer wsCaller.CloseNow()
	time.Sleep(50 * time.Millisecond)

	lateP2P := env.do(t, http.MethodGet, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=p2p", "", map[string]string{"X-Hive-Device": providerSecret})
	if lateP2P.status != http.StatusNotFound {
		t.Fatalf("expected late p2p retry during ws fallback to be rejected with 404, got status=%d body=%s", lateP2P.status, lateP2P.body)
	}

	// Now provider connects on WS and completes the download transfer cleanly.
	wsProvider := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=ws", providerSecret)
	defer wsProvider.CloseNow()
	if err := wsProvider.Write(ctx, websocket.MessageBinary, output); err != nil {
		t.Fatalf("write download output over ws fallback: %v", err)
	}
	if err := wsProvider.Close(websocket.StatusNormalClosure, "complete"); err != nil {
		t.Fatalf("close ws download provider: %v", err)
	}
	typ, received, err := wsCaller.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || !bytes.Equal(received, output) {
		t.Fatalf("read ws fallback download type=%v data=%q err=%v", typ, received, err)
	}
	if _, _, err := wsCaller.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("expected NormalClosure on ws download caller, got %v", err)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE id=$1 AND direction='download' AND transport='ws' AND completed_at IS NOT NULL AND failure=''`, transferID); got != 1 {
		t.Fatalf("expected completed download ws fallback transfer, rows=%d", got)
	}
}
