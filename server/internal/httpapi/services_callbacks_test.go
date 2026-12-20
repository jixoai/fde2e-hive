package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestServiceCallbackValidationUnit(t *testing.T) {
	t.Run("public hostname checks block local and private targets", func(t *testing.T) {
		for _, bad := range []string{"localhost", "api.localhost", "printer.local", "meta.internal", "127.0.0.1", "10.0.0.1", "169.254.169.254", "192.168.1.5", "::1", ""} {
			if err := validateCallbackHostnamePublic(bad); err == nil {
				t.Errorf("validateCallbackHostnamePublic(%q) = nil, want error", bad)
			}
		}
		for _, good := range []string{"api.github.com", "hooks.example.com", "1.1.1.1"} {
			if err := validateCallbackHostnamePublic(good); err != nil {
				t.Errorf("validateCallbackHostnamePublic(%q) = %v, want nil", good, err)
			}
		}
	})

	t.Run("header normalization blocks reserved, duplicate, and control chars", func(t *testing.T) {
		if _, err := normalizeCallbackHeaders(map[string]string{"Host": "evil.com"}); err == nil {
			t.Error("expected Host header rejection")
		}
		if _, err := normalizeCallbackHeaders(map[string]string{"X-Hive-Signature-256": "forged"}); err == nil {
			t.Error("expected X-Hive-* header rejection")
		}
		if _, err := normalizeCallbackHeaders(map[string]string{"authorization": "a", "Authorization": "b"}); err == nil {
			t.Error("expected duplicate canonical header rejection")
		}
		if _, err := normalizeCallbackHeaders(map[string]string{"X-Test": "line1\r\nline2"}); err == nil {
			t.Error("expected CRLF header rejection")
		}
		tooMany := map[string]string{}
		for i := 0; i < 9; i++ {
			tooMany[string(rune('A'+i))+"-Header"] = "v"
		}
		if _, err := normalizeCallbackHeaders(tooMany); err == nil {
			t.Error("expected >8 headers rejection")
		}
		got, err := normalizeCallbackHeaders(map[string]string{"x-custom-token": "ok-value", "accept": "application/vnd.github+json"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got["X-Custom-Token"] != "ok-value" || got["Accept"] != "application/vnd.github+json" {
			t.Fatalf("normalized = %#v", got)
		}
	})

	t.Run("payload formats standard vs GitHub repository_dispatch", func(t *testing.T) {
		job := serviceJob{ID: "job-1", ServiceID: "svc-1", ServiceName: "sign", State: "succeeded", CreatedAt: time.Unix(1700000000, 0).UTC()}
		stdBytes, err := buildServiceCallbackPayload(job, "job-1:1", "", "https://hooks.example.com/cb")
		if err != nil {
			t.Fatal(err)
		}
		var std map[string]any
		if err := json.Unmarshal(stdBytes, &std); err != nil {
			t.Fatal(err)
		}
		if std["event"] != serviceCallbackEventHeaderName || std["deliveryId"] != "job-1:1" {
			t.Fatalf("unexpected standard payload: %s", stdBytes)
		}

		ghBytes, err := buildServiceCallbackPayload(job, "job-1:1", "release-signed", "https://hooks.example.com/cb")
		if err != nil {
			t.Fatal(err)
		}
		var gh map[string]any
		if err := json.Unmarshal(ghBytes, &gh); err != nil {
			t.Fatal(err)
		}
		if gh["event_type"] != "release-signed" || gh["client_payload"] == nil {
			t.Fatalf("unexpected dispatch payload: %s", ghBytes)
		}

		autoGHBytes, err := buildServiceCallbackPayload(job, "job-1:1", "", "https://api.github.com/repos/org/repo/dispatches")
		if err != nil {
			t.Fatal(err)
		}
		var autoGH map[string]any
		if err := json.Unmarshal(autoGHBytes, &autoGH); err != nil {
			t.Fatal(err)
		}
		if autoGH["event_type"] != "hive-service-succeeded" {
			t.Fatalf("unexpected auto GitHub dispatch payload: %s", autoGHBytes)
		}
	})

	t.Run("HMAC signature matches sha256=<hex>", func(t *testing.T) {
		secret := "super-secret-callback-key-12345"
		payload := []byte(`{"ok":true}`)
		got := signServiceCallbackPayload(secret, payload)
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write(payload)
		want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if got != want {
			t.Fatalf("signature = %q, want %q", got, want)
		}
	})

	t.Run("callback errors redact URL query credentials", func(t *testing.T) {
		got := sanitizeCallbackError(`Post "https://hooks.example.com/callback?token=do-not-store": timeout`)
		if strings.Contains(got, "do-not-store") || !strings.Contains(got, "hooks.example.com") {
			t.Fatalf("sanitized callback error = %q", got)
		}
	})

	t.Run("custody AAD binds every scoping tuple member", func(t *testing.T) {
		base := string(signingKeyCustodyBlobAAD("acc1", "grp1", "key1", "android", strings.Repeat("a", 64)))
		variants := []string{
			string(signingKeyCustodyBlobAAD("acc2", "grp1", "key1", "android", strings.Repeat("a", 64))),
			string(signingKeyCustodyBlobAAD("acc1", "grp2", "key1", "android", strings.Repeat("a", 64))),
			string(signingKeyCustodyBlobAAD("acc1", "grp1", "key2", "android", strings.Repeat("a", 64))),
			string(signingKeyCustodyBlobAAD("acc1", "grp1", "key1", "apple", strings.Repeat("a", 64))),
			string(signingKeyCustodyBlobAAD("acc1", "grp1", "key1", "android", strings.Repeat("b", 64))),
			string(signingKeyCustodyMetaAAD("acc1", "grp1", "key1", "android", strings.Repeat("a", 64))),
		}
		for i, v := range variants {
			if v == base {
				t.Errorf("variant %d collided with base AAD", i)
			}
		}
	})
}

func TestServiceCallbackHTTPClientBlocksLoopbackAndRedirects(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.com/elsewhere", http.StatusFound)
	}))
	defer ts.Close()

	// Production client must refuse dialing loopback via netguard.DialControl.
	prodClient := newServiceCallbackHTTPClient(Config{})
	if _, err := prodClient.Post(ts.URL, "application/json", strings.NewReader(`{}`)); err == nil || !strings.Contains(err.Error(), "netguard") {
		t.Fatalf("expected netguard refusal on loopback dial, got err=%v", err)
	}

	// Test client allowing private dial must still disable redirects (302 returned directly).
	testClient := newServiceCallbackHTTPClient(Config{ServiceCallbackAllowPrivate: true})
	resp, err := testClient.Post(ts.URL, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("post to loopback with AllowPrivate: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("redirect status = %d, want 302 (redirects disabled)", resp.StatusCode)
	}
}
