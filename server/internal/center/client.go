package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// UserAgent identifies Hive's outbound center traffic.
const UserAgent = "fde2e-hive-center"

const (
	// DefaultMaxJSONBytes bounds buffered center JSON (manifest/index).
	DefaultMaxJSONBytes int64 = 8 << 20
	connectTimeout            = 3 * time.Second
	headerTimeout             = 10 * time.Second
)

// ErrorKind is the user-facing class of a center upstream failure.
type ErrorKind int

const (
	// KindUnavailable: network error, timeout, 5xx, oversized or invalid body.
	KindUnavailable ErrorKind = iota + 1
	// KindNotFound: center returned 404.
	KindNotFound
)

// Error is a sanitized center failure. Summary is internal-only and never
// echoes upstream body text.
type Error struct {
	Kind       ErrorKind
	StatusCode int
	Summary    string
	Op         string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("%s: center status %d (%s)", e.Op, e.StatusCode, e.Summary)
	}
	return fmt.Sprintf("%s: %s", e.Op, e.Summary)
}

// Client is the shared center HTTP client (GET only; center is static read).
// A nil Client is valid and behaves as unconfigured.
type Client struct {
	origin        string
	http          *http.Client
	maxJSONBytes  int64
	retryDelay    time.Duration
	problemReason string
}

// NewClient builds a center client for origin (scheme+host, no trailing slash).
// An empty origin returns nil (callers answer E_APP_NOT_CONFIGURED).
func NewClient(origin string) *Client {
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin == "" {
		return nil
	}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   connectTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   connectTimeout,
		ResponseHeaderTimeout: headerTimeout,
		ExpectContinueTimeout: time.Second,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
	}
	return &Client{
		origin: origin,
		http: &http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		maxJSONBytes: DefaultMaxJSONBytes,
		retryDelay:   120 * time.Millisecond,
	}
}

// Origin returns the configured origin ("" when nil).
func (c *Client) Origin() string {
	if c == nil {
		return ""
	}
	return c.origin
}

// Manifest is the subset of /api/v1/manifest the console shows.
type Manifest struct {
	Revision    string              `json:"revision"`
	GeneratedAt string              `json:"generatedAt"`
	Marketplace ManifestMarketplace `json:"marketplace"`
	Publishers  []ManifestPublisher `json:"publishers"`
	Apps        []ManifestApp       `json:"apps"`
}

type ManifestMarketplace struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Website string `json:"website"`
}

type ManifestPublisher struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Verified bool   `json:"verified"`
}

type ManifestApp struct {
	ID            string                  `json:"id"`
	Name          string                  `json:"name"`
	PublisherID   string                  `json:"publisherId"`
	Kind          string                  `json:"kind"`
	Category      string                  `json:"category"`
	Keywords      []string                `json:"keywords"`
	Summary       string                  `json:"summary"`
	Description   string                  `json:"description"`
	Icons         map[string]ManifestIcon `json:"icons"`
	Platforms     []string                `json:"platforms"`
	LatestVersion *ManifestVersion        `json:"latestVersion"`
	Channels      []string                `json:"channels"`
	Source        string                  `json:"source"`
	Availability  string                  `json:"availability"`
}

type ManifestIcon struct {
	Sha256 string `json:"sha256"`
	Sizes  []int  `json:"sizes"`
	Fmt    string `json:"fmt"`
}

type ManifestVersion struct {
	Version    string `json:"version"`
	ReleasedAt string `json:"releasedAt"`
	Status     string `json:"status"`
}

// IconIndex is /icons/index.json (version 1: sizes + apps map).
type IconIndex struct {
	Version int                  `json:"version"`
	Sizes   []int                `json:"sizes"`
	Apps    map[string]IconEntry `json:"apps"`
}

// IconEntry is one icon set in /icons/index.json.
// Namespace is only present on entries written by Hive (HiveIconHashNamespace):
// CI-generated entries have no namespace and their sha256 is the CI IconSet
// hash; Hive entries carry a Hive-namespace hash and must not overwrite CI keys.
type IconEntry struct {
	Name         string `json:"name"`
	Sha256       string `json:"sha256"`
	MasterSha256 string `json:"masterSha256"`
	Sizes        []int  `json:"sizes"`
	Namespace    string `json:"namespace,omitempty"`
}

// Manifest fetches GET {origin}/api/v1/manifest.
func (c *Client) Manifest(ctx context.Context) (*Manifest, *Error) {
	if c == nil {
		return nil, &Error{Kind: KindUnavailable, Summary: "未配置应用中心地址"}
	}
	var out Manifest
	if err := c.getJSON(ctx, "/api/v1/manifest", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Icons fetches GET {origin}/icons/index.json.
func (c *Client) Icons(ctx context.Context) (*IconIndex, *Error) {
	if c == nil {
		return nil, &Error{Kind: KindUnavailable, Summary: "未配置应用中心地址"}
	}
	var out IconIndex
	if err := c.getJSON(ctx, "/icons/index.json", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) getJSON(ctx context.Context, path string, out any) *Error {
	rawURL := c.origin + path
	op := "GET " + path
	var lastErr *Error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 && c.retryDelay > 0 {
			select {
			case <-time.After(c.retryDelay):
			case <-ctx.Done():
				return &Error{Kind: KindUnavailable, Summary: "请求被取消", Op: op}
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return &Error{Kind: KindUnavailable, Summary: "请求构造失败", Op: op}
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", UserAgent)
		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = classifyNetworkError(ctx, err, op)
			continue
		}
		if resp.StatusCode == http.StatusOK {
			return c.decodeBody(resp, op, out)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		upstreamErr := classifyStatus(resp, op)
		if resp.StatusCode >= 500 && attempt == 0 {
			lastErr = upstreamErr
			continue
		}
		return upstreamErr
	}
	if lastErr == nil {
		lastErr = &Error{Kind: KindUnavailable, Summary: "上游不可达", Op: op}
	}
	return lastErr
}

func (c *Client) decodeBody(resp *http.Response, op string, out any) *Error {
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, c.maxJSONBytes+1))
	if err != nil {
		return &Error{Kind: KindUnavailable, Summary: "读取响应失败", Op: op}
	}
	if int64(len(raw)) > c.maxJSONBytes {
		return &Error{Kind: KindUnavailable, Summary: "响应超过大小上限", Op: op}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &Error{Kind: KindUnavailable, Summary: "响应不是有效 JSON", Op: op}
	}
	return nil
}

func classifyNetworkError(ctx context.Context, err error, op string) *Error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: KindUnavailable, Summary: "响应超时", Op: op}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return &Error{Kind: KindUnavailable, Summary: "请求被取消", Op: op}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &Error{Kind: KindUnavailable, Summary: "响应超时", Op: op}
	}
	return &Error{Kind: KindUnavailable, Summary: "无法连接上游", Op: op}
}

func classifyStatus(resp *http.Response, op string) *Error {
	e := &Error{StatusCode: resp.StatusCode, Op: op}
	if resp.StatusCode == http.StatusNotFound {
		e.Kind = KindNotFound
		e.Summary = "上游没有该资源"
		return e
	}
	e.Kind = KindUnavailable
	if resp.StatusCode >= 500 {
		e.Summary = "上游内部错误"
	} else {
		e.Summary = "上游拒绝了请求"
	}
	return e
}
