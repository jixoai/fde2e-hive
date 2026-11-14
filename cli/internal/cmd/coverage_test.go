package cmd

// Coverage guard: every operation in the committed OpenAPI document must be
// either implemented by a CLI command or explicitly listed in the exclusion
// table below with a reason. Adding a server route without touching the CLI
// makes this test fail, which is the whole point.
//
// The check is deliberately operation-based (method+path), not command-based:
// a command may internally call the same endpoint twice, and the browser-session
// endpoints are excluded on purpose.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// specPath resolves the committed OpenAPI document from the CLI module root.
func specPath(t *testing.T) string {
	t.Helper()
	// cli/internal/cmd → cli → repo root
	root := filepath.Join("..", "..", "..")
	candidates := []string{
		filepath.Join(root, "server", "api", "openapi.json"),
		filepath.Join(root, "openapi", "hive.openapi.json"),
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	t.Fatalf("找不到 OpenAPI 文档（尝试 %v）", candidates)
	return ""
}

type specOperation struct {
	Method string
	Path   string
	ID     string
}

func loadSpecOperations(t *testing.T) map[string]specOperation {
	t.Helper()
	payload, err := os.ReadFile(specPath(t))
	if err != nil {
		t.Fatalf("读取 OpenAPI 失败：%v", err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `json:"operationId"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(payload, &doc); err != nil {
		t.Fatalf("解析 OpenAPI 失败：%v", err)
	}
	operations := map[string]specOperation{}
	for path, item := range doc.Paths {
		for method, op := range item {
			switch strings.ToLower(method) {
			case "get", "post", "put", "patch", "delete":
			default:
				continue
			}
			key := strings.ToUpper(method) + " " + path
			operations[key] = specOperation{Method: strings.ToUpper(method), Path: path, ID: op.OperationID}
		}
	}
	return operations
}

// coveredOperations lists the endpoints the CLI actually calls. It is grouped by
// command so a reviewer can see which command owns which wire call.
var coveredOperations = map[string]string{
	// auth
	"GET /api/auth/me":      "hive auth whoami",
	"POST /api/cli/token":   "hive auth login（PKCE 换票）",
	"POST /api/auth/logout": "hive auth logout",
	// accounts (admin)
	"GET /api/admin/accounts":                                   "hive accounts list",
	"POST /api/admin/accounts":                                  "hive accounts create",
	"POST /api/admin/accounts/{id}/ban":                         "hive accounts set-status --status suspended",
	"POST /api/admin/accounts/{id}/unban":                       "hive accounts set-status --status active",
	"POST /api/admin/accounts/{id}/reset-initial-password":      "hive accounts reset-password",
	"GET /api/admin/accounts/{id}/capabilities":                 "hive accounts capabilities",
	"POST /api/admin/accounts/{id}/capabilities":                "hive accounts grant",
	"PUT /api/admin/accounts/{id}/capabilities":                 "hive accounts set-capabilities",
	"DELETE /api/admin/accounts/{id}/capabilities/{capability}": "hive accounts revoke-capability",
	// sub accounts
	"GET /api/accounts/sub":  "hive subaccounts list",
	"POST /api/accounts/sub": "hive subaccounts create",
	// invites / settings / audit / tokens
	"GET /api/admin/invites":              "hive invites list",
	"POST /api/admin/invites":             "hive invites create",
	"POST /api/admin/invites/{id}/revoke": "hive invites revoke",
	"GET /api/admin/settings/auth":        "hive settings get",
	"PUT /api/admin/settings/auth":        "hive settings set",
	"GET /api/audit":                      "hive audit list",
	"GET /api/tokens":                     "hive tokens list",
	"POST /api/tokens":                    "hive tokens create",
	"DELETE /api/tokens/{id}":             "hive tokens revoke",
	// capabilities / overview
	"GET /api/capabilities/catalog": "hive capabilities catalog",
	"GET /api/overview":             "hive overview",
	// endpoints
	"GET /api/endpoints":                    "hive endpoints list",
	"POST /api/endpoints":                   "hive endpoints create",
	"GET /api/endpoints/options":            "hive endpoints options",
	"GET /api/endpoints/bandwidth":          "hive endpoints bandwidth",
	"PUT /api/endpoints/bandwidth":          "hive endpoints set-turn",
	"GET /api/endpoints/{id}":               "hive endpoints get",
	"PATCH /api/endpoints/{id}":             "hive endpoints update",
	"GET /api/endpoints/{id}/credentials":   "hive endpoints credentials",
	"POST /api/endpoints/{id}/revoke":       "hive endpoints revoke",
	"POST /api/endpoints/{id}/release":      "hive endpoints release",
	"POST /api/endpoints/{id}/rotate-token": "hive endpoints rotate-token",
	// webrtc
	"GET /api/webrtc/ice":                 "hive webrtc ice",
	"GET /api/webrtc/usage":               "hive webrtc usage",
	"POST /api/webrtc/credentials/revoke": "hive webrtc revoke",
	// health
	"GET /healthz":    "hive health",
	"GET /v1/healthz": "hive health",
	// apps: bugsink
	"GET /api/apps/bugsink/projects":                           "hive bugsink projects",
	"GET /api/apps/bugsink/issues":                             "hive bugsink issues",
	"GET /api/apps/bugsink/issues/{issueID}":                   "hive bugsink issue",
	"GET /api/apps/bugsink/issues/{issueID}/events":            "hive bugsink events",
	"GET /api/apps/bugsink/issues/{issueID}/history":           "hive bugsink history",
	"POST /api/apps/bugsink/issues/{issueID}/actions/{action}": "hive bugsink resolve|mute|unmute",
	"POST /api/apps/bugsink/issues/{issueID}/comments":         "hive bugsink comment",
	"POST /api/apps/bugsink/issues/batch":                      "hive bugsink batch",
	"GET /api/apps/bugsink/events/{eventID}":                   "hive bugsink event",
	"GET /api/apps/bugsink/setup/{project}":                    "hive bugsink setup",
	// apps: skills
	"GET /api/apps/skills/catalog":                "hive skills catalog",
	"GET /api/apps/skills/skills/{name}":          "hive skills show",
	"GET /api/apps/skills/skills/{name}/content":  "hive skills content",
	"GET /api/apps/skills/skills/{name}/files":    "hive skills files",
	"GET /api/apps/skills/skills/{name}/download": "hive skills download",
	"GET /api/apps/skills/inbox":                  "hive skills inbox",
	"GET /api/apps/skills/activity":               "hive skills activity",
	"GET /api/apps/skills/network":                "hive skills network",
}

// excludedOperations are intentionally not exposed by the CLI. Each entry needs
// a reason; adding an endpoint here is a product decision, not a shortcut.
var excludedOperations = map[string]string{
	"POST /api/auth/login":              "浏览器会话面：账号密码只在网页端使用；CLI 走 PKCE 换票（/api/cli/token）",
	"POST /api/auth/password":           "浏览器会话面：改密只在网页端",
	"POST /api/auth/register/invite":    "浏览器会话面：注册是网页流程",
	"POST /api/auth/register/open":      "浏览器会话面：注册是网页流程",
	"GET /api/auth/registration-policy": "浏览器会话面：注册策略由网页读取",
	"GET /api/auth/username-available":  "浏览器会话面：注册表单实时校验",
}

func TestOpenAPICoverage(t *testing.T) {
	operations := loadSpecOperations(t)
	if len(operations) == 0 {
		t.Fatal("OpenAPI 没有任何操作")
	}

	var missing, unknown []string
	for key, op := range operations {
		_, covered := coveredOperations[key]
		_, excluded := excludedOperations[key]
		switch {
		case covered && excluded:
			t.Errorf("%s 同时出现在 covered 与 excluded（%s）", key, op.ID)
		case !covered && !excluded:
			missing = append(missing, key+" ("+op.ID+")")
		}
	}
	for key := range coveredOperations {
		if _, ok := operations[key]; !ok {
			unknown = append(unknown, "covered 表中的 "+key+" 不在 OpenAPI 里")
		}
	}
	for key := range excludedOperations {
		if _, ok := operations[key]; !ok {
			unknown = append(unknown, "excluded 表中的 "+key+" 不在 OpenAPI 里")
		}
	}

	sort.Strings(missing)
	sort.Strings(unknown)
	if len(missing) > 0 {
		t.Errorf("以下操作既没有 CLI 命令也没有等价说明（补命令或写入 excludedOperations）：\n  %s",
			strings.Join(missing, "\n  "))
	}
	if len(unknown) > 0 {
		t.Errorf("覆盖表引用了不存在的操作（服务端改名/删除后需同步）：\n  %s",
			strings.Join(unknown, "\n  "))
	}
}

func TestSpecDrift(t *testing.T) {
	// hive spec check is the authoritative drift gate; here we only assert the
	// committed document parses and still declares the operations the CLI
	// depends on, so a stale copy fails the CLI build too.
	operations := loadSpecOperations(t)
	for _, key := range []string{
		"GET /api/endpoints",
		"POST /api/endpoints",
		"GET /api/webrtc/ice",
		"GET /api/apps/skills/catalog",
	} {
		if _, ok := operations[key]; !ok {
			t.Errorf("OpenAPI 缺少关键操作 %s（文档可能过期）", key)
		}
	}
}
