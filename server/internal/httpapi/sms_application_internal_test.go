package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/session"
	"github.com/jixoai/fde2e-hive/server/internal/sms"
)

const smsInternalTestAuthSecret = "sms-internal-test-secret-0123456789abcdef"

// cancelAfterProvider wraps the real Aliyun adapter and cancels the caller's
// request context immediately after the upstream RPC succeeds — simulating a
// client disconnect right after the provider accepted a remote change.
type cancelAfterProvider struct {
	inner  sms.Provider
	mu     sync.Mutex
	cancel func()
}

func (p *cancelAfterProvider) setCancel(cancel func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancel = cancel
}

func (p *cancelAfterProvider) afterSuccess() {
	p.mu.Lock()
	cancel := p.cancel
	p.cancel = nil
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (p *cancelAfterProvider) Name() string { return p.inner.Name() }
func (p *cancelAfterProvider) Send(ctx context.Context, req sms.SendRequest, cfg sms.Config) (sms.SendResult, error) {
	return p.inner.Send(ctx, req, cfg)
}
func (p *cancelAfterProvider) QueryStatus(ctx context.Context, req sms.QueryStatusRequest, cfg sms.Config) (sms.QueryStatusResult, error) {
	return p.inner.QueryStatus(ctx, req, cfg)
}
func (p *cancelAfterProvider) Check(ctx context.Context, cfg sms.Config) error {
	return p.inner.Check(ctx, cfg)
}
func (p *cancelAfterProvider) SubmitSignature(ctx context.Context, req sms.SignatureSubmitRequest, cfg sms.Config) (sms.SignatureSubmitResult, error) {
	res, err := p.inner.SubmitSignature(ctx, req, cfg)
	if err == nil {
		p.afterSuccess()
	}
	return res, err
}
func (p *cancelAfterProvider) ResubmitSignature(ctx context.Context, req sms.SignatureSubmitRequest, cfg sms.Config) (sms.SignatureSubmitResult, error) {
	res, err := p.inner.ResubmitSignature(ctx, req, cfg)
	if err == nil {
		p.afterSuccess()
	}
	return res, err
}
func (p *cancelAfterProvider) QuerySignature(ctx context.Context, signName string, cfg sms.Config) (sms.SignatureStatusResult, error) {
	res, err := p.inner.QuerySignature(ctx, signName, cfg)
	if err == nil {
		p.afterSuccess()
	}
	return res, err
}
func (p *cancelAfterProvider) SubmitTemplate(ctx context.Context, req sms.TemplateSubmitRequest, cfg sms.Config) (sms.TemplateSubmitResult, error) {
	res, err := p.inner.SubmitTemplate(ctx, req, cfg)
	if err == nil {
		p.afterSuccess()
	}
	return res, err
}
func (p *cancelAfterProvider) ResubmitTemplate(ctx context.Context, req sms.TemplateSubmitRequest, cfg sms.Config) (sms.TemplateSubmitResult, error) {
	res, err := p.inner.ResubmitTemplate(ctx, req, cfg)
	if err == nil {
		p.afterSuccess()
	}
	return res, err
}
func (p *cancelAfterProvider) QueryTemplate(ctx context.Context, templateCode string, cfg sms.Config) (sms.TemplateStatusResult, error) {
	res, err := p.inner.QueryTemplate(ctx, templateCode, cfg)
	if err == nil {
		p.afterSuccess()
	}
	return res, err
}
func (p *cancelAfterProvider) ListSignatures(ctx context.Context, cfg sms.Config) ([]sms.SignatureListing, error) {
	return p.inner.ListSignatures(ctx, cfg)
}
func (p *cancelAfterProvider) ListTemplates(ctx context.Context, cfg sms.Config) ([]sms.TemplateListing, error) {
	return p.inner.ListTemplates(ctx, cfg)
}

func newSMSInternalAPI(t *testing.T, pool *pgxpool.Pool, factory func(string) (sms.Provider, error)) *api {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &api{
		cfg: Config{
			AuthSecret:       smsInternalTestAuthSecret,
			SMSAllowLoopback: true,
		},
		pool:               pool,
		sms:                sms.NewStore(pool),
		logger:             logger,
		smsProviderFactory: factory,
	}
}

func smsInternalAccount(t *testing.T, pool *pgxpool.Pool, username string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `
INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, must_change_password, created_via)
VALUES ($1, $1, 'internal', 'human', 'admin', 'active', false, 'internal')
RETURNING id::text`, username).Scan(&id); err != nil {
		t.Fatalf("seed internal sms account: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE account_id = $1::uuid OR target_id = $1::text`, id)
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE id = $1::uuid`, id)
	})
	return id
}

func smsInternalSessionCtx(accountID, username string) context.Context {
	snap := session.Snapshot{
		AccountID: accountID,
		Account: session.Account{
			ID: accountID, Username: username, Realm: "internal", ActorKind: "human", Role: "admin", Status: "active",
		},
	}
	return withSession(context.Background(), snap)
}

// fakeProviderActions answers the four selector actions for the cancel tests.
func fakeProviderActionServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		action := r.PostForm.Get("Action")
		switch action {
		case "CreateSmsSign", "UpdateSmsSign":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code": "OK", "SignName": r.PostForm.Get("SignName"), "RequestId": "r-cs",
			})
		case "GetSmsSign":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code": "OK", "SignName": r.PostForm.Get("SignName"), "SignStatus": 1, "RequestId": "r-gs",
			})
		case "CreateSmsTemplate", "UpdateSmsTemplate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code": "OK", "TemplateCode": "SMS_INTERNAL", "RequestId": "r-ct",
			})
		case "GetSmsTemplate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code": "OK", "TemplateCode": r.PostForm.Get("TemplateCode"), "TemplateName": "验证码",
				"TemplateStatus": "1", "RelatedSignName": "Hive", "RequestId": "r-gt",
			})
		default:
			t.Errorf("unexpected action %q", action)
			http.Error(w, "bad", 400)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// smsInternalFixture seeds group/RAM account/active channel bound to the fake
// provider server for handler-level tests, plus an approved signature (for
// template submission) and a draft signature (for signature submission).
func smsInternalFixture(t *testing.T, a *api, pool *pgxpool.Pool, endpoint, suffix string) (groupID, draftSigID string) {
	t.Helper()
	ctx := context.Background()
	group, err := a.sms.CreateGroup(ctx, sms.GroupInput{Slug: "in" + suffix, Name: "内部测试组"}, sms.Actor{Name: "test"})
	if err != nil {
		t.Fatalf("create internal group: %v", err)
	}
	ramID, err := sms.NewID()
	if err != nil {
		t.Fatalf("ram id: %v", err)
	}
	// One LIFO cleanup handles the FK RESTRICT between sms_channels and
	// aliyun_ram_accounts: deleting the group cascades its channels/signatures/
	// templates first, only then can the bound RAM account be removed. Audits
	// for every child created under the group (channel/signature/template
	// create/update/submit/sync rows target their own ids) and the RAM account
	// are removed by id before the rows go.
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := pool.Exec(c, `
DELETE FROM audit_events
WHERE target_id = $1 OR target_id = $2
   OR target_id IN (SELECT id::text FROM sms_channels WHERE group_id = $1::uuid)
   OR target_id IN (SELECT id::text FROM sms_signatures WHERE group_id = $1::uuid)
   OR target_id IN (SELECT id::text FROM sms_templates WHERE group_id = $1::uuid)`,
			group.ID, ramID); err != nil {
			t.Errorf("cleanup internal sms audit rows: %v", err)
		}
		if _, err := pool.Exec(c, `DELETE FROM sms_groups WHERE id = $1::uuid`, group.ID); err != nil {
			t.Errorf("cleanup internal sms group: %v", err)
		}
		if _, err := pool.Exec(c, `DELETE FROM aliyun_ram_accounts WHERE id = $1::uuid`, ramID); err != nil {
			t.Errorf("cleanup internal ram account: %v", err)
		}
		var leftovers int
		if err := pool.QueryRow(c, `
SELECT (SELECT count(*) FROM sms_channels WHERE group_id = $1::uuid)
     + (SELECT count(*) FROM sms_signatures WHERE group_id = $1::uuid)
     + (SELECT count(*) FROM sms_templates WHERE group_id = $1::uuid)
     + (SELECT count(*) FROM sms_groups WHERE id = $1::uuid)
     + (SELECT count(*) FROM aliyun_ram_accounts WHERE id = $2::uuid)`, group.ID, ramID).Scan(&leftovers); err != nil {
			t.Errorf("cleanup internal sms residue check: %v", err)
		} else if leftovers != 0 {
			t.Errorf("internal sms fixture left %d rows behind", leftovers)
		}
		var auditLeftovers int
		if err := pool.QueryRow(c, `
SELECT count(*) FROM audit_events
WHERE target_id = $1 OR target_id = $2
   OR meta->>'groupId' = $1 OR meta->>'ramAccountId' = $2`, group.ID, ramID).Scan(&auditLeftovers); err != nil {
			t.Errorf("cleanup internal sms audit residue check: %v", err)
		} else if auditLeftovers != 0 {
			t.Errorf("internal sms fixture left %d audit rows behind", auditLeftovers)
		}
	})

	sealedAK, apiErr := a.aliyunRAMSeal(ramID, "access-key-id", "AKID-INT-1234567890")
	if apiErr != nil {
		t.Fatalf("seal ak: %v", apiErr)
	}
	sealedSK, apiErr := a.aliyunRAMSeal(ramID, "access-key-secret", "SECRET-INT-XYZ")
	if apiErr != nil {
		t.Fatalf("seal sk: %v", apiErr)
	}
	if _, err := a.ramAccounts().Create(ctx, aliyunRAMAccountCreateRow{
		ID: ramID, Name: "内部账户-" + suffix, AccessKeyIDMask: "AKID••••7890",
		AccessKeyIDSealed: sealedAK, AccessKeySecretSld: sealedSK, Status: aliyunRAMStatusActive,
	}, sms.Actor{Name: "test"}); err != nil {
		t.Fatalf("create internal ram account: %v", err)
	}
	if _, err := a.sms.CreateChannel(ctx, group.ID, sms.ChannelInput{
		Name: "内部通道-" + suffix, Provider: sms.ProviderAliyun, Endpoint: endpoint,
		RamAccountID: ramID, Status: "active", Priority: 100,
	}, sms.Actor{Name: "test"}); err != nil {
		t.Fatalf("create internal channel: %v", err)
	}
	sig, err := a.sms.CreateSignature(ctx, group.ID, "Hive", "", "", sms.Actor{Name: "test"})
	if err != nil {
		t.Fatalf("create internal signature: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE sms_signatures SET status = 'approved' WHERE id = $1::uuid`, sig.ID); err != nil {
		t.Fatalf("seed approved internal signature: %v", err)
	}
	draft, err := a.sms.CreateSignature(ctx, group.ID, "DraftSign", "", "", sms.Actor{Name: "test"})
	if err != nil {
		t.Fatalf("create internal draft signature: %v", err)
	}
	return group.ID, draft.ID
}

// TestSMSProviderLocalWriteSurvivesClientDisconnect pins P1-1: after the
// provider accepts a signature/template submit or sync, a cancelled request
// context (client gone) must not roll back the local status update or its
// audit row. Each handler runs with the request context cancelled inside the
// provider wrapper right after the upstream RPC succeeds.
func TestSMSProviderLocalWriteSurvivesClientDisconnect(t *testing.T) {
	pool := requireGateTestDatabase(t)
	srv := fakeProviderActionServer(t)

	wrapper := &cancelAfterProvider{inner: &sms.AliyunProvider{}}
	factory := func(name string) (sms.Provider, error) {
		if name != sms.ProviderAliyun {
			return sms.New(name)
		}
		return wrapper, nil
	}
	a := newSMSInternalAPI(t, pool, factory)
	suffix := gateTestSuffix(t)
	groupID, sigID := smsInternalFixture(t, a, pool, srv.URL, suffix)
	accountID := smsInternalAccount(t, pool, "inadmin"+suffix)
	baseCtx := smsInternalSessionCtx(accountID, "inadmin"+suffix)

	// 1) signature submit with client disconnect after CreateSmsSign.
	reqCtx, cancel := context.WithCancel(baseCtx)
	wrapper.setCancel(cancel)
	out, err := a.smsSignatureSubmit(reqCtx, &smsSignatureSubmitInput{
		ID: sigID,
		Body: struct {
			QualificationID int     `json:"qualificationId" minimum:"1" doc:"阿里云资质 id（正整数，必填）"`
			SignSource      int     `json:"signSource" minimum:"0" maximum:"5" doc:"签名来源（0–5，必填）"`
			SignType        *int    `json:"signType,omitempty" minimum:"0" maximum:"1" doc:"签名类型（0 验证码 / 1 通用，可选）"`
			Remark          *string `json:"remark,omitempty" maxLength:"200" doc:"备注（≤200，可选；rejected 重提时可修改后由 UpdateSmsSign 送审）"`
		}{QualificationID: 12345, SignSource: 1},
	})
	if err != nil {
		t.Fatalf("signature submit with cancelled request context failed: %v", err)
	}
	if out.Body.Signature.Status != sms.SignatureSubmitted {
		t.Fatalf("submit returned status = %q, want submitted", out.Body.Signature.Status)
	}
	if got, getErr := a.sms.GetSignature(baseCtx, sigID); getErr != nil || got.Status != sms.SignatureSubmitted {
		t.Fatalf("local signature status after disconnect = %+v, %v", got, getErr)
	}
	var audits int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE event_type = 'sms.signature.submit' AND target_id = $1`, sigID).Scan(&audits); err != nil {
		t.Fatalf("count submit audits: %v", err)
	}
	if audits != 1 {
		t.Fatalf("submit audits after disconnect = %d, want 1", audits)
	}

	// 2) signature sync with client disconnect after GetSmsSign.
	reqCtx, cancel = context.WithCancel(baseCtx)
	wrapper.setCancel(cancel)
	syncOut, err := a.smsSignatureSync(reqCtx, &smsSignatureIDInput{ID: sigID})
	if err != nil {
		t.Fatalf("signature sync with cancelled request context failed: %v", err)
	}
	if syncOut.Body.Signature.Status != sms.SignatureApproved || !syncOut.Body.Changed {
		t.Fatalf("sync result = %+v", syncOut.Body)
	}
	if got, getErr := a.sms.GetSignature(baseCtx, sigID); getErr != nil || got.Status != sms.SignatureApproved {
		t.Fatalf("local signature status after sync disconnect = %+v, %v", got, getErr)
	}
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE event_type = 'sms.signature.sync' AND target_id = $1`, sigID).Scan(&audits); err != nil {
		t.Fatalf("count sync audits: %v", err)
	}
	if audits != 1 {
		t.Fatalf("signature sync audits after disconnect = %d, want 1", audits)
	}

	// 3) template submit with client disconnect after CreateSmsTemplate.
	ctx := context.Background()
	tpl, err := a.sms.CreateTemplate(ctx, groupID, sms.TemplateCreate{
		Name: "验证码", Category: sms.CategoryOTP, Content: "【Hive】您的验证码是{{code}}，5分钟内有效。",
	}, sms.Actor{Name: "test"})
	if err != nil {
		t.Fatalf("create internal template: %v", err)
	}
	signName := "Hive"
	reqCtx, cancel = context.WithCancel(baseCtx)
	wrapper.setCancel(cancel)
	tplOut, err := a.smsTemplateSubmit(reqCtx, &smsTemplateSubmitInput{
		ID: tpl.ID,
		Body: struct {
			SignName     *string `json:"signName,omitempty" maxLength:"25" doc:"关联的已审核签名名称（缺省按 providerRefs.aliyun.signName → 通道默认签名 → 分组最早 approved 签名解析）"`
			Remark       *string `json:"remark,omitempty" maxLength:"200" doc:"备注（≤200，可选）"`
			TemplateRule *string `json:"templateRule,omitempty" doc:"变量规则 JSON 字符串（缺省自动生成）"`
		}{SignName: &signName},
	})
	if err != nil {
		t.Fatalf("template submit with cancelled request context failed: %v", err)
	}
	if tplOut.Body.Template.Status != sms.TemplateSubmitted {
		t.Fatalf("template submit status = %q, want submitted", tplOut.Body.Template.Status)
	}
	stored, err := a.sms.GetTemplate(baseCtx, tpl.ID)
	if err != nil || stored.Status != sms.TemplateSubmitted ||
		stored.ProviderRefs.Aliyun == nil || stored.ProviderRefs.Aliyun.TemplateCode != "SMS_INTERNAL" {
		t.Fatalf("stored template after disconnect = %+v, %v", stored, err)
	}
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE event_type = 'sms.template.submit' AND target_id = $1`, tpl.ID).Scan(&audits); err != nil {
		t.Fatalf("count template submit audits: %v", err)
	}
	if audits != 1 {
		t.Fatalf("template submit audits after disconnect = %d, want 1", audits)
	}

	// 4) template sync with client disconnect after GetSmsTemplate.
	reqCtx, cancel = context.WithCancel(baseCtx)
	wrapper.setCancel(cancel)
	tplSync, err := a.smsTemplateSync(reqCtx, &smsTemplateIDInput{ID: tpl.ID})
	if err != nil {
		t.Fatalf("template sync with cancelled request context failed: %v", err)
	}
	if tplSync.Body.Template.Status != sms.TemplateApproved || !tplSync.Body.Changed {
		t.Fatalf("template sync result = %+v", tplSync.Body)
	}
	stored, err = a.sms.GetTemplate(baseCtx, tpl.ID)
	if err != nil || stored.Status != sms.TemplateApproved {
		t.Fatalf("stored template after sync disconnect = %+v, %v", stored, err)
	}
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_events WHERE event_type = 'sms.template.sync' AND target_id = $1`, tpl.ID).Scan(&audits); err != nil {
		t.Fatalf("count template sync audits: %v", err)
	}
	if audits != 1 {
		t.Fatalf("template sync audits after disconnect = %d, want 1", audits)
	}
}

// TestSMSDurableAfterProviderRetriesOnce verifies the local-write helper
// retries a failed store write once and surfaces the error only after both
// attempts fail.
func TestSMSDurableAfterProviderRetriesOnce(t *testing.T) {
	a := &api{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), cfg: Config{AuthSecret: smsInternalTestAuthSecret}}
	attempts := 0
	err := a.smsDurableAfterProvider(context.Background(), "test", func(ctx context.Context) error {
		attempts++
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempts == 1 {
			return sms.ErrConflict
		}
		return nil
	})
	if err != nil {
		t.Fatalf("retry helper returned error after second attempt succeeded: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}

	// Both attempts fail → the mapped error is returned.
	attempts = 0
	err = a.smsDurableAfterProvider(context.Background(), "test", func(context.Context) error {
		attempts++
		return sms.ErrConflict
	})
	if attempts != 2 {
		t.Fatalf("failing attempts = %d, want 2", attempts)
	}
	var apiErr *apierr.Error
	if !errors.As(err, &apiErr) || apiErr.Status() != http.StatusConflict {
		t.Fatalf("exhausted error = %v, want 409 apierr", err)
	}

	// The helper detaches from request cancellation: even a cancelled parent
	// context yields a live write context.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	sawLiveCtx := false
	if err := a.smsDurableAfterProvider(cancelled, "test", func(ctx context.Context) error {
		sawLiveCtx = ctx.Err() == nil
		return nil
	}); err != nil {
		t.Fatalf("cancelled parent helper error: %v", err)
	}
	if !sawLiveCtx {
		t.Fatal("durable write context inherited request cancellation")
	}
}
