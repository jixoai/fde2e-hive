package pay

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	kitqr "github.com/jixoai/pay-kit/qr"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
)

// Channel kinds (design §2.1). Only static_qr_alipay is implemented in phase 1.
const (
	ChannelKindStaticQRAlipay = "static_qr_alipay"
	ChannelKindAlipayMerchant = "alipay_merchant"
)

// Channel statuses.
const (
	ChannelStatusActive   = "active"
	ChannelStatusPaused   = "paused"
	ChannelStatusDisabled = "disabled"
)

// ChannelConfig is the sealed configuration of a static_qr_alipay channel.
type ChannelConfig struct {
	AlipayAppID        string `json:"alipayAppId"`
	PrivateKeyPEM      string `json:"privateKeyPem"`
	AlipayPublicKeyPEM string `json:"alipayPublicKeyPem"`
	QRCodePayload      string `json:"qrCodePayload"`
	// AmountQRCodes maps payable amount (cents, decimal string key) to a
	// per-amount Alipay collection-code payload. Optional; when the order's
	// payable_cents has an entry the checkout QR uses it instead of QRCodePayload.
	AmountQRCodes        map[string]string `json:"amountQrCodes,omitempty"`
	Endpoint             string            `json:"endpoint,omitempty"`
	AppCertSN            string            `json:"appCertSn,omitempty"`
	AlipayRootCertSN     string            `json:"alipayRootCertSn,omitempty"`
	ExpectedAlipayCertSN string            `json:"expectedAlipayCertSn,omitempty"`
}

// Channel is the non-sensitive projection of a pay_channels row.
type Channel struct {
	ID                  string         `json:"id"`
	OwnerAccountID      string         `json:"ownerAccountId"`
	Kind                string         `json:"kind"`
	Label               string         `json:"label"`
	Status              string         `json:"status"`
	ConfigMeta          map[string]any `json:"configMeta"`
	ScanIntervalSeconds int            `json:"scanIntervalSeconds"`
	CooldownMs          int64          `json:"cooldownMs"`
	PayWindowSeconds    int            `json:"payWindowSeconds"`
	Revision            int            `json:"revision"`
	LastScanAt          *time.Time     `json:"lastScanAt,omitempty"`
	LastScanOK          *bool          `json:"lastScanOk,omitempty"`
	LastScanError       *string        `json:"lastScanError,omitempty"`
	LastScanAttemptAt   *time.Time     `json:"lastScanAttemptAt,omitempty"`
	CreatedAt           time.Time      `json:"createdAt"`
	UpdatedAt           time.Time      `json:"updatedAt"`
}

// ChannelCreateInput describes a new channel.
type ChannelCreateInput struct {
	OwnerAccountID      string
	Kind                string
	Label               string
	Config              ChannelConfig
	ScanIntervalSeconds *int
	CooldownMs          *int64
	PayWindowSeconds    *int
}

// ChannelPatch updates an existing channel; nil fields keep their value.
type ChannelPatch struct {
	Label               *string
	Status              *string
	Config              *ChannelConfig
	ScanIntervalSeconds *int
	CooldownMs          *int64
	PayWindowSeconds    *int
}

// ChannelCheckResult reports a connectivity test against the channel provider.
type ChannelCheckResult struct {
	OK         bool   `json:"ok"`
	ErrorKind  string `json:"errorKind,omitempty"`
	Error      string `json:"error,omitempty"`
	LatencyMs  int64  `json:"latencyMs"`
	SampleRows int    `json:"sampleRows"`
	TraceID    string `json:"traceId,omitempty"`
}

const (
	defaultScanIntervalSeconds = 60
	defaultCooldownMs          = 300000
	defaultPayWindowSeconds    = 600
	defaultAlipayEndpoint      = "https://openapi.alipay.com"
	amountQRCodesMaxCount      = 1000
)

// validateChannelConfig checks the shape of a channel config before sealing.
// Errors never echo config values.
func (s *Store) validateChannelConfig(kind string, cfg ChannelConfig) (ChannelConfig, map[string]any, error) {
	switch kind {
	case ChannelKindAlipayMerchant:
		return cfg, nil, errNotImplemented("企业支付宝渠道暂未实现")
	case ChannelKindStaticQRAlipay:
	default:
		return cfg, nil, errInvalid("渠道类型无效")
	}
	cfg.AlipayAppID = strings.TrimSpace(cfg.AlipayAppID)
	cfg.Endpoint = strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	cfg.QRCodePayload = strings.TrimSpace(cfg.QRCodePayload)
	if cfg.AlipayAppID == "" || strings.ContainsAny(cfg.AlipayAppID, ", \t\r\n") {
		return cfg, nil, errInvalid("支付宝应用 ID 无效")
	}
	if err := validateRSAPrivateKeyPEM(cfg.PrivateKeyPEM); err != nil {
		return cfg, nil, errInvalid("应用私钥无效")
	}
	if err := validateRSAPublicKeyPEM(cfg.AlipayPublicKeyPEM); err != nil {
		return cfg, nil, errInvalid("支付宝公钥无效")
	}
	payload, qerr := kitqr.ValidatePayload(cfg.QRCodePayload)
	if qerr != nil {
		return cfg, nil, errInvalid("收款码内容无效")
	}
	amountCodes, aerr := validateAmountQRCodes(cfg.AmountQRCodes)
	if aerr != nil {
		return cfg, nil, aerr
	}
	cfg.AmountQRCodes = amountCodes
	if cfg.Endpoint == "" {
		cfg.Endpoint = defaultAlipayEndpoint
	}
	if err := s.validateProviderEndpoint(cfg.Endpoint); err != nil {
		return cfg, nil, err
	}
	meta := map[string]any{
		"appId":             cfg.AlipayAppID,
		"endpoint":          cfg.Endpoint,
		"qrCodeId":          kitqr.ParseCollectionCodeID(payload.Value),
		"qrFingerprint":     fingerprint(payload.Value),
		"qrKind":            string(payload.Kind),
		"alipayKeyReady":    true,
		"qrPayloadPresent":  true,
		"amountQrCount":     len(amountCodes),
		"lastScanErrorKind": "",
	}
	return cfg, meta, nil
}

// validateAmountQRCodes normalizes and validates the optional per-amount QR
// library: keys are canonical decimal cents in [1, 9999999999], values are
// valid Alipay collection payloads, at most 1000 entries. Errors never echo
// payload values.
func validateAmountQRCodes(raw map[string]string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > amountQRCodesMaxCount {
		return nil, errInvalid("按金额收款码数量不能超过 1000 条")
	}
	out := make(map[string]string, len(raw))
	for key, value := range raw {
		trimmedKey := strings.TrimSpace(key)
		cents, perr := strconv.ParseInt(trimmedKey, 10, 64)
		if perr != nil || cents < 1 || cents > 9999999999 {
			return nil, errInvalid("按金额收款码的金额无效")
		}
		canonical := strconv.FormatInt(cents, 10)
		if _, exists := out[canonical]; exists {
			return nil, errInvalid("按金额收款码金额重复")
		}
		payload, qerr := kitqr.ValidatePayload(strings.TrimSpace(value))
		if qerr != nil {
			return nil, errInvalid("按金额收款码内容无效")
		}
		out[canonical] = payload.Value
	}
	return out, nil
}

// validateProviderEndpoint allows only the official production gateway, or a
// loopback endpoint in local-development mode (tests inject httptest servers).
func (s *Store) validateProviderEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return errInvalid("渠道接口地址无效")
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "https" && host == "openapi.alipay.com" && (u.Port() == "" || u.Port() == "443") {
		return nil
	}
	if s.AllowLocalhostCallbacks && (host == "127.0.0.1" || host == "localhost" || host == "::1") &&
		(u.Scheme == "https" || u.Scheme == "http") {
		return nil
	}
	return errInvalid("渠道接口地址不在允许范围")
}

func validateChannelLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if n := utf8.RuneCountInString(label); n < 1 || n > 80 {
		return "", errInvalid("渠道名称长度需为 1~80 字")
	}
	return label, nil
}

func validateChannelStatus(status string) error {
	switch status {
	case ChannelStatusActive, ChannelStatusPaused, ChannelStatusDisabled:
		return nil
	default:
		return errInvalid("渠道状态无效")
	}
}

const channelColumns = `id::text, owner_account_id::text, kind, label, status, config_meta::text,
	scan_interval_seconds, cooldown_ms, pay_window_seconds, revision,
	last_scan_at, last_scan_ok, last_scan_error, last_scan_attempt_at, created_at, updated_at`

func scanChannel(row pgx.Row) (Channel, error) {
	var ch Channel
	var metaRaw string
	var lastScanAt, lastScanAttemptAt pgtype.Timestamptz
	var lastScanOK pgtype.Bool
	var lastScanErr pgtype.Text
	if err := row.Scan(&ch.ID, &ch.OwnerAccountID, &ch.Kind, &ch.Label, &ch.Status, &metaRaw,
		&ch.ScanIntervalSeconds, &ch.CooldownMs, &ch.PayWindowSeconds, &ch.Revision,
		&lastScanAt, &lastScanOK, &lastScanErr, &lastScanAttemptAt, &ch.CreatedAt, &ch.UpdatedAt); err != nil {
		return Channel{}, err
	}
	ch.ConfigMeta = map[string]any{}
	if metaRaw != "" {
		_ = json.Unmarshal([]byte(metaRaw), &ch.ConfigMeta)
	}
	ch.LastScanAt = tsPtr(lastScanAt)
	ch.LastScanOK = boolPtr(lastScanOK)
	ch.LastScanError = textPtr(lastScanErr)
	ch.LastScanAttemptAt = tsPtr(lastScanAttemptAt)
	return ch, nil
}

// CreateChannel inserts a channel (sealed config) and audits in one tx.
func (s *Store) CreateChannel(ctx context.Context, in ChannelCreateInput, actor Actor) (Channel, error) {
	label, err := validateChannelLabel(in.Label)
	if err != nil {
		return Channel{}, err
	}
	if strings.TrimSpace(in.OwnerAccountID) == "" {
		return Channel{}, errInvalid("缺少归属账号")
	}
	kind := strings.TrimSpace(in.Kind)
	cfg, meta, err := s.validateChannelConfig(kind, in.Config)
	if err != nil {
		s.recordFailureAudit(ctx, actor, "pay.channel.created", "创建渠道失败", "pay_channel", "", map[string]any{
			"reason": errorCodeOr(err, "invalid"),
		})
		return Channel{}, err
	}
	scanInterval := defaultScanIntervalSeconds
	if in.ScanIntervalSeconds != nil {
		scanInterval = *in.ScanIntervalSeconds
	}
	if scanInterval < 1 || scanInterval > 3600 {
		return Channel{}, errInvalid("查账间隔需在 1~3600 秒内")
	}
	cooldown := int64(defaultCooldownMs)
	if in.CooldownMs != nil {
		cooldown = *in.CooldownMs
	}
	if cooldown < 0 {
		return Channel{}, errInvalid("冷却时间不能为负")
	}
	payWindow := defaultPayWindowSeconds
	if in.PayWindowSeconds != nil {
		payWindow = *in.PayWindowSeconds
	}
	if payWindow < 0 {
		return Channel{}, errInvalid("支付时间窗不能为负")
	}

	id, err := NewID()
	if err != nil {
		return Channel{}, errInternal("生成渠道 ID 失败")
	}
	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		return Channel{}, errInternal("编码渠道配置失败")
	}
	sealed, err := seal(s.key, cfgJSON, aadChannel(id, "config"))
	if err != nil {
		return Channel{}, err
	}
	meta["label"] = label
	metaJSON, _ := json.Marshal(meta)
	now := s.now()

	var created Channel
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `
			INSERT INTO pay_channels (
				id, owner_account_id, kind, label, status, sealed_config, config_meta,
				scan_interval_seconds, cooldown_ms, pay_window_seconds, revision, created_at, updated_at
			) VALUES ($1::uuid, $2::uuid, $3, $4, 'active', $5, $6::jsonb, $7, $8, $9, 0, $10, $10)
			RETURNING `+channelColumns,
			id, in.OwnerAccountID, kind, label, sealed, string(metaJSON),
			scanInterval, cooldown, payWindow, now)
		ch, err := scanChannel(row)
		if err != nil {
			return err
		}
		if err := s.auditTx(ctx, tx, actor, "pay.channel.created", "创建交易渠道", "pay_channel", id, audit.SeverityInfo, map[string]any{
			"channelId": id, "kind": ch.Kind, "label": ch.Label, "ownerAccountId": ch.OwnerAccountID, "appId": cfg.AlipayAppID,
		}); err != nil {
			return err
		}
		created = ch
		return nil
	})
	if txErr != nil {
		if isUniqueViolation(txErr) {
			return Channel{}, errConflict(CodeConflict, "同归属下已有同名渠道")
		}
		return Channel{}, txErr
	}
	return created, nil
}

func errorCodeOr(err error, fallback string) string {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	return fallback
}

// GetChannel reads one channel by id.
func (s *Store) GetChannel(ctx context.Context, id string) (Channel, error) {
	if !isUUID(id) {
		return Channel{}, errNotFound("渠道")
	}
	row := s.pool.QueryRow(ctx, `SELECT `+channelColumns+` FROM pay_channels WHERE id = $1::uuid`, id)
	ch, err := scanChannel(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Channel{}, errNotFound("渠道")
	}
	if err != nil {
		return Channel{}, errInternal("读取渠道失败")
	}
	return ch, nil
}

// ListChannels lists channels, optionally scoped to one owner.
func (s *Store) ListChannels(ctx context.Context, ownerAccountID *string) ([]Channel, error) {
	var rows pgx.Rows
	var err error
	if ownerAccountID != nil && strings.TrimSpace(*ownerAccountID) != "" {
		rows, err = s.pool.Query(ctx, `SELECT `+channelColumns+` FROM pay_channels WHERE owner_account_id = $1::uuid ORDER BY created_at DESC, id DESC`, *ownerAccountID)
	} else {
		rows, err = s.pool.Query(ctx, `SELECT `+channelColumns+` FROM pay_channels ORDER BY created_at DESC, id DESC`)
	}
	if err != nil {
		return nil, errInternal("读取渠道列表失败")
	}
	defer rows.Close()
	out := make([]Channel, 0)
	for rows.Next() {
		ch, err := scanChannel(rows)
		if err != nil {
			return nil, errInternal("读取渠道列表失败")
		}
		out = append(out, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取渠道列表失败")
	}
	return out, nil
}

// channelConfig decrypts and decodes the channel's sealed config.
func (s *Store) channelConfig(ctx context.Context, id string) (ChannelConfig, error) {
	var sealed []byte
	err := s.pool.QueryRow(ctx, `SELECT sealed_config FROM pay_channels WHERE id = $1::uuid`, id).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return ChannelConfig{}, errNotFound("渠道")
	}
	if err != nil {
		return ChannelConfig{}, errInternal("读取渠道配置失败")
	}
	plain, err := open(s.key, sealed, aadChannel(id, "config"))
	if err != nil {
		return ChannelConfig{}, err
	}
	var cfg ChannelConfig
	if err := json.Unmarshal(plain, &cfg); err != nil {
		return ChannelConfig{}, errInternal("解析渠道配置失败")
	}
	return cfg, nil
}

// UpdateChannel applies a patch and audits the change.
func (s *Store) UpdateChannel(ctx context.Context, id string, patch ChannelPatch, actor Actor) (Channel, error) {
	if !isUUID(id) {
		return Channel{}, errNotFound("渠道")
	}
	var updated Channel
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `SELECT `+channelColumns+` FROM pay_channels WHERE id = $1::uuid FOR UPDATE`, id)
		current, err := scanChannel(row)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("渠道")
		}
		if err != nil {
			return errInternal("读取渠道失败")
		}
		next := current
		if patch.Label != nil {
			label, err := validateChannelLabel(*patch.Label)
			if err != nil {
				return err
			}
			next.Label = label
		}
		if patch.Status != nil {
			if err := validateChannelStatus(*patch.Status); err != nil {
				return err
			}
			next.Status = *patch.Status
		}
		if patch.ScanIntervalSeconds != nil {
			if *patch.ScanIntervalSeconds < 1 || *patch.ScanIntervalSeconds > 3600 {
				return errInvalid("查账间隔需在 1~3600 秒内")
			}
			next.ScanIntervalSeconds = *patch.ScanIntervalSeconds
		}
		if patch.CooldownMs != nil {
			if *patch.CooldownMs < 0 {
				return errInvalid("冷却时间不能为负")
			}
			next.CooldownMs = *patch.CooldownMs
		}
		if patch.PayWindowSeconds != nil {
			if *patch.PayWindowSeconds < 0 {
				return errInvalid("支付时间窗不能为负")
			}
			next.PayWindowSeconds = *patch.PayWindowSeconds
		}

		var sealedCipher []byte
		if patch.Config != nil {
			// Update semantics are partial: omitted fields keep their sealed
			// values so an owner can rotate the per-amount QR library (or one
			// credential) without re-entering everything. amountQrCodes follows
			// the same rule: nil (omitted) preserves, {} clears.
			var currentSealed []byte
			if err := tx.QueryRow(ctx, `SELECT sealed_config FROM pay_channels WHERE id = $1::uuid`, id).Scan(&currentSealed); err != nil {
				return errInternal("读取渠道配置失败")
			}
			plain, oerr := open(s.key, currentSealed, aadChannel(id, "config"))
			if oerr != nil {
				return oerr
			}
			var currentCfg ChannelConfig
			if err := json.Unmarshal(plain, &currentCfg); err != nil {
				return errInternal("解析渠道配置失败")
			}
			merged := *patch.Config
			if strings.TrimSpace(merged.AlipayAppID) == "" {
				merged.AlipayAppID = currentCfg.AlipayAppID
			}
			if strings.TrimSpace(merged.PrivateKeyPEM) == "" {
				merged.PrivateKeyPEM = currentCfg.PrivateKeyPEM
			}
			if strings.TrimSpace(merged.AlipayPublicKeyPEM) == "" {
				merged.AlipayPublicKeyPEM = currentCfg.AlipayPublicKeyPEM
			}
			if strings.TrimSpace(merged.QRCodePayload) == "" {
				merged.QRCodePayload = currentCfg.QRCodePayload
			}
			if merged.AmountQRCodes == nil {
				merged.AmountQRCodes = currentCfg.AmountQRCodes
			}
			if strings.TrimSpace(merged.Endpoint) == "" {
				merged.Endpoint = currentCfg.Endpoint
			}
			if merged.AppCertSN == "" {
				merged.AppCertSN = currentCfg.AppCertSN
			}
			if merged.AlipayRootCertSN == "" {
				merged.AlipayRootCertSN = currentCfg.AlipayRootCertSN
			}
			if merged.ExpectedAlipayCertSN == "" {
				merged.ExpectedAlipayCertSN = currentCfg.ExpectedAlipayCertSN
			}
			cfg, meta, perr := s.validateChannelConfig(current.Kind, merged)
			if perr != nil {
				return perr
			}
			cfgJSON, merr := json.Marshal(cfg)
			if merr != nil {
				return errInternal("编码渠道配置失败")
			}
			sealedBytes, serr := seal(s.key, cfgJSON, aadChannel(id, "config"))
			if serr != nil {
				return serr
			}
			sealedCipher = sealedBytes
			meta["label"] = next.Label
			// Preserve scheduler cadence state across config edits.
			for _, key := range []string{"scan_next_at", "scan_failures"} {
				if v, ok := current.ConfigMeta[key]; ok {
					meta[key] = v
				}
			}
			next.ConfigMeta = meta
		}

		metaJSON, _ := json.Marshal(next.ConfigMeta)
		now := s.now()
		var row2 pgx.Row
		if sealedCipher != nil {
			row2 = tx.QueryRow(ctx, `
				UPDATE pay_channels
				   SET label = $2, status = $3, config_meta = $4::jsonb, sealed_config = $5,
				       scan_interval_seconds = $6, cooldown_ms = $7, pay_window_seconds = $8,
				       revision = revision + 1, updated_at = $9
				 WHERE id = $1::uuid
				RETURNING `+channelColumns,
				id, next.Label, next.Status, string(metaJSON), sealedCipher,
				next.ScanIntervalSeconds, next.CooldownMs, next.PayWindowSeconds, now)
		} else {
			row2 = tx.QueryRow(ctx, `
				UPDATE pay_channels
				   SET label = $2, status = $3, config_meta = $4::jsonb,
				       scan_interval_seconds = $5, cooldown_ms = $6, pay_window_seconds = $7,
				       revision = revision + 1, updated_at = $8
				 WHERE id = $1::uuid
				RETURNING `+channelColumns,
				id, next.Label, next.Status, string(metaJSON), next.ScanIntervalSeconds, next.CooldownMs, next.PayWindowSeconds, now)
		}
		ch, err := scanChannel(row2)
		if err != nil {
			return errInternal("更新渠道失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.channel.updated", "更新交易渠道", "pay_channel", id, audit.SeverityInfo, map[string]any{
			"channelId": id, "label": ch.Label, "status": ch.Status, "revision": ch.Revision,
			"configChanged": patch.Config != nil,
		}); err != nil {
			return err
		}
		updated = ch
		return nil
	})
	if txErr != nil {
		if isUniqueViolation(txErr) {
			s.recordFailureAudit(ctx, actor, "pay.channel.updated", "更新渠道失败", "pay_channel", id, map[string]any{"reason": "duplicate_label"})
			return Channel{}, errConflict(CodeConflict, "同归属下已有同名渠道")
		}
		var pe *Error
		if errors.As(txErr, &pe) && (pe.Code == CodeInvalid || pe.Code == CodeChannelKindUnimplemented) {
			s.recordFailureAudit(ctx, actor, "pay.channel.updated", "更新渠道失败", "pay_channel", id, map[string]any{"reason": pe.Code})
		}
		return Channel{}, txErr
	}
	return updated, nil
}

// DeleteChannel soft-disables a channel (orders/entries keep their FK rows)
// and audits the change.
func (s *Store) DeleteChannel(ctx context.Context, id string, actor Actor) error {
	if !isUUID(id) {
		return errNotFound("渠道")
	}
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `SELECT status FROM pay_channels WHERE id = $1::uuid FOR UPDATE`, id).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("渠道")
		}
		if err != nil {
			return errInternal("读取渠道失败")
		}
		if status != ChannelStatusDisabled {
			if _, err := tx.Exec(ctx, `UPDATE pay_channels SET status = 'disabled', revision = revision + 1, updated_at = $2 WHERE id = $1::uuid`, id, s.now()); err != nil {
				return errInternal("停用渠道失败")
			}
		}
		return s.auditTx(ctx, tx, actor, "pay.channel.deleted", "删除（停用）交易渠道", "pay_channel", id, audit.SeverityInfo, map[string]any{
			"channelId": id, "previousStatus": status,
		})
	})
}

// CheckChannel runs a bounded connectivity query against the channel provider
// and records a pay.channel.checked audit fact.
func (s *Store) CheckChannel(ctx context.Context, id string, actor Actor) (ChannelCheckResult, error) {
	if !isUUID(id) {
		return ChannelCheckResult{}, errNotFound("渠道")
	}
	ch, err := s.GetChannel(ctx, id)
	if err != nil {
		return ChannelCheckResult{}, err
	}
	if ch.Kind != ChannelKindStaticQRAlipay {
		return ChannelCheckResult{}, errNotImplemented("企业支付宝渠道暂未实现")
	}
	cfg, err := s.channelConfig(ctx, id)
	if err != nil {
		return ChannelCheckResult{}, err
	}
	provider, err := s.ledgerProvider(cfg)
	if err != nil {
		return ChannelCheckResult{}, errInternal("初始化渠道适配器失败")
	}
	now := s.now()
	result := ChannelCheckResult{}
	started := time.Now()
	page, qerr := provider.QueryPage(ctx, LedgerQueryRequest{
		StartTime: formatCST(now.Add(-5 * time.Minute)),
		EndTime:   formatCST(now),
		PageNo:    1,
		PageSize:  1,
	})
	result.LatencyMs = time.Since(started).Milliseconds()
	if qerr != nil {
		result.OK = false
		result.ErrorKind = providerErrorKind(qerr)
		result.Error = truncateRunes(providerErrorSummary(qerr), 200)
		if aerr := s.recordAuditOnly(ctx, actor, "pay.channel.checked", "测试渠道连通性失败", "pay_channel", id, audit.SeverityWarning, map[string]any{
			"channelId": id, "ok": false, "errorKind": result.ErrorKind, "latencyMs": result.LatencyMs,
		}); aerr != nil {
			return result, aerr
		}
		return result, nil
	}
	result.OK = true
	result.SampleRows = len(page.Entries)
	result.TraceID = page.TraceID
	if aerr := s.recordAuditOnly(ctx, actor, "pay.channel.checked", "测试渠道连通性成功", "pay_channel", id, audit.SeverityInfo, map[string]any{
		"channelId": id, "ok": true, "latencyMs": result.LatencyMs, "sampleRows": result.SampleRows, "traceId": page.TraceID,
	}); aerr != nil {
		return result, aerr
	}
	return result, nil
}

func (s *Store) recordAuditOnly(ctx context.Context, actor Actor, eventType, summary, targetKind, targetID, severity string, meta map[string]any) error {
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		return s.auditTx(ctx, tx, actor, eventType, summary, targetKind, targetID, severity, meta)
	})
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

func channelScanNextAt(meta map[string]any) (time.Time, bool) {
	if meta == nil {
		return time.Time{}, false
	}
	v, ok := meta["scan_next_at"].(string)
	if !ok || v == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func channelScanFailures(meta map[string]any) int {
	if meta == nil {
		return 0
	}
	switch v := meta["scan_failures"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	default:
		return 0
	}
}
