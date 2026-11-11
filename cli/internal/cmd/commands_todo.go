package cmd

// Command coverage backlog. Implemented in this slice:
//
//	endpoints list|get|create|update|revoke|release|rotate-token|bandwidth|options
//	accounts  list|set-status|capabilities|grant|revoke-capability|set-capabilities
//	invites   list|create|revoke
//	tokens    list|create|revoke
//	settings  get|set
//	audit     list
//	auth      login|logout|whoami
//
// Still planned (blocked on OpenAPI routes or later slices; do not invent
// endpoints client-side):
//
//	accounts create           POST   /api/admin/accounts (内部开号；一次性初始密码)
//	accounts reset-password   POST   /api/admin/accounts/{id}/reset-initial-password
//	subaccounts list          GET    /api/accounts/sub
//	subaccounts create        POST   /api/accounts/sub
//	capabilities catalog      GET    /api/capabilities/catalog
//	overview get              GET    /api/overview
//	webrtc ice                GET    /api/webrtc/ice
//	webrtc usage              GET    /api/webrtc/usage
//	auth token (PAT 转发)     —      见 design §1
//	apps bugsink|skills       —      BFF 落地后补
//
// Known API gaps recorded by the endpoints/admin slice:
//
//   - No batch invite creation (InvitesCreateInputBody has no count/ttl);
//     `invites create --count` loops over the single-create operation.
//   - No generic account status endpoint; `accounts set-status` maps
//     active→POST unban / suspended→POST ban.
//   - No account detail route (`GET /api/admin/accounts/{id}`); use
//     `accounts list --search` or `accounts capabilities <id>`.
//
// Dangerous commands must use the confirmation gate (`--yes`, non-TTY refusal,
// TTY prompt) before they are added here (design §4).
