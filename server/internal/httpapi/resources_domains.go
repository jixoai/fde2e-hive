package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// ---------------------------------------------------------------------------
// DTOs (apps/web/src/lib/api.ts: Domain / DomainOptions / DomainsPage)
// ---------------------------------------------------------------------------

type domainDTO struct {
	ID            string     `json:"id" doc:"域名 id"`
	UserID        string     `json:"userId" doc:"归属账号 id"`
	Username      *string    `json:"username" doc:"归属账号用户名（无则为 null）"`
	ServiceSlug   string     `json:"serviceSlug" doc:"服务名（白名单内）"`
	Fqdn          string     `json:"fqdn" doc:"完整域名"`
	URL           string     `json:"url" doc:"访问地址（https://<fqdn>）"`
	TargetKind    string     `json:"targetKind" enum:"channel,upstream" doc:"目标类型"`
	Target        string     `json:"target" doc:"目标地址（channel 由同名通道派生）"`
	Status        string     `json:"status" enum:"active,released" doc:"域名状态"`
	CreatedAt     time.Time  `json:"createdAt" doc:"创建时间"`
	ReleasedAt    *time.Time `json:"releasedAt" doc:"释放时间（active 为 null）"`
	CooldownUntil *time.Time `json:"cooldownUntil" doc:"冷却截止（无冷却为 null）"`
}

type domainsPageResponse struct {
	Total    int64       `json:"total" doc:"符合条件的总条数"`
	Page     int         `json:"page" doc:"当前页码（从 1 开始）"`
	PageSize int         `json:"pageSize" doc:"每页条数（默认 20，上限 100）"`
	Items    []domainDTO `json:"items" doc:"当前页域名"`
}

type domainsPageOutput struct {
	Body domainsPageResponse
}

type domainResponse struct {
	Domain domainDTO `json:"domain" doc:"域名"`
}

type domainOutput struct {
	Body domainResponse
}

type releaseDomainResponse struct {
	OK     bool      `json:"ok" doc:"是否释放成功"`
	Domain domainDTO `json:"domain" doc:"释放后的域名"`
}

type releaseDomainOutput struct {
	Body releaseDomainResponse
}

// DomainOptions mirrors apps/web/src/lib/api.ts DomainOptions.
type domainOptionsDTO struct {
	SiteDomain      string   `json:"siteDomain" doc:"站点根域"`
	ServiceSlugs    []string `json:"serviceSlugs" doc:"服务名白名单"`
	TargetKinds     []string `json:"targetKinds" enum:"channel,upstream" doc:"可选目标类型"`
	CooldownDays    int      `json:"cooldownDays" doc:"释放后的冷却天数"`
	MaxTargetLength int      `json:"maxTargetLength" doc:"目标地址最大长度"`
	Username        string   `json:"username" doc:"当前账号用户名"`
	Example         string   `json:"example" doc:"fqdn 预览示例"`
}

type domainOptionsOutput struct {
	Body domainOptionsDTO
}

// ---------------------------------------------------------------------------
// inputs
// ---------------------------------------------------------------------------

type listDomainsInput struct {
	Page     int    `query:"page" default:"1" doc:"页码（从 1 开始）"`
	PageSize int    `query:"pageSize" default:"20" doc:"每页条数（默认 20，上限 100）"`
	Status   string `query:"status" doc:"状态过滤：active | released（省略表示全部）"`
	All      bool   `query:"all" doc:"仅 admin：true 时跨账号查看"`
	UserID   string `query:"userId" doc:"仅 admin：按归属账号过滤"`
}

type applyDomainInput struct {
	Body struct {
		ServiceSlug string `json:"serviceSlug,omitempty" doc:"服务名（白名单内）"`
		TargetKind  string `json:"targetKind,omitempty" doc:"channel 或 upstream"`
		Target      string `json:"target,omitempty" doc:"upstream 必填 http(s) 地址；channel 可省略（由同名通道派生）"`
	}
}

type releaseDomainInput struct {
	ID string `path:"id" doc:"域名 id"`
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (r *resourcesAPI) domainOptions(ctx context.Context, _ *struct{}) (*domainOptionsOutput, error) {
	if err := requireScope(ctx, "domains:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	username := strings.TrimSpace(snap.Account.Username)
	example := fmt.Sprintf("app-<username>.%s", r.cfg.SiteDomain)
	if username != "" {
		example = fmt.Sprintf("app-%s.%s", username, r.cfg.SiteDomain)
	}
	return &domainOptionsOutput{Body: domainOptionsDTO{
		SiteDomain:      r.cfg.SiteDomain,
		ServiceSlugs:    append([]string(nil), serviceSlugs...),
		TargetKinds:     append([]string(nil), targetKinds...),
		CooldownDays:    r.cfg.DomainCooldownDays,
		MaxTargetLength: r.cfg.MaxTargetLength,
		Username:        username,
		Example:         example,
	}}, nil
}

func (r *resourcesAPI) listDomains(ctx context.Context, in *listDomainsInput) (*domainsPageOutput, error) {
	if err := requireScope(ctx, "domains:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	all := in.All
	if _, _, scopeErr := resolveScope(ctx, all); scopeErr != nil {
		return nil, scopeErr
	}
	admin := isAdmin(snap)

	requestedUserID := strings.TrimSpace(in.UserID)
	if requestedUserID != "" && !admin {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能查看自己的域名").
			WithHint("userId 过滤仅管理员可用").WithAction("请去掉 userId 参数或联系管理员")
	}
	if requestedUserID != "" && !isValidUUID(requestedUserID) {
		return nil, validationError("userId 非法", "query.userId")
	}

	var filterAccountID *string
	switch {
	case requestedUserID != "":
		filterAccountID = &requestedUserID
	case admin && all:
		filterAccountID = nil
	default:
		filterAccountID = &snap.AccountID
	}

	status := strings.TrimSpace(in.Status)
	if status != "" && status != "active" && status != "released" {
		return nil, validationError("参数校验失败：status 非法", "query.status")
	}
	var statusFilter *string
	if status != "" {
		statusFilter = &status
	}

	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	tx, txErr := r.api.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin domains list transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	total, err := qtx.CountDomains(ctx, sqlcgen.CountDomainsParams{
		AccountID: filterAccountID,
		Status:    statusFilter,
	})
	if err != nil {
		return nil, internalError(r.api.logger, "count domains", err)
	}
	rows, err := qtx.ListDomains(ctx, sqlcgen.ListDomainsParams{
		AccountID: filterAccountID,
		Status:    statusFilter,
		Page:      int32(page),
		PageSize:  int32(pageSize),
	})
	if err != nil {
		return nil, internalError(r.api.logger, "list domains", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit domains list transaction", err)
	}

	items := make([]domainDTO, 0, len(rows))
	for _, row := range rows {
		items = append(items, r.domainDTO(row.ID, row.AccountID, row.Username, row.ServiceSlug, row.Fqdn,
			row.TargetKind, row.Target, row.Status, row.CreatedAt, row.ReleasedAt, row.CooldownUntil))
	}
	return &domainsPageOutput{Body: domainsPageResponse{
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		Items:    items,
	}}, nil
}

func (r *resourcesAPI) applyDomain(ctx context.Context, in *applyDomainInput) (*domainOutput, error) {
	if err := requireScope(ctx, "domains:write"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	username := strings.TrimSpace(snap.Account.Username)
	if !usernamePattern.MatchString(username) {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "当前账号没有可用的用户名")
	}

	serviceSlug, ok := normalizeServiceSlug(in.Body.ServiceSlug)
	if !ok {
		return nil, validationError("服务名不在白名单内", "body.serviceSlug")
	}
	targetKind := strings.TrimSpace(in.Body.TargetKind)
	if targetKind != "channel" && targetKind != "upstream" {
		return nil, validationError("目标类型不合法", "body.targetKind")
	}

	label := serviceSlug + "-" + username
	if len(label) > siteHostMaxLabelLength {
		return nil, validationError("域名过长", "body.serviceSlug")
	}
	if reservedHostLabels[label] {
		return nil, validationError("该域名被系统保留，请更换服务名", "body.serviceSlug")
	}
	fqdn := label + "." + r.cfg.SiteDomain
	if len(fqdn) > siteHostMaxLabelLength+1+len(r.cfg.SiteDomain) {
		return nil, validationError("域名过长", "body.serviceSlug")
	}

	rawTarget := strings.TrimSpace(in.Body.Target)
	var storedTarget *string
	if targetKind == "upstream" {
		target, valid := validateTargetURL(rawTarget, r.cfg.MaxTargetLength)
		if !valid {
			return nil, validationError("目标地址须为合法的 http(s) URL", "body.target")
		}
		storedTarget = &target
	} else {
		// channel domains forward to the same-name tunnel; the target is
		// derived from that channel and therefore not stored (0002 migration).
		// A frontend-supplied target is still validated when present so a
		// malformed input is rejected instead of silently ignored.
		if rawTarget != "" {
			if _, valid := validateTargetURL(rawTarget, r.cfg.MaxTargetLength); !valid {
				return nil, validationError("目标地址须为合法的 http(s) URL", "body.target")
			}
		}
		// TODO(sqlc): GetActiveTunnelBySubdomain
		var tunnelExists bool
		if err := r.api.pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM tunnels
				WHERE account_id = $1::text::uuid
				  AND subdomain = $2
				  AND status = 'active'
				  AND expires_at > now()
			)`, snap.AccountID, label).Scan(&tunnelExists); err != nil {
			return nil, internalError(r.api.logger, "check same-name tunnel", err)
		}
		if !tunnelExists {
			return nil, conflictError("请先创建同名通道，channel 域名的目标由该通道派生").
				WithHint("通道名与服务名一致：" + serviceSlug).WithAction("先到「内网穿透」创建同名通道")
		}
	}

	// Friendly pre-checks; the partial unique indexes remain authoritative.
	if _, err := r.api.queries.GetActiveDomainByFQDN(ctx, fqdn); err == nil {
		return nil, conflictError("该域名已被注册")
	} else if !isNoRows(err) {
		return nil, internalError(r.api.logger, "pre-check active domain", err)
	}
	cooldown, err := r.api.queries.GetDomainCooldown(ctx, fqdn)
	switch {
	case err == nil:
		if cooldown.CooldownUntil.Valid && cooldown.CooldownUntil.Time.After(time.Now()) {
			availableAt := cooldown.CooldownUntil.Time.UTC().Format(time.RFC3339)
			return nil, conflictError(fmt.Sprintf("该域名处于冷却期，%s 后可重新申请", availableAt)).
				WithHint("释放后需等待冷却期结束").WithAction("请稍后再试或更换服务名")
		}
	case !isNoRows(err):
		return nil, internalError(r.api.logger, "pre-check domain cooldown", err)
	}

	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin domain apply transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	created, insertErr := qtx.CreateDomain(ctx, sqlcgen.CreateDomainParams{
		AccountID:   snap.AccountID,
		TargetKind:  targetKind,
		ServiceSlug: serviceSlug,
		Fqdn:        fqdn,
		Target:      storedTarget,
	})
	if insertErr != nil {
		if constraint, ok := uniqueViolation(insertErr); ok {
			if constraint == "domains_active_service_uq" {
				return nil, conflictError("该服务已有一个生效域名")
			}
			return nil, conflictError("该域名已被注册")
		}
		return nil, internalError(r.api.logger, "create domain", insertErr)
	}

	meta := requestMetaFrom(ctx)
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "domain.apply",
		TargetKind: "domain",
		TargetID:   &created.ID,
		Summary:    audit.Summary("domain.apply", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"domainId":    created.ID,
			"fqdn":        created.Fqdn,
			"serviceSlug": created.ServiceSlug,
			"targetKind":  created.TargetKind,
		},
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit domain apply", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit domain apply transaction", err)
	}

	return &domainOutput{Body: domainResponse{Domain: r.domainDTO(
		created.ID, created.AccountID, username, created.ServiceSlug, created.Fqdn,
		created.TargetKind, created.Target, created.Status, created.CreatedAt,
		created.ReleasedAt, created.CooldownUntil,
	)}}, nil
}

func (r *resourcesAPI) releaseDomain(ctx context.Context, in *releaseDomainInput) (*releaseDomainOutput, error) {
	if err := requireScope(ctx, "domains:write"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	id := strings.TrimSpace(in.ID)
	if !isValidUUID(id) {
		return nil, notFoundError("域名不存在")
	}

	domain, loadErr := r.api.queries.GetDomainByID(ctx, id)
	if isNoRows(loadErr) {
		return nil, notFoundError("域名不存在")
	}
	if loadErr != nil {
		return nil, internalError(r.api.logger, "load domain for release", loadErr)
	}
	if domain.AccountID != snap.AccountID && !isAdmin(snap) {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能释放自己的域名")
	}
	if domain.Status == "released" {
		return nil, conflictError("域名已释放")
	}

	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin domain release transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	releasedBy := snap.AccountID
	released, releaseErr := qtx.ReleaseDomain(ctx, sqlcgen.ReleaseDomainParams{
		ReleasedBy:   &releasedBy,
		CooldownDays: int32(r.cfg.DomainCooldownDays),
		DomainID:     id,
	})
	if isNoRows(releaseErr) {
		return nil, conflictError("域名已释放")
	}
	if releaseErr != nil {
		return nil, internalError(r.api.logger, "release domain", releaseErr)
	}

	meta := requestMetaFrom(ctx)
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "domain.release",
		TargetKind: "domain",
		TargetID:   &id,
		Summary:    audit.Summary("domain.release", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"domainId": id,
			"fqdn":     released.Fqdn,
			"ownerId":  released.AccountID,
		},
	}); auditErr != nil {
		// Nothing was committed: the row is still active. When the site-worker
		// sync lands, this is also where the gateway route would be restored.
		return nil, internalError(r.api.logger, "audit domain release", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit domain release transaction", err)
	}

	return &releaseDomainOutput{Body: releaseDomainResponse{
		OK: true,
		Domain: r.domainDTO(
			released.ID, released.AccountID, domain.Username, released.ServiceSlug, released.Fqdn,
			released.TargetKind, released.Target, released.Status, released.CreatedAt,
			released.ReleasedAt, released.CooldownUntil,
		),
	}}, nil
}

// domainDTO renders one domain row. For channel domains the target is derived
// from the same-name channel URL because 0002 keeps it out of the table.
func (r *resourcesAPI) domainDTO(
	id, accountID, username, serviceSlug, fqdn, targetKind string,
	target *string, status string, createdAt pgtype.Timestamptz,
	releasedAt, cooldownUntil pgtype.Timestamptz,
) domainDTO {
	effectiveTarget := ""
	if target != nil {
		effectiveTarget = *target
	} else {
		effectiveTarget = "https://" + serviceSlug + "-" + username + "." + r.cfg.SiteDomain
	}
	var usernamePtr *string
	if username != "" {
		value := username
		usernamePtr = &value
	}
	return domainDTO{
		ID:            id,
		UserID:        accountID,
		Username:      usernamePtr,
		ServiceSlug:   serviceSlug,
		Fqdn:          fqdn,
		URL:           "https://" + fqdn,
		TargetKind:    targetKind,
		Target:        effectiveTarget,
		Status:        status,
		CreatedAt:     createdAt.Time,
		ReleasedAt:    timePtr(releasedAt),
		CooldownUntil: activeCooldown(status, cooldownUntil, time.Now()),
	}
}

// activeCooldown exposes the stored deadline only while it is still in the
// future (the contract returns null once the cooldown has elapsed).
func activeCooldown(status string, until pgtype.Timestamptz, now time.Time) *time.Time {
	if status != "released" || !until.Valid || !until.Time.After(now) {
		return nil
	}
	value := until.Time.UTC()
	return &value
}
