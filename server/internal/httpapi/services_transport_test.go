package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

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
