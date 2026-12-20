package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/webrtc/v4"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// TestPrivateServiceP2PDataChannelThroughHiveSignaling exercises the complete
// provider/caller path against the real HTTPAPI and Pion peers. The application
// data traverses only the Pion DataChannel. Hive receives signaling and matching
// completion digests.
func TestPrivateServiceTransferRejectsSessionRevokedBeforeCommit(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "transfer revoke " + suffix + " 123"
	username := "xferrev" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	nbind := func(name string) (string, string) {
		res := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": "default"}), nil)
		if res.status != http.StatusOK {
			t.Fatalf("bind device status=%d body=%s", res.status, res.body)
		}
		body := decode(t, res.body)
		return body["device"].(map[string]any)["id"].(string), body["secret"].(string)
	}
	_, providerSecret := nbind("provider-" + suffix)
	callerID, callerSecret := nbind("caller-" + suffix)
	serviceRes := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "xferrev-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceRes.status != http.StatusOK {
		t.Fatalf("register service status=%d body=%s", serviceRes.status, serviceRes.body)
	}
	serviceID := decode(t, serviceRes.body)["id"].(string)
	const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	providerCtx, providerCancel := context.WithCancel(context.Background())
	defer providerCancel()
	providerWS := dialPrivateServiceTestWS(t, providerCtx, env, "/api/services/listen", providerSecret)
	defer providerWS.CloseNow()
	jobRes := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputPresent": false, "inputBytes": 0, "inputSha256": emptyHash, "inputFormat": "bin",
	}), map[string]string{"X-Hive-Device": callerSecret})
	if jobRes.status != http.StatusOK {
		t.Fatalf("create job status=%d body=%s", jobRes.status, jobRes.body)
	}
	jobID := decode(t, jobRes.body)["job"].(map[string]any)["id"].(string)
	_, evData, err := providerWS.Read(providerCtx)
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
	artifact := bytes.Repeat([]byte("a"), 4101)
	artifactHash := sha256.Sum256(artifact)
	succeeded := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
		"action": "succeeded", "inputBytes": 0, "inputSha256": emptyHash,
		"outputBytes": len(artifact), "outputSha256": hex.EncodeToString(artifactHash[:]), "leaseToken": ev.LeaseToken,
	}), map[string]string{"X-Hive-Device": providerSecret})
	if succeeded.status != http.StatusOK {
		t.Fatalf("report succeeded status=%d body=%s", succeeded.status, succeeded.body)
	}
	fetch := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/downloads", "{}", map[string]string{"X-Hive-Device": callerSecret})
	if fetch.status != http.StatusOK {
		t.Fatalf("fetch status=%d body=%s", fetch.status, fetch.body)
	}
	transferID := decode(t, fetch.body)["downloadTransferId"].(string)
	_, dlData, err := providerWS.Read(providerCtx)
	if err != nil || !bytes.Contains(dlData, []byte(`"type":"download"`)) {
		t.Fatalf("download event=%s err=%v", dlData, err)
	}
	providerXfer := dialPrivateServiceTestWS(t, providerCtx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=ws", providerSecret)
	defer providerXfer.CloseNow()
	callerXfer := dialPrivateServiceTestWS(t, providerCtx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller&transport=ws", callerSecret)
	defer callerXfer.CloseNow()
	// First authorized chunk proves the relay passed its initial authorization
	// check and is actively relaying.
	if err := providerXfer.Write(providerCtx, websocket.MessageBinary, artifact[:4096]); err != nil {
		t.Fatalf("write first chunk: %v", err)
	}
	readCtx, readCancel := context.WithTimeout(providerCtx, 5*time.Second)
	_, got, err := callerXfer.Read(readCtx)
	readCancel()
	if err != nil || len(got) != 4096 {
		t.Fatalf("read first chunk len=%d err=%v", len(got), err)
	}
	// Hold an uncommitted logout transaction while the relay reaches its final
	// commit. The commit transaction must block on the locked session row and,
	// once the delete commits first, observe the revoked identity and reject.
	revokeTx, err := pool.Begin(providerCtx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = revokeTx.Rollback(providerCtx) }()
	if _, err := revokeTx.Exec(providerCtx, `DELETE FROM sessions WHERE account_id=$1`, accountID); err != nil {
		t.Fatal(err)
	}
	if err := providerXfer.Write(providerCtx, websocket.MessageBinary, artifact[4096:]); err != nil {
		t.Fatalf("write final chunk: %v", err)
	}
	if err := providerXfer.Close(websocket.StatusNormalClosure, "source complete"); err != nil {
		t.Fatalf("close source after final chunk: %v", err)
	}
	readCtx, readCancel = context.WithTimeout(providerCtx, 5*time.Second)
	_, _, _ = callerXfer.Read(readCtx)
	readCancel()
	time.Sleep(250 * time.Millisecond)
	var completedEarly bool
	if err := pool.QueryRow(providerCtx, `SELECT completed_at IS NOT NULL FROM service_transfers WHERE id=$1`, transferID).Scan(&completedEarly); err != nil {
		t.Fatal(err)
	}
	if completedEarly {
		t.Fatal("transfer committed while the revocation transaction still held the session lock")
	}
	if err := revokeTx.Commit(providerCtx); err != nil {
		t.Fatal(err)
	}
	if cnt := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id=$1`, accountID); cnt != 0 {
		t.Fatalf("sessions remaining after logout: %d", cnt)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var failure string
		var completed bool
		var transferred int64
		if err := pool.QueryRow(providerCtx, `SELECT failure,completed_at IS NOT NULL,transferred_bytes FROM service_transfers WHERE id=$1`, transferID).Scan(&failure, &completed, &transferred); err != nil {
			t.Fatal(err)
		}
		if failure == "unavailable" && !completed {
			break
		}
		if completed {
			t.Fatal("transfer committed after its session was revoked")
		}
		if time.Now().After(deadline) {
			t.Fatalf("revoked transfer was not failed: failure=%q transferred=%d", failure, transferred)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPrivateServiceP2PRepeatedReadyDoesNotExtendDurationWindow(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "p2p ready repeat " + suffix + " 123"
	username := "p2pread" + suffix
	seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)
	nbind := func(name string) (string, string) {
		res := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": "default"}), nil)
		if res.status != http.StatusOK {
			t.Fatalf("bind device status=%d body=%s", res.status, res.body)
		}
		body := decode(t, res.body)
		return body["device"].(map[string]any)["id"].(string), body["secret"].(string)
	}
	providerID, providerSecret := nbind("provider-" + suffix)
	callerID, callerSecret := nbind("caller-" + suffix)
	serviceRes := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "p2prepeat-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceRes.status != http.StatusOK {
		t.Fatalf("register service status=%d body=%s", serviceRes.status, serviceRes.body)
	}
	serviceID := decode(t, serviceRes.body)["id"].(string)
	providerCtx, providerCancel := context.WithCancel(context.Background())
	defer providerCancel()
	providerWS := dialPrivateServiceTestWS(t, providerCtx, env, "/api/services/listen", providerSecret)
	defer providerWS.CloseNow()
	const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	njobRes := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputPresent": false, "inputBytes": 0, "inputSha256": emptyHash, "inputFormat": "bin",
	}), map[string]string{"X-Hive-Device": callerSecret})
	if njobRes.status != http.StatusOK {
		t.Fatalf("create job status=%d body=%s", njobRes.status, njobRes.body)
	}
	jobID := decode(t, njobRes.body)["job"].(map[string]any)["id"].(string)
	_, evData, err := providerWS.Read(providerCtx)
	if err != nil {
		t.Fatalf("read provider job event: %v", err)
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
	artifact := []byte("p2p ready repeat output")
	artifactHash := sha256.Sum256(artifact)
	succeeded := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
		"action": "succeeded", "inputBytes": 0, "inputSha256": emptyHash,
		"outputBytes": len(artifact), "outputSha256": hex.EncodeToString(artifactHash[:]), "leaseToken": ev.LeaseToken,
	}), map[string]string{"X-Hive-Device": providerSecret})
	if succeeded.status != http.StatusOK {
		t.Fatalf("report succeeded status=%d body=%s", succeeded.status, succeeded.body)
	}
	fetch := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/downloads", "{}", map[string]string{"X-Hive-Device": callerSecret})
	if fetch.status != http.StatusOK {
		t.Fatalf("fetch status=%d body=%s", fetch.status, fetch.body)
	}
	transferID := decode(t, fetch.body)["downloadTransferId"].(string)
	_, dlData, err := providerWS.Read(providerCtx)
	if err != nil {
		t.Fatalf("read download event: %v", err)
	}
	if err := json.Unmarshal(dlData, &ev); err != nil {
		t.Fatalf("decode download event: %v", err)
	}
	providerSignal := dialPrivateServiceTestWS(t, providerCtx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=p2p", providerSecret)
	defer providerSignal.CloseNow()
	callerCtx, callerCancel := context.WithCancel(context.Background())
	defer callerCancel()
	callerSignal := dialPrivateServiceTestWS(t, callerCtx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller&transport=p2p", callerSecret)
	defer callerSignal.CloseNow()
	// Both peers must see p2p_config before sending readiness.
	for _, conn := range []*websocket.Conn{providerSignal, callerSignal} {
		typ, frame, err := conn.Read(providerCtx)
		if err != nil || typ != websocket.MessageText || !bytes.Contains(frame, []byte(`"type":"p2p_config"`)) {
			t.Fatalf("initial P2P frame type=%v frame=%s err=%v", typ, frame, err)
		}
	}
	readyFrame := []byte(`{"type":"p2p_ready"}`)
	if err := callerSignal.Write(providerCtx, websocket.MessageText, readyFrame); err != nil {
		t.Fatalf("write caller ready: %v", err)
	}
	if _, frame, err := providerSignal.Read(providerCtx); err != nil || !bytes.Equal(frame, readyFrame) {
		t.Fatalf("relay caller ready frame=%s err=%v", frame, err)
	}
	if err := providerSignal.Write(providerCtx, websocket.MessageText, readyFrame); err != nil {
		t.Fatalf("write provider ready: %v", err)
	}
	if _, frame, err := callerSignal.Read(providerCtx); err != nil || !bytes.Equal(frame, readyFrame) {
		t.Fatalf("relay provider ready frame=%s err=%v", frame, err)
	}
	// Repeated ready frames are relayed but must not reset the fixed window.
	for i := 0; i < 3; i++ {
		if err := callerSignal.Write(providerCtx, websocket.MessageText, readyFrame); err != nil {
			t.Fatalf("repeat caller ready %d: %v", i, err)
		}
		if _, _, err := providerSignal.Read(providerCtx); err != nil {
			t.Fatalf("relay repeated caller ready %d: %v", i, err)
		}
		if err := providerSignal.Write(providerCtx, websocket.MessageText, readyFrame); err != nil {
			t.Fatalf("repeat provider ready %d: %v", i, err)
		}
		if _, _, err := callerSignal.Read(providerCtx); err != nil {
			t.Fatalf("relay repeated provider ready %d: %v", i, err)
		}
	}
	// The pair stays usable after repeated ready and can still be completed.
	completeFrame := []byte(`{"type":"p2p_complete","bytes":` + strconv.Itoa(len(artifact)) + `,"sha256":"` + hex.EncodeToString(artifactHash[:]) + `"}`)
	if err := callerSignal.Write(providerCtx, websocket.MessageText, completeFrame); err != nil {
		t.Fatalf("write caller complete: %v", err)
	}
	if err := providerSignal.Write(providerCtx, websocket.MessageText, completeFrame); err != nil {
		t.Fatalf("write provider complete: %v", err)
	}
	for _, conn := range []*websocket.Conn{callerSignal, providerSignal} {
		typ, frame, err := conn.Read(providerCtx)
		if err != nil || typ != websocket.MessageText || !bytes.Contains(frame, []byte(`"type":"p2p_committed"`)) {
			t.Fatalf("commit frame type=%v frame=%s err=%v", typ, frame, err)
		}
	}
	if got := countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE id=$1 AND transport='p2p' AND completed_at IS NOT NULL AND failure=''`, transferID); got != 1 {
		t.Fatalf("completed P2P transfer rows=%d", got)
	}
	_ = providerID
}

func TestPrivateServiceP2PDataChannelThroughHiveSignaling(t *testing.T) {
	pool := requireSecurityDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.AuthSecret = strings.Repeat("x", 32) })
	suffix := randomSuffix(t)
	password := "p2p data channel " + suffix + " 123"
	username := "p2p" + suffix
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
	providerID, providerSecret := bind("provider-" + suffix)
	callerID, callerSecret := bind("caller-" + suffix)
	serviceRes := env.do(t, http.MethodPost, "/api/services", mustJSON(t, map[string]any{
		"name": "p2p-" + suffix, "group": "default", "preset": "command", "allowedDevices": []string{callerID},
	}), map[string]string{"X-Hive-Device": providerSecret})
	if serviceRes.status != http.StatusOK {
		t.Fatalf("register service status=%d body=%s", serviceRes.status, serviceRes.body)
	}
	serviceID := decode(t, serviceRes.body)["id"].(string)
	providerCtx, providerCancel := context.WithCancel(context.Background())
	defer providerCancel()
	providerWS := dialPrivateServiceTestWS(t, providerCtx, env, "/api/services/listen", providerSecret)
	defer providerWS.CloseNow()

	const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	jobRes := env.do(t, http.MethodPost, "/api/service-jobs", mustJSON(t, map[string]any{
		"serviceId": serviceID, "inputPresent": false, "inputBytes": 0, "inputSha256": emptyHash, "inputFormat": "bin",
	}), map[string]string{"X-Hive-Device": callerSecret})
	if jobRes.status != http.StatusOK {
		t.Fatalf("create job status=%d body=%s", jobRes.status, jobRes.body)
	}
	job := decode(t, jobRes.body)["job"].(map[string]any)
	jobID := job["id"].(string)
	var event struct {
		JobID      string `json:"jobId"`
		LeaseToken string `json:"leaseToken"`
	}
	readCtx, readCancel := context.WithTimeout(providerCtx, 5*time.Second)
	_, eventData, err := providerWS.Read(readCtx)
	readCancel()
	if err != nil {
		t.Fatalf("read provider job: %v", err)
	}
	if err := json.Unmarshal(eventData, &event); err != nil || event.JobID != jobID || event.LeaseToken == "" {
		t.Fatalf("provider lease event=%+v error=%v", event, err)
	}
	accepted := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
		"action": "accepted", "inputBytes": 0, "inputSha256": emptyHash, "leaseToken": event.LeaseToken,
	}), map[string]string{"X-Hive-Device": providerSecret})
	if accepted.status != http.StatusOK {
		t.Fatalf("accept no-input job status=%d body=%s", accepted.status, accepted.body)
	}
	artifact := []byte(strings.Repeat("Pion DataChannel result ", 4096))
	artifactHash := sha256.Sum256(artifact)
	succeeded := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/report", mustJSON(t, map[string]any{
		"action": "succeeded", "inputBytes": 0, "inputSha256": emptyHash,
		"outputBytes": len(artifact), "outputSha256": hex.EncodeToString(artifactHash[:]), "leaseToken": event.LeaseToken,
	}), map[string]string{"X-Hive-Device": providerSecret})
	if succeeded.status != http.StatusOK {
		t.Fatalf("report successful job status=%d body=%s", succeeded.status, succeeded.body)
	}
	fetch := env.do(t, http.MethodPost, "/api/service-jobs/"+jobID+"/downloads", "{}", map[string]string{"X-Hive-Device": callerSecret})
	if fetch.status != http.StatusOK {
		t.Fatalf("create result transfer status=%d body=%s", fetch.status, fetch.body)
	}
	transferID := decode(t, fetch.body)["downloadTransferId"].(string)
	readCtx, readCancel = context.WithTimeout(providerCtx, 5*time.Second)
	_, downloadEvent, err := providerWS.Read(readCtx)
	readCancel()
	if err != nil {
		t.Fatalf("read download event: %v", err)
	}
	var download struct {
		Type       string `json:"type"`
		TransferID string `json:"transferId"`
	}
	if err := json.Unmarshal(downloadEvent, &download); err != nil || download.Type != "download" || download.TransferID != transferID {
		t.Fatalf("download event=%+v error=%v", download, err)
	}
	providerSignal := dialPrivateServiceTestWS(t, providerCtx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=provider&transport=p2p", providerSecret)
	defer providerSignal.CloseNow()
	callerCtx, callerCancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer callerCancel()
	callerSignal := dialPrivateServiceTestWS(t, callerCtx, env, "/api/service-transfers/"+url.PathEscape(transferID)+"?side=caller&transport=p2p", callerSecret)
	defer callerSignal.CloseNow()

	peerResult := make(chan error, 1)
	go func() {
		peerResult <- runPrivateServicePionTransfer(callerCtx, callerSignal, providerCtx, providerSignal, artifact, hex.EncodeToString(artifactHash[:]))
	}()
	select {
	case err := <-peerResult:
		if err != nil {
			t.Fatalf("run two-ended Pion transfer: %v", err)
		}
	case <-callerCtx.Done():
		t.Fatalf("Pion transfer timed out: %v", callerCtx.Err())
	}
	if got := countRows(t, pool, `SELECT count(*) FROM service_transfers WHERE id=$1 AND direction='download' AND transport='p2p' AND relayed_bytes=0 AND transferred_bytes=$2 AND completed_at IS NOT NULL`, transferID, len(artifact)); got != 1 {
		t.Fatalf("completed P2P transfer records=%d, want exactly one", got)
	}
	_ = providerID
}

type privateServicePionSignal struct {
	side  string
	frame map[string]any
	err   error
}

func runPrivateServicePionTransfer(callerCtx context.Context, callerWS *websocket.Conn, providerCtx context.Context, providerWS *websocket.Conn, artifact []byte, digest string) error {
	readSignals := func(ctx context.Context, side string, ws *websocket.Conn, out chan<- privateServicePionSignal) {
		for {
			typ, data, err := ws.Read(ctx)
			if err != nil {
				select {
				case out <- privateServicePionSignal{side: side, err: err}:
				case <-ctx.Done():
				}
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var frame map[string]any
			if err := json.Unmarshal(data, &frame); err != nil {
				select {
				case out <- privateServicePionSignal{side: side, err: err}:
				case <-ctx.Done():
				}
				return
			}
			select {
			case out <- privateServicePionSignal{side: side, frame: frame}:
			case <-ctx.Done():
				return
			}
		}
	}
	signals := make(chan privateServicePionSignal, 64)
	go readSignals(callerCtx, "caller", callerWS, signals)
	go readSignals(providerCtx, "provider", providerWS, signals)
	configs := map[string]bool{}
	for !configs["caller"] || !configs["provider"] {
		select {
		case event := <-signals:
			if event.err != nil {
				return fmt.Errorf("read P2P config: %w", event.err)
			}
			if event.frame["type"] != "p2p_config" {
				return fmt.Errorf("unexpected initial P2P signaling frame: %v", event.frame)
			}
			configs[event.side] = true
		case <-callerCtx.Done():
			return fmt.Errorf("waiting for server P2P configuration: %w", callerCtx.Err())
		case <-providerCtx.Done():
			return providerCtx.Err()
		}
	}
	callerPC, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return err
	}
	defer callerPC.Close()
	providerPC, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return err
	}
	defer providerPC.Close()
	writeSignal := func(ws *websocket.Conn, frame any) error {
		data, err := json.Marshal(frame)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return ws.Write(ctx, websocket.MessageText, data)
	}
	callerChannelOpened := make(chan struct{})
	providerChannelOpened := make(chan struct{})
	callerMessages := make(chan []byte, 64)
	callerChannel, err := callerPC.CreateDataChannel("hive-service-result", nil)
	if err != nil {
		return err
	}
	callerChannel.OnOpen(func() { close(callerChannelOpened) })
	callerChannel.OnMessage(func(msg webrtc.DataChannelMessage) { callerMessages <- append([]byte(nil), msg.Data...) })
	var providerChannel *webrtc.DataChannel
	providerPC.OnDataChannel(func(channel *webrtc.DataChannel) {
		providerChannel = channel
		channel.OnOpen(func() { close(providerChannelOpened) })
	})
	offer, err := callerPC.CreateOffer(nil)
	if err != nil {
		return err
	}
	if err := callerPC.SetLocalDescription(offer); err != nil {
		return err
	}
	if err := waitPrivateServiceICEGathering(callerCtx, callerPC); err != nil {
		return err
	}
	offerJSON, _ := json.Marshal(callerPC.LocalDescription())
	if err := writeSignal(callerWS, map[string]any{"type": "p2p_signal", "kind": "offer", "data": string(offerJSON)}); err != nil {
		return err
	}
	var answerReceived bool
	for !answerReceived {
		select {
		case event := <-signals:
			if event.err != nil {
				return fmt.Errorf("P2P signaling %s: %w", event.side, event.err)
			}
			switch event.frame["type"] {
			case "p2p_ready":
			case "p2p_committed":
				return fmt.Errorf("received P2P commit before answer negotiation completed")
			case "p2p_fallback":
				return fmt.Errorf("server requested P2P fallback: %v", event.frame)
			case "p2p_signal":
				kind, _ := event.frame["kind"].(string)
				data, _ := event.frame["data"].(string)
				if event.side == "provider" {
					if kind != "offer" {
						return fmt.Errorf("provider received unexpected Pion signal kind %q", kind)
					}
					if err := applyPrivateServicePionSignal(providerPC, kind, data); err != nil {
						return err
					}
					answer, err := providerPC.CreateAnswer(nil)
					if err != nil {
						return err
					}
					if err := providerPC.SetLocalDescription(answer); err != nil {
						return err
					}
					if err := waitPrivateServiceICEGathering(providerCtx, providerPC); err != nil {
						return err
					}
					answerJSON, _ := json.Marshal(providerPC.LocalDescription())
					if err := writeSignal(providerWS, map[string]any{"type": "p2p_signal", "kind": "answer", "data": string(answerJSON)}); err != nil {
						return err
					}
				} else {
					if kind != "answer" {
						return fmt.Errorf("caller received unexpected Pion signal kind %q", kind)
					}
					if err := applyPrivateServicePionSignal(callerPC, kind, data); err != nil {
						return err
					}
					answerReceived = true
				}
			case "p2p_config":
			default:
				return fmt.Errorf("unexpected P2P signal: %v", event.frame)
			}
		case <-callerCtx.Done():
			return fmt.Errorf("waiting for provider SDP answer: %w", callerCtx.Err())
		case <-providerCtx.Done():
			return providerCtx.Err()
		}
	}
	select {
	case <-callerChannelOpened:
	case <-callerCtx.Done():
		return fmt.Errorf("waiting for caller DataChannel open: %w", callerCtx.Err())
	}
	select {
	case <-providerChannelOpened:
	case <-providerCtx.Done():
		return fmt.Errorf("waiting for provider DataChannel open: %w", providerCtx.Err())
	}
	if err := writeSignal(callerWS, map[string]any{"type": "p2p_ready"}); err != nil {
		return err
	}
	if err := writeSignal(providerWS, map[string]any{"type": "p2p_ready"}); err != nil {
		return err
	}
	for offset := 0; offset < len(artifact); {
		end := offset + (16 << 10)
		if end > len(artifact) {
			end = len(artifact)
		}
		if err := providerChannel.Send(artifact[offset:end]); err != nil {
			return err
		}
		offset = end
	}
	if err := writeSignal(providerWS, map[string]any{"type": "p2p_complete", "bytes": len(artifact), "sha256": digest}); err != nil {
		return err
	}
	var received []byte
	committed := map[string]bool{}
	callerReported := false
	for !committed["caller"] || !committed["provider"] {
		select {
		case chunk := <-callerMessages:
			received = append(received, chunk...)
			if !callerReported && len(received) >= len(artifact) {
				if !bytes.Equal(received, artifact) {
					return fmt.Errorf("P2P receiver got %d bytes that do not match the result", len(received))
				}
				if err := writeSignal(callerWS, map[string]any{"type": "p2p_complete", "bytes": len(received), "sha256": digest}); err != nil {
					return err
				}
				callerReported = true
			}
		case event := <-signals:
			if event.err != nil {
				if committed[event.side] {
					continue
				}
				return fmt.Errorf("read P2P commit: %w", event.err)
			}
			if event.frame["type"] == "p2p_fallback" {
				return fmt.Errorf("server requested fallback during direct P2P data: %v", event.frame)
			}
			if event.frame["type"] == "p2p_committed" {
				committed[event.side] = true
			}
		case <-callerCtx.Done():
			return fmt.Errorf("waiting for transfer completion: %w", callerCtx.Err())
		case <-providerCtx.Done():
			return providerCtx.Err()
		}
	}
	if !callerReported || !bytes.Equal(received, artifact) {
		return fmt.Errorf("P2P caller result was not verified")
	}
	return nil
}

func waitPrivateServiceICEGathering(ctx context.Context, peer *webrtc.PeerConnection) error {
	if peer.ICEGatheringState() == webrtc.ICEGatheringStateComplete {
		return nil
	}
	complete := webrtc.GatheringCompletePromise(peer)
	select {
	case <-complete:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func applyPrivateServicePionSignal(peer *webrtc.PeerConnection, kind, data string) error {
	switch kind {
	case "offer", "answer":
		var description webrtc.SessionDescription
		if err := json.Unmarshal([]byte(data), &description); err != nil {
			return err
		}
		return peer.SetRemoteDescription(description)
	case "candidate":
		var candidate webrtc.ICECandidateInit
		if err := json.Unmarshal([]byte(data), &candidate); err != nil {
			return err
		}
		return peer.AddICECandidate(candidate)
	default:
		return fmt.Errorf("unsupported Pion signaling kind %q", kind)
	}
}
