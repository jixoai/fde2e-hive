package tunnel

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net"
	"regexp"
	"strconv"
	"strings"
)

// maxPluginBodyBytes bounds a plugin request. frp sends a small Login /
// NewProxy document; anything larger is a malformed or hostile request.
const maxPluginBodyBytes = 1 << 20

var uuidPattern = regexp.MustCompile(
	`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`,
)

// pluginRequest is the frp server-plugin envelope
// (github.com/fatedier/frp/pkg/plugin/server.Request, API version 0.1.0).
type pluginRequest struct {
	Version string          `json:"version"`
	Op      string          `json:"op"`
	Content json.RawMessage `json:"content"`
}

// pluginResponse is the frp server-plugin response
// (github.com/fatedier/frp/pkg/plugin/server.Response). When Unchange is false,
// frp replaces its Login/NewProxy content with Content; a reject only needs
// Reject + RejectReason.
type pluginResponse struct {
	Reject       bool   `json:"reject"`
	RejectReason string `json:"reject_reason,omitempty"`
	Unchange     bool   `json:"unchange"`
	Content      any    `json:"content,omitempty"`
}

func allowResponse() pluginResponse {
	return pluginResponse{Reject: false, Unchange: true}
}

func rejectResponse(reason string) pluginResponse {
	// frp returns as soon as Reject is true; leaving Unchange false mirrors the
	// Node worker's `{reject:true, reject_reason}` body.
	return pluginResponse{Reject: true, RejectReason: reason}
}

func changeResponse(content any) pluginResponse {
	return pluginResponse{Reject: false, Unchange: false, Content: content}
}

// loginContent mirrors the fields the plugin needs from
// plugin/server.LoginContent (which embeds msg.Login).
type loginContent struct {
	User          string            `json:"user"`
	RunID         string            `json:"run_id"`
	Metas         map[string]string `json:"metas"`
	ClientAddress string            `json:"client_address"`
}

// userInfo mirrors plugin/server.UserInfo.
type userInfo struct {
	User  string            `json:"user"`
	Metas map[string]string `json:"metas"`
	RunID string            `json:"run_id"`
}

// newProxyContent mirrors the fields the plugin validates from
// plugin/server.NewProxyContent (which embeds msg.NewProxy). Unknown frp fields
// are intentionally ignored; the canonical change response preserves the raw
// request object minus security-sensitive routing fields.
type newProxyContent struct {
	User            userInfo          `json:"user"`
	ProxyName       string            `json:"proxy_name"`
	ProxyType       string            `json:"proxy_type"`
	RemotePort      int               `json:"remote_port"`
	CustomDomains   []string          `json:"custom_domains"`
	SubDomain       string            `json:"subdomain"`
	Locations       []string          `json:"locations"`
	Group           string            `json:"group"`
	RouteByHTTPUser string            `json:"route_by_http_user"`
	Metas           map[string]string `json:"metas"`
}

// credentialsFromMetas reads the per-tunnel credentials frpc puts in
// frps login metadatas. `channelId`/`channelToken` are the Node-era names
// already embedded in existing frpc configs; the `tunnel*` aliases are accepted
// for forwards compatibility.
func credentialsFromMetas(metas map[string]string) (tunnelID, token string) {
	if len(metas) == 0 {
		return "", ""
	}
	tunnelID = strings.TrimSpace(metas["channelId"])
	if tunnelID == "" {
		tunnelID = strings.TrimSpace(metas["tunnelId"])
	}
	token = metas["channelToken"]
	if token == "" {
		token = metas["tunnelToken"]
	}
	return tunnelID, token
}

// TokenMatches hashes the presented token and compares it with the stored
// sha256 hex in constant time. A malformed stored hash is a mismatch.
func TokenMatches(token, expectedHashHex string) bool {
	expected, err := hex.DecodeString(strings.ToLower(strings.TrimSpace(expectedHashHex)))
	if err != nil || len(expected) != sha256.Size {
		return false
	}
	actual := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(actual[:], expected) == 1
}

// SecretMatches compares the plugin path segment in constant time. Hashing both
// sides first hides length differences from the comparison.
func SecretMatches(provided, expected string) bool {
	if expected == "" {
		return false
	}
	providedSum := sha256.Sum256([]byte(provided))
	expectedSum := sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(providedSum[:], expectedSum[:]) == 1
}

func validTunnelID(id string) bool {
	return uuidPattern.MatchString(strings.TrimSpace(id))
}

func ipFromAddress(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(value); err == nil {
		return host
	}
	return value
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// validateNewProxy checks the frps-side proxy attributes against the tunnel
// row. Only HTTP proxies routed by the tunnel's own subdomain are accepted;
// remote-port mappings, custom domains and alternate routing keys are rejected
// so a token cannot be reused to open a different public surface.
func validateNewProxy(content newProxyContent, t *Tunnel, cfg Config) (code, reason string) {
	if content.ProxyType != "http" {
		return "proxy_type", "仅支持 HTTP 类型通道"
	}
	if content.RemotePort != 0 {
		return "remote_port", "不支持 remote_port 端口映射"
	}
	if content.ProxyName != TunnelProxyName(t.ID) {
		return "proxy_name_mismatch", "代理名称与通道不匹配"
	}
	if content.SubDomain != t.Subdomain {
		return "subdomain_mismatch", "子域与通道不匹配"
	}
	if !cfg.SubdomainAllowed(t.Subdomain) {
		return "subdomain_not_allowed", "子域不在允许范围"
	}
	if len(content.CustomDomains) > 0 {
		return "custom_domains", "不允许自定义域名"
	}
	if len(content.Locations) > 0 {
		return "locations", "不支持路径路由"
	}
	if strings.TrimSpace(content.Group) != "" {
		return "group", "不支持代理分组"
	}
	if strings.TrimSpace(content.RouteByHTTPUser) != "" {
		return "route_by_http_user", "不支持按用户路由"
	}
	return "", ""
}

// canonicalProxyContent builds the `change` payload returned to frps. It keeps
// the client's non-routing proxy options, rewrites the identity/routing fields
// from the tunnel row, removes credential material, and pins the tunnel's
// target host/port in the proxy metadata.
//
// frp's NewProxy message has no localIP/localPort fields: the frpc side owns
// the actual dial target. The canonical target therefore travels in
// `metas.targetHost`/`metas.targetPort` (observable in frps) and is the value
// the control plane rendered into the frpc config.
func canonicalProxyContent(raw json.RawMessage, t *Tunnel, cfg Config) (map[string]json.RawMessage, error) {
	var content map[string]json.RawMessage
	if err := json.Unmarshal(raw, &content); err != nil {
		return nil, err
	}

	content["proxy_name"] = mustJSON(TunnelProxyName(t.ID))
	content["proxy_type"] = mustJSON("http")
	content["subdomain"] = mustJSON(t.Subdomain)
	// Routing overrides that frp would otherwise honour are removed.
	delete(content, "remote_port")
	delete(content, "custom_domains")
	delete(content, "locations")
	delete(content, "group")
	delete(content, "route_by_http_user")
	delete(content, "sk")
	delete(content, "allow_users")
	// A hostile client may try to smuggle credential material into an
	// unknown top-level field; frp ignores it, but the change response must not
	// echo it either.
	for key := range content {
		if isCredentialKey(key) {
			delete(content, key)
		}
	}

	proxyMetas := map[string]string{}
	if rawMetas, ok := content["metas"]; ok {
		_ = json.Unmarshal(rawMetas, &proxyMetas)
	}
	for key := range proxyMetas {
		if isCredentialKey(key) {
			delete(proxyMetas, key)
		}
	}
	proxyMetas["targetHost"] = t.TargetHost
	proxyMetas["targetPort"] = strconv.Itoa(t.TargetPort)
	proxyMetas["fqdn"] = cfg.FQDN(t.Subdomain)
	content["metas"] = mustJSON(proxyMetas)

	if rawUser, ok := content["user"]; ok {
		var user map[string]json.RawMessage
		if err := json.Unmarshal(rawUser, &user); err == nil {
			userMetas := map[string]string{}
			if rawUserMetas, ok := user["metas"]; ok {
				_ = json.Unmarshal(rawUserMetas, &userMetas)
			}
			for key := range userMetas {
				if isCredentialKey(key) {
					delete(userMetas, key)
				}
			}
			user["metas"] = mustJSON(userMetas)
			content["user"] = mustJSON(user)
		}
	}

	return content, nil
}

func isCredentialKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "channelid", "channeltoken", "tunnelid", "tunneltoken",
		"privilege_key", "authorization":
		return true
	default:
		return false
	}
}

func mustJSON(value any) json.RawMessage {
	raw, err := json.Marshal(value)
	if err != nil {
		// The values marshalled here are always JSON-safe primitives/maps.
		panic(err)
	}
	return raw
}
