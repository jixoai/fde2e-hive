package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Shared plumbing for the app integration surfaces (Bugsink / Skills BFF,
// server/api/openapi.json tags: apps). The CLI only reshapes what the BFF
// returns: it never reads upstream services directly, never holds upstream
// credentials, and never invents fields.

const (
	capabilityBugtrackerRead   = "bugtracker:read"
	capabilityBugtrackerTriage = "bugtracker:triage"
	capabilityBugtrackerManage = "bugtracker:manage"
	capabilitySkillsRead       = "skills:read"
	capabilitySkillsManage     = "skills:manage"
)

// capabilityAdvice is appended to a 403 hint so the operator knows which
// capability to ask for. Grants are managed server-side; the CLI never retries
// with more privilege.
const capabilityAdvice = "能力由管理员在控制台授予，CLI 不会自行提升权限。"

// appRequest is one BFF call plus the error context of the command that issues
// it. Capability and NotFound are only used to enrich failures.
type appRequest struct {
	Method     string
	Path       string
	Body       any
	Capability string
	// NotFound replaces the generic E_NOT_FOUND next step with a
	// command-specific one (for example "list issues to find the friendly id").
	NotFound string
}

// callApp performs the request and annotates failures with the command's
// capability and follow-up.
func (a *App) callApp(ctx context.Context, auth *authContext, req appRequest) (any, error) {
	value, err := a.callAPI(ctx, auth.Client, req.Method, req.Path, req.Body)
	if err != nil {
		return nil, annotateAppError(err, req)
	}
	return value, nil
}

// annotateAppError explains 403/404 failures in the CLI's own words. Transport
// errors and other statuses pass through untouched.
func annotateAppError(err error, req appRequest) error {
	var apiErr *apiclient.Error
	if !errors.As(err, &apiErr) {
		return err
	}
	switch {
	case apiErr.Status == http.StatusForbidden && req.Capability != "" &&
		(apiErr.Code == "" || apiErr.Code == "E_FORBIDDEN"):
		apiErr.AddHint(fmt.Sprintf("本命令需要 %s 能力。%s", req.Capability, capabilityAdvice))
	case apiErr.Status == http.StatusNotFound && req.NotFound != "":
		apiErr.OverrideAction(req.NotFound)
	}
	return err
}

// cursorEnvelope is shared by every cursor-paginated BFF list (issues, events,
// history). Upstream has no total, so hasMore/nextCursor are the only paging
// signals.
type cursorEnvelope struct {
	Items      []any
	NextCursor string
	HasMore    bool
}

// cursorEnvelopeOf reshapes a decoded BFF list response.
func cursorEnvelopeOf(value any) *cursorEnvelope {
	response := objectOf(value)
	items, _ := response["items"].([]any)
	if items == nil {
		items = []any{}
	}
	return &cursorEnvelope{
		Items:      items,
		NextCursor: stringValue(response, "nextCursor"),
		HasMore:    boolField(response, "hasMore"),
	}
}

// writeCursorList renders the items and prints the cursor continuation hint to
// stderr (stdout stays a bare array so `-o json | jq` keeps working).
func (a *App) writeCursorList(r *resolved, envelope *cursorEnvelope, headers []string, rows [][]string, emptyHint string) error {
	if len(envelope.Items) == 0 && strings.TrimSpace(emptyHint) != "" {
		a.info("提示：%s", emptyHint)
	}
	if err := a.writeList(r, envelope.Items, headers, rows); err != nil {
		return err
	}
	cursor := strings.TrimSpace(envelope.NextCursor)
	if envelope.HasMore && cursor != "" {
		a.info("还有更多：追加 --cursor %s 继续（本页 %d 条）。", cursor, len(envelope.Items))
	}
	return nil
}

// renderAppObject renders a whole BFF object (JSON/YAML passthrough) or a
// KEY/VALUE detail table for humans.
func (a *App) renderAppObject(r *resolved, value any, rows [][2]string) error {
	return a.renderValue(r, value, "table", func() error {
		return writeDetailTable(a.Out, rows)
	})
}

// renderAppSections renders table mode as several labelled blocks; JSON/YAML
// keep the original object shape.
func (a *App) renderAppSections(r *resolved, value any, sections []appSection) error {
	return a.renderValue(r, value, "table", func() error {
		for i, section := range sections {
			if i > 0 {
				fmt.Fprintln(a.Out)
			}
			fmt.Fprintf(a.Out, "%s：\n", section.Title)
			if len(section.Rows) == 0 {
				fmt.Fprintln(a.Out, "  （无）")
				continue
			}
			if err := output.Table(a.Out, section.Headers, section.Rows); err != nil {
				return err
			}
		}
		return nil
	})
}

// appSection is one labelled table block of a composite response.
type appSection struct {
	Title   string
	Headers []string
	Rows    [][]string
}

// renderAppList is the plain-list counterpart of renderAppObject (projects,
// catalog, files, activity).
func (a *App) renderAppList(r *resolved, value any, headers []string, rows [][]string, emptyHint string) error {
	items, _ := value.([]any)
	if len(items) == 0 && strings.TrimSpace(emptyHint) != "" {
		a.info("提示：%s", emptyHint)
	}
	return a.writeList(r, items, headers, rows)
}

// escapedSegments escapes each slash-separated segment so a skill name such as
// a/b/c stays one logical identifier while still travelling as valid path
// bytes.
func escapedSegments(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", newUsageError("标识不能为空")
	}
	segments := strings.Split(strings.Trim(trimmed, "/"), "/")
	escaped := make([]string, 0, len(segments))
	for _, segment := range segments {
		segment = strings.TrimSpace(segment)
		switch segment {
		case "":
			return "", newUsageError("标识不能包含空段：" + trimmed)
		case ".", "..":
			return "", newUsageError("标识不能包含 . 或 .. 段：" + trimmed)
		}
		if strings.ContainsAny(segment, "?#") {
			return "", newUsageError("标识不能包含 ? 或 #：" + trimmed)
		}
		escaped = append(escaped, url.PathEscape(segment))
	}
	return strings.Join(escaped, "/"), nil
}

// issueStatus derives one human status from the four booleans the BFF returns.
// UnmuteAfter is folded in so a temporarily muted issue is not read as muted
// forever.
func issueStatus(issue map[string]any) string {
	status := "open"
	switch {
	case boolField(issue, "isMuted"):
		status = "muted"
		if unmute := optionalField(issue, "unmuteAfter"); unmute != "" {
			status = "muted（至 " + unmute + "）"
		}
	case boolField(issue, "isResolvedByNextRelease"):
		status = "resolved-next"
	case boolField(issue, "isResolvedUnconditionally"), boolField(issue, "isResolved"):
		status = "resolved"
	}
	return status
}

func boolField(object map[string]any, key string) bool {
	value, _ := object[key].(bool)
	return value
}

// numberCell renders a numeric field (json.Number in decoded payloads).
func numberCell(object map[string]any, key string) string {
	return output.Cell(object[key])
}

// truncateCell keeps table rows readable: issue values, comments and
// descriptions routinely span multiple lines. JSON/YAML keep the full value.
func truncateCell(value string, limit int) string {
	trimmed := strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(value))
	if trimmed == "" {
		return "-"
	}
	runes := []rune(trimmed)
	if limit <= 0 || len(runes) <= limit {
		return trimmed
	}
	return string(runes[:limit]) + "…"
}

// jsonCell renders a nested object/array (tags, lineage, exec, metadata) as one
// compact JSON cell instead of Go's map formatting.
func jsonCell(value any) string {
	switch typed := value.(type) {
	case nil:
		return "-"
	case map[string]any:
		if len(typed) == 0 {
			return "-"
		}
	case []any:
		if len(typed) == 0 {
			return "-"
		}
	default:
		return output.Cell(value)
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return "-"
	}
	return truncateCell(string(payload), 200)
}

// tagsCell renders the skills tag map ({domains, app_ids, intents}) as a
// readable cell: domains when present (the only field --tag maps to), otherwise
// a compact JSON dump.
func tagsCell(value any) string {
	tags, _ := value.(map[string]any)
	if len(tags) == 0 {
		return "-"
	}
	domains := output.JoinScopes(tags["domains"])
	if domains != "-" && domains != "" {
		return truncateCell(domains, 60)
	}
	return jsonCell(value)
}

// optionalField renders an optional scalar field, mapping null/missing to ""
// so callers can branch on presence instead of comparing against "-".
func optionalField(object map[string]any, key string) string {
	value := output.Field(object, key)
	if value == "-" {
		return ""
	}
	return value
}
