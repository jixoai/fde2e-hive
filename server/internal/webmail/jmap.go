package webmail

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// JMAP capability URNs. The webmail BFF only ever uses these four.
const (
	CapCore       = "urn:ietf:params:jmap:core"
	CapMail       = "urn:ietf:params:jmap:mail"
	CapSubmission = "urn:ietf:params:jmap:submission"
	CapQuota      = "urn:ietf:params:jmap:quota"
	CapContacts   = "urn:ietf:params:jmap:contacts"
)

const (
	// jmapMaxRequest mirrors the engine's maxSizeRequest. The BFF never puts
	// attachment bytes in JSON; this is a defensive bound on our own payloads.
	jmapMaxRequest = 10_000_000
	// jmapMaxResponse bounds a single JSON response body.
	jmapMaxResponse = 32 << 20
	// jmapMaxConcurrentRequests is the engine's per-token limit (spike §5).
	jmapMaxConcurrentRequests = 4
)

var jmapDefaultUsing = []string{CapCore, CapMail, CapSubmission, CapQuota}

// ClientConfig is the internal JMAP transport configuration. BaseURL is always
// MAIL_ENGINE_URL (for example http://stalwart:8080); the public session URLs
// returned by the engine are never used.
type ClientConfig struct {
	BaseURL       string
	AdminUser     string
	AdminPassword string
	HTTPClient    *http.Client
	StreamClient  *http.Client
}

// Client is a master-user JMAP client. Every call takes the target mailbox
// address and authenticates as `<address>%<admin user>`; callers must only pass
// addresses resolved from the Hive control plane.
type Client struct {
	baseURL string
	admin   string
	pass    string
	http    *http.Client
	stream  *http.Client
	upload  *http.Client
	sem     chan struct{}
}

// NewClient builds the JMAP client. A nil HTTPClient uses a bounded 30s
// timeout; streams (EventSource/download) use a separate client without an
// overall timeout and rely on request contexts.
func NewClient(cfg ClientConfig) *Client {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "http://stalwart:8080"
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	uploadClient := cfg.HTTPClient
	if uploadClient == nil {
		// A 50 MB attachment over the internal network can take longer than
		// the JSON timeout; the request context still bounds disconnects.
		uploadClient = &http.Client{Timeout: 2 * time.Minute}
	}
	streamClient := cfg.StreamClient
	if streamClient == nil {
		streamClient = &http.Client{
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				MaxIdleConns:          16,
				IdleConnTimeout:       90 * time.Second,
				ResponseHeaderTimeout: 20 * time.Second,
			},
		}
	}
	return &Client{
		baseURL: base,
		admin:   cfg.AdminUser,
		pass:    cfg.AdminPassword,
		http:    httpClient,
		stream:  streamClient,
		upload:  uploadClient,
		sem:     make(chan struct{}, jmapMaxConcurrentRequests),
	}
}

// Call is one JMAP method call.
type Call struct {
	Name string
	Args any
	ID   string
}

// MethodResponse is one raw JMAP method response.
type MethodResponse struct {
	Name string
	Args json.RawMessage
}

// MethodError is a JMAP method-level error response.
type MethodError struct {
	Type        string
	Description string
}

func (e *MethodError) Error() string {
	if e.Description == "" {
		return "jmap: " + e.Type
	}
	return "jmap: " + e.Type + ": " + e.Description
}

func methodError(resp MethodResponse) error {
	if resp.Name != "error" {
		return nil
	}
	var payload struct {
		Type        string `json:"type"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(resp.Args, &payload)
	return &MethodError{Type: payload.Type, Description: payload.Description}
}

// masterUsername assembles the Stalwart master-user username. ValidateAddress
// has already rejected anything containing '%'.
func (c *Client) masterUsername(address string) (string, error) {
	if err := ValidateMailboxAddress(address, c.admin); err != nil {
		return "", err
	}
	return address + "%" + c.admin, nil
}

// Invoke executes one JMAP request containing up to 16 method calls. Transport
// and HTTP status failures are mapped to the package sentinels; individual
// method errors stay in the returned responses so callers can treat optional
// calls (identity/quota) tolerantly.
func (c *Client) Invoke(ctx context.Context, address string, calls []Call) ([]MethodResponse, error) {
	return c.invoke(ctx, address, calls, jmapDefaultUsing)
}

// InvokeContacts uses the JMAP Contacts capability. Contact methods must not
// be sent with the mail-only `using` set; engines that do not advertise
// contacts would reject the whole request.
func (c *Client) InvokeContacts(ctx context.Context, address string, calls []Call) ([]MethodResponse, error) {
	return c.invoke(ctx, address, calls, []string{CapCore, CapContacts})
}

func (c *Client) invoke(ctx context.Context, address string, calls []Call, using []string) ([]MethodResponse, error) {
	if len(calls) == 0 {
		return nil, fmt.Errorf("%w: empty method call list", ErrInvalid)
	}
	if len(calls) > 16 {
		return nil, fmt.Errorf("%w: too many method calls", ErrInvalid)
	}
	username, err := c.masterUsername(address)
	if err != nil {
		return nil, err
	}
	wireCalls := make([]any, 0, len(calls))
	for i, call := range calls {
		if strings.TrimSpace(call.Name) == "" {
			return nil, fmt.Errorf("%w: empty method name", ErrInvalid)
		}
		id := call.ID
		if id == "" {
			id = fmt.Sprintf("c%d", i+1)
		}
		wireCalls = append(wireCalls, []any{call.Name, call.Args, id})
	}
	payload, err := json.Marshal(map[string]any{
		"using":       using,
		"methodCalls": wireCalls,
	})
	if err != nil {
		return nil, fmt.Errorf("webmail: encode jmap request: %w", err)
	}
	if len(payload) > jmapMaxRequest {
		return nil, fmt.Errorf("%w: jmap request exceeds %d bytes", ErrTooLarge, jmapMaxRequest)
	}

	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %v", ErrUpstream, ctx.Err())
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/jmap/", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("webmail: build jmap request: %w", err)
	}
	req.SetBasicAuth(username, c.pass)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: jmap transport: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, jmapMaxResponse))
	if err != nil {
		return nil, fmt.Errorf("%w: read jmap response: %v", ErrUpstream, err)
	}
	if err := statusError(resp.StatusCode, body); err != nil {
		return nil, err
	}

	var envelope struct {
		MethodResponses []json.RawMessage `json:"methodResponses"`
		SessionState    string            `json:"sessionState"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: decode jmap response: %v", ErrUpstream, err)
	}
	if len(envelope.MethodResponses) != len(calls) {
		return nil, fmt.Errorf("%w: unexpected method response count %d", ErrUpstream, len(envelope.MethodResponses))
	}
	out := make([]MethodResponse, 0, len(envelope.MethodResponses))
	for _, raw := range envelope.MethodResponses {
		var parts []json.RawMessage
		if err := json.Unmarshal(raw, &parts); err != nil || len(parts) < 2 {
			return nil, fmt.Errorf("%w: malformed method response", ErrUpstream)
		}
		var name string
		if err := json.Unmarshal(parts[0], &name); err != nil {
			return nil, fmt.Errorf("%w: method response has no name", ErrUpstream)
		}
		out = append(out, MethodResponse{Name: name, Args: parts[1]})
	}
	return out, nil
}

// CallOne executes a single method and rejects method-level errors.
func (c *Client) CallOne(ctx context.Context, address, method string, args any) (json.RawMessage, error) {
	responses, err := c.Invoke(ctx, address, []Call{{Name: method, Args: args}})
	if err != nil {
		return nil, err
	}
	resp := responses[0]
	if resp.Name == "error" {
		return nil, methodError(resp)
	}
	if resp.Name != method {
		return nil, fmt.Errorf("%w: expected %s response, got %s", ErrUpstream, method, resp.Name)
	}
	return resp.Args, nil
}

func statusError(status int, body []byte) error {
	if status == http.StatusOK {
		return nil
	}
	detail := truncateForLog(string(body), 300)
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%w: status %d: %s", ErrAuth, status, detail)
	case http.StatusTooManyRequests:
		return fmt.Errorf("%w: status %d: %s", ErrRateLimited, status, detail)
	case http.StatusRequestEntityTooLarge:
		return fmt.Errorf("%w: status %d: %s", ErrTooLarge, status, detail)
	default:
		return fmt.Errorf("%w: status %d: %s", ErrUpstream, status, detail)
	}
}

func truncateForLog(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// JMAPSession is the subset of GET /jmap/session the BFF uses.
type JMAPSession struct {
	Username        string
	APIURL          string
	EventSourceURL  string
	State           string
	AccountID       string
	Accounts        map[string]JMAPAccountInfo
	PrimaryAccounts map[string]string
	Core            CoreCapabilities
	Mail            MailCapabilities
}

type JMAPAccountInfo struct {
	Name                string                     `json:"name"`
	AccountCapabilities map[string]json.RawMessage `json:"accountCapabilities"`
}

// CoreCapabilities mirrors urn:ietf:params:jmap:core limits.
type CoreCapabilities struct {
	MaxSizeUpload         int64 `json:"maxSizeUpload"`
	MaxConcurrentUpload   int   `json:"maxConcurrentUpload"`
	MaxSizeRequest        int64 `json:"maxSizeRequest"`
	MaxConcurrentRequests int   `json:"maxConcurrentRequests"`
	MaxCallsInRequest     int   `json:"maxCallsInRequest"`
	MaxObjectsInGet       int   `json:"maxObjectsInGet"`
	MaxObjectsInSet       int   `json:"maxObjectsInSet"`
}

// MailCapabilities mirrors urn:ietf:params:jmap:mail limits.
type MailCapabilities struct {
	MaxSizeAttachmentsPerEmail int64 `json:"maxSizeAttachmentsPerEmail"`
}

// Session resolves the master-user session and asserts that the token is
// scoped to exactly the requested mailbox. The engine's public URLs are parsed
// but never used for data-plane calls.
func (c *Client) Session(ctx context.Context, address string) (*JMAPSession, error) {
	username, err := c.masterUsername(address)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/jmap/session", nil)
	if err != nil {
		return nil, fmt.Errorf("webmail: build session request: %w", err)
	}
	req.SetBasicAuth(username, c.pass)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: session transport: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: read session: %v", ErrUpstream, err)
	}
	if err := statusError(resp.StatusCode, body); err != nil {
		return nil, err
	}
	var raw struct {
		Username        string                     `json:"username"`
		APIURL          string                     `json:"apiUrl"`
		EventSourceURL  string                     `json:"eventSourceUrl"`
		State           string                     `json:"state"`
		Accounts        map[string]JMAPAccountInfo `json:"accounts"`
		PrimaryAccounts map[string]string          `json:"primaryAccounts"`
		Capabilities    map[string]json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("%w: decode session: %v", ErrUpstream, err)
	}
	if len(raw.Accounts) != 1 {
		// A master-user session is scoped to exactly one account. Anything
		// else would let the BFF read a second mailbox and must fail closed.
		return nil, fmt.Errorf("%w: session exposes %d accounts", ErrAccountInvalid, len(raw.Accounts))
	}
	accountID := raw.PrimaryAccounts[CapMail]
	if accountID == "" {
		for id := range raw.Accounts {
			accountID = id
		}
	}
	info, ok := raw.Accounts[accountID]
	if accountID == "" || !ok {
		return nil, fmt.Errorf("%w: session has no mail account", ErrAccountInvalid)
	}
	if info.Name != "" && !strings.EqualFold(info.Name, address) {
		return nil, fmt.Errorf("%w: session account does not match the resolved mailbox", ErrAccountInvalid)
	}
	if raw.Username != "" && !strings.EqualFold(raw.Username, address) {
		return nil, fmt.Errorf("%w: session username does not match the resolved mailbox", ErrAccountInvalid)
	}
	session := &JMAPSession{
		Username:        raw.Username,
		APIURL:          raw.APIURL,
		EventSourceURL:  raw.EventSourceURL,
		State:           raw.State,
		AccountID:       accountID,
		Accounts:        raw.Accounts,
		PrimaryAccounts: raw.PrimaryAccounts,
	}
	if coreRaw, ok := raw.Capabilities[CapCore]; ok {
		_ = json.Unmarshal(coreRaw, &session.Core)
	}
	if mailRaw, ok := info.AccountCapabilities[CapMail]; ok {
		_ = json.Unmarshal(mailRaw, &session.Mail)
	}
	return session, nil
}

// EventSource opens the master-user EventSource and invokes handle for every
// StateChange. The callback receives a flat type→state map (the account id is
// stripped; it is always the resolved account). The call blocks until the
// connection ends or ctx is cancelled.
func (c *Client) EventSource(ctx context.Context, address, accountID string, handle func(map[string]string) error) error {
	username, err := c.masterUsername(address)
	if err != nil {
		return err
	}
	endpoint := c.baseURL + "/jmap/eventsource/?types=Email,Mailbox,EmailSubmission&ping=30"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("webmail: build eventsource request: %w", err)
	}
	req.SetBasicAuth(username, c.pass)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-store")
	resp, err := c.stream.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: eventsource transport: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return statusError(resp.StatusCode, body)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 2<<20)
	var (
		eventName string
		dataLines []string
	)
	dispatch := func() error {
		data := strings.Join(dataLines, "\n")
		name := eventName
		eventName, dataLines = "", nil
		if data == "" {
			return nil
		}
		if name != "" && name != "state" && name != "message" {
			// ping and future event types carry no state.
			return nil
		}
		changed, err := flattenStateChange([]byte(data), accountID)
		if err != nil {
			return err
		}
		if len(changed) == 0 {
			return nil
		}
		return handle(changed)
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := dispatch(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue // comment/heartbeat
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			eventName = value
		case "data":
			dataLines = append(dataLines, value)
		case "id", "retry":
			// Not needed: the BFF forwards state, not upstream event ids.
		}
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: read eventsource: %v", ErrUpstream, err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("%w: eventsource closed", ErrUpstream)
}

func flattenStateChange(raw []byte, accountID string) (map[string]string, error) {
	var payload struct {
		Type    string                       `json:"@type"`
		Changed map[string]map[string]string `json:"changed"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode state change: %v", ErrUpstream, err)
	}
	if payload.Type != "" && payload.Type != "StateChange" {
		return nil, nil
	}
	out := map[string]string{}
	if states, ok := payload.Changed[accountID]; ok {
		for typ, state := range states {
			if state != "" {
				out[typ] = state
			}
		}
		return out, nil
	}
	// Defensive: merge every account if the engine ever emits a multi-account
	// state change (the master token should only see one).
	for _, states := range payload.Changed {
		for typ, state := range states {
			if state != "" {
				out[typ] = state
			}
		}
	}
	return out, nil
}

// Blob is an uploaded attachment descriptor.
type Blob struct {
	AccountID string `json:"accountId"`
	BlobID    string `json:"blobId"`
	Type      string `json:"type"`
	Size      int64  `json:"size"`
}

// Upload streams an attachment to POST /jmap/upload/{accountId}/.
func (c *Client) Upload(ctx context.Context, address, accountID, contentType, name string, body io.Reader, size int64) (*Blob, error) {
	username, err := c.masterUsername(address)
	if err != nil {
		return nil, err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if strings.ContainsAny(contentType, "\r\n\x00") {
		contentType = "application/octet-stream"
	}
	if _, _, err := mime.ParseMediaType(contentType); err != nil {
		contentType = "application/octet-stream"
	}
	endpoint := c.baseURL + "/jmap/upload/" + url.PathEscape(accountID) + "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("webmail: build upload request: %w", err)
	}
	req.SetBasicAuth(username, c.pass)
	req.Header.Set("Content-Type", contentType)
	if size > 0 {
		req.ContentLength = size
	}
	resp, err := c.upload.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: upload transport: %w", ErrUpstream, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, fmt.Errorf("%w: read upload response: %v", ErrUpstream, err)
	}
	if err := statusError(resp.StatusCode, raw); err != nil {
		return nil, err
	}
	var blob Blob
	if err := json.Unmarshal(raw, &blob); err != nil {
		return nil, fmt.Errorf("%w: decode upload response: %v", ErrUpstream, err)
	}
	if blob.BlobID == "" {
		return nil, fmt.Errorf("%w: upload returned no blob id", ErrUpstream)
	}
	if blob.AccountID == "" {
		blob.AccountID = accountID
	}
	if blob.Type == "" {
		blob.Type = contentType
	}
	if blob.Size == 0 && size > 0 {
		blob.Size = size
	}
	_ = name // the engine does not persist a filename on the blob itself
	return &blob, nil
}

// Download opens a blob download. The caller owns the response body.
func (c *Client) Download(ctx context.Context, address, accountID, blobID, name, accept string) (*http.Response, error) {
	username, err := c.masterUsername(address)
	if err != nil {
		return nil, err
	}
	if err := ValidateID("blobId", blobID); err != nil {
		return nil, err
	}
	if name == "" {
		name = "attachment"
	}
	name = sanitizeFilename(name)
	endpoint := c.baseURL + "/jmap/download/" + url.PathEscape(accountID) + "/" +
		url.PathEscape(blobID) + "/" + url.PathEscape(name)
	if accept != "" {
		endpoint += "?accept=" + url.QueryEscape(accept)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("webmail: build download request: %w", err)
	}
	req.SetBasicAuth(username, c.pass)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := c.stream.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: download transport: %v", ErrUpstream, err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("%w: blob not found", ErrNotFound)
		}
		return nil, statusError(resp.StatusCode, raw)
	}
	return resp, nil
}

// StripFilenameControls removes C0/C1 controls and the Unicode bidirectional
// overrides/isolates that can disguise an attachment's real extension
// (U+202E etc.). It is exported so the HTTP layer applies the same rule.
func StripFilenameControls(name string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) ||
			(r >= 0x200e && r <= 0x200f) ||
			(r >= 0x202a && r <= 0x202e) ||
			(r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, name)
}

func sanitizeFilename(name string) string {
	name = StripFilenameControls(name)
	name = strings.ReplaceAll(name, "\x00", "")
	name = strings.ReplaceAll(name, "\r", "")
	name = strings.ReplaceAll(name, "\n", "")
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "attachment"
	}
	runes := []rune(name)
	if len(runes) > 180 {
		name = string(runes[:180])
	}
	return name
}

// mapMethodError converts a JMAP method error to the package sentinels.
func mapMethodError(err error) error {
	var me *MethodError
	if !errors.As(err, &me) {
		return err
	}
	switch me.Type {
	case "notFound", "blobNotFound":
		return fmt.Errorf("%w: %s", ErrNotFound, me.Description)
	case "invalidArguments", "invalidProperties", "tooManyKeywords", "tooManyMailboxes":
		return fmt.Errorf("%w: %s", ErrInvalid, me.Description)
	case "forbidden", "accountNotFound", "accountReadOnly":
		return fmt.Errorf("%w: %s", ErrAuth, me.Description)
	case "overQuota", "tooLarge":
		return fmt.Errorf("%w: %s", ErrTooLarge, me.Description)
	case "rateLimit":
		return fmt.Errorf("%w: %s", ErrRateLimited, me.Description)
	case "cannotCalculateChanges":
		return ErrCannotCalculateChanges
	case "serverFail", "serverUnavailable", "serverPartialFail", "unknownMethod":
		return fmt.Errorf("%w: %s", ErrUpstream, me.Description)
	default:
		return fmt.Errorf("%w: %s", ErrUpstream, me.Type)
	}
}
