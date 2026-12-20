package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

func TestServiceHubBoundsConcurrentTransferReservations(t *testing.T) {
	hub := newServiceHub()
	const account = "account-a"
	for i := 0; i < serviceMaxActiveTransfersPerAccount; i++ {
		if !hub.reserveTransfer(fmt.Sprintf("transfer-%d", i), account) {
			t.Fatalf("reservation %d rejected below per-account limit", i)
		}
	}
	if hub.reserveTransfer("over-limit", account) {
		t.Fatal("reservation exceeded per-account transfer limit")
	}
	if !hub.reserveTransfer("transfer-0", account) {
		t.Fatal("second peer reservation for an active transfer should share its quota slot")
	}
	if hub.reserveTransfer("transfer-0", "account-b") {
		t.Fatal("transfer reservation was reused by a different account")
	}
	hub.releaseTransfer("transfer-0", account)
	if hub.reserveTransfer("still-active", account) {
		t.Fatal("releasing one peer incorrectly freed a transfer quota slot")
	}
	hub.releaseTransfer("transfer-0", account)
	if !hub.reserveTransfer("after-release", account) {
		t.Fatal("released transfer quota slot was not made available")
	}
	for i := 1; i < serviceMaxActiveTransfersPerAccount; i++ {
		hub.releaseTransfer(fmt.Sprintf("transfer-%d", i), account)
	}
	hub.releaseTransfer("after-release", account)
	if hub.activeTransfers != 0 || hub.activeByAccount[account] != 0 || len(hub.transferReservations) != 0 {
		t.Fatalf("released transfer reservations remain active: total=%d account=%d reservations=%d", hub.activeTransfers, hub.activeByAccount[account], len(hub.transferReservations))
	}
}

func TestServiceProviderLeaseTokenMapHasALimitAndReleasesTerminalJobs(t *testing.T) {
	provider := &serviceProviderConn{device: "provider-a"}
	for i := 0; i < serviceMaxProviderLeases; i++ {
		jobID := fmt.Sprintf("job-%02d", i)
		if !provider.hasLeaseCapacity() {
			t.Fatalf("lease map reported full before token %d", i)
		}
		provider.setLeaseToken(jobID, "opaque-token")
	}
	if provider.hasLeaseCapacity() || len(provider.leaseTokens) != serviceMaxProviderLeases {
		t.Fatalf("lease map exceeded its bound: capacity=%v entries=%d", provider.hasLeaseCapacity(), len(provider.leaseTokens))
	}
	provider.clearLeaseToken("job-00")
	if !provider.hasLeaseCapacity() || provider.leaseToken("job-00") != "" {
		t.Fatal("terminal-job lease cleanup did not free the bounded slot")
	}
}

func TestServiceCustodyKeyDerivationHonorsFallbackOrder(t *testing.T) {
	authSecret := strings.Repeat("s", 40)
	active := strings.Repeat("n", 40)
	previous := strings.Repeat("p", 40)
	keys, err := deriveServiceSigningCustodyKeys(Config{AuthSecret: authSecret, ServiceSigningCustodyKey: active, ServiceSigningCustodyPreviousKeys: []string{previous}})
	if err != nil {
		t.Fatalf("derive keys: %v", err)
	}
	if len(keys) != 3 {
		t.Fatalf("derived %d keys, want active+previous+auth fallback", len(keys))
	}
	activeKey, _ := endpointcrypto.DeriveKey(active)
	previousKey, _ := endpointcrypto.DeriveKey(previous)
	authKey, _ := endpointcrypto.DeriveKey(authSecret)
	if !bytes.Equal(keys[0], activeKey) || !bytes.Equal(keys[1], previousKey) || !bytes.Equal(keys[2], authKey) {
		t.Fatal("custody key order must be active, previous keys, then AUTH_SECRET fallback")
	}
	if _, err := deriveServiceSigningCustodyKeys(Config{}); err == nil {
		t.Fatal("empty custody configuration did not fail closed")
	}
	if _, err := deriveServiceSigningCustodyKeys(Config{AuthSecret: authSecret, ServiceSigningCustodyPreviousKeys: []string{previous}}); err == nil {
		t.Fatal("previous custody keys without an active key did not fail closed")
	}
	duplicate, err := deriveServiceSigningCustodyKeys(Config{AuthSecret: authSecret, ServiceSigningCustodyKey: active, ServiceSigningCustodyPreviousKeys: []string{active, authSecret}})
	if err != nil {
		t.Fatalf("dedupe custody keys: %v", err)
	}
	if len(duplicate) != 2 {
		t.Fatalf("duplicate secrets produced %d keys, want 2", len(duplicate))
	}
}

func TestServiceP2PReadyTrackerArmsWindowOnce(t *testing.T) {
	tracker := &serviceP2PReadyTracker{}
	if tracker.markReady("caller") {
		t.Fatal("single peer armed the P2P duration window")
	}
	if tracker.markReady("caller") {
		t.Fatal("duplicate caller ready armed the P2P duration window")
	}
	if !tracker.markReady("provider") {
		t.Fatal("first provider ready did not arm the P2P duration window")
	}
	for _, side := range []string{"caller", "provider", "caller", "provider"} {
		if tracker.markReady(side) {
			t.Fatalf("repeated %s ready reset the P2P duration window", side)
		}
	}
}

func TestServiceP2PFallbackReasonsAreExplicitlyBounded(t *testing.T) {
	for _, reason := range []string{"peer_timeout", "p2p_timeout", "signaling_disconnected", "invalid_signal", "unsupported_signal"} {
		if !isServiceP2PFallbackReason(reason) {
			t.Errorf("recoverable P2P fallback reason %q was rejected", reason)
		}
	}
	for _, reason := range []string{"", "integrity_mismatch", "unavailable", "invalid_frame", "connection_lost"} {
		if isServiceP2PFallbackReason(reason) {
			t.Errorf("non-recoverable transfer failure %q was accepted as P2P fallback", reason)
		}
	}
}

func TestServiceWebSocketRelayLimits(t *testing.T) {
	if validServiceWSChunk(0, 0, 0) || validServiceWSChunk(1, 0, 4) || validServiceWSChunk(5, 0, 4) {
		t.Fatal("relay accepted an empty, undersized non-final, or oversized chunk")
	}
	if !validServiceWSChunk(4, 0, 4) || !validServiceWSChunk(serviceWSMinChunk, 0, serviceWSMinChunk+1) {
		t.Fatal("relay rejected a final short chunk or a full-sized chunk")
	}

	ctx, cancel := serviceTransferContext(context.Background(), 20*time.Millisecond)
	defer cancel()
	<-ctx.Done()
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("transfer max-duration context error = %v", ctx.Err())
	}

	accepted := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accepted <- conn
		<-r.Context().Done()
	}))
	defer server.Close()

	clientConn, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial idle relay test websocket: %v", err)
	}
	defer clientConn.CloseNow()
	serverConn := <-accepted
	defer serverConn.CloseNow()
	started := time.Now()
	_, _, err = readServiceTransferFrame(context.Background(), serverConn, 20*time.Millisecond)
	if err == nil || time.Since(started) > time.Second {
		t.Fatalf("idle relay read error=%v duration=%s, want a bounded idle timeout", err, time.Since(started))
	}
}

func TestServiceHubPublishesCancellationToProvider(t *testing.T) {
	connected := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept provider WebSocket: %v", err)
			return
		}
		connected <- conn
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial provider WebSocket: %v", err)
	}
	defer conn.CloseNow()
	serverConn := <-connected
	defer serverConn.CloseNow()
	hub := newServiceHub()
	hub.addProvider(&serviceProviderConn{device: "provider-1", conn: serverConn})
	hub.publish("provider-1", serviceEvent{Type: "cancel", JobID: "job-1"})
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read cancellation event: %v", err)
	}
	var event serviceEvent
	if err := json.Unmarshal(data, &event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "cancel" || event.JobID != "job-1" {
		t.Fatalf("cancel event = %+v", event)
	}
}

func TestServiceTransferVerifierEnforcesLengthAndDigest(t *testing.T) {
	data := []byte("signed artifact")
	sum := sha256.Sum256(data)
	verifier := newServiceTransferVerifier(int64(len(data)), hex.EncodeToString(sum[:]))
	if err := verifier.Write(data[:5]); err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	if verifier.Complete() {
		t.Fatal("partial transfer verified")
	}
	if err := verifier.Write(data[5:]); err != nil {
		t.Fatalf("second chunk: %v", err)
	}
	if !verifier.Complete() {
		t.Fatal("complete transfer did not verify")
	}
	if err := verifier.Write([]byte("x")); err == nil {
		t.Fatal("oversized transfer accepted")
	}

	wrongHash := newServiceTransferVerifier(int64(len(data)), "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err := wrongHash.Write(data); err != nil {
		t.Fatalf("wrong hash payload write: %v", err)
	}
	if wrongHash.Complete() {
		t.Fatal("wrong digest verified")
	}
}

func TestServiceTransferEmptyArtifactHash(t *testing.T) {
	verifier := newServiceTransferVerifier(0, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
	if !verifier.Complete() {
		t.Fatal("valid empty transfer did not verify")
	}
}

func TestServiceJobArgumentsAreBoundAndEncryptedAtRest(t *testing.T) {
	key, err := endpointcrypto.DeriveKey(strings.Repeat("x", endpointcrypto.MinSecretLength))
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--profile", "release; echo never interpreted", "one two"}
	plain, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := sealServiceArgs(key, "job-1", "service-1", plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ciphertext, []byte("release")) || bytes.Contains(ciphertext, []byte("never interpreted")) {
		t.Fatal("service arguments appear in ciphertext")
	}
	opened, err := endpointcrypto.Decrypt(key, ciphertext, serviceJobArgsAAD("job-1", "service-1"))
	if err != nil {
		t.Fatalf("decrypt encrypted args: %v", err)
	}
	var got []string
	if err := json.Unmarshal(opened, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(args) || got[1] != args[1] || got[2] != args[2] {
		t.Fatalf("args roundtrip = %#v, want %#v", got, args)
	}
	if _, err := endpointcrypto.Decrypt(key, ciphertext, serviceJobArgsAAD("job-2", "service-1")); err == nil {
		t.Fatal("service args ciphertext replayed to another job")
	}
}

func TestServiceHubIsolatesTransportsAndPublishesLeaseBeforeReady(t *testing.T) {
	hub := newServiceHub()
	const transferID = "transfer-isolated"
	const leaseHash = "lease-hash-value"

	// Caller connects on ws first and waits on pair.ready.
	wsPair, wsReady, err := hub.joinTransfer(transferID, "ws", "caller", nil, "job-1", "svc-1", "", "caller-1", "provider-1")
	if err != nil || wsReady {
		t.Fatalf("caller ws join ready=%v err=%v", wsReady, err)
	}
	// A delayed provider connecting on p2p must NOT pair with the ws caller.
	p2pPair, p2pReady, err := hub.joinTransfer(transferID, "p2p", "provider", nil, "job-1", "svc-1", leaseHash, "caller-1", "provider-1")
	if err != nil || p2pReady {
		t.Fatalf("provider p2p join ready=%v err=%v", p2pReady, err)
	}
	if p2pPair == wsPair {
		t.Fatal("p2p peer was paired into an active ws transfer pair")
	}
	select {
	case <-wsPair.ready:
		t.Fatal("ws pair became ready from a p2p peer")
	default:
	}

	observedLease := make(chan string, 1)
	go func() {
		<-wsPair.ready
		wsPair.mu.Lock()
		observedLease <- wsPair.leaseTokenHash
		wsPair.mu.Unlock()
	}()

	// Provider connects on ws with lease hash; caller waking on pair.ready must see it immediately.
	joinedPair, ready, err := hub.joinTransfer(transferID, "ws", "provider", nil, "job-1", "svc-1", leaseHash, "caller-1", "provider-1")
	if err != nil || !ready || joinedPair != wsPair {
		t.Fatalf("provider ws join pairSame=%v ready=%v err=%v", joinedPair == wsPair, ready, err)
	}
	select {
	case got := <-observedLease:
		if got != leaseHash {
			t.Fatalf("caller observed leaseTokenHash = %q after pair.ready, want %q", got, leaseHash)
		}
	case <-time.After(time.Second):
		t.Fatal("caller did not wake from pair.ready")
	}

	hub.leaveTransfer(wsPair)
	hub.leaveTransfer(p2pPair)
	if hub.hasActiveTransfer(transferID) {
		t.Fatal("released transfer pairs remained active in hub")
	}
}
