package ucloudrpc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestSignOfficialVector pins the UCloud official signature vector: PublicKey
// itself participates in the signed string, parameters sort by name and the
// secret is appended before SHA1 hex.
func TestSignOfficialVector(t *testing.T) {
	params := map[string]string{
		"PublicKey": "ucloudsomeone@example.com1296235120854146120",
		"Action":    "DescribeUHostInstance",
		"Region":    "cn-bj2",
		"Limit":     "10",
	}
	got := Sign(params, "46f09bb9fab4f12dfc160dae12273d5332b5debe")
	want := "cba5cf5ec4d4233d206b1b54951e3787350a642f"
	if got != want {
		t.Fatalf("Sign() = %s, want %s", got, want)
	}
}

func TestFormatValue(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{true, "true"},
		{false, "false"},
		{float64(42.0), "42"},
		{float64(42.5), "42.5"},
		{10, "10"},
		{int64(7), "7"},
		{"cn-bj2", "cn-bj2"},
	}
	for _, tc := range cases {
		if got := FormatValue(tc.in); got != tc.want {
			t.Errorf("FormatValue(%#v) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// SignValues formats the same way as the wire values.
	got := SignValues(map[string]any{"PublicKey": "ucloudsomeone@example.com1296235120854146120", "Action": "DescribeUHostInstance", "Region": "cn-bj2", "Limit": 10}, "46f09bb9fab4f12dfc160dae12273d5332b5debe")
	if got != "cba5cf5ec4d4233d206b1b54951e3787350a642f" {
		t.Fatalf("SignValues() = %s", got)
	}
}

func TestAllowedActionsWhitelist(t *testing.T) {
	for _, want := range []string{
		"GetRegion", "DescribeULHostInstance", "DescribeUHostInstance",
		"StartULHostInstance", "StopULHostInstance", "RebootULHostInstance",
		"StartUHostInstance", "StopUHostInstance", "RebootUHostInstance",
	} {
		if !AllowedAction(want) {
			t.Errorf("%s should be allowed", want)
		}
	}
	for _, denied := range []string{
		"CreateULHostInstance", "TerminateULHostInstance", "ReinstallULHostInstance",
		"ResetULHostInstancePassword", "CreateUHostInstance", "TerminateUHostInstance",
		"ResizeUHostInstance", "AllocateEIP", "CreateFirewall", "DeleteFirewall",
	} {
		if AllowedAction(denied) {
			t.Errorf("%s must not be in the V1 whitelist", denied)
		}
	}
	if !IsReadOnlyAction("DescribeUHostInstance") || IsReadOnlyAction("StopUHostInstance") || IsReadOnlyAction("GetRegion") == false {
		t.Error("read-only action classification drifted")
	}
}

func TestCallSignsParametersAndSendsForm(t *testing.T) {
	var gotForm map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			t.Errorf("unexpected request %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		if r.URL.RawQuery != "" {
			t.Errorf("credentials leaked into URL query: %q", r.URL.RawQuery)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		gotForm = map[string][]string{}
		for k := range r.PostForm {
			gotForm[k] = r.PostForm[k]
		}
		_, _ = w.Write([]byte(`{"RetCode":0,"Action":"DescribeUHostInstanceResponse","TotalCount":0,"UHostSet":[]}`))
	}))
	defer srv.Close()

	client := NewClient(Config{BaseURL: srv.URL, PublicKey: "fake-public-key", PrivateKey: "fake-private-key"})
	if _, err := client.Call(context.Background(), "DescribeUHostInstance", map[string]string{"Region": "cn-bj2", "Limit": "10"}); err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	if got := gotForm["PublicKey"]; len(got) != 1 || got[0] != "fake-public-key" {
		t.Errorf("PublicKey param = %v", got)
	}
	if got := gotForm["Action"]; len(got) != 1 || got[0] != "DescribeUHostInstance" {
		t.Errorf("Action param = %v", got)
	}
	// The signature sent on the wire must match the parameter set as sent.
	verify := map[string]string{}
	for k, v := range gotForm {
		verify[k] = v[0]
	}
	sig := verify["Signature"]
	delete(verify, "Signature")
	if want := Sign(verify, "fake-private-key"); sig != want {
		t.Errorf("wire signature mismatch: got %s want %s", sig, want)
	}
	if _, ok := gotForm["PrivateKey"]; ok {
		t.Error("PrivateKey must never be sent as a parameter")
	}
}

func TestCallRetCodeMappingHidesUpstreamMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"RetCode":171,"Action":"DescribeUHostInstanceResponse","Message":"RAW-UPSTREAM-DETAIL secret-ish"}`))
	}))
	defer srv.Close()

	client := NewClient(Config{BaseURL: srv.URL, PublicKey: "fk", PrivateKey: "fs"})
	_, err := client.Call(context.Background(), "DescribeUHostInstance", map[string]string{"Region": "cn-bj2"})
	var rpcErr *Error
	if !errors.As(err, &rpcErr) {
		t.Fatalf("error = %v, want *Error", err)
	}
	if rpcErr.Code != "retcode_171" || rpcErr.RetCode != 171 {
		t.Errorf("code/retcode = %s/%d, want retcode_171/171", rpcErr.Code, rpcErr.RetCode)
	}
	if rpcErr.Message != "UCloud 凭证校验失败" {
		t.Errorf("message = %q, want fixed text", rpcErr.Message)
	}
	if strings.Contains(rpcErr.Error(), "RAW-UPSTREAM-DETAIL") {
		t.Errorf("error leaks upstream message: %v", rpcErr)
	}
	if rpcErr.Retryable {
		t.Error("RetCode 171 must not be retryable")
	}
}

func TestCallInvalidJSONAndMissingRetCode(t *testing.T) {
	for name, body := range map[string]string{
		"not-json":   "<html>oops</html>",
		"no-retcode": `{"Action":"DescribeUHostInstanceResponse"}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			client := NewClient(Config{BaseURL: srv.URL, PublicKey: "fk", PrivateKey: "fs"})
			_, err := client.Call(context.Background(), "DescribeUHostInstance", nil)
			var rpcErr *Error
			if !errors.As(err, &rpcErr) || rpcErr.Code != "invalid_response" {
				t.Fatalf("error = %v, want invalid_response", err)
			}
		})
	}
}

func TestCallRefusesRedirectAndOversizeBody(t *testing.T) {
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://example.invalid/")
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()
	client := NewClient(Config{BaseURL: redirect.URL, PublicKey: "fk", PrivateKey: "fs"})
	_, err := client.Call(context.Background(), "GetRegion", nil)
	var rpcErr *Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "http_302" {
		t.Fatalf("redirect error = %v, want http_302 (not followed)", err)
	}

	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"RetCode":0,"Pad":"` + strings.Repeat("x", MaxResponseBytes) + `"}`))
	}))
	defer big.Close()
	client = NewClient(Config{BaseURL: big.URL, PublicKey: "fk", PrivateKey: "fs"})
	_, err = client.Call(context.Background(), "GetRegion", nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != "response_too_large" {
		t.Fatalf("oversize error = %v, want response_too_large", err)
	}
}

func TestCallTimeout(t *testing.T) {
	blocked := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-blocked:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(blocked)

	client := NewClient(Config{
		BaseURL: srv.URL, PublicKey: "fk", PrivateKey: "fs",
		HTTPClient: &http.Client{Timeout: 80 * time.Millisecond},
	})
	_, err := client.Call(context.Background(), "DescribeUHostInstance", nil)
	var rpcErr *Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "timeout" || !rpcErr.Retryable {
		t.Fatalf("timeout error = %v, want retryable timeout", err)
	}
}

func TestReadRetryAndNoRetryForWrites(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"RetCode":0}`))
	}))
	defer srv.Close()
	sleeps := 0
	client := NewClient(Config{
		BaseURL: srv.URL, PublicKey: "fk", PrivateKey: "fs",
		RetryBackoff: time.Millisecond,
		Sleep: func(context.Context, time.Duration) error {
			sleeps++
			return nil
		},
	})
	// Read-only: initial + 2 retries on 429.
	_, err := client.Call(context.Background(), "DescribeUHostInstance", nil)
	var rpcErr *Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "http_429" {
		t.Fatalf("read error = %v", err)
	}
	if hits != 3 || sleeps != 2 {
		t.Errorf("read retries: hits=%d sleeps=%d, want 3/2", hits, sleeps)
	}

	// Lifecycle write: exactly one request, no retry, no backoff.
	hits, sleeps = 0, 0
	_, err = client.Call(context.Background(), "StartULHostInstance", map[string]string{"ULHostId": "ulhost-1", "Region": "hk"})
	if !errors.As(err, &rpcErr) || rpcErr.Code != "http_429" {
		t.Fatalf("write error = %v", err)
	}
	if hits != 1 || sleeps != 0 {
		t.Errorf("write retries: hits=%d sleeps=%d, want 1/0", hits, sleeps)
	}

	// Server error on read succeeds after backoff.
	hits = 0
	var calls int32
	flaky := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`bad gateway`))
			return
		}
		_, _ = w.Write([]byte(`{"RetCode":0,"Action":"GetRegionResponse","Regions":[]}`))
	}))
	defer flaky.Close()
	client = NewClient(Config{BaseURL: flaky.URL, PublicKey: "fk", PrivateKey: "fs", Sleep: func(context.Context, time.Duration) error { return nil }})
	resp, err := client.Call(context.Background(), "GetRegion", nil)
	if err != nil || resp == nil || resp.RetCode != 0 {
		t.Fatalf("flaky read error = %v resp=%v", err, resp)
	}
	if calls != 2 {
		t.Errorf("flaky read calls = %d, want 2", calls)
	}
}

func TestCallRejectsUnknownActionAndMissingCredentials(t *testing.T) {
	var hit int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit++
		_, _ = w.Write([]byte(`{"RetCode":0}`))
	}))
	defer srv.Close()
	client := NewClient(Config{BaseURL: srv.URL, PublicKey: "fk", PrivateKey: "fs"})
	_, err := client.Call(context.Background(), "TerminateUHostInstance", map[string]string{"UHostId": "x"})
	var rpcErr *Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "action_not_allowed" {
		t.Fatalf("unknown action error = %v", err)
	}
	if hit != 0 {
		t.Error("disallowed action must not reach the network")
	}
	client = NewClient(Config{BaseURL: srv.URL})
	_, err = client.Call(context.Background(), "GetRegion", nil)
	if !errors.As(err, &rpcErr) || rpcErr.Code != "missing_credentials" {
		t.Fatalf("missing credentials error = %v", err)
	}
	if hit != 0 {
		t.Error("missing credentials must not reach the network")
	}
}

func TestDefaultBaseURLIsFixedProductionHost(t *testing.T) {
	if got := NewClient(Config{}).baseURL(); got != "https://api.ucloud.cn" {
		t.Fatalf("default base URL = %q, want https://api.ucloud.cn", got)
	}
}
