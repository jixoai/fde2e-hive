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

// ErrDryRun stops a command right after its request plan was printed. The CLI
// root turns it into exit code 0: a dry run never produces a response body, so
// command bodies must not try to decode one.
var ErrDryRun = errors.New("dry run: request not sent")

// Request describes one API call. Path must start with "/" and may include a
// query string.
type Request struct {
	Method string
	Path   string
	Body   []byte
	// ContentType overrides the JSON default for binary/raw uploads (Webmail
	// attachments are streamed as their own media type). Empty means JSON.
	ContentType string
	// Headers carries extra request headers (Idempotency-Key). They are
	// overwritten by the transport-level headers this client owns.
	Headers http.Header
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

	// DryRun makes every call a no-op that records the resolved request into
	// Trace instead of hitting the network. A successful dry run still returns
	// an empty 204 response so command bodies keep their normal shape.
	DryRun bool
	// Trace receives one line per resolved request (method, path, body size
	// summary). Only populated when DryRun is set; never carries credentials.
	Trace io.Writer
	// Debug logs request/response metadata (method, path, status, bytes) to
	// Trace; bodies and Authorization headers are never printed.
	Debug bool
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

// newRequest builds the authenticated request shared by Do and Stream so the
// auth/user-agent/body plumbing cannot drift between the two paths. accept is
// the only per-caller header.
func (c *Client) newRequest(ctx context.Context, request Request, accept string) (*http.Request, error) {
	method := strings.ToUpper(strings.TrimSpace(request.Method))
	if method == "" {
		return nil, fmt.Errorf("HTTP 方法为空")
	}
	if !strings.HasPrefix(request.Path, "/") {
		return nil, fmt.Errorf("API 路径必须以 / 开头：%q", request.Path)
	}
	var bodyReader io.Reader
	if request.Body != nil {
		bodyReader = strings.NewReader(string(request.Body))
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Origin+request.Path, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败：%w", err)
	}
	req.Header.Set("Accept", accept)
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if request.Body != nil {
		contentType := request.ContentType
		if contentType == "" {
			contentType = "application/json"
		}
		req.Header.Set("Content-Type", contentType)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	// Caller-supplied headers last so Accept/Accept-Encoding negotiation stays
	// client-owned, but Authorization cannot be overridden by a command.
	for name, values := range request.Headers {
		if strings.EqualFold(name, "Authorization") {
			continue
		}
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	return req, nil
}

// Do performs the request and buffers the response. Non-2xx responses are
// returned as *Error; transport failures are wrapped without the token.
func (c *Client) Do(ctx context.Context, request Request) (*Response, error) {
	if c.DryRun {
		return c.dryRun(request)
	}
	req, err := c.newRequest(ctx, request, "application/json")
	if err != nil {
		return nil, err
	}
	if c.Debug {
		c.tracef("→ %s %s (body %d bytes)", req.Method, redactPath(request.Path), len(request.Body))
	}
	resp, err := c.HTTP.Do(req) //nolint:gosec // origin is user-owned configuration
	if err != nil {
		return nil, fmt.Errorf("请求 %s %s 失败：%w",
			req.Method, redactPath(request.Path), sanitizeTransportError(err))
	}
	defer func() { _ = resp.Body.Close() }()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败：%w", err)
	}
	if c.Debug {
		c.tracef("← %d %s %s (%d bytes)", resp.StatusCode, req.Method, redactPath(request.Path), len(payload))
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

// Stream performs the request and copies a successful body into w without
// buffering it, so binary downloads (skill tarballs) are not limited by
// maxResponseBytes. Non-2xx responses are still returned as *Error with a
// bounded read, and redirects are refused for the same reason as Do.
func (c *Client) Stream(ctx context.Context, request Request, w io.Writer) (int64, http.Header, error) {
	if c.DryRun {
		if _, err := c.dryRun(request); err != nil {
			return 0, nil, err
		}
		return 0, nil, nil
	}
	// A download is binary: ask for bytes first, JSON only as a fallback so an
	// error body still comes back as the Hive error contract.
	req, err := c.newRequest(ctx, request, "application/octet-stream, application/json;q=0.5")
	if err != nil {
		return 0, nil, err
	}
	resp, err := c.HTTP.Do(req) //nolint:gosec // origin is user-owned configuration
	if err != nil {
		return 0, nil, fmt.Errorf("请求 %s %s 失败：%w",
			req.Method, redactPath(request.Path), sanitizeTransportError(err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return 0, nil, fmt.Errorf("服务返回重定向（HTTP %d），已拒绝跟随", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Error bodies are small JSON documents; cap the read so a proxy
		// streaming HTML cannot flood memory.
		payload, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if readErr != nil {
			return 0, nil, fmt.Errorf("读取响应失败：%w", readErr)
		}
		return 0, nil, parseError(resp.StatusCode, payload)
	}
	written, err := io.Copy(w, resp.Body)
	if err != nil {
		return written, resp.Header, fmt.Errorf("读取下载流失败：%w", err)
	}
	return written, resp.Header, nil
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

// tracef writes one diagnostic line to Trace (debug/dry-run output).
func (c *Client) tracef(format string, args ...any) {
	if c.Trace == nil {
		return
	}
	fmt.Fprintf(c.Trace, format+"\n", args...)
}

// dryRun records the request without touching the network and stops the
// command: there is no response, so decoding one would produce a bogus error.
// The summary deliberately omits header values and body content (method, path,
// body byte count only) so credentials never appear in the plan output.
func (c *Client) dryRun(request Request) (*Response, error) {
	method := strings.ToUpper(strings.TrimSpace(request.Method))
	if method == "" {
		return nil, fmt.Errorf("HTTP 方法为空")
	}
	if !strings.HasPrefix(request.Path, "/") {
		return nil, fmt.Errorf("API 路径必须以 / 开头：%q", request.Path)
	}
	// The dry-run plan is the whole point of the flag, so the query string is
	// kept (it is request shape, not credential material); bodies print as a
	// byte count only.
	summary := fmt.Sprintf("dry-run: %s %s%s", method, c.Origin, request.Path)
	if len(request.Body) > 0 {
		summary += fmt.Sprintf("（body %d bytes）", len(request.Body))
	}
	c.tracef("%s", summary)
	return nil, ErrDryRun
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

	// actionOverride replaces the computed next step; commands set it when the
	// generic advice names the wrong surface (see OverrideAction).
	actionOverride string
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
	case "E_APP_NOT_CONFIGURED":
		return "该应用还没有完成 Hive 侧配置（服务地址或凭据缺失）。"
	case "E_APP_UPSTREAM_DENIED":
		return "Hive 持有的应用凭据缺少该操作所需能力，或凭据已被吊销。"
	case "E_APP_UNAVAILABLE":
		return "应用服务暂时无法响应；Hive 其它功能不受影响。"
	}
	return strings.TrimSpace(e.Hint)
}

// ActionText returns the most actionable next step for this error.
func (e *Error) ActionText() string {
	if e.actionOverride != "" {
		return e.actionOverride
	}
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
		return "请稍后重试（服务端限流，退避后重试即可）。"
	case "E_UNAVAILABLE":
		return "请稍后重试；持续失败请联系管理员。"
	case "E_APP_NOT_CONFIGURED":
		return "请联系管理员在 Hive 侧完成该应用的 URL 与凭据配置后重试。"
	case "E_APP_UPSTREAM_DENIED":
		return "请联系管理员补充应用侧授权（例如技能库文件浏览能力）后重试。"
	case "E_APP_UNAVAILABLE":
		return "稍后重试；持续失败请联系管理员检查应用服务健康状态。"
	case "E_ORIGIN_FORBIDDEN":
		return "检查 `--origin` / `HIVE_ORIGIN` 与后端允许的 origin 配置。"
	case "E_FORBIDDEN":
		if strings.Contains(e.Message, "管理员") {
			return "该操作需要管理员能力：请用管理员账号执行 `hive auth login`，或用 `--profile` 切换到管理员 profile。"
		}
	case "E_NOT_FOUND":
		return "用对应的 list 命令（例如 `hive tunnels list`）确认 id 是否正确。"
	case "E_CONFLICT":
		return "按提示调整后重试：label 冲突请换一个名称；带宽不足可降低 --bandwidth-kbps，或先释放闲置隧道。"
	case "E_BANDWIDTH_EXHAUSTED":
		return "用 `hive tunnels bandwidth` 查看额度，或先用 `hive tunnels revoke <id>` 释放不再使用的隧道。"
	case "E_CREDENTIAL_NOT_REVEALABLE":
		return "先轮换一次令牌（`hive tunnels rotate-token <id> --yes`），之后再查看凭据。"
	}
	return strings.TrimSpace(e.Action)
}

// AddHint appends a command-scoped hint (for example the capability a route
// needs) without discarding the server's own hint.
func (e *Error) AddHint(hint string) {
	hint = strings.TrimSpace(hint)
	if hint == "" {
		return
	}
	if existing := strings.TrimSpace(e.Hint); existing != "" {
		e.Hint = existing + "；" + hint
		return
	}
	e.Hint = hint
}

// OverrideAction replaces the generic next step with a command-specific one
// (the generic "run the list command" text names a list surface, which is wrong for
// the app surfaces).
func (e *Error) OverrideAction(action string) {
	if trimmed := strings.TrimSpace(action); trimmed != "" {
		e.actionOverride = trimmed
	}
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
	case "E_CREDENTIAL_NOT_REVEALABLE":
		return "该隧道没有保存可回显的凭据"
	case "E_UNAVAILABLE":
		return "服务暂时不可用"
	case "E_INTERNAL":
		return "服务内部错误"
	case "E_APP_NOT_CONFIGURED":
		return "该应用尚未接入 Hive"
	case "E_APP_UPSTREAM_DENIED":
		return "应用拒绝了本次访问"
	case "E_APP_UNAVAILABLE":
		return "应用暂时不可用，请稍后重试"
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
