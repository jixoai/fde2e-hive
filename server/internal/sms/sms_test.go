package sms

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestNormalizePhoneAndMask(t *testing.T) {
	cases := map[string]string{
		"13800138000":       "13800138000",
		"+86 138-0013-8000": "13800138000",
		"8613800138000":     "13800138000",
		"(138) 0013 8000":   "13800138000",
	}
	for raw, want := range cases {
		got, err := NormalizePhone(raw)
		if err != nil || got != want {
			t.Errorf("NormalizePhone(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, bad := range []string{"", "12345", "12800138000", "1380013800a", "+0 12345678", "+1234567"} {
		if _, err := NormalizePhone(bad); err == nil {
			t.Errorf("NormalizePhone(%q) accepted", bad)
		}
	}
	if got, err := NormalizePhone("+1 415 555 0100"); err != nil || got != "+14155550100" {
		t.Errorf("intl normalize = %q, %v", got, err)
	}
	if got, err := NormalizePhone("+86 13800138000"); err != nil || got != "13800138000" {
		t.Errorf("+86 normalize = %q, %v", got, err)
	}
	if got := MaskPhone("13800138000"); got != "138****8000" {
		t.Errorf("MaskPhone = %q", got)
	}
	hash, err := HashPhone("test-secret-0123456789abcdef", "13800138000")
	if err != nil || len(hash) != 64 {
		t.Errorf("HashPhone = %q, %v (want 64 hex chars)", hash, err)
	}
	if _, err := HashPhone("", "13800138000"); err == nil {
		t.Errorf("HashPhone with empty secret should fail")
	}
	if plain, _ := HashPhone("test-secret-0123456789abcdef", "13800138000"); plain == fmt.Sprintf("%x", sha256.Sum256([]byte("13800138000"))) {
		t.Errorf("HashPhone must be keyed, not bare sha256(phone)")
	}
}

func TestTemplateValidationStandardDialect(t *testing.T) {
	valid, verr := ParseTemplate(TemplateInput{
		Category: CategoryOTP,
		Content:  "【Hive】您的验证码是{{code}}，5分钟内有效，请勿泄露。",
	})
	if verr != nil {
		t.Fatalf("valid OTP rejected: %v", verr)
	}
	if len(valid) != 1 || valid[0].Key != "code" {
		t.Fatalf("variables = %v", valid)
	}
	rendered, err := RenderTemplate("【Hive】您的验证码是{{code}}，5分钟内有效，请勿泄露。", valid, map[string]string{"code": "123456"})
	if err != nil || !strings.Contains(rendered, "123456") {
		t.Fatalf("render = %q, %v", rendered, err)
	}
	if _, err := RenderTemplate("【Hive】您的验证码是{{code}}", valid, map[string]string{}); err == nil {
		t.Error("missing param accepted")
	}
	if _, err := RenderTemplate("【Hive】您的验证码是{{code}}", valid, map[string]string{"code": "1", "extra": "2"}); err == nil {
		t.Error("unknown param accepted")
	}

	invalid := []TemplateInput{
		{Category: CategoryOTP, Content: "您的{{code}}{{code2}}"},
		{Category: CategoryOTP, Content: "您的验证码是{{a}}{{b}}"},
		{Category: CategoryNotification, Content: "{{a}}{{b}}"},
		{Category: CategoryNotification, Content: "hello {{1code}}"},
		{Category: CategoryOTP, Content: "您的{{code}}{{code2}}"},
		{Category: CategoryNotification, Content: "通知 {{a}} 与 {{a}}"},
		{Category: CategoryNotification, Content: "{{only}}"},
		{Category: CategoryNotification, Content: "hello {{unclosed"},
		{Category: CategoryMarketing, Content: "促销进行中"},
		{Category: CategoryBad(), Content: "hello"},
	}
	for _, in := range invalid {
		if _, err := ParseTemplate(in); err == nil {
			t.Errorf("invalid template accepted: %+v", in)
		}
	}

	// Marketing must end with opt-out and OTP with an OTP keyword.
	if _, err := ParseTemplate(TemplateInput{Category: CategoryMarketing, Content: "会员{{name}}专享优惠，拒收请回复R"}); err != nil {
		t.Errorf("valid marketing rejected: %v", err)
	}
}

func CategoryBad() string { return "bogus" }

func TestAliyunSignKnownVector(t *testing.T) {
	// Compute against the documented RPC example shape; verify deterministic
	// output and that query encoding follows the special-char rules.
	params := map[string]string{
		"Action":          "SendSms",
		"Version":         "2017-05-25",
		"AccessKeyId":     "testid",
		"Timestamp":       "2026-01-01T00:00:00Z",
		"SignatureNonce":  "abc",
		"SignatureMethod": "HMAC-SHA1",
		"PhoneNumbers":    "+86 13800138000",
		"TemplateParam":   `{"code":"123456"}`,
	}
	sig := AliyunSign(params, "secret")
	if sig == "" {
		t.Fatal("empty signature")
	}
	if sig != AliyunSign(params, "secret") {
		t.Fatal("signature not deterministic")
	}
	if sig == AliyunSign(params, "other-secret") {
		t.Fatal("signature ignores secret")
	}
	if got := aliyunPercentEncode("a b*()~!'"); got != "a%20b%2A%28%29~%21%27" {
		t.Errorf("percent encode = %q", got)
	}
}

func TestAliyunSendAndQueryStatus(t *testing.T) {
	var seen url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		seen = r.PostForm
		switch seen.Get("Action") {
		case "SendSms":
			_, _ = w.Write([]byte(`{"Code":"OK","Message":"OK","BizId":"biz-1","RequestId":"req-1"}`))
		case "QuerySendDetails":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code": "OK", "RequestId": "req-2",
				"SmsSendDetailDTOs": map[string]any{"SmsSendDetailDTO": []map[string]any{
					{"PhoneNum": "13800138000", "SendStatus": 3, "ErrCode": "DELIVERED", "OutId": "o1"},
				}},
			})
		case "QuerySmsSignList":
			_, _ = w.Write([]byte(`{"Code":"OK","SmsSignList":{"SmsSign":[]}}`))
		default:
			t.Errorf("unexpected action %q", seen.Get("Action"))
			http.Error(w, "bad", 400)
		}
	}))
	defer srv.Close()

	p := &AliyunProvider{
		HTTPClient: srv.Client(),
		Now:        func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) },
	}
	cfg := Config{Endpoint: srv.URL + "/", AccessKeyID: "ak", AccessKeySecret: "sk", RegionID: "cn-hangzhou"}
	res, err := p.Send(context.Background(), SendRequest{
		To: "13800138000", SignName: "Hive", TemplateCode: "SMS_1",
		TemplateParam: map[string]string{"code": "123456"}, OutID: "req-out",
	}, cfg)
	if err != nil {
		t.Fatalf("Send error: %v", err)
	}
	if !res.Accepted || res.ProviderMsgID != "biz-1" || res.ProviderReqID != "req-1" {
		t.Fatalf("Send result = %+v", res)
	}
	if seen.Get("PhoneNumbers") != "13800138000" || seen.Get("Signature") == "" || seen.Get("TemplateParam") != `{"code":"123456"}` {
		t.Fatalf("sent params = %v", seen)
	}

	status, err := p.QueryStatus(context.Background(), QueryStatusRequest{
		To: "13800138000", ProviderMsgID: "biz-1", SendDate: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}, cfg)
	if err != nil {
		t.Fatalf("QueryStatus error: %v", err)
	}
	if !status.Found || status.Status != StatusDelivered {
		t.Fatalf("status = %+v", status)
	}
	if err := p.Check(context.Background(), cfg); err != nil {
		t.Fatalf("Check error: %v", err)
	}
}

func TestAliyunProviderRejectsMissingOKCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"RequestId":"r","BizId":"b"}`))
	}))
	defer srv.Close()
	p := &AliyunProvider{HTTPClient: srv.Client()}
	cfg := Config{Endpoint: srv.URL, AccessKeyID: "ak", AccessKeySecret: "sk"}
	if err := p.Check(context.Background(), cfg); err == nil {
		t.Fatalf("Check accepted HTTP 200 without Code=OK")
	}
	res, err := p.Send(context.Background(), SendRequest{To: "13800138000", TemplateCode: "SMS_x"}, cfg)
	if err != nil {
		t.Fatalf("Send returned transport-like error: %v", err)
	}
	if res.Accepted || res.ErrorCode != "invalid_response" {
		t.Fatalf("Send result = %+v, want rejected invalid_response", res)
	}
}

func TestAliyunProviderErrorMapping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Code":"isv.SMS_TEMPLATE_ILLEGAL","Message":"template illegal","RequestId":"r"}`))
	}))
	defer srv.Close()
	p := &AliyunProvider{HTTPClient: srv.Client()}
	cfg := Config{Endpoint: srv.URL, AccessKeyID: "ak", AccessKeySecret: "sk"}
	res, err := p.Send(context.Background(), SendRequest{To: "13800138000", TemplateCode: "SMS_x"}, cfg)
	if err != nil {
		t.Fatalf("Send returned transport-like error: %v", err)
	}
	if res.Accepted || res.ErrorCode != "isv.SMS_TEMPLATE_ILLEGAL" || res.ErrorMessage == "" {
		t.Fatalf("failure result = %+v", res)
	}
	if strings.Contains(res.ErrorMessage, "template illegal") {
		t.Errorf("provider error echoed raw upstream Message: %q", res.ErrorMessage)
	}
}
