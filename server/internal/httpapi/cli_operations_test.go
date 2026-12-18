package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateCLIReason(t *testing.T) {
	cases := []struct {
		reason string
		want   bool
	}{
		{"", false},
		{"browser", false},
		{"ui only", false},
		{"太短", false},
		{"浏览器会话是唯一账号授权来源，CLI 需要另行设计 token 等价面", true},
	}
	for _, tc := range cases {
		problem := validateCLIReason(tc.reason)
		if (problem == "") != tc.want {
			t.Errorf("validateCLIReason(%q) = %q, want valid=%v", tc.reason, problem, tc.want)
		}
	}
}

func TestBrowserOperationsDeclareReason(t *testing.T) {
	raw, err := OpenAPIDocument()
	if err != nil {
		t.Fatalf("OpenAPIDocument: %v", err)
	}
	var full struct {
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatalf("decode OpenAPI extensions: %v", err)
	}
	browserCount := 0
	for path, item := range full.Paths {
		for method, op := range item {
			if op == nil {
				continue
			}
			audience, _ := op["x-hive-audience"].(string)
			if audience != cliAudienceBrowser && audience != cliAudienceClient {
				continue
			}
			browserCount++
			id, _ := op["operationId"].(string)
			reason, _ := op["x-hive-reason"].(string)
			if problem := validateCLIReason(reason); problem != "" {
				t.Errorf("%s %s (%s): %s", strings.ToUpper(method), path, id, problem)
			}
		}
	}
	if browserCount == 0 {
		t.Fatal("expected at least one browser-only operation")
	}
}
