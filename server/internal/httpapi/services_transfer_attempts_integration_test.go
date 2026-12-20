package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// TestPrivateServiceStaleUploadAttemptCannotFailNewerLease covers the review
// regression: once a newer worker owns the upload execution lease, the old
// attempt's late transfer failure must be a no-op for both the job and the
// shared transfer row.
func TestPrivateServiceStaleUploadAttemptCannotFailNewerLease(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "stale upload " + suffix + " 123"
	username := "staleup" + suffix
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
		"name": "staleup-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceRes.status != http.StatusOK {
		t.Fatalf("register service status=%d body=%s", serviceRes.status, serviceRes.body)
	}
	serviceID := decode(t, serviceRes.body)["id"].(string)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	providerJobs := dialPrivateServiceTestWS(t, ctx, env, "/api/services/listen", providerSecret)
	defer providerJobs.CloseNow()
	payload := bytes.Repeat([]byte("u"), 4098)
	jobRes := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputPresent": true, "inputBytes": len(payload), "inputSha256": sha256HexOf(string(payload)), "inputFormat": "bin",
	}), map[string]string{"X-Hive-Device": callerSecret})
	if jobRes.status != http.StatusOK {
		t.Fatalf("create job status=%d body=%s", jobRes.status, jobRes.body)
	}
	body := decode(t, jobRes.body)
	jobID := body["job"].(map[string]any)["id"].(string)
	transferID := body["uploadTransferId"].(string)
	_, eventData, err := providerJobs.Read(ctx)
	if err != nil {
		t.Fatalf("read provider job event: %v", err)
	}
	var event struct {
		LeaseToken string `json:"leaseToken"`
	}
	if err := json.Unmarshal(eventData, &event); err != nil || event.LeaseToken == "" {
		t.Fatalf("provider job event=%s err=%v", eventData, err)
	}
	callerXfer := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller&transport=ws", callerSecret)
	defer callerXfer.CloseNow()
	providerXfer := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=ws", providerSecret, event.LeaseToken)
	defer providerXfer.CloseNow()
	if err := callerXfer.Write(ctx, websocket.MessageBinary, payload[:4096]); err != nil {
		t.Fatalf("write first chunk: %v", err)
	}
	readCtx, readCancel := context.WithTimeout(ctx, 5*time.Second)
	typ, got, err := providerXfer.Read(readCtx)
	readCancel()
	if err != nil || typ != websocket.MessageBinary || !bytes.Equal(got, payload[:4096]) {
		t.Fatalf("read first chunk type=%v chunk=%q err=%v", typ, got, err)
	}
	var generation int
	if err := pool.QueryRow(ctx, `SELECT attempt_generation FROM service_transfers WHERE id=$1`, transferID).Scan(&generation); err != nil {
		t.Fatal(err)
	}
	if generation != 1 {
		t.Fatalf("attempt_generation=%d want 1 after first activation", generation)
	}
	// Simulate a newer worker reclaiming the execution lease while attempt 1 is
	// still open.
	newLeaseToken := "worker-b-lease-" + suffix
	newLeaseHash := sha256HexOf(newLeaseToken)
	newOwnerHash := sha256HexOf("worker-b-owner-" + suffix)
	if _, err := pool.Exec(ctx, `UPDATE service_jobs SET execution_lease_hash=$2,execution_lease_owner_hash=$3,execution_lease_expires_at=now()+interval '90 seconds' WHERE id=$1`, jobID, newLeaseHash, newOwnerHash); err != nil {
		t.Fatalf("replace execution lease: %v", err)
	}
	if err := callerXfer.Write(ctx, websocket.MessageText, []byte(`{"unexpected":"frame"}`)); err != nil {
		t.Fatalf("write stale text frame: %v", err)
	}
	readCtx, readCancel = context.WithTimeout(ctx, 5*time.Second)
	typ, frame, err := providerXfer.Read(readCtx)
	readCancel()
	if err != nil || typ != websocket.MessageText || !bytes.Contains(frame, []byte(`"failure":"invalid_frame"`)) {
		t.Fatalf("stale attempt invalid_frame error type=%v frame=%s err=%v", typ, frame, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var state, leaseHash, ownerHash, failure string
		var finished, completed bool
		err := pool.QueryRow(ctx, `SELECT j.state,j.finished_at IS NOT NULL,j.execution_lease_hash,j.execution_lease_owner_hash,t.failure,t.completed_at IS NOT NULL
			FROM service_jobs j JOIN service_transfers t ON t.job_id=j.id WHERE j.id=$1`, jobID).Scan(&state, &finished, &leaseHash, &ownerHash, &failure, &completed)
		if err != nil {
			t.Fatal(err)
		}
		if state == "uploading" && !finished && leaseHash == newLeaseHash && ownerHash == newOwnerHash && failure == "" && !completed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stale upload attempt changed newer worker state: job=%s finished=%v lease=%s owner=%s transferFailure=%q completed=%v", state, finished, leaseHash, ownerHash, failure, completed)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestPrivateServiceStaleDownloadAttemptCannotOverwriteNewAttempt proves that a
// superseded download attempt's late completion/failure writes are rejected once
// a newer attempt has advanced the transfer generation.
func TestPrivateServiceStaleDownloadAttemptCannotOverwriteNewAttempt(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "stale download " + suffix + " 123"
	username := "staledl" + suffix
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
		"name": "staledl-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceRes.status != http.StatusOK {
		t.Fatalf("register service status=%d body=%s", serviceRes.status, serviceRes.body)
	}
	serviceID := decode(t, serviceRes.body)["id"].(string)
	const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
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
	accepted := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
		"action": "accepted", "inputBytes": 0, "inputSha256": emptyHash, "leaseToken": ev.LeaseToken,
	}), map[string]string{"X-Hive-Device": providerSecret})
	if accepted.status != http.StatusOK {
		t.Fatalf("accept status=%d body=%s", accepted.status, accepted.body)
	}
	artifact := bytes.Repeat([]byte("d"), 4101)
	artifactHash := sha256HexOf(string(artifact))
	succeeded := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
		"action": "succeeded", "inputBytes": 0, "inputSha256": emptyHash,
		"outputBytes": len(artifact), "outputSha256": artifactHash, "leaseToken": ev.LeaseToken,
	}), map[string]string{"X-Hive-Device": providerSecret})
	if succeeded.status != http.StatusOK {
		t.Fatalf("report succeeded status=%d body=%s", succeeded.status, succeeded.body)
	}
	fetch := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/downloads", "{}", map[string]string{"X-Hive-Device": callerSecret})
	if fetch.status != http.StatusOK {
		t.Fatalf("fetch status=%d body=%s", fetch.status, fetch.body)
	}
	transferID := decode(t, fetch.body)["downloadTransferId"].(string)
	_, dlData, err := providerWS.Read(ctx)
	if err != nil || !bytes.Contains(dlData, []byte(`"type":"download"`)) {
		t.Fatalf("download event=%s err=%v", dlData, err)
	}
	// Attempt 1 over WebSocket activates generation 1.
	providerXfer1 := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=ws", providerSecret)
	defer providerXfer1.CloseNow()
	callerXfer1 := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller&transport=ws", callerSecret)
	defer callerXfer1.CloseNow()
	if err := providerXfer1.Write(ctx, websocket.MessageBinary, artifact[:4096]); err != nil {
		t.Fatalf("write first chunk: %v", err)
	}
	readCtx, readCancel := context.WithTimeout(ctx, 5*time.Second)
	typ, got, err := callerXfer1.Read(readCtx)
	readCancel()
	if err != nil || typ != websocket.MessageBinary || !bytes.Equal(got, artifact[:4096]) {
		t.Fatalf("read first chunk type=%v chunk=%q err=%v", typ, got, err)
	}
	var generation int
	if err := pool.QueryRow(ctx, `SELECT attempt_generation FROM service_transfers WHERE id=$1`, transferID).Scan(&generation); err != nil {
		t.Fatal(err)
	}
	if generation != 1 {
		t.Fatalf("attempt_generation=%d want 1 after first activation", generation)
	}
	// Attempt 2 over P2P activates generation 2 while attempt 1 is still open.
	providerXfer2 := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=p2p", providerSecret)
	defer providerXfer2.CloseNow()
	callerXfer2 := dialPrivateServiceTestWS(t, ctx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller&transport=p2p", callerSecret)
	defer callerXfer2.CloseNow()
	for _, conn := range []*websocket.Conn{providerXfer2, callerXfer2} {
		readCtx, readCancel := context.WithTimeout(ctx, 5*time.Second)
		typ, frame, readErr := conn.Read(readCtx)
		readCancel()
		if readErr != nil || typ != websocket.MessageText || !bytes.Contains(frame, []byte(`"type":"p2p_config"`)) {
			t.Fatalf("read P2P config type=%v frame=%s err=%v", typ, frame, readErr)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT attempt_generation FROM service_transfers WHERE id=$1`, transferID).Scan(&generation); err != nil {
		t.Fatal(err)
	}
	if generation != 2 {
		t.Fatalf("attempt_generation=%d want 2 after second activation", generation)
	}
	// The stale attempt now finishes with the full valid artifact. Its commit
	// and failure writes must not touch attempt 2.
	if err := providerXfer1.Write(ctx, websocket.MessageBinary, artifact[4096:]); err != nil {
		t.Fatalf("write stale final chunk: %v", err)
	}
	if err := providerXfer1.Close(websocket.StatusNormalClosure, "stale complete"); err != nil {
		t.Fatalf("close stale source: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var transport, failure string
		var completed bool
		var transferred int64
		err := pool.QueryRow(ctx, `SELECT COALESCE(transport,''),failure,completed_at IS NOT NULL,transferred_bytes FROM service_transfers WHERE id=$1`, transferID).Scan(&transport, &failure, &completed, &transferred)
		if err != nil {
			t.Fatal(err)
		}
		if transport == "p2p" && failure == "" && !completed && transferred == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stale download attempt overwrote attempt 2: transport=%s failure=%q completed=%v transferred=%d", transport, failure, completed, transferred)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var finalGeneration int
	if err := pool.QueryRow(ctx, `SELECT attempt_generation FROM service_transfers WHERE id=$1`, transferID).Scan(&finalGeneration); err != nil {
		t.Fatal(err)
	}
	if finalGeneration != 2 {
		t.Fatalf("attempt_generation=%d want 2 after stale writes", finalGeneration)
	}
}
