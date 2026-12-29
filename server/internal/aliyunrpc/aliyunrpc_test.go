package aliyunrpc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAliyunRPCSignKnownVectorAndEncode(t *testing.T) {
	params := map[string]string{
		"Action":          "GetCallerIdentity",
		"Version":         "2015-04-01",
		"AccessKeyId":     "testid",
		"Timestamp":       "2026-01-01T00:00:00Z",
		"SignatureNonce":  "abc",
		"SignatureMethod": "HMAC-SHA1",
		"PhoneNumbers":    "+86 13800138000",
		"TemplateParam":   `{"code":"123456"}`,
	}
	sig := Sign(params, "secret")
	if sig == "" {
		t.Fatal("empty signature")
	}
	if sig != Sign(params, "secret") {
		t.Fatal("signature not deterministic")
	}
	if sig == Sign(params, "other-secret") {
		t.Fatal("signature ignores secret")
	}
	if got := PercentEncode("a b*()~!'"); got != "a%20b%2A%28%29~%21%27" {
		t.Errorf("percent encode = %q", got)
	}
}

func TestAliyunRPCCallPostsSignedFormBody(t *testing.T) {
	var (
		method    string
		ct        string
		body      string
		queryArgs string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		ct = r.Header.Get("Content-Type")
		queryArgs = r.URL.RawQuery
		buf := make([]byte, r.ContentLength)
		if _, err := r.Body.Read(buf); err != nil && err.Error() != "EOF" {
			t.Errorf("read body: %v", err)
		}
		body = string(buf)
		_, _ = w.Write([]byte(`{"Code":"OK","RequestId":"r-1"}`))
	}))
	defer srv.Close()
	cfg := Config{
		Endpoint:        srv.URL + "/",
		AccessKeyID:     "ak",
		AccessKeySecret: "sk",
		HTTPClient:      srv.Client(),
		Now:             func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) },
		RequireOK:       true,
	}
	env, err := Call(context.Background(), "QuerySmsSignList", "2017-05-25", map[string]string{"PageSize": "1"}, cfg)
	if err != nil {
		t.Fatalf("Call error: %v", err)
	}
	if env.Code != "OK" || env.RequestID != "r-1" {
		t.Fatalf("envelope = %+v", env)
	}
	if method != http.MethodPost {
		t.Errorf("method = %q, want POST", method)
	}
	if ct != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q", ct)
	}
	if queryArgs != "" {
		t.Errorf("query was not empty: %q", queryArgs)
	}
	for _, want := range []string{"Action=QuerySmsSignList", "Version=2017-05-25", "Signature=", "SignatureMethod=HMAC-SHA1"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q: %s", want, body)
		}
	}
}

func TestAliyunRPCCallerIdentitySuccess(t *testing.T) {
	var seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		seenBody = string(buf)
		_, _ = w.Write([]byte(`{"AccountId":"1234567890","UserId":"u-1","Arn":"acs:ram::1234567890:user/hive","IdentityType":"RAMUser","PrincipalId":"p-1","RequestId":"req-sts"}`))
	}))
	defer srv.Close()
	identity, err := GetCallerIdentity(context.Background(), Config{
		Endpoint:        srv.URL,
		AccessKeyID:     "ak",
		AccessKeySecret: "sk",
		HTTPClient:      srv.Client(),
	})
	if err != nil {
		t.Fatalf("GetCallerIdentity error: %v", err)
	}
	if identity.AccountID != "1234567890" || identity.ARN == "" || identity.RequestID != "req-sts" {
		t.Errorf("identity = %+v", identity)
	}
	if !strings.Contains(seenBody, "Action=GetCallerIdentity") || !strings.Contains(seenBody, "Version=2015-04-01") {
		t.Errorf("sts body = %s", seenBody)
	}
	if strings.Contains(seenBody, "RegionId") {
		t.Errorf("STS call must not carry RegionId: %s", seenBody)
	}
}

func TestAliyunRPCCallerIdentityErrorsDoNotEchoUpstreamMessage(t *testing.T) {
	rawMsg := "RAW-UPSTREAM-SECRET-DETAIL"
	cases := []struct {
		name   string
		status int
		body   string
		code   string
		want   string
	}{
		{"denied", http.StatusForbidden, `{"Code":"isp.RAM_PERMISSION_DENY","Message":"` + rawMsg + `"}`, "isp.RAM_PERMISSION_DENY", "AccessKey 权限不足"},
		{"method", http.StatusForbidden, `{"Code":"UnsupportedHTTPMethod","Message":"` + rawMsg + `"}`, "UnsupportedHTTPMethod", "阿里云接口不支持该请求方法"},
		{"nonjson", http.StatusOK, `<html>` + rawMsg + `</html>`, "invalid_response", "阿里云服务响应异常"},
		{"empty account", http.StatusOK, `{"UserId":"u"}`, "invalid_response", "阿里云服务响应异常"},
		{"200 arbitrary code", http.StatusOK, `{"Code":"<script>RAW-UPSTREAM-CODE</script>","AccountId":"1"}`, "provider_error", "阿里云拒绝请求"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			_, err := GetCallerIdentity(context.Background(), Config{
				Endpoint: srv.URL, AccessKeyID: "ak", AccessKeySecret: "sk", HTTPClient: srv.Client(),
			})
			if err == nil {
				t.Fatal("expected error")
			}
			var ae *Error
			if !errors.As(err, &ae) {
				t.Fatalf("error type = %T", err)
			}
			if ae.Code != tc.code || ae.Message != tc.want {
				t.Errorf("error = %+v, want code %q message %q", ae, tc.code, tc.want)
			}
			if strings.Contains(err.Error(), rawMsg) {
				t.Errorf("error echoed upstream message: %v", err)
			}
		})
	}
}

func TestAliyunRPCCallDoesNotFollowRedirects(t *testing.T) {
	hits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"Code":"OK"}`))
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusFound)
	}))
	defer redirector.Close()
	_, err := GetCallerIdentity(context.Background(), Config{
		Endpoint: redirector.URL, AccessKeyID: "ak", AccessKeySecret: "sk", HTTPClient: redirector.Client(),
	})
	if err == nil {
		t.Fatal("redirect should surface as an error")
	}
	if hits != 0 {
		t.Errorf("redirect followed: target hits = %d", hits)
	}
}

func TestAliyunRPCNormalizesUnknownUpstreamCodes(t *testing.T) {
	if got := NormalizeCode("isv.SMS_TEMPLATE_ILLEGAL"); got != "isv.SMS_TEMPLATE_ILLEGAL" {
		t.Errorf("known code changed: %q", got)
	}
	if got := NormalizeCode(""); got != "" {
		t.Errorf("empty code = %q, want empty", got)
	}
	for _, bad := range []string{"<script>alert(1)</script>", strings.Repeat("x", 65), "has space", "上游拒绝"} {
		if got := NormalizeCode(bad); got != "provider_error" {
			t.Errorf("NormalizeCode(%q) = %q, want provider_error", bad, got)
		}
	}
	raw := "<script>RAW-UPSTREAM-CODE</script>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"Code":"` + raw + `","Message":"RAW-UPSTREAM-MSG"}`))
	}))
	defer srv.Close()
	_, err := Call(context.Background(), "SendSms", "2017-05-25", nil, Config{
		Endpoint: srv.URL, AccessKeyID: "ak", AccessKeySecret: "sk", HTTPClient: srv.Client(), RequireOK: true,
	})
	if err == nil {
		t.Fatal("expected error")
	}
	var ae *Error
	if !errors.As(err, &ae) {
		t.Fatalf("error type = %T", err)
	}
	if ae.Code != "provider_error" || ae.Message != ErrorText("provider_error") {
		t.Errorf("error = %+v", ae)
	}
	if strings.Contains(err.Error(), "RAW-UPSTREAM") {
		t.Errorf("error echoed upstream code text: %v", err)
	}
}

func TestAliyunRPCCallKeepsRawDespiteRawKeyInResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Code":"OK","RequestId":"r-raw","Raw":{"hijack":true}}`))
	}))
	defer srv.Close()
	env, err := Call(context.Background(), "DescribeDomains", "2015-01-09", nil, Config{
		Endpoint: srv.URL, AccessKeyID: "ak", AccessKeySecret: "sk", HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("Call error: %v", err)
	}
	if !strings.Contains(string(env.Raw), `"Code":"OK"`) {
		t.Errorf("Envelope.Raw was overwritten by response field: %s", env.Raw)
	}
	if env.Code != "OK" || env.RequestID != "r-raw" {
		t.Errorf("envelope = %+v", env)
	}
}
