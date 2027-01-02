// Admin test-fixture harness API (change feat-test-fixture-harness).
//
//	POST   /api/admin/test-fixtures/runs              create a run from a scenario JSON
//	GET    /api/admin/test-fixtures/runs              latest runs (non-secret)
//	GET    /api/admin/test-fixtures/runs/{id}         run detail (never secrets)
//	DELETE /api/admin/test-fixtures/runs/{id}         two-phase cleanup (idempotent)
//	POST   /api/admin/test-fixtures/cleanup-expired   manual TTL sweep
//
// Every endpoint lives under /api/admin/* so the standard hive-audience +
// internal-human-admin gate applies, and each handler additionally enforces
// requireAdminConsole (browser admin or admin CLI token; token-login sessions
// and self-service PATs are refused). When TEST_FIXTURES_ENABLED=false every
// endpoint answers 404 E_NOT_FOUND so the surface stays closed by default; the
// routes stay registered so the OpenAPI/CLI contract is stable.
//
// One-time secrets (generated passwords and token plaintexts) appear ONLY in
// the POST /runs 201 response body (Cache-Control: no-store). They are never
// persisted in test_fixture_runs.spec/meta, audit rows or logs.
package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/session"
	"github.com/jixoai/fde2e-hive/server/internal/testfixture"
)

// TestFixturesConfig configures the fixture harness inside httpapi. Zero
// values keep the surface disabled.
type TestFixturesConfig struct {
	// Enabled is TEST_FIXTURES_ENABLED. False (default) => 404 E_NOT_FOUND.
	Enabled bool
	// TTLMinutes is the default run TTL (TEST_FIXTURES_TTL_MINUTES).
	TTLMinutes int
	// ReconcileTimeout bounds waiting for the mail reconciler during apply
	// cleanup/reconcile steps (tests shorten it; zero uses the engine default).
	ReconcileTimeout time.Duration
	// ReconcilePoll is the interval between reconciler passes (tests shorten it).
	ReconcilePoll time.Duration
}

func init() { registerAPISlice("test-fixtures", registerTestFixtures) }

func registerTestFixtures(humaAPI huma.API, a *api) {
	// hive-cli:ignore: 测试夹具管理面只在管理员浏览器/管理会话中按声明式场景生成一次性测试账号与凭据并回显一次性明文，CLI 机器凭据不得代持或打印这些明文密码/令牌
	huma.Register(humaAPI, huma.Operation{
		OperationID:   "admin-test-fixtures-run-create",
		Method:        http.MethodPost,
		Path:          "/api/admin/test-fixtures/runs",
		Summary:       "创建测试夹具运行（事务化生成测试账号与数据）",
		Description:   "按声明式场景 JSON 在单个数据库事务内创建测试账号与多步骤数据（授权/属性/API 令牌/邮箱/挂靠/挂靠令牌）；任一步失败整轮回滚。响应返回 run 与一次性 handles（含生成的密码与令牌明文，仅此一次，Cache-Control: no-store）。需 TEST_FIXTURES_ENABLED=true；关闭时 404。",
		Tags:          []string{"admin", "test-fixtures"},
		Middlewares:   noStore,
		MaxBodyBytes:  testfixture.MaxScenarioBytes,
		Errors:        []int{400, 401, 403, 404, 409, 422, 500, 503},
		DefaultStatus: http.StatusCreated,
	}, a.adminTestFixtureCreateRun)

	// hive-cli:ignore: 测试夹具运行列表仅服务于 QA/验收期间的管理面查看，含一次性运行账本与错误信息，CLI 机器凭据不代持测试数据生成面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-test-fixtures-run-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/test-fixtures/runs",
		Summary:     "列出最近的测试夹具运行",
		Description: "返回最近 50 条夹具运行（id/name/state/accountCount/createdAt/expiresAt/cleanedAt/error），永不返回明文密码或令牌。关闭时 404。",
		Tags:        []string{"admin", "test-fixtures"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.adminTestFixtureListRuns)

	// hive-cli:ignore: 测试夹具运行详情仅服务于 QA 管理面查看，返回账号 key/username 与非敏感令牌前缀，CLI 机器凭据不代持测试数据生成面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-test-fixtures-run-get",
		Method:      http.MethodGet,
		Path:        "/api/admin/test-fixtures/runs/{id}",
		Summary:     "测试夹具运行详情",
		Description: "返回单个夹具运行的账本与非敏感元数据（账号 key/username/id、令牌前缀、邮箱地址）；永不含密码或令牌明文/哈希。关闭时 404。",
		Tags:        []string{"admin", "test-fixtures"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.adminTestFixtureGetRun)

	// hive-cli:ignore: 测试夹具两阶段清理依赖管理浏览器/管理会话并驱动邮件 reconciler 等待引擎账号销毁，CLI 机器凭据不得代持清理动作
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-test-fixtures-run-cleanup",
		Method:      http.MethodDelete,
		Path:        "/api/admin/test-fixtures/runs/{id}",
		Summary:     "清理测试夹具运行（两阶段，幂等）",
		Description: "幂等清理：先软删邮箱并入队 mail_jobs('delete') 等邮件 reconciler 销毁引擎账号，确认后才删账号、清除本 run 审计噪声并写一条汇总审计。已清理时返回 200 且计数为 0；引擎删除未排空时返回 409 E_CONFLICT（可重试，run 保持 cleaning）。关闭时 404。",
		Tags:        []string{"admin", "test-fixtures"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 500, 503},
	}, a.adminTestFixtureCleanupRun)

	// hive-cli:ignore: 手动清扫过期夹具 run 是管理面运维动作（QA 验收后立即收敛），CLI 机器凭据不代持测试数据清理面
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-test-fixtures-cleanup-expired",
		Method:      http.MethodPost,
		Path:        "/api/admin/test-fixtures/cleanup-expired",
		Summary:     "手动清扫过期的测试夹具运行",
		Description: "立即执行一次 TTL 到期清扫（与后台 janitor 同一逻辑）：清理 state=active|failed、auto_cleanup=true 且 expires_at<now 的 run，返回 scanned/cleaned/failed 计数。关闭时 404。",
		Tags:        []string{"admin", "test-fixtures"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.adminTestFixtureCleanupExpired)
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type testFixtureRunCreateInput struct {
	// Body is the raw Scenario JSON, parsed strictly (unknown fields rejected)
	// by testfixture.ParseScenario inside the handler.
	Body json.RawMessage `required:"true" doc:"测试夹具场景 JSON（见 qa/test-fixtures/README.md）"`
}

type testFixtureRunCreateResponse struct {
	Run     testfixture.Run     `json:"run"`
	Handles testfixture.Handles `json:"handles"`
}

type testFixtureRunCreateOutput struct {
	CacheControl string `header:"Cache-Control" doc:"夹具响应可能含一次性凭据，禁止缓存"`
	Body         testFixtureRunCreateResponse
}

type testFixtureRunListResponse struct {
	Total int                      `json:"total"`
	Items []testfixture.RunSummary `json:"items"`
}

type testFixtureRunListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         testFixtureRunListResponse
}

type testFixtureRunGetInput struct {
	ID string `path:"id" doc:"夹具运行 id"`
}

type testFixtureRunGetOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         testfixture.RunDetail
}

type testFixtureRunCleanupOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         testfixture.CleanupResult
}

type testFixtureCleanupExpiredOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         testfixture.ExpiredResult
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

// testFixtureOptions resolves the engine options from the API config.
// AttachmentTokenKey is derived from AUTH_SECRET through the same quick-token
// key production uses, so fixture-minted attachment tokens share the
// production derivation (issue #76). A missing/short AUTH_SECRET leaves the
// key nil; a scenario containing issue_attachment_token then fails with the
// engine's typed configuration error instead of minting a random plaintext.
func (a *api) testFixtureOptions() testfixture.Options {
	opts := testfixture.Options{
		TTLMinutes:       a.cfg.TestFixtures.TTLMinutes,
		MailDomain:       a.mailDomain,
		ReconcileTimeout: a.cfg.TestFixtures.ReconcileTimeout,
		ReconcilePoll:    a.cfg.TestFixtures.ReconcilePoll,
	}
	if key, err := endpointcrypto.DeriveAgentQuickTokenKey(a.cfg.AuthSecret); err == nil {
		opts.AttachmentTokenKey = key
	}
	return opts
}

// testFixturesGateMiddleware answers 404 E_NOT_FOUND for every
// /api/admin/test-fixtures/* request while the harness is disabled, before the
// session middleware would turn anonymous requests into 401 or non-admin ones
// into 403. When enabled it passes through unchanged (the handlers still run
// requireTestFixturesEnabled + requireAdminConsole).
func (a *api) testFixturesGateMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, testFixturesPathPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		if !a.cfg.TestFixtures.Enabled {
			apierr.Write(w, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "测试夹具功能未启用").
				WithHint("需设置 TEST_FIXTURES_ENABLED=true（生产还需 TEST_FIXTURES_ALLOW_PRODUCTION=true）"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

const testFixturesPathPrefix = "/api/admin/test-fixtures/"

// requireTestFixturesEnabled returns 404 E_NOT_FOUND when the harness is off.
// Routes stay registered so the OpenAPI contract is stable; the guard keeps the
// admin surface closed by default.
func (a *api) requireTestFixturesEnabled() *apierr.Error {
	if !a.cfg.TestFixtures.Enabled {
		return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "测试夹具功能未启用").
			WithHint("需设置 TEST_FIXTURES_ENABLED=true（生产还需 TEST_FIXTURES_ALLOW_PRODUCTION=true）")
	}
	return nil
}

func (a *api) adminTestFixtureCreateRun(ctx context.Context, in *testFixtureRunCreateInput) (*testFixtureRunCreateOutput, error) {
	// Disabled-first: when the harness is off the surface is 404 for everyone
	// (anonymous, non-admin, admin alike) — never an auth oracle on the state.
	if apiErr := a.requireTestFixturesEnabled(); apiErr != nil {
		return nil, apiErr
	}
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isInternalAdminSnapshot(snap) {
		return nil, attachmentAdminOnly()
	}
	scene, apiErr := testfixture.ParseScenario(in.Body)
	if apiErr != nil {
		a.auditTestFixtureFailure(ctx, snap, testfixture.AuditRunCreate, "", apiErr, map[string]any{
			"reason": "validation",
		})
		return nil, apiErr
	}
	meta := requestMetaFrom(ctx)
	actor := testfixture.Actor{AccountID: &snap.AccountID, Username: snap.Account.Username, IP: meta.IP, UserAgent: meta.UserAgent}
	run, handles, applyErr := testfixture.Apply(ctx, a.pool, a.mail, actor, scene, a.testFixtureOptions())
	if applyErr != nil {
		runID := ""
		if run != nil {
			runID = run.ID
		}
		a.auditTestFixtureFailure(ctx, snap, testfixture.AuditRunCreate, runID, applyErr, map[string]any{
			"name": scene.Name,
		})
		return nil, applyErr
	}
	return &testFixtureRunCreateOutput{
		CacheControl: "no-store",
		Body:         testFixtureRunCreateResponse{Run: *run, Handles: *handles},
	}, nil
}

func (a *api) adminTestFixtureListRuns(ctx context.Context, _ *struct{}) (*testFixtureRunListOutput, error) {
	if apiErr := a.requireTestFixturesEnabled(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	items, listErr := testfixture.ListRuns(ctx, a.pool, 50)
	if listErr != nil {
		return nil, listErr
	}
	return &testFixtureRunListOutput{
		CacheControl: "no-store",
		Body:         testFixtureRunListResponse{Total: len(items), Items: items},
	}, nil
}

func (a *api) adminTestFixtureGetRun(ctx context.Context, in *testFixtureRunGetInput) (*testFixtureRunGetOutput, error) {
	if apiErr := a.requireTestFixturesEnabled(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	detail, getErr := testfixture.GetRun(ctx, a.pool, strings.TrimSpace(in.ID))
	if getErr != nil {
		return nil, getErr
	}
	out := &testFixtureRunGetOutput{CacheControl: "no-store"}
	out.Body = *detail
	return out, nil
}

func (a *api) adminTestFixtureCleanupRun(ctx context.Context, in *testFixtureRunGetInput) (*testFixtureRunCleanupOutput, error) {
	if apiErr := a.requireTestFixturesEnabled(); apiErr != nil {
		return nil, apiErr
	}
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isInternalAdminSnapshot(snap) {
		return nil, attachmentAdminOnly()
	}
	meta := requestMetaFrom(ctx)
	actor := testfixture.Actor{AccountID: &snap.AccountID, Username: snap.Account.Username, IP: meta.IP, UserAgent: meta.UserAgent}
	result, cleanErr := testfixture.Cleanup(ctx, a.pool, a.mail, actor, strings.TrimSpace(in.ID), a.testFixtureOptions())
	if cleanErr != nil {
		// Non-retryable cleanup failures are audited here (markCleanupFailed
		// already writes cleanup.fail for non-retryable failures; retryable
		// "not drained yet" 409s are expected and not spam-audited).
		return nil, cleanErr
	}
	out := &testFixtureRunCleanupOutput{CacheControl: "no-store"}
	out.Body = *result
	return out, nil
}

func (a *api) adminTestFixtureCleanupExpired(ctx context.Context, _ *struct{}) (*testFixtureCleanupExpiredOutput, error) {
	if apiErr := a.requireTestFixturesEnabled(); apiErr != nil {
		return nil, apiErr
	}
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	result, sweepErr := testfixture.CleanupExpired(ctx, a.pool, a.mail, a.testFixtureOptions())
	if sweepErr != nil {
		return nil, sweepErr
	}
	out := &testFixtureCleanupExpiredOutput{CacheControl: "no-store"}
	out.Body = *result
	return out, nil
}

// auditTestFixtureFailure writes a failed fixture audit fact (no secrets).
func (a *api) auditTestFixtureFailure(ctx context.Context, snap session.Snapshot, eventType, runID string, failure *apierr.Error, extra map[string]any) {
	if a.queries == nil || failure == nil {
		return
	}
	fields := map[string]any{"reason": truncateAuditString(failure.Message, 200)}
	if runID != "" {
		fields["runId"] = runID
		fields["fixtureRunId"] = runID
	}
	for k, v := range extra {
		fields[k] = v
	}
	meta := requestMetaFrom(ctx)
	var target *string
	if runID != "" {
		target = &runID
	}
	_ = audit.Insert(ctx, a.queries, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  eventType + ".fail",
		Summary:    audit.Summary(eventType+".fail", ""),
		Severity:   audit.SeverityWarning,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		TargetKind: "test_fixture",
		TargetID:   target,
		Result:     audit.ResultFailed,
		Meta:       fields,
	})
}

func truncateAuditString(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
