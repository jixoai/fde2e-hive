// Package ucloudrpc is Hive's UCloud RPC transport: request signing, fixed
// endpoint invocation, action whitelist and fixed error mapping.
//
// Wire contract (UCloud UAPI):
//   - Endpoint is fixed to https://api.ucloud.cn (SSRF guard; production never
//     takes a user-supplied endpoint).
//   - Parameters are sent as an application/x-www-form-urlencoded POST body
//     (no signature or credential in the URL query).
//   - Signature = SHA1 hex of sorted "name+value" pairs (PublicKey itself is a
//     normal signed parameter) with the AccessKey Secret (PrivateKey) appended.
//   - Response carries RetCode (0 = success), Action and a free-form Message.
//
// This package never echoes the upstream Message into errors (it can contain
// account details) and never logs parameters or credentials. Only read-only
// Describe*/GetRegion actions are retried (max 2 retries on 429/5xx/network).
package ucloudrpc

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the fixed UCloud public API endpoint.
	DefaultBaseURL = "https://api.ucloud.cn"
	// DefaultTimeout bounds every RPC call.
	DefaultTimeout = 30 * time.Second
	// MaxResponseBytes caps a response body (1 MiB); larger bodies are refused.
	MaxResponseBytes = 1 << 20
	// MaxReadRetries is the retry budget for idempotent read-only actions.
	MaxReadRetries = 2
	// DefaultRetryBackoff is the base backoff between read retries.
	DefaultRetryBackoff = 300 * time.Millisecond
)

// allowedActions is the V1 action whitelist. Destructive operations (create,
// delete, reinstall, password reset, resize, EIP/firewall writes) are absent on
// purpose and are refused before any network call.
var allowedActions = map[string]struct{}{
	"GetRegion":              {},
	"DescribeULHostInstance": {},
	"DescribeUHostInstance":  {},
	"StartULHostInstance":    {},
	"StopULHostInstance":     {},
	"RebootULHostInstance":   {},
	"StartUHostInstance":     {},
	"StopUHostInstance":      {},
	"RebootUHostInstance":    {},
}

// AllowedAction reports whether action is in the V1 whitelist.
func AllowedAction(action string) bool {
	_, ok := allowedActions[strings.TrimSpace(action)]
	return ok
}

// AllowedActions returns the V1 whitelist in sorted order (for tests/docs).
func AllowedActions() []string {
	out := make([]string, 0, len(allowedActions))
	for action := range allowedActions {
		out = append(out, action)
	}
	sort.Strings(out)
	return out
}

// IsReadOnlyAction reports whether action is idempotent and safe to retry.
func IsReadOnlyAction(action string) bool {
	action = strings.TrimSpace(action)
	return action == "GetRegion" || strings.HasPrefix(action, "Describe")
}

// Config describes one UCloud client. Production wiring sets only the keys
// (BaseURL stays empty => DefaultBaseURL).
type Config struct {
	// BaseURL is a test-only override. Production callers must leave it empty
	// so the endpoint stays fixed at https://api.ucloud.cn.
	BaseURL    string
	PublicKey  string
	PrivateKey string
	// Transport overrides the default HTTP transport (tests may inject).
	Transport http.RoundTripper
	// HTTPClient, when set, replaces the default bounded/no-redirect client.
	HTTPClient *http.Client
	// Sleep overrides the retry backoff wait (tests use a no-op).
	Sleep func(ctx context.Context, d time.Duration) error
	// RetryBackoff overrides DefaultRetryBackoff when positive.
	RetryBackoff time.Duration
}

// Response is a successful UCloud response. Raw keeps the full body for the
// service-specific decoding; the upstream Message is deliberately not stored.
type Response struct {
	Action  string
	RetCode int
	Raw     json.RawMessage
}

// Error is a provider failure with a stable code and fixed user-facing text.
// It never carries the upstream Message or any request parameter.
type Error struct {
	Code       string
	RetCode    int
	Message    string
	HTTPStatus int
	Retryable  bool
}

func (e *Error) Error() string {
	return fmt.Sprintf("ucloudrpc %s: %s", e.Code, e.Message)
}

// RetCodeErrorCode converts a non-zero UCloud RetCode to the stable error code
// spelling used in logs, errors[] entries and HTTP technical details.
func RetCodeErrorCode(retCode int) string {
	return "retcode_" + strconv.Itoa(retCode)
}

// ErrorText maps error codes (internal codes and retcode_<n>) to fixed Chinese
// user-facing text. The raw upstream Message is never returned: it can echo
// account identifiers or credential hints.
func ErrorText(code string) string {
	switch code {
	case "invalid_response":
		return "UCloud 服务响应异常"
	case "transport_error":
		return "无法连接 UCloud 服务"
	case "timeout":
		return "UCloud 请求超时"
	case "response_too_large":
		return "UCloud 服务响应过大"
	case "invalid_request":
		return "请求构造失败"
	case "missing_credentials":
		return "UCloud 凭证未配置"
	case "action_not_allowed":
		return "UCloud 接口不在白名单"
	}
	if retCode, ok := retCodeFromErrorCode(code); ok {
		switch retCode {
		case 170, 171, 172:
			return "UCloud 凭证校验失败"
		case 150, 173, 178, 240:
			return "UCloud 账号权限不足"
		case 162, 163:
			return "UCloud 地域不存在"
		case 140, 154, 229, 230:
			return "UCloud 请求参数不合法"
		case 160:
			return "UCloud 账户余额不足"
		case 161:
			return "UCloud 配额不足"
		case 164:
			return "UCloud 禁止操作该资源"
		case 165:
			return "UCloud 请求过于频繁"
		case -1, 100, 110, 130, 151, 152, 153:
			return "UCloud 服务暂时不可用"
		case 301:
			return "UCloud 登录 IP 受限"
		}
		return "UCloud 拒绝请求"
	}
	if strings.HasPrefix(code, "http_") {
		switch {
		case code == "http_429":
			return "UCloud 请求过于频繁"
		case strings.HasPrefix(code, "http_5"):
			return "UCloud 服务暂时不可用"
		}
		return "UCloud 拒绝请求"
	}
	return "UCloud 拒绝请求"
}

func retCodeFromErrorCode(code string) (int, bool) {
	if !strings.HasPrefix(code, "retcode_") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(code, "retcode_"))
	if err != nil {
		return 0, false
	}
	return n, true
}

// FormatValue formats a parameter value with UCloud's signing rules: bools as
// lowercase true/false and integral floats without a trailing ".0".
func FormatValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return strconv.FormatFloat(x, 'f', -1, 64)
		}
		if x == math.Trunc(x) && x >= math.MinInt64 && x <= math.MaxInt64 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return FormatValue(float64(x))
	case int:
		return strconv.Itoa(x)
	case int8:
		return strconv.FormatInt(int64(x), 10)
	case int16:
		return strconv.FormatInt(int64(x), 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint:
		return strconv.FormatUint(uint64(x), 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	default:
		return fmt.Sprint(x)
	}
}

// Sign computes the UCloud SHA1 hex signature over params (which MUST include
// PublicKey; Action/Region/other request parameters are all part of the signed
// string) with the AccessKey Secret appended.
func Sign(params map[string]string, privateKey string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString(params[k])
	}
	b.WriteString(privateKey)
	sum := sha1.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// SignValues is Sign for typed values using FormatValue.
func SignValues(params map[string]any, privateKey string) string {
	converted := make(map[string]string, len(params))
	for k, v := range params {
		converted[k] = FormatValue(v)
	}
	return Sign(converted, privateKey)
}

// Client is a stateless UCloud RPC client (safe for concurrent use).
type Client struct {
	cfg Config
}

// NewClient builds a client. Empty BaseURL falls back to DefaultBaseURL.
func NewClient(cfg Config) *Client {
	return &Client{cfg: cfg}
}

func (c *Client) baseURL() string {
	if v := strings.TrimSpace(c.cfg.BaseURL); v != "" {
		return v
	}
	return DefaultBaseURL
}

func (c *Client) retryBackoff() time.Duration {
	if c.cfg.RetryBackoff > 0 {
		return c.cfg.RetryBackoff
	}
	return DefaultRetryBackoff
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.cfg.Sleep != nil {
		return c.cfg.Sleep(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func noRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func (c *Client) httpClient() *http.Client {
	if c.cfg.HTTPClient != nil {
		// Clone so the injected client cannot loosen the no-redirect/bounded
		// policy while keeping its transport (e.g. httptest TLS).
		cloned := *c.cfg.HTTPClient
		cloned.CheckRedirect = noRedirect
		if cloned.Timeout == 0 {
			cloned.Timeout = DefaultTimeout
		}
		return &cloned
	}
	cl := &http.Client{
		Timeout:       DefaultTimeout,
		CheckRedirect: noRedirect,
	}
	if c.cfg.Transport != nil {
		cl.Transport = c.cfg.Transport
	}
	return cl
}

// Call executes one whitelisted UCloud action as a form POST. Read-only
// actions (Describe*/GetRegion) are retried up to MaxReadRetries times with
// exponential backoff on 429/5xx/network failures; lifecycle writes are never
// retried.
func (c *Client) Call(ctx context.Context, action string, params map[string]string) (*Response, error) {
	action = strings.TrimSpace(action)
	if !AllowedAction(action) {
		return nil, &Error{Code: "action_not_allowed", Message: ErrorText("action_not_allowed")}
	}
	if strings.TrimSpace(c.cfg.PublicKey) == "" || strings.TrimSpace(c.cfg.PrivateKey) == "" {
		return nil, &Error{Code: "missing_credentials", Message: ErrorText("missing_credentials")}
	}
	attempts := 1
	if IsReadOnlyAction(action) {
		attempts += MaxReadRetries
	}
	var (
		lastResp *Response
		lastErr  error
	)
	for attempt := 0; attempt < attempts; attempt++ {
		resp, err := c.callOnce(ctx, action, params)
		if err == nil {
			return resp, nil
		}
		lastResp, lastErr = resp, err
		var rpcErr *Error
		if !errors.As(err, &rpcErr) || !rpcErr.Retryable || attempt == attempts-1 {
			return resp, err
		}
		if ctx.Err() != nil {
			return resp, err
		}
		if sleepErr := c.sleep(ctx, c.retryBackoff()<<attempt); sleepErr != nil {
			return lastResp, lastErr
		}
	}
	return lastResp, lastErr
}

func (c *Client) callOnce(ctx context.Context, action string, params map[string]string) (*Response, error) {
	form := make(map[string]string, len(params)+2)
	for k, v := range params {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		form[k] = v
	}
	form["Action"] = action
	form["PublicKey"] = c.cfg.PublicKey
	form["Signature"] = Sign(form, c.cfg.PrivateKey)

	values := url.Values{}
	for k, v := range form {
		values.Set(k, v)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL(), strings.NewReader(values.Encode()))
	if err != nil {
		return nil, &Error{Code: "invalid_request", Message: ErrorText("invalid_request")}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "fde2e-hive-ucloudrpc/1.0")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		code := "transport_error"
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) || (errors.As(err, &netErr) && netErr.Timeout()) {
			code = "timeout"
		}
		return nil, &Error{Code: code, Message: ErrorText(code), Retryable: true}
	}
	defer func() { _ = resp.Body.Close() }()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	if readErr != nil {
		return nil, &Error{Code: "transport_error", Message: ErrorText("transport_error"), Retryable: true}
	}
	if len(raw) > MaxResponseBytes {
		return nil, &Error{Code: "response_too_large", Message: ErrorText("response_too_large"), HTTPStatus: resp.StatusCode}
	}

	env := &Response{}
	var wire struct {
		RetCode *int   `json:"RetCode"`
		Action  string `json:"Action"`
	}
	decoded := json.Unmarshal(raw, &wire) == nil && wire.RetCode != nil
	if decoded {
		env.RetCode = *wire.RetCode
		env.Action = wire.Action
	}
	env.Raw = raw

	if resp.StatusCode != http.StatusOK {
		code := "http_" + strconv.Itoa(resp.StatusCode)
		return env, &Error{
			Code:       code,
			Message:    ErrorText(code),
			HTTPStatus: resp.StatusCode,
			Retryable:  resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500,
		}
	}
	if !decoded {
		return env, &Error{Code: "invalid_response", Message: ErrorText("invalid_response"), HTTPStatus: resp.StatusCode}
	}
	if env.RetCode != 0 {
		code := RetCodeErrorCode(env.RetCode)
		return env, &Error{
			Code:       code,
			RetCode:    env.RetCode,
			Message:    ErrorText(code),
			HTTPStatus: resp.StatusCode,
		}
	}
	return env, nil
}
