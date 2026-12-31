package httpapi

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/humanize"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// AccountDTO is the renderable account snapshot. Human labels sit next to the
// raw enums; `technical` repeats the raw values for the console's technical
// disclosure (design §3 BFF principle 2).
type AccountDTO struct {
	ID                       string     `json:"id" doc:"账号 id（技术标识）"`
	Username                 string     `json:"username" doc:"登录用户名（小写归一）"`
	DisplayName              string     `json:"displayName" doc:"展示名"`
	Realm                    string     `json:"realm" enum:"internal,external" doc:"账号 realm"`
	RealmLabel               string     `json:"realmLabel" doc:"realm 人话"`
	ActorKind                string     `json:"actorKind" enum:"human,agent" doc:"主体类型"`
	ActorKindLabel           string     `json:"actorKindLabel" doc:"主体类型人话"`
	Role                     string     `json:"role" enum:"user,admin" doc:"原始角色标识"`
	RoleLabel                string     `json:"roleLabel" doc:"角色人话"`
	Status                   string     `json:"status" enum:"active,banned" doc:"原始状态标识"`
	StatusLabel              string     `json:"statusLabel" doc:"状态人话"`
	CreatedVia               string     `json:"createdVia" enum:"open,invite,internal" doc:"原始创建来源"`
	CreatedViaLabel          string     `json:"createdViaLabel" doc:"创建来源人话"`
	ContactName              *string    `json:"contactName,omitempty" doc:"联系人姓名（可选）"`
	ContactEmail             *string    `json:"contactEmail,omitempty" doc:"联系邮箱（可选）"`
	ContactPhone             *string    `json:"contactPhone,omitempty" doc:"联系电话（可选）"`
	MustChangePassword       bool       `json:"mustChangePassword" doc:"是否需要先修改初始密码"`
	InitialPasswordExpiresAt *time.Time `json:"initialPasswordExpiresAt,omitempty" doc:"初始密码到期时间（无则为空）"`
	// PasswordUpdatedAt is the password credential's updated_at (null when the
	// account has no password credential); filled only by GET /api/auth/me.
	PasswordUpdatedAt *time.Time `json:"passwordUpdatedAt" nullable:"true" doc:"密码凭证最近更新时间（无密码凭证则 null）"`
	// AvatarURL is the avatar base path ("/api/avatars/{accountId}", no avatar
	// => null) and AvatarUpdatedAt the current avatar timestamp; both are
	// nullable and filled only by GET /api/auth/me.
	AvatarURL       *string    `json:"avatarUrl" nullable:"true" doc:"头像基础路径（/api/avatars/{accountId}，无头像则 null；仅 /api/auth/me 填充）"`
	AvatarUpdatedAt *time.Time `json:"avatarUpdatedAt" nullable:"true" doc:"头像更新时间（无头像则 null；仅 /api/auth/me 填充）"`
	CreatedAt       time.Time  `json:"createdAt" doc:"账号创建时间"`
	// OrgCount is the caller's active membership count in non-dissolved orgs
	// (accounts sidebar 我的组织 visibility).
	OrgCount int `json:"orgCount" doc:"本人所属非 dissolved 组织数量（无则 0，仅 /api/auth/me 填充）"`
	// OrgRequestCount is the caller's non-withdrawn org_creation_requests count
	// (accounts sidebar shows 我的组织 when the user has an org or a request).
	OrgRequestCount int `json:"orgRequestCount" doc:"本人非 withdrawn 的组织创建申请数量（无则 0，仅 /api/auth/me 填充）"`
	// WorkMailbox is the caller's active work mailbox address for internal
	// accounts (null/absent otherwise; accounts UI hides the whole card).
	WorkMailbox *string `json:"workMailbox" doc:"本人 internal 活跃工作邮箱地址（无则 null）"`
	// Console compatibility projections: the shipped web reads `email` and
	// `banned` directly. Hive accounts have no email column, so this is an
	// empty string instead of a missing key.
	Email     string           `json:"email" doc:"邮箱（Hive 账号无邮箱时为空串）"`
	Banned    bool             `json:"banned" doc:"是否封禁（status 的布尔投影）"`
	Technical AccountTechnical `json:"technical" doc:"原始值（技术详情）"`
}

// AccountTechnical holds the raw enums exactly as stored.
type AccountTechnical struct {
	Realm              string `json:"realm" enum:"internal,external"`
	ActorKind          string `json:"actorKind" enum:"human,agent"`
	Role               string `json:"role" enum:"user,admin"`
	Status             string `json:"status" enum:"active,banned"`
	CreatedVia         string `json:"createdVia" enum:"open,invite,internal"`
	MustChangePassword bool   `json:"mustChangePassword"`
}

func accountDTO(a session.Account) AccountDTO {
	return AccountDTO{
		ID:                       a.ID,
		Username:                 a.Username,
		DisplayName:              a.DisplayName,
		Realm:                    a.Realm,
		RealmLabel:               humanize.RealmLabel(a.Realm),
		ActorKind:                a.ActorKind,
		ActorKindLabel:           humanize.ActorKindLabel(a.ActorKind),
		Role:                     a.Role,
		RoleLabel:                humanize.RoleLabel(a.Role),
		Status:                   a.Status,
		StatusLabel:              humanize.AccountStatusLabel(a.Status),
		CreatedVia:               a.CreatedVia,
		CreatedViaLabel:          humanize.CreatedViaLabel(a.CreatedVia),
		ContactName:              a.ContactName,
		ContactEmail:             a.ContactEmail,
		ContactPhone:             a.ContactPhone,
		MustChangePassword:       a.MustChangePassword,
		InitialPasswordExpiresAt: a.InitialPasswordExpiresAt,
		CreatedAt:                a.CreatedAt,
		Banned:                   a.Status == "banned",
		Technical: AccountTechnical{
			Realm:              a.Realm,
			ActorKind:          a.ActorKind,
			Role:               a.Role,
			Status:             a.Status,
			CreatedVia:         a.CreatedVia,
			MustChangePassword: a.MustChangePassword,
		},
	}
}

// accountFromGetRow converts the plain account lookup into a session snapshot.
func accountFromGetRow(row sqlcgen.GetAccountByIDRow) session.Account {
	return session.Account{
		ID:                       row.ID,
		Username:                 row.Username,
		DisplayName:              row.DisplayName,
		Realm:                    row.Realm,
		ActorKind:                row.ActorKind,
		ContactName:              row.ContactName,
		ContactEmail:             row.ContactEmail,
		ContactPhone:             row.ContactPhone,
		Role:                     row.Role,
		Status:                   row.Status,
		MustChangePassword:       row.MustChangePassword,
		InitialPasswordExpiresAt: timePtr(row.InitialPasswordExpiresAt),
		CreatedVia:               row.CreatedVia,
		CreatedAt:                row.CreatedAt.Time,
	}
}

// accountFromIdentifierRow converts the username/email resolver join into a
// session snapshot.
func accountFromIdentifierRow(row sqlcgen.GetAccountByIdentifierRow) session.Account {
	return session.Account{
		ID:                       row.ID,
		Username:                 row.Username,
		DisplayName:              row.DisplayName,
		Realm:                    row.Realm,
		ActorKind:                row.ActorKind,
		Role:                     row.Role,
		Status:                   row.Status,
		MustChangePassword:       row.MustChangePassword,
		InitialPasswordExpiresAt: timePtr(row.InitialPasswordExpiresAt),
		CreatedVia:               row.CreatedVia,
		CreatedAt:                row.CreatedAt.Time,
	}
}

// accountFromLoginRow converts the credentials join into a session snapshot.
func accountFromLoginRow(row sqlcgen.GetAccountByUsernameRow) session.Account {
	return session.Account{
		ID:                       row.ID,
		Username:                 row.Username,
		DisplayName:              row.DisplayName,
		Realm:                    row.Realm,
		ActorKind:                row.ActorKind,
		Role:                     row.Role,
		Status:                   row.Status,
		MustChangePassword:       row.MustChangePassword,
		InitialPasswordExpiresAt: timePtr(row.InitialPasswordExpiresAt),
		CreatedVia:               row.CreatedVia,
		CreatedAt:                row.CreatedAt.Time,
	}
}

// CapabilitySourceAdmin marks capabilities an admin holds by role rather than
// by a stored grant. /api/auth/me publishes the whole catalog for admins with
// this source so the console's CapabilityGate/can(x) matches the backend's
// admin bypass; no capability_grants rows are written for it.
const CapabilitySourceAdmin = "admin"

// CapabilityDTO is one effective capability (can(x) source of truth).
type CapabilityDTO struct {
	// Console compatibility projection: `capability` mirrors slug.
	Capability       string `json:"capability" doc:"能力标识（与 slug 同值，兼容旧控制台）"`
	InheritedFromOrg bool   `json:"inheritedFromOrg" doc:"是否继承自所属组织（与 inherited 同值）"`

	Slug        string     `json:"slug" doc:"能力标识（can(x) 使用）"`
	Name        string     `json:"name" doc:"能力中文名"`
	Description string     `json:"description" doc:"能力说明"`
	Group       string     `json:"group" doc:"能力分组"`
	Source      string     `json:"source" enum:"manual,invite,plan,template,app,admin,group,pay_assignment" doc:"授予来源原始值；admin＝管理员直通；group＝历史分组成员派生（已废弃，仅存量数据可能保留）；pay_assignment＝交易应用分配派生"`
	SourceLabel string     `json:"sourceLabel" doc:"授予来源人话"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty" doc:"授权到期时间（无则表示永久）"`
	Inherited   bool       `json:"inherited" doc:"true＝继承自所属组织"`
	// DomainScopes lists the effective DNS subtree roots for a restricted
	// domains:* capability; omitted when the capability is unrestricted.
	DomainScopes []string            `json:"domainScopes,omitempty" doc:"域名范围授权（仅受限 domains:* 能力出现）"`
	Technical    CapabilityTechnical `json:"technical" doc:"原始值（技术详情）"`
}

// CapabilityTechnical repeats the raw capability fields.
type CapabilityTechnical struct {
	Slug         string   `json:"slug"`
	Group        string   `json:"group"`
	Source       string   `json:"source" enum:"manual,invite,plan,template,app,admin,group,pay_assignment"`
	Inherited    bool     `json:"inherited"`
	DomainScopes []string `json:"domainScopes,omitempty"`
}

func capabilityDTOs(rows []sqlcgen.ListEffectiveCapabilitiesRow) []CapabilityDTO {
	out := make([]CapabilityDTO, 0, len(rows))
	for _, row := range rows {
		expires := timePtr(row.ExpiresAt)
		out = append(out, CapabilityDTO{
			Capability:       row.Slug,
			InheritedFromOrg: row.Inherited,
			Slug:             row.Slug,
			Name:             row.Name,
			Description:      row.Description,
			Group:            row.GroupKey,
			Source:           row.Source,
			SourceLabel:      humanize.CapabilitySourceLabel(row.Source),
			ExpiresAt:        expires,
			Inherited:        row.Inherited,
			Technical: CapabilityTechnical{
				Slug:      row.Slug,
				Group:     row.GroupKey,
				Source:    row.Source,
				Inherited: row.Inherited,
			},
		})
	}
	return out
}

// adminCapabilityDTOs renders the full catalog as an admin's effective set.
// Admins bypass per-slug checks in the backend, so /me mirrors that authority
// without writing capability_grants rows.
func adminCapabilityDTOs(rows []sqlcgen.ListCapabilityDefinitionsRow) []CapabilityDTO {
	out := make([]CapabilityDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, CapabilityDTO{
			Capability:  row.Slug,
			Slug:        row.Slug,
			Name:        row.Name,
			Description: row.Description,
			Group:       row.GroupKey,
			Source:      CapabilitySourceAdmin,
			SourceLabel: humanize.CapabilitySourceLabel(CapabilitySourceAdmin),
			Technical: CapabilityTechnical{
				Slug:   row.Slug,
				Group:  row.GroupKey,
				Source: CapabilitySourceAdmin,
			},
		})
	}
	return out
}

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

func nullableString(s string) *string {
	if s == "" {
		return nil
	}
	v := s
	return &v
}
