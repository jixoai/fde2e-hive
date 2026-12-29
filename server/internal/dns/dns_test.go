package dns

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestDomainAliDNSSigningAndActions(t *testing.T) {
	var calls []url.Values
	var lastMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		calls = append(calls, r.PostForm)
		if r.PostForm.Get("AccessKeyId") == "" || r.PostForm.Get("Signature") == "" {
			_, _ = w.Write([]byte(`{"Code":"isp.RAM_PERMISSION_DENY","Message":"RAW-UPSTREAM-TEXT"}`))
			return
		}
		switch r.PostForm.Get("Action") {
		case "DescribeDomains":
			_, _ = w.Write([]byte(`{"TotalCount":2,"Domains":{"Domain":[{"DomainName":"a.com","DomainId":"d-1"}]}}`))
		case "DescribeDomainRecords":
			_, _ = w.Write([]byte(`{"TotalCount":1,"DomainRecords":{"Record":[{"RecordId":"r-1","DomainName":"a.com","RR":"www","Type":"A","Value":"1.2.3.4","TTL":600,"Priority":0,"Line":"default","Status":"ENABLE"}]}}`))
		case "DescribeDomainRecordInfo":
			if r.PostForm.Get("RecordId") != "r-1" {
				t.Errorf("DescribeDomainRecordInfo record id = %q, want r-1", r.PostForm.Get("RecordId"))
			}
			_, _ = w.Write([]byte(`{"RecordId":"r-1","DomainName":"a.com","RR":"www","Type":"A","Value":"1.2.3.4","TTL":600,"Priority":0,"Line":"default","Status":"ENABLE"}`))
		case "AddDomainRecord":
			_, _ = w.Write([]byte(`{"RecordId":"r-new","RequestId":"req-add"}`))
		case "UpdateDomainRecord":
			_, _ = w.Write([]byte(`{"RecordId":"r-1","RequestId":"req-upd"}`))
		case "DeleteDomainRecord":
			_, _ = w.Write([]byte(`{"RequestId":"req-del"}`))
		default:
			t.Errorf("unexpected action %q", r.PostForm.Get("Action"))
			http.Error(w, "bad", 400)
		}
	}))
	defer srv.Close()
	p := &AliDNSProvider{}
	cfg := Config{Endpoint: srv.URL + "/", AccessKeyID: "ak", AccessKeySecret: "sk", HTTPClient: srv.Client()}

	if err := p.Check(context.Background(), cfg); err != nil {
		t.Fatalf("Check error: %v", err)
	}
	domains, total, err := p.ListDomains(context.Background(), ListDomainsQuery{Keyword: "a", Page: 2, PageSize: 10}, cfg)
	if err != nil {
		t.Fatalf("ListDomains error: %v", err)
	}
	if total != 2 || len(domains) != 1 || domains[0].DomainName != "a.com" || domains[0].DomainID != "d-1" {
		t.Errorf("domains = %+v total=%d", domains, total)
	}
	records, recTotal, err := p.ListRecords(context.Background(), ListRecordsQuery{
		DomainName: "a.com", RRKeyword: "w", TypeKeyword: "A", ValueKeyword: "1.2", Page: 1, PageSize: 20,
	}, cfg)
	if err != nil {
		t.Fatalf("ListRecords error: %v", err)
	}
	if recTotal != 1 || len(records) != 1 || records[0].RecordID != "r-1" || records[0].DomainName != "a.com" {
		t.Errorf("records = %+v total=%d", records, recTotal)
	}
	created, err := p.CreateRecord(context.Background(), CreateRecordInput{
		DomainName: "a.com", RR: "www", Type: "A", Value: "1.2.3.4",
	}, cfg)
	if err != nil {
		t.Fatalf("CreateRecord error: %v", err)
	}
	if created.RecordID != "r-new" || created.TTL != 600 || created.Line != "default" {
		t.Errorf("created = %+v", created)
	}
	gotRec, err := p.GetRecord(context.Background(), "r-1", cfg)
	if err != nil {
		t.Fatalf("GetRecord error: %v", err)
	}
	if gotRec.RecordID != "r-1" || gotRec.DomainName != "a.com" || gotRec.RR != "www" || gotRec.Type != "A" ||
		gotRec.Value != "1.2.3.4" || gotRec.TTL != 600 || gotRec.Line != "default" {
		t.Errorf("gotRec = %+v", gotRec)
	}
	updated, err := p.UpdateRecord(context.Background(), UpdateRecordInput{
		RecordID: "r-1", RR: "www", Type: "A", Value: "5.6.7.8", TTL: 900, Line: "telecom",
	}, cfg)
	if err != nil {
		t.Fatalf("UpdateRecord error: %v", err)
	}
	if updated.RecordID != "r-1" || updated.Value != "5.6.7.8" || updated.TTL != 900 || updated.Line != "telecom" {
		t.Errorf("updated = %+v", updated)
	}
	if err := p.DeleteRecord(context.Background(), "r-1", cfg); err != nil {
		t.Fatalf("DeleteRecord error: %v", err)
	}
	for _, call := range calls {
		if call.Get("Version") != "2015-01-09" {
			t.Errorf("Version = %q, want 2015-01-09", call.Get("Version"))
		}
		if call.Get("RegionId") != "" {
			t.Errorf("AliDNS call must not send RegionId: %v", call)
		}
	}
	if lastMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", lastMethod)
	}
}

func TestDomainAliDNSTTLRejectionCodesAreFixedText(t *testing.T) {
	const raw = "RAW-UPSTREAM-TTL-MSG"
	for _, code := range []string{"QuotaExceeded.TTL", "InvalidTTL"} {
		t.Run(code, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"Code":"` + code + `","Message":"` + raw + `"}`))
			}))
			defer srv.Close()
			p := &AliDNSProvider{}
			cfg := Config{Endpoint: srv.URL, AccessKeyID: "ak", AccessKeySecret: "sk", HTTPClient: srv.Client()}
			_, err := p.CreateRecord(context.Background(), CreateRecordInput{
				DomainName: "a.com", RR: "www", Type: "A", Value: "1.2.3.4", TTL: 600,
			}, cfg)
			if err == nil {
				t.Fatal("expected error")
			}
			var pe *ErrProviderError
			if !errors.As(err, &pe) {
				t.Fatalf("error type = %T", err)
			}
			if pe.Code != code || pe.Message != "TTL 取值不合法（600–86400 秒）" {
				t.Errorf("error = %+v", pe)
			}
			if strings.Contains(err.Error(), raw) {
				t.Errorf("error echoed upstream Message: %v", err)
			}
		})
	}
}

func TestDomainAliDNSErrorsAreFixedText(t *testing.T) {
	const raw = "RAW-UPSTREAM-TEXT"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Code":"InvalidDomainName.NoExist","Message":"` + raw + `"}`))
	}))
	defer srv.Close()
	p := &AliDNSProvider{}
	cfg := Config{Endpoint: srv.URL, AccessKeyID: "ak", AccessKeySecret: "sk", HTTPClient: srv.Client()}
	_, _, err := p.ListDomains(context.Background(), ListDomainsQuery{}, cfg)
	if err == nil {
		t.Fatal("expected error")
	}
	var pe *ErrProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("error type = %T", err)
	}
	if pe.Code != "InvalidDomainName.NoExist" || pe.Message != "域名不存在或未托管在阿里云 DNS" {
		t.Errorf("error = %+v", pe)
	}
	if strings.Contains(err.Error(), raw) {
		t.Errorf("error echoed upstream Message: %v", err)
	}
}

func TestDomainAliDNSEmptyObjectResponseIsNotSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	p := &AliDNSProvider{}
	cfg := Config{Endpoint: srv.URL, AccessKeyID: "ak", AccessKeySecret: "sk", HTTPClient: srv.Client()}
	assertInvalid := func(name string, err error) {
		t.Helper()
		var pe *ErrProviderError
		if !errors.As(err, &pe) || pe.Code != "invalid_response" || pe.Message != alidnsErrorMessage("invalid_response") {
			t.Errorf("%s error = %v, want invalid_response", name, err)
		}
	}
	assertInvalid("Check", p.Check(context.Background(), cfg))
	_, _, err := p.ListDomains(context.Background(), ListDomainsQuery{}, cfg)
	assertInvalid("ListDomains", err)
	_, _, err = p.ListRecords(context.Background(), ListRecordsQuery{DomainName: "a.com"}, cfg)
	assertInvalid("ListRecords", err)
	_, err = p.GetRecord(context.Background(), "rec-1", cfg)
	assertInvalid("GetRecord", err)
	_, err = p.CreateRecord(context.Background(), CreateRecordInput{DomainName: "a.com", RR: "www", Type: "A", Value: "1.2.3.4"}, cfg)
	assertInvalid("CreateRecord", err)
	_, err = p.UpdateRecord(context.Background(), UpdateRecordInput{RecordID: "rec-1", RR: "www", Type: "A", Value: "1.2.3.4"}, cfg)
	assertInvalid("UpdateRecord", err)
	assertInvalid("DeleteRecord", p.DeleteRecord(context.Background(), "rec-1", cfg))
}

func TestDomainAliDNSEmptyResultShapes(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"wrapper present", `{"TotalCount":0,"Domains":{"Domain":[]}}`},
		{"wrapper omitted at zero", `{"TotalCount":0}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				if r.PostForm.Get("Action") == "DescribeDomainRecords" {
					_, _ = w.Write([]byte(`{"TotalCount":0,"DomainRecords":{"Record":[]}}`))
					return
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			p := &AliDNSProvider{}
			cfg := Config{Endpoint: srv.URL, AccessKeyID: "ak", AccessKeySecret: "sk", HTTPClient: srv.Client()}
			if err := p.Check(context.Background(), cfg); err != nil {
				t.Errorf("Check empty result = %v, want nil", err)
			}
			domains, total, err := p.ListDomains(context.Background(), ListDomainsQuery{}, cfg)
			if err != nil || total != 0 || len(domains) != 0 {
				t.Errorf("ListDomains empty result = (%v,%d,%v), want empty/0/nil", domains, total, err)
			}
			records, recTotal, err := p.ListRecords(context.Background(), ListRecordsQuery{DomainName: "a.com"}, cfg)
			if err != nil || recTotal != 0 || len(records) != 0 {
				t.Errorf("ListRecords empty result = (%v,%d,%v), want empty/0/nil", records, recTotal, err)
			}
		})
	}
	// A missing wrapper with non-zero TotalCount must still fail as invalid_response.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"TotalCount":3}`))
	}))
	defer srv.Close()
	p := &AliDNSProvider{}
	cfg := Config{Endpoint: srv.URL, AccessKeyID: "ak", AccessKeySecret: "sk", HTTPClient: srv.Client()}
	if _, _, err := p.ListDomains(context.Background(), ListDomainsQuery{}, cfg); err == nil {
		t.Error("missing Domains wrapper with TotalCount=3 must fail")
	}
}

func TestDomainAliDNSDoesNotFollowRedirect(t *testing.T) {
	hits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"TotalCount":0}`))
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusFound)
	}))
	defer redirector.Close()
	p := &AliDNSProvider{}
	cfg := Config{Endpoint: redirector.URL, AccessKeyID: "ak", AccessKeySecret: "sk", HTTPClient: redirector.Client()}
	if err := p.Check(context.Background(), cfg); err == nil {
		t.Fatal("redirect should surface as an error")
	}
	if hits != 0 {
		t.Errorf("redirect followed: target hits = %d", hits)
	}
}
