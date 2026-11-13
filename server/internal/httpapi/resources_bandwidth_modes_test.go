package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

// TestEndpointBandwidthModes covers the product contract at the API layer:
// fixed reserves quota (409 when exhausted), elastic consumes none, the DTO
// exposes the freshly computed effective share, and switching modes moves the
// reservation in and out of the fixed quota.
func TestEndpointBandwidthModes(t *testing.T) {
	pool := requireDatabase(t)
	resourceSettingsEnv(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	username := "m" + suffix
	password := "endpoint bandwidth modes password"
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	loginOK(t, env, username, password)

	// 20000 total, 2000 TURN -> 18000 for fixed; elastic shares the remainder.
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET bandwidth_kbps = 20000, turn_bandwidth_kbps = 2000 WHERE id = $1::uuid`, accountID); err != nil {
		t.Fatalf("set account pool: %v", err)
	}

	create := func(label, body string) httpResult {
		return env.do(t, http.MethodPost, "/api/endpoints", body, nil)
	}
	fixed := create("fixed-"+suffix, fmt.Sprintf(
		`{"mode":"proxy","label":%q,"targetUrl":"https://example.com","bandwidthMode":"fixed","bandwidthKbps":4000}`,
		"fixed-"+suffix))
	if fixed.status != http.StatusCreated {
		t.Fatalf("create fixed status = %d, body %s", fixed.status, fixed.body)
	}
	if ep := decode(t, fixed.body)["endpoint"].(map[string]any); ep["bandwidthMode"] != "fixed" ||
		ep["effectiveBandwidthKbps"] != float64(4000) || ep["bandwidthKbps"] != float64(4000) {
		t.Fatalf("fixed endpoint = %v", ep)
	}

	// Elastic: no fixed value, weight 1 -> shares 14000 with weight 3 peer.
	el1 := create("el1-"+suffix, fmt.Sprintf(
		`{"mode":"proxy","label":%q,"targetUrl":"https://example.com","bandwidthMode":"elastic","bandwidthWeight":1}`,
		"el1-"+suffix))
	if el1.status != http.StatusCreated {
		t.Fatalf("create elastic status = %d, body %s", el1.status, el1.body)
	}
	el1Body := decode(t, el1.body)["endpoint"].(map[string]any)
	if el1Body["bandwidthMode"] != "elastic" || el1Body["bandwidthKbps"] != float64(0) ||
		el1Body["effectiveBandwidthKbps"] != float64(14000) {
		t.Fatalf("first elastic endpoint = %v (want the whole shared pool)", el1Body)
	}
	el3 := create("el3-"+suffix, fmt.Sprintf(
		`{"mode":"proxy","label":%q,"targetUrl":"https://example.com","bandwidthMode":"elastic","bandwidthWeight":3}`,
		"el3-"+suffix))
	if el3.status != http.StatusCreated {
		t.Fatalf("create elastic-3 status = %d, body %s", el3.status, el3.body)
	}
	el3Body := decode(t, el3.body)["endpoint"].(map[string]any)
	if el3Body["effectiveBandwidthKbps"] != float64(10500) {
		t.Fatalf("elastic weight 3 effective = %v, want 10500", el3Body["effectiveBandwidthKbps"])
	}

	// The list recomputes shares after the second elastic joined: 3500/10500.
	list := env.do(t, http.MethodGet, "/api/endpoints?pageSize=50", "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("list status = %d, body %s", list.status, list.body)
	}
	shares := map[string]float64{}
	for _, item := range decode(t, list.body)["items"].([]any) {
		row := item.(map[string]any)
		shares[row["label"].(string)] = row["effectiveBandwidthKbps"].(float64)
	}
	if shares["el1-"+suffix] != 3500 || shares["el3-"+suffix] != 10500 {
		t.Errorf("list shares = %v, want el1 3500 / el3 10500", shares)
	}

	// Elastic consumed no quota: fixed allocation still 4000, pool 14000.
	bandwidth := decode(t, env.do(t, http.MethodGet, "/api/endpoints/bandwidth", "", nil).body)
	if bandwidth["fixedKbps"] != float64(4000) || bandwidth["allocatedKbps"] != float64(4000) ||
		bandwidth["elasticPoolKbps"] != float64(14000) || bandwidth["elasticWeightTotal"] != float64(4) ||
		bandwidth["availableKbps"] != float64(14000) {
		t.Fatalf("bandwidth snapshot = %v", bandwidth)
	}

	// 14000 fixed + 2000 TURN fits exactly; 4001 more is a 409.
	if res := create("fit-"+suffix, fmt.Sprintf(
		`{"mode":"proxy","label":%q,"targetUrl":"https://example.com","bandwidthKbps":14000}`, "fit-"+suffix)); res.status != http.StatusCreated {
		t.Fatalf("create 14000 fixed status = %d, body %s", res.status, res.body)
	}
	over := create("over-"+suffix, fmt.Sprintf(
		`{"mode":"proxy","label":%q,"targetUrl":"https://example.com","bandwidthKbps":4001}`, "over-"+suffix))
	if over.status != http.StatusConflict {
		t.Fatalf("over fixed status = %d, want 409 (body %s)", over.status, over.body)
	}
	if code := decode(t, over.body)["code"]; code != "E_BANDWIDTH_EXHAUSTED" {
		t.Errorf("over fixed code = %v", code)
	}

	// Elastic is never blocked by an exhausted fixed pool.
	if res := create("el-over-"+suffix, fmt.Sprintf(
		`{"mode":"proxy","label":%q,"targetUrl":"https://example.com","bandwidthMode":"elastic","bandwidthWeight":100}`,
		"el-over-"+suffix)); res.status != http.StatusCreated {
		t.Fatalf("elastic while fixed pool exhausted status = %d, body %s", res.status, res.body)
	}

	// Invalid combinations are validation errors, not quota errors.
	if res := create("bad-el-"+suffix, fmt.Sprintf(
		`{"mode":"proxy","label":%q,"targetUrl":"https://example.com","bandwidthMode":"elastic","bandwidthKbps":1000}`,
		"bad-el-"+suffix)); res.status != http.StatusBadRequest {
		t.Errorf("elastic with bandwidthKbps status = %d, want 400 (body %s)", res.status, res.body)
	}
	if res := create("bad-w-"+suffix, fmt.Sprintf(
		`{"mode":"proxy","label":%q,"targetUrl":"https://example.com","bandwidthKbps":1000,"bandwidthWeight":3}`,
		"bad-w-"+suffix)); res.status != http.StatusBadRequest {
		t.Errorf("fixed with weight status = %d, want 400 (body %s)", res.status, res.body)
	}

	// Switching the 4000 fixed endpoint to elastic releases the reservation.
	fixedID := decode(t, fixed.body)["endpoint"].(map[string]any)["id"].(string)
	patch := env.do(t, http.MethodPatch, "/api/endpoints/"+fixedID, `{"bandwidthMode":"elastic","bandwidthWeight":1}`, nil)
	if patch.status != http.StatusOK {
		t.Fatalf("switch to elastic status = %d, body %s", patch.status, patch.body)
	}
	patched := decode(t, patch.body)["endpoint"].(map[string]any)
	if patched["bandwidthMode"] != "elastic" || patched["bandwidthKbps"] != float64(0) {
		t.Fatalf("patched endpoint = %v", patched)
	}
	after := decode(t, env.do(t, http.MethodGet, "/api/endpoints/bandwidth", "", nil).body)
	if after["fixedKbps"] != float64(14000) || after["elasticWeightTotal"] != float64(105) {
		t.Fatalf("bandwidth after switch = %v (want fixed 14000 / weight 105)", after)
	}
	// Switching back to fixed re-checks capacity: 4000 fits (14000+4000+2000=20000).
	back := env.do(t, http.MethodPatch, "/api/endpoints/"+fixedID, `{"bandwidthMode":"fixed","bandwidthKbps":4000}`, nil)
	if back.status != http.StatusOK {
		t.Fatalf("switch back to fixed status = %d, body %s", back.status, back.body)
	}
	backBody := decode(t, back.body)["endpoint"].(map[string]any)
	if backBody["bandwidthMode"] != "fixed" || backBody["effectiveBandwidthKbps"] != float64(4000) {
		t.Fatalf("back endpoint = %v", backBody)
	}
	if res := env.do(t, http.MethodPatch, "/api/endpoints/"+fixedID, `{"bandwidthMode":"fixed","bandwidthKbps":9000}`, nil); res.status != http.StatusConflict {
		t.Errorf("elastic->fixed over capacity status = %d, want 409 (body %s)", res.status, res.body)
	}

	// Options advertise the mode contract and the live pool snapshot.
	options := decode(t, env.do(t, http.MethodGet, "/api/endpoints/options", "", nil).body)
	modes, _ := options["bandwidthModes"].([]any)
	if len(modes) != 2 || modes[0] != "fixed" || options["defaultBandwidthWeight"] != float64(1) ||
		options["maxBandwidthWeight"] != float64(100) || options["fixedAllocatedKbps"] != float64(18000) {
		t.Errorf("options bandwidth contract = %v", options)
	}
}
