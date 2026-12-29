package contact

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/webmail"
)

type fakeSeenStore struct {
	rows            map[string]SeenRecord
	recentForwarded int
}

func contactStrPtr(v string) *string { return &v }

func newFakeSeen(ids ...string) *fakeSeenStore {
	store := &fakeSeenStore{rows: map[string]SeenRecord{}}
	if len(ids) > 0 {
		// Any pre-existing history implies the first-run baseline is complete;
		// production gets this sentinel from migration 0026.
		store.rows[baselineSentinelID] = SeenRecord{EmailID: baselineSentinelID, Outcome: OutcomeSkippedInitial}
	}
	for _, id := range ids {
		store.rows[id] = SeenRecord{EmailID: id, Outcome: OutcomeForwarded}
	}
	return store
}

func (f *fakeSeenStore) Contains(_ context.Context, ids []string) (map[string]bool, error) {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		rec, ok := f.rows[id]
		if ok && rec.Outcome != OutcomeFailed {
			out[id] = true
		}
	}
	return out, nil
}

func (f *fakeSeenStore) Record(_ context.Context, rec SeenRecord) error {
	f.rows[rec.EmailID] = rec
	return nil
}

func (f *fakeSeenStore) Empty(context.Context) (bool, error) { return len(f.rows) == 0, nil }

func (f *fakeSeenStore) RecentOutcomeCount(_ context.Context, outcome string, _ time.Time) (int, error) {
	if outcome == OutcomeForwarded {
		return f.recentForwarded, nil
	}
	count := 0
	for _, rec := range f.rows {
		if rec.Outcome == outcome {
			count++
		}
	}
	return count, nil
}

func (f *fakeSeenStore) FailedIDs(_ context.Context, limit int) ([]string, error) {
	out := make([]string, 0, limit)
	for id, rec := range f.rows {
		if rec.Outcome == OutcomeFailed {
			out = append(out, id)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

type fakeWebmail struct {
	mailboxes    []webmail.MailboxInfo
	emails       []webmail.EmailSummary
	details      map[string]*webmail.EmailDetail
	read         map[string]bool
	sent         []webmail.SendRequest
	sendKeys     []string
	sendErr      error
	mailboxesErr error
}

func newFakeWebmail(summaries ...webmail.EmailSummary) *fakeWebmail {
	return &fakeWebmail{
		mailboxes: []webmail.MailboxInfo{{ID: "inbox", Name: "Inbox", Role: "inbox"}},
		emails:    summaries,
		details:   map[string]*webmail.EmailDetail{},
		read:      map[string]bool{},
	}
}

func (f *fakeWebmail) Mailboxes(context.Context, *mail.Mailbox) (*webmail.MailboxList, error) {
	if f.mailboxesErr != nil {
		return nil, f.mailboxesErr
	}
	return &webmail.MailboxList{Items: f.mailboxes}, nil
}

func (f *fakeWebmail) Emails(_ context.Context, _ *mail.Mailbox, q webmail.EmailQuery) (*webmail.EmailList, error) {
	visible := make([]webmail.EmailSummary, 0, len(f.emails))
	for _, item := range f.emails {
		if q.Unread && f.read[item.ID] {
			continue
		}
		visible = append(visible, item)
	}
	start := q.Position
	if start < 0 {
		start = 0
	}
	if start > len(visible) {
		start = len(visible)
	}
	end := len(visible)
	if q.Limit > 0 && start+q.Limit < end {
		end = start + q.Limit
	}
	items := append([]webmail.EmailSummary(nil), visible[start:end]...)
	return &webmail.EmailList{Items: items, Total: len(visible), Position: start, Limit: q.Limit}, nil
}

func (f *fakeWebmail) SetKeywords(_ context.Context, _ *mail.Mailbox, id string, changes map[string]bool) (map[string]bool, error) {
	if changes["$seen"] {
		f.read[id] = true
	}
	return changes, nil
}

func (f *fakeWebmail) Email(_ context.Context, _ *mail.Mailbox, id string, _ bool) (*webmail.EmailDetail, error) {
	detail, ok := f.details[id]
	if !ok {
		return nil, errors.New("not found")
	}
	return detail, nil
}

func (f *fakeWebmail) Send(_ context.Context, _ *mail.Mailbox, req webmail.SendRequest, key string, _ mail.Actor) (*webmail.SendResult, error) {
	if f.sendErr != nil {
		return nil, f.sendErr
	}
	f.sent = append(f.sent, req)
	f.sendKeys = append(f.sendKeys, key)
	return &webmail.SendResult{Sent: true}, nil
}

func inboundMailbox() *mail.Mailbox {
	return &mail.Mailbox{ID: "mb1", Address: "contact@fde2e.com", Status: "active", OwnerType: "account", OwnerActorKind: "agent", OwnerUsername: contactStrPtr(contactAgentUsername())}
}

func summary(id, from, subject string) webmail.EmailSummary {
	return webmail.EmailSummary{
		ID:         id,
		Subject:    subject,
		ReceivedAt: "2026-12-17T08:00:00Z",
		From:       []webmail.EmailAddress{{Name: "Sender", Email: from}},
	}
}

func TestInboundFirstPassIsBaseline(t *testing.T) {
	web := newFakeWebmail(summary("m1", "lead@example.com", "咨询"), summary("m2", "x@example.com", "合作"))
	store := newFakeSeen()
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.SkippedInitial != 2 || stats.Forwarded != 0 {
		t.Errorf("stats = %+v, want 2 skipped_initial", stats)
	}
	if len(web.sent) != 0 {
		t.Fatalf("baseline forwarded %d mails", len(web.sent))
	}
	for _, id := range []string{"m1", "m2"} {
		if got := store.rows[id].Outcome; got != OutcomeSkippedInitial {
			t.Errorf("%s outcome = %q, want %q", id, got, OutcomeSkippedInitial)
		}
	}
	if empty, _ := store.Empty(context.Background()); empty {
		t.Error("baseline pass left the seen store empty")
	}
}

func TestInboundSkipsSeenIDs(t *testing.T) {
	web := newFakeWebmail(summary("m1", "lead@example.com", "咨询"))
	store := newFakeSeen("m1")
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.Scanned != 1 || stats.Forwarded != 0 || len(web.sent) != 0 {
		t.Errorf("seen id reprocessed: stats=%+v sent=%d", stats, len(web.sent))
	}
	if len(store.rows) != 2 {
		t.Errorf("seen rows = %d, want sentinel + m1", len(store.rows))
	}
}

func TestInboundSkipsSubscriberSenderCaseInsensitive(t *testing.T) {
	web := newFakeWebmail(summary("m1", "OWNER@Example.com", "我的回信"))
	store := newFakeSeen("old")
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"owner@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.SkippedSubscriber != 1 || len(web.sent) != 0 {
		t.Errorf("subscriber sender not skipped: stats=%+v sent=%d", stats, len(web.sent))
	}
	if got := store.rows["m1"].Outcome; got != OutcomeSkippedSubscriber {
		t.Errorf("outcome = %q", got)
	}
}

func TestInboundSkipsSelfSender(t *testing.T) {
	web := newFakeWebmail(summary("m1", "Contact@FDE2E.com", "自投"))
	store := newFakeSeen("old")
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.SkippedSelf != 1 || len(web.sent) != 0 {
		t.Errorf("self sender not skipped: stats=%+v sent=%d", stats, len(web.sent))
	}
}

func TestInboundSkipsWhenNoSubscribers(t *testing.T) {
	web := newFakeWebmail(summary("m1", "lead@example.com", "咨询"))
	store := newFakeSeen("old")
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(), nil, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.SkippedNoSubscribers != 1 || len(web.sent) != 0 {
		t.Errorf("no-subscriber mail not skipped: stats=%+v", stats)
	}
	if got := store.rows["m1"].Outcome; got != OutcomeSkippedNoSubscribers {
		t.Errorf("outcome = %q", got)
	}
}

func TestInboundThrottlesForwardBurst(t *testing.T) {
	web := newFakeWebmail(summary("m1", "lead@example.com", "批量投递"))
	web.details["m1"] = &webmail.EmailDetail{
		ID: "m1", From: []webmail.EmailAddress{{Email: "lead@example.com"}},
		Subject: "批量投递", Text: "should not be forwarded",
	}
	store := newFakeSeen()
	store.rows[baselineSentinelID] = SeenRecord{EmailID: baselineSentinelID, Outcome: OutcomeSkippedInitial}
	store.recentForwarded = maxInboundForwardsPerHour
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.SkippedThrottled != 1 || stats.Forwarded != 0 || len(web.sent) != 0 {
		t.Errorf("burst not throttled: stats=%+v sent=%d", stats, len(web.sent))
	}
	if got := store.rows["m1"].Outcome; got != OutcomeSkippedThrottled {
		t.Errorf("outcome = %q, want %q", got, OutcomeSkippedThrottled)
	}
}

func TestInboundForwardsExternalMail(t *testing.T) {
	web := newFakeWebmail(summary("m1", "lead@example.com", "合作咨询"))
	web.details["m1"] = &webmail.EmailDetail{
		ID:         "m1",
		From:       []webmail.EmailAddress{{Name: "李雷", Email: "lead@example.com"}},
		Subject:    "合作咨询",
		ReceivedAt: "2026-12-17T08:00:00Z",
		Text:       "我们想了解 AI 客服。",
	}
	store := newFakeSeen("old")
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}, "boss@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.Forwarded != 1 {
		t.Fatalf("stats = %+v, want forwarded 1", stats)
	}
	if len(web.sent) != 1 {
		t.Fatalf("sent = %d, want 1", len(web.sent))
	}
	req := web.sent[0]
	if len(req.Bcc) != 2 {
		t.Errorf("Bcc = %v, want both subscribers", req.Bcc)
	}
	for _, addr := range req.Bcc {
		if strings.Contains(addr.Email, "contact@") {
			t.Errorf("forward leaked the contact address as recipient: %v", req.Bcc)
		}
	}
	if !strings.HasPrefix(req.Subject, "[转发] ") || !strings.Contains(req.Subject, "合作咨询") {
		t.Errorf("subject = %q", req.Subject)
	}
	for _, want := range []string{"lead@example.com", "李雷", "合作咨询", "我们想了解 AI 客服。", "2026-12-17"} {
		if !strings.Contains(req.Text, want) {
			t.Errorf("forward body missing %q:\n%s", want, req.Text)
		}
	}
	for _, want := range []string{"<!doctype html>", "邮件来信", "合作咨询", "李雷", "lead@example.com", "我们想了解 AI 客服。"} {
		if !strings.Contains(req.HTML, want) {
			t.Errorf("forward html missing %q", want)
		}
	}
	if strings.Contains(req.HTML, "<style") || strings.Contains(req.HTML, "backdrop-filter") {
		t.Errorf("forward html must be inline-style and client-safe")
	}
	if len(web.sendKeys) != 1 || !strings.HasPrefix(web.sendKeys[0], "contact-fwd-") {
		t.Errorf("idempotency key = %v", web.sendKeys)
	}
	if got := store.rows["m1"].Outcome; got != OutcomeForwarded {
		t.Errorf("outcome = %q, want forwarded", got)
	}
}

func TestInboundRecordsSendFailure(t *testing.T) {
	web := newFakeWebmail(summary("m1", "lead@example.com", "咨询"))
	web.details["m1"] = &webmail.EmailDetail{ID: "m1", Text: "hi"}
	web.sendErr = errors.New("jmap down")
	store := newFakeSeen("old")
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.Failed != 1 {
		t.Errorf("stats = %+v, want failed 1", stats)
	}
	if got := store.rows["m1"].Outcome; got != OutcomeFailed {
		t.Errorf("outcome = %q, want failed", got)
	}
}

func TestInboundRetriesPreviouslyFailedMail(t *testing.T) {
	web := newFakeWebmail(summary("m1", "lead@example.com", "重试"))
	web.details["m1"] = &webmail.EmailDetail{ID: "m1", Text: "重试正文"}
	store := newFakeSeen()
	store.rows[baselineSentinelID] = SeenRecord{EmailID: baselineSentinelID, Outcome: OutcomeSkippedInitial}
	store.rows["m1"] = SeenRecord{EmailID: "m1", Outcome: OutcomeFailed}
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.Forwarded != 1 || len(web.sent) != 1 {
		t.Errorf("failed mail was not retried: stats=%+v sent=%d", stats, len(web.sent))
	}
	if got := store.rows["m1"].Outcome; got != OutcomeForwarded {
		t.Errorf("outcome = %q, want forwarded", got)
	}
}

func TestInboundPagesThroughBurstBeyondBatch(t *testing.T) {
	summaries := make([]webmail.EmailSummary, 0, inboundBatch+10)
	web := newFakeWebmail()
	for i := 0; i < inboundBatch+10; i++ {
		id := fmt.Sprintf("burst-%02d", i)
		summaries = append(summaries, summary(id, "lead@example.com", "咨询"))
		web.details[id] = &webmail.EmailDetail{ID: id, Text: "正文"}
	}
	web.emails = summaries
	store := newFakeSeen("old")
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.Scanned != inboundBatch+10 ||
		stats.Forwarded != maxInboundForwardsPerHour ||
		stats.SkippedThrottled != inboundBatch+10-maxInboundForwardsPerHour ||
		len(web.sent) != maxInboundForwardsPerHour {
		t.Errorf("burst scanned=%d forwarded=%d throttled=%d sent=%d, want scan %d, forward %d, throttle %d",
			stats.Scanned, stats.Forwarded, stats.SkippedThrottled, len(web.sent),
			inboundBatch+10, maxInboundForwardsPerHour, inboundBatch+10-maxInboundForwardsPerHour)
	}
}

func TestInboundBaselineCoversMultiplePages(t *testing.T) {
	web := newFakeWebmail()
	for i := 0; i < inboundBatch+7; i++ {
		web.emails = append(web.emails, summary(fmt.Sprintf("hist-%02d", i), "lead@example.com", "历史"))
	}
	store := newFakeSeen()
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.SkippedInitial != inboundBatch+7 {
		t.Errorf("baseline skipped=%d, want %d", stats.SkippedInitial, inboundBatch+7)
	}
	if len(web.sent) != 0 {
		t.Errorf("baseline sent %d mails", len(web.sent))
	}
}

func TestInboundSkipsAutoGeneratedMail(t *testing.T) {
	web := newFakeWebmail(
		summary("dsn-1", "MAILER-DAEMON@example.com", "Undelivered Mail Returned to Sender"),
		summary("auto-1", "robot@example.com", "自动回复：我们已收到您的邮件"),
		summary("exchange-1", "MicrosoftExchange329e71ec88ae4615bbc36ab6ce41109e@example.com", "Undeliverable: [转发] 合作咨询"),
		summary("exchange-2", "postmaster@example.com", "Delivery has failed to these recipients or groups"),
		summary("real-1", "lead@example.com", "合作咨询"),
	)
	web.details["real-1"] = &webmail.EmailDetail{ID: "real-1", Text: "正文"}
	store := newFakeSeen("old")
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.SkippedAuto != 4 || stats.Forwarded != 1 || len(web.sent) != 1 {
		t.Errorf("stats=%+v sent=%d, want skippedAuto=4 forwarded=1", stats, len(web.sent))
	}
	for _, id := range []string{"dsn-1", "auto-1", "exchange-1", "exchange-2"} {
		if got := store.rows[id].Outcome; got != OutcomeSkippedAuto {
			t.Errorf("%s outcome=%q, want %q", id, got, OutcomeSkippedAuto)
		}
	}
}

func TestInboundEmptyBaselineDoesNotSwallowFirstMail(t *testing.T) {
	web := newFakeWebmail()
	store := newFakeSeen()
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("empty baseline: %v", err)
	}
	if stats.SkippedInitial != 0 || len(web.sent) != 0 {
		t.Fatalf("empty baseline stats=%+v", stats)
	}
	if empty, _ := store.Empty(context.Background()); empty {
		t.Fatal("empty baseline left no sentinel; the next real mail would be swallowed")
	}
	web.emails = []webmail.EmailSummary{summary("first-real", "lead@example.com", "第一封真实来信")}
	web.details["first-real"] = &webmail.EmailDetail{ID: "first-real", Text: "正文"}
	stats, err = RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if stats.Forwarded != 1 || len(web.sent) != 1 {
		t.Errorf("first real mail after empty baseline was not forwarded: stats=%+v", stats)
	}
}

func TestInboundRetriesFailedRowBelowSeenPage(t *testing.T) {
	web := newFakeWebmail()
	for i := 0; i < inboundBatch; i++ {
		id := fmt.Sprintf("seen-%02d", i)
		web.emails = append(web.emails, summary(id, "lead@example.com", "已处理"))
	}
	web.details["old-failed"] = &webmail.EmailDetail{ID: "old-failed", Text: "重试正文"}
	store := newFakeSeen()
	store.rows[baselineSentinelID] = SeenRecord{EmailID: baselineSentinelID, Outcome: OutcomeSkippedInitial}
	for i := 0; i < inboundBatch; i++ {
		store.rows[fmt.Sprintf("seen-%02d", i)] = SeenRecord{Outcome: OutcomeForwarded}
	}
	store.rows["old-failed"] = SeenRecord{EmailID: "old-failed", Outcome: OutcomeFailed}
	stats, err := RunInboundPass(context.Background(), web, store, inboundMailbox(),
		map[string]struct{}{"ops@example.com": {}}, nil)
	if err != nil {
		t.Fatalf("RunInboundPass: %v", err)
	}
	if stats.Forwarded != 1 || len(web.sent) != 1 {
		t.Errorf("failed row below seen page was not retried: stats=%+v sent=%d", stats, len(web.sent))
	}
	if got := store.rows["old-failed"].Outcome; got != OutcomeForwarded {
		t.Errorf("outcome = %q, want forwarded", got)
	}
}

func TestInboundRequiresInbox(t *testing.T) {
	web := newFakeWebmail()
	web.mailboxes = []webmail.MailboxInfo{{ID: "archive", Role: "archive"}}
	_, err := RunInboundPass(context.Background(), web, newFakeSeen("old"), inboundMailbox(), nil, nil)
	if err == nil {
		t.Fatal("missing inbox accepted")
	}
}

func TestForwardIdempotencyKeyIsStableASCII(t *testing.T) {
	key := forwardIdempotencyKey("邮件 id with spaces")
	if key != forwardIdempotencyKey("邮件 id with spaces") {
		t.Fatal("key is not deterministic")
	}
	for _, r := range key {
		if r < 0x21 || r > 0x7e {
			t.Fatalf("key %q contains non-visible rune %q", key, r)
		}
	}
}

func TestMailboxOwnedByHub(t *testing.T) {
	hub := contactAgentUsername()
	other := "someone"
	if !mailboxOwnedByHub(&mail.Mailbox{OwnerType: "account", OwnerActorKind: "agent", OwnerUsername: &hub}) {
		t.Fatal("hub-owned AI employee mailbox rejected")
	}
	for _, mb := range []*mail.Mailbox{
		nil,
		{OwnerType: "account", OwnerActorKind: "human", OwnerUsername: &hub},
		{OwnerType: "account", OwnerActorKind: "agent", OwnerUsername: &other},
		{OwnerType: "account", OwnerActorKind: "agent"},
	} {
		if mailboxOwnedByHub(mb) {
			t.Errorf("mailbox %+v accepted as hub-owned", mb)
		}
	}
}
