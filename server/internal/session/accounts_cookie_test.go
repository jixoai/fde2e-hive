package session

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAccountsCookieNameAndAttributes(t *testing.T) {
	if AccountsCookieName != "hive_accounts" {
		t.Fatalf("AccountsCookieName = %q, want hive_accounts", AccountsCookieName)
	}
	m := NewManager(nil, Config{Secure: true})
	expires := time.Now().Add(time.Hour)
	raw := m.AccountsCookie([]string{"tokA", "tokB"}, expires)
	header := http.Header{"Set-Cookie": {raw}}
	cookies := (&http.Response{Header: header}).Cookies()
	if len(cookies) != 1 {
		t.Fatalf("parsed cookies = %d, want 1 (%q)", len(cookies), raw)
	}
	c := cookies[0]
	if c.Name != AccountsCookieName || c.Value != "tokA,tokB" {
		t.Errorf("cookie = %s=%s, want hive_accounts=tokA,tokB", c.Name, c.Value)
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge < 1 {
		t.Errorf("cookie attributes = HttpOnly:%v Secure:%v SameSite:%v Path:%q MaxAge:%d", c.HttpOnly, c.Secure, c.SameSite, c.Path, c.MaxAge)
	}
	// Secure follows the session policy.
	plain := NewManager(nil, Config{Secure: false})
	plainRaw := plain.AccountsCookie([]string{"tokA"}, expires)
	if strings.Contains(plainRaw, "Secure") {
		t.Errorf("insecure manager cookie has Secure: %q", plainRaw)
	}
	pc := (&http.Response{Header: http.Header{"Set-Cookie": {plainRaw}}}).Cookies()
	if len(pc) != 1 || pc[0].Secure || !pc[0].HttpOnly {
		t.Errorf("insecure cookie attributes = %+v", pc)
	}

	// Empty list clears the cookie.
	clear := m.AccountsCookie(nil, expires)
	if !strings.HasPrefix(clear, AccountsCookieName+"=;") || !strings.Contains(clear, "Max-Age=0") {
		t.Errorf("empty list cookie = %q, want clearing hive_accounts", clear)
	}
	if got := m.ClearAccountsCookie(); !strings.HasPrefix(got, AccountsCookieName+"=;") || !strings.Contains(got, "Max-Age=0") {
		t.Errorf("ClearAccountsCookie = %q", got)
	}
}

func TestParseAccountsCookie(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{"empty", "", nil},
		{"blank", "  ", nil},
		{"single", "tokA", []string{"tokA"}},
		{"list", "tokA,tokB,tokC", []string{"tokA", "tokB", "tokC"}},
		{"spaces and empties", " tokA , , tokB ,", []string{"tokA", "tokB"}},
		{"dedupe keeps first", "tokA,tokB,tokA", []string{"tokA", "tokB"}},
		{"cap at five", "a,b,c,d,e,f,g", []string{"a", "b", "c", "d", "e"}},
		{"rejects non token chars", "tokA,evil;value,ok_1-2", []string{"tokA", "ok_1-2"}},
		{"rejects quotes and spaces inside", `tok"A,tok B,tokC`, []string{"tokC"}},
		{"rejects empty token", ",,", nil},
	}
	for _, tc := range cases {
		got := ParseAccountsCookie(tc.raw)
		if len(got) != len(tc.want) {
			t.Errorf("%s: ParseAccountsCookie(%q) = %v, want %v", tc.name, tc.raw, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: ParseAccountsCookie(%q) = %v, want %v", tc.name, tc.raw, got, tc.want)
				break
			}
		}
	}
}

func TestEncodeAccountsCookie(t *testing.T) {
	if got := EncodeAccountsCookie(nil); got != "" {
		t.Errorf("EncodeAccountsCookie(nil) = %q, want empty", got)
	}
	if got := EncodeAccountsCookie([]string{"tokA", "tokB"}); got != "tokA,tokB" {
		t.Errorf("EncodeAccountsCookie = %q", got)
	}
	// Normalization: dedupe + sanitize + cap.
	if got := EncodeAccountsCookie([]string{"a", "b", "a", "bad value", "c", "d", "e", "f"}); got != "a,b,c,d,e" {
		t.Errorf("EncodeAccountsCookie normalized = %q, want a,b,c,d,e", got)
	}
	// Only token characters ever appear in the value (no profile data, no
	// separators beyond the comma list delimiter).
	got := EncodeAccountsCookie([]string{"tokA", "tokB"})
	for _, r := range got {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == ','
		if !ok {
			t.Errorf("EncodeAccountsCookie produced unexpected rune %q in %q", r, got)
		}
	}
}

func TestAppendAccountToken(t *testing.T) {
	list := AppendAccountToken(nil, "tokA")
	if len(list) != 1 || list[0] != "tokA" {
		t.Fatalf("append to empty = %v", list)
	}
	list = AppendAccountToken(list, "tokB")
	// Newest active first.
	if len(list) != 2 || list[0] != "tokB" || list[1] != "tokA" {
		t.Errorf("append second = %v, want [tokB tokA]", list)
	}
	// Same account re-login: token is not duplicated and moves to front.
	list = AppendAccountToken(list, "tokA")
	if len(list) != 2 || list[0] != "tokA" || list[1] != "tokB" {
		t.Errorf("re-append existing = %v, want [tokA tokB]", list)
	}
	// Invalid tokens are ignored, existing list preserved.
	list = AppendAccountToken(list, "bad value")
	if len(list) != 2 || list[0] != "tokA" {
		t.Errorf("invalid token append = %v, want unchanged", list)
	}
	// Cap at MaxMountedAccounts, evicting the oldest tail.
	full := []string{"t1", "t2", "t3", "t4", "t5"}
	list = AppendAccountToken(full, "t6")
	if len(list) != MaxMountedAccounts {
		t.Fatalf("cap len = %d, want %d", len(list), MaxMountedAccounts)
	}
	if list[0] != "t6" || list[4] != "t4" {
		t.Errorf("eviction = %v, want front t6 and tail t4 (t5 evicted)", list)
	}
	for _, tok := range list {
		if tok == "t5" {
			t.Errorf("oldest token t5 was not evicted: %v", list)
		}
	}
}

func TestRemoveAccountToken(t *testing.T) {
	list := []string{"tokA", "tokB", "tokC"}
	got := RemoveAccountToken(list, "tokB")
	if len(got) != 2 || got[0] != "tokA" || got[1] != "tokC" {
		t.Errorf("remove middle = %v, want [tokA tokC]", got)
	}
	got = RemoveAccountToken(list, "tokA")
	if len(got) != 2 || got[0] != "tokB" || got[1] != "tokC" {
		t.Errorf("remove head = %v, want [tokB tokC]", got)
	}
	got = RemoveAccountToken(list, "missing")
	if len(got) != 3 {
		t.Errorf("remove missing = %v, want unchanged", got)
	}
	if got := RemoveAccountToken(nil, "tokA"); len(got) != 0 {
		t.Errorf("remove from empty = %v, want empty", got)
	}
}

func TestMoveToFront(t *testing.T) {
	list := []string{"tokA", "tokB", "tokC"}
	got := MoveToFront(list, "tokC")
	if len(got) != 3 || got[0] != "tokC" || got[1] != "tokA" || got[2] != "tokB" {
		t.Errorf("MoveToFront = %v, want [tokC tokA tokB]", got)
	}
	got = MoveToFront(list, "new")
	if len(got) != 4 || got[0] != "new" || got[3] != "tokC" {
		t.Errorf("MoveToFront new = %v", got)
	}
}
