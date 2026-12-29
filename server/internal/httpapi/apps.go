package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/apps"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// App integration BFF (openspec/changes/hive-app-integrations, tasks B2/B3/S2).
//
// Hive is a thin BFF over two independent deployments: Bugsink (error
// tracking) and Skills (catalogue). Credentials live only in the process
// environment; the browser never receives them. Every route:
//
//	Hive session -> capability gate -> upstream call -> normalisation -> audit
//
// The two upstreams are optional: missing configuration yields 503
// E_APP_NOT_CONFIGURED and never blocks Hive startup.

// Capability slugs introduced by migration 0006. They are also the values the
// console's capability gate (can(x)) reads from /api/auth/me.
const (
	capBugtrackerRead   = "bugtracker:read"
	capBugtrackerTriage = "bugtracker:triage"
	capBugtrackerManage = "bugtracker:manage"
	capSkillsRead       = "skills:read"
	capSkillsManage     = "skills:manage"
)

// appSkillsPrefix is the Skills sub-tree whose {name} path parameter may span
// multiple segments (skill names are category trees like a/b/c). The
// canonicalizer below folds those into one %2F-encoded segment so chi, huma
// and the fail-closed session pattern matcher all see a single segment.
const appSkillsPrefix = "/api/apps/skills/skills/"

var appSkillActionSuffixes = []string{"/content", "/files", "/download"}

// canonicalizeAppSkillPaths rewrites raw multi-segment skill names into one
// percent-encoded path segment. The console may send either form; both reach
// the same huma operation. The rewrite happens before the session middleware,
// which matches huma patterns segment-by-segment.
func canonicalizeAppSkillPaths(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if !strings.HasPrefix(path, appSkillsPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		tail := strings.TrimPrefix(path, appSkillsPrefix)
		if tail == "" || !strings.Contains(tail, "/") {
			next.ServeHTTP(w, r)
			return
		}

		name := tail
		suffix := ""
		for _, candidate := range appSkillActionSuffixes {
			if !strings.HasSuffix(tail, candidate) {
				continue
			}
			withoutSuffix := strings.TrimSuffix(tail, candidate)
			// A single-segment name is invalid by schema, so a suffix can only
			// be an action when at least two name segments remain.
			if len(strings.Split(withoutSuffix, "/")) >= 2 {
				name = withoutSuffix
				suffix = candidate
				break
			}
		}
		canonical := appSkillsPrefix + strings.ReplaceAll(name, "/", "%2F") + suffix
		r.URL.Path = canonical
		r.URL.RawPath = canonical
		next.ServeHTTP(w, r)
	})
}

// appsAPI binds the BFF handlers to the shared api deps and the configuration
// captured at registration time.
type appsAPI struct {
	api     *api
	cfg     apps.Config
	bugsink *apps.Bugsink
	skills  *apps.Skills
}

func init() { registerAPISlice("apps", registerApps) }

func registerApps(humaAPI huma.API, a *api) {
	cfg := apps.LoadConfig(nil)
	for _, problem := range cfg.Problems {
		// The problem string only contains the variable name and a reason;
		// values (tokens/passwords/origins) are never included.
		a.logger.Warn("app integration configuration rejected", "problem", problem)
	}
	if state := cfg.BugsinkState(); !state.Ready {
		a.logger.Debug("bugtracker integration disabled", "reason", state.Reason)
	}
	if state := cfg.SkillsPublicState(); !state.Ready {
		a.logger.Debug("skills integration disabled", "reason", state.Reason)
	}
	svc := &appsAPI{
		api:     a,
		cfg:     cfg,
		bugsink: apps.NewBugsink(cfg.Bugsink),
		skills:  apps.NewSkills(cfg.Skills),
	}
	registerBugsinkOperations(humaAPI, svc)
	registerSkillsOperations(humaAPI, svc)
	registerChatAppOperations(humaAPI, a)
	registerChatAuthOperations(humaAPI, a)
}

// ---------------------------------------------------------------------------
// capability gates
// ---------------------------------------------------------------------------

// effectiveCapabilities loads the caller's unexpired capability set (own plus
// inherited parent grants). It is evaluated per request: hiding a button in
// the console is never trusted.
func (a *api) effectiveCapabilities(ctx context.Context, snap session.Snapshot) (map[string]bool, *apierr.Error) {
	rows, err := a.queries.ListEffectiveCapabilities(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "list effective capabilities", err)
	}
	held := make(map[string]bool, len(rows))
	for _, row := range rows {
		held[row.Slug] = true
	}
	return held, nil
}

// capabilitySatisfied applies the only ordering the app integrations need:
// managing a surface implies triaging it, and triaging implies reading it.
// (Grants are granted independently; this keeps a manager from being unable to
// see the data they manage.)
func capabilitySatisfied(held map[string]bool, required string) bool {
	if held[required] {
		return true
	}
	switch required {
	case capBugtrackerRead:
		return held[capBugtrackerTriage] || held[capBugtrackerManage]
	case capBugtrackerTriage:
		return held[capBugtrackerManage]
	case capSkillsRead:
		return held[capSkillsManage]
	default:
		return false
	}
}

func (s *appsAPI) requireCapability(ctx context.Context, required string) (session.Snapshot, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return snap, apiErr
	}
	// bugsink/skills are internal-only integration services: external accounts
	// are refused regardless of grants (design §9).
	if snap.Account.Realm != "internal" {
		s.api.auditFailedGate(ctx, snap, "capability.denied", "realm_external", map[string]any{"capability": required})
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该功能仅对内部账号开放").
			WithHint("外部账号不可访问内部集成服务")
	}
	// Admin bypass matches /me (which publishes the full catalog) and the
	// console's navigation rule; without it an admin sees app entries but every
	// API call answers 403.
	if isAdmin(snap) {
		return snap, nil
	}
	if appKey := appKeyForCapability(required); appKey != "" {
		if gateErr := s.api.enforceAppGate(ctx, snap, appKey); gateErr != nil {
			return snap, gateErr
		}
	}
	held, apiErr := s.api.effectiveCapabilities(ctx, snap)
	if apiErr != nil {
		return snap, apiErr
	}
	if !capabilitySatisfied(held, required) {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此操作需要能力："+required).
			WithHint("当前账号未被授予该能力").
			WithAction("请联系管理员为你的账号开通后重试")
	}
	return snap, nil
}

// appKeyForCapability maps Bugsink/Skills capability slugs to their app catalog
// key so the runtime status gate applies consistently.
func appKeyForCapability(required string) string {
	switch {
	case strings.HasPrefix(required, "bugtracker:"):
		return "bugsink"
	case strings.HasPrefix(required, "skills:"):
		return "skills"
	default:
		return ""
	}
}

// ---------------------------------------------------------------------------
// upstream error mapping
// ---------------------------------------------------------------------------

// notConfigured is the 503 used by every route whose integration is missing
// configuration.
func notConfigured(state apps.BugsinkState) *apierr.Error {
	return apierr.New(http.StatusServiceUnavailable, apierr.CodeAppNotConfigured, "该应用尚未接入 Hive").
		WithHint(state.Reason).
		WithAction("请联系管理员完成应用配置")
}

// mapUpstreamError converts a sanitized upstream failure into the Hive error
// contract. Upstream response bodies are never echoed; only the status class
// and a short summary are logged with the request id.
func (s *appsAPI) mapUpstreamError(ctx context.Context, op string, upstreamErr *apps.Error) error {
	if upstreamErr == nil {
		return apierr.New(http.StatusServiceUnavailable, apierr.CodeAppUnavailable, "应用暂时不可用，请稍后重试")
	}
	meta := requestMetaFrom(ctx)
	s.api.logger.Warn("app upstream call failed",
		"op", op,
		"kind", upstreamErr.Kind,
		"status", upstreamErr.StatusCode,
		"summary", upstreamErr.Summary,
		"request_id", meta.RequestID,
	)

	var apiErr error
	switch upstreamErr.Kind {
	case apps.KindDenied:
		apiErr = apierr.New(http.StatusForbidden, apierr.CodeAppUpstreamDenied, "应用拒绝了本次访问").
			WithHint("Hive 的应用凭据缺少该操作所需的能力").
			WithAction("需申请能力：请联系管理员为应用账号开通对应能力")
	case apps.KindRateLimited:
		rateErr := apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "应用请求过于频繁，请稍后重试").
			WithHint("上游正在限流，Hive 已暂停本次请求")
		apiErr = rateErr
		if upstreamErr.RetryAfter > 0 {
			seconds := int(upstreamErr.RetryAfter.Seconds())
			if seconds < 1 {
				seconds = 1
			}
			apiErr = huma.ErrorWithHeaders(rateErr, http.Header{"Retry-After": {strconv.Itoa(seconds)}})
		}
	case apps.KindNotFound:
		apiErr = apierr.New(http.StatusNotFound, apierr.CodeNotFound, "资源不存在或已不可见")
	case apps.KindBadRequest:
		apiErr = apierr.New(http.StatusBadRequest, apierr.CodeValidation, "应用拒绝了请求参数").
			WithHint("筛选条件或操作参数不被上游接受").
			WithAction("请调整后重试")
	default:
		apiErr = apierr.New(http.StatusServiceUnavailable, apierr.CodeAppUnavailable, "应用暂时不可用，请稍后重试").
			WithHint("上游超时、不可达或响应异常；不影响 Hive 其它功能")
	}
	return withNoStore(apiErr)
}

// withNoStore keeps app responses out of shared/browser caches even on error.
func withNoStore(err error) error {
	return huma.ErrorWithHeaders(err, http.Header{"Cache-Control": {"no-store"}})
}
