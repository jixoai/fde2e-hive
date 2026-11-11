package apps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testClient() *Client {
	client := NewClient()
	client.retryDelay = 0
	return client
}

func TestClientReadRetriesOnceOn5xx(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	client := testClient()
	var out struct {
		OK bool `json:"ok"`
	}
	if err := client.DoJSON(context.Background(), http.MethodGet, server.URL, nil, nil, &out); err != nil {
		t.Fatalf("DoJSON: %v", err)
	}
	if !out.OK {
		t.Fatalf("out = %+v, want ok", out)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls = %d, want 2 (one retry)", got)
	}
}

func TestClientWriteDoesNotRetry(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := testClient()
	err := client.DoJSON(context.Background(), http.MethodPost, server.URL, nil, []byte(`{}`), nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Kind != KindUnavailable {
		t.Fatalf("kind = %v, want KindUnavailable", err.Kind)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1 (writes are not retried)", got)
	}
}

func TestClientStatusMapping(t *testing.T) {
	cases := []struct {
		status    int
		header    http.Header
		wantKind  Kind
		wantRetry time.Duration
		bodyToken string
	}{
		{http.StatusUnauthorized, nil, KindDenied, 0, "invalid token secret-value"},
		{http.StatusForbidden, nil, KindDenied, 0, "forbidden secret-value"},
		{http.StatusNotFound, nil, KindNotFound, 0, "not found secret-value"},
		{http.StatusBadRequest, nil, KindBadRequest, 0, "bad request secret-value"},
		{http.StatusTooManyRequests, http.Header{"Retry-After": {"7"}}, KindRateLimited, 7 * time.Second, "slow down secret-value"},
		{http.StatusInternalServerError, nil, KindUnavailable, 0, "boom secret-value"},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for key, values := range tc.header {
					for _, value := range values {
						w.Header().Add(key, value)
					}
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"detail":"` + tc.bodyToken + `"}`))
			}))
			defer server.Close()

			err := testClient().DoJSON(context.Background(), http.MethodGet, server.URL, nil, nil, nil)
			if err == nil {
				t.Fatal("expected error")
			}
			if err.Kind != tc.wantKind {
				t.Fatalf("kind = %v, want %v", err.Kind, tc.wantKind)
			}
			if err.RetryAfter != tc.wantRetry {
				t.Fatalf("retryAfter = %v, want %v", err.RetryAfter, tc.wantRetry)
			}
			if strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Summary, "secret-value") {
				t.Fatalf("upstream body leaked into error: %v", err)
			}
		})
	}
}

func TestClientRejectsOversizedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"padding":"` + strings.Repeat("x", 256) + `"}`))
	}))
	defer server.Close()

	client := testClient()
	client.maxJSONBytes = 32
	err := client.DoJSON(context.Background(), http.MethodGet, server.URL, nil, nil, nil)
	if err == nil || err.Kind != KindUnavailable {
		t.Fatalf("err = %v, want KindUnavailable", err)
	}
	if !strings.Contains(err.Summary, "大小上限") {
		t.Fatalf("summary = %q, want size-limit phrase", err.Summary)
	}
}

func TestClientRejectsInvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{not json`))
	}))
	defer server.Close()

	err := testClient().DoJSON(context.Background(), http.MethodGet, server.URL, nil, nil, &struct{}{})
	if err == nil || err.Kind != KindUnavailable {
		t.Fatalf("err = %v, want KindUnavailable", err)
	}
	if !strings.Contains(err.Summary, "JSON") {
		t.Fatalf("summary = %q, want JSON phrase", err.Summary)
	}
}

func TestClientDoesNotFollowRedirects(t *testing.T) {
	var followed atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed.Add(1)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer source.Close()

	err := testClient().DoJSON(context.Background(), http.MethodGet, source.URL, nil, nil, nil)
	if err == nil || err.Kind != KindBadRequest {
		t.Fatalf("err = %v, want KindBadRequest", err)
	}
	if followed.Load() != 0 {
		t.Fatalf("redirect was followed %d times", followed.Load())
	}
}

func TestClientTimeoutClassifiedAsUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := testClient().DoJSON(ctx, http.MethodGet, server.URL, nil, nil, nil)
	if err == nil || err.Kind != KindUnavailable {
		t.Fatalf("err = %v, want KindUnavailable", err)
	}
}

func TestParseRetryAfterHTTPDateIsClamped(t *testing.T) {
	when := time.Now().Add(10 * time.Minute).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(when); got != 5*time.Minute {
		t.Fatalf("parseRetryAfter(%q) = %v, want 5m clamp", when, got)
	}
	if got := parseRetryAfter("junk"); got != 0 {
		t.Fatalf("parseRetryAfter(junk) = %v, want 0", got)
	}
}
