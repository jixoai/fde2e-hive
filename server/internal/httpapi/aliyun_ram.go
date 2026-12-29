// Hive 阿里云 RAM 账户管理：集中保存阿里云 RAM AccessKey 凭据（AES-256-GCM
// 密文落库，读接口只回掩码），供短信通道绑定。管理面仅 admin 控制台可用；
// 密钥只写不读，审计只记变更事实，不含明文。
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/sms"
)

func init() { registerAPISlice("aliyun-ram", registerAliyunRAM) }

const (
	aliyunRAMDefaultEndpoint = "https://dysmsapi.aliyuncs.com/"
	aliyunRAMTestTimeout     = 10 * time.Second

	aliyunRAMStatusActive   = "active"
	aliyunRAMStatusDisabled = "disabled"

	aliyunRAMAuditTargetKind = "aliyun_ram_account"
)

var (
	errAliyunRAMNotFound = errors.New("aliyun-ram: not found")
	errAliyunRAMConflict = errors.New("aliyun-ram: conflict")
)

// ---------------------------------------------------------------------------
// crypto helpers (AAD bound to the row id and field purpose)
// ---------------------------------------------------------------------------

func aliyunRAMAccountAAD(id, field string) []byte {
	return []byte("aliyun-ram/" + id + "/" + field)
}

func (a *api) aliyunRAMSeal(id, field, plain string) ([]byte, *apierr.Error) {
	key, err := endpointcrypto.DeriveKey(a.cfg.AuthSecret)
	if err != nil {
		a.logger.Error("aliyun-ram: derive config key failed", "error", err)
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"服务端未配置配置加密密钥，无法保存阿里云 RAM 凭据").
			WithAction("请联系管理员配置 AUTH_SECRET")
	}
	sealed, err := endpointcrypto.Encrypt(key, []byte(plain), aliyunRAMAccountAAD(id, field))
	if err != nil {
		a.logger.Error("aliyun-ram: encrypt credential failed", "error", err)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "阿里云 RAM 凭据加密失败")
	}
	return sealed, nil
}

func (a *api) aliyunRAMOpen(id, field string, sealed []byte) (string, error) {
	key, err := endpointcrypto.DeriveKey(a.cfg.AuthSecret)
	if err != nil {
		return "", err
	}
	plain, err := endpointcrypto.Decrypt(key, sealed, aliyunRAMAccountAAD(id, field))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// aliyunRAMEndpoint normalizes an operator-supplied endpoint; an empty value
// resolves to the default public Aliyun Dysmsapi endpoint.
func (a *api) aliyunRAMEndpoint(raw string) (string, string) {
	if strings.TrimSpace(raw) == "" {
		return aliyunRAMDefaultEndpoint, ""
	}
	return smsNormalizeEndpoint(raw, a.cfg.SMSAllowLoopback)
}

func aliyunRAMEndpointOrDefault(endpoint string) string {
	if strings.TrimSpace(endpoint) == "" {
		return aliyunRAMDefaultEndpoint
	}
	return endpoint
}

// ---------------------------------------------------------------------------
// domain / store (direct pgx; credentials never leave this package plaintext)
// ---------------------------------------------------------------------------

type aliyunRAMAccount struct {
	ID                 string
	Name               string
	Description        string
	AccessKeyIDMask    string
	AccessKeyIDSealed  []byte
	AccessKeySecretSld []byte
	SecretsConfigured  bool
	Region             string
	Endpoint           string
	Status             string
	ChannelCount       int
	LastCheckedAt      *time.Time
	LastCheckOk        *bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

type aliyunRAMAccountCreateRow struct {
	ID                 string
	Name               string
	Description        string
	AccessKeyIDMask    string
	AccessKeyIDSealed  []byte
	AccessKeySecretSld []byte
	Region             string
	Endpoint           string
	Status             string
	CreatedBy          *string
}

type aliyunRAMAccountUpdateRow struct {
	Name               string
	Description        string
	AccessKeyIDMask    string
	AccessKeyIDSealed  []byte
	AccessKeySecretSld []byte
	Region             string
	Endpoint           string
	Status             string
	SecretsChanged     bool
}

type aliyunRAMStore struct {
	pool *pgxpool.Pool
}

func (a *api) ramAccounts() *aliyunRAMStore {
	return &aliyunRAMStore{pool: a.pool}
}

const aliyunRAMAccountColumns = `
a.id::text, a.name, a.description, a.access_key_id_masked,
(a.access_key_id_sealed IS NOT NULL AND a.access_key_secret_sealed IS NOT NULL),
a.region, a.endpoint, a.status,
(SELECT count(*)::int FROM sms_channels c WHERE c.ram_account_id = a.id),
a.last_checked_at, a.last_check_ok, a.created_at, a.updated_at`

func scanAliyunRAMAccount(row pgx.Row, withSecrets bool) (aliyunRAMAccount, error) {
	var acct aliyunRAMAccount
	var lastAt pgtype.Timestamptz
	var lastOK pgtype.Bool
	var sealedAK, sealedSK []byte
	dest := []any{
		&acct.ID, &acct.Name, &acct.Description, &acct.AccessKeyIDMask,
		&acct.SecretsConfigured, &acct.Region, &acct.Endpoint, &acct.Status,
		&acct.ChannelCount, &lastAt, &lastOK, &acct.CreatedAt, &acct.UpdatedAt,
	}
	if withSecrets {
		dest = append(dest, &sealedAK, &sealedSK)
	}
	if err := row.Scan(dest...); err != nil {
		return acct, err
	}
	acct.LastCheckedAt = timePtr(lastAt)
	if lastOK.Valid {
		v := lastOK.Bool
		acct.LastCheckOk = &v
	}
	acct.AccessKeyIDSealed = sealedAK
	acct.AccessKeySecretSld = sealedSK
	return acct, nil
}

func (s *aliyunRAMStore) List(ctx context.Context) ([]aliyunRAMAccount, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+aliyunRAMAccountColumns+`
FROM aliyun_ram_accounts a
ORDER BY a.created_at ASC, a.name ASC`)
	if err != nil {
		return nil, fmt.Errorf("aliyun-ram: list accounts: %w", err)
	}
	defer rows.Close()
	out := make([]aliyunRAMAccount, 0)
	for rows.Next() {
		acct, scanErr := scanAliyunRAMAccount(rows, false)
		if scanErr != nil {
			return nil, fmt.Errorf("aliyun-ram: scan account: %w", scanErr)
		}
		out = append(out, acct)
	}
	return out, rows.Err()
}

func (s *aliyunRAMStore) Get(ctx context.Context, id string) (aliyunRAMAccount, error) {
	acct, err := scanAliyunRAMAccount(s.pool.QueryRow(ctx, `SELECT `+aliyunRAMAccountColumns+`,
a.access_key_id_sealed, a.access_key_secret_sealed
FROM aliyun_ram_accounts a WHERE a.id = $1::uuid`, id), true)
	if errors.Is(err, pgx.ErrNoRows) {
		return aliyunRAMAccount{}, errAliyunRAMNotFound
	}
	if err != nil {
		return aliyunRAMAccount{}, fmt.Errorf("aliyun-ram: get account: %w", err)
	}
	return acct, nil
}

func (s *aliyunRAMStore) CountChannels(ctx context.Context, id string) (int, error) {
	var count int
	if err := s.pool.QueryRow(ctx,
		`SELECT count(*)::int FROM sms_channels WHERE ram_account_id = $1::uuid`, id).Scan(&count); err != nil {
		return 0, fmt.Errorf("aliyun-ram: count channels: %w", err)
	}
	return count, nil
}

func (s *aliyunRAMStore) inTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("aliyun-ram: begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("aliyun-ram: commit transaction: %w", err)
	}
	return nil
}

func aliyunRAMAudit(ctx context.Context, tx pgx.Tx, actor sms.Actor, eventType, summary, id string, meta map[string]any) error {
	name := strings.TrimSpace(actor.Name)
	if name == "" {
		name = "system"
	}
	target := id
	return audit.Insert(ctx, sqlcgen.New(tx), audit.Event{
		AccountID:  actor.AccountID,
		ActorName:  name,
		EventType:  eventType,
		TargetKind: aliyunRAMAuditTargetKind,
		TargetID:   &target,
		Summary:    summary,
		Severity:   audit.SeverityInfo,
		IP:         actor.IP,
		UserAgent:  actor.UserAgent,
		Meta:       meta,
	})
}

func (s *aliyunRAMStore) Create(ctx context.Context, in aliyunRAMAccountCreateRow, actor sms.Actor) (aliyunRAMAccount, error) {
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO aliyun_ram_accounts
  (id, name, description, access_key_id_masked, access_key_id_sealed, access_key_secret_sealed,
   region, endpoint, status, created_by)
VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10::uuid)`,
			in.ID, in.Name, in.Description, in.AccessKeyIDMask, in.AccessKeyIDSealed, in.AccessKeySecretSld,
			in.Region, in.Endpoint, in.Status, in.CreatedBy); err != nil {
			return err
		}
		return aliyunRAMAudit(ctx, tx, actor, "aliyun.ram.account.create", "新增阿里云 RAM 账户", in.ID, map[string]any{
			"name": in.Name, "region": in.Region, "endpoint": in.Endpoint, "status": in.Status,
			"secretsConfigured": true,
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return aliyunRAMAccount{}, fmt.Errorf("%w: 已存在同名阿里云 RAM 账户", errAliyunRAMConflict)
		}
		return aliyunRAMAccount{}, fmt.Errorf("aliyun-ram: create account: %w", err)
	}
	return s.Get(ctx, in.ID)
}

func (s *aliyunRAMStore) Update(ctx context.Context, id string, in aliyunRAMAccountUpdateRow, actor sms.Actor) (aliyunRAMAccount, error) {
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
UPDATE aliyun_ram_accounts
SET name = $2, description = $3, access_key_id_masked = $4,
    access_key_id_sealed = $5, access_key_secret_sealed = $6,
    region = $7, endpoint = $8, status = $9, updated_at = now()
WHERE id = $1::uuid`,
			id, in.Name, in.Description, in.AccessKeyIDMask,
			in.AccessKeyIDSealed, in.AccessKeySecretSld,
			in.Region, in.Endpoint, in.Status)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errAliyunRAMNotFound
		}
		return aliyunRAMAudit(ctx, tx, actor, "aliyun.ram.account.update", "修改阿里云 RAM 账户", id, map[string]any{
			"name": in.Name, "region": in.Region, "endpoint": in.Endpoint, "status": in.Status,
			"secretsChanged": in.SecretsChanged, "secretsConfigured": len(in.AccessKeyIDSealed) > 0 && len(in.AccessKeySecretSld) > 0,
		})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return aliyunRAMAccount{}, fmt.Errorf("%w: 已存在同名阿里云 RAM 账户", errAliyunRAMConflict)
		}
		return aliyunRAMAccount{}, fmt.Errorf("aliyun-ram: update account: %w", err)
	}
	return s.Get(ctx, id)
}

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

func (s *aliyunRAMStore) Delete(ctx context.Context, id string, actor sms.Actor) error {
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var name, region, endpoint, status string
		err := tx.QueryRow(ctx, `
SELECT name, region, endpoint, status FROM aliyun_ram_accounts WHERE id = $1::uuid FOR UPDATE`, id).
			Scan(&name, &region, &endpoint, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return errAliyunRAMNotFound
		}
		if err != nil {
			return err
		}
		var bound int
		if err := tx.QueryRow(ctx,
			`SELECT count(*)::int FROM sms_channels WHERE ram_account_id = $1::uuid`, id).Scan(&bound); err != nil {
			return err
		}
		if bound > 0 {
			return fmt.Errorf("%w: 仍有短信通道绑定该阿里云 RAM 账户，不能删除", errAliyunRAMConflict)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM aliyun_ram_accounts WHERE id = $1::uuid`, id); err != nil {
			return err
		}
		return aliyunRAMAudit(ctx, tx, actor, "aliyun.ram.account.delete", "删除阿里云 RAM 账户", id, map[string]any{
			"name": name, "region": region, "endpoint": endpoint, "status": status,
		})
	})
	if err != nil {
		if isForeignKeyViolation(err) {
			return fmt.Errorf("%w: 仍有短信通道绑定该阿里云 RAM 账户，不能删除", errAliyunRAMConflict)
		}
		return err
	}
	return nil
}

func (s *aliyunRAMStore) RecordCheck(ctx context.Context, id string, ok bool, checkedAt time.Time, latencyMs int64, actor sms.Actor) error {
	err := s.inTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
UPDATE aliyun_ram_accounts
SET last_checked_at = $2, last_check_ok = $3, updated_at = now()
WHERE id = $1::uuid`, id, checkedAt, ok)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errAliyunRAMNotFound
		}
		return aliyunRAMAudit(ctx, tx, actor, "aliyun.ram.account.test", "测试阿里云 RAM 账户", id, map[string]any{
			"ok": ok, "latencyMs": latencyMs,
		})
	})
	if err != nil {
		return err
	}
	return nil
}

func aliyunRAMMapError(a *api, op string, err error) *apierr.Error {
	switch {
	case errors.Is(err, errAliyunRAMNotFound):
		return apierr.New(http.StatusNotFound, apierr.CodeNotFound, "阿里云 RAM 账户不存在")
	case errors.Is(err, errAliyunRAMConflict):
		msg := strings.TrimPrefix(err.Error(), errAliyunRAMConflict.Error()+": ")
		return apierr.New(http.StatusConflict, apierr.CodeConflict, msg)
	default:
		return internalError(a.logger, "aliyun-ram: "+op, err)
	}
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type aliyunRAMAccountDTO struct {
	ID                string     `json:"id" doc:"阿里云 RAM 账户 id"`
	Name              string     `json:"name" doc:"账户名称"`
	Description       string     `json:"description" doc:"账户描述"`
	AccessKeyIDMask   string     `json:"accessKeyIdMask" doc:"AccessKeyId 掩码（明文只写不读）"`
	SecretsConfigured bool       `json:"secretsConfigured" doc:"是否已保存 AccessKeyId/AccessKeySecret"`
	Region            string     `json:"region" doc:"阿里云区域 id（如 cn-hangzhou）"`
	Endpoint          string     `json:"endpoint" doc:"短信上游 endpoint（缺省 https://dysmsapi.aliyuncs.com/）"`
	Status            string     `json:"status" enum:"active,disabled" doc:"账户状态"`
	ChannelCount      int        `json:"channelCount" doc:"绑定该账户的短信通道数"`
	LastCheckedAt     *time.Time `json:"lastCheckedAt" nullable:"true" doc:"最近一次连通性测试时间；未测试为 null"`
	LastCheckOk       *bool      `json:"lastCheckOk" nullable:"true" doc:"最近一次连通性测试是否成功；未测试为 null"`
	CreatedAt         time.Time  `json:"createdAt" doc:"创建时间"`
	UpdatedAt         time.Time  `json:"updatedAt" doc:"更新时间"`
}

func aliyunRAMAccountToDTO(acct aliyunRAMAccount) aliyunRAMAccountDTO {
	return aliyunRAMAccountDTO{
		ID:                acct.ID,
		Name:              acct.Name,
		Description:       acct.Description,
		AccessKeyIDMask:   acct.AccessKeyIDMask,
		SecretsConfigured: acct.SecretsConfigured,
		Region:            acct.Region,
		Endpoint:          acct.Endpoint,
		Status:            acct.Status,
		ChannelCount:      acct.ChannelCount,
		LastCheckedAt:     acct.LastCheckedAt,
		LastCheckOk:       acct.LastCheckOk,
		CreatedAt:         acct.CreatedAt,
		UpdatedAt:         acct.UpdatedAt,
	}
}

type aliyunRAMAccountListOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Items []aliyunRAMAccountDTO `json:"items" doc:"阿里云 RAM 账户列表（不含明文密钥）"`
	}
}

type aliyunRAMAccountOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Account aliyunRAMAccountDTO `json:"account" doc:"阿里云 RAM 账户（不含明文密钥）"`
	}
}

type aliyunRAMAccountIDInput struct {
	ID string `path:"id" doc:"阿里云 RAM 账户 id"`
}

type aliyunRAMAccountCreateInput struct {
	Body struct {
		Name            string `json:"name" doc:"账户名称（1–64）"`
		Description     string `json:"description,omitempty" doc:"描述（≤500）"`
		AccessKeyID     string `json:"accessKeyId" doc:"AccessKeyId（写只，加密存储，不回显）"`
		AccessKeySecret string `json:"accessKeySecret" doc:"AccessKeySecret（写只，加密存储，不回显）"`
		Region          string `json:"region,omitempty" doc:"区域（缺省 cn-hangzhou）"`
		Endpoint        string `json:"endpoint,omitempty" doc:"短信上游 endpoint（空＝默认 https://dysmsapi.aliyuncs.com/）"`
		Status          string `json:"status,omitempty" enum:"active,disabled" doc:"状态（缺省 active）"`
	}
}

type aliyunRAMAccountUpdateInput struct {
	ID   string `path:"id" doc:"阿里云 RAM 账户 id"`
	Body struct {
		Name            *string `json:"name,omitempty" doc:"新名称"`
		Description     *string `json:"description,omitempty" doc:"新描述"`
		AccessKeyID     *string `json:"accessKeyId,omitempty" doc:"新 AccessKeyId（写只；须与 accessKeySecret 成对提供）"`
		AccessKeySecret *string `json:"accessKeySecret,omitempty" doc:"新 AccessKeySecret（写只；须与 accessKeyId 成对提供）"`
		Region          *string `json:"region,omitempty" doc:"新区域"`
		Endpoint        *string `json:"endpoint,omitempty" doc:"新 endpoint（空串保持原值）"`
		Status          *string `json:"status,omitempty" enum:"active,disabled" doc:"新状态"`
	}
}

type aliyunRAMOKOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK bool `json:"ok" doc:"是否成功"`
	}
}

type aliyunRAMTestOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		OK        bool      `json:"ok" doc:"凭据与连通性是否有效"`
		Provider  string    `json:"provider" doc:"适配器名称"`
		LatencyMs int64     `json:"latencyMs" doc:"耗时（毫秒）"`
		CheckedAt time.Time `json:"checkedAt" doc:"校验时间"`
	}
}

// ---------------------------------------------------------------------------
// registration
// ---------------------------------------------------------------------------

func registerAliyunRAM(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "aliyun-ram-accounts-list",
		Method:      http.MethodGet,
		Path:        "/api/aliyun-ram/accounts",
		Summary:     "列出阿里云 RAM 账户",
		Description: "仅管理员控制台可用。返回账户元数据、掩码与绑定通道数；AccessKeyId/AccessKeySecret 只写不读，任何响应都不回显明文。",
		Tags:        []string{"aliyun-ram"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.aliyunRAMAccountsList)

	huma.Register(humaAPI, huma.Operation{
		OperationID:   "aliyun-ram-accounts-create",
		Method:        http.MethodPost,
		Path:          "/api/aliyun-ram/accounts",
		Summary:       "创建阿里云 RAM 账户",
		Description:   "仅管理员控制台可用。AccessKeyId 与 AccessKeySecret 必填且成对提供，以 AES-256-GCM 密文落库（AAD 绑定账户 id），响应只回掩码；endpoint 空值使用默认 https://dysmsapi.aliyuncs.com/；status 缺省 active。写 aliyun.ram.account.create 审计，meta 不含密钥。",
		Tags:          []string{"aliyun-ram"},
		DefaultStatus: http.StatusCreated,
		Middlewares:   noStore,
		Errors:        []int{400, 401, 403, 409, 500, 503},
	}, a.aliyunRAMAccountCreate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "aliyun-ram-accounts-get",
		Method:      http.MethodGet,
		Path:        "/api/aliyun-ram/accounts/{id}",
		Summary:     "读取阿里云 RAM 账户详情",
		Description: "仅管理员控制台可用。只返回掩码与是否已配置凭据，不回显明文密钥。",
		Tags:        []string{"aliyun-ram"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 500, 503},
	}, a.aliyunRAMAccountGet)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "aliyun-ram-accounts-update",
		Method:      http.MethodPut,
		Path:        "/api/aliyun-ram/accounts/{id}",
		Summary:     "更新阿里云 RAM 账户",
		Description: "仅管理员控制台可用。部分更新；AccessKeyId/AccessKeySecret 必须成对提供（只写不读，替换后只回掩码）；endpoint 空串保持原值；status=disabled 后绑定该账户的短信通道发送/测试/同步返回 409。写 aliyun.ram.account.update 审计，meta 不含密钥。",
		Tags:        []string{"aliyun-ram"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 404, 409, 500, 503},
	}, a.aliyunRAMAccountUpdate)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "aliyun-ram-accounts-delete",
		Method:      http.MethodDelete,
		Path:        "/api/aliyun-ram/accounts/{id}",
		Summary:     "删除阿里云 RAM 账户",
		Description: "仅管理员控制台可用。仍有短信通道绑定该账户时返回 409 E_CONFLICT（ON DELETE RESTRICT）；解绑后可删除。写 aliyun.ram.account.delete 审计。",
		Tags:        []string{"aliyun-ram"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 500, 503},
	}, a.aliyunRAMAccountDelete)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "aliyun-ram-accounts-test",
		Method:      http.MethodPost,
		Path:        "/api/aliyun-ram/accounts/{id}/test",
		Summary:     "测试阿里云 RAM 账户凭据连通性",
		Description: "仅管理员控制台可用。使用账户保存的凭据调用阿里云只读探针（QuerySmsSignList），成功/失败都持久化 last_checked_at 与 last_check_ok；失败返回 502 E_SMS_PROVIDER 固定文案，不回显上游原文或密钥。写 aliyun.ram.account.test 审计。",
		Tags:        []string{"aliyun-ram"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 404, 409, 500, 502, 503},
	}, a.aliyunRAMAccountTest)
}

// ---------------------------------------------------------------------------
// handlers
// ---------------------------------------------------------------------------

func (a *api) aliyunRAMAccountsList(ctx context.Context, _ *struct{}) (*aliyunRAMAccountListOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	accounts, err := a.ramAccounts().List(ctx)
	if err != nil {
		return nil, internalError(a.logger, "aliyun-ram: list accounts", err)
	}
	out := &aliyunRAMAccountListOutput{CacheControl: "no-store"}
	out.Body.Items = make([]aliyunRAMAccountDTO, 0, len(accounts))
	for _, acct := range accounts {
		out.Body.Items = append(out.Body.Items, aliyunRAMAccountToDTO(acct))
	}
	return out, nil
}

func (a *api) aliyunRAMAccountGet(ctx context.Context, in *aliyunRAMAccountIDInput) (*aliyunRAMAccountOutput, error) {
	if _, apiErr := requireAdminConsole(ctx); apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "阿里云 RAM 账户不存在")
	}
	acct, err := a.ramAccounts().Get(ctx, in.ID)
	if err != nil {
		return nil, aliyunRAMMapError(a, "get account", err)
	}
	return &aliyunRAMAccountOutput{CacheControl: "no-store", Body: struct {
		Account aliyunRAMAccountDTO `json:"account" doc:"阿里云 RAM 账户（不含明文密钥）"`
	}{Account: aliyunRAMAccountToDTO(acct)}}, nil
}

func (a *api) aliyunRAMAccountCreate(ctx context.Context, in *aliyunRAMAccountCreateInput) (*aliyunRAMAccountOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	body := in.Body
	name := strings.TrimSpace(body.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return nil, smsValidationError("账户名称不能为空且不超过 64 字", "body.name")
	}
	description := strings.TrimSpace(body.Description)
	if utf8.RuneCountInString(description) > 500 {
		return nil, smsValidationError("描述不能超过 500 字", "body.description")
	}
	accessKeyID := strings.TrimSpace(body.AccessKeyID)
	accessKeySecret := strings.TrimSpace(body.AccessKeySecret)
	if accessKeyID == "" || accessKeySecret == "" {
		return nil, smsValidationError("AccessKeyId 与 AccessKeySecret 必须同时提供", "body.accessKeyId")
	}
	region := strings.TrimSpace(body.Region)
	if region == "" {
		region = "cn-hangzhou"
	}
	if utf8.RuneCountInString(region) > 64 {
		return nil, smsValidationError("region 不能超过 64 字", "body.region")
	}
	endpoint, problem := a.aliyunRAMEndpoint(body.Endpoint)
	if problem != "" {
		return nil, smsValidationError(problem, "body.endpoint")
	}
	status := strings.TrimSpace(body.Status)
	if status == "" {
		status = aliyunRAMStatusActive
	}
	if status != aliyunRAMStatusActive && status != aliyunRAMStatusDisabled {
		return nil, smsValidationError("status 只能是 active 或 disabled", "body.status")
	}
	id, idErr := sms.NewID()
	if idErr != nil {
		return nil, internalError(a.logger, "aliyun-ram: generate account id", idErr)
	}
	sealedAK, sealErr := a.aliyunRAMSeal(id, "access-key-id", accessKeyID)
	if sealErr != nil {
		return nil, sealErr
	}
	sealedSK, sealErr := a.aliyunRAMSeal(id, "access-key-secret", accessKeySecret)
	if sealErr != nil {
		return nil, sealErr
	}
	createdBy := snap.AccountID
	acct, err := a.ramAccounts().Create(ctx, aliyunRAMAccountCreateRow{
		ID: id, Name: name, Description: description,
		AccessKeyIDMask:   smsMaskAccessKeyID(accessKeyID),
		AccessKeyIDSealed: sealedAK, AccessKeySecretSld: sealedSK,
		Region: region, Endpoint: endpoint, Status: status, CreatedBy: &createdBy,
	}, smsActorFrom(ctx, snap))
	if err != nil {
		return nil, aliyunRAMMapError(a, "create account", err)
	}
	return &aliyunRAMAccountOutput{CacheControl: "no-store", Body: struct {
		Account aliyunRAMAccountDTO `json:"account" doc:"阿里云 RAM 账户（不含明文密钥）"`
	}{Account: aliyunRAMAccountToDTO(acct)}}, nil
}

func (a *api) aliyunRAMAccountUpdate(ctx context.Context, in *aliyunRAMAccountUpdateInput) (*aliyunRAMAccountOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "阿里云 RAM 账户不存在")
	}
	body := in.Body
	if body.Name == nil && body.Description == nil && body.AccessKeyID == nil && body.AccessKeySecret == nil &&
		body.Region == nil && body.Endpoint == nil && body.Status == nil {
		return nil, smsValidationError("至少提供一个要修改的字段", "body")
	}
	current, err := a.ramAccounts().Get(ctx, in.ID)
	if err != nil {
		return nil, aliyunRAMMapError(a, "load account for update", err)
	}
	name := current.Name
	if body.Name != nil {
		name = strings.TrimSpace(*body.Name)
		if name == "" || utf8.RuneCountInString(name) > 64 {
			return nil, smsValidationError("账户名称不能为空且不超过 64 字", "body.name")
		}
	}
	description := current.Description
	if body.Description != nil {
		description = strings.TrimSpace(*body.Description)
		if utf8.RuneCountInString(description) > 500 {
			return nil, smsValidationError("描述不能超过 500 字", "body.description")
		}
	}
	region := current.Region
	if body.Region != nil {
		region = strings.TrimSpace(*body.Region)
		if region == "" || utf8.RuneCountInString(region) > 64 {
			return nil, smsValidationError("region 不能为空且不超过 64 字", "body.region")
		}
	}
	endpoint := current.Endpoint
	if body.Endpoint != nil && strings.TrimSpace(*body.Endpoint) != "" {
		normalized, problem := smsNormalizeEndpoint(*body.Endpoint, a.cfg.SMSAllowLoopback)
		if problem != "" {
			return nil, smsValidationError(problem, "body.endpoint")
		}
		endpoint = normalized
	}
	status := current.Status
	if body.Status != nil {
		status = strings.TrimSpace(*body.Status)
		if status != aliyunRAMStatusActive && status != aliyunRAMStatusDisabled {
			return nil, smsValidationError("status 只能是 active 或 disabled", "body.status")
		}
	}
	hasAK := body.AccessKeyID != nil && strings.TrimSpace(*body.AccessKeyID) != ""
	hasSK := body.AccessKeySecret != nil && strings.TrimSpace(*body.AccessKeySecret) != ""
	if hasAK != hasSK {
		return nil, smsValidationError("AccessKeyId 与 AccessKeySecret 必须同时提供", "body.accessKeyId")
	}
	mask := current.AccessKeyIDMask
	sealedAK := current.AccessKeyIDSealed
	sealedSK := current.AccessKeySecretSld
	secretsChanged := false
	if hasAK && hasSK {
		accessKeyID := strings.TrimSpace(*body.AccessKeyID)
		accessKeySecret := strings.TrimSpace(*body.AccessKeySecret)
		nextAK, sealErr := a.aliyunRAMSeal(current.ID, "access-key-id", accessKeyID)
		if sealErr != nil {
			return nil, sealErr
		}
		nextSK, sealErr := a.aliyunRAMSeal(current.ID, "access-key-secret", accessKeySecret)
		if sealErr != nil {
			return nil, sealErr
		}
		sealedAK, sealedSK = nextAK, nextSK
		mask = smsMaskAccessKeyID(accessKeyID)
		secretsChanged = true
	}
	updated, err := a.ramAccounts().Update(ctx, current.ID, aliyunRAMAccountUpdateRow{
		Name: name, Description: description, AccessKeyIDMask: mask,
		AccessKeyIDSealed: sealedAK, AccessKeySecretSld: sealedSK,
		Region: region, Endpoint: endpoint, Status: status, SecretsChanged: secretsChanged,
	}, smsActorFrom(ctx, snap))
	if err != nil {
		return nil, aliyunRAMMapError(a, "update account", err)
	}
	return &aliyunRAMAccountOutput{CacheControl: "no-store", Body: struct {
		Account aliyunRAMAccountDTO `json:"account" doc:"阿里云 RAM 账户（不含明文密钥）"`
	}{Account: aliyunRAMAccountToDTO(updated)}}, nil
}

func (a *api) aliyunRAMAccountDelete(ctx context.Context, in *aliyunRAMAccountIDInput) (*aliyunRAMOKOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "阿里云 RAM 账户不存在")
	}
	if err := a.ramAccounts().Delete(ctx, in.ID, smsActorFrom(ctx, snap)); err != nil {
		return nil, aliyunRAMMapError(a, "delete account", err)
	}
	return &aliyunRAMOKOutput{CacheControl: "no-store", Body: struct {
		OK bool `json:"ok" doc:"是否成功"`
	}{OK: true}}, nil
}

func (a *api) aliyunRAMAccountTest(ctx context.Context, in *aliyunRAMAccountIDInput) (*aliyunRAMTestOutput, error) {
	snap, apiErr := requireAdminConsole(ctx)
	if apiErr != nil {
		return nil, apiErr
	}
	if !magpieUUIDPattern.MatchString(in.ID) {
		return nil, apierr.New(http.StatusNotFound, apierr.CodeNotFound, "阿里云 RAM 账户不存在")
	}
	acct, err := a.ramAccounts().Get(ctx, in.ID)
	if err != nil {
		return nil, aliyunRAMMapError(a, "load account for test", err)
	}
	if len(acct.AccessKeyIDSealed) == 0 || len(acct.AccessKeySecretSld) == 0 {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"该阿里云 RAM 账户尚未配置 AccessKey").
			WithAction("请更新账户并填写 AccessKeyId / AccessKeySecret")
	}
	accessKeyID, openErr := a.aliyunRAMOpen(acct.ID, "access-key-id", acct.AccessKeyIDSealed)
	if openErr != nil {
		a.logger.Error("aliyun-ram: open access key id failed", "error", openErr, "account_id", acct.ID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "阿里云 RAM 账户凭据无法解密")
	}
	accessKeySecret, openErr := a.aliyunRAMOpen(acct.ID, "access-key-secret", acct.AccessKeySecretSld)
	if openErr != nil {
		a.logger.Error("aliyun-ram: open access key secret failed", "error", openErr, "account_id", acct.ID)
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "阿里云 RAM 账户凭据无法解密")
	}
	if strings.TrimSpace(accessKeyID) == "" || strings.TrimSpace(accessKeySecret) == "" {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable,
			"该阿里云 RAM 账户 AccessKey 不完整").
			WithAction("请更新账户并填写 AccessKeyId / AccessKeySecret")
	}
	provider, newErr := sms.New(sms.ProviderAliyun)
	if newErr != nil {
		return nil, internalError(a.logger, "aliyun-ram: build provider", newErr)
	}
	endpoint := aliyunRAMEndpointOrDefault(acct.Endpoint)
	cfg := sms.Config{
		RegionID:        acct.Region,
		Endpoint:        endpoint,
		AccessKeyID:     accessKeyID,
		AccessKeySecret: accessKeySecret,
		Transport:       a.smsProviderTransport(endpoint),
	}
	testCtx, cancel := context.WithTimeout(ctx, aliyunRAMTestTimeout)
	defer cancel()
	started := time.Now()
	checkErr := provider.Check(testCtx, cfg)
	checkedAt := time.Now().UTC()
	latency := checkedAt.Sub(started).Milliseconds()
	ok := checkErr == nil
	if recordErr := a.ramAccounts().RecordCheck(ctx, acct.ID, ok, checkedAt, latency, smsActorFrom(ctx, snap)); recordErr != nil {
		return nil, aliyunRAMMapError(a, "record check", recordErr)
	}
	if checkErr != nil {
		var pe *sms.ErrProviderError
		if errors.As(checkErr, &pe) {
			a.logger.Warn("aliyun-ram: account check failed", "account_id", acct.ID, "code", pe.Code)
		} else {
			a.logger.Warn("aliyun-ram: account check failed", "account_id", acct.ID, "error", checkErr)
		}
		return nil, apierr.New(http.StatusBadGateway, apierr.CodeSmsProvider,
			"阿里云 RAM 账户连通性校验失败").
			WithHint("使用账户保存的 AccessKey 调用阿里云只读探针未通过").
			WithAction("请核对 AccessKeyId/AccessKeySecret、RAM 权限与 endpoint 后重试")
	}
	return &aliyunRAMTestOutput{CacheControl: "no-store", Body: struct {
		OK        bool      `json:"ok" doc:"凭据与连通性是否有效"`
		Provider  string    `json:"provider" doc:"适配器名称"`
		LatencyMs int64     `json:"latencyMs" doc:"耗时（毫秒）"`
		CheckedAt time.Time `json:"checkedAt" doc:"校验时间"`
	}{OK: true, Provider: provider.Name(), LatencyMs: latency, CheckedAt: checkedAt}}, nil
}
