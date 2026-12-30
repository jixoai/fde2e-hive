package httpapi_test

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// seedScopedDomainGrant inserts a direct domains capability grant with
// explicit subtree scopes (no allocation API yet — migration 0049 stores scopes
// in capability_grant_domain_scopes; org_capability_grants rejects domains:*
// because it is internal-only, so scopes only live on direct grants).
func seedScopedDomainGrant(t *testing.T, pool *pgxpool.Pool, accountID, slug string, scopes ...string) {
	t.Helper()
	ctx := context.Background()
	var grantID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, $2, 'manual') RETURNING id::text`, accountID, slug).Scan(&grantID); err != nil {
		t.Fatalf("insert scoped grant %s: %v", slug, err)
	}
	for _, scope := range scopes {
		if _, err := pool.Exec(ctx, `
			INSERT INTO capability_grant_domain_scopes (grant_id, domain_scope)
			VALUES ($1::uuid, $2)`, grantID, scope); err != nil {
			t.Fatalf("insert scope %q: %v", scope, err)
		}
	}
}

func seedDomainChannel(t *testing.T, adminEnv *testEnv, ramAccountID, endpoint, name string) string {
	t.Helper()
	created := assertStatus(t, adminEnv.do(t, http.MethodPost, "/api/domains/channels", mustJSON(t, map[string]any{
		"name": name, "ramAccountId": ramAccountID, "endpoint": endpoint, "priority": 9000,
	}), nil), http.StatusCreated)
	return stringField(t, objectField(t, created, "channel"), "id")
}

// scopedFakeDomains returns a fake AliDNS stub with a domain set that exercises
// subtree coverage and label-boundary negatives.
func scopedFakeDomains(t *testing.T) *fakeAliyunDNS {
	t.Helper()
	f := newFakeAliyunDNS(t)
	f.domains = []map[string]any{
		{"DomainName": "alpha.example.com", "DomainId": "dom-1"},
		{"DomainName": "beta.example.com", "DomainId": "dom-2"},
		{"DomainName": "deep.sub.example.com", "DomainId": "dom-3"},
		{"DomainName": "example.com", "DomainId": "dom-4"},
		{"DomainName": "x.qaq.example.com", "DomainId": "dom-5"},
		{"DomainName": "qaq.example.com", "DomainId": "dom-6"},
		{"DomainName": "evil-example.com", "DomainId": "dom-7"},
		{"DomainName": "other.com", "DomainId": "dom-8"},
	}
	f.records = []map[string]any{
		{"RecordId": "rec-1", "DomainName": "alpha.example.com", "RR": "www", "Type": "A", "Value": "1.2.3.4", "TTL": 600, "Priority": 0, "Line": "default", "Status": "ENABLE"},
		{"RecordId": "rec-evil", "DomainName": "evil-example.com", "RR": "www", "Type": "A", "Value": "5.6.7.8", "TTL": 600, "Priority": 0, "Line": "default", "Status": "ENABLE"},
	}
	return f
}

func countFailedAudit(t *testing.T, pool *pgxpool.Pool, accountID, eventType, reason string) int {
	t.Helper()
	return countRows(t, pool, `
SELECT count(*) FROM audit_events
WHERE account_id = $1::uuid AND event_type = $2 AND result = 'failed' AND meta->>'reason' = $3`,
		accountID, eventType, reason)
}

func TestDomainScopeGrantsEnforcement(t *testing.T) {
	pool := requireDatabase(t)
	fake := scopedFakeDomains(t)
	domainsEnv(t, pool)
	suffix := randomSuffix(t)

	_, adminName := smsSeed(t, pool, "dmsadm", true)
	adminEnv := domainsEnv(t, pool)
	loginOK(t, adminEnv, adminName, "sms test password 123")
	ramAccountID := domainsCreateRamAccount(t, adminEnv, "范围域名账户-"+suffix)
	channelID := seedDomainChannel(t, adminEnv, ramAccountID, fake.server.URL, "范围通道-"+suffix)
	// Cleanups run LIFO: channel first (needed before the RAM account delete),
	// then the RAM account via the admin API, then a DB-row fallback.
	t.Cleanup(func() {
		_ = adminEnv.do(t, http.MethodDelete, "/api/aliyun-ram/accounts/"+ramAccountID, "", nil)
		_, _ = pool.Exec(context.Background(), `DELETE FROM aliyun_ram_accounts WHERE name = $1`, "范围域名账户-"+suffix)
	})
	t.Cleanup(func() {
		_ = adminEnv.do(t, http.MethodDelete, "/api/domains/channels/"+channelID, "", nil)
		_, _ = pool.Exec(context.Background(), `DELETE FROM domain_channels WHERE name = $1`, "范围通道-"+suffix)
	})

	// 1) Internal account with domains:read scoped to example.com + qaq.example.com.
	readID := seedAccount(t, pool, accountSeed{Username: "dmsread" + suffix, Password: "scope read password 123", Realm: "internal"})
	seedScopedDomainGrant(t, pool, readID, "domains:read", "example.com", "qaq.example.com")
	readEnv := domainsEnv(t, pool)
	loginOK(t, readEnv, "dmsread"+suffix, "scope read password 123")

	// /api/domains filtered to matching domains; example.com itself is covered.
	list := assertStatus(t, readEnv.do(t, http.MethodGet, "/api/domains?page=1&pageSize=20", "", nil), http.StatusOK)
	if list["total"] != float64(6) || list["page"] != float64(1) || list["pageSize"] != float64(20) {
		t.Errorf("scoped domains list meta = %v", list)
	}
	names := map[string]bool{}
	for _, raw := range arrayField(t, list, "items") {
		names[raw.(map[string]any)["domainName"].(string)] = true
	}
	for _, want := range []string{"example.com", "alpha.example.com", "beta.example.com", "deep.sub.example.com", "qaq.example.com", "x.qaq.example.com"} {
		if !names[want] {
			t.Errorf("scoped domains list missing %q: %v", want, names)
		}
	}
	for _, denied := range []string{"evil-example.com", "other.com"} {
		if names[denied] {
			t.Errorf("scoped domains list leaked %q: %v", denied, names)
		}
	}
	// Pagination over the filtered set: pageSize=2, page 2 yields the next slice
	// with the same filtered total.
	page2 := assertStatus(t, readEnv.do(t, http.MethodGet, "/api/domains?page=2&pageSize=2", "", nil), http.StatusOK)
	if page2["total"] != float64(6) || page2["page"] != float64(2) || page2["pageSize"] != float64(2) {
		t.Errorf("scoped domains page 2 meta = %v", page2)
	}
	if items := arrayField(t, page2, "items"); len(items) != 2 {
		t.Errorf("scoped domains page 2 items = %d, want 2", len(items))
	}
	// Keyword forwarded to provider alongside the scoped scan.
	assertStatus(t, readEnv.do(t, http.MethodGet, "/api/domains?keyword=alpha", "", nil), http.StatusOK)
	fake.mu.Lock()
	lastCall := fake.calls[len(fake.calls)-1]
	fake.mu.Unlock()
	if lastCall["KeyWord"] != "alpha" {
		t.Errorf("scoped list did not forward KeyWord: %v", lastCall)
	}
	// Huge page regression (P1-2): (page-1)*pageSize must not overflow and panic;
	// the overflow guard returns 200 with an empty page and the filtered total.
	hugePage := assertStatus(t, readEnv.do(t, http.MethodGet, "/api/domains?page=9223372036854775807", "", nil), http.StatusOK)
	if hugePage["total"] != float64(6) || hugePage["page"] != float64(9223372036854775807) || hugePage["pageSize"] != float64(20) {
		t.Errorf("huge page meta = %v", hugePage)
	}
	if items := arrayField(t, hugePage, "items"); len(items) != 0 {
		t.Errorf("huge page items = %d, want 0", len(items))
	}

	// Multi-page scan regression (P2-4): a fake provider with >100 domains
	// forces the scoped scan to walk provider pages (pageSize 100 -> 2 pages).
	// 125 domains under example.com + 5 outside; page 2 of a scoped query must
	// see all 125 filtered items/total and forward Keyword on every page.
	largeFake := newFakeAliyunDNS(t)
	largeFake.domains = make([]map[string]any, 0, 130)
	for i := 0; i < 125; i++ {
		largeFake.domains = append(largeFake.domains, map[string]any{
			"DomainName": "d" + strconv.Itoa(i) + ".example.com", "DomainId": "big-" + strconv.Itoa(i),
		})
	}
	for i := 0; i < 5; i++ {
		largeFake.domains = append(largeFake.domains, map[string]any{
			"DomainName": "out" + strconv.Itoa(i) + ".com", "DomainId": "out-" + strconv.Itoa(i),
		})
	}
	bigChannelID := seedDomainChannel(t, adminEnv, ramAccountID, largeFake.server.URL, "大范围通道-"+suffix)
	t.Cleanup(func() {
		_ = adminEnv.do(t, http.MethodDelete, "/api/domains/channels/"+bigChannelID, "", nil)
		_, _ = pool.Exec(context.Background(), `DELETE FROM domain_channels WHERE name = $1`, "大范围通道-"+suffix)
	})
	bigPage2 := assertStatus(t, readEnv.do(t, http.MethodGet, "/api/domains?channelId="+bigChannelID+"&keyword=example&page=2&pageSize=10", "", nil), http.StatusOK)
	if bigPage2["total"] != float64(125) || bigPage2["page"] != float64(2) || bigPage2["pageSize"] != float64(10) {
		t.Errorf("multi-page scoped list meta = %v", bigPage2)
	}
	if items := arrayField(t, bigPage2, "items"); len(items) != 10 {
		t.Errorf("multi-page scoped list page 2 items = %d, want 10", len(items))
	}
	largeFake.mu.Lock()
	bigCalls := append([]map[string]string(nil), largeFake.calls...)
	largeFake.mu.Unlock()
	if len(bigCalls) != 2 {
		t.Errorf("multi-page scoped scan provider calls = %d, want 2", len(bigCalls))
	}
	for i, call := range bigCalls {
		if call["KeyWord"] != "example" || call["PageSize"] != "100" {
			t.Errorf("multi-page scoped scan call %d = %v, want KeyWord=example PageSize=100", i, call)
		}
	}

	// qaq.example.com covers x.qaq.example.com but not example.com; example.com
	// scope covers qaq.example.com (parent).
	qaqOnlyID := seedAccount(t, pool, accountSeed{Username: "dmsqaq" + suffix, Password: "scope qaq password 123", Realm: "internal"})
	seedScopedDomainGrant(t, pool, qaqOnlyID, "domains:read", "qaq.example.com")
	qaqEnv := domainsEnv(t, pool)
	loginOK(t, qaqEnv, "dmsqaq"+suffix, "scope qaq password 123")
	qaqList := assertStatus(t, qaqEnv.do(t, http.MethodGet, "/api/domains", "", nil), http.StatusOK)
	if qaqList["total"] != float64(2) {
		t.Errorf("qaq scoped list total = %v, want 2 (%v)", qaqList["total"], qaqList["items"])
	}
	for _, raw := range arrayField(t, qaqList, "items") {
		name := raw.(map[string]any)["domainName"].(string)
		if name != "qaq.example.com" && name != "x.qaq.example.com" {
			t.Errorf("qaq scoped list leaked %q", name)
		}
	}
	if res := qaqEnv.do(t, http.MethodGet, "/api/domains/example.com/records", "", nil); res.status != http.StatusForbidden {
		t.Errorf("qaq scope accessing example.com records status = %d, want 403 (body %s)", res.status, res.body)
	}

	// Scoped read account: records list allowed on covered domain, denied on
	// uncovered with failed capability.denied audit reason=domain_scope_denied.
	assertStatus(t, readEnv.do(t, http.MethodGet, "/api/domains/alpha.example.com/records", "", nil), http.StatusOK)
	denied := readEnv.do(t, http.MethodGet, "/api/domains/evil-example.com/records", "", nil)
	assertErrorCode(t, assertStatus(t, denied, http.StatusForbidden), "E_FORBIDDEN")
	if !strings.Contains(string(denied.body), "无权访问该域名的解析记录") {
		t.Errorf("scope denied body = %s", denied.body)
	}
	if n := countRows(t, pool, `
SELECT count(*) FROM audit_events
WHERE account_id = $1::uuid AND event_type = 'capability.denied' AND result = 'failed'
  AND meta->>'reason' = 'domain_scope_denied' AND meta->>'domainName' = 'evil-example.com'
  AND meta->>'capability' = 'domains:read'
  AND meta->>'domainScopeCount' = '2'
  AND meta->'domainScopes' ? 'example.com' AND meta->'domainScopes' ? 'qaq.example.com'`, readID); n != 1 {
		t.Errorf("domain_scope_denied audit (read, with bounded scope summary) = %d, want 1", n)
	}
	// No provider call for the denied records list.
	fake.mu.Lock()
	callsBefore := len(fake.calls)
	fake.mu.Unlock()
	_ = readEnv.do(t, http.MethodGet, "/api/domains/other.com/records", "", nil)
	fake.mu.Lock()
	callsAfter := len(fake.calls)
	fake.mu.Unlock()
	if callsAfter != callsBefore {
		t.Errorf("denied records list still called provider (%d -> %d calls)", callsBefore, callsAfter)
	}

	// Scoped read account on channel/RAM read management endpoints: 403 +
	// domain_scope_channel_denied audit. (Write channel endpoints are covered
	// by the scoped write account below.)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/domains/ram-accounts", ""},
		{http.MethodGet, "/api/domains/channels", ""},
		{http.MethodGet, "/api/domains/channels/" + channelID, ""},
	} {
		before := countFailedAudit(t, pool, readID, "capability.denied", "domain_scope_channel_denied")
		res := readEnv.do(t, tc.method, tc.path, tc.body, nil)
		if res.status != http.StatusForbidden {
			t.Errorf("scoped read %s %s status = %d, want 403 (body %s)", tc.method, tc.path, res.status, res.body)
		}
		if after := countFailedAudit(t, pool, readID, "capability.denied", "domain_scope_channel_denied"); after != before+1 {
			t.Errorf("scoped read %s %s channel audit = %d, want %d", tc.method, tc.path, after, before+1)
		}
	}
	// /me for the scoped read account carries domainScopes and omits it on the
	// unrestricted admin /me.
	me := assertStatus(t, readEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	meEntry := findCapabilityEntry(t, me, "domains:read")
	if meEntry == nil {
		t.Fatalf("/me missing domains:read")
	}
	scopes := capabilityDomainScopes(meEntry)
	if len(scopes) != 2 || scopes[0] != "example.com" || scopes[1] != "qaq.example.com" {
		t.Errorf("/me domains:read domainScopes = %v, want [example.com qaq.example.com]", scopes)
	}
	adminMe := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	adminEntry := findCapabilityEntry(t, adminMe, "domains:read")
	if adminEntry == nil {
		t.Fatalf("admin /me missing domains:read (admin publishes the full catalog): %v", adminMe)
	}
	if _, present := adminEntry["domainScopes"]; present {
		t.Errorf("admin /me domains:read should omit domainScopes: %v", adminEntry)
	}

	// 2) Restricted write account: write implies read with the same scopes.
	writeID := seedAccount(t, pool, accountSeed{Username: "dmswrite" + suffix, Password: "scope write password 123", Realm: "internal"})
	seedScopedDomainGrant(t, pool, writeID, "domains:write", "example.com")
	writeEnv := domainsEnv(t, pool)
	loginOK(t, writeEnv, "dmswrite"+suffix, "scope write password 123")
	// Scoped write account on channel write management endpoints: 403 +
	// domain_scope_channel_denied audit.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/domains/channels", mustJSON(t, map[string]any{"name": "x-" + suffix, "ramAccountId": ramAccountID})},
		{http.MethodPut, "/api/domains/channels/" + channelID, mustJSON(t, map[string]any{"priority": 1})},
		{http.MethodDelete, "/api/domains/channels/" + channelID, ""},
		{http.MethodPost, "/api/domains/channels/" + channelID + "/test", ""},
	} {
		before := countFailedAudit(t, pool, writeID, "capability.denied", "domain_scope_channel_denied")
		res := writeEnv.do(t, tc.method, tc.path, tc.body, nil)
		if res.status != http.StatusForbidden {
			t.Errorf("scoped write %s %s status = %d, want 403 (body %s)", tc.method, tc.path, res.status, res.body)
		}
		if after := countFailedAudit(t, pool, writeID, "capability.denied", "domain_scope_channel_denied"); after != before+1 {
			t.Errorf("scoped write %s %s channel audit = %d, want %d", tc.method, tc.path, after, before+1)
		}
	}
	// Read endpoints work via write-implies-read with the scope.
	assertStatus(t, writeEnv.do(t, http.MethodGet, "/api/domains", "", nil), http.StatusOK)
	assertStatus(t, writeEnv.do(t, http.MethodGet, "/api/domains/alpha.example.com/records", "", nil), http.StatusOK)
	// Write on covered domain works.
	createRes := writeEnv.do(t, http.MethodPost, "/api/domains/alpha.example.com/records", mustJSON(t, map[string]any{
		"rr": "api", "type": "A", "value": "5.6.7.8",
	}), nil)
	assertStatus(t, createRes, http.StatusCreated)
	// Write on uncovered domain denied with failure audit and no provider call.
	fake.mu.Lock()
	addBefore := len(fake.calls)
	fake.mu.Unlock()
	createDenied := writeEnv.do(t, http.MethodPost, "/api/domains/evil-example.com/records", mustJSON(t, map[string]any{
		"rr": "www", "type": "A", "value": "5.6.7.8",
	}), nil)
	assertErrorCode(t, assertStatus(t, createDenied, http.StatusForbidden), "E_FORBIDDEN")
	if n := countRows(t, pool, `
SELECT count(*) FROM audit_events
WHERE account_id = $1::uuid AND event_type = 'capability.denied' AND result = 'failed'
  AND meta->>'reason' = 'domain_scope_denied' AND meta->>'domainName' = 'evil-example.com'
  AND meta->>'capability' = 'domains:write'`, writeID); n != 1 {
		t.Errorf("create denied write audit = %d, want 1", n)
	}
	fake.mu.Lock()
	addAfter := len(fake.calls)
	fake.mu.Unlock()
	if addAfter != addBefore {
		t.Errorf("denied record create called provider (%d -> %d calls)", addBefore, addAfter)
	}
	// Update/delete on an uncovered domain's record: GetRecord resolves the
	// record's DomainName (evil-example.com), then the scope gate refuses before
	// any upstream mutation.
	updDenied := writeEnv.do(t, http.MethodPut, "/api/domains/records/rec-evil", mustJSON(t, map[string]any{
		"rr": "www", "type": "A", "value": "9.9.9.9",
	}), nil)
	assertErrorCode(t, assertStatus(t, updDenied, http.StatusForbidden), "E_FORBIDDEN")
	delDenied := writeEnv.do(t, http.MethodDelete, "/api/domains/records/rec-evil", "", nil)
	assertErrorCode(t, assertStatus(t, delDenied, http.StatusForbidden), "E_FORBIDDEN")
	if n := countRows(t, pool, `
SELECT count(*) FROM audit_events
WHERE account_id = $1::uuid AND event_type = 'capability.denied' AND result = 'failed'
  AND meta->>'reason' = 'domain_scope_denied' AND meta->>'domainName' = 'evil-example.com'
  AND meta->>'recordId' = 'rec-evil'`, writeID); n != 2 {
		t.Errorf("update/delete denied scope audits = %d, want 2", n)
	}
	fake.mu.Lock()
	for _, call := range fake.calls[addAfter:] {
		if call["Action"] == "UpdateDomainRecord" || call["Action"] == "DeleteDomainRecord" {
			t.Errorf("denied update/delete invoked upstream mutation %q: %v", call["Action"], call)
		}
	}
	changed := false
	for _, rec := range fake.records {
		if rec["RecordId"] == "rec-evil" {
			if rec["Value"] != "5.6.7.8" {
				changed = true
			}
		}
	}
	existingEvil := true
	for _, rec := range fake.records {
		if rec["RecordId"] == "rec-evil" {
			existingEvil = false
		}
	}
	fake.mu.Unlock()
	if changed || existingEvil {
		t.Errorf("denied update/delete mutated fake record (changed=%v deleted=%v)", changed, existingEvil)
	}
	// Covered update/delete still work (rec-1 on alpha.example.com).
	assertStatus(t, writeEnv.do(t, http.MethodPut, "/api/domains/records/rec-1", mustJSON(t, map[string]any{
		"rr": "www", "type": "A", "value": "10.0.0.1",
	}), nil), http.StatusOK)
	// Domains list for write scope uses the same scope (write implies read).
	writeList := assertStatus(t, writeEnv.do(t, http.MethodGet, "/api/domains", "", nil), http.StatusOK)
	if writeList["total"] != float64(6) {
		t.Errorf("write-scoped domains total = %v, want 6", writeList["total"])
	}
	// /me derived domains:read inherits the write grant's scope.
	writeMe := assertStatus(t, writeEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	if entry := findCapabilityEntry(t, writeMe, "domains:read"); entry == nil || len(capabilityDomainScopes(entry)) != 1 || capabilityDomainScopes(entry)[0] != "example.com" {
		t.Errorf("write-scoped /me derived domains:read domainScopes = %v", entry)
	}

	// 3) Legacy full-mode grant (no scope rows) behaves exactly as before.
	legacyID := seedAccount(t, pool, accountSeed{Username: "dmslegacy" + suffix, Password: "scope legacy password 123", Realm: "internal"})
	grantCapability(t, pool, legacyID, "domains:read", nil)
	legacyEnv := domainsEnv(t, pool)
	loginOK(t, legacyEnv, "dmslegacy"+suffix, "scope legacy password 123")
	legacyList := assertStatus(t, legacyEnv.do(t, http.MethodGet, "/api/domains", "", nil), http.StatusOK)
	if legacyList["total"] != float64(8) {
		t.Errorf("legacy unrestricted domains total = %v, want 8", legacyList["total"])
	}
	assertStatus(t, legacyEnv.do(t, http.MethodGet, "/api/domains/channels", "", nil), http.StatusOK)
	assertStatus(t, legacyEnv.do(t, http.MethodGet, "/api/domains/ram-accounts", "", nil), http.StatusOK)
	assertStatus(t, legacyEnv.do(t, http.MethodGet, "/api/domains/evil-example.com/records", "", nil), http.StatusOK)
	legacyMe := assertStatus(t, legacyEnv.do(t, http.MethodGet, "/api/auth/me", "", nil), http.StatusOK)
	legacyEntry := findCapabilityEntry(t, legacyMe, "domains:read")
	if legacyEntry == nil {
		t.Fatalf("legacy /me missing domains:read: %v", legacyMe)
	}
	if _, present := legacyEntry["domainScopes"]; present {
		t.Errorf("legacy unrestricted /me should omit domainScopes: %v", legacyEntry)
	}

	// 4) Admin capability payload publishes domainScopes for direct + effective.
	adminPayload := assertStatus(t, adminEnv.do(t, http.MethodGet, "/api/admin/accounts/"+readID+"/capabilities", "", nil), http.StatusOK)
	foundDirect := false
	for _, raw := range arrayField(t, adminPayload, "items") {
		item := raw.(map[string]any)
		if item["capability"] == "domains:read" {
			foundDirect = true
			if scopes := capabilityDomainScopes(item); len(scopes) != 2 || scopes[0] != "example.com" || scopes[1] != "qaq.example.com" {
				t.Errorf("admin items domains:read domainScopes = %v", scopes)
			}
		}
	}
	if !foundDirect {
		t.Errorf("admin items missing domains:read: %v", adminPayload)
	}
	foundEffective := false
	for _, raw := range arrayField(t, adminPayload, "effective") {
		item := raw.(map[string]any)
		if item["capability"] == "domains:read" {
			foundEffective = true
			if scopes := capabilityDomainScopes(item); len(scopes) != 2 {
				t.Errorf("admin effective domains:read domainScopes = %v", scopes)
			}
		}
	}
	if !foundEffective {
		t.Errorf("admin effective missing domains:read: %v", adminPayload)
	}
}

func findCapabilityEntry(t *testing.T, me map[string]any, slug string) map[string]any {
	t.Helper()
	caps, ok := me["capabilities"].([]any)
	if !ok {
		t.Fatalf("me capabilities is not an array: %v", me)
	}
	for _, raw := range caps {
		entry, ok := raw.(map[string]any)
		if ok && entry["slug"] == slug {
			return entry
		}
	}
	return nil
}

func capabilityDomainScopes(entry map[string]any) []string {
	raw, ok := entry["domainScopes"].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
