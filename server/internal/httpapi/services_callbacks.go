package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/netguard"
)

const (
	serviceCallbackMaxURLBytes      = 2048
	serviceCallbackMaxHeaders       = 8
	serviceCallbackMaxHeaderNameLen = 64
	serviceCallbackMaxHeaderValLen  = 1024
	serviceCallbackMinSecretLen     = 16
	serviceCallbackMaxSecretLen     = 256
	serviceCallbackMaxAttempts      = 5
	serviceCallbackRequestTimeout   = 10 * time.Second
	serviceCallbackBatchSize        = 1
	serviceCallbackLeaseWindow      = 60 * time.Second
	serviceCallbackPollInterval     = 2 * time.Second
	serviceCallbackDefaultPath      = "/hive-callback"
	serviceCallbackEventHeaderName  = "service.job.completed"
)

var (
	serviceCallbackEventTypePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,99}$`)
	serviceCallbackHeaderNamePattern = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
	serviceCallbackErrorURLPattern   = regexp.MustCompile(`https?://[^\s"'<>]+`)
	serviceCallbackBackoff           = []time.Duration{
		2 * time.Second,
		10 * time.Second,
		30 * time.Second,
		2 * time.Minute,
	}
)

type serviceJobCallbackInfo struct {
	Configured  bool       `json:"configured"`
	Kind        string     `json:"kind,omitempty"`
	TunnelID    string     `json:"tunnelId,omitempty"`
	EventType   string     `json:"eventType,omitempty"`
	URLHost     string     `json:"urlHost,omitempty"`
	Status      string     `json:"status"`
	Attempts    int        `json:"attempts"`
	LastStatus  *int       `json:"lastStatus,omitempty"`
	LastError   string     `json:"lastError,omitempty"`
	DeliveredAt *time.Time `json:"deliveredAt,omitempty"`
}

type validatedServiceCallback struct {
	Configured bool
	URL        string
	Kind       string
	TunnelID   string
	EventType  string
	Headers    map[string]string
	Secret     string
}

func newServiceCallbackHTTPClient(cfg Config) *http.Client {
	if cfg.ServiceCallbackHTTPClient != nil {
		return cfg.ServiceCallbackHTTPClient
	}
	dialer := &net.Dialer{Timeout: serviceCallbackRequestTimeout}
	if !cfg.ServiceCallbackAllowPrivate {
		dialer.Control = netguard.DialControl
	}
	return &http.Client{
		Timeout:   serviceCallbackRequestTimeout,
		Transport: &http.Transport{Proxy: nil, DialContext: dialer.DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (s *serviceAPI) callbackBackoffDelay(attempt int) time.Duration {
	if len(s.callbackBackoff) == 0 {
		return time.Second
	}
	index := attempt - 1
	if index < 0 {
		index = 0
	}
	if index >= len(s.callbackBackoff) {
		index = len(s.callbackBackoff) - 1
	}
	return s.callbackBackoff[index]
}

func (s *serviceAPI) notifyCallbackDispatch() {
	if s == nil || s.callbackWake == nil {
		return
	}
	select {
	case s.callbackWake <- struct{}{}:
	default:
	}
}

func serviceCallbackHeadersAAD(jobID, accountID string) []byte {
	return []byte("service-job-callback-headers\x00" + jobID + "\x00" + accountID)
}

func serviceCallbackSecretAAD(jobID, accountID string) []byte {
	return []byte("service-job-callback-secret\x00" + jobID + "\x00" + accountID)
}

func (s *serviceAPI) validateServiceCallback(ctx context.Context, accountID, rawURL, tunnelID, eventType string, headers map[string]string, secret string) (validatedServiceCallback, error) {
	rawURL = strings.TrimSpace(rawURL)
	tunnelID = strings.TrimSpace(tunnelID)
	eventType = strings.TrimSpace(eventType)
	secret = strings.TrimSpace(secret)

	if rawURL == "" && tunnelID == "" {
		if len(headers) > 0 || secret != "" || eventType != "" {
			return validatedServiceCallback{}, validationError("设置回调头、密钥或事件类型时必须指定 callbackUrl 或 callbackTunnelId", "body.callbackUrl")
		}
		return validatedServiceCallback{}, nil
	}

	if eventType != "" && !serviceCallbackEventTypePattern.MatchString(eventType) {
		return validatedServiceCallback{}, validationError("callbackEventType 须为 1–100 位字母、数字、点、下划线、冒号或短横线", "body.callbackEventType")
	}
	if secret != "" && (len(secret) < serviceCallbackMinSecretLen || len(secret) > serviceCallbackMaxSecretLen || !utf8.ValidString(secret) || strings.ContainsAny(secret, "\x00\r\n")) {
		return validatedServiceCallback{}, validationError("callbackSecret 长度须为 16–256 字节且不能包含控制字符", "body.callbackSecret")
	}
	cleanHeaders, err := normalizeCallbackHeaders(headers)
	if err != nil {
		return validatedServiceCallback{}, err
	}

	var parsed *url.URL
	if rawURL != "" {
		if len(rawURL) > serviceCallbackMaxURLBytes {
			return validatedServiceCallback{}, validationError("callbackUrl 长度不能超过 2048 字节", "body.callbackUrl")
		}
		parsed, err = url.Parse(rawURL)
		if err != nil || parsed.Host == "" || parsed.Hostname() == "" {
			return validatedServiceCallback{}, validationError("callbackUrl 不是有效的 URL", "body.callbackUrl")
		}
		if parsed.User != nil {
			return validatedServiceCallback{}, validationError("callbackUrl 不能包含嵌入用户名或口令", "body.callbackUrl")
		}
		scheme := strings.ToLower(parsed.Scheme)
		if scheme != "https" && !(scheme == "http" && s.cfg.ServiceCallbackAllowPrivate) {
			return validatedServiceCallback{}, validationError("callbackUrl 必须使用 https:// 协议", "body.callbackUrl")
		}
		if !s.cfg.ServiceCallbackAllowPrivate {
			if err := validateCallbackHostnamePublic(parsed.Hostname()); err != nil {
				return validatedServiceCallback{}, validationError(err.Error(), "body.callbackUrl")
			}
		}
	}

	resolvedKind := "webhook"
	resolvedTunnelID := ""
	if tunnelID != "" {
		if !uuidPattern.MatchString(tunnelID) {
			return validatedServiceCallback{}, validationError("callbackTunnelId 必须是有效 UUID", "body.callbackTunnelId")
		}
		var fqdn, protocol string
		err := s.pool.QueryRow(ctx, `SELECT fqdn,protocol FROM tunnel_endpoints
			WHERE id=$1 AND account_id=$2 AND mode='tunnel' AND status='active' AND (expires_at IS NULL OR expires_at>now())`,
			tunnelID, accountID).Scan(&fqdn, &protocol)
		if err != nil {
			if isNoRows(err) {
				return validatedServiceCallback{}, validationError("callbackTunnelId 不存在、不属于当前账号或已停用/过期", "body.callbackTunnelId")
			}
			return validatedServiceCallback{}, databaseError(err)
		}
		if strings.EqualFold(protocol, "tcp") || fqdn == "" {
			return validatedServiceCallback{}, validationError("callbackTunnelId 必须是活跃的 HTTP/HTTPS 隧道，不支持 TCP 隧道", "body.callbackTunnelId")
		}
		if parsed == nil {
			rawURL = "https://" + fqdn + serviceCallbackDefaultPath
		} else if !strings.EqualFold(parsed.Hostname(), fqdn) {
			return validatedServiceCallback{}, validationError("callbackUrl 的主机名必须与指定的 Hive Tunnel 域名一致", "body.callbackUrl")
		}
		resolvedKind = "hive_tunnel"
		resolvedTunnelID = tunnelID
	} else if parsed != nil {
		var matchedTunnelID string
		err := s.pool.QueryRow(ctx, `SELECT id::text FROM tunnel_endpoints
			WHERE account_id=$1 AND lower(fqdn)=lower($2) AND mode='tunnel' AND status='active'
			AND (expires_at IS NULL OR expires_at>now()) AND protocol<>'tcp' LIMIT 1`,
			accountID, parsed.Hostname()).Scan(&matchedTunnelID)
		if err == nil && matchedTunnelID != "" {
			resolvedKind = "hive_tunnel"
			resolvedTunnelID = matchedTunnelID
		} else if err != nil && !isNoRows(err) {
			return validatedServiceCallback{}, databaseError(err)
		}
	}

	return validatedServiceCallback{
		Configured: true,
		URL:        rawURL,
		Kind:       resolvedKind,
		TunnelID:   resolvedTunnelID,
		EventType:  eventType,
		Headers:    cleanHeaders,
		Secret:     secret,
	}, nil
}

func normalizeCallbackHeaders(headers map[string]string) (map[string]string, error) {
	if len(headers) == 0 {
		return nil, nil
	}
	if len(headers) > serviceCallbackMaxHeaders {
		return nil, validationError("callbackHeaders 最多允许 8 个自定义请求头", "body.callbackHeaders")
	}
	normalized := make(map[string]string, len(headers))
	for rawName, rawValue := range headers {
		name := textproto.CanonicalMIMEHeaderKey(strings.TrimSpace(rawName))
		value := strings.TrimSpace(rawValue)
		if name == "" || len(name) > serviceCallbackMaxHeaderNameLen || !serviceCallbackHeaderNamePattern.MatchString(name) {
			return nil, validationError("callbackHeaders 包含无效的请求头名称", "body.callbackHeaders")
		}
		lower := strings.ToLower(name)
		if lower == "host" || lower == "content-length" || lower == "content-type" || lower == "transfer-encoding" || lower == "connection" || lower == "user-agent" || strings.HasPrefix(lower, "x-hive-") {
			return nil, validationError("callbackHeaders 不能覆盖保留请求头："+name, "body.callbackHeaders")
		}
		if value == "" || len(value) > serviceCallbackMaxHeaderValLen || !utf8.ValidString(value) || strings.ContainsAny(value, "\x00\r\n") {
			return nil, validationError("callbackHeaders 请求头值无效或超过长度限制", "body.callbackHeaders")
		}
		if _, exists := normalized[name]; exists {
			return nil, validationError("callbackHeaders 包含重复的请求头名称："+name, "body.callbackHeaders")
		}
		normalized[name] = value
	}
	return normalized, nil
}

func validateCallbackHostnamePublic(host string) error {
	lower := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if lower == "" || lower == "localhost" || strings.HasSuffix(lower, ".localhost") || strings.HasSuffix(lower, ".local") || strings.HasSuffix(lower, ".internal") {
		return fmt.Errorf("callbackUrl 不能指向本机或内网域名")
	}
	if ip := net.ParseIP(lower); ip != nil {
		if !netguard.IsPublicIP(ip) {
			return fmt.Errorf("callbackUrl 不能指向私网、回环或保留 IP 地址")
		}
	}
	return nil
}

func canonicalCallbackHeaders(headers map[string]string) [][2]string {
	if len(headers) == 0 {
		return nil
	}
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([][2]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, [2]string{key, headers[key]})
	}
	return pairs
}

func serviceCallbackURLHost(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return parsed.Host
}

func buildServiceJobCallbackInfo(rawURL, kind, tunnelID, eventType, status string, attempts int, lastStatus *int, lastError string, deliveredAt *time.Time) *serviceJobCallbackInfo {
	if rawURL == "" && status == "none" {
		return nil
	}
	return &serviceJobCallbackInfo{
		Configured:  rawURL != "",
		Kind:        kind,
		TunnelID:    tunnelID,
		EventType:   eventType,
		URLHost:     serviceCallbackURLHost(rawURL),
		Status:      status,
		Attempts:    attempts,
		LastStatus:  lastStatus,
		LastError:   lastError,
		DeliveredAt: deliveredAt,
	}
}

func isGitHubDispatchURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	path := strings.TrimSuffix(parsed.Path, "/")
	return host == "api.github.com" && strings.HasPrefix(path, "/repos/") && strings.HasSuffix(path, "/dispatches")
}

func buildServiceCallbackPayload(job serviceJob, deliveryID, eventType, targetURL string) ([]byte, error) {
	basePayload := map[string]any{
		"event":      serviceCallbackEventHeaderName,
		"deliveryId": deliveryID,
		"job":        job,
	}
	if eventType != "" || isGitHubDispatchURL(targetURL) {
		if eventType == "" {
			eventType = "hive-service-" + job.State
		}
		return json.Marshal(map[string]any{
			"event_type":     eventType,
			"client_payload": basePayload,
		})
	}
	return json.Marshal(basePayload)
}

func signServiceCallbackPayload(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

type pendingServiceCallback struct {
	Job        serviceJob
	AccountID  string
	URL        string
	Kind       string
	TunnelID   string
	EventType  string
	HeadersEnc []byte
	SecretEnc  []byte
	Attempt    int
}

func (s *serviceAPI) runCallbackDispatcher(ctx context.Context) {
	ticker := time.NewTicker(serviceCallbackPollInterval)
	defer ticker.Stop()
	for {
		s.dispatchPendingCallbacks(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.callbackWake:
		case <-ticker.C:
		}
	}
}

func (s *serviceAPI) dispatchPendingCallbacks(ctx context.Context) int {
	if s.pool == nil {
		return 0
	}
	total := 0
	for {
		if ctx.Err() != nil {
			return total
		}
		batch, err := s.claimPendingCallbacksBatch(ctx, serviceCallbackBatchSize)
		if err != nil {
			if ctx.Err() == nil {
				s.logger.Warn("private service: claim pending callbacks", "error", err)
			}
			return total
		}
		if len(batch) == 0 {
			return total
		}
		for _, item := range batch {
			if ctx.Err() != nil {
				return total
			}
			s.deliverServiceCallback(ctx, item)
			total++
		}
		if len(batch) < serviceCallbackBatchSize {
			return total
		}
	}
}

func (s *serviceAPI) claimPendingCallbacksBatch(ctx context.Context, limit int) ([]pendingServiceCallback, error) {
	claimCtx, cancel := context.WithTimeout(ctx, serviceCleanupQueryTimeout)
	defer cancel()
	if limit > serviceCallbackBatchSize {
		limit = serviceCallbackBatchSize
	}
	if limit < 1 {
		limit = 1
	}
	err := pgx.BeginFunc(claimCtx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(claimCtx, `WITH exhausted AS (
			SELECT id FROM service_jobs
			WHERE callback_status='pending' AND callback_attempts >= $1
			AND callback_next_attempt_at <= now()
			ORDER BY callback_next_attempt_at,id LIMIT 100 FOR UPDATE SKIP LOCKED
		), failed AS (
			UPDATE service_jobs j SET callback_status='failed',
				callback_last_error='maximum attempts exhausted after interrupted delivery',
				callback_next_attempt_at=NULL
			FROM exhausted WHERE j.id=exhausted.id AND j.callback_status='pending'
			RETURNING j.id::text,j.account_id::text,j.callback_kind,j.callback_url,j.callback_attempts
		) SELECT id,account_id,callback_kind,callback_url,callback_attempts FROM failed`, serviceCallbackMaxAttempts)
		if err != nil {
			return err
		}
		// pgx allows only one active statement per connection; drain and close the
		// cursor before writing the terminal audit rows in the same transaction.
		type exhaustedCallback struct {
			jobID, accountID, kind, callbackURL string
			attempt                             int
		}
		exhausted := make([]exhaustedCallback, 0)
		for rows.Next() {
			var row exhaustedCallback
			if err := rows.Scan(&row.jobID, &row.accountID, &row.kind, &row.callbackURL, &row.attempt); err != nil {
				rows.Close()
				return err
			}
			exhausted = append(exhausted, row)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, row := range exhausted {
			meta := map[string]any{"jobId": row.jobID, "callbackKind": row.kind, "status": "failed", "attempt": row.attempt, "urlHost": serviceCallbackURLHost(row.callbackURL), "error": "maximum attempts exhausted after interrupted delivery"}
			if err := audit.Insert(claimCtx, sqlcgen.New(tx), audit.Event{
				AccountID: &row.accountID, ActorName: "system:callback", EventType: "service.job.callback",
				Summary: "异步服务任务回调投递结果", TargetKind: "service", TargetID: &row.jobID, Meta: meta,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(claimCtx, `WITH due AS (
		SELECT j.id FROM service_jobs j
		WHERE j.callback_status='pending' AND j.callback_url IS NOT NULL
		AND j.callback_attempts < $3
		AND (j.callback_next_attempt_at IS NULL OR j.callback_next_attempt_at<=now())
		ORDER BY j.callback_next_attempt_at NULLS FIRST,j.id
		LIMIT $1 FOR UPDATE OF j SKIP LOCKED
	), claimed AS (
		UPDATE service_jobs j SET
			callback_attempts=j.callback_attempts+1,
			callback_next_attempt_at=now()+($2 * interval '1 second')
		FROM due WHERE j.id=due.id AND j.callback_status='pending' AND j.callback_attempts < $3
		RETURNING j.id,j.account_id,j.service_id,j.state,j.input_bytes,j.input_hash,j.input_format,j.input_present,
			j.output_bytes,j.output_hash,j.failure,j.created_at,j.finished_at,
			j.callback_url,j.callback_kind,COALESCE(j.callback_tunnel_id::text,'') AS callback_tunnel_id,COALESCE(j.callback_event_type,'') AS callback_event_type,
			j.callback_headers_enc,j.callback_secret_enc,j.callback_attempts
	)
	SELECT c.id::text,c.account_id::text,c.service_id::text,p.name,c.state,
		c.input_bytes,c.input_hash,c.input_format,c.input_present,
		c.output_bytes,c.output_hash,c.failure,c.created_at,c.finished_at,
		c.callback_url,c.callback_kind,c.callback_tunnel_id,c.callback_event_type,
		c.callback_headers_enc,c.callback_secret_enc,c.callback_attempts
	FROM claimed c JOIN private_services p ON p.id=c.service_id`, limit, serviceCallbackLeaseWindow.Seconds(), serviceCallbackMaxAttempts)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]pendingServiceCallback, 0)
	for rows.Next() {
		var item pendingServiceCallback
		if err := rows.Scan(
			&item.Job.ID, &item.AccountID, &item.Job.ServiceID, &item.Job.ServiceName, &item.Job.State,
			&item.Job.InputBytes, &item.Job.InputSHA256, &item.Job.InputFormat, &item.Job.InputPresent,
			&item.Job.OutputBytes, &item.Job.OutputSHA256, &item.Job.Failure, &item.Job.CreatedAt, &item.Job.FinishedAt,
			&item.URL, &item.Kind, &item.TunnelID, &item.EventType,
			&item.HeadersEnc, &item.SecretEnc, &item.Attempt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *serviceAPI) deliverServiceCallback(ctx context.Context, item pendingServiceCallback) {
	var headers map[string]string
	var secret string
	if len(item.HeadersEnc) > 0 || len(item.SecretEnc) > 0 {
		key, err := endpointcrypto.DeriveKey(s.cfg.AuthSecret)
		if err != nil {
			s.recordCallbackOutcome(ctx, item, 0, false, "callback crypto key unavailable")
			return
		}
		if len(item.HeadersEnc) > 0 {
			plain, err := endpointcrypto.Decrypt(key, item.HeadersEnc, serviceCallbackHeadersAAD(item.Job.ID, item.AccountID))
			if err != nil || json.Unmarshal(plain, &headers) != nil {
				s.recordCallbackOutcome(ctx, item, 0, false, "callback headers decryption failed")
				return
			}
		}
		if len(item.SecretEnc) > 0 {
			plain, err := endpointcrypto.Decrypt(key, item.SecretEnc, serviceCallbackSecretAAD(item.Job.ID, item.AccountID))
			if err != nil {
				s.recordCallbackOutcome(ctx, item, 0, false, "callback secret decryption failed")
				return
			}
			secret = string(plain)
		}
	}

	if item.Kind == "hive_tunnel" {
		if item.TunnelID == "" {
			s.recordCallbackOutcome(ctx, item, 0, false, "hive tunnel was deleted")
			return
		}
		parsedURL, parseErr := url.Parse(item.URL)
		if parseErr != nil || parsedURL.Hostname() == "" {
			s.recordCallbackOutcome(ctx, item, 0, false, "invalid hive tunnel callback URL")
			return
		}
		var active bool
		err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tunnel_endpoints
			WHERE id=$1 AND account_id=$2 AND mode='tunnel' AND status='active'
			AND (expires_at IS NULL OR expires_at>now()) AND protocol<>'tcp'
			AND lower(fqdn)=lower($3))`, item.TunnelID, item.AccountID, parsedURL.Hostname()).Scan(&active)
		if err != nil {
			s.recordCallbackOutcome(ctx, item, 0, true, "tunnel lookup failed")
			return
		}
		if !active {
			s.recordCallbackOutcome(ctx, item, 0, false, "hive tunnel is no longer active")
			return
		}
	}

	deliveryID := fmt.Sprintf("%s:%d", item.Job.ID, item.Attempt)
	payload, err := buildServiceCallbackPayload(item.Job, deliveryID, item.EventType, item.URL)
	if err != nil {
		s.recordCallbackOutcome(ctx, item, 0, false, "failed to encode callback payload")
		return
	}

	reqCtx, cancel := context.WithTimeout(ctx, serviceCallbackRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, item.URL, bytes.NewReader(payload))
	if err != nil {
		s.recordCallbackOutcome(ctx, item, 0, false, "invalid callback request")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "FDE2E-Hive-Service-Callback/1.0")
	req.Header.Set("X-Hive-Event", serviceCallbackEventHeaderName)
	req.Header.Set("X-Hive-Delivery", deliveryID)
	req.Header.Set("X-Hive-Job-Id", item.Job.ID)
	if secret != "" {
		req.Header.Set("X-Hive-Signature-256", signServiceCallbackPayload(secret, payload))
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}

	resp, err := s.callbackClient.Do(req)
	if err != nil {
		errText := sanitizeCallbackError(err.Error())
		retryable := !strings.Contains(errText, "netguard: refusing non-public address")
		s.recordCallbackOutcome(ctx, item, 0, retryable, errText)
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		s.recordCallbackOutcome(ctx, item, resp.StatusCode, false, "")
		return
	}
	retryable := resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout
	s.recordCallbackOutcome(ctx, item, resp.StatusCode, retryable, fmt.Sprintf("HTTP %d", resp.StatusCode))
}

func sanitizeCallbackError(raw string) string {
	cleaned := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\r", " "), "\n", " "))
	cleaned = serviceCallbackErrorURLPattern.ReplaceAllStringFunc(cleaned, func(rawURL string) string {
		parsed, err := url.Parse(strings.TrimRight(rawURL, ".,;:!?)]}"))
		if err != nil || parsed.Hostname() == "" {
			return "callback target"
		}
		return "callback target " + parsed.Host
	})
	if len(cleaned) > 240 {
		cleaned = cleaned[:240]
	}
	return cleaned
}

func (s *serviceAPI) recordCallbackOutcome(ctx context.Context, item pendingServiceCallback, statusCode int, retryable bool, errMsg string) {
	writeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	nextStatus := "delivered"
	var nextAttemptAt *time.Time
	delivered := errMsg == "" && statusCode >= 200 && statusCode < 300
	if !delivered {
		if retryable && item.Attempt < serviceCallbackMaxAttempts {
			nextStatus = "pending"
			t := time.Now().Add(s.callbackBackoffDelay(item.Attempt))
			nextAttemptAt = &t
		} else {
			nextStatus = "failed"
		}
	}

	var statusPtr *int
	if statusCode > 0 {
		statusPtr = &statusCode
	}
	if err := pgx.BeginFunc(writeCtx, s.pool, func(tx pgx.Tx) error {
		var tag pgconn.CommandTag
		if delivered {
			var err error
			tag, err = tx.Exec(writeCtx, `UPDATE service_jobs SET
				callback_status='delivered',callback_last_status=$2,callback_last_error='',
				callback_delivered_at=now(),callback_next_attempt_at=NULL
				WHERE id=$1 AND callback_status='pending' AND callback_attempts=$3`, item.Job.ID, statusPtr, item.Attempt)
			if err != nil {
				return err
			}
		} else {
			var err error
			tag, err = tx.Exec(writeCtx, `UPDATE service_jobs SET
				callback_status=$2,callback_last_status=$3,callback_last_error=$4,callback_next_attempt_at=$5
				WHERE id=$1 AND callback_status='pending' AND callback_attempts=$6`, item.Job.ID, nextStatus, statusPtr, sanitizeCallbackError(errMsg), nextAttemptAt, item.Attempt)
			if err != nil {
				return err
			}
		}
		if tag.RowsAffected() != 1 {
			return nil
		}
		if nextStatus == "delivered" || nextStatus == "failed" {
			accountID := item.AccountID
			jobID := item.Job.ID
			meta := map[string]any{
				"jobId":        jobID,
				"callbackKind": item.Kind,
				"status":       nextStatus,
				"attempt":      item.Attempt,
				"urlHost":      serviceCallbackURLHost(item.URL),
			}
			if statusCode > 0 {
				meta["httpStatus"] = statusCode
			}
			if errMsg != "" {
				meta["error"] = sanitizeCallbackError(errMsg)
			}
			return audit.Insert(writeCtx, sqlcgen.New(tx), audit.Event{
				AccountID:  &accountID,
				ActorName:  "system:callback",
				EventType:  "service.job.callback",
				Summary:    "异步服务任务回调投递结果",
				TargetKind: "service",
				TargetID:   &jobID,
				Meta:       meta,
			})
		}
		return nil
	}); err != nil && ctx.Err() == nil {
		s.logger.Warn("private service: record callback outcome", "job_id", item.Job.ID, "attempt", item.Attempt, "error", err)
	}
}
