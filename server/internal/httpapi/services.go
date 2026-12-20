package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

const (
	serviceUse    = "services:use"
	serviceManage = "services:manage"
)

var androidPackageIDPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*([.][A-Za-z][A-Za-z0-9_]*)+$`)

type serviceAPI struct {
	*api
	hub                  *serviceHub
	stun                 string
	callbackClient       *http.Client
	callbackWake         chan struct{}
	callbackBackoff      []time.Duration
	signingCustodyKeys   [][]byte
	signingCustodyKeyErr error
}

func init() {
	registerAPISlice("private-services", func(h huma.API, a *api) {
		backoff := append([]time.Duration(nil), serviceCallbackBackoff...)
		if len(a.cfg.ServiceCallbackBackoff) > 0 {
			backoff = append([]time.Duration(nil), a.cfg.ServiceCallbackBackoff...)
		}
		s := &serviceAPI{
			api:             a,
			hub:             newServiceHub(),
			stun:            loadResourceSettings().TurnSTUNURL,
			callbackClient:  newServiceCallbackHTTPClient(a.cfg),
			callbackWake:    make(chan struct{}, 1),
			callbackBackoff: backoff,
		}
		s.signingCustodyKeys, s.signingCustodyKeyErr = deriveServiceSigningCustodyKeys(a.cfg)
		a.privateServices = s
		huma.Register(h, serviceOp("devices-bind", "POST", "/api/devices", "绑定本组设备"), s.bind)
		huma.Register(h, serviceOp("devices-rotate-secret", "POST", "/api/devices/{id}/rotate-secret", "轮换设备凭据"), s.rotateDeviceSecret)
		huma.Register(h, serviceOp("devices-list", "GET", "/api/devices", "查看本账号设备"), s.devices)
		huma.Register(h, serviceOp("devices-revoke", "DELETE", "/api/devices/{id}", "撤销设备并停用服务"), s.revoke)
		huma.Register(h, serviceOp("services-add", "POST", "/api/services", "注册本机服务"), s.add)
		huma.Register(h, serviceOp("services-list", "GET", "/api/services", "发现本组授权服务"), s.list)
		huma.Register(h, serviceOp("services-remove", "DELETE", "/api/services/{id}", "停用本机服务"), s.remove)
		huma.Register(h, serviceOp("services-key-rotate", "POST", "/api/services/{id}/signing-key", "轮换服务签名密钥"), s.rotateServiceKey)
		huma.Register(h, serviceOp("service-keys-list", "GET", "/api/service-keys", "列出本组签名密钥元数据"), s.listSigningKeys)
		huma.Register(h, serviceOp("service-keys-inspect", "GET", "/api/service-keys/{id}", "查看本组签名密钥元数据"), s.inspectSigningKey)
		huma.Register(h, serviceOp("service-keys-add", "POST", "/api/service-keys", "登记提供端签名密钥元数据"), s.addSigningKey)
		huma.Register(h, serviceOp("service-keys-revoke", "DELETE", "/api/service-keys/{id}", "撤销签名密钥"), s.revokeSigningKey)
		custodyUploadOp := serviceOp("service-keys-custody-upload", "POST", "/api/service-keys/{id}/custody", "上传加密托管的签名密钥材料")
		custodyUploadOp.MaxBodyBytes = serviceSigningCustodyMaxBodyBytes
		huma.Register(h, custodyUploadOp, s.uploadSigningKeyCustody)
		huma.Register(h, serviceOp("service-keys-custody-pull", "GET", "/api/service-keys/{id}/custody", "拉取加密托管的签名密钥材料"), s.pullSigningKeyCustody)
		huma.Register(h, serviceOp("services-use", "POST", "/api/service-jobs", "创建异步服务调用"), s.use)
		huma.Register(h, serviceOp("services-status", "GET", "/api/service-jobs/{id}", "查询服务任务"), s.status)
		huma.Register(h, serviceOp("services-fetch", "POST", "/api/service-jobs/{id}/downloads", "申请领取制品"), s.fetch)
		huma.Register(h, serviceOp("services-report", "POST", "/api/service-jobs/{id}/report", "提供端受理或报告执行结果"), s.report)
		huma.Register(h, serviceOp("services-listen", "GET", "/api/services/listen", "WebSocket 提供端任务订阅"), s.listen)
		huma.Register(h, serviceOp("services-transfer", "GET", "/api/service-transfers/{id}", "WebSocket 直连协商及中继"), s.transfer)
	})
}

func serviceOp(id, method, path, summary string) huma.Operation {
	return huma.Operation{OperationID: id, Method: method, Path: path, Summary: summary, Tags: []string{"services"}, Middlewares: noStore, MaxBodyBytes: 16384, Errors: []int{400, 401, 403, 404, 409, 429, 503}}
}

type serviceDevice struct {
	ID                    string     `json:"id"`
	Name                  string     `json:"name"`
	Group                 string     `json:"group"`
	SecretExpiresAt       *time.Time `json:"secretExpiresAt,omitempty"`
	PreviousSecretExpires *time.Time `json:"previousSecretExpiresAt,omitempty"`
	Revoked               *time.Time `json:"revokedAt,omitempty"`
	LastSeen              *time.Time `json:"lastSeenAt,omitempty"`
}
type deviceBindInput struct {
	Body struct {
		Name  string `json:"name" pattern:"^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$"`
		Group string `json:"group" pattern:"^[a-z0-9][a-z0-9_-]{0,62}$"`
	}
}
type deviceBindOutput struct {
	Body struct {
		Device serviceDevice `json:"device"`
		Secret string        `json:"secret" doc:"一次性设备凭据，仅在本机保存"`
	}
}
type devicesOutput struct {
	Body struct {
		Items []serviceDevice `json:"items"`
	}
}
type deviceSecretRotateInput struct {
	ID             string `path:"id" format:"uuid"`
	IdempotencyKey string `header:"Idempotency-Key" required:"true" pattern:"^[A-Za-z0-9._:-]{16,128}$" minLength:"16" maxLength:"128" doc:"断线重试时复用；相同请求会返回同一个新凭据"`
}
type deviceSecretRotateOutput struct {
	Body struct {
		Device serviceDevice `json:"device"`
		Secret string        `json:"secret" doc:"新的一次性设备凭据，仅本次响应返回"`
	}
}
type serviceIDInput struct {
	ID string `path:"id" format:"uuid"`
}
type serviceDeviceInput struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
}
type serviceRequest struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
	ID           string `path:"id" format:"uuid"`
}
type serviceActor struct{ account, device, group string }
type serviceOK struct {
	Body struct {
		OK bool `json:"ok"`
	}
}
type serviceInfo struct {
	ID               string   `json:"id"`
	Group            string   `json:"group"`
	Name             string   `json:"name"`
	Provider         string   `json:"providerId"`
	Preset           string   `json:"preset"`
	SigningKeyID     string   `json:"signingKeyId,omitempty"`
	LineageRootID    string   `json:"lineageRootId,omitempty"`
	LineageKeyIDs    []string `json:"lineageKeyIds,omitempty"`
	AndroidPackageID string   `json:"androidPackageId,omitempty"`
	Online           bool     `json:"online"`
}
type serviceAddInput struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
	Body         struct {
		Name             string   `json:"name" pattern:"^[a-z0-9][a-z0-9._-]{0,62}$"`
		Group            string   `json:"group" pattern:"^[a-z0-9][a-z0-9_-]{0,62}$"`
		Preset           string   `json:"preset" enum:"command,android-sign,apple-sign,apple-notarize"`
		SigningKeyID     string   `json:"signingKeyId,omitempty" format:"uuid"`
		AndroidPackageID string   `json:"androidPackageId,omitempty" pattern:"^[A-Za-z][A-Za-z0-9_]*([.][A-Za-z][A-Za-z0-9_]*)+$"`
		Allowed          []string `json:"allowedDevices,omitempty" maxItems:"64"`
	}
}
type serviceAddOutput struct{ Body serviceInfo }
type servicesOutput struct {
	Body struct {
		Items []serviceInfo `json:"items"`
	}
}

func serviceDenied() *apierr.Error {
	return apierr.New(http.StatusForbidden, apierr.CodeForbidden, "设备未绑定、已撤销或不在授权组内")
}

// Device rows are always locked in sorted ID order before service/job rows.
// This is shared by call, fetch and revocation paths so concurrent lifecycle
// changes serialize without acquiring the same row classes in opposite order.
func lockServiceDevices(ctx context.Context, tx pgx.Tx, deviceIDs ...string) error {
	ids := append([]string(nil), deviceIDs...)
	sort.Strings(ids)
	previous := ""
	for _, id := range ids {
		if id == "" || id == previous {
			continue
		}
		var locked string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM service_devices WHERE id=$1 AND revoked_at IS NULL FOR SHARE`, id).Scan(&locked); err != nil {
			return err
		}
		previous = id
	}
	return nil
}

func hostedSigningKeyProviderIDs(ctx context.Context, tx pgx.Tx, actor serviceActor, keyIDs ...string) ([]string, error) {
	validIDs := make([]string, 0, len(keyIDs))
	for _, keyID := range keyIDs {
		if uuidPattern.MatchString(keyID) {
			validIDs = append(validIDs, keyID)
		}
	}
	if len(validIDs) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT provider_id::text FROM service_signing_keys
		WHERE account_id=$1 AND group_name=$2 AND id=ANY($3::uuid[])
		AND custody_mode='hive_encrypted' AND revoked_at IS NULL ORDER BY provider_id`,
		actor.account, actor.group, validIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	providers := make([]string, 0)
	for rows.Next() {
		var providerID string
		if err := rows.Scan(&providerID); err != nil {
			return nil, err
		}
		providers = append(providers, providerID)
	}
	return providers, rows.Err()
}

func (s *serviceAPI) actor(ctx context.Context, secret, scope string) (serviceActor, error) {
	var actor serviceActor
	if e := requireScope(ctx, scope); e != nil {
		return actor, e
	}
	return s.deviceActor(ctx, secret)
}

func (s *serviceAPI) listActor(ctx context.Context, secret string) (serviceActor, error) {
	var actor serviceActor
	snap, err := requireSession(ctx)
	if err != nil {
		return actor, err
	}
	if !snap.HasScope(serviceUse) && !snap.HasScope(serviceManage) {
		return actor, apierr.New(http.StatusForbidden, apierr.CodeForbidden, "此令牌没有该操作的权限").
			WithHint("需要 services:use 或 services:manage").
			WithAction("请新建包含 services:use 或 services:manage 的令牌")
	}
	return s.deviceActor(ctx, secret)
}

func (s *serviceAPI) deviceActor(ctx context.Context, secret string) (serviceActor, error) {
	var actor serviceActor
	snap, _ := SessionFromContext(ctx)
	actor.account = snap.AccountID
	err := s.pool.QueryRow(ctx, `SELECT id::text,group_name FROM service_devices
		WHERE account_id=$1 AND revoked_at IS NULL AND
			((secret_hash=$2 AND secret_expires_at>now()) OR
			 (previous_secret_hash=$2 AND previous_secret_expires_at>now()))`, actor.account, hashSecret(secret)).Scan(&actor.device, &actor.group)
	if isNoRows(err) {
		return actor, serviceDenied()
	}
	if err != nil {
		return actor, databaseError(err)
	}
	return actor, nil
}

func (s *serviceAPI) write(ctx context.Context, event, summary string, change func(pgx.Tx) (string, error)) error {
	return s.writeWithAuditMeta(ctx, event, summary, nil, change)
}

func (s *serviceAPI) writeWithAuditMeta(ctx context.Context, event, summary string, meta map[string]any, change func(pgx.Tx) (string, error)) error {
	return s.writeWithAuditMetaReplay(ctx, event, summary, meta, nil, change)
}

// writeWithAuditMetaReplay keeps idempotent retries inside the same row-locking
// transaction while suppressing a duplicate audit event for an already-created
// job. A nil replay predicate retains the usual write-and-audit behavior.
func (s *serviceAPI) writeWithAuditMetaReplay(ctx context.Context, event, summary string, meta map[string]any, isReplay func() bool, change func(pgx.Tx) (string, error)) error {
	snap, _ := SessionFromContext(ctx)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		id, err := change(tx)
		if err != nil {
			return err
		}
		if isReplay != nil && isReplay() {
			return nil
		}
		return audit.Insert(ctx, sqlcgen.New(tx), audit.Event{AccountID: &snap.AccountID, ActorName: snap.Account.Username, EventType: event, Summary: summary, TargetKind: "service", TargetID: &id, IP: requestMetaFrom(ctx).IP, Meta: meta})
	})
	if err == nil {
		return nil
	}
	if e, ok := err.(*apierr.Error); ok {
		return e
	}
	if isNoRows(err) {
		return notFoundError("设备、服务或任务不存在，或无权操作")
	}
	if _, dup := uniqueViolation(err); dup {
		return conflictError("此名称已被占用，请先停用旧注册或更换名称")
	}
	return internalError(s.logger, "private service write", err)
}

func (s *serviceAPI) bind(ctx context.Context, in *deviceBindInput) (*deviceBindOutput, error) {
	if e := requireScope(ctx, serviceManage); e != nil {
		return nil, e
	}
	snap, _ := SessionFromContext(ctx)
	secret, err := newOpaqueToken(32)
	if err != nil {
		return nil, databaseError(err)
	}
	out := new(deviceBindOutput)
	d := &out.Body.Device
	d.Name, d.Group, out.Body.Secret = in.Body.Name, in.Body.Group, secret
	err = s.write(ctx, "service.device.bind", "绑定内部服务设备", func(tx pgx.Tx) (string, error) {
		e := tx.QueryRow(ctx, `INSERT INTO service_devices(account_id,name,group_name,secret_hash) VALUES ($1,$2,$3,$4) RETURNING id::text,secret_expires_at`, snap.AccountID, d.Name, d.Group, hashSecret(secret)).Scan(&d.ID, &d.SecretExpiresAt)
		return d.ID, e
	})
	return out, err
}

func (s *serviceAPI) devices(ctx context.Context, _ *struct{}) (*devicesOutput, error) {
	if e := requireScope(ctx, serviceManage); e != nil {
		return nil, e
	}
	snap, _ := SessionFromContext(ctx)
	rows, err := s.pool.Query(ctx, `SELECT id::text,name,group_name,secret_expires_at,previous_secret_expires_at,revoked_at,last_seen_at FROM service_devices WHERE account_id=$1 ORDER BY created_at DESC`, snap.AccountID)
	if err != nil {
		return nil, databaseError(err)
	}
	out := new(devicesOutput)
	out.Body.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[serviceDevice])
	if err != nil {
		return nil, databaseError(err)
	}
	return out, nil
}

func (s *serviceAPI) rotateDeviceSecret(ctx context.Context, in *deviceSecretRotateInput) (*deviceSecretRotateOutput, error) {
	if err := requireScope(ctx, serviceManage); err != nil {
		return nil, err
	}
	snap, _ := SessionFromContext(ctx)
	if !serviceIdempotencyKeyPattern.MatchString(in.IdempotencyKey) {
		return nil, validationError("Idempotency-Key 格式无效", "header.Idempotency-Key")
	}
	if strings.TrimSpace(s.cfg.AuthSecret) == "" {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "Hive 尚未配置设备凭据派生密钥")
	}
	out := new(deviceSecretRotateOutput)
	rotationKeyHash := hashSecret(in.IdempotencyKey)
	secret := deriveServiceDeviceCredential(s.cfg.AuthSecret, in.ID, in.IdempotencyKey)
	replayed := false
	err := s.writeWithAuditMetaReplay(ctx, "service.device.secret.rotate", "轮换内部服务设备凭据", map[string]any{"deviceId": in.ID}, func() bool { return replayed }, func(tx pgx.Tx) (string, error) {
		var name, group, storedKeyHash string
		var currentSecretHash string
		var currentSecretExpires, previousSecretExpires *time.Time
		if err := tx.QueryRow(ctx, `SELECT name,group_name,secret_hash,secret_expires_at,previous_secret_expires_at,COALESCE(credential_rotation_key_hash,'')
			FROM service_devices WHERE id=$1 AND account_id=$2 AND revoked_at IS NULL FOR UPDATE`,
			in.ID, snap.AccountID).Scan(&name, &group, &currentSecretHash, &currentSecretExpires, &previousSecretExpires, &storedKeyHash); err != nil {
			return "", err
		}
		if storedKeyHash == rotationKeyHash {
			if !hmac.Equal([]byte(currentSecretHash), []byte(hashSecret(secret))) {
				return "", conflictError("凭据轮换密钥已使用，但当前 Hive 配置无法复算凭据；请等待过渡期结束后重新轮换")
			}
			out.Body.Device = serviceDevice{ID: in.ID, Name: name, Group: group, SecretExpiresAt: currentSecretExpires, PreviousSecretExpires: previousSecretExpires}
			out.Body.Secret = secret
			replayed = true
			return in.ID, nil
		}
		if previousSecretExpires != nil && previousSecretExpires.After(time.Now()) {
			return "", conflictError("另一项设备凭据轮换仍在一小时安全过渡期内；请用原 Idempotency-Key 重试或等待过渡期结束")
		}
		if err := tx.QueryRow(ctx, `UPDATE service_devices
			SET previous_secret_hash=secret_hash,previous_secret_expires_at=now()+interval '1 hour',
				secret_hash=$3,secret_expires_at=now()+interval '90 days',credential_rotation_key_hash=$4
			WHERE id=$1 AND account_id=$2 AND revoked_at IS NULL
			RETURNING secret_expires_at,previous_secret_expires_at`,
			in.ID, snap.AccountID, hashSecret(secret), rotationKeyHash).Scan(&currentSecretExpires, &previousSecretExpires); err != nil {
			return "", err
		}
		out.Body.Device = serviceDevice{ID: in.ID, Name: name, Group: group, SecretExpiresAt: currentSecretExpires, PreviousSecretExpires: previousSecretExpires}
		out.Body.Secret = secret
		return in.ID, nil
	})
	if err != nil {
		return nil, s.serviceWriteError("rotate private service device credential", err)
	}
	return out, nil
}

func deriveServiceDeviceCredential(authSecret, deviceID, idempotencyKey string) string {
	mac := hmac.New(sha256.New, []byte(authSecret))
	_, _ = mac.Write([]byte("hive-service-device-credential-v1\x00" + deviceID + "\x00" + idempotencyKey))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *serviceAPI) revoke(ctx context.Context, in *serviceIDInput) (*serviceOK, error) {
	if e := requireScope(ctx, serviceManage); e != nil {
		return nil, e
	}
	snap, _ := SessionFromContext(ctx)
	type cancelledServiceJob struct{ jobID, providerID string }
	var cancelledJobs []cancelledServiceJob
	err := s.write(ctx, "service.device.revoke", "撤销内部服务设备", func(tx pgx.Tx) (string, error) {
		var lockedDevice string
		if e := tx.QueryRow(ctx, `SELECT id::text FROM service_devices WHERE id=$1 AND account_id=$2 AND revoked_at IS NULL FOR UPDATE`, in.ID, snap.AccountID).Scan(&lockedDevice); e != nil {
			return "", e
		}
		serviceRows, e := tx.Query(ctx, `SELECT p.id::text FROM private_services p
			WHERE p.removed_at IS NULL AND (p.provider_id=$1 OR EXISTS(
				SELECT 1 FROM service_signing_keys k WHERE k.provider_id=$1 AND
					(k.id=p.signing_key_id OR k.id=p.lineage_root_id OR k.id=ANY(p.lineage_key_ids))))
			ORDER BY p.id FOR UPDATE OF p`, in.ID)
		if e != nil {
			return "", e
		}
		serviceIDs := make([]string, 0)
		for serviceRows.Next() {
			var serviceID string
			if e := serviceRows.Scan(&serviceID); e != nil {
				serviceRows.Close()
				return "", e
			}
			serviceIDs = append(serviceIDs, serviceID)
		}
		if e := serviceRows.Err(); e != nil {
			serviceRows.Close()
			return "", e
		}
		serviceRows.Close()
		rows, e := tx.Query(ctx, `SELECT j.id::text,p.provider_id::text FROM service_jobs j JOIN private_services p ON p.id=j.service_id
			WHERE (j.caller_id=$1 OR p.id::text=ANY($2::text[])) AND j.finished_at IS NULL ORDER BY j.id FOR UPDATE OF j`, in.ID, serviceIDs)
		if e != nil {
			return "", e
		}
		for rows.Next() {
			var job cancelledServiceJob
			if e := rows.Scan(&job.jobID, &job.providerID); e != nil {
				rows.Close()
				return "", e
			}
			cancelledJobs = append(cancelledJobs, job)
		}
		if e := rows.Err(); e != nil {
			rows.Close()
			return "", e
		}
		rows.Close()
		if e := tx.QueryRow(ctx, `UPDATE service_devices SET revoked_at=now() WHERE id=$1 AND account_id=$2 AND revoked_at IS NULL RETURNING id::text`, in.ID, snap.AccountID).Scan(&in.ID); e != nil {
			return "", e
		}
		if _, e := tx.Exec(ctx, `UPDATE private_services SET removed_at=now() WHERE id::text=ANY($1::text[]) AND removed_at IS NULL`, serviceIDs); e != nil {
			return "", e
		}
		if _, e := tx.Exec(ctx, `UPDATE service_transfers SET failure='unavailable'
			WHERE requester_id=$1 AND completed_at IS NULL AND failure=''`, in.ID); e != nil {
			return "", e
		}
		if _, e := tx.Exec(ctx, `UPDATE service_signing_keys SET revoked_at=now(),
				custody_mode='local_only',custody_blob_enc=NULL,custody_meta_enc=NULL,custody_sha256=NULL,custody_updated_at=NULL
				WHERE provider_id=$1 AND revoked_at IS NULL`, in.ID); e != nil {
			return "", e
		}
		_, e = tx.Exec(ctx, `UPDATE service_jobs SET state='failed',failure='revoked',finished_at=now(),
				execution_lease_hash=NULL,execution_lease_owner_hash=NULL,execution_lease_expires_at=NULL,
				callback_status=CASE WHEN callback_status='armed' THEN 'pending' ELSE callback_status END,
				callback_next_attempt_at=CASE WHEN callback_status='armed' THEN now() ELSE callback_next_attempt_at END
			WHERE (caller_id=$1 OR service_id::text=ANY($2::text[])) AND finished_at IS NULL`, in.ID, serviceIDs)
		return in.ID, e
	})
	out := new(serviceOK)
	if err == nil {
		for _, job := range cancelledJobs {
			if job.providerID != in.ID {
				s.hub.publish(job.providerID, serviceEvent{Type: "cancel", JobID: job.jobID})
			}
		}
		s.hub.disconnect(in.ID)
		if len(cancelledJobs) > 0 {
			s.notifyCallbackDispatch()
		}
		out.Body.OK = true
	}
	return out, err
}

func (s *serviceAPI) add(ctx context.Context, in *serviceAddInput) (*serviceAddOutput, error) {
	a, err := s.actor(ctx, in.DeviceSecret, serviceManage)
	if err != nil {
		return nil, err
	}
	b := in.Body
	b.AndroidPackageID = strings.TrimSpace(b.AndroidPackageID)
	if a.group != b.Group {
		return nil, serviceDenied()
	}
	if b.Allowed == nil {
		b.Allowed = []string{}
	}
	if len(b.Allowed) == 0 {
		return nil, validationError("服务须明确指定允许调用的设备", "body.allowedDevices")
	}
	if b.Preset == "command" && b.SigningKeyID != "" {
		return nil, validationError("command 预设不接受签名密钥", "body.signingKeyId")
	}
	if b.Preset != "command" && b.SigningKeyID == "" {
		return nil, validationError("签名预设必须绑定本机已登记的密钥", "body.signingKeyId")
	}
	if b.Preset == "android-sign" && !androidPackageIDPattern.MatchString(b.AndroidPackageID) {
		return nil, validationError("Android 签名服务必须绑定有效的应用包名", "body.androidPackageId")
	}
	if b.Preset != "android-sign" && b.AndroidPackageID != "" {
		return nil, validationError("Android 应用包名只适用于 android-sign 服务", "body.androidPackageId")
	}
	out := new(serviceAddOutput)
	v := &out.Body
	v.Name, v.Group, v.Preset, v.Provider, v.AndroidPackageID = b.Name, a.group, b.Preset, a.device, b.AndroidPackageID
	err = s.write(ctx, "service.add", "注册内部服务", func(tx pgx.Tx) (string, error) {
		deviceIDs := append(append([]string(nil), b.Allowed...), a.device)
		if b.SigningKeyID != "" {
			keyProviders, err := hostedSigningKeyProviderIDs(ctx, tx, a, b.SigningKeyID)
			if err != nil {
				return "", err
			}
			deviceIDs = append(deviceIDs, keyProviders...)
		}
		if e := lockServiceDevices(ctx, tx, deviceIDs...); e != nil {
			if isNoRows(e) {
				return "", validationError("允许列表须为本组不重复的有效设备 ID", "body.allowedDevices")
			}
			return "", e
		}
		if b.SigningKeyID != "" {
			if e := validateServiceSigningKey(ctx, tx, a, b.Preset, b.SigningKeyID); e != nil {
				return "", e
			}
		}
		var n int
		if e := tx.QueryRow(ctx, `SELECT count(*) FROM service_devices WHERE account_id=$1 AND group_name=$2 AND revoked_at IS NULL AND id::text=ANY($3::text[])`, a.account, a.group, b.Allowed).Scan(&n); e != nil {
			return "", e
		}
		if n != len(b.Allowed) {
			return "", validationError("允许列表须为本组不重复的有效设备 ID", "body.allowedDevices")
		}
		e := tx.QueryRow(ctx, `INSERT INTO private_services(account_id,group_name,provider_id,name,preset,allowed_devices,signing_key_id,android_package_id)
 SELECT account_id,group_name,id,$2,$3,$4,$5,$6 FROM service_devices WHERE id=$1 AND revoked_at IS NULL FOR SHARE RETURNING id::text`,
			a.device, b.Name, b.Preset, b.Allowed, nullableString(b.SigningKeyID), nullableString(b.AndroidPackageID)).Scan(&v.ID)
		return v.ID, e
	})
	return out, err
}

func (s *serviceAPI) list(ctx context.Context, in *serviceDeviceInput) (*servicesOutput, error) {
	a, err := s.listActor(ctx, in.DeviceSecret)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT p.id::text,p.group_name,p.name,p.provider_id::text,p.preset,
		COALESCE(p.signing_key_id::text,''),COALESCE(p.lineage_root_id::text,''),COALESCE(p.lineage_key_ids,'{}'::uuid[]),
		COALESCE(p.android_package_id,''),false FROM private_services p
 JOIN service_devices caller ON caller.id=$3 AND caller.account_id=p.account_id AND caller.group_name=p.group_name AND caller.revoked_at IS NULL
 JOIN service_devices provider ON provider.id=p.provider_id AND provider.revoked_at IS NULL
 WHERE p.account_id=$1 AND p.group_name=$2 AND p.removed_at IS NULL
	AND (caller.id::text=ANY(p.allowed_devices) OR p.provider_id=caller.id)
	AND (p.preset<>'android-sign' OR p.android_package_id IS NOT NULL)
	AND (p.preset='command' OR EXISTS(
		SELECT 1 FROM service_signing_keys k WHERE k.id=p.signing_key_id AND k.account_id=p.account_id AND k.group_name=p.group_name
		AND (k.provider_id=p.provider_id OR k.custody_mode='hive_encrypted') AND k.revoked_at IS NULL AND (k.valid_until IS NULL OR k.valid_until>now())
		AND k.kind=CASE WHEN p.preset='android-sign' THEN 'android' ELSE 'apple' END
		AND (p.preset<>'apple-notarize' OR k.notarization_configured)))
	AND (p.lineage_root_id IS NULL OR EXISTS(
		SELECT 1 FROM service_signing_keys root WHERE root.id=p.lineage_root_id AND root.account_id=p.account_id AND root.group_name=p.group_name
		AND (root.provider_id=p.provider_id OR root.custody_mode='hive_encrypted') AND root.kind='android' AND root.revoked_at IS NULL))
	AND NOT EXISTS (
		SELECT 1 FROM unnest(p.lineage_key_ids) lineage(key_id)
		LEFT JOIN service_signing_keys historical ON historical.id=lineage.key_id AND historical.account_id=p.account_id
			AND historical.group_name=p.group_name AND (historical.provider_id=p.provider_id OR historical.custody_mode='hive_encrypted')
		WHERE historical.id IS NULL OR historical.kind<>'android' OR historical.revoked_at IS NOT NULL)
	ORDER BY p.name`, a.account, a.group, a.device)
	if err != nil {
		return nil, databaseError(err)
	}
	out := new(servicesOutput)
	out.Body.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[serviceInfo])
	if err != nil {
		return nil, databaseError(err)
	}
	for i := range out.Body.Items {
		v := &out.Body.Items[i]
		v.Online = s.hub.online(v.Provider)
	}
	return out, nil
}

func (s *serviceAPI) remove(ctx context.Context, in *serviceRequest) (*serviceOK, error) {
	a, err := s.actor(ctx, in.DeviceSecret, serviceManage)
	if err != nil {
		return nil, err
	}
	var activeJobs []string
	var providerID string
	err = s.write(ctx, "service.remove", "停用内部服务", func(tx pgx.Tx) (string, error) {
		if e := lockServiceDevices(ctx, tx, a.device); e != nil {
			return "", e
		}
		if e := tx.QueryRow(ctx, `SELECT provider_id::text FROM private_services WHERE id=$1 AND provider_id=$2 AND removed_at IS NULL FOR UPDATE`, in.ID, a.device).Scan(&providerID); e != nil {
			return "", e
		}
		rows, e := tx.Query(ctx, `SELECT id::text FROM service_jobs WHERE service_id=$1 AND finished_at IS NULL FOR UPDATE`, in.ID)
		if e != nil {
			return "", e
		}
		for rows.Next() {
			var jobID string
			if e := rows.Scan(&jobID); e != nil {
				rows.Close()
				return "", e
			}
			activeJobs = append(activeJobs, jobID)
		}
		if e := rows.Err(); e != nil {
			rows.Close()
			return "", e
		}
		rows.Close()
		if e := tx.QueryRow(ctx, `UPDATE private_services SET removed_at=now() WHERE id=$1 AND provider_id=$2 AND removed_at IS NULL RETURNING id::text`, in.ID, a.device).Scan(&in.ID); e != nil {
			return "", e
		}
		_, e = tx.Exec(ctx, `UPDATE service_jobs SET state='failed',failure='removed',finished_at=now(),
				execution_lease_hash=NULL,execution_lease_owner_hash=NULL,execution_lease_expires_at=NULL,
				callback_status=CASE WHEN callback_status='armed' THEN 'pending' ELSE callback_status END,
				callback_next_attempt_at=CASE WHEN callback_status='armed' THEN now() ELSE callback_next_attempt_at END
			WHERE service_id=$1 AND finished_at IS NULL`, in.ID)
		return in.ID, e
	})
	if err == nil {
		for _, jobID := range activeJobs {
			s.hub.clearLeaseToken(providerID, jobID)
			s.hub.publish(providerID, serviceEvent{Type: "cancel", JobID: jobID})
		}
		s.hub.disconnectService(in.ID)
		_, _ = s.pool.Exec(ctx, `UPDATE service_transfers t SET failure='unavailable'
			FROM service_jobs j WHERE t.job_id=j.id AND j.service_id=$1 AND t.completed_at IS NULL`, in.ID)
		if len(activeJobs) > 0 {
			s.notifyCallbackDispatch()
		}
	}
	out := new(serviceOK)
	out.Body.OK = err == nil
	return out, err
}
