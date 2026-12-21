package magpie

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func fakeMagpie(t *testing.T) (*httptest.Server, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var logins, usageCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			if r.URL.Query().Get("k") == "web-key" {
				logins.Add(1)
				http.SetCookie(w, &http.Cookie{Name: "magpie", Value: "ok", Path: "/"})
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			if cookie, err := r.Cookie("magpie"); err == nil && cookie.Value == "ok" {
				w.WriteHeader(http.StatusOK)
				return
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		case r.URL.Path == "/api/caller-keys":
			cookie, err := r.Cookie("magpie")
			if err != nil || cookie.Value != "ok" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			writeJSON(w, map[string]any{
				"keys": []map[string]any{
					{"id": "key-a", "name": "a", "masked": "sk-magpie-key-…aaaaaa"},
					{"id": "key-b", "name": "b", "masked": "sk-magpie-key-…bbbbbb"},
					{"id": "key-c", "name": "c", "masked": "sk-magpie-key-…cccccc"},
				},
			})
		case r.URL.Path == "/api/usage/requests":
			cookie, err := r.Cookie("magpie")
			if err != nil || cookie.Value != "ok" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			usageCalls.Add(1)
			caller := r.URL.Query().Get("callerKey")
			writeJSON(w, map[string]any{
				"callerKeys": []map[string]any{
					{"callerKeyId": "key-a", "callerKeyName": "a", "calls": 2},
					{"callerKeyId": "key-b", "callerKeyName": "b", "calls": 99},
				},
				"period": r.URL.Query().Get("period"),
				"total":  2,
				"rows": []map[string]any{
					{"route_id": 1, "callerKeyId": caller, "model": "m", "in": 10, "out": 5},
					{"route_id": 2, "callerKeyId": "key-b", "model": "m", "in": 99, "out": 99},
				},
				"by": map[string]any{
					"callerKey": []map[string]any{
						{"id": "key-a", "calls": 2},
						{"id": "key-b", "calls": 99},
					},
					"model": []map[string]any{{"id": "m", "calls": 2}},
				},
				"series": []map[string]any{{
					"label": "today", "calls": 2,
					"by": map[string]any{
						"callerKey": map[string]any{
							"key-a": map[string]any{"calls": 2},
							"key-b": map[string]any{"calls": 99},
						},
						"model": map[string]any{"m": map[string]any{"calls": 2}},
					},
				}},
			})
		case r.URL.Path == "/v1/magpie/me":
			if r.Header.Get("Authorization") != "Bearer sk-magpie-key-0123456789-aaaaaa" {
				w.WriteHeader(http.StatusUnauthorized)
				writeJSON(w, map[string]any{"error": map[string]any{"message": "invalid api key"}})
				return
			}
			writeJSON(w, map[string]any{
				"name":    "token-api-test",
				"version": "v0.1.6972",
				"models":  []map[string]any{{"id": "auto/deepseek-v4.1-flash", "label": "DeepSeek V4.1 Flash · routing group"}},
				"limits":  []map[string]any{{"period": "total", "costLimit": 300, "costLeft": 300}},
				"usage":   map[string]any{"today": map[string]any{"calls": 0}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &logins, &usageCalls
}

func writeJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func TestUsageResolvesKeyAndScopesResponse(t *testing.T) {
	srv, logins, usageCalls := fakeMagpie(t)
	client := New(srv.URL, "web-key")
	params := url.Values{"period": {"24h"}, "limit": {"1"}, "callerKey": {"key-b"}, "evil": {"x"}}
	out, err := client.Usage(context.Background(), "sk-magpie-key-0123456789-aaaaaa", params)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if logins.Load() != 1 {
		t.Fatalf("logins = %d, want 1", logins.Load())
	}
	if usageCalls.Load() != 1 {
		t.Fatalf("usage calls = %d, want 1", usageCalls.Load())
	}
	if got := string(out["period"]); got != `"last:24h"` {
		t.Fatalf("period = %s, want last:24h (Magpie's canonical 24h id)", got)
	}
	var keys []map[string]any
	if err := json.Unmarshal(out["callerKeys"], &keys); err != nil {
		t.Fatalf("decode callerKeys: %v", err)
	}
	if len(keys) != 1 || keys[0]["callerKeyId"] != "key-a" {
		t.Fatalf("callerKeys = %v, want only key-a", keys)
	}
	var by map[string]json.RawMessage
	if err := json.Unmarshal(out["by"], &by); err != nil {
		t.Fatalf("decode by: %v", err)
	}
	var byKeys []map[string]any
	if err := json.Unmarshal(by["callerKey"], &byKeys); err != nil {
		t.Fatalf("decode by.callerKey: %v", err)
	}
	if len(byKeys) != 1 || byKeys[0]["id"] != "key-a" {
		t.Fatalf("by.callerKey = %v, want only key-a", byKeys)
	}
	if _, ok := by["model"]; !ok {
		t.Fatal("by.model was dropped")
	}
	var series []map[string]any
	if err := json.Unmarshal(out["series"], &series); err != nil {
		t.Fatalf("decode series: %v", err)
	}
	if len(series) != 1 {
		t.Fatalf("series len = %d, want 1", len(series))
	}
	seriesBy := series[0]["by"].(map[string]any)
	seriesKeys := seriesBy["callerKey"].(map[string]any)
	if _, ok := seriesKeys["key-b"]; ok {
		t.Fatalf("series by.callerKey leaked key-b: %v", seriesKeys)
	}
	if _, ok := seriesKeys["key-a"]; !ok {
		t.Fatalf("series by.callerKey missing key-a: %v", seriesKeys)
	}
	if _, ok := seriesBy["model"]; !ok {
		t.Fatal("series by.model was dropped")
	}
	var rows []map[string]any
	if err := json.Unmarshal(out["rows"], &rows); err != nil {
		t.Fatalf("decode rows: %v", err)
	}
	if len(rows) != 1 || rows[0]["callerKeyId"] != "key-a" {
		t.Fatalf("rows = %v, want only key-a", rows)
	}
	// Cache hit: second query does not log in again.
	if _, err := client.Usage(context.Background(), "sk-magpie-key-0123456789-aaaaaa", nil); err != nil {
		t.Fatalf("second Usage: %v", err)
	}
	if logins.Load() != 1 {
		t.Fatalf("logins after cached key = %d, want 1", logins.Load())
	}
}

func TestUsageRejectsUnknownKey(t *testing.T) {
	srv, _, _ := fakeMagpie(t)
	client := New(srv.URL, "web-key")
	_, err := client.Usage(context.Background(), "sk-magpie-key-unknown-zzzzzz", nil)
	if !errors.Is(err, ErrKeyNotFound) {
		t.Fatalf("err = %v, want ErrKeyNotFound", err)
	}
}

func TestUsageNotConfigured(t *testing.T) {
	client := New(DefaultBaseURL, "")
	if _, err := client.Usage(context.Background(), "x", nil); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v, want ErrNotConfigured", err)
	}
}

func TestMatchesMask(t *testing.T) {
	cases := []struct {
		masked, key string
		want        bool
	}{
		{"sk-magpie-key-…e5a63e", "sk-magpie-key-123456-e5a63e", true},
		{"sk-magpie-key-…e5a63e", "sk-magpie-key-123456-e5a63f", false},
		{"sk-...abc", "sk-xxabc", true},
		{"sk-****abc", "sk-xxabc", true},
		{"exact", "exact", true},
		{"", "anything", false},
		{"…", "anything", false},
	}
	for _, tc := range cases {
		if got := matchesMask(tc.masked, tc.key); got != tc.want {
			t.Errorf("matchesMask(%q, %q) = %v, want %v", tc.masked, tc.key, got, tc.want)
		}
	}
}

func TestMeProxiesGatewaySelfEndpoint(t *testing.T) {
	srv, _, _ := fakeMagpie(t)
	client := New(srv.URL, "web-key")
	out, err := client.Me(context.Background(), "sk-magpie-key-0123456789-aaaaaa")
	if err != nil {
		t.Fatalf("Me: %v", err)
	}
	if string(out["name"]) != `"token-api-test"` {
		t.Fatalf("name = %s", out["name"])
	}
	if _, ok := out["models"]; !ok {
		t.Fatal("Me missing models")
	}
	if _, ok := out["limits"]; !ok {
		t.Fatal("Me missing limits")
	}
	if _, err := client.Me(context.Background(), "sk-magpie-key-unknown-zzzzzz"); !errors.Is(err, ErrInvalidAPIKey) {
		t.Fatalf("invalid key err = %v, want ErrInvalidAPIKey", err)
	}
	var nilClient *Client
	if _, err := nilClient.Me(context.Background(), "x"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("nil client err = %v, want ErrNotConfigured", err)
	}
}

func TestUsageStripsCredentialsFromErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "secret upstream detail", http.StatusInternalServerError)
	}))
	defer srv.Close()
	client := New(srv.URL, "web-key")
	_, err := client.Usage(context.Background(), "sk-key", nil)
	if err == nil || strings.Contains(err.Error(), "secret upstream detail") {
		t.Fatalf("err = %v, want sanitized upstream error", err)
	}
}

func TestLoginErrorRedactsWebKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Close()
	client := New(srv.URL, "super-secret-web-key")
	_, err := client.Usage(context.Background(), "sk-key", nil)
	if err == nil {
		t.Fatal("expected error against closed server")
	}
	if strings.Contains(err.Error(), "super-secret-web-key") {
		t.Fatalf("error leaked web key: %v", err)
	}
}
