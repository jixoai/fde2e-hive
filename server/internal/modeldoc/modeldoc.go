// Package modeldoc is Hive's app-neutral model document: a normalized subset
// of Keel's model taxonomy v2 (providers / models / routes), stored on a
// ModelProfile. Hive stores endpoints, credential references, model ids and
// capability tags; consumer apps (Void, Dive) convert it into their own local
// configuration (Keel Provider entries + Bot routes, Dive profile fields).
//
// The vocabulary is deliberately aligned with Keel:
//   - kinds: text | image | video | realtime | decision | tts | asr | embedding | rerank
//   - wire types: openai-chat-completions, openai-responses, anthropic-messages,
//     openai-images, openai-videos, openai-audio-speech, openai-audio-transcriptions,
//     openai-realtime, openai-embeddings, cohere-rerank, demo
//   - access: {type: "api-key", ref|env} | {type: "none"}; credentials are never
//     embedded as literal values (Hive stores them separately, encrypted).
//
// Routes map an app capability role (text, vision, image, video, A) to a
// declared model (`<providerId>/<modelId>`) or an external `vendor:model` spec
// (V1: a vision-capable text model may serve image/video via skills/code).
package modeldoc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// SchemaVersion is the only model document version accepted (alpha zero-compat:
// a v1-shaped document is rejected rather than up-converted).
const SchemaVersion = 2

// Limits mirror the practical size of an account profile (config stays far
// below the 64 KiB request ceiling).
const (
	MaxProviders = 256
	MaxModels    = 1024
)

// KindTokens is the closed model-kind vocabulary in display order.
var KindTokens = []string{"text", "image", "video", "realtime", "decision", "tts", "asr", "embedding", "rerank"}

// RouteTokens are the capability routes an app can bind. Each maps to exactly
// one model kind (vision is a text model whose capabilities input includes image).
var RouteTokens = []string{"text", "vision", "image", "video", "realtime", "decision", "tts", "asr", "embedding", "rerank"}

// Wire types (Keel internal/modelkind vocabulary).
const (
	WireOpenAIChatCompletions    = "openai-chat-completions"
	WireOpenAIResponses          = "openai-responses"
	WireAnthropicMessages        = "anthropic-messages"
	WireOpenAIImages             = "openai-images"
	WireOpenAIVideos             = "openai-videos"
	WireOpenAIAudioSpeech        = "openai-audio-speech"
	WireOpenAIAudioTranscription = "openai-audio-transcriptions"
	WireOpenAIRealtime           = "openai-realtime"
	WireOpenAIEmbeddings         = "openai-embeddings"
	WireCohereRerank             = "cohere-rerank"
	WireDemo                     = "demo"
)

var wireTypes = []string{
	WireOpenAIChatCompletions, WireOpenAIResponses, WireAnthropicMessages,
	WireOpenAIImages, WireOpenAIVideos, WireOpenAIAudioSpeech,
	WireOpenAIAudioTranscription, WireOpenAIRealtime, WireOpenAIEmbeddings,
	WireCohereRerank, WireDemo,
}

// Document is the validated profile config (credentials split out before store).
type Document struct {
	SchemaVersion int               `json:"schemaVersion"`
	Providers     []Provider        `json:"providers"`
	Models        []Model           `json:"models"`
	Routes        map[string]string `json:"routes,omitempty"`
}

// Provider answers how to reach each kind (wire) and how to authenticate (access).
type Provider struct {
	ID           string          `json:"id"`
	Name         string          `json:"name,omitempty"`
	Access       Access          `json:"access"`
	Wire         map[string]Wire `json:"wire"`
	Capabilities ProviderAbility `json:"capabilities,omitempty"`
}

// Access references a credential by indirection; it never holds a literal key.
type Access struct {
	Type string `json:"type"`
	Env  string `json:"env,omitempty"`
	Ref  string `json:"ref,omitempty"`
}

// Wire binds one kind's protocol and endpoint.
type Wire struct {
	Type    string            `json:"type"`
	BaseURL string            `json:"baseUrl,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Job     string            `json:"job,omitempty"`
}

// ProviderAbility is the provider-level fact sheet (kept minimal vs Keel).
type ProviderAbility struct {
	NativeWebSearch bool              `json:"nativeWebSearch,omitempty"`
	Decision        *DecisionProvider `json:"decision,omitempty"`
}

// DecisionProvider is only legal on a provider with a decision wire.
type DecisionProvider struct {
	Adapter         string `json:"adapter,omitempty"`
	ProtocolVersion string `json:"protocolVersion,omitempty"`
}

// Model is one model entry referencing a provider and a closed kind.
type Model struct {
	ID           string         `json:"id"`
	ProviderID   string         `json:"providerId"`
	Name         string         `json:"name,omitempty"`
	Kind         string         `json:"kind"`
	Enabled      *bool          `json:"enabled,omitempty"`
	Capabilities map[string]any `json:"capabilities"`
	Parameters   map[string]any `json:"parameters,omitempty"`
}

var (
	envNamePattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	secretRefPattern = regexp.MustCompile(`^(?:\$\{[A-Za-z_][A-Za-z0-9_]{0,63}\}|(?:env|secret):[A-Za-z_][A-Za-z0-9_]{0,63})$`)
	credNamePattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	tokenPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	aspectRatioRe    = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?:[0-9]+(?:\.[0-9]+)?$`)
	languageRe       = regexp.MustCompile(`^[A-Za-z]{2,3}(?:-[A-Za-z0-9]{2,8})*$`)
	externalSpecRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}:[A-Za-z0-9][A-Za-z0-9._/@+~:-]{0,159}$`)
)

// CredentialNameValid reports whether a credentials map key is a valid
// identifier (env-var style, matching access.ref=secret:<NAME>).
func CredentialNameValid(name string) bool {
	return credNamePattern.MatchString(name)
}

// ParseStrict validates a raw config document (without credentials). Unknown
// fields are rejected at every level so a typo cannot silently become a field.
func ParseStrict(raw []byte) (Document, error) {
	normalized := bytes.TrimSpace(raw)
	if len(normalized) == 0 {
		return Document{}, errors.New("model document: config is required")
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(normalized, &envelope); err != nil {
		return Document{}, fmt.Errorf("model document: %w", err)
	}
	for key := range envelope {
		switch key {
		case "schemaVersion", "providers", "models", "routes":
		default:
			return Document{}, fmt.Errorf("model document: unknown field %q", key)
		}
	}
	versionRaw, ok := envelope["schemaVersion"]
	if !ok {
		return Document{}, errors.New("model document: schemaVersion is required (want 2)")
	}
	var version int
	if err := json.Unmarshal(versionRaw, &version); err != nil {
		return Document{}, errors.New("model document: schemaVersion must be an integer")
	}
	if version != SchemaVersion {
		return Document{}, fmt.Errorf("model document: schemaVersion %d is not supported (want %d)", version, SchemaVersion)
	}
	providersRaw, ok := envelope["providers"]
	if !ok {
		return Document{}, errors.New("model document: providers is required (write [] for an empty provider set)")
	}
	modelsRaw, ok := envelope["models"]
	if !ok {
		return Document{}, errors.New("model document: models is required (write [] for an empty model set)")
	}

	doc := Document{SchemaVersion: SchemaVersion}
	if err := decodeStrict(providersRaw, &doc.Providers); err != nil {
		return Document{}, fmt.Errorf("model document: providers: %w", err)
	}
	if err := decodeStrict(modelsRaw, &doc.Models); err != nil {
		return Document{}, fmt.Errorf("model document: models: %w", err)
	}
	if doc.Providers == nil {
		return Document{}, errors.New("model document: providers is required (write [] for an empty provider set)")
	}
	if doc.Models == nil {
		return Document{}, errors.New("model document: models is required (write [] for an empty model set)")
	}
	if len(doc.Providers) > MaxProviders {
		return Document{}, fmt.Errorf("model document: providers has %d entries (at most %d)", len(doc.Providers), MaxProviders)
	}
	if len(doc.Models) > MaxModels {
		return Document{}, fmt.Errorf("model document: models has %d entries (at most %d)", len(doc.Models), MaxModels)
	}

	routesRaw, hasRoutes := envelope["routes"]
	if hasRoutes && !bytes.Equal(bytes.TrimSpace(routesRaw), []byte("null")) {
		var routes map[string]string
		if err := decodeStrict(routesRaw, &routes); err != nil {
			return Document{}, fmt.Errorf("model document: routes: %w", err)
		}
		if routes == nil {
			return Document{}, errors.New("model document: routes must be an object")
		}
		doc.Routes = routes
	} else if hasRoutes {
		doc.Routes = map[string]string{}
	}

	// Strict per-provider wire decoding: map[string]Wire would otherwise accept
	// unknown fields inside each wire object because encoding/json decodes map
	// values leniently. Re-parse the raw provider array.
	if err := decodeStrictProviderWires(providersRaw, doc.Providers); err != nil {
		return Document{}, err
	}
	// Strict per-model capabilities validation.
	if err := decodeStrictModelCapabilities(modelsRaw, doc.Models); err != nil {
		return Document{}, err
	}

	if err := doc.Validate(); err != nil {
		return Document{}, fmt.Errorf("model document: %w", err)
	}
	return doc, nil
}

func decodeStrictProviderWires(raw []byte, providers []Provider) error {
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return fmt.Errorf("model document: providers: %w", err)
	}
	for i, item := range items {
		if i >= len(providers) {
			break
		}
		wireRaw, ok := item["wire"]
		if !ok {
			continue
		}
		var wireMap map[string]json.RawMessage
		if err := json.Unmarshal(wireRaw, &wireMap); err != nil {
			return fmt.Errorf("model document: providers[%d].wire: %w", i, err)
		}
		for kind, rawWire := range wireMap {
			var wire Wire
			if err := decodeStrict(rawWire, &wire); err != nil {
				return fmt.Errorf("model document: providers[%d].wire.%s: %w", i, kind, err)
			}
			providers[i].Wire[kind] = wire
		}
	}
	return nil
}

func decodeStrictModelCapabilities(raw []byte, models []Model) error {
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return fmt.Errorf("model document: models: %w", err)
	}
	for i, item := range items {
		if i >= len(models) {
			break
		}
		kindRaw, ok := item["kind"]
		if !ok {
			continue // kind validation reports the missing kind
		}
		var kind string
		if err := json.Unmarshal(kindRaw, &kind); err != nil {
			continue
		}
		capRaw, ok := item["capabilities"]
		if !ok {
			continue
		}
		// Decode into a fresh map with strict validation later in Validate via
		// validateCapabilities; re-decoding here rejects unknown field shapes
		// (e.g. non-object capabilities).
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(capRaw, &probe); err != nil {
			return fmt.Errorf("model document: models[%d].capabilities: must be an object", i)
		}
		var caps map[string]any
		if err := json.Unmarshal(capRaw, &caps); err != nil {
			return fmt.Errorf("model document: models[%d].capabilities: %w", i, err)
		}
		models[i].Capabilities = caps
	}
	return nil
}

func decodeStrict(raw []byte, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if decoder.More() {
		return errors.New("unexpected trailing JSON")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("unexpected trailing JSON")
	}
	return nil
}

// Validate checks the whole document (structures, coherence, references).
func (d Document) Validate() error {
	if d.SchemaVersion != SchemaVersion {
		return fmt.Errorf("schemaVersion %d is not supported (want %d)", d.SchemaVersion, SchemaVersion)
	}
	providers := make(map[string]Provider, len(d.Providers))
	for i, provider := range d.Providers {
		if err := provider.Validate(); err != nil {
			return fmt.Errorf("providers[%d]: %w", i, err)
		}
		if _, dup := providers[provider.ID]; dup {
			return fmt.Errorf("providers[%d].id %q is duplicated", i, provider.ID)
		}
		providers[provider.ID] = provider
	}
	models := make(map[string]Model, len(d.Models))
	for i, model := range d.Models {
		if err := model.Validate(); err != nil {
			return fmt.Errorf("models[%d]: %w", i, err)
		}
		provider, ok := providers[model.ProviderID]
		if !ok {
			return fmt.Errorf("models[%d].providerId %q does not match any provider", i, model.ProviderID)
		}
		if _, ok := provider.Wire[model.Kind]; !ok {
			return fmt.Errorf("models[%d].kind %q has no wire on provider %q", i, model.Kind, model.ProviderID)
		}
		key := model.ProviderID + "\x00" + model.ID
		if _, dup := models[key]; dup {
			return fmt.Errorf("models[%d] providerId %q modelId %q is duplicated", i, model.ProviderID, model.ID)
		}
		models[key] = model
	}
	for role, value := range d.Routes {
		if err := ValidateRoute(role, value); err != nil {
			return err
		}
		if err := ResolveRouteValue(role, value, providers, models); err != nil {
			return err
		}
	}
	return nil
}

// ValidateRoute checks a single route role/value shape (no model resolution).
func ValidateRoute(role, value string) error {
	if !routeRoleValid(role) {
		return fmt.Errorf("routes.%s: %q is not a route role (want %s)", role, role, strings.Join(RouteTokens, "|"))
	}
	trimmed := strings.TrimSpace(value)
	if trimmed != value || trimmed == "" {
		return fmt.Errorf("routes.%s: value is required and must not have surrounding whitespace", role)
	}
	for _, r := range trimmed {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("routes.%s: must not contain whitespace or control characters", role)
		}
	}
	if isExternalRouteSpec(trimmed) {
		if !externalSpecRe.MatchString(trimmed) {
			return fmt.Errorf("routes.%s: %q must be <providerId>/<modelId> or a vendor:model spec", role, trimmed)
		}
		return nil
	}
	if strings.Contains(trimmed, "/") {
		return nil // providerId/modelId (resolved in ResolveRouteValue)
	}
	return fmt.Errorf("routes.%s: %q must be <providerId>/<modelId> or a vendor:model spec", role, trimmed)
}

// isExternalRouteSpec reports whether a route value is an external vendor:model
// spec (a colon before any slash), e.g. "openrouter:anthropic/claude-3.5".
func isExternalRouteSpec(value string) bool {
	colon := strings.Index(value, ":")
	if colon <= 0 {
		return false
	}
	slash := strings.Index(value, "/")
	return slash < 0 || colon < slash
}

// ResolveRouteValue resolves a route value against declared providers/models.
// A value containing "/" must name a declared provider and model whose kind
// matches the route role; otherwise it is an external vendor:model spec.
func ResolveRouteValue(role, value string, providers map[string]Provider, models map[string]Model) error {
	if isExternalRouteSpec(value) {
		if !externalSpecRe.MatchString(value) {
			return fmt.Errorf("routes.%s: %q must be <providerId>/<modelId> or a vendor:model spec", role, value)
		}
		return nil
	}
	slash := strings.Index(value, "/")
	if slash < 0 {
		return nil // validated external spec
	}
	providerID := value[:slash]
	modelID := value[slash+1:]
	if providerID == "" || modelID == "" {
		return fmt.Errorf("routes.%s: %q must be <providerId>/<modelId>", role, value)
	}
	if _, ok := providers[providerID]; !ok {
		// Not a declared provider and not shaped like vendor:model: a typo.
		return fmt.Errorf("routes.%s: provider %q is not declared", role, providerID)
	}
	model, ok := models[providerID+"\x00"+modelID]
	if !ok {
		return fmt.Errorf("routes.%s: model %q on provider %q is not declared", role, modelID, providerID)
	}
	if err := RouteKindCompatible(role, model); err != nil {
		return err
	}
	return nil
}

// RouteKindCompatible verifies a model can fill a route role.
func RouteKindCompatible(role string, model Model) error {
	want := routeKind(role)
	if model.Kind != want {
		return fmt.Errorf("route %q requires model kind %q, but %q is %q", role, want, model.ID, model.Kind)
	}
	if role == "vision" && !capabilityInputHas(model.Capabilities, "image") {
		return fmt.Errorf("route \"vision\" requires capabilities.input to include \"image\"")
	}
	return nil
}

func routeRoleValid(role string) bool {
	for _, token := range RouteTokens {
		if role == token {
			return true
		}
	}
	return false
}

func routeKind(role string) string {
	if role == "vision" {
		return "text"
	}
	return role
}

// Provider.Validate checks one provider's fields.
func (p Provider) Validate() error {
	if err := validateIdentifier(p.ID, "id"); err != nil {
		return err
	}
	if p.Name != "" && strings.ContainsAny(p.Name, "\r\n") {
		return errors.New("name must not contain line breaks")
	}
	if len(p.Wire) == 0 {
		return errors.New("wire must declare at least one kind")
	}
	keys := make([]string, 0, len(p.Wire))
	for kind := range p.Wire {
		keys = append(keys, kind)
	}
	sort.Strings(keys)
	for _, rawKind := range keys {
		if !kindValid(rawKind) {
			return fmt.Errorf("wire key %q is not a model kind (want %s)", rawKind, strings.Join(KindTokens, "|"))
		}
		if err := validateWire(rawKind, p.Wire[rawKind]); err != nil {
			return fmt.Errorf("wire.%s: %w", rawKind, err)
		}
	}
	if err := validateAccess(p.Access); err != nil {
		return err
	}
	if p.Capabilities.Decision != nil {
		if _, ok := p.Wire["decision"]; !ok {
			return errors.New("capabilities.decision requires a decision wire")
		}
		if adapter := strings.TrimSpace(p.Capabilities.Decision.Adapter); adapter != "" && !tokenPattern.MatchString(adapter) {
			return fmt.Errorf("capabilities.decision.adapter %q must be a lowercase token", adapter)
		}
		if version := strings.TrimSpace(p.Capabilities.Decision.ProtocolVersion); version != "" && strings.ContainsAny(version, " \t\r\n") {
			return errors.New("capabilities.decision.protocolVersion must not contain whitespace")
		}
	}
	return nil
}

// Validate checks one model's fields (provider coherence is checked by Document.Validate).
func (m Model) Validate() error {
	if err := validateIdentifier(m.ID, "id"); err != nil {
		return err
	}
	if err := validateIdentifier(m.ProviderID, "providerId"); err != nil {
		return err
	}
	if !kindValid(m.Kind) {
		return fmt.Errorf("kind %q is not a model kind (want %s)", m.Kind, strings.Join(KindTokens, "|"))
	}
	if m.Capabilities == nil {
		return errors.New("capabilities is required")
	}
	if err := validateCapabilities(m.Kind, m.Capabilities); err != nil {
		return err
	}
	if m.Parameters != nil {
		if _, err := json.Marshal(m.Parameters); err != nil {
			return errors.New("parameters must be a JSON object")
		}
	}
	return nil
}

func kindValid(kind string) bool {
	for _, token := range KindTokens {
		if kind == token {
			return true
		}
	}
	return false
}

func validateIdentifier(value, field string) error {
	if value == "" {
		return fmt.Errorf("%s is required", field)
	}
	if strings.TrimSpace(value) != value {
		return fmt.Errorf("%s %q must not have surrounding whitespace", field, value)
	}
	if utf8.RuneCountInString(value) > 200 {
		return fmt.Errorf("%s %q is too long (max 200)", field, value)
	}
	for _, r := range value {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("%s %q must not contain whitespace or control characters", field, value)
		}
	}
	return nil
}

func validateAccess(access Access) error {
	if access.Type != strings.TrimSpace(access.Type) {
		return fmt.Errorf("access.type %q must not have surrounding whitespace", access.Type)
	}
	switch access.Type {
	case "api-key":
		if access.Env == "" && access.Ref == "" {
			return errors.New("access.env or access.ref is required for api-key")
		}
		if access.Env != "" && !envNamePattern.MatchString(access.Env) {
			return fmt.Errorf("access.env %q must be an environment variable name, never a credential", access.Env)
		}
		if access.Ref != "" && !secretRefPattern.MatchString(access.Ref) {
			return errors.New("access.ref must be a secret reference (${NAME}, env:NAME, or secret:NAME); literal secrets are not allowed")
		}
	case "none":
		if access.Env != "" || access.Ref != "" {
			return errors.New("access.none must not declare env or ref")
		}
	case "":
		return errors.New("access.type is required (want api-key|none)")
	default:
		return fmt.Errorf("access.type %q is not supported (want api-key|none)", access.Type)
	}
	return nil
}

func validateWire(kind string, wire Wire) error {
	wireType := strings.TrimSpace(wire.Type)
	if wireType == "" {
		return errors.New("type is required")
	}
	if wire.Type != wireType {
		return errors.New("type must not have surrounding whitespace")
	}
	if !wireTypeValid(wireType) {
		return fmt.Errorf("type %q is not supported (want %s)", wireType, strings.Join(wireTypes, "|"))
	}
	allowed := allowedWireTypes(kind)
	ok := false
	for _, candidate := range allowed {
		if wireType == candidate {
			ok = true
			break
		}
	}
	if !ok {
		return fmt.Errorf("type %q is not valid for kind %q (want %s)", wireType, kind, strings.Join(allowed, "|"))
	}
	if wireType != WireDemo {
		if wire.BaseURL == "" {
			return errors.New("baseUrl is required")
		}
		if kind == "realtime" {
			if err := validateBaseURL(wire.BaseURL, "http", "https", "ws", "wss"); err != nil {
				return fmt.Errorf("baseUrl: %w", err)
			}
		} else if err := validateBaseURL(wire.BaseURL, "http", "https"); err != nil {
			return fmt.Errorf("baseUrl: %w", err)
		}
	} else if wire.BaseURL != "" {
		return errors.New("baseUrl is not allowed for the demo wire")
	}
	if err := validateHeaders(wire.Headers); err != nil {
		return err
	}
	switch wireType {
	case WireOpenAIVideos:
		if wire.Job != "async" && wire.Job != "sync" {
			return fmt.Errorf("job is required for %s (want async|sync)", WireOpenAIVideos)
		}
	default:
		if wire.Job != "" {
			return fmt.Errorf("job is only legal for %s", WireOpenAIVideos)
		}
	}
	return nil
}

func wireTypeValid(wireType string) bool {
	for _, token := range wireTypes {
		if token == wireType {
			return true
		}
	}
	return false
}

func allowedWireTypes(kind string) []string {
	switch kind {
	case "text":
		return []string{WireOpenAIChatCompletions, WireOpenAIResponses, WireAnthropicMessages, WireDemo}
	case "image":
		return []string{WireOpenAIImages, WireDemo}
	case "video":
		return []string{WireOpenAIVideos, WireDemo}
	case "realtime":
		return []string{WireOpenAIRealtime, WireDemo}
	case "decision":
		return []string{WireOpenAIChatCompletions, WireOpenAIResponses, WireAnthropicMessages, WireDemo}
	case "tts":
		return []string{WireOpenAIAudioSpeech, WireDemo}
	case "asr":
		return []string{WireOpenAIAudioTranscription, WireDemo}
	case "embedding":
		return []string{WireOpenAIEmbeddings, WireDemo}
	case "rerank":
		return []string{WireCohereRerank, WireDemo}
	default:
		return []string{WireDemo}
	}
}

func validateBaseURL(raw string, schemes ...string) error {
	if strings.TrimSpace(raw) != raw {
		return errors.New("must not have surrounding whitespace")
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return errors.New("must not contain whitespace")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return err
	}
	allowed := false
	for _, scheme := range schemes {
		if strings.EqualFold(parsed.Scheme, scheme) {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Errorf("must use %s", strings.Join(schemes, " or "))
	}
	if parsed.Host == "" {
		return errors.New("must include a host")
	}
	if parsed.User != nil {
		return errors.New("must not embed credentials; use access")
	}
	if err := validateBaseURLQuery(parsed); err != nil {
		return err
	}
	return nil
}

// baseUrlQuerySecretSegments are the query-parameter name tokens that indicate
// an inline credential (API key, token, signature, ...). Plain `api-version`
// style parameters are not affected.
var baseUrlQuerySecretSegments = map[string]bool{
	"key":         true,
	"apikey":      true,
	"token":       true,
	"secret":      true,
	"sig":         true,
	"signature":   true,
	"password":    true,
	"passwd":      true,
	"credential":  true,
	"credentials": true,
	"auth":        true,
}

func validateBaseURLQuery(parsed *url.URL) error {
	if parsed.RawQuery == "" {
		return nil
	}
	query := parsed.Query()
	names := make([]string, 0, len(query))
	for name := range query {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		lower := strings.ToLower(name)
		segments := strings.FieldsFunc(lower, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
		})
		normalized := strings.Join(segments, "")
		looksSecret := false
		for _, segment := range segments {
			if baseUrlQuerySecretSegments[segment] {
				looksSecret = true
				break
			}
		}
		if !looksSecret {
			// camelCase / concatenated names such as apiKey, authToken, access_key.
			for _, token := range []string{"apikey", "authtoken", "accesstoken", "accesskey", "secretkey", "privatekey", "clientsecret"} {
				if normalized == token || (strings.HasPrefix(normalized, token) && len(normalized) > len(token)) {
					looksSecret = true
					break
				}
			}
		}
		if looksSecret {
			return fmt.Errorf("baseUrl query parameter %q must not carry a credential; use access", name)
		}
	}
	return nil
}

// headerSecretNameSegments are the header-name fragments that indicate an
// authentication/credential header. Names are split on any non-alphanumeric
// separator, so X-Auth-Token, X-Goog-Key and X_API_KEY are all rejected.
var headerSecretNameSegments = map[string]bool{
	"authorization": true,
	"auth":          true,
	"cookie":        true,
	"token":         true,
	"secret":        true,
	"password":      true,
	"passwd":        true,
	"credential":    true,
	"credentials":   true,
	"signature":     true,
	"sig":           true,
	"key":           true,
	"apikey":        true,
	"bearer":        true,
}

// credentialValuePrefixes match common literal secret formats that must never
// appear in a header value (defense in depth for custom header names).
var credentialValuePrefixes = []string{
	"sk-", "sk_", "pk_", "rk_", "ghp_", "gho_", "ghu_", "ghs_", "github_pat_",
	"glpat-", "xoxb-", "xoxp-", "xoxa-", "xoxr-", "AKIA", "ASIA", "AIza",
	"eyJ", "nvapi-", "hf_", "gsk_",
}

func headerLooksLikeSecret(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "bearer ") ||
		strings.HasPrefix(strings.ToLower(trimmed), "basic ") {
		return true
	}
	for _, prefix := range credentialValuePrefixes {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	// JWT-shaped value: three dot-separated base64url segments.
	if strings.Count(trimmed, ".") == 2 && !strings.ContainsAny(trimmed, " \t") {
		parts := strings.Split(trimmed, ".")
		if len(parts[0]) >= 8 && len(parts[1]) >= 8 && len(parts[2]) >= 8 {
			jwtLike := true
			for _, part := range parts {
				for _, r := range part {
					if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
						jwtLike = false
						break
					}
				}
				if !jwtLike {
					break
				}
			}
			if jwtLike {
				return true
			}
		}
	}
	return false
}

func validateHeaders(headers map[string]string) error {
	for name, value := range headers {
		if strings.TrimSpace(name) == "" {
			return errors.New("headers contains an empty header name")
		}
		if strings.ContainsAny(name, " \t\r\n:") {
			return fmt.Errorf("headers name %q is invalid", name)
		}
		if strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("headers[%q] must not contain line breaks", name)
		}
		if headerNameLooksCredential(name) {
			if value != "" {
				return fmt.Errorf("headers[%q] must not carry a credential; use access", name)
			}
		}
		if headerLooksLikeSecret(value) {
			return fmt.Errorf("headers[%q] value looks like a credential; use access", name)
		}
	}
	return nil
}

// headerNameLooksCredential rejects common auth header names (Authorization,
// X-API-Key, X-Auth-Token, X-Goog-Key, Cookie, ...) so a custom header cannot
// smuggle a plaintext key into stored config.
func headerNameLooksCredential(name string) bool {
	segments := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
	normalized := strings.Join(segments, "")
	if normalized == "" {
		return false
	}
	if headerSecretNameSegments[normalized] {
		return true
	}
	for _, segment := range segments {
		if headerSecretNameSegments[segment] {
			return true
		}
	}
	// "apikey" appears in single-token names like X-ApiKey, XAPIKEY.
	return strings.Contains(normalized, "apikey") || strings.Contains(normalized, "secretkey")
}

// ValidateCredentialsRefs ensures every provider api-key access that references
// a Hive-stored credential (`secret:NAME`) has that name present in secrets.
func ValidateCredentialsRefs(doc Document, secrets map[string]string) error {
	for i, provider := range doc.Providers {
		if provider.Access.Type != "api-key" || provider.Access.Ref == "" {
			continue
		}
		if !strings.HasPrefix(provider.Access.Ref, "secret:") {
			continue
		}
		name := strings.TrimPrefix(provider.Access.Ref, "secret:")
		if _, ok := secrets[name]; !ok {
			return fmt.Errorf("providers[%d].access.ref references secret:%s but credentials.%s is missing", i, name, name)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// capability validation (mirrors Keel internal/modelkind rule shapes)
// ---------------------------------------------------------------------------

const (
	maxTokenLimit         = 100000000
	maxResolutionSide     = 16384
	maxImageOutputs       = 256
	maxVideoSeconds       = 600
	maxDecisionQuestions  = 4096
	maxDecisionOptions    = 4096
	maxEmbeddingDims      = 100000
	maxRerankDocuments    = 1000000
	minSampleRateHz       = 8000
	maxSampleRateHz       = 192000
	maxVideoFPS           = 240
	maxRealtimeChannelsV2 = 2
)

var (
	modalities      = []string{"text", "image", "video", "audio", "pdf"}
	reasoningLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
	audioEncodings  = []string{"pcm16", "pcm24", "pcm32", "opus", "g711_ulaw", "g711_alaw"}
)

func validateCapabilities(kind string, caps map[string]any) error {
	switch kind {
	case "text":
		return validateTextCaps(caps)
	case "image":
		return validateImageCaps(caps)
	case "video":
		return validateVideoCaps(caps)
	case "realtime":
		return validateRealtimeCaps(caps)
	case "decision":
		return validateDecisionCaps(caps)
	case "tts":
		return validateTTSCaps(caps)
	case "asr":
		return validateASRCaps(caps)
	case "embedding":
		return validateEmbeddingCaps(caps)
	case "rerank":
		return validateRerankCaps(caps)
	default:
		return fmt.Errorf("kind %q is not a model kind", kind)
	}
}

func rejectUnknown(caps map[string]any, allowed ...string) error {
	allow := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		allow[key] = true
	}
	keys := make([]string, 0, len(caps))
	for key := range caps {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !allow[key] {
			return fmt.Errorf("capabilities: unknown field %q", key)
		}
	}
	return nil
}

func validateTextCaps(caps map[string]any) error {
	if err := rejectUnknown(caps, "input", "contextWindow", "maxOutputTokens", "toolCall", "structuredOutput", "reasoning"); err != nil {
		return err
	}
	input, err := modalityField(caps, "input", true)
	if err != nil {
		return err
	}
	if !hasString(input, "text") {
		return errors.New("capabilities.input must include \"text\"")
	}
	if err := intField(caps, "contextWindow", 0, maxTokenLimit); err != nil {
		return err
	}
	if err := intField(caps, "maxOutputTokens", 0, maxTokenLimit); err != nil {
		return err
	}
	if err := boolField(caps, "toolCall"); err != nil {
		return err
	}
	if err := boolField(caps, "structuredOutput"); err != nil {
		return err
	}
	if raw, ok := caps["reasoning"]; ok && raw != nil {
		obj, ok := raw.(map[string]any)
		if !ok {
			return errors.New("capabilities.reasoning must be an object")
		}
		if err := rejectUnknown(obj, "levels", "default"); err != nil {
			return fmt.Errorf("capabilities.reasoning: %w", err)
		}
		levels, ok := obj["levels"].([]any)
		if !ok || len(levels) == 0 {
			return errors.New("capabilities.reasoning.levels must declare at least one level")
		}
		seen := map[string]bool{}
		for i, item := range levels {
			level, ok := item.(string)
			if !ok || !hasString(reasoningLevels, level) {
				return fmt.Errorf("capabilities.reasoning.levels[%d] is not a runtime reasoning level", i)
			}
			if seen[level] {
				return fmt.Errorf("capabilities.reasoning.levels[%d] %q is duplicated", i, level)
			}
			seen[level] = true
		}
		if def, ok := obj["default"]; ok && def != nil {
			value, ok := def.(string)
			if !ok || !seen[value] {
				return errors.New("capabilities.reasoning.default must be one of reasoning.levels")
			}
		}
	}
	return nil
}

func validateImageCaps(caps map[string]any) error {
	if err := rejectUnknown(caps, "input", "resolutions", "aspectRatios", "maxImages", "referenceImage", "outputFormats", "seed"); err != nil {
		return err
	}
	input, err := modalityField(caps, "input", true)
	if err != nil {
		return err
	}
	if !hasString(input, "text") {
		return errors.New("capabilities.input must include \"text\"")
	}
	if err := resolutionsField(caps); err != nil {
		return err
	}
	if err := aspectRatiosField(caps); err != nil {
		return err
	}
	if err := intField(caps, "maxImages", 0, maxImageOutputs); err != nil {
		return err
	}
	if err := boolField(caps, "referenceImage"); err != nil {
		return err
	}
	if err := boolField(caps, "seed"); err != nil {
		return err
	}
	return tokenListField(caps, "outputFormats")
}

func validateVideoCaps(caps map[string]any) error {
	if err := rejectUnknown(caps, "input", "resolutions", "durationsSeconds", "fps", "referenceImage", "firstFrame", "lastFrame", "audioTrack", "outputFormats"); err != nil {
		return err
	}
	input, err := modalityField(caps, "input", true)
	if err != nil {
		return err
	}
	if !hasString(input, "text") {
		return errors.New("capabilities.input must include \"text\"")
	}
	if err := resolutionsField(caps); err != nil {
		return err
	}
	if raw, ok := caps["durationsSeconds"]; ok && raw != nil {
		obj, ok := raw.(map[string]any)
		if !ok {
			return errors.New("capabilities.durationsSeconds must be an object")
		}
		if err := rejectUnknown(obj, "minSeconds", "maxSeconds"); err != nil {
			return fmt.Errorf("capabilities.durationsSeconds: %w", err)
		}
		minSec, err := numberValue(obj["minSeconds"], "durationsSeconds.minSeconds")
		if err != nil {
			return err
		}
		maxSec, err := numberValue(obj["maxSeconds"], "durationsSeconds.maxSeconds")
		if err != nil {
			return err
		}
		if minSec <= 0 || maxSec <= 0 {
			return errors.New("capabilities.durationsSeconds minSeconds and maxSeconds must be positive")
		}
		if minSec > maxSec {
			return errors.New("capabilities.durationsSeconds minSeconds must not exceed maxSeconds")
		}
		if maxSec > maxVideoSeconds {
			return fmt.Errorf("capabilities.durationsSeconds maxSeconds must not exceed %d", maxVideoSeconds)
		}
	}
	if raw, ok := caps["fps"]; ok && raw != nil {
		list, ok := raw.([]any)
		if !ok {
			return errors.New("capabilities.fps must be an array")
		}
		seen := map[int]bool{}
		for i, item := range list {
			value, ok := item.(float64)
			if !ok || value != float64(int(value)) || int(value) <= 0 || int(value) > maxVideoFPS {
				return fmt.Errorf("capabilities.fps[%d] must be between 1 and %d", i, maxVideoFPS)
			}
			fps := int(value)
			if seen[fps] {
				return fmt.Errorf("capabilities.fps[%d] %d is duplicated", i, fps)
			}
			seen[fps] = true
		}
	}
	for _, field := range []string{"referenceImage", "firstFrame", "lastFrame", "audioTrack"} {
		if err := boolField(caps, field); err != nil {
			return err
		}
	}
	return tokenListField(caps, "outputFormats")
}

func validateRealtimeCaps(caps map[string]any) error {
	if err := rejectUnknown(caps, "input", "output", "sampleRatesHz", "channels", "encodings", "vad", "duplex", "interruption", "textFallback", "toolCall"); err != nil {
		return err
	}
	input, err := modalityField(caps, "input", true, "text", "audio")
	if err != nil {
		return err
	}
	if !hasString(input, "audio") {
		return errors.New("capabilities.input must include \"audio\"")
	}
	output, err := modalityField(caps, "output", true, "text", "audio")
	if err != nil {
		return err
	}
	if !hasString(output, "audio") {
		return errors.New("capabilities.output must include \"audio\"")
	}
	if err := sampleRatesField(caps); err != nil {
		return err
	}
	if raw, ok := caps["channels"]; ok && raw != nil {
		value, ok := raw.(float64)
		if !ok || value != float64(int(value)) || int(value) < 1 || int(value) > maxRealtimeChannelsV2 {
			return fmt.Errorf("capabilities.channels must be between 1 and %d", maxRealtimeChannelsV2)
		}
	}
	if raw, ok := caps["encodings"]; ok && raw != nil {
		list, ok := raw.([]any)
		if !ok {
			return errors.New("capabilities.encodings must be an array")
		}
		seen := map[string]bool{}
		for i, item := range list {
			value, ok := item.(string)
			if !ok || !hasString(audioEncodings, value) {
				return fmt.Errorf("capabilities.encodings[%d] is not a known audio encoding", i)
			}
			if seen[value] {
				return fmt.Errorf("capabilities.encodings[%d] %q is duplicated", i, value)
			}
			seen[value] = true
		}
	}
	for _, field := range []string{"vad", "duplex", "interruption", "textFallback", "toolCall"} {
		if err := boolField(caps, field); err != nil {
			return err
		}
	}
	return nil
}

func validateDecisionCaps(caps map[string]any) error {
	if err := rejectUnknown(caps, "input", "maxQuestions", "maxOptions", "allowScores", "maxOutputTokens"); err != nil {
		return err
	}
	if _, err := modalityField(caps, "input", true); err != nil {
		return err
	}
	if err := intField(caps, "maxQuestions", 0, maxDecisionQuestions); err != nil {
		return err
	}
	if err := intField(caps, "maxOptions", 0, maxDecisionOptions); err != nil {
		return err
	}
	if err := intField(caps, "maxOutputTokens", 0, maxTokenLimit); err != nil {
		return err
	}
	return boolField(caps, "allowScores")
}

func validateTTSCaps(caps map[string]any) error {
	if err := rejectUnknown(caps, "voices", "formats", "sampleRatesHz", "languages", "streaming"); err != nil {
		return err
	}
	if raw, ok := caps["voices"]; ok && raw != nil {
		list, ok := raw.([]any)
		if !ok {
			return errors.New("capabilities.voices must be an array")
		}
		seen := map[string]bool{}
		for i, item := range list {
			value, ok := item.(string)
			if !ok || strings.TrimSpace(value) == "" || strings.TrimSpace(value) != value || strings.ContainsAny(value, "\r\n") {
				return fmt.Errorf("capabilities.voices[%d] must be a non-empty single-line string", i)
			}
			if seen[value] {
				return fmt.Errorf("capabilities.voices[%d] %q is duplicated", i, value)
			}
			seen[value] = true
		}
	}
	if err := tokenListField(caps, "formats"); err != nil {
		return err
	}
	if err := sampleRatesField(caps); err != nil {
		return err
	}
	if err := languagesField(caps); err != nil {
		return err
	}
	return boolField(caps, "streaming")
}

func validateASRCaps(caps map[string]any) error {
	if err := rejectUnknown(caps, "formats", "sampleRatesHz", "languages", "streaming", "diarization", "timestamps"); err != nil {
		return err
	}
	if err := tokenListField(caps, "formats"); err != nil {
		return err
	}
	if err := sampleRatesField(caps); err != nil {
		return err
	}
	if err := languagesField(caps); err != nil {
		return err
	}
	for _, field := range []string{"streaming", "diarization", "timestamps"} {
		if err := boolField(caps, field); err != nil {
			return err
		}
	}
	return nil
}

func validateEmbeddingCaps(caps map[string]any) error {
	if err := rejectUnknown(caps, "input", "dimensions", "maxInputTokens"); err != nil {
		return err
	}
	if _, err := modalityField(caps, "input", true); err != nil {
		return err
	}
	raw, ok := caps["dimensions"]
	if !ok {
		return errors.New("capabilities.dimensions is required")
	}
	value, ok := raw.(float64)
	if !ok || value != float64(int(value)) || int(value) <= 0 || int(value) > maxEmbeddingDims {
		return fmt.Errorf("capabilities.dimensions must be a positive integer at most %d", maxEmbeddingDims)
	}
	return intField(caps, "maxInputTokens", 0, maxTokenLimit)
}

func validateRerankCaps(caps map[string]any) error {
	if err := rejectUnknown(caps, "input", "maxDocuments", "maxQueryTokens", "scores"); err != nil {
		return err
	}
	if _, err := modalityField(caps, "input", true); err != nil {
		return err
	}
	if err := intField(caps, "maxDocuments", 0, maxRerankDocuments); err != nil {
		return err
	}
	if err := intField(caps, "maxQueryTokens", 0, maxTokenLimit); err != nil {
		return err
	}
	return boolField(caps, "scores")
}

// ---------------------------------------------------------------------------
// capability field helpers
// ---------------------------------------------------------------------------

func modalityField(caps map[string]any, field string, required bool, allowed ...string) ([]string, error) {
	raw, ok := caps[field]
	if !ok || raw == nil {
		if required {
			return nil, fmt.Errorf("capabilities.%s must declare at least one modality", field)
		}
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("capabilities.%s must be an array", field)
	}
	if len(list) == 0 && required {
		return nil, fmt.Errorf("capabilities.%s must declare at least one modality", field)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(list))
	for i, item := range list {
		value, ok := item.(string)
		if !ok || !hasString(modalities, value) {
			return nil, fmt.Errorf("capabilities.%s[%d] is not a modality (want %s)", field, i, strings.Join(modalities, "|"))
		}
		if len(allowed) > 0 && !hasString(allowed, value) {
			return nil, fmt.Errorf("capabilities.%s[%d] %q is not allowed for this kind (allowed: %s)", field, i, value, strings.Join(allowed, "|"))
		}
		if seen[value] {
			return nil, fmt.Errorf("capabilities.%s[%d] %q is duplicated", field, i, value)
		}
		seen[value] = true
		out = append(out, value)
	}
	return out, nil
}

func capabilityInputHas(caps map[string]any, want string) bool {
	raw, ok := caps["input"].([]any)
	if !ok {
		return false
	}
	for _, item := range raw {
		if value, ok := item.(string); ok && value == want {
			return true
		}
	}
	return false
}

func hasString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func intField(caps map[string]any, field string, min, max int) error {
	raw, ok := caps[field]
	if !ok || raw == nil {
		return nil
	}
	value, ok := raw.(float64)
	if !ok || value != float64(int(value)) {
		return fmt.Errorf("capabilities.%s must be an integer", field)
	}
	n := int(value)
	if n < min || n > max {
		return fmt.Errorf("capabilities.%s must be between %d and %d", field, min, max)
	}
	return nil
}

func boolField(caps map[string]any, field string) error {
	raw, ok := caps[field]
	if !ok || raw == nil {
		return nil
	}
	if _, ok := raw.(bool); !ok {
		return fmt.Errorf("capabilities.%s must be a boolean", field)
	}
	return nil
}

func numberValue(raw any, field string) (float64, error) {
	value, ok := raw.(float64)
	if !ok {
		return 0, fmt.Errorf("capabilities.%s must be a number", field)
	}
	return value, nil
}

func resolutionsField(caps map[string]any) error {
	raw, ok := caps["resolutions"]
	if !ok || raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return errors.New("capabilities.resolutions must be an array")
	}
	seen := map[[2]int]bool{}
	for i, item := range list {
		obj, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("capabilities.resolutions[%d] must be an object", i)
		}
		if err := rejectUnknown(obj, "width", "height"); err != nil {
			return fmt.Errorf("capabilities.resolutions[%d]: %w", i, err)
		}
		w, err := numberValue(obj["width"], fmt.Sprintf("resolutions[%d].width", i))
		if err != nil {
			return err
		}
		h, err := numberValue(obj["height"], fmt.Sprintf("resolutions[%d].height", i))
		if err != nil {
			return err
		}
		wi, hi := int(w), int(h)
		if w != float64(wi) || h != float64(hi) || wi <= 0 || hi <= 0 {
			return fmt.Errorf("capabilities.resolutions[%d] width and height must be positive integers", i)
		}
		if wi > maxResolutionSide || hi > maxResolutionSide {
			return fmt.Errorf("capabilities.resolutions[%d] width and height must be at most %d", i, maxResolutionSide)
		}
		key := [2]int{wi, hi}
		if seen[key] {
			return fmt.Errorf("capabilities.resolutions[%d] %dx%d is duplicated", i, wi, hi)
		}
		seen[key] = true
	}
	return nil
}

func aspectRatiosField(caps map[string]any) error {
	raw, ok := caps["aspectRatios"]
	if !ok || raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return errors.New("capabilities.aspectRatios must be an array")
	}
	seen := map[string]bool{}
	for i, item := range list {
		value, ok := item.(string)
		if !ok || !aspectRatioRe.MatchString(value) {
			return fmt.Errorf("capabilities.aspectRatios[%d] must be a ratio like 16:9", i)
		}
		if seen[value] {
			return fmt.Errorf("capabilities.aspectRatios[%d] %q is duplicated", i, value)
		}
		seen[value] = true
	}
	return nil
}

func sampleRatesField(caps map[string]any) error {
	raw, ok := caps["sampleRatesHz"]
	if !ok || raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return errors.New("capabilities.sampleRatesHz must be an array")
	}
	seen := map[int]bool{}
	for i, item := range list {
		value, ok := item.(float64)
		if !ok || value != float64(int(value)) || int(value) < minSampleRateHz || int(value) > maxSampleRateHz {
			return fmt.Errorf("capabilities.sampleRatesHz[%d] must be between %d and %d", i, minSampleRateHz, maxSampleRateHz)
		}
		rate := int(value)
		if seen[rate] {
			return fmt.Errorf("capabilities.sampleRatesHz[%d] %d is duplicated", i, rate)
		}
		seen[rate] = true
	}
	return nil
}

func languagesField(caps map[string]any) error {
	raw, ok := caps["languages"]
	if !ok || raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return errors.New("capabilities.languages must be an array")
	}
	seen := map[string]bool{}
	for i, item := range list {
		value, ok := item.(string)
		if !ok || !languageRe.MatchString(value) {
			return fmt.Errorf("capabilities.languages[%d] must be a language tag like zh-CN", i)
		}
		if seen[value] {
			return fmt.Errorf("capabilities.languages[%d] %q is duplicated", i, value)
		}
		seen[value] = true
	}
	return nil
}

func tokenListField(caps map[string]any, field string) error {
	raw, ok := caps[field]
	if !ok || raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return fmt.Errorf("capabilities.%s must be an array", field)
	}
	seen := map[string]bool{}
	for i, item := range list {
		value, ok := item.(string)
		if !ok || !tokenPattern.MatchString(value) {
			return fmt.Errorf("capabilities.%s[%d] must be a lowercase token of letters, digits, '.', '_' or '-'", field, i)
		}
		if seen[value] {
			return fmt.Errorf("capabilities.%s[%d] %q is duplicated", field, i, value)
		}
		seen[value] = true
	}
	return nil
}
