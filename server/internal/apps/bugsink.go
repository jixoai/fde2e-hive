package apps

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Bugsink is a minimal client for the canonical Bugsink API
// (`${BUGSINK_URL}/api/canonical/0`, bearer service token).
//
// Only the endpoints proven by the 2026-11-11 investigation are implemented:
// projects, issues, events, issue-history and the controlled write surface
// (comments + triage actions). Sentry-compatible endpoints and project/team
// management are deliberately out of scope.
type Bugsink struct {
	base   string
	token  string
	client *Client
}

// NewBugsink builds the client. Callers must check Config.BugsinkState first;
// an empty base makes every call fail closed with KindUnavailable rather than
// hitting an unintended host.
func NewBugsink(cfg BugsinkConfig) *Bugsink {
	return &Bugsink{
		base:   strings.TrimSuffix(cfg.URL, "/") + "/api/canonical/0",
		token:  cfg.Token,
		client: NewClient(),
	}
}

func (b *Bugsink) headers() http.Header {
	h := http.Header{}
	if b.token != "" {
		h.Set("Authorization", "Bearer "+b.token)
	}
	h.Set("Accept", "application/json")
	return h
}

func (b *Bugsink) get(ctx context.Context, path string, query url.Values, out any) *Error {
	if b.base == "" {
		return &Error{Kind: KindUnavailable, Summary: "Bugsink 未配置", Op: "GET " + path}
	}
	target := b.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	callCtx, cancel := context.WithTimeout(ctx, headerTimeout)
	defer cancel()
	return b.client.DoJSON(callCtx, http.MethodGet, target, b.headers(), nil, out)
}

func (b *Bugsink) post(ctx context.Context, path string, body any, out any) *Error {
	if b.base == "" {
		return &Error{Kind: KindUnavailable, Summary: "Bugsink 未配置", Op: "POST " + path}
	}
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return &Error{Kind: KindBadRequest, Summary: "请求体编码失败", Op: "POST " + path}
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, headerTimeout)
	defer cancel()
	return b.client.DoJSON(callCtx, http.MethodPost, b.base+path, b.headers(), payload, out)
}

// Page is the DRF cursor page envelope used by every Bugsink list endpoint.
type Page[T any] struct {
	Next     *string `json:"next"`
	Previous *string `json:"previous"`
	Results  []T     `json:"results"`
}

// CursorFromNext extracts the opaque `cursor` query value from a `next` URL.
// Bugsink clients must follow the returned URL rather than build cursors, so
// the BFF keeps only the token and re-homes it onto its own stable path.
func CursorFromNext(next string) string {
	if next == "" {
		return ""
	}
	parsed, err := url.Parse(next)
	if err != nil {
		return ""
	}
	return parsed.Query().Get("cursor")
}

// Project is the subset of a Bugsink project the BFF exposes. DSN is only
// returned by the admin setup route; it is intentionally present in the raw
// type but stripped by the list DTO.
type Project struct {
	ID                 int    `json:"id"`
	Slug               string `json:"slug"`
	Name               string `json:"name"`
	Visibility         string `json:"visibility"`
	DigestedEventCount int    `json:"digested_event_count"`
	StoredEventCount   int    `json:"stored_event_count"`
	DSN                string `json:"dsn"`
}

// Issue is the Bugsink issue projection (there is no `title` field).
type Issue struct {
	ID                        string   `json:"id"`
	FriendlyID                string   `json:"friendly_id"`
	Project                   int      `json:"project"`
	DigestOrder               int      `json:"digest_order"`
	FirstSeen                 string   `json:"first_seen"`
	LastSeen                  string   `json:"last_seen"`
	DigestedEventCount        int      `json:"digested_event_count"`
	StoredEventCount          int      `json:"stored_event_count"`
	CalculatedType            string   `json:"calculated_type"`
	CalculatedValue           string   `json:"calculated_value"`
	Transaction               string   `json:"transaction"`
	IsResolved                bool     `json:"is_resolved"`
	IsResolvedUnconditionally bool     `json:"is_resolved_unconditionally"`
	IsResolvedByNextRelease   bool     `json:"is_resolved_by_next_release"`
	IsMuted                   bool     `json:"is_muted"`
	UnmuteAfter               *string  `json:"unmute_after"`
	FixedAt                   []string `json:"fixed_at"`
	EventsAt                  []string `json:"events_at"`
}

// EventListItem is one row of `/events/?issue=`; the list omits the heavy
// Sentry `data` payload by design.
type EventListItem struct {
	ID          string `json:"id"`
	EventID     string `json:"event_id"`
	Issue       string `json:"issue"`
	Project     int    `json:"project"`
	Grouping    int    `json:"grouping"`
	Timestamp   string `json:"timestamp"`
	IngestedAt  string `json:"ingested_at"`
	DigestedAt  string `json:"digested_at"`
	DigestOrder int    `json:"digest_order"`
}

// Event is the full event detail, including the raw Sentry document and the
// server-rendered Markdown stacktrace.
type Event struct {
	ID           string         `json:"id"`
	EventID      string         `json:"event_id"`
	Issue        string         `json:"issue"`
	Project      int            `json:"project"`
	Grouping     int            `json:"grouping"`
	Timestamp    string         `json:"timestamp"`
	IngestedAt   string         `json:"ingested_at"`
	DigestedAt   string         `json:"digested_at"`
	DigestOrder  int            `json:"digest_order"`
	Data         map[string]any `json:"data"`
	StacktraceMD string         `json:"stacktrace_md"`
}

// TurningPoint is one issue-history entry (state change or manual comment).
type TurningPoint struct {
	ID              int            `json:"id"`
	Issue           string         `json:"issue"`
	Project         int            `json:"project"`
	TriggeringEvent *string        `json:"triggering_event"`
	User            *string        `json:"user"`
	UserDisplayName *string        `json:"user_display_name"`
	Timestamp       string         `json:"timestamp"`
	Kind            string         `json:"kind"`
	Comment         string         `json:"comment"`
	Metadata        map[string]any `json:"metadata"`
}

// Tag is one aggregated tag value with its event count.
type Tag struct {
	ID    int    `json:"id"`
	Key   string `json:"key"`
	Value string `json:"value"`
	Count int    `json:"count"`
}

// IssueQuery is the validated filter set forwarded to `/issues/`.
type IssueQuery struct {
	Project int
	State   string
	Sort    string
	Order   string
	Q       string
	Cursor  string
}

// ListProjects returns every project (Bugsink cursor-paginated, bounded).
func (b *Bugsink) ListProjects(ctx context.Context) ([]Project, *Error) {
	const maxPages = 10
	projects := make([]Project, 0, 8)
	cursor := ""
	for page := 0; page < maxPages; page++ {
		query := url.Values{}
		query.Set("cursor", cursor)
		var body Page[Project]
		if err := b.get(ctx, "/projects/", query, &body); err != nil {
			return nil, err
		}
		projects = append(projects, body.Results...)
		cursor = CursorFromNext(deref(body.Next))
		if cursor == "" {
			break
		}
	}
	return projects, nil
}

// FindProject resolves a numeric id or a slug to a project.
func (b *Bugsink) FindProject(ctx context.Context, idOrSlug string) (Project, *Error) {
	if id, err := strconv.Atoi(idOrSlug); err == nil && id > 0 {
		var project Project
		if err := b.get(ctx, fmt.Sprintf("/projects/%d/", id), nil, &project); err != nil {
			return Project{}, err
		}
		return project, nil
	}
	projects, err := b.ListProjects(ctx)
	if err != nil {
		return Project{}, err
	}
	for _, project := range projects {
		if project.Slug == idOrSlug {
			return project, nil
		}
	}
	return Project{}, &Error{Kind: KindNotFound, Summary: "项目不存在", Op: "GET /projects/"}
}

// ListIssues returns one normalized cursor page. `limit` is applied by the BFF
// after fetching enough upstream pages; zero means the upstream default.
func (b *Bugsink) ListIssues(ctx context.Context, in IssueQuery, limit int) (Page[Issue], *Error) {
	const maxPages = 10
	out := Page[Issue]{Results: make([]Issue, 0, 20)}
	query := url.Values{}
	if in.Project > 0 {
		query.Set("project", strconv.Itoa(in.Project))
	}
	if in.State != "" {
		query.Set("state", in.State)
	}
	if in.Sort != "" {
		query.Set("sort", in.Sort)
	}
	if in.Order != "" {
		query.Set("order", in.Order)
	}
	if in.Q != "" {
		query.Set("q", in.Q)
	}
	query.Set("cursor", in.Cursor)

	for page := 0; page < maxPages; page++ {
		var body Page[Issue]
		if err := b.get(ctx, "/issues/", query, &body); err != nil {
			return Page[Issue]{}, err
		}
		out.Results = append(out.Results, body.Results...)
		out.Next = body.Next
		query.Set("cursor", CursorFromNext(deref(body.Next)))
		if limit <= 0 || query.Get("cursor") == "" || len(out.Results) >= limit {
			break
		}
	}
	if limit > 0 && len(out.Results) > limit {
		out.Results = out.Results[:limit]
	}
	return out, nil
}

// GetIssue fetches one issue by UUID or friendly id.
func (b *Bugsink) GetIssue(ctx context.Context, id string) (Issue, *Error) {
	var issue Issue
	path := "/issues/" + url.PathEscape(id) + "/"
	if err := b.get(ctx, path, nil, &issue); err != nil {
		return Issue{}, err
	}
	return issue, nil
}

// FindIssue resolves a Hive path parameter to an upstream issue. Bugsink
// accepts friendly ids directly, so that is the first attempt; when a
// deployment rejects it we fall back to scanning issue pages for the
// friendly_id (bounded) exactly as the design requires. The project filter
// (0 = all) narrows the scan when the caller knows it.
func (b *Bugsink) FindIssue(ctx context.Context, id string, project int, state string) (Issue, *Error) {
	if isUUID(id) {
		return b.GetIssue(ctx, id)
	}
	if issue, err := b.GetIssue(ctx, id); err == nil {
		return issue, nil
	} else if err.Kind != KindNotFound && err.Kind != KindBadRequest {
		return Issue{}, err
	}

	const maxPages = 20
	cursor := ""
	for page := 0; page < maxPages; page++ {
		query := url.Values{}
		if project > 0 {
			query.Set("project", strconv.Itoa(project))
		}
		if state != "" {
			query.Set("state", state)
		}
		query.Set("cursor", cursor)
		var body Page[Issue]
		if err := b.get(ctx, "/issues/", query, &body); err != nil {
			return Issue{}, err
		}
		for _, issue := range body.Results {
			if issue.FriendlyID == id {
				return issue, nil
			}
		}
		cursor = CursorFromNext(deref(body.Next))
		if cursor == "" {
			break
		}
	}
	return Issue{}, &Error{Kind: KindNotFound, Summary: "issue 不存在", Op: "GET /issues/"}
}

// ListEvents returns one cursor page of events for an issue UUID.
func (b *Bugsink) ListEvents(ctx context.Context, issueUUID, cursor string, limit int) (Page[EventListItem], *Error) {
	query := url.Values{}
	query.Set("issue", issueUUID)
	query.Set("cursor", cursor)
	var body Page[EventListItem]
	if err := b.get(ctx, "/events/", query, &body); err != nil {
		return Page[EventListItem]{}, err
	}
	if limit > 0 && len(body.Results) > limit {
		body.Results = body.Results[:limit]
	}
	return body, nil
}

// GetEvent fetches one full event.
func (b *Bugsink) GetEvent(ctx context.Context, id string) (Event, *Error) {
	var event Event
	if err := b.get(ctx, "/events/"+url.PathEscape(id)+"/", nil, &event); err != nil {
		return Event{}, err
	}
	return event, nil
}

// ListHistory returns one cursor page of issue history.
func (b *Bugsink) ListHistory(ctx context.Context, issueUUID, cursor string, limit int) (Page[TurningPoint], *Error) {
	query := url.Values{}
	query.Set("issue", issueUUID)
	query.Set("cursor", cursor)
	var body Page[TurningPoint]
	if err := b.get(ctx, "/issue-history/", query, &body); err != nil {
		return Page[TurningPoint]{}, err
	}
	if limit > 0 && len(body.Results) > limit {
		body.Results = body.Results[:limit]
	}
	return body, nil
}

// ListTags returns the aggregated tag values of an issue.
func (b *Bugsink) ListTags(ctx context.Context, issueUUID string) ([]Tag, *Error) {
	var body Page[Tag]
	if err := b.get(ctx, "/issues/"+url.PathEscape(issueUUID)+"/tags/", nil, &body); err != nil {
		return nil, err
	}
	return body.Results, nil
}

// CreateComment posts a manual annotation. The caller owns the
// `[Hive/<username>]` prefix (Bugsink records `user=null` for token writes).
func (b *Bugsink) CreateComment(ctx context.Context, issueUUID, comment string) (map[string]any, *Error) {
	var out map[string]any
	body := map[string]any{"issue": issueUUID, "comment": comment}
	if err := b.post(ctx, "/issue-comments/", body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// IssueAction posts one non-idempotent triage action. action is one of
// resolve, resolve-next, resolve-latest, mute, mute-for, mute-until, unmute
// (validated by the HTTP layer). body may be nil.
func (b *Bugsink) IssueAction(ctx context.Context, issueUUID, action string, body any) *Error {
	return b.post(ctx, "/issues/"+url.PathEscape(issueUUID)+"/"+action+"/", body, nil)
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func isUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, r := range value {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
				return false
			}
		}
	}
	return true
}
