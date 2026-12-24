package magpie

import (
	"bytes"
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
				"total":  3,
				"rows": []map[string]any{
					{
						"route_id": 1, "callerKeyId": caller,
						"req": "deepseek-v4.1-flash", "req_name": "DeepSeek-V4.1-Flash (SG)",
						"served": "deepseek-v4.1-flash-eco-1214", "model": "deepseek-v4.1-flash-eco-1214",
						"model_name": "DeepSeek-V4.1-Flash-eco Actual (SG)",
						"wire":       "deepseek-v4.1-flash-eco-1214", "routed": "deepseek-v4.1-flash-eco-1214",
						"swapped": "deepseek-v4.1-flash-eco-1214",
						"t":       "2026-12-21T01:10:00Z", "provider": "a6api", "agent": "zcode",
						"in": 10, "out": 5, "ms": 1200, "ttft_ms": 220, "first_text_ms": 250,
						"status": 200, "reasoning": 2, "reasoning_hidden": false, "canceled": false,
					},
					{
						"route_id": 2, "callerKeyId": caller,
						"req": "deepseek-v4.1-flash", "req_name": "DeepSeek-V4.1-Flash (SG)",
						"served": "deepseek-v4.1-flash-eco-1214", "model": "deepseek-v4.1-flash-eco-1214",
						"model_name": "DeepSeek-V4.1-Flash-eco Actual (SG)",
						"t":          "2026-12-21T01:09:00Z", "provider": "a6api", "agent": "zcode",
						"in": 20, "out": 8, "ms": 1800, "ttft_ms": 320, "status": 200,
					},
					{
						"route_id": 3, "callerKeyId": caller,
						"req": "free", "req_name": "Hy4 Flash Free (REQ)",
						"served": "hy4-flash-free", "model": "hy4flash-free",
						"model_name": "Hy4 flash (FREE)",
						"t":          "2026-12-21T01:08:00Z", "provider": "hy4", "agent": "dive",
						"in": 30, "out": 12, "ms": 900, "ttft_ms": 120, "status": 200,
					},
					{
						"route_id": 4, "callerKeyId": "key-b",
						"req": "free", "served": "hy4-flash-free", "model": "hy4-flash-free",
						"in": 99, "out": 99,
					},
					// No req / req_name: must not fall back to the actual model.
					{
						"route_id": 5, "callerKeyId": caller,
						"req": "", "req_name": "",
						"served": "deepseek-v4.1-flash-eco-1214", "model": "deepseek-v4.1-flash-eco-1214",
						"model_name": "DeepSeek-V4.1-Flash-eco Actual (SG)",
						"t":          "2026-12-21T01:07:00Z", "in": 1, "out": 1, "ms": 100, "status": 200,
					},
				},
				"by": map[string]any{
					"callerKey": []map[string]any{
						{"id": "key-a", "calls": 4},
						{"id": "key-b", "calls": 99},
					},
					"provider": []map[string]any{
						{"id": "a6api", "name": "A6API", "calls": 2},
						{"id": "hy4", "name": "Hy4", "calls": 1},
					},
					"model": []map[string]any{
						{
							"id": "deepseek-v4.1-flash-eco-1214", "name": "DeepSeek-V4.1-Flash-eco Actual (SG)",
							"calls": 2, "errors": 1, "retried": 1, "canceled": 0,
							"input": 30, "output": 13, "cache_read": 4, "cache_write": 2,
							"reasoning": 2, "cost": 0.01, "unpriced": 0, "timed": 2,
							"ttft_ms": 270, "decode_ms": 2000, "decode_out": 13, "decode_n": 2,
							"up_bytes": 100, "down_bytes": 200, "up_calls": 2,
							"up_measured": 2, "up_system": 1, "up_tools": 1,
							"rates": map[string]any{"2xx": 2, "429": 0},
							"tps":   6.5,
						},
						{
							"id": "hy4-flash-free", "name": "Hy4 flash (FREE)",
							"calls": 1, "errors": 0, "retried": 0, "canceled": 0,
							"input": 30, "output": 12, "cache_read": 0, "cache_write": 0,
							"reasoning": 0, "cost": 0, "unpriced": 0, "timed": 1,
							"ttft_ms": 120, "decode_ms": 1000, "decode_out": 12, "decode_n": 1,
							"up_bytes": 50, "down_bytes": 80, "up_calls": 1,
							"up_measured": 1, "up_system": 0, "up_tools": 0,
							"rates": map[string]any{"2xx": 1, "429": 0},
							"tps":   12.0,
						},
						{
							// Row served spelling differs from row model spelling;
							// both spellings must resolve to the same requested model.
							"id": "hy4flash-free", "name": "Hy4 flash (FREE)",
							"calls": 1, "errors": 0, "retried": 0, "canceled": 0,
							"input": 10, "output": 4, "cache_read": 0, "cache_write": 0,
							"reasoning": 0, "cost": 0, "unpriced": 0, "timed": 1,
							"ttft_ms": 120, "decode_ms": 1000, "decode_out": 12, "decode_n": 1,
							"up_bytes": 20, "down_bytes": 30, "up_calls": 1,
							"up_measured": 1, "up_system": 0, "up_tools": 0,
							"rates": map[string]any{"2xx": 1, "429": 0},
							"tps":   12.0,
						},
						// Zero-call unmapped entry: dropped.
						{"id": "orphan-zero-model", "name": "Orphan Zero", "calls": 0},
						// Unmapped entry with data: sanitized unknown bucket.
						{"id": "mystery-real-model", "name": "Mystery Real Model", "calls": 1, "input": 5, "output": 3},
					},
					"modelAt": []map[string]any{
						{"id": "a6api/deepseek-v4.1-flash-eco-1214", "name": "DeepSeek-V4.1-Flash-eco Actual (SG) · A6API", "calls": 2, "input": 30, "output": 13, "tokens": 43, "cost": 0.01},
						{"id": "hy4/hy4-flash-free", "name": "Hy4 flash (FREE) · Hy4", "calls": 1, "input": 30, "output": 12, "tokens": 42, "cost": 0},
						{"id": "hy4/hy4flash-free", "name": "Hy4 flash (FREE) · Hy4", "calls": 1, "input": 0, "output": 0, "tokens": 0, "cost": 0},
						{"id": "cleanup/secret-served", "name": "Secret Served · Cleanup", "calls": 1, "input": 7, "output": 7},
					},
				},
				"series": []map[string]any{{
					"label": "today", "calls": 2,
					"by": map[string]any{
						"callerKey": map[string]any{
							"key-a": map[string]any{"calls": 2},
							"key-b": map[string]any{"calls": 99},
						},
						"provider": map[string]any{"a6api": map[string]any{"calls": 2}},
						"model": map[string]any{
							"deepseek-v4.1-flash-eco-1214": map[string]any{
								"calls": 2, "tokens": 43, "cost": 0.01, "timed": 2,
								"ttft_ms": 500, "decode_ms": 2000, "decode_out": 40,
								"up_bytes": 100, "down_bytes": 200, "tps": 6.5,
							},
							"hy4-flash-free": map[string]any{"calls": 1, "tokens": 42, "cost": 0, "tps": 12.0, "decode_out": 12, "decode_ms": 1000},
							"hy4flash-free":  map[string]any{"calls": 1, "tokens": 0, "cost": 0, "decode_out": 12, "decode_ms": 1000, "tps": 12.0},
							"ghost-model":    map[string]any{"calls": 0},
							"mystery-model":  map[string]any{"calls": 1, "tokens": 5},
						},
						"modelAt": map[string]any{
							"a6api/deepseek-v4.1-flash-eco-1214": map[string]any{"calls": 2, "tokens": 43, "cost": 0.01},
							"hy4/hy4-flash-free":                 map[string]any{"calls": 1, "tokens": 42, "cost": 0},
							"hy4/hy4flash-free":                  map[string]any{"calls": 1, "tokens": 0, "cost": 0},
							"mystery/ghost-model":                map[string]any{"calls": 1, "tokens": 5},
						},
					},
				}},
				"speeds": []map[string]any{
					{"model": "deepseek-v4.1-flash-eco-1214", "name": "DeepSeek-V4.1-Flash-eco Actual (SG)", "requests": 2, "tps": 30, "tps_n": 2, "ttft_ms": 300, "ms": 1500},
					{"model": "hy4-flash-free", "name": "Hy4 flash (FREE)", "requests": 1, "tps": 40, "tps_n": 1, "ttft_ms": 100, "ms": 800},
					{"model": "hy4flash-free", "name": "Hy4 flash (FREE)", "requests": 1, "tps": 50, "tps_n": 1, "ttft_ms": 200, "ms": 900},
					{"model": "zero-speed-model", "name": "Zero Speed", "requests": 0, "tps": 0, "tps_n": 0},
					{"model": "stray-speed-model", "name": "Stray Speed", "requests": 1, "tps": 10, "tps_n": 1, "ttft_ms": 50, "ms": 60},
				},
				"provider_speeds": []map[string]any{
					{"model": "deepseek-v4.1-flash-eco-1214", "name": "DeepSeek-V4.1-Flash-eco Actual (SG)", "provider": "a6api", "provider_name": "A6API", "icon": "a6", "requests": 2, "tries": 3, "failed": 1, "swapped": 0, "tps": 30, "tps_n": 2, "ttft_ms": 300, "ms": 1500, "asked": "deepseek-v4.1-flash-eco-1214"},
					{"model": "hy4-flash-free", "name": "Hy4 flash (FREE)", "provider": "hy4", "provider_name": "Hy4", "icon": "hy4", "requests": 1, "tries": 1, "failed": 0, "swapped": 1, "tps": 40, "tps_n": 1, "ttft_ms": 100, "ms": 800, "asked": "hy4-flash-free"},
					{"model": "hy4flash-free", "name": "Hy4 flash (FREE)", "provider": "hy4", "provider_name": "Hy4", "icon": "hy4", "requests": 1, "tries": 1, "failed": 0, "swapped": 0, "tps": 50, "tps_n": 1, "ttft_ms": 200, "ms": 900},
					{"model": "secret-zero-provider-model", "name": "Secret Zero", "provider": "orphan", "provider_name": "Orphan", "icon": "o", "requests": 0, "tries": 0, "failed": 0, "swapped": 0},
					{"model": "secret-provider-model", "name": "Secret Provider Model", "provider": "dark", "provider_name": "Dark", "icon": "d", "requests": 1, "tries": 1, "failed": 0, "swapped": 0, "tps": 10, "tps_n": 1, "ttft_ms": 10, "ms": 20, "asked": "secret-provider-model"},
				},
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
	if len(rows) != 4 || rows[0]["callerKeyId"] != "key-a" {
		t.Fatalf("rows = %v, want 4 key-a rows", rows)
	}
	// Cache hit: second query does not log in again.
	if _, err := client.Usage(context.Background(), "sk-magpie-key-0123456789-aaaaaa", nil); err != nil {
		t.Fatalf("second Usage: %v", err)
	}
	if logins.Load() != 1 {
		t.Fatalf("logins after cached key = %d, want 1", logins.Load())
	}
}

func TestUsageTransformsModelsToRequested(t *testing.T) {
	srv, _, _ := fakeMagpie(t)
	client := New(srv.URL, "web-key")
	out, err := client.Usage(context.Background(), "sk-magpie-key-0123456789-aaaaaa", nil)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	var raw bytes.Buffer
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	raw.Write(encoded)
	payload := raw.String()
	for _, leaked := range []string{
		"deepseek-v4.1-flash-eco-1214", "hy4-flash-free", "hy4flash-free",
		"Hy4 flash (FREE)", "DeepSeek-V4.1-Flash-eco Actual (SG)",
		"orphan-zero-model", "mystery-real-model", "Mystery Real Model",
		"cleanup/secret-served", "Secret Served", "ghost-model", "mystery-model",
		"zero-speed-model", "stray-speed-model", "Zero Speed", "Stray Speed",
		"secret-zero-provider-model", "secret-provider-model", "Secret Provider Model",
		"\"served\"", "\"wire\"", "\"routed\"",
	} {
		if strings.Contains(payload, leaked) {
			t.Fatalf("response leaked actual/served model value %q: %s", leaked, payload)
		}
	}
	// Safe requested display names must remain in the response.
	if !strings.Contains(payload, "Hy4 Flash Free (REQ)") || !strings.Contains(payload, "DeepSeek-V4.1-Flash (SG)") {
		t.Fatalf("requested display names missing: %s", payload)
	}

	// rows: requested id in model, requested display name in model_name;
	// missing req row has neither model nor model_name.
	var rows []map[string]any
	if err := json.Unmarshal(out["rows"], &rows); err != nil {
		t.Fatalf("decode rows: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("rows len = %d, want 4", len(rows))
	}
	if rows[0]["model"] != "deepseek-v4.1-flash" || rows[0]["req"] != "deepseek-v4.1-flash" || rows[0]["model_name"] != "DeepSeek-V4.1-Flash (SG)" {
		t.Fatalf("row0 model = %v model_name = %v", rows[0]["model"], rows[0]["model_name"])
	}
	if rows[0]["ms"] != float64(1200) || rows[0]["ttft_ms"] != float64(220) || rows[0]["first_text_ms"] != float64(250) {
		t.Fatalf("row0 timing fields lost: %v", rows[0])
	}
	if rows[0]["reasoning"] != float64(2) || rows[0]["reasoning_hidden"] != false || rows[0]["status"] != float64(200) {
		t.Fatalf("row0 metadata lost: %v", rows[0])
	}
	if rows[2]["model"] != "free" || rows[2]["model_name"] != "Hy4 Flash Free (REQ)" {
		t.Fatalf("row2 model = %v model_name = %v", rows[2]["model"], rows[2]["model_name"])
	}
	missing := rows[len(rows)-1]
	if _, ok := missing["model"]; ok {
		t.Fatalf("missing-req row kept model: %v", missing)
	}
	if _, ok := missing["model_name"]; ok {
		t.Fatalf("missing-req row kept model_name: %v", missing)
	}

	var by map[string]json.RawMessage
	if err := json.Unmarshal(out["by"], &by); err != nil {
		t.Fatalf("decode by: %v", err)
	}
	if string(by["provider"]) == "" || !strings.Contains(string(by["provider"]), "A6API") {
		t.Fatalf("by.provider changed: %s", by["provider"])
	}
	var byModel []map[string]any
	if err := json.Unmarshal(by["model"], &byModel); err != nil {
		t.Fatalf("decode by.model: %v", err)
	}
	modelIDs := map[string]map[string]any{}
	order := []string{}
	for _, entry := range byModel {
		id := entry["id"].(string)
		modelIDs[id] = entry
		order = append(order, id)
	}
	if len(order) != 3 {
		t.Fatalf("by.model order = %v, want 3 merged entries", order)
	}
	if order[0] != "deepseek-v4.1-flash" || order[1] != "free" || order[2] != "__unknown__" {
		t.Fatalf("by.model order = %v", order)
	}
	if modelIDs["deepseek-v4.1-flash"]["name"] != "DeepSeek-V4.1-Flash (SG)" {
		t.Fatalf("by.model name = %v", modelIDs["deepseek-v4.1-flash"]["name"])
	}
	ds := modelIDs["deepseek-v4.1-flash"]
	if ds["calls"] != float64(2) || ds["input"] != float64(30) || ds["output"] != float64(13) ||
		ds["cache_read"] != float64(4) || ds["cache_write"] != float64(2) || ds["retried"] != float64(1) ||
		ds["ttft_ms"] != float64(270) || ds["up_system"] != float64(1) || ds["up_tools"] != float64(1) {
		t.Fatalf("by.model deepseek aggregate = %v", ds)
	}
	if ds["tps"] != float64(6.5) {
		t.Fatalf("by.model tps = %v, want recomputed 13*1000/2000=6.5", ds["tps"])
	}
	rates := ds["rates"].(map[string]any)
	if rates["2xx"] != float64(2) {
		t.Fatalf("by.model rates = %v", rates)
	}
	free := modelIDs["free"]
	if free["name"] != "Hy4 Flash Free (REQ)" || free["calls"] != float64(2) ||
		free["input"] != float64(40) || free["output"] != float64(16) ||
		free["ttft_ms"] != float64(240) || free["decode_ms"] != float64(2000) ||
		free["decode_out"] != float64(24) || free["tps"] != float64(12) {
		t.Fatalf("by.model free merged aggregate = %v", free)
	}
	if free["rates"].(map[string]any)["2xx"] != float64(2) {
		t.Fatalf("by.model free rates = %v", free["rates"])
	}
	unknown := modelIDs["__unknown__"]
	if unknown["name"] != "未知模型" || unknown["calls"] != float64(1) {
		t.Fatalf("by.model unknown bucket = %v", unknown)
	}

	var byModelAt []map[string]any
	if err := json.Unmarshal(by["modelAt"], &byModelAt); err != nil {
		t.Fatalf("decode by.modelAt: %v", err)
	}
	atIDs := []string{}
	for _, entry := range byModelAt {
		atIDs = append(atIDs, entry["id"].(string))
		if strings.Contains(entry["id"].(string), "eco-1214") || strings.Contains(entry["name"].(string), "SG") {
			// Display name DeepSeek-V4.1-Flash (SG) is the requested label.
			if entry["id"] != "a6api/deepseek-v4.1-flash" {
				t.Fatalf("by.modelAt leaked id: %v", entry)
			}
		}
	}
	if len(atIDs) != 3 || atIDs[0] != "a6api/deepseek-v4.1-flash" || atIDs[1] != "hy4/free" || atIDs[2] != "cleanup/__unknown__" {
		t.Fatalf("by.modelAt ids = %v", atIDs)
	}
	if byModelAt[0]["name"] != "DeepSeek-V4.1-Flash (SG) · A6API" || byModelAt[0]["calls"] != float64(2) {
		t.Fatalf("by.modelAt first = %v", byModelAt[0])
	}
	if byModelAt[1]["name"] != "Hy4 Flash Free (REQ) · Hy4" || byModelAt[1]["calls"] != float64(2) ||
		byModelAt[1]["tokens"] != float64(42) {
		t.Fatalf("by.modelAt free merged = %v", byModelAt[1])
	}
	if byModelAt[2]["name"] != "未知模型 · Cleanup" || byModelAt[2]["calls"] != float64(1) {
		t.Fatalf("by.modelAt unknown bucket = %v", byModelAt[2])
	}

	var series []map[string]any
	if err := json.Unmarshal(out["series"], &series); err != nil {
		t.Fatalf("decode series: %v", err)
	}
	seriesBy := series[0]["by"].(map[string]any)
	if _, ok := seriesBy["provider"]; !ok {
		t.Fatalf("series by.provider missing: %v", seriesBy)
	}
	seriesModels := seriesBy["model"].(map[string]any)
	if len(seriesModels) != 3 {
		t.Fatalf("series by.model keys = %v, want 3", seriesModels)
	}
	if _, ok := seriesModels["deepseek-v4.1-flash"]; !ok {
		t.Fatalf("series by.model missing deepseek-v4.1-flash: %v", seriesModels)
	}
	sMerged := seriesModels["free"].(map[string]any)
	if sMerged["calls"] != float64(2) || sMerged["tokens"] != float64(42) || sMerged["cost"] != float64(0) {
		t.Fatalf("series free merged = %v", sMerged)
	}
	if sMerged["tps"] != float64(12) {
		t.Fatalf("series free tps = %v, want 24*1000/2000=12", sMerged["tps"])
	}
	if sMerged["decode_out"] != float64(24) || sMerged["decode_ms"] != float64(2000) {
		t.Fatalf("series free decode merged = %v", sMerged)
	}
	sUnknown := seriesModels["__unknown__"].(map[string]any)
	if sUnknown["calls"] != float64(1) || sUnknown["tokens"] != float64(5) {
		t.Fatalf("series unknown bucket = %v", sUnknown)
	}
	seriesModelAt := seriesBy["modelAt"].(map[string]any)
	if _, ok := seriesModelAt["a6api/deepseek-v4.1-flash"]; !ok {
		t.Fatalf("series modelAt missing mapped key: %v", seriesModelAt)
	}
	if _, ok := seriesModelAt["hy4/free"]; !ok {
		t.Fatalf("series modelAt missing merged provider requested key: %v", seriesModelAt)
	}
	if _, ok := seriesModelAt["mystery/__unknown__"]; !ok {
		t.Fatalf("series modelAt missing unknown bucket: %v", seriesModelAt)
	}
	seriesFreeAt := seriesModelAt["hy4/free"].(map[string]any)
	if seriesFreeAt["calls"] != float64(2) || seriesFreeAt["tokens"] != float64(42) {
		t.Fatalf("series modelAt free merged = %v", seriesFreeAt)
	}

	var speeds []map[string]any
	if err := json.Unmarshal(out["speeds"], &speeds); err != nil {
		t.Fatalf("decode speeds: %v", err)
	}
	if len(speeds) != 3 {
		t.Fatalf("speeds len = %d, want 3 (2 requested + unknown)", len(speeds))
	}
	if speeds[0]["model"] != "deepseek-v4.1-flash" || speeds[0]["name"] != "DeepSeek-V4.1-Flash (SG)" || speeds[0]["requests"] != float64(2) {
		t.Fatalf("speeds[0] = %v", speeds[0])
	}
	if speeds[1]["model"] != "free" || speeds[1]["name"] != "Hy4 Flash Free (REQ)" ||
		speeds[1]["requests"] != float64(2) || speeds[1]["tps_n"] != float64(2) ||
		speeds[1]["tps"] != float64(45) || speeds[1]["ttft_ms"] != float64(150) || speeds[1]["ms"] != float64(850) {
		t.Fatalf("speeds[1] merged = %v (want tps 45, ttft 150, ms 850)", speeds[1])
	}
	if speeds[2]["model"] != "__unknown__" || speeds[2]["name"] != "未知模型" || speeds[2]["requests"] != float64(1) {
		t.Fatalf("speeds unknown = %v", speeds[2])
	}

	var providerSpeeds []map[string]any
	if err := json.Unmarshal(out["provider_speeds"], &providerSpeeds); err != nil {
		t.Fatalf("decode provider_speeds: %v", err)
	}
	if len(providerSpeeds) != 3 {
		t.Fatalf("provider_speeds len = %d, want 3", len(providerSpeeds))
	}
	ps0 := providerSpeeds[0]
	if ps0["model"] != "deepseek-v4.1-flash" || ps0["name"] != "DeepSeek-V4.1-Flash (SG)" ||
		ps0["provider"] != "a6api" || ps0["provider_name"] != "A6API" || ps0["icon"] != "a6" ||
		ps0["requests"] != float64(2) || ps0["tries"] != float64(3) || ps0["failed"] != float64(1) ||
		ps0["swapped"] != float64(0) || ps0["asked"] != "deepseek-v4.1-flash" {
		t.Fatalf("provider_speeds[0] = %v", ps0)
	}
	ps1 := providerSpeeds[1]
	if ps1["model"] != "free" || ps1["name"] != "Hy4 Flash Free (REQ)" || ps1["provider"] != "hy4" ||
		ps1["requests"] != float64(2) || ps1["tries"] != float64(2) || ps1["failed"] != float64(0) ||
		ps1["swapped"] != float64(1) || ps1["tps"] != float64(45) || ps1["ttft_ms"] != float64(150) {
		t.Fatalf("provider_speeds[1] merged = %v", ps1)
	}
	if _, hasAsked := ps1["asked"]; hasAsked {
		// Only the first entry carried asked; it must map to requested id.
		if ps1["asked"] != "free" {
			t.Fatalf("provider_speeds[1].asked = %v", ps1["asked"])
		}
	}
	ps2 := providerSpeeds[2]
	if ps2["model"] != "__unknown__" || ps2["name"] != "未知模型" || ps2["provider"] != "dark" || ps2["requests"] != float64(1) {
		t.Fatalf("provider_speeds unknown = %v", ps2)
	}
	if _, hasAsked := ps2["asked"]; hasAsked {
		t.Fatalf("provider_speeds unknown kept asked: %v", ps2)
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

func TestGatewayUsageWithoutWebKey(t *testing.T) {
	var path, auth, period, limit, query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/magpie/usage/requests" {
			http.NotFound(w, r)
			return
		}
		path = r.URL.Path
		auth = r.Header.Get("Authorization")
		period = r.URL.Query().Get("period")
		limit = r.URL.Query().Get("limit")
		query = r.URL.RawQuery
		writeJSON(w, map[string]any{
			"period": period,
			"total":  1,
			"rows": []map[string]any{{
				"route_id": 1, "callerKeyId": "key-gw", "callerKeyName": "gw",
				"req": "deepseek-v4.1-flash", "req_name": "DeepSeek-V4.1-Flash (SG)",
				"served": "deepseek-v4.1-flash-eco-1214", "model": "deepseek-v4.1-flash-eco-1214",
				"model_name": "DeepSeek-V4.1-Flash-eco Actual (SG)", "t": "2026-12-21T01:10:00Z",
				"in": 10, "out": 5, "ms": 1200, "status": 200,
			}},
			"callerKeys": []map[string]any{{"id": "key-gw", "callerKeyId": "key-gw", "calls": 1}},
		})
	}))
	defer srv.Close()
	client := NewGatewayOnly(srv.URL)
	if !client.UsageCapable() || client.Configured() {
		t.Fatalf("gateway client capability mismatch: capable=%v configured=%v", client.UsageCapable(), client.Configured())
	}
	out, err := client.Usage(context.Background(), "sk-gateway-key-123456", url.Values{"period": {"24h"}, "limit": {"999"}, "tz": {"Asia/Shanghai"}})
	if err != nil {
		t.Fatalf("gateway Usage: %v", err)
	}
	if path != "/v1/magpie/usage/requests" || auth != "Bearer sk-gateway-key-123456" {
		t.Fatalf("request path=%q auth=%q", path, auth)
	}
	if period != "last:24h" || limit != "200" {
		t.Fatalf("period=%q limit=%q, want last:24h/200", period, limit)
	}
	if strings.Contains(query, "tz=") {
		t.Fatalf("gateway query leaked unsupported tz: %s", query)
	}
	if got := string(out["period"]); got != "\"last:24h\"" {
		t.Fatalf("period = %s", got)
	}
	encoded, _ := json.Marshal(out)
	if strings.Contains(string(encoded), "deepseek-v4.1-flash-eco-1214") || strings.Contains(string(encoded), "DeepSeek-V4.1-Flash-eco Actual (SG)") {
		t.Fatalf("gateway usage leaked served model: %s", encoded)
	}
}

func TestGatewayUsageRejectsInvalidKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]any{"error": map[string]any{"message": "invalid"}})
	}))
	defer srv.Close()
	client := NewGatewayOnly(srv.URL)
	if _, err := client.Usage(context.Background(), "sk-bad", nil); !errors.Is(err, ErrKeyNotFound) {
		t.Fatalf("err = %v, want ErrKeyNotFound", err)
	}
}
