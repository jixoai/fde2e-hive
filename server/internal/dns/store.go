package dns

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Sentinel domain errors mapped by the HTTP layer.
var (
	ErrNotFound            = errors.New("dns: not found")
	ErrConflict            = errors.New("dns: conflict")
	ErrInvalid             = errors.New("dns: invalid input")
	ErrUnsupportedProvider = errors.New("dns: unsupported provider")
)

// Actor is the audit identity for one domain write.
type Actor struct {
	AccountID *string
	Name      string
	IP        *string
	UserAgent *string
}

// NewID returns a random RFC 4122 v4 UUID string.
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

// Store owns the domain_channels table.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore builds the domain store on a shared pool.
func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// DomainChannel is one domain upstream channel bound to a generic Aliyun RAM
// account.
type DomainChannel struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Provider          string     `json:"provider"`
	RamAccountID      string     `json:"ramAccountId"`
	RamAccountName    string     `json:"ramAccountName"`
	RamAccountStatus  string     `json:"ramAccountStatus"`
	AccessKeyIDMask   string     `json:"accessKeyIdMask"`
	SecretsConfigured bool       `json:"secretsConfigured"`
	Endpoint          string     `json:"endpoint"`
	Status            string     `json:"status"`
	Priority          int        `json:"priority"`
	LastCheckedAt     *time.Time `json:"lastCheckedAt"`
	LastCheckOk       *bool      `json:"lastCheckOk"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
}

// ChannelInput is the create payload.
type ChannelInput struct {
	ID           string
	Name         string
	Provider     string
	RamAccountID string
	Endpoint     string
	Status       string
	Priority     int
}

// ChannelPatch is the partial update payload.
type ChannelPatch struct {
	Name         *string
	RamAccountID *string
	Endpoint     *string
	Status       *string
	Priority     *int
}

type ChannelFilter struct {
	ID         string
	OnlyActive bool
}

func (s *Store) inTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("dns: begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("dns: commit transaction: %w", err)
	}
	return nil
}

func dnsAudit(ctx context.Context, tx pgx.Tx, actor Actor, eventType, summary, targetKind, targetID string, meta map[string]any) error {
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

// Audit records one domain record operation (no persistence for domain data
// itself; the audit row is the durable fact).
func (s *Store) Audit(ctx context.Context, actor Actor, eventType, summary, targetID string, meta map[string]any) error {
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return dnsAudit(ctx, tx, actor, eventType, summary, "domain_record", targetID, meta)
	})
}

const domainChannelSelect = `
SELECT c.id::text, c.name, c.provider, c.ram_account_id::text,
       r.name, r.status, r.access_key_id_masked,
       (r.access_key_id_sealed IS NOT NULL AND r.access_key_secret_sealed IS NOT NULL),
       c.endpoint, c.status, c.priority, c.last_checked_at, c.last_check_ok,
       c.created_at, c.updated_at
FROM domain_channels c
JOIN aliyun_ram_accounts r ON r.id = c.ram_account_id`

func scanDomainChannel(row pgx.Row) (DomainChannel, error) {
	var ch DomainChannel
	var lastAt pgtype.Timestamptz
	var lastOK pgtype.Bool
	err := row.Scan(&ch.ID, &ch.Name, &ch.Provider, &ch.RamAccountID,
		&ch.RamAccountName, &ch.RamAccountStatus, &ch.AccessKeyIDMask, &ch.SecretsConfigured,
		&ch.Endpoint, &ch.Status, &ch.Priority, &lastAt, &lastOK, &ch.CreatedAt, &ch.UpdatedAt)
	if err != nil {
		return ch, err
	}
	if lastAt.Valid {
		v := lastAt.Time
		ch.LastCheckedAt = &v
	}
	if lastOK.Valid {
		v := lastOK.Bool
		ch.LastCheckOk = &v
	}
	return ch, nil
}

// ListChannels returns every domain channel ordered by priority desc.
func (s *Store) ListChannels(ctx context.Context) ([]DomainChannel, error) {
	rows, err := s.pool.Query(ctx, domainChannelSelect+` ORDER BY c.priority DESC, c.created_at ASC`)
	if err != nil {
		return nil, fmt.Errorf("dns: list channels: %w", err)
	}
	defer rows.Close()
	out := make([]DomainChannel, 0)
	for rows.Next() {
		ch, scanErr := scanDomainChannel(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("dns: scan channel: %w", scanErr)
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// GetChannel returns one channel by id.
func (s *Store) GetChannel(ctx context.Context, id string) (DomainChannel, error) {
	ch, err := scanDomainChannel(s.pool.QueryRow(ctx, domainChannelSelect+` WHERE c.id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return DomainChannel{}, ErrNotFound
	}
	if err != nil {
		return DomainChannel{}, fmt.Errorf("dns: get channel: %w", err)
	}
	return ch, nil
}

// ActiveChannel returns the highest-priority active channel.
func (s *Store) ActiveChannel(ctx context.Context) (DomainChannel, error) {
	ch, err := scanDomainChannel(s.pool.QueryRow(ctx, domainChannelSelect+`
WHERE c.status = 'active' ORDER BY c.priority DESC, c.created_at ASC LIMIT 1`))
	if errors.Is(err, pgx.ErrNoRows) {
		return DomainChannel{}, ErrNotFound
	}
	if err != nil {
		return DomainChannel{}, fmt.Errorf("dns: active channel: %w", err)
	}
	return ch, nil
}

// CountByRamAccount counts domain channels bound to one RAM account.
func (s *Store) CountByRamAccount(ctx context.Context, ramAccountID string) (int, error) {
	var count int
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*)::int FROM domain_channels WHERE ram_account_id = $1::uuid`, ramAccountID).Scan(&count); err != nil {
		return 0, fmt.Errorf("dns: count channels by ram account: %w", err)
	}
	return count, nil
}

// RamAccountUsable verifies a RAM account exists and is active; it is used on
// create and on rebind/activation. Returns the account status.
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

func validateChannelInput(in ChannelInput) (string, error) {
	name := strings.TrimSpace(in.Name)
	if len([]rune(name)) == 0 || len([]rune(name)) > 64 {
		return "", fmt.Errorf("%w: 通道名称不能为空且不超过 64 字", ErrInvalid)
	}
	provider := strings.TrimSpace(in.Provider)
	if provider == "" {
		provider = ProviderAliyun
	}
	if provider != ProviderAliyun {
		return "", fmt.Errorf("%w: 暂不支持 provider %q", ErrUnsupportedProvider, provider)
	}
	if !uuidPattern.MatchString(strings.TrimSpace(in.RamAccountID)) {
		return "", fmt.Errorf("%w: 阿里云 RAM 账户不存在或已停用", ErrInvalid)
	}
	if in.Priority < 0 || in.Priority > 10000 {
		return "", fmt.Errorf("%w: priority 须在 0–10000", ErrInvalid)
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "disabled" {
		return "", fmt.Errorf("%w: status 只能是 active 或 disabled", ErrInvalid)
	}
	return provider, nil
}

// CreateChannel inserts a domain channel; the bound RAM account must exist and
// be active.
func (s *Store) CreateChannel(ctx context.Context, in ChannelInput, actor Actor) (DomainChannel, error) {
	provider, err := validateChannelInput(in)
	if err != nil {
		return DomainChannel{}, err
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = "active"
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id, err = NewID()
		if err != nil {
			return DomainChannel{}, err
		}
	}
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := ramAccountUsable(ctx, tx, strings.TrimSpace(in.RamAccountID)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO domain_channels (id, name, provider, ram_account_id, endpoint, status, priority, created_by)
VALUES ($1::uuid, $2, $3, $4::uuid, $5, $6, $7, $8::uuid)`,
			id, strings.TrimSpace(in.Name), provider, strings.TrimSpace(in.RamAccountID),
			strings.TrimSpace(in.Endpoint), status, in.Priority, nullableActorID(actor)); err != nil {
			return err
		}
		return dnsAudit(ctx, tx, actor, "domain.channel.create", "创建域名通道", "domain_channel", id, map[string]any{
			"name": strings.TrimSpace(in.Name), "provider": provider,
			"ramAccountId": strings.TrimSpace(in.RamAccountID), "status": status,
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return DomainChannel{}, fmt.Errorf("%w: 已存在同名域名通道", ErrConflict)
		}
		return DomainChannel{}, fmt.Errorf("dns: create channel: %w", err)
	}
	return s.GetChannel(ctx, id)
}

// UpdateChannel applies a partial update. Rebinding or enabling requires an
// active RAM account; editing other fields stays allowed.
func (s *Store) UpdateChannel(ctx context.Context, id string, patch ChannelPatch, actor Actor) (DomainChannel, error) {
	current, err := s.GetChannel(ctx, id)
	if err != nil {
		return DomainChannel{}, err
	}
	name := current.Name
	if patch.Name != nil {
		name = strings.TrimSpace(*patch.Name)
		if name == "" || len([]rune(name)) > 64 {
			return DomainChannel{}, fmt.Errorf("%w: 通道名称不能为空且不超过 64 字", ErrInvalid)
		}
	}
	ramAccountID := current.RamAccountID
	if patch.RamAccountID != nil {
		next := strings.TrimSpace(*patch.RamAccountID)
		if !uuidPattern.MatchString(next) {
			return DomainChannel{}, fmt.Errorf("%w: 阿里云 RAM 账户不存在或已停用", ErrInvalid)
		}
		ramAccountID = next
	}
	endpoint := current.Endpoint
	if patch.Endpoint != nil {
		endpoint = strings.TrimSpace(*patch.Endpoint)
		if len(endpoint) > 512 {
			return DomainChannel{}, fmt.Errorf("%w: endpoint 过长", ErrInvalid)
		}
	}
	status := current.Status
	if patch.Status != nil {
		status = strings.TrimSpace(*patch.Status)
		if status != "active" && status != "disabled" {
			return DomainChannel{}, fmt.Errorf("%w: status 只能是 active 或 disabled", ErrInvalid)
		}
	}
	priority := current.Priority
	if patch.Priority != nil {
		priority = *patch.Priority
		if priority < 0 || priority > 10000 {
			return DomainChannel{}, fmt.Errorf("%w: priority 须在 0–10000", ErrInvalid)
		}
	}
	err = s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		bindingChanged := patch.RamAccountID != nil && ramAccountID != current.RamAccountID
		activating := status == "active" && current.Status != "active"
		if bindingChanged || activating {
			if _, err := ramAccountUsable(ctx, tx, ramAccountID); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
UPDATE domain_channels
SET name = $2, ram_account_id = $3::uuid, endpoint = $4, status = $5, priority = $6, updated_at = now()
WHERE id = $1::uuid`, id, name, ramAccountID, endpoint, status, priority); err != nil {
			return err
		}
		return dnsAudit(ctx, tx, actor, "domain.channel.update", "更新域名通道", "domain_channel", id, map[string]any{
			"name": name, "ramAccountId": ramAccountID, "status": status, "priority": priority,
			"ramAccountChanged": bindingChanged,
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return DomainChannel{}, fmt.Errorf("%w: 已存在同名域名通道", ErrConflict)
		}
		return DomainChannel{}, fmt.Errorf("dns: update channel: %w", err)
	}
	return s.GetChannel(ctx, id)
}

// DeleteChannel removes a domain channel. Domain channels are not protected by
// SMS-style history, so delete is always allowed; the audit row is kept.
func (s *Store) DeleteChannel(ctx context.Context, id string, actor Actor) error {
	if _, err := s.GetChannel(ctx, id); err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM domain_channels WHERE id = $1::uuid`, id); err != nil {
			return err
		}
		return dnsAudit(ctx, tx, actor, "domain.channel.delete", "删除域名通道", "domain_channel", id, nil)
	})
}

// RecordCheck persists the channel connectivity test result and audits it.
func (s *Store) RecordCheck(ctx context.Context, id string, ok bool, checkedAt time.Time, latencyMs int64, actor Actor) error {
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
UPDATE domain_channels
SET last_checked_at = $2, last_check_ok = $3, updated_at = now()
WHERE id = $1::uuid`, id, checkedAt, ok)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return dnsAudit(ctx, tx, actor, "domain.channel.test", "测试域名通道", "domain_channel", id, map[string]any{
			"ok": ok, "latencyMs": latencyMs,
		})
	})
}

func nullableActorID(actor Actor) *string {
	if actor.AccountID == nil || strings.TrimSpace(*actor.AccountID) == "" {
		return nil
	}
	return actor.AccountID
}

func isUniqueViolation(err error) bool {
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		return pgErr.SQLState() == "23505"
	}
	return false
}
