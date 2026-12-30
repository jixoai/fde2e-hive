package pay

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
)

// App statuses.
const (
	AppStatusActive   = "active"
	AppStatusPaused   = "paused"
	AppStatusDisabled = "disabled"
)

// Assignment roles.
const (
	RoleRead    = "read"
	RoleOperate = "operate"
	RoleManage  = "manage"
)

// webhookKeyGrace is how long a retired signing key stays usable.
const webhookKeyGrace = 24 * time.Hour

// App is the non-sensitive projection of a pay_apps row.
type App struct {
	ID                    string         `json:"id"`
	AppID                 string         `json:"appid"`
	Name                  string         `json:"name"`
	OwnerAccountID        string         `json:"ownerAccountId"`
	Status                string         `json:"status"`
	APISecretPrefix       string         `json:"apiSecretPrefix"`
	APISecretFingerprint  string         `json:"apiSecretFingerprint"`
	WebhookKeyFingerprint string         `json:"webhookKeyFingerprint"`
	NotificationOrigin    *string        `json:"notificationOrigin,omitempty"`
	ReturnOrigin          *string        `json:"returnOrigin,omitempty"`
	EpayPid               *string        `json:"epayPid,omitempty"`
	Brand                 map[string]any `json:"brand"`
	Revision              int            `json:"revision"`
	CreatedAt             time.Time      `json:"createdAt"`
	UpdatedAt             time.Time      `json:"updatedAt"`
}

// AppCreated is returned by CreateApp; the plaintext secrets appear only here
// (and again via ViewAppSecret under pay:secrets).
type AppCreated struct {
	App           App    `json:"app"`
	APISecret     string `json:"apiSecret"`
	WebhookKeyID  string `json:"webhookKeyId"`
	WebhookSecret string `json:"webhookSecret"`
}

// AppCreateInput describes a new app.
type AppCreateInput struct {
	Name               string
	OwnerAccountID     string
	NotificationOrigin *string
	ReturnOrigin       *string
	Brand              map[string]any
}

// AppPatch updates an existing app; nil fields keep their value.
type AppPatch struct {
	Name               *string
	Status             *string
	NotificationOrigin *string // empty string clears
	ReturnOrigin       *string // empty string clears
	Brand              *map[string]any
	EpayPid            *string // empty string clears
}

// WebhookSigningKey is the non-sensitive projection of one signing key row.
type WebhookSigningKey struct {
	KeyID       string     `json:"keyId"`
	Version     int        `json:"version"`
	Fingerprint string     `json:"fingerprint"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"createdAt"`
	RetiredAt   *time.Time `json:"retiredAt,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
}

// Assignment is an app → account role grant.
type Assignment struct {
	AppID     string    `json:"appId"`
	AccountID string    `json:"accountId"`
	Role      string    `json:"role"`
	GrantedBy *string   `json:"grantedBy,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// AppChannel is one binding between an app and a channel.
type AppChannel struct {
	AppID     string    `json:"appId"`
	ChannelID string    `json:"channelId"`
	Mode      string    `json:"mode"`
	Weight    int       `json:"weight"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
}

const appColumns = `id::text, appid, name, owner_account_id::text, status,
	api_secret_prefix, api_secret_fingerprint, webhook_key_fingerprint,
	notification_origin, return_origin, epay_pid, brand::text, revision, created_at, updated_at`

func scanApp(row pgx.Row) (App, error) {
	var a App
	var notifOrigin, returnOrigin, epayPid pgtype.Text
	var brandRaw string
	if err := row.Scan(&a.ID, &a.AppID, &a.Name, &a.OwnerAccountID, &a.Status,
		&a.APISecretPrefix, &a.APISecretFingerprint, &a.WebhookKeyFingerprint,
		&notifOrigin, &returnOrigin, &epayPid, &brandRaw, &a.Revision, &a.CreatedAt, &a.UpdatedAt); err != nil {
		return App{}, err
	}
	a.NotificationOrigin = textPtr(notifOrigin)
	a.ReturnOrigin = textPtr(returnOrigin)
	a.EpayPid = textPtr(epayPid)
	a.Brand = map[string]any{}
	if brandRaw != "" {
		_ = json.Unmarshal([]byte(brandRaw), &a.Brand)
	}
	return a, nil
}

// validateOrigin enforces the SSRF origin policy: https only, unless
// AllowLocalhostCallbacks (development) permits http/localhost.
func (s *Store) validateOrigin(raw string) (string, error) {
	v := strings.TrimRight(strings.TrimSpace(raw), "/")
	if v == "" {
		return "", nil
	}
	if !isValidOriginURL(v) {
		return "", newError(CodeWebhookTargetInvalid, 422, "回调域无效")
	}
	if s.AllowLocalhostCallbacks && isLocalhostOrigin(v) {
		return v, nil
	}
	if !strings.HasPrefix(v, "https://") {
		return "", newError(CodeWebhookTargetInvalid, 422, "回调域必须使用 https")
	}
	return v, nil
}

func validateAppName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 80 {
		return "", errInvalid("应用名称长度需为 1~80 字")
	}
	return name, nil
}

// CreateApp creates an app with fresh api_secret and webhook signing key.
func (s *Store) CreateApp(ctx context.Context, in AppCreateInput, actor Actor) (AppCreated, error) {
	name, err := validateAppName(in.Name)
	if err != nil {
		return AppCreated{}, err
	}
	if strings.TrimSpace(in.OwnerAccountID) == "" {
		return AppCreated{}, errInvalid("缺少归属账号")
	}
	var notificationOrigin, returnOrigin *string
	if in.NotificationOrigin != nil && strings.TrimSpace(*in.NotificationOrigin) != "" {
		v, verr := s.validateOrigin(*in.NotificationOrigin)
		if verr != nil {
			return AppCreated{}, verr
		}
		notificationOrigin = &v
	}
	if in.ReturnOrigin != nil && strings.TrimSpace(*in.ReturnOrigin) != "" {
		v, verr := s.validateOrigin(*in.ReturnOrigin)
		if verr != nil {
			return AppCreated{}, verr
		}
		returnOrigin = &v
	}
	brand := in.Brand
	if brand == nil {
		brand = map[string]any{}
	}
	brandJSON, merr := json.Marshal(brand)
	if merr != nil {
		return AppCreated{}, errInvalid("品牌配置无法编码")
	}

	appRowID, err := NewID()
	if err != nil {
		return AppCreated{}, errInternal("生成应用 ID 失败")
	}
	appid, err := generateAppID()
	if err != nil {
		return AppCreated{}, errInternal("生成 appid 失败")
	}
	apiSecret, apiMask, apiFP, err := generateAPISecret()
	if err != nil {
		return AppCreated{}, errInternal("生成 API 密钥失败")
	}
	sealedAPISecret, err := seal(s.key, []byte(apiSecret), aadApp(appRowID, "api-secret"))
	if err != nil {
		return AppCreated{}, err
	}

	keyID, err := NewID()
	if err != nil {
		return AppCreated{}, errInternal("生成签名密钥 ID 失败")
	}
	keyRaw, keyDisplay, keyFP, err := generateWebhookSecret()
	if err != nil {
		return AppCreated{}, errInternal("生成通知签名密钥失败")
	}
	sealedKey, err := seal(s.key, keyRaw, aadSigningKey(keyID))
	if err != nil {
		return AppCreated{}, err
	}

	now := s.now()
	var created AppCreated
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `
			INSERT INTO pay_apps (
				id, appid, name, owner_account_id, status,
				sealed_api_secret, api_secret_fingerprint, api_secret_prefix,
				webhook_key_fingerprint, notification_origin, return_origin, brand,
				revision, created_at, updated_at
			) VALUES ($1::uuid, $2, $3, $4::uuid, 'active', $5, $6, $7, $8, $9, $10, $11::jsonb, 0, $12, $12)
			RETURNING `+appColumns,
			appRowID, appid, name, in.OwnerAccountID, sealedAPISecret, apiFP, apiMask,
			keyFP, notificationOrigin, returnOrigin, string(brandJSON), now)
		app, err := scanApp(row)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO pay_webhook_signing_keys (
				id, app_id, key_id, version, sealed_secret, fingerprint, status, created_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, 1, $4, $5, 'active', $6)`,
			keyID, appRowID, keyID, sealedKey, keyFP, now); err != nil {
			return err
		}
		if err := s.auditTx(ctx, tx, actor, "pay.app.created", "创建交易应用", "pay_app", appRowID, audit.SeverityInfo, map[string]any{
			"appId": appRowID, "appid": appid, "name": app.Name, "ownerAccountId": app.OwnerAccountID,
		}); err != nil {
			return err
		}
		created = AppCreated{
			App:           app,
			APISecret:     apiSecret,
			WebhookKeyID:  keyID,
			WebhookSecret: keyDisplay,
		}
		return nil
	})
	if txErr != nil {
		if isUniqueViolation(txErr) {
			return AppCreated{}, errConflict(CodeConflict, "appid 或易支付商户号冲突")
		}
		return AppCreated{}, txErr
	}
	return created, nil
}

// GetApp reads one app by row id.
func (s *Store) GetApp(ctx context.Context, id string) (App, error) {
	if !isUUID(id) {
		return App{}, errNotFound("应用")
	}
	row := s.pool.QueryRow(ctx, `SELECT `+appColumns+` FROM pay_apps WHERE id = $1::uuid`, id)
	app, err := scanApp(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, errNotFound("应用")
	}
	if err != nil {
		return App{}, errInternal("读取应用失败")
	}
	return app, nil
}

// GetAppByAppID reads one app by its public appid.
func (s *Store) GetAppByAppID(ctx context.Context, appid string) (App, error) {
	appid = strings.TrimSpace(appid)
	if appid == "" {
		return App{}, errNotFound("应用")
	}
	row := s.pool.QueryRow(ctx, `SELECT `+appColumns+` FROM pay_apps WHERE appid = $1`, appid)
	app, err := scanApp(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, errNotFound("应用")
	}
	if err != nil {
		return App{}, errInternal("读取应用失败")
	}
	return app, nil
}

// ListApps lists apps, optionally scoped to one owner.
func (s *Store) ListApps(ctx context.Context, ownerAccountID *string) ([]App, error) {
	var rows pgx.Rows
	var err error
	if ownerAccountID != nil && strings.TrimSpace(*ownerAccountID) != "" {
		rows, err = s.pool.Query(ctx, `SELECT `+appColumns+` FROM pay_apps WHERE owner_account_id = $1::uuid ORDER BY created_at DESC, id DESC`, *ownerAccountID)
	} else {
		rows, err = s.pool.Query(ctx, `SELECT `+appColumns+` FROM pay_apps ORDER BY created_at DESC, id DESC`)
	}
	if err != nil {
		return nil, errInternal("读取应用列表失败")
	}
	defer rows.Close()
	out := make([]App, 0)
	for rows.Next() {
		app, err := scanApp(rows)
		if err != nil {
			return nil, errInternal("读取应用列表失败")
		}
		out = append(out, app)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取应用列表失败")
	}
	return out, nil
}

// UpdateApp applies a patch and audits the change.
func (s *Store) UpdateApp(ctx context.Context, id string, patch AppPatch, actor Actor) (App, error) {
	if !isUUID(id) {
		return App{}, errNotFound("应用")
	}
	var updated App
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `SELECT `+appColumns+` FROM pay_apps WHERE id = $1::uuid FOR UPDATE`, id)
		current, err := scanApp(row)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("应用")
		}
		if err != nil {
			return errInternal("读取应用失败")
		}
		next := current
		if patch.Name != nil {
			name, err := validateAppName(*patch.Name)
			if err != nil {
				return err
			}
			next.Name = name
		}
		if patch.Status != nil {
			switch *patch.Status {
			case AppStatusActive, AppStatusPaused, AppStatusDisabled:
				next.Status = *patch.Status
			default:
				return errInvalid("应用状态无效")
			}
		}
		if patch.NotificationOrigin != nil {
			if strings.TrimSpace(*patch.NotificationOrigin) == "" {
				next.NotificationOrigin = nil
			} else {
				o, err := s.validateOrigin(*patch.NotificationOrigin)
				if err != nil {
					return err
				}
				next.NotificationOrigin = &o
			}
		}
		if patch.ReturnOrigin != nil {
			if strings.TrimSpace(*patch.ReturnOrigin) == "" {
				next.ReturnOrigin = nil
			} else {
				o, err := s.validateOrigin(*patch.ReturnOrigin)
				if err != nil {
					return err
				}
				next.ReturnOrigin = &o
			}
		}
		if patch.Brand != nil {
			next.Brand = *patch.Brand
		}
		if patch.EpayPid != nil {
			if strings.TrimSpace(*patch.EpayPid) == "" {
				next.EpayPid = nil
			} else {
				v := strings.TrimSpace(*patch.EpayPid)
				next.EpayPid = &v
			}
		}
		brandJSON, _ := json.Marshal(next.Brand)
		now := s.now()
		row = tx.QueryRow(ctx, `
			UPDATE pay_apps
			   SET name = $2, status = $3, notification_origin = $4, return_origin = $5,
			       epay_pid = $6, brand = $7::jsonb, revision = revision + 1, updated_at = $8
			 WHERE id = $1::uuid
			RETURNING `+appColumns,
			id, next.Name, next.Status, next.NotificationOrigin, next.ReturnOrigin,
			next.EpayPid, string(brandJSON), now)
		app, err := scanApp(row)
		if err != nil {
			return errInternal("更新应用失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.app.updated", "更新交易应用", "pay_app", id, audit.SeverityInfo, map[string]any{
			"appId": id, "appid": app.AppID, "name": app.Name, "status": app.Status, "revision": app.Revision,
		}); err != nil {
			return err
		}
		updated = app
		return nil
	})
	if txErr != nil {
		if isUniqueViolation(txErr) {
			return App{}, errConflict(CodeConflict, "易支付商户号冲突")
		}
		var pe *Error
		if errors.As(txErr, &pe) && pe.Code == CodeWebhookTargetInvalid {
			s.recordFailureAudit(ctx, actor, "pay.app.updated", "更新应用失败", "pay_app", id, map[string]any{"reason": pe.Code})
		}
		return App{}, txErr
	}
	return updated, nil
}

// DeleteApp soft-disables an app and audits the change.
func (s *Store) DeleteApp(ctx context.Context, id string, actor Actor) error {
	if !isUUID(id) {
		return errNotFound("应用")
	}
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `SELECT status FROM pay_apps WHERE id = $1::uuid FOR UPDATE`, id).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("应用")
		}
		if err != nil {
			return errInternal("读取应用失败")
		}
		if status != AppStatusDisabled {
			if _, err := tx.Exec(ctx, `UPDATE pay_apps SET status = 'disabled', revision = revision + 1, updated_at = $2 WHERE id = $1::uuid`, id, s.now()); err != nil {
				return errInternal("停用应用失败")
			}
		}
		return s.auditTx(ctx, tx, actor, "pay.app.deleted", "删除（停用）交易应用", "pay_app", id, audit.SeverityInfo, map[string]any{
			"appId": id, "previousStatus": status,
		})
	})
}

// RotateAPISecret replaces the app api_secret; the old value is invalid immediately.
func (s *Store) RotateAPISecret(ctx context.Context, id string, actor Actor) (string, string, error) {
	if !isUUID(id) {
		return "", "", errNotFound("应用")
	}
	secret, mask, fp, err := generateAPISecret()
	if err != nil {
		return "", "", errInternal("生成 API 密钥失败")
	}
	sealed, err := seal(s.key, []byte(secret), aadApp(id, "api-secret"))
	if err != nil {
		return "", "", err
	}
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		res, err := tx.Exec(ctx, `
			UPDATE pay_apps
			   SET sealed_api_secret = $2, api_secret_fingerprint = $3, api_secret_prefix = $4,
			       revision = revision + 1, updated_at = $5
			 WHERE id = $1::uuid`, id, sealed, fp, mask, s.now())
		if err != nil {
			return errInternal("轮换 API 密钥失败")
		}
		if res.RowsAffected() == 0 {
			return errNotFound("应用")
		}
		return s.auditTx(ctx, tx, actor, "pay.app.secret.rotated", "轮换应用 API 密钥", "pay_app", id, audit.SeverityInfo, map[string]any{
			"appId": id, "secretKind": "api", "fingerprint": fp,
		})
	})
	if txErr != nil {
		return "", "", txErr
	}
	return secret, mask, nil
}

// RotateWebhookKey retires the active signing key (24h grace) and creates a
// new active key version.
func (s *Store) RotateWebhookKey(ctx context.Context, id string, actor Actor) (WebhookSigningKey, string, error) {
	if !isUUID(id) {
		return WebhookSigningKey{}, "", errNotFound("应用")
	}
	keyID, err := NewID()
	if err != nil {
		return WebhookSigningKey{}, "", errInternal("生成签名密钥 ID 失败")
	}
	raw, display, fp, err := generateWebhookSecret()
	if err != nil {
		return WebhookSigningKey{}, "", errInternal("生成通知签名密钥失败")
	}
	sealed, err := seal(s.key, raw, aadSigningKey(keyID))
	if err != nil {
		return WebhookSigningKey{}, "", err
	}
	now := s.now()
	var out WebhookSigningKey
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pay_apps WHERE id = $1::uuid)`, id).Scan(&exists); err != nil {
			return errInternal("读取应用失败")
		}
		if !exists {
			return errNotFound("应用")
		}
		// Retire the current active key first so the partial unique index allows the new one.
		if _, err := tx.Exec(ctx, `
			UPDATE pay_webhook_signing_keys
			   SET status = 'retired', retired_at = $2, expires_at = $3
			 WHERE app_id = $1::uuid AND status = 'active'`, id, now, now.Add(webhookKeyGrace)); err != nil {
			return errInternal("退役旧签名密钥失败")
		}
		var version int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM pay_webhook_signing_keys WHERE app_id = $1::uuid`, id).Scan(&version); err != nil {
			return errInternal("读取签名密钥版本失败")
		}
		var version2 int
		var createdAt time.Time
		if err := tx.QueryRow(ctx, `
			INSERT INTO pay_webhook_signing_keys (id, app_id, key_id, version, sealed_secret, fingerprint, status, created_at)
			VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, 'active', $7)
			RETURNING version, created_at`,
			keyID, id, keyID, version, sealed, fp, now).Scan(&version2, &createdAt); err != nil {
			return errInternal("创建签名密钥失败")
		}
		if _, err := tx.Exec(ctx, `UPDATE pay_apps SET webhook_key_fingerprint = $2, revision = revision + 1, updated_at = $3 WHERE id = $1::uuid`, id, fp, now); err != nil {
			return errInternal("更新应用签名密钥指纹失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.app.secret.rotated", "轮换应用通知签名密钥", "pay_app", id, audit.SeverityInfo, map[string]any{
			"appId": id, "secretKind": "webhook", "keyId": keyID, "version": version2, "fingerprint": fp,
		}); err != nil {
			return err
		}
		out = WebhookSigningKey{
			KeyID: keyID, Version: version2, Fingerprint: fp, Status: "active", CreatedAt: createdAt,
		}
		return nil
	})
	if txErr != nil {
		return WebhookSigningKey{}, "", txErr
	}
	return out, display, nil
}

// ViewAppSecret returns an app's plaintext secret for one kind ("api" or
// "webhook"). The caller passes allowSecrets (the pay:secrets capability gate);
// without it the call is refused and a failure audit is written. The audit
// never contains the value.
func (s *Store) ViewAppSecret(ctx context.Context, id, kind string, actor Actor, allowSecrets bool) (string, string, error) {
	if !allowSecrets {
		s.recordFailureAudit(ctx, actor, "pay.app.secret.viewed", "查看应用密钥被拒绝", "pay_app", id, map[string]any{
			"appId": id, "secretKind": kind, "reason": CodeSecretForbidden,
		})
		return "", "", newError(CodeSecretForbidden, 403, "无权查看密钥")
	}
	if !isUUID(id) {
		return "", "", errNotFound("应用")
	}
	switch kind {
	case "api":
		var sealed []byte
		err := s.pool.QueryRow(ctx, `SELECT sealed_api_secret FROM pay_apps WHERE id = $1::uuid`, id).Scan(&sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", errNotFound("应用")
		}
		if err != nil {
			return "", "", errInternal("读取应用密钥失败")
		}
		plain, err := open(s.key, sealed, aadApp(id, "api-secret"))
		if err != nil {
			return "", "", err
		}
		app, err := s.GetApp(ctx, id)
		if err != nil {
			return "", "", err
		}
		if err := s.recordAuditOnly(ctx, actor, "pay.app.secret.viewed", "查看应用 API 密钥明文", "pay_app", id, audit.SeverityWarning, map[string]any{
			"appId": id, "secretKind": "api", "fingerprint": app.APISecretFingerprint,
		}); err != nil {
			return "", "", err
		}
		return string(plain), "api", nil
	case "webhook":
		var keyID string
		var sealed []byte
		err := s.pool.QueryRow(ctx, `
			SELECT key_id::text, sealed_secret
			  FROM pay_webhook_signing_keys
			 WHERE app_id = $1::uuid AND status = 'active'`, id).Scan(&keyID, &sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", errNotFound("签名密钥")
		}
		if err != nil {
			return "", "", errInternal("读取签名密钥失败")
		}
		raw, err := open(s.key, sealed, aadSigningKey(keyID))
		if err != nil {
			return "", "", err
		}
		if err := s.recordAuditOnly(ctx, actor, "pay.app.secret.viewed", "查看应用通知签名密钥明文", "pay_app", id, audit.SeverityWarning, map[string]any{
			"appId": id, "secretKind": "webhook", "keyId": keyID,
		}); err != nil {
			return "", "", err
		}
		return encodeWebhookDisplay(raw), keyID, nil
	default:
		return "", "", errInvalid("密钥类型无效")
	}
}

// encodeWebhookDisplay returns "pp_wh_" + base64url(raw).
func encodeWebhookDisplay(raw []byte) string {
	return webhookSecretPrefix + base64RawURL(raw)
}

// ListWebhookSigningKeys lists the signing key versions of an app.
func (s *Store) ListWebhookSigningKeys(ctx context.Context, appID string) ([]WebhookSigningKey, error) {
	if !isUUID(appID) {
		return nil, errNotFound("应用")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT key_id::text, version, fingerprint, status, created_at, retired_at, expires_at
		  FROM pay_webhook_signing_keys
		 WHERE app_id = $1::uuid
		 ORDER BY version DESC`, appID)
	if err != nil {
		return nil, errInternal("读取签名密钥列表失败")
	}
	defer rows.Close()
	out := make([]WebhookSigningKey, 0)
	for rows.Next() {
		var k WebhookSigningKey
		var retiredAt, expiresAt pgtype.Timestamptz
		if err := rows.Scan(&k.KeyID, &k.Version, &k.Fingerprint, &k.Status, &k.CreatedAt, &retiredAt, &expiresAt); err != nil {
			return nil, errInternal("读取签名密钥列表失败")
		}
		k.RetiredAt = tsPtr(retiredAt)
		k.ExpiresAt = tsPtr(expiresAt)
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取签名密钥列表失败")
	}
	return out, nil
}

// signingKeySecret decrypts one signing key by key_id (used by the delivery
// worker; grace-period keys still verify in-flight retries).
func (s *Store) signingKeySecret(ctx context.Context, keyID string) ([]byte, error) {
	var sealed []byte
	err := s.pool.QueryRow(ctx, `SELECT sealed_secret FROM pay_webhook_signing_keys WHERE key_id = $1::uuid`, keyID).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound("签名密钥")
	}
	if err != nil {
		return nil, errInternal("读取签名密钥失败")
	}
	return open(s.key, sealed, aadSigningKey(keyID))
}

// ---------------------------------------------------------------------------
// app ↔ channel bindings
// ---------------------------------------------------------------------------

// BindChannel binds a channel to an app. Cross-owner bindings are refused with
// 422 unless isAdmin is true, and a failure audit is recorded.
func (s *Store) BindChannel(ctx context.Context, appID, channelID, mode string, weight int, enabled bool, actor Actor, isAdmin bool) (AppChannel, error) {
	if !isUUID(appID) {
		return AppChannel{}, errNotFound("应用")
	}
	if !isUUID(channelID) {
		return AppChannel{}, errNotFound("渠道")
	}
	if mode == "" {
		mode = "fixed"
	}
	if mode != "fixed" && mode != "random" && mode != "weighted" {
		return AppChannel{}, errInvalid("分配模式无效")
	}
	if weight < 0 || weight > 1000 {
		return AppChannel{}, errInvalid("权重需在 0~1000 内")
	}
	var bound AppChannel
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var appOwner string
		if err := tx.QueryRow(ctx, `SELECT owner_account_id::text FROM pay_apps WHERE id = $1::uuid`, appID).Scan(&appOwner); errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("应用")
		} else if err != nil {
			return errInternal("读取应用失败")
		}
		var channelOwner string
		if err := tx.QueryRow(ctx, `SELECT owner_account_id::text FROM pay_channels WHERE id = $1::uuid`, channelID).Scan(&channelOwner); errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("渠道")
		} else if err != nil {
			return errInternal("读取渠道失败")
		}
		if appOwner != channelOwner && !isAdmin {
			return newError(CodeForbidden, 422, "不能绑定他人渠道")
		}
		row := tx.QueryRow(ctx, `
			INSERT INTO pay_app_channels (app_id, channel_id, mode, weight, enabled, created_at)
			VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6)
			ON CONFLICT (app_id, channel_id) DO UPDATE
			   SET mode = EXCLUDED.mode, weight = EXCLUDED.weight, enabled = EXCLUDED.enabled
			RETURNING app_id::text, channel_id::text, mode, weight, enabled, created_at`,
			appID, channelID, mode, weight, enabled, s.now())
		var b AppChannel
		if err := row.Scan(&b.AppID, &b.ChannelID, &b.Mode, &b.Weight, &b.Enabled, &b.CreatedAt); err != nil {
			return errInternal("绑定渠道失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.app.updated", "绑定应用渠道", "pay_app", appID, audit.SeverityInfo, map[string]any{
			"appId": appID, "channelId": channelID, "mode": b.Mode, "weight": b.Weight, "enabled": b.Enabled,
		}); err != nil {
			return err
		}
		bound = b
		return nil
	})
	if txErr != nil {
		var pe *Error
		if errors.As(txErr, &pe) && pe.Code == CodeForbidden {
			s.recordFailureAudit(ctx, actor, "pay.app.updated", "绑定应用渠道失败", "pay_app", appID, map[string]any{
				"appId": appID, "channelId": channelID, "reason": "cross_owner",
			})
		}
		return AppChannel{}, txErr
	}
	return bound, nil
}

// UnbindChannel removes an app↔channel binding.
func (s *Store) UnbindChannel(ctx context.Context, appID, channelID string, actor Actor) error {
	if !isUUID(appID) || !isUUID(channelID) {
		return errNotFound("绑定")
	}
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		res, err := tx.Exec(ctx, `DELETE FROM pay_app_channels WHERE app_id = $1::uuid AND channel_id = $2::uuid`, appID, channelID)
		if err != nil {
			return errInternal("解绑渠道失败")
		}
		if res.RowsAffected() == 0 {
			return errNotFound("绑定")
		}
		return s.auditTx(ctx, tx, actor, "pay.app.updated", "解绑应用渠道", "pay_app", appID, audit.SeverityInfo, map[string]any{
			"appId": appID, "channelId": channelID,
		})
	})
}

// ListAppChannels lists the bindings of an app.
func (s *Store) ListAppChannels(ctx context.Context, appID string) ([]AppChannel, error) {
	if !isUUID(appID) {
		return nil, errNotFound("应用")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT app_id::text, channel_id::text, mode, weight, enabled, created_at
		  FROM pay_app_channels
		 WHERE app_id = $1::uuid
		 ORDER BY created_at, channel_id`, appID)
	if err != nil {
		return nil, errInternal("读取应用渠道失败")
	}
	defer rows.Close()
	out := make([]AppChannel, 0)
	for rows.Next() {
		var b AppChannel
		if err := rows.Scan(&b.AppID, &b.ChannelID, &b.Mode, &b.Weight, &b.Enabled, &b.CreatedAt); err != nil {
			return nil, errInternal("读取应用渠道失败")
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取应用渠道失败")
	}
	return out, nil
}

// AppChannelBindingInput is one entry of a full binding replacement.
type AppChannelBindingInput struct {
	ChannelID string
	Mode      string
	Weight    int
	Enabled   bool
}

// ReplaceAppChannels atomically replaces an app's channel bindings. All
// validation (channel existence and ownership) runs inside the transaction
// before any row is removed, so a rejected request leaves the previous
// bindings untouched. Cross-owner validation failures record a failure audit
// (outside the rolled-back transaction) and return 422.
func (s *Store) ReplaceAppChannels(ctx context.Context, appID string, bindings []AppChannelBindingInput, actor Actor, isAdmin bool) ([]AppChannel, error) {
	if !isUUID(appID) {
		return nil, errNotFound("应用")
	}
	wanted := make(map[string]AppChannelBindingInput, len(bindings))
	for _, b := range bindings {
		if !isUUID(b.ChannelID) {
			return nil, errNotFound("渠道")
		}
		mode := b.Mode
		if mode == "" {
			mode = "fixed"
		}
		if mode != "fixed" && mode != "random" && mode != "weighted" {
			return nil, errInvalid("分配模式无效")
		}
		if b.Weight < 0 || b.Weight > 1000 {
			return nil, errInvalid("权重需在 0~1000 内")
		}
		if _, dup := wanted[b.ChannelID]; dup {
			return nil, errInvalid("渠道重复")
		}
		wanted[b.ChannelID] = AppChannelBindingInput{ChannelID: b.ChannelID, Mode: mode, Weight: b.Weight, Enabled: b.Enabled}
	}
	var forbiddenChannel string
	now := s.now()
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var appOwner string
		if err := tx.QueryRow(ctx, `SELECT owner_account_id::text FROM pay_apps WHERE id = $1::uuid FOR UPDATE`, appID).Scan(&appOwner); errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("应用")
		} else if err != nil {
			return errInternal("读取应用失败")
		}
		// Validate every requested channel before mutating anything.
		for _, b := range bindings {
			var channelOwner string
			if err := tx.QueryRow(ctx, `SELECT owner_account_id::text FROM pay_channels WHERE id = $1::uuid`, b.ChannelID).Scan(&channelOwner); errors.Is(err, pgx.ErrNoRows) {
				return errNotFound("渠道")
			} else if err != nil {
				return errInternal("读取渠道失败")
			}
			if appOwner != channelOwner && !isAdmin {
				forbiddenChannel = b.ChannelID
				return newError(CodeForbidden, 422, "不能绑定他人渠道")
			}
		}
		// Load existing bindings and remove those not in the wanted set.
		rows, err := tx.Query(ctx, `SELECT channel_id::text FROM pay_app_channels WHERE app_id = $1::uuid FOR UPDATE`, appID)
		if err != nil {
			return errInternal("读取应用渠道失败")
		}
		var existing []string
		for rows.Next() {
			var cid string
			if serr := rows.Scan(&cid); serr != nil {
				rows.Close()
				return errInternal("读取应用渠道失败")
			}
			existing = append(existing, cid)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return errInternal("读取应用渠道失败")
		}
		for _, cid := range existing {
			if _, keep := wanted[cid]; !keep {
				if _, err := tx.Exec(ctx, `DELETE FROM pay_app_channels WHERE app_id = $1::uuid AND channel_id = $2::uuid`, appID, cid); err != nil {
					return errInternal("解绑渠道失败")
				}
				if err := s.auditTx(ctx, tx, actor, "pay.app.updated", "解绑应用渠道", "pay_app", appID, audit.SeverityInfo, map[string]any{
					"appId": appID, "channelId": cid,
				}); err != nil {
					return err
				}
			}
		}
		for _, b := range bindings {
			mode := wanted[b.ChannelID].Mode
			weight := wanted[b.ChannelID].Weight
			enabled := wanted[b.ChannelID].Enabled
			_, err := tx.Exec(ctx, `
				INSERT INTO pay_app_channels (app_id, channel_id, mode, weight, enabled, created_at)
				VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6)
				ON CONFLICT (app_id, channel_id) DO UPDATE
				   SET mode = EXCLUDED.mode, weight = EXCLUDED.weight, enabled = EXCLUDED.enabled`,
				appID, b.ChannelID, mode, weight, enabled, now)
			if err != nil {
				return errInternal("绑定渠道失败")
			}
			if err := s.auditTx(ctx, tx, actor, "pay.app.updated", "绑定应用渠道", "pay_app", appID, audit.SeverityInfo, map[string]any{
				"appId": appID, "channelId": b.ChannelID, "mode": mode, "weight": weight, "enabled": enabled,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if txErr != nil {
		var pe *Error
		if errors.As(txErr, &pe) && pe.Code == CodeForbidden {
			s.recordFailureAudit(ctx, actor, "pay.app.updated", "绑定应用渠道失败", "pay_app", appID, map[string]any{
				"appId": appID, "channelId": forbiddenChannel, "reason": "cross_owner",
			})
		}
		return nil, txErr
	}
	return s.ListAppChannels(ctx, appID)
}

// AppAssignmentInput is one entry of a full assignment replacement.
type AppAssignmentInput struct {
	AccountID string
	Role      string
}

// ReplaceAppAssignments atomically replaces an app's account assignments. All
// validation runs before any delete/insert inside one transaction, so a
// rejected request leaves the previous assignments untouched.
func (s *Store) ReplaceAppAssignments(ctx context.Context, appID string, assignments []AppAssignmentInput, actor Actor) ([]Assignment, error) {
	if !isUUID(appID) {
		return nil, errNotFound("应用")
	}
	wanted := make(map[string]string, len(assignments))
	for _, a := range assignments {
		if !isUUID(a.AccountID) {
			return nil, errNotFound("账号")
		}
		switch a.Role {
		case RoleRead, RoleOperate, RoleManage:
		default:
			return nil, errInvalid("角色无效")
		}
		if _, dup := wanted[a.AccountID]; dup {
			return nil, errInvalid("账号重复")
		}
		wanted[a.AccountID] = a.Role
	}
	now := s.now()
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pay_apps WHERE id = $1::uuid)`, appID).Scan(&exists); err != nil {
			return errInternal("读取应用失败")
		}
		if !exists {
			return errNotFound("应用")
		}
		// Validate accounts exist before mutating.
		for _, a := range assignments {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE id = $1::uuid)`, a.AccountID).Scan(&ok); err != nil {
				return errInternal("读取账号失败")
			}
			if !ok {
				return errNotFound("账号")
			}
		}
		rows, err := tx.Query(ctx, `SELECT account_id::text FROM pay_app_assignments WHERE app_id = $1::uuid FOR UPDATE`, appID)
		if err != nil {
			return errInternal("读取应用分配失败")
		}
		var existing []string
		for rows.Next() {
			var aid string
			if serr := rows.Scan(&aid); serr != nil {
				rows.Close()
				return errInternal("读取应用分配失败")
			}
			existing = append(existing, aid)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return errInternal("读取应用分配失败")
		}
		for _, aid := range existing {
			if _, keep := wanted[aid]; !keep {
				var role string
				err := tx.QueryRow(ctx, `DELETE FROM pay_app_assignments WHERE app_id = $1::uuid AND account_id = $2::uuid RETURNING role`, appID, aid).Scan(&role)
				if errors.Is(err, pgx.ErrNoRows) {
					continue
				}
				if err != nil {
					return errInternal("撤销应用角色失败")
				}
				if err := s.auditTx(ctx, tx, actor, "pay.app.assignment.revoked", "撤销应用角色", "pay_app", appID, audit.SeverityInfo, map[string]any{
					"appId": appID, "accountId": aid, "role": role,
				}); err != nil {
					return err
				}
			}
		}
		for _, a := range assignments {
			role := wanted[a.AccountID]
			_, err := tx.Exec(ctx, `
				INSERT INTO pay_app_assignments (app_id, account_id, role, granted_by, created_at)
				VALUES ($1::uuid, $2::uuid, $3, $4, $5)
				ON CONFLICT (app_id, account_id) DO UPDATE SET role = EXCLUDED.role, granted_by = EXCLUDED.granted_by`,
				appID, a.AccountID, role, actor.AccountID, now)
			if err != nil {
				return errInternal("分配应用失败")
			}
			if err := s.auditTx(ctx, tx, actor, "pay.app.assignment.granted", "授予应用角色", "pay_app", appID, audit.SeverityInfo, map[string]any{
				"appId": appID, "accountId": a.AccountID, "role": role,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	return s.ListAssignments(ctx, appID)
}

// ---------------------------------------------------------------------------
// app ↔ account assignments
// ---------------------------------------------------------------------------

// SetAssignment grants or changes an account's role on an app.
func (s *Store) SetAssignment(ctx context.Context, appID, accountID, role string, actor Actor) (Assignment, error) {
	if !isUUID(appID) {
		return Assignment{}, errNotFound("应用")
	}
	if !isUUID(accountID) {
		return Assignment{}, errNotFound("账号")
	}
	switch role {
	case RoleRead, RoleOperate, RoleManage:
	default:
		return Assignment{}, errInvalid("角色无效")
	}
	var out Assignment
	txErr := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pay_apps WHERE id = $1::uuid)`, appID).Scan(&exists); err != nil {
			return errInternal("读取应用失败")
		}
		if !exists {
			return errNotFound("应用")
		}
		row := tx.QueryRow(ctx, `
			INSERT INTO pay_app_assignments (app_id, account_id, role, granted_by, created_at)
			VALUES ($1::uuid, $2::uuid, $3, $4, $5)
			ON CONFLICT (app_id, account_id) DO UPDATE SET role = EXCLUDED.role, granted_by = EXCLUDED.granted_by
			RETURNING app_id::text, account_id::text, role, granted_by::text, created_at`,
			appID, accountID, role, actor.AccountID, s.now())
		var a Assignment
		if err := row.Scan(&a.AppID, &a.AccountID, &a.Role, &a.GrantedBy, &a.CreatedAt); err != nil {
			return errInternal("分配应用失败")
		}
		if err := s.auditTx(ctx, tx, actor, "pay.app.assignment.granted", "授予应用角色", "pay_app", appID, audit.SeverityInfo, map[string]any{
			"appId": appID, "accountId": accountID, "role": role,
		}); err != nil {
			return err
		}
		out = a
		return nil
	})
	if txErr != nil {
		return Assignment{}, txErr
	}
	return out, nil
}

// RemoveAssignment revokes an account's role on an app.
func (s *Store) RemoveAssignment(ctx context.Context, appID, accountID string, actor Actor) error {
	if !isUUID(appID) || !isUUID(accountID) {
		return errNotFound("分配")
	}
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var role string
		err := tx.QueryRow(ctx, `DELETE FROM pay_app_assignments WHERE app_id = $1::uuid AND account_id = $2::uuid RETURNING role`, appID, accountID).Scan(&role)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound("分配")
		}
		if err != nil {
			return errInternal("撤销应用角色失败")
		}
		return s.auditTx(ctx, tx, actor, "pay.app.assignment.revoked", "撤销应用角色", "pay_app", appID, audit.SeverityInfo, map[string]any{
			"appId": appID, "accountId": accountID, "role": role,
		})
	})
}

// ListAssignments lists the account assignments of an app.
func (s *Store) ListAssignments(ctx context.Context, appID string) ([]Assignment, error) {
	if !isUUID(appID) {
		return nil, errNotFound("应用")
	}
	rows, err := s.pool.Query(ctx, `
		SELECT app_id::text, account_id::text, role, granted_by::text, created_at
		  FROM pay_app_assignments
		 WHERE app_id = $1::uuid
		 ORDER BY created_at, account_id`, appID)
	if err != nil {
		return nil, errInternal("读取应用分配失败")
	}
	defer rows.Close()
	out := make([]Assignment, 0)
	for rows.Next() {
		var a Assignment
		if err := rows.Scan(&a.AppID, &a.AccountID, &a.Role, &a.GrantedBy, &a.CreatedAt); err != nil {
			return nil, errInternal("读取应用分配失败")
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("读取应用分配失败")
	}
	return out, nil
}

// AppRole resolves an account's effective role on an app: the owner is
// treated as manage; assigned accounts get their recorded role.
func (s *Store) AppRole(ctx context.Context, appID, accountID string) (string, bool, error) {
	if !isUUID(appID) || !isUUID(accountID) {
		return "", false, nil
	}
	var owner string
	err := s.pool.QueryRow(ctx, `SELECT owner_account_id::text FROM pay_apps WHERE id = $1::uuid`, appID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, errInternal("读取应用失败")
	}
	if owner == accountID {
		return RoleManage, true, nil
	}
	var role string
	err = s.pool.QueryRow(ctx, `SELECT role FROM pay_app_assignments WHERE app_id = $1::uuid AND account_id = $2::uuid`, appID, accountID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, errInternal("读取应用分配失败")
	}
	return role, true, nil
}

// SetEpayConfig stores the app's epay merchant id and sealed epay config.
// The config is sealed under pay-app/<id>/epay-config (nil config clears it).
func (s *Store) SetEpayConfig(ctx context.Context, id, pid string, cfg map[string]string, actor Actor) error {
	if !isUUID(id) {
		return errNotFound("应用")
	}
	pid = strings.TrimSpace(pid)
	var sealed []byte
	if cfg != nil {
		raw, err := json.Marshal(cfg)
		if err != nil {
			return errInvalid("易支付配置无效")
		}
		sealed, err = seal(s.key, raw, aadApp(id, "epay-config"))
		if err != nil {
			return err
		}
	}
	return s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var epayPid any
		if pid != "" {
			epayPid = pid
		}
		res, err := tx.Exec(ctx, `
			UPDATE pay_apps
			   SET epay_pid = $2, sealed_epay_config = $3, revision = revision + 1, updated_at = $4
			 WHERE id = $1::uuid`, id, epayPid, sealed, s.now())
		if err != nil {
			if isUniqueViolation(err) {
				return errConflict(CodeConflict, "易支付商户号冲突")
			}
			return errInternal("更新易支付配置失败")
		}
		if res.RowsAffected() == 0 {
			return errNotFound("应用")
		}
		return s.auditTx(ctx, tx, actor, "pay.app.updated", "更新易支付配置", "pay_app", id, audit.SeverityInfo, map[string]any{
			"appId": id, "epayPid": pid, "configPresent": cfg != nil,
		})
	})
}

// ViewEpayConfig returns the decrypted epay config under pay:secrets.
func (s *Store) ViewEpayConfig(ctx context.Context, id string, actor Actor, allowSecrets bool) (map[string]string, error) {
	if !allowSecrets {
		s.recordFailureAudit(ctx, actor, "pay.app.secret.viewed", "查看易支付配置被拒绝", "pay_app", id, map[string]any{
			"appId": id, "secretKind": "epay", "reason": CodeSecretForbidden,
		})
		return nil, newError(CodeSecretForbidden, 403, "无权查看密钥")
	}
	if !isUUID(id) {
		return nil, errNotFound("应用")
	}
	var sealed []byte
	err := s.pool.QueryRow(ctx, `SELECT sealed_epay_config FROM pay_apps WHERE id = $1::uuid`, id).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound("应用")
	}
	if err != nil {
		return nil, errInternal("读取易支付配置失败")
	}
	out := map[string]string{}
	if len(sealed) > 0 {
		plain, err := open(s.key, sealed, aadApp(id, "epay-config"))
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(plain, &out); err != nil {
			return nil, errInternal("解析易支付配置失败")
		}
	}
	app, err := s.GetApp(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.recordAuditOnly(ctx, actor, "pay.app.secret.viewed", "查看易支付配置明文", "pay_app", id, audit.SeverityWarning, map[string]any{
		"appId": id, "secretKind": "epay", "epayPid": app.EpayPid,
	}); err != nil {
		return nil, err
	}
	return out, nil
}
