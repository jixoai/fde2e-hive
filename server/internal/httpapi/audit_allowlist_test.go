package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// URL-token logout fact: tokenLogin boolean must stay readable (non-secret)
// while token material stays dropped.
func TestAuditReadAllowlistTokenLoginKey(t *testing.T) {
	if !auditMetaReadAllowlist["tokenLogin"] {
		t.Fatal("audit read allowlist missing tokenLogin key")
	}
	meta := sanitizeAuditMeta(json.RawMessage(`{"tokenLogin":true,"tokenId":"tok-1","username":"agt","token":"leak","tokenHash":"leak"}`))
	if meta["tokenLogin"] != true {
		t.Errorf("sanitizeAuditMeta dropped tokenLogin: %v", meta)
	}
	for _, key := range []string{"token", "tokenHash"} {
		if _, ok := meta[key]; ok {
			t.Errorf("sanitizeAuditMeta leaked credential key %q: %v", key, meta)
		}
	}
}

// A-axis P1-8 regression: the read-side audit allowlist keeps the target
// identifiers and non-secret facts written by the account-domain slices while
// still dropping credential material.
func TestAuditReadAllowlistAccountDomainKeys(t *testing.T) {
	writeSideKeys := []string{
		"accountId", "accountIds", "targetAccountId", "memberAccountId",
		"memberUsername", "accessId", "requesterEmail", "authorizationId",
		"oldRole", "maxDevices", "appVersion", "revokedMemberTokens",
		"revokedCount", "added", "removed", "skipped", "unchanged",
		"targetId", "targetType", "codeIds", "templateVersion", "scene",
	}
	for _, key := range writeSideKeys {
		if !auditMetaReadAllowlist[key] {
			t.Errorf("audit read allowlist missing write-side account-domain key %q", key)
		}
	}
	sensitive := []string{
		"password", "initialPassword", "plaintext", "secretToken",
		"token", "tokenHash", "code", "secret", "cookie", "authorization",
	}
	for _, key := range sensitive {
		if auditMetaReadAllowlist[key] {
			t.Errorf("audit read allowlist must not admit credential key %q", key)
		}
	}

	raw := json.RawMessage(`{
		"accountId": "acc-1", "memberAccountId": "mem-1", "accessId": "acc-row-1",
		"memberUsername": "alice", "requesterEmail": "alice@example.com",
		"targetAccountId": "acc-2", "memberCount": 3, "oldRole": "admin",
		"password": "leak", "initialPassword": "leak", "plaintext": "leak",
		"secretToken": "leak", "token": "leak"
	}`)
	meta := sanitizeAuditMeta(raw)
	for _, key := range []string{
		"accountId", "memberAccountId", "accessId", "memberUsername",
		"requesterEmail", "targetAccountId", "memberCount", "oldRole",
	} {
		if _, ok := meta[key]; !ok {
			t.Errorf("sanitizeAuditMeta dropped readable key %q: %v", key, meta)
		}
	}
	for _, key := range []string{"password", "initialPassword", "plaintext", "secretToken", "token"} {
		if _, ok := meta[key]; ok {
			t.Errorf("sanitizeAuditMeta leaked secret key %q: %v", key, meta)
		}
	}
}

// User order cancellation (accounts /api/me/orders) reuses the chat recharge
// fact keys: the me.order.cancelled meta must survive the read-side allowlist.
func TestAuditReadAllowlistMeOrderCancelledKeys(t *testing.T) {
	for _, key := range []string{"rechargeOrderId", "productId", "status", "reason"} {
		if !auditMetaReadAllowlist[key] {
			t.Errorf("audit read allowlist missing me.order.cancelled key %q", key)
		}
	}
	meta := sanitizeAuditMeta(json.RawMessage(`{"rechargeOrderId":"ord-1","productId":"prod-1","status":"cancelled","reason":"user_cancelled","secret":"leak"}`))
	for _, key := range []string{"rechargeOrderId", "productId", "status", "reason"} {
		if _, ok := meta[key]; !ok {
			t.Errorf("sanitizeAuditMeta dropped me.order.cancelled key %q: %v", key, meta)
		}
	}
	if _, ok := meta["secret"]; ok {
		t.Errorf("sanitizeAuditMeta leaked secret key: %v", meta)
	}
}

// Avatar upload/removal audit facts (no credentials): source format, source
// dimensions and 256px byte count must survive read-side sanitization.
func TestAuditReadAllowlistAvatarKeys(t *testing.T) {
	for _, key := range []string{"sourceFormat", "width", "height", "bytes"} {
		if !auditMetaReadAllowlist[key] {
			t.Errorf("audit read allowlist missing avatar key %q", key)
		}
	}
	meta := sanitizeAuditMeta(json.RawMessage(`{"sourceFormat":"png","width":200,"height":200,"bytes":12345,"token":"leak"}`))
	for _, key := range []string{"sourceFormat", "width", "height", "bytes"} {
		if _, ok := meta[key]; !ok {
			t.Errorf("sanitizeAuditMeta dropped avatar key %q: %v", key, meta)
		}
	}
	if _, ok := meta["token"]; ok {
		t.Errorf("sanitizeAuditMeta leaked secret key: %v", meta)
	}
}

// Cloud resource lifecycle facts (no credentials, no public IPs):
// provider/kind/region/instanceId/action must survive read-side sanitization
// while credential-looking keys stay dropped.
func TestAuditReadAllowlistCloudKeys(t *testing.T) {
	for _, key := range []string{"provider", "kind", "region", "instanceId", "action"} {
		if !auditMetaReadAllowlist[key] {
			t.Errorf("audit read allowlist missing cloud key %q", key)
		}
	}
	for _, sensitive := range []string{"accessKey", "secretKey", "privateKey", "publicKey", "signature", "password"} {
		if auditMetaReadAllowlist[sensitive] {
			t.Errorf("audit read allowlist must not admit credential key %q", sensitive)
		}
	}
	meta := sanitizeAuditMeta(json.RawMessage(`{"provider":"ucloud","kind":"ulighthost","region":"hk","instanceId":"ulhost-1","action":"restart","publicIps":["203.0.113.9"],"secret":"leak","signature":"leak","accessKey":"leak"}`))
	for _, key := range []string{"provider", "kind", "region", "instanceId", "action"} {
		if _, ok := meta[key]; !ok {
			t.Errorf("sanitizeAuditMeta dropped cloud key %q: %v", key, meta)
		}
	}
	for _, key := range []string{"secret", "signature", "accessKey", "publicIps"} {
		if _, ok := meta[key]; ok {
			t.Errorf("sanitizeAuditMeta leaked/dropped-too-little key %q: %v", key, meta)
		}
	}
}

// Chat recharge config/audit facts (no secrets): enabled flag + pay app id
// written by chat.recharge.config.update must survive read-side sanitization.
func TestAuditReadAllowlistChatRechargeKeys(t *testing.T) {
	for _, key := range []string{"enabled", "payAppId", "rechargeOrderId", "packId", "creditsCents", "priceCents", "balanceAfterCents", "productId", "productName", "category", "status", "payableCents", "requestedAmountCents"} {
		if !auditMetaReadAllowlist[key] {
			t.Errorf("audit read allowlist missing chat recharge key %q", key)
		}
	}
	meta := sanitizeAuditMeta(json.RawMessage(`{"enabled":true,"payAppId":"app-row","packId":"p100","creditsCents":100,"priceCents":1000,"secret":"leak"}`))
	for _, key := range []string{"enabled", "payAppId", "packId", "creditsCents", "priceCents"} {
		if _, ok := meta[key]; !ok {
			t.Errorf("sanitizeAuditMeta dropped readable chat recharge key %q: %v", key, meta)
		}
	}
	if _, ok := meta["secret"]; ok {
		t.Errorf("sanitizeAuditMeta leaked secret key: %v", meta)
	}
}

// Multi-account switch + SSO consent facts: fromAccountId/toAccountId and the
// consent context keys stay readable; credential material stays dropped.
func TestAuditReadAllowlistSessionSwitchAndConsentKeys(t *testing.T) {
	for _, key := range []string{"fromAccountId", "toAccountId", "redirectTo", "ttlSeconds", "audience", "target", "accountId"} {
		if !auditMetaReadAllowlist[key] {
			t.Errorf("audit read allowlist missing switch/consent key %q", key)
		}
	}
	raw := json.RawMessage(`{"fromAccountId":"a1","toAccountId":"a2","redirectTo":"/users","ttlSeconds":60,"target":"hive","audience":"hive","token":"leak","password":"leak"}`)
	meta := sanitizeAuditMeta(raw)
	for _, key := range []string{"fromAccountId", "toAccountId", "redirectTo", "ttlSeconds", "target", "audience"} {
		if _, ok := meta[key]; !ok {
			t.Errorf("sanitizeAuditMeta dropped readable key %q: %v", key, meta)
		}
	}
	for _, key := range []string{"token", "password"} {
		if _, ok := meta[key]; ok {
			t.Errorf("sanitizeAuditMeta leaked sensitive key %q: %v", key, meta)
		}
	}
}

// AI employee attachment + token quick-login facts: attachment/agent/mentor
// ids, host/audience and token prefix/status stay readable; token plaintext,
// hash and cookie material stay dropped.
func TestAuditReadAllowlistAgentAttachmentKeys(t *testing.T) {
	for _, key := range []string{"attachmentId", "agentAccountId", "mentorAccountId", "host", "tokenPrefix", "tokenStatus", "attachmentStatus", "tokenId", "tokenIds", "scopes", "expiresAt", "issuedVia", "audience"} {
		if !auditMetaReadAllowlist[key] {
			t.Errorf("audit read allowlist missing agent attachment key %q", key)
		}
	}
	for _, key := range []string{"token", "tokenHash", "plaintext", "cookie", "hash"} {
		if auditMetaReadAllowlist[key] {
			t.Errorf("audit read allowlist must not admit credential key %q", key)
		}
	}
	raw := json.RawMessage(`{"attachmentId":"att-1","agentAccountId":"acc-1","mentorAccountId":"acc-2","tokenId":"tok-1","host":"hive.fde2e.com","audience":"hive","tokenPrefix":"hive_abc","reason":"token_not_found","token":"leak","tokenHash":"leak","plaintext":"leak"}`)
	meta := sanitizeAuditMeta(raw)
	for _, key := range []string{"attachmentId", "agentAccountId", "mentorAccountId", "tokenId", "host", "audience", "tokenPrefix", "reason"} {
		if _, ok := meta[key]; !ok {
			t.Errorf("sanitizeAuditMeta dropped readable key %q: %v", key, meta)
		}
	}
	for _, key := range []string{"token", "tokenHash", "plaintext"} {
		if _, ok := meta[key]; ok {
			t.Errorf("sanitizeAuditMeta leaked sensitive key %q: %v", key, meta)
		}
	}
}

// Center registry facts (change feat-hive-center-management): icon hashes,
// sizes and publish path survive the read-side allowlist; no credential key bends.
func TestAuditReadAllowlistCenterKeys(t *testing.T) {
	for _, key := range []string{"appKey", "iconSha256", "masterSha256", "publishPath", "bytes", "pixelWidth", "pixelHeight", "healed"} {
		if !auditMetaReadAllowlist[key] {
			t.Errorf("audit read allowlist missing center key %q", key)
		}
	}
	raw := json.RawMessage(`{
		"appKey": "account", "iconSha256": "` + strings.Repeat("a", 64) + `",
		"masterSha256": "` + strings.Repeat("b", 64) + `", "publishPath": "/api/v1/app-public/account.json",
		"bytes": 1234, "pixelWidth": 1024, "pixelHeight": 1024, "token": "leak", "secret": "leak"
	}`)
	meta := sanitizeAuditMeta(raw)
	for _, key := range []string{"appKey", "iconSha256", "masterSha256", "publishPath", "bytes", "pixelWidth", "pixelHeight"} {
		if _, ok := meta[key]; !ok {
			t.Errorf("sanitizeAuditMeta dropped center key %q: %v", key, meta)
		}
	}
	for _, key := range []string{"token", "secret"} {
		if _, ok := meta[key]; ok {
			t.Errorf("sanitizeAuditMeta leaked secret key %q", key)
		}
	}
}
