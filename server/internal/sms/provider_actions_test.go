package sms

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newAliyunActionServer(t *testing.T, respond func(action string, form url.Values) (status int, body string)) (*httptest.Server, *url.Values) {
	t.Helper()
	seen := &url.Values{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		action := r.PostForm.Get("Action")
		seen.Set("Action", action)
		status, body := respond(action, r.PostForm)
		if status != 0 && status != http.StatusOK {
			w.WriteHeader(status)
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, seen
}

func actionProvider(srv *httptest.Server) (*AliyunProvider, Config) {
	return &AliyunProvider{
		HTTPClient: srv.Client(),
		Now:        func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) },
	}, Config{
		Endpoint: srv.URL + "/", AccessKeyID: "ak", AccessKeySecret: "sk", RegionID: "cn-hangzhou",
	}
}

func TestAliyunSubmitSignatureParamsAndShape(t *testing.T) {
	var captured url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		captured = r.PostForm
		if r.PostForm.Get("Action") != "CreateSmsSign" {
			t.Errorf("action = %q, want CreateSmsSign", r.PostForm.Get("Action"))
		}
		_, _ = w.Write([]byte(`{"Code":"OK","Message":"OK","SignName":"Hive","RequestId":"r-sign"}`))
	}))
	t.Cleanup(srv.Close)
	p, cfg := actionProvider(srv)
	signType := 1
	res, err := p.SubmitSignature(context.Background(), SignatureSubmitRequest{
		SignName: "Hive", SignSource: 3, QualificationID: 12345, SignType: &signType, Remark: "官网签名",
	}, cfg)
	if err != nil {
		t.Fatalf("SubmitSignature error: %v", err)
	}
	if res.SignName != "Hive" || res.RequestID != "r-sign" {
		t.Errorf("SubmitSignature result = %+v", res)
	}
	if captured.Get("SignName") != "Hive" || captured.Get("SignSource") != "3" ||
		captured.Get("QualificationId") != "12345" || captured.Get("SignType") != "1" ||
		captured.Get("Remark") != "官网签名" || captured.Get("Version") != aliyunAPIVersion {
		t.Errorf("CreateSmsSign params = %v", captured)
	}

	// Optional signType/remark are omitted when absent.
	srv2, _ := newAliyunActionServer(t, func(_ string, form url.Values) (int, string) {
		if form.Get("SignType") != "" || form.Get("Remark") != "" {
			t.Errorf("optional params sent: %v", form)
		}
		return http.StatusOK, `{"Code":"OK","SignName":"Hive","RequestId":"r2"}`
	})
	p2, cfg2 := actionProvider(srv2)
	if _, err := p2.SubmitSignature(context.Background(), SignatureSubmitRequest{
		SignName: "Hive", SignSource: 0, QualificationID: 7,
	}, cfg2); err != nil {
		t.Fatalf("SubmitSignature minimal error: %v", err)
	}
}

func TestAliyunResubmitSignatureUsesUpdateAction(t *testing.T) {
	var captured url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		captured = r.PostForm
		if r.PostForm.Get("Action") != "UpdateSmsSign" {
			t.Errorf("action = %q, want UpdateSmsSign", r.PostForm.Get("Action"))
		}
		_, _ = w.Write([]byte(`{"Code":"OK","Message":"OK","SignName":"Hive","RequestId":"r-up"}`))
	}))
	t.Cleanup(srv.Close)
	p, cfg := actionProvider(srv)
	res, err := p.ResubmitSignature(context.Background(), SignatureSubmitRequest{
		SignName: "Hive", SignSource: 3, QualificationID: 12345, Remark: "补充材料",
	}, cfg)
	if err != nil {
		t.Fatalf("ResubmitSignature error: %v", err)
	}
	if res.SignName != "Hive" || res.RequestID != "r-up" {
		t.Errorf("ResubmitSignature result = %+v", res)
	}
	if captured.Get("Action") != "UpdateSmsSign" || captured.Get("SignName") != "Hive" ||
		captured.Get("SignSource") != "3" || captured.Get("QualificationId") != "12345" ||
		captured.Get("Remark") != "补充材料" || captured.Get("Version") != aliyunAPIVersion {
		t.Errorf("UpdateSmsSign params = %v", captured)
	}
	if _, err := p.ResubmitSignature(context.Background(), SignatureSubmitRequest{SignName: "Hive"}, cfg); err != nil {
		t.Fatalf("ResubmitSignature minimal error: %v", err)
	}
	if captured.Get("Action") != "UpdateSmsSign" {
		t.Errorf("resubmit action = %q", captured.Get("Action"))
	}
	// Missing SignName/RequestId on the Update response is invalid_response.
	srvEmpty, _ := newAliyunActionServer(t, func(string, url.Values) (int, string) {
		return http.StatusOK, `{"Code":"OK","Message":"OK"}`
	})
	pEmpty, cfgEmpty := actionProvider(srvEmpty)
	if _, err := pEmpty.ResubmitSignature(context.Background(), SignatureSubmitRequest{SignName: "Hive"}, cfgEmpty); err == nil {
		t.Fatal("empty UpdateSmsSign response accepted")
	}
}

func TestAliyunResubmitTemplateUsesUpdateAction(t *testing.T) {
	var captured url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		captured = r.PostForm
		if r.PostForm.Get("Action") != "UpdateSmsTemplate" {
			t.Errorf("action = %q, want UpdateSmsTemplate", r.PostForm.Get("Action"))
		}
		_, _ = w.Write([]byte(`{"Code":"OK","Message":"OK","TemplateCode":"SMS_OLD","RequestId":"r-ut"}`))
	}))
	t.Cleanup(srv.Close)
	p, cfg := actionProvider(srv)
	res, err := p.ResubmitTemplate(context.Background(), TemplateSubmitRequest{
		TemplateCode: "SMS_OLD", TemplateName: "验证码", TemplateContent: "您的验证码是${code}",
		TemplateType: 0, RelatedSignName: "Hive", Remark: "已修改", TemplateRule: `{"code":"numberCaptcha"}`,
	}, cfg)
	if err != nil {
		t.Fatalf("ResubmitTemplate error: %v", err)
	}
	if res.TemplateCode != "SMS_OLD" {
		t.Errorf("TemplateCode = %q", res.TemplateCode)
	}
	if captured.Get("TemplateCode") != "SMS_OLD" || captured.Get("TemplateName") != "验证码" ||
		captured.Get("TemplateContent") != "您的验证码是${code}" || captured.Get("TemplateType") != "0" ||
		captured.Get("RelatedSignName") != "Hive" || captured.Get("Remark") != "已修改" ||
		captured.Get("TemplateRule") != `{"code":"numberCaptcha"}` {
		t.Errorf("UpdateSmsTemplate params = %v", captured)
	}
	// UpdateSmsTemplate may answer with RequestId only: still success.
	srvOnlyReq, _ := newAliyunActionServer(t, func(_ string, form url.Values) (int, string) {
		if form.Get("TemplateCode") != "SMS_OLD" {
			t.Errorf("TemplateCode param = %q", form.Get("TemplateCode"))
		}
		return http.StatusOK, `{"Code":"OK","Message":"OK","RequestId":"r-only"}`
	})
	pOnly, cfgOnly := actionProvider(srvOnlyReq)
	onlyRes, err := pOnly.ResubmitTemplate(context.Background(), TemplateSubmitRequest{TemplateCode: "SMS_OLD"}, cfgOnly)
	if err != nil || onlyRes.TemplateCode != "" {
		t.Errorf("RequestId-only UpdateSmsTemplate = %+v, %v", onlyRes, err)
	}
	// Missing existing code is a local invalid_request (never a Create call).
	_, err = p.ResubmitTemplate(context.Background(), TemplateSubmitRequest{TemplateCode: ""}, cfg)
	var pe *ErrProviderError
	if !errors.As(err, &pe) || pe.Code != "invalid_request" {
		t.Fatalf("missing TemplateCode error = %v", err)
	}
}

func TestAliyunProviderApplicationErrorText(t *testing.T) {
	cases := map[string]string{
		"InvalidSignName.Duplicate": "签名名称已存在",
		"SignNameExist":             "签名名称已存在",
		"TemplateNameExist":         "模板名称已存在",
		"TemplateName.Duplicate":    "模板名称已存在",
		"SmsContent.Illegal":        "模板内容不符合阿里云规范",
		"TemplateContent.Illegal":   "模板内容不符合阿里云规范",
		"InvalidSignName":           "签名名称不符合阿里云规范",
		"SignName.Illegal":          "签名名称不符合阿里云规范",
	}
	for code, want := range cases {
		if got := aliyunErrorMessage(code); got != want {
			t.Errorf("aliyunErrorMessage(%q) = %q, want %q", code, got, want)
		}
	}
	// Unknown codes fall through to the generic fixed sentence.
	if got := aliyunErrorMessage("isv.BRAND_NEW"); got != "阿里云短信服务拒绝请求" {
		t.Errorf("unknown code text = %q", got)
	}
}

func TestPublicProviderCodeWhitelist(t *testing.T) {
	for _, code := range []string{"NoPermission", "isp.RAM_PERMISSION_DENY", "isv.SMS_TEMPLATE_ILLEGAL", "TemplateNameExist"} {
		got, ok := PublicProviderCode(code)
		if !ok || got != code {
			t.Errorf("PublicProviderCode(%q) = %q, %v; want known", code, got, ok)
		}
	}
	for _, code := range []string{"", "provider_error", "isv.UNKNOWN_X", "RAW-UPSTREAM-SECRET", "isv.has space"} {
		if got, ok := PublicProviderCode(code); ok {
			t.Errorf("PublicProviderCode(%q) = %q, %v; want rejected", code, got, ok)
		}
	}
}

func TestAliyunSubmitSignatureEmptyResponseIsInvalid(t *testing.T) {
	for name, body := range map[string]string{
		"empty":     `{"Code":"OK","Message":"OK"}`,
		"unrelated": `{"Code":"OK","Message":"OK","Foo":"bar"}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := newAliyunActionServer(t, func(string, url.Values) (int, string) { return http.StatusOK, body })
			p, cfg := actionProvider(srv)
			_, err := p.SubmitSignature(context.Background(), SignatureSubmitRequest{SignName: "Hive"}, cfg)
			var pe *ErrProviderError
			if !errors.As(err, &pe) || pe.Code != "invalid_response" {
				t.Fatalf("error = %v, want invalid_response", err)
			}
		})
	}
}

func TestAliyunSubmitTemplateParamsAndShape(t *testing.T) {
	var captured url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		captured = r.PostForm
		if r.PostForm.Get("Action") != "CreateSmsTemplate" {
			t.Errorf("action = %q", r.PostForm.Get("Action"))
		}
		_, _ = w.Write([]byte(`{"Code":"OK","Message":"OK","TemplateCode":"SMS_123456","RequestId":"r-tpl"}`))
	}))
	t.Cleanup(srv.Close)
	p, cfg := actionProvider(srv)
	res, err := p.SubmitTemplate(context.Background(), TemplateSubmitRequest{
		TemplateName: "验证码", TemplateContent: "您的验证码是${code}", TemplateType: 0,
		RelatedSignName: "Hive", Remark: "测试", TemplateRule: `{"code":"numberCaptcha"}`,
	}, cfg)
	if err != nil {
		t.Fatalf("SubmitTemplate error: %v", err)
	}
	if res.TemplateCode != "SMS_123456" {
		t.Errorf("TemplateCode = %q", res.TemplateCode)
	}
	if captured.Get("TemplateName") != "验证码" || captured.Get("TemplateContent") != "您的验证码是${code}" ||
		captured.Get("TemplateType") != "0" || captured.Get("RelatedSignName") != "Hive" ||
		captured.Get("Remark") != "测试" || captured.Get("TemplateRule") != `{"code":"numberCaptcha"}` ||
		captured.Get("Version") != aliyunAPIVersion {
		t.Errorf("CreateSmsTemplate params = %v", captured)
	}
}

func TestAliyunSubmitTemplateMissingCodeIsInvalid(t *testing.T) {
	srv, _ := newAliyunActionServer(t, func(string, url.Values) (int, string) {
		return http.StatusOK, `{"Code":"OK","Message":"OK","RequestId":"r"}`
	})
	p, cfg := actionProvider(srv)
	_, err := p.SubmitTemplate(context.Background(), TemplateSubmitRequest{TemplateName: "x", TemplateContent: "y"}, cfg)
	var pe *ErrProviderError
	if !errors.As(err, &pe) || pe.Code != "invalid_response" {
		t.Fatalf("error = %v, want invalid_response", err)
	}
}

func TestAliyunQuerySignatureStatusMapping(t *testing.T) {
	cases := []struct {
		statusJSON string
		want       string
	}{
		{`0`, StatusSubmitted},
		{`1`, StatusApproved},
		{`2`, StatusRejected},
		{`10`, StatusDisabled},
		{`"0"`, StatusSubmitted},
		{`"10"`, StatusDisabled},
	}
	for _, tc := range cases {
		t.Run(tc.statusJSON, func(t *testing.T) {
			srv, seen := newAliyunActionServer(t, func(_ string, form url.Values) (int, string) {
				if form.Get("SignName") != "Hive" {
					t.Errorf("SignName param = %q", form.Get("SignName"))
				}
				return http.StatusOK, `{"Code":"OK","SignName":"Hive","SignStatus":` + tc.statusJSON +
					`,"AuditInfo":{"RejectInfo":"RAW-REJECT-SECRET","AuditDate":"2026-01-01"},"RequestId":"r"}`
			})
			p, cfg := actionProvider(srv)
			res, err := p.QuerySignature(context.Background(), "Hive", cfg)
			if err != nil {
				t.Fatalf("QuerySignature error: %v", err)
			}
			if seen.Get("Action") != "GetSmsSign" {
				t.Errorf("action = %q", seen.Get("Action"))
			}
			if res.Status != tc.want || res.SignName != "Hive" {
				t.Errorf("status = %+v, want %s", res, tc.want)
			}
		})
	}
	// Missing/unknown SignStatus is invalid_response (never invented success).
	for name, body := range map[string]string{
		"missing":      `{"Code":"OK","SignName":"Hive","RequestId":"r"}`,
		"unknown code": `{"Code":"OK","SignName":"Hive","SignStatus":99}`,
		"non-numeric":  `{"Code":"OK","SignName":"Hive","SignStatus":"approved"}`,
		"empty object": `{"Code":"OK"}`,
		"wrong shape":  `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := newAliyunActionServer(t, func(string, url.Values) (int, string) { return http.StatusOK, body })
			p, cfg := actionProvider(srv)
			if _, err := p.QuerySignature(context.Background(), "Hive", cfg); err == nil {
				t.Fatalf("QuerySignature accepted %s", body)
			}
		})
	}
}

func TestAliyunQueryTemplateStatusMapping(t *testing.T) {
	cases := map[string]string{
		"0":  StatusSubmitted,
		"1":  StatusApproved,
		"2":  StatusRejected,
		"10": StatusDisabled,
	}
	for raw, want := range cases {
		t.Run(raw, func(t *testing.T) {
			srv, seen := newAliyunActionServer(t, func(_ string, form url.Values) (int, string) {
				if form.Get("TemplateCode") != "SMS_1" {
					t.Errorf("TemplateCode param = %q", form.Get("TemplateCode"))
				}
				payload := map[string]any{
					"Code": "OK", "RequestId": "r", "TemplateCode": "SMS_1", "TemplateName": "验证码",
					"TemplateStatus": raw, "RelatedSignName": "Hive",
					"AuditInfo": map[string]any{"RejectInfo": "RAW-REJECT-SECRET", "AuditDate": "2026-01-01"},
				}
				encoded, _ := json.Marshal(payload)
				return http.StatusOK, string(encoded)
			})
			p, cfg := actionProvider(srv)
			res, err := p.QueryTemplate(context.Background(), "SMS_1", cfg)
			if err != nil {
				t.Fatalf("QueryTemplate error: %v", err)
			}
			if seen.Get("Action") != "GetSmsTemplate" {
				t.Errorf("action = %q", seen.Get("Action"))
			}
			if res.Status != want || res.TemplateCode != "SMS_1" || res.RelatedSignName != "Hive" || res.TemplateName != "验证码" {
				t.Errorf("status = %+v, want %s", res, want)
			}
		})
	}
	// Numeric TemplateStatus is accepted as well; unknown/missing is invalid.
	for name, body := range map[string]string{
		"missing status": `{"Code":"OK","TemplateCode":"SMS_1"}`,
		"unknown status": `{"Code":"OK","TemplateStatus":"9","TemplateCode":"SMS_1"}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := newAliyunActionServer(t, func(string, url.Values) (int, string) { return http.StatusOK, body })
			p, cfg := actionProvider(srv)
			if _, err := p.QueryTemplate(context.Background(), "SMS_1", cfg); err == nil {
				t.Fatalf("QueryTemplate accepted %s", body)
			}
		})
	}
}

func TestAliyunProviderActionErrorMapping(t *testing.T) {
	for _, code := range []string{"NoPermission", "isp.RAM_PERMISSION_DENY"} {
		t.Run(code, func(t *testing.T) {
			srv, _ := newAliyunActionServer(t, func(string, url.Values) (int, string) {
				return http.StatusOK, `{"Code":"` + code + `","Message":"RAW-UPSTREAM-SECRET","RequestId":"r"}`
			})
			p, cfg := actionProvider(srv)
			_, err := p.QuerySignature(context.Background(), "Hive", cfg)
			var pe *ErrProviderError
			if !errors.As(err, &pe) {
				t.Fatalf("error = %v, want ErrProviderError", err)
			}
			if pe.Code != code {
				t.Errorf("code = %q, want %q", pe.Code, code)
			}
			if pe.Message != "AccessKey 权限不足" {
				t.Errorf("message = %q, want fixed text", pe.Message)
			}
			if strings.Contains(pe.Message, "RAW-UPSTREAM-SECRET") {
				t.Errorf("provider error echoed upstream text: %q", pe.Message)
			}
		})
	}
	// Unknown upstream error codes still map to the generic fixed sentence.
	srv, _ := newAliyunActionServer(t, func(string, url.Values) (int, string) {
		return http.StatusOK, `{"Code":"isv.SOME_BRAND_NEW_CODE","Message":"RAW-UPSTREAM-SECRET","RequestId":"r"}`
	})
	p, cfg := actionProvider(srv)
	_, err := p.SubmitTemplate(context.Background(), TemplateSubmitRequest{TemplateName: "x", TemplateContent: "y"}, cfg)
	var pe *ErrProviderError
	if !errors.As(err, &pe) || pe.Message != "阿里云短信服务拒绝请求" {
		t.Fatalf("unknown code error = %v, want generic fixed message", err)
	}
	if strings.Contains(pe.Message, "RAW-UPSTREAM-SECRET") {
		t.Errorf("unknown code echoed upstream text: %q", pe.Message)
	}
}

func TestAliyunListSignaturesPaginationAndMapping(t *testing.T) {
	var pages []string
	// TotalCount 3 with PageSize 50 stops after the first page even though the
	// fixture page is short; unknown rows and unknown audit statuses are skipped.
	srv, _ := newAliyunActionServer(t, func(action string, form url.Values) (int, string) {
		if action != "QuerySmsSignList" {
			t.Errorf("action = %q, want QuerySmsSignList", action)
		}
		if form.Get("PageIndex") != "1" || form.Get("PageSize") != "50" {
			t.Errorf("list paging params = %v", form)
		}
		pages = append(pages, form.Get("PageIndex"))
		return http.StatusOK, `{"Code":"OK","RequestId":"r","TotalCount":3,"CurrentPage":1,"PageSize":50,
			"SmsSignList":[
				{"SignName":"Hive","AuditStatus":"AUDIT_STATE_PASS","Reason":"RAW-REJECT-SECRET"},
				{"SignName":"FDE2E","AuditStatus":"AUDIT_STATE_INIT"},
				{"SignName":"Bad","AuditStatus":"AUDIT_STATE_NOT_PASS"},
				{"SignName":"Canceled","AuditStatus":"AUDIT_SATE_CANCEL"},
				{"SignName":"Unknown","AuditStatus":"AUDIT_STATE_WHAT"},
				{"SignName":"","AuditStatus":"AUDIT_STATE_PASS"}]}`
	})
	p, cfg := actionProvider(srv)
	got, err := p.ListSignatures(context.Background(), cfg)
	if err != nil {
		t.Fatalf("ListSignatures error: %v", err)
	}
	if len(pages) != 1 {
		t.Fatalf("pages fetched = %v, want 1", pages)
	}
	want := []SignatureListing{
		{SignName: "Hive", Status: StatusApproved},
		{SignName: "FDE2E", Status: StatusSubmitted},
		{SignName: "Bad", Status: StatusRejected},
		{SignName: "Canceled", Status: StatusDisabled},
	}
	if len(got) != len(want) {
		t.Fatalf("listings = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("listing[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestAliyunListSignaturesMultiPageAndLegacyWrapper(t *testing.T) {
	// PageSize 50; TotalCount 60 forces a second page. First page uses the
	// legacy {"SmsSign":[...]} wrapper, second page a top-level array.
	pages := 0
	srv, _ := newAliyunActionServer(t, func(_ string, form url.Values) (int, string) {
		pages++
		page := form.Get("PageIndex")
		if page == "1" {
			rows := make([]string, 0, 50)
			for i := 0; i < 50; i++ {
				rows = append(rows, `{"SignName":"Sign`+string(rune('A'+i%26))+`","AuditStatus":"AUDIT_STATE_PASS"}`)
			}
			return http.StatusOK, `{"Code":"OK","TotalCount":52,"PageSize":50,"SmsSignList":{"SmsSign":[` + strings.Join(rows, ",") + `]}}`
		}
		return http.StatusOK, `{"Code":"OK","TotalCount":52,"PageSize":50,"SmsSignList":[
			{"SignName":"Last1","AuditStatus":"AUDIT_STATE_PASS"},{"SignName":"Last2","AuditStatus":"AUDIT_STATE_PASS"}]}`
	})
	p, cfg := actionProvider(srv)
	got, err := p.ListSignatures(context.Background(), cfg)
	if err != nil {
		t.Fatalf("ListSignatures error: %v", err)
	}
	if pages != 2 {
		t.Errorf("pages fetched = %d, want 2", pages)
	}
	if len(got) != 52 {
		t.Fatalf("len = %d, want 52", len(got))
	}
	if got[51].SignName != "Last2" {
		t.Errorf("last listing = %+v", got[51])
	}
}

func TestAliyunListTemplatesMappingAndContentDialect(t *testing.T) {
	srv, _ := newAliyunActionServer(t, func(action string, form url.Values) (int, string) {
		if action != "QuerySmsTemplateList" {
			t.Errorf("action = %q, want QuerySmsTemplateList", action)
		}
		if form.Get("PageIndex") != "1" || form.Get("PageSize") != "50" {
			t.Errorf("paging params = %v", form)
		}
		return http.StatusOK, `{"Code":"OK","RequestId":"r","TotalCount":6,"PageSize":50,
			"SmsTemplateList":[
				{"TemplateCode":"SMS_1","TemplateName":"验证码","TemplateContent":"您的验证码是${code}，5分钟内有效。","AuditStatus":"AUDIT_STATE_PASS","OuterTemplateType":0},
				{"TemplateCode":"SMS_2","TemplateName":"通知","TemplateContent":"您好${name}，订单已发货。","AuditStatus":"AUDIT_STATE_INIT","OuterTemplateType":1,"SignatureName":"Hive"},
				{"TemplateCode":"SMS_3","TemplateName":"推广","TemplateContent":"会员${name}专享优惠，拒收请回复R","AuditStatus":"AUDIT_STATE_NOT_PASS","TemplateType":1,"RelatedSignName":"FDE2E"},
				{"TemplateCode":"SMS_4","TemplateName":"取消","TemplateContent":"x${a}y","AuditStatus":"AUDIT_STATE_CANCEL","OuterTemplateType":2},
				{"TemplateCode":"SMS_5","TemplateName":"未知类别","TemplateContent":"x\"${a}\"y","AuditStatus":"AUDIT_STATE_PASS","OuterTemplateType":3},
				{"TemplateCode":"SMS_6","TemplateName":"未知状态","TemplateContent":"x\"${a}\"y","AuditStatus":"AUDIT_STATE_WHAT","OuterTemplateType":1},
				{"TemplateCode":"","TemplateName":"空码","TemplateContent":"x\"${a}\"y","AuditStatus":"AUDIT_STATE_PASS","OuterTemplateType":1}]}`
	})
	p, cfg := actionProvider(srv)
	got, err := p.ListTemplates(context.Background(), cfg)
	if err != nil {
		t.Fatalf("ListTemplates error: %v", err)
	}
	want := []TemplateListing{
		{TemplateCode: "SMS_1", TemplateName: "验证码", Category: CategoryOTP, Content: "您的验证码是{{code}}，5分钟内有效。", Status: StatusApproved},
		{TemplateCode: "SMS_2", TemplateName: "通知", Category: CategoryNotification, Content: "您好{{name}}，订单已发货。", RelatedSignName: "Hive", Status: StatusSubmitted},
		{TemplateCode: "SMS_3", TemplateName: "推广", Category: CategoryMarketing, Content: "会员{{name}}专享优惠，拒收请回复R", RelatedSignName: "FDE2E", Status: StatusRejected},
		{TemplateCode: "SMS_4", TemplateName: "取消", Category: CategoryMarketing, Content: "x{{a}}y", Status: StatusDisabled},
	}
	if len(got) != len(want) {
		t.Fatalf("listings = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("listing[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestAliyunListTemplateLegacyWrapperAndProviderContentEdge(t *testing.T) {
	srv, _ := newAliyunActionServer(t, func(_ string, _ url.Values) (int, string) {
		return http.StatusOK, `{"Code":"OK","TotalCount":2,"PageSize":50,"SmsTemplateList":{"SmsTemplate":[
			{"TemplateCode":"SMS_W","TemplateName":"包装","TemplateContent":"${code}","AuditStatus":"AUDIT_STATE_PASS","OuterTemplateType":0},
			{"TemplateCode":"SMS_E","TemplateName":"空内容","AuditStatus":"AUDIT_STATE_PASS","OuterTemplateType":0}]}}`
	})
	p, cfg := actionProvider(srv)
	got, err := p.ListTemplates(context.Background(), cfg)
	if err != nil {
		t.Fatalf("ListTemplates error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].Content != "{{code}}" || got[1].Content != "" {
		t.Errorf("contents = %q / %q", got[0].Content, got[1].Content)
	}
}

func TestAliyunListProviderErrorDoesNotEchoUpstreamText(t *testing.T) {
	srv, _ := newAliyunActionServer(t, func(string, url.Values) (int, string) {
		return http.StatusOK, `{"Code":"NoPermission","Message":"RAW-UPSTREAM-SECRET","RequestId":"r"}`
	})
	p, cfg := actionProvider(srv)
	_, err := p.ListSignatures(context.Background(), cfg)
	var pe *ErrProviderError
	if !errors.As(err, &pe) || pe.Message != "AccessKey 权限不足" || strings.Contains(pe.Message, "RAW-UPSTREAM-SECRET") {
		t.Fatalf("ListSignatures error = %v", err)
	}
	_, err = p.ListTemplates(context.Background(), cfg)
	if !errors.As(err, &pe) || pe.Message != "AccessKey 权限不足" {
		t.Fatalf("ListTemplates error = %v", err)
	}
}

func TestProviderToNeutralContentAndImportedVariables(t *testing.T) {
	if got := ProviderToNeutralContent("您的验证码是${code}，${missing-dash}保持"); got != "您的验证码是{{code}}，${missing-dash}保持" {
		t.Errorf("ProviderToNeutralContent = %q", got)
	}
	vars := ImportedTemplateVariables("您好{{name}}，${legacy}，{{name}} 与 {{code}}。")
	if len(vars) != 2 || vars[0].Key != "name" || vars[1].Key != "code" || !vars[0].Required || vars[0].MaxLength != 35 {
		t.Errorf("ImportedTemplateVariables = %+v", vars)
	}
}

func TestMapListAuditStatus(t *testing.T) {
	cases := map[string]string{
		"AUDIT_STATE_INIT":     StatusSubmitted,
		"AUDIT_STATE_PASS":     StatusApproved,
		"AUDIT_STATE_NOT_PASS": StatusRejected,
		"AUDIT_SATE_CANCEL":    StatusDisabled,
		"AUDIT_STATE_CANCEL":   StatusDisabled,
	}
	for raw, want := range cases {
		got, ok := MapListAuditStatus(raw)
		if !ok || got != want {
			t.Errorf("MapListAuditStatus(%q) = %q/%v, want %q", raw, got, ok, want)
		}
	}
	if _, ok := MapListAuditStatus("AUDIT_STATE_UNKNOWN"); ok {
		t.Error("unknown audit status accepted")
	}
	if _, ok := MapListAuditStatus(""); ok {
		t.Error("empty audit status accepted")
	}
}
