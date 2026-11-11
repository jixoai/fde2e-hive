package credentials

import (
	"encoding/json"
	"fmt"
	"strings"
)

// encodeCredential serializes the credential for an OS credential store.
// Token material stays inside the store payload; callers must never log it.
func encodeCredential(credential Credential) ([]byte, error) {
	payload, err := json.Marshal(credential)
	if err != nil {
		return nil, fmt.Errorf("编码凭据失败：%w", err)
	}
	return payload, nil
}

// decodeCredential parses a credential blob from an OS credential store.
func decodeCredential(raw []byte) (Credential, bool, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return Credential{}, false, nil
	}
	var credential Credential
	if err := json.Unmarshal([]byte(trimmed), &credential); err != nil {
		return Credential{}, false, fmt.Errorf("系统凭据存储中的凭据格式无效")
	}
	if credential.Token == "" {
		return Credential{}, false, nil
	}
	return credential, true, nil
}
