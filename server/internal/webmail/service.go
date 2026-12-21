package webmail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// Engine limits from the JMAP spike (design §5).
const (
	MaxUploadBytes             = 50_000_000 // per attachment / upload
	MaxAttachmentBytesPerEmail = 50_000_000
	MaxRequestBytes            = 10_000_000
	MaxConcurrentUploads       = 4
	DefaultPageSize            = 25
	MaxPageSize                = 100
)

const (
	sessionCacheTTL = 5 * time.Minute
	sendRecordTTL   = 24 * time.Hour
)

// Service is the Webmail BFF domain service. One instance is created per
// httpapi handler graph.
type Service struct {
	mailSvc *mail.Service
	pool    *pgxpool.Pool
	client  *Client
	log     *slog.Logger

	uploadSem chan struct{}

	cacheMu  sync.Mutex
	accounts map[string]cachedAccount

	sendMu sync.Mutex
	sends  map[string]*sendRecord

	hub *eventHub
}

type cachedAccount struct {
	AccountID string
	Core      CoreCapabilities
	Mail      MailCapabilities
	FetchedAt time.Time
}

// New builds the Webmail service from the existing mail control-plane service,
// reusing its normalized Config (EngineURL/AdminUser/AdminPassword), mailbox
// query and audit writer.
func New(pool *pgxpool.Pool, mailSvc *mail.Service, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	var cfg mail.Config
	if mailSvc != nil {
		cfg = mailSvc.Config()
	}
	client := NewClient(ClientConfig{
		BaseURL:       cfg.EngineURL,
		AdminUser:     cfg.AdminUser,
		AdminPassword: cfg.AdminPassword,
	})
	s := &Service{
		mailSvc:   mailSvc,
		pool:      pool,
		client:    client,
		log:       logger,
		uploadSem: make(chan struct{}, MaxConcurrentUploads),
		accounts:  map[string]cachedAccount{},
		sends:     map[string]*sendRecord{},
	}
	s.hub = newEventHub(s)
	return s
}

// Enabled reports whether the mail control plane is configured.
func (s *Service) Enabled() bool {
	return s != nil && s.mailSvc != nil && s.mailSvc.Enabled() && s.client != nil
}

// Resolve maps a Hive account id to its unique active mailbox. It is the only
// place the target account is chosen; callers must never supply an address.
func (s *Service) Resolve(ctx context.Context, accountID string) (*mail.Mailbox, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	mb, err := s.mailSvc.MailboxForAccount(ctx, accountID)
	if err != nil {
		switch {
		case errors.Is(err, mail.ErrDisabled):
			return nil, ErrDisabled
		case errors.Is(err, mail.ErrNotFound):
			return nil, ErrNoMailbox
		default:
			return nil, fmt.Errorf("webmail: load mailbox: %w", err)
		}
	}
	switch mb.Status {
	case "active":
	case "pending":
		return nil, ErrMailboxPending
	case "suspended":
		return nil, ErrMailboxSuspended
	default:
		return nil, ErrMailboxSuspended
	}
	ok, err := s.mailSvc.HasMailCapability(ctx, s.pool, accountID)
	if err != nil {
		return nil, fmt.Errorf("webmail: check mail capability: %w", err)
	}
	if !ok {
		return nil, ErrForbidden
	}
	if err := ValidateMailboxAddress(mb.Address, s.mailSvc.Config().AdminUser); err != nil {
		return nil, err
	}
	return mb, nil
}

// ResolveMailbox loads one mailbox by id for the admin console "open mailbox"
// scope. Authorization (admin console + mail:admin) belongs to the HTTP layer;
// this method only enforces mailbox state and address safety.
func (s *Service) ResolveMailbox(ctx context.Context, mailboxID string) (*mail.Mailbox, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	if err := ValidateID("mailboxId", mailboxID); err != nil {
		return nil, err
	}
	mb, err := mail.GetMailboxByID(ctx, s.pool, mailboxID)
	if err != nil {
		if errors.Is(err, mail.ErrNotFound) {
			return nil, ErrNoMailbox
		}
		return nil, fmt.Errorf("webmail: load mailbox by id: %w", err)
	}
	if mb.Status == "deleted" {
		return nil, ErrNoMailbox
	}
	switch mb.Status {
	case "active":
	case "pending":
		return nil, ErrMailboxPending
	default:
		return nil, ErrMailboxSuspended
	}
	if err := ValidateMailboxAddress(mb.Address, s.mailSvc.Config().AdminUser); err != nil {
		return nil, err
	}
	return mb, nil
}

func (s *Service) account(ctx context.Context, mb *mail.Mailbox) (*cachedAccount, error) {
	s.cacheMu.Lock()
	if cached, ok := s.accounts[mb.ID]; ok && now().Sub(cached.FetchedAt) < sessionCacheTTL {
		s.cacheMu.Unlock()
		return &cached, nil
	}
	s.cacheMu.Unlock()

	session, err := s.client.Session(ctx, mb.Address)
	if err != nil {
		return nil, err
	}
	account := cachedAccount{
		AccountID: session.AccountID,
		Core:      session.Core,
		Mail:      session.Mail,
		FetchedAt: now(),
	}
	s.cacheMu.Lock()
	s.accounts[mb.ID] = account
	s.cacheMu.Unlock()
	return &account, nil
}

// SessionInfo returns address/quota/status/identity/capabilities. It always
// fetches current mailbox counters so the first paint is accurate; SSE state
// updates keep them fresh afterwards.
func (s *Service) SessionInfo(ctx context.Context, mb *mail.Mailbox) (*SessionInfo, error) {
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "Mailbox/get", Args: map[string]any{
			"accountId":  account.AccountID,
			"properties": mailboxProperties,
		}},
		{Name: "Identity/get", Args: map[string]any{"accountId": account.AccountID}},
		{Name: "Quota/get", Args: map[string]any{"accountId": account.AccountID}},
	})
	if err != nil {
		return nil, err
	}
	mailboxes, state, err := parseMailboxGet(responses[0])
	if err != nil {
		return nil, err
	}
	_ = state
	identities, _ := parseIdentityGet(responses[1]) // identity is optional for session
	quota := parseQuotaGet(responses[2])            // quota is optional

	primary := Identity{Email: mb.Address, Name: mb.DisplayName}
	if len(identities) > 0 {
		primary = identities[0]
		for _, identity := range identities {
			if strings.EqualFold(identity.Email, mb.Address) {
				primary = identity
				break
			}
		}
	}
	if primary.Name == "" {
		primary.Name = mb.DisplayName
	}
	if quota == nil {
		quota = &Quota{LimitBytes: mb.QuotaBytes}
	}
	if quota.LimitBytes <= 0 && mb.QuotaBytes > 0 {
		quota.LimitBytes = mb.QuotaBytes
	}
	if quota.LimitBytes > 0 {
		quota.UsedPercent = float64(quota.UsedBytes) / float64(quota.LimitBytes) * 100
	}

	core := account.Core
	if core.MaxSizeUpload <= 0 {
		core.MaxSizeUpload = MaxUploadBytes
	}
	if core.MaxSizeRequest <= 0 {
		core.MaxSizeRequest = MaxRequestBytes
	}
	if core.MaxConcurrentRequests <= 0 {
		core.MaxConcurrentRequests = 4
	}
	if core.MaxCallsInRequest <= 0 {
		core.MaxCallsInRequest = 16
	}
	attachmentsMax := account.Mail.MaxSizeAttachmentsPerEmail
	if attachmentsMax <= 0 {
		attachmentsMax = MaxAttachmentBytesPerEmail
	}

	return &SessionInfo{
		Address:     mb.Address,
		DisplayName: primary.Name,
		Status:      mb.Status,
		FollowsHive: true,
		Quota:       quota,
		SendQuota:   s.sendQuota(ctx, mb),
		Identity:    primary,
		Roles:       mailboxRoles(mailboxes),
		Capabilities: SessionCapabilities{
			MaxSizeUpload:              core.MaxSizeUpload,
			MaxSizeAttachmentsPerEmail: attachmentsMax,
			MaxSizeRequest:             core.MaxSizeRequest,
			MaxConcurrentRequests:      core.MaxConcurrentRequests,
			MaxCallsInRequest:          core.MaxCallsInRequest,
		},
	}, nil
}

// Mailboxes returns the current mailbox list with counters.
func (s *Service) Mailboxes(ctx context.Context, mb *mail.Mailbox) (*MailboxList, error) {
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	mailboxes, state, err := s.fetchMailboxes(ctx, mb.Address, account.AccountID)
	if err != nil {
		return nil, err
	}
	return &MailboxList{Items: mailboxes, State: state}, nil
}

// Identities returns the engine identities with display-name fallback from the
// Hive mailbox.
func (s *Service) Identities(ctx context.Context, mb *mail.Mailbox) ([]Identity, error) {
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	responses, err := s.client.Invoke(ctx, mb.Address, []Call{
		{Name: "Identity/get", Args: map[string]any{"accountId": account.AccountID}},
	})
	if err != nil {
		return nil, err
	}
	identities, err := parseIdentityGet(responses[0])
	if err != nil {
		return nil, err
	}
	for i := range identities {
		if identities[i].Name == "" {
			identities[i].Name = mb.DisplayName
		}
	}
	if identities == nil {
		identities = []Identity{}
	}
	return identities, nil
}

var mailboxProperties = []string{
	"id", "name", "role", "parentId", "sortOrder",
	"totalEmails", "unreadEmails", "totalThreads", "unreadThreads",
	"mayReadItems", "mayAddItems", "mayRemoveItems", "isSubscribed",
}

func (s *Service) fetchMailboxes(ctx context.Context, address, accountID string) ([]MailboxInfo, string, error) {
	responses, err := s.client.Invoke(ctx, address, []Call{
		{Name: "Mailbox/get", Args: map[string]any{
			"accountId":  accountID,
			"properties": mailboxProperties,
		}},
	})
	if err != nil {
		return nil, "", err
	}
	return parseMailboxGet(responses[0])
}

func parseMailboxGet(resp MethodResponse) ([]MailboxInfo, string, error) {
	if resp.Name == "error" {
		return nil, "", mapMethodError(methodError(resp))
	}
	if resp.Name != "Mailbox/get" {
		return nil, "", fmt.Errorf("%w: expected Mailbox/get, got %s", ErrUpstream, resp.Name)
	}
	var payload jmapMailboxGet
	if err := json.Unmarshal(resp.Args, &payload); err != nil {
		return nil, "", fmt.Errorf("%w: decode mailboxes: %v", ErrUpstream, err)
	}
	items := make([]MailboxInfo, 0, len(payload.List))
	for _, m := range payload.List {
		items = append(items, MailboxInfo{
			ID: m.ID, Name: m.Name, Role: m.Role, ParentID: m.ParentID, SortOrder: m.SortOrder,
			TotalEmails: m.TotalEmails, UnreadEmails: m.UnreadEmails,
			TotalThreads: m.TotalThreads, UnreadThreads: m.UnreadThreads,
			MayReadItems: m.MayReadItems, MayAddItems: m.MayAddItems,
			MayRemoveItems: m.MayRemoveItems, IsSubscribed: m.IsSubscribed,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].SortOrder != items[j].SortOrder {
			return items[i].SortOrder < items[j].SortOrder
		}
		return items[i].Name < items[j].Name
	})
	return items, payload.State, nil
}

func parseIdentityGet(resp MethodResponse) ([]Identity, error) {
	if resp.Name == "error" {
		return nil, mapMethodError(methodError(resp))
	}
	if resp.Name != "Identity/get" {
		return nil, fmt.Errorf("%w: expected Identity/get, got %s", ErrUpstream, resp.Name)
	}
	var payload jmapIdentityGet
	if err := json.Unmarshal(resp.Args, &payload); err != nil {
		return nil, fmt.Errorf("%w: decode identities: %v", ErrUpstream, err)
	}
	out := make([]Identity, 0, len(payload.List))
	for _, identity := range payload.List {
		out = append(out, Identity{
			ID: identity.ID, Name: identity.Name, Email: identity.Email,
			ReplyTo: identity.ReplyTo, Bcc: identity.Bcc,
			TextSignature: identity.TextSignature, HTMLSignature: identity.HTMLSignature,
			MayDelete: identity.MayDelete,
		})
	}
	return out, nil
}

func parseQuotaGet(resp MethodResponse) *Quota {
	if resp.Name != "Quota/get" {
		return nil
	}
	var payload jmapQuotaGet
	if err := json.Unmarshal(resp.Args, &payload); err != nil || len(payload.List) == 0 {
		return nil
	}
	var chosen *jmapQuota
	for i := range payload.List {
		if payload.List[i].ResourceType == "octets" {
			chosen = &payload.List[i]
			break
		}
	}
	if chosen == nil {
		chosen = &payload.List[0]
	}
	return &Quota{UsedBytes: chosen.Used, LimitBytes: chosen.HardLimit}
}

func mailboxRoles(items []MailboxInfo) map[string]string {
	roles := map[string]string{}
	for _, item := range items {
		if item.Role != "" {
			roles[item.Role] = item.ID
		}
	}
	return roles
}

// selectedIdentity chooses the identity requested by the composer, or the
// address-matching/first identity otherwise.
func selectedIdentity(identities []Identity, requested, address string) *Identity {
	if len(identities) == 0 {
		return nil
	}
	if requested != "" {
		for i := range identities {
			if identities[i].ID == requested {
				return &identities[i]
			}
		}
		return nil
	}
	for i := range identities {
		if strings.EqualFold(identities[i].Email, address) {
			return &identities[i]
		}
	}
	return &identities[0]
}
