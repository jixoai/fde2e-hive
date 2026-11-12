package cmd

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBugsinkProjects(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[` + appProjectFixture + `]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "bugsink", "projects")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	calls := log.snapshot()
	if len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/api/apps/bugsink/projects" {
		t.Fatalf("calls = %+v", calls)
	}
	for _, want := range []string{"VISIBILITY", "omni-web", "Omni Web", "private", "12"} {
		mustContain(t, stdout, want, "projects table")
	}

	code, stdout, stderr = runCLI(t, app, "", "bugsink", "projects", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, `"slug": "omni-web"`, "projects json")
	mustContain(t, stdout, `"storedEventCount": 11`, "projects json")
	if !strings.HasPrefix(strings.TrimSpace(stdout), "[") {
		t.Fatalf("list json must be an array:\n%s", stdout)
	}

	code, stdout, _ = runCLI(t, app, "", "bugsink", "projects", "-o", "yaml")
	if code != 0 {
		t.Fatalf("yaml exit = %d", code)
	}
	mustContain(t, stdout, "slug: omni-web", "projects yaml")
}

func TestBugsinkIssuesQueryAndOutput(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[` + appIssueFixture + `],"nextCursor":"cur-2","hasMore":true}`
	})
	code, stdout, stderr := runCLI(t, app, "", "bugsink", "issues",
		"--project", "omni-web", "--status", "open", "--q", "undefined",
		"--sort", "last_seen", "--order", "desc", "--page-size", "5", "--cursor", "cur-1")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Path != "/api/apps/bugsink/issues" {
		t.Fatalf("path = %s", call.Path)
	}
	for key, want := range map[string]string{
		"project": "omni-web", "status": "open", "q": "undefined",
		"sort": "last_seen", "order": "desc", "pageSize": "5", "cursor": "cur-1",
	} {
		if got := call.Query.Get(key); got != want {
			t.Fatalf("query %s = %q, want %q (query=%v)", key, got, want, call.Query)
		}
	}
	for _, want := range []string{"FRIENDLY", "OMNI-WEB-8", "TypeError", "42", "open"} {
		mustContain(t, stdout, want, "issues table")
	}
	mustContain(t, stderr, "--cursor cur-2", "cursor hint")

	code, stdout, _ = runCLI(t, app, "", "bugsink", "issues", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d", code)
	}
	if !strings.HasPrefix(strings.TrimSpace(stdout), "[") {
		t.Fatalf("list json must be an array:\n%s", stdout)
	}
	mustContain(t, stdout, `"friendlyId": "OMNI-WEB-8"`, "issues json")
}

func TestBugsinkIssuesStatusMapping(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"open", `{"isResolved":false,"isMuted":false}`, "open"},
		{"resolved", `{"isResolved":true}`, "resolved"},
		{"resolved-next", `{"isResolvedByNextRelease":true}`, "resolved-next"},
		{"resolved-unconditional", `{"isResolvedUnconditionally":true}`, "resolved"},
		{"muted", `{"isMuted":true}`, "muted"},
		{"muted-until", `{"isMuted":true,"unmuteAfter":"2026-12-01T00:00:00Z"}`, "muted（至 2026-12-01T00:00:00Z）"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
				return http.StatusOK, `{"items":[{` + strings.Trim(testCase.body, "{}") + `,"friendlyId":"X-1"}],"nextCursor":"","hasMore":false}`
			})
			code, stdout, stderr := runCLI(t, app, "", "bugsink", "issues")
			if code != 0 {
				t.Fatalf("exit = %d\nstderr=%s", code, stderr)
			}
			mustContain(t, stdout, testCase.want, "status cell")
		})
	}
}

func TestBugsinkIssuesRejectsBadFilters(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[],"nextCursor":"","hasMore":false}`
	})
	cases := [][]string{
		{"bugsink", "issues", "--status", "bogus"},
		{"bugsink", "issues", "--sort", "bogus"},
		{"bugsink", "issues", "--order", "sideways"},
		{"bugsink", "issues", "--page-size", "0"},
		{"bugsink", "issues", "--page-size", "101"},
	}
	for _, args := range cases {
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 2 {
			t.Fatalf("%v exit = %d, want 2\nstderr=%s", args, code, stderr)
		}
	}
	if log.count() != 0 {
		t.Fatalf("usage errors must not call the API, got %d calls", log.count())
	}
}

func TestBugsinkIssuesEmptyState(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[],"nextCursor":"","hasMore":false}`
	})
	code, _, stderr := runCLI(t, app, "", "bugsink", "issues")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "hive bugsink projects", "empty hint")
}

func TestBugsinkIssueDetail(t *testing.T) {
	detail := `{"issue":` + appIssueFixture + `,
	  "stacktraceMd":"# Stack\nTypeError: boom",
	  "tags":[{"key":"environment","value":"production","count":42}],
	  "tagsDegraded":false,
	  "stacktraceDegraded":false}`
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, detail
	})

	code, stdout, stderr := runCLI(t, app, "", "bugsink", "issue", "OMNI-WEB-8")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if got := log.snapshot()[0].Path; got != "/api/apps/bugsink/issues/OMNI-WEB-8" {
		t.Fatalf("path = %s", got)
	}
	mustContain(t, stdout, "environment=production", "tags cell")
	mustNotContain(t, stdout, "TypeError: boom", "default summary must not print the stack")

	code, stdout, _ = runCLI(t, app, "", "bugsink", "issue", "OMNI-WEB-8", "--stack")
	if code != 0 {
		t.Fatalf("stack exit = %d", code)
	}
	mustContain(t, stdout, "堆栈（stacktraceMd）：", "stack heading")
	mustContain(t, stdout, "TypeError: boom", "stack body")

	code, stdout, _ = runCLI(t, app, "", "bugsink", "issue", "OMNI-WEB-8", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d", code)
	}
	mustContain(t, stdout, `"stacktraceMd": "# Stack\nTypeError: boom"`, "json stack")
	mustContain(t, stdout, `"tagsDegraded": false`, "json flags")
}

func TestBugsinkIssueDegradedWarns(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"issue":` + appIssueFixture + `,"stacktraceMd":"","tags":[],
		  "tagsDegraded":true,"stacktraceDegraded":true}`
	})
	code, stdout, stderr := runCLI(t, app, "", "bugsink", "issue", "OMNI-WEB-8", "--stack")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "标签聚合读取降级", "tags degraded warning")
	mustContain(t, stderr, "堆栈读取降级", "stack degraded warning")
	mustContain(t, stdout, "（上游未返回堆栈）", "empty stack placeholder")
}

func TestBugsinkEventsAndHistory(t *testing.T) {
	events := `{"items":[{"id":"evt-1","eventId":"sdk-1","issueId":"` + appIssueUUID + `",
	  "projectId":7,"grouping":1,"timestamp":"2026-11-11T00:00:00Z",
	  "ingestedAt":"2026-11-11T00:00:01Z","digestedAt":"2026-11-11T00:00:02Z","digestOrder":8}],
	  "nextCursor":"cur-9","hasMore":true}`
	history := `{"items":[
	  {"id":1,"kind":"manual_annotation","timestamp":"2026-11-11T00:00:00Z","comment":"[Hive/alice] fixed","userDisplayName":null,"metadata":{}},
	  {"id":2,"kind":"status_change","timestamp":"2026-11-11T01:00:00Z","comment":"","userDisplayName":"bob","metadata":{}}],
	  "nextCursor":"","hasMore":false}`
	app, log := newCallLogApp(t, func(_ int, call httpCall) (int, string) {
		if strings.HasSuffix(call.Path, "/events") {
			return http.StatusOK, events
		}
		return http.StatusOK, history
	})

	code, stdout, stderr := runCLI(t, app, "", "bugsink", "events", "OMNI-WEB-8", "--page-size", "10")
	if code != 0 {
		t.Fatalf("events exit = %d\nstderr=%s", code, stderr)
	}
	if got := log.snapshot()[0].Path; got != "/api/apps/bugsink/issues/OMNI-WEB-8/events" {
		t.Fatalf("events path = %s", got)
	}
	mustContain(t, stdout, "sdk-1", "events table")
	mustContain(t, stderr, "--cursor cur-9", "events cursor hint")

	code, stdout, _ = runCLI(t, app, "", "bugsink", "history", "OMNI-WEB-8")
	if code != 0 {
		t.Fatalf("history exit = %d", code)
	}
	if got := log.snapshot()[1].Path; got != "/api/apps/bugsink/issues/OMNI-WEB-8/history" {
		t.Fatalf("history path = %s", got)
	}
	mustContain(t, stdout, "manual_annotation", "history kind")
	mustContain(t, stdout, "系统", "service token rows read as 系统")
	mustContain(t, stdout, "bob", "upstream user shown when present")
}

func TestBugsinkEventDetail(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"id":"evt-1","eventId":"sdk-1","issueId":"` + appIssueUUID + `",
		  "projectId":7,"grouping":1,"timestamp":"2026-11-11T00:00:00Z",
		  "ingestedAt":"2026-11-11T00:00:01Z","digestedAt":"2026-11-11T00:00:02Z","digestOrder":8,
		  "stacktraceMd":"# Stack\nTypeError: boom",
		  "data":{"level":"error","platform":"javascript","release":"v1.4.2","message":"boom"}}`
	})
	code, stdout, stderr := runCLI(t, app, "", "bugsink", "event", "evt-1")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if got := log.snapshot()[0].Path; got != "/api/apps/bugsink/events/evt-1" {
		t.Fatalf("path = %s", got)
	}
	for _, want := range []string{"sdk-1", "LEVEL", "error", "RELEASE", "v1.4.2", "TypeError: boom"} {
		mustContain(t, stdout, want, "event detail")
	}
}

func TestBugsinkActions(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantSuffix string
		wantBody   map[string]any
	}{
		{"resolve", []string{"resolve", "OMNI-WEB-8"}, "/actions/resolve", nil},
		{"resolve-next", []string{"resolve-next", "OMNI-WEB-8"}, "/actions/resolve-next", nil},
		{"resolve-latest", []string{"resolve-latest", "OMNI-WEB-8"}, "/actions/resolve-latest", nil},
		{"mute", []string{"mute", "OMNI-WEB-8"}, "/actions/mute", nil},
		{"mute-1d", []string{"mute", "OMNI-WEB-8", "--period", "1d"}, "/actions/mute-for",
			map[string]any{"periodName": "day", "nrOfPeriods": float64(1)}},
		{"mute-1w", []string{"mute", "OMNI-WEB-8", "--period", "1w"}, "/actions/mute-for",
			map[string]any{"periodName": "week", "nrOfPeriods": float64(1)}},
		{"mute-1m", []string{"mute", "OMNI-WEB-8", "--period", "1m"}, "/actions/mute-for",
			map[string]any{"periodName": "month", "nrOfPeriods": float64(1)}},
		{"mute-3m", []string{"mute", "OMNI-WEB-8", "--period", "3m"}, "/actions/mute-for",
			map[string]any{"periodName": "month", "nrOfPeriods": float64(3)}},
		{"unmute", []string{"unmute", "OMNI-WEB-8"}, "/actions/unmute", nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
				return http.StatusOK, `{"ok":true,"friendlyId":"OMNI-WEB-8","action":"x"}`
			})
			args := append([]string{"bugsink"}, testCase.args...)
			args = append(args, "--yes")
			code, stdout, stderr := runCLI(t, app, "", args...)
			if code != 0 {
				t.Fatalf("exit = %d\nstderr=%s", code, stderr)
			}
			calls := log.snapshot()
			if len(calls) != 1 {
				t.Fatalf("calls = %d", len(calls))
			}
			wantPath := "/api/apps/bugsink/issues/OMNI-WEB-8" + testCase.wantSuffix
			if calls[0].Method != http.MethodPost || calls[0].Path != wantPath {
				t.Fatalf("call = %s %s, want POST %s", calls[0].Method, calls[0].Path, wantPath)
			}
			body := decodeCallBody(t, calls[0].Body)
			if testCase.wantBody == nil {
				if len(body) != 0 {
					t.Fatalf("body = %v, want empty", body)
				}
			} else {
				for key, want := range testCase.wantBody {
					if got := body[key]; got != want {
						t.Fatalf("body[%s] = %v, want %v", key, got, want)
					}
				}
			}
			mustContain(t, stdout, "已执行", "action result")
		})
	}
}

func TestBugsinkActionNeedsConfirmation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"ok":true,"friendlyId":"OMNI-WEB-8","action":"resolve"}`
	})
	code, _, stderr := runCLI(t, app, "", "bugsink", "resolve", "OMNI-WEB-8")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("requests must not fire without --yes, got %d", log.count())
	}
	mustContain(t, stderr, "--yes", "confirmation hint")
	mustContain(t, stderr, "计划：", "plan printed")
}

func TestBugsinkActionInteractiveConfirmation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"ok":true,"friendlyId":"OMNI-WEB-8","action":"resolve"}`
	})
	app.IsTerminal = func() bool { return true }
	code, _, stderr := runCLI(t, app, "y\n", "bugsink", "resolve", "OMNI-WEB-8")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if log.count() != 1 {
		t.Fatalf("calls = %d, want 1", log.count())
	}
}

func TestBugsinkMuteRejectsBadPeriod(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"ok":true}`
	})
	code, _, stderr := runCLI(t, app, "", "bugsink", "mute", "OMNI-WEB-8", "--period", "2h", "--yes")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "1d、1w、1m 或 3m", "period enum hint")
	if log.count() != 0 {
		t.Fatalf("no request expected, got %d", log.count())
	}
}

func TestBugsinkComment(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"ok":true,"friendlyId":"OMNI-WEB-8"}`
	})
	code, stdout, stderr := runCLI(t, app, "", "bugsink", "comment", "OMNI-WEB-8",
		"--body", "已在 v1.4.2 修复", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Path != "/api/apps/bugsink/issues/OMNI-WEB-8/comments" || call.Method != http.MethodPost {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	if got := decodeCallBody(t, call.Body)["comment"]; got != "已在 v1.4.2 修复" {
		t.Fatalf("comment body = %v", got)
	}
	mustNotContain(t, stdout, "已在 v1.4.2 修复", "comment body must not be echoed")
	mustContain(t, stdout, "COMMENT LENGTH", "length row")
	mustContain(t, stdout, "已提交", "result row")
}

func TestBugsinkCommentFromFile(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"ok":true,"friendlyId":"OMNI-WEB-8"}`
	})
	path := filepath.Join(t.TempDir(), "comment.md")
	if err := os.WriteFile(path, []byte("from file\n"), 0o600); err != nil {
		t.Fatalf("write comment file: %v", err)
	}
	code, _, stderr := runCLI(t, app, "", "bugsink", "comment", "OMNI-WEB-8",
		"--body-file", path, "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if got := decodeCallBody(t, log.snapshot()[0].Body)["comment"]; got != "from file" {
		t.Fatalf("comment = %v", got)
	}
}

func TestBugsinkCommentValidation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"ok":true,"friendlyId":"OMNI-WEB-8"}`
	})
	long := strings.Repeat("长", 4001)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"missing body", []string{"bugsink", "comment", "OMNI-WEB-8", "--yes"}, "评论正文不能为空"},
		{"both sources", []string{"bugsink", "comment", "OMNI-WEB-8", "--body", "a", "--body-file", "b", "--yes"}, "只能选一个"},
		{"too long", []string{"bugsink", "comment", "OMNI-WEB-8", "--body", long, "--yes"}, "4000"},
		{"missing file", []string{"bugsink", "comment", "OMNI-WEB-8", "--body-file", "/nonexistent/comment.md", "--yes"}, "读取评论文件失败"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			code, _, stderr := runCLI(t, app, "", testCase.args...)
			if code != 2 && code != 1 {
				t.Fatalf("exit = %d\nstderr=%s", code, stderr)
			}
			mustContain(t, stderr, testCase.want, "validation message")
		})
	}
	if log.count() != 0 {
		t.Fatalf("validation failures must not call the API, got %d", log.count())
	}
}

func TestBugsinkCommentNeedsConfirmation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"ok":true,"friendlyId":"OMNI-WEB-8"}`
	})
	code, _, stderr := runCLI(t, app, "", "bugsink", "comment", "OMNI-WEB-8", "--body", "SECRETBODY-TOKEN")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("request must not fire without --yes")
	}
	mustContain(t, stderr, "正文长度", "plan shows length only")
	mustNotContain(t, stderr, "SECRETBODY-TOKEN", "plan must not echo the body")
}

func TestBugsinkBatchSuccess(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[
		  {"index":0,"issueId":"OMNI-WEB-8","friendlyId":"OMNI-WEB-8","action":"resolve","ok":true},
		  {"index":1,"issueId":"OMNI-WEB-9","friendlyId":"OMNI-WEB-9","action":"resolve","ok":true}],
		  "okCount":2,"failedCount":0}`
	})
	code, stdout, stderr := runCLI(t, app, "", "bugsink", "batch",
		"--action", "resolve", "--issue", "OMNI-WEB-8,OMNI-WEB-9", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Path != "/api/apps/bugsink/issues/batch" || call.Method != http.MethodPost {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	body := decodeCallBody(t, call.Body)
	items, _ := body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %v", body["items"])
	}
	first, _ := items[0].(map[string]any)
	if first["issueId"] != "OMNI-WEB-8" || first["action"] != "resolve" {
		t.Fatalf("first item = %v", first)
	}
	mustContain(t, stdout, "OMNI-WEB-9", "batch row")
	mustContain(t, stdout, "成功 2 条，失败 0 条", "batch summary")
}

func TestBugsinkBatchDeduplicates(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[],"okCount":0,"failedCount":0}`
	})
	code, _, stderr := runCLI(t, app, "", "bugsink", "batch",
		"--action", "unmute", "--issue", "A-1", "--issue", "A-1,A-2", "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	items, _ := decodeCallBody(t, log.snapshot()[0].Body)["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("dedupe failed: %d items", len(items))
	}
}

func TestBugsinkBatchPartialFailure(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[
		  {"index":0,"issueId":"OMNI-WEB-8","friendlyId":"OMNI-WEB-8","action":"resolve","ok":true},
		  {"index":1,"issueId":"OMNI-WEB-404","action":"resolve","ok":false,"errorCode":"E_NOT_FOUND","message":"issue 不存在"}],
		  "okCount":1,"failedCount":1}`
	})
	code, stdout, stderr := runCLI(t, app, "", "bugsink", "batch",
		"--action", "resolve", "--issue", "OMNI-WEB-8,OMNI-WEB-404", "--yes")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "E_NOT_FOUND", "per-item error code")
	mustContain(t, stdout, "成功 1 条，失败 1 条", "batch summary")
	mustContain(t, stderr, "有 1 条失败", "failure summary")
}

func TestBugsinkBatchValidation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[],"okCount":0,"failedCount":0}`
	})
	tooMany := make([]string, 0, 51)
	for index := 0; index < 51; index++ {
		tooMany = append(tooMany, fmt.Sprintf("ID-%d", index))
	}
	cases := [][]string{
		{"bugsink", "batch", "--issue", "A-1", "--yes"},
		{"bugsink", "batch", "--action", "explode", "--issue", "A-1", "--yes"},
		{"bugsink", "batch", "--action", "resolve", "--yes"},
		{"bugsink", "batch", "--action", "resolve", "--issue", strings.Join(tooMany, ","), "--yes"},
	}
	for _, args := range cases {
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 2 {
			t.Fatalf("%v exit = %d, want 2\nstderr=%s", args, code, stderr)
		}
	}
	if log.count() != 0 {
		t.Fatalf("validation failures must not call the API, got %d", log.count())
	}
}

func TestBugsinkBatchNeedsConfirmation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[],"okCount":0,"failedCount":0}`
	})
	code, _, stderr := runCLI(t, app, "", "bugsink", "batch", "--action", "resolve", "--issue", "A-1")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("request must not fire without --yes")
	}
	mustContain(t, stderr, "部分失败不回滚", "batch plan")
}

func TestBugsinkSetupHidesDSNByDefault(t *testing.T) {
	const dsn = "https://secretkey@bugsink.example/7"
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"slug":"omni-web","dsn":"` + dsn + `"}`
	})
	code, stdout, stderr := runCLI(t, app, "", "bugsink", "setup", "omni-web")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if got := log.snapshot()[0].Path; got != "/api/apps/bugsink/setup/omni-web" {
		t.Fatalf("path = %s", got)
	}
	mustNotContain(t, stdout, dsn, "dsn must stay hidden by default")
	mustNotContain(t, stderr, dsn, "dsn must stay hidden by default")
	mustContain(t, stdout, "omni-web", "slug row")
	mustContain(t, stdout, "--dsn-out", "hidden dsn hint")

	code, stdout, _ = runCLI(t, app, "", "bugsink", "setup", "omni-web", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d", code)
	}
	mustNotContain(t, stdout, "secretkey", "json must not leak dsn")
	mustContain(t, stdout, `"slug": "omni-web"`, "json slug")
}

func TestBugsinkSetupDSNOut(t *testing.T) {
	const dsn = "https://secretkey@bugsink.example/7"
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"slug":"omni-web","dsn":"` + dsn + `"}`
	})
	path := filepath.Join(t.TempDir(), "omni-web.dsn")
	code, stdout, stderr := runCLI(t, app, "", "bugsink", "setup", "omni-web", "--dsn-out", path)
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	mustNotContain(t, stdout, dsn, "stdout must not print the dsn")
	mustNotContain(t, stderr, dsn, "stderr must not print the dsn")
	mustContain(t, stdout, path, "dsn path row")
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read dsn file: %v", err)
	}
	if string(payload) != dsn+"\n" {
		t.Fatalf("dsn file = %q", payload)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat dsn file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("dsn file mode = %o, want 600", perm)
	}
}

func TestBugsinkSetupShowDSN(t *testing.T) {
	const dsn = "https://secretkey@bugsink.example/7"
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"slug":"omni-web","dsn":"` + dsn + `"}`
	})
	code, stdout, stderr := runCLI(t, app, "", "bugsink", "setup", "omni-web", "--show-dsn")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, dsn, "--show-dsn prints the dsn")
	mustContain(t, stderr, "仅显示这一次", "secret warning")
}

func TestBugsinkSetupRejectsBadDSNOut(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"slug":"omni-web","dsn":"x"}`
	})
	code, _, stderr := runCLI(t, app, "", "bugsink", "setup", "omni-web",
		"--dsn-out", filepath.Join(t.TempDir(), "missing", "dsn.txt"))
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("path validation must run before the API call")
	}
	mustContain(t, stderr, "凭据输出目录不可用", "path hint")
}
