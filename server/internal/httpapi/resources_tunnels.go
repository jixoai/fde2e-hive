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
// DTOs (apps/web/src/lib/api.ts: TunnelChannel / TunnelFrpc / TunnelOptions /
// TunnelsPage / CreateTunnelResponse)
// ---------------------------------------------------------------------------

type tunnelFrpcDTO struct {
	ServerAddr    string `json:"serverAddr" doc:"官方 frps 地址"`
	ServerPort    int    `json:"serverPort" doc:"官方 frps 端口"`
	TLS           bool   `json:"tls" doc:"是否启用传输层 TLS"`
	CustomDomain  string `json:"customDomain" doc:"通道完整域名"`
	Subdomain     string `json:"subdomain" doc:"frps subdomain（单 label）"`
	SubdomainHost string `json:"subdomainHost" doc:"frps subdomainHost（站点根域）"`
	ProxyName     string `json:"proxyName" doc:"frps proxy 名（全局唯一）"`
	TargetHost    string `json:"targetHost" doc:"用户本地服务 host"`
	TargetPort    int    `json:"targetPort" doc:"用户本地服务端口"`
}

type tunnelChannelDTO struct {
	ID          string        `json:"id" doc:"通道 id"`
	UserID      string        `json:"userId" doc:"归属账号 id"`
	Username    string        `json:"username" doc:"归属账号用户名"`
	ServiceSlug string        `json:"serviceSlug" doc:"服务名（白名单内）"`
	Subdomain   string        `json:"subdomain" doc:"通道子域"`
	ProxyName   string        `json:"proxyName" doc:"frps proxy 名"`
	Fqdn        string        `json:"fqdn" doc:"通道完整域名"`
	URL         string        `json:"url" doc:"访问地址（https://<fqdn>）"`
	TargetHost  string        `json:"targetHost" doc:"用户本地服务 host"`
	TargetPort  int           `json:"targetPort" doc:"用户本地服务端口"`
	Status      string        `json:"status" enum:"active,revoked,expired" doc:"通道状态（已按到期时间派生）"`
	ExpiresAt   time.Time     `json:"expiresAt" doc:"到期时间"`
	CreatedAt   time.Time     `json:"createdAt" doc:"创建时间"`
	RevokedAt   *time.Time    `json:"revokedAt" doc:"吊销时间（未吊销为 null）"`
	Frpc        tunnelFrpcDTO `json:"frpc" doc:"frpc 连接参数（不含凭据）"`
}

type tunnelsPageResponse struct {
	Total    int64              `json:"total" doc:"符合条件的总条数"`
	Page     int                `json:"page" doc:"当前页码（从 1 开始）"`
	PageSize int                `json:"pageSize" doc:"每页条数（默认 20，上限 100）"`
	Items    []tunnelChannelDTO `json:"items" doc:"当前页通道"`
}

type tunnelsPageOutput struct {
	Body tunnelsPageResponse
}

type tunnelResponse struct {
	Channel tunnelChannelDTO `json:"channel" doc:"通道"`
}

type tunnelOutput struct {
	Body tunnelResponse
}

type createTunnelResponse struct {
	Channel  tunnelChannelDTO `json:"channel" doc:"创建后的通道"`
	Token    string           `json:"token" doc:"一次性通道令牌（只在本次响应出现）"`
	FrpcToml string           `json:"frpcToml" doc:"可直接粘贴的 frpc 配置（含令牌，只显示一次）"`
}

type createTunnelOutput struct {
	Body createTunnelResponse
}

type revokeTunnelResponse struct {
	OK      bool             `json:"ok" doc:"操作成功"`
	Revoked bool             `json:"revoked" doc:"本次是否真的吊销（幂等：已吊销为 false）"`
	Channel tunnelChannelDTO `json:"channel" doc:"吊销后的通道"`
}

type revokeTunnelOutput struct {
	Body revokeTunnelResponse
}

// TunnelOptions mirrors apps/web/src/lib/api.ts TunnelOptions.
type tunnelOptionsDTO struct {
	SiteDomain        string           `json:"siteDomain" doc:"站点根域"`
	ServiceSlugs      []string         `json:"serviceSlugs" doc:"服务名白名单"`
	MaxActiveChannels int              `json:"maxActiveChannels" doc:"每账号最大生效通道数"`
	DailyCreateLimit  int              `json:"dailyCreateLimit" doc:"每账号 24 小时创建上限"`
	ExpiresDays       int              `json:"expiresDays" doc:"默认有效期（天）"`
	Frps              tunnelFrpsOption `json:"frps" doc:"官方 frps 连接信息"`
	DefaultTarget     tunnelTarget     `json:"defaultTarget" doc:"默认目标（本机服务）"`
	Username          string           `json:"username" doc:"当前账号用户名"`
	Example           string           `json:"example" doc:"通道域名预览示例"`
}

type tunnelFrpsOption struct {
	ServerAddr string `json:"serverAddr" doc:"官方 frps 地址"`
	ServerPort int    `json:"serverPort" doc:"官方 frps 端口"`
	TLS        bool   `json:"tls" doc:"是否启用传输层 TLS"`
}

type tunnelTarget struct {
	Host string `json:"host" doc:"默认目标 host"`
	Port int    `json:"port" doc:"默认目标端口"`
}

type tunnelOptionsOutput struct {
	Body tunnelOptionsDTO
}

// ---------------------------------------------------------------------------
// inputs
// ---------------------------------------------------------------------------

type listTunnelsInput struct {
	Page     int    `query:"page" default:"1" doc:"页码（从 1 开始）"`
	PageSize int    `query:"pageSize" default:"20" doc:"每页条数（默认 20，上限 100）"`
	Status   string `query:"status" doc:"状态过滤：active | revoked | expired（省略表示全部）"`
	All      bool   `query:"all" doc:"仅 admin：true 时跨账号查看"`
	UserID   string `query:"userId" doc:"仅 admin：按归属账号过滤"`
}

type createTunnelInput struct {
	Body struct {
		ServiceSlug   string `json:"serviceSlug" doc:"服务名（白名单内）"`
		TargetHost    string `json:"targetHost,omitempty" doc:"用户本地服务 host（省略用默认值）"`
		TargetPort    *int   `json:"targetPort,omitempty" doc:"用户本地服务端口（省略用默认值）"`
		ExpiresInDays *int   `json:"expiresInDays,omitempty" doc:"有效期天数（1–365，省略用默认值）"`
	}
}

type tunnelIDInput struct {
	ID string `path:"id" doc:"通道 id"`
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (r *resourcesAPI) tunnelOptions(ctx context.Context, _ *struct{}) (*tunnelOptionsOutput, error) {
	if err := requireScope(ctx, "tunnels:read"); err != nil {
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
	return &tunnelOptionsOutput{Body: tunnelOptionsDTO{
		SiteDomain:        r.cfg.SiteDomain,
		ServiceSlugs:      append([]string(nil), serviceSlugs...),
		MaxActiveChannels: r.cfg.TunnelMaxActiveChannels,
		DailyCreateLimit:  r.cfg.TunnelDailyCreateLimit,
		ExpiresDays:       r.cfg.TunnelDefaultExpires,
		Frps: tunnelFrpsOption{
			ServerAddr: r.cfg.TunnelFrpsServerAddr,
			ServerPort: r.cfg.TunnelFrpsServerPort,
			TLS:        r.cfg.TunnelFrpsTLS,
		},
		DefaultTarget: tunnelTarget{
			Host: r.cfg.TunnelDefaultTargetHost,
			Port: r.cfg.TunnelDefaultTargetPort,
		},
		Username: username,
		Example:  example,
	}}, nil
}

func (r *resourcesAPI) listTunnels(ctx context.Context, in *listTunnelsInput) (*tunnelsPageOutput, error) {
	if err := requireScope(ctx, "tunnels:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	if _, _, scopeErr := resolveScope(ctx, in.All); scopeErr != nil {
		return nil, scopeErr
	}
	admin := isAdmin(snap)

	requestedUserID := strings.TrimSpace(in.UserID)
	if requestedUserID != "" && !admin {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能查看自己的通道").
			WithHint("userId 过滤仅管理员可用").WithAction("请去掉 userId 参数或联系管理员")
	}
	if requestedUserID != "" && !isValidUUID(requestedUserID) {
		return nil, validationError("userId 非法", "query.userId")
	}

	var filterAccountID *string
	switch {
	case requestedUserID != "":
		filterAccountID = &requestedUserID
	case admin && in.All:
		filterAccountID = nil
	default:
		filterAccountID = &snap.AccountID
	}

	status := strings.TrimSpace(in.Status)
	if status != "" && status != "active" && status != "revoked" && status != "expired" {
		return nil, validationError("参数校验失败：status 非法", "query.status")
	}
	var statusFilter *string
	if status != "" {
		statusFilter = &status
	}

	page, pageSize, _ := normalizePage(in.Page, in.PageSize)
	tx, txErr := r.api.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin tunnels list transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	total, err := qtx.CountTunnels(ctx, sqlcgen.CountTunnelsParams{
		AccountID: filterAccountID,
		Status:    statusFilter,
	})
	if err != nil {
		return nil, internalError(r.api.logger, "count tunnels", err)
	}
	rows, err := qtx.ListTunnels(ctx, sqlcgen.ListTunnelsParams{
		AccountID: filterAccountID,
		Status:    statusFilter,
		Page:      int32(page),
		PageSize:  int32(pageSize),
	})
	if err != nil {
		return nil, internalError(r.api.logger, "list tunnels", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit tunnels list transaction", err)
	}

	items := make([]tunnelChannelDTO, 0, len(rows))
	for _, row := range rows {
		items = append(items, r.tunnelDTO(row.ID, row.AccountID, row.Username, row.Name, row.Subdomain,
			row.TargetHost, int(row.TargetPort), row.EffectiveStatus, row.ExpiresAt, row.CreatedAt, row.RevokedAt))
	}
	return &tunnelsPageOutput{Body: tunnelsPageResponse{
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		Items:    items,
	}}, nil
}

func (r *resourcesAPI) createTunnel(ctx context.Context, in *createTunnelInput) (*createTunnelOutput, error) {
	if err := requireScope(ctx, "tunnels:write"); err != nil {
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

	targetHostRaw := strings.TrimSpace(in.Body.TargetHost)
	if targetHostRaw == "" {
		targetHostRaw = r.cfg.TunnelDefaultTargetHost
	}
	targetHost, ok := validateTunnelTargetHost(targetHostRaw)
	if !ok {
		return nil, validationError("目标主机须为合法主机名或 IP（不含端口/路径）", "body.targetHost")
	}

	targetPort := r.cfg.TunnelDefaultTargetPort
	if in.Body.TargetPort != nil {
		targetPort = *in.Body.TargetPort
	}
	if !validateTunnelTargetPort(targetPort) {
		return nil, validationError("目标端口须为 1–65535 的整数", "body.targetPort")
	}

	expiresDays := r.cfg.TunnelDefaultExpires
	if in.Body.ExpiresInDays != nil {
		expiresDays = *in.Body.ExpiresInDays
	}
	if expiresDays < 1 || expiresDays > 365 {
		return nil, validationError("有效期须为 1–365 天", "body.expiresInDays")
	}

	token, tokenErr := randomToken(32)
	if tokenErr != nil {
		return nil, internalError(r.api.logger, "mint tunnel token", tokenErr)
	}
	subdomain := serviceSlug + "-" + username
	expiresAt := time.Now().Add(time.Duration(expiresDays) * 24 * time.Hour).UTC()

	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin tunnel create transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	// Serialise quota checks per account (the Node worker used the same
	// advisory-lock pattern). TODO(sqlc): LockAccountForTunnelQuota.
	if _, lockErr := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1::text))`, snap.AccountID); lockErr != nil {
		return nil, internalError(r.api.logger, "lock tunnel quota", lockErr)
	}
	// Normalise this account's expired rows before touching the partial unique
	// index: without this, an expired-but-still-'active' row would block the
	// same service forever (the dataplane reaper owns the global sweep).
	// TODO(sqlc): ExpireStaleTunnels
	if _, sweepErr := tx.Exec(ctx, `
		UPDATE tunnels SET status = 'expired'
		WHERE account_id = $1::text::uuid AND status = 'active' AND expires_at <= now()`,
		snap.AccountID); sweepErr != nil {
		return nil, internalError(r.api.logger, "expire stale tunnels", sweepErr)
	}
	usage, usageErr := qtx.GetTunnelQuotaUsage(ctx, snap.AccountID)
	if usageErr != nil {
		return nil, internalError(r.api.logger, "read tunnel quota usage", usageErr)
	}
	if usage.ActiveCount >= int64(r.cfg.TunnelMaxActiveChannels) {
		return nil, conflictError(fmt.Sprintf("生效通道数已达上限（%d/%d）",
			usage.ActiveCount, r.cfg.TunnelMaxActiveChannels)).
			WithHint("quota=active").WithAction("先吊销一条不再使用的通道再创建")
	}
	if usage.CreatedLast24h >= int64(r.cfg.TunnelDailyCreateLimit) {
		return nil, conflictError(fmt.Sprintf("24 小时创建次数已达上限（%d/%d）",
			usage.CreatedLast24h, r.cfg.TunnelDailyCreateLimit)).
			WithHint("quota=daily").WithAction("请等待窗口滚动后再创建")
	}

	created, insertErr := qtx.CreateTunnel(ctx, sqlcgen.CreateTunnelParams{
		AccountID:  snap.AccountID,
		Name:       serviceSlug,
		Subdomain:  subdomain,
		TokenHash:  hashToken(token),
		TargetHost: targetHost,
		TargetPort: int32(targetPort),
		ExpiresAt:  pgtype.Timestamptz{Time: expiresAt, Valid: true},
	})
	if insertErr != nil {
		if constraint, isUnique := uniqueViolation(insertErr); isUnique {
			switch constraint {
			case "tunnels_active_account_name_uq":
				return nil, conflictError("该服务已有生效通道")
			case "tunnels_active_subdomain_uq":
				return nil, conflictError("该子域已被占用")
			default:
				// token_hash collision is a 256-bit event; treat it as an
				// infrastructure failure instead of mislabelling it as a
				// user-facing conflict.
				return nil, internalError(r.api.logger, "create tunnel: unique violation", insertErr)
			}
		}
		return nil, internalError(r.api.logger, "create tunnel", insertErr)
	}

	meta := requestMetaFrom(ctx)
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "tunnel.channel.create",
		TargetKind: "tunnel",
		TargetID:   &created.ID,
		Summary:    audit.Summary("tunnel.channel.create", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"channelId":   created.ID,
			"fqdn":        created.Subdomain + "." + r.cfg.SiteDomain,
			"serviceSlug": created.Name,
			"targetHost":  targetHost,
			"targetPort":  targetPort,
		},
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit tunnel create", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit tunnel create transaction", err)
	}

	channel := r.tunnelDTO(created.ID, created.AccountID, username, created.Name, created.Subdomain,
		created.TargetHost, int(created.TargetPort), created.EffectiveStatus,
		created.ExpiresAt, created.CreatedAt, created.RevokedAt)
	return &createTunnelOutput{Body: createTunnelResponse{
		Channel: channel,
		Token:   token,
		FrpcToml: renderFrpcToml(
			r.cfg.TunnelFrpsServerAddr, r.cfg.TunnelFrpsServerPort, r.cfg.TunnelFrpsTLS,
			created.ID, channel.ProxyName, created.Subdomain, token, created.TargetHost, int(created.TargetPort),
		),
	}}, nil
}

func (r *resourcesAPI) getTunnel(ctx context.Context, in *tunnelIDInput) (*tunnelOutput, error) {
	if err := requireScope(ctx, "tunnels:read"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	id := strings.TrimSpace(in.ID)
	if !isValidUUID(id) {
		return nil, notFoundError("通道不存在")
	}
	row, loadErr := r.api.queries.GetTunnelByID(ctx, id)
	if isNoRows(loadErr) {
		return nil, notFoundError("通道不存在")
	}
	if loadErr != nil {
		return nil, internalError(r.api.logger, "load tunnel", loadErr)
	}
	// Uniform 404 for "not yours" and "not found" (no existence disclosure).
	if row.AccountID != snap.AccountID && !isAdmin(snap) {
		return nil, notFoundError("通道不存在")
	}
	return &tunnelOutput{Body: tunnelResponse{Channel: r.tunnelDTO(
		row.ID, row.AccountID, row.Username, row.Name, row.Subdomain, row.TargetHost,
		int(row.TargetPort), row.EffectiveStatus, row.ExpiresAt, row.CreatedAt, row.RevokedAt,
	)}}, nil
}

func (r *resourcesAPI) revokeTunnel(ctx context.Context, in *tunnelIDInput) (*revokeTunnelOutput, error) {
	if err := requireScope(ctx, "tunnels:write"); err != nil {
		return nil, err
	}
	snap, sessionErr := requireSession(ctx)
	if sessionErr != nil {
		return nil, sessionErr
	}
	id := strings.TrimSpace(in.ID)
	if !isValidUUID(id) {
		return nil, notFoundError("通道不存在")
	}
	existing, loadErr := r.api.queries.GetTunnelByID(ctx, id)
	if isNoRows(loadErr) {
		return nil, notFoundError("通道不存在")
	}
	if loadErr != nil {
		return nil, internalError(r.api.logger, "load tunnel for revoke", loadErr)
	}
	if existing.AccountID != snap.AccountID && !isAdmin(snap) {
		return nil, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "只能吊销自己的通道")
	}

	tx, txErr := r.api.pool.Begin(ctx)
	if txErr != nil {
		return nil, internalError(r.api.logger, "begin tunnel revoke transaction", txErr)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := r.api.queries.WithTx(tx)

	revoked, revokeErr := qtx.RevokeTunnel(ctx, id)
	if isNoRows(revokeErr) {
		// Already revoked (or stored expired): idempotent success, no new audit.
		return &revokeTunnelOutput{Body: revokeTunnelResponse{
			OK:      true,
			Revoked: false,
			Channel: r.tunnelDTO(existing.ID, existing.AccountID, existing.Username, existing.Name,
				existing.Subdomain, existing.TargetHost, int(existing.TargetPort), existing.EffectiveStatus,
				existing.ExpiresAt, existing.CreatedAt, existing.RevokedAt),
		}}, nil
	}
	if revokeErr != nil {
		return nil, internalError(r.api.logger, "revoke tunnel", revokeErr)
	}

	meta := requestMetaFrom(ctx)
	if auditErr := audit.Insert(ctx, qtx, audit.Event{
		AccountID:  &snap.AccountID,
		ActorName:  snap.Account.Username,
		EventType:  "tunnel.channel.revoke",
		TargetKind: "tunnel",
		TargetID:   &id,
		Summary:    audit.Summary("tunnel.channel.revoke", ""),
		Severity:   audit.SeverityInfo,
		IP:         meta.IP,
		UserAgent:  meta.UserAgent,
		Meta: map[string]any{
			"channelId": id,
			"fqdn":      revoked.Subdomain + "." + r.cfg.SiteDomain,
			"ownerId":   revoked.AccountID,
		},
	}); auditErr != nil {
		return nil, internalError(r.api.logger, "audit tunnel revoke", auditErr)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internalError(r.api.logger, "commit tunnel revoke transaction", err)
	}

	return &revokeTunnelOutput{Body: revokeTunnelResponse{
		OK:      true,
		Revoked: true,
		Channel: r.tunnelDTO(revoked.ID, revoked.AccountID, existing.Username, revoked.Name,
			revoked.Subdomain, revoked.TargetHost, int(revoked.TargetPort), revoked.EffectiveStatus,
			revoked.ExpiresAt, revoked.CreatedAt, revoked.RevokedAt),
	}}, nil
}

// tunnelDTO renders one channel row. The Go baseline stores the service slug
// as `tunnels.name`; proxyName/fqdn/url are deterministic derivations.
func (r *resourcesAPI) tunnelDTO(
	id, accountID, username, name, subdomain, targetHost string, targetPort int,
	effectiveStatus string, expiresAt, createdAt, revokedAt pgtype.Timestamptz,
) tunnelChannelDTO {
	fqdn := subdomain + "." + r.cfg.SiteDomain
	proxyName := "tunnel-" + id
	return tunnelChannelDTO{
		ID:          id,
		UserID:      accountID,
		Username:    username,
		ServiceSlug: name,
		Subdomain:   subdomain,
		ProxyName:   proxyName,
		Fqdn:        fqdn,
		URL:         "https://" + fqdn,
		TargetHost:  targetHost,
		TargetPort:  targetPort,
		Status:      effectiveStatus,
		ExpiresAt:   expiresAt.Time,
		CreatedAt:   createdAt.Time,
		RevokedAt:   timePtr(revokedAt),
		Frpc: tunnelFrpcDTO{
			ServerAddr:    r.cfg.TunnelFrpsServerAddr,
			ServerPort:    r.cfg.TunnelFrpsServerPort,
			TLS:           r.cfg.TunnelFrpsTLS,
			CustomDomain:  fqdn,
			Subdomain:     subdomain,
			SubdomainHost: r.cfg.SiteDomain,
			ProxyName:     proxyName,
			TargetHost:    targetHost,
			TargetPort:    targetPort,
		},
	}
}
