package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
)

// TestParsePEMKeysRSAAndEC pins the two supported key shapes plus kid stability.
func TestParsePEMKeysRSAAndEC(t *testing.T) {
	rsaPEM := mustPEM(t, mustRSA(t))
	set, err := ParsePEMKeys(rsaPEM, "")
	if err != nil {
		t.Fatalf("ParsePEMKeys(RSA) error = %v", err)
	}
	key, err := set.SigningKey(context.Background())
	if err != nil {
		t.Fatalf("SigningKey error = %v", err)
	}
	if key.SignatureAlgorithm() != jose.RS256 {
		t.Errorf("alg = %v, want RS256", key.SignatureAlgorithm())
	}
	if kid := key.ID(); len(kid) < 20 || strings.ContainsAny(kid, " +/=") {
		t.Errorf("kid = %q, want a base64url thumbprint", kid)
	}

	ecPEM := mustPEM(t, mustEC(t))
	ecSet, err := ParsePEMKeys(ecPEM, "")
	if err != nil {
		t.Fatalf("ParsePEMKeys(EC) error = %v", err)
	}
	ecKey, err := ecSet.SigningKey(context.Background())
	if err != nil {
		t.Fatalf("SigningKey(EC) error = %v", err)
	}
	if ecKey.SignatureAlgorithm() != jose.ES256 {
		t.Errorf("alg = %v, want ES256", ecKey.SignatureAlgorithm())
	}
}

// TestKeySetPublishesNextKey proves staged rotation: the next key appears in
// JWKS while the active key remains the only signer.
func TestKeySetPublishesNextKey(t *testing.T) {
	active := mustPEM(t, mustRSA(t))
	next := mustPEM(t, mustRSA(t))
	set, err := ParsePEMKeys(active, next)
	if err != nil {
		t.Fatalf("ParsePEMKeys error = %v", err)
	}
	keys, err := set.KeySet(context.Background())
	if err != nil {
		t.Fatalf("KeySet error = %v", err)
	}
	if len(keys) != 2 {
		t.Fatalf("KeySet returned %d keys, want 2", len(keys))
	}
	signer, err := set.SigningKey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if keys[0].ID() != signer.ID() {
		t.Errorf("first JWKS key %q is not the active signer %q", keys[0].ID(), signer.ID())
	}
	if keys[0].ID() == keys[1].ID() {
		t.Error("active and next keys share a kid")
	}
	for _, k := range keys {
		if k.Use() != "sig" {
			t.Errorf("key %q use = %q, want sig", k.ID(), k.Use())
		}
	}
}

func TestParsePEMRejectsUnsupported(t *testing.T) {
	cases := map[string]string{
		"garbage":       "not a key",
		"trailing data": mustPEM(t, mustRSA(t)) + "\nsecond block\n",
		"public key":    mustPublicPEM(t),
		"unsupported":   "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n",
	}
	for name, pemBytes := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParsePEMKeys(pemBytes, ""); err == nil {
				t.Fatalf("ParsePEMKeys(%s) succeeded, want error", name)
			}
		})
	}
}

func TestParsePEMRejectsSmallRSA(t *testing.T) {
	// 1024-bit RSA is below the 2048 bar and must be refused.
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParsePEMKeys(mustPEM(t, small), ""); err == nil {
		t.Fatal("ParsePEMKeys accepted a 1024-bit RSA key")
	}
}

func TestLoadKeyFileRequires0600(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "oidc.pem")
	if err := os.WriteFile(path, []byte(mustPEM(t, mustRSA(t))), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKeyFile(path); err == nil {
		t.Fatal("LoadKeyFile accepted a 0644 key file")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKeyFile(path); err != nil {
		t.Fatalf("LoadKeyFile(0600) error = %v", err)
	}
}

func TestNewEphemeralKey(t *testing.T) {
	set, err := NewEphemeralKey()
	if err != nil {
		t.Fatalf("NewEphemeralKey error = %v", err)
	}
	keys, err := set.KeySet(context.Background())
	if err != nil || len(keys) != 1 {
		t.Fatalf("KeySet = %v, %v", keys, err)
	}
}

func TestTokenCipherKey(t *testing.T) {
	key, source, err := TokenCipherKey("dedicated-token-key-material", "auth-secret")
	if err != nil {
		t.Fatalf("TokenCipherKey error = %v", err)
	}
	if len(key) != 32 {
		t.Fatalf("derived key length = %d, want 32", len(key))
	}
	if source != "OIDC_TOKEN_KEY" {
		t.Errorf("source = %q, want OIDC_TOKEN_KEY", source)
	}

	fallback, source, err := TokenCipherKey("", "auth-secret")
	if err != nil {
		t.Fatalf("TokenCipherKey(fallback) error = %v", err)
	}
	if source != "AUTH_SECRET" {
		t.Errorf("source = %q, want AUTH_SECRET", source)
	}
	if string(fallback) == string(key) {
		t.Error("fallback derivation equals the dedicated key")
	}
	if _, _, err := TokenCipherKey("", ""); err == nil {
		t.Error("TokenCipherKey with no material succeeded")
	}
}

// TestHashSecretHexIsSha256 is the storage-convention guard: refresh tokens and
// codes are only ever persisted as lowercase sha256 hex.
func TestHashSecretHexIsSha256(t *testing.T) {
	const secret = "opaque-token-value"
	got := HashSecretHex(secret)
	if len(got) != 64 {
		t.Fatalf("hash length = %d, want 64", len(got))
	}
	for _, r := range got {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			t.Errorf("hash %q has a non-lowercase-hex character %q", got, r)
		}
	}
	if got != hashSecret(secret) {
		t.Error("HashSecretHex differs from hashSecret")
	}
	if strings.Contains(got, secret) {
		t.Error("hash leaks the secret")
	}
}

func TestNewClientSecretEntropy(t *testing.T) {
	a, err := NewClientSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewClientSecret()
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("two secrets are identical")
	}
	if len(a) < 43 {
		t.Errorf("secret length = %d, want >= 43 base64url chars (256-bit)", len(a))
	}
}

// ---------------------------------------------------------------------------
// PKCE / scope unit tests
// ---------------------------------------------------------------------------

func TestFilterScopes(t *testing.T) {
	requested := []string{"openid", "profile", "email", "offline_access", "admin", "openid", ""}
	allowed := []string{"openid", "email"}
	got := FilterScopes(requested, allowed)
	want := []string{"openid", "email"}
	if len(got) != len(want) {
		t.Fatalf("FilterScopes = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("scope[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestNormalizeClientInput(t *testing.T) {
	base := ClientInput{
		ClientID:     "echo-web",
		Name:         "Echo Web",
		Kind:         "public",
		RedirectURIs: []string{"https://echo.example.com/callback"},
		Scopes:       []string{"openid", "profile", "email"},
	}
	out, err := NormalizeClientInput(base)
	if err != nil {
		t.Fatalf("NormalizeClientInput error = %v", err)
	}
	if !out.RequirePKCE {
		t.Error("public client did not force PKCE")
	}
	if out.Scopes[0] != "openid" {
		t.Errorf("scopes = %v", out.Scopes)
	}

	cases := []struct {
		name   string
		mutate func(*ClientInput)
	}{
		{"no redirect", func(in *ClientInput) { in.RedirectURIs = nil }},
		{"http off-loopback", func(in *ClientInput) { in.RedirectURIs = []string{"http://echo.example.com/callback"} }},
		{"fragment", func(in *ClientInput) { in.RedirectURIs = []string{"https://echo.example.com/callback#frag"} }},
		{"unknown scope", func(in *ClientInput) { in.Scopes = []string{"openid", "admin"} }},
		{"missing openid", func(in *ClientInput) { in.Scopes = []string{"profile"} }},
		{"bad kind", func(in *ClientInput) { in.Kind = "hybrid" }},
		{"empty name", func(in *ClientInput) { in.Name = " " }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			in.RedirectURIs = append([]string(nil), base.RedirectURIs...)
			in.Scopes = append([]string(nil), base.Scopes...)
			tc.mutate(&in)
			if _, err := NormalizeClientInput(in); err == nil {
				t.Fatalf("NormalizeClientInput(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestValidateClientID(t *testing.T) {
	good := []string{"echo-web", "a1", "web.console_v2"}
	for _, id := range good {
		if _, err := ValidateClientID(id); err != nil {
			t.Errorf("ValidateClientID(%q) error = %v", id, err)
		}
	}
	bad := []string{"", "a", "Echo", "echo web", "echo/../x", strings.Repeat("a", 65)}
	for _, id := range bad {
		if _, err := ValidateClientID(id); err == nil {
			t.Errorf("ValidateClientID(%q) succeeded, want error", id)
		}
	}
}

// TestCodeChallengeS256Verification mirrors the library contract Hive relies on.
func TestCodeChallengeS256Verification(t *testing.T) {
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	challenge := &oidc.CodeChallenge{
		Challenge: oidc.NewSHACodeChallenge(verifier),
		Method:    oidc.CodeChallengeMethodS256,
	}
	if !oidc.VerifyCodeChallenge(challenge, verifier) {
		t.Fatal("correct verifier rejected")
	}
	if oidc.VerifyCodeChallenge(challenge, verifier+"x") {
		t.Fatal("wrong verifier accepted")
	}
	if oidc.VerifyCodeChallenge(challenge, "") {
		t.Fatal("empty verifier accepted")
	}
}

// TestDiscoveryMatchesIssuer pins the published endpoint layout.
func TestDiscoveryMatchesIssuer(t *testing.T) {
	p := &Provider{issuer: "https://hive.fde2e.com"}
	doc := p.Discovery()
	want := map[string]string{
		"Issuer":                "https://hive.fde2e.com",
		"AuthorizationEndpoint": "https://hive.fde2e.com/oauth/authorize",
		"TokenEndpoint":         "https://hive.fde2e.com/oauth/token",
		"UserinfoEndpoint":      "https://hive.fde2e.com/oauth/userinfo",
		"RevocationEndpoint":    "https://hive.fde2e.com/oauth/revoke",
		"IntrospectionEndpoint": "https://hive.fde2e.com/oauth/introspect",
		"EndSessionEndpoint":    "https://hive.fde2e.com/oauth/logout",
		"JwksURI":               "https://hive.fde2e.com/.well-known/jwks.json",
	}
	got := map[string]string{
		"Issuer":                doc.Issuer,
		"AuthorizationEndpoint": doc.AuthorizationEndpoint,
		"TokenEndpoint":         doc.TokenEndpoint,
		"UserinfoEndpoint":      doc.UserinfoEndpoint,
		"RevocationEndpoint":    doc.RevocationEndpoint,
		"IntrospectionEndpoint": doc.IntrospectionEndpoint,
		"EndSessionEndpoint":    doc.EndSessionEndpoint,
		"JwksURI":               doc.JwksURI,
	}
	for field, expected := range want {
		if got[field] != expected {
			t.Errorf("%s = %q, want %q", field, got[field], expected)
		}
	}
	if len(doc.ResponseTypesSupported) != 1 || doc.ResponseTypesSupported[0] != "code" {
		t.Errorf("response types = %v, want [code]", doc.ResponseTypesSupported)
	}
	if len(doc.GrantTypesSupported) != 2 {
		t.Errorf("grant types = %v, want authorization_code+refresh_token", doc.GrantTypesSupported)
	}
	for _, alg := range doc.IDTokenSigningAlgValuesSupported {
		if !IsSupportedAlgorithm(jose.SignatureAlgorithm(alg)) {
			t.Errorf("decorated alg %q is not implemented", alg)
		}
	}
	for _, scope := range doc.ScopesSupported {
		if !containsString(SupportedScopes, scope) {
			t.Errorf("decorated scope %q is not supported", scope)
		}
	}
}

// TestValidateNextPath pins the /login?next= open-redirect rule. The canonical
// implementation lives in the web login form (apps/web/src/components/blocks/
// login-form.tsx safeNextPath); this test keeps the same rule executable on the
// server side so a change to one without the other is caught in review.
func TestValidateNextPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/oauth/authorize/consent?request=abc", "/oauth/authorize/consent?request=abc"},
		{"/cli/authorize?port=1234", "/cli/authorize?port=1234"},
		{"https://evil.example.com/x", ""},
		{"//evil.example.com", ""},
		{"javascript:alert(1)", ""},
		{"/ok\r\nLocation: https://evil", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := validateNextPathForTests(tc.in); got != tc.want {
			t.Errorf("validateNextPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// validateNextPathForTests mirrors the browser rule (see above).
func validateNextPathForTests(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") {
		return ""
	}
	if strings.ContainsAny(value, "\r\n") || len(value) > 1024 {
		return ""
	}
	return value
}

func mustRSA(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	return key
}

func mustEC(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate EC key: %v", err)
	}
	return key
}

func mustPEM(t *testing.T, key any) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal PKCS8: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func mustPublicPEM(t *testing.T) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&mustRSA(t).PublicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}
