package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// StalwartEngine talks to the Stalwart v1 JMAP management API.
//
// The admin surface is JMAP at POST /jmap with Basic auth (admin@domain +
// secret). We use only the stable x:Domain/* and x:Account/* methods.
type StalwartEngine struct {
	baseURL string
	user    string
	pass    string
	client  *http.Client

	mu       sync.Mutex
	domainID string
}

// NewStalwartEngine builds the adapter from MAIL_* config.
func NewStalwartEngine(cfg Config) *StalwartEngine {
	base := strings.TrimRight(cfg.EngineURL, "/")
	if base == "" {
		base = "http://stalwart:8080"
	}
	return &StalwartEngine{
		baseURL: base,
		user:    cfg.AdminUser,
		pass:    cfg.AdminPassword,
		client:  &http.Client{Timeout: 15 * time.Second},
	}
}

type jmapRequest struct {
	Using       []string `json:"using"`
	MethodCalls [][3]any `json:"methodCalls"`
}

type jmapResponse struct {
	MethodResponses []json.RawMessage `json:"methodResponses"`
}

type setError struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Properties  []string `json:"properties,omitempty"`
}

func (e setError) String() string {
	s := e.Type + ": " + e.Description
	if len(e.Properties) > 0 {
		s += " [" + strings.Join(e.Properties, ", ") + "]"
	}
	return s
}

type setResult struct {
	Created map[string]struct {
		ID string `json:"id"`
	} `json:"created"`
	NotCreated   map[string]setError `json:"notCreated"`
	Updated      map[string]any      `json:"updated"`
	NotUpdated   map[string]setError `json:"notUpdated"`
	Destroyed    []string            `json:"destroyed"`
	NotDestroyed map[string]setError `json:"notDestroyed"`
}

func (e *StalwartEngine) call(ctx context.Context, method string, args any) (json.RawMessage, error) {
	reqBody := jmapRequest{
		Using:       []string{"urn:ietf:params:jmap:core", "urn:stalwart:jmap"},
		MethodCalls: [][3]any{{method, args, "c1"}},
	}
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("mail: encode jmap request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/jmap", bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("mail: build jmap request: %w", err)
	}
	req.SetBasicAuth(e.user, e.pass)
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mail: jmap transport: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("mail: read jmap response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mail: jmap %s: status %d: %s", method, resp.StatusCode, truncateError(string(body), 300))
	}

	var envelope jmapResponse
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("mail: decode jmap response: %w", err)
	}
	if len(envelope.MethodResponses) == 0 {
		return nil, fmt.Errorf("mail: jmap %s: empty methodResponses", method)
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(envelope.MethodResponses[0], &parts); err != nil || len(parts) < 2 {
		return nil, fmt.Errorf("mail: jmap %s: malformed methodResponse", method)
	}
	return parts[1], nil
}

// EnsureDomain returns the Stalwart domain id, creating the domain if needed.
func (e *StalwartEngine) EnsureDomain(ctx context.Context, domain string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.domainID != "" {
		return e.domainID, nil
	}

	args, err := e.call(ctx, "x:Domain/get", map[string]any{})
	if err != nil {
		return "", err
	}
	var got struct {
		List []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"list"`
	}
	if err := json.Unmarshal(args, &got); err != nil {
		return "", fmt.Errorf("mail: decode domains: %w", err)
	}
	for _, d := range got.List {
		if strings.EqualFold(d.Name, domain) {
			e.domainID = d.ID
			return d.ID, nil
		}
	}

	args, err = e.call(ctx, "x:Domain/set", map[string]any{
		"create": map[string]any{
			"new1": map[string]any{
				"name":        domain,
				"enable":      true,
				"description": "FDE2E Hive work mail",
			},
		},
	})
	if err != nil {
		return "", err
	}
	var result setResult
	if err := json.Unmarshal(args, &result); err != nil {
		return "", fmt.Errorf("mail: decode domain set: %w", err)
	}
	if created, ok := result.Created["new1"]; ok && created.ID != "" {
		e.domainID = created.ID
		return created.ID, nil
	}
	if setErr, ok := result.NotCreated["new1"]; ok {
		return "", fmt.Errorf("mail: create domain: %s: %s", setErr.Type, setErr.Description)
	}
	return "", fmt.Errorf("mail: create domain: empty response")
}

// CreateAccount creates a Stalwart account. If it already exists, it returns
// the existing account id (idempotent provisioning).
func (e *StalwartEngine) CreateAccount(ctx context.Context, domainID, localPart, password string, quotaBytes int64) (string, error) {
	args, err := e.call(ctx, "x:Account/set", map[string]any{
		"create": map[string]any{
			"new1": map[string]any{
				"@type":            "User",
				"name":             localPart,
				"domainId":         domainID,
				"credentials":      map[string]any{"0": map[string]any{"@type": "Password", "secret": password}},
				"roles":            map[string]any{"@type": "User"},
				"permissions":      map[string]any{"@type": "Inherit"},
				"quotas":           map[string]any{"maxDiskQuota": quotaBytes},
				"encryptionAtRest": map[string]any{"@type": "Disabled"},
			},
		},
	})
	if err != nil {
		return "", err
	}
	var result setResult
	if err := json.Unmarshal(args, &result); err != nil {
		return "", fmt.Errorf("mail: decode account set: %w", err)
	}
	if created, ok := result.Created["new1"]; ok && created.ID != "" {
		return created.ID, nil
	}
	if setErr, ok := result.NotCreated["new1"]; ok {
		// Provisioning is idempotent: an existing account is a success.
		if id, findErr := e.findAccount(ctx, domainID, localPart); findErr == nil && id != "" {
			return id, nil
		}
		return "", fmt.Errorf("mail: create account: %s: %s", setErr.Type, setErr.Description)
	}
	return "", fmt.Errorf("mail: create account: empty response")
}

func (e *StalwartEngine) findAccount(ctx context.Context, domainID, localPart string) (string, error) {
	args, err := e.call(ctx, "x:Account/get", map[string]any{})
	if err != nil {
		return "", err
	}
	var got struct {
		List []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			DomainID string `json:"domainId"`
		} `json:"list"`
	}
	if err := json.Unmarshal(args, &got); err != nil {
		return "", fmt.Errorf("mail: decode accounts: %w", err)
	}
	for _, a := range got.List {
		if a.Name == localPart && a.DomainID == domainID {
			return a.ID, nil
		}
	}
	return "", ErrNotFound
}

// FindAccountID is the exported lookup used by retries.
func (e *StalwartEngine) FindAccountID(ctx context.Context, domainID, localPart string) (string, error) {
	return e.findAccount(ctx, domainID, localPart)
}

// UpdateAccount updates the disk quota.
func (e *StalwartEngine) UpdateAccount(ctx context.Context, accountID string, quotaBytes int64) error {
	return e.update(ctx, accountID, map[string]any{
		"quotas": map[string]any{"maxDiskQuota": quotaBytes},
	})
}

// SetAccountPassword replaces the account password.
func (e *StalwartEngine) SetAccountPassword(ctx context.Context, accountID, password string) error {
	return e.update(ctx, accountID, map[string]any{
		"credentials": map[string]any{"0": map[string]any{"@type": "Password", "secret": password}},
	})
}

// SetAccountDisabled blocks or restores an account without deleting its mail.
// Stalwart v1 has no enabled flag; the documented reversible lock is Merge
// permissions with disabledPermissions (a disabled permission beats roles).
func (e *StalwartEngine) SetAccountDisabled(ctx context.Context, accountID string, disabled bool) error {
	permissions := map[string]any{"@type": "Inherit"}
	if disabled {
		permissions = map[string]any{
			"@type": "Merge",
			"disabledPermissions": map[string]any{
				"authenticate":          true,
				"authenticateWithAlias": true,
				"imapSelect":            true,
				"emailSend":             true,
				"emailReceive":          true,
			},
		}
	}
	return e.update(ctx, accountID, map[string]any{"permissions": permissions})
}

// SetAccountAliases replaces the account's aliases (receive-only addresses).
func (e *StalwartEngine) SetAccountAliases(ctx context.Context, accountID, domainID string, aliases []string) error {
	// The alias list is a JMAP map keyed by stable index strings.
	items := make(map[string]any, len(aliases))
	for i, local := range aliases {
		items[strconv.Itoa(i)] = map[string]any{"name": local, "domainId": domainID}
	}
	return e.update(ctx, accountID, map[string]any{"aliases": items})
}

func (e *StalwartEngine) update(ctx context.Context, accountID string, patch map[string]any) error {
	args, err := e.call(ctx, "x:Account/set", map[string]any{
		"update": map[string]any{accountID: patch},
	})
	if err != nil {
		return err
	}
	var result setResult
	if err := json.Unmarshal(args, &result); err != nil {
		return fmt.Errorf("mail: decode account update: %w", err)
	}
	if setErr, ok := result.NotUpdated[accountID]; ok {
		return fmt.Errorf("mail: update account: %s: %s", setErr.Type, setErr.Description)
	}
	return nil
}

// GetAccountUsage returns the engine-reported used disk quota in bytes.
func (e *StalwartEngine) GetAccountUsage(ctx context.Context, accountID string) (int64, error) {
	args, err := e.call(ctx, "x:Account/get", map[string]any{"ids": []string{accountID}})
	if err != nil {
		return 0, err
	}
	var got struct {
		List []struct {
			ID            string `json:"id"`
			UsedDiskQuota int64  `json:"usedDiskQuota"`
		} `json:"list"`
	}
	if err := json.Unmarshal(args, &got); err != nil {
		return 0, fmt.Errorf("mail: decode account usage: %w", err)
	}
	for _, a := range got.List {
		if a.ID == accountID {
			return a.UsedDiskQuota, nil
		}
	}
	return 0, ErrNotFound
}

// DeleteAccount destroys the Stalwart account and its mail data.
func (e *StalwartEngine) DeleteAccount(ctx context.Context, accountID string) error {
	args, err := e.call(ctx, "x:Account/set", map[string]any{
		"destroy": []string{accountID},
	})
	if err != nil {
		return err
	}
	var result setResult
	if err := json.Unmarshal(args, &result); err != nil {
		return fmt.Errorf("mail: decode account destroy: %w", err)
	}
	if setErr, ok := result.NotDestroyed[accountID]; ok {
		// Deletion is idempotent: a missing account already satisfies destroy.
		if setErr.Type == "notFound" {
			return nil
		}
		return fmt.Errorf("mail: destroy account: %s: %s", setErr.Type, setErr.Description)
	}
	return nil
}

// Health probes the Stalwart readiness endpoint.
func (e *StalwartEngine) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.baseURL+"/healthz/ready", nil)
	if err != nil {
		return err
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return fmt.Errorf("mail: engine health: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("mail: engine health: status %d", resp.StatusCode)
	}
	return nil
}
