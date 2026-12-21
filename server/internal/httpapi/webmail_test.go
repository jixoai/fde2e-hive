package httpapi_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

func TestWebmailAccountBindingAndSession(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "wm" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)

	// Anonymous request is rejected before any account lookup.
	res := env.do(t, http.MethodGet, "/api/mail/webmail/session", "", nil)
	if res.status != http.StatusUnauthorized {
		t.Fatalf("anonymous session status = %d, want 401 (body %s)", res.status, res.body)
	}

	accountID := seedAccount(t, pool, accountSeed{Username: "wm" + suffix, Password: "webmail password 123"})
	loginOK(t, env, "wm"+suffix, "webmail password 123")

	// No mailbox: readable 404 and zero engine calls.
	res = env.do(t, http.MethodGet, "/api/mail/webmail/session", "", nil)
	if res.status != http.StatusNotFound {
		t.Fatalf("no-mailbox status = %d, want 404 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_MAILBOX_MISSING" {
		t.Errorf("no-mailbox code = %v, want E_WEBMAIL_MAILBOX_MISSING", code)
	}
	if calls := fake.callCount(); calls != 0 {
		t.Fatalf("engine calls without a mailbox = %d, want 0", calls)
	}

	// Pending mailbox: readable 409, still no engine call.
	seedWebmailMailbox(t, pool, accountID, address, "pending")
	res = env.do(t, http.MethodGet, "/api/mail/webmail/session", "", nil)
	if res.status != http.StatusConflict {
		t.Fatalf("pending mailbox status = %d, want 409 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_MAILBOX_PENDING" {
		t.Errorf("pending code = %v, want E_WEBMAIL_MAILBOX_PENDING", code)
	}
	if calls := fake.callCount(); calls != 0 {
		t.Fatalf("engine calls for pending mailbox = %d, want 0", calls)
	}

	// Active mailbox without mail.basic: readable 403, still no engine call.
	if _, err := pool.Exec(context.Background(), `UPDATE mailboxes SET status='active' WHERE address=$1`, address); err != nil {
		t.Fatalf("activate mailbox: %v", err)
	}
	res = env.do(t, http.MethodGet, "/api/mail/webmail/session", "", nil)
	if res.status != http.StatusForbidden {
		t.Fatalf("missing capability status = %d, want 403 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_FORBIDDEN" {
		t.Errorf("missing capability code = %v, want E_WEBMAIL_FORBIDDEN", code)
	}
	if calls := fake.callCount(); calls != 0 {
		t.Fatalf("engine calls without capability = %d, want 0", calls)
	}
	grantCapability(t, pool, accountID, "mail.basic", nil)

	// Session: address/quota/status/identity/roles, no-store.
	res = env.do(t, http.MethodGet, "/api/mail/webmail/session", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("session status = %d, body %s", res.status, res.body)
	}
	if res.header.Get("Cache-Control") != "no-store" {
		t.Errorf("session Cache-Control = %q, want no-store", res.header.Get("Cache-Control"))
	}
	session := decode(t, res.body)
	if session["address"] != address {
		t.Errorf("session address = %v, want %s", session["address"], address)
	}
	if session["followsHive"] != true || session["status"] != "active" {
		t.Errorf("session flags = %v", session)
	}
	quota, _ := session["quota"].(map[string]any)
	if quota["usedBytes"].(float64) != 1234 || quota["limitBytes"].(float64) != 536870912 {
		t.Errorf("session quota = %v", quota)
	}
	identity, _ := session["identity"].(map[string]any)
	if identity["email"] != address || identity["name"] == "" {
		t.Errorf("session identity = %v", identity)
	}
	roles, _ := session["roles"].(map[string]any)
	if roles["inbox"] != "inbox" || roles["drafts"] != "drafts" || roles["sent"] != "sent" {
		t.Errorf("session roles = %v", roles)
	}

	// Every engine request used the master-user token, never the admin alone.
	users := fake.authSnapshot()
	if len(users) == 0 {
		t.Fatal("no engine authentication recorded")
	}
	for _, user := range users {
		if user != fake.expectedUser() {
			t.Fatalf("engine auth user = %q, want %q", user, fake.expectedUser())
		}
	}

	res = env.do(t, http.MethodGet, "/api/mail/webmail/mailboxes", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("mailboxes status = %d, body %s", res.status, res.body)
	}
	mailboxes := decode(t, res.body)
	items, _ := mailboxes["items"].([]any)
	if len(items) != 5 {
		t.Fatalf("mailboxes items = %d, want 5 (%s)", len(items), res.body)
	}
	if mailboxes["state"] != "m1" {
		t.Errorf("mailboxes state = %v, want m1", mailboxes["state"])
	}

	res = env.do(t, http.MethodGet, "/api/mail/webmail/identities", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("identities status = %d, body %s", res.status, res.body)
	}
	identities := decode(t, res.body)
	identityItems, _ := identities["items"].([]any)
	if len(identityItems) != 1 {
		t.Fatalf("identities items = %d, want 1 (%s)", len(identityItems), res.body)
	}
	if entry := identityItems[0].(map[string]any); entry["email"] != address {
		t.Errorf("identity email = %v, want %s", entry["email"], address)
	}

	// A client-supplied account id is rejected instead of silently ignored.
	res = env.do(t, http.MethodGet, "/api/mail/webmail/emails?accountId=other", "", nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("accountId status = %d, want 400 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_INVALID" {
		t.Errorf("accountId code = %v, want E_WEBMAIL_INVALID", code)
	}
}

func TestWebmailReadKeywordsMove(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "rd" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "rd" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "rd"+suffix, "webmail password 123")

	fake.addEmail(&fakeEmail{
		ID: "e1", ThreadID: "t-e1", MailboxID: "inbox", Keywords: map[string]bool{},
		FromName: "Alice", FromEmail: "alice@example.com", ToEmail: address,
		Subject: "Hello invoice", Preview: "Body preview", Text: "Hello text",
		HTML: `<p onclick="alert(1)">Hello<script>alert(2)</script>` +
			`<img src="https://tracker.example/p.gif"><img src="cid:logo@x">` +
			`<a href="javascript:alert(3)">bad</a></p>`,
		Attachments: []fakeAttachment{
			{PartID: "1", BlobID: "blob-inline", Name: "logo.png", Type: "image/png", Size: 10, Disposition: "inline", CID: "logo@x"},
			{PartID: "2", BlobID: "blob-file", Name: "report.txt", Type: "text/plain", Size: 5, Disposition: "attachment"},
		},
	})

	// List + pagination + search.
	res := env.do(t, http.MethodGet, "/api/mail/webmail/emails?mailbox=inbox&limit=10", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("emails status = %d, body %s", res.status, res.body)
	}
	list := decode(t, res.body)
	items, _ := list["items"].([]any)
	if len(items) != 1 || list["total"].(float64) != 1 {
		t.Fatalf("emails = %s", res.body)
	}
	row := items[0].(map[string]any)
	if row["subject"] != "Hello invoice" || row["threadId"] != "t-e1" {
		t.Errorf("email row = %v", row)
	}
	if list["queryState"] != "q1" || list["state"] != "e1" {
		t.Errorf("list states = %v", list)
	}
	if res.header.Get("Cache-Control") != "no-store" {
		t.Errorf("emails Cache-Control = %q", res.header.Get("Cache-Control"))
	}

	res = env.do(t, http.MethodGet, "/api/mail/webmail/emails?search=invoice&limit=10", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("search status = %d, body %s", res.status, res.body)
	}
	if items, _ := decode(t, res.body)["items"].([]any); len(items) != 1 {
		t.Errorf("search items = %v, want 1", len(items))
	}

	// Detail: sanitized HTML, no raw script/remote image, cid rewritten.
	res = env.do(t, http.MethodGet, "/api/mail/webmail/emails/e1", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("detail status = %d, body %s", res.status, res.body)
	}
	detail := decode(t, res.body)
	html, _ := detail["html"].(string)
	for _, banned := range []string{"<script", "onclick", "javascript:"} {
		if strings.Contains(strings.ToLower(html), banned) {
			t.Errorf("detail HTML contains %q: %s", banned, html)
		}
	}
	if strings.Contains(html, ` src="https://tracker.example`) {
		t.Errorf("remote image src survived: %s", html)
	}
	if !strings.Contains(html, "data-blocked-src=") {
		t.Errorf("blocked image marker missing: %s", html)
	}
	if !strings.Contains(html, "/api/mail/webmail/attachments?") {
		t.Errorf("cid image was not rewritten: %s", html)
	}
	if detail["remoteImages"].(map[string]any)["blockedCount"].(float64) != 1 {
		t.Errorf("remoteImages = %v, want blockedCount=1", detail["remoteImages"])
	}
	remoteImages, _ := detail["remoteImages"].(map[string]any)
	if remoteImages["blockedCount"].(float64) != 1 || remoteImages["allowed"].(bool) {
		t.Errorf("remoteImages = %v, want blockedCount=1 allowed=false", remoteImages)
	}
	if text, _ := detail["text"].(string); text != "Hello text" {
		t.Errorf("text body = %q, want %q (bodyValues must be requested)", text, "Hello text")
	}
	attachments, _ := detail["attachments"].([]any)
	if len(attachments) != 2 {
		t.Fatalf("attachments = %d, want 2", len(attachments))
	}

	// Explicit opt-in keeps http(s) images and reports allowed=true.
	res = env.do(t, http.MethodGet, "/api/mail/webmail/emails/e1?remoteImages=1", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("detail remoteImages status = %d, body %s", res.status, res.body)
	}
	optedIn := decode(t, res.body)
	optedHTML, _ := optedIn["html"].(string)
	if !strings.Contains(optedHTML, ` src="/api/mail/webmail/images?url=https%3A%2F%2Ftracker.example%2Fp.gif"`) {
		t.Errorf("remote image was not rewritten to the BFF proxy: %s", optedHTML)
	}
	if strings.Contains(optedHTML, ` src="https://tracker.example`) {
		t.Errorf("opted-in HTML still points at the remote origin: %s", optedHTML)
	}
	optedRemote, _ := optedIn["remoteImages"].(map[string]any)
	if optedRemote["allowed"] != true || optedRemote["blockedCount"].(float64) != 0 {
		t.Errorf("opted-in remoteImages = %v, want allowed=true blockedCount=0", optedRemote)
	}

	// Cross-account/unknown id is a readable 404.
	res = env.do(t, http.MethodGet, "/api/mail/webmail/emails/not-in-this-account", "", nil)
	if res.status != http.StatusNotFound {
		t.Fatalf("unknown email status = %d, want 404 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_NOT_FOUND" {
		t.Errorf("unknown email code = %v", code)
	}

	// Keywords: only $seen/$flagged are accepted.
	res = env.do(t, http.MethodPost, "/api/mail/webmail/emails/e1/keywords", `{"keywords":{"$seen":true,"$flagged":true}}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("keywords status = %d, body %s", res.status, res.body)
	}
	email := fake.emailSnapshot("e1")
	if email == nil || !email.Keywords["$seen"] || !email.Keywords["$flagged"] {
		t.Errorf("keywords were not applied: %+v", email)
	}
	res = env.do(t, http.MethodPost, "/api/mail/webmail/emails/e1/keywords", `{"keywords":{"$draft":true}}`, nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("forbidden keyword status = %d, want 400 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_INVALID" {
		t.Errorf("forbidden keyword code = %v", code)
	}

	// Move to a known mailbox, then reject an unknown target.
	res = env.do(t, http.MethodPost, "/api/mail/webmail/emails/e1/move", `{"mailboxId":"trash"}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("move status = %d, body %s", res.status, res.body)
	}
	if email := fake.emailSnapshot("e1"); email == nil || email.MailboxID != "trash" {
		t.Errorf("move did not apply: %+v", email)
	}
	res = env.do(t, http.MethodPost, "/api/mail/webmail/emails/e1/move", `{"mailboxId":"missing"}`, nil)
	if res.status != http.StatusNotFound {
		t.Fatalf("move to missing status = %d, want 404 (body %s)", res.status, res.body)
	}

	// Thread view uses Thread/get and returns the thread's emails.
	res = env.do(t, http.MethodGet, "/api/mail/webmail/emails?thread=t-e1", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("thread status = %d, body %s", res.status, res.body)
	}
	if items, _ := decode(t, res.body)["items"].([]any); len(items) != 1 {
		t.Errorf("thread items = %v, want 1", len(items))
	}
}

func TestWebmailListAllMailAndKeywordFilters(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "lf" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "lf" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "lf"+suffix, "webmail password 123")

	fake.addEmail(&fakeEmail{ID: "e1", MailboxID: "inbox", Keywords: map[string]bool{}, Subject: "unread inbox"})
	fake.addEmail(&fakeEmail{ID: "e2", MailboxID: "junk", Keywords: map[string]bool{"$seen": true, "$flagged": true}, Subject: "starred junk"})
	fake.addEmail(&fakeEmail{ID: "e3", MailboxID: "inbox", Keywords: map[string]bool{"$seen": true}, Subject: "read inbox"})

	cases := []struct {
		query string
		want  int
	}{
		{"/api/mail/webmail/emails", 3},
		{"/api/mail/webmail/emails?mailbox=inbox", 2},
		{"/api/mail/webmail/emails?unread=1", 1},
		{"/api/mail/webmail/emails?starred=1", 1},
		{"/api/mail/webmail/emails?mailbox=inbox&unread=1", 1},
	}
	for _, tc := range cases {
		res := env.do(t, http.MethodGet, tc.query, "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("%s status = %d, body %s", tc.query, res.status, res.body)
		}
		items, _ := decode(t, res.body)["items"].([]any)
		if len(items) != tc.want {
			t.Errorf("%s items = %d, want %d (%s)", tc.query, len(items), tc.want, res.body)
		}
	}
}

func TestWebmailSendSentAndIdempotency(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "sn" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "sn" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "sn"+suffix, "webmail password 123")

	// Upload the attachment through the streaming raw endpoint.
	upload := env.doRaw(t, http.MethodPost, "/api/mail/webmail/attachments?name=a.txt&type=text/plain",
		[]byte("hello"), map[string]string{"Content-Type": "text/plain"})
	if upload.status != http.StatusOK {
		t.Fatalf("upload status = %d, body %s", upload.status, upload.body)
	}
	uploadBody := decode(t, upload.body)
	blobID, _ := uploadBody["blobId"].(string)
	if blobID == "" {
		t.Fatalf("upload returned no blob id: %s", upload.body)
	}

	sendBody := func(requestID string) string {
		return fmt.Sprintf(`{
			"requestId": %q,
			"to": [{"email": "bob@example.com"}],
			"cc": [{"email": "carol@example.com"}],
			"subject": "Hi",
			"text": "Hello",
			"attachments": [{"blobId": %q, "name": "a.txt", "type": "text/plain", "size": 5}]
		}`, requestID, blobID)
	}
	res := env.do(t, http.MethodPost, "/api/mail/webmail/send", sendBody("req-send-0001"), nil)
	if res.status != http.StatusOK {
		t.Fatalf("send status = %d, body %s", res.status, res.body)
	}
	sent := decode(t, res.body)
	if sent["sent"] != true || sent["duplicate"] != false {
		t.Errorf("send result = %v", sent)
	}
	if sent["emailId"] == "" || sent["submissionId"] == "" {
		t.Errorf("send ids missing: %v", sent)
	}
	delivery, _ := sent["deliveryStatus"].(map[string]any)
	bob, _ := delivery["bob@example.com"].(map[string]any)
	if !strings.Contains(fmt.Sprint(bob["smtpReply"]), "250") {
		t.Errorf("smtpReply = %v, want SMTP 250", bob["smtpReply"])
	}

	attempts, created := fake.submissionCounts()
	if attempts != 1 || created != 1 {
		t.Fatalf("submissions = %d/%d, want 1/1", attempts, created)
	}
	patches := fake.sentPatchesSnapshot()
	if len(patches) != 1 {
		t.Fatalf("sent patches = %d, want 1", len(patches))
	}
	patch := patches[0]
	if patch["mailboxIds/sent"] != true || patch["keywords/$sent"] != true {
		t.Errorf("sent patch missing Sent flags: %v", patch)
	}
	if value, ok := patch["keywords/$draft"]; !ok || value != nil {
		t.Errorf("sent patch must remove $draft: %v", patch)
	}
	if value, ok := patch["mailboxIds/drafts"]; !ok || value != nil {
		t.Errorf("sent patch must remove the drafts mailbox: %v", patch)
	}
	createdEmails := fake.createdEmailsSnapshot()
	if len(createdEmails) != 1 {
		t.Fatalf("created emails = %d, want 1", len(createdEmails))
	}
	if createdEmails[0]["attachments"] != 1 {
		t.Errorf("draft attachments = %v, want 1", createdEmails[0]["attachments"])
	}

	// Same idempotency key: cached result, no second submission.
	res = env.do(t, http.MethodPost, "/api/mail/webmail/send", sendBody("req-send-0001"), nil)
	if res.status != http.StatusOK {
		t.Fatalf("duplicate send status = %d, body %s", res.status, res.body)
	}
	duplicate := decode(t, res.body)
	if duplicate["duplicate"] != true || duplicate["sent"] != true {
		t.Errorf("duplicate send = %v", duplicate)
	}
	attempts, created = fake.submissionCounts()
	if attempts != 1 || created != 1 {
		t.Fatalf("duplicate submitted again: %d/%d", attempts, created)
	}

	var auditCount int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE account_id=$1::uuid AND event_type='mail.webmail.send'`, accountID,
	).Scan(&auditCount); err != nil {
		t.Fatalf("count send audits: %v", err)
	}
	if auditCount != 1 {
		t.Errorf("send audit rows = %d, want 1", auditCount)
	}

	// Transient Sent failures are retried; the submission is never repeated.
	fake.setFailSentUpdates(2)
	res = env.do(t, http.MethodPost, "/api/mail/webmail/send", sendBody("req-send-0002"), nil)
	if res.status != http.StatusOK || decode(t, res.body)["sent"] != true {
		t.Fatalf("transient sent failure send = %d %s", res.status, res.body)
	}
	attempts, created = fake.submissionCounts()
	if attempts != 2 || created != 2 {
		t.Fatalf("submissions after transient sent failure = %d/%d, want 2/2", attempts, created)
	}

	// Persistent Sent failure returns 200 with sent=false; retrying the same
	// request only repeats the Sent write.
	fake.setFailSentUpdates(-1)
	res = env.do(t, http.MethodPost, "/api/mail/webmail/send", sendBody("req-send-0003"), nil)
	if res.status != http.StatusOK {
		t.Fatalf("persistent sent failure status = %d, body %s", res.status, res.body)
	}
	partial := decode(t, res.body)
	if partial["sent"] != false || partial["sentError"] == "" {
		t.Errorf("partial send = %v", partial)
	}
	if attempts, created = fake.submissionCounts(); created != 3 {
		t.Fatalf("submission after partial send = %d/%d", attempts, created)
	}
	fake.setFailSentUpdates(0)
	res = env.do(t, http.MethodPost, "/api/mail/webmail/send", sendBody("req-send-0003"), nil)
	if res.status != http.StatusOK {
		t.Fatalf("sent retry status = %d, body %s", res.status, res.body)
	}
	retried := decode(t, res.body)
	if retried["sent"] != true || retried["duplicate"] != true {
		t.Errorf("sent retry = %v", retried)
	}
	if _, created = fake.submissionCounts(); created != 3 {
		t.Fatalf("sent retry created another submission: %d", created)
	}

	// Submission refusal maps to a readable E_WEBMAIL_SEND_FAILED.
	fake.setFailSubmission(true)
	res = env.do(t, http.MethodPost, "/api/mail/webmail/send", sendBody("req-send-0004"), nil)
	if res.status != http.StatusBadGateway {
		t.Fatalf("submission failure status = %d, want 502 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_SEND_FAILED" {
		t.Errorf("submission failure code = %v", code)
	}

	// Invalid recipient and missing idempotency key are 400s.
	res = env.do(t, http.MethodPost, "/api/mail/webmail/send",
		`{"requestId":"req-send-0005","to":[{"email":"not-an-email"}],"subject":"x","text":"x"}`, nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("invalid recipient status = %d, want 400 (body %s)", res.status, res.body)
	}
	res = env.do(t, http.MethodPost, "/api/mail/webmail/send",
		`{"to":[{"email":"bob@example.com"}],"subject":"x","text":"x"}`, nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("missing idempotency key status = %d, want 400 (body %s)", res.status, res.body)
	}

	var failAudit int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE account_id=$1::uuid AND event_type='mail.webmail.send.fail'`, accountID,
	).Scan(&failAudit); err != nil {
		t.Fatalf("count send failure audits: %v", err)
	}
	if failAudit == 0 {
		t.Error("submission failure was not audited")
	}
}

func TestWebmailDailySendLimit(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "dl" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnvWithDailyLimit(t, pool, fake, 2)
	accountID := seedAccount(t, pool, accountSeed{Username: "dl" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "dl"+suffix, "webmail password 123")

	body := func(requestID string) string {
		return fmt.Sprintf(`{"requestId":%q,"to":[{"email":"bob@example.com"}],"subject":"limit","text":"hi"}`, requestID)
	}

	// A failed submission releases the reserved slot.
	fake.setFailSubmission(true)
	res := env.do(t, http.MethodPost, "/api/mail/webmail/send", body("limit-1"), nil)
	if res.status != http.StatusBadGateway {
		t.Fatalf("failed send status = %d, body %s", res.status, res.body)
	}
	fake.setFailSubmission(false)

	for _, key := range []string{"limit-2", "limit-3"} {
		res = env.do(t, http.MethodPost, "/api/mail/webmail/send", body(key), nil)
		if res.status != http.StatusOK {
			t.Fatalf("send %s status = %d, body %s", key, res.status, res.body)
		}
	}

	res = env.do(t, http.MethodPost, "/api/mail/webmail/send", body("limit-4"), nil)
	if res.status != http.StatusTooManyRequests {
		t.Fatalf("over-limit status = %d, want 429 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_SEND_LIMIT" {
		t.Errorf("over-limit code = %v, want E_WEBMAIL_SEND_LIMIT", code)
	}
	if attempts, created := fake.submissionCounts(); created != 2 {
		t.Fatalf("engine submissions = %d/%d, want 2 created (limit must block before engine)", attempts, created)
	}

	res = env.do(t, http.MethodGet, "/api/mail/webmail/session", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("session status = %d, body %s", res.status, res.body)
	}
	quota, _ := decode(t, res.body)["sendQuota"].(map[string]any)
	if quota["limit"] != float64(2) || quota["used"] != float64(2) || quota["remaining"] != float64(0) {
		t.Errorf("sendQuota = %v, want limit=2 used=2 remaining=0", quota)
	}
	if quota["resetsAt"] == "" {
		t.Errorf("sendQuota resetsAt missing: %v", quota)
	}
}

func TestWebmailDraftSaveReplaceDelete(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "dr" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "dr" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "dr"+suffix, "webmail password 123")

	// Draft with no recipients must still be storable: the composer saves
	// while the user is still writing.
	res := env.do(t, http.MethodPost, "/api/mail/webmail/drafts",
		`{"subject":"半成品","text":"第一行"}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("create draft status = %d, body %s", res.status, res.body)
	}
	first := decode(t, res.body)
	firstID, _ := first["id"].(string)
	if firstID == "" || first["savedAt"] == "" {
		t.Fatalf("create draft response = %v", first)
	}
	created := fake.emailSnapshot(firstID)
	if created == nil || created.MailboxID != "drafts" || !created.Keywords["$draft"] {
		t.Fatalf("created draft = %+v", created)
	}
	if created.Text != "第一行" || created.FromEmail != address {
		t.Errorf("created draft body/from = %q/%q", created.Text, created.FromEmail)
	}

	// Replacing a draft creates a new snapshot and retires the old one
	// (JMAP content is immutable).
	res = env.do(t, http.MethodPost, "/api/mail/webmail/drafts",
		fmt.Sprintf(`{"draftId":%q,"to":[{"email":"bob@example.com"}],"subject":"完成","text":"第二行",
			"attachments":[{"blobId":"blob-1","name":"a.txt","type":"text/plain","size":5}]}`, firstID), nil)
	if res.status != http.StatusOK {
		t.Fatalf("replace draft status = %d, body %s", res.status, res.body)
	}
	second := decode(t, res.body)
	secondID, _ := second["id"].(string)
	if secondID == "" || secondID == firstID {
		t.Fatalf("replace draft ids = %v", second)
	}
	if fake.emailSnapshot(firstID) != nil {
		t.Error("replaced draft was not retired")
	}
	replaced := fake.emailSnapshot(secondID)
	if replaced == nil || replaced.Subject != "完成" || replaced.ToEmail != "bob@example.com" {
		t.Fatalf("replaced draft = %+v", replaced)
	}
	if len(replaced.Attachments) != 1 || replaced.Attachments[0].BlobID != "blob-1" {
		t.Errorf("replaced draft attachments = %+v", replaced.Attachments)
	}

	// Only drafts may be deleted through the draft endpoint.
	inbox := &fakeEmail{ID: "mail-inbox", ThreadID: "t-inbox", MailboxID: "inbox", Keywords: map[string]bool{}}
	fake.addEmail(inbox)
	res = env.do(t, http.MethodDelete, "/api/mail/webmail/drafts/mail-inbox", "", nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("delete non-draft status = %d, want 400 (body %s)", res.status, res.body)
	}
	if fake.emailSnapshot("mail-inbox") == nil {
		t.Error("non-draft email was destroyed")
	}

	res = env.do(t, http.MethodDelete, "/api/mail/webmail/drafts/"+secondID, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("delete draft status = %d, body %s", res.status, res.body)
	}
	if fake.emailSnapshot(secondID) != nil {
		t.Error("deleted draft still exists")
	}

	// Sending from a saved draft retires that draft after submission.
	res = env.do(t, http.MethodPost, "/api/mail/webmail/drafts",
		`{"subject":"待发送","text":"发送我"}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("create send draft status = %d, body %s", res.status, res.body)
	}
	sendDraftID, _ := decode(t, res.body)["id"].(string)
	res = env.do(t, http.MethodPost, "/api/mail/webmail/send",
		fmt.Sprintf(`{"requestId":"draft-send-0001","draftId":%q,"to":[{"email":"bob@example.com"}],
			"subject":"待发送","text":"发送我"}`, sendDraftID), nil)
	if res.status != http.StatusOK {
		t.Fatalf("send from draft status = %d, body %s", res.status, res.body)
	}
	if fake.emailSnapshot(sendDraftID) != nil {
		t.Error("sent-from draft was not retired")
	}

	// Invalid recipient input is rejected before any engine write.
	res = env.do(t, http.MethodPost, "/api/mail/webmail/drafts",
		`{"to":[{"email":"not-an-email"}],"subject":"x","text":"x"}`, nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("invalid draft recipient status = %d, want 400 (body %s)", res.status, res.body)
	}
}

func TestWebmailContactsCRUD(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "ct" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "ct" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "ct"+suffix, "webmail password 123")

	res := env.do(t, http.MethodGet, "/api/mail/webmail/contacts", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("empty contacts status = %d, body %s", res.status, res.body)
	}
	if items, _ := decode(t, res.body)["items"].([]any); len(items) != 0 {
		t.Fatalf("empty contacts items = %d, want 0", len(items))
	}

	res = env.do(t, http.MethodPost, "/api/mail/webmail/contacts",
		`{"email":"not-an-email"}`, nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("invalid contact status = %d, want 400 (body %s)", res.status, res.body)
	}

	res = env.do(t, http.MethodPost, "/api/mail/webmail/contacts",
		`{"name":"Alice Zhang","email":"alice@example.com"}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("create contact status = %d, body %s", res.status, res.body)
	}
	contact := decode(t, res.body)
	contactID, _ := contact["id"].(string)
	if contactID == "" || contact["name"] != "Alice Zhang" {
		t.Fatalf("created contact = %v", contact)
	}
	emails, _ := contact["emails"].([]any)
	if len(emails) != 1 || emails[0] != "alice@example.com" {
		t.Errorf("created contact emails = %v", emails)
	}

	// A card without a name falls back to the local part.
	res = env.do(t, http.MethodPost, "/api/mail/webmail/contacts",
		`{"email":"bob@example.com"}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("create unnamed contact status = %d, body %s", res.status, res.body)
	}
	if name := decode(t, res.body)["name"]; name != "bob" {
		t.Errorf("unnamed contact name = %v, want bob", name)
	}

	res = env.do(t, http.MethodGet, "/api/mail/webmail/contacts", "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("list contacts status = %d, body %s", res.status, res.body)
	}
	items, _ := decode(t, res.body)["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("contacts items = %d, want 2 (%s)", len(items), res.body)
	}
	first, _ := items[0].(map[string]any)
	if first["name"] != "Alice Zhang" {
		t.Errorf("contacts must be name-sorted, first = %v", first)
	}

	res = env.do(t, http.MethodDelete, "/api/mail/webmail/contacts/"+contactID, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("delete contact status = %d, body %s", res.status, res.body)
	}
	res = env.do(t, http.MethodDelete, "/api/mail/webmail/contacts/missing", "", nil)
	if res.status != http.StatusNotFound {
		t.Fatalf("delete missing contact status = %d, want 404 (body %s)", res.status, res.body)
	}
	res = env.do(t, http.MethodGet, "/api/mail/webmail/contacts", "", nil)
	items, _ = decode(t, res.body)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("contacts after delete = %d, want 1", len(items))
	}
}

func TestWebmailLabelsCRUDAndApply(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "lb" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "lb" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "lb"+suffix, "webmail password 123")

	res := env.do(t, http.MethodPost, "/api/mail/webmail/mailboxes",
		`{"name":"客户 A"}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("create label status = %d, body %s", res.status, res.body)
	}
	label := decode(t, res.body)
	labelID, _ := label["id"].(string)
	if labelID == "" || label["name"] != "客户 A" || label["role"] != nil {
		t.Fatalf("created label = %v", label)
	}

	res = env.do(t, http.MethodPatch, "/api/mail/webmail/mailboxes/"+labelID,
		`{"name":"客户 B"}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("rename label status = %d, body %s", res.status, res.body)
	}
	res = env.do(t, http.MethodGet, "/api/mail/webmail/mailboxes", "", nil)
	mailboxesBody := string(res.body)
	if !strings.Contains(mailboxesBody, `"name":"客户 B"`) {
		t.Errorf("renamed label missing from mailboxes: %s", mailboxesBody)
	}

	// System folders cannot be renamed or deleted through the label API.
	res = env.do(t, http.MethodPatch, "/api/mail/webmail/mailboxes/inbox", `{"name":"X"}`, nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("rename system mailbox status = %d, want 400 (body %s)", res.status, res.body)
	}
	res = env.do(t, http.MethodDelete, "/api/mail/webmail/mailboxes/inbox", "", nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("delete system mailbox status = %d, want 400 (body %s)", res.status, res.body)
	}

	email := &fakeEmail{ID: "label-mail", ThreadID: "t-label", MailboxID: "inbox", Keywords: map[string]bool{}}
	fake.addEmail(email)
	res = env.do(t, http.MethodPost, "/api/mail/webmail/emails/label-mail/mailboxes",
		fmt.Sprintf(`{"add":[%q]}`, labelID), nil)
	if res.status != http.StatusOK {
		t.Fatalf("apply label status = %d, body %s", res.status, res.body)
	}
	if applied := fake.emailSnapshot("label-mail"); applied == nil || applied.MailboxID != labelID {
		t.Fatalf("label not applied: %+v", applied)
	}

	// Only custom mailboxes may be toggled, and an email keeps at least one.
	res = env.do(t, http.MethodPost, "/api/mail/webmail/emails/label-mail/mailboxes",
		`{"add":["inbox"]}`, nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("add system mailbox as label status = %d, want 400 (body %s)", res.status, res.body)
	}
	res = env.do(t, http.MethodPost, "/api/mail/webmail/emails/label-mail/mailboxes",
		fmt.Sprintf(`{"remove":[%q]}`, labelID), nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("remove last mailbox status = %d, want 400 (body %s)", res.status, res.body)
	}

	res = env.do(t, http.MethodDelete, "/api/mail/webmail/mailboxes/"+labelID, "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("delete label status = %d, body %s", res.status, res.body)
	}
	res = env.do(t, http.MethodGet, "/api/mail/webmail/mailboxes", "", nil)
	if strings.Contains(string(res.body), labelID) {
		t.Errorf("deleted label still present: %s", res.body)
	}
}

func TestWebmailAttachmentProxy(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "at" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "at" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "at"+suffix, "webmail password 123")

	payload := []byte("hello attachment")
	upload := env.doRaw(t, http.MethodPost, "/api/mail/webmail/attachments?name=report.txt&type=text/plain",
		payload, map[string]string{"Content-Type": "text/plain"})
	if upload.status != http.StatusOK {
		t.Fatalf("upload status = %d, body %s", upload.status, upload.body)
	}
	uploadBody := decode(t, upload.body)
	blobID := uploadBody["blobId"].(string)
	if uploadBody["name"] != "report.txt" || int(uploadBody["size"].(float64)) != len(payload) {
		t.Errorf("upload result = %v", uploadBody)
	}

	query := url.Values{"blobId": {blobID}, "name": {"report.txt"}, "type": {"text/plain"}}
	res := env.do(t, http.MethodGet, "/api/mail/webmail/attachments?"+query.Encode(), "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("download status = %d, body %s", res.status, res.body)
	}
	if string(res.body) != string(payload) {
		t.Errorf("download body = %q, want %q", res.body, payload)
	}
	if got := res.header.Get("Content-Type"); got != "application/octet-stream" {
		t.Errorf("download Content-Type = %q, want application/octet-stream", got)
	}
	if got := res.header.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment;") {
		t.Errorf("download Content-Disposition = %q", got)
	}
	for _, header := range []string{"X-Content-Type-Options", "Cache-Control", "Referrer-Policy"} {
		if res.header.Get(header) == "" {
			t.Errorf("download missing %s", header)
		}
	}
	if res.header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("download nosniff = %q", res.header.Get("X-Content-Type-Options"))
	}

	// Inline image downloads use the whitelisted MIME.
	image := env.doRaw(t, http.MethodPost, "/api/mail/webmail/attachments?name=logo.png&type=image/png",
		[]byte{0x89, 'P', 'N', 'G'}, map[string]string{"Content-Type": "image/png"})
	if image.status != http.StatusOK {
		t.Fatalf("image upload status = %d, body %s", image.status, image.body)
	}
	imageBlob := decode(t, image.body)["blobId"].(string)
	inlineQuery := url.Values{"blobId": {imageBlob}, "name": {"logo.png"}, "type": {"image/png"}, "inline": {"1"}}
	res = env.do(t, http.MethodGet, "/api/mail/webmail/attachments?"+inlineQuery.Encode(), "", nil)
	if res.status != http.StatusOK {
		t.Fatalf("inline download status = %d, body %s", res.status, res.body)
	}
	if got := res.header.Get("Content-Type"); got != "image/png" {
		t.Errorf("inline Content-Type = %q, want image/png", got)
	}
	if got := res.header.Get("Content-Disposition"); !strings.HasPrefix(got, "inline;") {
		t.Errorf("inline Content-Disposition = %q", got)
	}

	// Path traversal in the opaque blob id is rejected before the engine.
	res = env.do(t, http.MethodGet, "/api/mail/webmail/attachments?blobId=..%2Fsecret", "", nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("path traversal status = %d, want 400 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_INVALID" {
		t.Errorf("path traversal code = %v", code)
	}
}

func TestWebmailEventsBaselineAndChanges(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "ev" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "ev" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "ev"+suffix, "webmail password 123")
	fake.addEmail(&fakeEmail{ID: "e1", MailboxID: "inbox", Subject: "Event fixture", FromEmail: "a@example.com"})

	open := func(query url.Values) *http.Response {
		req, err := http.NewRequest(http.MethodGet, sseURL(env.server.URL+"/api/mail/webmail/events", query), nil)
		if err != nil {
			t.Fatalf("build sse request: %v", err)
		}
		client := &http.Client{Jar: env.client.Jar, Timeout: 10 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("open sse: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			t.Fatalf("sse status = %d, body %s", resp.StatusCode, body)
		}
		if got := resp.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/event-stream") {
			t.Errorf("sse Content-Type = %q", got)
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("sse Cache-Control = %q", resp.Header.Get("Cache-Control"))
		}
		return resp
	}

	resp := open(nil)
	frames := readSSEFrames(t, resp, 2)
	resp.Body.Close()
	if frames[0]["event"] != "baseline" {
		t.Fatalf("first frame = %v, want baseline", frames[0])
	}
	baseline, _ := frames[0]["data"].(map[string]any)
	if baseline["emailState"] != "e1" || baseline["mailboxState"] != "m1" {
		t.Errorf("baseline states = %v", baseline)
	}
	if boxes, _ := baseline["mailboxes"].([]any); len(boxes) != 5 {
		t.Errorf("baseline mailboxes = %v", boxes)
	}
	if frames[1]["event"] != "state" {
		t.Fatalf("second frame = %v, want state", frames[1])
	}
	state, _ := frames[1]["data"].(map[string]any)
	changed, _ := state["changed"].(map[string]any)
	if changed["Email"] != "e2" || changed["Mailbox"] != "m2" {
		t.Errorf("state change = %v", state)
	}

	// Reconnect with the two state cursors uses changes, not a baseline.
	resp = open(url.Values{"emailState": {"e1"}, "mailboxState": {"m1"}})
	frames = readSSEFrames(t, resp, 1)
	resp.Body.Close()
	if frames[0]["event"] != "changes" {
		t.Fatalf("reconnect first frame = %v, want changes", frames[0])
	}
	changes, _ := frames[0]["data"].(map[string]any)
	if changes["emailState"] != "e2" || changes["mailboxState"] != "m2" {
		t.Errorf("changes states = %v", changes)
	}
	emailChanges, _ := changes["email"].(map[string]any)
	if emailChanges["newState"] != "e2" {
		t.Errorf("email changes = %v", emailChanges)
	}

	// EventSource must use the master-user token, never the admin token.
	fake.mu.Lock()
	eventUsers := append([]string{}, fake.eventUsers...)
	fake.mu.Unlock()
	if len(eventUsers) == 0 {
		t.Fatal("no EventSource authentication recorded")
	}
	for _, user := range eventUsers {
		if user != fake.expectedUser() {
			t.Fatalf("EventSource auth user = %q, want %q", user, fake.expectedUser())
		}
	}
}

func TestWebmailErrorMapping(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "er" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	accountID := seedAccount(t, pool, accountSeed{Username: "er" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)

	// Wrong master password -> readable E_WEBMAIL_AUTH (not a silent 500).
	badEnv := newWebmailEnvWithPassword(t, pool, fake, "wrong-password")
	loginOK(t, badEnv, "er"+suffix, "webmail password 123")
	res := badEnv.do(t, http.MethodGet, "/api/mail/webmail/session", "", nil)
	if res.status != http.StatusBadGateway {
		t.Fatalf("bad auth status = %d, want 502 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_AUTH" {
		t.Errorf("bad auth code = %v, want E_WEBMAIL_AUTH", code)
	}

	env := newWebmailEnv(t, pool, fake)
	loginOK(t, env, "er"+suffix, "webmail password 123")

	fake.setFailHTTP(http.StatusInternalServerError)
	res = env.do(t, http.MethodGet, "/api/mail/webmail/mailboxes", "", nil)
	if res.status != http.StatusBadGateway {
		t.Fatalf("upstream 500 status = %d, want 502 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_UPSTREAM" {
		t.Errorf("upstream 500 code = %v, want E_WEBMAIL_UPSTREAM", code)
	}

	fake.setFailHTTP(http.StatusTooManyRequests)
	res = env.do(t, http.MethodGet, "/api/mail/webmail/mailboxes", "", nil)
	if res.status != http.StatusTooManyRequests {
		t.Fatalf("rate limit status = %d, want 429 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_RATE_LIMITED" {
		t.Errorf("rate limit code = %v, want E_WEBMAIL_RATE_LIMITED", code)
	}

	// Unknown address-level data never reaches the engine.
	fake.setFailHTTP(0)
	res = env.do(t, http.MethodGet, "/api/mail/webmail/emails/missing", "", nil)
	if res.status != http.StatusNotFound {
		t.Fatalf("missing email status = %d, want 404 (body %s)", res.status, res.body)
	}
	if code := decode(t, res.body)["code"]; code != "E_WEBMAIL_NOT_FOUND" {
		t.Errorf("missing email code = %v, want E_WEBMAIL_NOT_FOUND", code)
	}
}

func newWebmailEnvWithPassword(t *testing.T, pool *pgxpool.Pool, fake *fakeJMAP, password string) *testEnv {
	t.Helper()
	svc := mail.New(pool, mail.Config{
		Enabled:           true,
		EngineURL:         fake.server.URL,
		AdminUser:         fake.adminUser,
		AdminPassword:     password,
		Domain:            "fde2e.com",
		Hostname:          "mail.fde2e.com",
		AutoProvision:     true,
		DefaultQuotaBytes: 512 << 20,
		MaxQuotaBytes:     2 << 30,
		WebmailURL:        "https://mail.fde2e.com",
	}, newFakeMailEngine(), quietLogger())
	return newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
}

func newWebmailEnvWithDailyLimit(t *testing.T, pool *pgxpool.Pool, fake *fakeJMAP, limit int) *testEnv {
	t.Helper()
	svc := mail.New(pool, mail.Config{
		Enabled:           true,
		EngineURL:         fake.server.URL,
		AdminUser:         fake.adminUser,
		AdminPassword:     fake.adminPassword,
		Domain:            "fde2e.com",
		Hostname:          "mail.fde2e.com",
		AutoProvision:     true,
		DefaultQuotaBytes: 512 << 20,
		MaxQuotaBytes:     2 << 30,
		DailySendLimit:    limit,
		WebmailURL:        "https://mail.fde2e.com",
	}, newFakeMailEngine(), quietLogger())
	return newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
}

// TestWebmailTokenScopeGate pins the machine-credential contract:
// the token needs the exact mail scope for each operation, unscoped tokens are
// refused with a readable 403, and no request reaches the engine before the
// gate answers. Browser sessions are unaffected (their authority is the
// capability model plus the CSRF origin guard).
func TestWebmailTokenScopeGate(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "wmpat" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "wmpat" + suffix, Password: "webmail pat password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)

	noMailToken := "hive_pat_nomail_" + suffix
	readToken := "hive_pat_mailread_" + suffix
	writeToken := "hive_pat_mailwrite_" + suffix
	sendToken := "hive_pat_mailsend_" + suffix
	seedPAT(t, pool, accountID, noMailToken, "{account:read,audit:read}")
	seedPAT(t, pool, accountID, readToken, "{mail:read}")
	seedPAT(t, pool, accountID, writeToken, "{mail:read,mail:write}")
	seedPAT(t, pool, accountID, sendToken, "{mail:read,mail:send}")

	// No mail scope: every Webmail read and the control-plane mailbox read are
	// refused before any engine call.
	for _, path := range []string{
		"/api/mail/webmail/session",
		"/api/mail/webmail/mailboxes",
		"/api/mail/webmail/images?url=https%3A%2F%2Fexample.com%2Fx.png",
		"/api/mail/me",
	} {
		res := env.doToken(t, http.MethodGet, path, "", noMailToken)
		if res.status != http.StatusForbidden {
			t.Fatalf("%s status = %d, want 403 (body %s)", path, res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != "E_FORBIDDEN" {
			t.Errorf("%s code = %v, want E_FORBIDDEN", path, code)
		}
	}
	// The raw upload path bypasses huma; its own guard must also refuse a token
	// without mail:write.
	upload := env.doToken(t, http.MethodPost, "/api/mail/webmail/attachments?name=a.txt&type=text/plain", "hello", noMailToken)
	if upload.status != http.StatusForbidden {
		t.Fatalf("upload status = %d, want 403 (body %s)", upload.status, upload.body)
	}
	if calls := fake.callCount(); calls != 0 {
		t.Fatalf("engine calls with an unscoped token = %d, want 0", calls)
	}

	// mail:read opens reads only. A write attempt is refused; a send attempt
	// needs mail:send and must not be satisfied by mail:read.
	res := env.doToken(t, http.MethodGet, "/api/mail/webmail/session", "", readToken)
	if res.status != http.StatusOK {
		t.Fatalf("mail:read session status = %d, want 200 (body %s)", res.status, res.body)
	}
	res = env.doToken(t, http.MethodGet, "/api/mail/me", "", readToken)
	if res.status != http.StatusOK {
		t.Fatalf("mail:read /api/mail/me status = %d, want 200 (body %s)", res.status, res.body)
	}
	res = env.doToken(t, http.MethodPost, "/api/mail/webmail/drafts", `{"subject":"draft","text":"hi"}`, readToken)
	if res.status != http.StatusForbidden {
		t.Fatalf("mail:read draft status = %d, want 403 (body %s)", res.status, res.body)
	}
	res = env.doToken(t, http.MethodPost, "/api/mail/webmail/send",
		`{"to":[{"email":"dest@example.com"}],"subject":"hi","text":"hi","requestId":"nope"}`, readToken)
	if res.status != http.StatusForbidden {
		t.Fatalf("mail:read send status = %d, want 403 (body %s)", res.status, res.body)
	}

	// mail:write writes drafts and uploads but cannot send.
	draft := env.doToken(t, http.MethodPost, "/api/mail/webmail/drafts", `{"subject":"draft","text":"hi"}`, writeToken)
	if draft.status != http.StatusOK {
		t.Fatalf("mail:write draft status = %d, want 200 (body %s)", draft.status, draft.body)
	}
	uploadOK := env.doToken(t, http.MethodPost, "/api/mail/webmail/attachments?name=a.txt&type=text/plain", "hello", writeToken)
	if uploadOK.status != http.StatusOK {
		t.Fatalf("mail:write upload status = %d, want 200 (body %s)", uploadOK.status, uploadOK.body)
	}
	if res := env.doToken(t, http.MethodPost, "/api/mail/webmail/send",
		`{"to":[{"email":"dest@example.com"}],"subject":"hi","text":"hi","requestId":"w-nope"}`, writeToken); res.status != http.StatusForbidden {
		t.Fatalf("mail:write send status = %d, want 403 (body %s)", res.status, res.body)
	}

	// mail:send submits, and the send audit names the token's own account.
	sent := env.doToken(t, http.MethodPost, "/api/mail/webmail/send",
		`{"to":[{"email":"dest@example.com"}],"subject":"token send","text":"hi","requestId":"token-send-1"}`, sendToken)
	if sent.status != http.StatusOK {
		t.Fatalf("mail:send status = %d, want 200 (body %s)", sent.status, sent.body)
	}
	var auditRows int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE account_id=$1::uuid AND event_type='mail.webmail.send'`, accountID,
	).Scan(&auditRows); err != nil {
		t.Fatalf("count token send audits: %v", err)
	}
	if auditRows != 1 {
		t.Errorf("token send audit rows = %d, want 1", auditRows)
	}
	// Every token write leaves its own audit fact: draft, upload and send (the
	// submission itself is recorded separately as mail.webmail.send).
	var writeAudits int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE account_id=$1::uuid AND event_type='mail.webmail.token.write'`, accountID,
	).Scan(&writeAudits); err != nil {
		t.Fatalf("count token write audits: %v", err)
	}
	if writeAudits != 3 {
		t.Errorf("token write audit rows = %d, want 3 (draft + upload + send)", writeAudits)
	}

	// A token can never address another account: the BFF resolves the mailbox
	// from the credential and refuses a client-supplied accountId.
	res = env.doToken(t, http.MethodGet, "/api/mail/webmail/session?accountId=other", "", readToken)
	if res.status != http.StatusBadRequest {
		t.Fatalf("accountId status = %d, want 400 (body %s)", res.status, res.body)
	}
}

// TestWebmailTokenIsolatedToOwnMailbox proves a token seeded for account A
// cannot read account B's mailbox: the BFF ignores any address/account hint and
// resolves from the token row.
func TestWebmailTokenIsolatedToOwnMailbox(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	addressA := "wma" + suffix + "@fde2e.com"
	addressB := "wmb" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, addressA)
	env := newWebmailEnv(t, pool, fake)
	accountA := seedAccount(t, pool, accountSeed{Username: "wma" + suffix, Password: "webmail a password 123"})
	accountB := seedAccount(t, pool, accountSeed{Username: "wmb" + suffix, Password: "webmail b password 123"})
	seedWebmailMailbox(t, pool, accountA, addressA, "active")
	seedWebmailMailbox(t, pool, accountB, addressB, "active")
	grantCapability(t, pool, accountA, "mail.basic", nil)
	grantCapability(t, pool, accountB, "mail.basic", nil)
	tokenA := "hive_pat_iso_" + suffix
	seedPAT(t, pool, accountA, tokenA, "{mail:read}")

	res := env.doToken(t, http.MethodGet, "/api/mail/webmail/session", "", tokenA)
	if res.status != http.StatusOK {
		t.Fatalf("owner session status = %d, want 200 (body %s)", res.status, res.body)
	}
	if body := decode(t, res.body); body["address"] != addressA {
		t.Fatalf("token session address = %v, want %s (another account leaked)", body["address"], addressA)
	}
	// Address is only an accepted *input* to send/draft, never a routing hint to
	// read another mailbox; those endpoints resolve from the token's account.
	if res := env.doToken(t, http.MethodGet, "/api/mail/webmail/emails?address="+url.QueryEscape(addressB), "", tokenA); res.status != http.StatusOK {
		t.Fatalf("foreign address list status = %d (body %s)", res.status, res.body)
	}
}

// TestWebmailUploadRateLimited pins the per-account upload budget: the 11th
// rapid upload is refused with 429 + Retry-After instead of consuming another
// shared JMAP upload slot.
func TestWebmailUploadRateLimited(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "wmrate" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "wmrate" + suffix, Password: "webmail rate password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "wmrate"+suffix, "webmail rate password 123")

	allowed := 0
	var last httpResult
	for i := 0; i < 11; i++ {
		last = env.doRaw(t, http.MethodPost, "/api/mail/webmail/attachments?name=a.txt&type=text/plain", []byte("hello"), nil)
		if last.status == http.StatusOK {
			allowed++
		}
	}
	if allowed != 10 {
		t.Fatalf("allowed uploads = %d, want burst 10", allowed)
	}
	if last.status != http.StatusTooManyRequests {
		t.Fatalf("11th upload status = %d, want 429 (body %s)", last.status, last.body)
	}
	if last.header.Get("Retry-After") == "" {
		t.Error("429 without Retry-After")
	}
}

func TestWebmailUpdateIdentitySignature(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "sig" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "sig" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "sig"+suffix, "webmail password 123")

	res := env.do(t, http.MethodPatch, "/api/mail/webmail/identities/i1",
		`{"textSignature":"-- \nHive Owner"}`, nil)
	if res.status != http.StatusOK {
		t.Fatalf("signature update status = %d, body %s", res.status, res.body)
	}
	found := false
	for _, method := range fake.methods() {
		if method == "Identity/set" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("engine methods = %v, want Identity/set", fake.methods())
	}

	tooLong := strings.Repeat("x", 2001)
	res = env.do(t, http.MethodPatch, "/api/mail/webmail/identities/i1",
		fmt.Sprintf(`{"textSignature":%q}`, tooLong), nil)
	if res.status != http.StatusUnprocessableEntity {
		t.Fatalf("oversize signature status = %d, want 422 (body %s)", res.status, res.body)
	}
}

func TestWebmailRecentRecipients(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	address := "rcp" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	accountID := seedAccount(t, pool, accountSeed{Username: "rcp" + suffix, Password: "webmail password 123"})
	seedWebmailMailbox(t, pool, accountID, address, "active")
	grantCapability(t, pool, accountID, "mail.basic", nil)
	loginOK(t, env, "rcp"+suffix, "webmail password 123")

	fake.addEmail(&fakeEmail{ID: "s1", MailboxID: "sent", ToEmail: "bob@example.com", Subject: "one"})
	fake.addEmail(&fakeEmail{ID: "s2", MailboxID: "sent", ToEmail: "carol@example.com", Subject: "two"})

	res := env.do(t, http.MethodGet, "/api/mail/webmail/recipients?limit=10", "", nil)
	body := assertStatus(t, res, http.StatusOK)
	items, _ := body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("recipients = %v, want 2", body["items"])
	}
	first, _ := items[0].(map[string]any)
	second, _ := items[1].(map[string]any)
	if first["email"] != "carol@example.com" || second["email"] != "bob@example.com" {
		t.Errorf("recipient order = %v, %v; want newest first", first["email"], second["email"])
	}
}

// TestWebmailAdminMailboxScope pins the admin "open agent mailbox" contract:
// an admin console session may resolve a mailbox by ?mailboxId=, the read is
// audited, and non-admins, malformed ids and missing ids never reach the engine.
func TestWebmailAdminMailboxScope(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	agentAddress := "agent" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, agentAddress)
	env := newWebmailEnv(t, pool, fake)

	adminName := "wmadmin" + suffix
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: "admin mailbox 123"})
	if _, err := pool.Exec(t.Context(), `UPDATE accounts SET role='admin' WHERE id=$1::uuid`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	agentMailboxID := seedAgentMailbox(t, pool, agentAddress, "echo"+suffix, "active")
	loginOK(t, env, adminName, "admin mailbox 123")

	res := env.do(t, http.MethodGet, "/api/mail/webmail/session?mailboxId="+agentMailboxID, "", nil)
	session := assertStatus(t, res, http.StatusOK)
	if session["address"] != agentAddress {
		t.Fatalf("impersonated address = %v, want %s", session["address"], agentAddress)
	}

	var audits int
	if err := pool.QueryRow(t.Context(), `
		SELECT count(*) FROM audit_events
		WHERE event_type = 'mail.webmail.open' AND target_id = $1`, agentMailboxID).Scan(&audits); err != nil {
		t.Fatalf("count impersonation audit: %v", err)
	}
	if audits != 1 {
		t.Errorf("mail.webmail.open rows = %d, want 1", audits)
	}

	// Malformed id is a readable 400, never a uuid cast 500.
	res = env.do(t, http.MethodGet, "/api/mail/webmail/session?mailboxId=not-a-uuid", "", nil)
	if res.status != http.StatusBadRequest {
		t.Fatalf("malformed id status = %d, want 400 (body %s)", res.status, res.body)
	}

	// Missing mailbox is a readable 404.
	res = env.do(t, http.MethodGet, "/api/mail/webmail/session?mailboxId=00000000-0000-0000-0000-000000000000", "", nil)
	if res.status != http.StatusNotFound {
		t.Fatalf("missing mailbox status = %d, want 404 (body %s)", res.status, res.body)
	}

	// Non-admin cannot address another mailbox through mailboxId.
	normalName := "wmnormal" + suffix
	seedAccount(t, pool, accountSeed{Username: normalName, Password: "normal mailbox 123"})
	loginOK(t, env, normalName, "normal mailbox 123")
	res = env.do(t, http.MethodGet, "/api/mail/webmail/session?mailboxId="+agentMailboxID, "", nil)
	if res.status != http.StatusForbidden {
		t.Fatalf("non-admin impersonation status = %d, want 403 (body %s)", res.status, res.body)
	}
}
