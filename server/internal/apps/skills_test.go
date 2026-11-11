package apps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLoadConfigRequiresHTTPSOutsideTestEnvironments(t *testing.T) {
	lookup := map[string]string{
		EnvHiveEnv:        "production",
		EnvBugsinkURL:     "http://bugsink.internal",
		EnvBugsinkToken:   "token",
		EnvSkillsAdminURL: "http://skills.internal",
	}
	read := func(key string) (string, bool) {
		value, ok := lookup[key]
		return value, ok
	}
	cfg := LoadConfig(read)
	if cfg.Bugsink.URL != "" {
		t.Fatalf("http Bugsink URL accepted in production: %q", cfg.Bugsink.URL)
	}
	if cfg.Skills.AdminURL != "" {
		t.Fatalf("http Skills URL accepted in production: %q", cfg.Skills.AdminURL)
	}
	if len(cfg.Problems) != 2 {
		t.Fatalf("problems = %v, want 2", cfg.Problems)
	}
	for _, problem := range cfg.Problems {
		if strings.Contains(problem, "bugsink.internal") || strings.Contains(problem, "skills.internal") {
			t.Fatalf("problem leaked a URL value: %q", problem)
		}
	}
}

func TestLoadConfigAllowsHTTPInTestEnv(t *testing.T) {
	lookup := map[string]string{
		EnvHiveEnv:      "test",
		EnvBugsinkURL:   "http://127.0.0.1:9999/",
		EnvBugsinkToken: "token",
	}
	cfg := LoadConfig(func(key string) (string, bool) { value, ok := lookup[key]; return value, ok })
	state := cfg.BugsinkState()
	if !state.Ready {
		t.Fatalf("Bugsink not ready: %+v", state)
	}
	if cfg.Bugsink.URL != "http://127.0.0.1:9999" {
		t.Fatalf("URL = %q, want trailing slash removed", cfg.Bugsink.URL)
	}
}

func TestLoadConfigRejectsPathOrCredentials(t *testing.T) {
	withUserinfo := "https://" + "user" + ":" + "pw" + "@bugsink.example"
	for _, raw := range []string{
		withUserinfo,
		"https://bugsink.example/api",
		"https://bugsink.example?x=1",
	} {
		cfg := LoadConfig(func(key string) (string, bool) {
			switch key {
			case EnvHiveEnv:
				return "test", true
			case EnvBugsinkURL:
				return raw, true
			}
			return "", false
		})
		if cfg.Bugsink.URL != "" {
			t.Fatalf("URL %q was accepted", raw)
		}
	}
}

func TestSkillsAdminSessionReloginsOnceOn401(t *testing.T) {
	var sessions atomic.Int32
	var reads atomic.Int32
	var currentToken string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin/api/session":
			n := sessions.Add(1)
			currentToken = "tok-" + string(rune('0'+n))
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"` + currentToken + `","expires_at":"2099-01-01T00:00:00Z"}`))
		case "/admin/api/peers":
			if r.Header.Get("Authorization") != "Bearer "+currentToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			// Simulate the upstream losing its in-memory session after the
			// token was cached: the first read is rejected, forcing one
			// re-login, and the second read succeeds.
			if reads.Add(1) == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := NewSkills(SkillsConfig{AdminURL: server.URL, AdminUser: "admin", AdminPass: "pass"})
	peers, err := client.AdminPeers(context.Background())
	if err != nil {
		t.Fatalf("AdminPeers: %v", err)
	}
	if len(peers) != 0 {
		t.Fatalf("peers = %v", peers)
	}
	if got := sessions.Load(); got != 2 {
		t.Fatalf("sessions = %d, want 2 (initial login + one re-login)", got)
	}
}

func TestSkillsRejectsPathTraversalNames(t *testing.T) {
	for _, name := range []string{"a", "A/b", "a//b", "a/b/files", "../x", "a/b?x=1"} {
		if err := ValidateSkillName(name); err == nil {
			t.Fatalf("ValidateSkillName(%q) accepted", name)
		}
	}
	if err := ValidateSkillName("xiaohongshu/xhs-task-cards"); err != nil {
		t.Fatalf("valid name rejected: %v", err)
	}
}
