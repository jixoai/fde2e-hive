package httpapi

// Navigation capability gates (change fix-hive-nav-capability-gating).
//
// The sidebar, the command palette and the page capability gates all read the
// same capability identifiers from /api/auth/me. Module APIs enforce the same
// identifiers in addition to token scopes, so hiding a nav entry and refusing
// the request can never disagree: browser sessions derive authority from
// capabilities (admin bypasses), machine tokens also need the matching scope.

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// Capability slugs for modules whose nav items previously had no gate.
const (
	capTunnelsRead    = "tunnels:read"
	capTunnelsWrite   = "tunnels:write"
	capTunnelsRelease = "tunnels:release"
	capWebrtcRead     = "webrtc:read"
	capWebrtcIssue    = "webrtc:issue"
	capDiveRead       = "dive:read"
	capDiveWrite      = "dive:write"
	capModelsRead     = "models:read"
	capModelsWrite    = "models:write"
	capTokenAPIRead   = "tokenapi:read"
	capTokenAPIWrite  = "tokenapi:write"
	capTokenAPIReveal = "tokenapi:reveal"
	capDomainsRead    = "domains:read"
	capDomainsWrite   = "domains:write"
	capCloudRead      = "cloud:read"
	capCloudOperate   = "cloud:operate"
)

// moduleCapabilitySatisfied applies the write-implies-read ordering for module
// capabilities. Release (danger) implies write/read; issue implies read.
// Reveal stays strict so a write/read grant cannot reveal authorization codes.
func moduleCapabilitySatisfied(held map[string]bool, required string) bool {
	if held[required] {
		return true
	}
	switch required {
	case capTunnelsRead:
		return held[capTunnelsWrite] || held[capTunnelsRelease]
	case capTunnelsWrite:
		return held[capTunnelsRelease]
	case capWebrtcRead:
		return held[capWebrtcIssue]
	case capDiveRead:
		return held[capDiveWrite]
	case capModelsRead:
		return held[capModelsWrite]
	case capTokenAPIRead:
		return held[capTokenAPIWrite] || held[capTokenAPIReveal]
	case capDomainsRead:
		return held[capDomainsWrite] || held["domains:release"]
	case capDomainsWrite:
		return held["domains:release"]
	case capCloudRead:
		return held[capCloudOperate]
	default:
		return false
	}
}

// requireModuleCapability enforces one module capability for the caller.
// Admins bypass (matching /me publishing the full catalog with source=admin).
func (a *api) requireModuleCapability(ctx context.Context, snap session.Snapshot, required string) *apierr.Error {
	if isInternalAdminSnapshot(snap) {
		return nil
	}
	held, apiErr := a.effectiveCapabilities(ctx, snap)
	if apiErr != nil {
		return apiErr
	}
	if !moduleCapabilitySatisfied(held, required) {
		a.auditFailedGate(ctx, snap, "capability.denied", "missing_capability", map[string]any{"capability": required})
		return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "没有该模块的访问权限").
			WithHint("账号缺少 " + required + " 能力").
			WithAction("请联系管理员为你的账号开通后重试")
	}
	return nil
}

// requireInternalOnlyCapability gates internal-only module surfaces (audit,
// mail admin, SMS, bugtracker, skills, models, contact, tokens, settings):
// external accounts are refused regardless of grants.
func (a *api) requireInternalOnlyCapability(ctx context.Context, snap session.Snapshot, required string) *apierr.Error {
	if snap.Account.Realm != "internal" {
		a.auditFailedGate(ctx, snap, "capability.denied", "realm_external", map[string]any{"capability": required})
		return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该功能仅对内部账号开放").
			WithHint("外部账号不可访问内部资源")
	}
	return a.requireModuleCapability(ctx, snap, required)
}

func tunnelCapabilityForScope(scope string) string {
	if scope == "tunnels:write" {
		return capTunnelsWrite
	}
	return capTunnelsRead
}

func (r *resourcesAPI) requireTunnelScope(ctx context.Context, scope string) (session.Snapshot, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return snap, apiErr
	}
	if apiErr := requireScope(ctx, scope); apiErr != nil {
		return snap, apiErr
	}
	if apiErr := r.api.requireModuleCapability(ctx, snap, tunnelCapabilityForScope(scope)); apiErr != nil {
		return snap, apiErr
	}
	if apiErr := r.api.enforceAppGate(ctx, snap, "tunnels"); apiErr != nil {
		return snap, apiErr
	}
	return snap, nil
}

func (r *resourcesAPI) requireWebrtcCapability(ctx context.Context, capability string) (session.Snapshot, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return snap, apiErr
	}
	if apiErr := requireScope(ctx, "turn:read"); apiErr != nil {
		return snap, apiErr
	}
	if apiErr := r.api.requireModuleCapability(ctx, snap, capability); apiErr != nil {
		return snap, apiErr
	}
	if apiErr := r.api.enforceAppGate(ctx, snap, "webrtc"); apiErr != nil {
		return snap, apiErr
	}
	return snap, nil
}

func diveCapabilityForScope(scope string) string {
	if scope == diveScopeWrite {
		return capDiveWrite
	}
	return capDiveRead
}

func modelsCapabilityForScope(scope string) string {
	if scope == modelsScopeWrite {
		return capModelsWrite
	}
	return capModelsRead
}

func tokenAPICapabilityForScope(scope string) string {
	switch scope {
	case tokenAPIScopeWrite:
		return capTokenAPIWrite
	case tokenAPIScopeReveal:
		return capTokenAPIReveal
	default:
		return capTokenAPIRead
	}
}

// defaultModuleCapabilitySlugs is the plan-default self-service capability set
// seeded for newly created accounts (mirrors migration 0035's backfill). The
// migration backfills pre-existing accounts; every creation path calls
// seedDefaultModuleCapabilities inside its account transaction so new accounts
// behave the same. Admins can revoke any of them later.
var defaultModuleCapabilitySlugs = []string{
	"tunnels:read", "tunnels:write", "tunnels:release",
	"webrtc:read", "webrtc:issue",
	"dive:read", "dive:write",
	"models:read", "models:write",
	"tokenapi:read", "tokenapi:write", "tokenapi:reveal",
}

// seedDefaultModuleCapabilities inserts the plan-default capability grants for
// one new account using q (bound to the caller's account-creation transaction).
func seedDefaultModuleCapabilities(ctx context.Context, q *sqlcgen.Queries, accountID string) error {
	type grantRecord struct {
		Slug     string  `json:"slug"`
		Source   string  `json:"source"`
		ExpireAt *string `json:"expires_at"`
	}
	records := make([]grantRecord, 0, len(defaultModuleCapabilitySlugs))
	for _, slug := range defaultModuleCapabilitySlugs {
		records = append(records, grantRecord{Slug: slug, Source: "plan"})
	}
	raw, err := json.Marshal(records)
	if err != nil {
		return err
	}
	_, err = q.UpsertCapabilityGrants(ctx, sqlcgen.UpsertCapabilityGrantsParams{
		AccountID: accountID,
		Grants:    raw,
	})
	return err
}
