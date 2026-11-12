package cmd

import (
	"net/http"
	"strings"
	"testing"
)

// One table for the shared failure contract: 401/403/404/429/503 plus the three
// E_APP_* codes the BFF introduces. Each case asserts the人类可读 hint and the
// command-specific next step, because those are what makes a CLI failure
// actionable.
func TestAppErrorMapping(t *testing.T) {
	cases := []struct {
		name         string
		status       int
		body         string
		args         []string
		wantContains []string
		wantAbsent   []string
	}{
		{
			name:         "unauthenticated",
			status:       http.StatusUnauthorized,
			body:         `{"code":"E_UNAUTHENTICATED","message":"请先登录"}`,
			args:         []string{"bugsink", "projects"},
			wantContains: []string{"请先登录", "E_UNAUTHENTICATED", "hive auth login"},
		},
		{
			name:         "bugtracker capability missing",
			status:       http.StatusForbidden,
			body:         `{"code":"E_FORBIDDEN","message":"此操作需要能力：bugtracker:read"}`,
			args:         []string{"bugsink", "projects"},
			wantContains: []string{"bugtracker:read", "能力", "管理员"},
		},
		{
			name:         "skills capability missing",
			status:       http.StatusForbidden,
			body:         `{"code":"E_FORBIDDEN","message":"此操作需要能力：skills:manage"}`,
			args:         []string{"skills", "inbox"},
			wantContains: []string{"skills:manage", "能力"},
		},
		{
			name:         "issue not found",
			status:       http.StatusNotFound,
			body:         `{"code":"E_NOT_FOUND","message":"issue 不存在"}`,
			args:         []string{"bugsink", "issue", "OMNI-WEB-404"},
			wantContains: []string{"issue 不存在", "E_NOT_FOUND", "hive bugsink issues"},
			wantAbsent:   []string{"hive endpoints list"},
		},
		{
			name:         "skill not found",
			status:       http.StatusNotFound,
			body:         `{"code":"E_NOT_FOUND","message":"技能不存在"}`,
			args:         []string{"skills", "show", "a/b"},
			wantContains: []string{"技能不存在", "hive skills catalog"},
			wantAbsent:   []string{"hive endpoints list"},
		},
		{
			name:         "rate limited",
			status:       http.StatusTooManyRequests,
			body:         `{"code":"E_RATE_LIMITED","message":"请求过于频繁"}`,
			args:         []string{"bugsink", "issues"},
			wantContains: []string{"请求过于频繁", "稍后重试"},
		},
		{
			name:         "app not configured",
			status:       http.StatusServiceUnavailable,
			body:         `{"code":"E_APP_NOT_CONFIGURED","message":"该应用尚未接入 Hive"}`,
			args:         []string{"skills", "catalog"},
			wantContains: []string{"尚未接入", "管理员", "URL 与凭据配置"},
		},
		{
			name:         "app unavailable",
			status:       http.StatusServiceUnavailable,
			body:         `{"code":"E_APP_UNAVAILABLE","message":"应用暂时不可用，请稍后重试"}`,
			args:         []string{"skills", "catalog"},
			wantContains: []string{"应用暂时不可用", "稍后重试"},
		},
		{
			name:         "upstream denied",
			status:       http.StatusForbidden,
			body:         `{"code":"E_APP_UPSTREAM_DENIED","message":"应用拒绝了本次访问"}`,
			args:         []string{"skills", "files", "a/b"},
			wantContains: []string{"应用拒绝了本次访问", "补充应用侧授权"},
			wantAbsent:   []string{"本命令需要"},
		},
		{
			name:         "app error on bugsink setup",
			status:       http.StatusServiceUnavailable,
			body:         `{"code":"E_APP_UNAVAILABLE","message":"应用暂时不可用，请稍后重试"}`,
			args:         []string{"bugsink", "setup", "omni-web"},
			wantContains: []string{"应用暂时不可用"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
				return testCase.status, testCase.body
			})
			code, stdout, stderr := runCLI(t, app, "", testCase.args...)
			if code != 1 {
				t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
			}
			for _, want := range testCase.wantContains {
				mustContain(t, stderr, want, testCase.name+" stderr")
			}
			for _, absent := range testCase.wantAbsent {
				mustNotContain(t, stderr, absent, testCase.name+" stderr")
			}
			if strings.TrimSpace(stdout) != "" {
				t.Fatalf("failures must not write to stdout:\n%s", stdout)
			}
		})
	}
}

func TestAppErrorNonHiveBody(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("<html>upstream maintenance</html>"))
	}))
	code, _, stderr := runCLI(t, app, "", "bugsink", "projects")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "HTTP 503", "status preserved")
	mustContain(t, stderr, "服务暂时不可用", "gateway fallback message")
	mustContain(t, stderr, "不是 Hive 错误格式", "non-Hive marker")
	mustNotContain(t, stderr, "upstream maintenance", "response body must not leak")
}

func TestAppCommandsAppearInHelp(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	for _, args := range [][]string{
		{"bugsink", "--help"},
		{"skills", "--help"},
		{"bugsink", "issues", "--help"},
		{"skills", "download", "--help"},
	} {
		code, stdout, stderr := runCLI(t, app, "", args...)
		if code != 0 {
			t.Fatalf("%v exit = %d\nstderr=%s", args, code, stderr)
		}
		if strings.TrimSpace(stdout) == "" {
			t.Fatalf("%v produced no help text", args)
		}
	}
}
