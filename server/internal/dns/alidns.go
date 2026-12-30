package dns

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/jixoai/fde2e-hive/server/internal/aliyunrpc"
)

// AliDNSProvider adapts Alibaba Cloud AliDNS (2015-01-09) over shared
// aliyunrpc POST signing. All actions share the same fixed error mapping; the
// raw upstream Message is never returned.
type AliDNSProvider struct{}

const (
	aliyunDNSAPIVersion      = "2015-01-09"
	aliyunDNSDefaultEndpoint = "https://alidns.aliyuncs.com/"
)

func (p *AliDNSProvider) Name() string { return ProviderAliyun }

func (p *AliDNSProvider) endpoint(cfg Config) string {
	ep := strings.TrimSpace(cfg.Endpoint)
	if ep == "" {
		ep = aliyunDNSDefaultEndpoint
	}
	return ep
}

func (p *AliDNSProvider) rpcConfig(cfg Config) aliyunrpc.Config {
	return aliyunrpc.Config{
		Endpoint:        p.endpoint(cfg),
		AccessKeyID:     cfg.AccessKeyID,
		AccessKeySecret: cfg.AccessKeySecret,
		Transport:       cfg.Transport,
		HTTPClient:      cfg.HTTPClient,
		Now:             cfg.Now,
	}
}

// alidnsErrorMessage maps provider response codes to stable user-facing text.
// Raw upstream Message is never returned.
func alidnsErrorMessage(code string) string {
	switch code {
	case "invalid_response":
		return "阿里云 DNS 服务响应异常"
	case "transport_error":
		return "无法连接阿里云 DNS 服务"
	case "invalid_request":
		return "请求构造失败"
	case "missing_credentials":
		return "AccessKey 未配置"
	case "isp.RAM_PERMISSION_DENY", "Forbidden.RAM", "Forbidden":
		return "AccessKey 权限不足"
	case "UnsupportedHTTPMethod":
		return "阿里云接口不支持该请求方法"
	case "InvalidDomainName.NoExist", "DomainNotExist":
		return "域名不存在或未托管在阿里云 DNS"
	case "DomainRecordDuplicate":
		return "解析记录已存在"
	case "DomainRecordNotBelongToUser", "InvalidRecordId.NotFound":
		return "解析记录不存在"
	case "InvalidRR":
		return "主机记录格式不正确"
	case "InvalidType":
		return "解析记录类型不支持"
	case "InvalidValue":
		return "解析记录值格式不正确"
	case "InvalidTTL", "QuotaExceeded.TTL":
		return "TTL 取值不合法（600–86400 秒）"
	case "DomainRecordConflict":
		return "解析记录冲突"
	}
	return "阿里云 DNS 服务拒绝请求"
}

func mapRPCError(env *aliyunrpc.Envelope, err error) (*aliyunrpc.Envelope, error) {
	var rpcErr *aliyunrpc.Error
	if errors.As(err, &rpcErr) {
		code := rpcErr.Code
		if code == "" {
			code = "invalid_response"
		}
		return env, &ErrProviderError{
			Provider:  ProviderAliyun,
			Code:      code,
			Message:   alidnsErrorMessage(code),
			Retryable: rpcErr.Retryable,
		}
	}
	return env, err
}

func (p *AliDNSProvider) call(ctx context.Context, action string, extra map[string]string, cfg Config) (*aliyunrpc.Envelope, error) {
	env, err := aliyunrpc.Call(ctx, action, aliyunDNSAPIVersion, extra, p.rpcConfig(cfg))
	if err != nil {
		return mapRPCError(env, err)
	}
	return env, nil
}

func invalidResponseError() *ErrProviderError {
	return &ErrProviderError{Provider: ProviderAliyun, Code: "invalid_response", Message: alidnsErrorMessage("invalid_response")}
}

// Check calls DescribeDomains with a tiny page as a read-only probe. The
// response shape is validated so an empty JSON object (or an unrelated HTTP
// 200 body) cannot pass as a healthy credential check.
func (p *AliDNSProvider) Check(ctx context.Context, cfg Config) error {
	env, err := p.call(ctx, "DescribeDomains", map[string]string{
		"PageNumber": "1",
		"PageSize":   "1",
	}, cfg)
	if err != nil {
		return err
	}
	if _, shapeErr := parseDescribeDomains(env); shapeErr != nil {
		return shapeErr
	}
	return nil
}

type describeDomainsResponse struct {
	TotalCount *int `json:"TotalCount"`
	Domains    *struct {
		Domain []struct {
			DomainName string `json:"DomainName"`
			DomainID   string `json:"DomainId"`
		} `json:"Domain"`
	} `json:"Domains"`
}

// parseDescribeDomains decodes DescribeDomains and requires the TotalCount
// marker. Some responses/SDK models omit the Domains wrapper when there are
// zero results; that is accepted only when TotalCount is 0, so a bare `{}` or
// truncated body still fails as invalid_response.
func parseDescribeDomains(env *aliyunrpc.Envelope) (describeDomainsResponse, error) {
	var parsed describeDomainsResponse
	if len(env.Raw) == 0 || json.Unmarshal(env.Raw, &parsed) != nil {
		return parsed, invalidResponseError()
	}
	if parsed.TotalCount == nil {
		return parsed, invalidResponseError()
	}
	if parsed.Domains == nil {
		if *parsed.TotalCount != 0 {
			return parsed, invalidResponseError()
		}
		parsed.Domains = &struct {
			Domain []struct {
				DomainName string `json:"DomainName"`
				DomainID   string `json:"DomainId"`
			} `json:"Domain"`
		}{}
	}
	return parsed, nil
}

// ListDomains calls DescribeDomains with page/keyword filters.
func (p *AliDNSProvider) ListDomains(ctx context.Context, q ListDomainsQuery, cfg Config) ([]Domain, int, error) {
	extra := map[string]string{
		"PageNumber": strconv.Itoa(pageOrDefault(q.Page, 1)),
		"PageSize":   strconv.Itoa(pageSizeOrDefault(q.PageSize, 20)),
	}
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		extra["KeyWord"] = kw
	}
	env, err := p.call(ctx, "DescribeDomains", extra, cfg)
	if err != nil {
		return nil, 0, err
	}
	parsed, shapeErr := parseDescribeDomains(env)
	if shapeErr != nil {
		return nil, 0, shapeErr
	}
	out := make([]Domain, 0, len(parsed.Domains.Domain))
	for _, item := range parsed.Domains.Domain {
		out = append(out, Domain{DomainName: item.DomainName, DomainID: item.DomainID})
	}
	return out, *parsed.TotalCount, nil
}

type describeDomainRecordsResponse struct {
	TotalCount    *int `json:"TotalCount"`
	DomainRecords *struct {
		Record []struct {
			RecordID   string `json:"RecordId"`
			DomainName string `json:"DomainName"`
			RR         string `json:"RR"`
			Type       string `json:"Type"`
			Value      string `json:"Value"`
			TTL        int    `json:"TTL"`
			Priority   int    `json:"Priority"`
			Line       string `json:"Line"`
			Status     string `json:"Status"`
		} `json:"Record"`
	} `json:"DomainRecords"`
}

// parseDescribeDomainRecords decodes DescribeDomainRecords and requires the
// TotalCount marker. A missing DomainRecords wrapper is accepted only when
// TotalCount is 0 (zero results on some SDK models), never for a bare `{}`.
func parseDescribeDomainRecords(env *aliyunrpc.Envelope) (describeDomainRecordsResponse, error) {
	var parsed describeDomainRecordsResponse
	if len(env.Raw) == 0 || json.Unmarshal(env.Raw, &parsed) != nil {
		return parsed, invalidResponseError()
	}
	if parsed.TotalCount == nil {
		return parsed, invalidResponseError()
	}
	if parsed.DomainRecords == nil {
		if *parsed.TotalCount != 0 {
			return parsed, invalidResponseError()
		}
		parsed.DomainRecords = &struct {
			Record []struct {
				RecordID   string `json:"RecordId"`
				DomainName string `json:"DomainName"`
				RR         string `json:"RR"`
				Type       string `json:"Type"`
				Value      string `json:"Value"`
				TTL        int    `json:"TTL"`
				Priority   int    `json:"Priority"`
				Line       string `json:"Line"`
				Status     string `json:"Status"`
			} `json:"Record"`
		}{}
	}
	return parsed, nil
}

// ListRecords calls DescribeDomainRecords for one domain.
func (p *AliDNSProvider) ListRecords(ctx context.Context, q ListRecordsQuery, cfg Config) ([]Record, int, error) {
	extra := map[string]string{
		"DomainName": strings.TrimSpace(q.DomainName),
		"PageNumber": strconv.Itoa(pageOrDefault(q.Page, 1)),
		"PageSize":   strconv.Itoa(pageSizeOrDefault(q.PageSize, 20)),
	}
	if v := strings.TrimSpace(q.RRKeyword); v != "" {
		extra["RRKeyWord"] = v
	}
	if v := strings.TrimSpace(q.TypeKeyword); v != "" {
		extra["TypeKeyWord"] = v
	}
	if v := strings.TrimSpace(q.ValueKeyword); v != "" {
		extra["ValueKeyWord"] = v
	}
	env, err := p.call(ctx, "DescribeDomainRecords", extra, cfg)
	if err != nil {
		return nil, 0, err
	}
	parsed, shapeErr := parseDescribeDomainRecords(env)
	if shapeErr != nil {
		return nil, 0, shapeErr
	}
	out := make([]Record, 0, len(parsed.DomainRecords.Record))
	for _, item := range parsed.DomainRecords.Record {
		domainName := item.DomainName
		if domainName == "" {
			domainName = strings.TrimSpace(q.DomainName)
		}
		out = append(out, Record{
			RecordID: item.RecordID, DomainName: domainName, RR: item.RR, Type: item.Type,
			Value: item.Value, TTL: item.TTL, Priority: item.Priority, Line: item.Line, Status: item.Status,
		})
	}
	return out, *parsed.TotalCount, nil
}

// GetRecord calls DescribeDomainRecordInfo to read one record's metadata
// (used to capture domainName/rr/type for delete audits before deletion).
// RecordId and DomainName are required: a shape-less 200 body must fail rather
// than fabricate a record.
func (p *AliDNSProvider) GetRecord(ctx context.Context, recordID string, cfg Config) (Record, error) {
	env, err := p.call(ctx, "DescribeDomainRecordInfo", map[string]string{
		"RecordId": strings.TrimSpace(recordID),
	}, cfg)
	if err != nil {
		return Record{}, err
	}
	var parsed struct {
		RecordID   string `json:"RecordId"`
		DomainName string `json:"DomainName"`
		RR         string `json:"RR"`
		Type       string `json:"Type"`
		Value      string `json:"Value"`
		TTL        int    `json:"TTL"`
		Priority   int    `json:"Priority"`
		Line       string `json:"Line"`
		Status     string `json:"Status"`
	}
	if len(env.Raw) == 0 || json.Unmarshal(env.Raw, &parsed) != nil {
		return Record{}, invalidResponseError()
	}
	rid := strings.TrimSpace(parsed.RecordID)
	if rid == "" || strings.TrimSpace(parsed.DomainName) == "" {
		return Record{}, invalidResponseError()
	}
	line := strings.TrimSpace(parsed.Line)
	if line == "" {
		line = "default"
	}
	return Record{
		RecordID: rid, DomainName: strings.TrimSpace(parsed.DomainName),
		RR: strings.TrimSpace(parsed.RR), Type: strings.TrimSpace(parsed.Type),
		Value: strings.TrimSpace(parsed.Value), TTL: ttlOrDefault(parsed.TTL),
		Priority: parsed.Priority, Line: line, Status: strings.TrimSpace(parsed.Status),
	}, nil
}

// CreateRecord calls AddDomainRecord and returns the created record identity.
func (p *AliDNSProvider) CreateRecord(ctx context.Context, in CreateRecordInput, cfg Config) (Record, error) {
	extra := map[string]string{
		"DomainName": strings.TrimSpace(in.DomainName),
		"RR":         strings.TrimSpace(in.RR),
		"Type":       strings.TrimSpace(in.Type),
		"Value":      strings.TrimSpace(in.Value),
		"TTL":        strconv.Itoa(ttlOrDefault(in.TTL)),
		"Priority":   strconv.Itoa(in.Priority),
	}
	if line := strings.TrimSpace(in.Line); line != "" {
		extra["Line"] = line
	}
	env, err := p.call(ctx, "AddDomainRecord", extra, cfg)
	if err != nil {
		return Record{}, err
	}
	var parsed struct {
		RecordID string `json:"RecordId"`
	}
	if decodeErr := json.Unmarshal(env.Raw, &parsed); decodeErr != nil {
		return Record{}, invalidResponseError()
	}
	if strings.TrimSpace(parsed.RecordID) == "" {
		return Record{}, invalidResponseError()
	}
	line := strings.TrimSpace(in.Line)
	if line == "" {
		line = "default"
	}
	return Record{
		RecordID: parsed.RecordID, DomainName: strings.TrimSpace(in.DomainName),
		RR: strings.TrimSpace(in.RR), Type: strings.TrimSpace(in.Type), Value: strings.TrimSpace(in.Value),
		TTL: ttlOrDefault(in.TTL), Priority: in.Priority, Line: line,
	}, nil
}

// UpdateRecord calls UpdateDomainRecord (full replacement of rr/type/value).
// The response must confirm the mutation with a RequestId (or Code OK); an
// empty 200 body is surfaced as invalid_response, never as success.
func (p *AliDNSProvider) UpdateRecord(ctx context.Context, in UpdateRecordInput, cfg Config) (Record, error) {
	extra := map[string]string{
		"RecordId": strings.TrimSpace(in.RecordID),
		"RR":       strings.TrimSpace(in.RR),
		"Type":     strings.TrimSpace(in.Type),
		"Value":    strings.TrimSpace(in.Value),
		"TTL":      strconv.Itoa(ttlOrDefault(in.TTL)),
		"Priority": strconv.Itoa(in.Priority),
	}
	if line := strings.TrimSpace(in.Line); line != "" {
		extra["Line"] = line
	}
	env, err := p.call(ctx, "UpdateDomainRecord", extra, cfg)
	if err != nil {
		return Record{}, err
	}
	var parsed struct {
		RecordID  string `json:"RecordId"`
		RequestID string `json:"RequestId"`
		Code      string `json:"Code"`
	}
	if len(env.Raw) == 0 || json.Unmarshal(env.Raw, &parsed) != nil {
		return Record{}, invalidResponseError()
	}
	if strings.TrimSpace(parsed.RequestID) == "" && parsed.Code != "OK" {
		return Record{}, invalidResponseError()
	}
	recordID := strings.TrimSpace(parsed.RecordID)
	if recordID == "" {
		recordID = strings.TrimSpace(in.RecordID)
	}
	line := strings.TrimSpace(in.Line)
	if line == "" {
		line = "default"
	}
	return Record{
		RecordID: recordID, RR: strings.TrimSpace(in.RR), Type: strings.TrimSpace(in.Type),
		Value: strings.TrimSpace(in.Value), TTL: ttlOrDefault(in.TTL), Priority: in.Priority, Line: line,
	}, nil
}

// DeleteRecord calls DeleteDomainRecord. The response must carry a RequestId
// (or Code OK) so an empty 200 body cannot be reported as a successful delete.
func (p *AliDNSProvider) DeleteRecord(ctx context.Context, recordID string, cfg Config) error {
	env, err := p.call(ctx, "DeleteDomainRecord", map[string]string{
		"RecordId": strings.TrimSpace(recordID),
	}, cfg)
	if err != nil {
		return err
	}
	var parsed struct {
		RequestID string `json:"RequestId"`
		Code      string `json:"Code"`
	}
	if len(env.Raw) == 0 || json.Unmarshal(env.Raw, &parsed) != nil {
		return invalidResponseError()
	}
	if strings.TrimSpace(parsed.RequestID) == "" && parsed.Code != "OK" {
		return invalidResponseError()
	}
	return nil
}

func pageOrDefault(page, fallback int) int {
	if page < 1 {
		return fallback
	}
	return page
}

func pageSizeOrDefault(size, fallback int) int {
	if size < 1 {
		return fallback
	}
	if size > 100 {
		return 100
	}
	return size
}

func ttlOrDefault(ttl int) int {
	if ttl < 1 {
		return 600
	}
	return ttl
}
