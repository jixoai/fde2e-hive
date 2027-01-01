package contact

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

const defaultTestDatabaseURL = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"

// requireDatabase mirrors the other packages' convention: TEST_DATABASE_URL is
// mandatory when present, otherwise an unreachable default skips.
func requireDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if url == "" {
		url = defaultTestDatabaseURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 4, ApplicationName: "hive-contact-test"})
	if err != nil {
		if os.Getenv("TEST_DATABASE_URL") != "" {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("DB integration tests skipped: cannot reach %s (%v); set TEST_DATABASE_URL", url, err)
	}
	t.Cleanup(pool.Close)
	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

// fakeMailControl is an enabled mail control plane that only records create
// requests; the real provisioning path (mail.CreateMailbox) is covered by the
// mail package.
type fakeMailControl struct {
	created       []mail.CreateMailboxParams
	agentUsername string
}

func (f *fakeMailControl) Enabled() bool { return true }

func (f *fakeMailControl) Config() mail.Config {
	return mail.Config{Enabled: true, Domain: "fde2e.com"}
}

func (f *fakeMailControl) CreateMailbox(_ context.Context, p mail.CreateMailboxParams) (*mail.Mailbox, error) {
	f.created = append(f.created, p)
	username := f.agentUsername
	if username == "" {
		username = contactAgentUsername()
	}
	return &mail.Mailbox{
		ID: "fake-mb", Address: p.LocalPart + "@fde2e.com", LocalPart: p.LocalPart,
		OwnerType: p.OwnerType, OwnerActorKind: "agent", OwnerUsername: &username,
		DisplayName: p.DisplayName, Status: "pending",
	}, nil
}

func newDBService(t *testing.T, pool *pgxpool.Pool, mailbox string) (*Service, *fakeMailControl) {
	t.Helper()
	mailSvc := &fakeMailControl{}
	svc := New(pool, mailSvc, newFakeWebmail(), Config{
		Enabled: true, Mailbox: mailbox, PollInterval: time.Minute,
	}, nil)
	return svc, mailSvc
}

// newIsolatedContactService builds a service whose contact-hub agent username
// and mailbox are unique per call, so DB tests never depend on (or race with)
// the shared production "contacthub" account or each other. The cleanup
// removes every row the test created in FK order.
func newIsolatedContactService(t *testing.T, pool *pgxpool.Pool, prefix string) (*Service, string, string) {
	t.Helper()
	suffix := strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	local := prefix + suffix
	username := local
	if len(username) > 30 {
		username = username[:30]
	}
	mailSvc := &fakeMailControl{agentUsername: username}
	svc := New(pool, mailSvc, newFakeWebmail(), Config{
		Enabled: true, Mailbox: local + "@fde2e.com", PollInterval: time.Minute,
		AgentUsername: username,
	}, nil)
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var agentID string
		if err := pool.QueryRow(cleanupCtx, `SELECT id::text FROM accounts WHERE username = $1`, username).Scan(&agentID); err != nil {
			return
		}
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM api_tokens WHERE account_id = $1::text::uuid`, agentID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM audit_events WHERE target_id IN (SELECT id::text FROM agent_attachments WHERE agent_account_id = $1::text::uuid) OR meta->>'agentAccountId' = $1 OR account_id = $1::text::uuid`, agentID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM agent_attachments WHERE agent_account_id = $1::text::uuid OR mentor_account_id = $1::text::uuid`, agentID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM mailboxes WHERE owner_account_id = $1::text::uuid`, agentID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id = $1::text::uuid`, agentID)
	})
	return svc, username, local + "@fde2e.com"
}

func TestSubmitListPatchExportAndSubscriptions(t *testing.T) {
	pool := requireDatabase(t)
	svc, _ := newDBService(t, pool, "contact@fde2e.com")
	ctx := context.Background()
	suffix := time.Now().Format("150405.000000000")

	var submissionIDs []string
	var subscriptionIDs []string
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for _, id := range submissionIDs {
			_, _ = pool.Exec(cleanupCtx, `DELETE FROM contact_submissions WHERE id = $1::uuid`, id)
		}
		for _, id := range subscriptionIDs {
			_, _ = pool.Exec(cleanupCtx, `DELETE FROM contact_subscriptions WHERE id = $1::uuid`, id)
		}
		targets := append(append([]string{}, submissionIDs...), subscriptionIDs...)
		if len(targets) > 0 {
			_, _ = pool.Exec(cleanupCtx, `DELETE FROM audit_events WHERE target_id = ANY($1::text[])`, targets)
		}
	})

	enterpriseID, err := svc.Submit(ctx, SubmitInput{
		Company: "ACME " + suffix, Industry: "制造业", Contact: "13800000000",
		ContactName: "张三", Scale: "200 人", Topics: []string{"AI 客服"},
		OpenA: "客服响应慢。", OpenB: "page=contact-v3;qs=12",
	})
	if err != nil {
		t.Fatalf("submit enterprise: %v", err)
	}
	submissionIDs = append(submissionIDs, enterpriseID)

	personalID, err := svc.Submit(ctx, SubmitInput{
		Company: "小明 " + suffix, Industry: "个人联系", Contact: "wx: xm",
		ContactName: "小明", OpenA: "想做一个个人知识库",
		OpenB: "page=contact-personal;t=1", ProfileRole: "独立开发者",
	})
	if err != nil {
		t.Fatalf("submit personal: %v", err)
	}
	submissionIDs = append(submissionIDs, personalID)

	if _, err := svc.Submit(ctx, SubmitInput{Industry: "个人联系", Company: "缺联系方式"}); err == nil {
		t.Fatal("incomplete personal submission accepted")
	}

	items, total, err := svc.List(ctx, ListFilter{Q: suffix, Page: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("list size = %d/%d, want 2", len(items), total)
	}
	personal := 0
	for _, item := range items {
		if item.Personal() {
			personal++
			fields := item.Fields()
			if fields.ProfileRole != "独立开发者" || fields.OpenA != "想做一个个人知识库" {
				t.Errorf("personal payload lost: %+v", fields)
			}
		}
	}
	if personal != 1 {
		t.Errorf("personal count = %d, want 1", personal)
	}
	if _, total, err := svc.List(ctx, ListFilter{Q: suffix, Type: "personal"}); err != nil || total != 1 {
		t.Errorf("personal filter total = %d, err %v", total, err)
	}
	if _, total, err := svc.List(ctx, ListFilter{Q: suffix, Type: "company"}); err != nil || total != 1 {
		t.Errorf("company filter total = %d, err %v", total, err)
	}

	// A notification job was enqueued with each submission.
	jobs, err := svc.claimFormJobs(ctx)
	if err != nil {
		t.Fatalf("claim form jobs: %v", err)
	}
	if len(jobs) < 2 {
		t.Errorf("claimed form jobs = %d, want >= 2", len(jobs))
	}

	actor := mail.Actor{Name: "tester"}
	if err := svc.PatchStatus(ctx, personalID, StatusReached, actor); err != nil {
		t.Fatalf("patch status: %v", err)
	}
	if err := svc.PatchStatus(ctx, personalID, "bogus", actor); err != ErrInvalidStatus {
		t.Errorf("invalid status error = %v, want ErrInvalidStatus", err)
	}
	if err := svc.PatchStatus(ctx, "11111111-1111-4111-8111-111111111111", StatusWon, actor); err != ErrNotFound {
		t.Errorf("missing submission error = %v, want ErrNotFound", err)
	}
	if n := countContactRows(t, pool, `SELECT count(*) FROM audit_events WHERE target_id = $1 AND event_type = 'contact.submission.update'`, personalID); n != 1 {
		t.Errorf("submission audit rows = %d, want 1", n)
	}
	items, total, err = svc.List(ctx, ListFilter{Q: suffix, Status: StatusReached})
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != personalID {
		t.Errorf("status filter = %d/%d err %v, want the personal lead", len(items), total, err)
	}

	raw, err := svc.ExportCSV(ctx, ListFilter{Q: suffix})
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if !strings.HasPrefix(string(raw), "\ufeff") {
		t.Error("export missing BOM")
	}
	if rows := strings.Count(string(raw), "\n"); rows != 3 {
		t.Errorf("CSV lines = %d, want 3 (header + 2)", rows)
	}
	selectedRaw, err := svc.ExportCSV(ctx, ListFilter{IDs: []string{personalID}})
	if err != nil {
		t.Fatalf("export selected: %v", err)
	}
	if rows := strings.Count(string(selectedRaw), "\n"); rows != 2 {
		t.Errorf("selected CSV lines = %d, want 2 (header + selected)", rows)
	}

	// Subscriptions: lowercase normalization, reactivation and soft disable.
	sub, err := svc.AddSubscription(ctx, " Ops@Example.COM ", nil, actor)
	if err != nil {
		t.Fatalf("add subscription: %v", err)
	}
	subscriptionIDs = append(subscriptionIDs, sub.ID)
	if sub.Email != "ops@example.com" || !sub.Active {
		t.Errorf("subscription = %+v", sub)
	}
	if _, err := svc.AddSubscription(ctx, "not-an-email", nil, actor); err != ErrInvalidEmail {
		t.Errorf("invalid email error = %v, want ErrInvalidEmail", err)
	}
	if err := svc.DisableSubscription(ctx, sub.ID, actor); err != nil {
		t.Fatalf("disable subscription: %v", err)
	}
	reactivated, err := svc.AddSubscription(ctx, "ops@example.com", nil, actor)
	if err != nil {
		t.Fatalf("reactivate subscription: %v", err)
	}
	if reactivated.ID != sub.ID || !reactivated.Active {
		t.Errorf("reactivation = %+v, want same row active", reactivated)
	}
	active, err := svc.ActiveSubscriberEmails(ctx)
	if err != nil {
		t.Fatalf("active subscribers: %v", err)
	}
	found := false
	for _, email := range active {
		if email == "ops@example.com" {
			found = true
		}
	}
	if !found {
		t.Errorf("active subscribers = %v, want ops@example.com", active)
	}
	// Two add facts: the first insert and the reactivation after the disable.
	if n := countContactRows(t, pool, `SELECT count(*) FROM audit_events WHERE target_id = $1 AND event_type = 'contact.subscription.add'`, sub.ID); n != 2 {
		t.Errorf("subscription add audits = %d, want 2", n)
	}
	if n := countContactRows(t, pool, `SELECT count(*) FROM audit_events WHERE target_id = $1 AND event_type = 'contact.subscription.remove'`, sub.ID); n != 1 {
		t.Errorf("subscription remove audits = %d, want 1", n)
	}
}

func TestSubmitGlobalHourlyCap(t *testing.T) {
	pool := requireDatabase(t)
	svc, _ := newDBService(t, pool, "contact@fde2e.com")
	ctx := context.Background()
	company := "cap-" + strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM contact_submissions WHERE company = $1`, company)
	})
	if _, err := pool.Exec(ctx, `
INSERT INTO contact_submissions (source, company, payload)
SELECT 'form', $1, '{}'::jsonb FROM generate_series(1, $2)`, company, maxFormSubmissionsPerHour); err != nil {
		t.Fatalf("seed hourly submissions: %v", err)
	}
	_, err := svc.SubmitNormalized(ctx, Normalized{Company: "cap-new", Contact: "cap@example.com"})
	if !errors.Is(err, ErrSubmitRateLimited) {
		t.Fatalf("submit error = %v, want ErrSubmitRateLimited", err)
	}
}

func TestDisableSubscriptionsCreatedBy(t *testing.T) {
	pool := requireDatabase(t)
	svc, _ := newDBService(t, pool, "contact@fde2e.com")
	ctx := context.Background()
	suffix := strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	username := "ct" + suffix
	if len(username) > 30 {
		username = username[:30]
	}
	email := "creator-" + suffix + "@example.com"
	var accountID string
	if err := pool.QueryRow(ctx, `
INSERT INTO accounts (username, display_name, realm, actor_kind, created_via)
VALUES ($1, 'Contact Test', 'internal', 'human', 'internal') RETURNING id::text`, username).Scan(&accountID); err != nil {
		t.Fatalf("create test account: %v", err)
	}
	var subID string
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM contact_subscriptions WHERE email = $1`, email)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM audit_events WHERE target_id = $1`, subID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id = $1::uuid`, accountID)
	})
	if err := pool.QueryRow(ctx, `
INSERT INTO contact_subscriptions (email, created_by) VALUES ($1, $2::uuid)
RETURNING id::text`, email, accountID).Scan(&subID); err != nil {
		t.Fatalf("insert subscription: %v", err)
	}

	items, err := svc.ListSubscriptions(ctx)
	if err != nil {
		t.Fatalf("list subscriptions: %v", err)
	}
	var found *Subscription
	for i := range items {
		if items[i].ID == subID {
			found = &items[i]
		}
	}
	if found == nil || found.CreatedByName != username {
		t.Fatalf("subscription creator = %+v, want %q", found, username)
	}

	disabled, err := svc.DisableSubscriptionsCreatedBy(ctx, accountID, mail.Actor{Name: "tester"})
	if err != nil {
		t.Fatalf("disable subscriptions by creator: %v", err)
	}
	if disabled != 1 {
		t.Errorf("disabled = %d, want 1", disabled)
	}
	var active bool
	if err := pool.QueryRow(ctx, `SELECT active FROM contact_subscriptions WHERE id = $1::uuid`, subID).Scan(&active); err != nil {
		t.Fatalf("read disabled subscription: %v", err)
	}
	if active {
		t.Error("subscription is still active after creator cleanup")
	}
	if n := countContactRows(t, pool, `SELECT count(*) FROM audit_events WHERE target_id = $1 AND event_type = 'contact.subscription.remove'`, subID); n != 1 {
		t.Errorf("creator cleanup audits = %d, want 1", n)
	}

	// The periodic safety net must catch the same state when no handler ran
	// (e.g. an expired grant): the account has no contact:manage grant.
	if _, err := pool.Exec(ctx, `UPDATE contact_subscriptions SET active = true WHERE id = $1::uuid`, subID); err != nil {
		t.Fatalf("reactivate test subscription: %v", err)
	}
	cleaned, err := svc.DisableOrphanedSubscriptions(ctx)
	if err != nil {
		t.Fatalf("disable orphaned subscriptions: %v", err)
	}
	if cleaned != 1 {
		t.Errorf("orphaned cleanup = %d, want 1", cleaned)
	}
	if err := pool.QueryRow(ctx, `SELECT active FROM contact_subscriptions WHERE id = $1::uuid`, subID).Scan(&active); err != nil {
		t.Fatalf("read orphaned-cleaned subscription: %v", err)
	}
	if active {
		t.Error("subscription is still active after orphan sweep")
	}
}

func TestEnsureMailboxProvisionsAgentMailboxOnce(t *testing.T) {
	pool := requireDatabase(t)
	address := "contact-" + strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "") + "@fde2e.com"
	svc, mailSvc := newDBService(t, pool, address)
	ctx := context.Background()

	mb, err := svc.ensureMailbox(ctx)
	if err != nil {
		t.Fatalf("ensureMailbox: %v", err)
	}
	if len(mailSvc.created) != 1 {
		t.Fatalf("create calls = %d, want 1", len(mailSvc.created))
	}
	params := mailSvc.created[0]
	if params.OwnerType != "account" || params.OwnerAccountID == nil || *params.OwnerAccountID == "" {
		t.Errorf("create params owner = %s/%v, want account/<agent account id>", params.OwnerType, params.OwnerAccountID)
	}
	var actorKind, realm string
	if err := pool.QueryRow(ctx, `SELECT actor_kind, realm FROM accounts WHERE id = $1::uuid`, *params.OwnerAccountID).Scan(&actorKind, &realm); err != nil {
		t.Fatalf("load created agent account: %v", err)
	}
	if actorKind != "agent" || realm != "internal" {
		t.Errorf("agent account = %s/%s, want agent/internal", actorKind, realm)
	}
	if params.DisplayName != "FDE2E Contact" || params.LocalPart == "" {
		t.Errorf("create params = %+v", params)
	}
	if mb.Address != address {
		t.Errorf("mailbox address = %q", mb.Address)
	}
}

// TestEnsureAgentAccountDefaultAttachment pins the contact-hub default
// attachment (change feat-agent-default-quick-access): the contact AI employee
// is idempotently attached to the default HiveOwner (earliest active internal
// human admin), only an actual insert writes the audit fact, and a revoked
// attachment is not resurrected. Uses a unique per-test agent username so it
// never depends on the shared "contacthub" account (reliable under -shuffle
// and repeated runs).
func TestEnsureAgentAccountDefaultAttachment(t *testing.T) {
	pool := requireDatabase(t)
	ctx := context.Background()
	adminID, err := defaultMentorAccountID(ctx, pool, "")
	if err != nil {
		t.Fatalf("resolve default mentor: %v", err)
	}
	var tempAdminID string
	if adminID == "" {
		// No admin seeded yet: create one for this test and remove it after.
		username := "ctadm" + strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
		if err := pool.QueryRow(ctx, `
			INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
			VALUES ($1, $1, 'internal', 'human', 'admin', 'active', 'internal')
			RETURNING id::text`, username).Scan(&tempAdminID); err != nil {
			t.Fatalf("seed temp admin: %v", err)
		}
		adminID = tempAdminID
		t.Cleanup(func() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id=$1::text::uuid`, tempAdminID)
		})
	}
	svc, _, _ := newIsolatedContactService(t, pool, "ctattach")
	agentID, err := svc.ensureAgentAccount(ctx)
	if err != nil {
		t.Fatalf("ensureAgentAccount: %v", err)
	}
	var pairID string
	if err := pool.QueryRow(ctx, `
		SELECT id::text FROM agent_attachments
		WHERE agent_account_id=$1::text::uuid AND mentor_account_id=$2::text::uuid AND revoked_at IS NULL`,
		agentID, adminID).Scan(&pairID); err != nil {
		t.Fatalf("default attachment missing for contact agent: %v", err)
	}
	auditCount := func() int {
		return countContactRows(t, pool, `
			SELECT count(*) FROM audit_events
			WHERE actor_name='contact' AND event_type='agent.attachment.create' AND meta->>'attachmentId'=$1`, pairID)
	}
	if got := auditCount(); got != 1 {
		t.Errorf("contact default attachment audit rows = %d, want 1", got)
	}
	// Idempotent: repeated ensure writes no new row and no new audit.
	if _, err := svc.ensureAgentAccount(ctx); err != nil {
		t.Fatalf("second ensureAgentAccount: %v", err)
	}
	if got := countContactRows(t, pool, `
		SELECT count(*) FROM agent_attachments WHERE agent_account_id=$1::text::uuid AND mentor_account_id=$2::text::uuid AND revoked_at IS NULL`,
		agentID, adminID); got != 1 {
		t.Errorf("active pairs after repeat = %d, want 1", got)
	}
	if got := auditCount(); got != 1 {
		t.Errorf("audit rows after repeat = %d, want 1 (no spam)", got)
	}
	// A revoked attachment is preserved as revoked and a fresh active row is
	// ensured on the next pass.
	if _, err := pool.Exec(ctx, `UPDATE agent_attachments SET revoked_at = now() WHERE id=$1::text::uuid`, pairID); err != nil {
		t.Fatalf("revoke default attachment: %v", err)
	}
	if _, err := svc.ensureAgentAccount(ctx); err != nil {
		t.Fatalf("ensureAgentAccount after revoke: %v", err)
	}
	if got := countContactRows(t, pool, `
		SELECT count(*) FROM agent_attachments WHERE agent_account_id=$1::text::uuid AND mentor_account_id=$2::text::uuid AND revoked_at IS NULL`,
		agentID, adminID); got != 1 {
		t.Errorf("active pairs after revoke+ensure = %d, want 1", got)
	}
}

// TestEnsureAgentAccountRejectsNonAgentPayload pins review P1-3: when the
// contact-hub username belongs to a human/external account (username is
// globally unique), ensureAgentAccount MUST NOT adopt that account, MUST NOT
// attach it, and MUST fail clearly instead of creating an attachment for a
// non-agent account. Uses a unique per-test username (no dependency on the
// shared "contacthub" account or test ordering).
func TestEnsureAgentAccountRejectsNonAgentPayload(t *testing.T) {
	pool := requireDatabase(t)
	ctx := context.Background()
	suffix := strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	username := "cthijack" + suffix
	if len(username) > 30 {
		username = username[:30]
	}
	// Seed a human account with the contact username (username is globally unique).
	var humanID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, 'Human Hijack', 'internal', 'human', 'user', 'active', 'internal')
		RETURNING id::text`, username).Scan(&humanID); err != nil {
		t.Fatalf("seed human contact username: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM api_tokens WHERE account_id=$1::text::uuid`, humanID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM audit_events WHERE meta->>'agentAccountId'=$1 OR target_id IN (SELECT id::text FROM agent_attachments WHERE agent_account_id=$1::text::uuid)`, humanID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM agent_attachments WHERE agent_account_id=$1::text::uuid OR mentor_account_id=$1::text::uuid`, humanID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id=$1::text::uuid`, humanID)
	})
	mailSvc := &fakeMailControl{agentUsername: username}
	svc := New(pool, mailSvc, newFakeWebmail(), Config{
		Enabled: true, Mailbox: username + "@fde2e.com", PollInterval: time.Minute,
		AgentUsername: username,
	}, nil)
	// Must not return the human account, and must not attach it.
	id, err := svc.ensureAgentAccount(ctx)
	if err == nil {
		t.Fatalf("ensureAgentAccount adopted non-agent account %s; want an error", id)
	}
	if id == humanID {
		t.Fatalf("ensureAgentAccount returned the human account id %s; want refusal", id)
	}
	if n := countContactRows(t, pool, `SELECT count(*) FROM agent_attachments WHERE agent_account_id=$1::text::uuid`, humanID); n != 0 {
		t.Errorf("human account got %d attachment rows, want 0", n)
	}
	// No new agent account was created under that username either.
	if n := countContactRows(t, pool, `SELECT count(*) FROM accounts WHERE username=$1 AND actor_kind='agent'`, username); n != 0 {
		t.Errorf("agent account created under hijacked username: %d rows", n)
	}
}

func TestSeedSubscribersIsIdempotentAndNeverReactivates(t *testing.T) {
	pool := requireDatabase(t)
	suffix := strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	email := "seed" + suffix + "@example.com"
	svc, _ := newDBService(t, pool, "contact@fde2e.com")
	svc.cfg.SeedSubscribers = []string{" " + strings.ToUpper(email) + " ", "not-an-email"}
	ctx := context.Background()
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM contact_subscriptions WHERE email = $1`, email)
	})

	svc.seedSubscribers(ctx)
	var active bool
	if err := pool.QueryRow(ctx, `SELECT active FROM contact_subscriptions WHERE email = $1`, email).Scan(&active); err != nil {
		t.Fatalf("seed row: %v", err)
	}
	if !active {
		t.Error("seeded subscriber is inactive")
	}
	if _, err := pool.Exec(ctx, `UPDATE contact_subscriptions SET active = false WHERE email = $1`, email); err != nil {
		t.Fatalf("disable seed row: %v", err)
	}
	svc.seedSubscribers(ctx)
	if err := pool.QueryRow(ctx, `SELECT active FROM contact_subscriptions WHERE email = $1`, email).Scan(&active); err != nil {
		t.Fatalf("reload seed row: %v", err)
	}
	if active {
		t.Error("seed re-activated a deliberately disabled subscriber")
	}
}

func countContactRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

func TestSeenStoreFailedOutcomeIsRetryable(t *testing.T) {
	pool := requireDatabase(t)
	seen := &pgSeenStore{pool: pool}
	ctx := context.Background()
	id := "retry-" + time.Now().Format("150405.000000000")
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM contact_mail_seen WHERE email_id = $1`, id)
	})
	if err := seen.Record(ctx, SeenRecord{EmailID: id, Outcome: OutcomeFailed}); err != nil {
		t.Fatalf("record failed: %v", err)
	}
	handled, err := seen.Contains(ctx, []string{id})
	if err != nil {
		t.Fatalf("contains after failure: %v", err)
	}
	if handled[id] {
		t.Fatal("failed mail is still treated as handled; it would never retry")
	}
	if err := seen.Record(ctx, SeenRecord{EmailID: id, Outcome: OutcomeForwarded}); err != nil {
		t.Fatalf("record forwarded: %v", err)
	}
	handled, err = seen.Contains(ctx, []string{id})
	if err != nil {
		t.Fatalf("contains after forward: %v", err)
	}
	if !handled[id] {
		t.Fatal("forwarded mail is not marked handled")
	}
}

func TestFormJobRetriesBeyondOldAttemptCap(t *testing.T) {
	pool := requireDatabase(t)
	svc, _ := newDBService(t, pool, "contact@fde2e.com")
	ctx := context.Background()
	id, err := svc.Submit(ctx, SubmitInput{Company: "重试客户", Contact: "wx: retry", OpenA: "重试"})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM contact_submissions WHERE id = $1::uuid`, id)
	})
	jobs, err := svc.claimFormJobs(ctx)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	var job formJob
	for _, candidate := range jobs {
		if candidate.SubmissionID == id {
			job = candidate
		}
	}
	if job.ID == "" {
		t.Fatal("form job not claimed")
	}
	job.Attempts = 99
	if err := svc.retryFormJob(ctx, job, context.DeadlineExceeded); err != nil {
		t.Fatalf("retry: %v", err)
	}
	var status string
	var attempts int
	if err := pool.QueryRow(ctx, `SELECT status, attempts FROM contact_mail_jobs WHERE id = $1::uuid`, job.ID).Scan(&status, &attempts); err != nil {
		t.Fatalf("load job: %v", err)
	}
	if status != "pending" || attempts != 100 {
		t.Fatalf("job = %s/%d, want pending/100 (quota exhaustion must not drop the notification)", status, attempts)
	}
}

func TestPersonalFilterIncludesModeOnlyRows(t *testing.T) {
	pool := requireDatabase(t)
	svc, _ := newDBService(t, pool, "contact@fde2e.com")
	company := "历史模式行 " + time.Now().Format("150405.000000000")
	var id string
	if err := pool.QueryRow(t.Context(), `
		INSERT INTO contact_submissions (source, company, industry, contact, payload, status)
		VALUES ('form', $1, '其他行业', 'wx: legacy', '{"mode":"personal"}'::jsonb, 'new')
		RETURNING id::text`, company).Scan(&id); err != nil {
		t.Fatalf("insert mode-only row: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `DELETE FROM contact_submissions WHERE id = $1::uuid`, id)
	})

	items, total, err := svc.List(t.Context(), ListFilter{Q: company, Type: "personal"})
	if err != nil {
		t.Fatalf("personal filter: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != id {
		t.Errorf("mode-only personal filter = %d/%d, want the row", len(items), total)
	}
	if _, total, err := svc.List(t.Context(), ListFilter{Q: company, Type: "company"}); err != nil || total != 0 {
		t.Errorf("company filter total = %d, err %v, want 0", total, err)
	}
}
