package httpapi

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/domainscope"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const capDomainsRelease = "domains:release"

// domainScopeAccess is the caller's effective DNS subtree restriction for one
// required capability. Unrestricted means legacy full access (no scope rows on
// any effective considered grant, or admin bypass).
type domainScopeAccess struct {
	Unrestricted bool
	Scopes       []string
}

// domainScopeGrantSet aggregates one effective capability slug's rows.
type domainScopeGrantSet struct {
	unrestricted bool
	scopes       []string
}

// domainCapabilityImplicationSlugs lists the effective slugs whose grant
// satisfies required (write implies read; release implies write/read).
func domainCapabilityImplicationSlugs(required string) []string {
	switch required {
	case capDomainsRead:
		return []string{capDomainsRead, capDomainsWrite, capDomainsRelease}
	case capDomainsWrite:
		return []string{capDomainsWrite, capDomainsRelease}
	case capDomainsRelease:
		return []string{capDomainsRelease}
	default:
		return []string{required}
	}
}

// mergeDomainScopeRows folds the effective (grant, scope) rows into per-slug
// sets. A grant with no scope rows appears as one row with DomainScope == nil
// and marks its slug unrestricted. A slug may aggregate several effective grant
// rows (for example multiple organizations): any unrestricted row wins, else
// the scope rows are unioned.
func mergeDomainScopeRows(rows []sqlcgen.ListEffectiveDomainScopeRowsRow) map[string]domainScopeGrantSet {
	out := make(map[string]domainScopeGrantSet)
	for _, row := range rows {
		set := out[row.Slug]
		if row.DomainScope == nil {
			set.unrestricted = true
		} else {
			set.scopes = append(set.scopes, *row.DomainScope)
		}
		out[row.Slug] = set
	}
	for slug, set := range out {
		set.scopes = uniqueSortedStrings(set.scopes)
		out[slug] = set
	}
	return out
}

func uniqueSortedStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, value := range in {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

// scopesForCapability computes the effective restriction for required. present
// reports whether any effective domains grant satisfies required. If any
// considered effective grant row has no scope rows, unrestricted is true and
// scopes is nil (legacy full mode). Otherwise scopes is the union across all
// considered grants.
func scopesForCapability(merged map[string]domainScopeGrantSet, required string) (scopes []string, unrestricted, present bool) {
	var all []string
	for _, slug := range domainCapabilityImplicationSlugs(required) {
		set, ok := merged[slug]
		if !ok {
			continue
		}
		present = true
		if set.unrestricted {
			return nil, true, true
		}
		all = append(all, set.scopes...)
	}
	if !present {
		return nil, false, false
	}
	return uniqueSortedStrings(all), false, true
}

// domainScopeGrants resolves the caller's restriction for required. Admins
// bypass (matching requireModuleCapability). Non-admin callers query effective
// own + inherited org domain grants and scopes; when no considered effective
// grant is present, the result is fail-closed restricted-to-nothing.
func (a *api) domainScopeGrants(ctx context.Context, snap session.Snapshot, required string) (domainScopeAccess, *apierr.Error) {
	if isInternalAdminSnapshot(snap) {
		return domainScopeAccess{Unrestricted: true}, nil
	}
	rows, err := a.queries.ListEffectiveDomainScopeRows(ctx, snap.AccountID)
	if err != nil {
		return domainScopeAccess{}, internalError(a.logger, "domains: list effective domain scopes", err)
	}
	merged := mergeDomainScopeRows(rows)
	scopes, unrestricted, present := scopesForCapability(merged, required)
	if !present {
		// The module capability gate already passed, so this can only happen
		// when an effective grant disappeared mid-request: deny everything.
		return domainScopeAccess{Unrestricted: false}, nil
	}
	return domainScopeAccess{Unrestricted: unrestricted, Scopes: scopes}, nil
}

// domainsManageAccess gates channel/RAM management surfaces: they require
// unrestricted domain access (admin or an effective domains grant with no
// scope rows). Accounts holding only scoped grants are refused with a failed
// audit reason=domain_scope_channel_denied.
func (a *api) domainsManageAccess(ctx context.Context, scope string) (session.Snapshot, *apierr.Error) {
	snap, apiErr := a.domainsAccess(ctx, scope)
	if apiErr != nil {
		return snap, apiErr
	}
	if isInternalAdminSnapshot(snap) {
		return snap, nil
	}
	capability := domainsCapabilityForScope(scope)
	access, apiErr := a.domainScopeGrants(ctx, snap, capability)
	if apiErr != nil {
		return snap, apiErr
	}
	if !access.Unrestricted {
		a.auditFailedGate(ctx, snap, "capability.denied", "domain_scope_channel_denied", map[string]any{"capability": capability})
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "域名通道与 RAM 账户管理仅对全量域名授权开放").
			WithHint("当前账号仅有域名范围授权，不能管理域名通道或 RAM 账户").
			WithAction("如确需管理通道，请联系管理员开通无范围限制的 " + capability + " 能力")
	}
	return snap, nil
}

// enforceDomainScope rejects access to a domain outside the caller's effective
// scope with 403 E_FORBIDDEN and a failed capability.denied audit
// (reason=domain_scope_denied). meta carries only domainName/recordId/
// capability (no secrets or upstream text).
func (a *api) enforceDomainScope(ctx context.Context, snap session.Snapshot, required, domainName, recordID string) *apierr.Error {
	access, apiErr := a.domainScopeGrants(ctx, snap, required)
	if apiErr != nil {
		return apiErr
	}
	if access.Unrestricted || domainscope.MatchAny(access.Scopes, domainName) {
		return nil
	}
	meta := map[string]any{"domainName": domainName, "capability": required}
	if recordID != "" {
		meta["recordId"] = recordID
	}
	a.auditFailedGate(ctx, snap, "capability.denied", "domain_scope_denied", meta)
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "无权访问该域名的解析记录").
		WithHint("该域名不在你的授权范围内")
}

// decorateDomainScopes attaches the optional domainScopes field to /me
// capability entries (stored + derived). Unrestricted capabilities omit the
// field; restricted ones publish the merged scope union for that capability.
func decorateDomainScopes(capabilities []CapabilityDTO, rows []sqlcgen.ListEffectiveDomainScopeRowsRow) []CapabilityDTO {
	merged := mergeDomainScopeRows(rows)
	if len(merged) == 0 {
		return capabilities
	}
	for i := range capabilities {
		slug := capabilities[i].Slug
		if !strings.HasPrefix(slug, "domains:") {
			continue
		}
		scopes, unrestricted, present := scopesForCapability(merged, slug)
		if !present || unrestricted || len(scopes) == 0 {
			continue
		}
		capabilities[i].DomainScopes = scopes
		capabilities[i].Technical.DomainScopes = scopes
	}
	return capabilities
}
