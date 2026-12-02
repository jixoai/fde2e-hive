package cmd

// Coverage guard: every operation in the committed OpenAPI document must be
// classified by the server's x-hive-* extensions and projected into the CLI
// operation table. The table is generated (`hive gen`) from the server
// registration (server/internal/httpapi/cli_operations.go); browser-session
// operations are the only explicit exclusions and each needs a reason.
//
// The check is deliberately operation-based (method+path), not command-based:
// a command may internally call the same endpoint twice, and several console
// operations intentionally share one command (ban/unban → set-status).

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"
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

type openAPIOperation struct {
	Method string
	Path   string
	ID     string
}

func loadSpecOperations(t *testing.T) map[string]openAPIOperation {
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
	operations := map[string]openAPIOperation{}
	for path, item := range doc.Paths {
		for method, op := range item {
			switch strings.ToLower(method) {
			case "get", "post", "put", "patch", "delete":
			default:
				continue
			}
			key := strings.ToUpper(method) + " " + path
			operations[key] = openAPIOperation{Method: strings.ToUpper(method), Path: path, ID: op.OperationID}
		}
	}
	return operations
}

// generatedOperationSet indexes the generated table by OpenAPI key.
func generatedOperationSet() map[string]generatedOperation {
	out := make(map[string]generatedOperation, len(generatedOperations))
	for _, row := range generatedOperations {
		out[row.Key] = row
	}
	return out
}

// excludedOperations are intentionally not exposed by the CLI. Each entry needs
// a reason; the audience must be `browser` in the server metadata, which is the
// product decision that keeps these on the session surface.
var excludedOperations = map[string]string{
	"POST /api/auth/login":                 "浏览器会话面：账号密码只在网页端使用；CLI 走 PKCE 换票（/api/cli/token）",
	"POST /api/auth/password":              "浏览器会话面：改密只在网页端",
	"POST /api/auth/register/invite":       "浏览器会话面：注册是网页流程",
	"POST /api/auth/register/open":         "浏览器会话面：注册是网页流程",
	"GET /api/auth/registration-policy":    "浏览器会话面：注册策略由网页读取",
	"GET /api/auth/username-available":     "浏览器会话面：注册表单实时校验",
	"POST /api/auth/email/start":           "浏览器会话面：邮箱验证码登录只走网页",
	"POST /api/auth/email/verify":          "浏览器会话面：邮箱验证码登录只走网页",
	"POST /api/auth/password/email/start":  "浏览器会话面：邮箱找回密码只走网页",
	"POST /api/auth/password/email/verify": "浏览器会话面：邮箱找回密码只走网页",

	"GET /api/mail/me":                              "控制台优先：工作邮箱自助页不在 CLI 投影内",
	"POST /api/mail/me/password":                    "控制台优先：邮箱密码设置不在 CLI 投影内",
	"GET /api/admin/mailboxes":                      "控制台优先：邮箱管理不在 CLI 投影内",
	"POST /api/admin/mailboxes":                     "控制台优先：邮箱管理不在 CLI 投影内",
	"GET /api/admin/mailboxes/{id}":                 "控制台优先：邮箱管理不在 CLI 投影内",
	"PATCH /api/admin/mailboxes/{id}":               "控制台优先：邮箱管理不在 CLI 投影内",
	"DELETE /api/admin/mailboxes/{id}":              "控制台优先：邮箱管理不在 CLI 投影内",
	"POST /api/admin/mailboxes/{id}/reset-password": "控制台优先：邮箱密码管理不在 CLI 投影内",
	"GET /api/admin/mail-aliases":                   "控制台优先：邮箱别名管理不在 CLI 投影内",
	"POST /api/admin/mail-aliases":                  "控制台优先：邮箱别名管理不在 CLI 投影内",
	"DELETE /api/admin/mail-aliases/{id}":           "控制台优先：邮箱别名管理不在 CLI 投影内",
	"POST /api/admin/mail/reconcile":                "控制台优先：邮件运维不在 CLI 投影内",
	"GET /api/admin/mail/health":                    "控制台优先：邮件运维不在 CLI 投影内",
	"POST /api/admin/mail/jobs/retry":               "控制台优先：邮件运维不在 CLI 投影内",

	// Webmail：浏览器会话是当前唯一账号授权来源，BFF 尚未提供 CLI token 等价面。
	"GET /api/mail/webmail/session":               "浏览器会话面：Webmail 会话绑定浏览器 Cookie，CLI token 尚未实现等价授权",
	"GET /api/mail/webmail/mailboxes":             "浏览器会话面：Webmail 文件夹视图依赖网页会话，CLI 投影待 L5 对等阶段",
	"GET /api/mail/webmail/emails":                "浏览器会话面：Webmail 列表与搜索依赖网页会话，CLI 投影待 L5 对等阶段",
	"GET /api/mail/webmail/emails/{id}":           "浏览器会话面：Webmail 读信依赖网页会话，CLI 投影待 L5 对等阶段",
	"POST /api/mail/webmail/emails/{id}/keywords": "浏览器会话面：Webmail 标记操作依赖网页会话，CLI 投影待 L5 对等阶段",
	"POST /api/mail/webmail/emails/{id}/move":     "浏览器会话面：Webmail 移动操作依赖网页会话，CLI 投影待 L5 对等阶段",
	"POST /api/mail/webmail/send":                 "浏览器会话面：Webmail 发信依赖网页会话与 CSRF 防护，CLI 投影待 L5 对等阶段",
	"POST /api/mail/webmail/attachments":          "浏览器会话面：Webmail 附件上传依赖网页会话，CLI 投影待 L5 对等阶段",
	"GET /api/mail/webmail/attachments":           "浏览器会话面：Webmail 附件下载依赖网页会话，CLI 投影待 L5 对等阶段",
	"GET /api/mail/webmail/events":                "浏览器会话面：Webmail SSE 是浏览器实时通道，CLI 不适用",
	"GET /api/mail/webmail/identities":            "浏览器会话面：Webmail 发件身份依赖网页会话，CLI 投影待 L5 对等阶段",
}

// TestGeneratedTableFresh is the in-test drift gate: the committed table must
// be byte-identical to what the committed OpenAPI describes. CI also runs the
// explicit `hive gen --check` step.
func TestGeneratedTableFresh(t *testing.T) {
	rendered, err := GenerateOperations(specPath(t))
	if err != nil {
		t.Fatalf("生成命令表失败：%v", err)
	}
	committed, err := os.ReadFile(generatedOperationsFile)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", generatedOperationsFile, err)
	}
	if !bytes.Equal(committed, rendered) {
		t.Fatalf("%s 与 OpenAPI x-hive-* 不一致；运行 `hive gen` 后提交", generatedOperationsFile)
	}
}

func TestOpenAPICoverage(t *testing.T) {
	operations := loadSpecOperations(t)
	if len(operations) == 0 {
		t.Fatal("OpenAPI 没有任何操作")
	}
	generated := generatedOperationSet()

	var missing, mismatched, unknown, badAudience, missingReason, phantomName []string
	for key, op := range operations {
		row, ok := generated[key]
		if !ok {
			missing = append(missing, key+" ("+op.ID+")")
			continue
		}
		if row.OperationID != op.ID {
			mismatched = append(mismatched, key+" 生成表 operationId="+row.OperationID+"，OpenAPI="+op.ID)
			continue
		}
		switch row.Audience {
		case "browser":
			if _, ok := excludedOperations[key]; !ok {
				missingReason = append(missingReason, key+" ("+op.ID+")")
			}
			if row.Command != "" {
				phantomName = append(phantomName, key+" ("+op.ID+") 声明了 CLI 命令 "+row.Command)
			}
		case "public", "user", "admin":
			if row.Command == "" {
				missing = append(missing, key+" ("+op.ID+") 缺少 CLI 命令映射")
			}
		default:
			badAudience = append(badAudience, key+" ("+op.ID+") audience="+row.Audience)
		}
	}
	for key := range generated {
		if _, ok := operations[key]; !ok {
			unknown = append(unknown, "生成表引用了 OpenAPI 不存在的操作 "+key)
		}
	}
	for key := range excludedOperations {
		if _, ok := operations[key]; !ok {
			unknown = append(unknown, "excluded 表引用了不存在的操作 "+key)
		}
	}

	sort.Strings(missing)
	sort.Strings(mismatched)
	sort.Strings(unknown)
	sort.Strings(badAudience)
	sort.Strings(missingReason)
	sort.Strings(phantomName)
	if len(missing) > 0 {
		t.Errorf("以下操作没有 CLI 投影（补 x-hive-name 或标 browser）：\n  %s", strings.Join(missing, "\n  "))
	}
	if len(mismatched) > 0 {
		t.Errorf("生成表与 OpenAPI 的 operationId 不一致：\n  %s", strings.Join(mismatched, "\n  "))
	}
	if len(unknown) > 0 {
		t.Errorf("表引用了不存在的操作（服务端改名/删除后需重新生成）：\n  %s", strings.Join(unknown, "\n  "))
	}
	if len(badAudience) > 0 {
		t.Errorf("非法 audience：\n  %s", strings.Join(badAudience, "\n  "))
	}
	if len(missingReason) > 0 {
		t.Errorf("browser 操作缺少 excludedOperations 理由：\n  %s", strings.Join(missingReason, "\n  "))
	}
	if len(phantomName) > 0 {
		t.Errorf("browser 操作不得暴露 CLI 命令：\n  %s", strings.Join(phantomName, "\n  "))
	}
}

// commandIndex maps every executable command path ("hive endpoints set-turn")
// to its cobra node.
func commandIndex(root *cobra.Command) map[string]*cobra.Command {
	index := map[string]*cobra.Command{}
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		if cmd != root {
			index[cmd.CommandPath()] = cmd
		}
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(root)
	return index
}

func hasYesFlag(cmd *cobra.Command) bool {
	return cmd.Flags().Lookup("yes") != nil || cmd.PersistentFlags().Lookup("yes") != nil
}

// TestGeneratedCommandsResolve proves the generated names are executable and
// that x-hive-destructive matches the actual --yes gate in both directions.
func TestGeneratedCommandsResolve(t *testing.T) {
	app, _ := apiTestApp(t, nil)
	index := commandIndex(app.newRootCommand())
	if len(index) == 0 {
		t.Fatal("命令树为空")
	}
	for _, row := range generatedOperations {
		if row.Command == "" {
			continue
		}
		for _, command := range strings.Split(row.Command, "|") {
			command = strings.TrimSpace(command)
			cmd, ok := index[command]
			if !ok {
				t.Errorf("%s (%s)：命令 %q 不存在", row.Key, row.OperationID, command)
				continue
			}
			switch {
			case row.Destructive && !hasYesFlag(cmd):
				t.Errorf("%s (%s)：标记 destructive，但 %q 没有 --yes 确认门", row.Key, row.OperationID, command)
			case !row.Destructive && hasYesFlag(cmd):
				t.Errorf("%s (%s)：%q 有 --yes，但未在服务端标记 destructive", row.Key, row.OperationID, command)
			}
		}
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
