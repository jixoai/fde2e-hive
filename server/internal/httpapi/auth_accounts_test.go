package httpapi_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// cookieValue returns the named cookie value from the env's browser jar.
func cookieValue(t *testing.T, env *testEnv, name string) string {
	t.Helper()
	for _, c := range env.client.Jar.Cookies(serverURL(t, env)) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

// setJarCookies replaces the hive_session and hive_accounts cookies in the jar.
func setJarCookies(t *testing.T, env *testEnv, sessionValue, accountsValue string) {
	t.Helper()
	var cookies []*http.Cookie
	if sessionValue != "" {
		cookies = append(cookies, &http.Cookie{Name: session.CookieName, Value: sessionValue, Path: "/"})
	}
	if accountsValue != "" {
		cookies = append(cookies, &http.Cookie{Name: session.AccountsCookieName, Value: accountsValue, Path: "/"})
	}
	env.client.Jar.SetCookies(serverURL(t, env), cookies)
}

// accountsList calls GET /api/auth/accounts and decodes the items.
func accountsList(t *testing.T, env *testEnv) ([]map[string]any, httpResult) {
	t.Helper()
	res := env.do(t, http.MethodGet, "/api/auth/accounts", "", nil)
	body := assertStatus(t, res, http.StatusOK)
	raw, ok := body["items"].([]any)
	if !ok {
		t.Fatalf("accounts items is not an array: %s", res.body)
	}
	items := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("accounts item is not an object: %v", item)
		}
		items = append(items, m)
	}
	return items, res
}

// allSetCookies parses every Set-Cookie header into cookies.
func allSetCookies(header http.Header) []*http.Cookie {
	resp := &http.Response{Header: header}
	return resp.Cookies()
}

// setCookieByName parses all Set-Cookie headers and returns those whose cookie
// name matches.
func setCookieByName(header http.Header, name string) []*http.Cookie {
	var out []*http.Cookie
	for _, c := range allSetCookies(header) {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

func TestAccountsMultiAccountMountSwitchLogout(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "multi account password 123"
	aName := "mta" + suffix
	bName := "mtb" + suffix
	aID := seedAccount(t, pool, accountSeed{Username: aName, Password: password})
	bID := seedAccount(t, pool, accountSeed{Username: bName, Password: password})

	// Login A: login response carries see hive_session and hive_accounts.
	loginA := env.login(t, aName, password)
	assertStatus(t, loginA, http.StatusOK)
	loginACookies := allSetCookies(loginA.header)
	if len(loginACookies) != 2 {
		t.Fatalf("login A Set-Cookie count = %d, want 2 (hive_session + hive_accounts): %v", len(loginACookies), loginA.header.Values("Set-Cookie"))
	}
	tokenA := cookieValue(t, env, session.CookieName)
	if tokenA == "" {
		t.Fatal("login A did not store hive_session")
	}
	if got := cookieValue(t, env, session.AccountsCookieName); got != tokenA {
		t.Errorf("hive_accounts after login A = %q, want %q", got, tokenA)
	}
	// Cookie attributes follow the session policy: HttpOnly, SameSite=Lax, Path=/.
	accountsCookie := setCookieByName(loginA.header, session.AccountsCookieName)
	if len(accountsCookie) != 1 || !accountsCookie[0].HttpOnly || accountsCookie[0].SameSite != http.SameSiteLaxMode || accountsCookie[0].Path != "/" {
		t.Errorf("hive_accounts cookie attributes = %+v", accountsCookie)
	}

	// Login B: hive_session becomes B, hive_accounts holds [B, A].
	loginB := env.login(t, bName, password)
	assertStatus(t, loginB, http.StatusOK)
	tokenB := cookieValue(t, env, session.CookieName)
	if tokenB == "" || tokenB == tokenA {
		t.Fatalf("login B hive_session = %q (A=%q), want a new token", tokenB, tokenA)
	}
	if got := cookieValue(t, env, session.AccountsCookieName); got != tokenB+","+tokenA {
		t.Errorf("hive_accounts after login B = %q, want %q", got, tokenB+","+tokenA)
	}

	// GET /api/auth/accounts lists both, active=B first, only public fields.
	items, listRes := accountsList(t, env)
	if len(items) != 2 {
		t.Fatalf("accounts items = %d, want 2: %s", len(items), listRes.body)
	}
	if listRes.header.Get("Cache-Control") != "no-store" {
		t.Errorf("accounts Cache-Control = %q, want no-store", listRes.header.Get("Cache-Control"))
	}
	if items[0]["accountId"] != bID || items[0]["username"] != bName || items[0]["displayName"] != bName || items[0]["active"] != true {
		t.Errorf("accounts[0] = %v, want B active", items[0])
	}
	if items[1]["accountId"] != aID || items[1]["active"] != false {
		t.Errorf("accounts[1] = %v, want A inactive", items[1])
	}
	for _, forbidden := range []string{"token", "email", "capabilities", "sessionId"} {
		if _, present := items[0][forbidden]; present {
			t.Errorf("accounts item leaks %q: %v", forbidden, items[0])
		}
	}

	// Switch to A: hive_session becomes A, hive_accounts reordered [A, B],
	// /api/auth/me returns A, session.switch audit written.
	sw := env.do(t, http.MethodPost, "/api/auth/switch", mustJSON(t, map[string]any{"accountId": aID}), nil)
	swBody := assertStatus(t, sw, http.StatusOK)
	if swBody["ok"] != true {
		t.Errorf("switch body = %s, want ok true", sw.body)
	}
	if sw.header.Get("Cache-Control") != "no-store" {
		t.Errorf("switch Cache-Control = %q, want no-store", sw.header.Get("Cache-Control"))
	}
	swSession := setCookieByName(sw.header, session.CookieName)
	swAccounts := setCookieByName(sw.header, session.AccountsCookieName)
	if len(swSession) != 1 || swSession[0].Value != tokenA {
		t.Fatalf("switch hive_session Set-Cookie = %+v, want token A", swSession)
	}
	if len(swAccounts) != 1 || swAccounts[0].Value != tokenA+","+tokenB {
		t.Fatalf("switch hive_accounts Set-Cookie = %+v, want %q", swAccounts, tokenA+","+tokenB)
	}
	if got := cookieValue(t, env, session.CookieName); got != tokenA {
		t.Errorf("jar hive_session after switch = %q, want %q", got, tokenA)
	}
	me := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	meBody := assertStatus(t, me, http.StatusOK)
	if got := bodyAccount(t, me.body)["id"]; got != aID {
		t.Errorf("me after switch to A = %v, want %s", got, aID)
	}
	_ = meBody
	if n := countRows(t, pool,
		`SELECT count(*) FROM audit_events WHERE event_type = 'session.switch' AND account_id = $1::uuid AND meta->>'fromAccountId' = $2 AND meta->>'toAccountId' = $1::uuid::text`,
		aID, bID); n == 0 {
		t.Error("switch wrote no session.switch audit with fromAccountId=B toAccountId=A")
	}
	// Active marks flip in the list.
	items, _ = accountsList(t, env)
	if items[0]["accountId"] != aID || items[0]["active"] != true || items[1]["active"] != false {
		t.Errorf("accounts after switch = %v, want A active first", items)
	}

	// Switch to an un-mounted random id -> 404 E_NOT_FOUND (no existence leak).
	unknown := env.do(t, http.MethodPost, "/api/auth/switch", mustJSON(t, map[string]any{"accountId": "00000000-0000-4000-8000-000000000000"}), nil)
	if unknown.status != http.StatusNotFound {
		t.Fatalf("switch unknown id status = %d, want 404 (body %s)", unknown.status, unknown.body)
	}
	if code := decode(t, unknown.body)["code"]; code != "E_NOT_FOUND" {
		t.Errorf("switch unknown id code = %v, want E_NOT_FOUND", code)
	}

	// Forged / foreign-audience tokens inside hive_accounts are ignored: the
	// list filters them and switch stays 404.
	hiveTokenForA := func() string {
		consent := env.do(t, http.MethodPost, "/api/auth/sso/consent", mustJSON(t, map[string]any{"redirectTo": "/users"}), nil)
		consentBody := assertStatus(t, consent, http.StatusOK)
		code := stringField(t, consentBody, "ssoCode")
		ex := env.doAnon(t, http.MethodPost, "/api/auth/sso/exchange", mustJSON(t, map[string]any{"code": code}), nil)
		assertStatus(t, ex, http.StatusOK)
		m := setCookieValuePattern.FindStringSubmatch(ex.header.Get("Set-Cookie"))
		if len(m) != 2 {
			t.Fatalf("exchange missing hive_session cookie: %v", ex.header.Values("Set-Cookie"))
		}
		return m[1]
	}()
	setJarCookies(t, env, tokenA, tokenA+","+hiveTokenForA+",forged-token-1234567890")
	items, _ = accountsList(t, env)
	if len(items) != 1 || items[0]["accountId"] != aID || items[0]["active"] != true {
		t.Errorf("accounts with forged/hive tokens = %v, want only A active", items)
	}
	// The hive-audience token's account is A, but switching to an id that only
	// exists behind the foreign token must still 404. Switch to A works.
	bForged := env.do(t, http.MethodPost, "/api/auth/switch", mustJSON(t, map[string]any{"accountId": bID}), nil)
	if bForged.status != http.StatusNotFound {
		t.Errorf("switch to B (not in hive_accounts) status = %d, want 404 (body %s)", bForged.status, bForged.body)
	}
	// A hive-only mount (hive_session=hive token + hive_accounts=hive token)
	// has no valid mounted accounts: list empty, switch 401.
	setJarCookies(t, env, hiveTokenForA, hiveTokenForA)
	items, _ = accountsList(t, env)
	if len(items) != 0 {
		t.Errorf("accounts with only hive-audience token = %v, want []", items)
	}
	setJarCookies(t, env, hiveTokenForA, "")
	anonSw := env.do(t, http.MethodPost, "/api/auth/switch", mustJSON(t, map[string]any{"accountId": aID}), nil)
	if anonSw.status != http.StatusUnauthorized {
		t.Errorf("switch with no mounted accounts status = %d, want 401 (body %s)", anonSw.status, anonSw.body)
	}
	// Machine credentials (Bearer, no cookies) cannot switch: 401.
	if mach := env.doToken(t, http.MethodPost, "/api/auth/switch", mustJSON(t, map[string]any{"accountId": aID}), "hive_pat_no_mount_"+suffix); mach.status != http.StatusUnauthorized {
		t.Errorf("machine credential switch status = %d, want 401 (body %s)", mach.status, mach.body)
	}

	// An expired/invalid hive_session with valid mounted accounts: the list
	// still works (active none) and switch recovers the active session.
	setJarCookies(t, env, "expired-session-token", tokenB+","+tokenA)
	items, _ = accountsList(t, env)
	if len(items) != 2 || items[0]["accountId"] != bID || items[0]["active"] != false || items[1]["active"] != false {
		t.Errorf("accounts with stale hive_session = %v, want 2 items none active", items)
	}
	rec := env.do(t, http.MethodPost, "/api/auth/switch", mustJSON(t, map[string]any{"accountId": aID}), nil)
	assertStatus(t, rec, http.StatusOK)
	if got := cookieValue(t, env, session.CookieName); got != tokenA {
		t.Errorf("recovered hive_session = %q, want %q", got, tokenA)
	}
	if me := env.do(t, http.MethodGet, "/api/auth/me", "", nil); me.status != http.StatusOK {
		t.Fatalf("me after recovery status = %d (body %s)", me.status, me.body)
	}

	// Logout only revokes the current account (A); B stays mounted and becomes
	// the active session immediately.
	logout := env.do(t, http.MethodPost, "/api/auth/logout", "", nil)
	assertStatus(t, logout, http.StatusOK)
	// The accounts-audience session of A is revoked (the hive-audience session
	// minted earlier by the exchange check is a separate host session).
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid AND audience = 'accounts'`, aID); n != 0 {
		t.Errorf("accounts sessions for A after logout = %d, want 0", n)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, bID); n != 1 {
		t.Errorf("sessions for B after logout of A = %d, want 1", n)
	}
	if got := cookieValue(t, env, session.CookieName); got != tokenB {
		t.Errorf("jar hive_session after logout A = %q, want B (%q)", got, tokenB)
	}
	if got := cookieValue(t, env, session.AccountsCookieName); got != tokenB {
		t.Errorf("jar hive_accounts after logout A = %q, want only B", got)
	}
	afterMe := env.do(t, http.MethodGet, "/api/auth/me", "", nil)
	afterMeBody := assertStatus(t, afterMe, http.StatusOK)
	if got := bodyAccount(t, afterMe.body)["id"]; got != bID {
		t.Errorf("me after logout A = %v, want B %s", got, bID)
	}
	_ = afterMeBody
	// A is no longer mounted: switching to it is 404.
	if stale := env.do(t, http.MethodPost, "/api/auth/switch", mustJSON(t, map[string]any{"accountId": aID}), nil); stale.status != http.StatusNotFound {
		t.Errorf("switch to logged-out A status = %d, want 404", stale.status)
	}

	// Logout B (last mounted account): both cookies are cleared and the session
	// is revoked.
	lastLogout := env.do(t, http.MethodPost, "/api/auth/logout", "", nil)
	assertStatus(t, lastLogout, http.StatusOK)
	if clears := allSetCookies(lastLogout.header); len(clears) != 2 {
		t.Errorf("final logout Set-Cookie count = %d, want 2 clearing cookies: %v", len(clears), lastLogout.header.Values("Set-Cookie"))
	}
	for _, name := range []string{session.CookieName, session.AccountsCookieName} {
		cs := setCookieByName(lastLogout.header, name)
		if len(cs) != 1 || cs[0].MaxAge >= 0 {
			t.Errorf("final logout %s cookie = %+v, want clearing (MaxAge<0)", name, cs)
		}
	}
	if me := env.do(t, http.MethodGet, "/api/auth/me", "", nil); me.status != http.StatusUnauthorized {
		t.Errorf("me after final logout status = %d, want 401", me.status)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id = $1::uuid`, bID); n != 0 {
		t.Errorf("sessions for B after logout = %d, want 0", n)
	}
}

func TestAccountsMountLimitFive(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "limit five password 123"
	names := make([]string, 0, 6)
	ids := make([]string, 0, 6)
	for i := 0; i < 6; i++ {
		name := "lim" + string(rune('a'+i)) + suffix
		names = append(names, name)
		ids = append(ids, seedAccount(t, pool, accountSeed{Username: name, Password: password}))
	}
	tokens := make([]string, 0, 6)
	for i := 0; i < 6; i++ {
		res := env.login(t, names[i], password)
		assertStatus(t, res, http.StatusOK)
		tokens = append(tokens, cookieValue(t, env, session.CookieName))
	}
	raw := cookieValue(t, env, session.AccountsCookieName)
	parsed := session.ParseAccountsCookie(raw)
	if len(parsed) != session.MaxMountedAccounts {
		t.Fatalf("hive_accounts tokens after 6 logins = %d, want %d (%q)", len(parsed), session.MaxMountedAccounts, raw)
	}
	// Most recent 5 kept, oldest (first login) evicted.
	for i := 0; i < 5; i++ {
		want := tokens[5-i]
		if parsed[i] != want {
			t.Errorf("hive_accounts[%d] = %q, want %q (most recent first)", i, parsed[i], want)
		}
	}
	for _, tok := range parsed {
		if tok == tokens[0] {
			t.Errorf("oldest token was not evicted: %q in %v", tokens[0], parsed)
		}
	}
	items, _ := accountsList(t, env)
	if len(items) != 5 {
		t.Fatalf("accounts items = %d, want 5", len(items))
	}
	// Oldest account is not mounted and cannot be switched to.
	if sw := env.do(t, http.MethodPost, "/api/auth/switch", mustJSON(t, map[string]any{"accountId": ids[0]}), nil); sw.status != http.StatusNotFound {
		t.Errorf("switch to evicted account status = %d, want 404", sw.status)
	}
	if sw := env.do(t, http.MethodPost, "/api/auth/switch", mustJSON(t, map[string]any{"accountId": ids[5]}), nil); sw.status != http.StatusOK {
		t.Errorf("switch to most recent account status = %d, want 200 (body %s)", sw.status, sw.body)
	}
	// Re-login of an already mounted account is not duplicated.
	relogin := env.login(t, names[4], password)
	assertStatus(t, relogin, http.StatusOK)
	raw = cookieValue(t, env, session.AccountsCookieName)
	parsed = session.ParseAccountsCookie(raw)
	if len(parsed) != 5 {
		t.Errorf("hive_accounts count after re-login = %d, want 5 (%q)", len(parsed), raw)
	}
	seen := map[string]bool{}
	for _, tok := range parsed {
		if seen[tok] {
			t.Errorf("duplicate token in hive_accounts: %q", raw)
		}
		seen[tok] = true
	}
}

func TestAccountsBannedMountFiltered(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "banned mount password 123"
	aName := "bna" + suffix
	bName := "bnb" + suffix
	aID := seedAccount(t, pool, accountSeed{Username: aName, Password: password})
	bID := seedAccount(t, pool, accountSeed{Username: bName, Password: password})

	assertStatus(t, env.login(t, aName, password), http.StatusOK)
	assertStatus(t, env.login(t, bName, password), http.StatusOK)
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET status = 'banned' WHERE id = $1::uuid`, aID); err != nil {
		t.Fatalf("ban mounted account A: %v", err)
	}
	items, _ := accountsList(t, env)
	if len(items) != 1 || items[0]["accountId"] != bID || items[0]["active"] != true {
		t.Errorf("accounts after banning A = %v, want only B active", items)
	}
	if sw := env.do(t, http.MethodPost, "/api/auth/switch", mustJSON(t, map[string]any{"accountId": aID}), nil); sw.status != http.StatusNotFound {
		t.Errorf("switch to banned mounted account status = %d, want 404 (body %s)", sw.status, sw.body)
	}
}

// The hive_accounts cookie is HttpOnly/SameSite=Lax/Path=/ and Secure follows
// the session policy.
func TestAccountsCookieAttributesSecure(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.CookieSecure = true })
	suffix := randomSuffix(t)
	name := "sec" + suffix
	password := "secure accounts cookie 123"
	seedAccount(t, pool, accountSeed{Username: name, Password: password})
	res := env.login(t, name, password)
	assertStatus(t, res, http.StatusOK)
	cookies := setCookieByName(res.header, session.AccountsCookieName)
	if len(cookies) != 1 {
		t.Fatalf("hive_accounts cookie count = %d, want 1 (%v)", len(cookies), res.header.Values("Set-Cookie"))
	}
	if !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != "/" {
		t.Errorf("hive_accounts attributes = %+v, want Secure+HttpOnly+SameSite=Lax+Path=/", cookies[0])
	}
}

// P2-4: logout of a hive-audience (management host) session clears only
// hive_session (exactly one Set-Cookie) and never touches hive_accounts — the
// mounted accounts cookie belongs to the accounts host and must keep its
// original value in the jar.
func TestHiveAudienceLogoutLeavesAccountsCookieUntouched(t *testing.T) {
	pool := requireDatabase(t)
	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	password := "hive logout password 123"
	accountsName := "hloa" + suffix
	hiveName := "hloh" + suffix
	seedAccount(t, pool, accountSeed{Username: accountsName, Password: password})
	hiveID := seedAccount(t, pool, accountSeed{Username: hiveName, Password: password})
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, hiveID); err != nil {
		t.Fatalf("promote hive logout admin: %v", err)
	}

	// Mount an accounts session first (jar carries hive_session + hive_accounts),
	// then promote that session to a hive-audience management session the way
	// loginOK does; a separate login for the hive account keeps the jar's
	// hive_accounts value stable.
	loginAccountsSession(t, env, accountsName, password)
	accountsCookieBefore := cookieValue(t, env, session.AccountsCookieName)
	if accountsCookieBefore == "" {
		t.Fatal("accounts login did not set hive_accounts")
	}
	loginAccountsSession(t, env, hiveName, password)
	promoteAdminSessionAudience(t, pool, hiveName)
	hiveToken := cookieValue(t, env, session.CookieName)
	if hiveToken == "" {
		t.Fatal("hive login did not set hive_session")
	}
	var hiveAudience string
	if err := pool.QueryRow(context.Background(),
		`SELECT audience FROM sessions WHERE token_hash = $1`, session.HashToken(hiveToken)).Scan(&hiveAudience); err != nil {
		t.Fatalf("load hive audience: %v", err)
	}
	if hiveAudience != session.AudienceHive {
		t.Fatalf("session audience = %q, want hive", hiveAudience)
	}
	setJarCookies(t, env, hiveToken, "mounted-token-sentinel")
	if got := cookieValue(t, env, session.AccountsCookieName); got != "mounted-token-sentinel" {
		t.Fatalf("jar hive_accounts setup = %q, want sentinel", got)
	}

	logout := env.do(t, http.MethodPost, "/api/auth/logout", "", nil)
	assertStatus(t, logout, http.StatusOK)
	setCookies := allSetCookies(logout.header)
	if len(setCookies) != 1 {
		t.Fatalf("hive logout Set-Cookie count = %d, want 1 (hive_session only): %v", len(setCookies), logout.header.Values("Set-Cookie"))
	}
	if setCookies[0].Name != session.CookieName || setCookies[0].MaxAge >= 0 {
		t.Errorf("hive logout cookie = %+v, want clearing hive_session", setCookies[0])
	}
	if got := cookieValue(t, env, session.AccountsCookieName); got != "mounted-token-sentinel" {
		t.Errorf("jar hive_accounts after hive logout = %q, want original sentinel (untouched)", got)
	}
	if got := cookieValue(t, env, session.CookieName); got != "" {
		t.Errorf("jar hive_session after hive logout = %q, want cleared", got)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE token_hash = $1`, session.HashToken(hiveToken)); n != 0 {
		t.Errorf("hive session rows after logout = %d, want 0", n)
	}
	// The accounts-audience mounted session is still alive in the database.
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE token_hash = $1 AND audience = 'accounts'`, session.HashToken(accountsCookieBefore)); n != 1 {
		t.Errorf("accounts session rows after hive logout = %d, want 1 (untouched)", n)
	}
}
