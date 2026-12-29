package pay

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/netguard"
)

// Alipay V3 account-log client (design §5 / K4 P4).
//
// The request signing string is:
//
//	app_id=<appId>[,app_cert_sn=<sn>],nonce=<nonce>,timestamp=<ms>
//	<METHOD>
//	<canonical path + sorted query>
//	<body>
//	(,<app_auth_token>)
//
// signed with RSA-SHA256 and sent as `Authorization: ALIPAY-SHA256withRSA <auth>,sign=<base64>`.
// Success responses carry `alipay-timestamp`, `alipay-nonce`, `alipay-signature`
// headers signed over "<timestamp>\n<nonce>\n<body>\n".
const (
	AlipayAccountLogPath      = "/v3/alipay/data/bill/accountlog/query"
	AlipayDefaultPageSize     = 2000
	AlipayMaxPageSize         = 2000
	AlipayDefaultTimeout      = 8 * time.Second
	AlipayMaxResponseBytes    = 2 * 1024 * 1024
	alipayMaxPageCap          = 50
	alipayCSTOffsetSeconds    = 8 * 3600
	alipayDefaultProviderName = "hive-pay-alipay/1"
)

// LedgerQueryRequest asks for one page of provider ledger rows.
type LedgerQueryRequest struct {
	StartTime string // provider format YYYY-MM-DD HH:mm:ss in China Standard Time
	EndTime   string
	PageNo    int
	PageSize  int
}

// LedgerEntry is one normalized ledger row.
type LedgerEntry struct {
	ProviderEntryID string
	AmountCents     int64  // positive for credit/income
	Direction       string // "income" | "expense"
	OccurredAt      time.Time
	Payer           string
	Memo            string
	RawRef          map[string]string
}

// LedgerPage is one page of ledger rows.
type LedgerPage struct {
	PageNo    int
	PageSize  int
	TotalSize int
	Entries   []LedgerEntry
	HasMore   bool
	TraceID   string
}

// LedgerProvider abstracts the provider ledger query so tests can inject a fake.
type LedgerProvider interface {
	QueryPage(ctx context.Context, req LedgerQueryRequest) (LedgerPage, error)
}

// ProviderErrorKind classifies provider failures for health reporting and
// backoff decisions.
type ProviderErrorKind string

const (
	ProviderErrConfiguration   ProviderErrorKind = "configuration"
	ProviderErrAuthentication  ProviderErrorKind = "authentication"
	ProviderErrAuthorization   ProviderErrorKind = "authorization"
	ProviderErrRateLimited     ProviderErrorKind = "rate_limited"
	ProviderErrTimeout         ProviderErrorKind = "timeout"
	ProviderErrNetwork         ProviderErrorKind = "network"
	ProviderErrTransient       ProviderErrorKind = "transient"
	ProviderErrPermanent       ProviderErrorKind = "permanent"
	ProviderErrSignature       ProviderErrorKind = "signature_invalid"
	ProviderErrInvalidResponse ProviderErrorKind = "invalid_response"
)

// ProviderError is the typed adapter error; messages never include credentials.
type ProviderError struct {
	Kind          ProviderErrorKind
	Code          string
	Message       string
	Status        int
	RetryAfterSec int
	TraceID       string
	Retryable     bool
}

func (e *ProviderError) Error() string {
	return fmt.Sprintf("alipay:%s: %s", e.Code, e.Message)
}

func providerErrorKind(err error) string {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return string(pe.Kind)
	}
	return "unknown"
}

func providerErrorSummary(err error) string {
	var pe *ProviderError
	if errors.As(err, &pe) {
		if pe.Message != "" {
			return pe.Message
		}
		return string(pe.Kind)
	}
	if err == nil {
		return ""
	}
	return "provider request failed"
}

// ProviderErrorRetryable reports whether the scheduler should retry quickly
// (exponential backoff) rather than entering the long non-retryable cooldown.
func ProviderErrorRetryable(err error) bool {
	var pe *ProviderError
	if errors.As(err, &pe) {
		return pe.Retryable
	}
	return false
}

// validateRSAPrivateKeyPEM accepts an RSA private key (PKCS#1 or PKCS#8), >= 2048 bits.
func validateRSAPrivateKeyPEM(pemText string) error {
	_, err := parseRSAPrivateKey(pemText)
	return err
}

func parseRSAPrivateKey(pemText string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(pemText)))
	if block == nil {
		return nil, errors.New("not PEM")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		if k.N.BitLen() < 2048 {
			return nil, errors.New("RSA key too small")
		}
		return k, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	k, ok := parsed.(*rsa.PrivateKey)
	if !ok || k.N.BitLen() < 2048 {
		return nil, errors.New("not an RSA key >= 2048 bits")
	}
	return k, nil
}

// validateRSAPublicKeyPEM accepts an RSA public key (PKIX or PKCS#1), >= 2048 bits.
func validateRSAPublicKeyPEM(pemText string) error {
	_, err := parseRSAPublicKey(pemText)
	return err
}

func parseRSAPublicKey(pemText string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(pemText)))
	if block == nil {
		return nil, errors.New("not PEM")
	}
	if strings.Contains(block.Type, "PRIVATE KEY") {
		return nil, errors.New("private key cannot be used as a public key")
	}
	if pub, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok || rsaPub.N.BitLen() < 2048 {
			return nil, errors.New("not an RSA public key >= 2048 bits")
		}
		return rsaPub, nil
	}
	pub, err := x509.ParsePKCS1PublicKey(block.Bytes)
	if err != nil || pub.N.BitLen() < 2048 {
		return nil, errors.New("invalid RSA public key")
	}
	return pub, nil
}

// AlipayClient is the concrete LedgerProvider for static_qr_alipay channels.
type AlipayClient struct {
	Config     ChannelConfig
	HTTPClient *http.Client
	Now        func() time.Time
	Nonce      func() string
	Timeout    time.Duration
	PageSize   int
	// AllowLoopback permits a loopback endpoint (development/tests only).
	AllowLoopback bool
}

// NewAlipayClient builds a client from a decrypted channel config.
func NewAlipayClient(cfg ChannelConfig, allowLoopback bool) (*AlipayClient, error) {
	if _, err := parseRSAPrivateKey(cfg.PrivateKeyPEM); err != nil {
		return nil, &ProviderError{Kind: ProviderErrConfiguration, Code: "configuration_invalid", Message: "应用私钥配置无效"}
	}
	if _, err := parseRSAPublicKey(cfg.AlipayPublicKeyPEM); err != nil {
		return nil, &ProviderError{Kind: ProviderErrConfiguration, Code: "configuration_invalid", Message: "支付宝公钥配置无效"}
	}
	if strings.TrimSpace(cfg.AlipayAppID) == "" {
		return nil, &ProviderError{Kind: ProviderErrConfiguration, Code: "configuration_invalid", Message: "支付宝应用 ID 缺失"}
	}
	endpoint := endpointOrDefault(cfg.Endpoint)
	if err := validateAlipayEndpoint(endpoint, allowLoopback); err != nil {
		return nil, err
	}
	return &AlipayClient{
		Config:        cfg,
		Now:           time.Now,
		Timeout:       AlipayDefaultTimeout,
		PageSize:      AlipayDefaultPageSize,
		AllowLoopback: allowLoopback,
	}, nil
}

func endpointOrDefault(endpoint string) string {
	if strings.TrimSpace(endpoint) == "" {
		return defaultAlipayEndpoint
	}
	return strings.TrimRight(strings.TrimSpace(endpoint), "/")
}

func validateAlipayEndpoint(endpoint string, allowLoopback bool) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return &ProviderError{Kind: ProviderErrConfiguration, Code: "configuration_invalid", Message: "渠道接口地址无效"}
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "https" && host == "openapi.alipay.com" && (u.Port() == "" || u.Port() == "443") {
		return nil
	}
	if allowLoopback && (host == "127.0.0.1" || host == "localhost" || host == "::1") &&
		(u.Scheme == "https" || u.Scheme == "http") {
		return nil
	}
	return &ProviderError{Kind: ProviderErrConfiguration, Code: "configuration_invalid", Message: "渠道接口地址不在允许范围"}
}

func (c *AlipayClient) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *AlipayClient) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return AlipayDefaultTimeout
}

func (c *AlipayClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	u, _ := url.Parse(endpointOrDefault(c.Config.Endpoint))
	host := ""
	if u != nil {
		host = strings.ToLower(u.Hostname())
	}
	if !(c.AllowLoopback && (host == "localhost" || host == "127.0.0.1" || host == "::1")) {
		dialer := &net.Dialer{Timeout: c.timeout(), Control: netguard.DialControl}
		transport.DialContext = dialer.DialContext
	}
	return &http.Client{
		Timeout:       c.timeout(),
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// QueryPage fetches one provider ledger page.
func (c *AlipayClient) QueryPage(ctx context.Context, req LedgerQueryRequest) (LedgerPage, error) {
	if err := validateLedgerWindow(req.StartTime, req.EndTime); err != nil {
		return LedgerPage{}, err
	}
	pageNo := req.PageNo
	if pageNo == 0 {
		pageNo = 1
	}
	if pageNo < 1 {
		return LedgerPage{}, &ProviderError{Kind: ProviderErrConfiguration, Code: "pagination_invalid", Message: "页码无效"}
	}
	pageSize := req.PageSize
	if pageSize == 0 {
		pageSize = c.PageSize
	}
	if pageSize < 1 || pageSize > AlipayMaxPageSize {
		return LedgerPage{}, &ProviderError{Kind: ProviderErrConfiguration, Code: "pagination_invalid", Message: "分页大小无效"}
	}

	signed, err := c.signRequest("GET", AlipayAccountLogPath, map[string]string{
		"start_time": req.StartTime,
		"end_time":   req.EndTime,
		"page_no":    strconv.Itoa(pageNo),
		"page_size":  strconv.Itoa(pageSize),
	}, "")
	if err != nil {
		return LedgerPage{}, err
	}

	client := c.httpClient()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpointOrDefault(c.Config.Endpoint)+signed.path, nil)
	if err != nil {
		return LedgerPage{}, &ProviderError{Kind: ProviderErrConfiguration, Code: "configuration_invalid", Message: "构建请求失败"}
	}
	for k, v := range signed.headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return LedgerPage{}, &ProviderError{Kind: ProviderErrTimeout, Code: "transport_timeout", Message: "查询超时", Retryable: true}
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return LedgerPage{}, &ProviderError{Kind: ProviderErrTimeout, Code: "transport_timeout", Message: "查询超时", Retryable: true}
		}
		return LedgerPage{}, &ProviderError{Kind: ProviderErrNetwork, Code: "transport_network", Message: "无法连接渠道接口", Retryable: true}
	}
	defer func() { _ = resp.Body.Close() }()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, AlipayMaxResponseBytes+1))
	traceID := strings.TrimSpace(resp.Header.Get("Alipay-Trace-Id"))
	if traceID == "" {
		traceID = signed.requestID
	}
	if readErr != nil {
		return LedgerPage{}, &ProviderError{Kind: ProviderErrNetwork, Code: "transport_network", Message: "读取渠道响应失败", TraceID: traceID, Retryable: true}
	}
	if len(body) > AlipayMaxResponseBytes {
		return LedgerPage{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_body_too_large", Message: "渠道响应过大", Status: resp.StatusCode, TraceID: traceID}
	}
	if resp.StatusCode != http.StatusOK {
		return LedgerPage{}, classifyAlipayHTTPError(resp, traceID)
	}
	if err := c.verifyResponse(body, resp, traceID); err != nil {
		return LedgerPage{}, err
	}
	return parseAlipayAccountLogPage(body, pageNo, pageSize, traceID)
}

func classifyAlipayHTTPError(resp *http.Response, traceID string) *ProviderError {
	retryAfter := 0
	if v := strings.TrimSpace(resp.Header.Get("Retry-After")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 86400 {
			retryAfter = n
		}
	}
	base := ProviderError{Status: resp.StatusCode, TraceID: traceID, RetryAfterSec: retryAfter}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		base.Kind, base.Code, base.Message = ProviderErrAuthentication, "remote_authentication_failed", "渠道鉴权失败"
	case resp.StatusCode == http.StatusForbidden:
		base.Kind, base.Code, base.Message = ProviderErrAuthorization, "remote_authorization_failed", "渠道权限不足"
	case resp.StatusCode == http.StatusTooManyRequests:
		base.Kind, base.Code, base.Message, base.Retryable = ProviderErrRateLimited, "remote_rate_limited", "渠道限流", true
	case resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooEarly || resp.StatusCode >= 500:
		base.Kind, base.Code, base.Message, base.Retryable = ProviderErrTransient, "remote_server_error", "渠道暂时不可用", true
		if resp.StatusCode < 500 {
			base.Code = "unexpected_http_status"
		}
	case resp.StatusCode >= 400:
		base.Kind, base.Code, base.Message = ProviderErrPermanent, "remote_client_error", "渠道拒绝了请求"
	default:
		base.Kind, base.Code, base.Message = ProviderErrInvalidResponse, "unexpected_http_status", "渠道返回了异常状态码"
	}
	return &base
}

type signedAlipayRequest struct {
	path      string
	headers   map[string]string
	requestID string
}

func (c *AlipayClient) signRequest(method, path string, query map[string]string, body string) (signedAlipayRequest, error) {
	priKey, err := parseRSAPrivateKey(c.Config.PrivateKeyPEM)
	if err != nil {
		return signedAlipayRequest{}, &ProviderError{Kind: ProviderErrConfiguration, Code: "configuration_invalid", Message: "应用私钥配置无效"}
	}
	if err := validateAuthPart(c.Config.AlipayAppID, "appId"); err != nil {
		return signedAlipayRequest{}, err
	}
	nonce := ""
	if c.Nonce != nil {
		nonce = c.Nonce()
	}
	if nonce == "" {
		// Alipay V3 nonces are conventionally 32 lowercase hex characters.
		rawNonce, _ := randomBytes(16)
		nonce = hexString(rawNonce)
	}
	if err := validateAuthPart(nonce, "nonce"); err != nil {
		return signedAlipayRequest{}, err
	}
	timestamp := c.now().UnixMilli()
	if timestamp < 0 {
		return signedAlipayRequest{}, &ProviderError{Kind: ProviderErrConfiguration, Code: "configuration_invalid", Message: "时钟无效"}
	}
	reqID := randomUUIDString()

	canonical := canonicalAlipayPath(path, query)
	authParts := []string{"app_id=" + c.Config.AlipayAppID}
	if sn := strings.TrimSpace(c.Config.AppCertSN); sn != "" {
		if err := validateAuthPart(sn, "appCertSn"); err != nil {
			return signedAlipayRequest{}, err
		}
		authParts = append(authParts, "app_cert_sn="+sn)
	}
	authParts = append(authParts, "nonce="+nonce, "timestamp="+strconv.FormatInt(timestamp, 10))
	authString := strings.Join(authParts, ",")
	signingString := authString + "\n" + strings.ToUpper(method) + "\n" + canonical + "\n" + body + "\n"
	sum, err := rsaSHA256Sign(priKey, []byte(signingString))
	if err != nil {
		return signedAlipayRequest{}, &ProviderError{Kind: ProviderErrConfiguration, Code: "configuration_invalid", Message: "请求签名失败"}
	}
	headers := map[string]string{
		"Accept":            "application/json",
		"Authorization":     "ALIPAY-SHA256withRSA " + authString + ",sign=" + base64.StdEncoding.EncodeToString(sum),
		"Alipay-Request-Id": reqID,
		"User-Agent":        alipayDefaultProviderName,
	}
	if body != "" {
		headers["Content-Type"] = "application/json"
	}
	if sn := strings.TrimSpace(c.Config.AlipayRootCertSN); sn != "" {
		if err := validateAuthPart(sn, "alipayRootCertSn"); err != nil {
			return signedAlipayRequest{}, err
		}
		headers["Alipay-Root-Cert-Sn"] = sn
	}
	return signedAlipayRequest{path: canonical, headers: headers, requestID: reqID}, nil
}

func (c *AlipayClient) verifyResponse(body []byte, resp *http.Response, traceID string) error {
	timestamp := strings.TrimSpace(resp.Header.Get("Alipay-Timestamp"))
	nonce := strings.TrimSpace(resp.Header.Get("Alipay-Nonce"))
	signature := strings.TrimSpace(resp.Header.Get("Alipay-Signature"))
	if timestamp == "" || nonce == "" || signature == "" {
		return &ProviderError{Kind: ProviderErrSignature, Code: "response_signature_missing", Message: "渠道响应缺少验签头", Status: resp.StatusCode, TraceID: traceID}
	}
	if expected := strings.TrimSpace(c.Config.ExpectedAlipayCertSN); expected != "" {
		if strings.TrimSpace(resp.Header.Get("Alipay-Sn")) != expected {
			return &ProviderError{Kind: ProviderErrSignature, Code: "response_certificate_mismatch", Message: "渠道响应证书不匹配", Status: resp.StatusCode, TraceID: traceID}
		}
	}
	pub, err := parseRSAPublicKey(c.Config.AlipayPublicKeyPEM)
	if err != nil {
		return &ProviderError{Kind: ProviderErrConfiguration, Code: "configuration_invalid", Message: "支付宝公钥配置无效"}
	}
	signed, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return &ProviderError{Kind: ProviderErrSignature, Code: "response_signature_invalid", Message: "渠道响应签名无效", Status: resp.StatusCode, TraceID: traceID}
	}
	signingString := timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	if !rsaSHA256Verify(pub, []byte(signingString), signed) {
		return &ProviderError{Kind: ProviderErrSignature, Code: "response_signature_invalid", Message: "渠道响应签名无效", Status: resp.StatusCode, TraceID: traceID}
	}
	return nil
}

func canonicalAlipayPath(path string, query map[string]string) string {
	if len(query) == 0 {
		return path
	}
	keys := make([]string, 0, len(query))
	for k := range query {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, alipayEncode(k)+"="+alipayEncode(query[k]))
	}
	return path + "?" + strings.Join(parts, "&")
}

// alipayEncode is RFC 3986 percent-encoding (space → %20, as
// encodeURIComponent in the reference adapter; url.QueryEscape uses '+').
func alipayEncode(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

func validateAuthPart(value, label string) error {
	if strings.TrimSpace(value) == "" || strings.ContainsAny(value, ",\r\n \t") {
		return &ProviderError{Kind: ProviderErrConfiguration, Code: "configuration_invalid", Message: label + " 无效"}
	}
	return nil
}

func parseAlipayAccountLogPage(body []byte, expectedPageNo, expectedPageSize int, traceID string) (LedgerPage, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil {
		return LedgerPage{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_json", Message: "渠道响应不是有效 JSON", TraceID: traceID}
	}
	for _, unsupported := range []string{"pageNo", "pageSize", "totalSize", "detailList"} {
		if _, exists := root[unsupported]; exists {
			return LedgerPage{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道响应字段格式不受支持", TraceID: traceID}
		}
	}
	var pageNo, pageSize, totalSize int
	var pageNoErr, pageSizeErr, totalErr error
	pageNo, pageNoErr = intField(root, "page_no")
	pageSize, pageSizeErr = intField(root, "page_size")
	totalSize, totalErr = intField(root, "total_size")
	if pageNoErr != nil || pageSizeErr != nil || totalErr != nil {
		return LedgerPage{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道响应分页信息无效", TraceID: traceID}
	}
	if pageNo == 0 && expectedPageNo == 1 && totalSize == 0 {
		pageNo = expectedPageNo
	}
	if pageNo != expectedPageNo || pageSize != expectedPageSize || pageSize < 1 || pageSize > AlipayMaxPageSize || totalSize < 0 {
		return LedgerPage{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道响应分页信息不一致", TraceID: traceID}
	}
	var detailsRaw []json.RawMessage
	if raw, ok := root["detail_list"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &detailsRaw); err != nil {
			return LedgerPage{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道响应明细格式无效", TraceID: traceID}
		}
	} else if totalSize != 0 {
		return LedgerPage{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道响应缺少明细列表", TraceID: traceID}
	}
	if len(detailsRaw) > pageSize {
		return LedgerPage{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道响应明细数量超出分页", TraceID: traceID}
	}
	expectedCount := pageSize
	if remaining := totalSize - (pageNo-1)*pageSize; remaining < expectedCount {
		expectedCount = remaining
	}
	if expectedCount < 0 {
		expectedCount = 0
	}
	if len(detailsRaw) != expectedCount {
		return LedgerPage{}, &ProviderError{Kind: ProviderErrTransient, Code: "pagination_invalid", Message: "渠道响应明细数量与分页不一致", Retryable: true, TraceID: traceID}
	}
	entries := make([]LedgerEntry, 0, len(detailsRaw))
	for _, rawDetail := range detailsRaw {
		entry, err := normalizeAlipayDetail(rawDetail, traceID)
		if err != nil {
			return LedgerPage{}, err
		}
		entries = append(entries, entry)
	}
	return LedgerPage{
		PageNo:    pageNo,
		PageSize:  pageSize,
		TotalSize: totalSize,
		Entries:   entries,
		HasMore:   pageNo*pageSize < totalSize,
		TraceID:   traceID,
	}, nil
}

func intField(root map[string]json.RawMessage, key string) (int, error) {
	raw, ok := root[key]
	if !ok {
		return 0, errors.New("missing field")
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		if n > math.MaxInt32 || n < math.MinInt32 {
			return 0, errors.New("out of range")
		}
		return int(n), nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil && s != "" {
		parsed, perr := strconv.ParseInt(s, 10, 32)
		if perr == nil {
			return int(parsed), nil
		}
	}
	return 0, errors.New("invalid integer")
}

func normalizeAlipayDetail(raw json.RawMessage, traceID string) (LedgerEntry, error) {
	var detail map[string]json.RawMessage
	if err := json.Unmarshal(raw, &detail); err != nil || detail == nil {
		return LedgerEntry{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道明细格式无效", TraceID: traceID}
	}
	for _, unsupported := range []string{"accountLogId", "transDt", "transAmount", "alipayOrderNo", "merchantOrderNo", "transMemo", "otherAccount"} {
		if _, exists := detail[unsupported]; exists {
			return LedgerEntry{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道明细字段格式不受支持", TraceID: traceID}
		}
	}
	entry := LedgerEntry{RawRef: map[string]string{}}
	var ok bool
	entry.ProviderEntryID, ok = identifierField(detail, "account_log_id")
	if !ok || entry.ProviderEntryID == "" {
		return LedgerEntry{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道明细缺少流水号", TraceID: traceID}
	}
	occurredText, _ := stringField(detail, "trans_dt")
	occurred, err := parseProviderTimeCST(occurredText)
	if err != nil {
		return LedgerEntry{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道流水时间无效", TraceID: traceID}
	}
	entry.OccurredAt = occurred
	amountText, _ := stringField(detail, "trans_amount")
	amountCents, err := parseDecimalCents(amountText)
	if err != nil {
		return LedgerEntry{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道流水金额无效", TraceID: traceID}
	}
	directionText, _ := stringField(detail, "direction")
	direction, err := normalizeDirection(directionText)
	if err != nil {
		return LedgerEntry{}, &ProviderError{Kind: ProviderErrInvalidResponse, Code: "response_invalid_shape", Message: "渠道流水方向无效", TraceID: traceID}
	}
	entry.Direction = direction
	if direction == "income" {
		entry.AmountCents = amountCents
	} else {
		entry.AmountCents = -amountCents
	}
	entry.Payer, _ = stringField(detail, "other_account")
	entry.Memo, _ = stringField(detail, "trans_memo")
	// Desensitized raw evidence: never store full peer account or memo text.
	entry.RawRef["accountLogId"] = entry.ProviderEntryID
	if alipayOrderNo, ok := identifierField(detail, "alipay_order_no"); ok && alipayOrderNo != "" {
		entry.RawRef["alipayOrderNo"] = truncateRunes(alipayOrderNo, 64)
	}
	if merchantOrderNo, ok := identifierField(detail, "merchant_order_no"); ok && merchantOrderNo != "" {
		entry.RawRef["merchantOrderNo"] = truncateRunes(merchantOrderNo, 64)
	}
	entry.RawRef["occurredAt"] = occurredText
	entry.RawRef["direction"] = directionText
	entry.RawRef["amountText"] = amountText
	entry.RawRef["payerMasked"] = maskPayer(entry.Payer)
	entry.RawRef["traceId"] = traceID
	return entry, nil
}

func stringField(obj map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := obj[key]
	if !ok {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func identifierField(obj map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := obj[key]
	if !ok {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, true
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil {
		return strconv.FormatInt(n, 10), true
	}
	return "", false
}

func maskPayer(payer string) string {
	payer = strings.TrimSpace(payer)
	if payer == "" {
		return ""
	}
	runes := []rune(payer)
	if len(runes) <= 4 {
		return strings.Repeat("*", len(runes))
	}
	return string(runes[:2]) + "***" + string(runes[len(runes)-2:])
}

// parseDecimalCents parses a CNY decimal string ("1.23") into integer cents.
func parseDecimalCents(value string) (int64, error) {
	text := strings.TrimSpace(value)
	if text == "" {
		return 0, errors.New("empty")
	}
	neg := false
	if strings.HasPrefix(text, "-") {
		neg = true
		text = text[1:]
	} else if strings.HasPrefix(text, "+") {
		text = text[1:]
	}
	parts := strings.SplitN(text, ".", 2)
	whole := parts[0]
	if whole == "" || (len(whole) > 1 && whole[0] == '0') {
		return 0, errors.New("invalid whole part")
	}
	for _, c := range whole {
		if c < '0' || c > '9' {
			return 0, errors.New("invalid digit")
		}
	}
	frac := ""
	if len(parts) == 2 {
		frac = parts[1]
		if len(frac) < 1 || len(frac) > 2 {
			return 0, errors.New("invalid fraction")
		}
		for _, c := range frac {
			if c < '0' || c > '9' {
				return 0, errors.New("invalid fraction digit")
			}
		}
		frac = frac + strings.Repeat("0", 2-len(frac))
	} else {
		frac = "00"
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w > 9_999_999_999 {
		return 0, errors.New("out of range")
	}
	f, _ := strconv.ParseInt(frac, 10, 64)
	cents := w*100 + f
	if neg {
		cents = -cents
	}
	return cents, nil
}

func normalizeDirection(value string) (string, error) {
	normalized := strings.ToUpper(strings.TrimSpace(value))
	switch normalized {
	case "CREDIT", "IN", "INCOME", "RECEIVE", "RECEIVED", "收入", "收款", "转入":
		return "income", nil
	case "DEBIT", "OUT", "EXPENSE", "PAY", "PAID", "支出", "付款", "转出":
		return "expense", nil
	}
	return "", errors.New("invalid direction")
}

// parseProviderTimeCST parses "YYYY-MM-DD HH:MM:SS[.fff]" in China Standard Time
// (or an explicit Z/offset suffix).
func parseProviderTimeCST(value string) (time.Time, error) {
	text := strings.TrimSpace(value)
	if text == "" {
		return time.Time{}, errors.New("empty time")
	}
	layouts := []string{
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999Z07:00",
		"2006-01-02T15:04:05Z07:00",
	}
	for _, layout := range layouts {
		if strings.HasSuffix(layout, "Z07:00") {
			if t, err := time.Parse(layout, text); err == nil {
				return t.UTC(), nil
			}
			continue
		}
		if t, err := time.ParseInLocation(layout, text, time.FixedZone("CST", alipayCSTOffsetSeconds)); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, errors.New("invalid time")
}

// formatCST formats a time as the provider's China Standard Time string.
func formatCST(t time.Time) string {
	return t.UTC().Add(alipayCSTOffsetSeconds * time.Second).Format("2006-01-02 15:04:05")
}

// validateLedgerWindow checks YYYY-MM-DD HH:mm:ss bounds with start < end.
func validateLedgerWindow(start, end string) error {
	startTime, err := parseProviderTimeCST(start)
	if err != nil {
		return &ProviderError{Kind: ProviderErrConfiguration, Code: "pagination_invalid", Message: "查询起始时间无效"}
	}
	endTime, err := parseProviderTimeCST(end)
	if err != nil {
		return &ProviderError{Kind: ProviderErrConfiguration, Code: "pagination_invalid", Message: "查询结束时间无效"}
	}
	if !startTime.Before(endTime) {
		return &ProviderError{Kind: ProviderErrConfiguration, Code: "pagination_invalid", Message: "查询时间窗无效"}
	}
	return nil
}

// randomUUIDString returns a random UUID v4 string (helper for nonce/request id).
func randomUUIDString() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return formatUUID(buf)
}

// rsaSHA256Sign signs with RSA-SHA256 (PKCS#1 v1.5).
func rsaSHA256Sign(key *rsa.PrivateKey, data []byte) ([]byte, error) {
	digest := sha256.Sum256(data)
	return rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
}

func rsaSHA256Verify(key *rsa.PublicKey, data, sig []byte) bool {
	digest := sha256.Sum256(data)
	return rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig) == nil
}
