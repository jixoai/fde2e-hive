package cmd

import (
	"net/http"
	"strings"
	"testing"
)

func TestTokenAPIMembersListAndGetWire(t *testing.T) {
	var seenMethod, seenPath, seenQuery string
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod, seenPath, seenQuery = r.Method, r.URL.Path, r.URL.RawQuery
		switch r.URL.Path {
		case "/api/token-api/members":
			writeJSON(w, http.StatusOK, `{"items":[{"id":"m-1","name":"Alice","kind":"member","status":"active","maxDevices":3,"deviceCount":1,"onlineCount":1,"member":{"accountId":"acct-9","username":"alice","displayName":"Alice Example"}}]}`)
		case "/api/token-api/members/m-1":
			writeJSON(w, http.StatusOK, `{"member":{"id":"m-1","name":"Alice","kind":"member","status":"active","maxDevices":3,"deviceCount":1,"onlineCount":0,"member":{"accountId":"acct-9","username":"alice","displayName":"Alice Example"},"devices":[]}}`)
		default:
			http.NotFound(w, r)
		}
	}))

	code, stdout, stderr := runCLI(t, app, "", "token-api", "members", "list", "--all")
	if code != 0 {
		t.Fatalf("list exit = %d stderr=%s", code, stderr)
	}
	if seenMethod != http.MethodGet || seenPath != "/api/token-api/members" || seenQuery != "all=1" {
		t.Fatalf("list wire = %s %s?%s", seenMethod, seenPath, seenQuery)
	}
	mustContain(t, stdout, "m-1", "stdout")
	mustContain(t, stdout, "Alice", "stdout")
	mustContain(t, stdout, "alice", "stdout")
	mustContain(t, stdout, "1/3", "stdout")

	code, stdout, stderr = runCLI(t, app, "", "token-api", "members", "get", "m-1", "-o", "json")
	if code != 0 {
		t.Fatalf("get exit = %d stderr=%s", code, stderr)
	}
	mustContain(t, stdout, `"username": "alice"`, "json stdout")
}

func TestTokenAPIMembersCreateUpdateWire(t *testing.T) {
	var seenMethod, seenPath string
	var body map[string]any
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod, seenPath = r.Method, r.URL.Path
		body = readJSONBody(t, r)
		if r.Method == http.MethodPost {
			writeJSON(w, http.StatusCreated, `{"member":{"id":"m-2","name":"Bob","kind":"member","status":"active","maxDevices":5,"member":{"accountId":"acct-7","username":"bob","displayName":"Bob"}}}`)
			return
		}
		writeJSON(w, http.StatusOK, `{"member":{"id":"m-2","name":"Bob B","kind":"member","status":"active","maxDevices":4,"member":{"accountId":"acct-7","username":"bob","displayName":"Bob"}}}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "token-api", "members", "create", "--username", "Bob", "--name", "Bob", "--max-devices", "5")
	if code != 0 {
		t.Fatalf("create exit = %d stderr=%s", code, stderr)
	}
	if seenMethod != http.MethodPost || seenPath != "/api/token-api/members" {
		t.Fatalf("create wire = %s %s", seenMethod, seenPath)
	}
	if body["username"] != "Bob" || body["name"] != "Bob" || body["maxDevices"] != float64(5) {
		t.Fatalf("create body = %#v", body)
	}
	mustContain(t, stdout, "m-2", "stdout")
	mustContain(t, stdout, "bob", "stdout")

	code, _, stderr = runCLI(t, app, "", "token-api", "members", "update", "m-2", "--name", "Bob B", "--max-devices", "4")
	if code == 0 {
		t.Fatal("update without --yes should be refused")
	}
	mustContain(t, stderr, "--yes", "refusal")

	code, stdout, stderr = runCLI(t, app, "", "token-api", "members", "update", "m-2", "--name", "Bob B", "--max-devices", "4", "--yes")
	if code != 0 {
		t.Fatalf("update exit = %d stderr=%s", code, stderr)
	}
	if seenMethod != http.MethodPatch || seenPath != "/api/token-api/members/m-2" {
		t.Fatalf("update wire = %s %s", seenMethod, seenPath)
	}
	if body["name"] != "Bob B" || body["maxDevices"] != float64(4) {
		t.Fatalf("update body = %#v", body)
	}
	mustContain(t, stdout, "Bob B", "stdout")
}

func TestTokenAPIMembersCreateRequiresUsername(t *testing.T) {
	app, _ := apiTestApp(t, http.NotFoundHandler())
	code, _, stderr := runCLI(t, app, "", "token-api", "members", "create")
	if code == 0 {
		t.Fatal("expected usage failure without --username")
	}
	if !strings.Contains(stderr, "username") {
		t.Fatalf("stderr should mention --username:\n%s", stderr)
	}
}

func TestTokenAPIMembersLifecycleWires(t *testing.T) {
	cases := []struct {
		args     []string
		method   string
		path     string
		contains string
	}{
		{[]string{"members", "revoke", "m-1", "--yes"}, http.MethodPost, "/api/token-api/members/m-1/revoke", "revoked"},
		{[]string{"members", "restore", "m-1"}, http.MethodPost, "/api/token-api/members/m-1/restore", "active"},
		{[]string{"members", "delete", "m-1", "--yes"}, http.MethodDelete, "/api/token-api/members/m-1", "已删除成员访问"},
		{[]string{"members", "devices-delete", "m-1", "device-1", "--yes"}, http.MethodDelete, "/api/token-api/members/m-1/devices/device-1", "已解绑成员设备"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var seenMethod, seenPath string
			app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seenMethod, seenPath = r.Method, r.URL.Path
				if r.Method == http.MethodDelete && !strings.Contains(r.URL.Path, "devices") {
					writeJSON(w, http.StatusOK, `{"ok":true}`)
					return
				}
				if strings.Contains(r.URL.Path, "devices") {
					writeJSON(w, http.StatusOK, `{"ok":true}`)
					return
				}
				status := "active"
				if strings.HasSuffix(r.URL.Path, "/revoke") {
					status = "revoked"
				}
				writeJSON(w, http.StatusOK, `{"member":{"id":"m-1","name":"Alice","kind":"member","status":"`+status+`"}}`)
			}))
			args := append([]string{"token-api"}, tc.args...)
			code, stdout, stderr := runCLI(t, app, "", args...)
			if code != 0 {
				t.Fatalf("exit = %d stderr=%s", code, stderr)
			}
			if seenMethod != tc.method || seenPath != tc.path {
				t.Fatalf("wire = %s %s, want %s %s", seenMethod, seenPath, tc.method, tc.path)
			}
			mustContain(t, stdout, tc.contains, "stdout")
		})
	}
}
