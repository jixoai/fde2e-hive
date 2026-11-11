package apps

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Skills is the client for the Skills catalogue. The public origin serves
// anonymous catalogue reads plus Basic-authenticated file/download endpoints;
// the admin origin serves governance reads behind a short-lived bearer session.
type Skills struct {
	publicURL string
	adminURL  string
	bffUser   string
	bffPass   string
	adminUser string
	adminPass string
	client    *Client

	adminMu     sync.Mutex
	adminToken  string
	adminExpiry time.Time
}

// skillNamePattern mirrors packages/schema/src/skill-package.ts:
// lowercase category tree (>=2 segments), no segment may be exactly "files".
var skillNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*(/[a-z0-9][a-z0-9._-]*)+$`)

// ValidateSkillName rejects names that could escape the upstream path or that
// the upstream schema would never produce.
func ValidateSkillName(name string) error {
	if len(name) < 3 || len(name) > 256 {
		return fmt.Errorf("技能名长度必须在 3-256 之间")
	}
	if !skillNamePattern.MatchString(name) {
		return fmt.Errorf("技能名必须是类别树形式（如 a/b/c，小写）")
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == "files" {
			return fmt.Errorf("技能名的任何一段不得为 files")
		}
	}
	return nil
}

// NewSkills builds the Skills client. Empty origins make the corresponding
// calls fail closed.
func NewSkills(cfg SkillsConfig) *Skills {
	return &Skills{
		publicURL: strings.TrimSuffix(cfg.PublicURL, "/"),
		adminURL:  strings.TrimSuffix(cfg.AdminURL, "/"),
		bffUser:   cfg.BFFUser,
		bffPass:   cfg.BFFPass,
		adminUser: cfg.AdminUser,
		adminPass: cfg.AdminPass,
		client:    NewClient(),
	}
}

// SkillCard is the public/admin card projection (state, not status).
type SkillCard struct {
	Name          string              `json:"name"`
	Version       string              `json:"version"`
	Description   string              `json:"description"`
	DeliveryClass string              `json:"delivery_class"`
	Tags          map[string][]string `json:"tags"`
	License       string              `json:"license"`
	Lineage       map[string]any      `json:"lineage"`
	ContentHash   string              `json:"content_hash"`
	Exec          map[string]any      `json:"exec"`
	State         string              `json:"state"`
	UpdatedAt     string              `json:"updated_at"`

	// Admin-only fields (empty on the public surface).
	CreatedAt    string         `json:"created_at"`
	Metadata     map[string]any `json:"metadata"`
	RevokedAt    *string        `json:"revoked_at"`
	RevokeReason *string        `json:"revoke_reason"`
	ScanFindings []any          `json:"scan_findings"`
	Files        []string       `json:"files"`
}

// SkillContent is the SKILL.md payload.
type SkillContent struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Content     string `json:"content"`
	ContentHash string `json:"content_hash"`
}

// FileEntry is one node of the skill file tree.
type FileEntry struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Size int    `json:"size"`
}

// LedgerEvent is one append-only skills ledger fact. There is no actor column
// upstream (peer_key is a hash), so the BFF reports `system`; Hive audit is the
// only place a human operator is attributed.
type LedgerEvent struct {
	ID          int64          `json:"id"`
	TS          string         `json:"ts"`
	EventType   string         `json:"event_type"`
	SkillID     *string        `json:"skill_id"`
	Domain      *string        `json:"domain"`
	ContentHash *string        `json:"content_hash"`
	PeerKey     *string        `json:"peer_key"`
	Source      *string        `json:"source"`
	Count       *int           `json:"count"`
	Detail      map[string]any `json:"detail"`
}

// FeedbackItem is one governance feedback inbox row.
type FeedbackItem struct {
	ID        int64   `json:"id"`
	Status    string  `json:"status"`
	Kind      *string `json:"kind"`
	Message   string  `json:"message"`
	Contact   *string `json:"contact"`
	SkillName *string `json:"skill_name"`
	CreatedAt string  `json:"created_at"`
}

// MissItem is one aggregated miss-signal domain.
type MissItem struct {
	Domain string `json:"domain"`
	Count  int64  `json:"count"`
	LastAt string `json:"last_at"`
}

// Peer is one read-only peer-network entry.
type Peer struct {
	PeerKey          string  `json:"peer_key"`
	PolicyConfigured bool    `json:"policy_configured"`
	LastSeenAt       *string `json:"last_seen_at"`
}

// NodeInfo is the public node identity (public key + fingerprint, no secrets).
type NodeInfo struct {
	OK             bool   `json:"ok"`
	Service        string `json:"service"`
	OriginPeer     string `json:"origin_peer"`
	PublicKey      string `json:"public_key"`
	KeyFingerprint string `json:"key_fingerprint"`
	Algorithm      string `json:"algorithm"`
	TS             string `json:"ts"`
}

// CatalogPage is the upstream catalogue envelope.
type CatalogPage struct {
	Items    []SkillCard `json:"items"`
	Total    int         `json:"total"`
	Page     int         `json:"page"`
	PageSize int         `json:"page_size"`
}

func (s *Skills) publicHeaders() http.Header {
	return http.Header{"Accept": []string{"application/json"}}
}

func (s *Skills) bffHeaders() http.Header {
	h := s.publicHeaders()
	if s.bffUser != "" || s.bffPass != "" {
		h.Set("Authorization", basicAuth(s.bffUser, s.bffPass))
	}
	return h
}

func basicAuth(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

func joinURL(base, path string) string { return base + path }

// skillPath builds `/api/skills/<name><suffix>` for a validated name. Each
// segment is escaped individually so the slashes stay path separators while
// anything else cannot alter the URL structure.
func skillPath(name, suffix string) (string, error) {
	if err := ValidateSkillName(name); err != nil {
		return "", err
	}
	segments := strings.Split(name, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return "/api/skills/" + strings.Join(segments, "/") + suffix, nil
}

// Catalog calls GET /api/skills. `tag` is forwarded as the upstream `domain`
// filter: the upstream applies tags_json LIKE for that parameter, so it acts as
// a generic exact-tag filter (the only tag filter the upstream exposes).
func (s *Skills) Catalog(ctx context.Context, q, tag string, page, pageSize int) (CatalogPage, *Error) {
	if s.publicURL == "" {
		return CatalogPage{}, &Error{Kind: KindUnavailable, Summary: "Skills 未配置", Op: "GET /api/skills"}
	}
	query := url.Values{}
	if q != "" {
		query.Set("q", q)
	}
	if tag != "" {
		query.Set("domain", tag)
	}
	query.Set("page", fmt.Sprintf("%d", page))
	query.Set("page_size", fmt.Sprintf("%d", pageSize))

	var out CatalogPage
	callCtx, cancel := context.WithTimeout(ctx, headerTimeout)
	defer cancel()
	target := joinURL(s.publicURL, "/api/skills") + "?" + query.Encode()
	if err := s.client.DoJSON(callCtx, http.MethodGet, target, s.publicHeaders(), nil, &out); err != nil {
		return CatalogPage{}, err
	}
	return out, nil
}

// Skill fetches the public card of one skill.
func (s *Skills) Skill(ctx context.Context, name string) (SkillCard, *Error) {
	if s.publicURL == "" {
		return SkillCard{}, &Error{Kind: KindUnavailable, Summary: "Skills 未配置", Op: "GET /api/skills"}
	}
	path, err := skillPath(name, "")
	if err != nil {
		return SkillCard{}, &Error{Kind: KindBadRequest, Summary: err.Error(), Op: "GET /api/skills"}
	}
	var out SkillCard
	callCtx, cancel := context.WithTimeout(ctx, headerTimeout)
	defer cancel()
	if err := s.client.DoJSON(callCtx, http.MethodGet, joinURL(s.publicURL, path), s.publicHeaders(), nil, &out); err != nil {
		return SkillCard{}, err
	}
	return out, nil
}

// Content fetches the SKILL.md body.
func (s *Skills) Content(ctx context.Context, name string) (SkillContent, *Error) {
	if s.publicURL == "" {
		return SkillContent{}, &Error{Kind: KindUnavailable, Summary: "Skills 未配置", Op: "GET /api/skills"}
	}
	path, err := skillPath(name, "/content")
	if err != nil {
		return SkillContent{}, &Error{Kind: KindBadRequest, Summary: err.Error(), Op: "GET /api/skills"}
	}
	var out SkillContent
	callCtx, cancel := context.WithTimeout(ctx, headerTimeout)
	defer cancel()
	if err := s.client.DoJSON(callCtx, http.MethodGet, joinURL(s.publicURL, path), s.publicHeaders(), nil, &out); err != nil {
		return SkillContent{}, err
	}
	return out, nil
}

// Files fetches the file tree (requires the dedicated BFF key).
func (s *Skills) Files(ctx context.Context, name string) ([]FileEntry, *Error) {
	if s.publicURL == "" {
		return nil, &Error{Kind: KindUnavailable, Summary: "Skills 未配置", Op: "GET /api/skills"}
	}
	path, err := skillPath(name, "/files")
	if err != nil {
		return nil, &Error{Kind: KindBadRequest, Summary: err.Error(), Op: "GET /api/skills"}
	}
	var out struct {
		Entries []FileEntry `json:"entries"`
	}
	callCtx, cancel := context.WithTimeout(ctx, headerTimeout)
	defer cancel()
	if err := s.client.DoJSON(callCtx, http.MethodGet, joinURL(s.publicURL, path), s.bffHeaders(), nil, &out); err != nil {
		return nil, err
	}
	return out.Entries, nil
}

// OpenDownload starts the streaming tar.gz download. The caller must close the
// returned body; closing also releases the upstream request context and its
// 2-minute ceiling. A nil *http.Response means the upstream refused the request.
func (s *Skills) OpenDownload(ctx context.Context, name string) (*http.Response, *Error) {
	if s.publicURL == "" {
		return nil, &Error{Kind: KindUnavailable, Summary: "Skills 未配置", Op: "GET /api/skills"}
	}
	path, err := skillPath(name, "/download")
	if err != nil {
		return nil, &Error{Kind: KindBadRequest, Summary: err.Error(), Op: "GET /api/skills"}
	}
	streamCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	resp, upstreamErr := s.client.Do(streamCtx, http.MethodGet, joinURL(s.publicURL, path), s.bffHeaders(), nil)
	if upstreamErr != nil {
		cancel()
		return nil, upstreamErr
	}
	resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// cancelBody releases the download context when the client closes the stream.
type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// NodeInfo reads the public node identity.
func (s *Skills) NodeInfo(ctx context.Context) (NodeInfo, *Error) {
	if s.publicURL == "" {
		return NodeInfo{}, &Error{Kind: KindUnavailable, Summary: "Skills 未配置", Op: "GET /api/node-info"}
	}
	var out NodeInfo
	callCtx, cancel := context.WithTimeout(ctx, headerTimeout)
	defer cancel()
	if err := s.client.DoJSON(callCtx, http.MethodGet, joinURL(s.publicURL, "/api/node-info"), s.publicHeaders(), nil, &out); err != nil {
		return NodeInfo{}, err
	}
	return out, nil
}

// AdminSkills lists skills in a given lifecycle state.
func (s *Skills) AdminSkills(ctx context.Context, state string) ([]SkillCard, *Error) {
	query := url.Values{}
	if state != "" {
		query.Set("state", state)
	}
	var out struct {
		Items []SkillCard `json:"items"`
	}
	if err := s.adminDoJSON(ctx, http.MethodGet, "/admin/api/skills", query, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// AdminLedger lists ledger events.
func (s *Skills) AdminLedger(ctx context.Context, eventType, since string, page, pageSize int) ([]LedgerEvent, int, *Error) {
	query := url.Values{}
	if eventType != "" {
		query.Set("type", eventType)
	}
	if since != "" {
		query.Set("since", since)
	}
	query.Set("page", fmt.Sprintf("%d", page))
	query.Set("page_size", fmt.Sprintf("%d", pageSize))

	var out struct {
		Items []LedgerEvent `json:"items"`
		Total int           `json:"total"`
	}
	if err := s.adminDoJSON(ctx, http.MethodGet, "/admin/api/ledger", query, nil, &out); err != nil {
		return nil, 0, err
	}
	return out.Items, out.Total, nil
}

// AdminMiss returns the miss-signal leaderboard.
func (s *Skills) AdminMiss(ctx context.Context, windowDays, top int) ([]MissItem, *Error) {
	query := url.Values{}
	query.Set("window", fmt.Sprintf("%d", windowDays))
	query.Set("top", fmt.Sprintf("%d", top))
	var out struct {
		WindowDays int        `json:"window_days"`
		Items      []MissItem `json:"items"`
	}
	if err := s.adminDoJSON(ctx, http.MethodGet, "/admin/api/ledger/miss", query, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// AdminFeedback returns the feedback inbox.
func (s *Skills) AdminFeedback(ctx context.Context) ([]FeedbackItem, *Error) {
	var out struct {
		Items []FeedbackItem `json:"items"`
	}
	if err := s.adminDoJSON(ctx, http.MethodGet, "/admin/api/feedback", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// AdminPeers returns the read-only peer list.
func (s *Skills) AdminPeers(ctx context.Context) ([]Peer, *Error) {
	var out struct {
		Items []Peer `json:"items"`
	}
	if err := s.adminDoJSON(ctx, http.MethodGet, "/admin/api/peers", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// adminDoJSON performs an admin-origin request with lazy login and one
// re-login on a 401 (the upstream session table is in-process memory and dies
// on restart). A 403 is a real capability problem and is not retried.
func (s *Skills) adminDoJSON(ctx context.Context, method, path string, query url.Values, body []byte, out any) *Error {
	if s.adminURL == "" {
		return &Error{Kind: KindUnavailable, Summary: "Skills 治理面未配置", Op: method + " " + path}
	}
	target := joinURL(s.adminURL, path)
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	for attempt := 0; attempt < 2; attempt++ {
		token, err := s.ensureAdminToken(ctx)
		if err != nil {
			return err
		}
		header := http.Header{"Accept": []string{"application/json"}, "Authorization": []string{"Bearer " + token}}
		callCtx, cancel := context.WithTimeout(ctx, headerTimeout)
		callErr := s.client.DoJSON(callCtx, method, target, header, body, out)
		cancel()
		if callErr == nil {
			return nil
		}
		if attempt == 0 && callErr.Kind == KindDenied && callErr.StatusCode == http.StatusUnauthorized {
			s.invalidateAdminToken()
			continue
		}
		return callErr
	}
	return &Error{Kind: KindDenied, Summary: "Skills 管理会话失效", Op: method + " " + path}
}

func (s *Skills) invalidateAdminToken() {
	s.adminMu.Lock()
	defer s.adminMu.Unlock()
	s.adminToken = ""
	s.adminExpiry = time.Time{}
}

// ensureAdminToken returns a cached bearer token, logging in when absent or
// about to expire (60s safety margin).
func (s *Skills) ensureAdminToken(ctx context.Context) (string, *Error) {
	s.adminMu.Lock()
	defer s.adminMu.Unlock()
	if s.adminToken != "" && time.Until(s.adminExpiry) > time.Minute {
		return s.adminToken, nil
	}
	if s.adminUser == "" || s.adminPass == "" {
		return "", &Error{Kind: KindUnavailable, Summary: "Skills 管理凭据缺失", Op: "POST /admin/api/session"}
	}

	payload, err := json.Marshal(map[string]string{"user": s.adminUser, "pass": s.adminPass})
	if err != nil {
		return "", &Error{Kind: KindUnavailable, Summary: "登录请求编码失败", Op: "POST /admin/api/session"}
	}
	callCtx, cancel := context.WithTimeout(ctx, headerTimeout)
	defer cancel()

	var out struct {
		Token     string  `json:"token"`
		ExpiresAt string  `json:"expires_at"`
		TTLHours  float64 `json:"ttl_hours"`
	}
	header := http.Header{"Accept": []string{"application/json"}}
	if callErr := s.client.DoJSON(callCtx, http.MethodPost, joinURL(s.adminURL, "/admin/api/session"), header, payload, &out); callErr != nil {
		return "", callErr
	}
	if out.Token == "" {
		return "", &Error{Kind: KindUnavailable, Summary: "Skills 登录响应缺少 token", Op: "POST /admin/api/session"}
	}
	expiry := time.Now().Add(11 * time.Hour)
	if parsed, err := time.Parse(time.RFC3339, out.ExpiresAt); err == nil {
		expiry = parsed
	} else if out.TTLHours > 0 {
		expiry = time.Now().Add(time.Duration(out.TTLHours * float64(time.Hour)))
	}
	s.adminToken = out.Token
	s.adminExpiry = expiry
	return out.Token, nil
}
