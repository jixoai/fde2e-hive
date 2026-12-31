// Accounts user surface: /api/me/apps and /api/me/orgs* (change
// hive-account-domains tasks 3.3 / 3.4 / 4.3).
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"crypto/sha256"
	"encoding/hex"
	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"regexp"
	"strconv"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

type myAppDTO struct {
	Key         string  `json:"key" doc:"应用 key"`
	Name        string  `json:"name" doc:"应用名称"`
	Category    string  `json:"category,omitempty" doc:"应用分类"`
	State       string  `json:"state" enum:"internal_only,beta,public_on,public_off" doc:"发布状态"`
	EntryURL    *string `json:"entryUrl" doc:"入口路由（未配置为 null）"`
	Description *string `json:"description" doc:"描述（未配置为 null）"`
}

type myAppsOutput struct {
	Body struct {
		Items []myAppDTO `json:"items" doc:"当前账号可用应用"`
	}
}

type orgSummaryDTO struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Slug        *string `json:"slug"`
	Role        string  `json:"role" enum:"owner,admin,member"`
	Status      string  `json:"status" enum:"active,suspended,dissolved"`
	SeatLimit   *int    `json:"seatLimit"`
	SeatsUsed   int     `json:"seatsUsed"`
	MemberCount int     `json:"memberCount,omitempty"`
	AppCount    int     `json:"appCount,omitempty"`
}

type orgMemberDTO struct {
	AccountID   string     `json:"accountId"`
	Username    *string    `json:"username"`
	DisplayName string     `json:"displayName"`
	Role        string     `json:"role" enum:"owner,admin,member"`
	Status      string     `json:"status" enum:"active,suspended"`
	JoinedAt    *time.Time `json:"joinedAt"`
}

type orgInvitationDTO struct {
	ID        string     `json:"id"`
	Target    *string    `json:"target"`
	Role      string     `json:"role" enum:"owner,admin,member"`
	Status    string     `json:"status" enum:"active,expired,revoked,used"`
	ExpiresAt *time.Time `json:"expiresAt"`
	CreatedAt *time.Time `json:"createdAt"`
}

type orgAppGrantDTO struct {
	Key       string     `json:"key"`
	Name      string     `json:"name"`
	State     string     `json:"state"`
	GrantedAt *time.Time `json:"grantedAt"`
}

type myOrgsOutput struct {
	Body struct {
		Items []orgSummaryDTO `json:"items"`
	}
}

type orgSummaryOutput struct {
	Body orgSummaryDTO
}

type orgMembersOutput struct {
	Body struct {
		Items []orgMemberDTO `json:"items"`
	}
}

type orgInvitationsOutput struct {
	Body struct {
		Items []orgInvitationDTO `json:"items"`
	}
}

type orgCreateInvitationOutput struct {
	Body struct {
		Invitation orgInvitationDTO `json:"invitation"`
		Code       *string          `json:"code,omitempty" doc:"一次性明文邀请码（仅创建响应）"`
	}
}

type orgAppsOutput struct {
	Body struct {
		Items []orgAppGrantDTO `json:"items"`
	}
}

func init() { registerAPISlice("me-orgs", registerMeOrgs) }

func registerMeOrgs(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-apps-list", Method: http.MethodGet, Path: "/api/me/apps",
		Summary:     "我的可用应用",
		Description: "按应用发布状态×realm 矩阵、active 应用授权/组织授权与能力裁剪：仅返回当前账号可用应用。internal 账号（human 与 agent、admin 与普通员工）的 hive 托管控制台应用聚合为单一 key=hive（entryUrl=/）条目，仅当至少一个 hive 应用可用时返回；外站产品（Chat 等）保留独立条目；external 响应不含 hive。",
		Tags:        []string{"me", "apps"},
		Errors:      []int{401, 403, 500, 503},
	}, a.myAppsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-orgs-list", Method: http.MethodGet, Path: "/api/me/orgs",
		Summary: "我所属的组织",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{401, 403, 500, 503},
	}, a.myOrgsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-get", Method: http.MethodGet, Path: "/api/me/orgs/{id}",
		Summary: "组织详情",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.myOrgGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-rename", Method: http.MethodPatch, Path: "/api/me/orgs/{id}",
		Summary: "组织改名",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{400, 401, 403, 404, 500, 503},
	}, a.myOrgRename)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-dissolve", Method: http.MethodDelete, Path: "/api/me/orgs/{id}",
		Summary:     "解散组织（owner）",
		Description: "仅 owner 且组织 status=active；同事务置 dissolved、清成员与邀请、回收应用授权与 source='app' 组织能力并写审计。",
		Tags:        []string{"me", "orgs"},
		Errors:      []int{401, 403, 404, 409, 500, 503},
	}, a.myOrgDissolve)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-owner-transfer", Method: http.MethodPost, Path: "/api/me/orgs/{id}/owner",
		Summary: "转让组织 owner",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.myOrgTransferOwner)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-leave", Method: http.MethodPost, Path: "/api/me/orgs/{id}/leave",
		Summary: "退出组织（owner 需先转让）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{401, 403, 404, 409, 500, 503},
	}, a.myOrgLeave)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-members-list", Method: http.MethodGet, Path: "/api/me/orgs/{id}/members",
		Summary: "组织成员列表（owner/admin）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.myOrgMembersList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-member-set-role", Method: http.MethodPost, Path: "/api/me/orgs/{id}/members/{accountId}/role",
		Summary: "设置组织成员角色（owner/admin）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.myOrgMemberSetRole)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-member-set-role-patch", Method: http.MethodPatch, Path: "/api/me/orgs/{id}/members/{accountId}/role",
		Summary: "设置组织成员角色（PATCH 别名，owner/admin）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.myOrgMemberSetRole)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-member-remove", Method: http.MethodDelete, Path: "/api/me/orgs/{id}/members/{accountId}",
		Summary: "移除组织成员（owner/admin）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{401, 403, 404, 409, 500, 503},
	}, a.myOrgMemberRemove)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-invitations-list", Method: http.MethodGet, Path: "/api/me/orgs/{id}/invitations",
		Summary: "组织邀请列表（owner/admin）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.myOrgInvitationsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-invitation-create", Method: http.MethodPost, Path: "/api/me/orgs/{id}/invitations",
		Summary: "创建组织邀请（一次性明文 + sha256 + TTL + 限流）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 429, 500, 503},
	}, a.myOrgInvitationCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-invitation-revoke", Method: http.MethodPost, Path: "/api/me/orgs/{id}/invitations/{invitationId}/revoke",
		Summary: "吊销组织邀请（owner/admin）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{401, 403, 404, 409, 500, 503},
	}, a.myOrgInvitationRevoke)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-invitation-accept", Method: http.MethodPost, Path: "/api/me/org-invitations/accept",
		Summary:     "核销组织邀请（accounts 本人会话）",
		Description: "按 sha256(code) 行锁邀请：校验 active/未过期/次数/组织 active/目标匹配/席位；同事务建立或激活成员、按模板写入组织能力、累加 used_count 并写审计。",
		Tags:        []string{"me", "orgs"},
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.myOrgInvitationAccept)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-apps-list", Method: http.MethodGet, Path: "/api/me/orgs/{id}/apps",
		Summary: "组织应用授权列表（owner/admin）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.myOrgAppsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-app-grant", Method: http.MethodPost, Path: "/api/me/orgs/{id}/apps/{key}",
		Summary: "为组织开通应用（owner/admin）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{400, 401, 403, 404, 409, 500, 503},
	}, a.myOrgAppGrant)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "me-org-app-revoke", Method: http.MethodDelete, Path: "/api/me/orgs/{id}/apps/{key}",
		Summary: "回收组织应用授权（owner/admin）",
		Tags:    []string{"me", "orgs"},
		Errors:  []int{401, 403, 404, 500, 503},
	}, a.myOrgAppRevoke)
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// hiveProductKeys are the app-catalog keys that are external product surfaces
// (not hosted inside hive). Only Chat today; every other catalog key is a hive
// console page and is folded into the single "Hive" entry for internal accounts.
var hiveProductKeys = map[string]bool{"chat": true}

// isHiveConsoleApp reports whether a catalog key is a control-plane app hosted
// inside the hive console (its entry_route is a hive SPA route). Internal
// accounts see the single aggregated "Hive" card instead of one card per page;
// external accounts never see hive console apps.
func isHiveConsoleApp(key string) bool {
	if hiveProductKeys[key] {
		return false
	}
	switch key {
	case "pay", "tunnels", "webrtc", "domains", "contact", "bugsink", "skills", "magpie", "models", "dive", "tokenapi", "tokens", "mail":
		return true
	default:
		return false
	}
}

// myAppsList renders apps usable by the current account.
func (a *api) myAppsList(ctx context.Context, _ *struct{}) (*myAppsOutput, error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	apps, err := a.queries.ListApplications(ctx)
	if err != nil {
		return nil, internalError(a.logger, "list apps for me", err)
	}
	held, apiErr := a.effectiveCapabilities(ctx, snap)
	if apiErr != nil {
		return nil, apiErr
	}
	authRows, err := a.queries.ListAppAuthorizationsForAccount(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "list app authorizations", err)
	}
	authorized := map[string]bool{}
	for _, row := range authRows {
		authorized[row.AppKey] = true
	}
	internal := snap.Account.Realm == "internal"
	hiveAvailable := false
	out := &myAppsOutput{}
	out.Body.Items = make([]myAppDTO, 0)
	for _, app := range apps {
		if !isInternalAdminSnapshot(snap) && snap.Account.Realm != "internal" && app.Status == "internal_only" {
			continue
		}
		if !isRealmVisible(app.VisibleRealms, snap.Account.Realm) {
			continue
		}
		usable := a.appUsableForAccount(ctx, snap, app.Key, app.Status, app.VisibleRealms, app.AllowedCapabilities, held, authorized[app.Key])
		if !usable {
			continue
		}
		if internal && isHiveConsoleApp(app.Key) {
			// Fold every usable hive console page into one aggregated entry.
			hiveAvailable = true
			continue
		}
		dto := myAppDTO{
			Key: app.Key, Name: app.Name, Category: app.Category, State: app.Status, EntryURL: nullableString(app.EntryRoute),
			Description: nullableString(app.Description),
		}
		out.Body.Items = append(out.Body.Items, dto)
	}
	if internal && hiveAvailable {
		entry := "/"
		desc := "FDE2E Hive 管理端"
		hive := myAppDTO{
			Key: "hive", Name: "Hive", Category: "module", State: "public_on",
			EntryURL: &entry, Description: &desc,
		}
		out.Body.Items = append([]myAppDTO{hive}, out.Body.Items...)
	}
	return out, nil
}

func isRealmVisible(visible []string, realm string) bool {
	for _, r := range visible {
		if r == realm {
			return true
		}
	}
	return false
}

// appUsableForAccount applies the status x realm matrix:
//   - internal_only: internal only (external hidden/403)
//   - beta: internal + external in beta list (account or active org)
//   - public_on: internal + external with active authorization or capability
//   - public_off: external hidden; internal still usable/manageable
func (a *api) appUsableForAccount(ctx context.Context, snap session.Snapshot, appKey, status string, visibleRealms []string, allowedCaps []string, held map[string]bool, hasAuth bool) bool {
	if snap.Account.Realm == "internal" {
		// Internal staff/admin can use internal_only and public apps; beta/public_off
		// still respect visible realms (internal is always visible in seed data).
		if !isRealmVisible(visibleRealms, "internal") {
			return false
		}
		return true
	}
	// external
	if !isRealmVisible(visibleRealms, "external") {
		return false
	}
	switch status {
	case "internal_only", "public_off":
		return false
	case "beta":
		var inList bool
		if err := a.pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM applications ap
			WHERE ap.key = $1
			  AND (
			    EXISTS (SELECT 1 FROM app_state_subjects s
			      WHERE s.app_id = ap.id AND s.subject_type = 'account' AND s.subject_id = $2::text::uuid)
			    OR EXISTS (SELECT 1 FROM app_state_subjects s
			      JOIN org_members om ON om.org_id = s.subject_id AND om.account_id = $2::text::uuid
			        AND om.status = 'active' AND (om.expires_at IS NULL OR om.expires_at > now())
			      JOIN orgs o ON o.id = om.org_id AND o.status = 'active'
			      WHERE s.app_id = ap.id AND s.subject_type = 'org')
			  )
		)`, appKey, snap.AccountID).Scan(&inList); err != nil {
			return false
		}
		return inList
	case "public_on":
		for _, slug := range allowedCaps {
			if held[slug] {
				return true
			}
		}
		return hasAuth
	}
	return false
}

var orgSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

// requireAccountsHuman enforces the org self-service boundary: browser session
// of an external human account.
func requireAccountsHuman(ctx context.Context) (session.Snapshot, *apierr.Error) {
	snap, apiErr := requireSession(ctx)
	if apiErr != nil {
		return snap, apiErr
	}
	if snap.Scoped() {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "组织自助仅支持浏览器登录会话")
	}
	if snap.Account.Realm != "external" || snap.Account.ActorKind != "human" {
		return snap, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "组织由外部人类客户账号管理").
			WithHint("internal 账号不能成为组织 owner/member")
	}
	return snap, nil
}

func sha256Bytes(b []byte) []byte { s := sha256.Sum256(b); return s[:] }
func hexEncode(b []byte) string   { return hex.EncodeToString(b) }
func strconvItoa(v int) string    { return strconv.Itoa(v) }
func ptrOrEmpty(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// requireOrgRole loads the org and verifies the caller's active membership has
// one of the allowed roles. Returns not-found style 403/404 semantics.
func (a *api) loadOrgForMember(ctx context.Context, orgID, accountID string, allowed ...string) (sqlcgen.GetOrgByIDRow, string, *apierr.Error) {
	return a.loadOrgForMemberWrite(ctx, orgID, accountID, false, allowed...)
}

// loadOrgForMemberWrite loads the org and verifies the caller's active unexpired
// membership/role. write=true additionally requires org.status=='active'
// (suspended orgs freeze all write surface; dissolved orgs look not-found).
func (a *api) loadOrgForMemberWrite(ctx context.Context, orgID, accountID string, write bool, allowed ...string) (sqlcgen.GetOrgByIDRow, string, *apierr.Error) {
	return a.loadOrgForMemberQueriesTx(ctx, a.queries, orgID, accountID, write, allowed...)
}

func (a *api) loadOrgForMemberQueriesTx(ctx context.Context, q *sqlcgen.Queries, orgID, accountID string, write bool, allowed ...string) (sqlcgen.GetOrgByIDRow, string, *apierr.Error) {
	if !isAccountID(strings.TrimSpace(orgID)) {
		return sqlcgen.GetOrgByIDRow{}, "", apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	org, err := q.GetOrgByID(ctx, strings.TrimSpace(orgID))
	if errors.Is(err, pgx.ErrNoRows) {
		return org, "", apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	if err != nil {
		return org, "", internalError(a.logger, "load org", err)
	}
	if org.Status == "dissolved" {
		return org, "", apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	member, err := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: accountID})
	if errors.Is(err, pgx.ErrNoRows) {
		return org, "", apierr.New(http.StatusForbidden, apierr.CodeForbidden, "你不是该组织的活跃成员")
	}
	if err != nil {
		return org, "", internalError(a.logger, "load org member", err)
	}
	if member.Status != "active" || orgMemberExpired(member.ExpiresAt, time.Now()) {
		return org, "", apierr.New(http.StatusForbidden, apierr.CodeForbidden, "你不是该组织的活跃成员")
	}
	if write && org.Status != "active" {
		return org, member.Role, apierr.New(http.StatusConflict, apierr.CodeConflict, "组织已停用，当前不可执行该操作").
			WithHint("等待管理员恢复组织后再试")
	}
	if len(allowed) > 0 {
		ok := false
		for _, role := range allowed {
			if member.Role == role {
				ok = true
				break
			}
		}
		if !ok {
			return org, member.Role, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "组织角色权限不足").
				WithHint("需要 owner 或 admin 角色")
		}
	}
	return org, member.Role, nil
}

// orgMemberExpired reports whether an optional membership expiry is in the past.
func orgMemberExpired(expires pgtype.Timestamptz, now time.Time) bool {
	return expires.Valid && !expires.Time.After(now)
}

func (a *api) myOrgsList(ctx context.Context, _ *struct{}) (*myOrgsOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListMyOrgs(ctx, snap.AccountID)
	if err != nil {
		return nil, internalError(a.logger, "list my orgs", err)
	}
	out := &myOrgsOutput{}
	out.Body.Items = make([]orgSummaryDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, orgSummaryDTO{
			ID: row.ID, Name: row.Name, Slug: row.Slug, Role: row.MemberRole, Status: row.Status,
			SeatLimit: seatLimitPtr(row.SeatLimit), SeatsUsed: int(row.SeatsUsed), MemberCount: int(row.MemberCount), AppCount: int(row.AppCount),
		})
	}
	return out, nil
}

func seatLimitPtr(v *int32) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

func (a *api) myOrgGet(ctx context.Context, in *orgIDInput) (*orgSummaryOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	org, _, apiErr := a.loadOrgForMember(ctx, in.ID, snap.AccountID)
	if apiErr != nil {
		return nil, apiErr
	}
	seats, err := a.queries.CountOrgActiveSeats(ctx, org.ID)
	if err != nil {
		return nil, internalError(a.logger, "count org seats", err)
	}
	member, err := a.queries.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: snap.AccountID})
	if err != nil {
		return nil, internalError(a.logger, "load org member", err)
	}
	// owner true source: always "owner" if the account is owner.
	role := member.Role
	return &orgSummaryOutput{Body: orgSummaryDTO{
		ID: org.ID, Name: org.Name, Slug: org.Slug, Role: role, Status: org.Status,
		SeatLimit: seatLimitPtr(org.SeatLimit), SeatsUsed: int(seats),
	}}, nil
}

type orgIDInput struct {
	ID string `path:"id" doc:"组织 id"`
}

type orgRenameInput struct {
	ID   string `path:"id"`
	Body struct {
		Name string `json:"name" minLength:"1" maxLength:"64"`
	}
}

func (a *api) myOrgRename(ctx context.Context, in *orgRenameInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	org, _, apiErr := a.loadOrgForMemberWrite(ctx, in.ID, snap.AccountID, true, "owner", "admin")
	if apiErr != nil {
		return nil, apiErr
	}
	name := strings.TrimSpace(in.Body.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "组织名称须为 1-64 个字符")
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if _, err := q.UpdateOrgProfile(ctx, sqlcgen.UpdateOrgProfileParams{
			OrgID: org.ID, Name: name, Slug: org.Slug, SeatLimit: org.SeatLimit,
		}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.rename",
			Summary: audit.Summary("org.rename", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"orgId": org.ID, "name": name},
		})
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "rename org")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

type orgDissolveInput struct {
	ID   string `path:"id"`
	Body struct {
		ConfirmName string `json:"confirmName,omitempty" doc:"必须原样等于组织名称（owner 键入确认）；缺失或不匹配返回 400"`
	}
}

func (a *api) myOrgDissolve(ctx context.Context, in *orgDissolveInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.ID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
	}
	meta := requestMetaFrom(ctx)
	var orgID string
	dissolveFailOrgID, dissolveFailReason := "", ""
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, err := q.GetOrgByID(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		if org.Status == "dissolved" {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if org.OwnerAccountID != snap.AccountID {
			_ = audit.Insert(ctx, q, audit.Event{
				AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.dissolve",
				Summary: "解散组织被拒绝：非 owner", Severity: audit.SeverityWarning,
				IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
				Result: audit.ResultFailed, Meta: map[string]any{"orgId": org.ID, "reason": "not_owner"},
			})
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "仅组织 owner 可以解散组织")
		}
		ownerMember, ownerErr := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: snap.AccountID})
		if errors.Is(ownerErr, pgx.ErrNoRows) || ownerMember.Status != "active" || orgMemberExpired(ownerMember.ExpiresAt, time.Now()) {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "你不是该组织的活跃成员")
		}
		if ownerErr != nil {
			return ownerErr
		}
		if org.Status != "active" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "当前组织状态不可解散")
		}
		if strings.TrimSpace(in.Body.ConfirmName) != org.Name {
			dissolveFailOrgID = org.ID
			dissolveFailReason = "confirm_name_mismatch"
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "确认组织名不匹配，请输入完整组织名称").
				WithDetails(apierr.Detail{Message: "confirmName 必须等于组织名称", Location: "body.confirmName"})
		}
		orgID = org.ID
		if err := q.LockOrgSeats(ctx, org.ID); err != nil {
			return err
		}
		// Revoke org app authorizations (and their source='app' org grants) before deleting members.
		revokedAuth, err := q.RevokeOrgAppAuthorizations(ctx, org.ID)
		if err != nil {
			return err
		}
		appGrantsDeleted, err := q.DeleteOrgCapabilityAppGrants(ctx, sqlcgen.DeleteOrgCapabilityAppGrantsParams{
			OrgID: org.ID, AppKey: "",
		})
		_ = appGrantsDeleted
		if err != nil {
			return err
		}
		// Release orders: members first, then org status -> dissolved in same tx.
		// Set status dissolved directly; owner consistency trigger skips dissolved orgs.
		if _, err := q.SetOrgStatus(ctx, sqlcgen.SetOrgStatusParams{
			OrgID: org.ID, Status: "dissolved", ActorID: &snap.AccountID,
		}); err != nil {
			return err
		}
		// Membership changes invalidate Token API member access for every member.
		for _, memberID := range orgMemberIDsQueries(ctx, q, org.ID) {
			if _, rErr := q.RevokeTokenAPIMemberAccessByAccount(ctx, memberID); rErr != nil {
				return rErr
			}
			if _, tErr := q.DeleteTokenAPIMemberTokensByAccount(ctx, memberID); tErr != nil {
				return tErr
			}
		}
		membersDeleted, err := q.DeleteOrgMembersAll(ctx, org.ID)
		if err != nil {
			return err
		}
		invitesDeleted, err := q.DeleteOrgInvitationsAll(ctx, org.ID)
		if err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.dissolve",
			Summary: audit.Summary("org.dissolve", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{
				"orgId": org.ID, "name": org.Name, "revokedAppAuthorizations": revokedAuth,
				"deletedMembers": membersDeleted, "deletedInvitations": invitesDeleted,
			},
		})
	})
	if err != nil {
		if dissolveFailOrgID != "" {
			a.writeFailedAccountAudit(ctx, snap, meta, "org.dissolve", "解散组织被拒绝：确认组织名不匹配", "org", &dissolveFailOrgID,
				map[string]any{"orgId": dissolveFailOrgID, "reason": dissolveFailReason})
		}
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "dissolve org")
	}
	// Revoke org app grants outside the tx-critical path (capability_grants app_key).
	_ = a.purgeOrgAppCapabilities(ctx, orgID)
	// Organization membership change can invalidate Token API member access.
	if a.tokenAPIHub != nil {
		for _, id := range a.orgMemberAccountIDs(ctx, orgID) {
			a.tokenAPIHub.closeMemberAccount(id, "组织已解散，成员访问已失效")
		}
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

// purgeOrgAppCapabilities removes source='app' org_capability_grants rows for
// an org (dissolve). The app_key list is read from org_capability_grants.
func (a *api) purgeOrgAppCapabilities(ctx context.Context, orgID string) error {
	if orgID == "" {
		return nil
	}
	_, err := a.pool.Exec(ctx, `DELETE FROM org_capability_grants WHERE org_id = $1::text::uuid AND source = 'app'`, orgID)
	return err
}

func (a *api) orgMemberAccountIDs(ctx context.Context, orgID string) []string {
	rows, err := a.pool.Query(ctx, `SELECT account_id::text FROM org_members WHERE org_id = $1::text::uuid`, orgID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			out = append(out, id)
		}
	}
	return out
}

type orgTransferOwnerInput struct {
	ID   string `path:"id"`
	Body struct {
		AccountID string `json:"accountId" doc:"新 owner 账号 id（须为该组织 active 成员）"`
	}
}

func (a *api) myOrgTransferOwner(ctx context.Context, in *orgTransferOwnerInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.Body.AccountID)) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "accountId 不合法")
	}
	meta := requestMetaFrom(ctx)
	var orgID string
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, err := q.GetOrgByID(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		if org.Status != "active" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "当前组织状态不可转让")
		}
		if org.OwnerAccountID != snap.AccountID {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "仅组织 owner 可以转让")
		}
		ownerMember, ownerErr := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: snap.AccountID})
		if errors.Is(ownerErr, pgx.ErrNoRows) || ownerMember.Status != "active" || orgMemberExpired(ownerMember.ExpiresAt, time.Now()) {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "你不是该组织的活跃成员")
		}
		if ownerErr != nil {
			return ownerErr
		}
		targetID := strings.TrimSpace(in.Body.AccountID)
		if targetID == snap.AccountID {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "不能转让给自己")
		}
		targetMember, err := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: targetID})
		if errors.Is(err, pgx.ErrNoRows) || targetMember.Status != "active" || orgMemberExpired(targetMember.ExpiresAt, time.Now()) {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "目标必须是该组织的活跃成员")
		}
		if err != nil {
			return err
		}
		orgID = org.ID
		// Order: update orgs.owner_account_id first (org_members BEFORE trigger
		// requires a role='owner' row to match it), promote new owner, then demote
		// the old owner member. The consistency trigger is deferred to commit.
		if _, err := q.SetOrgOwner(ctx, sqlcgen.SetOrgOwnerParams{OrgID: org.ID, OwnerAccountID: targetID}); err != nil {
			return err
		}
		if _, err := q.AddOrgMember(ctx, sqlcgen.AddOrgMemberParams{OrgID: org.ID, AccountID: targetID, Role: "owner"}); err != nil {
			return err
		}
		if _, err := q.DemoteOrgOwnerMember(ctx, sqlcgen.DemoteOrgOwnerMemberParams{OrgID: org.ID, AccountID: snap.AccountID, Role: "admin"}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.owner.transfer",
			Summary: audit.Summary("org.owner.transfer", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"orgId": org.ID, "fromAccountId": snap.AccountID, "toAccountId": targetID, "oldRole": "admin"},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "transfer org owner")
	}
	_ = orgID
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

func (a *api) myOrgLeave(ctx context.Context, in *orgIDInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	meta := requestMetaFrom(ctx)
	var removed bool
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, err := q.GetOrgByID(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		if org.Status == "dissolved" {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if org.Status != "active" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "组织已停用，当前不可退出")
		}
		if org.OwnerAccountID == snap.AccountID {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "owner 不能直接退出组织").WithAction("请先转让 owner")
		}
		if err := q.LockOrgSeats(ctx, org.ID); err != nil {
			return err
		}
		affected, err := q.RemoveOrgMember(ctx, sqlcgen.RemoveOrgMemberParams{OrgID: org.ID, AccountID: snap.AccountID})
		if err != nil {
			return err
		}
		if affected == 0 {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "你不是该组织成员")
		}
		if revErr := revokeTokenAccessForMemberTx(ctx, q, snap.AccountID); revErr != nil {
			return revErr
		}
		removed = true
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.member.leave",
			Summary: audit.Summary("org.member.leave", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"orgId": org.ID, "accountId": snap.AccountID},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "leave org")
	}
	if removed && a.tokenAPIHub != nil {
		a.tokenAPIHub.closeMemberAccount(snap.AccountID, "已离开组织，成员访问已失效")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

func (a *api) myOrgMembersList(ctx context.Context, in *orgIDInput) (*orgMembersOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	org, _, apiErr := a.loadOrgForMember(ctx, in.ID, snap.AccountID, "owner", "admin")
	if apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListOrgMembers(ctx, org.ID)
	if err != nil {
		return nil, internalError(a.logger, "list org members", err)
	}
	out := &orgMembersOutput{}
	out.Body.Items = make([]orgMemberDTO, 0, len(rows))
	for _, row := range rows {
		joined := row.JoinedAt.Time
		out.Body.Items = append(out.Body.Items, orgMemberDTO{
			AccountID: row.AccountID, Username: &row.Username, DisplayName: row.DisplayName,
			Role: row.Role, Status: row.Status, JoinedAt: &joined,
		})
	}
	return out, nil
}

type orgMemberRoleInput struct {
	ID        string `path:"id"`
	AccountID string `path:"accountId"`
	Body      struct {
		Role string `json:"role" enum:"owner,admin,member"`
	}
}

// orgMemberRemoveInput has no body: DELETE /api/me/orgs/{id}/members/{accountId}.
type orgMemberRemoveInput struct {
	ID        string `path:"id"`
	AccountID string `path:"accountId"`
}

func (a *api) myOrgMemberSetRole(ctx context.Context, in *orgMemberRoleInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	meta := requestMetaFrom(ctx)
	role := strings.TrimSpace(in.Body.Role)
	if role != "owner" && role != "admin" && role != "member" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "role 只能是 owner/admin/member")
	}
	if role == "owner" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "owner 只能通过转让接口变更").
			WithAction("请使用 POST /api/me/orgs/{id}/owner")
	}
	if !isAccountID(strings.TrimSpace(in.AccountID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "成员不存在")
	}
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, err := q.GetOrgByID(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		if org.Status == "dissolved" {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if org.Status != "active" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "组织已停用，当前不可执行该操作")
		}
		caller, err := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: snap.AccountID})
		if errors.Is(err, pgx.ErrNoRows) || caller.Status != "active" || orgMemberExpired(caller.ExpiresAt, time.Now()) || (caller.Role != "owner" && caller.Role != "admin") {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "组织角色权限不足")
		}
		target, err := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: in.AccountID})
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "成员不存在")
		}
		if err != nil {
			return err
		}
		if target.Role == "owner" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "不能变更 owner 角色")
		}
		if caller.Role == "admin" && target.Role == "admin" && role == "member" {
			// admin may not demote another admin (owner-only); conservative.
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "仅 owner 可以调整 admin 角色")
		}
		if _, err := q.UpdateOrgMemberRole(ctx, sqlcgen.UpdateOrgMemberRoleParams{OrgID: org.ID, AccountID: in.AccountID, Role: role}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.member.role",
			Summary: audit.Summary("org.member.role", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"orgId": org.ID, "accountId": in.AccountID, "role": role, "fromRole": target.Role},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "set org member role")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

func (a *api) myOrgMemberRemove(ctx context.Context, in *orgMemberRemoveInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	meta := requestMetaFrom(ctx)
	if !isAccountID(strings.TrimSpace(in.AccountID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "成员不存在")
	}
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, err := q.GetOrgByID(ctx, in.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		if org.Status == "dissolved" {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if org.Status != "active" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "组织已停用，当前不可执行该操作")
		}
		caller, err := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: snap.AccountID})
		if errors.Is(err, pgx.ErrNoRows) || caller.Status != "active" || orgMemberExpired(caller.ExpiresAt, time.Now()) || (caller.Role != "owner" && caller.Role != "admin") {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "组织角色权限不足")
		}
		if in.AccountID == snap.AccountID {
			return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "请使用退出组织接口")
		}
		target, err := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: in.AccountID})
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "成员不存在")
		}
		if err != nil {
			return err
		}
		if target.Role == "owner" {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "不能移除组织 owner")
		}
		if caller.Role == "admin" && target.Role == "admin" {
			return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "仅 owner 可以移除 admin")
		}
		if err := q.LockOrgSeats(ctx, org.ID); err != nil {
			return err
		}
		affected, err := q.RemoveOrgMember(ctx, sqlcgen.RemoveOrgMemberParams{OrgID: org.ID, AccountID: in.AccountID})
		if err != nil {
			return err
		}
		if affected == 0 {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "成员不存在")
		}
		if revErr := revokeTokenAccessForMemberTx(ctx, q, in.AccountID); revErr != nil {
			return revErr
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.member.remove",
			Summary: audit.Summary("org.member.remove", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"orgId": org.ID, "accountId": in.AccountID, "role": target.Role, "revokedTokenAccess": true},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "remove org member")
	}
	if a.tokenAPIHub != nil {
		a.tokenAPIHub.closeMemberAccount(in.AccountID, "已被移出组织，成员访问已失效")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

func (a *api) myOrgInvitationsList(ctx context.Context, in *orgIDInput) (*orgInvitationsOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	org, _, apiErr := a.loadOrgForMember(ctx, in.ID, snap.AccountID, "owner", "admin")
	if apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListOrgInvitations(ctx, org.ID)
	if err != nil {
		return nil, internalError(a.logger, "list org invitations", err)
	}
	out := &orgInvitationsOutput{}
	out.Body.Items = make([]orgInvitationDTO, 0, len(rows))
	for _, row := range rows {
		out.Body.Items = append(out.Body.Items, orgInvitationDTOFromRow(row, time.Now()))
	}
	return out, nil
}

func orgInvitationDTOFromRow(row sqlcgen.ListOrgInvitationsRow, now time.Time) orgInvitationDTO {
	status := row.Status
	if status == "active" {
		if !row.ExpiresAt.Time.After(now) {
			status = "expired"
		} else if row.UsedCount >= row.MaxUses {
			status = "used"
		}
	}
	var target *string
	if row.TargetUsername != nil && *row.TargetUsername != "" {
		target = row.TargetUsername
	} else if row.TargetEmail != nil && *row.TargetEmail != "" {
		target = row.TargetEmail
	}
	exp := row.ExpiresAt.Time
	created := row.CreatedAt.Time
	return orgInvitationDTO{ID: row.ID, Target: target, Role: row.Role, Status: status, ExpiresAt: &exp, CreatedAt: &created}
}

type orgInvitationCreateInput struct {
	ID   string `path:"id"`
	Body struct {
		Target     *string `json:"target,omitempty" doc:"目标 username/email（可空）"`
		Role       string  `json:"role,omitempty" enum:"admin,member" doc:"组织角色（缺省 member；owner 仅转让）"`
		ExpiresAt  *string `json:"expiresAt,omitempty" doc:"过期时间 ISO 8601（缺省 7 天）"`
		TemplateID *string `json:"templateId,omitempty" doc:"可选权限模板 id"`
		MaxUses    *int    `json:"maxUses,omitempty" doc:"最大使用次数（缺省 1，上限 100）"`
	}
}

func (a *api) myOrgInvitationCreate(ctx context.Context, in *orgInvitationCreateInput) (*orgCreateInvitationOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	org, _, apiErr := a.loadOrgForMemberWrite(ctx, in.ID, snap.AccountID, true, "owner", "admin")
	if apiErr != nil {
		return nil, apiErr
	}
	if a.orgInviteLimiter == nil {
		a.orgInviteLimiter = newOIDCRateLimiter(20, 5)
	}
	if allowed, wait := a.orgInviteLimiter.allow("org-invite:" + snap.AccountID); !allowed {
		seconds := int(wait.Seconds())
		if seconds < 1 {
			seconds = 1
		}
		return nil, huma.ErrorWithHeaders(
			apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "创建邀请过于频繁，请稍后再试"),
			http.Header{"Retry-After": {strings.TrimSpace(strconvItoa(seconds))}})
	}
	role := strings.TrimSpace(in.Body.Role)
	if role == "" {
		role = "member"
	}
	if role != "admin" && role != "member" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "role 只能是 admin 或 member")
	}
	maxUses := 1
	if in.Body.MaxUses != nil {
		maxUses = *in.Body.MaxUses
	}
	if maxUses < 1 || maxUses > 100 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "maxUses 须在 1-100 之间")
	}
	expiresAt := time.Now().Add(7 * 24 * time.Hour)
	if in.Body.ExpiresAt != nil && strings.TrimSpace(*in.Body.ExpiresAt) != "" {
		parsed, ok := parseTimestampValue(*in.Body.ExpiresAt)
		if !ok || !parsed.After(time.Now()) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "expiresAt 必须是未来的 ISO 8601 时间")
		}
		expiresAt = parsed
	}
	var templateID *string
	if in.Body.TemplateID != nil && strings.TrimSpace(*in.Body.TemplateID) != "" {
		if !isAccountID(strings.TrimSpace(*in.Body.TemplateID)) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "templateId 不合法")
		}
		tpl, err := a.queries.GetPermissionTemplateByID(ctx, strings.TrimSpace(*in.Body.TemplateID))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "模板不存在")
		}
		if err != nil {
			return nil, internalError(a.logger, "load template", err)
		}
		if tpl.Scope == "internal" {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "internal 模板不能用于组织邀请")
		}
		tid := tpl.ID
		templateID = &tid
	}
	var targetUsername, targetEmail *string
	if in.Body.Target != nil && strings.TrimSpace(*in.Body.Target) != "" {
		t := strings.TrimSpace(*in.Body.Target)
		if strings.Contains(t, "@") {
			t = strings.ToLower(t)
			targetEmail = &t
		} else {
			t = strings.ToLower(t)
			targetUsername = &t
		}
	}
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return nil, internalError(a.logger, "generate org invite code", err)
	}
	code := base64.RawURLEncoding.EncodeToString(buf)
	hashBytes := sha256Bytes([]byte(code))
	codeHash := hexEncode(hashBytes)
	hint := "****" + code[len(code)-4:]
	meta := requestMetaFrom(ctx)
	var row sqlcgen.InsertOrgInvitationRow
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		// guard seats: invite creation allowed even if seats full (pending does not reserve)
		var err error
		row, err = q.InsertOrgInvitation(ctx, sqlcgen.InsertOrgInvitationParams{
			OrgID: org.ID, CodeHash: codeHash, CodeHint: hint,
			TargetUsername: targetUsername, TargetEmail: targetEmail, Role: role,
			TemplateID: templateID, ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
			MaxUses: int32(maxUses), CreatedBy: &snap.AccountID,
		})
		if err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.invitation.create",
			Summary: audit.Summary("org.invitation.create", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org_invitation", TargetID: &row.ID,
			Meta: map[string]any{"orgId": org.ID, "invitationId": row.ID, "role": role, "maxUses": maxUses, "expiresAt": expiresAt.UTC().Format(time.RFC3339), "templateId": ptrOrEmpty(templateID)},
		})
	})
	if err != nil {
		return nil, a.writeAccountFailure(err, "create org invitation")
	}
	created := row.CreatedAt.Time
	exp := row.ExpiresAt.Time
	var target *string
	if targetUsername != nil {
		target = targetUsername
	} else if targetEmail != nil {
		target = targetEmail
	}
	out := &orgCreateInvitationOutput{}
	out.Body.Invitation = orgInvitationDTO{ID: row.ID, Target: target, Role: row.Role, Status: row.Status, ExpiresAt: &exp, CreatedAt: &created}
	out.Body.Code = &code
	return out, nil
}

type orgInvitationRevokeInput struct {
	ID           string `path:"id"`
	InvitationID string `path:"invitationId"`
}

func (a *api) myOrgInvitationRevoke(ctx context.Context, in *orgInvitationRevokeInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !isAccountID(strings.TrimSpace(in.InvitationID)) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "邀请不存在")
	}
	meta := requestMetaFrom(ctx)
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		org, _, roleErr := a.loadOrgForMemberQueriesTx(ctx, q, in.ID, snap.AccountID, true, "owner", "admin")
		if roleErr != nil {
			return roleErr
		}
		row, err := q.RevokeOrgInvitation(ctx, sqlcgen.RevokeOrgInvitationParams{ID: in.InvitationID, OrgID: org.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "邀请不存在或已吊销")
		}
		if err != nil {
			return err
		}
		_ = row
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.invitation.revoke",
			Summary: audit.Summary("org.invitation.revoke", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org_invitation", TargetID: &in.InvitationID,
			Meta: map[string]any{"orgId": org.ID, "invitationId": in.InvitationID},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "revoke org invitation")
	}
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

func (a *api) myOrgAppsList(ctx context.Context, in *orgIDInput) (*orgAppsOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	org, _, apiErr := a.loadOrgForMember(ctx, in.ID, snap.AccountID, "owner", "admin")
	if apiErr != nil {
		return nil, apiErr
	}
	rows, err := a.queries.ListAppAuthorizationsForOrg(ctx, org.ID)
	if err != nil {
		return nil, internalError(a.logger, "list org app grants", err)
	}
	out := &orgAppsOutput{}
	out.Body.Items = make([]orgAppGrantDTO, 0, len(rows))
	for _, row := range rows {
		created := row.CreatedAt.Time
		out.Body.Items = append(out.Body.Items, orgAppGrantDTO{Key: row.AppKey, Name: row.AppName, State: row.AppStatus, GrantedAt: &created})
	}
	return out, nil
}

type orgAppKeyInput struct {
	ID  string `path:"id"`
	Key string `path:"key" doc:"应用 key"`
}

func (a *api) myOrgAppGrant(ctx context.Context, in *orgAppKeyInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	org, _, apiErr := a.loadOrgForMemberWrite(ctx, in.ID, snap.AccountID, true, "owner", "admin")
	if apiErr != nil {
		return nil, apiErr
	}
	app, err := a.queries.GetApplicationByKey(ctx, strings.TrimSpace(in.Key))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load app", err)
	}
	if app.Status == "internal_only" || app.Status == "public_off" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "该应用当前未对组织开放").
			WithHint("internal_only 或停止服务的应用不可授予组织")
	}
	if !isRealmVisible(app.VisibleRealms, "external") {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "该应用不可见外部 realm")
	}
	// Only org admins/owners can grant apps on behalf of their org; ensure the
	// app is open to external (public_on/beta).
	meta := requestMetaFrom(ctx)
	var authorizationID string
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		row, err := q.InsertAppAuthorization(ctx, sqlcgen.InsertAppAuthorizationParams{
			AppID: app.ID, OrgID: &org.ID, Source: "org", TemplateID: nullableString(app.DefaultTemplateID), GrantedBy: &snap.AccountID,
		})
		if err != nil {
			if isUniqueViolation(err) || errors.Is(err, pgx.ErrNoRows) {
				return apierr.New(http.StatusConflict, apierr.CodeConflict, "该主体已开通此应用")
			}
			return err
		}
		authorizationID = row.ID
		// Org-scoped source='app' grants: external-grantable whitelist only, and
		// sensitive pay capabilities stay explicitly admin-granted (an external
		// org owner must not self-obtain pay:secrets / pay:reconcile).
		orgSlugs := make([]string, 0, len(app.AllowedCapabilities))
		for _, slug := range app.AllowedCapabilities {
			def, defErr := q.GetCapabilityDefinition(ctx, slug)
			if defErr != nil {
				continue
			}
			if def.RealmScope == "internal" {
				continue
			}
			if slug == "pay:secrets" || slug == "pay:reconcile" {
				continue
			}
			orgSlugs = append(orgSlugs, slug)
		}
		if len(orgSlugs) > 0 {
			raw, mErr := json.Marshal(orgSlugs)
			if mErr != nil {
				return mErr
			}
			if err := q.UpsertOrgAppGrants(ctx, sqlcgen.UpsertOrgAppGrantsParams{
				OrgID: org.ID, AppKey: app.Key, Slugs: raw, GrantedBy: &snap.AccountID,
			}); err != nil {
				return err
			}
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "app.authorize",
			Summary: audit.Summary("app.authorize", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"appKey": app.Key, "orgId": org.ID, "authorizationId": authorizationID, "source": "org", "slugs": orgSlugs},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "grant org app")
	}
	a.onAppAuthorizationChanged(ctx, app.Key, org.ID)
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

func (a *api) myOrgAppRevoke(ctx context.Context, in *orgAppKeyInput) (*accountsOKOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	org, _, apiErr := a.loadOrgForMemberWrite(ctx, in.ID, snap.AccountID, true, "owner", "admin")
	if apiErr != nil {
		return nil, apiErr
	}
	app, err := a.queries.GetApplicationByKey(ctx, strings.TrimSpace(in.Key))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "应用不存在")
	}
	if err != nil {
		return nil, internalError(a.logger, "load app", err)
	}
	meta := requestMetaFrom(ctx)
	err = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		revoked, err := q.RevokeAppAuthorizationBySubject(ctx, sqlcgen.RevokeAppAuthorizationBySubjectParams{
			AppID: app.ID, OrgID: &org.ID,
		})
		if err != nil {
			return err
		}
		if revoked == 0 {
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "该组织未开通此应用")
		}
		if _, err := q.DeleteOrgCapabilityAppGrants(ctx, sqlcgen.DeleteOrgCapabilityAppGrantsParams{
			OrgID: org.ID, AppKey: app.Key,
		}); err != nil {
			return err
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "app.revoke",
			Summary: audit.Summary("app.revoke", ""), Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"appKey": app.Key, "orgId": org.ID, "source": "org"},
		})
	})
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "revoke org app")
	}
	a.onAppAuthorizationChanged(ctx, app.Key, org.ID)
	return &accountsOKOutput{Body: accountsOKResponse{OK: true}}, nil
}

type orgInvitationAcceptInput struct {
	Body struct {
		Code string `json:"code" minLength:"1" maxLength:"256" doc:"一次性明文邀请码"`
	}
}

type orgInvitationAcceptOutput struct {
	Body struct {
		OK         bool   `json:"ok"`
		OrgID      string `json:"orgId"`
		Role       string `json:"role" enum:"owner,admin,member"`
		Member     string `json:"memberStatus" enum:"active"`
		Idempotent bool   `json:"idempotent,omitempty"`
	}
}

// orgMemberIDsQueries lists member account ids inside the caller transaction.
func orgMemberIDsQueries(ctx context.Context, q *sqlcgen.Queries, orgID string) []string {
	rows, err := q.ListOrgMembers(ctx, orgID)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.AccountID)
	}
	return out
}

// revokeTokenAccessForMemberTx revokes Token API member access rows and deletes
// device tokens for an account that lost org membership.
func revokeTokenAccessForMemberTx(ctx context.Context, q *sqlcgen.Queries, accountID string) error {
	if _, err := q.RevokeTokenAPIMemberAccessByAccount(ctx, accountID); err != nil {
		return err
	}
	_, err := q.DeleteTokenAPIMemberTokensByAccount(ctx, accountID)
	return err
}

// myOrgInvitationAccept redeems a one-time org invitation for the current
// accounts human session (design §6: pending only lives in org_invitations;
// redemption creates/activates the org_members row).
func (a *api) myOrgInvitationAccept(ctx context.Context, in *orgInvitationAcceptInput) (*orgInvitationAcceptOutput, error) {
	snap, apiErr := requireAccountsHuman(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	code := strings.TrimSpace(in.Body.Code)
	if code == "" {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "请提供邀请码").
			WithDetails(apierr.Detail{Message: "code 必填", Location: "body.code"})
	}
	codeHash := hexEncode(sha256Bytes([]byte(code)))
	meta := requestMetaFrom(ctx)
	var (
		orgID      string
		role       string
		idempotent bool
	)
	failAuditTarget, failAuditReason := "", ""
	failAudit := func(_ *sqlcgen.Queries, targetID, reason string) {
		// Recorded here and written after the transaction rolls back, so the
		// failed audit fact is not lost with the business rollback.
		failAuditTarget, failAuditReason = targetID, reason
	}
	err := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		inv, err := q.GetOrgInvitationForUpdateByHash(ctx, codeHash)
		if errors.Is(err, pgx.ErrNoRows) {
			failAudit(q, "", "not_found")
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "邀请码无效或不存在")
		}
		if err != nil {
			return err
		}
		if inv.Status != "active" {
			failAudit(q, inv.ID, "revoked")
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "邀请码已吊销或失效")
		}
		if !inv.ExpiresAt.Time.After(time.Now()) {
			failAudit(q, inv.ID, "expired")
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "邀请码已过期")
		}
		org, err := q.GetOrgByID(ctx, inv.OrgID)
		if errors.Is(err, pgx.ErrNoRows) {
			failAudit(q, inv.ID, "org_not_found")
			return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "组织不存在")
		}
		if err != nil {
			return err
		}
		if org.Status != "active" {
			reason := "org_" + org.Status
			failAudit(q, inv.ID, reason)
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "组织当前不可加入").
				WithHint("组织已停用或已解散")
		}
		// Optional target binding: username or email must match the redeemer.
		if inv.TargetUsername != nil && strings.TrimSpace(*inv.TargetUsername) != "" {
			if !strings.EqualFold(strings.TrimSpace(*inv.TargetUsername), snap.Account.Username) {
				failAudit(q, inv.ID, "target_mismatch")
				return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "邀请码不适用于当前账号")
			}
		}
		if inv.TargetEmail != nil && strings.TrimSpace(*inv.TargetEmail) != "" {
			email := strings.TrimSpace(*inv.TargetEmail)
			current := ""
			if snap.Account.ContactEmail != nil {
				current = strings.TrimSpace(*snap.Account.ContactEmail)
			}
			matched := strings.EqualFold(email, current)
			if !matched && snap.Account.Realm == "internal" {
				var addr string
				if queryErr := a.pool.QueryRow(ctx,
					`SELECT COALESCE(e.address, '') FROM accounts a LEFT JOIN account_emails e ON e.account_id = a.id AND e.status = 'active' AND e.is_primary WHERE a.id = $1::uuid LIMIT 1`,
					snap.AccountID).Scan(&addr); queryErr == nil {
					matched = strings.EqualFold(email, strings.TrimSpace(addr))
				}
			}
			if !matched {
				failAudit(q, inv.ID, "target_mismatch")
				return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "邀请码不适用于当前账号")
			}
		}
		if err := q.LockOrgSeats(ctx, org.ID); err != nil {
			return err
		}
		// Idempotent when the account is already an active unexpired member.
		existing, memberErr := q.GetOrgMember(ctx, sqlcgen.GetOrgMemberParams{OrgID: org.ID, AccountID: snap.AccountID})
		if memberErr != nil && !errors.Is(memberErr, pgx.ErrNoRows) {
			return memberErr
		}
		alreadyActive := memberErr == nil && existing.Status == "active" && !orgMemberExpired(existing.ExpiresAt, time.Now())
		if alreadyActive {
			// Idempotent re-accept: an already-active member stays active without
			// occupying an extra seat or consuming another use.
			orgID, role, idempotent = org.ID, existing.Role, true
			return audit.Insert(ctx, q, audit.Event{
				AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.invitation.redeem",
				Summary: audit.Summary("org.invitation.redeem", ""), Severity: audit.SeverityInfo,
				IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
				Meta: map[string]any{"orgId": org.ID, "invitationId": inv.ID, "role": existing.Role, "idempotent": true},
			})
		}
		if inv.UsedCount >= inv.MaxUses {
			failAudit(q, inv.ID, "used_up")
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "邀请码使用次数已用尽")
		}
		limit := defaultSeatLimit
		if org.SeatLimit != nil && *org.SeatLimit > 0 {
			limit = int(*org.SeatLimit)
		} else {
			limit = subAccountLimit()
		}
		seats, err := q.CountOrgActiveSeats(ctx, org.ID)
		if err != nil {
			return err
		}
		if int(seats) >= limit {
			failAudit(q, inv.ID, "seats_full")
			return apierr.New(http.StatusConflict, apierr.CodeConflict, "该组织的成员席位已满").
				WithHint("当前上限 " + strconvItoa(limit) + "，请联系组织管理员调整席位上限")
		}
		if _, err := q.AddOrgMember(ctx, sqlcgen.AddOrgMemberParams{
			OrgID: org.ID, AccountID: snap.AccountID, Role: inv.Role, InvitedBy: &snap.AccountID,
			ExpiresAt: pgtype.Timestamptz{},
		}); err != nil {
			return err
		}
		// Carry the invitation's template onto the org grants (append semantics:
		// existing manual/template baselines are preserved; missing slugs inserted).
		if strings.TrimSpace(inv.TemplateID) != "" {
			if err := a.applyTemplateToOrgTx(ctx, q, org.ID, inv.TemplateID, templateModeAppend); err != nil {
				return err
			}
		}
		inc, err := q.IncrementOrgInvitationUsedCount(ctx, inv.ID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				failAudit(q, inv.ID, "used_up")
				return apierr.New(http.StatusConflict, apierr.CodeConflict, "邀请码使用次数已用尽")
			}
			return err
		}
		_ = inc
		orgID, role = org.ID, inv.Role
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: "org.invitation.redeem",
			Summary: audit.Summary("org.invitation.redeem", ""), Severity: audit.SeverityInfo,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: "org", TargetID: &org.ID,
			Meta: map[string]any{"orgId": org.ID, "invitationId": inv.ID, "role": inv.Role, "templateId": inv.TemplateID},
		})
	})
	if err != nil {
		if failAuditReason != "" {
			target := failAuditTarget
			var targetPtr *string
			if target != "" {
				targetPtr = &target
			}
			a.writeFailedAccountAudit(ctx, snap, meta, "org.invitation.redeem", "组织邀请核销失败", "org_invitation", targetPtr,
				map[string]any{"reason": failAuditReason, "invitationId": target})
		}
		var ae *apierr.Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, a.writeAccountFailure(err, "accept org invitation")
	}
	out := &orgInvitationAcceptOutput{}
	out.Body.OK = true
	out.Body.OrgID = orgID
	out.Body.Role = role
	out.Body.Member = "active"
	out.Body.Idempotent = idempotent
	return out, nil
}

// writeFailedAccountAudit records a failed management/self-service action in its
// own transaction (callers use it after the business transaction rolled back).
func (a *api) writeFailedAccountAudit(ctx context.Context, snap session.Snapshot, meta requestMeta, eventType, summary, targetKind string, targetID *string, extra map[string]any) {
	merged := map[string]any{"reason": "failed"}
	for k, v := range extra {
		merged[k] = v
	}
	_ = db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: eventType,
			Summary: summary, Severity: audit.SeverityWarning,
			IP: meta.IP, UserAgent: meta.UserAgent, TargetKind: targetKind, TargetID: targetID,
			Result: audit.ResultFailed, Meta: merged,
		})
	})
}

// onAppAuthorizationChanged stops or re-validates external credentials when an
// app is revoked from an org (mirrors admin authorization revocation).
func (a *api) onAppAuthorizationChanged(ctx context.Context, appKey, orgID string) {
	a.enforceAppRevocationForOrg(ctx, appKey, orgID)
}
