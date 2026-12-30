package httpapi_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func randomUUIDv7Style(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("uuid random: %v", err)
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", buf[0:4], buf[4:6], buf[6:8], buf[8:10], buf[10:16])
}

// resetTradeTables clears the zero-storage ledger/accounts state between tests
// (no trade_* / event_log tables exist after migration 0055).
func resetTradeTables(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	cleanup := func() {
		ctx := context.Background()
		for _, table := range []string{"points_ledger"} {
			if _, err := pool.Exec(ctx, "DELETE FROM "+table); err != nil {
				t.Errorf("reset %s: %v", table, err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)
}

func tradeAuthHeaders(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func tradeFakeKey(t *testing.T, fake *fakeMagpieAdmin, keyID string) (fakeMagpieKey, bool) {
	t.Helper()
	for _, key := range fake.snapshot() {
		if key.ID == keyID {
			return key, true
		}
	}
	return fakeMagpieKey{}, false
}

func tradeBalance(t *testing.T, pool *pgxpool.Pool, accountID string) int {
	t.Helper()
	var balance int
	if err := pool.QueryRow(context.Background(),
		`SELECT balance_cents FROM magpie_user_keys WHERE account_id = $1::uuid`, accountID).Scan(&balance); err != nil {
		t.Fatalf("read balance %s: %v", accountID, err)
	}
	return balance
}

// mustJSONNoHTMLEscape encodes v like mustJSON but without HTML escaping
func mustJSONNoHTMLEscape(t *testing.T, value any) string {
	t.Helper()
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		t.Fatalf("encode JSON: %v", err)
	}
	return strings.TrimRight(buf.String(), "\n")
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
