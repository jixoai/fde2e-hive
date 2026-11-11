// Package apiclient is the tiny HTTP layer shared by every CLI command. It
// enforces the Hive error contract ({code,message,hint,action,technical}),
// never logs request bodies, and refuses to follow redirects so a bearer
// token cannot be forwarded to an unexpected host.
package apiclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// maxResponseBytes bounds response buffering (8 MiB is far beyond any Hive
// pagination payload and protects scripts from a misbehaving origin).
const maxResponseBytes = 8 << 20

// Request describes one API call. Path must start with "/" and may include a
// query string.
type Request struct {
	Method string
	Path   string
	Body   []byte
}

// Response is a buffered successful response.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// Client is a per-origin, per-token API caller.
type Client struct {
	Origin    string
	Token     string
	HTTP      *http.Client
	UserAgent string
}

// New builds a client. A nil HTTP client uses http.DefaultClient.
func New(origin, token string, httpClient *http.Client, userAgent string) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		Origin:    strings.TrimRight(origin, "/"),
		Token:     token,
		HTTP:      httpClient,
		UserAgent: userAgent,
	}
}

// Do performs the request and buffers the response. Non-2xx responses are
// returned as *Error; transport failures are wrapped without the token.
func (c *Client) Do(ctx context.Context, request Request) (*Response, error) {
	method := strings.ToUpper(strings.TrimSpace(request.Method))
	if method == "" {
		return nil, fmt.Errorf("HTTP 方法为空")
	}
	if !strings.HasPrefix(request.Path, "/") {
		return nil, fmt.Errorf("API 路径必须以 / 开头：%q", request.Path)
	}
	target := c.Origin + request.Path

	var bodyReader io.Reader
	if request.Body != nil {
		bodyReader = strings.NewReader(string(request.Body))
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败：%w", err)
	}
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if request.Body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}

	resp, err := c.HTTP.Do(req) //nolint:gosec // origin is user-owned configuration
	if err != nil {
		return nil, fmt.Errorf("请求 %s %s 失败：%w", method, redactPath(request.Path), sanitizeTransportError(err))
	}
	defer func() { _ = resp.Body.Close() }()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败：%w", err)
	}
	if len(payload) > maxResponseBytes {
		return nil, fmt.Errorf("响应体超过 %d 字节上限", maxResponseBytes)
	}
	response := &Response{Status: resp.StatusCode, Header: resp.Header, Body: payload}

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, fmt.Errorf("服务返回重定向（HTTP %d），已拒绝跟随", resp.StatusCode)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return response, nil
	}
	return nil, parseError(resp.StatusCode, payload)
}

// WithQuery appends encoded query values to path.
func WithQuery(path string, values url.Values) string {
	if len(values) == 0 {
		return path
	}
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + values.Encode()
}

// Detail is one technical field-level error detail.
type Detail struct {
	Message  string `json:"message"`
	Location string `json:"location,omitempty"`
}

// Error is a non-2xx Hive API response. Code is the stable E_* identifier.
type Error struct {
	Status  int
	Code    string
	Message string
	Hint    string
	Action  string
	Details []Detail
}

// Error implements error with a human-readable single line.
func (e *Error) Error() string {
	message := strings.TrimSpace(e.Message)
	if message == "" {
		message = defaultMessage(e.Code)
	}
	if message == "" {
		message = fmt.Sprintf("请求失败（HTTP %d）", e.Status)
	}
	if e.Code != "" {
		return fmt.Sprintf("%s（%s）", message, e.Code)
	}
	return message
}

// HintText returns the most actionable hint for this error.
func (e *Error) HintText() string {
	switch e.Code {
	case "E_ACCOUNT_BANNED":
		return "账号已被管理员禁用。"
	case "E_UNAVAILABLE":
		return "服务暂时不可用。"
	case "E_ORIGIN_FORBIDDEN":
		return "当前 origin 未被服务端允许。"
	}
	return strings.TrimSpace(e.Hint)
}

// ActionText returns the most actionable next step for this error.
func (e *Error) ActionText() string {
	switch e.Code {
	case "E_UNAUTHENTICATED":
		return "请运行 `hive auth login` 重新登录。"
	case "E_ACCOUNT_BANNED":
		return "请联系 Hive 管理员解除禁用。"
	case "E_PASSWORD_CHANGE_REQUIRED":
		return "请先在网页端修改初始密码，再重新登录 CLI。"
	case "E_INITIAL_PASSWORD_EXPIRED":
		return "请联系管理员重置初始密码。"
	case "E_RATE_LIMITED":
		return "请稍后重试。"
	case "E_UNAVAILABLE":
		return "请稍后重试；持续失败请联系管理员。"
	case "E_ORIGIN_FORBIDDEN":
		return "检查 `--origin` / `HIVE_ORIGIN` 与后端允许的 origin 配置。"
	case "E_FORBIDDEN":
		if strings.Contains(e.Message, "管理员") {
			return "该操作需要管理员能力：请用管理员账号执行 `hive auth login`，或用 `--profile` 切换到管理员 profile。"
		}
	case "E_NOT_FOUND":
		return "用对应的 list 命令（例如 `hive endpoints list`）确认 id 是否正确。"
	case "E_CONFLICT":
		return "按提示调整后重试：label 冲突请换一个名称；带宽不足可降低 --bandwidth-kbps，或先释放闲置接入点。"
	case "E_BANDWIDTH_EXHAUSTED":
		return "用 `hive endpoints bandwidth` 查看额度，或先用 `hive endpoints revoke <id>` 释放不再使用的接入点。"
	}
	return strings.TrimSpace(e.Action)
}

func defaultMessage(code string) string {
	switch code {
	case "E_VALIDATION":
		return "请求参数无效"
	case "E_UNAUTHENTICATED":
		return "未登录或登录已过期"
	case "E_FORBIDDEN":
		return "没有权限执行该操作"
	case "E_ORIGIN_FORBIDDEN":
		return "请求来源不被允许"
	case "E_PASSWORD_CHANGE_REQUIRED":
		return "首次登录须先修改初始密码"
	case "E_INVALID_CREDENTIALS":
		return "账号或密码错误"
	case "E_INITIAL_PASSWORD_EXPIRED":
		return "初始密码已过期"
	case "E_ACCOUNT_BANNED":
		return "账号已被禁用"
	case "E_RATE_LIMITED":
		return "请求过于频繁"
	case "E_NOT_FOUND":
		return "资源不存在"
	case "E_CONFLICT":
		return "操作冲突，请刷新后重试"
	case "E_BANDWIDTH_EXHAUSTED":
		return "带宽额度不足"
	case "E_UNAVAILABLE":
		return "服务暂时不可用"
	case "E_INTERNAL":
		return "服务内部错误"
	default:
		return ""
	}
}

func parseError(status int, payload []byte) *Error {
	var decoded struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		Hint      string `json:"hint"`
		Action    string `json:"action"`
		Technical *struct {
			Details []Detail `json:"details"`
		} `json:"technical"`
	}
	apiErr := &Error{Status: status}
	if err := json.Unmarshal(payload, &decoded); err != nil || decoded.Code == "" {
		if reason := statusMessage(status); reason != "" {
			apiErr.Message = fmt.Sprintf("请求失败（HTTP %d）：%s（响应不是 Hive 错误格式）", status, reason)
		} else {
			apiErr.Message = fmt.Sprintf("请求失败（HTTP %d），响应不是 Hive 错误格式", status)
		}
		return apiErr
	}
	apiErr.Code = decoded.Code
	apiErr.Message = decoded.Message
	apiErr.Hint = decoded.Hint
	apiErr.Action = decoded.Action
	if decoded.Technical != nil {
		apiErr.Details = decoded.Technical.Details
	}
	return apiErr
}

// statusMessage is the human fallback for non-Hive error bodies (a proxy or
// gateway answering instead of the API). It keeps the common statuses
// actionable, especially 403 (admin capability) and 409 (label/bandwidth).
func statusMessage(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "请求参数无效（检查必填项、枚举与取值范围）"
	case http.StatusUnauthorized:
		return "未认证或登录已过期"
	case http.StatusForbidden:
		return "没有权限执行该操作（管理接口需要管理员能力）"
	case http.StatusNotFound:
		return "资源不存在（检查 id 与 origin 是否正确）"
	case http.StatusConflict:
		return "操作冲突（常见原因：label 已被占用或带宽额度不足）"
	case http.StatusUnprocessableEntity:
		return "请求未通过业务校验"
	case http.StatusTooManyRequests:
		return "请求过于频繁"
	case http.StatusInternalServerError:
		return "服务内部错误"
	case http.StatusServiceUnavailable:
		return "服务暂时不可用"
	}
	return ""
}

// redactPath drops the query string from error messages: `hive api` accepts
// arbitrary paths and query values are not worth echoing on failure.
func redactPath(path string) string {
	if index := strings.IndexByte(path, '?'); index >= 0 {
		return path[:index]
	}
	return path
}

// sanitizeTransportError strips the URL from *url.Error so presigned query
// parameters (if a caller ever uses them) cannot reach stderr.
func sanitizeTransportError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("%s %s：%v", urlErr.Op, redactPath(urlErr.URL), urlErr.Err)
	}
	return err
}
