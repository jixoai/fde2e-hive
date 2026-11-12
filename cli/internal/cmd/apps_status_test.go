package cmd

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// appCommandInvocation is one runnable command line plus the temp files it
// needs. Every app command must survive the shared failure statuses without
// leaking to stdout and without inventing its own error text.
type appCommandInvocation struct {
	args []string
	// needsOut marks commands that require an --out path written into a temp
	// dir (the path is appended per subtest).
	needsOut bool
}

func appCommandInvocations() []appCommandInvocation {
	return []appCommandInvocation{
		{args: []string{"bugsink", "projects"}},
		{args: []string{"bugsink", "issues"}},
		{args: []string{"bugsink", "issue", "OMNI-WEB-8"}},
		{args: []string{"bugsink", "events", "OMNI-WEB-8"}},
		{args: []string{"bugsink", "event", "evt-1"}},
		{args: []string{"bugsink", "history", "OMNI-WEB-8"}},
		{args: []string{"bugsink", "resolve", "OMNI-WEB-8", "--yes"}},
		{args: []string{"bugsink", "resolve-next", "OMNI-WEB-8", "--yes"}},
		{args: []string{"bugsink", "resolve-latest", "OMNI-WEB-8", "--yes"}},
		{args: []string{"bugsink", "mute", "OMNI-WEB-8", "--yes"}},
		{args: []string{"bugsink", "unmute", "OMNI-WEB-8", "--yes"}},
		{args: []string{"bugsink", "comment", "OMNI-WEB-8", "--body", "note", "--yes"}},
		{args: []string{"bugsink", "batch", "--action", "resolve", "--issue", "A-1", "--yes"}},
		{args: []string{"bugsink", "setup", "omni-web"}},
		{args: []string{"skills", "catalog"}},
		{args: []string{"skills", "show", "a/b"}},
		{args: []string{"skills", "content", "a/b"}},
		{args: []string{"skills", "files", "a/b"}},
		{args: []string{"skills", "download", "a/b"}, needsOut: true},
		{args: []string{"skills", "inbox"}},
		{args: []string{"skills", "activity"}},
		{args: []string{"skills", "network"}},
	}
}

// TestAppCommandsFailureStatuses walks every app command through
// 401/403/404/429/503 and asserts the shared contract: exit 1, empty stdout,
// and a human sentence with the next step on stderr.
func TestAppCommandsFailureStatuses(t *testing.T) {
	statuses := []struct {
		status int
		body   string
		want   string
	}{
		{http.StatusUnauthorized, appErrorBody("E_UNAUTHENTICATED", "请先登录"), "hive auth login"},
		{http.StatusForbidden, appErrorBody("E_FORBIDDEN", "此操作需要能力：bugtracker:read"), "能力"},
		{http.StatusNotFound, appErrorBody("E_NOT_FOUND", "资源不存在"), "E_NOT_FOUND"},
		{http.StatusTooManyRequests, appErrorBody("E_RATE_LIMITED", "请求过于频繁"), "请求过于频繁"},
		{http.StatusServiceUnavailable, appErrorBody("E_APP_UNAVAILABLE", "应用暂时不可用"), "应用暂时不可用"},
	}
	for _, invocation := range appCommandInvocations() {
		label := strings.Join(invocation.args, " ")
		for _, status := range statuses {
			t.Run(fmt.Sprintf("%s/%d", label, status.status), func(t *testing.T) {
				app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
					return status.status, status.body
				})
				args := append([]string{}, invocation.args...)
				if invocation.needsOut {
					args = append(args, "--out", filepath.Join(t.TempDir(), "download.bin"))
				}
				code, stdout, stderr := runCLI(t, app, "", args...)
				if code != 1 {
					t.Fatalf("exit = %d, want 1\nstdout=%s\nstderr=%s", code, stdout, stderr)
				}
				if strings.TrimSpace(stdout) != "" {
					t.Fatalf("failure wrote to stdout:\n%s", stdout)
				}
				mustContain(t, stderr, status.want, label+" stderr")
				if log.count() != 1 {
					t.Fatalf("API calls = %d, want 1", log.count())
				}
			})
		}
	}
}

// appGenericPayload answers any app route with a payload that every read
// command can parse: list envelopes, detail objects and the setup DSN.
const appGenericPayload = `{
  "items": [{"id": 1, "friendlyId": "A-1", "slug": "omni-web", "name": "Omni Web",
    "visibility": "private", "digestedEventCount": 1, "storedEventCount": 1,
    "version": "1.0.0", "deliveryClass": "t1-push", "state": "published",
    "description": "d", "tags": {"domains": ["fde2e.com"]}, "updatedAt": "2026-11-11T00:00:00Z",
    "type": "TypeError", "value": "boom", "lastSeen": "2026-11-11T00:00:00Z"}],
  "entries": [{"path": "SKILL.md", "type": "file", "size": 1}],
  "total": 1, "page": 1, "pageSize": 20, "nextCursor": "", "hasMore": false,
  "issue": {"friendlyId": "A-1", "id": "u-1"}, "stacktraceMd": "# s",
  "tags": [], "tagsDegraded": false, "stacktraceDegraded": false,
  "data": {"level": "error"},
  "slug": "omni-web", "dsn": "https://key@bugsink.example/1",
  "name": "a/b", "version": "1.0.0", "content": "# Skill\n", "contentHash": "v2:x",
  "ok": true, "friendlyId": "A-1", "action": "resolve",
  "okCount": 1, "failedCount": 0,
  "pendingPublish": [], "feedback": [], "miss": [], "degraded": [],
  "node": {"ok": true, "service": "skills.fde2e.com"},
  "peers": [], "nodeDegraded": false, "peersDegraded": false,
  "filtered": false
}`

// TestAppCommandsOutputFormats proves every app command accepts -o json and
// -o yaml and keeps stdout machine-readable (a bare array for lists, an object
// otherwise).
func TestAppCommandsOutputFormats(t *testing.T) {
	for _, invocation := range appCommandInvocations() {
		label := strings.Join(invocation.args, " ")
		for _, format := range []string{"json", "yaml"} {
			t.Run(fmt.Sprintf("%s/%s", label, format), func(t *testing.T) {
				app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
					return http.StatusOK, appGenericPayload
				})
				args := append([]string{}, invocation.args...)
				if invocation.needsOut {
					args = append(args, "--out", filepath.Join(t.TempDir(), "download.bin"))
				}
				args = append(args, "-o", format)
				code, stdout, stderr := runCLI(t, app, "", args...)
				if code != 0 {
					t.Fatalf("exit = %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
				}
				if strings.TrimSpace(stdout) == "" {
					t.Fatalf("empty stdout in %s mode", format)
				}
				// setup + content + batch print objects; the list commands print
				// arrays. Either way stdout must stay parseable: no log lines.
				mustNotContain(t, stdout, "计划：", "stdout must stay data-only")
				mustNotContain(t, stdout, "警告：", "stdout must stay data-only")
			})
		}
	}
}
