package cmd

// Slice 1 intentionally ships only the read-only resource commands. The
// remaining command tree is generated from server/api/openapi.json in the
// next slice (change hive-cli-go G1/G2); keep this list as the checked-in
// backlog so nothing silently disappears.
//
// NOTE: domains/tunnels entries below will be replaced by the unified
// /api/endpoints surface (change hive-endpoint-unify); regenerate the backlog
// from server/api/openapi.json after that change lands.
//
// Planned hand-written/generated commands and their operations:
//
//	accounts get              GET    /api/admin/accounts (no by-id route yet)
//	accounts create           POST   /api/admin/accounts
//	accounts ban              POST   /api/admin/accounts/{id}/ban
//	accounts unban            POST   /api/admin/accounts/{id}/unban
//	accounts reset-password   POST   /api/admin/accounts/{id}/reset-initial-password
//	subaccounts list          GET    /api/accounts/sub
//	subaccounts create        POST   /api/accounts/sub
//	invites list              GET    /api/admin/invites
//	invites create            POST   /api/admin/invites
//	invites revoke            POST   /api/admin/invites/{id}/revoke
//	capabilities catalog      GET    /api/capabilities/catalog
//	capabilities list         GET    /api/admin/accounts/{id}/capabilities
//	capabilities grant        POST   /api/admin/accounts/{id}/capabilities
//	capabilities put          PUT    /api/admin/accounts/{id}/capabilities
//	capabilities revoke       DELETE /api/admin/accounts/{id}/capabilities/{capability}
//	tokens create             POST   /api/tokens
//	tokens revoke             DELETE /api/tokens/{id}
//	settings set              PUT    /api/admin/settings/auth
//	overview get              GET    /api/overview
//	domains list              GET    /api/domains
//	domains apply             POST   /api/domains
//	domains options           GET    /api/domains/options
//	domains release           POST   /api/domains/{id}/release
//	tunnels list              GET    /api/tunnels
//	tunnels get               GET    /api/tunnels/{id}
//	tunnels create            POST   /api/tunnels
//	tunnels delete            DELETE /api/tunnels/{id}
//	tunnels options           GET    /api/tunnels/options
//	webrtc ice                GET    /api/webrtc/ice
//	webrtc usage              GET    /api/webrtc/usage
//
// Endpoints (接入点) and apps (Bugsink/Skills) land after their API changes
// (hive-endpoint-unify) and BFFs are merged.
//
// Dangerous commands must use the confirmation gate (`--yes`, non-TTY refusal)
// before they are added here (design §4).
