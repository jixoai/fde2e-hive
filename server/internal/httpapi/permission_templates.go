// Permission templates (change hive-account-domains tasks 4.2 / design §8):
// persistent capability packs with realm scope, dry-run diff preview,
// confirmed apply with previewHash check, append/replace modes, org apply
// writing org_capability_grants, and batch apply with per-target results.
package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	defaultSeatLimit    = 5
	templateModeReplace = "replace"
	templateModeAppend  = "append"
)

type permissionTemplateDTO struct {
	ID          string    `json:"id" doc:"模板 id"`
	Name        string    `json:"name" doc:"模板名称"`
	Description string    `json:"description" doc:"描述"`
	Scope       string    `json:"scope" enum:"internal,external,both" doc:"可授予 realm 范围"`
	Slugs       []string  `json:"slugs" doc:"能力 slug 列表"`
	Builtin     bool      `json:"builtin" doc:"是否种子模板（不可删除）"`
	CreatedAt   time.Time `json:"createdAt,omitempty"`
	UpdatedAt   time.Time `json:"updatedAt,omitempty"`
}

type permissionTemplatesListOutput struct {
	Body struct {
		Items []permissionTemplateDTO `json:"items" doc:"权限模板列表"`
	}
}

type permissionTemplateCreateInput struct {
	Body struct {
		Name        string   `json:"name" minLength:"1" maxLength:"64"`
		Description string   `json:"description,omitempty" maxLength:"500"`
		Scope       string   `json:"scope" enum:"internal,external,both"`
		Slugs       []string `json:"slugs"`
	}
}

type permissionTemplateUpdateInput struct {
	ID   string `path:"id"`
	Body struct {
		Name        string   `json:"name" minLength:"1" maxLength:"64"`
		Description string   `json:"description,omitempty" maxLength:"500"`
		Scope       string   `json:"scope" enum:"internal,external,both"`
		Slugs       []string `json:"slugs"`
	}
}

type permissionTemplateOutput struct {
	Body struct {
		Template permissionTemplateDTO `json:"template"`
	}
}

type templateDiff struct {
	Added     []string `json:"added"`
	Removed   []string `json:"removed"`
	Unchanged []string `json:"unchanged"`
	Skipped   []string `json:"skipped,omitempty"`
}

type templateApplyPreviewItem struct {
	TargetType  string   `json:"targetType" enum:"account,org"`
	TargetID    string   `json:"targetId"`
	Added       []string `json:"added"`
	Removed     []string `json:"removed"`
	Unchanged   []string `json:"unchanged"`
	Skipped     []string `json:"skipped,omitempty"`
	PreviewHash string   `json:"previewHash,omitempty"`
	Applied     *bool    `json:"applied,omitempty"`
	Error       string   `json:"error,omitempty"`
}

type templateApplyInput struct {
	ID   string `path:"id"`
	Body struct {
		DryRun      bool     `json:"dryRun,omitempty" doc:"true＝只返回差异预览与 previewHash，不写库"`
		Mode        string   `json:"mode,omitempty" enum:"replace,append" doc:"套用模式；写入时必填"`
		AccountIDs  []string `json:"accountIds,omitempty" doc:"目标账号 id 列表"`
		OrgID       string   `json:"orgId,omitempty" doc:"目标组织 id（与 accountIds 二选一/可并存）"`
		Confirmed   bool     `json:"confirmed,omitempty" doc:"写入确认"`
		PreviewHash string   `json:"previewHash,omitempty" doc:"dryRun 返回的预览哈希；不一致返回 409"`
	}
}

type templateApplyOutput struct {
	Body struct {
		TemplateID string                     `json:"templateId"`
		Mode       string                     `json:"mode"`
		Results    []templateApplyPreviewItem `json:"results"`
		Applied    int                        `json:"applied"`
		Preview    bool                       `json:"preview"`
	}
}

type templateBatchApplyInput struct {
	ID   string `path:"id"`
	Body struct {
		DryRun      bool     `json:"dryRun,omitempty"`
		Mode        string   `json:"mode,omitempty" enum:"replace,append"`
		AccountIDs  []string `json:"accountIds,omitempty"`
		OrgIDs      []string `json:"orgIds,omitempty"`
		Confirmed   bool     `json:"confirmed,omitempty"`
		PreviewHash string   `json:"previewHash,omitempty"`
	}
}

func init() { registerAPISlice("permission-templates", registerPermissionTemplates) }

func registerPermissionTemplates(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-permission-templates-list",
		Method:      http.MethodGet,
		Path:        "/api/admin/permission-templates",
		Summary:     "权限模板列表（管理员）",
		Tags:        []string{"admin", "permission-templates"},
		Errors:      []int{401, 403, 500, 503},
	}, a.adminListPermissionTemplates)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-permission-template-create",
		Method:      http.MethodPost,
		Path:        "/api/admin/permission-templates",
		Summary:     "创建权限模板（管理员）",
		Tags:        []string{"admin", "permission-templates"},
		Errors:      []int{400, 401, 403, 409, 500, 503},
	}, a.adminCreatePermissionTemplate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-permission-template-get",
		Method:      http.MethodGet,
		Path:        "/api/admin/permission-templates/{id}",
		Summary:     "权限模板详情（管理员）",
		Tags:        []string{"admin", "permission-templates"},
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.adminGetPermissionTemplate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-permission-template-update",
		Method:      http.MethodPut,
		Path:        "/api/admin/permission-templates/{id}",
		Summary:     "更新权限模板（管理员，不追溯已套用 grants）",
		Tags:        []string{"admin", "permission-templates"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminUpdatePermissionTemplate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-permission-template-delete",
		Method:      http.MethodDelete,
		Path:        "/api/admin/permission-templates/{id}",
		Summary:     "删除权限模板（种子或被引用 409）",
		Tags:        []string{"admin", "permission-templates"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminDeletePermissionTemplate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-permission-template-apply",
		Method:      http.MethodPost,
		Path:        "/api/admin/permission-templates/{id}/apply",
		Summary:     "套用权限模板（dryRun 差异预览 + confirmed 写入）",
		Tags:        []string{"admin", "permission-templates"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminApplyPermissionTemplate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-permission-template-batch-apply",
		Method:      http.MethodPost,
		Path:        "/api/admin/permission-templates/{id}/batch-apply",
		Summary:     "批量套用权限模板（逐目标独立事务）",
		Tags:        []string{"admin", "permission-templates"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.adminBatchApplyPermissionTemplate)
}

func templateDTOFromRow(id, name, description, scope string, slugs []string, builtin bool, createdAt, updatedAt time.Time) permissionTemplateDTO {
	if slugs == nil {
		slugs = []string{}
	}
	return permissionTemplateDTO{
		ID: id, Name: name, Description: description, Scope: scope, Slugs: slugs,
		Builtin: builtin, CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
}

func (a *api) adminListPermissionTemplates(ctx context.Context, _ *struct{}) (*permissionTemplatesListOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListPermissionTemplates(ctx)
	if err != nil {
		return nil, internalError(a.logger, "list permission templates", err)
	}
	out := &permissionTemplatesListOutput{}
	out.Body.Items = make([]permissionTemplateDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, templateDTOFromRow(
			row.ID, row.Name, row.Description, row.Scope, row.Slugs, row.Builtin, row.CreatedAt.Time, row.UpdatedAt.Time))
	}
	return out, nil
}

// validateTemplateSlugs validates slugs exist, match scope and are held by the
// operator (admin bypass means full catalog, but the check is still explicit).
func (a *api) validateTemplateSlugs(ctx context.Context, snap session.Snapshot, scope string, slugs []string) (sqlcgen.GetCapabilityDefinitionRow, []string, *apierr.Error) {
	templateReturnErr := func(message string, loc string) (sqlcgen.GetCapabilityDefinitionRow, []string, *apierr.Error) {
		return sqlcgen.GetCapabilityDefinitionRow{}, nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, message).
			WithDetails(apierr.Detail{Message: message, Location: loc})
	}
	if scope != "internal" && scope != "external" && scope != "both" {
		return templateReturnErr("模板 scope 只能是 internal/external/both", "body.scope")
	}
	operatorCaps, apiErr := a.effectiveCapabilities(ctx, snap)
	if apiErr != nil {
		return sqlcgen.GetCapabilityDefinitionRow{}, nil, apiErr
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(slugs))
	for _, raw := range slugs {
		slug := strings.TrimSpace(raw)
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		def, err := a.queries.GetCapabilityDefinition(ctx, slug)
		if errors.Is(err, pgx.ErrNoRows) {
			return templateReturnErr("能力不存在："+slug, "body.slugs")
		}
		if err != nil {
			return sqlcgen.GetCapabilityDefinitionRow{}, nil, internalError(a.logger, "load capability definition", err)
		}
		definition := def
		if scope == "external" && definition.RealmScope == "internal" {
			return templateReturnErr("external 模板不能包含 internal-only 能力："+slug, "body.slugs")
		}
		if scope == "internal" && definition.RealmScope == "external" {
			return templateReturnErr("internal 模板不能包含 external-only 能力："+slug, "body.slugs")
		}
		if !isInternalAdminSnapshot(snap) && !operatorCaps[slug] {
			return templateReturnErr("模板不能包含操作者自身没有的能力："+slug, "body.slugs")
		}
		out = append(out, slug)
	}
	sort.Strings(out)
	return sqlcgen.GetCapabilityDefinitionRow{}, out, nil
}

func (a *api) adminCreatePermissionTemplate(ctx context.Context, in *permissionTemplateCreateInput) (*permissionTemplateOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	name := strings.TrimSpace(in.Body.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "模板名称须为 1-64 个字符").
			WithDetails(apierr.Detail{Message: "name 长度 1-64", Location: "body.name"})
	}
	description := strings.TrimSpace(in.Body.Description)
	if utf8.RuneCountInString(description) > 500 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "描述最长 500 字符")
	}
	_, slugs, apiErr := a.validateTemplateSlugs(ctx, snap, in.Body.Scope, in.Body.Slugs)
	if apiErr != nil {
		return nil, apiErr
	}
	meta := requestMetaFrom(ctx)
	var row sqlcgen.InsertPermissionTemplateRow
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		var insErr error
		row, insErr = q.InsertPermissionTemplate(ctx, sqlcgen.InsertPermissionTemplateParams{
			Name: name, Description: description, Scope: in.Body.Scope, Slugs: slugs,
			CreatedBy: &snap.AccountID,
		})
		if insErr != nil {
			return insErr
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "permission-template.create",
			Summary: audit.Summary("permission-template.create", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "permission_template", TargetID: &row.ID,
			Meta: map[string]any{"templateId": row.ID, "name": name, "scope": in.Body.Scope, "slugs": slugs},
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "模板名称已存在")
		}
		return nil, internalError(a.logger, "create permission template", err)
	}
	return &permissionTemplateOutput{Body: struct {
		Template permissionTemplateDTO `json:"template"`
	}{Template: templateDTOFromRow(row.ID, row.Name, row.Description, row.Scope, row.Slugs, row.Builtin, row.CreatedAt.Time, row.UpdatedAt.Time)}}, nil
}

func (a *api) adminGetPermissionTemplate(ctx context.Context, in *permissionTemplateIDInput) (*permissionTemplateOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "模板不存在")
	}
	row, err := a.queries.GetPermissionTemplateByID(ctx, in.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "模板不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load permission template", err)
	}
	return &permissionTemplateOutput{Body: struct {
		Template permissionTemplateDTO `json:"template"`
	}{Template: templateDTOFromRow(row.ID, row.Name, row.Description, row.Scope, row.Slugs, row.Builtin, row.CreatedAt.Time, row.UpdatedAt.Time)}}, nil
}

func (a *api) adminUpdatePermissionTemplate(ctx context.Context, in *permissionTemplateUpdateInput) (*permissionTemplateOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "模板不存在")
	}
	name := strings.TrimSpace(in.Body.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "模板名称须为 1-64 个字符")
	}
	_, slugs, apiErr := a.validateTemplateSlugs(ctx, snap, in.Body.Scope, in.Body.Slugs)
	if apiErr != nil {
		return nil, apiErr
	}
	meta := requestMetaFrom(ctx)
	var updated sqlcgen.UpdatePermissionTemplateRow
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		existing, getErr := q.GetPermissionTemplateByID(ctx, in.ID)
		if errors.Is(getErr, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "模板不存在")
		}
		if getErr != nil {
			return getErr
		}
		if existing.Builtin {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "种子模板不可修改")
		}
		row, updErr := q.UpdatePermissionTemplate(ctx, sqlcgen.UpdatePermissionTemplateParams{
			Name: name, Description: strings.TrimSpace(in.Body.Description), Scope: in.Body.Scope, Slugs: slugs, ID: in.ID,
		})
		if updErr != nil {
			return updErr
		}
		updated = row
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "permission-template.update",
			Summary: audit.Summary("permission-template.update", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "permission_template", TargetID: &in.ID,
			Meta: map[string]any{"templateId": in.ID, "name": name, "scope": in.Body.Scope, "slugs": slugs},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		if isUniqueViolation(err) {
			return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "模板名称已存在")
		}
		return nil, a.writeAccountFailure(err, "update permission template")
	}
	return &permissionTemplateOutput{Body: struct {
		Template permissionTemplateDTO `json:"template"`
	}{Template: templateDTOFromRow(updated.ID, updated.Name, updated.Description, updated.Scope, updated.Slugs, updated.Builtin, updated.CreatedAt.Time, updated.UpdatedAt.Time)}}, nil
}

func (a *api) adminDeletePermissionTemplate(ctx context.Context, in *permissionTemplateIDInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "模板不存在")
	}
	meta := requestMetaFrom(ctx)
	deleteFailedAudit := false
	failedAuditDetail := ""
	var deletedName string
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		existing, getErr := q.GetPermissionTemplateByID(ctx, in.ID)
		if errors.Is(getErr, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "模板不存在")
		}
		if getErr != nil {
			return getErr
		}
		deletedName = existing.Name
		if existing.Builtin {
			deleteFailedAudit = true
			failedAuditDetail = "builtin"
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "种子模板不可删除")
		}
		refs, refErr := q.CountPermissionTemplateRefs(ctx, in.ID)
		if refErr != nil {
			return refErr
		}
		if refs.InviteRefs > 0 || refs.AppRefs > 0 || refs.OrgInviteRefs > 0 {
			deleteFailedAudit = true
			failedAuditDetail = "referenced"
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "模板正在被邀请或应用引用，不可删除")
		}
		if _, delErr := q.DeletePermissionTemplate(ctx, in.ID); delErr != nil {
			return delErr
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "permission-template.delete",
			Summary: audit.Summary("permission-template.delete", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "permission_template", TargetID: &in.ID,
			Meta: map[string]any{"templateId": in.ID, "name": existing.Name},
		})
	})
	if err != nil {
		if deleteFailedAudit {
			_ = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
				return audit.Insert(ctx, q, audit.Event{
					AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "permission-template.delete",
					Summary: "删除模板被拒绝：" + deletedName, Severity: audit.SeverityWarning,
					IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "permission_template", TargetID: &in.ID,
					Result: audit.ResultFailed, Meta: map[string]any{"templateId": in.ID, "reason": failedAuditDetail},
				})
			})
		}
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "delete permission template")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

// templateRealmAllows reports whether a template scope can target realm.
func templateRealmAllows(scope, realm string) bool {
	if scope == "both" {
		return realm == "internal" || realm == "external"
	}
	return scope == realm
}

// accountEffectiveSlugs returns the direct+inherited capability slugs for an account.
func (a *api) accountDirectSlugs(ctx context.Context, q *sqlcgen.Queries, accountID string) ([]string, error) {
	rows, err := q.ListDirectCapabilityGrants(ctx, accountID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.ExpiresAt.Valid && !row.ExpiresAt.Time.After(time.Now()) {
			continue
		}
		out = append(out, row.Slug)
	}
	return out, nil
}

// templateDiffCompute computes the diff between the target's current grants and
// the template's grantable slugs for the given mode. append never removes
// existing grants; replace reports current-extra slugs as removed. Both preview
// and apply call this single function so previewHash always matches the write.
func templateDiffCompute(mode string, current, desired []string, skipped map[string]bool) templateDiff {
	if mode == "" {
		mode = templateModeReplace
	}
	cur := map[string]bool{}
	for _, s := range current {
		cur[s] = true
	}
	des := map[string]bool{}
	for _, s := range desired {
		des[s] = true
	}
	d := templateDiff{Added: []string{}, Removed: []string{}, Unchanged: []string{}, Skipped: []string{}}
	for _, s := range desired {
		if skipped[s] {
			continue
		}
		if cur[s] {
			d.Unchanged = append(d.Unchanged, s)
		} else {
			d.Added = append(d.Added, s)
		}
	}
	// Skipped slugs are filtered out of `desired` by the callers; report them
	// explicitly so preview/audit lists every template slug excluded by realm scope.
	for slug := range skipped {
		d.Skipped = append(d.Skipped, slug)
	}
	if mode == templateModeReplace {
		for _, s := range current {
			if !des[s] && !skipped[s] {
				d.Removed = append(d.Removed, s)
			}
		}
	}
	sort.Strings(d.Added)
	sort.Strings(d.Removed)
	sort.Strings(d.Unchanged)
	sort.Strings(d.Skipped)
	return d
}

func templatePreviewHash(templateID, mode, targetType, targetID string, diff templateDiff) string {
	payload := map[string]any{
		"templateId": templateID, "mode": mode, "targetType": targetType, "targetId": targetID,
		"added": diff.Added, "removed": diff.Removed, "unchanged": diff.Unchanged, "skipped": diff.Skipped,
	}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// filterTemplateSlugsForRealm splits slugs into grantable and skipped based on
// capability realm_scope and target realm.
func (a *api) filterTemplateSlugsForRealm(ctx context.Context, q *sqlcgen.Queries, slugs []string, targetRealm string) (grantable []string, skipped []string, err error) {
	if targetRealm != "internal" && targetRealm != "external" {
		return nil, nil, errors.New("unsupported realm")
	}
	for _, slug := range slugs {
		def, getErr := a.queries.GetCapabilityDefinition(ctx, slug)
		if getErr != nil {
			return nil, nil, getErr
		}
		if targetRealm == "external" && def.RealmScope == "internal" {
			skipped = append(skipped, slug)
			continue
		}
		if targetRealm == "internal" && def.RealmScope == "external" {
			skipped = append(skipped, slug)
			continue
		}
		grantable = append(grantable, slug)
	}
	return grantable, skipped, nil
}

// applyTemplateToAccountTx applies a template to an account inside the caller's
// transaction. mode default is replace. Returns the diff.
func (a *api) applyTemplateToAccountTx(ctx context.Context, q *sqlcgen.Queries, accountID, templateID, mode string, meta *requestMeta, operator *session.Snapshot) (templateDiff, error) {
	if mode == "" {
		mode = templateModeReplace
	}
	tpl, err := q.GetPermissionTemplateByID(ctx, templateID)
	if err != nil {
		return templateDiff{}, err
	}
	account, err := q.GetAccountByID(ctx, accountID)
	if err != nil {
		return templateDiff{}, err
	}
	if !templateRealmAllows(tpl.Scope, account.Realm) {
		return templateDiff{}, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "模板 scope 与目标账号 realm 不匹配").
			WithHint("模板 " + tpl.Scope + " 不能套用到 " + account.Realm + " 账号")
	}
	if templateID == seedTemplateAdmin && account.Role != "admin" {
		return templateDiff{}, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "管理员模板不可套用给非 admin 账号")
	}
	filtered := make([]string, 0, len(tpl.Slugs))
	skipped := map[string]bool{}
	for _, slug := range tpl.Slugs {
		def, defErr := q.GetCapabilityDefinition(ctx, slug)
		if defErr != nil {
			return templateDiff{}, defErr
		}
		if account.Realm == "external" && def.RealmScope == "internal" {
			skipped[slug] = true
			continue
		}
		if account.Realm == "internal" && def.RealmScope == "external" {
			skipped[slug] = true
			continue
		}
		filtered = append(filtered, slug)
	}
	current, err := a.accountDirectSlugs(ctx, q, accountID)
	if err != nil {
		return templateDiff{}, err
	}
	diff := templateDiffCompute(mode, current, filtered, skipped)
	if mode == templateModeReplace {
		keep := append([]string{}, filtered...)
		for slug := range skipped {
			keep = append(keep, slug)
		}
		if _, err := q.DeleteCapabilityGrantsNotIn(ctx, sqlcgen.DeleteCapabilityGrantsNotInParams{
			AccountID: accountID, KeepSlugs: keep,
		}); err != nil {
			return templateDiff{}, err
		}
	}
	records := make([]capabilityGrantRecord, 0, len(filtered))
	for _, slug := range filtered {
		records = append(records, capabilityGrantRecord{Slug: slug, Source: "template", ExpiresAt: nil})
	}
	if len(records) > 0 {
		raw, err := json.Marshal(records)
		if err != nil {
			return templateDiff{}, err
		}
		if _, err := q.UpsertCapabilityGrants(ctx, sqlcgen.UpsertCapabilityGrantsParams{
			AccountID: accountID, GrantedBy: operatorID(operator), Grants: raw,
		}); err != nil {
			return templateDiff{}, err
		}
		if err := q.SetCapabilityGrantTemplateForSlugs(ctx, sqlcgen.SetCapabilityGrantTemplateForSlugsParams{
			TemplateID: templateID, AccountID: accountID, Slugs: filtered,
		}); err != nil {
			return templateDiff{}, err
		}
	}
	auditMeta := map[string]any{
		"templateId": templateID, "templateName": tpl.Name, "accountId": accountID,
		"mode": mode, "addedSlugs": diff.Added, "removedSlugs": diff.Removed,
		"skippedSlugs": diff.Skipped, "realm": account.Realm,
	}
	if operator != nil {
		auditMeta["operatorId"] = operator.AccountID
	}
	var accountPtr *string
	accountPtr = &accountID
	_ = meta
	actorName := "system"
	if operator != nil {
		actorName = operator.Account.Username
	}
	if err := audit.Insert(ctx, q, audit.Event{
		AccountID: accountPtr, ActorName: actorName, EventType: "permission-template.apply",
		Summary: audit.Summary("permission-template.apply", ""), Severity: audit.SeverityInfo,
		TargetKind: "account", TargetID: accountPtr, Meta: auditMeta,
	}); err != nil {
		return templateDiff{}, err
	}
	return diff, nil
}

// applySeedTemplateToAccountTx is the system-initiated variant (no operator).
func (a *api) applySeedTemplateToAccountTx(ctx context.Context, q *sqlcgen.Queries, accountID, templateID, mode string) error {
	_, err := a.applyTemplateToAccountTx(ctx, q, accountID, templateID, mode, nil, nil)
	return err
}

// applyTemplateToOrgTx applies a template to an organization's grants without
// touching members' own direct grants.
func (a *api) applyTemplateToOrgTx(ctx context.Context, q *sqlcgen.Queries, orgID, templateID, mode string) error {
	if orgID == "" {
		return nil
	}
	if mode == "" {
		mode = templateModeAppend
	}
	tpl, err := q.GetPermissionTemplateByID(ctx, templateID)
	if err != nil {
		return err
	}
	if tpl.Scope == "internal" {
		return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "internal 模板不能套用到组织")
	}
	if err := q.LockOrgSeats(ctx, orgID); err != nil {
		return err
	}
	org, err := q.GetOrgByID(ctx, orgID)
	if err != nil {
		return err
	}
	if org.Status != "active" {
		return apierr.New(http.StatusConflict, apierr.CodeConflict, "组织当前状态不可套用模板")
	}
	slugs := make([]string, 0, len(tpl.Slugs))
	skipped := []string{}
	for _, slug := range tpl.Slugs {
		def, defErr := q.GetCapabilityDefinition(ctx, slug)
		if defErr != nil {
			return defErr
		}
		if def.RealmScope == "internal" {
			skipped = append(skipped, slug)
			continue
		}
		slugs = append(slugs, slug)
	}
	if mode == templateModeReplace {
		keep := make([]string, 0, len(slugs)+len(skipped))
		for _, slug := range slugs {
			keep = append(keep, slug)
		}
		keep = append(keep, skipped...)
		if _, err := q.DeleteOrgTemplateCapabilityGrantsNotIn(ctx, sqlcgen.DeleteOrgTemplateCapabilityGrantsNotInParams{
			OrgID: orgID, KeepSlugs: keep,
		}); err != nil {
			return err
		}
	}
	if len(slugs) > 0 {
		type orgGrantRecord struct {
			Slug       string  `json:"slug"`
			Source     string  `json:"source"`
			TemplateID *string `json:"template_id"`
		}
		records := make([]orgGrantRecord, 0, len(slugs))
		for _, slug := range slugs {
			tid := templateID
			records = append(records, orgGrantRecord{Slug: slug, Source: "template", TemplateID: &tid})
		}
		rawRecords, err := json.Marshal(records)
		if err != nil {
			return err
		}
		if mode == templateModeAppend {
			// Append never overwrites an existing manual/template/app baseline.
			if err := q.InsertOrgCapabilityGrantsIfAbsent(ctx, sqlcgen.InsertOrgCapabilityGrantsIfAbsentParams{
				OrgID: orgID, GrantedBy: nil, Grants: rawRecords,
			}); err != nil {
				return err
			}
		} else if err := q.UpsertOrgTemplateCapabilityGrants(ctx, sqlcgen.UpsertOrgTemplateCapabilityGrantsParams{
			OrgID: orgID, GrantedBy: nil, Grants: rawRecords,
		}); err != nil {
			return err
		}
	}
	orgPtr := &orgID
	return audit.Insert(ctx, q, audit.Event{
		AccountID: nil, ActorName: "admin", EventType: "permission-template.apply",
		Summary: audit.Summary("permission-template.apply", ""), Severity: audit.SeverityInfo,
		TargetKind: "org", TargetID: orgPtr,
		Meta: map[string]any{"templateId": templateID, "templateName": tpl.Name, "orgId": orgID, "mode": mode, "addedSlugs": slugs, "skippedSlugs": skipped},
	})
}

// resolveTemplateApplyTargets computes previews and (when confirmed) applies
// per target. Each target uses its own transaction for writes.
func (a *api) resolveTemplateApplyTargets(ctx context.Context, snap session.Snapshot, templateID, mode string, accountIDs []string, orgIDs []string, dryRun, confirmed bool, previewHash string) ([]templateApplyPreviewItem, int, *apierr.Error) {
	if mode == "" && !dryRun {
		return nil, 0, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "套用模板写入时必须指定 mode（replace 或 append）").
			WithDetails(apierr.Detail{Message: "mode 必填", Location: "body.mode"})
	}
	if mode == "" {
		mode = templateModeReplace
	}
	if mode != templateModeReplace && mode != templateModeAppend {
		return nil, 0, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "mode 只能是 replace 或 append")
	}
	if len(accountIDs) == 0 && len(orgIDs) == 0 {
		return nil, 0, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "请至少提供一个目标账号或组织")
	}
	tpl, err := a.queries.GetPermissionTemplateByID(ctx, templateID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "模板不存在")
	}
	if err != nil {
		return nil, 0, internalError(a.logger, "load template", err)
	}
	results := make([]templateApplyPreviewItem, 0, len(accountIDs)+len(orgIDs))
	applied := 0
	// Preview pass: compute diff & hash per target without writes.
	for _, rawID := range accountIDs {
		accountID := strings.TrimSpace(rawID)
		item, apiErr := a.previewTemplateAccount(ctx, templateID, tpl, accountID, mode)
		if apiErr != nil {
			results = append(results, templateApplyPreviewItem{TargetType: "account", TargetID: accountID, Error: apiErr.Message})
			continue
		}
		results = append(results, *item)
	}
	for _, rawID := range orgIDs {
		orgID := strings.TrimSpace(rawID)
		item, apiErr := a.previewTemplateOrg(ctx, templateID, tpl, orgID, mode)
		if apiErr != nil {
			results = append(results, templateApplyPreviewItem{TargetType: "org", TargetID: orgID, Error: apiErr.Message})
			continue
		}
		results = append(results, *item)
	}
	if dryRun {
		return results, 0, nil
	}
	if !confirmed {
		return nil, 0, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "写入必须 confirmed=true").
			WithDetails(apierr.Detail{Message: "请先 dryRun 预览后确认", Location: "body.confirmed"})
	}
	// Recompute and verify the preview hash before writing; mismatch => 409.
	for i := range results {
		if results[i].Error != "" {
			continue
		}
		switch results[i].TargetType {
		case "account":
			fresh, apiErr := a.previewTemplateAccount(ctx, templateID, tpl, results[i].TargetID, mode)
			if apiErr != nil {
				results[i].Error = apiErr.Message
				continue
			}
			if results[i].PreviewHash != fresh.PreviewHash {
				return nil, 0, apierr.New(http.StatusConflict, apierr.CodeConflict, "套用预览已变化，请重新预览确认").
					WithHint("数据在预览后发生变化")
			}
			if previewHash != "" && results[i].PreviewHash != previewHash {
				return nil, 0, apierr.New(http.StatusConflict, apierr.CodeConflict, "previewHash 与预览不一致，请重新预览")
			}
		case "org":
			fresh, apiErr := a.previewTemplateOrg(ctx, templateID, tpl, results[i].TargetID, mode)
			if apiErr != nil {
				results[i].Error = apiErr.Message
				continue
			}
			if results[i].PreviewHash != fresh.PreviewHash {
				return nil, 0, apierr.New(http.StatusConflict, apierr.CodeConflict, "套用预览已变化，请重新预览确认")
			}
			if previewHash != "" && results[i].PreviewHash != previewHash {
				return nil, 0, apierr.New(http.StatusConflict, apierr.CodeConflict, "previewHash 与预览不一致，请重新预览")
			}
		}
	}
	// Write pass: per-target independent transaction.
	meta := requestMetaFrom(ctx)
	for i := range results {
		item := &results[i]
		if item.Error != "" {
			continue
		}
		ok := false
		var applyErr error
		if item.TargetType == "account" {
			applyErr = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
				_, err := a.applyTemplateToAccountTx(ctx, q, item.TargetID, templateID, mode, &meta, &snap)
				return err
			})
		} else {
			applyErr = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
				return a.applyTemplateToOrgTx(ctx, q, item.TargetID, templateID, mode)
			})
		}
		if applyErr != nil {
			var ae *apierr.Error
			if errors.As(applyErr, &ae) {
				item.Error = ae.Message
			} else {
				item.Error = "套用失败"
				a.logger.Error("template apply failed", "target", item.TargetID, "error", applyErr)
			}
		} else {
			ok = true
			applied++
		}
		item.Applied = &ok
	}
	return results, applied, nil
}

func (a *api) previewTemplateAccount(ctx context.Context, templateID string, tpl sqlcgen.GetPermissionTemplateByIDRow, accountID, mode string) (*templateApplyPreviewItem, *apierr.Error) {
	if !isAccountID(accountID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
	}
	account, err := a.queries.GetAccountByID(ctx, accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "账号不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load target account", err)
	}
	if !templateRealmAllows(tpl.Scope, account.Realm) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "模板 scope 与目标账号 realm 不匹配")
	}
	if templateID == seedTemplateAdmin && account.Role != "admin" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "管理员模板不可套用给非 admin 账号")
	}
	desired := make([]string, 0, len(tpl.Slugs))
	skipped := map[string]bool{}
	for _, slug := range tpl.Slugs {
		def, defErr := a.queries.GetCapabilityDefinition(ctx, slug)
		if defErr != nil {
			return nil, internalError(a.logger, "load capability definition", defErr)
		}
		if account.Realm == "external" && def.RealmScope == "internal" {
			skipped[slug] = true
			continue
		}
		if account.Realm == "internal" && def.RealmScope == "external" {
			skipped[slug] = true
			continue
		}
		desired = append(desired, slug)
	}
	current, err := a.accountDirectSlugs(ctx, a.queries, accountID)
	if err != nil {
		return nil, internalError(a.logger, "load direct grants", err)
	}
	diff := templateDiffCompute(mode, current, desired, skipped)
	item := &templateApplyPreviewItem{
		TargetType: "account", TargetID: accountID,
		Added: diff.Added, Removed: diff.Removed, Unchanged: diff.Unchanged, Skipped: diff.Skipped,
		PreviewHash: templatePreviewHash(templateID, mode, "account", accountID, diff),
	}
	return item, nil
}

func (a *api) previewTemplateOrg(ctx context.Context, templateID string, tpl sqlcgen.GetPermissionTemplateByIDRow, orgID, mode string) (*templateApplyPreviewItem, *apierr.Error) {
	if !isAccountID(orgID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	org, err := a.queries.GetOrgByID(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load target org", err)
	}
	if org.Status != "active" {
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "组织当前状态不可套用模板")
	}
	if tpl.Scope == "internal" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "internal 模板不能套用到组织")
	}
	desired := make([]string, 0, len(tpl.Slugs))
	skipped := map[string]bool{}
	for _, slug := range tpl.Slugs {
		def, defErr := a.queries.GetCapabilityDefinition(ctx, slug)
		if defErr != nil {
			return nil, internalError(a.logger, "load capability", defErr)
		}
		if def.RealmScope == "internal" {
			skipped[slug] = true
			continue
		}
		desired = append(desired, slug)
	}
	rows, err := a.queries.ListOrgCapabilityGrants(ctx, orgID)
	if err != nil {
		return nil, internalError(a.logger, "load org grants", err)
	}
	current := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Source == "app" {
			// Application grants are a separate layer; template apply never
			// removes or overwrites them.
			continue
		}
		if row.ExpiresAt.Valid && !row.ExpiresAt.Time.After(time.Now()) {
			continue
		}
		current = append(current, row.Slug)
	}
	diff := templateDiffCompute(mode, current, desired, skipped)
	item := &templateApplyPreviewItem{
		TargetType: "org", TargetID: orgID,
		Added: diff.Added, Removed: diff.Removed, Unchanged: diff.Unchanged, Skipped: diff.Skipped,
		PreviewHash: templatePreviewHash(templateID, mode, "org", orgID, diff),
	}
	return item, nil
}

func (a *api) adminApplyPermissionTemplate(ctx context.Context, in *templateApplyInput) (*templateApplyOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "模板不存在")
	}
	var orgIDs []string
	if strings.TrimSpace(in.Body.OrgID) != "" {
		orgIDs = []string{strings.TrimSpace(in.Body.OrgID)}
	}
	results, applied, apiErr := a.resolveTemplateApplyTargets(ctx, snap, in.ID, in.Body.Mode, in.Body.AccountIDs, orgIDs, in.Body.DryRun, in.Body.Confirmed, strings.TrimSpace(in.Body.PreviewHash))
	if apiErr != nil {
		return nil, apiErr
	}
	mode := in.Body.Mode
	if mode == "" {
		mode = templateModeReplace
	}
	out := &templateApplyOutput{}
	out.Body.TemplateID = in.ID
	out.Body.Mode = mode
	out.Body.Results = results
	out.Body.Applied = applied
	out.Body.Preview = in.Body.DryRun
	return out, nil
}

func (a *api) adminBatchApplyPermissionTemplate(ctx context.Context, in *templateBatchApplyInput) (*templateApplyOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "模板不存在")
	}
	results, applied, apiErr := a.resolveTemplateApplyTargets(ctx, snap, in.ID, in.Body.Mode, in.Body.AccountIDs, in.Body.OrgIDs, in.Body.DryRun, in.Body.Confirmed, strings.TrimSpace(in.Body.PreviewHash))
	if apiErr != nil {
		return nil, apiErr
	}
	mode := in.Body.Mode
	if mode == "" {
		mode = templateModeReplace
	}
	out := &templateApplyOutput{}
	out.Body.TemplateID = in.ID
	out.Body.Mode = mode
	out.Body.Results = results
	out.Body.Applied = applied
	out.Body.Preview = in.Body.DryRun
	return out, nil
}

type permissionTemplateIDInput struct {
	ID string `path:"id" doc:"模板 id"`
}

func operatorID(snap *session.Snapshot) *string {
	if snap == nil {
		return nil
	}
	id := snap.AccountID
	return &id
}
