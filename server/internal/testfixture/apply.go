package testfixture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/attachmenttoken"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	fixtureDefaultQuotaBytes int64 = 512 << 20 // 512 MiB
	fixtureMaxQuotaBytes     int64 = 2 << 30   // 2 GiB
	fixtureMinQuotaBytes     int64 = 64 << 20  // 64 MiB floor (mirrors mail.ValidateQuota)
)

var (
	fixtureMailLocalPartRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,62}[a-z0-9]$`)
	fixtureReservedLocals  = map[string]bool{
		"postmaster": true, "abuse": true, "admin": true, "root": true,
		"mailer-daemon": true, "hostmaster": true, "webmaster": true,
	}
)

// accountPlan is one account creation resolved BEFORE the transaction starts:
// passwords are hashed with argon2 (CPU-heavy) outside the transaction so the
// single transaction stays short.
type accountPlan struct {
	key          string
	username     string
	displayName  string
	realm        string
	actorKind    string
	role         string
	status       string
	mustChange   bool
	password     string
	passwordHash string
	capabilities []string
	attributes   map[string]json.RawMessage
	email        string
	stepIndex    int // >=0 for create_account steps, -1 for declared accounts
}

// accountState is a created run account tracked while steps execute.
type accountState struct {
	key         string
	id          string
	username    string
	displayName string
	realm       string
	actorKind   string
	role        string
	status      string
}

type attachmentState struct {
	label     string
	id        string
	agentKey  string
	mentorKey string
	expiresAt *time.Time
}

// applyState carries the run state while the transaction executes.
type applyState struct {
	runID            string
	runShort         string
	actor            Actor
	opts             Options
	now              time.Time
	accounts         map[string]*accountState // by key
	accountList      []*accountState          // declaration/creation order
	handles          Handles
	meta             runMeta
	tokensByID       map[string]TokenHandle
	tokensByKey      map[string]TokenHandle // label -> handle
	attByLabel       map[string]*attachmentState
	attByPair        map[string]*attachmentState // agentKey+"\x00"+mentorKey (latest active)
	mailByLabel      map[string]*MailboxHandle
	mailByID         map[string]*MailboxHandle
	reconcile        bool
	reconcileTimeout time.Duration
}

// Apply executes a declarative fixture scenario inside ONE database
// transaction: declared accounts are created first (in order), then the steps
// run in order. Any failure rolls the whole run back — no partial accounts,
// grants, mailboxes, tokens or run row survive. On success it returns the run
// ledger row and the one-time Handles (with plaintext passwords/tokens); the
// persisted spec/meta/audit rows never contain secrets.
//
// mailSvc may be nil (unit tests without a mail engine). A scenario containing
// reconcile_mail requires an enabled mail service and is rejected before any
// write when it is missing. reconcile_mail runs after the transaction commits
// (the reconciler uses its own connections and cannot see uncommitted rows);
// if it does not settle within its timeout the run is marked failed (accounts
// kept so Cleanup can retry) and a retryable error is returned.
func Apply(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service, actor Actor, scene *Scenario, opts Options) (*Run, *Handles, *apierr.Error) {
	if pool == nil {
		return nil, nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "数据库未配置")
	}
	if apiErr := scene.Validate(); apiErr != nil {
		return nil, nil, apiErr
	}
	// A reconcile_mail step needs a working mail service; reject before any
	// write so the caller gets a clear validation error instead of a half-run.
	hasReconcile := false
	// issue_attachment_token MUST derive through the same shared derivation as
	// the production quick-access path (issue #76), so it needs the HMAC key
	// derived from AUTH_SECRET. Missing key is a fixture configuration error,
	// never a silent random-token fallback; reject before any write.
	hasAttachmentToken := false
	for i := range scene.Steps {
		if scene.Steps[i].Op == OpReconcileMail {
			hasReconcile = true
		}
		if scene.Steps[i].Op == OpIssueAttachmentToken {
			hasAttachmentToken = true
		}
	}
	if hasReconcile && (mailSvc == nil || !mailSvc.Enabled()) {
		return nil, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"邮件服务未启用，无法执行 reconcile_mail 步骤").
			WithHint("MAIL_ENGINE_URL 与 MAIL_ADMIN_PASSWORD 未配置时，reconcile_mail 不可用")
	}
	if hasAttachmentToken && len(opts.AttachmentTokenKey) == 0 {
		return nil, nil, attachmentTokenKeyMissing()
	}

	runID, err := newUUIDv4()
	if err != nil {
		return nil, nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "生成夹具运行 id 失败")
	}
	runShort := runShortHex(runID)
	now := opts.now()

	// Resolve every account creation (declared + create_account steps) and hash
	// passwords outside the transaction.
	plans, planByStep, apiErr := prepareAccountPlans(scene, runShort, opts)
	if apiErr != nil {
		return nil, nil, apiErr
	}

	ttlMinutes := scene.EffectiveTTLMinutes(opts.ttlDefault())
	expiresAt := now.Add(time.Duration(ttlMinutes) * time.Minute)
	specRaw, marshalErr := json.Marshal(scene.Redacted())
	if marshalErr != nil {
		return nil, nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "序列化夹具场景失败")
	}

	tx, beginErr := pool.Begin(ctx)
	if beginErr != nil {
		return nil, nil, databaseError(beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := sqlcgen.New(tx)

	st := &applyState{
		runID: runID, runShort: runShort, actor: actor, opts: opts, now: now,
		accounts: map[string]*accountState{},
		handles: Handles{
			Accounts:    map[string]AccountHandle{},
			Tokens:      map[string]TokenHandle{},
			Attachments: map[string]AttachmentHandle{},
			Mailboxes:   map[string]MailboxHandle{},
		},
		tokensByKey: map[string]TokenHandle{},
		attByLabel:  map[string]*attachmentState{},
		attByPair:   map[string]*attachmentState{},
		mailByLabel: map[string]*MailboxHandle{},
		mailByID:    map[string]*MailboxHandle{},
	}

	createdBy := actor.AccountID
	if _, execErr := tx.Exec(ctx, `
		INSERT INTO test_fixture_runs (id, name, state, auto_cleanup, spec, created_by, created_at, expires_at, meta)
		VALUES ($1::uuid, $2, 'active', $3, $4::jsonb, $5::text::uuid, $6, $7, '{}'::jsonb)`,
		runID, scene.Name, scene.AutoCleanupEnabled(), string(specRaw), createdBy, now, expiresAt); execErr != nil {
		return nil, nil, databaseError(execErr)
	}

	// Declared accounts first, in declaration order.
	for i := range plans {
		plan := &plans[i]
		if plan.stepIndex >= 0 {
			continue
		}
		if apiErr := st.createAccount(ctx, tx, q, plan, -1); apiErr != nil {
			return nil, nil, apiErr
		}
	}

	// Steps in order.
	for i := range scene.Steps {
		step := &scene.Steps[i]
		var stepErr *apierr.Error
		switch step.Op {
		case OpCreateAccount:
			stepErr = st.createAccount(ctx, tx, q, planByStep[i], i)
		case OpGrantCapability:
			stepErr = st.grantCapability(ctx, tx, q, step)
		case OpRevokeCapability:
			stepErr = st.revokeCapability(ctx, tx, q, step)
		case OpSetAttribute:
			stepErr = st.setAttribute(ctx, tx, q, step)
		case OpCreateAPIToken:
			stepErr = st.createAPIToken(ctx, tx, q, step)
		case OpCreateMailbox:
			stepErr = st.createMailbox(ctx, tx, q, mailSvc, step)
		case OpUpdateMailbox:
			stepErr = st.updateMailbox(ctx, tx, q, mailSvc, step)
		case OpSetMailboxStatus:
			stepErr = st.setMailboxStatus(ctx, tx, q, step)
		case OpAttachAgent:
			stepErr = st.attachAgent(ctx, tx, q, step)
		case OpIssueAttachmentToken:
			stepErr = st.issueAttachmentToken(ctx, tx, q, step)
		case OpReconcileMail:
			st.reconcile = true
			timeout := opts.reconcileTimeout()
			if step.TimeoutSeconds > 0 {
				timeout = time.Duration(step.TimeoutSeconds) * time.Second
			}
			st.reconcileTimeout = timeout
		case OpRevokeAPIToken:
			stepErr = st.revokeAPIToken(ctx, tx, q, step)
		case OpRevokeAttachment:
			stepErr = st.revokeAttachment(ctx, tx, q, step)
		default:
			stepErr = apierr.New(http.StatusBadRequest, apierr.CodeValidation, "不支持的步骤操作："+step.Op).
				WithDetails(apierr.Detail{Message: "未知步骤操作", Location: "steps[" + itoa(i) + "].op"})
		}
		if stepErr != nil {
			return nil, nil, stepErr
		}
	}

	// Persist non-secret run metadata + the create audit fact in the same tx.
	metaRaw, metaErr := json.Marshal(st.meta)
	if metaErr != nil {
		return nil, nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "序列化夹具元数据失败")
	}
	if _, execErr := tx.Exec(ctx, `UPDATE test_fixture_runs SET meta = $2::jsonb WHERE id = $1::uuid`, runID, string(metaRaw)); execErr != nil {
		return nil, nil, databaseError(execErr)
	}
	if auditErr := audit.Insert(ctx, q, audit.Event{
		AccountID:  actor.AccountID,
		ActorName:  actorName(actor),
		EventType:  AuditRunCreate,
		Summary:    audit.Summary(AuditRunCreate, ""),
		Severity:   audit.SeverityInfo,
		IP:         actor.IP,
		UserAgent:  actor.UserAgent,
		TargetKind: "test_fixture",
		TargetID:   &runID,
		Meta: map[string]any{
			"runId":        runID,
			"fixtureRunId": runID,
			"name":         scene.Name,
			"accounts":     len(st.accountList),
			"tokens":       len(st.handles.Tokens),
			"attachments":  len(st.handles.Attachments),
			"mailboxes":    len(st.handles.Mailboxes),
			"autoCleanup":  scene.AutoCleanupEnabled(),
			"ttlMinutes":   ttlMinutes,
			"state":        StateActive,
		},
	}); auditErr != nil {
		return nil, nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "写入夹具审计失败，已回滚")
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, nil, databaseError(commitErr)
	}

	// Copy handles out (so callers cannot mutate internal state) and build Run.
	run := &Run{
		ID: runID, Name: scene.Name, State: StateActive,
		AutoCleanup: scene.AutoCleanupEnabled(), CreatedAt: now, ExpiresAt: &expiresAt,
	}
	handles := st.handles
	if hasReconcile {
		if apiErr := st.runReconcileAfterCommit(ctx, pool, mailSvc); apiErr != nil {
			// The run row/accounts already exist; mark the run failed so the
			// error is observable and Cleanup can retry. Never silently succeed.
			// A reconcile failure (engine create failed / timeout) is a
			// RETRYABLE failure: meta.retryable=true so the TTL janitor picks
			// the run up after expiry (CleanupExpired selects failed+retryable),
			// and meta.terminal is never set here.
			msg := truncateRunes(apiErr.Message, 500)
			if _, markErr := pool.Exec(ctx, `
				UPDATE test_fixture_runs
				SET state='failed',
				    error=$2,
				    meta=jsonb_set(COALESCE(meta, '{}'::jsonb), '{retryable}', 'true'::jsonb, true)
				WHERE id=$1::uuid`, runID, msg); markErr == nil {
				run.State = StateFailed
				run.Error = msg
			}
			return run, &handles, apiErr
		}
	}
	return run, &handles, nil
}

// runReconcileAfterCommit drives the mail outbox for ONLY this run's mailboxes
// until each has finished provisioning (status <> 'pending' or the row is
// gone). It calls the targeted mail.Service.ProcessMailboxJobs — never the
// global ReconcileOnce — so unrelated accounts (and run accounts without a
// mailbox) are never auto-provisioned.
func (st *applyState) runReconcileAfterCommit(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service) *apierr.Error {
	if len(st.mailByID) == 0 {
		return nil
	}
	timeout := st.reconcileTimeout
	if timeout <= 0 {
		timeout = st.opts.reconcileTimeout()
	}
	poll := st.opts.reconcilePoll()
	deadline := time.Now().Add(timeout)
	ids := make([]string, 0, len(st.mailByID))
	for id := range st.mailByID {
		ids = append(ids, id)
	}
	for {
		if err := mailSvc.ProcessMailboxJobs(ctx, ids, true); err != nil && !errors.Is(err, mail.ErrDisabled) {
			return databaseError(err)
		}
		var pending, failed int
		if err := pool.QueryRow(ctx, `
			SELECT
			  count(*) FILTER (WHERE m.status = 'pending' OR (m.status <> 'deleted' AND m.provider_account_id IS NULL)),
			  count(*) FILTER (WHERE j.action = 'provision' AND j.status = 'failed')
			FROM mailboxes m
			LEFT JOIN mail_jobs j ON j.mailbox_id = m.id AND j.action = 'provision'
			WHERE m.id = ANY($1::uuid[])`, ids).Scan(&pending, &failed); err != nil {
			return databaseError(err)
		}
		if failed > 0 {
			return apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
				"邮件开通作业失败，夹具邮箱未完成开通").
				WithHint("请检查邮件引擎状态后重试；本轮 run 已标记 failed，可直接清理")
		}
		if pending == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
				"等待邮件开通超时，夹具邮箱仍在 pending").
				WithHint("邮件开通尚未完成；本轮 run 已标记 failed，可稍后清理")
		}
		if err := sleepCtx(ctx, poll); err != nil {
			return databaseError(err)
		}
	}
}

// prepareAccountPlans resolves usernames, passwords and argon2 hashes for every
// account creation in the scenario (declared accounts + create_account steps).
func prepareAccountPlans(scene *Scenario, runShort string, opts Options) ([]accountPlan, map[int]*accountPlan, *apierr.Error) {
	plans := make([]accountPlan, 0, len(scene.Accounts))
	planByStep := map[int]*accountPlan{}
	usernames := map[string]bool{}
	for i := range scene.Accounts {
		plan, apiErr := resolveAccountPlan(&scene.Accounts[i], -1, runShort, usernames, "accounts["+itoa(i)+"]")
		if apiErr != nil {
			return nil, nil, apiErr
		}
		plans = append(plans, plan)
	}
	// Reserve plan slots first so planByStep pointers remain valid while
	// appending (index into plans).
	stepPlanIndex := map[int]int{}
	numDeclared := len(plans)
	for i := range scene.Steps {
		step := &scene.Steps[i]
		if step.Op != OpCreateAccount {
			continue
		}
		spec := &AccountSpec{
			Key: step.Key, Username: step.Username, DisplayName: step.DisplayName, Realm: step.Realm,
			ActorKind: step.ActorKind, Role: step.Role, Status: step.Status,
			MustChangePassword: step.MustChangePassword, Password: step.Password,
			Capabilities: step.Capabilities, Attributes: step.Attributes, Email: step.Email,
		}
		plan, apiErr := resolveAccountPlan(spec, i, runShort, usernames, "steps["+itoa(i)+"]")
		if apiErr != nil {
			return nil, nil, apiErr
		}
		stepPlanIndex[i] = len(plans)
		plans = append(plans, plan)
	}
	for i, planIdx := range stepPlanIndex {
		planByStep[i] = &plans[planIdx]
	}
	_ = numDeclared
	_ = opts
	return plans, planByStep, nil
}

func resolveAccountPlan(spec *AccountSpec, stepIndex int, runShort string, usernames map[string]bool, loc string) (accountPlan, *apierr.Error) {
	realm, actorKind, role, status, apiErr := normalizeAccountKinds(spec.Realm, spec.ActorKind, spec.Role, spec.Status, loc)
	if apiErr != nil {
		return accountPlan{}, apiErr
	}
	username := autoUsername(runShort, spec.Key)
	if spec.Username != nil {
		normalized, err := normalizeAccountUsername(*spec.Username)
		if err != nil {
			return accountPlan{}, validationErr("用户名须为 3-30 位小写字母或数字且不得为保留词", loc+".username")
		}
		username = normalized
	}
	if usernames[username] {
		return accountPlan{}, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "场景内用户名重复："+username).
			WithDetails(apierr.Detail{Message: "同一 run 内账号用户名必须唯一", Location: loc + ".username"})
	}
	usernames[username] = true
	displayName := strings.TrimSpace(spec.DisplayName)
	if displayName == "" {
		displayName = username
	}
	password := ""
	if spec.Password != nil {
		password = *spec.Password
		if apiErr := validatePasswordPolicy(password, loc+".password"); apiErr != nil {
			return accountPlan{}, apiErr
		}
	} else {
		plain, err := newInitialPassword()
		if err != nil {
			return accountPlan{}, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "生成夹具密码失败")
		}
		password = plain
	}
	hash, err := hashPassword(password)
	if err != nil {
		return accountPlan{}, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "生成夹具密码哈希失败")
	}
	return accountPlan{
		key: spec.Key, username: username, displayName: displayName,
		realm: realm, actorKind: actorKind, role: role, status: status,
		mustChange: spec.MustChangePassword, password: password, passwordHash: hash,
		capabilities: spec.Capabilities, attributes: spec.Attributes, email: spec.Email,
		stepIndex: stepIndex,
	}, nil
}

// ---------------------------------------------------------------------------
// Account creation
// ---------------------------------------------------------------------------

func (st *applyState) createAccount(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, plan *accountPlan, stepIndex int) *apierr.Error {
	loc := "accounts"
	if stepIndex >= 0 {
		loc = "steps[" + itoa(stepIndex) + "]"
	}
	if st.accounts[plan.key] != nil {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "账号 key 重复："+plan.key).
			WithDetails(apierr.Detail{Message: "账号 key 已存在", Location: loc + ".key"})
	}
	// Initial-password expiry only when forced change is requested (mirrors
	// adminCreateAccount's settings-derived TTL).
	var expiresParam pgtype.Timestamptz
	var expiryText string
	if plan.mustChange {
		hours := int32(72)
		if settings, settingsErr := q.GetAuthSettings(ctx); settingsErr == nil {
			hours = settings.InitialPasswordTtlHours
		}
		if hours < 1 {
			hours = 1
		}
		if hours > 24*30 {
			hours = 720
		}
		expires := st.now.Add(time.Duration(hours) * time.Hour)
		expiresParam = pgtype.Timestamptz{Time: expires, Valid: true}
		expiryText = expires.UTC().Format(time.RFC3339)
	}
	createdBy := st.actor.AccountID
	created, err := q.CreateAccount(ctx, sqlcgen.CreateAccountParams{
		Username:                 plan.username,
		DisplayName:              plan.displayName,
		Realm:                    plan.realm,
		ActorKind:                plan.actorKind,
		Role:                     plan.role,
		MustChangePassword:       plan.mustChange,
		InitialPasswordExpiresAt: expiresParam,
		CreatedVia:               "internal",
		CreatedBy:                createdBy,
		PasswordHash:             plan.passwordHash,
	})
	if err != nil {
		if isUniqueViolation(err) {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "用户名已存在："+plan.username).
				WithDetails(apierr.Detail{Message: "用户名已被占用，请显式指定其它 username", Location: loc + ".username"})
		}
		if isFKViolation(err) || isCheckViolation(err) {
			return validationErr("账号字段不满足约束", loc).WithDetails(apierr.Detail{Message: err.Error(), Location: loc})
		}
		return databaseError(err)
	}
	if plan.status == "banned" {
		if _, execErr := tx.Exec(ctx, `UPDATE accounts SET status='banned', updated_at=now() WHERE id=$1::uuid`, created.ID); execErr != nil {
			return databaseError(execErr)
		}
	}
	if plan.email != "" {
		if apiErr := st.attachEmailIdentity(ctx, tx, created.ID, plan.email, loc); apiErr != nil {
			return apiErr
		}
	}

	state := &accountState{
		key: plan.key, id: created.ID, username: created.Username, displayName: plan.displayName,
		realm: plan.realm, actorKind: plan.actorKind, role: plan.role, status: plan.status,
	}
	st.accounts[plan.key] = state
	st.accountList = append(st.accountList, state)
	st.handles.Accounts[plan.key] = AccountHandle{
		Key: plan.key, ID: state.id, Username: state.username, DisplayName: state.displayName,
		Realm: state.realm, ActorKind: state.actorKind, Role: state.role, Status: state.status,
		Password: plan.password,
	}
	st.meta.Accounts = append(st.meta.Accounts, runMetaAccount{
		Key: plan.key, ID: state.id, Username: state.username, Realm: state.realm,
		ActorKind: state.actorKind, Role: state.role, DisplayName: state.displayName,
	})
	if _, mapErr := tx.Exec(ctx, `
		INSERT INTO test_fixture_accounts (run_id, account_key, account_id, username)
		VALUES ($1::uuid, $2, $3::uuid, $4)`, st.runID, plan.key, state.id, state.username); mapErr != nil {
		return databaseError(mapErr)
	}

	// Realistic creation audits (same shape as adminCreateAccount + fixtureRunId).
	base := map[string]any{"fixtureRunId": st.runID}
	if auditErr := st.accountAudit(ctx, q, "register.internal", state.id, audit.SeverityInfo, mergeMeta(base, map[string]any{
		"username": plan.username, "operatorId": operatorValue(st.actor), "realm": plan.realm, "actorKind": plan.actorKind,
	})); auditErr != nil {
		return auditFailure()
	}
	createMeta := map[string]any{
		"username": plan.username, "operatorId": operatorValue(st.actor), "generated": plan.password != "",
	}
	if expiryText != "" {
		createMeta["initialPasswordExpiresAt"] = expiryText
	}
	if auditErr := st.accountAudit(ctx, q, "account.create", state.id, audit.SeverityInfo, mergeMeta(base, createMeta)); auditErr != nil {
		return auditFailure()
	}

	// Requested capabilities + attributes (minimal: no seed template grants —
	// fixtures get exactly what the scenario asks for).
	held := map[string]bool{}
	for _, slug := range plan.capabilities {
		slug = strings.TrimSpace(slug)
		if apiErr := st.grantCapabilityTx(ctx, tx, q, state, slug, nil); apiErr != nil {
			return apiErr
		}
		held[slug] = true
	}
	for key, value := range plan.attributes {
		if apiErr := st.setAttributeTx(ctx, tx, q, state, key, value); apiErr != nil {
			return apiErr
		}
	}
	_ = held
	return nil
}

// attachEmailIdentity inserts a manual verified primary email identity for the
// new internal account (mirrors the account_emails contract).
func (st *applyState) attachEmailIdentity(ctx context.Context, tx pgx.Tx, accountID, email, loc string) *apierr.Error {
	address := strings.ToLower(strings.TrimSpace(email))
	if _, err := tx.Exec(ctx, `
		UPDATE account_emails SET is_primary = false, updated_at = now()
		WHERE account_id = $1::uuid AND status = 'active' AND address <> $2 AND is_primary`, accountID, address); err != nil {
		return databaseError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
		VALUES ($1::uuid, $2, 'manual', true, now())`, accountID, address); err != nil {
		if isUniqueViolation(err) {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "邮箱身份已被占用："+address).
				WithDetails(apierr.Detail{Message: "该邮箱地址已绑定其它账号", Location: loc + ".email"})
		}
		if isCheckViolation(err) || isFKViolation(err) {
			return validationErr("邮箱身份不满足约束", loc+".email").WithDetails(apierr.Detail{Message: err.Error(), Location: loc + ".email"})
		}
		return databaseError(err)
	}
	return nil
}

// accountAudit mirrors httpapi.auditAccountEvent: account-scoped audit fact
// where the fixture account is subject+target and the admin rides in actor.
func (st *applyState) accountAudit(ctx context.Context, q *sqlcgen.Queries, eventType, targetID, severity string, meta map[string]any) error {
	target := targetID
	return audit.Insert(ctx, q, audit.Event{
		AccountID:  &target,
		ActorName:  actorName(st.actor),
		EventType:  eventType,
		TargetKind: "account",
		TargetID:   &target,
		Summary:    audit.Summary(eventType, ""),
		Severity:   severity,
		IP:         st.actor.IP,
		UserAgent:  st.actor.UserAgent,
		Meta:       meta,
	})
}

// ---------------------------------------------------------------------------
// Step helpers
// ---------------------------------------------------------------------------

func (st *applyState) requireAccount(key, field string) (*accountState, *apierr.Error) {
	acc := st.accounts[key]
	if acc == nil {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "引用了不存在的账号 key："+key).
			WithDetails(apierr.Detail{Message: "account 必须引用本 run 先前声明或创建的账号 key", Location: field})
	}
	return acc, nil
}

func (st *applyState) effectiveCapabilities(ctx context.Context, tx pgx.Tx, accountID string) (map[string]bool, *apierr.Error) {
	rows, err := tx.Query(ctx, `
		SELECT capability_slug FROM capability_grants
		WHERE account_id = $1::uuid AND (expires_at IS NULL OR expires_at > now())`, accountID)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	held := map[string]bool{}
	for rows.Next() {
		var slug string
		if scanErr := rows.Scan(&slug); scanErr != nil {
			return nil, databaseError(scanErr)
		}
		held[slug] = true
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, databaseError(rowsErr)
	}
	return held, nil
}

func (st *applyState) grantCapability(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, step *Step) *apierr.Error {
	acc, apiErr := st.requireAccount(step.Account, "account")
	if apiErr != nil {
		return apiErr
	}
	var expiresAt *time.Time
	if step.ExpiresInDays != nil {
		t := expireAt(st.now, *step.ExpiresInDays)
		expiresAt = &t
	}
	return st.grantCapabilityTx(ctx, tx, q, acc, strings.TrimSpace(step.Capability), expiresAt)
}

func (st *applyState) grantCapabilityTx(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, acc *accountState, slug string, expiresAt *time.Time) *apierr.Error {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return validationErr("能力 slug 不能为空", "capability")
	}
	var realmScope string
	if err := tx.QueryRow(ctx, `SELECT realm_scope FROM capability_definitions WHERE slug = $1`, slug).Scan(&realmScope); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "能力不存在："+slug).
				WithHint("请从能力目录中选择有效的 slug")
		}
		return databaseError(err)
	}
	if realmScope == "internal" && acc.realm != "internal" {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "internal-only 能力不能授予外部账号："+slug)
	}
	var expParam pgtype.Timestamptz
	if expiresAt != nil {
		expParam = pgtype.Timestamptz{Time: *expiresAt, Valid: true}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source, expires_at, granted_by, created_at)
		VALUES ($1::uuid, $2, 'manual', $3, $4::text::uuid, now())
		ON CONFLICT (account_id, capability_slug) DO UPDATE
		SET source = EXCLUDED.source, expires_at = EXCLUDED.expires_at, granted_by = EXCLUDED.granted_by`,
		acc.id, slug, expParam, st.actor.AccountID); err != nil {
		if isFKViolation(err) {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "能力不存在："+slug)
		}
		return databaseError(err)
	}
	return auditOrFail(st.accountAudit(ctx, q, "capability.grant", acc.id, audit.SeverityInfo, map[string]any{
		"capability": slug, "operatorId": operatorValue(st.actor), "fixtureRunId": st.runID,
	}))
}

func (st *applyState) revokeCapability(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, step *Step) *apierr.Error {
	acc, apiErr := st.requireAccount(step.Account, "account")
	if apiErr != nil {
		return apiErr
	}
	slug := strings.TrimSpace(step.Capability)
	if slug == "" {
		return validationErr("能力 slug 不能为空", "capability")
	}
	tag, err := tx.Exec(ctx, `DELETE FROM capability_grants WHERE account_id = $1::uuid AND capability_slug = $2`, acc.id, slug)
	if err != nil {
		return databaseError(err)
	}
	if tag.RowsAffected() == 0 {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "该账户没有此项能力："+slug)
	}
	return auditOrFail(st.accountAudit(ctx, q, "capability.revoke", acc.id, audit.SeverityWarning, map[string]any{
		"capability": slug, "operatorId": operatorValue(st.actor), "fixtureRunId": st.runID,
	}))
}

func (st *applyState) setAttribute(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, step *Step) *apierr.Error {
	acc, apiErr := st.requireAccount(step.Account, "account")
	if apiErr != nil {
		return apiErr
	}
	return st.setAttributeTx(ctx, tx, q, acc, step.AttributeKey, step.Value)
}

func (st *applyState) setAttributeTx(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, acc *accountState, key string, value json.RawMessage) *apierr.Error {
	trimmed := strings.TrimSpace(string(value))
	if apiErr := validateAttributeShape(key, value, "attributeKey"); apiErr != nil {
		return apiErr
	}
	if _, err := q.UpsertAccountAttribute(ctx, sqlcgen.UpsertAccountAttributeParams{
		AccountID: acc.id, Key: key, Value: json.RawMessage(trimmed),
	}); err != nil {
		if isCheckViolation(err) || isFKViolation(err) {
			return validationErr("属性不满足约束", "attributeKey").WithDetails(apierr.Detail{Message: err.Error(), Location: "attributeKey"})
		}
		return databaseError(err)
	}
	_ = tx
	return auditOrFail(st.accountAudit(ctx, q, "account_attribute.set", acc.id, audit.SeverityInfo, map[string]any{
		"attributeKey": key, "valueBytes": len(trimmed), "fixtureRunId": st.runID,
	}))
}

func (st *applyState) createAPIToken(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, step *Step) *apierr.Error {
	acc, apiErr := st.requireAccount(step.Account, "account")
	if apiErr != nil {
		return apiErr
	}
	label := strings.TrimSpace(step.Label)
	if label == "" {
		label = acc.key
	}
	if _, exists := st.handles.Tokens[label]; exists {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "令牌 label 重复："+label).
			WithDetails(apierr.Detail{Message: "同一 run 内令牌 label 必须唯一（为多枚令牌显式指定 label）", Location: "label"})
	}
	if acc.status != "active" {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "不能为已封禁账号签发令牌")
	}
	if acc.realm != "internal" {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "仅 internal 账号可以签发 API 令牌")
	}
	held, capErr := st.effectiveCapabilities(ctx, tx, acc.id)
	if capErr != nil {
		return capErr
	}
	scopes, scopeErr := PickScopes(step.Scopes, held, false)
	if scopeErr != nil {
		return scopeErr
	}
	name := strings.TrimSpace(step.Name)
	if name == "" {
		name = truncateRunes("fixture token "+label, tokenNameMaxLength)
	}
	if len([]rune(name)) > tokenNameMaxLength {
		return validationErr("令牌名称最多 64 个字符", "name")
	}
	days := defaultExpiresDays
	if step.ExpiresInDays != nil {
		days = *step.ExpiresInDays
	}
	if days < minTokenExpiresDays || days > maxTokenExpiresDays {
		return validationErr("expiresInDays 须在 1–90 之间", "expiresInDays")
	}
	plaintext, prefix, err := newTokenPlaintext()
	if err != nil {
		return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "生成 API 令牌失败，已回滚")
	}
	expiresAt := st.now.Add(time.Duration(days) * 24 * time.Hour)
	created, createErr := q.CreateAPIToken(ctx, sqlcgen.CreateAPITokenParams{
		AccountID: acc.id,
		Name:      name,
		Prefix:    prefix,
		TokenHash: hashSecret(plaintext),
		Scopes:    scopes,
		ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
		IssuedVia: session.IssuedViaSelfService,
	})
	if createErr != nil {
		if isUniqueViolation(createErr) {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "令牌创建冲突，请重试")
		}
		return databaseError(createErr)
	}
	if auditErr := audit.Insert(ctx, q, audit.Event{
		AccountID:  &acc.id,
		ActorName:  acc.username,
		EventType:  "token.create",
		Summary:    audit.Summary("token.create", ""),
		Severity:   audit.SeverityInfo,
		IP:         st.actor.IP,
		UserAgent:  st.actor.UserAgent,
		TargetKind: "api_token",
		TargetID:   &created.ID,
		Meta: map[string]any{
			"tokenId": created.ID, "name": created.Name, "scopes": scopes,
			"expiresAt": expiresAt.UTC().Format(time.RFC3339), "fixtureRunId": st.runID,
		},
	}); auditErr != nil {
		return auditFailure()
	}
	handle := TokenHandle{
		Label: label, Plaintext: plaintext, Prefix: created.Prefix, ID: created.ID,
		AccountKey: acc.key, Kind: "api", Scopes: scopes, ExpiresAt: &expiresAt,
	}
	st.handles.Tokens[label] = handle
	st.tokensByKey[label] = handle
	st.meta.Tokens = append(st.meta.Tokens, runMetaToken{
		Label: label, ID: created.ID, Prefix: created.Prefix, AccountKey: acc.key, Kind: "api",
	})
	return nil
}

func (st *applyState) revokeAPIToken(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, step *Step) *apierr.Error {
	acc, apiErr := st.requireAccount(step.Account, "account")
	if apiErr != nil {
		return apiErr
	}
	label := strings.TrimSpace(step.Token)
	handle, ok := st.tokensByKey[label]
	if !ok || handle.Kind != "api" || handle.AccountKey != acc.key {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "引用了不存在的令牌 label："+label).
			WithDetails(apierr.Detail{Message: "token 必须是本 run 为 account 签发的 API 令牌 label", Location: "token"})
	}
	revoked, err := q.RevokeAPIToken(ctx, sqlcgen.RevokeAPITokenParams{TokenID: handle.ID, AccountID: acc.id})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "令牌已吊销或不存在："+label)
		}
		return databaseError(err)
	}
	updated := handle
	updated.Plaintext = ""
	st.handles.Tokens[label] = updated
	st.tokensByKey[label] = updated
	if auditErr := audit.Insert(ctx, q, audit.Event{
		AccountID:  &acc.id,
		ActorName:  acc.username,
		EventType:  "token.revoke",
		Summary:    audit.Summary("token.revoke", ""),
		Severity:   audit.SeverityInfo,
		IP:         st.actor.IP,
		UserAgent:  st.actor.UserAgent,
		TargetKind: "api_token",
		TargetID:   &revoked.ID,
		Meta: map[string]any{
			"tokenId": revoked.ID, "name": revoked.Name, "revoked": true, "fixtureRunId": st.runID,
		},
	}); auditErr != nil {
		return auditFailure()
	}
	return nil
}

// ---------------------------------------------------------------------------
// Mailboxes
// ---------------------------------------------------------------------------

func (st *applyState) mailDomain(mailSvc *mail.Service) string {
	if mailSvc != nil && mailSvc.Enabled() {
		if d := mailSvc.Config().Domain; d != "" {
			return d
		}
	}
	return st.opts.mailDomain()
}

func (st *applyState) resolveQuota(mailSvc *mail.Service, requested int64) (int64, *apierr.Error) {
	if requested < 0 {
		return 0, validationErr("quotaBytes 不能为负", "quotaBytes")
	}
	if mailSvc != nil && mailSvc.Enabled() {
		quota, err := mailSvc.ValidateQuota(requested)
		if err != nil {
			return 0, validationErr("quotaBytes 超出允许范围（64 MiB – 2 GiB）", "quotaBytes")
		}
		return quota, nil
	}
	if requested == 0 {
		return fixtureDefaultQuotaBytes, nil
	}
	if requested < fixtureMinQuotaBytes || requested > fixtureMaxQuotaBytes {
		return 0, validationErr("quotaBytes 超出允许范围（64 MiB – 2 GiB）", "quotaBytes")
	}
	return requested, nil
}

func (st *applyState) createMailbox(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, mailSvc *mail.Service, step *Step) *apierr.Error {
	acc, apiErr := st.requireAccount(step.Account, "account")
	if apiErr != nil {
		return apiErr
	}
	if acc.realm != "internal" || acc.status != "active" {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "仅启用中的 internal 账号可以开通工作邮箱")
	}
	label := strings.TrimSpace(step.Label)
	if label == "" {
		label = acc.key
	}
	if _, exists := st.handles.Mailboxes[label]; exists {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "邮箱 label 重复："+label).
			WithDetails(apierr.Detail{Message: "同一 run 内邮箱 label 必须唯一", Location: "label"})
	}
	domain := st.mailDomain(mailSvc)
	localRaw := strings.TrimSpace(step.LocalPart)
	if localRaw == "" {
		localRaw = acc.username
	}
	local := strings.ToLower(localRaw)
	if !fixtureMailLocalPartRE.MatchString(local) || strings.Contains(local, "..") || fixtureReservedLocals[local] {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "邮箱 localPart 不合法："+localRaw).
			WithDetails(apierr.Detail{Message: "localPart 须匹配 ^[a-z0-9][a-z0-9._-]{1,62}[a-z0-9]$ 且不得为保留词", Location: "localPart"})
	}
	if local == "" || local == acc.username {
		local = acc.username
		if !fixtureMailLocalPartRE.MatchString(local) {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "账号用户名不适合作为邮箱 localPart").
				WithDetails(apierr.Detail{Message: "请显式提供合法 localPart", Location: "localPart"})
		}
	}
	quota, quotaErr := st.resolveQuota(mailSvc, step.QuotaBytes)
	if quotaErr != nil {
		return quotaErr
	}
	address := local + "@" + domain
	displayName := strings.TrimSpace(step.DisplayName)
	if displayName == "" {
		displayName = acc.displayName
	}
	displayName = truncateRunes(displayName, 64)
	if displayName == "" {
		displayName = local
	}

	// Register the configured domain (mirrors mail.ensureConfiguredDomains; the
	// primary domain stays active).
	if _, err := tx.Exec(ctx, `
		INSERT INTO mail_domains (domain, active) VALUES ($1, true)
		ON CONFLICT (domain) DO NOTHING`, domain); err != nil {
		return databaseError(err)
	}
	var mailboxID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO mailboxes
		  (address, local_part, domain, owner_type, owner_account_id, display_name, status, quota_bytes, created_by)
		VALUES ($1, $2, $3, 'account', $4::uuid, $5, 'pending', $6, $7::text::uuid)
		RETURNING id::text`,
		address, local, domain, acc.id, displayName, quota, st.actor.AccountID).Scan(&mailboxID); err != nil {
		if isUniqueViolation(err) {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "邮箱地址或账号已存在冲突："+address).
				WithHint("该账号已有邮箱，或地址已被占用")
		}
		if isCheckViolation(err) || isFKViolation(err) {
			return validationErr("邮箱字段不满足约束", "localPart").WithDetails(apierr.Detail{Message: err.Error(), Location: "localPart"})
		}
		return databaseError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO mail_addresses (address, owner_kind, owner_id)
		VALUES ($1, 'mailbox', $2::uuid)`, address, mailboxID); err != nil {
		if isUniqueViolation(err) {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "邮箱地址已被占用："+address)
		}
		return databaseError(err)
	}
	// Email identity linkage (mirrors mail.CreateMailbox).
	var existingIdentity string
	identityErr := tx.QueryRow(ctx, `SELECT account_id::text FROM account_emails WHERE address = $1 AND status = 'active'`, address).Scan(&existingIdentity)
	switch {
	case identityErr == nil:
		if existingIdentity != acc.id {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "邮箱地址已绑定其它账号身份："+address)
		}
	case errors.Is(identityErr, pgx.ErrNoRows):
	default:
		return databaseError(identityErr)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE account_emails SET is_primary = false, updated_at = now()
		WHERE account_id = $1::uuid AND status = 'active' AND address <> $2 AND is_primary`, acc.id, address); err != nil {
		return databaseError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO account_emails (account_id, address, source, is_primary, verified_at)
		VALUES ($1::uuid, $2, 'mailbox', true, now())
		ON CONFLICT (address) WHERE status = 'active'
		DO UPDATE SET source = 'mailbox', is_primary = true,
		              verified_at = COALESCE(account_emails.verified_at, now()),
		              updated_at = now()
		WHERE account_emails.account_id = EXCLUDED.account_id`, acc.id, address); err != nil {
		return databaseError(err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO mail_jobs (action, mailbox_id) VALUES ('provision', $1::uuid)
		ON CONFLICT DO NOTHING`, mailboxID); err != nil {
		return databaseError(err)
	}
	// Mailboxes imply mail.basic (mirrors mail.grantMailCapability).
	if _, err := tx.Exec(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source, granted_by)
		VALUES ($1::uuid, 'mail.basic', 'manual', NULL)
		ON CONFLICT (account_id, capability_slug) DO UPDATE
		SET expires_at = NULL
		WHERE capability_grants.expires_at IS NOT NULL AND capability_grants.expires_at <= now()`, acc.id); err != nil {
		return databaseError(err)
	}
	if auditErr := audit.Insert(ctx, q, audit.Event{
		AccountID:  st.actor.AccountID,
		ActorName:  actorName(st.actor),
		EventType:  "mail.mailbox.create",
		Summary:    "开通工作邮箱：" + address,
		Severity:   audit.SeverityInfo,
		IP:         st.actor.IP,
		UserAgent:  st.actor.UserAgent,
		TargetKind: "mailbox",
		TargetID:   &mailboxID,
		Meta: map[string]any{
			"address": address, "ownerType": "account", "quotaBytes": quota, "fixtureRunId": st.runID,
		},
	}); auditErr != nil {
		return auditFailure()
	}
	handle := MailboxHandle{Label: label, ID: mailboxID, AccountKey: acc.key, Address: address, Status: "pending"}
	st.handles.Mailboxes[label] = handle
	st.mailByLabel[label] = &handle
	st.mailByID[mailboxID] = &handle
	st.meta.Mailboxes = append(st.meta.Mailboxes, runMetaMailbox{
		Key: label, ID: mailboxID, AccountKey: acc.key, Address: address,
	})
	return nil
}

func (st *applyState) requireMailbox(label string) (*MailboxHandle, *apierr.Error) {
	box := st.mailByLabel[label]
	if box == nil {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "引用了不存在的邮箱 label："+label).
			WithDetails(apierr.Detail{Message: "mailbox 必须引用本 run 创建的邮箱 label", Location: "mailbox"})
	}
	return box, nil
}

func (st *applyState) updateMailbox(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, mailSvc *mail.Service, step *Step) *apierr.Error {
	box, apiErr := st.requireMailbox(step.Mailbox)
	if apiErr != nil {
		return apiErr
	}
	var status string
	var providerID *string
	if err := tx.QueryRow(ctx, `SELECT status, provider_account_id FROM mailboxes WHERE id = $1::uuid FOR UPDATE`, box.ID).Scan(&status, &providerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "邮箱不存在")
		}
		return databaseError(err)
	}
	if status == "deleted" {
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "邮箱已删除，不能更新")
	}
	if step.DisplayName != "" {
		name := strings.TrimSpace(step.DisplayName)
		if name == "" || len([]rune(name)) > 64 {
			return validationErr("邮箱展示名须为 1–64 个字符", "displayName")
		}
		if _, err := tx.Exec(ctx, `UPDATE mailboxes SET display_name=$2, updated_at=now() WHERE id=$1::uuid`, box.ID, name); err != nil {
			return databaseError(err)
		}
	}
	if step.QuotaBytes != 0 {
		quota, quotaErr := st.resolveQuota(mailSvc, step.QuotaBytes)
		if quotaErr != nil {
			return quotaErr
		}
		if _, err := tx.Exec(ctx, `UPDATE mailboxes SET quota_bytes=$2, updated_at=now() WHERE id=$1::uuid`, box.ID, quota); err != nil {
			return databaseError(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mail_jobs (action, mailbox_id) VALUES ('update', $1::uuid) ON CONFLICT DO NOTHING`, box.ID); err != nil {
			return databaseError(err)
		}
	}
	if auditErr := audit.Insert(ctx, q, audit.Event{
		AccountID:  st.actor.AccountID,
		ActorName:  actorName(st.actor),
		EventType:  "mail.mailbox.update",
		Summary:    "更新工作邮箱：" + box.Address,
		Severity:   audit.SeverityInfo,
		IP:         st.actor.IP,
		UserAgent:  st.actor.UserAgent,
		TargetKind: "mailbox",
		TargetID:   &box.ID,
		Meta:       map[string]any{"address": box.Address, "fixtureRunId": st.runID},
	}); auditErr != nil {
		return auditFailure()
	}
	return nil
}

func (st *applyState) setMailboxStatus(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, step *Step) *apierr.Error {
	box, apiErr := st.requireMailbox(step.Mailbox)
	if apiErr != nil {
		return apiErr
	}
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM mailboxes WHERE id = $1::uuid FOR UPDATE`, box.ID).Scan(&status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "邮箱不存在")
		}
		return databaseError(err)
	}
	if status == "deleted" {
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "邮箱已删除，不能变更状态")
	}
	var event, summary, jobAction, newStatus string
	switch step.Status {
	case "suspended":
		if status != "active" && status != "pending" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "只有 pending/active 邮箱可以停用")
		}
		newStatus, jobAction = "suspended", "suspend"
		event, summary = "mail.mailbox.suspend", "停用工作邮箱："+box.Address
	case "active":
		if status != "suspended" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "只有 suspended 邮箱可以恢复")
		}
		newStatus, jobAction = "active", "resume"
		event, summary = "mail.mailbox.resume", "恢复工作邮箱："+box.Address
	default:
		return validationErr("status 只支持 suspended 或 active", "status")
	}
	if _, err := tx.Exec(ctx, `UPDATE mailboxes SET status=$2, suspended_by_ban=false, updated_at=now() WHERE id=$1::uuid`, box.ID, newStatus); err != nil {
		return databaseError(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO mail_jobs (action, mailbox_id) VALUES ($2, $1::uuid) ON CONFLICT DO NOTHING`, box.ID, jobAction); err != nil {
		return databaseError(err)
	}
	if auditErr := audit.Insert(ctx, q, audit.Event{
		AccountID:  st.actor.AccountID,
		ActorName:  actorName(st.actor),
		EventType:  event,
		Summary:    summary,
		Severity:   audit.SeverityInfo,
		IP:         st.actor.IP,
		UserAgent:  st.actor.UserAgent,
		TargetKind: "mailbox",
		TargetID:   &box.ID,
		Meta:       map[string]any{"address": box.Address, "fixtureRunId": st.runID},
	}); auditErr != nil {
		return auditFailure()
	}
	box.Status = newStatus
	st.handles.Mailboxes[box.Label] = *box
	return nil
}

// ---------------------------------------------------------------------------
// Agent attachments + attachment tokens
// ---------------------------------------------------------------------------

func attachmentPairKey(agentKey, mentorKey string) string {
	return agentKey + "\x00" + mentorKey
}

func (st *applyState) attachAgent(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, step *Step) *apierr.Error {
	agent, apiErr := st.requireAccount(step.Agent, "agent")
	if apiErr != nil {
		return apiErr
	}
	mentor, apiErr := st.requireAccount(step.Mentor, "mentor")
	if apiErr != nil {
		return apiErr
	}
	if step.Agent == step.Mentor {
		return validationErr("不能把 AI 员工挂靠给它自己", "mentor")
	}
	if agent.realm != "internal" || agent.actorKind != "agent" || agent.status != "active" {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "被挂靠账号必须是启用中的内部 AI 员工").
			WithDetails(apierr.Detail{Message: "agent 必须为 internal、actor_kind=agent、status=active", Location: "agent"})
	}
	if mentor.realm != "internal" || mentor.status != "active" {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "受托方必须是启用中的内部账号（human 或 AI 员工）").
			WithDetails(apierr.Detail{Message: "mentor 必须为 internal、status=active", Location: "mentor"})
	}
	var expiresParam pgtype.Timestamptz
	var expiresAt *time.Time
	if step.ExpiresInDays != nil {
		t := expireAt(st.now, *step.ExpiresInDays)
		expiresAt = &t
		expiresParam = pgtype.Timestamptz{Time: t, Valid: true}
	}
	created, err := q.CreateAgentAttachment(ctx, sqlcgen.CreateAgentAttachmentParams{
		AgentAccountID:  agent.id,
		MentorAccountID: mentor.id,
		ExpiresAt:       expiresParam,
		CreatedBy:       st.actor.AccountID,
	})
	if err != nil {
		if isUniqueViolation(err) {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "该 AI 员工已挂靠给此受托方").
				WithHint("同一对 AI 员工与受托方只能有一条有效挂靠")
		}
		if isCheckViolation(err) || isFKViolation(err) {
			return validationErr("挂靠不满足约束", "mentor").WithDetails(apierr.Detail{Message: err.Error(), Location: "mentor"})
		}
		return databaseError(err)
	}
	label := strings.TrimSpace(step.Label)
	if label == "" {
		label = "attachment:" + agent.key + "->" + mentor.key
	}
	if _, exists := st.attByLabel[label]; exists {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "挂靠 label 重复："+label).
			WithDetails(apierr.Detail{Message: "同一 run 内挂靠 label 必须唯一", Location: "label"})
	}
	att := &attachmentState{label: label, id: created.ID, agentKey: agent.key, mentorKey: mentor.key, expiresAt: expiresAt}
	st.attByLabel[label] = att
	st.attByPair[attachmentPairKey(agent.key, mentor.key)] = att
	st.handles.Attachments[label] = AttachmentHandle{
		Label: label, ID: created.ID, AgentKey: agent.key, MentorKey: mentor.key, ExpiresAt: expiresAt,
	}
	st.meta.Attachments = append(st.meta.Attachments, runMetaAttachment{
		Label: label, ID: created.ID, AgentKey: agent.key, MentorKey: mentor.key,
	})
	auditMeta := map[string]any{
		"attachmentId": created.ID, "agentAccountId": agent.id, "mentorAccountId": mentor.id,
		"fixtureRunId": st.runID,
	}
	if expiresAt != nil {
		auditMeta["expiresAt"] = expiresAt.UTC().Format(time.RFC3339)
	}
	if auditErr := audit.Insert(ctx, q, audit.Event{
		AccountID:  st.actor.AccountID,
		ActorName:  actorName(st.actor),
		EventType:  "agent.attachment.create",
		Summary:    audit.Summary("agent.attachment.create", ""),
		Severity:   audit.SeverityInfo,
		IP:         st.actor.IP,
		UserAgent:  st.actor.UserAgent,
		TargetKind: "agent_attachment",
		TargetID:   &created.ID,
		Meta:       auditMeta,
	}); auditErr != nil {
		return auditFailure()
	}
	return nil
}

func (st *applyState) requireAttachment(agentKey, mentorKey string) (*attachmentState, *apierr.Error) {
	att := st.attByPair[attachmentPairKey(agentKey, mentorKey)]
	if att == nil {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "本 run 内不存在该 AI 员工与受托方的挂靠关系").
			WithDetails(apierr.Detail{Message: "需先执行 attach_agent 为这对 agent/mentor 建立挂靠", Location: "agent"})
	}
	return att, nil
}

func (st *applyState) issueAttachmentToken(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, step *Step) *apierr.Error {
	agent, apiErr := st.requireAccount(step.Agent, "agent")
	if apiErr != nil {
		return apiErr
	}
	if _, apiErr := st.requireAccount(step.Mentor, "mentor"); apiErr != nil {
		return apiErr
	}
	att, apiErr := st.requireAttachment(step.Agent, step.Mentor)
	if apiErr != nil {
		return apiErr
	}
	// Re-read the attachment row under lock and validate active + agent state,
	// mirroring issueAttachmentToken.
	var revokedAt, dbExpiresAt pgtype.Timestamptz
	var agentID, mentorID string
	if err := tx.QueryRow(ctx, `
		SELECT agent_account_id::text, mentor_account_id::text, expires_at, revoked_at
		FROM agent_attachments WHERE id = $1::uuid FOR UPDATE`, att.id).Scan(&agentID, &mentorID, &dbExpiresAt, &revokedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return attachmentGone()
		}
		return databaseError(err)
	}
	if revokedAt.Valid || (dbExpiresAt.Valid && !dbExpiresAt.Time.After(st.now)) {
		return attachmentGone()
	}
	if agent.realm != "internal" || agent.actorKind != "agent" || agent.status != "active" {
		return attachmentGone()
	}
	held, capErr := st.effectiveCapabilities(ctx, tx, agent.id)
	if capErr != nil {
		return capErr
	}
	scopes, scopeErr := PickScopes(step.Scopes, held, true)
	if scopeErr != nil {
		return scopeErr
	}
	days := defaultExpiresDays
	if step.ExpiresInDays != nil {
		days = *step.ExpiresInDays
	}
	if days < minTokenExpiresDays || days > maxTokenExpiresDays {
		return validationErr("expiresInDays 须在 1–90 之间", "expiresInDays")
	}
	expiresAt := st.now.Add(time.Duration(days) * 24 * time.Hour)
	if dbExpiresAt.Valid && dbExpiresAt.Time.Before(expiresAt) {
		expiresAt = dbExpiresAt.Time
	}
	if !expiresAt.After(st.now) {
		return attachmentGone()
	}
	activeCount, countErr := q.CountActiveAttachmentTokens(ctx, att.id)
	if countErr != nil {
		return databaseError(countErr)
	}
	if activeCount > 0 {
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "该挂靠已有有效访问令牌").
			WithHint("同一挂靠至多一枚未吊销的挂靠令牌")
	}
	// Expired-but-unrevoked tokens still occupy the partial unique index; revoke
	// them before minting the fresh token (mirrors issueAttachmentToken).
	if _, revokeErr := q.RevokeAttachmentTokens(ctx, att.id); revokeErr != nil {
		return databaseError(revokeErr)
	}
	if len(st.opts.AttachmentTokenKey) == 0 {
		return attachmentTokenKeyMissing()
	}
	// 挂靠令牌 id 由应用侧生成，明文通过与生产一致的共享派生函数由
	// key + tokenID 确定性推导（而非随机）：夹具令牌因此被
	// GET /api/agent-quick-access 视为当前派生令牌，不会被当作 legacy 轮换。
	tokenID, idErr := newUUIDv4()
	if idErr != nil {
		return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "生成挂靠令牌失败，已回滚")
	}
	plaintext := attachmenttoken.Plaintext(st.opts.AttachmentTokenKey, tokenID)
	prefix := attachmenttoken.Prefix(plaintext)
	if len(plaintext) != attachmenttoken.PlaintextLength || len(prefix) != attachmenttoken.PrefixLength {
		return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "生成挂靠令牌失败，已回滚")
	}
	name := truncateRunes("挂靠令牌 · "+agent.username, tokenNameMaxLength)
	created, createErr := q.CreateAttachmentToken(ctx, sqlcgen.CreateAttachmentTokenParams{
		ID:           tokenID,
		AccountID:    agent.id,
		Name:         name,
		Prefix:       prefix,
		TokenHash:    hashSecret(plaintext),
		Scopes:       scopes,
		ExpiresAt:    pgtype.Timestamptz{Time: expiresAt, Valid: true},
		AttachmentID: att.id,
	})
	if createErr != nil {
		if isUniqueViolation(createErr) {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "该挂靠已有有效访问令牌")
		}
		return databaseError(createErr)
	}
	if auditErr := audit.Insert(ctx, q, audit.Event{
		AccountID:  st.actor.AccountID,
		ActorName:  actorName(st.actor),
		EventType:  "agent.attachment.token.issue",
		Summary:    audit.Summary("agent.attachment.token.issue", ""),
		Severity:   audit.SeverityInfo,
		IP:         st.actor.IP,
		UserAgent:  st.actor.UserAgent,
		TargetKind: "agent_attachment",
		TargetID:   &att.id,
		Meta: map[string]any{
			"attachmentId": att.id, "agentAccountId": agentID, "mentorAccountId": mentorID,
			"tokenId": created.ID, "tokenPrefix": created.Prefix, "scopes": scopes,
			"expiresAt": expiresAt.UTC().Format(time.RFC3339), "fixtureRunId": st.runID,
		},
	}); auditErr != nil {
		return auditFailure()
	}

	label := strings.TrimSpace(step.Label)
	if label == "" {
		label = att.label
	}
	if _, exists := st.handles.Tokens[label]; exists {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "令牌 label 重复："+label).
			WithDetails(apierr.Detail{Message: "同一 run 内令牌 label 必须唯一（为挂靠令牌显式指定 label）", Location: "label"})
	}
	tokenHandle := TokenHandle{
		Label: label, Plaintext: plaintext, Prefix: created.Prefix, ID: created.ID,
		AccountKey: agent.key, Kind: "attachment", Scopes: scopes, ExpiresAt: &expiresAt,
	}
	st.handles.Tokens[label] = tokenHandle
	st.tokensByKey[label] = tokenHandle
	st.meta.Tokens = append(st.meta.Tokens, runMetaToken{
		Label: label, ID: created.ID, Prefix: created.Prefix, AccountKey: agent.key, Kind: "attachment",
	})
	attachmentHandle := st.handles.Attachments[att.label]
	tokCopy := tokenHandle
	attachmentHandle.Token = &tokCopy
	st.handles.Attachments[att.label] = attachmentHandle
	return nil
}

func (st *applyState) revokeAttachment(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, step *Step) *apierr.Error {
	agent, apiErr := st.requireAccount(step.Agent, "agent")
	if apiErr != nil {
		return apiErr
	}
	mentor, apiErr := st.requireAccount(step.Mentor, "mentor")
	if apiErr != nil {
		return apiErr
	}
	att, apiErr := st.requireAttachment(step.Agent, step.Mentor)
	if apiErr != nil {
		return apiErr
	}
	_, revokeErr := q.RevokeAgentAttachment(ctx, sqlcgen.RevokeAgentAttachmentParams{
		ID:        att.id,
		RevokedBy: st.actor.AccountID,
	})
	if revokeErr != nil {
		if errors.Is(revokeErr, pgx.ErrNoRows) {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "挂靠关系已撤销或不存在")
		}
		return databaseError(revokeErr)
	}
	revokedTokens, tokensErr := q.RevokeAttachmentTokens(ctx, att.id)
	if tokensErr != nil {
		return databaseError(tokensErr)
	}
	tokenIDs := make([]string, 0, len(revokedTokens))
	for _, tok := range revokedTokens {
		tokenIDs = append(tokenIDs, tok.ID)
	}
	if auditErr := audit.Insert(ctx, q, audit.Event{
		AccountID:  st.actor.AccountID,
		ActorName:  actorName(st.actor),
		EventType:  "agent.attachment.revoke",
		Summary:    audit.Summary("agent.attachment.revoke", ""),
		Severity:   audit.SeverityInfo,
		IP:         st.actor.IP,
		UserAgent:  st.actor.UserAgent,
		TargetKind: "agent_attachment",
		TargetID:   &att.id,
		Meta: map[string]any{
			"attachmentId": att.id, "agentAccountId": agent.id, "mentorAccountId": mentor.id,
			"tokenIds": tokenIDs, "revoked": true, "fixtureRunId": st.runID,
		},
	}); auditErr != nil {
		return auditFailure()
	}
	// Reflect revocation in the handles (token plaintext no longer valid).
	handle := st.handles.Attachments[att.label]
	handle.Token = nil
	handle.ExpiresAt = nil
	st.handles.Attachments[att.label] = handle
	return nil
}

// ---------------------------------------------------------------------------
// small helpers
// ---------------------------------------------------------------------------

func actorName(actor Actor) string {
	if actor.Username != "" {
		return actor.Username
	}
	if actor.AccountID != nil && *actor.AccountID != "" {
		return *actor.AccountID
	}
	return "system"
}

func operatorValue(actor Actor) any {
	if actor.AccountID != nil && *actor.AccountID != "" {
		return *actor.AccountID
	}
	return ""
}

func mergeMeta(base, extra map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func isCheckViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23514"
}

func isFKViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

func isRestrictViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

func databaseError(err error) *apierr.Error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "08000", "08001", "08003", "08004", "08006", "53200", "53300", "55P03", "57014", "57P01", "57P02", "57P03":
			return apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "服务暂时不可用，请稍后重试").
				WithDetails(apierr.Detail{Message: truncateRunes(err.Error(), 300)})
		}
	}
	return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "服务暂时不可用，请稍后重试").
		WithDetails(apierr.Detail{Message: truncateRunes(err.Error(), 300)})
}

func auditOrFail(err error) *apierr.Error {
	if err != nil {
		return auditFailure()
	}
	return nil
}

func auditFailure() *apierr.Error {
	return apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "写入夹具审计失败，已回滚")
}

func attachmentGone() *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "挂靠关系不存在或已失效").
		WithHint("挂靠可能已撤销、已过期，或 AI 员工不可用")
}

// attachmentTokenKeyMissing is the typed fixture configuration error for a
// scenario containing issue_attachment_token when Options.AttachmentTokenKey
// was not injected. The caller (admin API) always derives the key from
// AUTH_SECRET; direct engine callers must supply the same key. Never fall back
// to a random plaintext.
func attachmentTokenKeyMissing() *apierr.Error {
	return apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
		"夹具配置缺少挂靠令牌派生密钥，无法执行 issue_attachment_token").
		WithHint("TEST_FIXTURES 启用时须通过 testfixture.Options.AttachmentTokenKey 注入由 AUTH_SECRET 派生的快捷令牌密钥")
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// compile-time check that the mail import is used in this file.
var _ = mail.ErrDisabled
var _ = fmt.Sprintf
