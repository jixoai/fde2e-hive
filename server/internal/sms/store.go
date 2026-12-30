package sms

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Sentinel domain errors mapped by the HTTP layer.
var (
	ErrNotFound            = errors.New("sms: not found")
	ErrConflict            = errors.New("sms: conflict")
	ErrInvalid             = errors.New("sms: invalid input")
	ErrUnsupportedProvider = errors.New("sms: unsupported provider")
	ErrNotConfigured       = errors.New("sms: provider not configured")
)

// Actor is the audit identity for one SMS write.
type Actor struct {
	AccountID *string
	Name      string
	IP        *string
	UserAgent *string
}

// NewID returns a random RFC 4122 v4 UUID string (generated in-app so field
// encryption AAD can bind the row id before the INSERT).
func NewID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	h := hex.EncodeToString(buf)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32], nil
}

// Store owns every SMS table behind the domain layer.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore builds the SMS store on a shared pool.
func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// ---------------------------------------------------------------------------
// domain types
// ---------------------------------------------------------------------------

type Group struct {
	ID             string    `json:"id"`
	Slug           string    `json:"slug"`
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	Status         string    `json:"status"`
	ChannelCount   int       `json:"channelCount"`
	SignatureCount int       `json:"signatureCount"`
	TemplateCount  int       `json:"templateCount"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

type GroupInput struct {
	Slug        string
	Name        string
	Description string
}

type GroupPatch struct {
	Name        *string
	Description *string
	Status      *string
}

// ChannelConfig holds the channel's non-secret public config. Credentials live
// on the bound aliyun_ram_accounts row; region/endpoint belong to the channel.
type ChannelConfig struct {
	DefaultSignName string `json:"defaultSignName,omitempty"`
}

type Channel struct {
	ID                string        `json:"id"`
	GroupID           string        `json:"groupId"`
	Name              string        `json:"name"`
	Provider          string        `json:"provider"`
	Region            string        `json:"region"`
	Endpoint          string        `json:"endpoint"`
	RamAccountID      string        `json:"ramAccountId"`
	RamAccountName    string        `json:"ramAccountName"`
	RamAccountStatus  string        `json:"ramAccountStatus"`
	Config            ChannelConfig `json:"config"`
	AccessKeyIDMask   string        `json:"accessKeyIdMask"`
	SecretsConfigured bool          `json:"secretsConfigured"`
	Status            string        `json:"status"`
	Priority          int           `json:"priority"`
	CreatedAt         time.Time     `json:"createdAt"`
	UpdatedAt         time.Time     `json:"updatedAt"`
}

type ChannelInput struct {
	ID           string
	Name         string
	Provider     string
	Region       string
	Endpoint     string
	RamAccountID string
	Config       ChannelConfig
	Status       string
	Priority     int
}

type ChannelPatch struct {
	Name         *string
	Region       *string
	Endpoint     *string
	RamAccountID *string
	Config       *ChannelConfig
	Status       *string
	Priority     *int
}

type Signature struct {
	ID        string    `json:"id"`
	GroupID   string    `json:"groupId"`
	Name      string    `json:"name"`
	Provider  string    `json:"provider"`
	Status    string    `json:"status"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type ProviderRef struct {
	TemplateCode string `json:"templateCode,omitempty"`
	SignName     string `json:"signName,omitempty"`
}

type ProviderRefs struct {
	Aliyun *ProviderRef `json:"aliyun,omitempty"`
}

type Template struct {
	ID           string         `json:"id"`
	GroupID      string         `json:"groupId"`
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	Category     string         `json:"category"`
	Content      string         `json:"content"`
	Variables    []VariableSpec `json:"variables"`
	Status       string         `json:"status"`
	ProviderRefs ProviderRefs   `json:"providerRefs"`
	Version      int            `json:"version"`
	CreatedAt    time.Time      `json:"createdAt"`
	UpdatedAt    time.Time      `json:"updatedAt"`
}

type Message struct {
	ID                string     `json:"id"`
	GroupID           string     `json:"groupId"`
	ChannelID         *string    `json:"channelId"`
	SignatureID       *string    `json:"signatureId"`
	TemplateID        *string    `json:"templateId"`
	Provider          string     `json:"provider"`
	ProviderMessageID *string    `json:"providerMessageId"`
	ProviderRequestID *string    `json:"providerRequestId"`
	ToMasked          string     `json:"toMasked"`
	BodyMasked        string     `json:"bodyMasked"`
	Status            string     `json:"status"`
	ErrorCode         *string    `json:"errorCode"`
	ErrorMessage      *string    `json:"errorMessage"`
	RequestID         *string    `json:"requestId"`
	CreatedBy         *string    `json:"createdBy"`
	SentAt            *time.Time `json:"sentAt"`
	DeliveredAt       *time.Time `json:"deliveredAt"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	ToHash            string     `json:"-"`
	ToSealed          []byte     `json:"-"`
	BodySealed        []byte     `json:"-"`
	ParamsSealed      []byte     `json:"-"`
	Attempts          []Attempt  `json:"attempts,omitempty"`
}

type Attempt struct {
	ID           string    `json:"id"`
	MessageID    string    `json:"messageId"`
	Attempt      int       `json:"attempt"`
	ChannelID    *string   `json:"channelId"`
	Provider     string    `json:"provider"`
	Status       string    `json:"status"`
	ErrorCode    *string   `json:"errorCode"`
	ErrorMessage *string   `json:"errorMessage"`
	CreatedAt    time.Time `json:"createdAt"`
}

type UsageSummary struct {
	Total          int `json:"total"`
	Sent           int `json:"sent"`
	Delivered      int `json:"delivered"`
	Failed         int `json:"failed"`
	DeliveryFailed int `json:"deliveryFailed"`
	Segments       int `json:"segments"`
}

type UsageBreakdown struct {
	Provider string `json:"provider"`
	GroupID  string `json:"groupId"`
	Outcome  string `json:"outcome"`
	Count    int    `json:"count"`
	Segments int    `json:"segments"`
}

// UsageDayBucket is one UTC day of the usage series. Empty days are omitted
// (never fabricated as zeros); the series is ordered by Day ascending.
type UsageDayBucket struct {
	Day            string `json:"day"`
	Total          int    `json:"total"`
	Sent           int    `json:"sent"`
	Delivered      int    `json:"delivered"`
	Failed         int    `json:"failed"`
	DeliveryFailed int    `json:"deliveryFailed"`
	Segments       int    `json:"segments"`
}

type MessageFilter struct {
	GroupID   string
	Status    string
	RequestID string
	Page      int
	PageSize  int
	// GroupIDs nil = all groups; non-nil restricts to the listed groups.
	GroupIDs []string
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func tsPtr(ts pgtype.Timestamptz) *time.Time {
	if !ts.Valid {
		return nil
	}
	v := ts.Time
	return &v
}

func strPtrNull(v *string) *string {
	if v == nil {
		return nil
	}
	s := strings.TrimSpace(*v)
	if s == "" {
		return nil
	}
	return &s
}

func (s *Store) inTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("sms: begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("sms: commit transaction: %w", err)
	}
	return nil
}

func smsAudit(ctx context.Context, tx pgx.Tx, actor Actor, eventType, summary, targetKind, targetID string, meta map[string]any) error {
	name := strings.TrimSpace(actor.Name)
	if name == "" {
		name = "system"
	}
	var target *string
	if targetID != "" {
		target = &targetID
	}
	return audit.Insert(ctx, sqlcgen.New(tx), audit.Event{
		AccountID:  actor.AccountID,
		ActorName:  name,
		EventType:  eventType,
		TargetKind: targetKind,
		TargetID:   target,
		Summary:    summary,
		Severity:   audit.SeverityInfo,
		IP:         actor.IP,
		UserAgent:  actor.UserAgent,
		Meta:       meta,
	})
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		return pgErr.SQLState() == "23505"
	}
	return strings.Contains(err.Error(), "duplicate key")
}

// ValidateGroupInput mirrors the DB constraints before SQL.
func ValidateGroupInput(in GroupInput) (GroupInput, error) {
	in.Slug = strings.TrimSpace(in.Slug)
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	if len(in.Slug) < 2 || len(in.Slug) > 32 {
		return in, fmt.Errorf("%w: slug 长度须为 2–32", ErrInvalid)
	}
	for i, r := range in.Slug {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
		if i == 0 && (r == '_' || r == '-') {
			return in, fmt.Errorf("%w: slug 须以字母或数字开头", ErrInvalid)
		}
		if !ok {
			return in, fmt.Errorf("%w: slug 只能使用小写字母、数字、_ 与 -", ErrInvalid)
		}
	}
	if in.Name == "" || len([]rune(in.Name)) > 64 {
		return in, fmt.Errorf("%w: 名称不能为空且不超过 64 字", ErrInvalid)
	}
	if len([]rune(in.Description)) > 500 {
		return in, fmt.Errorf("%w: 描述不能超过 500 字", ErrInvalid)
	}
	return in, nil
}

// ---------------------------------------------------------------------------
// groups
// ---------------------------------------------------------------------------

const groupSelect = `
SELECT g.id::text, g.slug, g.name, g.description, g.status, g.created_at, g.updated_at,
  (SELECT count(*)::int FROM sms_channels c WHERE c.group_id = g.id) AS channel_count,
  (SELECT count(*)::int FROM sms_signatures s WHERE s.group_id = g.id) AS signature_count,
  (SELECT count(*)::int FROM sms_templates t WHERE t.group_id = g.id) AS template_count
FROM sms_groups g`

func scanGroup(row pgx.Row) (Group, error) {
	var g Group
	err := row.Scan(&g.ID, &g.Slug, &g.Name, &g.Description, &g.Status, &g.CreatedAt, &g.UpdatedAt,
		&g.ChannelCount, &g.SignatureCount, &g.TemplateCount)
	return g, err
}

// ListGroups returns every group. SMS access is capability-based (no group
// membership table): callers with any sms:* capability or admin see all
// groups.
func (s *Store) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := s.pool.Query(ctx, groupSelect+` ORDER BY g.created_at ASC, g.id ASC`)
	if err != nil {
		return nil, fmt.Errorf("sms: list groups: %w", err)
	}
	defer rows.Close()
	out := make([]Group, 0)
	for rows.Next() {
		g, scanErr := scanGroup(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("sms: scan group: %w", scanErr)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GetGroup loads one group including counters.
func (s *Store) GetGroup(ctx context.Context, id string) (Group, error) {
	g, err := scanGroup(s.pool.QueryRow(ctx, groupSelect+` WHERE g.id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Group{}, ErrNotFound
	}
	if err != nil {
		return Group{}, fmt.Errorf("sms: get group: %w", err)
	}
	return g, nil
}

func (s *Store) CreateGroup(ctx context.Context, in GroupInput, actor Actor) (Group, error) {
	norm, err := ValidateGroupInput(in)
	if err != nil {
		return Group{}, err
	}
	id, err := NewID()
	if err != nil {
		return Group{}, err
	}
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO sms_groups (id, slug, name, description, status, created_by)
VALUES ($1::uuid, $2, $3, $4, 'active', $5::uuid)`,
			id, norm.Slug, norm.Name, norm.Description, nullableActorID(actor)); err != nil {
			return err
		}
		return smsAudit(ctx, tx, actor, "sms.group.create", "创建短信分组", "sms_group", id, map[string]any{
			"slug": norm.Slug, "name": norm.Name,
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return Group{}, fmt.Errorf("%w: 分组标识已存在", ErrConflict)
		}
		return Group{}, fmt.Errorf("sms: create group: %w", err)
	}
	return s.GetGroup(ctx, id)
}

// UpdateGroup patches name/description/status.
func (s *Store) UpdateGroup(ctx context.Context, id string, patch GroupPatch, actor Actor) (Group, error) {
	if patch.Name == nil && patch.Description == nil && patch.Status == nil {
		return Group{}, fmt.Errorf("%w: 至少提供一个要修改的字段", ErrInvalid)
	}
	current, err := s.GetGroup(ctx, id)
	if err != nil {
		return Group{}, err
	}
	name, desc, status := current.Name, current.Description, current.Status
	if patch.Name != nil {
		name = strings.TrimSpace(*patch.Name)
		if name == "" || len([]rune(name)) > 64 {
			return Group{}, fmt.Errorf("%w: 名称不能为空且不超过 64 字", ErrInvalid)
		}
	}
	if patch.Description != nil {
		desc = strings.TrimSpace(*patch.Description)
		if len([]rune(desc)) > 500 {
			return Group{}, fmt.Errorf("%w: 描述不能超过 500 字", ErrInvalid)
		}
	}
	if patch.Status != nil {
		status = strings.TrimSpace(*patch.Status)
		if status != "active" && status != "disabled" {
			return Group{}, fmt.Errorf("%w: status 只能是 active 或 disabled", ErrInvalid)
		}
	}
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
UPDATE sms_groups SET name = $2, description = $3, status = $4, updated_at = now()
WHERE id = $1::uuid`, id, name, desc, status); err != nil {
			return err
		}
		return smsAudit(ctx, tx, actor, "sms.group.update", "更新短信分组", "sms_group", id, map[string]any{
			"name": name, "status": status,
		})
	})
	if err != nil {
		return Group{}, fmt.Errorf("sms: update group: %w", err)
	}
	return s.GetGroup(ctx, id)
}

func (s *Store) DeleteGroup(ctx context.Context, id string, actor Actor) error {
	current, err := s.GetGroup(ctx, id)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sms_groups WHERE id = $1::uuid`, id); err != nil {
			return err
		}
		return smsAudit(ctx, tx, actor, "sms.group.delete", "删除短信分组", "sms_group", id, map[string]any{
			"slug": current.Slug, "name": current.Name,
		})
	})
}

// ---------------------------------------------------------------------------
// channels
// ---------------------------------------------------------------------------

const channelSelect = `
SELECT c.id::text, c.group_id::text, c.name, c.provider, c.region, c.endpoint, c.ram_account_id::text,
       r.name, r.status, r.access_key_id_masked,
       (r.access_key_id_sealed IS NOT NULL AND r.access_key_secret_sealed IS NOT NULL),
       c.config, c.status, c.priority, c.created_at, c.updated_at
FROM sms_channels c
JOIN aliyun_ram_accounts r ON r.id = c.ram_account_id`

func decodeChannel(row pgx.Row) (Channel, error) {
	var ch Channel
	var configRaw []byte
	err := row.Scan(&ch.ID, &ch.GroupID, &ch.Name, &ch.Provider, &ch.Region, &ch.Endpoint, &ch.RamAccountID,
		&ch.RamAccountName, &ch.RamAccountStatus, &ch.AccessKeyIDMask, &ch.SecretsConfigured,
		&configRaw, &ch.Status, &ch.Priority, &ch.CreatedAt, &ch.UpdatedAt)
	if err != nil {
		return ch, err
	}
	if len(configRaw) > 0 {
		_ = json.Unmarshal(configRaw, &ch.Config)
	}
	return ch, nil
}

func (s *Store) ListChannels(ctx context.Context, groupID string) ([]Channel, error) {
	rows, err := s.pool.Query(ctx, channelSelect+` WHERE c.group_id = $1::uuid ORDER BY c.priority DESC, c.created_at ASC`, groupID)
	if err != nil {
		return nil, fmt.Errorf("sms: list channels: %w", err)
	}
	defer rows.Close()
	out := make([]Channel, 0)
	for rows.Next() {
		ch, scanErr := decodeChannel(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("sms: scan channel: %w", scanErr)
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

func (s *Store) GetChannel(ctx context.Context, id string) (Channel, error) {
	ch, err := decodeChannel(s.pool.QueryRow(ctx, channelSelect+` WHERE c.id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Channel{}, ErrNotFound
	}
	if err != nil {
		return Channel{}, fmt.Errorf("sms: get channel: %w", err)
	}
	return ch, nil
}

// ActiveChannel chooses the highest-priority active channel in a group.
func (s *Store) ActiveChannel(ctx context.Context, groupID string) (Channel, error) {
	ch, err := decodeChannel(s.pool.QueryRow(ctx, channelSelect+`
WHERE c.group_id = $1::uuid AND c.status = 'active' ORDER BY c.priority DESC, c.created_at ASC LIMIT 1`, groupID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Channel{}, ErrNotFound
	}
	if err != nil {
		return Channel{}, fmt.Errorf("sms: active channel: %w", err)
	}
	return ch, nil
}

func validateChannelInput(in ChannelInput) (string, error) {
	if len([]rune(strings.TrimSpace(in.Name))) == 0 || len([]rune(strings.TrimSpace(in.Name))) > 64 {
		return "", fmt.Errorf("%w: 通道名称不能为空且不超过 64 字", ErrInvalid)
	}
	provider := strings.TrimSpace(in.Provider)
	if provider == "" {
		provider = ProviderAliyun
	}
	if provider != ProviderAliyun {
		return "", fmt.Errorf("%w: 暂不支持 provider %q", ErrUnsupportedProvider, provider)
	}
	region := strings.TrimSpace(in.Region)
	if region == "" {
		region = "cn-hangzhou"
	}
	if len([]rune(region)) > 64 {
		return "", fmt.Errorf("%w: region 不能超过 64 字", ErrInvalid)
	}
	if len(in.Endpoint) > 512 {
		return "", fmt.Errorf("%w: endpoint 不能超过 512 字", ErrInvalid)
	}
	if !uuidPattern.MatchString(strings.TrimSpace(in.RamAccountID)) {
		return "", fmt.Errorf("%w: 阿里云 RAM 账户不存在或已停用", ErrInvalid)
	}
	if in.Priority < 0 || in.Priority > 10000 {
		return "", fmt.Errorf("%w: priority 须在 0–10000", ErrInvalid)
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = "draft"
	}
	if status != "draft" && status != "active" && status != "disabled" {
		return "", fmt.Errorf("%w: status 只能是 draft、active 或 disabled", ErrInvalid)
	}
	return provider, nil
}

// ramAccountUsable verifies a RAM account exists and is active; used by both
// channel create (always) and channel update (when binding/switching or when
// the channel becomes active).
func ramAccountUsable(ctx context.Context, tx pgx.Tx, ramAccountID string) (string, error) {
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM aliyun_ram_accounts WHERE id = $1::uuid`, ramAccountID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("%w: 阿里云 RAM 账户不存在或已停用", ErrInvalid)
	}
	if err != nil {
		return "", err
	}
	if status != "active" {
		return "", fmt.Errorf("%w: 阿里云 RAM 账户不存在或已停用", ErrInvalid)
	}
	return status, nil
}

func (s *Store) CreateChannel(ctx context.Context, groupID string, in ChannelInput, actor Actor) (Channel, error) {
	if _, err := s.GetGroup(ctx, groupID); err != nil {
		return Channel{}, err
	}
	provider, err := validateChannelInput(in)
	if err != nil {
		return Channel{}, err
	}
	region := strings.TrimSpace(in.Region)
	if region == "" {
		region = "cn-hangzhou"
	}
	endpoint := strings.TrimSpace(in.Endpoint)
	if endpoint == "" {
		endpoint = "https://dysmsapi.aliyuncs.com/"
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = "draft"
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		var err error
		id, err = NewID()
		if err != nil {
			return Channel{}, err
		}
	}
	configJSON, _ := json.Marshal(in.Config)
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := ramAccountUsable(ctx, tx, strings.TrimSpace(in.RamAccountID)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO sms_channels (id, group_id, name, provider, region, endpoint, ram_account_id, config, status, priority, created_by)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7::uuid, $8::jsonb, $9, $10, $11::uuid)`,
			id, groupID, strings.TrimSpace(in.Name), provider, region, endpoint, strings.TrimSpace(in.RamAccountID), string(configJSON), status, in.Priority, nullableActorID(actor)); err != nil {
			return err
		}
		return smsAudit(ctx, tx, actor, "sms.channel.create", "创建短信通道", "sms_channel", id, map[string]any{
			"groupId": groupID, "name": strings.TrimSpace(in.Name), "provider": provider,
			"region": region, "endpoint": endpoint,
			"ramAccountId": strings.TrimSpace(in.RamAccountID), "status": status,
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return Channel{}, fmt.Errorf("%w: 该分组下已存在同名通道", ErrConflict)
		}
		return Channel{}, fmt.Errorf("sms: create channel: %w", err)
	}
	return s.GetChannel(ctx, id)
}

func (s *Store) UpdateChannel(ctx context.Context, id string, patch ChannelPatch, actor Actor) (Channel, error) {
	current, err := s.GetChannel(ctx, id)
	if err != nil {
		return Channel{}, err
	}
	name := current.Name
	if patch.Name != nil {
		name = strings.TrimSpace(*patch.Name)
		if name == "" || len([]rune(name)) > 64 {
			return Channel{}, fmt.Errorf("%w: 通道名称不能为空且不超过 64 字", ErrInvalid)
		}
	}
	region := current.Region
	if patch.Region != nil {
		region = strings.TrimSpace(*patch.Region)
		if region == "" || len([]rune(region)) > 64 {
			return Channel{}, fmt.Errorf("%w: region 不能为空且不超过 64 字", ErrInvalid)
		}
	}
	endpoint := current.Endpoint
	if patch.Endpoint != nil {
		endpoint = strings.TrimSpace(*patch.Endpoint)
		if len(endpoint) > 512 {
			return Channel{}, fmt.Errorf("%w: endpoint 不能超过 512 字", ErrInvalid)
		}
	}
	ramAccountID := current.RamAccountID
	if patch.RamAccountID != nil {
		next := strings.TrimSpace(*patch.RamAccountID)
		if !uuidPattern.MatchString(next) {
			return Channel{}, fmt.Errorf("%w: 阿里云 RAM 账户不存在或已停用", ErrInvalid)
		}
		ramAccountID = next
	}
	config := current.Config
	if patch.Config != nil {
		config = *patch.Config
	}
	status := current.Status
	if patch.Status != nil {
		status = strings.TrimSpace(*patch.Status)
		if status != "draft" && status != "active" && status != "disabled" {
			return Channel{}, fmt.Errorf("%w: status 只能是 draft、active 或 disabled", ErrInvalid)
		}
	}
	priority := current.Priority
	if patch.Priority != nil {
		priority = *patch.Priority
		if priority < 0 || priority > 10000 {
			return Channel{}, fmt.Errorf("%w: priority 须在 0–10000", ErrInvalid)
		}
	}
	configJSON, _ := json.Marshal(config)
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		// Switching the binding requires an active RAM account; activating a
		// channel (draft/disabled → active) also requires its bound account to
		// be active. Editing other fields of an active channel whose account was
		// later disabled stays allowed so operators can rename/disable it.
		bindingChanged := patch.RamAccountID != nil && ramAccountID != current.RamAccountID
		activating := status == "active" && current.Status != "active"
		if bindingChanged || activating {
			if _, err := ramAccountUsable(ctx, tx, ramAccountID); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
UPDATE sms_channels
SET name = $2, region = $3, endpoint = $4, ram_account_id = $5::uuid, config = $6::jsonb, status = $7, priority = $8, updated_at = now()
WHERE id = $1::uuid`, id, name, region, endpoint, ramAccountID, string(configJSON), status, priority); err != nil {
			return err
		}
		return smsAudit(ctx, tx, actor, "sms.channel.update", "更新短信通道", "sms_channel", id, map[string]any{
			"name": name, "region": region, "endpoint": endpoint,
			"ramAccountId": ramAccountID, "status": status, "priority": priority,
			"ramAccountChanged": patch.RamAccountID != nil && ramAccountID != current.RamAccountID,
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return Channel{}, fmt.Errorf("%w: 该分组下已存在同名通道", ErrConflict)
		}
		return Channel{}, fmt.Errorf("sms: update channel: %w", err)
	}
	return s.GetChannel(ctx, id)
}

func (s *Store) DeleteChannel(ctx context.Context, id string, actor Actor) error {
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM sms_channels WHERE id = $1::uuid`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return smsAudit(ctx, tx, actor, "sms.channel.delete", "删除短信通道", "sms_channel", id, nil)
	})
}

// ---------------------------------------------------------------------------
// signatures
// ---------------------------------------------------------------------------

const signatureSelect = `
SELECT id::text, group_id::text, name, provider, status, notes, created_at, updated_at
FROM sms_signatures`

func scanSignature(row pgx.Row) (Signature, error) {
	var s Signature
	err := row.Scan(&s.ID, &s.GroupID, &s.Name, &s.Provider, &s.Status, &s.Notes, &s.CreatedAt, &s.UpdatedAt)
	return s, err
}

func (s *Store) ListSignatures(ctx context.Context, groupID string) ([]Signature, error) {
	rows, err := s.pool.Query(ctx, signatureSelect+` WHERE group_id = $1::uuid ORDER BY created_at ASC`, groupID)
	if err != nil {
		return nil, fmt.Errorf("sms: list signatures: %w", err)
	}
	defer rows.Close()
	out := make([]Signature, 0)
	for rows.Next() {
		sig, scanErr := scanSignature(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("sms: scan signature: %w", scanErr)
		}
		out = append(out, sig)
	}
	return out, rows.Err()
}

func (s *Store) GetSignature(ctx context.Context, id string) (Signature, error) {
	sig, err := scanSignature(s.pool.QueryRow(ctx, signatureSelect+` WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Signature{}, ErrNotFound
	}
	if err != nil {
		return Signature{}, fmt.Errorf("sms: get signature: %w", err)
	}
	return sig, nil
}

// FindApprovedSignature resolves an approved signature in a group by name
// (empty name picks the earliest approved one).
func (s *Store) FindApprovedSignature(ctx context.Context, groupID, name string) (Signature, error) {
	var row pgx.Row
	if name != "" {
		row = s.pool.QueryRow(ctx, signatureSelect+`
WHERE group_id = $1::uuid AND status = 'approved' AND name = $2 ORDER BY created_at ASC LIMIT 1`, groupID, name)
	} else {
		row = s.pool.QueryRow(ctx, signatureSelect+`
WHERE group_id = $1::uuid AND status = 'approved' ORDER BY created_at ASC LIMIT 1`, groupID)
	}
	sig, err := scanSignature(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Signature{}, ErrNotFound
	}
	if err != nil {
		return Signature{}, fmt.Errorf("sms: find approved signature: %w", err)
	}
	return sig, nil
}

func validSignatureStatus(status string) bool {
	switch status {
	case "draft", "submitted", "approved", "rejected", "disabled":
		return true
	}
	return false
}

func validTemplateStatus(status string) bool {
	switch status {
	case TemplateDraft, TemplateSubmitted, TemplateApproved, TemplateRejected, TemplateDisabled:
		return true
	}
	return false
}

func (s *Store) CreateSignature(ctx context.Context, groupID, name, provider, notes string, actor Actor) (Signature, error) {
	if _, err := s.GetGroup(ctx, groupID); err != nil {
		return Signature{}, err
	}
	name = strings.TrimSpace(name)
	if n := len([]rune(name)); n < 2 || n > 25 {
		return Signature{}, fmt.Errorf("%w: 签名名称长度须为 2–25 字", ErrInvalid)
	}
	provider = strings.TrimSpace(provider)
	if provider == "" {
		provider = ProviderAliyun
	}
	if provider != ProviderAliyun {
		return Signature{}, fmt.Errorf("%w: 暂不支持 provider %q", ErrUnsupportedProvider, provider)
	}
	notes = strings.TrimSpace(notes)
	if len([]rune(notes)) > 500 {
		return Signature{}, fmt.Errorf("%w: 备注不能超过 500 字", ErrInvalid)
	}
	id, err := NewID()
	if err != nil {
		return Signature{}, err
	}
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO sms_signatures (id, group_id, name, provider, status, notes, created_by)
VALUES ($1::uuid, $2::uuid, $3, $4, 'draft', $5, $6::uuid)`,
			id, groupID, name, provider, notes, nullableActorID(actor)); err != nil {
			return err
		}
		return smsAudit(ctx, tx, actor, "sms.signature.create", "创建短信签名", "sms_signature", id, map[string]any{
			"groupId": groupID, "name": name, "provider": provider,
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return Signature{}, fmt.Errorf("%w: 该分组下已存在同名签名", ErrConflict)
		}
		return Signature{}, fmt.Errorf("sms: create signature: %w", err)
	}
	return s.GetSignature(ctx, id)
}

type SignaturePatch struct {
	Name  *string
	Notes *string
}

// UpdateSignature edits a signature's name/notes. Status is provider-owned: it
// only changes through submit/sync (or provider list sync) and is never set
// locally.
func (s *Store) UpdateSignature(ctx context.Context, id string, patch SignaturePatch, actor Actor) (Signature, error) {
	current, err := s.GetSignature(ctx, id)
	if err != nil {
		return Signature{}, err
	}
	name, notes := current.Name, current.Notes
	renamed := false
	if patch.Name != nil {
		candidate := strings.TrimSpace(*patch.Name)
		if n := len([]rune(candidate)); n < 2 || n > 25 {
			return Signature{}, fmt.Errorf("%w: 签名名称长度须为 2–25 字", ErrInvalid)
		}
		if candidate != current.Name {
			renamed = true
			name = candidate
		}
	}
	// A signature name is the provider-side identity (CreateSmsSign /
	// UpdateSmsSign / GetSmsSign all address it by SignName). Only draft
	// signatures may be renamed: submitted/rejected/approved/disabled rows
	// already refer to an upstream SignName, and renaming them would make a
	// later rejected resubmit (UpdateSmsSign) or sync target a different name.
	if renamed && current.Status != SignatureDraft {
		return Signature{}, fmt.Errorf("%w: 审核中或已通过的签名不能改名", ErrConflict)
	}
	if patch.Notes != nil {
		notes = strings.TrimSpace(*patch.Notes)
		if len([]rune(notes)) > 500 {
			return Signature{}, fmt.Errorf("%w: 备注不能超过 500 字", ErrInvalid)
		}
	}
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
UPDATE sms_signatures SET name = $2, notes = $3, updated_at = now() WHERE id = $1::uuid`,
			id, name, notes); err != nil {
			return err
		}
		return smsAudit(ctx, tx, actor, "sms.signature.update", "更新短信签名", "sms_signature", id, map[string]any{
			"name": name, "notes": notes,
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return Signature{}, fmt.Errorf("%w: 该分组下已存在同名签名", ErrConflict)
		}
		return Signature{}, fmt.Errorf("sms: update signature: %w", err)
	}
	return s.GetSignature(ctx, id)
}

func (s *Store) DeleteSignature(ctx context.Context, id string, actor Actor) error {
	if _, err := s.GetSignature(ctx, id); err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sms_signatures WHERE id = $1::uuid`, id); err != nil {
			return err
		}
		return smsAudit(ctx, tx, actor, "sms.signature.delete", "删除短信签名", "sms_signature", id, nil)
	})
}

// SignatureSubmission is the local transition recorded after a provider
// accepted a signature application (status → submitted).
type SignatureSubmission struct {
	SignSource      int
	QualificationID int
	SignType        *int
	Remark          string
	// Resubmit marks a rejected → submitted transition (provider UpdateSmsSign
	// path) in the audit metadata.
	Resubmit bool
}

// MarkSignatureSubmitted records that the provider accepted the signature
// application: draft/rejected → submitted, plus audit sms.signature.submit.
func (s *Store) MarkSignatureSubmitted(ctx context.Context, id string, sub SignatureSubmission, actor Actor) (Signature, error) {
	remark := strings.TrimSpace(sub.Remark)
	if len([]rune(remark)) > 200 {
		return Signature{}, fmt.Errorf("%w: 备注不能超过 200 字", ErrInvalid)
	}
	if sub.SignSource < 0 || sub.SignSource > 5 {
		return Signature{}, fmt.Errorf("%w: signSource 须在 0–5", ErrInvalid)
	}
	if sub.QualificationID <= 0 {
		return Signature{}, fmt.Errorf("%w: qualificationId 必须为正整数", ErrInvalid)
	}
	var out Signature
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		cur, err := scanSignature(tx.QueryRow(ctx, signatureSelect+` WHERE id = $1::uuid FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if cur.Status != SignatureDraft && cur.Status != SignatureRejected {
			return fmt.Errorf("%w: 只有 draft 或 rejected 状态的签名可以提交审核（当前 %s）", ErrConflict, cur.Status)
		}
		if _, err := tx.Exec(ctx, `
UPDATE sms_signatures SET status = 'submitted', updated_at = now() WHERE id = $1::uuid`, id); err != nil {
			return err
		}
		meta := map[string]any{
			"groupId": cur.GroupID, "name": cur.Name, "from": cur.Status, "status": SignatureSubmitted,
			"signSource": sub.SignSource, "qualificationId": sub.QualificationID,
		}
		if sub.SignType != nil {
			meta["signType"] = *sub.SignType
		}
		if remark != "" {
			meta["remark"] = remark
		}
		if sub.Resubmit {
			meta["resubmit"] = true
		}
		if err := smsAudit(ctx, tx, actor, "sms.signature.submit", "提交短信签名审核", "sms_signature", id, meta); err != nil {
			return err
		}
		out, err = scanSignature(tx.QueryRow(ctx, signatureSelect+` WHERE id = $1::uuid`, id))
		return err
	})
	if err != nil {
		return Signature{}, wrapStoreError("mark signature submitted", err)
	}
	return out, nil
}

// ApplySignatureSyncStatus updates the local signature status with the
// provider-reported review state and writes sms.signature.sync audit. An
// already-approved signature stays approved when the provider still reports
// approved (no change, no audit rewrite of status). Returns the updated row
// and whether it changed.
func (s *Store) ApplySignatureSyncStatus(ctx context.Context, id, status string, actor Actor) (Signature, bool, error) {
	if !validSignatureStatus(status) {
		return Signature{}, false, fmt.Errorf("%w: 签名状态不合法", ErrInvalid)
	}
	var (
		out     Signature
		changed bool
	)
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		cur, err := scanSignature(tx.QueryRow(ctx, signatureSelect+` WHERE id = $1::uuid FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if cur.Status == SignatureApproved && status == SignatureApproved {
			out = cur
			return nil
		}
		if cur.Status == status {
			out = cur
			return nil
		}
		if _, err := tx.Exec(ctx, `
UPDATE sms_signatures SET status = $2, updated_at = now() WHERE id = $1::uuid`, id, status); err != nil {
			return err
		}
		if err := smsAudit(ctx, tx, actor, "sms.signature.sync", "同步短信签名审核状态", "sms_signature", id, map[string]any{
			"groupId": cur.GroupID, "name": cur.Name, "from": cur.Status, "to": status,
		}); err != nil {
			return err
		}
		out, err = scanSignature(tx.QueryRow(ctx, signatureSelect+` WHERE id = $1::uuid`, id))
		changed = true
		return err
	})
	if err != nil {
		return Signature{}, false, wrapStoreError("apply signature sync status", err)
	}
	return out, changed, nil
}

func wrapStoreError(op string, err error) error {
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalid) ||
		errors.Is(err, ErrUnsupportedProvider) || errors.Is(err, ErrNotConfigured) {
		return err
	}
	return fmt.Errorf("sms: %s: %w", op, err)
}

// ---------------------------------------------------------------------------
// templates
// ---------------------------------------------------------------------------

const templateSelect = `
SELECT id::text, group_id::text, name, description, category, content, variables, status,
       provider_refs, version, created_at, updated_at
FROM sms_templates`

func scanTemplate(row pgx.Row) (Template, error) {
	var t Template
	var varsRaw, refsRaw []byte
	err := row.Scan(&t.ID, &t.GroupID, &t.Name, &t.Description, &t.Category, &t.Content,
		&varsRaw, &t.Status, &refsRaw, &t.Version, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return t, err
	}
	if len(varsRaw) > 0 {
		_ = json.Unmarshal(varsRaw, &t.Variables)
	}
	if t.Variables == nil {
		t.Variables = []VariableSpec{}
	}
	if len(refsRaw) > 0 {
		_ = json.Unmarshal(refsRaw, &t.ProviderRefs)
	}
	return t, nil
}

func (s *Store) ListTemplates(ctx context.Context, groupID, category, status string) ([]Template, error) {
	where := []string{"group_id = $1::uuid"}
	args := []any{groupID}
	if category != "" {
		args = append(args, category)
		where = append(where, fmt.Sprintf("category = $%d", len(args)))
	}
	if status != "" {
		args = append(args, status)
		where = append(where, fmt.Sprintf("status = $%d", len(args)))
	}
	rows, err := s.pool.Query(ctx, templateSelect+` WHERE `+strings.Join(where, " AND ")+` ORDER BY created_at DESC, id DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("sms: list templates: %w", err)
	}
	defer rows.Close()
	out := make([]Template, 0)
	for rows.Next() {
		tpl, scanErr := scanTemplate(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("sms: scan template: %w", scanErr)
		}
		out = append(out, tpl)
	}
	return out, rows.Err()
}

func (s *Store) GetTemplate(ctx context.Context, id string) (Template, error) {
	tpl, err := scanTemplate(s.pool.QueryRow(ctx, templateSelect+` WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Template{}, ErrNotFound
	}
	if err != nil {
		return Template{}, fmt.Errorf("sms: get template: %w", err)
	}
	return tpl, nil
}

type TemplateCreate struct {
	Name         string
	Description  string
	Category     string
	Content      string
	Variables    []VariableSpec
	ProviderRefs ProviderRefs
}

func validateTemplateCreate(in TemplateCreate) (TemplateCreate, []VariableSpec, error) {
	in.Name = strings.TrimSpace(in.Name)
	if n := len([]rune(in.Name)); n < 1 || n > 64 {
		return in, nil, fmt.Errorf("%w: 模板名称不能为空且不超过 64 字", ErrInvalid)
	}
	in.Description = strings.TrimSpace(in.Description)
	if len([]rune(in.Description)) > 500 {
		return in, nil, fmt.Errorf("%w: 描述不能超过 500 字", ErrInvalid)
	}
	in.Content = strings.TrimSpace(in.Content)
	in.Category = strings.TrimSpace(in.Category)
	if in.Category == "" {
		in.Category = CategoryNotification
	}
	specs, verr := ParseTemplate(TemplateInput{Category: in.Category, Content: in.Content, Variables: in.Variables})
	if verr != nil {
		return in, nil, fmt.Errorf("%w: %s", ErrInvalid, verr.Message)
	}
	if len(specs) > 0 && len(in.Variables) > 0 {
		in.Variables = specs
	} else {
		in.Variables = specs
	}
	return in, specs, nil
}

func (s *Store) CreateTemplate(ctx context.Context, groupID string, in TemplateCreate, actor Actor) (Template, error) {
	if _, err := s.GetGroup(ctx, groupID); err != nil {
		return Template{}, err
	}
	norm, _, err := validateTemplateCreate(in)
	if err != nil {
		return Template{}, err
	}
	id, err := NewID()
	if err != nil {
		return Template{}, err
	}
	varsJSON, _ := json.Marshal(norm.Variables)
	refsJSON, _ := json.Marshal(norm.ProviderRefs)
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO sms_templates (id, group_id, name, description, category, content, variables, status, provider_refs, version, created_by)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7::jsonb, 'draft', $8::jsonb, 1, $9::uuid)`,
			id, groupID, norm.Name, norm.Description, norm.Category, norm.Content, string(varsJSON), string(refsJSON), nullableActorID(actor)); err != nil {
			return err
		}
		return smsAudit(ctx, tx, actor, "sms.template.create", "创建短信模板", "sms_template", id, map[string]any{
			"groupId": groupID, "name": norm.Name, "category": norm.Category,
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return Template{}, fmt.Errorf("%w: 该分组下已存在同名模板", ErrConflict)
		}
		return Template{}, fmt.Errorf("sms: create template: %w", err)
	}
	return s.GetTemplate(ctx, id)
}

type TemplatePatch struct {
	Name         *string
	Description  *string
	Category     *string
	Content      *string
	Variables    *[]VariableSpec
	ProviderRefs *ProviderRefs
}

func (s *Store) UpdateTemplate(ctx context.Context, id string, patch TemplatePatch, actor Actor) (Template, error) {
	current, err := s.GetTemplate(ctx, id)
	if err != nil {
		return Template{}, err
	}
	name, desc, category, content := current.Name, current.Description, current.Category, current.Content
	variables := current.Variables
	refs := current.ProviderRefs
	if patch.Name != nil {
		name = strings.TrimSpace(*patch.Name)
		if n := len([]rune(name)); n < 1 || n > 64 {
			return Template{}, fmt.Errorf("%w: 模板名称不能为空且不超过 64 字", ErrInvalid)
		}
	}
	if patch.Description != nil {
		desc = strings.TrimSpace(*patch.Description)
		if len([]rune(desc)) > 500 {
			return Template{}, fmt.Errorf("%w: 描述不能超过 500 字", ErrInvalid)
		}
	}
	contentChanged := false
	if patch.Category != nil {
		category = strings.TrimSpace(*patch.Category)
		contentChanged = true
	}
	if patch.Content != nil {
		content = strings.TrimSpace(*patch.Content)
		contentChanged = true
	}
	if patch.Variables != nil {
		variables = *patch.Variables
		contentChanged = true
	}
	if contentChanged {
		specs, verr := ParseTemplate(TemplateInput{Category: category, Content: content, Variables: variables})
		if verr != nil {
			return Template{}, fmt.Errorf("%w: %s", ErrInvalid, verr.Message)
		}
		variables = specs
		category = strings.TrimSpace(category)
		if category == "" {
			category = CategoryNotification
		}
	}
	if patch.ProviderRefs != nil {
		// Patch semantics for provider refs: a provided block only overwrites
		// the fields it actually sets, so updating templateCode cannot wipe the
		// saved signName (and vice versa).
		next := refs
		if patch.ProviderRefs.Aliyun != nil {
			if next.Aliyun == nil {
				next.Aliyun = &ProviderRef{}
			}
			if v := strings.TrimSpace(patch.ProviderRefs.Aliyun.TemplateCode); v != "" {
				next.Aliyun.TemplateCode = v
			}
			if v := strings.TrimSpace(patch.ProviderRefs.Aliyun.SignName); v != "" {
				next.Aliyun.SignName = v
			}
		}
		refs = next
	}
	status := current.Status
	version := current.Version
	if contentChanged {
		// Content edits always bump version and require re-approval. The old
		// upstream templateCode describes the previous content, so it is
		// cleared (signName is kept) — otherwise a stale mapping could be
		// synced/sent against the edited content and bypass review.
		version++
		status = TemplateDraft
		if refs.Aliyun != nil {
			refs.Aliyun.TemplateCode = ""
		}
	}
	varsJSON, _ := json.Marshal(variables)
	refsJSON, _ := json.Marshal(refs)
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
UPDATE sms_templates
SET name = $2, description = $3, category = $4, content = $5, variables = $6::jsonb,
    provider_refs = $7::jsonb, status = $8, version = $9, updated_at = now()
WHERE id = $1::uuid`, id, name, desc, category, content, string(varsJSON), string(refsJSON), status, version); err != nil {
			return err
		}
		return smsAudit(ctx, tx, actor, "sms.template.update", "更新短信模板", "sms_template", id, map[string]any{
			"name": name, "category": category, "status": status, "version": version, "contentChanged": contentChanged,
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return Template{}, fmt.Errorf("%w: 该分组下已存在同名模板", ErrConflict)
		}
		return Template{}, fmt.Errorf("sms: update template: %w", err)
	}
	return s.GetTemplate(ctx, id)
}

func (s *Store) DeleteTemplate(ctx context.Context, id string, actor Actor) error {
	if _, err := s.GetTemplate(ctx, id); err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sms_templates WHERE id = $1::uuid`, id); err != nil {
			return err
		}
		return smsAudit(ctx, tx, actor, "sms.template.delete", "删除短信模板", "sms_template", id, nil)
	})
}

// MarkTemplateSubmitted records that the provider accepted the template
// application: draft/rejected → submitted, provider_refs.aliyun gains the
// provider TemplateCode (and SignName when supplied), plus audit
// sms.template.submit. The provider code may be the Create result or the
// existing code of a rejected template updated via UpdateSmsTemplate; the
// handler passes the stored code back when Update echoes an empty code. A
// rejected → submitted transition is flagged `resubmit: true` in the audit.
func (s *Store) MarkTemplateSubmitted(ctx context.Context, id, templateCode, signName string, actor Actor) (Template, error) {
	templateCode = strings.TrimSpace(templateCode)
	signName = strings.TrimSpace(signName)
	if templateCode == "" {
		return Template{}, fmt.Errorf("%w: 上游未返回 templateCode", ErrInvalid)
	}
	if len([]rune(templateCode)) > 128 {
		return Template{}, fmt.Errorf("%w: templateCode 过长", ErrInvalid)
	}
	var out Template
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		cur, err := scanTemplate(tx.QueryRow(ctx, templateSelect+` WHERE id = $1::uuid FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if cur.Status != TemplateDraft && cur.Status != TemplateRejected {
			return fmt.Errorf("%w: 只有 draft 或 rejected 状态的模板可以提交审核（当前 %s）", ErrConflict, cur.Status)
		}
		refs := cur.ProviderRefs
		if refs.Aliyun == nil {
			refs.Aliyun = &ProviderRef{}
		}
		refs.Aliyun.TemplateCode = templateCode
		if signName != "" {
			refs.Aliyun.SignName = signName
		}
		refsJSON, _ := json.Marshal(refs)
		if _, err := tx.Exec(ctx, `
UPDATE sms_templates SET status = 'submitted', provider_refs = $2::jsonb, updated_at = now()
WHERE id = $1::uuid`, id, string(refsJSON)); err != nil {
			return err
		}
		meta := map[string]any{
			"groupId": cur.GroupID, "name": cur.Name, "category": cur.Category,
			"from": cur.Status, "status": TemplateSubmitted, "templateCode": templateCode, "signName": refs.Aliyun.SignName,
		}
		if cur.Status == TemplateRejected {
			meta["resubmit"] = true
		}
		if err := smsAudit(ctx, tx, actor, "sms.template.submit", "提交短信模板审核", "sms_template", id, meta); err != nil {
			return err
		}
		out, err = scanTemplate(tx.QueryRow(ctx, templateSelect+` WHERE id = $1::uuid`, id))
		return err
	})
	if err != nil {
		return Template{}, wrapStoreError("mark template submitted", err)
	}
	return out, nil
}

// ApplyTemplateSyncStatus updates the local template status with the
// provider-reported review state and writes sms.template.sync audit. Returns
// the updated row and whether it changed.
func (s *Store) ApplyTemplateSyncStatus(ctx context.Context, id, status string, actor Actor) (Template, bool, error) {
	if !validTemplateStatus(status) {
		return Template{}, false, fmt.Errorf("%w: 模板状态不合法", ErrInvalid)
	}
	var (
		out     Template
		changed bool
	)
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		cur, err := scanTemplate(tx.QueryRow(ctx, templateSelect+` WHERE id = $1::uuid FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if cur.Status == TemplateApproved && status == TemplateApproved {
			out = cur
			return nil
		}
		if cur.Status == status {
			out = cur
			return nil
		}
		if _, err := tx.Exec(ctx, `
UPDATE sms_templates SET status = $2, updated_at = now() WHERE id = $1::uuid`, id, status); err != nil {
			return err
		}
		if err := smsAudit(ctx, tx, actor, "sms.template.sync", "同步短信模板审核状态", "sms_template", id, map[string]any{
			"groupId": cur.GroupID, "name": cur.Name, "from": cur.Status, "to": status,
		}); err != nil {
			return err
		}
		out, err = scanTemplate(tx.QueryRow(ctx, templateSelect+` WHERE id = $1::uuid`, id))
		changed = true
		return err
	})
	if err != nil {
		return Template{}, false, wrapStoreError("apply template sync status", err)
	}
	return out, changed, nil
}

// ---------------------------------------------------------------------------
// messages
// ---------------------------------------------------------------------------

const messageSelect = `
SELECT id::text, group_id::text, channel_id::text, signature_id::text, template_id::text,
       provider, provider_message_id, provider_request_id, to_masked, to_hash, body_masked,
       to_sealed, body_sealed, params_sealed,
       status, error_code, error_message, request_id, created_by::text,
       sent_at, delivered_at, created_at, updated_at
FROM sms_messages`

func scanMessage(row pgx.Row) (Message, error) {
	var m Message
	err := row.Scan(&m.ID, &m.GroupID, &m.ChannelID, &m.SignatureID, &m.TemplateID,
		&m.Provider, &m.ProviderMessageID, &m.ProviderRequestID, &m.ToMasked, &m.ToHash, &m.BodyMasked,
		&m.ToSealed, &m.BodySealed, &m.ParamsSealed,
		&m.Status, &m.ErrorCode, &m.ErrorMessage, &m.RequestID, &m.CreatedBy,
		&m.SentAt, &m.DeliveredAt, &m.CreatedAt, &m.UpdatedAt)
	return m, err
}

func (s *Store) FindMessageByRequestID(ctx context.Context, groupID, requestID string) (Message, bool, error) {
	m, err := scanMessage(s.pool.QueryRow(ctx, messageSelect+`
WHERE group_id = $1::uuid AND request_id = $2 LIMIT 1`, groupID, requestID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, false, nil
	}
	if err != nil {
		return Message{}, false, fmt.Errorf("sms: find message by request id: %w", err)
	}
	return m, true, nil
}

func (s *Store) GetMessage(ctx context.Context, id string) (Message, error) {
	m, err := scanMessage(s.pool.QueryRow(ctx, messageSelect+` WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	if err != nil {
		return Message{}, fmt.Errorf("sms: get message: %w", err)
	}
	return m, nil
}

func (s *Store) ListAttempts(ctx context.Context, messageID string) ([]Attempt, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id::text, message_id::text, attempt, channel_id::text, provider, status, error_code, error_message, created_at
FROM sms_message_attempts WHERE message_id = $1::uuid ORDER BY attempt ASC`, messageID)
	if err != nil {
		return nil, fmt.Errorf("sms: list attempts: %w", err)
	}
	defer rows.Close()
	out := make([]Attempt, 0)
	for rows.Next() {
		var a Attempt
		if err := rows.Scan(&a.ID, &a.MessageID, &a.Attempt, &a.ChannelID, &a.Provider, &a.Status, &a.ErrorCode, &a.ErrorMessage, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListMessages pages messages filtered by access scope.
func (s *Store) ListMessages(ctx context.Context, filter MessageFilter) ([]Message, int, error) {
	where := []string{}
	args := []any{}
	if filter.GroupID != "" {
		args = append(args, filter.GroupID)
		where = append(where, fmt.Sprintf("group_id = $%d::uuid", len(args)))
	} else if filter.GroupIDs != nil {
		if len(filter.GroupIDs) == 0 {
			return []Message{}, 0, nil
		}
		args = append(args, filter.GroupIDs)
		where = append(where, fmt.Sprintf("group_id = ANY($%d::uuid[])", len(args)))
	}
	if filter.Status != "" {
		if filter.Status == StatusFailed {
			// "failed" covers both send failures and delivery failures, matching
			// the KPI/usage "失败" figure (failed + deliveryFailed).
			where = append(where, "status IN ('failed', 'delivery_failed')")
		} else {
			args = append(args, filter.Status)
			where = append(where, fmt.Sprintf("status = $%d", len(args)))
		}
	}
	if filter.RequestID != "" {
		args = append(args, filter.RequestID)
		where = append(where, fmt.Sprintf("request_id = $%d", len(args)))
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM sms_messages`+clause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("sms: count messages: %w", err)
	}
	page, pageSize := filter.Page, filter.PageSize
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := s.pool.Query(ctx, messageSelect+clause+
		fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("sms: list messages: %w", err)
	}
	defer rows.Close()
	out := make([]Message, 0, pageSize)
	for rows.Next() {
		m, scanErr := scanMessage(rows)
		if scanErr != nil {
			return nil, 0, fmt.Errorf("sms: scan message: %w", scanErr)
		}
		out = append(out, m)
	}
	return out, total, rows.Err()
}

// SendExecution is the pre-validated send instruction executed inside one
// transaction (with an advisory lock when RequestID is present).
type SendExecution struct {
	MessageID    string
	GroupID      string
	ChannelID    string
	SignatureID  string
	TemplateID   string
	Provider     string
	To           string
	ToMasked     string
	ToHash       string
	ToSealed     []byte
	BodyMasked   string
	BodySealed   []byte
	ParamsSealed []byte
	RequestID    *string
	Segments     int
	SegmentsSet  bool
	CreatedBy    *string
}

// ProviderOutcome is the adapter's answer for one send.
type ProviderOutcome struct {
	Accepted      bool
	ProviderMsgID string
	ProviderReqID string
	ErrorCode     string
	ErrorMessage  string
	Retryable     bool
}

// ExecuteSend performs the provider call under the idempotency lock and writes
// message + attempt + usage + audit atomically. Returned bool is duplicate.
func (s *Store) ExecuteSend(ctx context.Context, exec SendExecution, actor Actor, call func(context.Context) (ProviderOutcome, error)) (Message, bool, error) {
	var (
		out       Message
		duplicate bool
	)
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if exec.RequestID != nil && *exec.RequestID != "" {
			key := "sms:send:" + exec.GroupID + ":" + *exec.RequestID
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1::text))`, key); err != nil {
				return err
			}
			existing, err := scanMessage(tx.QueryRow(ctx, messageSelect+`
WHERE group_id = $1::uuid AND request_id = $2 LIMIT 1`, exec.GroupID, *exec.RequestID))
			if err == nil {
				out = existing
				duplicate = true
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		outcome, callErr := call(ctx)
		if callErr != nil {
			outcome = ProviderOutcome{Accepted: false, ErrorCode: "transport_error", ErrorMessage: "上游请求失败"}
		}
		status := StatusSent
		var errCode, errMsg *string
		if !outcome.Accepted {
			status = StatusFailed
			code := strings.TrimSpace(outcome.ErrorCode)
			if code == "" {
				code = "provider_error"
			}
			msg := strings.TrimSpace(outcome.ErrorMessage)
			if msg == "" {
				msg = "上游拒绝发送"
			}
			errCode, errMsg = &code, &msg
		}
		var providerMsgID, providerReqID *string
		if outcome.ProviderMsgID != "" {
			v := outcome.ProviderMsgID
			providerMsgID = &v
		}
		if outcome.ProviderReqID != "" {
			v := outcome.ProviderReqID
			providerReqID = &v
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO sms_messages (
  id, group_id, channel_id, signature_id, template_id, provider,
  provider_message_id, provider_request_id, to_masked, to_hash, to_sealed,
  body_masked, body_sealed, params_sealed, status, error_code, error_message,
  request_id, created_by, sent_at
) VALUES (
  $1::uuid, $2::uuid, $3::uuid, $4::uuid, $5::uuid, $6,
  $7, $8, $9, $10, $11,
  $12, $13, $14, $15, $16, $17,
  $18, $19::uuid, $20
)`, exec.MessageID, exec.GroupID, exec.ChannelID, exec.SignatureID, exec.TemplateID, exec.Provider,
			providerMsgID, providerReqID, exec.ToMasked, exec.ToHash, exec.ToSealed,
			exec.BodyMasked, exec.BodySealed, exec.ParamsSealed, status, errCode, errMsg,
			exec.RequestID, exec.CreatedBy, time.Now().UTC()); err != nil {
			return err
		}
		attemptID, idErr := NewID()
		if idErr != nil {
			return idErr
		}
		attemptStatus := "sent"
		if status == StatusFailed {
			attemptStatus = "failed"
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO sms_message_attempts (id, message_id, attempt, channel_id, provider, status, error_code, error_message)
VALUES ($1::uuid, $2::uuid, 1, $3::uuid, $4, $5, $6, $7)`,
			attemptID, exec.MessageID, exec.ChannelID, exec.Provider, attemptStatus, errCode, errMsg); err != nil {
			return err
		}
		segments := exec.Segments
		if segments < 1 {
			segments = 1
		}
		usageID, idErr := NewID()
		if idErr != nil {
			return idErr
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO sms_usage_events (id, group_id, channel_id, message_id, provider, segments, outcome)
VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7)`,
			usageID, exec.GroupID, exec.ChannelID, exec.MessageID, exec.Provider, segments, status); err != nil {
			return err
		}
		meta := map[string]any{
			"groupId": exec.GroupID, "templateId": exec.TemplateID, "signatureId": exec.SignatureID,
			"channelId": exec.ChannelID, "provider": exec.Provider, "status": status,
			"toMasked": exec.ToMasked, "segments": segments,
		}
		if exec.RequestID != nil {
			meta["requestId"] = *exec.RequestID
		}
		if errCode != nil {
			meta["errorCode"] = *errCode
		}
		if err := smsAudit(ctx, tx, actor, "sms.message.send", "发送短信", "sms_message", exec.MessageID, meta); err != nil {
			return err
		}
		m, err := scanMessage(tx.QueryRow(ctx, messageSelect+` WHERE id = $1::uuid`, exec.MessageID))
		if err != nil {
			return err
		}
		out = m
		return nil
	})
	if err != nil {
		if isUniqueViolation(err) {
			// Lost a race on request_id after the lock (should be rare); return the winner.
			if exec.RequestID != nil {
				if existing, found, findErr := s.FindMessageByRequestID(ctx, exec.GroupID, *exec.RequestID); findErr == nil && found {
					return existing, true, nil
				}
			}
			return Message{}, false, fmt.Errorf("%w: 重复的发送请求", ErrConflict)
		}
		return Message{}, false, fmt.Errorf("sms: execute send: %w", err)
	}
	return out, duplicate, nil
}

// UpdateMessageStatus records a provider status transition and appends a
// delivery metering event. Returns the updated message and whether it changed.
func (s *Store) UpdateMessageStatus(ctx context.Context, id string, status string, errCode, errMsg string, actor Actor) (Message, bool, error) {
	var (
		out     Message
		changed bool
	)
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		cur, err := scanMessage(tx.QueryRow(ctx, messageSelect+` WHERE id = $1::uuid FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if cur.Status == status {
			out = cur
			return nil
		}
		// Transitions are monotonic and one-way: only a gateway-accepted `sent`
		// message can move to delivered or delivery_failed. Delivered/failed are
		// terminal (never downgraded back to sent or delivery_failed), and `sent`
		// never rewrites an existing row or appends a duplicate metering event.
		if cur.Status != StatusSent || (status != StatusDelivered && status != StatusDeliveryFailed) {
			out = cur
			return nil
		}
		var deliveredAt *time.Time
		if status == StatusDelivered {
			now := time.Now().UTC()
			deliveredAt = &now
		}
		var code, msg *string
		if errCode != "" {
			v := errCode
			code = &v
		}
		if errMsg != "" {
			v := errMsg
			msg = &v
		}
		if _, err := tx.Exec(ctx, `
UPDATE sms_messages
SET status = $2, delivered_at = COALESCE($3, delivered_at),
    error_code = COALESCE($4, error_code), error_message = COALESCE($5, error_message),
    updated_at = now()
WHERE id = $1::uuid`, id, status, deliveredAt, code, msg); err != nil {
			return err
		}
		usageID, idErr := NewID()
		if idErr != nil {
			return idErr
		}
		segments := 1
		if err := tx.QueryRow(ctx, `
SELECT COALESCE(MAX(segments), 1) FROM sms_usage_events WHERE message_id = $1::uuid`, id).Scan(&segments); err != nil {
			return err
		}
		channelID := cur.ChannelID
		if _, err := tx.Exec(ctx, `
INSERT INTO sms_usage_events (id, group_id, channel_id, message_id, provider, segments, outcome)
VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7)`,
			usageID, cur.GroupID, channelID, id, cur.Provider, segments, status); err != nil {
			return err
		}
		meta := map[string]any{"groupId": cur.GroupID, "from": cur.Status, "to": status}
		if errCode != "" {
			meta["errorCode"] = errCode
		}
		if err := smsAudit(ctx, tx, actor, "sms.message.sync", "同步短信送达状态", "sms_message", id, meta); err != nil {
			return err
		}
		m, err := scanMessage(tx.QueryRow(ctx, messageSelect+` WHERE id = $1::uuid`, id))
		if err != nil {
			return err
		}
		out = m
		changed = true
		return nil
	})
	if err != nil {
		return Message{}, false, fmt.Errorf("sms: update message status: %w", err)
	}
	return out, changed, nil
}

// ---------------------------------------------------------------------------
// usage
// ---------------------------------------------------------------------------

// usageQuerier is implemented by both *pgxpool.Pool and pgx.Tx so the summary
// and series queries can run in one snapshot.
type usageQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func usageWhereArgs(groupIDs []string, from, to *time.Time) (string, []any) {
	where := []string{"1=1"}
	args := []any{}
	if groupIDs != nil {
		args = append(args, groupIDs)
		where = append(where, fmt.Sprintf("group_id = ANY($%d::uuid[])", len(args)))
	}
	if from != nil {
		args = append(args, *from)
		where = append(where, fmt.Sprintf("created_at >= $%d", len(args)))
	}
	if to != nil {
		args = append(args, *to)
		where = append(where, fmt.Sprintf("created_at < $%d", len(args)))
	}
	return " WHERE " + strings.Join(where, " AND "), args
}

func usageSummaryQuery(ctx context.Context, q usageQuerier, groupIDs []string, from, to *time.Time) (UsageSummary, []UsageBreakdown, error) {
	clause, args := usageWhereArgs(groupIDs, from, to)
	rows, err := q.Query(ctx, `
WITH latest_events AS (
  SELECT DISTINCT ON (COALESCE(message_id::text, id::text)) message_id, provider, group_id, outcome, segments
  FROM sms_usage_events`+clause+`
  ORDER BY COALESCE(message_id::text, id::text), created_at DESC, id DESC
)
SELECT provider, group_id::text, outcome, count(*)::int, COALESCE(sum(segments), 0)::int
FROM latest_events
GROUP BY provider, group_id, outcome
ORDER BY provider, group_id, outcome`, args...)
	if err != nil {
		return UsageSummary{}, nil, fmt.Errorf("sms: usage summary: %w", err)
	}
	defer rows.Close()
	var summary UsageSummary
	items := make([]UsageBreakdown, 0)
	for rows.Next() {
		var b UsageBreakdown
		if err := rows.Scan(&b.Provider, &b.GroupID, &b.Outcome, &b.Count, &b.Segments); err != nil {
			return UsageSummary{}, nil, err
		}
		items = append(items, b)
		summary.Total += b.Count
		summary.Segments += b.Segments
		switch b.Outcome {
		case StatusSent:
			summary.Sent += b.Count
		case StatusDelivered:
			summary.Delivered += b.Count
		case StatusFailed:
			summary.Failed += b.Count
		case StatusDeliveryFailed:
			summary.DeliveryFailed += b.Count
		}
	}
	if err := rows.Err(); err != nil {
		return UsageSummary{}, nil, err
	}
	return summary, items, nil
}

func usageSeriesQuery(ctx context.Context, q usageQuerier, groupIDs []string, from, to *time.Time) ([]UsageDayBucket, error) {
	clause, args := usageWhereArgs(groupIDs, from, to)
	rows, err := q.Query(ctx, `
WITH filtered AS (
  SELECT COALESCE(message_id::text, id::text) AS message_key, id, created_at, outcome, segments
  FROM sms_usage_events`+clause+`
), per_message AS (
  SELECT message_key,
         (array_agg(date_trunc('day', created_at AT TIME ZONE 'UTC') ORDER BY created_at ASC, id ASC))[1] AS bucket_day,
         (array_agg(outcome ORDER BY created_at DESC, id DESC))[1] AS last_outcome,
         (array_agg(segments ORDER BY created_at DESC, id DESC))[1] AS last_segments
  FROM filtered
  GROUP BY message_key
)
SELECT to_char(bucket_day, 'YYYY-MM-DD') AS day, last_outcome, count(*)::int, COALESCE(sum(last_segments), 0)::int
FROM per_message
GROUP BY bucket_day, last_outcome
ORDER BY bucket_day ASC, last_outcome ASC`, args...)
	if err != nil {
		return nil, fmt.Errorf("sms: usage series: %w", err)
	}
	defer rows.Close()
	series := make([]UsageDayBucket, 0)
	index := map[string]int{}
	for rows.Next() {
		var (
			day      string
			outcome  string
			count    int
			segments int
		)
		if err := rows.Scan(&day, &outcome, &count, &segments); err != nil {
			return nil, err
		}
		idx, ok := index[day]
		if !ok {
			series = append(series, UsageDayBucket{Day: day})
			idx = len(series) - 1
			index[day] = idx
		}
		b := &series[idx]
		b.Total += count
		b.Segments += segments
		switch outcome {
		case StatusSent:
			b.Sent += count
		case StatusDelivered:
			b.Delivered += count
		case StatusFailed:
			b.Failed += count
		case StatusDeliveryFailed:
			b.DeliveryFailed += count
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return series, nil
}

// usageSeriesBetweenQueriesHook lets tests inject a concurrent committed write
// between the summary and series queries to prove both read one snapshot.
var usageSeriesBetweenQueriesHook func()

// Usage returns the append-only metering summary for the accessible groups.
func (s *Store) Usage(ctx context.Context, groupIDs []string, from, to *time.Time) (UsageSummary, []UsageBreakdown, error) {
	if groupIDs != nil && len(groupIDs) == 0 {
		return UsageSummary{}, []UsageBreakdown{}, nil
	}
	return usageSummaryQuery(ctx, s.pool, groupIDs, from, to)
}

// UsageSeries returns the per-UTC-day usage series for the accessible groups.
// Each message in the window is assigned to exactly one bucket — the UTC day of
// its earliest event in the window (normally the send day) — and classified by
// its latest outcome in the window (same latest-event semantics as Usage).
// Because the buckets partition the same message keys and outcomes as the
// summary, summing every bucket field equals Usage's summary for the same
// window and group set. Empty days are omitted (no fabricated zeros); buckets
// are ordered by day ascending.
func (s *Store) UsageSeries(ctx context.Context, groupIDs []string, from, to *time.Time) ([]UsageDayBucket, error) {
	if groupIDs != nil && len(groupIDs) == 0 {
		return []UsageDayBucket{}, nil
	}
	return usageSeriesQuery(ctx, s.pool, groupIDs, from, to)
}

// UsageWithSeries returns the summary, breakdown and (when withSeries is true)
// the per-day series from a single repeatable-read read-only transaction, so
// the series buckets always sum to the returned summary even while concurrent
// sends append events. The series is non-nil when requested (empty slice when
// the window has no events).
func (s *Store) UsageWithSeries(ctx context.Context, groupIDs []string, from, to *time.Time, withSeries bool) (UsageSummary, []UsageBreakdown, []UsageDayBucket, error) {
	if groupIDs != nil && len(groupIDs) == 0 {
		return UsageSummary{}, []UsageBreakdown{}, []UsageDayBucket{}, nil
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return UsageSummary{}, nil, nil, fmt.Errorf("sms: usage snapshot begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	summary, items, err := usageSummaryQuery(ctx, tx, groupIDs, from, to)
	if err != nil {
		return UsageSummary{}, nil, nil, err
	}
	if hook := usageSeriesBetweenQueriesHook; hook != nil {
		hook()
	}
	var series []UsageDayBucket
	if withSeries {
		series, err = usageSeriesQuery(ctx, tx, groupIDs, from, to)
		if err != nil {
			return UsageSummary{}, nil, nil, err
		}
		if series == nil {
			series = []UsageDayBucket{}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return UsageSummary{}, nil, nil, fmt.Errorf("sms: usage snapshot commit: %w", err)
	}
	return summary, items, series, nil
}

// ---------------------------------------------------------------------------
// provider list sync (templates/signatures from the provider account)
// ---------------------------------------------------------------------------

// RemoteItemResult describes what one provider-listed item did during a
// list sync: imported (new local row), updated (review status changed),
// unchanged (matched and already current), or skipped (not applied: e.g. a
// provider row whose content collides with a local template of another code
// or fails local validation).
type RemoteItemResult struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Action string `json:"action"`
}

// RemoteSyncResult is the outcome of one list sync (templates or signatures).
type RemoteSyncResult struct {
	Imported  int                `json:"imported"`
	Updated   int                `json:"updated"`
	Unchanged int                `json:"unchanged"`
	Skipped   int                `json:"skipped"`
	Items     []RemoteItemResult `json:"items"`
}

// SyncRemoteSignatures reconciles provider-listed signatures into the group by
// SignName: an existing row gets the provider review status; a missing one is
// imported with that status. Local draft rows are never deleted. Returns the
// result and whether anything changed (imported+updated>0).
func (s *Store) SyncRemoteSignatures(ctx context.Context, groupID string, listings []SignatureListing, actor Actor) (RemoteSyncResult, error) {
	if _, err := s.GetGroup(ctx, groupID); err != nil {
		return RemoteSyncResult{}, err
	}
	result := RemoteSyncResult{Items: make([]RemoteItemResult, 0, len(listings))}
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		for _, item := range listings {
			name := strings.TrimSpace(item.SignName)
			status := strings.TrimSpace(item.Status)
			if name == "" || !validSignatureStatus(status) || status == SignatureDraft {
				continue
			}
			var id, curStatus string
			scanErr := tx.QueryRow(ctx, `SELECT id::text, status FROM sms_signatures WHERE group_id = $1::uuid AND name = $2 FOR UPDATE`, groupID, name).Scan(&id, &curStatus)
			switch {
			case errors.Is(scanErr, pgx.ErrNoRows):
				// A new import must satisfy the DB name CHECK (2..25 runes);
				// an abnormal provider row is skipped instead of aborting the
				// whole sync transaction.
				if n := utf8.RuneCountInString(name); n < 2 || n > 25 {
					result.Skipped++
					result.Items = append(result.Items, RemoteItemResult{Key: name, Name: name, Status: status, Action: "skipped"})
					continue
				}
				newID, idErr := NewID()
				if idErr != nil {
					return idErr
				}
				if _, err := tx.Exec(ctx, `
INSERT INTO sms_signatures (id, group_id, name, provider, status, notes, created_by)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, '', $6::uuid)`,
					newID, groupID, name, ProviderAliyun, status, nullableActorID(actor)); err != nil {
					return err
				}
				result.Imported++
				result.Items = append(result.Items, RemoteItemResult{Key: name, Name: name, Status: status, Action: "imported"})
			case scanErr != nil:
				return scanErr
			case curStatus == status:
				result.Unchanged++
				result.Items = append(result.Items, RemoteItemResult{Key: name, Name: name, Status: status, Action: "unchanged"})
			default:
				if _, err := tx.Exec(ctx, `UPDATE sms_signatures SET status = $2, updated_at = now() WHERE id = $1::uuid`, id, status); err != nil {
					return err
				}
				result.Updated++
				result.Items = append(result.Items, RemoteItemResult{Key: name, Name: name, Status: status, Action: "updated"})
			}
		}
		meta := map[string]any{
			"groupId": groupID, "imported": result.Imported, "updated": result.Updated,
			"unchanged": result.Unchanged, "skipped": result.Skipped,
		}
		return smsAudit(ctx, tx, actor, "sms.signature.sync_remote", "从阿里云同步短信签名", "sms_group", groupID, meta)
	})
	if err != nil {
		return RemoteSyncResult{}, wrapStoreError("sync remote signatures", err)
	}
	return result, nil
}

// SyncRemoteTemplates reconciles provider-listed templates into the group by
// provider templateCode. An existing row matched by
// provider_refs.aliyun.templateCode gets the provider review status (and
// signName when missing); a missing one is imported with its provider
// templateCode, converted neutral content, category and review status. A
// provider row that fails local template validation, or whose name collides
// with a local row bound to a different templateCode, is skipped and reported.
func (s *Store) SyncRemoteTemplates(ctx context.Context, groupID string, listings []TemplateListing, actor Actor) (RemoteSyncResult, error) {
	if _, err := s.GetGroup(ctx, groupID); err != nil {
		return RemoteSyncResult{}, err
	}
	result := RemoteSyncResult{Items: make([]RemoteItemResult, 0, len(listings))}
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		for _, item := range listings {
			code := strings.TrimSpace(item.TemplateCode)
			status := strings.TrimSpace(item.Status)
			if code == "" || !validTemplateStatus(status) || status == TemplateDraft {
				continue
			}
			name := strings.TrimSpace(item.TemplateName)
			if name == "" {
				name = code
			}
			// Match by provider templateCode first.
			var id, curStatus string
			var refsRaw []byte
			scanErr := tx.QueryRow(ctx, `
SELECT id::text, status, provider_refs FROM sms_templates
WHERE group_id = $1::uuid AND provider_refs->'aliyun'->>'templateCode' = $2
FOR UPDATE`, groupID, code).Scan(&id, &curStatus, &refsRaw)
			if scanErr == nil {
				var refs ProviderRefs
				_ = json.Unmarshal(refsRaw, &refs)
				nextRefs := refs
				if nextRefs.Aliyun == nil {
					nextRefs.Aliyun = &ProviderRef{}
				}
				changedRefs := false
				if strings.TrimSpace(item.RelatedSignName) != "" && nextRefs.Aliyun.SignName == "" {
					nextRefs.Aliyun.SignName = strings.TrimSpace(item.RelatedSignName)
					changedRefs = true
				}
				if curStatus == status && !changedRefs {
					result.Unchanged++
					result.Items = append(result.Items, RemoteItemResult{Key: code, Name: name, Status: status, Action: "unchanged"})
					continue
				}
				nextJSON, _ := json.Marshal(nextRefs)
				if _, err := tx.Exec(ctx, `
UPDATE sms_templates SET status = $2, provider_refs = $3::jsonb, updated_at = now()
WHERE id = $1::uuid`, id, status, string(nextJSON)); err != nil {
					return err
				}
				result.Updated++
				result.Items = append(result.Items, RemoteItemResult{Key: code, Name: name, Status: status, Action: "updated"})
				continue
			}
			if !errors.Is(scanErr, pgx.ErrNoRows) {
				return scanErr
			}
			// New provider template: validate the converted neutral content and
			// import it. Local validation mirrors template creation (variables,
			// dialect, category rules); a provider template that fails local
			// rules is skipped rather than guessed at. Name length is checked
			// here too so an abnormal provider row cannot abort the whole sync
			// transaction on the DB CHECK (1..64 runes).
			if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
				result.Skipped++
				result.Items = append(result.Items, RemoteItemResult{Key: code, Name: name, Status: status, Action: "skipped"})
				continue
			}
			content := strings.TrimSpace(item.Content)
			// A residual provider-dialect placeholder (e.g. malformed "${x-y}")
			// would be rejected later by the submit dialect conversion; do not
			// import a template that can never be submitted.
			if strings.Contains(content, "${") {
				result.Skipped++
				result.Items = append(result.Items, RemoteItemResult{Key: code, Name: name, Status: status, Action: "skipped"})
				continue
			}
			category := strings.TrimSpace(item.Category)
			if category == "" {
				category = CategoryNotification
			}
			if verr := ValidateCategory(category); verr != nil {
				result.Skipped++
				result.Items = append(result.Items, RemoteItemResult{Key: code, Name: name, Status: status, Action: "skipped"})
				continue
			}
			specs, verr := ParseTemplate(TemplateInput{Category: category, Content: content})
			if verr != nil {
				result.Skipped++
				result.Items = append(result.Items, RemoteItemResult{Key: code, Name: name, Status: status, Action: "skipped"})
				continue
			}
			// Name collision with a local row bound to another (or no) code:
			// skip instead of failing the whole sync or overwriting local work.
			var existingID string
			collideErr := tx.QueryRow(ctx, `SELECT id::text FROM sms_templates WHERE group_id = $1::uuid AND name = $2`, groupID, name).Scan(&existingID)
			if collideErr == nil {
				result.Skipped++
				result.Items = append(result.Items, RemoteItemResult{Key: code, Name: name, Status: status, Action: "skipped"})
				continue
			}
			if !errors.Is(collideErr, pgx.ErrNoRows) {
				return collideErr
			}
			newID, idErr := NewID()
			if idErr != nil {
				return idErr
			}
			refs := ProviderRefs{Aliyun: &ProviderRef{TemplateCode: code, SignName: strings.TrimSpace(item.RelatedSignName)}}
			refsJSON, _ := json.Marshal(refs)
			varsJSON, _ := json.Marshal(specs)
			if _, err := tx.Exec(ctx, `
INSERT INTO sms_templates (id, group_id, name, description, category, content, variables, status, provider_refs, version, created_by)
VALUES ($1::uuid, $2::uuid, $3, '', $4, $5, $6::jsonb, $7, $8::jsonb, 1, $9::uuid)`,
				newID, groupID, name, category, content, string(varsJSON), status, string(refsJSON), nullableActorID(actor)); err != nil {
				if isUniqueViolation(err) {
					result.Skipped++
					result.Items = append(result.Items, RemoteItemResult{Key: code, Name: name, Status: status, Action: "skipped"})
					continue
				}
				return err
			}
			result.Imported++
			result.Items = append(result.Items, RemoteItemResult{Key: code, Name: name, Status: status, Action: "imported"})
		}
		meta := map[string]any{
			"groupId": groupID, "imported": result.Imported, "updated": result.Updated,
			"unchanged": result.Unchanged, "skipped": result.Skipped,
		}
		return smsAudit(ctx, tx, actor, "sms.template.sync_remote", "从阿里云同步短信模板", "sms_group", groupID, meta)
	})
	if err != nil {
		return RemoteSyncResult{}, wrapStoreError("sync remote templates", err)
	}
	return result, nil
}

func nullableActorID(actor Actor) any {
	if actor.AccountID == nil || *actor.AccountID == "" {
		return nil
	}
	return *actor.AccountID
}
