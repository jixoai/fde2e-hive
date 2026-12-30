package httpapi

// Capability administration + the capability catalog (slices.md §A).
//
// The catalog is the single source for the console PermissionPicker: 9 groups
// and 22 definitions seeded by migration 0003, ordered by group sort_order and
// then item sort_order. Grants are stored as direct rows only; sub-account
// inheritance is derived at read time by ListEffectiveCapabilities (no copied
// rows).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/humanize"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// capabilitySlugMaxLength mirrors the Node validation bound; longer values are
// rejected before they reach SQL.
const capabilitySlugMaxLength = 64

// maxCapabilityGrants caps one replace request (Node used the same bound).
const maxCapabilityGrants = 100

func registerAccountCapabilities(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-capabilities-get",
		Method:      http.MethodGet,
		Path:        "/api/admin/accounts/{id}/capabilities",
		Summary:     "账号能力（直接授予 + 有效集）",
		Description: "items 为直接授予行（含已过期项，供管理面认清库内事实）；effective 为按过期与父账号继承派生的有效能力集。",
		Tags:        []string{"admin", "accounts", "capabilities"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.adminGetCapabilities)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-capabilities-put",
		Method:      http.MethodPut,
		Path:        "/api/admin/accounts/{id}/capabilities",
		Summary:     "整套替换账号能力（幂等）",
		Description: "grants 即目标全集：未列出的直接授予被回收，列出的被授予/更新。请求内重复 slug 以前一次出现的到期时间覆盖（去重后入库，避免 PostgreSQL 21000）；逐项 diff 写审计。",
		Tags:        []string{"admin", "accounts", "capabilities"},
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.adminPutCapabilities)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-capability-grant",
		Method:      http.MethodPost,
		Path:        "/api/admin/accounts/{id}/capabilities",
		Summary:     "单项授予能力",
		Description: "授予单个能力（可带到期时间）。能力标识必须在目录中存在；授予与审计同事务。",
		Tags:        []string{"admin", "accounts", "capabilities"},
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.adminGrantCapability)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-account-capability-revoke",
		Method:      http.MethodDelete,
		Path:        "/api/admin/accounts/{id}/capabilities/{capability}",
		Summary:     "回收单项能力",
		Description: "删除一条直接授予；不存在时返回 404（不静默成功）。",
		Tags:        []string{"admin", "accounts", "capabilities"},
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.adminRevokeCapability)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "capability-catalog-get",
		Method:      http.MethodGet,
		Path:        "/api/capabilities/catalog",
		Summary:     "能力目录（分组 + 22 项定义）",
		Description: "前端 PermissionPicker 的单源：groups 按分组排序，items 按分组 sort_order + 项 sort_order 排列，risk 为 read|write|danger。",
		Tags:        []string{"capabilities"},
		Errors:      []int{401, 500, 503},
	}, a.capabilityCatalog)
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

// AdminCapabilityDTO is the admin capability-view item. It keeps the console
// contract keys (capability / inheritedFromParent / inheritedFromUserId, see
// apps/web/src/lib/api.ts `Capability`) and adds the human/technical fields the
// console renders next to them.
type AdminCapabilityDTO struct {
	Capability       string     `json:"capability" doc:"能力标识（can(x) 使用）"`
	Name             string     `json:"name" doc:"能力中文名"`
	Description      string     `json:"description" doc:"能力说明"`
	Group            string     `json:"group" doc:"能力分组"`
	Source           string     `json:"source" enum:"manual,invite,plan,template,app" doc:"授予来源原始值"`
	SourceLabel      string     `json:"sourceLabel" doc:"授予来源人话"`
	GrantedAt        *time.Time `json:"grantedAt,omitempty" doc:"授予时间（有效集可能没有该字段）"`
	ExpiresAt        *time.Time `json:"expiresAt" doc:"授权到期时间（null 表示永久）"`
	InheritedFromOrg bool       `json:"inheritedFromOrg" doc:"true＝继承自所属组织"`
	// DomainScopes publishes stored DNS subtree scopes (read-only; no write API
	// in this change). Omitted when the grant is unrestricted/legacy.
	DomainScopes []string                 `json:"domainScopes,omitempty" doc:"域名范围授权（仅受限 domains:* 能力出现）"`
	Technical    AdminCapabilityTechnical `json:"technical" doc:"原始值（技术详情）"`
}

// AdminCapabilityTechnical repeats the raw capability fields.
type AdminCapabilityTechnical struct {
	Slug             string   `json:"slug"`
	Group            string   `json:"group"`
	Source           string   `json:"source" enum:"manual,invite,plan,template,app"`
	InheritedFromOrg bool     `json:"inheritedFromOrg"`
	DomainScopes     []string `json:"domainScopes,omitempty"`
}

// CapabilityAdminResponse is the admin capability editor payload.
type CapabilityAdminResponse struct {
	Items            []AdminCapabilityDTO `json:"items" doc:"直接授予（含已过期项）"`
	Effective        []AdminCapabilityDTO `json:"effective" doc:"当前有效能力（含所属组织继承）"`
	InheritedFromOrg bool                 `json:"inheritedFromOrg" doc:"true＝存在组织继承来源"`
}

type capabilityCatalogGroup struct {
	ID   string `json:"id" doc:"分组标识"`
	Name string `json:"name" doc:"分组中文名"`
}

type capabilityCatalogItem struct {
	Slug        string `json:"slug" doc:"能力标识"`
	Name        string `json:"name" doc:"能力中文名"`
	Group       string `json:"group" doc:"所属分组标识"`
	Risk        string `json:"risk" enum:"read,write,danger" doc:"风险分级"`
	Description string `json:"description" doc:"能力说明"`
}

type capabilityCatalogResponse struct {
	Groups []capabilityCatalogGroup `json:"groups" doc:"能力分组（按展示顺序）"`
	Items  []capabilityCatalogItem  `json:"items" doc:"能力定义（按分组 + 项顺序）"`
}

// ---------------------------------------------------------------------------
// Inputs / outputs
// ---------------------------------------------------------------------------

type adminCapabilitiesInput struct {
	ID string `path:"id" doc:"账号 id"`
}

type adminCapabilitiesOutput struct {
	Body CapabilityAdminResponse
}

type adminCapabilityGrant struct {
	Capability string     `json:"capability" doc:"能力标识"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty" doc:"授权到期时间（缺省＝永久）"`
}

type adminPutCapabilitiesInput struct {
	ID   string `path:"id" doc:"账号 id"`
	Body struct {
		Grants []adminCapabilityGrant `json:"grants" doc:"目标能力全集（空数组＝清空直接授予）"`
	}
}

type adminGrantCapabilityInput struct {
	ID   string `path:"id" doc:"账号 id"`
	Body struct {
		Capability string     `json:"capability" minLength:"1" maxLength:"64" doc:"能力标识"`
		ExpiresAt  *time.Time `json:"expiresAt,omitempty" doc:"授权到期时间（缺省＝永久）"`
	}
}

type adminGrantCapabilityResponse struct {
	Capability AdminCapabilityDTO `json:"capability" doc:"被授予的能力"`
}

type adminGrantCapabilityOutput struct {
	Body adminGrantCapabilityResponse
}

type adminRevokeCapabilityInput struct {
	ID         string `path:"id" doc:"账号 id"`
	Capability string `path:"capability" doc:"能力标识"`
}

type capabilityCatalogOutput struct {
	Body capabilityCatalogResponse
}

// capabilityGrantRecord is the jsonb_to_recordset shape consumed by
// UpsertCapabilityGrants (SQL-side keys are snake_case by query contract).
type capabilityGrantRecord struct {
	Slug      string     `json:"slug"`
	Source    string     `json:"source"`
	ExpiresAt *time.Time `json:"expires_at"`
}

// ---------------------------------------------------------------------------
// Admin capability handlers
// ---------------------------------------------------------------------------

func (a *api) adminGetCapabilities(ctx context.Context, in *adminCapabilitiesInput) (*adminCapabilitiesOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	account, lookupErr := a.accountByID(ctx, a.queries, in.ID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	payload, err := a.capabilityAdminPayload(ctx, a.queries, account)
	if err != nil {
		return nil, err
	}
	return &adminCapabilitiesOutput{Body: *payload}, nil
}

func (a *api) adminPutCapabilities(ctx context.Context, in *adminPutCapabilitiesInput) (*adminCapabilitiesOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if in.Body.Grants == nil {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "请提供 grants 列表").
			WithHint("空数组表示清空全部直接授予").WithDetails(apierr.Detail{Message: "grants 必填", Location: "body.grants"})
	}
	account, lookupErr := a.accountByID(ctx, a.queries, in.ID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	desired, apiErr := a.normalizeDesiredGrants(ctx, in.Body.Grants)
	if apiErr != nil {
		return nil, apiErr
	}
	if apiErr := a.validateGrantRealmCompat(ctx, account, desired); apiErr != nil {
		return nil, apiErr
	}

	desiredSet := make(map[string]struct{}, len(desired))
	for _, grant := range desired {
		desiredSet[grant.Capability] = struct{}{}
	}

	var payload *CapabilityAdminResponse
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		existing, err := q.ListDirectCapabilityGrants(ctx, account.ID)
		if err != nil {
			return err
		}
		existingBySlug := make(map[string]sqlcgen.ListDirectCapabilityGrantsRow, len(existing))
		for _, row := range existing {
			existingBySlug[row.Slug] = row
		}

		records := make([]capabilityGrantRecord, 0, len(desired))
		slugs := make([]string, 0, len(desired))
		for _, grant := range desired {
			records = append(records, capabilityGrantRecord{Slug: grant.Capability, Source: "manual", ExpiresAt: grant.ExpiresAt})
			slugs = append(slugs, grant.Capability)
		}
		if len(records) > 0 {
			raw, err := json.Marshal(records)
			if err != nil {
				return err
			}
			if _, err := q.UpsertCapabilityGrants(ctx, sqlcgen.UpsertCapabilityGrantsParams{
				AccountID: account.ID,
				GrantedBy: &snap.AccountID,
				Grants:    raw,
			}); err != nil {
				return err
			}
		}
		if _, err := q.DeleteCapabilityGrantsNotIn(ctx, sqlcgen.DeleteCapabilityGrantsNotInParams{
			AccountID: account.ID,
			KeepSlugs: slugs,
		}); err != nil {
			return err
		}

		// Per-item diff audit (Node parity): only real changes become facts.
		for _, grant := range desired {
			current, exists := existingBySlug[grant.Capability]
			if exists && current.Source == "manual" && sameAccountExpiry(timePtr(current.ExpiresAt), grant.ExpiresAt) {
				continue
			}
			if err := a.auditAccountEvent(ctx, q, snap.Account.Username, "capability.grant", account.ID, audit.SeverityInfo,
				map[string]any{"capability": grant.Capability, "operatorId": snap.AccountID, "via": "put"}); err != nil {
				return err
			}
		}
		for _, row := range existing {
			if _, keep := desiredSet[row.Slug]; keep {
				continue
			}
			if err := a.auditAccountEvent(ctx, q, snap.Account.Username, "capability.revoke", account.ID, audit.SeverityWarning,
				map[string]any{"capability": row.Slug, "operatorId": snap.AccountID, "via": "put"}); err != nil {
				return err
			}
		}

		// Build the response from the same transaction snapshot so the
		// returned state is exactly what was committed.
		payload, err = a.capabilityAdminPayload(ctx, q, account)
		return err
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "replace account capabilities")
	}
	if apiErr := a.cleanupContactSubscriptionsIfNoManage(ctx, account, snap); apiErr != nil {
		return nil, apiErr
	}
	return &adminCapabilitiesOutput{Body: *payload}, nil
}

func (a *api) adminGrantCapability(ctx context.Context, in *adminGrantCapabilityInput) (*adminGrantCapabilityOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	account, lookupErr := a.accountByID(ctx, a.queries, in.ID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	slug := strings.TrimSpace(in.Body.Capability)
	definition, apiErr := a.requireCapabilityDefinition(ctx, slug)
	if apiErr != nil {
		return nil, apiErr
	}
	// internal-only capabilities are gated on realm (internal human & agent
	// accounts allowed; external rejected) — same rule as PUT validateGrantRealmCompat.
	if definition.RealmScope == "internal" && account.Realm != "internal" {
		a.auditFailedGate(ctx, session.Snapshot{AccountID: snap.AccountID, Account: snap.Account}, "capability.grant.failed", "internal_only_capability", map[string]any{
			"capability": slug, "targetAccountId": account.ID, "realm": account.Realm,
		})
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "internal-only 能力不能授予外部账号："+slug).
			WithDetails(apierr.Detail{Message: "能力范围 internal 仅 internal 账号可授予", Location: "body.capability"})
	}

	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		records := []capabilityGrantRecord{{Slug: slug, Source: "manual", ExpiresAt: in.Body.ExpiresAt}}
		raw, err := json.Marshal(records)
		if err != nil {
			return err
		}
		if _, err := q.UpsertCapabilityGrants(ctx, sqlcgen.UpsertCapabilityGrantsParams{
			AccountID: account.ID,
			GrantedBy: &snap.AccountID,
			Grants:    raw,
		}); err != nil {
			return err
		}
		return a.auditAccountEvent(ctx, q, snap.Account.Username, "capability.grant", account.ID, audit.SeverityInfo,
			map[string]any{"capability": slug, "operatorId": snap.AccountID})
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "grant capability")
	}

	return &adminGrantCapabilityOutput{Body: adminGrantCapabilityResponse{
		Capability: capabilityDTOFromDefinition(definition, "manual", in.Body.ExpiresAt),
	}}, nil
}

func (a *api) adminRevokeCapability(ctx context.Context, in *adminRevokeCapabilityInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	account, lookupErr := a.accountByID(ctx, a.queries, in.ID)
	if lookupErr != nil {
		return nil, lookupErr
	}
	slug := strings.TrimSpace(in.Capability)
	if slug == "" || utf8.RuneCountInString(slug) > capabilitySlugMaxLength {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该账户没有此项能力")
	}

	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		removed, err := q.DeleteCapabilityGrant(ctx, sqlcgen.DeleteCapabilityGrantParams{
			AccountID:      account.ID,
			CapabilitySlug: slug,
		})
		if err != nil {
			return err
		}
		if removed == 0 {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该账户没有此项能力")
		}
		return a.auditAccountEvent(ctx, q, snap.Account.Username, "capability.revoke", account.ID, audit.SeverityWarning,
			map[string]any{"capability": slug, "operatorId": snap.AccountID})
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "revoke capability")
	}
	// A revoked principal must stop receiving new lead PII. Only disable when
	// the account has no remaining effective contact:manage (own, inherited or
	// admin bypass), so a second grant/source does not cause a false cleanup.
	if apiErr := a.cleanupContactSubscriptionsIfNoManage(ctx, account, snap); apiErr != nil {
		return nil, apiErr
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

// cleanupContactSubscriptionsIfNoManage disables subscriptions created by an
// account that no longer has contact:manage from any source. Shared by the
// single revoke and bulk replace endpoints; a permissions editor commonly uses
// the latter, so handling only DELETE /capabilities would leave a gap.
func (a *api) cleanupContactSubscriptionsIfNoManage(
	ctx context.Context,
	account sqlcgen.GetAccountAdminByIDRow,
	snap session.Snapshot,
) *apierr.Error {
	if account.Role == "admin" || a.contact == nil || !a.contact.Enabled() {
		return nil
	}
	rows, err := a.queries.ListEffectiveCapabilities(ctx, account.ID)
	if err != nil {
		return internalError(a.logger, "check remaining contact manage", err)
	}
	if capabilityGranted(rows, contactScopeManage) {
		return nil
	}
	actor := a.contactActor(ctx, snap)
	if _, err := a.contact.DisableSubscriptionsCreatedBy(ctx, account.ID, actor); err != nil {
		return internalError(a.logger, "disable subscriptions after capability loss", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Catalog
// ---------------------------------------------------------------------------

func (a *api) capabilityCatalog(ctx context.Context, _ *struct{}) (*capabilityCatalogOutput, error) {
	if _, apiErr := requireSession(ctx); apiErr != nil {
		return nil, apiErr
	}
	groups, err := a.queries.ListCapabilityGroups(ctx)
	if err != nil {
		return nil, internalError(a.logger, "list capability groups", err)
	}
	definitions, err := a.queries.ListCapabilityDefinitions(ctx)
	if err != nil {
		return nil, internalError(a.logger, "list capability definitions", err)
	}

	groupItems := make([]capabilityCatalogGroup, 0, len(groups))
	// Only groups that actually carry definitions are published: a group with
	// no items would render as an empty section in the PermissionPicker.
	usedGroups := make(map[string]struct{}, len(groups))
	for _, definition := range definitions {
		usedGroups[definition.GroupKey] = struct{}{}
	}
	for _, group := range groups {
		if _, ok := usedGroups[group.Key]; !ok {
			continue
		}
		groupItems = append(groupItems, capabilityCatalogGroup{ID: group.Key, Name: group.Name})
	}
	items := make([]capabilityCatalogItem, 0, len(definitions))
	for _, definition := range definitions {
		items = append(items, capabilityCatalogItem{
			Slug:        definition.Slug,
			Name:        definition.Name,
			Group:       definition.GroupKey,
			Risk:        definition.Risk,
			Description: definition.Description,
		})
	}
	return &capabilityCatalogOutput{Body: capabilityCatalogResponse{Groups: groupItems, Items: items}}, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// capabilityAdminPayload renders the direct + effective capability sets for
// one account using the caller's query handle (pool or transaction).
func (a *api) capabilityAdminPayload(ctx context.Context, q *sqlcgen.Queries, account sqlcgen.GetAccountAdminByIDRow) (*CapabilityAdminResponse, error) {
	items, err := q.ListDirectCapabilityGrants(ctx, account.ID)
	if err != nil {
		return nil, internalError(a.logger, "list direct capability grants", err)
	}
	effective, err := q.ListEffectiveCapabilities(ctx, account.ID)
	if err != nil {
		return nil, internalError(a.logger, "list effective capabilities", err)
	}
	directScopes, err := q.ListDirectDomainScopeRows(ctx, account.ID)
	if err != nil {
		return nil, internalError(a.logger, "list direct domain scopes", err)
	}
	effectiveScopes, err := q.ListEffectiveDomainScopeRows(ctx, account.ID)
	if err != nil {
		return nil, internalError(a.logger, "list effective domain scopes", err)
	}
	directScopeBySlug := map[string][]string{}
	for _, row := range directScopes {
		directScopeBySlug[row.Slug] = append(directScopeBySlug[row.Slug], row.DomainScope)
	}
	effectiveMerged := mergeDomainScopeRows(effectiveScopes)
	directDTOs := directCapabilityDTOs(items)
	for i := range directDTOs {
		if scopes := uniqueSortedStrings(directScopeBySlug[directDTOs[i].Capability]); len(scopes) > 0 {
			directDTOs[i].DomainScopes = scopes
			directDTOs[i].Technical.DomainScopes = scopes
		}
	}
	effectiveDTOs := effectiveCapabilityDTOs(effective)
	for i := range effectiveDTOs {
		slug := effectiveDTOs[i].Capability
		if !strings.HasPrefix(slug, "domains:") {
			continue
		}
		scopes, unrestricted, present := scopesForCapability(effectiveMerged, slug)
		if !present || unrestricted || len(scopes) == 0 {
			continue
		}
		effectiveDTOs[i].DomainScopes = scopes
		effectiveDTOs[i].Technical.DomainScopes = scopes
	}
	inherited := false
	for _, row := range effective {
		if row.Inherited {
			inherited = true
			break
		}
	}
	return &CapabilityAdminResponse{
		Items:            directDTOs,
		Effective:        effectiveDTOs,
		InheritedFromOrg: inherited,
	}, nil
}

// validateGrantRealmCompat rejects granting internal-only capabilities to
// external (or non-human agent) accounts (design §9 / account-realms spec).
func (a *api) validateGrantRealmCompat(ctx context.Context, account sqlcgen.GetAccountAdminByIDRow, desired []adminCapabilityGrant) *apierr.Error {
	if account.Realm == "internal" && (account.ActorKind == "human" || account.ActorKind == "agent") {
		return nil
	}
	for _, grant := range desired {
		def, err := a.queries.GetCapabilityDefinition(ctx, grant.Capability)
		if err != nil {
			continue
		}
		if def.RealmScope == "internal" {
			snap, _ := SessionFromContext(ctx)
			a.auditFailedGate(ctx, snap, "capability.grant.failed", "internal_only_capability", map[string]any{
				"capability": grant.Capability, "targetAccountId": account.ID, "realm": account.Realm,
			})
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "internal-only 能力不能授予外部账号："+grant.Capability).
				WithDetails(apierr.Detail{Message: "能力范围 internal 仅 internal 账号可授予", Location: "body.grants"})
		}
	}
	return nil
}

// normalizeDesiredGrants trims, dedupes (last expiry wins) and validates the
// requested capability set. Dedupe is mandatory: two identical slugs in the
// jsonb recordset make PostgreSQL raise 21000 (ON CONFLICT cannot touch the
// same row twice).
func (a *api) normalizeDesiredGrants(ctx context.Context, grants []adminCapabilityGrant) ([]adminCapabilityGrant, *apierr.Error) {
	if len(grants) > maxCapabilityGrants {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "一次最多提交 100 项能力").
			WithDetails(apierr.Detail{Message: "grants 数量超限", Location: "body.grants"})
	}
	index := make(map[string]int, len(grants))
	desired := make([]adminCapabilityGrant, 0, len(grants))
	for _, grant := range grants {
		slug := strings.TrimSpace(grant.Capability)
		if slug == "" || utf8.RuneCountInString(slug) > capabilitySlugMaxLength {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "能力标识不合法").
				WithDetails(apierr.Detail{Message: "capability 不能为空且最长 64 个字符", Location: "body.grants"})
		}
		if position, seen := index[slug]; seen {
			desired[position].ExpiresAt = grant.ExpiresAt
			continue
		}
		index[slug] = len(desired)
		desired = append(desired, adminCapabilityGrant{Capability: slug, ExpiresAt: grant.ExpiresAt})
	}
	for _, grant := range desired {
		if _, apiErr := a.requireCapabilityDefinition(ctx, grant.Capability); apiErr != nil {
			return nil, apiErr
		}
	}
	return desired, nil
}

// requireCapabilityDefinition resolves one catalog slug or returns 400.
func (a *api) requireCapabilityDefinition(ctx context.Context, slug string) (sqlcgen.GetCapabilityDefinitionRow, *apierr.Error) {
	var row sqlcgen.GetCapabilityDefinitionRow
	if slug == "" || utf8.RuneCountInString(slug) > capabilitySlugMaxLength {
		return row, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "能力标识不合法").
			WithDetails(apierr.Detail{Message: "capability 不能为空且最长 64 个字符", Location: "body.capability"})
	}
	row, err := a.queries.GetCapabilityDefinition(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "能力不存在："+slug).
			WithHint("请从能力目录中选择有效的能力标识").
			WithDetails(apierr.Detail{Message: "capability 未在目录中定义", Location: "body.capability"})
	}
	if err != nil {
		return row, internalError(a.logger, "load capability definition", err)
	}
	return row, nil
}

// directCapabilityDTOs renders stored grant rows without inheritance flags.
func directCapabilityDTOs(rows []sqlcgen.ListDirectCapabilityGrantsRow) []AdminCapabilityDTO {
	out := make([]AdminCapabilityDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, AdminCapabilityDTO{
			Capability:  row.Slug,
			Name:        row.Name,
			Description: row.Description,
			Group:       row.GroupKey,
			Source:      row.Source,
			SourceLabel: humanize.CapabilitySourceLabel(row.Source),
			GrantedAt:   timePtr(row.CreatedAt),
			ExpiresAt:   timePtr(row.ExpiresAt),
			Technical: AdminCapabilityTechnical{
				Slug:   row.Slug,
				Group:  row.GroupKey,
				Source: row.Source,
			},
		})
	}
	return out
}

// effectiveCapabilityDTOs renders the derived effective set. Inherited rows
// point at the parent account id so the console can explain where they come
// from.
func effectiveCapabilityDTOs(rows []sqlcgen.ListEffectiveCapabilitiesRow) []AdminCapabilityDTO {
	out := make([]AdminCapabilityDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, AdminCapabilityDTO{
			Capability:       row.Slug,
			Name:             row.Name,
			Description:      row.Description,
			Group:            row.GroupKey,
			Source:           row.Source,
			SourceLabel:      humanize.CapabilitySourceLabel(row.Source),
			ExpiresAt:        timePtr(row.ExpiresAt),
			InheritedFromOrg: row.Inherited,
			Technical: AdminCapabilityTechnical{
				Slug:             row.Slug,
				Group:            row.GroupKey,
				Source:           row.Source,
				InheritedFromOrg: row.Inherited,
			},
		})
	}
	return out
}

// capabilityDTOFromDefinition renders a freshly granted capability from its
// catalog definition plus the requested expiry.
func capabilityDTOFromDefinition(definition sqlcgen.GetCapabilityDefinitionRow, source string, expiresAt *time.Time) AdminCapabilityDTO {
	return AdminCapabilityDTO{
		Capability:  definition.Slug,
		Name:        definition.Name,
		Description: definition.Description,
		Group:       definition.GroupKey,
		Source:      source,
		SourceLabel: humanize.CapabilitySourceLabel(source),
		ExpiresAt:   expiresAt,
		Technical: AdminCapabilityTechnical{
			Slug:   definition.Slug,
			Group:  definition.GroupKey,
			Source: source,
		},
	}
}

// sameAccountExpiry compares two optional expiries for the diff audit.
func sameAccountExpiry(a, b *time.Time) bool {
	switch {
	case a == nil && b == nil:
		return true
	case a == nil || b == nil:
		return false
	default:
		return a.Equal(*b)
	}
}
