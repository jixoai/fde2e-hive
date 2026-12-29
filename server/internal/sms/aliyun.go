package sms

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// AliyunProvider adapts Alibaba Cloud Dysmsapi (2017-05-25). The RPC signing
// and response mapping live here; no aliyun CLI or vendor SDK is involved.
type AliyunProvider struct {
	// HTTPClient defaults to a bounded client. Tests inject a client whose
	// transport targets an httptest server via cfg.Endpoint.
	HTTPClient *http.Client
	// Now overrides the clock for deterministic signing tests.
	Now func() time.Time
}

const (
	aliyunAPIVersion      = "2017-05-25"
	aliyunDefaultEndpoint = "https://dysmsapi.aliyuncs.com/"
	aliyunRegionDefault   = "cn-hangzhou"
)

func (p *AliyunProvider) Name() string { return ProviderAliyun }

func (p *AliyunProvider) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now().UTC()
}

func (p *AliyunProvider) client(cfg Config) *http.Client {
	if p.HTTPClient != nil {
		return p.HTTPClient
	}
	c := &http.Client{
		Timeout: 10 * time.Second,
		// Provider RPC endpoints never redirect; refusing redirects also stops a
		// custom endpoint from bouncing a request onto loopback/metadata hosts.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if cfg.Transport != nil {
		c.Transport = cfg.Transport
	}
	return c
}

func (p *AliyunProvider) endpoint(cfg Config) string {
	ep := strings.TrimSpace(cfg.Endpoint)
	if ep == "" {
		ep = aliyunDefaultEndpoint
	}
	return ep
}

func (p *AliyunProvider) region(cfg Config) string {
	if r := strings.TrimSpace(cfg.RegionID); r != "" {
		return r
	}
	return aliyunRegionDefault
}

// aliyunPercentEncode applies Aliyun RPC percent-encoding: encodeURIComponent
// plus ! ' ( ) * mapped to their %XX forms.
func aliyunPercentEncode(value string) string {
	encoded := url.QueryEscape(value)
	replacer := strings.NewReplacer(
		"+", "%20", "*", "%2A", "%7E", "~", "!", "%21", "'", "%27", "(", "%28", ")", "%29",
	)
	return replacer.Replace(encoded)
}

// AliyunSign computes the RPC HMAC-SHA1 signature for params (action/version
// parameter set) using the GET method signature scheme.
func AliyunSign(params map[string]string, accessKeySecret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, aliyunPercentEncode(k)+"="+aliyunPercentEncode(params[k]))
	}
	canonical := strings.Join(parts, "&")
	stringToSign := "GET&" + aliyunPercentEncode("/") + "&" + aliyunPercentEncode(canonical)
	mac := hmac.New(sha1.New, []byte(accessKeySecret+"&"))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// aliyunSignedQuery builds the signed query string for one RPC call. params
// must not contain Signature.
func (p *AliyunProvider) aliyunSignedQuery(action string, extra map[string]string, cfg Config) string {
	params := map[string]string{
		"Action":           action,
		"Version":          aliyunAPIVersion,
		"Format":           "JSON",
		"AccessKeyId":      cfg.AccessKeyID,
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureVersion": "1.0",
		"SignatureNonce":   randomNonce(),
		"Timestamp":        p.now().UTC().Format("2006-01-02T15:04:05Z"),
		"RegionId":         p.region(cfg),
	}
	for k, v := range extra {
		if v != "" {
			params[k] = v
		}
	}
	params["Signature"] = AliyunSign(params, cfg.AccessKeySecret)
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, aliyunPercentEncode(k)+"="+aliyunPercentEncode(params[k]))
	}
	return strings.Join(parts, "&")
}

func randomNonce() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return strings.ToUpper(hex.EncodeToString(buf))
}

type aliyunEnvelope struct {
	Code      string `json:"Code"`
	Message   string `json:"Message"`
	RequestID string `json:"RequestId"`
	BizID     string `json:"BizId"`
	// QuerySendDetails fields
	SmsSendDetailDTOs *struct {
		SmsSendDetailDTO []aliyunSendDetail `json:"SmsSendDetailDTO"`
	} `json:"SmsSendDetailDTOs"`
	// QuerySmsSignList fields
	SmsSignList *struct {
		SmsSign []map[string]any `json:"SmsSign"`
	} `json:"SmsSignList"`
}

type aliyunSendDetail struct {
	PhoneNum    string `json:"PhoneNum"`
	SendStatus  int    `json:"SendStatus"`
	ErrCode     string `json:"ErrCode"`
	Content     string `json:"Content"`
	SendDate    string `json:"SendDate"`
	ReceiveDate string `json:"ReceiveDate"`
	OutID       string `json:"OutId"`
}

func (p *AliyunProvider) call(ctx context.Context, action string, extra map[string]string, cfg Config) (*aliyunEnvelope, error) {
	if strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.AccessKeySecret) == "" {
		return nil, &ErrProviderError{Provider: ProviderAliyun, Code: "missing_credentials", Message: "AccessKey 未配置"}
	}
	query := p.aliyunSignedQuery(action, extra, cfg)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.endpoint(cfg)+"?"+query, nil)
	if err != nil {
		return nil, &ErrProviderError{Provider: ProviderAliyun, Code: "invalid_request", Message: "请求构造失败"}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.client(cfg).Do(req)
	if err != nil {
		return nil, &ErrProviderError{Provider: ProviderAliyun, Code: "transport_error", Message: "无法连接阿里云短信服务", Retryable: true}
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, &ErrProviderError{Provider: ProviderAliyun, Code: "transport_error", Message: "读取阿里云响应失败", Retryable: true}
	}
	var env aliyunEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, &ErrProviderError{Provider: ProviderAliyun, Code: "invalid_response", Message: fmt.Sprintf("阿里云响应无法解析（HTTP %d）", resp.StatusCode)}
	}
	if resp.StatusCode != http.StatusOK || env.Code != "OK" {
		code := strings.TrimSpace(env.Code)
		if code == "" {
			if resp.StatusCode != http.StatusOK {
				code = fmt.Sprintf("http_%d", resp.StatusCode)
			} else {
				// HTTP 200 without Code=="OK" is not a successful RPC response.
				code = "invalid_response"
			}
		}
		return &env, &ErrProviderError{
			Provider:  ProviderAliyun,
			Code:      code,
			Message:   aliyunErrorMessage(code),
			Retryable: isRetryableAliyun(code, resp.StatusCode),
		}
	}
	return &env, nil
}

func isRetryableAliyun(code string, status int) bool {
	switch code {
	case "isp.SYSTEM_ERROR", "isv.BUSINESS_LIMIT_CONTROL":
		return true
	}
	return status >= 500
}

// aliyunErrorMessage maps provider codes to stable user-facing text. The raw
// upstream Message is never returned or stored: it can echo PhoneNumbers or
// TemplateParam and would put PII back into API responses and the database.
func aliyunErrorMessage(code string) string {
	switch code {
	case "isv.SMS_SIGN_NAME_ILLEGAL", "isv.SMS_SIGNATURE_ILLEGAL", "isv.SMS_SIGN_ILLEGAL", "isv.SIGN_STATE_ILLEGAL":
		return "签名不可用或未审核通过"
	case "isv.SMS_TEMPLATE_ILLEGAL", "isv.TEMPLATE_MISSING_PARAMETERS":
		return "模板不可用、未审核或参数不匹配"
	case "isv.SMS_SIGNATURE_SCENE_ILLEGAL":
		return "签名与模板场景不匹配"
	case "isv.MOBILE_NUMBER_ILLEGAL":
		return "手机号格式不正确"
	case "isv.MOBILE_COUNT_OVER_LIMIT":
		return "单次号码数超过上限"
	case "isv.BUSINESS_LIMIT_CONTROL", "isv.DAY_LIMIT_CONTROL", "isv.MONTH_LIMIT_CONTROL":
		return "触发流控或额度限制"
	case "isv.OUT_OF_SERVICE", "isv.AMOUNT_NOT_ENOUGH":
		return "短信额度不足或服务未开通"
	case "isv.BLACK_KEY_CONTROL_LIMIT":
		return "号码在黑名单中"
	case "isp.RAM_PERMISSION_DENY":
		return "AccessKey 权限不足"
	case "invalid_response":
		return "阿里云短信服务响应异常"
	case "transport_error":
		return "无法连接阿里云短信服务"
	}
	return "阿里云短信服务拒绝请求"
}

// Send calls SendSms for one phone number with one set of template params.
func (p *AliyunProvider) Send(ctx context.Context, req SendRequest, cfg Config) (SendResult, error) {
	paramsJSON, err := json.Marshal(req.TemplateParam)
	if err != nil {
		return SendResult{}, &ErrProviderError{Provider: ProviderAliyun, Code: "invalid_request", Message: "模板参数无法序列化"}
	}
	extra := map[string]string{
		"PhoneNumbers":  req.To,
		"SignName":      req.SignName,
		"TemplateCode":  req.TemplateCode,
		"TemplateParam": string(paramsJSON),
		"OutId":         req.OutID,
	}
	env, callErr := p.call(ctx, "SendSms", extra, cfg)
	if callErr != nil {
		var pe *ErrProviderError
		if errors.As(callErr, &pe) {
			return SendResult{Accepted: false, ErrorCode: pe.Code, ErrorMessage: pe.Message, Retryable: pe.Retryable}, nil
		}
		return SendResult{}, callErr
	}
	return SendResult{
		Accepted:      env.Code == "OK",
		ProviderMsgID: env.BizID,
		ProviderReqID: env.RequestID,
		ErrorCode:     "",
		ErrorMessage:  "",
		Retryable:     false,
		Raw:           map[string]any{"code": env.Code, "bizId": env.BizID, "requestId": env.RequestID},
	}, nil
}

// QueryStatus calls QuerySendDetails for one phone number + biz id + send date.
func (p *AliyunProvider) QueryStatus(ctx context.Context, req QueryStatusRequest, cfg Config) (QueryStatusResult, error) {
	sendDate := req.SendDate
	if sendDate.IsZero() {
		sendDate = p.now()
	}
	extra := map[string]string{
		"PhoneNumber": req.To,
		"SendDate":    sendDate.UTC().Format("20060102"),
		"BizId":       req.ProviderMsgID,
		"PageSize":    "10",
		"CurrentPage": "1",
	}
	env, callErr := p.call(ctx, "QuerySendDetails", extra, cfg)
	if callErr != nil {
		var pe *ErrProviderError
		if errors.As(callErr, &pe) {
			return QueryStatusResult{}, pe
		}
		return QueryStatusResult{}, callErr
	}
	if env.SmsSendDetailDTOs == nil || len(env.SmsSendDetailDTOs.SmsSendDetailDTO) == 0 {
		return QueryStatusResult{Found: false}, nil
	}
	var detail aliyunSendDetail
	matched := false
	for _, d := range env.SmsSendDetailDTOs.SmsSendDetailDTO {
		if req.To != "" && d.PhoneNum != "" && d.PhoneNum != req.To {
			continue
		}
		detail = d
		matched = true
		break
	}
	if !matched {
		return QueryStatusResult{Found: false}, nil
	}
	res := QueryStatusResult{Found: true, ErrorCode: detail.ErrCode}
	switch detail.SendStatus {
	case 3:
		// Delivered is a success, not an error: leave error_code/error_message empty.
		res.Status = StatusDelivered
		res.ErrorCode = ""
	case 2:
		res.Status = StatusDeliveryFailed
		res.ErrorCode = strings.TrimSpace(detail.ErrCode)
		res.ErrorMessage = aliyunErrorMessage(res.ErrorCode)
	default:
		res.Status = StatusSent
		res.ErrorCode = ""
	}
	return res, nil
}

// Check calls QuerySmsSignList with a tiny page as a read-only credential probe.
func (p *AliyunProvider) Check(ctx context.Context, cfg Config) error {
	_, err := p.call(ctx, "QuerySmsSignList", map[string]string{"PageIndex": "1", "PageSize": "1"}, cfg)
	if err != nil {
		var pe *ErrProviderError
		if errors.As(err, &pe) {
			return pe
		}
		return err
	}
	return nil
}
