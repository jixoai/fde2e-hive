// Client model and validation shared by the provider storage and the admin API.
package oidc

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// SupportedScopes is the closed scope catalogue. Anything else is rejected at
// registration and filtered out of authorization requests.
var SupportedScopes = []string{
	oidc.ScopeOpenID,
	oidc.ScopeProfile,
	oidc.ScopeEmail,
	oidc.ScopeOfflineAccess,
}

// ClientIDPattern constrains admin-assigned client ids to URL-safe tokens that
// also survive CLI argument quoting.
var clientIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)

// Redirect URI bounds.
const (
	maxRedirectURIs     = 10
	maxRedirectURILen   = 2048
	maxClientNameLen    = 64
	maxClientIDLen      = 64
	minClientIDLen      = 2
	clientSecretBytes   = 32
	clientAccessTTL     = 10 * time.Minute
	clientIDTokenTTL    = 5 * time.Minute
	clientClockSkew     = 0
	refreshTokenTTL     = 30 * 24 * time.Hour
	authRequestTTL      = 15 * time.Minute
	authorizationTTL    = 5 * time.Minute
	consentRequestLimit = 1
)

// Client is an OAuth client row adapted to the library's Client interface.
type Client struct {
	ClientID            string
	Name                string
	Kind                string // public | confidential
	RealmScope          string // internal | external | both
	RegisteredRedirects []string
	PostLogoutRedirects []string
	// BackchannelLogoutURI is the exact HTTPS RP endpoint that receives a
	// signed logout_token when this account's session/token is revoked. Empty
	// means the client is not notified.
	BackchannelLogoutURI string
	Scopes               []string
	RequirePKCE          bool
	SecretHash           string // sha256 hex; empty for public clients
	HasSecret            bool
	Disabled             bool
	CreatedAt            time.Time
	UpdatedAt            time.Time
	SecretRotatedAt      time.Time
	CreatedByUsername    string
}

// IsPublic reports whether the client authenticates with PKCE alone.
func (c Client) IsPublic() bool { return c.Kind == "public" }

// GetID implements op.Client.
func (c *Client) GetID() string { return c.ClientID }

// RedirectURIs implements op.Client. Exact strings only, no globs.
func (c *Client) RedirectURIs() []string { return c.RegisteredRedirects }

// PostLogoutRedirectURIs implements op.Client.
func (c *Client) PostLogoutRedirectURIs() []string { return c.PostLogoutRedirects }

// ApplicationType implements op.Client: a confidential client is a web client,
// a public one is a native client (PKCE mandatory, loopback redirects allowed).
func (c *Client) ApplicationType() op.ApplicationType {
	if c.IsPublic() {
		return op.ApplicationTypeNative
	}
	return op.ApplicationTypeWeb
}

// AuthMethod implements op.Client.
func (c *Client) AuthMethod() oidc.AuthMethod {
	if c.IsPublic() {
		return oidc.AuthMethodNone
	}
	return oidc.AuthMethodBasic
}

// ResponseTypes implements op.Client; only the authorization code flow exists.
func (c *Client) ResponseTypes() []oidc.ResponseType {
	return []oidc.ResponseType{oidc.ResponseTypeCode}
}

// GrantTypes implements op.Client. offline_access (and therefore refresh) is
// always advertised because scopes are per-client allowlists.
func (c *Client) GrantTypes() []oidc.GrantType {
	return []oidc.GrantType{oidc.GrantTypeCode, oidc.GrantTypeRefreshToken}
}

// LoginURL implements op.Client: the library redirects here after validating
// the authorization request, which is the SPA's consent route.
func (c *Client) LoginURL(requestID string) string {
	return "/oauth/authorize/consent?request=" + url.QueryEscape(requestID)
}

// AccessTokenType implements op.Client: opaque, encrypted bearer tokens.
func (c *Client) AccessTokenType() op.AccessTokenType { return op.AccessTokenTypeBearer }

// IDTokenLifetime implements op.Client.
func (c *Client) IDTokenLifetime() time.Duration { return clientIDTokenTTL }

// DevMode implements op.Client. Public native clients still need loopback http
// redirects; allow it only for 127.0.0.1/localhost forms (ValidateAuthReqRedirectURI
// already restricts native clients to loopback/custom schemes).
func (c *Client) DevMode() bool { return false }

// RestrictAdditionalIdTokenScopes implements op.Client.
func (c *Client) RestrictAdditionalIdTokenScopes() func([]string) []string {
	return func(scopes []string) []string { return scopes }
}

// RestrictAdditionalAccessTokenScopes implements op.Client.
func (c *Client) RestrictAdditionalAccessTokenScopes() func([]string) []string {
	return func(scopes []string) []string { return scopes }
}

// IsScopeAllowed implements op.Client. Registration guarantees openid is
// present, so this is a straight allowlist check for every scope.
func (c *Client) IsScopeAllowed(scope string) bool {
	return containsString(c.Scopes, scope)
}

// IDTokenUserinfoClaimsAssertion implements op.Client. Hive asserts the
// requested profile/email claims in the ID token as well as at userinfo: most
// third-party clients read identity from the ID token, and the claims are the
// same authoritative source either way.
func (c *Client) IDTokenUserinfoClaimsAssertion() bool { return true }

// ClockSkew implements op.Client.
func (c *Client) ClockSkew() time.Duration { return clientClockSkew }

var _ op.Client = (*Client)(nil)

// ClientFromRow converts the sqlc row into the provider model.
func ClientFromRow(row sqlcgen.GetOIDCClientByClientIDRow) Client {
	hasSecret := row.SecretHash != ""
	return Client{
		ClientID:             row.ClientID,
		Name:                 row.Name,
		Kind:                 row.Kind,
		RealmScope:           row.RealmScope,
		RegisteredRedirects:  append([]string(nil), row.RedirectUris...),
		PostLogoutRedirects:  append([]string(nil), row.PostLogoutRedirectUris...),
		BackchannelLogoutURI: stringOrEmpty(row.BackchannelLogoutUri),
		Scopes:               append([]string(nil), row.Scopes...),
		RequirePKCE:          row.RequirePkce,
		SecretHash:           row.SecretHash,
		HasSecret:            hasSecret,
		Disabled:             row.Disabled,
		CreatedAt:            row.CreatedAt.Time,
		UpdatedAt:            row.UpdatedAt.Time,
		SecretRotatedAt:      row.SecretRotatedAt.Time,
	}
}

// ClientFromListRow converts the list projection.
func ClientFromListRow(row sqlcgen.ListOIDCClientsRow) Client {
	return Client{
		ClientID:             row.ClientID,
		Name:                 row.Name,
		Kind:                 row.Kind,
		RealmScope:           row.RealmScope,
		RegisteredRedirects:  append([]string(nil), row.RedirectUris...),
		PostLogoutRedirects:  append([]string(nil), row.PostLogoutRedirectUris...),
		BackchannelLogoutURI: stringOrEmpty(row.BackchannelLogoutUri),
		Scopes:               append([]string(nil), row.Scopes...),
		RequirePKCE:          row.RequirePkce,
		HasSecret:            row.HasSecret,
		Disabled:             row.Disabled,
		CreatedAt:            row.CreatedAt.Time,
		UpdatedAt:            row.UpdatedAt.Time,
		SecretRotatedAt:      row.SecretRotatedAt.Time,
		CreatedByUsername:    row.CreatedByUsername,
	}
}

// ClientInput is the validated admin registration payload.
type ClientInput struct {
	ClientID             string
	Name                 string
	Kind                 string
	RealmScope           string
	RedirectURIs         []string
	PostLogoutRedirects  []string
	BackchannelLogoutURI string
	Scopes               []string
	RequirePKCE          bool
	Disabled             bool
}

// ValidationError names the first invalid field so the API can render it.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func invalidField(field, format string, args ...any) error {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// NormalizeClientInput trims and validates a registration/update payload.
// requirePKCE is forced true for public clients (OAuth 2.1).
func NormalizeClientInput(in ClientInput) (ClientInput, error) {
	out := ClientInput{
		ClientID:             strings.TrimSpace(in.ClientID),
		Name:                 strings.TrimSpace(in.Name),
		Kind:                 strings.ToLower(strings.TrimSpace(in.Kind)),
		RealmScope:           strings.ToLower(strings.TrimSpace(in.RealmScope)),
		RedirectURIs:         trimAll(in.RedirectURIs),
		PostLogoutRedirects:  trimAll(in.PostLogoutRedirects),
		BackchannelLogoutURI: strings.TrimSpace(in.BackchannelLogoutURI),
		Scopes:               trimAll(in.Scopes),
		RequirePKCE:          in.RequirePKCE,
		Disabled:             in.Disabled,
	}
	if out.Kind != "public" && out.Kind != "confidential" {
		return out, invalidField("kind", "must be public or confidential")
	}
	if out.RealmScope == "" {
		out.RealmScope = "internal"
	}
	if out.RealmScope != "internal" && out.RealmScope != "external" && out.RealmScope != "both" {
		return out, invalidField("realmScope", "must be internal, external or both")
	}
	if out.Name == "" {
		return out, invalidField("name", "is required")
	}
	if len([]rune(out.Name)) > maxClientNameLen {
		return out, invalidField("name", "must be at most %d characters", maxClientNameLen)
	}
	if len(out.RedirectURIs) == 0 {
		return out, invalidField("redirectUris", "at least one redirect URI is required")
	}
	if len(out.RedirectURIs) > maxRedirectURIs {
		return out, invalidField("redirectUris", "at most %d redirect URIs are allowed", maxRedirectURIs)
	}
	for _, uri := range out.RedirectURIs {
		if err := validateRedirectURI(uri, false); err != nil {
			return out, invalidField("redirectUris", "%s", err)
		}
	}
	if len(out.PostLogoutRedirects) > maxRedirectURIs {
		return out, invalidField("postLogoutRedirectUris", "at most %d URIs are allowed", maxRedirectURIs)
	}
	for _, uri := range out.PostLogoutRedirects {
		if err := validateRedirectURI(uri, true); err != nil {
			return out, invalidField("postLogoutRedirectUris", "%s", err)
		}
	}
	if err := validateBackchannelLogoutURI(out.BackchannelLogoutURI); err != nil {
		return out, invalidField("backchannelLogoutUri", "%s", err)
	}
	if len(out.Scopes) == 0 {
		out.Scopes = []string{oidc.ScopeOpenID}
	}
	for _, scope := range out.Scopes {
		if !containsString(SupportedScopes, scope) {
			return out, invalidField("scopes", "unsupported scope %q (allowed: %s)", scope, strings.Join(SupportedScopes, ", "))
		}
	}
	if !containsString(out.Scopes, oidc.ScopeOpenID) {
		return out, invalidField("scopes", "openid is required")
	}
	if len(out.Scopes) > len(SupportedScopes) {
		return out, invalidField("scopes", "too many scopes")
	}
	if out.Kind == "public" {
		// OAuth 2.1: public clients always use PKCE. Refresh tokens remain
		// available through PKCE (RFC 8252).
		out.RequirePKCE = true
	}
	return out, nil
}

// ValidateClientID checks an operator-assigned client id.
func ValidateClientID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if len(id) < minClientIDLen || len(id) > maxClientIDLen || !clientIDPattern.MatchString(id) {
		return "", invalidField("clientId", "must be %d-%d chars of a-z 0-9 . _ - starting with a letter or digit", minClientIDLen, maxClientIDLen)
	}
	return id, nil
}

func validateRedirectURI(raw string, allowEmpty bool) error {
	if raw == "" {
		if allowEmpty {
			return nil
		}
		return errors.New("redirect URI must not be empty")
	}
	if len(raw) > maxRedirectURILen {
		return fmt.Errorf("redirect URI exceeds %d characters", maxRedirectURILen)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("redirect URI %q is not a valid URL", raw)
	}
	if parsed.Scheme == "" {
		return fmt.Errorf("redirect URI %q must be absolute", raw)
	}
	if parsed.Fragment != "" {
		return fmt.Errorf("redirect URI %q must not contain a fragment (OAuth 2.1)", raw)
	}
	switch parsed.Scheme {
	case "https":
		if parsed.Host == "" {
			return fmt.Errorf("redirect URI %q is missing a host", raw)
		}
	case "http":
		// Plain http is only acceptable for loopback development (RFC 8252).
		host := parsed.Hostname()
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			return fmt.Errorf("redirect URI %q must use https (plain http is only allowed on loopback)", raw)
		}
	default:
		// allowEmpty only permits the empty value above; it never permits a
		// non-http(s) scheme (a post_logout javascript: URI would be a redirect
		// gadget).
		return fmt.Errorf("redirect URI %q uses an unsupported scheme (https or loopback http)", raw)
	}
	if parsed.User != nil {
		return fmt.Errorf("redirect URI %q must not embed credentials", raw)
	}
	return nil
}

// validateBackchannelLogoutURI accepts only an empty value or an exact HTTPS
// endpoint. Plain http, userinfo, fragments and non-http(s) schemes are
// rejected so an admin cannot turn the notification into a redirect gadget.
func validateBackchannelLogoutURI(raw string) error {
	if raw == "" {
		return nil
	}
	if len(raw) > maxRedirectURILen {
		return fmt.Errorf("backchannel logout URI exceeds %d characters", maxRedirectURILen)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("backchannel logout URI %q is not a valid URL", raw)
	}
	if parsed.Scheme != "https" {
		return fmt.Errorf("backchannel logout URI %q must use https", raw)
	}
	if parsed.Host == "" {
		return fmt.Errorf("backchannel logout URI %q is missing a host", raw)
	}
	if parsed.User != nil {
		return fmt.Errorf("backchannel logout URI %q must not embed credentials", raw)
	}
	if parsed.Fragment != "" {
		return fmt.Errorf("backchannel logout URI %q must not contain a fragment", raw)
	}
	return nil
}

func trimAll(values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func stringOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func containsString(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}

// FilterScopes keeps only scopes the client allows, preserving request order.
func FilterScopes(requested, allowed []string) []string {
	out := make([]string, 0, len(requested))
	for _, scope := range requested {
		if containsString(allowed, scope) && containsString(SupportedScopes, scope) && !containsString(out, scope) {
			out = append(out, scope)
		}
	}
	return out
}
