package httpapi

import (
	"encoding/json"
	"testing"
)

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
