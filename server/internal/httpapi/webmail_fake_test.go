package httpapi_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// ---------------------------------------------------------------------------
// Stateful fake Stalwart JMAP server
// ---------------------------------------------------------------------------

type fakeMailbox struct {
	ID           string
	Name         string
	Role         string
	SortOrder    int
	TotalEmails  int
	UnreadEmails int
}

type fakeAttachment struct {
	PartID      string
	BlobID      string
	Name        string
	Type        string
	Size        int64
	Disposition string
	CID         string
}

type fakeEmail struct {
	ID          string
	ThreadID    string
	MailboxID   string
	Keywords    map[string]bool
	FromName    string
	FromEmail   string
	ToEmail     string
	Subject     string
	Preview     string
	Text        string
	HTML        string
	ReceivedAt  string
	Attachments []fakeAttachment
}

type fakeSubmission struct {
	ID             string
	EmailID        string
	UndoStatus     string
	DeliveryStatus map[string]map[string]string
}

type fakeContact struct {
	ID     string
	Name   string
	Emails []string
}

type fakeBlob struct {
	ID   string
	Type string
	Data []byte
}

type fakeJMAP struct {
	t             *testing.T
	server        *httptest.Server
	adminUser     string
	adminPassword string
	address       string
	accountID     string

	mu                   sync.Mutex
	mailboxes            []fakeMailbox
	emails               map[string]*fakeEmail
	emailOrder           []string
	blobs                map[string]*fakeBlob
	submissions          map[string]*fakeSubmission
	contacts             map[string]*fakeContact
	nextEmail            int
	nextBlob             int
	nextSub              int
	nextContact          int
	nextMailbox          int
	calls                []string
	authUsers            []string
	eventUsers           []string
	uploadTypes          []string
	downloadUsers        []string
	sentPatches          []map[string]any
	createdEmailPayloads []map[string]any

	failSentUpdates    int // >0: fail this many sent writes; -1: always
	failSubmission     bool
	failHTTP           int
	submissionAttempts int
	submissionCreated  int
	eventConnections   int
	eventChanged       map[string]string
}

func newFakeJMAP(t *testing.T, address string) *fakeJMAP {
	t.Helper()
	f := &fakeJMAP{
		t:             t,
		adminUser:     "admin@fde2e.com",
		adminPassword: "test-mail-secret",
		address:       address,
		accountID:     "u1",
		mailboxes: []fakeMailbox{
			{ID: "inbox", Name: "Inbox", Role: "inbox", SortOrder: 1, TotalEmails: 1, UnreadEmails: 1},
			{ID: "drafts", Name: "Drafts", Role: "drafts", SortOrder: 2},
			{ID: "sent", Name: "Sent Items", Role: "sent", SortOrder: 3},
			{ID: "trash", Name: "Deleted Items", Role: "trash", SortOrder: 4},
			{ID: "junk", Name: "Junk Mail", Role: "junk", SortOrder: 5},
		},
		emails:       map[string]*fakeEmail{},
		blobs:        map[string]*fakeBlob{},
		submissions:  map[string]*fakeSubmission{},
		contacts:     map[string]*fakeContact{},
		eventChanged: map[string]string{"Mailbox": "m2", "Email": "e2"},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/jmap/session", f.handleSession)
	mux.HandleFunc("/jmap/eventsource/", f.handleEventSource)
	mux.HandleFunc("/jmap/upload/", f.handleUpload)
	mux.HandleFunc("/jmap/download/", f.handleDownload)
	mux.HandleFunc("/jmap/", f.handleJMAP)
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeJMAP) expectedUser() string {
	return f.address + "%" + f.adminUser
}

func (f *fakeJMAP) checkAuth(w http.ResponseWriter, r *http.Request) bool {
	user, pass, ok := r.BasicAuth()
	f.mu.Lock()
	f.authUsers = append(f.authUsers, user)
	f.mu.Unlock()
	if !ok || user != f.expectedUser() || pass != f.adminPassword {
		w.Header().Set("WWW-Authenticate", `Basic realm="jmap"`)
		http.Error(w, `{"title":"Unauthorized"}`, http.StatusUnauthorized)
		return false
	}
	return true
}

func (f *fakeJMAP) recordCall(name string) {
	f.mu.Lock()
	f.calls = append(f.calls, name)
	f.mu.Unlock()
}

func (f *fakeJMAP) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeJMAP) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.calls...)
}

func (f *fakeJMAP) authSnapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.authUsers...)
}

func (f *fakeJMAP) setFailSentUpdates(n int) {
	f.mu.Lock()
	f.failSentUpdates = n
	f.mu.Unlock()
}

func (f *fakeJMAP) setFailSubmission(v bool) {
	f.mu.Lock()
	f.failSubmission = v
	f.mu.Unlock()
}

func (f *fakeJMAP) setFailHTTP(status int) {
	f.mu.Lock()
	f.failHTTP = status
	f.mu.Unlock()
}

func (f *fakeJMAP) submissionCounts() (attempts, created int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.submissionAttempts, f.submissionCreated
}

func (f *fakeJMAP) addEmail(email *fakeEmail) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if email.ThreadID == "" {
		email.ThreadID = "t-" + email.ID
	}
	if email.Keywords == nil {
		email.Keywords = map[string]bool{}
	}
	if email.ReceivedAt == "" {
		email.ReceivedAt = "2026-12-02T03:23:48Z"
	}
	f.emails[email.ID] = email
	f.emailOrder = append([]string{email.ID}, f.emailOrder...)
	for i := range f.mailboxes {
		if f.mailboxes[i].ID == email.MailboxID {
			f.mailboxes[i].TotalEmails++
			if !email.Keywords["$seen"] {
				f.mailboxes[i].UnreadEmails++
			}
		}
	}
}

func (f *fakeJMAP) emailSnapshot(id string) *fakeEmail {
	f.mu.Lock()
	defer f.mu.Unlock()
	if email, ok := f.emails[id]; ok {
		copy := *email
		copy.Keywords = map[string]bool{}
		for k, v := range email.Keywords {
			copy.Keywords[k] = v
		}
		return &copy
	}
	return nil
}

func (f *fakeJMAP) sentPatchesSnapshot() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any{}, f.sentPatches...)
}

func (f *fakeJMAP) createdEmailsSnapshot() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any{}, f.createdEmailPayloads...)
}

func (f *fakeJMAP) handleSession(w http.ResponseWriter, r *http.Request) {
	if !f.checkAuth(w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"username": f.address,
		"apiUrl":   f.server.URL + "/jmap/",
		"accounts": map[string]any{
			f.accountID: map[string]any{
				"name": f.address,
				"accountCapabilities": map[string]any{
					"urn:ietf:params:jmap:mail": map[string]any{"maxSizeAttachmentsPerEmail": 50000000},
				},
			},
		},
		"primaryAccounts": map[string]string{
			"urn:ietf:params:jmap:mail":       f.accountID,
			"urn:ietf:params:jmap:submission": f.accountID,
		},
		"capabilities": map[string]any{
			"urn:ietf:params:jmap:core": map[string]any{
				"maxSizeUpload": 50000000, "maxConcurrentUpload": 4,
				"maxSizeRequest": 10000000, "maxConcurrentRequests": 4,
				"maxCallsInRequest": 16, "maxObjectsInGet": 500, "maxObjectsInSet": 500,
			},
		},
	})
}

func (f *fakeJMAP) handleJMAP(w http.ResponseWriter, r *http.Request) {
	if !f.checkAuth(w, r) {
		return
	}
	f.mu.Lock()
	failStatus := f.failHTTP
	f.mu.Unlock()
	if failStatus != 0 {
		http.Error(w, `{"type":"serverFail"}`, failStatus)
		return
	}
	var request struct {
		Using       []string             `json:"using"`
		MethodCalls [][3]json.RawMessage `json:"methodCalls"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 11<<20)).Decode(&request); err != nil {
		http.Error(w, `{"type":"invalidArguments"}`, http.StatusBadRequest)
		return
	}
	responses := make([]any, 0, len(request.MethodCalls))
	for _, call := range request.MethodCalls {
		var name, callID string
		_ = json.Unmarshal(call[0], &name)
		_ = json.Unmarshal(call[2], &callID)
		f.recordCall(name)
		returned, result := f.dispatch(name, call[1])
		responses = append(responses, []any{returned, result, callID})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"methodResponses": responses,
		"sessionState":    "s1",
	})
}

func (f *fakeJMAP) dispatch(name string, raw json.RawMessage) (string, any) {
	switch name {
	case "Mailbox/get":
		return name, f.mailboxGet()
	case "Mailbox/set":
		return f.mailboxSet(raw)
	case "Mailbox/changes":
		var args struct {
			SinceState string `json:"sinceState"`
		}
		_ = json.Unmarshal(raw, &args)
		if args.SinceState != "m1" {
			return "error", map[string]any{"type": "cannotCalculateChanges", "description": "unknown state"}
		}
		return name, map[string]any{
			"accountId": f.accountID, "oldState": "m1", "newState": "m2",
			"hasMoreChanges": false, "created": []string{}, "updated": []string{"inbox"}, "destroyed": []string{},
		}
	case "Email/query":
		return name, f.emailQuery(raw)
	case "Email/get":
		return name, f.emailGet(raw)
	case "Email/changes":
		var args struct {
			SinceState string `json:"sinceState"`
		}
		_ = json.Unmarshal(raw, &args)
		if args.SinceState != "e1" {
			return "error", map[string]any{"type": "cannotCalculateChanges", "description": "unknown state"}
		}
		f.mu.Lock()
		updated := []string{}
		if len(f.emailOrder) > 0 {
			updated = []string{f.emailOrder[0]}
		}
		f.mu.Unlock()
		return name, map[string]any{
			"accountId": f.accountID, "oldState": "e1", "newState": "e2",
			"hasMoreChanges": false, "created": []string{}, "updated": updated, "destroyed": []string{},
		}
	case "Email/set":
		return f.emailSet(raw)
	case "EmailSubmission/set":
		return f.submissionSet(raw)
	case "EmailSubmission/get":
		return name, f.submissionGet(raw)
	case "Identity/get":
		return name, map[string]any{
			"accountId": f.accountID,
			"state":     "i1",
			"list": []map[string]any{{
				"id": "i1", "name": "", "email": f.address,
				"replyTo": nil, "bcc": nil, "textSignature": "", "htmlSignature": "",
				"mayDelete": true,
			}},
			"notFound": []string{},
		}
	case "Identity/set":
		return name, map[string]any{
			"accountId": f.accountID, "oldState": "i1", "newState": "i2",
			"updated": map[string]any{"i1": map[string]any{}}, "notUpdated": map[string]any{},
		}
	case "Quota/get":
		return name, map[string]any{
			"accountId": f.accountID,
			"list": []map[string]any{{
				"id": "q", "resourceType": "octets", "used": 1234, "hardLimit": 536870912,
				"softLimit": 0, "scope": "account",
			}},
		}
	case "Thread/get":
		return name, f.threadGet(raw)
	case "AddressBook/get":
		return name, map[string]any{
			"accountId": f.accountID,
			"state":     "ab1",
			"list": []map[string]any{{
				"id": "book", "name": "Stalwart Address Book", "isDefault": true, "isSubscribed": true,
			}},
			"notFound": []string{},
		}
	case "ContactCard/query":
		f.mu.Lock()
		ids := make([]string, 0, len(f.contacts))
		for id := range f.contacts {
			ids = append(ids, id)
		}
		f.mu.Unlock()
		return name, map[string]any{
			"accountId": f.accountID, "queryState": "cc1", "canCalculateChanges": true,
			"position": 0, "ids": ids,
		}
	case "ContactCard/get":
		return name, f.contactCardGet()
	case "ContactCard/set":
		return f.contactCardSet(raw)
	default:
		return "error", map[string]any{"type": "unknownMethod", "description": name}
	}
}

func (f *fakeJMAP) mailboxGet() any {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := make([]map[string]any, 0, len(f.mailboxes))
	for _, mailbox := range f.mailboxes {
		list = append(list, map[string]any{
			"id": mailbox.ID, "name": mailbox.Name, "role": mailbox.Role,
			"parentId": nil, "sortOrder": mailbox.SortOrder,
			"totalEmails": mailbox.TotalEmails, "unreadEmails": mailbox.UnreadEmails,
			"totalThreads": 0, "unreadThreads": 0,
			"mayReadItems": true, "mayAddItems": true, "mayRemoveItems": true, "isSubscribed": true,
		})
	}
	return map[string]any{"accountId": f.accountID, "state": "m1", "list": list, "notFound": []string{}}
}

func (f *fakeJMAP) mailboxSet(raw json.RawMessage) (string, any) {
	var args struct {
		AccountID string                     `json:"accountId"`
		Create    map[string]json.RawMessage `json:"create"`
		Update    map[string]json.RawMessage `json:"update"`
		Destroy   []string                   `json:"destroy"`
	}
	_ = json.Unmarshal(raw, &args)
	if args.AccountID != "" && args.AccountID != f.accountID {
		return "error", map[string]any{"type": "accountNotFound", "description": "wrong account"}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	created := map[string]any{}
	notCreated := map[string]any{}
	updated := map[string]any{}
	notUpdated := map[string]any{}
	destroyed := []string{}
	notDestroyed := map[string]any{}
	for key, rawCreate := range args.Create {
		var create struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(rawCreate, &create); err != nil || strings.TrimSpace(create.Name) == "" {
			notCreated[key] = map[string]any{"type": "invalidProperties", "description": "invalid name"}
			continue
		}
		f.nextMailbox++
		id := "label" + strconv.Itoa(f.nextMailbox)
		f.mailboxes = append(f.mailboxes, fakeMailbox{ID: id, Name: create.Name, SortOrder: 10 + f.nextMailbox})
		created[key] = map[string]any{"id": id}
	}
	for id, rawUpdate := range args.Update {
		var patch struct {
			Name string `json:"name"`
		}
		index := -1
		for i := range f.mailboxes {
			if f.mailboxes[i].ID == id {
				index = i
				break
			}
		}
		if index < 0 {
			notUpdated[id] = map[string]any{"type": "notFound", "description": "mailbox not found"}
			continue
		}
		if err := json.Unmarshal(rawUpdate, &patch); err != nil || strings.TrimSpace(patch.Name) == "" {
			notUpdated[id] = map[string]any{"type": "invalidProperties", "description": "invalid name"}
			continue
		}
		f.mailboxes[index].Name = patch.Name
		updated[id] = nil
	}
	for _, id := range args.Destroy {
		index := -1
		for i := range f.mailboxes {
			if f.mailboxes[i].ID == id {
				index = i
				break
			}
		}
		if index < 0 {
			notDestroyed[id] = map[string]any{"type": "notFound", "description": "mailbox not found"}
			continue
		}
		f.mailboxes = append(f.mailboxes[:index], f.mailboxes[index+1:]...)
		destroyed = append(destroyed, id)
	}
	return "Mailbox/set", map[string]any{
		"accountId": f.accountID, "oldState": "m1", "newState": "m2",
		"created": created, "notCreated": notCreated,
		"updated": updated, "notUpdated": notUpdated,
		"destroyed": destroyed, "notDestroyed": notDestroyed,
	}
}

func boolFromFilter(value any) bool {
	b, _ := value.(bool)
	return b
}

func (f *fakeJMAP) emailQuery(raw json.RawMessage) any {
	var args struct {
		AccountID      string         `json:"accountId"`
		Filter         map[string]any `json:"filter"`
		Position       int            `json:"position"`
		Limit          int            `json:"limit"`
		CalculateTotal bool           `json:"calculateTotal"`
	}
	_ = json.Unmarshal(raw, &args)
	if args.AccountID != "" && args.AccountID != f.accountID {
		return map[string]any{"type": "accountNotFound", "description": "wrong account"}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	inMailbox, _ := args.Filter["inMailbox"].(string)
	text, _ := args.Filter["text"].(string)
	notKeyword, _ := args.Filter["notKeyword"].(string)
	hasKeyword, _ := args.Filter["hasKeyword"].(string)
	text = strings.ToLower(text)
	var matched []string
	for _, id := range f.emailOrder {
		email := f.emails[id]
		if email == nil {
			continue
		}
		if inMailbox != "" && email.MailboxID != inMailbox {
			continue
		}
		if notKeyword != "" && email.Keywords[notKeyword] {
			continue
		}
		if hasKeyword != "" && !email.Keywords[hasKeyword] {
			continue
		}
		if text != "" {
			haystack := strings.ToLower(strings.Join([]string{
				email.Subject, email.Preview, email.FromName, email.FromEmail, email.ToEmail, email.Text,
			}, "\n"))
			if !strings.Contains(haystack, text) {
				continue
			}
		}
		matched = append(matched, id)
	}
	total := len(matched)
	start := args.Position
	if start > len(matched) {
		start = len(matched)
	}
	end := start + args.Limit
	if args.Limit <= 0 || end > len(matched) {
		end = len(matched)
	}
	ids := append([]string{}, matched[start:end]...)
	return map[string]any{
		"accountId": f.accountID, "queryState": "q1", "canCalculateChanges": true,
		"position": args.Position, "ids": ids, "total": total,
	}
}

func (f *fakeJMAP) emailGet(raw json.RawMessage) any {
	var args struct {
		AccountID string   `json:"accountId"`
		IDs       []string `json:"ids"`
	}
	_ = json.Unmarshal(raw, &args)
	if args.AccountID != "" && args.AccountID != f.accountID {
		return map[string]any{"type": "accountNotFound", "description": "wrong account"}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(args.IDs) == 0 {
		return map[string]any{"accountId": f.accountID, "state": "e1", "list": []any{}, "notFound": []string{}}
	}
	list := make([]map[string]any, 0, len(args.IDs))
	notFound := []string{}
	for _, id := range args.IDs {
		email := f.emails[id]
		if email == nil {
			notFound = append(notFound, id)
			continue
		}
		list = append(list, f.emailObjectLocked(email))
	}
	return map[string]any{"accountId": f.accountID, "state": "e1", "list": list, "notFound": notFound}
}

func (f *fakeJMAP) emailObjectLocked(email *fakeEmail) map[string]any {
	attachments := make([]map[string]any, 0, len(email.Attachments))
	hasAttachment := false
	for _, att := range email.Attachments {
		attachments = append(attachments, map[string]any{
			"partId": att.PartID, "blobId": att.BlobID, "size": att.Size, "name": att.Name,
			"type": att.Type, "charset": "utf-8", "disposition": att.Disposition, "cid": nullableString(att.CID),
		})
		if att.Disposition != "inline" {
			hasAttachment = true
		}
	}
	textBody := []map[string]any{}
	htmlBody := []map[string]any{}
	bodyValues := map[string]any{}
	if email.Text != "" {
		textBody = append(textBody, map[string]any{"partId": "text", "type": "text/plain", "size": len(email.Text)})
		bodyValues["text"] = map[string]any{"value": email.Text, "isTruncated": false}
	}
	if email.HTML != "" {
		htmlBody = append(htmlBody, map[string]any{"partId": "html", "type": "text/html", "size": len(email.HTML)})
		bodyValues["html"] = map[string]any{"value": email.HTML, "isTruncated": false}
	}
	from := []map[string]any{}
	if email.FromEmail != "" {
		from = append(from, map[string]any{"name": email.FromName, "email": email.FromEmail})
	}
	to := []map[string]any{}
	if email.ToEmail != "" {
		to = append(to, map[string]any{"name": "", "email": email.ToEmail})
	}
	return map[string]any{
		"id": email.ID, "blobId": "blob-" + email.ID, "threadId": email.ThreadID,
		"mailboxIds": map[string]bool{email.MailboxID: true},
		"keywords":   email.Keywords,
		"size":       2048, "receivedAt": email.ReceivedAt, "sentAt": email.ReceivedAt,
		"subject": email.Subject, "preview": email.Preview, "hasAttachment": hasAttachment,
		"from": from, "to": to, "cc": []any{}, "bcc": []any{}, "replyTo": []any{},
		"messageId": []string{"<" + email.ID + "@fde2e.com>"}, "inReplyTo": []string{}, "references": []string{},
		"textBody": textBody, "htmlBody": htmlBody, "attachments": attachments, "bodyValues": bodyValues,
	}
}

func nullableString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func (f *fakeJMAP) emailSet(raw json.RawMessage) (string, any) {
	var args struct {
		AccountID string                     `json:"accountId"`
		Create    map[string]json.RawMessage `json:"create"`
		Update    map[string]json.RawMessage `json:"update"`
		Destroy   []string                   `json:"destroy"`
	}
	_ = json.Unmarshal(raw, &args)
	if args.AccountID != "" && args.AccountID != f.accountID {
		return "error", map[string]any{"type": "accountNotFound", "description": "wrong account"}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	created := map[string]any{}
	notCreated := map[string]any{}
	updated := map[string]any{}
	notUpdated := map[string]any{}

	for key, rawCreate := range args.Create {
		var create struct {
			MailboxIDs map[string]bool `json:"mailboxIds"`
			Keywords   map[string]bool `json:"keywords"`
			Subject    string          `json:"subject"`
			BodyValues map[string]struct {
				Value string `json:"value"`
			} `json:"bodyValues"`
			From []struct {
				Name  string `json:"name"`
				Email string `json:"email"`
			} `json:"from"`
			To []struct {
				Email string `json:"email"`
			} `json:"to"`
			Attachments []struct {
				BlobID      string `json:"blobId"`
				Name        string `json:"name"`
				Type        string `json:"type"`
				Disposition string `json:"disposition"`
			} `json:"attachments"`
		}
		if err := json.Unmarshal(rawCreate, &create); err != nil {
			notCreated[key] = map[string]any{"type": "invalidProperties", "description": err.Error()}
			continue
		}
		mailboxID := ""
		for id, on := range create.MailboxIDs {
			if on {
				mailboxID = id
				break
			}
		}
		f.nextEmail++
		id := "e" + strconv.Itoa(f.nextEmail+100)
		email := &fakeEmail{
			ID: id, ThreadID: "t" + strconv.Itoa(f.nextEmail), MailboxID: mailboxID,
			Keywords: map[string]bool{}, Subject: create.Subject, ReceivedAt: "2026-12-02T04:00:00Z",
			Text: create.BodyValues["text"].Value, HTML: create.BodyValues["html"].Value,
		}
		for k, v := range create.Keywords {
			email.Keywords[k] = v
		}
		if len(create.From) > 0 {
			email.FromName = create.From[0].Name
			email.FromEmail = create.From[0].Email
		}
		if len(create.To) > 0 {
			email.ToEmail = create.To[0].Email
		}
		for _, att := range create.Attachments {
			email.Attachments = append(email.Attachments, fakeAttachment{
				BlobID: att.BlobID, Name: att.Name, Type: att.Type,
				Disposition: att.Disposition, Size: int64(len(att.BlobID)),
			})
		}
		f.emails[id] = email
		f.emailOrder = append([]string{id}, f.emailOrder...)
		f.createdEmailPayloads = append(f.createdEmailPayloads, map[string]any{
			"id": id, "mailboxId": mailboxID, "subject": create.Subject,
			"attachments": len(create.Attachments), "bodyValues": create.BodyValues,
		})
		created[key] = map[string]any{"id": id, "threadId": email.ThreadID, "size": 2048}
	}

	for id, rawUpdate := range args.Update {
		email := f.emails[id]
		if email == nil {
			notUpdated[id] = map[string]any{"type": "notFound", "description": "email not found"}
			continue
		}
		var patch map[string]any
		if err := json.Unmarshal(rawUpdate, &patch); err != nil {
			notUpdated[id] = map[string]any{"type": "invalidProperties", "description": err.Error()}
			continue
		}
		if f.failSentUpdates != 0 && patchTouchesSent(patch) {
			if f.failSentUpdates > 0 {
				f.failSentUpdates--
			}
			notUpdated[id] = map[string]any{"type": "serverFail", "description": "injected sent write failure"}
			continue
		}
		if patchTouchesSent(patch) {
			f.sentPatches = append(f.sentPatches, patch)
		}
		applyEmailPatch(email, patch)
		updated[id] = nil
	}
	for _, id := range args.Destroy {
		delete(f.emails, id)
	}
	return "Email/set", map[string]any{
		"accountId": f.accountID, "oldState": "e1", "newState": "e2",
		"created": created, "notCreated": notCreated,
		"updated": updated, "notUpdated": notUpdated,
		"destroyed": args.Destroy, "notDestroyed": map[string]any{},
	}
}

func patchTouchesSent(patch map[string]any) bool {
	for key := range patch {
		if strings.HasPrefix(key, "mailboxIds/") || key == "keywords/$sent" {
			return true
		}
	}
	return false
}

func applyEmailPatch(email *fakeEmail, patch map[string]any) {
	for key, value := range patch {
		property, sub, hasSub := strings.Cut(key, "/")
		if !hasSub {
			continue
		}
		switch property {
		case "keywords":
			on, _ := value.(bool)
			if value == nil || !on {
				delete(email.Keywords, sub)
			} else {
				email.Keywords[sub] = true
			}
		case "mailboxIds":
			on, _ := value.(bool)
			if value == nil || !on {
				if email.MailboxID == sub {
					email.MailboxID = ""
				}
			} else {
				email.MailboxID = sub
			}
		}
	}
}

func (f *fakeJMAP) submissionSet(raw json.RawMessage) (string, any) {
	var args struct {
		AccountID string                     `json:"accountId"`
		Create    map[string]json.RawMessage `json:"create"`
	}
	_ = json.Unmarshal(raw, &args)
	if args.AccountID != "" && args.AccountID != f.accountID {
		return "error", map[string]any{"type": "accountNotFound", "description": "wrong account"}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.submissionAttempts++
	if f.failSubmission {
		return "EmailSubmission/set", map[string]any{
			"accountId": f.accountID, "oldState": "s1", "newState": "s1",
			"created":    map[string]any{},
			"notCreated": map[string]any{"sub1": map[string]any{"type": "serverFail", "description": "injected submission rejection"}},
			"updated":    map[string]any{}, "notUpdated": map[string]any{},
		}
	}
	created := map[string]any{}
	for key, rawCreate := range args.Create {
		var create struct {
			EmailID  string `json:"emailId"`
			Envelope struct {
				RcptTo []struct {
					Email string `json:"email"`
				} `json:"rcptTo"`
			} `json:"envelope"`
		}
		_ = json.Unmarshal(rawCreate, &create)
		f.nextSub++
		id := "s" + strconv.Itoa(f.nextSub)
		delivery := map[string]map[string]string{}
		for _, rcpt := range create.Envelope.RcptTo {
			delivery[rcpt.Email] = map[string]string{
				"delivered": "yes",
				"smtpReply": "Code: 250, Enhanced code: 2.1.5, Message: OK",
				"displayed": "unknown",
			}
		}
		f.submissions[id] = &fakeSubmission{
			ID: id, EmailID: create.EmailID, UndoStatus: "final", DeliveryStatus: delivery,
		}
		f.submissionCreated++
		created[key] = map[string]any{"id": id, "sendAt": "2026-12-02T04:00:01Z", "undoStatus": "final"}
	}
	return "EmailSubmission/set", map[string]any{
		"accountId": f.accountID, "oldState": "s1", "newState": "s2",
		"created": created, "notCreated": map[string]any{},
		"updated": map[string]any{}, "notUpdated": map[string]any{},
	}
}

func (f *fakeJMAP) submissionGet(raw json.RawMessage) any {
	var args struct {
		IDs []string `json:"ids"`
	}
	_ = json.Unmarshal(raw, &args)
	f.mu.Lock()
	defer f.mu.Unlock()
	list := []map[string]any{}
	for _, id := range args.IDs {
		submission := f.submissions[id]
		if submission == nil {
			continue
		}
		list = append(list, map[string]any{
			"id": submission.ID, "emailId": submission.EmailID, "identityId": "i1",
			"threadId": "t1", "sendAt": "2026-12-02T04:00:01Z",
			"undoStatus": submission.UndoStatus, "deliveryStatus": submission.DeliveryStatus,
		})
	}
	return map[string]any{"accountId": f.accountID, "state": "s2", "list": list, "notFound": []string{}}
}

func (f *fakeJMAP) contactCardGet() any {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := make([]map[string]any, 0, len(f.contacts))
	for _, contact := range f.contacts {
		emails := map[string]any{}
		for index, address := range contact.Emails {
			emails["e"+strconv.Itoa(index+1)] = map[string]any{"address": address}
		}
		list = append(list, map[string]any{
			"@type": "Card", "version": "1.0", "kind": "individual",
			"id": contact.ID, "name": map[string]any{"full": contact.Name},
			"emails": emails, "addressBookIds": map[string]bool{"book": true},
		})
	}
	return map[string]any{"accountId": f.accountID, "state": "cc1", "list": list, "notFound": []string{}}
}

func (f *fakeJMAP) contactCardSet(raw json.RawMessage) (string, any) {
	var args struct {
		AccountID string                     `json:"accountId"`
		Create    map[string]json.RawMessage `json:"create"`
		Destroy   []string                   `json:"destroy"`
	}
	_ = json.Unmarshal(raw, &args)
	if args.AccountID != "" && args.AccountID != f.accountID {
		return "error", map[string]any{"type": "accountNotFound", "description": "wrong account"}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	created := map[string]any{}
	notCreated := map[string]any{}
	destroyed := []string{}
	notDestroyed := map[string]any{}
	for key, rawCreate := range args.Create {
		var card struct {
			Name struct {
				Full string `json:"full"`
			} `json:"name"`
			Emails map[string]struct {
				Address string `json:"address"`
			} `json:"emails"`
		}
		if err := json.Unmarshal(rawCreate, &card); err != nil {
			notCreated[key] = map[string]any{"type": "invalidProperties", "description": err.Error()}
			continue
		}
		f.nextContact++
		id := "card" + strconv.Itoa(f.nextContact)
		emails := []string{}
		for _, entry := range card.Emails {
			emails = append(emails, entry.Address)
		}
		f.contacts[id] = &fakeContact{ID: id, Name: card.Name.Full, Emails: emails}
		created[key] = map[string]any{"id": id}
	}
	for _, id := range args.Destroy {
		if _, ok := f.contacts[id]; !ok {
			notDestroyed[id] = map[string]any{"type": "notFound", "description": "contact not found"}
			continue
		}
		delete(f.contacts, id)
		destroyed = append(destroyed, id)
	}
	return "ContactCard/set", map[string]any{
		"accountId": f.accountID, "oldState": "cc1", "newState": "cc2",
		"created": created, "notCreated": notCreated,
		"updated": map[string]any{}, "notUpdated": map[string]any{},
		"destroyed": destroyed, "notDestroyed": notDestroyed,
	}
}

func (f *fakeJMAP) threadGet(raw json.RawMessage) any {
	var args struct {
		IDs []string `json:"ids"`
	}
	_ = json.Unmarshal(raw, &args)
	f.mu.Lock()
	defer f.mu.Unlock()
	list := []map[string]any{}
	for _, threadID := range args.IDs {
		ids := []string{}
		for _, id := range f.emailOrder {
			if email := f.emails[id]; email != nil && email.ThreadID == threadID {
				ids = append(ids, id)
			}
		}
		list = append(list, map[string]any{"id": threadID, "emailIds": ids})
	}
	return map[string]any{"accountId": f.accountID, "state": "t1", "list": list, "notFound": []string{}}
}

func (f *fakeJMAP) handleUpload(w http.ResponseWriter, r *http.Request) {
	if !f.checkAuth(w, r) {
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 51<<20))
	if err != nil {
		http.Error(w, `{"type":"serverFail"}`, http.StatusInternalServerError)
		return
	}
	f.mu.Lock()
	f.nextBlob++
	blob := &fakeBlob{ID: "blob-" + strconv.Itoa(f.nextBlob), Type: r.Header.Get("Content-Type"), Data: data}
	f.blobs[blob.ID] = blob
	f.uploadTypes = append(f.uploadTypes, r.Header.Get("Content-Type"))
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"accountId": f.accountID, "blobId": blob.ID, "type": blob.Type, "size": len(data),
	})
}

func (f *fakeJMAP) handleDownload(w http.ResponseWriter, r *http.Request) {
	if !f.checkAuth(w, r) {
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/jmap/download/")
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	blobID := parts[1]
	f.mu.Lock()
	blob := f.blobs[blobID]
	if blob != nil {
		f.downloadUsers = append(f.downloadUsers, "")
	}
	f.mu.Unlock()
	if blob == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", blob.Type)
	w.Header().Set("Content-Length", strconv.Itoa(len(blob.Data)))
	_, _ = w.Write(blob.Data)
}

func (f *fakeJMAP) handleEventSource(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	f.mu.Lock()
	f.eventUsers = append(f.eventUsers, user)
	f.mu.Unlock()
	if !ok || user != f.expectedUser() || pass != f.adminPassword {
		http.Error(w, `{"title":"Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no flusher", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	f.mu.Lock()
	f.eventConnections++
	changed := map[string]string{}
	for k, v := range f.eventChanged {
		changed[k] = v
	}
	f.mu.Unlock()
	payload, _ := json.Marshal(map[string]any{
		"@type":   "StateChange",
		"changed": map[string]any{f.accountID: changed},
	})
	_, _ = fmt.Fprintf(w, "event: state\ndata: %s\n\n", payload)
	flusher.Flush()
	select {
	case <-r.Context().Done():
	case <-time.After(15 * time.Second):
	}
}

// ---------------------------------------------------------------------------
// Test helpers
// ---------------------------------------------------------------------------

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newWebmailEnv(t *testing.T, pool *pgxpool.Pool, fake *fakeJMAP) *testEnv {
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
		WebmailURL:        "https://mail.fde2e.com",
	}, newFakeMailEngine(), quietLogger())
	return newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.Mail = svc })
}

func seedWebmailMailbox(t *testing.T, pool *pgxpool.Pool, accountID, address, status string) string {
	t.Helper()
	local, domain, ok := strings.Cut(address, "@")
	if !ok {
		t.Fatalf("seed mailbox address %q is not local@domain", address)
	}
	var id string
	err := pool.QueryRow(t.Context(), `
		INSERT INTO mailboxes
		  (address, local_part, domain, owner_type, owner_account_id, display_name, status, quota_bytes, provider_account_id)
		VALUES ($1,$2,$3,'account',$4::uuid,$5,$6,536870912,'engine-1')
		RETURNING id::text`, address, local, domain, accountID, "Webmail "+local, status).Scan(&id)
	if err != nil {
		t.Fatalf("insert webmail mailbox: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `DELETE FROM mailboxes WHERE id = $1::uuid`, id)
	})
	return id
}

// seedAgentMailbox inserts an account mailbox owned by a standard AI employee
// account (replaces the removed owner_type=agent mailbox shape).
func seedAgentMailbox(t *testing.T, pool *pgxpool.Pool, address, ownerRef, status string) string {
	t.Helper()
	local, domain, ok := strings.Cut(address, "@")
	if !ok {
		t.Fatalf("seed mailbox address %q is not local@domain", address)
	}
	var accountID string
	if err := pool.QueryRow(t.Context(), `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, must_change_password, created_via)
		VALUES ($1, $1, 'internal', 'agent', 'user', 'active', false, 'internal')
		RETURNING id::text`, "agent"+randomSuffix(t)).Scan(&accountID); err != nil {
		t.Fatalf("insert agent account: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `DELETE FROM accounts WHERE id = $1::uuid`, accountID)
	})
	var id string
	err := pool.QueryRow(t.Context(), `
		INSERT INTO mailboxes
		  (address, local_part, domain, owner_type, owner_account_id, display_name, status, quota_bytes, provider_account_id)
		VALUES ($1,$2,$3,'account',$4::uuid,$5,$6,536870912,'engine-2')
		RETURNING id::text`, address, local, domain, accountID, "Agent "+local, status).Scan(&id)
	if err != nil {
		t.Fatalf("insert agent mailbox: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `DELETE FROM mailboxes WHERE id = $1::uuid`, id)
	})
	return id
}

// doRaw sends a request with an arbitrary raw body and headers (the shared
// testEnv.do helper assumes JSON).
func (e *testEnv) doRaw(t *testing.T, method, path string, body []byte, headers map[string]string) httpResult {
	t.Helper()
	req, err := http.NewRequest(method, e.server.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build raw request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read raw response: %v", err)
	}
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}
}

func readSSEFrames(t *testing.T, resp *http.Response, want int) []map[string]any {
	t.Helper()
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	var frames []map[string]any
	var event string
	var data []string
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if len(data) > 0 {
				frame := map[string]any{"event": event}
				var payload any
				if err := json.Unmarshal([]byte(strings.Join(data, "\n")), &payload); err == nil {
					frame["data"] = payload
				} else {
					frame["data"] = strings.Join(data, "\n")
				}
				frames = append(frames, frame)
				if len(frames) >= want {
					return frames
				}
			}
			event, data = "", nil
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "data":
			data = append(data, value)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("read SSE: %v", err)
	}
	t.Fatalf("SSE stream ended after %d frames (wanted %d)", len(frames), want)
	return nil
}

func sseURL(base string, query url.Values) string {
	if len(query) == 0 {
		return base
	}
	return base + "?" + query.Encode()
}
