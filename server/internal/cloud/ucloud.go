package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/netguard"
	"github.com/jixoai/fde2e-hive/server/internal/ucloudrpc"
)

// fixedTransport is the SSRF-guarded transport for the fixed production
// endpoint (https://api.ucloud.cn): no proxy override and only globally
// routable destinations may be dialed. Test overrides (BaseURL/HTTPClient)
// bypass it because they deliberately target loopback httptest servers.
func fixedTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second, Control: netguard.DialControl}).DialContext
	return transport
}

const (
	ucloudProviderID   = ProviderUCloud
	ucloudProviderName = "UCloud"

	// ucloudULHost describes one page up to 100 instances (API max).
	ucloudPageLimit = 100
	// ucloudMaxPages bounds a single region's pagination (1000 instances).
	ucloudMaxPages = 10
	// ucloudRegionCacheTTL bounds the discovered region list cache.
	ucloudRegionCacheTTL = 5 * time.Minute
)

// UCloudConfig configures the UCloud provider. Production wiring sets keys and
// leaves BaseURL/HTTPClient empty (fixed https://api.ucloud.cn endpoint).
type UCloudConfig struct {
	AccessKeyID     string
	AccessKeySecret string
	// ProjectID is optional (UCLOUD_PROJECT_ID); sub-accounts may need it.
	ProjectID string
	// Regions is an optional explicit region allowlist (UCLOUD_REGIONS).
	// Empty discovers regions through GetRegion.
	Regions []string
	// BaseURL / HTTPClient / Sleep are test-only overrides for the fixed
	// UCloud endpoint and retry wait. Production must leave BaseURL empty.
	BaseURL      string
	HTTPClient   *http.Client
	Sleep        func(ctx context.Context, d time.Duration) error
	RetryBackoff time.Duration
}

// UCloudProvider implements Provider over ucloudrpc.
type UCloudProvider struct {
	cfg    UCloudConfig
	client *ucloudrpc.Client

	regionMu       sync.Mutex
	cachedRegions  []string
	cachedRegionAt time.Time
}

// NewUCloudProvider builds the UCloud provider. When no test override is
// supplied the fixed SSRF-guarded transport is installed.
func NewUCloudProvider(cfg UCloudConfig) *UCloudProvider {
	transportOverride := http.RoundTripper(nil)
	if strings.TrimSpace(cfg.BaseURL) == "" && cfg.HTTPClient == nil {
		transportOverride = fixedTransport()
	}
	return &UCloudProvider{
		cfg: cfg,
		client: ucloudrpc.NewClient(ucloudrpc.Config{
			BaseURL:      cfg.BaseURL,
			PublicKey:    cfg.AccessKeyID,
			PrivateKey:   cfg.AccessKeySecret,
			Transport:    transportOverride,
			HTTPClient:   cfg.HTTPClient,
			Sleep:        cfg.Sleep,
			RetryBackoff: cfg.RetryBackoff,
		}),
	}
}

func (p *UCloudProvider) ID() string   { return ucloudProviderID }
func (p *UCloudProvider) Name() string { return ucloudProviderName }

// Configured reports whether both AccessKey halves are present.
func (p *UCloudProvider) Configured() bool {
	return strings.TrimSpace(p.cfg.AccessKeyID) != "" && strings.TrimSpace(p.cfg.AccessKeySecret) != ""
}

func (p *UCloudProvider) projectID() string { return strings.TrimSpace(p.cfg.ProjectID) }

// Regions returns the configured region list or discovers it via GetRegion
// (cached briefly). Discovery responses may use Regions or the legacy
// RegionSet key and may be encoded as an array or a single object.
func (p *UCloudProvider) Regions(ctx context.Context) ([]string, error) {
	if !p.Configured() {
		return nil, ErrNotConfigured
	}
	if configured := dedupeRegions(p.cfg.Regions); len(configured) > 0 {
		return configured, nil
	}
	p.regionMu.Lock()
	if len(p.cachedRegions) > 0 && time.Since(p.cachedRegionAt) < ucloudRegionCacheTTL {
		cached := append([]string(nil), p.cachedRegions...)
		p.regionMu.Unlock()
		return cached, nil
	}
	p.regionMu.Unlock()

	resp, err := p.client.Call(ctx, "GetRegion", nil)
	if err != nil {
		return nil, p.wrapError(err)
	}
	regions, parseErr := parseUCloudRegions(resp.Raw)
	if parseErr != nil {
		return nil, &Error{Provider: ucloudProviderID, Code: "invalid_response", Message: ErrorMessage("invalid_response")}
	}
	if len(regions) == 0 {
		return nil, &Error{Provider: ucloudProviderID, Code: "invalid_response", Message: ErrorMessage("invalid_response")}
	}
	p.regionMu.Lock()
	p.cachedRegions = append([]string(nil), regions...)
	p.cachedRegionAt = time.Now()
	p.regionMu.Unlock()
	return regions, nil
}

func (p *UCloudProvider) wrapError(err error) error {
	var rpcErr *ucloudrpc.Error
	if errors.As(err, &rpcErr) {
		code := rpcErr.Code
		if code == "" {
			code = "invalid_response"
		}
		msg := rpcErr.Message
		if msg == "" {
			msg = ucloudrpc.ErrorText(code)
		}
		return &Error{Provider: ucloudProviderID, Code: code, Message: msg, Retryable: rpcErr.Retryable}
	}
	return &Error{Provider: ucloudProviderID, Code: "provider_error", Message: ErrorMessage("provider_error")}
}

// ListInstances scans one region for ULightHost and UHost instances. Either
// upstream failure fails the region (the aggregate layer records errors[]).
func (p *UCloudProvider) ListInstances(ctx context.Context, region string) ([]Instance, error) {
	if !p.Configured() {
		return nil, ErrNotConfigured
	}
	region = strings.TrimSpace(region)
	if region == "" {
		return nil, &Error{Provider: ucloudProviderID, Code: "invalid_request", Message: ErrorMessage("invalid_request")}
	}
	ulhost, err := p.listULHostInstances(ctx, region)
	if err != nil {
		return nil, err
	}
	uhost, err := p.listUHostInstances(ctx, region)
	if err != nil {
		return nil, err
	}
	out := make([]Instance, 0, len(ulhost)+len(uhost))
	out = append(out, ulhost...)
	out = append(out, uhost...)
	for i := range out {
		out[i].Provider = ucloudProviderID
		out[i].Region = region
		ensureSlices(&out[i])
	}
	return out, nil
}

func (p *UCloudProvider) listULHostInstances(ctx context.Context, region string) ([]Instance, error) {
	out := make([]Instance, 0)
	for page := 0; page < ucloudMaxPages; page++ {
		params := map[string]string{
			"Region": region,
			"Offset": fmt.Sprintf("%d", page*ucloudPageLimit),
			"Limit":  fmt.Sprintf("%d", ucloudPageLimit),
		}
		if projectID := p.projectID(); projectID != "" {
			params["ProjectId"] = projectID
		}
		resp, err := p.client.Call(ctx, "DescribeULHostInstance", params)
		if err != nil {
			return nil, p.wrapError(err)
		}
		items, total, parseErr := parseUCloudULHostInstances(resp.Raw)
		if parseErr != nil {
			return nil, &Error{Provider: ucloudProviderID, Code: "invalid_response", Message: ErrorMessage("invalid_response")}
		}
		for _, raw := range items {
			out = append(out, raw.toInstance(region))
		}
		if len(items) == 0 || len(out) >= total || len(items) < ucloudPageLimit {
			break
		}
	}
	return out, nil
}

func (p *UCloudProvider) listUHostInstances(ctx context.Context, region string) ([]Instance, error) {
	out := make([]Instance, 0)
	for page := 0; page < ucloudMaxPages; page++ {
		params := map[string]string{
			"Region": region,
			"Offset": fmt.Sprintf("%d", page*ucloudPageLimit),
			"Limit":  fmt.Sprintf("%d", ucloudPageLimit),
		}
		if projectID := p.projectID(); projectID != "" {
			params["ProjectId"] = projectID
		}
		resp, err := p.client.Call(ctx, "DescribeUHostInstance", params)
		if err != nil {
			return nil, p.wrapError(err)
		}
		items, total, parseErr := parseUCloudUHostInstances(resp.Raw)
		if parseErr != nil {
			return nil, &Error{Provider: ucloudProviderID, Code: "invalid_response", Message: ErrorMessage("invalid_response")}
		}
		for _, raw := range items {
			out = append(out, raw.toInstance(region))
		}
		if len(items) == 0 || len(out) >= total || len(items) < ucloudPageLimit {
			break
		}
	}
	return out, nil
}

// Act maps a lifecycle action to the provider action name and executes it.
// Only start/stop/reboot for ulighthost/uhost are implemented; Confirm must be
// true (the HTTP layer already enforces it; this is the defensive second check).
func (p *UCloudProvider) Act(ctx context.Context, in ActInput) error {
	if !p.Configured() {
		return ErrNotConfigured
	}
	if !in.Confirm {
		return &Error{Provider: ucloudProviderID, Code: "confirm_required", Message: ErrorMessage("confirm_required")}
	}
	action, idParam, err := ucloudLifecycleAction(in.Kind, in.Action)
	if err != nil {
		return err
	}
	region := strings.TrimSpace(in.Region)
	instanceID := strings.TrimSpace(in.InstanceID)
	if region == "" || instanceID == "" || len(instanceID) > 128 {
		return &Error{Provider: ucloudProviderID, Code: "invalid_request", Message: ErrorMessage("invalid_request")}
	}
	params := map[string]string{
		"Region": region,
		idParam:  instanceID,
	}
	if projectID := p.projectID(); projectID != "" {
		params["ProjectId"] = projectID
	}
	if _, callErr := p.client.Call(ctx, action, params); callErr != nil {
		return p.wrapError(callErr)
	}
	return nil
}

// ucloudLifecycleAction maps (kind, action) to the UCloud action name and the
// instance id parameter name. Destructive actions never map.
func ucloudLifecycleAction(kind, action string) (string, string, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	action = strings.ToLower(strings.TrimSpace(action))
	switch kind {
	case KindULightHost:
		switch action {
		case ActionStart:
			return "StartULHostInstance", "ULHostId", nil
		case ActionStop:
			return "StopULHostInstance", "ULHostId", nil
		case ActionReboot:
			return "RebootULHostInstance", "ULHostId", nil
		}
		return "", "", &Error{Provider: ucloudProviderID, Code: "action_not_allowed", Message: ErrorMessage("action_not_allowed")}
	case KindUHost:
		switch action {
		case ActionStart:
			return "StartUHostInstance", "UHostId", nil
		case ActionStop:
			return "StopUHostInstance", "UHostId", nil
		case ActionReboot:
			return "RebootUHostInstance", "UHostId", nil
		}
		return "", "", &Error{Provider: ucloudProviderID, Code: "action_not_allowed", Message: ErrorMessage("action_not_allowed")}
	default:
		return "", "", &Error{Provider: ucloudProviderID, Code: "unsupported_kind", Message: ErrorMessage("unsupported_kind")}
	}
}

// ---------------------------------------------------------------------------
// response decoding (array or single-object tolerant)
// ---------------------------------------------------------------------------

// decodeFlexList decodes a JSON list that UCloud may encode as an array, a
// single object, or a wrapper object carrying the list under one of
// wrapperKeys. idOf returns the item identifier (empty for wrappers).
func decodeFlexList[T any](raw json.RawMessage, wrapperKeys []string, idOf func(T) string) ([]T, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	switch trimmed[0] {
	case '[':
		var items []T
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
		return items, nil
	case '{':
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		// Wrapper object: a known list key, or exactly one nested container.
		for _, key := range wrapperKeys {
			if nested, ok := fields[key]; ok {
				return decodeFlexList[T](nested, wrapperKeys, idOf)
			}
		}
		// Single instance object: decode directly when it carries an id.
		var single T
		if err := json.Unmarshal(raw, &single); err == nil && idOf(single) != "" {
			return []T{single}, nil
		}
		// Fallback: recurse into a single nested container value.
		keys := make([]string, 0, len(fields))
		for key := range fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			value := strings.TrimSpace(string(fields[key]))
			if value == "" {
				continue
			}
			if value[0] == '[' || value[0] == '{' {
				if nested, err := decodeFlexList[T](fields[key], wrapperKeys, idOf); err == nil && len(nested) > 0 {
					return nested, nil
				}
			}
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("ucloud: unexpected list encoding")
	}
}

type ucloudIP struct {
	IP     string `json:"IP"`
	Type   string `json:"Type"`
	IPMode string `json:"IPMode"`
}

type ucloudDisk struct {
	DiskType string          `json:"DiskType"`
	Type     string          `json:"Type"`
	IsBoot   json.RawMessage `json:"IsBoot"`
	Size     int             `json:"Size"`
}

func (d ucloudDisk) isBoot() bool {
	typeName := strings.ToLower(strings.TrimSpace(d.Type))
	if typeName == "boot" {
		return true
	}
	raw := strings.TrimSpace(string(d.IsBoot))
	switch strings.ToLower(raw) {
	case `"true"`, "true", `"yes"`, "1":
		return true
	}
	return false
}

type ucloudInstanceFields struct {
	ID         string       `json:"ULHostId"`
	AltID      string       `json:"UHostId"`
	Name       string       `json:"Name"`
	State      string       `json:"State"`
	Zone       string       `json:"Zone"`
	CPU        int          `json:"CPU"`
	Memory     int          `json:"Memory"`
	IPSet      []ucloudIP   `json:"IPSet"`
	DiskSet    []ucloudDisk `json:"DiskSet"`
	CreateTime int64        `json:"CreateTime"`
}

func (f ucloudInstanceFields) instanceID() string {
	if f.ID != "" {
		return f.ID
	}
	return f.AltID
}

func (f ucloudInstanceFields) toInstance(region string, kind string) Instance {
	id := f.instanceID()
	name := strings.TrimSpace(f.Name)
	if name == "" {
		name = id
	}
	privateIPs := make([]string, 0)
	publicIPs := make([]string, 0)
	for _, ip := range f.IPSet {
		addr := strings.TrimSpace(ip.IP)
		if addr == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(ip.Type), "private") || strings.TrimSpace(ip.Type) == "" {
			privateIPs = appendUnique(privateIPs, addr)
		} else {
			publicIPs = appendUnique(publicIPs, addr)
		}
	}
	diskGB, diskType := summarizeDisks(f.DiskSet)
	var createdAt time.Time
	if f.CreateTime > 0 {
		// UCloud CreateTime is a Unix timestamp in seconds.
		createdAt = time.Unix(f.CreateTime, 0).UTC()
	}
	return Instance{
		ID:         id,
		Name:       name,
		Provider:   ucloudProviderID,
		Kind:       kind,
		Region:     region,
		Zone:       f.Zone,
		State:      NormalizeState(f.State),
		PrivateIPs: privateIPs,
		PublicIPs:  publicIPs,
		Specs: Specs{
			CPU:      f.CPU,
			MemoryGb: memoryToGB(f.Memory),
			DiskGb:   diskGB,
			DiskType: diskType,
		},
		CreatedAt: createdAt,
	}
}

type ulhostInstance struct {
	ucloudInstanceFields
}

func (u ulhostInstance) toInstance(region string) Instance {
	u.ucloudInstanceFields.ID = u.instanceID()
	return u.ucloudInstanceFields.toInstance(region, KindULightHost)
}

type uhostInstance struct {
	ucloudInstanceFields
}

func (u uhostInstance) toInstance(region string) Instance {
	u.ucloudInstanceFields.ID = u.instanceID()
	return u.ucloudInstanceFields.toInstance(region, KindUHost)
}

func memoryToGB(memoryMB int) int {
	if memoryMB <= 0 {
		return 0
	}
	// UCloud reports Memory in MB; integral GB values divide evenly, otherwise
	// round up so the UI never understates a plan.
	return (memoryMB + 1023) / 1024
}

func summarizeDisks(disks []ucloudDisk) (int, string) {
	if len(disks) == 0 {
		return 0, ""
	}
	bootIndex := -1
	for i, disk := range disks {
		if disk.isBoot() {
			bootIndex = i
			break
		}
	}
	if bootIndex < 0 {
		total := 0
		diskType := ""
		for _, disk := range disks {
			total += disk.Size
			if diskType == "" {
				diskType = strings.TrimSpace(disk.DiskType)
			}
		}
		return total, diskType
	}
	boot := disks[bootIndex]
	diskType := strings.TrimSpace(boot.DiskType)
	if diskType == "" {
		for _, disk := range disks {
			if v := strings.TrimSpace(disk.DiskType); v != "" {
				diskType = v
				break
			}
		}
	}
	return boot.Size, diskType
}

func appendUnique(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

func parseUCloudULHostInstances(raw json.RawMessage) ([]ulhostInstance, int, error) {
	var top struct {
		TotalCount int             `json:"TotalCount"`
		Sets       json.RawMessage `json:"ULHostInstanceSets"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, 0, err
	}
	keys := []string{"ULHostInstanceSet", "ULHostInstanceSets", "ULHostSet"}
	var items []ulhostInstance
	if len(top.Sets) > 0 {
		decoded, err := decodeFlexList[ulhostInstance](top.Sets, keys, func(u ulhostInstance) string { return u.instanceID() })
		if err != nil {
			return nil, 0, err
		}
		items = decoded
	} else {
		// Some responses place the list directly under another key.
		decoded, err := decodeFlexList[ulhostInstance](raw, keys, func(u ulhostInstance) string { return u.instanceID() })
		if err != nil {
			return nil, 0, err
		}
		items = decoded
	}
	if items == nil {
		items = []ulhostInstance{}
	}
	return items, top.TotalCount, nil
}

func parseUCloudUHostInstances(raw json.RawMessage) ([]uhostInstance, int, error) {
	var top struct {
		TotalCount int             `json:"TotalCount"`
		Set        json.RawMessage `json:"UHostSet"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, 0, err
	}
	keys := []string{"UHostInstanceSet", "UHostSet", "UHostInstanceSets"}
	var items []uhostInstance
	if len(top.Set) > 0 {
		decoded, err := decodeFlexList[uhostInstance](top.Set, keys, func(u uhostInstance) string { return u.instanceID() })
		if err != nil {
			return nil, 0, err
		}
		items = decoded
	} else {
		decoded, err := decodeFlexList[uhostInstance](raw, keys, func(u uhostInstance) string { return u.instanceID() })
		if err != nil {
			return nil, 0, err
		}
		items = decoded
	}
	if items == nil {
		items = []uhostInstance{}
	}
	return items, top.TotalCount, nil
}

type ucloudRegionInfo struct {
	Region string `json:"Region"`
}

// parseUCloudRegions reads the GetRegion response: the current API replies with
// `Regions` (array[RegionInfo]); older shapes use `RegionSet`. Deduplicates
// while preserving first-seen order.
func parseUCloudRegions(raw json.RawMessage) ([]string, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, err
	}
	candidates := make([]string, 0)
	var regionsRaw json.RawMessage
	for _, key := range []string{"Regions", "RegionSet", "RegionInfos"} {
		if value, ok := top[key]; ok && len(value) > 0 {
			regionsRaw = value
			break
		}
	}
	if len(regionsRaw) > 0 {
		infos, err := decodeFlexList[ucloudRegionInfo](regionsRaw, []string{"RegionInfo", "Region"}, func(r ucloudRegionInfo) string { return r.Region })
		if err != nil {
			return nil, err
		}
		for _, info := range infos {
			region := strings.TrimSpace(info.Region)
			if region != "" {
				candidates = append(candidates, region)
			}
		}
	}
	return dedupeRegions(candidates), nil
}
