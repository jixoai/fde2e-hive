package testfixture

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
)

// TokenScopeOrder mirrors httpapi.tokenScopeOrder (the v1 whitelist). It is
// duplicated here only because internal/httpapi imports this package; a test in
// internal/httpapi pins both lists equal so they cannot drift.
var TokenScopeOrder = []string{
	"account:read",
	"dive:read",
	"dive:write",
	"models:read",
	"models:write",
	"tokenapi:read",
	"tokenapi:write",
	"tokenapi:reveal",
	"audit:read",
	"mail:read",
	"mail:write",
	"mail:send",
	"mail:admin",
	"sms:read",
	"sms:send",
	"sms:write",
	"domains:read",
	"domains:write",
	"pay:read",
	"pay:operate",
	"pay:secrets",
	"pay:reconcile",
	"pay:admin",
	"tunnels:read",
	"tunnels:write",
	"turn:read",
	"tokens:read",
	"tokens:write",
}

var tokenScopeSet = func() map[string]bool {
	out := make(map[string]bool, len(TokenScopeOrder))
	for _, scope := range TokenScopeOrder {
		out[scope] = true
	}
	return out
}()

// ScopeRequiredCapability mirrors httpapi.scopeRequiredCapability: the
// capability an account must currently hold for a token to declare a scope.
// "" means the scope is not tied to a module capability.
func ScopeRequiredCapability(scope string) string {
	switch scope {
	case "account:read":
		return ""
	case "mail:read", "mail:write", "mail:send", "mail:admin":
		return "mail.basic"
	case "turn:read":
		return "webrtc:read"
	default:
		return scope
	}
}

// ModuleCapabilitySatisfied mirrors httpapi.moduleCapabilitySatisfied:
// write-implies-read ordering for module capabilities.
func ModuleCapabilitySatisfied(held map[string]bool, required string) bool {
	if held[required] {
		return true
	}
	switch required {
	case "tunnels:read":
		return held["tunnels:write"] || held["tunnels:release"]
	case "tunnels:write":
		return held["tunnels:release"]
	case "webrtc:read":
		return held["webrtc:issue"]
	case "dive:read":
		return held["dive:write"]
	case "models:read":
		return held["models:write"]
	case "tokenapi:read":
		return held["tokenapi:write"] || held["tokenapi:reveal"]
	case "domains:read":
		return held["domains:write"] || held["domains:release"]
	case "domains:write":
		return held["domains:release"]
	case "cloud:read":
		return held["cloud:operate"]
	default:
		return false
	}
}

// attachmentScopeForbidden mirrors httpapi.attachmentScopeForbidden:
// tokens:read / tokens:write are never granted to attachment tokens.
func attachmentScopeForbidden(scope string) bool {
	return scope == "tokens:read" || scope == "tokens:write"
}

// PickScopes validates requested scopes against the whitelist and the
// account's current effective capabilities (capability intersection ceiling).
// An empty request means "every whitelist scope this account can declare";
// attachment tokens additionally exclude tokens:read/tokens:write and fall
// back to ["account:read"] when nothing else is available.
func PickScopes(requested []string, held map[string]bool, attachment bool) ([]string, *apierr.Error) {
	if len(requested) == 0 {
		out := make([]string, 0, len(TokenScopeOrder))
		for _, scope := range TokenScopeOrder {
			if attachment && attachmentScopeForbidden(scope) {
				continue
			}
			req := ScopeRequiredCapability(scope)
			if req == "" || ModuleCapabilitySatisfied(held, req) {
				out = append(out, scope)
			}
		}
		if len(out) == 0 {
			out = []string{"account:read"}
		}
		return out, nil
	}
	seen := make(map[string]bool, len(requested))
	unknown := make([]string, 0)
	for _, raw := range requested {
		scope := strings.TrimSpace(raw)
		if !tokenScopeSet[scope] {
			unknown = append(unknown, scope)
			continue
		}
		seen[scope] = true
	}
	if len(unknown) > 0 {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：scope 不在白名单（"+strings.Join(unknown, ", ")+"）").
			WithDetails(apierr.Detail{Message: "允许的 scope：" + strings.Join(TokenScopeOrder, ", "), Location: "scopes"})
	}
	picked := make([]string, 0, len(seen))
	for _, scope := range TokenScopeOrder {
		if seen[scope] {
			picked = append(picked, scope)
		}
	}
	for _, scope := range picked {
		if attachment && attachmentScopeForbidden(scope) {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
				"参数校验失败：挂靠令牌不能声明 scope "+scope).
				WithDetails(apierr.Detail{Message: "tokens:read / tokens:write 不允许授予挂靠令牌", Location: "scopes"})
		}
		req := ScopeRequiredCapability(scope)
		if req == "" || ModuleCapabilitySatisfied(held, req) {
			continue
		}
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation,
			"参数校验失败：账号缺少对应能力，不能声明 scope "+scope).
			WithDetails(apierr.Detail{Message: "该 scope 需要账号当前持有 " + req + " 能力", Location: "scopes"})
	}
	return picked, nil
}

// truncateRunes cuts s to at most max runes.
func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
