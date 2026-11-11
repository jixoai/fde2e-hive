package site

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testSiteHost = "app-zeta.site.fde2e.com"

// ---------------------------------------------------------------------------
// fakes / helpers
// ---------------------------------------------------------------------------

type fakeResolver struct {
	mu     sync.Mutex
	routes map[string]*Route
	err    error
	calls  int
}

func newFakeResolver(routes ...*Route) *fakeResolver {
	r := &fakeResolver{routes: map[string]*Route{}}
	for _, route := range routes {
		r.routes[route.Host] = route
	}
	return r
}

func (r *fakeResolver) Resolve(_ context.Context, host string) (*Route, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.err != nil {
		return nil, r.err
	}
	return r.routes[host], nil
}

func (r *fakeResolver) set(route *Route) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.routes[route.Host] = route
}

func (r *fakeResolver) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type upstreamRecord struct {
	Method         string
	URL            string
	Body           string
	Host           string
	ForwardedHost  string
	ForwardedFor   string
	ForwardedProto string
	RequestID      string
	AcceptEncoding string
	APIKey         string
	Auth           string
}

type upstreamStub struct {
	server   *httptest.Server
	mu       sync.Mutex
	requests []upstreamRecord
}

func startUpstreamStub(t *testing.T) *upstreamStub {
	t.Helper()
	stub := &upstreamStub{}
	statusPattern := regexp.MustCompile(`^/status/(\d{3})`)
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		stub.mu.Lock()
		stub.requests = append(stub.requests, upstreamRecord{
			Method:         r.Method,
			URL:            r.URL.RequestURI(),
			Body:           string(body),
			Host:           r.Host,
			ForwardedHost:  r.Header.Get("X-Forwarded-Host"),
			ForwardedFor:   r.Header.Get("X-Forwarded-For"),
			ForwardedProto: r.Header.Get("X-Forwarded-Proto"),
			RequestID:      r.Header.Get("X-Request-ID"),
			AcceptEncoding: r.Header.Get("Accept-Encoding"),
			APIKey:         r.Header.Get("X-Api-Key"),
			Auth:           r.Header.Get("Authorization"),
		})
		stub.mu.Unlock()

		if strings.HasPrefix(r.URL.Path, "/slow") {
			select {
			case <-time.After(300 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Keep-Alive", "timeout=5")
		payload, _ := json.Marshal(map[string]string{
			"method": r.Method,
			"url":    r.URL.RequestURI(),
			"body":   string(body),
			"host":   r.Host,
		})
		if match := statusPattern.FindStringSubmatch(r.URL.Path); match != nil {
			status, _ := strconv.Atoi(match[1])
			w.WriteHeader(status)
			_, _ = w.Write(payload)
			return
		}
		_, _ = w.Write(payload)
	}))
	t.Cleanup(stub.server.Close)
	return stub
}

func (s *upstreamStub) recorded() []upstreamRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]upstreamRecord(nil), s.requests...)
}

func (s *upstreamStub) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

type gatewayFixture struct {
	gateway *Gateway
	events  []ErrorEvent
}

// allowPrivateUpstreamsForTest lets local httptest backends act as upstreams in
// the functional proxy tests. Security tests deliberately leave the guard on.
func allowPrivateUpstreamsForTest(cfg *GatewayConfig) { cfg.AllowPrivateUpstreams = true }

func newGatewayFixture(t *testing.T, resolver Resolver, mutate func(*GatewayConfig)) *gatewayFixture {
	t.Helper()
	fixture := &gatewayFixture{}
	nextID := 0
	cfg := GatewayConfig{
		Resolver:        resolver,
		UpstreamTimeout: time.Second,
		NewRequestID: func() string {
			nextID++
			return fmt.Sprintf("rid-%d", nextID)
		},
		OnError: func(event ErrorEvent) { fixture.events = append(fixture.events, event) },
	}
	if mutate != nil {
		mutate(&cfg)
	}
	gateway, err := NewGateway(cfg)
	if err != nil {
		t.Fatalf("NewGateway: %v", err)
	}
	fixture.gateway = gateway
	return fixture
}

func doGatewayRequest(gateway *Gateway, method, host, uri, body string, headers map[string]string) *httptest.ResponseRecorder {
	target := "http://" + host + uri
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.RemoteAddr = "192.0.2.1:45678"
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	gateway.ServeHTTP(recorder, req)
	return recorder
}

func readGoldenPage(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read golden %s: %v", name, err)
	}
	return string(content)
}

func assertBrandedPage(t *testing.T, recorder *httptest.ResponseRecorder, wantStatus int, golden string) {
	t.Helper()
	if recorder.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body: %s)", recorder.Code, wantStatus, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("content-type = %q", got)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("cache-control = %q", got)
	}
	if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("nosniff = %q", got)
	}
	if got := recorder.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("referrer-policy = %q", got)
	}
	if got := recorder.Header().Get("X-Request-ID"); got == "" {
		t.Fatalf("missing X-Request-ID")
	}
	if got := recorder.Body.String(); got != readGoldenPage(t, golden) {
		t.Fatalf("branded page differs from Node golden %s\n--- got ---\n%s", golden, got)
	}
}

// ---------------------------------------------------------------------------
// proxy behaviour
// ---------------------------------------------------------------------------

func TestUpstreamRouteForwardsRequestAndRewritesHost(t *testing.T) {
	upstream := startUpstreamStub(t)
	resolver := newFakeResolver(&Route{
		Host:    testSiteHost,
		Mode:    ModeProxy,
		Target:  upstream.server.URL + "/base",
		Version: 7,
	})
	fixture := newGatewayFixture(t, resolver, allowPrivateUpstreamsForTest)

	recorder := doGatewayRequest(fixture.gateway, http.MethodPost, testSiteHost, "/hello/world?a=1&b=2",
		`{"ok":true}`, map[string]string{
			"Content-Type":      "application/json",
			"X-Forwarded-For":   "203.0.113.9",
			"X-Forwarded-Proto": "https",
		})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}

	records := upstream.recorded()
	if len(records) != 1 {
		t.Fatalf("upstream requests = %d, want 1", len(records))
	}
	got := records[0]
	if got.Method != http.MethodPost {
		t.Errorf("method = %q", got.Method)
	}
	if got.URL != "/base/hello/world?a=1&b=2" {
		t.Errorf("url = %q", got.URL)
	}
	if got.Body != `{"ok":true}` {
		t.Errorf("body = %q", got.Body)
	}
	if want := strings.TrimPrefix(upstream.server.URL, "http://"); got.Host != want {
		t.Errorf("upstream Host = %q, want %q (upstream routes rewrite Host)", got.Host, want)
	}
	if got.ForwardedHost != testSiteHost {
		t.Errorf("X-Forwarded-Host = %q", got.ForwardedHost)
	}
	if got.ForwardedFor != "203.0.113.9, 192.0.2.1" {
		t.Errorf("X-Forwarded-For = %q", got.ForwardedFor)
	}
	if got.ForwardedProto != "https" {
		t.Errorf("X-Forwarded-Proto = %q", got.ForwardedProto)
	}
	if got.RequestID == "" {
		t.Errorf("upstream did not receive X-Request-ID")
	}
	if responseID := recorder.Header().Get("X-Request-ID"); responseID == "" || responseID != got.RequestID {
		t.Errorf("response X-Request-ID = %q, upstream saw %q", responseID, got.RequestID)
	}
	if version := recorder.Header().Get("X-Site-Route-Version"); version != "7" {
		t.Errorf("X-Site-Route-Version = %q", version)
	}
	// Node's upstream branch strips content-encoding/content-length because
	// undici decompresses the body.
	if length := recorder.Header().Get("Content-Length"); length != "" {
		t.Errorf("Content-Length should be stripped for upstream routes, got %q", length)
	}
	// Hop-by-hop response headers never reach the client.
	if keepAlive := recorder.Header().Get("Keep-Alive"); keepAlive != "" {
		t.Errorf("Keep-Alive leaked: %q", keepAlive)
	}
	// The browser body is intact.
	var payload map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["url"] != "/base/hello/world?a=1&b=2" {
		t.Errorf("client response url = %q", payload["url"])
	}
}

func TestChannelRoutePreservesSiteHost(t *testing.T) {
	upstream := startUpstreamStub(t)
	resolver := newFakeResolver(&Route{
		Host:            testSiteHost,
		Mode:            ModeTunnel,
		Target:          upstream.server.URL,
		TrustedUpstream: true,
	})
	fixture := newGatewayFixture(t, resolver, nil)

	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/x?q=1", "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	records := upstream.recorded()
	if len(records) != 1 {
		t.Fatalf("upstream requests = %d", len(records))
	}
	if records[0].Host != testSiteHost {
		t.Errorf("channel Host = %q, want site host %q", records[0].Host, testSiteHost)
	}
	if records[0].AcceptEncoding != "identity" {
		t.Errorf("channel Accept-Encoding = %q, want identity", records[0].AcceptEncoding)
	}
	// Channel responses keep the upstream length/encoding.
	if length := recorder.Header().Get("Content-Length"); length == "" {
		t.Errorf("Content-Length should be preserved for channel routes")
	}
}

func TestGatewayACCEPTsHostWithPort(t *testing.T) {
	upstream := startUpstreamStub(t)
	resolver := newFakeResolver(&Route{Host: testSiteHost, Mode: ModeProxy, Target: upstream.server.URL})
	fixture := newGatewayFixture(t, resolver, allowPrivateUpstreamsForTest)
	hostWithPort := testSiteHost + ":15440"

	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, hostWithPort, "/", "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := upstream.recorded()[0].ForwardedHost; got != hostWithPort {
		t.Errorf("X-Forwarded-Host = %q, want raw host %q", got, hostWithPort)
	}
}

func TestGatewayPassesUpstreamErrorStatusThrough(t *testing.T) {
	upstream := startUpstreamStub(t)
	resolver := newFakeResolver(&Route{Host: testSiteHost, Mode: ModeProxy, Target: upstream.server.URL})
	fixture := newGatewayFixture(t, resolver, allowPrivateUpstreamsForTest)

	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/status/503", "", nil)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", recorder.Code)
	}
	if len(fixture.events) != 0 {
		t.Fatalf("5xx passthrough must not produce a gateway error event: %+v", fixture.events)
	}
}

// ---------------------------------------------------------------------------
// failures / branded pages
// ---------------------------------------------------------------------------

func TestInvalidHostReturnsBranded404(t *testing.T) {
	upstream := startUpstreamStub(t)
	resolver := newFakeResolver()
	fixture := newGatewayFixture(t, resolver, nil)

	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, "bad_host.example.com", "/", "", nil)
	assertBrandedPage(t, recorder, http.StatusNotFound, "404-invalid-host.html")
	if resolver.callCount() != 0 {
		t.Errorf("invalid host must not hit the resolver")
	}
	if upstream.count() != 0 {
		t.Errorf("invalid host must not hit an upstream")
	}
	if len(fixture.events) != 1 || fixture.events[0].Reason != "invalid_host" {
		t.Errorf("events = %+v", fixture.events)
	}
}

func TestUnregisteredHostReturnsBranded404(t *testing.T) {
	upstream := startUpstreamStub(t)
	fixture := newGatewayFixture(t, newFakeResolver(), nil)

	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, "app-nobody.site.fde2e.com", "/", "", nil)
	assertBrandedPage(t, recorder, http.StatusNotFound, "404-unregistered.html")
	if upstream.count() != 0 {
		t.Errorf("unregistered host must not hit an upstream")
	}
	if len(fixture.events) != 1 || fixture.events[0].Reason != "unregistered" || fixture.events[0].Host != "app-nobody.site.fde2e.com" {
		t.Errorf("events = %+v", fixture.events)
	}
}

func TestResolverFailureReturnsBranded500(t *testing.T) {
	fixture := newGatewayFixture(t, &fakeResolver{err: errors.New("db down")}, nil)
	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/", "", nil)
	assertBrandedPage(t, recorder, http.StatusInternalServerError, "500-internal.html")
}

func TestInvalidTargetReturnsBranded502(t *testing.T) {
	for name, target := range map[string]string{
		"empty":    "",
		"bad":      "not-a-url",
		"scheme":   "ftp://example.com",
		"no-host":  "http://",
		"userinfo": "http://user:pass@example.com",
		"metadata": "http://169.254.169.254/latest/meta-data",
	} {
		t.Run(name, func(t *testing.T) {
			route := &Route{Host: testSiteHost, Mode: ModeProxy, Target: target}
			fixture := newGatewayFixture(t, newFakeResolver(route), nil)
			recorder := doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/", "", nil)
			assertBrandedPage(t, recorder, http.StatusBadGateway, "502-upstream-config.html")
			if len(fixture.events) != 1 || fixture.events[0].Reason != "invalid_target" {
				t.Errorf("events = %+v", fixture.events)
			}
		})
	}
}

func TestUnreachableUpstreamReturnsBranded502(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	deadAddr := listener.Addr().String()
	_ = listener.Close()

	route := &Route{Host: testSiteHost, Mode: ModeProxy, Target: "http://" + deadAddr}
	fixture := newGatewayFixture(t, newFakeResolver(route), allowPrivateUpstreamsForTest)
	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/", "", nil)
	assertBrandedPage(t, recorder, http.StatusBadGateway, "502-unreachable.html")
	if len(fixture.events) != 1 || fixture.events[0].Reason != "upstream_error" {
		t.Errorf("events = %+v", fixture.events)
	}
}

func TestSlowUpstreamReturnsBranded504(t *testing.T) {
	upstream := startUpstreamStub(t)
	route := &Route{Host: testSiteHost, Mode: ModeProxy, Target: upstream.server.URL + "/slow"}
	fixture := newGatewayFixture(t, newFakeResolver(route), func(cfg *GatewayConfig) {
		cfg.UpstreamTimeout = 50 * time.Millisecond
		cfg.AllowPrivateUpstreams = true
	})
	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/", "", nil)
	assertBrandedPage(t, recorder, http.StatusGatewayTimeout, "504-timeout.html")
	if len(fixture.events) != 1 || fixture.events[0].Reason != "timeout" {
		t.Errorf("events = %+v", fixture.events)
	}
}

func TestHealthz(t *testing.T) {
	fixture := newGatewayFixture(t, newFakeResolver(), nil)
	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, "127.0.0.1:15440", "/healthz", "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	if got := recorder.Body.String(); got != `{"ok":true}` {
		t.Fatalf("body = %q", got)
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("content-type = %q", got)
	}
	if fixture.gateway != nil && len(fixture.events) != 0 {
		t.Fatalf("healthz must not produce gateway events")
	}
}

// ---------------------------------------------------------------------------
// cache semantics
// ---------------------------------------------------------------------------

type countingResolver struct {
	mu     sync.Mutex
	routes map[string]*Route
	calls  map[string]int
}

func newCountingResolver(routes ...*Route) *countingResolver {
	resolver := &countingResolver{routes: map[string]*Route{}, calls: map[string]int{}}
	for _, route := range routes {
		resolver.routes[route.Host] = route
	}
	return resolver
}

func (r *countingResolver) Resolve(_ context.Context, host string) (*Route, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls[host]++
	return r.routes[host], nil
}

func (r *countingResolver) set(route *Route) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.routes[route.Host] = route
}

func (r *countingResolver) callsFor(host string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls[host]
}

func TestCachePositiveTTLAndInvalidate(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	resolver := newCountingResolver(&Route{Host: testSiteHost, Mode: ModeProxy, Target: "http://first"})
	cache := NewCache(resolver, time.Second)
	cache.SetClock(func() time.Time { return clock })

	for i := 0; i < 3; i++ {
		route, err := cache.Resolve(context.Background(), testSiteHost)
		if err != nil || route == nil || route.Target != "http://first" {
			t.Fatalf("resolve %d: %+v %v", i, route, err)
		}
	}
	if calls := resolver.callsFor(testSiteHost); calls != 1 {
		t.Fatalf("resolver calls = %d, want 1 (cache hit)", calls)
	}

	// Underlying change is not visible until the TTL elapses.
	resolver.set(&Route{Host: testSiteHost, Mode: ModeProxy, Target: "http://second"})
	route, _ := cache.Resolve(context.Background(), testSiteHost)
	if route.Target != "http://first" {
		t.Fatalf("cache did not hold the old route: %q", route.Target)
	}
	clock = clock.Add(1100 * time.Millisecond)
	route, _ = cache.Resolve(context.Background(), testSiteHost)
	if route.Target != "http://second" {
		t.Fatalf("cache did not refresh after TTL: %q", route.Target)
	}

	// Explicit invalidation is the write-side hook.
	resolver.set(&Route{Host: testSiteHost, Mode: ModeProxy, Target: "http://third"})
	cache.Invalidate(testSiteHost)
	route, _ = cache.Resolve(context.Background(), testSiteHost)
	if route.Target != "http://third" {
		t.Fatalf("invalidate did not take effect: %q", route.Target)
	}
}

func TestCacheNegativeResults(t *testing.T) {
	resolver := newCountingResolver()
	cache := NewCache(resolver, time.Minute)
	for i := 0; i < 3; i++ {
		route, err := cache.Resolve(context.Background(), "app-nobody.site.fde2e.com")
		if err != nil || route != nil {
			t.Fatalf("resolve %d: %+v %v", i, route, err)
		}
	}
	if calls := resolver.callsFor("app-nobody.site.fde2e.com"); calls != 1 {
		t.Fatalf("negative entries must be cached: calls = %d", calls)
	}
}

func TestCacheDisabledWhenTTLZero(t *testing.T) {
	resolver := newCountingResolver(&Route{Host: testSiteHost, Mode: ModeProxy, Target: "http://x"})
	cache := NewCache(resolver, 0)
	for i := 0; i < 3; i++ {
		if _, err := cache.Resolve(context.Background(), testSiteHost); err != nil {
			t.Fatal(err)
		}
	}
	if calls := resolver.callsFor(testSiteHost); calls != 3 {
		t.Fatalf("TTL 0 must disable caching: calls = %d", calls)
	}
}

func TestCacheDoesNotCacheErrors(t *testing.T) {
	calls := 0
	cache := NewCache(resolverFunc(func(context.Context, string) (*Route, error) {
		calls++
		return nil, errors.New("db down")
	}), time.Minute)
	for i := 0; i < 2; i++ {
		if _, err := cache.Resolve(context.Background(), testSiteHost); err == nil {
			t.Fatal("expected error")
		}
	}
	if calls != 2 {
		t.Fatalf("errors must not be cached: calls = %d", calls)
	}
}

type resolverFunc func(context.Context, string) (*Route, error)

func (f resolverFunc) Resolve(ctx context.Context, host string) (*Route, error) { return f(ctx, host) }

func TestGatewayCacheEndToEnd(t *testing.T) {
	first := startUpstreamStub(t)
	second := startUpstreamStub(t)
	resolver := newCountingResolver(&Route{Host: testSiteHost, Mode: ModeProxy, Target: first.server.URL + "/one"})
	clock := time.Unix(1_700_000_000, 0)
	cache := NewCache(resolver, time.Second)
	cache.SetClock(func() time.Time { return clock })
	fixture := newGatewayFixture(t, cache, allowPrivateUpstreamsForTest)

	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/x", "", nil)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "/one/x") {
		t.Fatalf("first response: %d %s", recorder.Code, recorder.Body.String())
	}

	resolver.set(&Route{Host: testSiteHost, Mode: ModeProxy, Target: second.server.URL + "/two"})
	recorder = doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/x", "", nil)
	if !strings.Contains(recorder.Body.String(), "/one/x") {
		t.Fatalf("cache should still serve the first target: %s", recorder.Body.String())
	}
	if calls := resolver.callsFor(testSiteHost); calls != 1 {
		t.Fatalf("resolver calls = %d, want 1", calls)
	}

	clock = clock.Add(1100 * time.Millisecond)
	recorder = doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/x", "", nil)
	if !strings.Contains(recorder.Body.String(), "/two/x") {
		t.Fatalf("cache should refresh after TTL: %s", recorder.Body.String())
	}
}

// ---------------------------------------------------------------------------
// security policy (SSRF / path traversal / long-lived streams)
// ---------------------------------------------------------------------------

// doGatewayEscapedPathRequest drives the gateway with an exact escaped path
// (httptest.NewRequest would normalise dot segments away).
func doGatewayEscapedPathRequest(gateway *Gateway, host, rawPath string) *httptest.ResponseRecorder {
	decoded, err := url.PathUnescape(rawPath)
	if err != nil {
		panic("bad test path: " + rawPath)
	}
	req := httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil)
	req.URL.Path = decoded
	req.URL.RawPath = rawPath
	req.RequestURI = rawPath
	req.RemoteAddr = "192.0.2.1:45678"
	recorder := httptest.NewRecorder()
	gateway.ServeHTTP(recorder, req)
	return recorder
}

func TestUpstreamSSRFPolicyRejectsInternalTargets(t *testing.T) {
	dns := newFakeIPResolver(map[string][]string{
		"api":       {"127.0.0.1"},
		"pg":        {"10.1.2.3"},
		"frps":      {"172.20.0.2"},
		"dataplane": {"192.168.1.5"},
	})
	cases := []struct {
		name       string
		target     string
		wantStatus int
		wantReason string
	}{
		{"loopback literal", "http://127.0.0.1:8804/healthz", http.StatusBadGateway, "invalid_target"},
		{"rfc1918 10", "http://10.1.2.3/", http.StatusBadGateway, "invalid_target"},
		{"rfc1918 172", "http://172.16.0.5/", http.StatusBadGateway, "invalid_target"},
		{"rfc1918 192", "http://192.168.1.1/", http.StatusBadGateway, "invalid_target"},
		{"cloud metadata", "http://169.254.169.254/latest/meta-data", http.StatusBadGateway, "invalid_target"},
		{"cgnat", "http://100.64.0.1/", http.StatusBadGateway, "invalid_target"},
		{"ipv6 loopback", "http://[::1]:8804/", http.StatusBadGateway, "invalid_target"},
		{"ipv6 ula", "http://[fc00::1]:8080/", http.StatusBadGateway, "invalid_target"},
		{"unspecified", "http://0.0.0.0:8804/", http.StatusBadGateway, "invalid_target"},
		{"localhost name", "http://localhost:8804/", http.StatusBadGateway, "invalid_target"},
		{"metadata hostname", "http://metadata.google.internal/", http.StatusBadGateway, "invalid_target"},
		{"compose api", "http://api:8804/healthz", http.StatusForbidden, "blocked_target"},
		{"compose pg", "http://pg:5432/", http.StatusForbidden, "blocked_target"},
		{"compose frps", "http://frps:18080/", http.StatusForbidden, "blocked_target"},
		{"compose dataplane", "http://dataplane:8807/", http.StatusForbidden, "blocked_target"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			route := &Route{Host: testSiteHost, Mode: ModeProxy, Target: tc.target}
			fixture := newGatewayFixture(t, newFakeResolver(route), func(cfg *GatewayConfig) {
				cfg.DNSResolver = dns
			})
			recorder := doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/", "", nil)
			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if len(fixture.events) != 1 || fixture.events[0].Reason != tc.wantReason {
				t.Fatalf("events = %+v, want reason %q", fixture.events, tc.wantReason)
			}
			body := recorder.Body.String()
			for _, leak := range []string{"127.0.0.1", "10.1.2.3", "172.20.0.2", "192.168.1.5", "169.254.169.254", "100.64.0.1", "api:8804", "pg:5432", "frps:18080", "dataplane:8807"} {
				if strings.Contains(body, leak) {
					t.Errorf("branded response leaked internal target %q", leak)
				}
			}
		})
	}
}

func TestChannelRouteProxiesPrivateFrpsTargetWithGuardOn(t *testing.T) {
	upstream := startUpstreamStub(t)
	route := &Route{
		Host:            testSiteHost,
		Mode:            ModeTunnel,
		Target:          upstream.server.URL, // 127.0.0.1, i.e. compose-internal frps
		TrustedUpstream: true,
	}
	// No AllowPrivateUpstreams: the channel route must still proxy.
	fixture := newGatewayFixture(t, newFakeResolver(route), nil)
	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/app", "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	if upstream.count() != 1 {
		t.Fatalf("channel upstream requests = %d, want 1", upstream.count())
	}
}

func TestPathTraversalRejectedWithBranded400(t *testing.T) {
	upstream := startUpstreamStub(t)
	route := &Route{Host: testSiteHost, Mode: ModeProxy, Target: upstream.server.URL + "/base"}
	fixture := newGatewayFixture(t, newFakeResolver(route), allowPrivateUpstreamsForTest)

	paths := []string{
		"/../admin",
		"/%2e%2e/admin",
		"/%2E%2E/admin",
		"/..%2fadmin",
		"/%2e%2e%2fadmin",
		"/%252e%252e%252fadmin",
		"/a/%2e%2e/%2e%2e/etc/passwd",
		"/..%5cadmin",
		"/a%00b",
	}
	for _, rawPath := range paths {
		t.Run(rawPath, func(t *testing.T) {
			recorder := doGatewayEscapedPathRequest(fixture.gateway, testSiteHost, rawPath)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body: %s)", recorder.Code, recorder.Body.String())
			}
			if got := recorder.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
				t.Errorf("content-type = %q", got)
			}
			if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("cache-control = %q", got)
			}
			if body := recorder.Body.String(); !strings.Contains(body, "请求无效") || strings.Contains(body, upstream.server.URL) {
				t.Errorf("unexpected branded body: %s", body)
			}
		})
	}
	if upstream.count() != 0 {
		t.Fatalf("path traversal reached the upstream %d times: %+v", upstream.count(), upstream.recorded())
	}
	if len(fixture.events) != len(paths) {
		t.Fatalf("events = %d, want %d", len(fixture.events), len(paths))
	}
	for _, event := range fixture.events {
		if event.Reason != "path_traversal" || event.Type != EventPathRejected {
			t.Errorf("event = %+v", event)
		}
	}
}

func TestBuildTargetURLRejectsBasePathTraversal(t *testing.T) {
	incoming, err := url.Parse("http://site.example/x")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"http://upstream.example/base/../admin",
		"http://upstream.example/base/%2e%2e/admin",
		"http://upstream.example/base/%252e%252e/admin",
		"http://upstream.example/base\\admin",
	} {
		base, parseErr := url.Parse(raw)
		if parseErr != nil {
			t.Fatalf("parse %q: %v", raw, parseErr)
		}
		if _, err := buildTargetURL(base, incoming, PathModePrefix); err == nil {
			t.Errorf("buildTargetURL(%q) accepted a traversal base path", raw)
		}
	}
}

func TestBuildTargetURLKeepsEscapedPath(t *testing.T) {
	base, _ := url.Parse("http://upstream.example/my%20app")
	incoming, _ := url.Parse("http://site.example/a%2Fb?x=1")
	out, err := buildTargetURL(base, incoming, PathModePrefix)
	if err != nil {
		t.Fatalf("buildTargetURL: %v", err)
	}
	if out.Path != "/my app/a/b" {
		t.Errorf("path = %q", out.Path)
	}
	if out.EscapedPath() != "/my%20app/a%2Fb" {
		t.Errorf("escaped path = %q", out.EscapedPath())
	}
	if out.RawQuery != "x=1" {
		t.Errorf("query = %q", out.RawQuery)
	}
}

func TestBuildTargetURLStripMode(t *testing.T) {
	base, _ := url.Parse("http://upstream.example/api/v1")
	cases := []struct {
		request string
		want    string
	}{
		{"/api/v1", "/"},
		{"/api/v1/users", "/users"},
		{"/api/v1/users?x=1", "/users?x=1"},
		// Outside the mount: pass through unchanged.
		{"/other", "/other"},
		{"/api/v10", "/api/v10"},
	}
	for _, tc := range cases {
		incoming, err := url.Parse("http://site.example" + tc.request)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.request, err)
		}
		out, buildErr := buildTargetURL(base, incoming, PathModeStrip)
		if buildErr != nil {
			t.Fatalf("buildTargetURL(%q): %v", tc.request, buildErr)
		}
		if got := out.RequestURI(); got != tc.want {
			t.Errorf("strip %q = %q, want %q", tc.request, got, tc.want)
		}
	}
}

func TestBuildTargetURLStripRejectsTraversal(t *testing.T) {
	base, _ := url.Parse("http://upstream.example/api")
	for _, raw := range []string{
		"http://site.example/api/../admin",
		"http://site.example/api/%2e%2e/admin",
		"http://site.example/%2e%2e/admin",
	} {
		incoming, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		if _, buildErr := buildTargetURL(base, incoming, PathModeStrip); buildErr == nil {
			t.Errorf("strip mode accepted a traversal path %q", raw)
		}
	}
}

func TestProxyRouteInjectsCustomHeaders(t *testing.T) {
	upstream := startUpstreamStub(t)
	resolver := newFakeResolver(&Route{
		Host:   testSiteHost,
		Mode:   ModeProxy,
		Target: upstream.server.URL,
		Headers: map[string]string{
			"x-api-key":     "injected-secret",
			"authorization": "must-not-override",
		},
	})
	fixture := newGatewayFixture(t, resolver, allowPrivateUpstreamsForTest)

	recorder := doGatewayRequest(fixture.gateway, http.MethodGet, testSiteHost, "/", "", map[string]string{
		"Authorization": "Bearer client-token",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	got := upstream.recorded()[0]
	if got.APIKey != "injected-secret" {
		t.Errorf("injected X-Api-Key = %q", got.APIKey)
	}
	// The deny list is enforced again at injection time.
	if got.Auth != "Bearer client-token" {
		t.Errorf("Authorization was overridden: %q", got.Auth)
	}
}

func TestSSEStreamOutlivesResponseHeaderTimeout(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		flusher, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: one\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		time.Sleep(150 * time.Millisecond)
		_, _ = io.WriteString(w, "data: two\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer backend.Close()

	route := &Route{Host: testSiteHost, Mode: ModeProxy, Target: backend.URL}
	fixture := newGatewayFixture(t, newFakeResolver(route), func(cfg *GatewayConfig) {
		// Much shorter than the 150ms gap between events: if the gateway kept
		// a whole-exchange deadline the stream would be cut here.
		cfg.UpstreamTimeout = 50 * time.Millisecond
		cfg.AllowPrivateUpstreams = true
	})
	gatewayServer := httptest.NewServer(fixture.gateway)
	defer gatewayServer.Close()

	req, err := http.NewRequest(http.MethodGet, gatewayServer.URL+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = testSiteHost
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
		t.Errorf("content-type = %q", got)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read SSE body: %v", err)
	}
	if !strings.Contains(string(body), "data: one") || !strings.Contains(string(body), "data: two") {
		t.Fatalf("SSE stream was cut: %q", string(body))
	}
}

func TestWebSocketUpgradeOutlivesResponseHeaderTimeout(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "upgrade required", http.StatusBadRequest)
			return
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = rw.Flush()
		time.Sleep(150 * time.Millisecond) // longer than the 50ms header timeout
		_, _ = rw.WriteString("pong\n")
		_ = rw.Flush()
		time.Sleep(50 * time.Millisecond)
	}))
	defer backend.Close()

	route := &Route{Host: testSiteHost, Mode: ModeProxy, Target: backend.URL}
	fixture := newGatewayFixture(t, newFakeResolver(route), func(cfg *GatewayConfig) {
		cfg.UpstreamTimeout = 50 * time.Millisecond
		cfg.AllowPrivateUpstreams = true
	})
	gatewayServer := httptest.NewServer(fixture.gateway)
	defer gatewayServer.Close()

	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(gatewayServer.URL, "http://"), 2*time.Second)
	if err != nil {
		t.Fatalf("dial gateway: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	_, err = fmt.Fprintf(conn, "GET /ws HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n", testSiteHost)
	if err != nil {
		t.Fatalf("write upgrade: %v", err)
	}
	reader := bufio.NewReader(conn)
	statusLine, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read status: %v", err)
	}
	if !strings.Contains(statusLine, "101") {
		t.Fatalf("status line = %q", strings.TrimSpace(statusLine))
	}
	for {
		line, readErr := reader.ReadString('\n')
		if readErr != nil {
			t.Fatalf("read headers: %v", readErr)
		}
		if line == "\r\n" {
			break
		}
	}
	payload, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read websocket frame after header timeout: %v", err)
	}
	if !strings.Contains(payload, "pong") {
		t.Fatalf("payload = %q, want pong", strings.TrimSpace(payload))
	}
}
