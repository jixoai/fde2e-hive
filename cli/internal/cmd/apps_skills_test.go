package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillsCatalog(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[` + appSkillCardFixture + `],"total":37,"page":2,"pageSize":5}`
	})
	code, stdout, stderr := runCLI(t, app, "", "skills", "catalog",
		"--q", "triage", "--tag", "fde2e.com", "--page", "2", "--page-size", "5")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Path != "/api/apps/skills/catalog" {
		t.Fatalf("path = %s", call.Path)
	}
	for key, want := range map[string]string{
		"q": "triage", "tag": "fde2e.com", "page": "2", "page_size": "5",
	} {
		if got := call.Query.Get(key); got != want {
			t.Fatalf("query %s = %q, want %q (query=%v)", key, got, want, call.Query)
		}
	}
	for _, want := range []string{"NAME", "a/b", "published", "1.2.0", "t1-push", "fde2e.com", "Bug triage helper"} {
		mustContain(t, stdout, want, "catalog table")
	}
	mustContain(t, stderr, "共 37 条", "total hint")

	code, stdout, _ = runCLI(t, app, "", "skills", "catalog", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d", code)
	}
	if !strings.HasPrefix(strings.TrimSpace(stdout), "[") {
		t.Fatalf("catalog json must be an array:\n%s", stdout)
	}
	mustContain(t, stdout, `"name": "a/b"`, "catalog json")
}

func TestSkillsCatalogValidation(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[],"total":0,"page":1,"pageSize":20}`
	})
	for _, args := range [][]string{
		{"skills", "catalog", "--page", "0"},
		{"skills", "catalog", "--page-size", "0"},
		{"skills", "catalog", "--page-size", "101"},
	} {
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 2 {
			t.Fatalf("%v exit = %d, want 2\nstderr=%s", args, code, stderr)
		}
	}
	if log.count() != 0 {
		t.Fatalf("validation failures must not call the API")
	}
}

func TestSkillsCatalogEmptyState(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[],"total":0,"page":1,"pageSize":20}`
	})
	code, _, stderr := runCLI(t, app, "", "skills", "catalog")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "暂无匹配技能", "empty hint")
}

func TestSkillsShow(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, appSkillCardFixture
	})
	code, stdout, stderr := runCLI(t, app, "", "skills", "show", "a/b")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if got := log.snapshot()[0].Path; got != "/api/apps/skills/skills/a/b" {
		t.Fatalf("path = %s", got)
	}
	for _, want := range []string{"a/b", "1.2.0", "published", "v2:abc123", "2 个", "fde2e.com", "skills.fde2e.com"} {
		mustContain(t, stdout, want, "show table")
	}

	code, stdout, _ = runCLI(t, app, "", "skills", "show", "a/b", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d", code)
	}
	mustContain(t, stdout, `"contentHash": "v2:abc123"`, "show json")
}

func TestSkillsShowRejectsBadName(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, appSkillCardFixture
	})
	for _, name := range []string{"", "a//b", "a/../b", "a?b"} {
		code, _, stderr := runCLI(t, app, "", "skills", "show", name)
		if code != 2 {
			t.Fatalf("%q exit = %d, want 2\nstderr=%s", name, code, stderr)
		}
	}
	if log.count() != 0 {
		t.Fatalf("invalid names must not reach the API")
	}
}

func TestSkillsContentStdout(t *testing.T) {
	const content = "# Skill\n\nDo the thing.\n"
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"name":"a/b","version":"1.2.0","content":"# Skill\n\nDo the thing.\n","contentHash":"v2:abc123"}`
	})
	code, stdout, stderr := runCLI(t, app, "", "skills", "content", "a/b")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if got := log.snapshot()[0].Path; got != "/api/apps/skills/skills/a/b/content" {
		t.Fatalf("path = %s", got)
	}
	if stdout != content {
		t.Fatalf("raw content mismatch:\n%q\nwant\n%q", stdout, content)
	}
}

func TestSkillsContentJSON(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"name":"a/b","version":"1.2.0","content":"# Skill\n","contentHash":"v2:abc123"}`
	})
	code, stdout, _ := runCLI(t, app, "", "skills", "content", "a/b", "-o", "json")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stdout, `"content": "# Skill\n"`, "content json")
	mustContain(t, stdout, `"contentHash": "v2:abc123"`, "content json hash")
}

func TestSkillsContentOut(t *testing.T) {
	const content = "# Skill\n\nDo the thing.\n"
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"name":"a/b","version":"1.2.0","content":"# Skill\n\nDo the thing.\n","contentHash":"v2:abc123"}`
	})
	path := filepath.Join(t.TempDir(), "SKILL.md")
	code, stdout, stderr := runCLI(t, app, "", "skills", "content", "a/b", "--out", path)
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	payload, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read content file: %v", err)
	}
	if string(payload) != content {
		t.Fatalf("content file = %q", payload)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat content file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %o, want 600", perm)
	}
	sum := sha256.Sum256([]byte(content))
	mustContain(t, stdout, hex.EncodeToString(sum[:]), "sha256 row")
	mustNotContain(t, stdout, "Do the thing.", "content must not be echoed with --out")
}

func TestSkillsContentOutWithJSONFormat(t *testing.T) {
	const content = "# Skill\n"
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"name":"a/b","version":"1.2.0","content":"# Skill\n","contentHash":"v2:abc123"}`
	})
	path := filepath.Join(t.TempDir(), "SKILL.md")
	code, stdout, stderr := runCLI(t, app, "", "skills", "content", "a/b", "--out", path, "-o", "json")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("--out must still write the file in json mode: %v", err)
	}
	mustContain(t, stdout, `"sha256"`, "digest reported")
	mustContain(t, stdout, `"serverHash": "v2:abc123"`, "server hash reported")
}

func TestSkillsContentOutPreflight(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"content":"x"}`
	})
	code, _, stderr := runCLI(t, app, "", "skills", "content", "a/b",
		"--out", filepath.Join(t.TempDir(), "missing", "SKILL.md"))
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("path validation must run before the API call")
	}
}

func TestSkillsFiles(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"entries":[{"path":"SKILL.md","type":"file","size":120},
		  {"path":"scripts","type":"directory","size":0}]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "skills", "files", "a/b")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if got := log.snapshot()[0].Path; got != "/api/apps/skills/skills/a/b/files" {
		t.Fatalf("path = %s", got)
	}
	for _, want := range []string{"SKILL.md", "file", "120", "scripts", "directory"} {
		mustContain(t, stdout, want, "files table")
	}
}

func TestSkillsDownload(t *testing.T) {
	const payload = "tarball-bytes"
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, payload
	})
	path := filepath.Join(t.TempDir(), "a-b.tar.gz")
	code, stdout, stderr := runCLI(t, app, "", "skills", "download", "a/b", "--out", path)
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if got := log.snapshot()[0].Path; got != "/api/apps/skills/skills/a/b/download" {
		t.Fatalf("path = %s", got)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read download: %v", err)
	}
	if string(written) != payload {
		t.Fatalf("download = %q", written)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat download: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %o, want 600", perm)
	}
	sum := sha256.Sum256([]byte(payload))
	mustContain(t, stdout, hex.EncodeToString(sum[:]), "sha256 row")
	mustContain(t, stdout, "13", "byte size row")

	code, stdout, _ = runCLI(t, app, "", "skills", "download", "a/b", "--out", path, "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d", code)
	}
	mustContain(t, stdout, `"size": 13`, "json size")
	mustContain(t, stdout, hex.EncodeToString(sum[:]), "json sha256")
}

func TestSkillsDownloadRequiresOut(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, "x"
	})
	code, _, stderr := runCLI(t, app, "", "skills", "download", "a/b")
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("request must not fire without --out")
	}
	mustContain(t, stderr, "--out", "usage hint")
}

func TestSkillsDownloadFailureLeavesNoFile(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusNotFound, appErrorBody("E_NOT_FOUND", "技能不存在")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "a-b.tar.gz")
	code, _, stderr := runCLI(t, app, "", "skills", "download", "a/b", "--out", path)
	if code != 1 {
		t.Fatalf("exit = %d, want 1\nstderr=%s", code, stderr)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("failed download must not create the target file (err=%v)", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("temp files left behind: %v", entries)
	}
}

func TestSkillsInbox(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{
		  "pendingPublish":[{"name":"x/y","version":"0.1.0","description":"scanned skill","deliveryClass":"t2-contextual","tags":{"domains":["fde2e.com"]},"state":"scanned","updatedAt":"2026-11-10T00:00:00Z"}],
		  "feedback":[{"id":3,"status":"new","message":"please add x","createdAt":"2026-11-09T00:00:00Z","kind":"feature","skillName":"a/b"}],
		  "miss":[{"domain":"docs.python.org","count":5,"lastAt":"2026-11-08T00:00:00Z"}],
		  "degraded":[]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "skills", "inbox")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if got := log.snapshot()[0].Path; got != "/api/apps/skills/inbox" {
		t.Fatalf("path = %s", got)
	}
	for _, want := range []string{"待发布", "x/y", "新反馈", "please add x", "缺口榜", "docs.python.org"} {
		mustContain(t, stdout, want, "inbox sections")
	}
	mustNotContain(t, stderr, "降级", "no degraded warning when everything loaded")
}

func TestSkillsInboxDegraded(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"pendingPublish":[],"feedback":[],"miss":[],"degraded":["feedback","miss"]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "skills", "inbox")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "feedback", "degraded block names")
	mustContain(t, stderr, "降级", "degraded warning")
	mustContain(t, stdout, "（无）", "empty sections")
}

func TestSkillsActivity(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[{"id":9,"ts":"2026-11-11T00:00:00Z","type":"download",
		  "detail":{},"actor":"system","skillId":"a/b","source":"webui","count":3}],
		  "total":1,"page":1,"pageSize":20,"filtered":true}`
	})
	code, stdout, stderr := runCLI(t, app, "", "skills", "activity",
		"--type", "download", "--skill", "a/b", "--page", "1", "--page-size", "20")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Path != "/api/apps/skills/activity" {
		t.Fatalf("path = %s", call.Path)
	}
	for key, want := range map[string]string{
		"type": "download", "skill": "a/b", "page": "1", "page_size": "20",
	} {
		if got := call.Query.Get(key); got != want {
			t.Fatalf("query %s = %q, want %q", key, got, want)
		}
	}
	for _, want := range []string{"2026-11-11T00:00:00Z", "download", "a/b", "system", "3"} {
		mustContain(t, stdout, want, "activity table")
	}
	mustContain(t, stderr, "BFF 侧执行", "filtered hint")
}

func TestSkillsNetwork(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{
		  "node":{"ok":true,"service":"skills.fde2e.com","originPeer":"fde2e",
		    "publicKey":"ed25519:AAAA","keyFingerprint":"sha256:abc","algorithm":"ed25519",
		    "ts":"2026-11-11T00:00:00Z"},
		  "peers":[{"peerKey":"peer-1","policyConfigured":true,"lastSeenAt":"2026-11-11T00:00:00Z"}],
		  "nodeDegraded":false,"peersDegraded":false}`
	})
	code, stdout, stderr := runCLI(t, app, "", "skills", "network")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if got := log.snapshot()[0].Path; got != "/api/apps/skills/network" {
		t.Fatalf("path = %s", got)
	}
	for _, want := range []string{"节点身份", "skills.fde2e.com", "sha256:abc", "对等节点", "peer-1"} {
		mustContain(t, stdout, want, "network sections")
	}
}

func TestSkillsNetworkDegraded(t *testing.T) {
	app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"node":{"ok":false,"service":"","originPeer":"","publicKey":"","keyFingerprint":"","algorithm":"","ts":""},
		  "peers":[],"nodeDegraded":true,"peersDegraded":true}`
	})
	code, _, stderr := runCLI(t, app, "", "skills", "network")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	mustContain(t, stderr, "节点身份读取降级", "node degraded")
	mustContain(t, stderr, "对等节点列表读取降级", "peers degraded")
}
