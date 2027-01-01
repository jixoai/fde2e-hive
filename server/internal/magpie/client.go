// Package magpie is the Hive-side client for the Magpie web API.
//
// Hive never hands the Magpie web key to clients. It logs in to the Magpie web
// UI with MAGPIE_WEB_KEY once, resolves a caller API key to its caller-key id
// through the masked list, and proxies /api/usage/requests with the response
// structure preserved. The caller-key summaries in the response are narrowed to
// the requested key so one customer's query never exposes another's usage.
package magpie

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL is the hosted Magpie web origin.
const DefaultBaseURL = "https://magpie.aiweb.xin"

// Errors returned by the client. Callers map them to Hive API errors without
// echoing upstream bodies (which may contain account metadata).
var (
	// ErrNotConfigured means MAGPIE_WEB_KEY is empty.
	ErrNotConfigured = errors.New("magpie: web key not configured")
	// ErrKeyNotFound means an API key did not match any Magpie caller key.
	ErrKeyNotFound = errors.New("magpie: api key not found")
	// ErrKeyAmbiguous means a masked key matched more than one caller key.
	ErrKeyAmbiguous = errors.New("magpie: api key matches multiple caller keys")
	// ErrUnauthorized means Magpie rejected the web login cookie.
	ErrUnauthorized = errors.New("magpie: web login rejected")
	// ErrInvalidAPIKey means Magpie's gateway rejected the API key on /me.
	ErrInvalidAPIKey = errors.New("magpie: gateway api key rejected")
	// ErrUpstream means Magpie returned an unexpected status or malformed body.
	ErrUpstream = errors.New("magpie: upstream error")
)

// maxUsageBody bounds one proxied usage response (Magpie's 100-row page is
// hundreds of KiB; 16 MiB leaves plenty of headroom without allowing a memory
// blow-up from a broken upstream).
const maxUsageBody = 16 << 20

// allowedUsageParams is the whitelist of Magpie ledger query filters Hive
// forwards. Everything else (including any callerKey the caller might try to
// set) is dropped; Hive sets callerKey itself from the resolved API key.
var allowedUsageParams = []string{
	"period", "offset", "limit", "tz", "day", "agent", "purpose", "provider",
	"account", "computer", "via", "route", "failed", "retried", "model", "q",
}

// normalizePeriod maps the client-friendly "24h" spelling onto Magpie's own
// period id. Magpie accepts today, last:24h, 7d, 30d and all; an unknown value
// silently falls back to 30d there, so Hive always sends a canonical id.
func normalizePeriod(period string) string {
	switch strings.TrimSpace(period) {
	case "", "30d":
		return "30d"
	case "24h", "last:24h":
		return "last:24h"
	case "today", "7d", "all":
		return strings.TrimSpace(period)
	default:
		return strings.TrimSpace(period)
	}
}

type keyCacheEntry struct {
	id      string
	expires time.Time
}

// Client is a cookie-authenticated Magpie web client. It is safe for
// concurrent use; requests are serialized because the browser session cookie
// is shared.
type Client struct {
	baseURL     string
	webKey      string
	gatewayOnly bool
	http        *http.Client

	mu       sync.Mutex
	loggedIn bool
	keys     map[string]keyCacheEntry
}

// New builds a client. An empty webKey yields a client whose Usage returns
// ErrNotConfigured (the server still starts and reports a readable 503).
func New(baseURL, webKey string) *Client {
	return NewWithTransport(baseURL, webKey, nil)
}

// NewWithTransport builds a client whose outbound requests use transport
// (nil keeps http.DefaultTransport). Hive passes the netguard transport for
// operator-configured Magpie base URLs, while loopback tests keep the default.
func NewWithTransport(baseURL, webKey string, transport http.RoundTripper) *Client {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	jar, _ := cookiejar.New(nil)
	if transport == nil {
		transport = http.DefaultTransport
	}
	return &Client{
		baseURL: base,
		webKey:  strings.TrimSpace(webKey),
		http: &http.Client{
			Jar:       jar,
			Timeout:   25 * time.Second,
			Transport: transport,
		},
		keys: map[string]keyCacheEntry{},
	}
}

// NewGatewayOnly builds a client without a Magpie web key. It can still query
// the gateway usage endpoint (/v1/magpie/usage/requests) and /v1/magpie/me
// directly with the caller's API key as Bearer.
func NewGatewayOnly(baseURL string) *Client {
	return NewGatewayOnlyWithTransport(baseURL, nil)
}

// NewGatewayOnlyWithTransport builds a gateway-only client using transport
// (nil keeps the default transport). Hive passes the netguard transport so an
// operator-configured base URL cannot reach private ranges.
func NewGatewayOnlyWithTransport(baseURL string, transport http.RoundTripper) *Client {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	httpClient := &http.Client{Timeout: 25 * time.Second}
	if transport != nil {
		httpClient.Transport = transport
	}
	return &Client{
		baseURL:     base,
		gatewayOnly: true,
		http:        httpClient,
		keys:        map[string]keyCacheEntry{},
	}
}

// Configured reports whether a web key is present.
func (c *Client) Configured() bool {
	return c != nil && c.webKey != ""
}

// UsageCapable reports whether this client can serve a usage query: either a
// Magpie web key is configured or the client explicitly uses the
// bearer-authenticated gateway usage endpoint.
func (c *Client) UsageCapable() bool {
	return c != nil && (c.webKey != "" || c.gatewayOnly)
}

// loginLocked establishes the Magpie web cookie. Caller holds c.mu.
func (c *Client) loginLocked(ctx context.Context) error {
	if c.loggedIn {
		return nil
	}
	endpoint := c.baseURL + "/?k=" + url.QueryEscape(c.webKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		// The endpoint embeds MAGPIE_WEB_KEY in its query string; never echo
		// url.Error (or the parse error) because it would contain the key.
		return fmt.Errorf("%w: build login request", ErrUpstream)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		// url.Error includes the full request URL, so keep only a generic
		// message rather than wrapping the transport error.
		return fmt.Errorf("%w: login request failed", ErrUpstream)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return fmt.Errorf("%w: login status %d", ErrUpstream, resp.StatusCode)
	}
	c.loggedIn = true
	return nil
}

// getJSON performs an authenticated GET. Caller holds c.mu. A 401 from a
// stale cookie re-logs in once.
func (c *Client) getJSON(ctx context.Context, path string, query url.Values, dst any) error {
	if err := c.loginLocked(ctx); err != nil {
		return err
	}
	endpoint := c.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return fmt.Errorf("%w: build request: %v", ErrUpstream, err)
		}
		req.Header.Set("Accept", "application/json")
		resp, err := c.http.Do(req)
		if err != nil {
			return fmt.Errorf("%w: request: %v", ErrUpstream, err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxUsageBody))
		resp.Body.Close()
		if readErr != nil {
			return fmt.Errorf("%w: read body: %v", ErrUpstream, readErr)
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			c.loggedIn = false
			if err := c.loginLocked(ctx); err != nil {
				return err
			}
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return ErrUnauthorized
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
		}
		if err := json.Unmarshal(body, dst); err != nil {
			return fmt.Errorf("%w: decode response: %v", ErrUpstream, err)
		}
		return nil
	}
	return ErrUnauthorized
}

type callerKeysResponse struct {
	Keys []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Masked string `json:"masked"`
	} `json:"keys"`
}

// matchesMask reports whether key matches a Magpie masked spelling such as
// "sk-magpie-key-…e5a63e". The ellipsis may be U+2026 or three ASCII dots.
func matchesMask(masked, key string) bool {
	masked = strings.TrimSpace(masked)
	if masked == "" {
		return false
	}
	var prefix, suffix string
	if i := strings.Index(masked, "…"); i >= 0 {
		prefix, suffix = masked[:i], masked[i+len("…"):]
	} else if i := strings.Index(masked, "..."); i >= 0 {
		prefix, suffix = masked[:i], masked[i+3:]
	} else if i := strings.Index(masked, "*"); i >= 0 {
		prefix, suffix = masked[:i], strings.TrimLeft(masked[i:], "*")
	} else {
		return masked == key
	}
	if prefix == "" && suffix == "" {
		return false
	}
	if len(key) < len(prefix)+len(suffix) {
		return false
	}
	return strings.HasPrefix(key, prefix) && strings.HasSuffix(key, suffix)
}

func cacheKey(apiKey string) string {
	sum := sha256.Sum256([]byte(apiKey))
	return hex.EncodeToString(sum[:])
}

// resolveCallerKeyLocked maps an API key to its Magpie caller-key id. Caller
// holds c.mu.
func (c *Client) resolveCallerKeyLocked(ctx context.Context, apiKey string) (string, error) {
	hashed := cacheKey(apiKey)
	if entry, ok := c.keys[hashed]; ok && time.Now().Before(entry.expires) {
		return entry.id, nil
	}
	var list callerKeysResponse
	if err := c.getJSON(ctx, "/api/caller-keys", nil, &list); err != nil {
		return "", err
	}
	matches := make([]string, 0, 1)
	for _, k := range list.Keys {
		if matchesMask(k.Masked, apiKey) {
			matches = append(matches, k.ID)
		}
	}
	switch len(matches) {
	case 0:
		return "", ErrKeyNotFound
	case 1:
		c.keys[hashed] = keyCacheEntry{id: matches[0], expires: time.Now().Add(time.Minute)}
		return matches[0], nil
	default:
		return "", ErrKeyAmbiguous
	}
}

// Usage queries Magpie's usage request list for one API key. When a web key
// is configured it logs in and proxies /api/usage/requests (resolving caller
// key ids); otherwise it queries the gateway endpoint
// /v1/magpie/usage/requests with the API key as Bearer, which is already
// scoped to that key. Both paths preserve Magpie's JSON structure and narrow
// caller-key summaries to the requested key.
func (c *Client) Usage(ctx context.Context, apiKey string, params url.Values) (map[string]json.RawMessage, error) {
	if c == nil {
		return nil, ErrNotConfigured
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return nil, ErrKeyNotFound
	}
	if strings.TrimSpace(c.webKey) == "" {
		if !c.gatewayOnly {
			return nil, ErrNotConfigured
		}
		return c.gatewayUsage(ctx, apiKey, params)
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	callerKeyID, err := c.resolveCallerKeyLocked(ctx, apiKey)
	if err != nil {
		return nil, err
	}

	out := url.Values{}
	for _, name := range allowedUsageParams {
		if values, ok := params[name]; ok && len(values) > 0 {
			if v := strings.TrimSpace(values[0]); v != "" {
				out.Set(name, v)
			}
		}
	}
	out.Set("callerKey", callerKeyID)
	out.Set("period", normalizePeriod(out.Get("period")))
	offset := 0
	if raw := out.Get("offset"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 0 {
			offset = parsed
		}
	}
	out.Set("offset", strconv.Itoa(offset))
	limit := 100
	if raw := out.Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	out.Set("limit", strconv.Itoa(limit))

	result := map[string]json.RawMessage{}
	if err := c.getJSON(ctx, "/api/usage/requests", out, &result); err != nil {
		return nil, err
	}
	if err := scopeUsageResponse(result, callerKeyID); err != nil {
		return nil, err
	}
	if err := transformUsageModels(result); err != nil {
		return nil, err
	}
	return result, nil
}

// gatewayUsage queries the bearer-authenticated gateway usage endpoint. The
// endpoint returns the full Magpie usage structure scoped to the presented
// API key; Hive still runs the requested-model transform and caller-key
// filtering as defense in depth. Gateway validation rejects unsupported
// filters (tz) so they are dropped before the upstream call.
func (c *Client) gatewayUsage(ctx context.Context, apiKey string, params url.Values) (map[string]json.RawMessage, error) {
	query := url.Values{}
	for _, name := range allowedUsageParams {
		if name == "tz" {
			continue
		}
		if values, ok := params[name]; ok && len(values) > 0 {
			if v := strings.TrimSpace(values[0]); v != "" {
				query.Set(name, v)
			}
		}
	}
	query.Set("period", normalizePeriod(query.Get("period")))
	if raw := query.Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			if parsed < 1 {
				parsed = 1
			}
			if parsed > 200 {
				parsed = 200
			}
			query.Set("limit", strconv.Itoa(parsed))
		}
	}
	endpoint := c.baseURL + "/v1/magpie/usage/requests"
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build gateway usage request", ErrUpstream)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: gateway usage request failed", ErrUpstream)
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxUsageBody))
	resp.Body.Close()
	if readErr != nil {
		return nil, fmt.Errorf("%w: read gateway usage body", ErrUpstream)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrKeyNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: gateway usage status %d", ErrUpstream, resp.StatusCode)
	}
	result := map[string]json.RawMessage{}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("%w: decode gateway usage response", ErrUpstream)
	}
	if err := transformUsageModels(result); err != nil {
		return nil, err
	}
	return result, nil
}

// Me calls Magpie's official gateway self endpoint /v1/magpie/me with the
// caller's API key and returns the JSON object verbatim (models, limits and
// usage as Magpie reports them). It does not use the web session cookie.
func (c *Client) Me(ctx context.Context, apiKey string) (map[string]json.RawMessage, error) {
	if c == nil {
		return nil, ErrNotConfigured
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return nil, ErrKeyNotFound
	}
	endpoint := c.baseURL + "/v1/magpie/me"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request", ErrUpstream)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: me request failed", ErrUpstream)
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxUsageBody))
	if readErr != nil {
		return nil, fmt.Errorf("%w: read me body", ErrUpstream)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrInvalidAPIKey
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: me status %d", ErrUpstream, resp.StatusCode)
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("%w: decode me response", ErrUpstream)
	}
	return result, nil
}

// scopeUsageResponse keeps only the matched caller key in the summary arrays
// while preserving every other field and the exact JSON shape.
func scopeUsageResponse(result map[string]json.RawMessage, callerKeyID string) error {
	if raw, ok := result["callerKeys"]; ok {
		scoped, err := filterKeyIDArray(raw, callerKeyID, "callerKeyId")
		if err != nil {
			return err
		}
		result["callerKeys"] = scoped
	}
	if rawRows, ok := result["rows"]; ok {
		scoped, err := filterRowsByCallerKey(rawRows, callerKeyID)
		if err != nil {
			return err
		}
		result["rows"] = scoped
	}
	rawBy, ok := result["by"]
	if !ok {
		return nil
	}
	var by map[string]json.RawMessage
	if err := json.Unmarshal(rawBy, &by); err != nil {
		return fmt.Errorf("%w: decode by object: %v", ErrUpstream, err)
	}
	if rawKeys, ok := by["callerKey"]; ok {
		scoped, err := filterKeyIDArray(rawKeys, callerKeyID, "id")
		if err != nil {
			return err
		}
		by["callerKey"] = scoped
	}
	encodedBy, err := json.Marshal(by)
	if err != nil {
		return fmt.Errorf("%w: encode by object: %v", ErrUpstream, err)
	}
	result["by"] = encodedBy
	if rawSeries, ok := result["series"]; ok {
		scoped, err := scopeSeriesCallerKeys(rawSeries, callerKeyID)
		if err != nil {
			return err
		}
		result["series"] = scoped
	}
	return nil
}

// scopeSeriesCallerKeys keeps only the requested caller key inside every
// series point's by.callerKey map. The other splits (model/provider/agent) are
// already scoped by Magpie's callerKey filter; this is defense in depth so a
// future upstream change cannot leak another customer's series breakdown.
func scopeSeriesCallerKeys(raw json.RawMessage, callerKeyID string) (json.RawMessage, error) {
	var points []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &points); err != nil {
		return nil, fmt.Errorf("%w: decode series list: %v", ErrUpstream, err)
	}
	for i, point := range points {
		rawBy, ok := point["by"]
		if !ok {
			continue
		}
		var by map[string]json.RawMessage
		if err := json.Unmarshal(rawBy, &by); err != nil {
			return nil, fmt.Errorf("%w: decode series by object: %v", ErrUpstream, err)
		}
		rawKeys, ok := by["callerKey"]
		if !ok {
			continue
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(rawKeys, &keys); err != nil {
			return nil, fmt.Errorf("%w: decode series callerKey map: %v", ErrUpstream, err)
		}
		filtered := map[string]json.RawMessage{}
		if value, ok := keys[callerKeyID]; ok {
			filtered[callerKeyID] = value
		}
		encoded, err := json.Marshal(filtered)
		if err != nil {
			return nil, fmt.Errorf("%w: encode series callerKey map: %v", ErrUpstream, err)
		}
		by["callerKey"] = encoded
		encodedBy, err := json.Marshal(by)
		if err != nil {
			return nil, fmt.Errorf("%w: encode series by object: %v", ErrUpstream, err)
		}
		point["by"] = encodedBy
		points[i] = point
	}
	encoded, err := json.Marshal(points)
	if err != nil {
		return nil, fmt.Errorf("%w: encode series list: %v", ErrUpstream, err)
	}
	return encoded, nil
}

// filterRowsByCallerKey keeps rows without a caller-key field (older Magpie
// responses) and rows whose caller-key field matches want.
func filterRowsByCallerKey(raw json.RawMessage, want string) (json.RawMessage, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("%w: decode rows list: %v", ErrUpstream, err)
	}
	kept := make([]json.RawMessage, 0, len(items))
	for _, item := range items {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(item, &fields); err != nil {
			return nil, fmt.Errorf("%w: decode row: %v", ErrUpstream, err)
		}
		matched := true
		for _, field := range []string{"callerKeyId", "callerKeyID", "callerKey"} {
			rawID, ok := fields[field]
			if !ok {
				continue
			}
			var id string
			_ = json.Unmarshal(rawID, &id)
			if id != "" && id != want {
				matched = false
			}
			break
		}
		if matched {
			kept = append(kept, item)
		}
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return nil, fmt.Errorf("%w: encode rows list: %v", ErrUpstream, err)
	}
	return encoded, nil
}

func filterKeyIDArray(raw json.RawMessage, want, idField string) (json.RawMessage, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("%w: decode %s list: %v", ErrUpstream, idField, err)
	}
	kept := make([]json.RawMessage, 0, 1)
	for _, item := range items {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(item, &fields); err != nil {
			return nil, fmt.Errorf("%w: decode list item: %v", ErrUpstream, err)
		}
		var id string
		if rawID, ok := fields[idField]; ok {
			_ = json.Unmarshal(rawID, &id)
		}
		if id == "" {
			if rawID, ok := fields["callerKeyId"]; ok {
				_ = json.Unmarshal(rawID, &id)
			}
		}
		if id == want {
			kept = append(kept, item)
		}
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return nil, fmt.Errorf("%w: encode list: %v", ErrUpstream, err)
	}
	return encoded, nil
}
