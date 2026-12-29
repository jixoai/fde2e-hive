// Package dns is Hive's provider-neutral DNS standard layer. Providers such as
// Alibaba Cloud AliDNS are adapters behind the Provider interface; channels
// bind a generic Aliyun RAM account and domains/records are read/written live
// (nothing is persisted locally except channel configuration).
package dns

import (
	"context"
	"net/http"
	"time"
)

// Provider names accepted by the domain service.
const (
	ProviderAliyun = "aliyun"
)

// Config is the runtime provider configuration for one channel call.
type Config struct {
	Endpoint        string
	AccessKeyID     string
	AccessKeySecret string
	// Transport optionally overrides the default HTTP transport (the HTTP
	// layer injects the SSRF-guarded transport for operator endpoints).
	Transport http.RoundTripper
	// HTTPClient replaces the default bounded/no-redirect client (tests).
	HTTPClient *http.Client
	// Now overrides the clock (tests).
	Now func() time.Time
}

// Domain is one hosted domain returned by the provider.
type Domain struct {
	DomainName string
	DomainID   string
}

// Record is one DNS resolution record.
type Record struct {
	RecordID   string `json:"recordId"`
	DomainName string `json:"domainName,omitempty"`
	RR         string `json:"rr"`
	Type       string `json:"type"`
	Value      string `json:"value"`
	TTL        int    `json:"ttl"`
	Priority   int    `json:"priority"`
	Line       string `json:"line"`
	Status     string `json:"status,omitempty"`
}

// ListDomainsQuery filters the hosted domain list.
type ListDomainsQuery struct {
	Keyword  string
	Page     int
	PageSize int
}

// ListRecordsQuery filters a domain's resolution records.
type ListRecordsQuery struct {
	DomainName   string
	RRKeyword    string
	TypeKeyword  string
	ValueKeyword string
	Page         int
	PageSize     int
}

// CreateRecordInput is the payload for one new resolution record.
type CreateRecordInput struct {
	DomainName string
	RR         string
	Type       string
	Value      string
	TTL        int
	Priority   int
	Line       string
}

// UpdateRecordInput is the full replacement payload for one record.
type UpdateRecordInput struct {
	RecordID string
	RR       string
	Type     string
	Value    string
	TTL      int
	Priority int
	Line     string
}

// Provider is a thin DNS vendor adapter. Implementations must never echo
// upstream error text or invent success on transport failures.
type Provider interface {
	Name() string
	// Check performs a read-only authenticated call (DescribeDomains) used by
	// the domain channel test endpoint.
	Check(ctx context.Context, cfg Config) error
	ListDomains(ctx context.Context, q ListDomainsQuery, cfg Config) ([]Domain, int, error)
	ListRecords(ctx context.Context, q ListRecordsQuery, cfg Config) ([]Record, int, error)
	// GetRecord reads one record's metadata (DescribeDomainRecordInfo) so delete
	// audits can name the record before it disappears.
	GetRecord(ctx context.Context, recordID string, cfg Config) (Record, error)
	CreateRecord(ctx context.Context, in CreateRecordInput, cfg Config) (Record, error)
	UpdateRecord(ctx context.Context, in UpdateRecordInput, cfg Config) (Record, error)
	DeleteRecord(ctx context.Context, recordID string, cfg Config) error
}

// ErrProviderError wraps a provider rejection with a fixed user-facing message
// (the raw upstream Message is never surfaced).
type ErrProviderError struct {
	Provider  string
	Code      string
	Message   string
	Retryable bool
}

func (e *ErrProviderError) Error() string {
	return e.Provider + " provider error " + e.Code + ": " + e.Message
}

// New builds a provider adapter by name.
func New(name string) (Provider, error) {
	switch name {
	case ProviderAliyun, "":
		return &AliDNSProvider{}, nil
	default:
		return nil, &UnsupportedProviderError{Name: name}
	}
}

// SupportedProviders returns the adapters registered in this build.
func SupportedProviders() []string { return []string{ProviderAliyun} }

// UnsupportedProviderError reports an unknown provider name.
type UnsupportedProviderError struct{ Name string }

func (e *UnsupportedProviderError) Error() string {
	return "dns: unsupported provider \"" + e.Name + "\""
}
