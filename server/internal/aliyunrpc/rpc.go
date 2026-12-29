// Package aliyunrpc is Hive's shared Alibaba Cloud RPC transport: percent
// encoding, HMAC-SHA1 request signing, form-POST invocation and fixed error
// mapping. Services (SMS, RAM account validation, DNS) each keep their own
// action/version/probe; this package only owns the wire contract and never
// echoes upstream Message text into errors (it can contain PII or secrets).
package aliyunrpc

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultTimeout bounds every RPC call unless the injected HTTPClient
	// carries its own timeout.
	DefaultTimeout = 10 * time.Second
	// STSDefaultEndpoint is the global STS endpoint (no RegionId).
	STSDefaultEndpoint = "https://sts.aliyuncs.com/"
	// STSActionVersion is the GetCallerIdentity API version.
	STSActionVersion = "2015-04-01"
)

// Config describes one Aliyun RPC call. Zero values fall back safely.
type Config struct {
	Endpoint        string
	AccessKeyID     string
	AccessKeySecret string
	// RegionID is sent only when non-empty (STS and AliDNS omit it).
	RegionID string
	// Transport overrides the default HTTP transport (the HTTP layer injects
	// the SSRF-guarded transport for operator endpoints).
	Transport http.RoundTripper
	// HTTPClient, when set, replaces the default bounded/no-redirect client
	// (used by httptest-based unit tests).
	HTTPClient *http.Client
	// Now overrides the clock for deterministic signatures.
	Now func() time.Time
	// RequireOK requires Code=="OK" explicitly (SMS responses). When false,
	// HTTP 200 with an empty Code is also success (STS and AliDNS omit Code).
	RequireOK bool
}

// Envelope is the generic RPC response. Raw keeps the full body for
// service-specific decoding.
type Envelope struct {
	Code      string
	Message   string
	RequestID string
	Raw       json.RawMessage
}

// Error is a provider failure with a fixed user-facing message; it never
// carries the raw upstream Message.
type Error struct {
	Code       string
	Message    string
	HTTPStatus int
	Retryable  bool
}

func (e *Error) Error() string {
	return fmt.Sprintf("aliyunrpc %s: %s", e.Code, e.Message)
}

// PercentEncode applies Aliyun RPC percent-encoding: encodeURIComponent plus
// ! ' ( ) * mapped to their %XX forms.
func PercentEncode(value string) string {
	encoded := url.QueryEscape(value)
	replacer := strings.NewReplacer(
		"+", "%20", "*", "%2A", "%7E", "~", "!", "%21", "'", "%27", "(", "%28", ")", "%29",
	)
	return replacer.Replace(encoded)
}

// Sign computes the RPC HMAC-SHA1 POST signature for params (action/version
// parameter set) using the form-POST signature scheme.
func Sign(params map[string]string, accessKeySecret string) string {
	return signMethod("POST", params, accessKeySecret)
}

func signMethod(method string, params map[string]string, accessKeySecret string) string {
	canonical := canonicalQuery(params)
	stringToSign := strings.ToUpper(method) + "&" + PercentEncode("/") + "&" + PercentEncode(canonical)
	mac := hmac.New(sha1.New, []byte(accessKeySecret+"&"))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func canonicalQuery(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, PercentEncode(k)+"="+PercentEncode(params[k]))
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

func nowUTC(cfg Config) time.Time {
	if cfg.Now != nil {
		return cfg.Now().UTC()
	}
	return time.Now().UTC()
}

func client(cfg Config) *http.Client {
	// Provider RPC endpoints never redirect; refusing redirects also stops a
	// custom endpoint from bouncing a request onto loopback/metadata hosts.
	noRedirect := func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	if cfg.HTTPClient != nil {
		// Clone so the injected client cannot loosen the no-redirect/bounded
		// policy while keeping its transport (e.g. httptest TLS).
		c := *cfg.HTTPClient
		c.CheckRedirect = noRedirect
		if c.Timeout == 0 {
			c.Timeout = DefaultTimeout
		}
		return &c
	}
	c := &http.Client{
		Timeout:       DefaultTimeout,
		CheckRedirect: noRedirect,
	}
	if cfg.Transport != nil {
		c.Transport = cfg.Transport
	}
	return c
}

func endpoint(cfg Config) string {
	return strings.TrimSpace(cfg.Endpoint)
}

// NormalizeCode validates an upstream provider code before it is stored,
// logged or surfaced in an error. Only compact identifier-shaped codes pass
// (Aliyun codes look like isv.SMS_TEMPLATE_ILLEGAL); anything else becomes the
// fixed "provider_error" code so upstream text can never be reflected.
func NormalizeCode(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if len(v) > 64 {
		return "provider_error"
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == '-':
		default:
			return "provider_error"
		}
	}
	return v
}

// ErrorText maps provider response codes to stable user-facing text. The raw
// upstream Message is never returned: it can echo PhoneNumbers, TemplateParam
// or credential details.
func ErrorText(code string) string {
	switch code {
	case "invalid_response":
		return "阿里云服务响应异常"
	case "transport_error":
		return "无法连接阿里云服务"
	case "invalid_request":
		return "请求构造失败"
	case "missing_credentials":
		return "AccessKey 未配置"
	case "isp.RAM_PERMISSION_DENY":
		return "AccessKey 权限不足"
	case "UnsupportedHTTPMethod":
		return "阿里云接口不支持该请求方法"
	}
	return "阿里云拒绝请求"
}

func isRetryable(code string, status int) bool {
	switch code {
	case "transport_error", "isp.SYSTEM_ERROR":
		return true
	}
	return status >= 500
}

// Call signs and executes one Aliyun RPC request as a form POST
// (application/x-www-form-urlencoded). Signature and all parameters travel in
// the body; nothing secret is put in the URL query. Success requires HTTP 200
// and Code=="OK" (or Code=="" when cfg.AllowEmptyCode).
func Call(ctx context.Context, action, version string, extra map[string]string, cfg Config) (*Envelope, error) {
	action = strings.TrimSpace(action)
	if action == "" {
		return nil, &Error{Code: "invalid_request", Message: ErrorText("invalid_request")}
	}
	ep := endpoint(cfg)
	if ep == "" {
		return nil, &Error{Code: "invalid_request", Message: ErrorText("invalid_request")}
	}
	if strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.AccessKeySecret) == "" {
		return nil, &Error{Code: "missing_credentials", Message: ErrorText("missing_credentials")}
	}
	params := map[string]string{
		"Action":           action,
		"Version":          version,
		"Format":           "JSON",
		"AccessKeyId":      cfg.AccessKeyID,
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureVersion": "1.0",
		"SignatureNonce":   randomNonce(),
		"Timestamp":        nowUTC(cfg).Format("2006-01-02T15:04:05Z"),
	}
	if region := strings.TrimSpace(cfg.RegionID); region != "" {
		params["RegionId"] = region
	}
	for k, v := range extra {
		if k == "" || v == "" {
			continue
		}
		params[k] = v
	}
	params["Signature"] = Sign(params, cfg.AccessKeySecret)
	body := canonicalQuery(params)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep, strings.NewReader(body))
	if err != nil {
		return nil, &Error{Code: "invalid_request", Message: ErrorText("invalid_request")}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client(cfg).Do(req)
	if err != nil {
		return nil, &Error{Code: "transport_error", Message: ErrorText("transport_error"), Retryable: true}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, &Error{Code: "transport_error", Message: ErrorText("transport_error"), Retryable: true}
	}
	// Decode into a wire struct so a response containing a top-level "Raw" key
	// cannot overwrite Envelope.Raw (which keeps the raw body for callers).
	var wire struct {
		Code      string `json:"Code"`
		Message   string `json:"Message"`
		RequestID string `json:"RequestId"`
	}
	parseErr := json.Unmarshal(raw, &wire)
	code := NormalizeCode(wire.Code)
	env := &Envelope{Code: code, Message: wire.Message, RequestID: wire.RequestID, Raw: raw}
	if resp.StatusCode != http.StatusOK {
		if code == "" {
			code = fmt.Sprintf("http_%d", resp.StatusCode)
		}
		return env, &Error{
			Code:       code,
			Message:    ErrorText(code),
			HTTPStatus: resp.StatusCode,
			Retryable:  isRetryable(code, resp.StatusCode),
		}
	}
	if parseErr != nil {
		return env, &Error{Code: "invalid_response", Message: ErrorText("invalid_response"), HTTPStatus: resp.StatusCode}
	}
	okCode := code == "OK" || (!cfg.RequireOK && code == "")
	if !okCode {
		if code == "" {
			// HTTP 200 without Code=="OK" is not a successful RPC response.
			code = "invalid_response"
		}
		return env, &Error{
			Code:       code,
			Message:    ErrorText(code),
			HTTPStatus: resp.StatusCode,
			Retryable:  isRetryable(code, resp.StatusCode),
		}
	}
	return env, nil
}
