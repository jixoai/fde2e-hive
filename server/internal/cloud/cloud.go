// Package cloud provides a provider-neutral read/inventory and lifecycle
// contract for cloud virtual machines (V1: UCloud ULightHost + UHost).
//
// Providers are discovered per region; the aggregate layer fans out with a
// bounded worker pool (4–6), marks partial region failures in errors[] without
// failing the whole scan, and every provider failure keeps a stable error code
// and fixed user-facing text (never the upstream Message).
package cloud

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Provider identifiers.
const (
	ProviderUCloud = "ucloud"
)

// Instance kinds.
const (
	KindULightHost = "ulighthost"
	KindUHost      = "uhost"
)

// Normalized instance states.
const (
	StateRunning  = "running"
	StateStopped  = "stopped"
	StateStarting = "starting"
	StateStopping = "stopping"
	StateUnknown  = "unknown"
)

// Lifecycle actions (V1: non-destructive only).
const (
	ActionStart  = "start"
	ActionStop   = "stop"
	ActionReboot = "reboot"
)

// DefaultConcurrency is the bounded per-scan region fan-out.
const DefaultConcurrency = 5

// ErrUnsupported means the provider does not implement that resource kind or
// lifecycle action.
var ErrUnsupported = errors.New("cloud: unsupported")

// ErrNotConfigured means the provider has no usable credentials.
var ErrNotConfigured = errors.New("cloud: not configured")

// Error is a provider failure with a stable code and fixed user-facing text.
type Error struct {
	Provider string
	Code     string
	Message  string
	// Retryable marks transient upstream failures (retry policy is provider
	// specific; the aggregate layer only surfaces the code).
	Retryable bool
}

func (e *Error) Error() string {
	return fmt.Sprintf("cloud %s %s: %s", e.Provider, e.Code, e.Message)
}

// Specs describes an instance's normalized compute/disk shape.
type Specs struct {
	CPU      int    `json:"cpu"`
	MemoryGb int    `json:"memoryGb"`
	DiskGb   int    `json:"diskGb"`
	DiskType string `json:"diskType"`
}

// Instance is the provider-neutral DTO returned to the admin console.
type Instance struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Provider   string    `json:"provider"`
	Kind       string    `json:"kind"`
	Region     string    `json:"region"`
	Zone       string    `json:"zone"`
	State      string    `json:"state"`
	PrivateIPs []string  `json:"privateIps"`
	PublicIPs  []string  `json:"publicIps"`
	Specs      Specs     `json:"specs"`
	CreatedAt  time.Time `json:"createdAt"`
}

// RegionError records one region's failed scan.
type RegionError struct {
	Region string `json:"region"`
	Code   string `json:"code"`
}

// Inventory is the aggregated list result across regions.
type Inventory struct {
	Items          []Instance    `json:"items"`
	ScannedRegions int           `json:"scannedRegions"`
	Errors         []RegionError `json:"errors"`
}

// ActInput is one lifecycle request. Confirm is enforced at the HTTP layer;
// the provider accepts it as a defensive second check.
type ActInput struct {
	Kind       string
	Region     string
	InstanceID string
	Action     string
	Confirm    bool
}

// Provider is the provider-neutral contract.
type Provider interface {
	// ID returns the provider identifier (e.g. "ucloud").
	ID() string
	// Name returns the display name.
	Name() string
	// Configured reports whether usable credentials are configured.
	Configured() bool
	// Regions returns the regions to scan (discovered or configured).
	Regions(ctx context.Context) ([]string, error)
	// ListInstances returns the instances in one region.
	ListInstances(ctx context.Context, region string) ([]Instance, error)
	// Act executes one lifecycle action.
	Act(ctx context.Context, in ActInput) error
}

// NormalizeState maps a provider state string to the DTO vocabulary.
func NormalizeState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "running":
		return StateRunning
	case "stopped":
		return StateStopped
	case "starting", "rebooting", "initializing":
		return StateStarting
	case "stopping", "shutdown", "powering off":
		return StateStopping
	default:
		return StateUnknown
	}
}

// AggregateOptions tunes one aggregated scan.
type AggregateOptions struct {
	// Concurrency bounds the per-region fan-out (default DefaultConcurrency).
	Concurrency int
	// Regions overrides discovery when non-empty (e.g. UCLOUD_REGIONS).
	Regions []string
}

// AggregateResult is the aggregate layer's outcome, including the total count
// of scanned regions (discovery failures counted when discovery failed).
type AggregateResult struct {
	Inventory
}

// Aggregate scans every region of provider with a bounded worker pool. A
// single region's failure is recorded in errors[] and never aborts the scan;
// discovery failure returns the error (regions could not be determined).
func Aggregate(ctx context.Context, p Provider, opts AggregateOptions) (*Inventory, error) {
	if p == nil {
		return nil, &Error{Provider: "", Code: "invalid_request", Message: "云服务提供方未配置"}
	}
	if !p.Configured() {
		return nil, ErrNotConfigured
	}
	regions := opts.Regions
	if len(regions) == 0 {
		discovered, err := p.Regions(ctx)
		if err != nil {
			return nil, err
		}
		regions = discovered
	}
	regions = dedupeRegions(regions)
	inv := &Inventory{
		Items:          make([]Instance, 0),
		ScannedRegions: len(regions),
		Errors:         make([]RegionError, 0),
	}
	if len(regions) == 0 {
		return inv, nil
	}
	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = DefaultConcurrency
	}
	if concurrency > len(regions) {
		concurrency = len(regions)
	}
	type regionOutcome struct {
		region  string
		items   []Instance
		errCode string
	}
	outcomes := make([]regionOutcome, len(regions))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, region := range regions {
		wg.Add(1)
		go func(index int, region string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			outcome := regionOutcome{region: region}
			items, err := p.ListInstances(ctx, region)
			if err != nil {
				outcome.errCode = errorCode(err)
			} else {
				outcome.items = items
			}
			outcomes[index] = outcome
		}(i, region)
	}
	wg.Wait()
	for _, outcome := range outcomes {
		if outcome.errCode != "" {
			inv.Errors = append(inv.Errors, RegionError{Region: outcome.region, Code: outcome.errCode})
			continue
		}
		for _, item := range outcome.items {
			if item.Region == "" {
				item.Region = outcome.region
			}
			if item.Provider == "" {
				item.Provider = p.ID()
			}
			ensureSlices(&item)
			inv.Items = append(inv.Items, item)
		}
	}
	sort.SliceStable(inv.Items, func(i, j int) bool {
		if inv.Items[i].Region != inv.Items[j].Region {
			return inv.Items[i].Region < inv.Items[j].Region
		}
		if inv.Items[i].Kind != inv.Items[j].Kind {
			return inv.Items[i].Kind < inv.Items[j].Kind
		}
		return inv.Items[i].ID < inv.Items[j].ID
	})
	sort.SliceStable(inv.Errors, func(i, j int) bool { return inv.Errors[i].Region < inv.Errors[j].Region })
	return inv, nil
}

func dedupeRegions(regions []string) []string {
	seen := make(map[string]struct{}, len(regions))
	out := make([]string, 0, len(regions))
	for _, raw := range regions {
		region := strings.TrimSpace(raw)
		if region == "" {
			continue
		}
		if _, ok := seen[region]; ok {
			continue
		}
		seen[region] = struct{}{}
		out = append(out, region)
	}
	return out
}

func ensureSlices(item *Instance) {
	if item.PrivateIPs == nil {
		item.PrivateIPs = []string{}
	}
	if item.PublicIPs == nil {
		item.PublicIPs = []string{}
	}
}

// errorCode extracts the stable code from a provider error. Unknown errors
// collapse to "provider_error" so upstream text never reaches clients.
func errorCode(err error) string {
	var cloudErr *Error
	if errors.As(err, &cloudErr) && cloudErr.Code != "" {
		return cloudErr.Code
	}
	return "provider_error"
}

// ErrorCode is exported for the HTTP layer.
func ErrorCode(err error) string { return errorCode(err) }

// ErrorMessage returns a fixed user-facing message for a stable code.
func ErrorMessage(code string) string {
	switch code {
	case "invalid_request":
		return "请求参数不合法"
	case "missing_credentials":
		return "云服务凭证未配置"
	case "action_not_allowed":
		return "操作不在允许范围"
	case "unsupported_kind":
		return "不支持的资源类型"
	case "invalid_response":
		return "云服务响应异常"
	case "transport_error":
		return "无法连接云服务"
	case "timeout":
		return "云服务请求超时"
	case "response_too_large":
		return "云服务响应过大"
	case "confirm_required":
		return "该操作需要确认"
	case "action_failed":
		return "云服务拒绝了操作"
	case "region_discovery_failed":
		return "无法获取 UCloud 地域列表"
	}
	return "云服务拒绝请求"
}
