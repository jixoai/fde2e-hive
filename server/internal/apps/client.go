package apps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// UserAgent identifies Hive's outbound BFF traffic at the upstream. It carries
// no version so a dependency can allowlist it stably.
const UserAgent = "fde2e-hive-bff"

const (
	// DefaultMaxJSONBytes bounds buffered upstream JSON (lists/detail). Event
	// detail payloads are ~15 KiB in practice; 8 MiB leaves generous headroom
	// while still refusing a runaway response.
	DefaultMaxJSONBytes int64 = 8 << 20

	connectTimeout = 3 * time.Second
	// headerTimeout is the total deadline for ordinary reads (connect + TLS +
	// response headers). Handlers also bound the whole call with a context.
	headerTimeout = 10 * time.Second
)

// Kind is the user-facing class of an upstream failure. The HTTP layer maps it
// to one of the three E_APP_* codes (plus E_RATE_LIMITED / E_NOT_FOUND), never
// forwarding upstream text.
type Kind int

const (
	// KindBadRequest: the upstream rejected the request (4xx other than
	// 401/403/404/429), or pointed at a redirect we refuse to follow.
	KindBadRequest Kind = iota + 1
	// KindNotFound: upstream returned 404.
	KindNotFound
	// KindDenied: upstream returned 401/403 (missing/insufficient credential).
	KindDenied
	// KindRateLimited: upstream returned 429; Retry-After is passed through.
	KindRateLimited
	// KindUnavailable: network error, timeout, 5xx, oversized or invalid body.
	KindUnavailable
)

// Error is a sanitized upstream failure. Summary is a short internal phrase
// (never the upstream body) that is safe to log next to a request id.
type Error struct {
	Kind       Kind
	StatusCode int
	RetryAfter time.Duration
	Summary    string
	Op         string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("%s: upstream status %d (%s)", e.Op, e.StatusCode, e.Summary)
	}
	return fmt.Sprintf("%s: %s", e.Op, e.Summary)
}

// Client is the shared outbound HTTP client. Reads (GET/HEAD) are retried once
// on network errors and 5xx; writes are never retried because Bugsink actions
// are non-idempotent and Skills lifecycle writes must not be duplicated.
type Client struct {
	http         *http.Client
	maxJSONBytes int64
	// retryDelay is the pause between the two read attempts. Tests shorten it.
	retryDelay time.Duration
}

// NewClient builds the production client: 3s connect, 10s response-header
// timeout, no redirect following, 8 MiB JSON cap.
func NewClient() *Client {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   connectTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   connectTimeout,
		ResponseHeaderTimeout: headerTimeout,
		ExpectContinueTimeout: time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
	}
	return &Client{
		http: &http.Client{
			Transport: transport,
			// Refuse every redirect. Following a same-host redirect hides a
			// misconfigured base URL, and following a cross-host redirect
			// would leak the upstream credential to another origin.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		maxJSONBytes: DefaultMaxJSONBytes,
		retryDelay:   120 * time.Millisecond,
	}
}

// Do performs one upstream call and classifies non-2xx responses. The caller
// owns resp.Body on success.
func (c *Client) Do(ctx context.Context, method, rawURL string, header http.Header, body []byte) (*http.Response, *Error) {
	op := method + " " + stripQuery(rawURL)
	attempts := 1
	if method == http.MethodGet || method == http.MethodHead {
		attempts = 2
	}

	var lastErr *Error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 && c.retryDelay > 0 {
			select {
			case <-time.After(c.retryDelay):
			case <-ctx.Done():
				return nil, &Error{Kind: KindUnavailable, Summary: "请求被取消", Op: op}
			}
		}

		var reader io.Reader
		if len(body) > 0 {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
		if err != nil {
			return nil, &Error{Kind: KindBadRequest, Summary: "请求构造失败", Op: op}
		}
		for key, values := range header {
			for _, value := range values {
				req.Header.Add(key, value)
			}
		}
		req.Header.Set("User-Agent", UserAgent)
		if len(body) > 0 && req.Header.Get("Content-Type") == "" {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = classifyNetworkError(ctx, err, op)
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}

		upstreamErr := classifyStatus(resp, op)
		// Drain a small amount so the connection can be reused; never read
		// unbounded error bodies (an upstream could stream a huge payload).
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()

		if resp.StatusCode >= 500 && attempts > 1 && attempt+1 < attempts {
			lastErr = upstreamErr
			continue
		}
		return nil, upstreamErr
	}
	if lastErr == nil {
		lastErr = &Error{Kind: KindUnavailable, Summary: "上游不可达", Op: op}
	}
	return nil, lastErr
}

// DoJSON performs a request and decodes a bounded JSON response into out.
// out may be nil for responses whose body is irrelevant.
func (c *Client) DoJSON(ctx context.Context, method, rawURL string, header http.Header, body []byte, out any) *Error {
	resp, upstreamErr := c.Do(ctx, method, rawURL, header, body)
	if upstreamErr != nil {
		return upstreamErr
	}
	defer resp.Body.Close()

	limited := io.LimitReader(resp.Body, c.maxJSONBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return &Error{Kind: KindUnavailable, Summary: "读取上游响应失败", Op: method + " " + stripQuery(rawURL)}
	}
	if int64(len(raw)) > c.maxJSONBytes {
		return &Error{Kind: KindUnavailable, Summary: "上游响应超过大小上限", Op: method + " " + stripQuery(rawURL)}
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &Error{Kind: KindUnavailable, Summary: "上游响应不是有效 JSON", Op: method + " " + stripQuery(rawURL)}
	}
	return nil
}

func classifyNetworkError(ctx context.Context, err error, op string) *Error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: KindUnavailable, Summary: "上游响应超时", Op: op}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return &Error{Kind: KindUnavailable, Summary: "请求被取消", Op: op}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &Error{Kind: KindUnavailable, Summary: "上游响应超时", Op: op}
	}
	return &Error{Kind: KindUnavailable, Summary: "无法连接上游", Op: op}
}

func classifyStatus(resp *http.Response, op string) *Error {
	err := &Error{StatusCode: resp.StatusCode, Op: op}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		err.Kind = KindDenied
		err.Summary = "上游拒绝了凭据或能力不足"
	case resp.StatusCode == http.StatusNotFound:
		err.Kind = KindNotFound
		err.Summary = "上游没有该资源"
	case resp.StatusCode == http.StatusTooManyRequests:
		err.Kind = KindRateLimited
		err.Summary = "上游限流"
		err.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		err.Kind = KindBadRequest
		err.Summary = "上游返回重定向（BFF 不跟随）"
	case resp.StatusCode >= 500:
		err.Kind = KindUnavailable
		err.Summary = "上游内部错误"
	default:
		err.Kind = KindBadRequest
		err.Summary = "上游拒绝了请求参数"
	}
	return err
}

// parseRetryAfter accepts both delta-seconds and HTTP-date, clamped to 5
// minutes so a broken header cannot park the UI for an hour.
func parseRetryAfter(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(raw); err == nil && seconds > 0 {
		d := time.Duration(seconds) * time.Second
		if d > 5*time.Minute {
			d = 5 * time.Minute
		}
		return d
	}
	if when, err := http.ParseTime(raw); err == nil {
		d := time.Until(when)
		if d > 0 {
			if d > 5*time.Minute {
				d = 5 * time.Minute
			}
			return d
		}
	}
	return 0
}

// stripQuery keeps logs free of user-supplied search terms.
func stripQuery(rawURL string) string {
	if idx := strings.IndexByte(rawURL, '?'); idx >= 0 {
		return rawURL[:idx]
	}
	return rawURL
}
