package magpie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// AdminKey is the caller-key record Magpie's web API returns from
// GET /api/caller-keys and POST /api/caller-keys/{action}. Secret is only
// populated on the POST response for add-key / copy-key / rotate-key and is
// never present on GET.
type AdminKey struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	Masked         string        `json:"masked"`
	Off            bool          `json:"off"`
	Group          string        `json:"group"`
	MaxConcurrency int           `json:"maxConcurrency"`
	NoQueue        bool          `json:"noQueue"`
	Limit          *AdminLimit   `json:"limit"`
	MoreLimits     []AdminLimit  `json:"moreLimits"`
	Used           *AdminStatus  `json:"used"`
	UsedAll        []AdminStatus `json:"usedAll"`
	Secret         string        `json:"secret"`
}

// AdminLimit mirrors the subset of Magpie access.Limit Hive manages (a total
// cost cap that only a manual reset starts over).
type AdminLimit struct {
	Period string  `json:"period"`
	Cost   float64 `json:"cost"`
	Tokens int64   `json:"tokens"`
	Since  string  `json:"since"`
	Reset  string  `json:"reset"`
}

// AdminStatus mirrors budget.Status used fields (what a key has spent against
// its first limit).
type AdminStatus struct {
	Period    string  `json:"period"`
	Cost      float64 `json:"cost"`
	CostLimit float64 `json:"costLimit"`
	CostLeft  float64 `json:"costLeft"`
	Spent     bool    `json:"spent"`
}

type adminKeysEnvelope struct {
	Keys   []AdminKey `json:"keys"`
	Secret string     `json:"secret"`
}

// CallerKeys lists every gateway key (id/name/masked/group/limits/concurrency)
// through the authenticated Magpie web API. Secrets are never returned.
func (c *Client) CallerKeys(ctx context.Context) ([]AdminKey, error) {
	if c == nil || c.webKey == "" {
		return nil, ErrNotConfigured
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var env adminKeysEnvelope
	if err := c.getJSON(ctx, "/api/caller-keys", nil, &env); err != nil {
		return nil, err
	}
	return env.Keys, nil
}

type changeBody struct {
	Key            string `json:"key,omitempty"`
	Name           string `json:"name,omitempty"`
	Limit          *Limit `json:"limit,omitempty"`
	Group          string `json:"group,omitempty"`
	MaxConcurrency *int   `json:"maxConcurrency,omitempty"`
	NoQueue        *bool  `json:"noQueue,omitempty"`
}

// Limit is the wire subset of Magpie's access.Limit. A zero cost cap is "no
// limit" in Magpie, so SetTotalCostLimit never sends cost 0 (use
// SetUnlimited); Hive refuses a $0 grant.
type Limit struct {
	Period string  `json:"period"`
	Cost   float64 `json:"cost,omitempty"`
	Tokens int64   `json:"tokens,omitempty"`
}

// postChange calls POST /api/caller-keys/{action} with the authenticated web
// cookie and returns the updated key list plus any one-time secret Magpie
// returns. Caller holds c.mu.
func (c *Client) postChange(ctx context.Context, action string, body any) ([]AdminKey, string, error) {
	if c == nil || c.webKey == "" {
		return nil, "", ErrNotConfigured
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, "", fmt.Errorf("%w: encode change", ErrUpstream)
	}
	endpoint := c.baseURL + "/api/caller-keys/" + url.PathEscape(action)
	for attempt := 0; attempt < 2; attempt++ {
		if err := c.loginLocked(ctx); err != nil {
			return nil, "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, "", fmt.Errorf("%w: build change request", ErrUpstream)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, "", fmt.Errorf("%w: change request failed", ErrUpstream)
		}
		bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, maxUsageBody))
		resp.Body.Close()
		if readErr != nil {
			return nil, "", fmt.Errorf("%w: read change body", ErrUpstream)
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			c.loggedIn = false
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, "", ErrUnauthorized
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			var refusal struct {
				Error string `json:"error"`
			}
			if json.Unmarshal(bodyBytes, &refusal) == nil && strings.TrimSpace(refusal.Error) != "" {
				return nil, "", fmt.Errorf("%w: %s", ErrUpstream, sanitizeUpstreamError(refusal.Error))
			}
			return nil, "", fmt.Errorf("%w: change status %d", ErrUpstream, resp.StatusCode)
		}
		var env adminKeysEnvelope
		if err := json.Unmarshal(bodyBytes, &env); err != nil {
			return nil, "", fmt.Errorf("%w: decode change response", ErrUpstream)
		}
		return env.Keys, env.Secret, nil
	}
	return nil, "", ErrUnauthorized
}

// sanitizeUpstreamError keeps a refusal readable without echoing unbounded or
// control-character content back to clients.
func sanitizeUpstreamError(raw string) string {
	raw = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(raw))
	if len(raw) > 200 {
		raw = raw[:200] + "…"
	}
	return raw
}

// AddCallerKey creates a key. It returns the created key's id and one-time
// secret; callers must persist the secret sealed and never log it.
func (c *Client) AddCallerKey(ctx context.Context, name string) (AdminKey, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keys, secret, err := c.postChange(ctx, "add-key", changeBody{Name: name})
	if err != nil {
		return AdminKey{}, "", err
	}
	if secret == "" {
		return AdminKey{}, "", fmt.Errorf("%w: add-key returned no secret", ErrUpstream)
	}
	// Magpie returns the full key list without the created key's id; its masked
	// spelling is derived from the secret, so matching the mask identifies the
	// new row even when another key shares the name.
	for _, key := range keys {
		if key.ID != "" && matchesMask(key.Masked, secret) {
			return key, secret, nil
		}
	}
	for _, key := range keys {
		if key.ID != "" && key.Name == name {
			return key, secret, nil
		}
	}
	return AdminKey{}, "", fmt.Errorf("%w: added key missing from response", ErrUpstream)
}

// CopyCallerKey returns the plaintext secret for an existing key, for example
// to restore a missing local binding.
func (c *Client) CopyCallerKey(ctx context.Context, keyID string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, secret, err := c.postChange(ctx, "copy-key", changeBody{Key: keyID})
	if err != nil {
		return "", err
	}
	if secret == "" {
		return "", fmt.Errorf("%w: copy-key returned no secret", ErrUpstream)
	}
	return secret, nil
}

// SetConcurrency updates one key's maxConcurrency via concurrency-key.
func (c *Client) SetConcurrency(ctx context.Context, keyID string, max int) error {
	if max < 0 || max > 1000 {
		return fmt.Errorf("%w: concurrency out of range", ErrUpstream)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _, err := c.postChange(ctx, "concurrency-key", changeBody{Key: keyID, MaxConcurrency: &max})
	return err
}

// SetTotalCostLimit sets a total-period cost cap on one key (the Hive balance
// top-up is changing this cap). The cap must be > 0: Magpie's cost 0 clears a
// limit rather than blocking the key.
func (c *Client) SetTotalCostLimit(ctx context.Context, keyID string, cost float64) error {
	if cost <= 0 {
		return fmt.Errorf("%w: total cost cap must be positive", ErrUpstream)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _, err := c.postChange(ctx, "limit-key", changeBody{
		Key:   keyID,
		Limit: &Limit{Period: "total", Cost: cost},
	})
	return err
}

// ClearLimit removes all limits from one key (limit-key with a null limit).
func (c *Client) ClearLimit(ctx context.Context, keyID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _, err := c.postChange(ctx, "limit-key", map[string]any{"key": keyID, "limit": nil})
	return err
}

// SetGroup assigns (or clears) the Magpie key group. Hive does not rely on
// Magpie group sharing for limits; it is exported for completeness.
func (c *Client) SetGroup(ctx context.Context, keyID, group string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _, err := c.postChange(ctx, "group-key", changeBody{Key: keyID, Group: group})
	return err
}

// RemoveCallerKey deletes a key from the Magpie gateway.
func (c *Client) RemoveCallerKey(ctx context.Context, keyID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _, err := c.postChange(ctx, "remove-key", changeBody{Key: keyID})
	return err
}

// SetKeyOff toggles off-key / on-key.
func (c *Client) SetKeyOff(ctx context.Context, keyID string, off bool) error {
	action := "on-key"
	if off {
		action = "off-key"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _, err := c.postChange(ctx, action, changeBody{Key: keyID})
	return err
}
