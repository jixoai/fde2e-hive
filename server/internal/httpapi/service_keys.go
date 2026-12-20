package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

const (
	serviceSigningCustodyMaxRawBytes  = 512 << 10
	serviceSigningCustodyMaxBodyBytes = 1 << 20
)

var serviceSigningAliasPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

type serviceSigningKey struct {
	ID                     string     `json:"id"`
	Name                   string     `json:"name"`
	Group                  string     `json:"group"`
	ProviderID             string     `json:"providerId"`
	Kind                   string     `json:"kind"`
	Fingerprint            string     `json:"fingerprint"`
	FingerprintAlgorithm   string     `json:"fingerprintAlgorithm"`
	ValidUntil             *time.Time `json:"validUntil"`
	NotarizationConfigured bool       `json:"notarizationConfigured"`
	CustodyMode            string     `json:"custodyMode"`
	CustodyUpdatedAt       *time.Time `json:"custodyUpdatedAt,omitempty"`
	CreatedAt              time.Time  `json:"createdAt"`
	RevokedAt              *time.Time `json:"revokedAt,omitempty"`
}

type serviceSigningKeyInput struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
	Body         struct {
		Name                   string     `json:"name" pattern:"^[a-z0-9][a-z0-9._-]{0,62}$"`
		Kind                   string     `json:"kind" enum:"android,apple"`
		Fingerprint            string     `json:"fingerprint" pattern:"^[0-9a-fA-F]{64}$" minLength:"64" maxLength:"64"`
		FingerprintAlgorithm   string     `json:"fingerprintAlgorithm" enum:"sha256"`
		ValidUntil             *time.Time `json:"validUntil" required:"true" format:"date-time"`
		NotarizationConfigured bool       `json:"notarizationConfigured,omitempty"`
	}
}

type serviceSigningKeyOutput struct {
	Body serviceSigningKey
}

type serviceSigningKeysOutput struct {
	Body struct {
		Items []serviceSigningKey `json:"items"`
	}
}

type serviceSigningKeyPathInput struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
	ID           string `path:"id" format:"uuid"`
}

type serviceSigningKeyCustodyUploadInput struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
	ID           string `path:"id" format:"uuid"`
	Body         struct {
		PKCS12Base64  string `json:"pkcs12Base64" required:"true" doc:"受口令保护的 PKCS#12 证书库 base64 编码（解码后上限 512 KiB）"`
		Password      string `json:"password" required:"true" maxLength:"4096" doc:"PKCS#12 解锁口令；服务端使用绑定 AAD 的 AES-256-GCM 加密存储"`
		Alias         string `json:"alias,omitempty" maxLength:"64" doc:"Android 密钥库别名"`
		Identity      string `json:"identity,omitempty" maxLength:"256" doc:"可选 Apple 代码签名身份描述"`
		NotaryProfile string `json:"notaryProfile,omitempty" maxLength:"128" doc:"可选 Apple 公证 profile 名称"`
	}
}

type serviceSigningKeyCustodyUploadOutput struct {
	Body struct {
		KeyID            string    `json:"keyId"`
		CustodyMode      string    `json:"custodyMode"`
		CustodySHA256    string    `json:"custodySha256"`
		CustodyUpdatedAt time.Time `json:"custodyUpdatedAt"`
	}
}

type serviceSigningKeyCustodyPullOutput struct {
	Body struct {
		Key           serviceSigningKey `json:"key"`
		PKCS12Base64  string            `json:"pkcs12Base64"`
		Password      string            `json:"password"`
		Alias         string            `json:"alias,omitempty"`
		Identity      string            `json:"identity,omitempty"`
		NotaryProfile string            `json:"notaryProfile,omitempty"`
		CustodySHA256 string            `json:"custodySha256"`
	}
}

type signingKeyCustodyBlob struct {
	PKCS12Base64 string `json:"pkcs12Base64"`
	Password     string `json:"password"`
}

type signingKeyCustodyMeta struct {
	Alias         string `json:"alias,omitempty"`
	Identity      string `json:"identity,omitempty"`
	NotaryProfile string `json:"notaryProfile,omitempty"`
}

func (s *serviceAPI) signingCustodyKey() ([]byte, error) {
	if s.signingCustodyKeyErr != nil {
		return nil, s.signingCustodyKeyErr
	}
	if len(s.signingCustodyKeys) == 0 {
		return nil, fmt.Errorf("signing custody encryption key is not configured")
	}
	return s.signingCustodyKeys[0], nil
}

func deriveServiceSigningCustodyKeys(cfg Config) ([][]byte, error) {
	if len(cfg.ServiceSigningCustodyPreviousKeys) > 0 && strings.TrimSpace(cfg.ServiceSigningCustodyKey) == "" {
		return nil, fmt.Errorf("HIVE_SIGNING_CUSTODY_PREVIOUS_KEYS requires HIVE_SIGNING_CUSTODY_KEY")
	}
	secrets := make([]string, 0, 2+len(cfg.ServiceSigningCustodyPreviousKeys))
	if key := strings.TrimSpace(cfg.ServiceSigningCustodyKey); key != "" {
		secrets = append(secrets, key)
	}
	for _, key := range cfg.ServiceSigningCustodyPreviousKeys {
		if key = strings.TrimSpace(key); key != "" {
			secrets = append(secrets, key)
		}
	}
	if key := strings.TrimSpace(cfg.AuthSecret); key != "" {
		secrets = append(secrets, key)
	}
	keys := make([][]byte, 0, len(secrets))
	seen := make(map[string]struct{}, len(secrets))
	for _, secret := range secrets {
		if _, exists := seen[secret]; exists {
			continue
		}
		key, err := endpointcrypto.DeriveKey(secret)
		if err != nil {
			return nil, fmt.Errorf("derive signing custody key: %w", err)
		}
		keys = append(keys, key)
		seen[secret] = struct{}{}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("signing custody encryption key is not configured")
	}
	return keys, nil
}

func decryptSigningCustody(keys [][]byte, ciphertext, aad []byte) ([]byte, int, error) {
	var lastErr error
	for index, key := range keys {
		plaintext, err := endpointcrypto.Decrypt(key, ciphertext, aad)
		if err == nil {
			return plaintext, index, nil
		}
		lastErr = err
	}
	return nil, -1, lastErr
}

func signingKeyCustodyBlobAAD(accountID, groupName, keyID, kind, fingerprint string) []byte {
	return []byte("service-signing-custody-blob\x00" + accountID + "\x00" + groupName + "\x00" + keyID + "\x00" + kind + "\x00" + strings.ToLower(fingerprint))
}

func signingKeyCustodyMetaAAD(accountID, groupName, keyID, kind, fingerprint string) []byte {
	return []byte("service-signing-custody-meta\x00" + accountID + "\x00" + groupName + "\x00" + keyID + "\x00" + kind + "\x00" + strings.ToLower(fingerprint))
}

type serviceSigningKeyRotateInput struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
	ID           string `path:"id" format:"uuid"`
	Body         struct {
		PreviousKeyID            string   `json:"previousKeyId" required:"true" format:"uuid"`
		SigningKeyID             string   `json:"signingKeyId" required:"true" format:"uuid"`
		AndroidRotationMode      string   `json:"androidRotationMode,omitempty" enum:"lineage,new-package"`
		AndroidLineageKeyIDs     []string `json:"androidLineageKeyIds,omitempty" minItems:"0" maxItems:"32"`
		PreviousAndroidPackageID string   `json:"previousAndroidPackageId,omitempty" pattern:"^[A-Za-z][A-Za-z0-9_]*([.][A-Za-z][A-Za-z0-9_]*)+$"`
		AndroidPackageID         string   `json:"androidPackageId,omitempty" pattern:"^[A-Za-z][A-Za-z0-9_]*([.][A-Za-z][A-Za-z0-9_]*)+$"`
	}
}

func (s *serviceAPI) addSigningKey(ctx context.Context, in *serviceSigningKeyInput) (*serviceSigningKeyOutput, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceManage)
	if err != nil {
		return nil, err
	}
	b := in.Body
	b.Name = strings.TrimSpace(b.Name)
	b.Fingerprint = strings.ToLower(strings.TrimSpace(b.Fingerprint))
	b.FingerprintAlgorithm = strings.ToLower(strings.TrimSpace(b.FingerprintAlgorithm))
	if b.Name == "" || len(b.Name) > 63 || b.Fingerprint == "" {
		return nil, validationError("密钥名称和证书指纹不能为空", "body.name")
	}
	if b.FingerprintAlgorithm != "sha256" || len(b.Fingerprint) != 64 {
		return nil, validationError("密钥证书指纹必须是 64 位 sha256", "body.fingerprint")
	}
	if b.ValidUntil == nil {
		return nil, validationError("证书有效期不能为空", "body.validUntil")
	}
	if !b.ValidUntil.After(time.Now()) {
		return nil, validationError("密钥有效期必须晚于当前时间", "body.validUntil")
	}
	if b.Kind != "apple" && b.NotarizationConfigured {
		return nil, validationError("只有 Apple 密钥可以声明公证配置", "body.notarizationConfigured")
	}
	var out serviceSigningKeyOutput
	err = s.write(ctx, "service.key.register", "登记提供端签名密钥元数据", func(tx pgx.Tx) (string, error) {
		if err := lockServiceDevices(ctx, tx, actor.device); err != nil {
			return "", err
		}
		var duplicateFingerprint bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM service_signing_keys
			WHERE account_id=$1 AND group_name=$2 AND provider_id=$3 AND fingerprint=$4 AND revoked_at IS NULL)`,
			actor.account, actor.group, actor.device, b.Fingerprint).Scan(&duplicateFingerprint); err != nil {
			return "", err
		}
		if duplicateFingerprint {
			return "", conflictError("提供端已经登记此证书指纹")
		}
		key := &out.Body
		err := tx.QueryRow(ctx, `INSERT INTO service_signing_keys(account_id,group_name,provider_id,name,kind,fingerprint_algorithm,fingerprint,valid_until,notarization_configured)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			RETURNING id::text,name,group_name,provider_id::text,kind,fingerprint,fingerprint_algorithm,valid_until,notarization_configured,custody_mode,custody_updated_at,created_at,revoked_at`,
			actor.account, actor.group, actor.device, b.Name, b.Kind, b.FingerprintAlgorithm, b.Fingerprint, b.ValidUntil, b.NotarizationConfigured).
			Scan(&key.ID, &key.Name, &key.Group, &key.ProviderID, &key.Kind, &key.Fingerprint, &key.FingerprintAlgorithm, &key.ValidUntil, &key.NotarizationConfigured, &key.CustodyMode, &key.CustodyUpdatedAt, &key.CreatedAt, &key.RevokedAt)
		return key.ID, err
	})
	if err != nil {
		if _, duplicate := uniqueViolation(err); duplicate {
			return nil, conflictError("提供端已登记此证书指纹或密钥名称")
		}
		return nil, err
	}
	return &out, nil
}

func (s *serviceAPI) inspectSigningKey(ctx context.Context, in *serviceSigningKeyPathInput) (*serviceSigningKeyOutput, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceManage)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text,name,group_name,provider_id::text,kind,fingerprint,fingerprint_algorithm,valid_until,notarization_configured,custody_mode,custody_updated_at,created_at,revoked_at
		FROM service_signing_keys WHERE account_id=$1 AND group_name=$2 AND id=$3`, actor.account, actor.group, in.ID)
	if err != nil {
		return nil, databaseError(err)
	}
	key, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[serviceSigningKey])
	if isNoRows(err) {
		return nil, notFoundError("密钥不存在或无权查看")
	}
	if err != nil {
		return nil, databaseError(err)
	}
	return &serviceSigningKeyOutput{Body: key}, nil
}

func (s *serviceAPI) listSigningKeys(ctx context.Context, in *serviceDeviceInput) (*serviceSigningKeysOutput, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceManage)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text,name,group_name,provider_id::text,kind,fingerprint,fingerprint_algorithm,valid_until,notarization_configured,custody_mode,custody_updated_at,created_at,revoked_at
		FROM service_signing_keys WHERE account_id=$1 AND group_name=$2 ORDER BY created_at DESC,id`, actor.account, actor.group)
	if err != nil {
		return nil, databaseError(err)
	}
	out := new(serviceSigningKeysOutput)
	out.Body.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[serviceSigningKey])
	if err != nil {
		return nil, databaseError(err)
	}
	return out, nil
}

func (s *serviceAPI) revokeSigningKey(ctx context.Context, in *serviceSigningKeyPathInput) (*serviceOK, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceManage)
	if err != nil {
		return nil, err
	}
	err = s.write(ctx, "service.key.revoke", "撤销提供端签名密钥", func(tx pgx.Tx) (string, error) {
		var providerID string
		if err := tx.QueryRow(ctx, `SELECT provider_id::text FROM service_signing_keys
			WHERE id=$1 AND account_id=$2 AND group_name=$3 AND revoked_at IS NULL`, in.ID, actor.account, actor.group).Scan(&providerID); err != nil {
			return "", err
		}
		if providerID != actor.device {
			return "", serviceDenied()
		}
		var lockedDevice string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM service_devices WHERE id=$1 AND revoked_at IS NULL FOR UPDATE`, providerID).Scan(&lockedDevice); err != nil {
			return "", err
		}
		var keyID string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM service_signing_keys
			WHERE id=$1 AND account_id=$2 AND group_name=$3 AND provider_id=$4 AND revoked_at IS NULL FOR UPDATE`,
			in.ID, actor.account, actor.group, providerID).Scan(&keyID); err != nil {
			return "", err
		}
		var serviceID string
		err := tx.QueryRow(ctx, `SELECT id::text FROM private_services
			WHERE (signing_key_id=$1 OR lineage_root_id=$1 OR $1=ANY(lineage_key_ids)) AND removed_at IS NULL LIMIT 1`, in.ID).Scan(&serviceID)
		if err == nil {
			return "", conflictError("密钥仍被活动签名服务引用，请先轮换或停用服务")
		}
		if !isNoRows(err) {
			return "", err
		}
		_, err = tx.Exec(ctx, `UPDATE service_signing_keys SET revoked_at=now(),
			custody_mode='local_only',custody_blob_enc=NULL,custody_meta_enc=NULL,custody_sha256=NULL,custody_updated_at=NULL
			WHERE id=$1 AND revoked_at IS NULL`, in.ID)
		return in.ID, err
	})
	if err != nil {
		return nil, s.serviceWriteError("revoke signing key", err)
	}
	return &serviceOK{Body: struct {
		OK bool `json:"ok"`
	}{OK: true}}, nil
}

func (s *serviceAPI) uploadSigningKeyCustody(ctx context.Context, in *serviceSigningKeyCustodyUploadInput) (*serviceSigningKeyCustodyUploadOutput, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceManage)
	if err != nil {
		return nil, err
	}
	custodyKey, err := s.signingCustodyKey()
	if err != nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "Hive 尚未配置证书托管加密密钥，请联系管理员")
	}
	encodedP12 := strings.TrimSpace(in.Body.PKCS12Base64)
	rawP12, err := base64.StdEncoding.DecodeString(encodedP12)
	if err != nil || len(rawP12) == 0 {
		return nil, validationError("pkcs12Base64 必须是非空的合法 base64 数据", "body.pkcs12Base64")
	}
	if len(rawP12) > serviceSigningCustodyMaxRawBytes {
		return nil, validationError("托管 PKCS#12 证书库大小不得超过 512 KiB", "body.pkcs12Base64")
	}
	password := in.Body.Password
	if strings.TrimSpace(password) == "" || len(password) > 4096 || !utf8.ValidString(password) || strings.ContainsAny(password, "\x00\r\n") {
		return nil, validationError("password 必须为非空有效字符串且不超过 4 KiB，不能包含控制字符", "body.password")
	}
	alias := strings.TrimSpace(in.Body.Alias)
	identity := strings.TrimSpace(in.Body.Identity)
	notaryProfile := strings.TrimSpace(in.Body.NotaryProfile)
	if strings.ContainsAny(identity, "\x00\r\n") || len(identity) > 256 {
		return nil, validationError("identity 格式无效", "body.identity")
	}
	if strings.ContainsAny(notaryProfile, "\x00\r\n") || len(notaryProfile) > 128 {
		return nil, validationError("notaryProfile 格式无效", "body.notaryProfile")
	}

	canonicalP12 := base64.StdEncoding.EncodeToString(rawP12)
	digestBytes := sha256.Sum256(rawP12)
	custodySHA := hex.EncodeToString(digestBytes[:])
	out := new(serviceSigningKeyCustodyUploadOutput)
	auditMeta := map[string]any{"keyId": in.ID, "custodySha256": custodySHA, "bytes": len(rawP12)}

	err = s.writeWithAuditMeta(ctx, "service.key.custody.upload", "上传加密托管签名密钥", auditMeta, func(tx pgx.Tx) (string, error) {
		var providerID, kind, fingerprint string
		var validUntil time.Time
		if err := tx.QueryRow(ctx, `SELECT provider_id::text,kind,fingerprint,valid_until FROM service_signing_keys
			WHERE id=$1 AND account_id=$2 AND group_name=$3 AND revoked_at IS NULL`, in.ID, actor.account, actor.group).
			Scan(&providerID, &kind, &fingerprint, &validUntil); err != nil {
			return "", err
		}
		if providerID != actor.device {
			return "", serviceDenied()
		}
		if err := lockServiceDevices(ctx, tx, providerID); err != nil {
			return "", err
		}
		if err := tx.QueryRow(ctx, `SELECT kind,fingerprint,valid_until FROM service_signing_keys
			WHERE id=$1 AND account_id=$2 AND group_name=$3 AND provider_id=$4 AND revoked_at IS NULL FOR UPDATE`,
			in.ID, actor.account, actor.group, providerID).Scan(&kind, &fingerprint, &validUntil); err != nil {
			return "", err
		}
		if !validUntil.After(time.Now()) {
			return "", conflictError("已过期的签名密钥不允许上传托管")
		}
		if kind == "android" {
			if !serviceSigningAliasPattern.MatchString(alias) {
				return "", validationError("Android 密钥托管必须提供有效的 alias", "body.alias")
			}
			if identity != "" || notaryProfile != "" {
				return "", validationError("Android 密钥托管不接受 Apple 身份参数", "body.identity")
			}
		} else if alias != "" {
			return "", validationError("Apple 密钥托管不接受 Android alias 参数", "body.alias")
		}
		blobPlain, err := json.Marshal(signingKeyCustodyBlob{PKCS12Base64: canonicalP12, Password: password})
		if err != nil {
			return "", err
		}
		metaPlain, err := json.Marshal(signingKeyCustodyMeta{Alias: alias, Identity: identity, NotaryProfile: notaryProfile})
		if err != nil {
			return "", err
		}
		blobEnc, err := endpointcrypto.Encrypt(custodyKey, blobPlain, signingKeyCustodyBlobAAD(actor.account, actor.group, in.ID, kind, fingerprint))
		if err != nil {
			return "", err
		}
		metaEnc, err := endpointcrypto.Encrypt(custodyKey, metaPlain, signingKeyCustodyMetaAAD(actor.account, actor.group, in.ID, kind, fingerprint))
		if err != nil {
			return "", err
		}
		var updatedAt time.Time
		if err := tx.QueryRow(ctx, `UPDATE service_signing_keys SET
			custody_mode='hive_encrypted',custody_blob_enc=$2,custody_meta_enc=$3,custody_sha256=$4,custody_updated_at=now()
			WHERE id=$1 AND revoked_at IS NULL RETURNING custody_updated_at`,
			in.ID, blobEnc, metaEnc, custodySHA).Scan(&updatedAt); err != nil {
			return "", err
		}
		auditMeta["kind"] = kind
		out.Body.KeyID = in.ID
		out.Body.CustodyMode = "hive_encrypted"
		out.Body.CustodySHA256 = custodySHA
		out.Body.CustodyUpdatedAt = updatedAt
		return in.ID, nil
	})
	if err != nil {
		return nil, s.serviceWriteError("upload signing key custody", err)
	}
	return out, nil
}

func (s *serviceAPI) pullSigningKeyCustody(ctx context.Context, in *serviceSigningKeyPathInput) (*serviceSigningKeyCustodyPullOutput, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceManage)
	if err != nil {
		return nil, err
	}
	custodyKey, err := s.signingCustodyKey()
	if err != nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "Hive 尚未配置证书托管加密密钥，请联系管理员")
	}
	out := new(serviceSigningKeyCustodyPullOutput)
	auditMeta := map[string]any{"keyId": in.ID, "requesterDeviceId": actor.device}
	err = s.writeWithAuditMeta(ctx, "service.key.custody.pull", "拉取加密托管签名密钥", auditMeta, func(tx pgx.Tx) (string, error) {
		var ownerDeviceID string
		if err := tx.QueryRow(ctx, `SELECT provider_id::text FROM service_signing_keys
			WHERE id=$1 AND account_id=$2 AND group_name=$3 AND revoked_at IS NULL`,
			in.ID, actor.account, actor.group).Scan(&ownerDeviceID); err != nil {
			return "", err
		}
		if err := lockServiceDevices(ctx, tx, actor.device, ownerDeviceID); err != nil {
			return "", err
		}
		var key serviceSigningKey
		var blobEnc, metaEnc []byte
		var custodySHA *string
		err := tx.QueryRow(ctx, `SELECT id::text,name,group_name,provider_id::text,kind,fingerprint,fingerprint_algorithm,valid_until,
			notarization_configured,custody_mode,custody_updated_at,created_at,revoked_at,custody_blob_enc,custody_meta_enc,custody_sha256
			FROM service_signing_keys WHERE id=$1 AND account_id=$2 AND group_name=$3 AND revoked_at IS NULL FOR UPDATE`,
			in.ID, actor.account, actor.group).Scan(
			&key.ID, &key.Name, &key.Group, &key.ProviderID, &key.Kind, &key.Fingerprint, &key.FingerprintAlgorithm, &key.ValidUntil,
			&key.NotarizationConfigured, &key.CustodyMode, &key.CustodyUpdatedAt, &key.CreatedAt, &key.RevokedAt, &blobEnc, &metaEnc, &custodySHA)
		if err != nil {
			return "", err
		}
		if key.CustodyMode != "hive_encrypted" || len(blobEnc) == 0 || custodySHA == nil {
			return "", notFoundError("该签名密钥未在 Hive 启用加密托管")
		}
		blobAAD := signingKeyCustodyBlobAAD(actor.account, actor.group, key.ID, key.Kind, key.Fingerprint)
		blobPlain, blobKeyIndex, err := decryptSigningCustody(s.signingCustodyKeys, blobEnc, blobAAD)
		if err != nil {
			return "", apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "无法解密 Hive 托管的签名密钥材料")
		}
		var blob signingKeyCustodyBlob
		if err := json.Unmarshal(blobPlain, &blob); err != nil || blob.PKCS12Base64 == "" || blob.Password == "" {
			return "", apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "Hive 托管的签名密钥载荷无效")
		}
		var meta signingKeyCustodyMeta
		var metaPlain []byte
		metaKeyIndex := 0
		if len(metaEnc) > 0 {
			metaAAD := signingKeyCustodyMetaAAD(actor.account, actor.group, key.ID, key.Kind, key.Fingerprint)
			var usedKeyIndex int
			metaPlain, usedKeyIndex, err = decryptSigningCustody(s.signingCustodyKeys, metaEnc, metaAAD)
			if err != nil {
				return "", apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "无法解密 Hive 托管的签名密钥元数据")
			}
			metaKeyIndex = usedKeyIndex
			if err := json.Unmarshal(metaPlain, &meta); err != nil {
				return "", apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "Hive 托管的签名密钥元数据无效")
			}
		}
		rawP12, err := base64.StdEncoding.DecodeString(blob.PKCS12Base64)
		if err != nil || len(rawP12) == 0 || len(rawP12) > serviceSigningCustodyMaxRawBytes {
			return "", apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "Hive 托管的 PKCS#12 数据无效")
		}
		digest := sha256.Sum256(rawP12)
		if custodySHA == nil || !hmac.Equal([]byte(hex.EncodeToString(digest[:])), []byte(*custodySHA)) {
			return "", apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "Hive 托管的 PKCS#12 摘要不匹配")
		}
		if blobKeyIndex > 0 || metaKeyIndex > 0 {
			newBlob, err := endpointcrypto.Encrypt(custodyKey, blobPlain, blobAAD)
			if err != nil {
				return "", err
			}
			newMeta := metaEnc
			if len(metaEnc) > 0 {
				newMeta, err = endpointcrypto.Encrypt(custodyKey, metaPlain, signingKeyCustodyMetaAAD(actor.account, actor.group, key.ID, key.Kind, key.Fingerprint))
				if err != nil {
					return "", err
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE service_signing_keys SET custody_blob_enc=$2,custody_meta_enc=$3,custody_updated_at=now()
				WHERE id=$1 AND custody_mode='hive_encrypted' AND revoked_at IS NULL`, key.ID, newBlob, newMeta); err != nil {
				return "", err
			}
		}
		auditMeta["kind"] = key.Kind
		auditMeta["custodySha256"] = *custodySHA
		out.Body.Key = key
		out.Body.PKCS12Base64 = blob.PKCS12Base64
		out.Body.Password = blob.Password
		out.Body.Alias = meta.Alias
		out.Body.Identity = meta.Identity
		out.Body.NotaryProfile = meta.NotaryProfile
		out.Body.CustodySHA256 = *custodySHA
		return key.ID, nil
	})
	if err != nil {
		return nil, s.serviceWriteError("pull signing key custody", err)
	}
	return out, nil
}

func (s *serviceAPI) rotateServiceKey(ctx context.Context, in *serviceSigningKeyRotateInput) (*serviceOK, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceManage)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Body.SigningKeyID) == "" {
		return nil, validationError("signingKeyId 不能为空", "body.signingKeyId")
	}
	if strings.TrimSpace(in.Body.PreviousKeyID) == "" {
		return nil, validationError("previousKeyId 不能为空", "body.previousKeyId")
	}
	meta := map[string]any{
		"serviceId": in.ID, "previousKeyId": in.Body.PreviousKeyID, "signingKeyId": in.Body.SigningKeyID,
		"androidRotationMode": in.Body.AndroidRotationMode,
	}
	if in.Body.AndroidRotationMode == "new-package" {
		meta["previousAndroidPackageId"] = strings.TrimSpace(in.Body.PreviousAndroidPackageID)
		meta["androidPackageId"] = strings.TrimSpace(in.Body.AndroidPackageID)
	}
	err = s.writeWithAuditMeta(ctx, "service.key.rotate", "轮换服务签名密钥", meta, func(tx pgx.Tx) (string, error) {
		keyIDs := append([]string{in.Body.SigningKeyID}, in.Body.AndroidLineageKeyIDs...)
		keyProviders, err := hostedSigningKeyProviderIDs(ctx, tx, actor, keyIDs...)
		if err != nil {
			return "", err
		}
		devices := append([]string{actor.device}, keyProviders...)
		if err := lockServiceDevices(ctx, tx, devices...); err != nil {
			return "", err
		}
		var preset string
		var oldKeyID, lineageRootID, currentAndroidPackageID *string
		var lineageKeyIDs []string
		if err := tx.QueryRow(ctx, `SELECT preset,signing_key_id::text,lineage_root_id::text,lineage_key_ids::text[],android_package_id FROM private_services
			WHERE id=$1 AND provider_id=$2 AND removed_at IS NULL FOR UPDATE`, in.ID, actor.device).Scan(&preset, &oldKeyID, &lineageRootID, &lineageKeyIDs, &currentAndroidPackageID); err != nil {
			return "", err
		}
		if preset == "command" {
			return "", validationError("command 服务没有签名密钥", "path.id")
		}
		if preset == "android-sign" && in.Body.AndroidRotationMode != "lineage" && in.Body.AndroidRotationMode != "new-package" {
			return "", validationError("Android 密钥轮换必须明确选择 lineage 或新包身份", "body.androidRotationMode")
		}
		if preset != "android-sign" && in.Body.AndroidRotationMode != "" {
			return "", validationError("androidRotationMode 只适用于 Android 签名服务", "body.androidRotationMode")
		}
		if preset == "android-sign" && in.Body.AndroidRotationMode == "new-package" {
			previousPackageID := strings.TrimSpace(in.Body.PreviousAndroidPackageID)
			packageID := strings.TrimSpace(in.Body.AndroidPackageID)
			if previousPackageID == "" || packageID == "" {
				return "", validationError("new-package 轮换必须提供新的 Android 应用包名", "body.androidPackageId")
			}
			if currentAndroidPackageID == nil || !androidPackageIDPattern.MatchString(*currentAndroidPackageID) {
				return "", conflictError("Android 签名服务尚未绑定有效的当前应用包名，请重新注册服务")
			}
			if !strings.EqualFold(previousPackageID, *currentAndroidPackageID) {
				return "", conflictError("服务端当前 Android 包名与 previousAndroidPackageId 不一致，请重新检查轮换目标")
			}
			if strings.EqualFold(*currentAndroidPackageID, packageID) {
				return "", conflictError("new-package 轮换必须使用不同的 Android 应用包名")
			}
			if !androidPackageIDPattern.MatchString(packageID) {
				return "", validationError("Android 应用包名格式无效", "body.androidPackageId")
			}
		} else if in.Body.PreviousAndroidPackageID != "" || in.Body.AndroidPackageID != "" {
			return "", validationError("Android 应用包名只适用于 new-package 轮换", "body.androidPackageId")
		}
		if (preset != "android-sign" || in.Body.AndroidRotationMode != "lineage") && len(in.Body.AndroidLineageKeyIDs) > 0 {
			return "", validationError("androidLineageKeyIds 只适用于 lineage 轮换", "body.androidLineageKeyIds")
		}
		for _, keyID := range in.Body.AndroidLineageKeyIDs {
			if !uuidPattern.MatchString(keyID) {
				return "", validationError("Android lineage key ID 必须是 UUID", "body.androidLineageKeyIds")
			}
		}
		if oldKeyID == nil || !strings.EqualFold(*oldKeyID, in.Body.PreviousKeyID) {
			return "", conflictError("服务当前密钥与 previousKeyId 不一致，请重新检查轮换目标")
		}
		var jobs int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM service_jobs WHERE service_id=$1 AND finished_at IS NULL`, in.ID).Scan(&jobs); err != nil {
			return "", err
		}
		if jobs != 0 {
			return "", conflictError("服务仍有未完成任务，请完成或取消后再轮换密钥")
		}
		if err := validateServiceSigningKey(ctx, tx, actor, preset, in.Body.SigningKeyID); err != nil {
			return "", err
		}
		if strings.EqualFold(*oldKeyID, in.Body.SigningKeyID) {
			return "", conflictError("服务已经绑定该密钥")
		}
		if preset == "android-sign" && in.Body.AndroidRotationMode == "lineage" {
			if lineageRootID == nil {
				lineageRootID = oldKeyID
			}
			ids := in.Body.AndroidLineageKeyIDs
			if lineageRootID == nil || len(ids) == 0 || len(ids) > 32 || !strings.EqualFold(ids[0], *lineageRootID) || !strings.EqualFold(ids[len(ids)-1], *oldKeyID) || strings.EqualFold(ids[len(ids)-1], in.Body.SigningKeyID) {
				return "", validationError("Android signing lineage 必须保留不同的初始签名密钥", "body.signingKeyId")
			}
			seen := make(map[string]bool, len(ids))
			for _, id := range ids {
				if seen[strings.ToLower(id)] || strings.EqualFold(id, in.Body.SigningKeyID) {
					return "", validationError("Android lineage key IDs 必须唯一且不能包含新密钥", "body.androidLineageKeyIds")
				}
				seen[strings.ToLower(id)] = true
				if err := validateHistoricalAndroidSigningKey(ctx, tx, actor, id); err != nil {
					return "", err
				}
			}
			if len(lineageKeyIDs) > 0 {
				if len(ids) != len(lineageKeyIDs)+1 {
					return "", conflictError("Android signing lineage 必须保留此前全部版本")
				}
				for i := range lineageKeyIDs {
					if !strings.EqualFold(ids[i], lineageKeyIDs[i]) {
						return "", conflictError("Android signing lineage 与当前版本历史不一致")
					}
				}
			} else if len(ids) != 1 || !strings.EqualFold(ids[0], *oldKeyID) {
				return "", conflictError("首次 Android lineage 轮换必须从当前密钥建立完整历史")
			}
			lineageKeyIDs = append([]string(nil), ids...)
		} else {
			lineageRootID = nil
			lineageKeyIDs = []string{}
		}
		androidPackageIDToSave := currentAndroidPackageID
		if preset == "android-sign" && in.Body.AndroidRotationMode == "new-package" {
			packageID := strings.TrimSpace(in.Body.AndroidPackageID)
			androidPackageIDToSave = &packageID
		}
		_, err = tx.Exec(ctx, `UPDATE private_services SET signing_key_id=$2,lineage_root_id=$3,lineage_key_ids=$4,android_package_id=$5 WHERE id=$1 AND removed_at IS NULL`, in.ID, in.Body.SigningKeyID, lineageRootID, lineageKeyIDs, androidPackageIDToSave)
		return in.ID, err
	})
	if err != nil {
		return nil, s.serviceWriteError("rotate service signing key", err)
	}
	return &serviceOK{Body: struct {
		OK bool `json:"ok"`
	}{OK: true}}, nil
}

func validateServiceSigningKey(ctx context.Context, tx pgx.Tx, actor serviceActor, preset, keyID string) error {
	var kind string
	var notarizationConfigured bool
	err := tx.QueryRow(ctx, `SELECT kind,notarization_configured FROM service_signing_keys
		WHERE id=$1 AND account_id=$2 AND group_name=$3 AND (provider_id=$4 OR custody_mode='hive_encrypted') AND revoked_at IS NULL AND valid_until>now() FOR SHARE`,
		keyID, actor.account, actor.group, actor.device).Scan(&kind, &notarizationConfigured)
	if err != nil {
		if isNoRows(err) {
			return validationError("签名密钥不属于当前提供端、已撤销或已过期", "body.signingKeyId")
		}
		return err
	}
	if (preset == "android-sign" && kind != "android") || ((preset == "apple-sign" || preset == "apple-notarize") && kind != "apple") {
		return validationError("签名密钥类型与服务预设不匹配", "body.signingKeyId")
	}
	if preset == "apple-notarize" && !notarizationConfigured {
		return validationError("Apple 密钥未配置提供端本地公证凭据", "body.signingKeyId")
	}
	return nil
}

func validateHistoricalAndroidSigningKey(ctx context.Context, tx pgx.Tx, actor serviceActor, keyID string) error {
	var kind string
	err := tx.QueryRow(ctx, `SELECT kind FROM service_signing_keys
		WHERE id=$1 AND account_id=$2 AND group_name=$3 AND (provider_id=$4 OR custody_mode='hive_encrypted') AND revoked_at IS NULL AND kind='android' FOR SHARE`,
		keyID, actor.account, actor.group, actor.device).Scan(&kind)
	if err != nil {
		if isNoRows(err) {
			return validationError("Android lineage 历史密钥不属于当前提供端、已撤销或类型无效", "body.androidLineageKeyIds")
		}
		return err
	}
	return nil
}
