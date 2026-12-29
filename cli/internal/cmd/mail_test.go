package cmd

// Mail command tests: request shapes for the Webmail BFF and the admin control
// plane. These pin that the CLI never sends an account selector, that the
// scope-sensitive commands hit the documented operation, and that the send
// command is confirmation-gated.

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
)

type mailRecorder struct {
	mu       sync.Mutex
	requests []mailRecordedRequest
}

type mailRecordedRequest struct {
	Method         string
	Path           string
	Query          string
	Body           string
	ContentType    string
	IdempotencyKey string
}

func (r *mailRecorder) handler(t *testing.T, body string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.requests = append(r.requests, mailRecordedRequest{
			Method:         req.Method,
			Path:           req.URL.Path,
			Query:          req.URL.RawQuery,
			Body:           readBody(t, req),
			ContentType:    req.Header.Get("Content-Type"),
			IdempotencyKey: req.Header.Get("Idempotency-Key"),
		})
		r.mu.Unlock()
		writeJSON(w, http.StatusOK, body)
	})
}

func (r *mailRecorder) last(t *testing.T) mailRecordedRequest {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.requests) == 0 {
		t.Fatal("no mail request reached the server")
	}
	return r.requests[len(r.requests)-1]
}

func readBody(t *testing.T, req *http.Request) string {
	t.Helper()
	if req.Body == nil {
		return ""
	}
	payload, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	return string(payload)
}

func TestMailInboxAndListRequestShape(t *testing.T) {
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t, `{"address":"alice@fde2e.com","status":"active","identity":{"email":"alice@fde2e.com"}}`))

	code, stdout, stderr := runCLI(t, app, "", "mail", "inbox")
	if code != 0 {
		t.Fatalf("inbox exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "alice@fde2e.com", "inbox address")
	last := recorder.last(t)
	if last.Method != http.MethodGet || last.Path != "/api/mail/webmail/session" {
		t.Fatalf("inbox request = %s %s", last.Method, last.Path)
	}
	if strings.Contains(last.Query, "accountId") {
		t.Fatalf("inbox sent an account selector: %s", last.Query)
	}

	recorder = &mailRecorder{}
	app, _ = apiTestApp(t, recorder.handler(t, `{"items":[{"id":"e1","subject":"Hello","receivedAt":"2026-12-01T10:00:00Z","keywords":{"$seen":true},"from":[{"email":"bob@example.com"}]}],"total":1}`))
	code, stdout, stderr = runCLI(t, app, "", "mail", "list", "--unread", "--limit", "5")
	if code != 0 {
		t.Fatalf("list exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "Hello", "list subject")
	last = recorder.last(t)
	if last.Path != "/api/mail/webmail/emails" {
		t.Fatalf("list path = %s", last.Path)
	}
	if !strings.Contains(last.Query, "unread=1") || !strings.Contains(last.Query, "limit=5") {
		t.Fatalf("list query = %s", last.Query)
	}
}

func TestMailReadWritesBodyToFile(t *testing.T) {
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t,
		`{"id":"e1","subject":"Weekly","text":"plain body","html":"<p>html body</p>","from":[{"email":"bob@example.com"}]}`))
	destination := app.configPathForTest(t) + ".txt"

	code, stdout, stderr := runCLI(t, app, "", "mail", "read", "e1", "--out", destination)
	if code != 0 {
		t.Fatalf("read exit = %d\nstderr=%s", code, stderr)
	}
	payload, err := readFileString(destination)
	if err != nil {
		t.Fatalf("read output file: %v", err)
	}
	if payload != "plain body" {
		t.Fatalf("output file = %q, want plain text body", payload)
	}
	if strings.Contains(stdout, "plain body") {
		t.Fatalf("read printed the body while --out was set:\n%s", stdout)
	}
	last := recorder.last(t)
	if last.Path != "/api/mail/webmail/emails/e1" {
		t.Fatalf("read path = %s", last.Path)
	}
}

func TestMailSendRequiresYesAndPostsRecipients(t *testing.T) {
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t, `{"sent":true,"emailId":"e9","submissionId":"s9"}`))
	app.IsTerminal = func() bool { return false }

	// Without --yes on a non-interactive stdin the send is refused before any
	// network call.
	refusedCode, _, refusedStderr := runCLI(t, app, "", "mail", "send", "--to", "bob@example.com", "--subject", "Hi", "--text", "body")
	if refusedCode != 2 {
		t.Fatalf("send without --yes exit = %d, want 2\nstderr=%s", refusedCode, refusedStderr)
	}
	if !strings.Contains(refusedStderr, "--yes") {
		t.Fatalf("send refusal missing --yes hint:\n%s", refusedStderr)
	}
	if len(recorder.requests) != 0 {
		t.Fatalf("send without --yes reached the server: %+v", recorder.requests)
	}

	code, stdout, stderr := runCLI(t, app, "", "mail", "send", "--to", "Bob <bob@example.com>",
		"--subject", "Hi", "--text", "body", "--yes")
	if code != 0 {
		t.Fatalf("send exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "e9", "send email id")
	last := recorder.last(t)
	if last.Method != http.MethodPost || last.Path != "/api/mail/webmail/send" {
		t.Fatalf("send request = %s %s", last.Method, last.Path)
	}
	if !strings.Contains(last.Body, `"name":"Bob"`) || !strings.Contains(last.Body, `"email":"bob@example.com"`) {
		t.Fatalf("send body = %s", last.Body)
	}
	if strings.Contains(last.Body, "accountId") {
		t.Fatalf("send body selected an account: %s", last.Body)
	}
}

func TestMailSendGeneratesDefaultIdempotencyKey(t *testing.T) {
	// The server rejects a submission without requestId/Idempotency-Key
	// (400 E_WEBMAIL_INVALID), so a bare `hive mail send` must still carry one.
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t, `{"sent":true,"emailId":"e9","submissionId":"s9"}`))
	app.IsTerminal = func() bool { return false }

	code, _, stderr := runCLI(t, app, "", "mail", "send", "--to", "bob@example.com",
		"--subject", "Hi", "--text", "body", "--yes")
	if code != 0 {
		t.Fatalf("send exit = %d\nstderr=%s", code, stderr)
	}
	first := recorder.last(t)
	if first.Path != "/api/mail/webmail/send" {
		t.Fatalf("send path = %s", first.Path)
	}
	key := sendBodyRequestID(t, first.Body)
	if key == "" {
		t.Fatalf("send body has no generated requestId: %s", first.Body)
	}
	if first.IdempotencyKey != "" {
		t.Fatalf("CLI sent an Idempotency-Key header without being asked: %q", first.IdempotencyKey)
	}
	if len(key) > 128 {
		t.Fatalf("generated requestId is %d bytes, server limit is 128", len(key))
	}
	for _, r := range key {
		if r < 0x21 || r > 0x7e {
			t.Fatalf("generated requestId has a non-printable character: %q", key)
		}
	}

	// Every invocation must mint a fresh key; otherwise two unrelated sends
	// would collide into one server-side idempotency record.
	code, _, stderr = runCLI(t, app, "", "mail", "send", "--to", "bob@example.com",
		"--subject", "Hi", "--text", "body", "--yes")
	if code != 0 {
		t.Fatalf("second send exit = %d\nstderr=%s", code, stderr)
	}
	second := recorder.last(t)
	if next := sendBodyRequestID(t, second.Body); next == key || next == "" {
		t.Fatalf("second send requestId = %q, want a fresh non-empty key (first was %q)", next, key)
	}
}

func TestMailSendExplicitRequestIDIsSentVerbatim(t *testing.T) {
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t, `{"sent":true,"emailId":"e9","submissionId":"s9"}`))
	app.IsTerminal = func() bool { return false }

	code, _, stderr := runCLI(t, app, "", "mail", "send", "--to", "bob@example.com",
		"--subject", "Hi", "--text", "body", "--request-id", "retry-key-001", "--yes")
	if code != 0 {
		t.Fatalf("send exit = %d\nstderr=%s", code, stderr)
	}
	last := recorder.last(t)
	if got := sendBodyRequestID(t, last.Body); got != "retry-key-001" {
		t.Fatalf("send body requestId = %q, want the explicit retry-key-001", got)
	}
	if last.IdempotencyKey != "" {
		t.Fatalf("--request-id must not also set the header, got %q", last.IdempotencyKey)
	}
}

func TestMailSendIdempotencyKeyUsesHeader(t *testing.T) {
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t, `{"sent":true,"emailId":"e9","submissionId":"s9"}`))
	app.IsTerminal = func() bool { return false }

	code, _, stderr := runCLI(t, app, "", "mail", "send", "--to", "bob@example.com",
		"--subject", "Hi", "--text", "body", "--idempotency-key", "header-key-001", "--yes")
	if code != 0 {
		t.Fatalf("send exit = %d\nstderr=%s", code, stderr)
	}
	last := recorder.last(t)
	if last.IdempotencyKey != "header-key-001" {
		t.Fatalf("Idempotency-Key header = %q, want header-key-001", last.IdempotencyKey)
	}
	// The header already satisfies the server, so the CLI must not mint a
	// second key that would contradict it.
	if bodyKey := sendBodyRequestID(t, last.Body); bodyKey != "" {
		t.Fatalf("send body carries requestId %q alongside --idempotency-key", bodyKey)
	}
}

func TestMailSendIdempotencyKeyKeepsExplicitRequestID(t *testing.T) {
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t, `{"sent":true,"emailId":"e9","submissionId":"s9"}`))
	app.IsTerminal = func() bool { return false }

	code, _, stderr := runCLI(t, app, "", "mail", "send", "--to", "bob@example.com",
		"--subject", "Hi", "--text", "body", "--request-id", "body-key-001",
		"--idempotency-key", "header-key-002", "--yes")
	if code != 0 {
		t.Fatalf("send exit = %d\nstderr=%s", code, stderr)
	}
	last := recorder.last(t)
	if last.IdempotencyKey != "header-key-002" {
		t.Fatalf("Idempotency-Key header = %q, want header-key-002", last.IdempotencyKey)
	}
	if got := sendBodyRequestID(t, last.Body); got != "body-key-001" {
		t.Fatalf("explicit --request-id was not preserved in the body: %q", got)
	}
}

// sendBodyRequestID decodes the send body and returns its requestId field.
func sendBodyRequestID(t *testing.T, body string) string {
	t.Helper()
	var payload struct {
		RequestID string `json:"requestId"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("decode send body: %v (body=%s)", err, body)
	}
	return payload.RequestID
}

func TestMailAttachUsesRawContentType(t *testing.T) {
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t, `{"blobId":"b1","name":"note.txt","type":"text/plain","size":5}`))
	path := app.configPathForTest(t) + ".txt"
	if err := writeFileString(path, "hello"); err != nil {
		t.Fatalf("write attachment: %v", err)
	}

	code, stdout, stderr := runCLI(t, app, "", "mail", "attach", path)
	if code != 0 {
		t.Fatalf("attach exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "b1", "attach blob id")
	last := recorder.last(t)
	if last.Method != http.MethodPost || last.Path != "/api/mail/webmail/attachments" {
		t.Fatalf("attach request = %s %s", last.Method, last.Path)
	}
	if !strings.Contains(last.Query, "type=text%2Fplain") && !strings.Contains(last.Query, "type=text/plain") {
		t.Fatalf("attach query = %s", last.Query)
	}
	if last.ContentType != "text/plain; charset=utf-8" && last.ContentType != "text/plain" {
		t.Fatalf("attach content type = %s", last.ContentType)
	}
	if last.Body != "hello" {
		t.Fatalf("attach body = %q", last.Body)
	}
}

func TestMailAttachmentDownloadsToFile(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/api/mail/webmail/attachments" {
			t.Errorf("attachment path = %s", req.URL.Path)
		}
		if !strings.Contains(req.URL.RawQuery, "blobId=b1") {
			t.Errorf("attachment query = %s", req.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("attachment-bytes"))
	}))
	destination := app.configPathForTest(t) + ".bin"

	code, stdout, stderr := runCLI(t, app, "", "mail", "attachment", "b1", "--out", destination)
	if code != 0 {
		t.Fatalf("attachment exit = %d\nstderr=%s", code, stderr)
	}
	payload, err := readFileString(destination)
	if err != nil {
		t.Fatalf("read attachment: %v", err)
	}
	if payload != "attachment-bytes" {
		t.Fatalf("attachment content = %q", payload)
	}
	info, err := os.Stat(destination)
	if err != nil {
		t.Fatalf("stat attachment: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("attachment mode = %v, want 0600", info.Mode().Perm())
	}
	if strings.Contains(stdout, "attachment-bytes") {
		t.Fatalf("attachment binary leaked to stdout:\n%s", stdout)
	}
	mustContain(t, stdout, "SHA256", "download digest")
}

func TestMailAttachmentRequiresOut(t *testing.T) {
	app, _ := apiTestApp(t, http.NotFoundHandler())
	code, _, stderr := runCLI(t, app, "", "mail", "attachment", "b1")
	if code != 2 {
		t.Fatalf("attachment without --out exit = %d, want 2\nstderr=%s", code, stderr)
	}
}

func TestMailAdminMailboxesListIsAdminAudience(t *testing.T) {
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t,
		`{"total":1,"page":1,"pageSize":20,"items":[{"id":"m1","address":"alice@fde2e.com","status":"active","ownerType":"account"}]}`))
	code, stdout, stderr := runCLI(t, app, "", "mail", "admin", "mailboxes", "list", "--status", "active")
	if code != 0 {
		t.Fatalf("admin mailboxes exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "alice@fde2e.com", "admin mailbox row")
	last := recorder.last(t)
	if last.Path != "/api/admin/mailboxes" || !strings.Contains(last.Query, "status=active") {
		t.Fatalf("admin list request = %s?%s", last.Path, last.Query)
	}
}

func TestMailAdminCreateRejectsAgentOwnerType(t *testing.T) {
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t,
		`{"mailbox":{"id":"m1","address":"a@fde2e.com","status":"pending","ownerType":"account","ownerAccountId":"acct-1"}}`))
	app.IsTerminal = func() bool { return false }

	// The removed agent owner type is refused locally with a usage error and
	// never reaches the API (server also answers 400 for ownerType=agent).
	code, _, stderr := runCLI(t, app, "", "mail", "admin", "mailboxes", "create",
		"--owner-type", "agent", "--owner-account-id", "acct-1", "--yes")
	if code != 2 {
		t.Fatalf("owner-type agent exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if len(recorder.requests) != 0 {
		t.Fatalf("owner-type agent reached the API: %+v", recorder.requests)
	}
	// --owner-ref flag was removed entirely.
	code, _, stderr = runCLI(t, app, "", "mail", "admin", "mailboxes", "create",
		"--owner-type", "account", "--owner-ref", "agent-1", "--yes")
	if code != 2 {
		t.Fatalf("owner-ref flag exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if len(recorder.requests) != 0 {
		t.Fatalf("removed --owner-ref still reached the API: %+v", recorder.requests)
	}
	// Positive: account owner posts ownerType=account + ownerAccountId and no ownerRef.
	code, _, stderr = runCLI(t, app, "", "mail", "admin", "mailboxes", "create",
		"--owner-type", "account", "--owner-account-id", "acct-1", "--yes")
	if code != 0 {
		t.Fatalf("create account mailbox exit = %d\nstderr=%s", code, stderr)
	}
	last := recorder.last(t)
	if last.Method != http.MethodPost || last.Path != "/api/admin/mailboxes" {
		t.Fatalf("create request = %s %s", last.Method, last.Path)
	}
	if !strings.Contains(last.Body, `"ownerType":"account"`) || !strings.Contains(last.Body, `"ownerAccountId":"acct-1"`) {
		t.Fatalf("create body = %s", last.Body)
	}
	if strings.Contains(last.Body, "ownerRef") || strings.Contains(last.Body, `"agent"`) {
		t.Fatalf("create body leaked removed agent fields: %s", last.Body)
	}
}

func TestMailAdminListRejectsAgentOwnerType(t *testing.T) {
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t, `{"total":0,"items":[]}`))
	code, _, stderr := runCLI(t, app, "", "mail", "admin", "mailboxes", "list", "--owner-type", "agent")
	if code != 2 {
		t.Fatalf("list --owner-type agent exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if len(recorder.requests) != 0 {
		t.Fatalf("list --owner-type agent reached API: %+v", recorder.requests)
	}
}

func TestMailAdminListOutputOmitsLegacyFields(t *testing.T) {
	recorder := &mailRecorder{}
	app, _ := apiTestApp(t, recorder.handler(t,
		`{"id":"m1","address":"alice@fde2e.com","status":"active","ownerType":"account","ownerAccountId":"acct-1","ownerUsername":"alice"}`))
	code, stdout, stderr := runCLI(t, app, "", "mail", "admin", "mailboxes", "get", "m1")
	if code != 0 {
		t.Fatalf("admin mailbox get exit = %d\nstderr=%s", code, stderr)
	}
	if strings.Contains(stdout, "agent") || strings.Contains(stdout, "ownerRef") || strings.Contains(stdout, "passwordFollowsHive") {
		t.Fatalf("mailbox output leaked removed fields:\n%s", stdout)
	}
	mustContain(t, stdout, "alice", "owner username")
}

func TestMailGenerationMetadata(t *testing.T) {
	// The generated table must expose the mail commands with their audiences;
	// this guards against a metadata regression without re-running the
	// full OpenAPI scan.
	var sawSend, sawAdmin, sawInbox bool
	for _, row := range generatedOperations {
		switch row.Command {
		case "hive mail send":
			sawSend = true
			if row.Audience != "user" || !row.Destructive {
				t.Errorf("hive mail send audience=%s destructive=%v, want user/true", row.Audience, row.Destructive)
			}
		case "hive mail admin mailboxes list":
			sawAdmin = true
			if row.Audience != "admin" {
				t.Errorf("admin mail command audience = %s, want admin", row.Audience)
			}
		case "hive mail inbox":
			sawInbox = true
			if row.Audience != "user" {
				t.Errorf("inbox audience = %s, want user", row.Audience)
			}
		}
	}
	if !sawSend || !sawAdmin || !sawInbox {
		t.Fatalf("generated table missing mail commands: send=%v admin=%v inbox=%v", sawSend, sawAdmin, sawInbox)
	}
}

func readFileString(path string) (string, error) {
	payload, err := os.ReadFile(path)
	return string(payload), err
}

func writeFileString(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}
