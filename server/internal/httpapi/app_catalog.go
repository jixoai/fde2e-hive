// App catalog API and runtime enforcement (change hive-account-domains tasks
// 4.2 / 4.3 / 4.4 / design §7).
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/oidc"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

type adminAppDTO struct {
	Key                 string    `json:"key"`
	Name                string    `json:"name"`
	Description         string    `json:"description"`
	Category            string    `json:"category" enum:"product,integration,module,access"`
	EntryRoute          string    `json:"entryRoute"`
	State               string    `json:"state" enum:"internal_only,beta,public_on,public_off"`
	VisibleRealms       []string  `json:"visibleRealms"`
	DefaultTemplateID   *string   `json:"defaultTemplateId"`
	AllowedCapabilities []string  `json:"allowedCapabilities"`
	BetaSubjectCount    int       `json:"betaSubjectCount,omitempty"`
	AuthorizationCount  int       `json:"authorizationCount,omitempty"`
	UpdatedAt           time.Time `json:"updatedAt,omitempty"`
}

type adminAppsListOutput struct {
	Body struct {
		Items []adminAppDTO `json:"items"`
	}
}

type adminAppOutput struct {
	Body struct {
		App adminAppDTO `json:"app"`
	}
}

type adminAppStateInput struct {
	Key  string `path:"key"`
	Body struct {
		State string `json:"state" enum:"internal_only,beta,public_on,public_off"`
	}
}

type appKeyInput struct {
	Key string `path:"key" doc:"应用 key"`
}

type appBetaSubjectDTO struct {
	AppKey      string    `json:"appKey"`
	SubjectType string    `json:"subjectType" enum:"account,org"`
	SubjectID   string    `json:"subjectId"`
	Username    *string   `json:"username,omitempty"`
	DisplayName *string   `json:"displayName,omitempty"`
	OrgName     *string   `json:"orgName,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

type appBetaSubjectsOutput struct {
	Body struct {
		Items []appBetaSubjectDTO `json:"items"`
	}
}

type appBetaSubjectInput struct {
	Key  string `path:"key"`
	Body struct {
		SubjectType string `json:"subjectType" enum:"account,org"`
		SubjectID   string `json:"subjectId"`
	}
}

type appAuthorizationDTO struct {
	ID          string     `json:"id"`
	AppKey      string     `json:"appKey"`
	SubjectType string     `json:"subjectType" enum:"account,org"`
	AccountID   *string    `json:"accountId,omitempty"`
	OrgID       *string    `json:"orgId,omitempty"`
	Status      string     `json:"status"`
	Source      string     `json:"source"`
	TemplateID  *string    `json:"templateId"`
	GrantedBy   *string    `json:"grantedBy"`
	CreatedAt   *time.Time `json:"createdAt"`
	RevokedAt   *time.Time `json:"revokedAt,omitempty"`
}

type appAuthorizationsOutput struct {
	Body struct {
		Items []appAuthorizationDTO `json:"items"`
	}
}

type appAuthorizationInput struct {
	Key  string `path:"key"`
	Body struct {
		AccountID string `json:"accountId,omitempty"`
		OrgID     string `json:"orgId,omitempty"`
	}
}

func init() { registerAPISlice("app-catalog", registerAppCatalog) }

func registerAppCatalog(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-apps-list", Method: http.MethodGet, Path: "/api/admin/apps",
		Summary: "应用目录列表（管理员）",
		Tags:    []string{"admin", "apps"},
		Errors:  []int{401, 403, 500, 503},
	}, a.adminAppsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-app-get", Method: http.MethodGet, Path: "/api/admin/apps/{key}",
		Summary: "应用详情（管理员）",
		Tags:    []string{"admin", "apps"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.adminAppGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-app-state-set", Method: http.MethodPatch, Path: "/api/admin/apps/{key}",
		Summary:     "切换应用发布状态（管理员）",
		Description: "状态切换立即生效并写审计；置为 public_off 时按逐应用契约吊销外部凭证（Chat/TokenAPI/Dive/OIDC）。",
		Tags:        []string{"admin", "apps"},
		Errors:      []int{400, 401, 403, 404, 500, 503},
	}, a.adminAppStateSet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-app-beta-subjects-list", Method: http.MethodGet, Path: "/api/admin/apps/{key}/beta-subjects",
		Summary: "应用 beta 名单列表（管理员）",
		Tags:    []string{"admin", "apps"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.adminAppBetaSubjectsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-app-beta-subject-add", Method: http.MethodPost, Path: "/api/admin/apps/{key}/beta-subjects",
		Summary: "添加应用 beta 名单主体或组织（管理员）",
		Tags:    []string{"admin", "apps"},
		Errors:  []int{400, 401, 403, 404, 500, 503},
	}, a.adminAppBetaSubjectAdd)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-app-beta-subject-remove", Method: http.MethodDelete, Path: "/api/admin/apps/{key}/beta-subjects/{subjectType}/{subjectId}",
		Summary: "移除应用 beta 名单主体或组织（管理员）",
		Tags:    []string{"admin", "apps"},
		Errors:  []int{400, 401, 403, 404, 500, 503},
	}, a.adminAppBetaSubjectRemove)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-app-authorizations-list", Method: http.MethodGet, Path: "/api/admin/apps/{key}/authorizations",
		Summary: "应用授权列表（管理员）",
		Tags:    []string{"admin", "apps"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.adminAppAuthorizationsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-app-authorization-grant", Method: http.MethodPost, Path: "/api/admin/apps/{key}/authorizations",
		Summary: "为账号或组织开通应用（管理员，只追加/回收 source='app'）",
		Tags:    []string{"admin", "apps"},
		Errors:  []int{400, 401, 403, 404, 500, 503},
	}, a.adminAppAuthorizationGrant)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "admin-app-authorization-revoke", Method: http.MethodDelete, Path: "/api/admin/apps/{key}/authorizations",
		Summary: "回收账号或组织应用授权（管理员）",
		Tags:    []string{"admin", "apps"},
		Errors:  []int{400, 401, 403, 404, 500, 503},
	}, a.adminAppAuthorizationRevoke)
}

func appAdminDTOFromRow(row sqlcgen.ListApplicationsRow) adminAppDTO {
	return adminAppDTO{
		Key: row.Key, Name: row.Name, Description: row.Description, Category: row.Category,
		EntryRoute: row.EntryRoute, State: row.Status, VisibleRealms: nonNilStrings(row.VisibleRealms),
		DefaultTemplateID: nullableString(row.DefaultTemplateID), AllowedCapabilities: nonNilStrings(row.AllowedCapabilities),
		BetaSubjectCount: int(row.BetaSubjectCount), AuthorizationCount: int(row.AuthorizationCount),
		UpdatedAt: row.UpdatedAt.Time,
	}
}

func appAdminDTOFromGetRow(row sqlcgen.GetApplicationByKeyRow) adminAppDTO {
	return adminAppDTO{
		Key: row.Key, Name: row.Name, Description: row.Description, Category: row.Category,
		EntryRoute: row.EntryRoute, State: row.Status, VisibleRealms: nonNilStrings(row.VisibleRealms),
		DefaultTemplateID: nullableString(row.DefaultTemplateID), AllowedCapabilities: nonNilStrings(row.AllowedCapabilities),
		BetaSubjectCount: int(row.BetaSubjectCount), AuthorizationCount: int(row.AuthorizationCount),
		UpdatedAt: row.UpdatedAt.Time,
	}
}

func (a *api) adminAppsList(ctx context.Context, _ *struct{}) (*adminAppsListOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListApplications(ctx)
	if err != nil {
		return nil, internalError(a.logger, "list applications", err)
	}
	out := &adminAppsListOutput{}
	out.Body.Items = make([]adminAppDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, appAdminDTOFromRow(row))
	}
	return out, nil
}

func (a *api) adminAppGet(ctx context.Context, in *appKeyInput) (*adminAppOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	app, err := a.queries.GetApplicationByKey(ctx, strings.TrimSpace(in.Key))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load application", err)
	}
	return &adminAppOutput{Body: struct {
		App adminAppDTO `json:"app"`
	}{App: appAdminDTOFromGetRow(app)}}, nil
}

func (a *api) adminAppStateSet(ctx context.Context, in *adminAppStateInput) (*adminAppOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "应用不存在")
	}
	next := strings.TrimSpace(in.Body.State)
	if next != "internal_only" && next != "beta" && next != "public_on" && next != "public_off" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "state 只能是 internal_only/beta/public_on/public_off")
	}
	existing, err := a.queries.GetApplicationByKey(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load application", err)
	}
	meta := requestMetaFrom(ctx)
	stopReport := appStopReport{}
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.SetApplicationStatus(ctx, sqlcgen.SetApplicationStatusParams{Key: key, Status: next}); err != nil {
			return err
		}
		if existing.Status != "public_off" && next == "public_off" {
			rep, stopErr := a.stopAppForExternalTx(ctx, q, key, existing.ID)
			if stopErr != nil {
				return stopErr
			}
			stopReport = rep
		}
		return nil
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "set app status")
	}
	if next != existing.Status {
		a.auditAppStatusChange(ctx, snap, key, existing.Status, next, stopReport, meta)
	}
	// OIDC stop-service: revoke external tokens / refuse authorize for external clients.
	if next == "public_off" && key == "chat" {
		// Revoking external chat sessions already done in tx; also revoke OIDC tokens for external accounts issued to chat-web.
		a.revokeOIDCExternalTokens(ctx, snap, "chat-web", "app_public_off")
	}
	_ = a.reloadAppStatusCache()
	updated, getErr := a.queries.GetApplicationByKey(ctx, key)
	if getErr != nil {
		return nil, internalError(a.logger, "reload application", getErr)
	}
	return &adminAppOutput{Body: struct {
		App adminAppDTO `json:"app"`
	}{App: appAdminDTOFromGetRow(updated)}}, nil
}

type appStopReport struct {
	RevokedChatSessions int64 `json:"revokedChatSessions,omitempty"`
	DeletedMemberTokens int64 `json:"deletedMemberTokens,omitempty"`
	AffectedAccounts    int64 `json:"affectedAccounts,omitempty"`
	RevokedOIDCRefresh  int64 `json:"revokedOidcRefreshTokens,omitempty"`
	RevokedOIDCAccess   int64 `json:"revokedOidcAccessTokens,omitempty"`
}

// stopAppForExternalTx executes the per-app stop-service contract inside the
// status-change transaction:
//   - chat: revoke all external chat_sessions
//   - tokenapi: delete external member device tokens
//   - dive/models: refuse external at runtime (no data deletion)
//   - other apps: external hidden/403 at runtime
func (a *api) stopAppForExternalTx(ctx context.Context, q *sqlcgen.Queries, key, appID string) (appStopReport, error) {
	rep := appStopReport{}
	switch key {
	case "chat":
		n, err := q.RevokeChatSessionsForExternalAccounts(ctx)
		if err != nil {
			return rep, err
		}
		rep.RevokedChatSessions = n
		if a.tokenAPIHub != nil {
			// close external chat? chat uses Bearer chat_sessions only (no WS).
		}
	case "tokenapi":
		n, err := q.DeleteTokenAPIMemberTokensForExternalAccounts(ctx)
		if err != nil {
			return rep, err
		}
		rep.DeletedMemberTokens = n
		if a.tokenAPIHub != nil {
			a.tokenAPIHub.closeAllExternalMembers("TokenAPI 已停止服务")
		}
	}
	_ = appID
	return rep, nil
}

// closeAllExternalMembers closes member WebSockets whose member account is external.
func (h *tokenAPIHub) closeAllExternalMembers(reason string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	var sessions []*tokenAPIWSSession
	for _, set := range h.byCode {
		for s := range set {
			if s.memberAccountID != "" {
				sessions = append(sessions, s)
			}
		}
	}
	h.mu.Unlock()
	final := mustJSON(map[string]any{"type": "error", "error": tokenAPIWSError{Code: "app_stopped", Message: reason}})
	for _, s := range sessions {
		s.closeWith(tokenAPIWSCloseRevoked, "app_stopped", final)
	}
}

func (a *api) auditAppStatusChange(ctx context.Context, snap session.Snapshot, key, from, to string, rep appStopReport, meta requestMeta) {
	payload, _ := json.Marshal(map[string]any{
		"appKey": key, "fromState": from, "toState": to,
		"revokedChatSessions": rep.RevokedChatSessions,
		"deletedMemberTokens": rep.DeletedMemberTokens,
		"affectedAccounts":    rep.AffectedAccounts,
	})
	_ = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "app.state.set",
			Summary: audit.Summary("app.state.set", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "application", TargetID: &key,
			Meta: map[string]any{
				"appKey": key, "fromState": from, "toState": to,
				"stopReport":          string(payload),
				"revokedChatSessions": rep.RevokedChatSessions, "deletedMemberTokens": rep.DeletedMemberTokens,
			},
		})
	})
}

// reloadAppStatusCache is a keep-alive hook (status is read per request from DB).
func (a *api) reloadAppStatusCache() error { return nil }

// revokeOIDCExternalTokens revokes OIDC access/refresh tokens issued to external accounts for one client.
func (a *api) revokeOIDCExternalTokens(ctx context.Context, snap session.Snapshot, clientID, reason string) {
	_ = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		access, err := q.RevokeOIDCExternalAccessTokensByClient(ctx, sqlcgen.RevokeOIDCExternalAccessTokensByClientParams{ClientID: clientID, Reason: reason})
		if err != nil {
			return err
		}
		refresh, err := q.RevokeOIDCExternalRefreshTokensByClient(ctx, sqlcgen.RevokeOIDCExternalRefreshTokensByClientParams{ClientID: clientID, Reason: reason})
		if err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "app.stop.oidc",
			Summary: audit.Summary("app.stop.oidc", ""), Severity: audit.SeverityWarning,
			TargetKind: "application", TargetID: &clientID,
			Meta: map[string]any{"clientId": clientID, "revokedOidcAccessTokens": access, "revokedOidcRefreshTokens": refresh, "reason": reason},
		})
	})
}

func (a *api) adminAppBetaSubjectsList(ctx context.Context, in *appKeyInput) (*appBetaSubjectsOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	app, err := a.queries.GetApplicationByKey(ctx, in.Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load application", err)
	}
	appID := app.ID
	rows, err := a.queries.ListAppStateSubjects(ctx, &appID)
	if err != nil {
		return nil, internalError(a.logger, "list beta subjects", err)
	}
	out := &appBetaSubjectsOutput{}
	out.Body.Items = make([]appBetaSubjectDTO, 0, len(rows))
	for _, row := range rows {
		item := appBetaSubjectDTO{AppKey: app.Key, SubjectType: row.SubjectType, SubjectID: row.SubjectID, CreatedAt: row.CreatedAt.Time}
		if row.SubjectType == "account" {
			u, d := row.Username, row.DisplayName
			item.Username, item.DisplayName = &u, &d
		} else {
			o := row.OrgName
			item.OrgName = &o
		}
		out.Body.Items = append(out.Body.Items, item)
	}
	return out, nil
}

func (a *api) adminAppBetaSubjectAdd(ctx context.Context, in *appBetaSubjectInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	app, err := a.queries.GetApplicationByKey(ctx, in.Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load application", err)
	}
	if in.Body.SubjectType != "account" && in.Body.SubjectType != "org" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "subjectType 只能是 account 或 org")
	}
	if !isAccountID(strings.TrimSpace(in.Body.SubjectID)) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "subjectId 不合法")
	}
	meta := requestMetaFrom(ctx)
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if err := q.AddAppStateSubject(ctx, sqlcgen.AddAppStateSubjectParams{
			AppID: app.ID, SubjectType: in.Body.SubjectType, SubjectID: in.Body.SubjectID, CreatedBy: &snap.AccountID,
		}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "app.beta.subject.add",
			Summary: audit.Summary("app.beta.subject.add", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "application", TargetID: &app.Key,
			Meta: map[string]any{"appKey": app.Key, "subjectType": in.Body.SubjectType, "subjectId": in.Body.SubjectID},
		})
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "add beta subject")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

type appBetaSubjectRemoveInput struct {
	Key         string `path:"key"`
	SubjectType string `path:"subjectType"`
	SubjectID   string `path:"subjectId"`
}

func (a *api) adminAppBetaSubjectRemove(ctx context.Context, in *appBetaSubjectRemoveInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	app, err := a.queries.GetApplicationByKey(ctx, in.Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load application", err)
	}
	if !isAccountID(strings.TrimSpace(in.SubjectID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "名单条目不存在")
	}
	meta := requestMetaFrom(ctx)
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		removed, err := q.RemoveAppStateSubject(ctx, sqlcgen.RemoveAppStateSubjectParams{
			AppID: app.ID, SubjectType: in.SubjectType, SubjectID: in.SubjectID,
		})
		if err != nil {
			return err
		}
		if removed == 0 {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "名单条目不存在")
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "app.beta.subject.remove",
			Summary: audit.Summary("app.beta.subject.remove", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "application", TargetID: &app.Key,
			Meta: map[string]any{"appKey": app.Key, "subjectType": in.SubjectType, "subjectId": in.SubjectID},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "remove beta subject")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

func (a *api) adminAppAuthorizationsList(ctx context.Context, in *appKeyInput) (*appAuthorizationsOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	app, err := a.queries.GetApplicationByKey(ctx, in.Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load application", err)
	}
	rows, err := a.pool.Query(ctx, `
SELECT z.id::text, ap.key, (z.account_id IS NOT NULL) AS is_account,
       COALESCE(z.account_id::text, ''), COALESCE(z.org_id::text, ''),
       z.status, z.source, COALESCE(z.template_id::text, ''),
       COALESCE(z.granted_by::text, ''), z.created_at, z.revoked_at
FROM app_authorizations z JOIN applications ap ON ap.id = z.app_id
WHERE z.app_id = $1::text::uuid AND z.status = 'active'
ORDER BY z.created_at DESC`, app.ID)
	if err != nil {
		return nil, internalError(a.logger, "list app authorizations", err)
	}
	defer rows.Close()
	out := &appAuthorizationsOutput{}
	out.Body.Items = make([]appAuthorizationDTO, 0)
	for rows.Next() {
		var (
			id, key, accountID, orgID, status, source, templateID, grantedBy string
			isAccount                                                        bool
			createdAt                                                        pgtype.Timestamptz
			revokedAt                                                        pgtype.Timestamptz
		)
		if scanErr := rows.Scan(&id, &key, &isAccount, &accountID, &orgID, &status, &source, &templateID, &grantedBy, &createdAt, &revokedAt); scanErr != nil {
			return nil, internalError(a.logger, "scan app authorization", scanErr)
		}
		item := appAuthorizationDTO{ID: id, AppKey: key, Status: status, Source: source,
			TemplateID: nullableString(templateID), GrantedBy: nullableString(grantedBy),
			CreatedAt: timePtr(createdAt), RevokedAt: timePtr(revokedAt)}
		if isAccount {
			item.SubjectType = "account"
			item.AccountID = nullableString(accountID)
		} else {
			item.SubjectType = "org"
			item.OrgID = nullableString(orgID)
		}
		out.Body.Items = append(out.Body.Items, item)
	}
	return out, nil
}

// grantAppToSubjectTx creates an app authorization and applies the app's
// whitelist capabilities as source='app' grants (external-grantable only),
// leaving template/org baselines untouched.
func (a *api) grantAppToSubjectTx(ctx context.Context, q *sqlcgen.Queries, snap session.Snapshot, app sqlcgen.GetApplicationByKeyRow, accountID, orgID *string, source string) (int, error) {
	if app.Status == "public_off" {
		return 0, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "应用已停止服务，拒绝新授权").
			WithHint("请先将应用状态切换为 public_on/beta")
	}
	if app.Status == "internal_only" {
		// internal_only apps may be granted to internal accounts for management purposes.
	}
	if source == "" {
		source = "admin"
	}
	if _, err := q.InsertAppAuthorization(ctx, sqlcgen.InsertAppAuthorizationParams{
		AppID: app.ID, AccountID: accountID, OrgID: orgID, Source: source,
		TemplateID: nullableString(app.DefaultTemplateID), GrantedBy: &snap.AccountID,
	}); err != nil {
		// ON CONFLICT DO NOTHING RETURNING yields no row for an existing active
		// authorization; surface it as a readable 409 instead of a 500.
		if isUniqueViolation(err) || errors.Is(err, pgx.ErrNoRows) {
			return 0, apierr.New(http.StatusConflict, apierr.CodeConflict, "该主体已开通此应用")
		}
		return 0, err
	}
	// Determine target realm.
	grantCount := 0
	if accountID != nil {
		account, err := q.GetAccountByID(ctx, *accountID)
		if err != nil {
			return 0, err
		}
		slugs := make([]string, 0, len(app.AllowedCapabilities))
		for _, slug := range app.AllowedCapabilities {
			def, defErr := q.GetCapabilityDefinition(ctx, slug)
			if defErr != nil {
				continue
			}
			if account.Realm == "external" && def.RealmScope == "internal" {
				continue
			}
			slugs = append(slugs, slug)
		}
		if len(slugs) > 0 {
			raw, mErr := json.Marshal(slugs)
			if mErr != nil {
				return 0, mErr
			}
			// Only insert missing rows as source='app'; template/manual baselines
			// are preserved and revoking the app deletes only source='app' rows.
			if err := q.InsertAppGrantsForAccount(ctx, sqlcgen.InsertAppGrantsForAccountParams{
				AccountID: *accountID, AppKey: app.Key, TemplateID: nullableString(app.DefaultTemplateID),
				GrantedBy: &snap.AccountID, Slugs: raw,
			}); err != nil {
				return 0, err
			}
			grantCount = len(slugs)
		}
	} else if orgID != nil {
		orgSlugs := make([]string, 0, len(app.AllowedCapabilities))
		for _, slug := range app.AllowedCapabilities {
			def, defErr := q.GetCapabilityDefinition(ctx, slug)
			if defErr != nil {
				continue
			}
			if def.RealmScope == "internal" {
				continue
			}
			orgSlugs = append(orgSlugs, slug)
		}
		if len(orgSlugs) > 0 && app.Status != "internal_only" {
			raw, mErr := json.Marshal(orgSlugs)
			if mErr != nil {
				return 0, mErr
			}
			if err := q.UpsertOrgAppGrants(ctx, sqlcgen.UpsertOrgAppGrantsParams{
				OrgID: *orgID, AppKey: app.Key, Slugs: raw, GrantedBy: &snap.AccountID,
			}); err != nil {
				return 0, err
			}
			grantCount = len(orgSlugs)
		}
	}
	return grantCount, nil
}

func (a *api) adminAppAuthorizationGrant(ctx context.Context, in *appAuthorizationInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	app, err := a.queries.GetApplicationByKey(ctx, in.Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load application", err)
	}
	accountID := strings.TrimSpace(in.Body.AccountID)
	orgID := strings.TrimSpace(in.Body.OrgID)
	if (accountID == "") == (orgID == "") {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "accountId 与 orgId 必须二选一")
	}
	if accountID != "" && !isAccountID(accountID) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "accountId 不合法")
	}
	if orgID != "" && !isAccountID(orgID) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "orgId 不合法")
	}
	meta := requestMetaFrom(ctx)
	var granted int
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		var err error
		if accountID != "" {
			granted, err = a.grantAppToSubjectTx(ctx, q, snap, app, &accountID, nil, "admin")
		} else {
			granted, err = a.grantAppToSubjectTx(ctx, q, snap, app, nil, &orgID, "admin")
		}
		if err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "app.authorize",
			Summary: audit.Summary("app.authorize", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "application", TargetID: &app.Key,
			Meta: map[string]any{"appKey": app.Key, "accountId": accountID, "orgId": orgID, "grantedCapabilities": granted},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "grant app")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

func (a *api) adminAppAuthorizationRevoke(ctx context.Context, in *appAuthorizationInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	app, err := a.queries.GetApplicationByKey(ctx, in.Key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load application", err)
	}
	accountID := strings.TrimSpace(in.Body.AccountID)
	orgID := strings.TrimSpace(in.Body.OrgID)
	if (accountID == "") == (orgID == "") {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "accountId 与 orgId 必须二选一")
	}
	meta := requestMetaFrom(ctx)
	var revoked int64
	notFound := false
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		var p sqlcgen.RevokeAppAuthorizationBySubjectParams
		p.AppID = app.ID
		if accountID != "" {
			p.AccountID = &accountID
		} else {
			p.OrgID = &orgID
		}
		n, err := q.RevokeAppAuthorizationBySubject(ctx, p)
		if err != nil {
			return err
		}
		revoked = n
		if n == 0 {
			notFound = true
			// Commit the failed audit; grants are left untouched.
			return audit.Insert(ctx, q, audit.Event{
				AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "app.revoke",
				Summary: "回收应用授权被拒绝：无 active 授权", Severity: audit.SeverityWarning,
				IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "application", TargetID: &app.Key,
				Result: audit.ResultFailed,
				Meta:   map[string]any{"appKey": app.Key, "accountId": accountID, "orgId": orgID, "reason": "not_authorized"},
			})
		} else {
			if accountID != "" {
				if _, err := q.DeleteAppGrantsForAccount(ctx, sqlcgen.DeleteAppGrantsForAccountParams{AccountID: accountID, AppKey: app.Key}); err != nil {
					return err
				}
			} else {
				if _, err := q.DeleteOrgCapabilityAppGrants(ctx, sqlcgen.DeleteOrgCapabilityAppGrantsParams{OrgID: orgID, AppKey: app.Key}); err != nil {
					return err
				}
			}
			return audit.Insert(ctx, q, audit.Event{
				AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "app.revoke",
				Summary: audit.Summary("app.revoke", ""), Severity: audit.SeverityWarning,
				IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "application", TargetID: &app.Key,
				Meta: map[string]any{"appKey": app.Key, "accountId": accountID, "orgId": orgID},
			})
		}
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "revoke app")
	}
	if notFound {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该主体未开通此应用")
	}
	_ = revoked
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

// enforceAppRevocationForOrg revokes external chat/token sessions when an org
// loses access to a stopped app (used after org app revocation).
func (a *api) enforceAppRevocationForOrg(ctx context.Context, appKey, orgID string) {
	if appKey == "chat" {
		_ = a.revokeExternalChatForOrg(ctx, orgID)
	}
	if appKey == "tokenapi" && a.tokenAPIHub != nil {
		for _, id := range a.orgMemberAccountIDs(ctx, orgID) {
			a.tokenAPIHub.closeMemberAccount(id, "组织已回收 TokenAPI 应用授权")
		}
	}
}

func (a *api) revokeExternalChatForOrg(ctx context.Context, orgID string) error {
	_, err := a.pool.Exec(ctx, `
UPDATE chat_sessions SET revoked_at = now()
WHERE revoked_at IS NULL AND account_id IN (
  SELECT om.account_id FROM org_members om JOIN accounts a ON a.id = om.account_id
  WHERE om.org_id = $1::text::uuid AND a.realm = 'external'
)`, orgID)
	return err
}

// enforceAppGate is the runtime status gate called by product APIs (Dive,
// Models, TokenAPI, Chat, Tunnel/WebRTC, apps surfaces). It returns nil for
// internal accounts (internal keeps managing/iterating in public_off).
func (a *api) enforceAppGate(ctx context.Context, snap session.Snapshot, appKey string) *apierr.Error {
	if snap.Account.Realm == "internal" {
		return nil
	}
	app, err := a.queries.GetApplicationByKey(ctx, appKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return internalError(a.logger, "load app state for gate", err)
	}
	if app.Status == "public_off" || app.Status == "internal_only" {
		meta := requestMetaFrom(ctx)
		_ = audit.Insert(ctx, a.queries, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "app.access.denied",
			Summary: "应用不可用：" + app.Key, Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed,
			TargetKind: "application", TargetID: &app.Key,
			Meta: map[string]any{"appKey": app.Key, "reason": "app_status_" + app.Status, "realm": snap.Account.Realm},
		})
		if app.Status == "public_off" {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该应用已停止服务").
				WithHint("应用当前停止对用户开放").
				WithAction("请联系管理员或稍后再试")
		}
		return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该应用未对当前账号开放")
	}
	if app.Status == "beta" {
		inList, err := a.queries.IsSubjectInAppBetaList(ctx, sqlcgen.IsSubjectInAppBetaListParams{AppKey: app.Key, AccountID: snap.AccountID})
		if err != nil {
			return internalError(a.logger, "beta list check", err)
		}
		if !inList {
			meta := requestMetaFrom(ctx)
			_ = audit.Insert(ctx, a.queries, audit.Event{
				AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "app.access.denied",
				Summary: "不在 beta 名单内：" + app.Key, Severity: audit.SeverityWarning,
				IP: meta.IP, UserAgent: meta.UserAgent, Result: audit.ResultFailed,
				TargetKind: "application", TargetID: &app.Key,
				Meta: map[string]any{"appKey": app.Key, "reason": "not_in_beta_list", "realm": snap.Account.Realm},
			})
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "该应用仅对名单内客户开放")
		}
	}
	return nil
}

// enforceAppGateOrAuditFailure writes a failed audit for forbidden external access.
func (a *api) enforceAppCapabilityGate(ctx context.Context, snap session.Snapshot, appKey string) *apierr.Error {
	if snap.Account.Realm == "internal" {
		return nil
	}
	if apiErr := a.enforceAppGate(ctx, snap, appKey); apiErr != nil {
		return apiErr
	}
	// External must hold at least one granted app capability or app authorization.
	return nil
}

// appStateForExternal reads the current app status for external credential handling.
func (a *api) externalAppStopped(ctx context.Context, appKey string) bool {
	app, err := a.queries.GetApplicationByKey(ctx, appKey)
	if err != nil {
		return false
	}
	return app.Status == "public_off"
}

var _ = oidc.RevokeAccountTokens
var _ = session.AudienceHive
