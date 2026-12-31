package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

// TestPointsAuditFailureRollbacks verifies:
//   - create whose audit write fails returns 500 AND removes the in-memory
//     pending intent (no ghost pending blocking the next transfer);
//   - cancel whose audit write fails returns 500 AND rolls the intent back to
//     pending so a retry of cancel succeeds instead of returning 409.
func TestPointsAuditFailureRollbacks(t *testing.T) {
	f := newCommFixture(t, randomSuffix(t))
	suffix := randomSuffix(t)
	alice := seedCommUser(t, f, "cafa"+suffix, 300)
	bob := seedCommUser(t, f, "cafb"+suffix, 0)

	var failMu sync.Mutex
	failType := ""
	env := newTestEnv(t, f.pool, func(cfg *httpapi.Config) {
		cfg.AuthSecret = testAuthSecret
		cfg.ChatClientOrigins = []string{"https://chat.fde2e.com", "http://localhost:8090"}
		cfg.OIDC = f.env.oidc
		cfg.PointsAuditTestHook = func(_ context.Context, eventType, _ string) error {
			failMu.Lock()
			defer failMu.Unlock()
			if failType != "" && eventType == failType {
				return errors.New("injected audit failure")
			}
			return nil
		}
	})

	// Create fails audit -> 500.
	failMu.Lock()
	failType = "points.transfer.create"
	failMu.Unlock()
	res := env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 50, "idempotencyKey": "caf-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if res.status != http.StatusInternalServerError {
		t.Fatalf("create with audit failure = %d (body %s), want 500", res.status, res.body)
	}
	// No ghost pending: intents list is empty.
	list := env.doAnon(t, http.MethodGet, "/api/chat/points/intents", "", tradeAuthHeaders(alice.token))
	if items, _ := decode(t, list.body)["items"].([]any); len(items) != 0 {
		t.Errorf("ghost pending after create audit failure: %v", items)
	}
	// Retrying the same idempotency key after the hook is cleared succeeds (the
	// failed attempt's idemBy entry was removed with the intent).
	failMu.Lock()
	failType = ""
	failMu.Unlock()
	retry := env.doAnon(t, http.MethodPost, "/api/chat/points/transfers", mustJSON(t, map[string]any{
		"toAccountId": bob.id, "amountCents": 50, "idempotencyKey": "caf-" + suffix,
	}), tradeAuthHeaders(alice.token))
	if retry.status != http.StatusCreated {
		t.Fatalf("create retry = %d (body %s), want 201", retry.status, retry.body)
	}
	intentID := stringField(t, objectField(t, decode(t, retry.body), "intent"), "id")

	// Cancel fails audit -> 500 and the intent is rolled back to pending.
	failMu.Lock()
	failType = "points.transfer.cancel"
	failMu.Unlock()
	badCancel := env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/cancel", "{}", tradeAuthHeaders(alice.token))
	if badCancel.status != http.StatusInternalServerError {
		t.Fatalf("cancel with audit failure = %d (body %s), want 500", badCancel.status, badCancel.body)
	}
	// Intent is still pending (listed).
	stillPending := env.doAnon(t, http.MethodGet, "/api/chat/points/intents", "", tradeAuthHeaders(alice.token))
	if items, _ := decode(t, stillPending.body)["items"].([]any); len(items) != 1 {
		t.Errorf("intent after failed cancel audit = %v, want still pending", items)
	}
	// Retrying cancel after the hook clears succeeds (not 409).
	failMu.Lock()
	failType = ""
	failMu.Unlock()
	goodCancel := env.doAnon(t, http.MethodPost, "/api/chat/points/transfers/"+intentID+"/cancel", "{}", tradeAuthHeaders(alice.token))
	if goodCancel.status != http.StatusOK {
		t.Errorf("cancel retry = %d (body %s), want 200", goodCancel.status, goodCancel.body)
	}
}
