package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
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

const serviceMaxFileBytes int64 = 8 << 30

var serviceSHA256 = regexp.MustCompile(`^[0-9a-f]{64}$`)

type serviceJob struct {
	ID           string     `json:"id"`
	ServiceID    string     `json:"serviceId"`
	ServiceName  string     `json:"serviceName"`
	State        string     `json:"state"`
	InputBytes   int64      `json:"inputBytes"`
	InputSHA256  string     `json:"inputSha256"`
	InputFormat  string     `json:"inputFormat"`
	InputPresent bool       `json:"inputPresent"`
	OutputBytes  int64      `json:"outputBytes"`
	OutputSHA256 string     `json:"outputSha256,omitempty"`
	Failure      string     `json:"failure,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	FinishedAt   *time.Time `json:"finishedAt,omitempty"`
}

type serviceJobCreateInput struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
	Body         struct {
		ServiceID    string   `json:"serviceId" format:"uuid"`
		InputBytes   int64    `json:"inputBytes" minimum:"0" maximum:"8589934592"`
		InputSHA256  string   `json:"inputSha256" pattern:"^[0-9a-f]{64}$"`
		InputFormat  string   `json:"inputFormat,omitempty" enum:"apk,dmg,pkg,zip,tar,bin"`
		InputPresent bool     `json:"inputPresent,omitempty"`
		Args         []string `json:"args,omitempty" maxItems:"64"`
	}
}

type serviceJobCreateOutput struct {
	Body struct {
		Job        serviceJob `json:"job"`
		TransferID string     `json:"uploadTransferId,omitempty"`
	}
}

type serviceJobInput struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
	ID           string `path:"id" format:"uuid"`
}

type serviceJobOutput struct {
	Body serviceJob `json:"job"`
}

type serviceFetchOutput struct {
	Body struct {
		TransferID   string `json:"downloadTransferId"`
		OutputBytes  int64  `json:"outputBytes"`
		OutputSHA256 string `json:"outputSha256"`
	}
}

type serviceJobReportInput struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
	ID           string `path:"id" format:"uuid"`
	Body         struct {
		Action       string `json:"action" enum:"accepted,succeeded,failed"`
		InputBytes   int64  `json:"inputBytes,omitempty" minimum:"0" maximum:"8589934592"`
		InputSHA256  string `json:"inputSha256,omitempty" pattern:"^[0-9a-f]{64}$"`
		OutputBytes  int64  `json:"outputBytes,omitempty" minimum:"0" maximum:"8589934592"`
		OutputSHA256 string `json:"outputSha256,omitempty" pattern:"^[0-9a-f]{64}$"`
		Failure      string `json:"failure,omitempty" enum:"execution_failed,invalid_input,signing_failed,notarization_rejected,provider_disconnected,timeout"`
		LeaseToken   string `json:"leaseToken" required:"true" maxLength:"128" doc:"本次提供端领取租约的随机令牌，仅由对应订阅连接持有"`
	}
}

func (s *serviceAPI) use(ctx context.Context, in *serviceJobCreateInput) (*serviceJobCreateOutput, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceUse)
	if err != nil {
		return nil, err
	}
	if in.Body.InputBytes < 0 || in.Body.InputBytes > serviceMaxFileBytes || !serviceSHA256.MatchString(in.Body.InputSHA256) {
		return nil, validationError("输入制品大小或 SHA-256 无效", "body.inputSha256")
	}
	if in.Body.InputBytes == 0 && in.Body.InputSHA256 != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		return nil, validationError("空输入必须使用空内容的 SHA-256", "body.inputSha256")
	}
	if in.Body.InputFormat == "" {
		in.Body.InputFormat = "bin"
	}
	if in.Body.InputBytes > 0 {
		in.Body.InputPresent = true
	}
	if !in.Body.InputPresent && (in.Body.InputBytes != 0 || in.Body.InputSHA256 != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855") {
		return nil, validationError("无输入调用必须使用 0 bytes 和空内容 SHA-256", "body.inputPresent")
	}
	if len(in.Body.Args) > 64 {
		return nil, validationError("服务参数最多 64 项", "body.args")
	}
	argsBytes := 0
	for _, arg := range in.Body.Args {
		if !utf8.ValidString(arg) || strings.IndexByte(arg, 0) >= 0 || len(arg) > 4096 {
			return nil, validationError("服务参数必须是有效 UTF-8 且不超过 4096 字节", "body.args")
		}
		argsBytes += len(arg)
	}
	if argsBytes > 8192 {
		return nil, validationError("服务参数总长度不得超过 8192 字节", "body.args")
	}
	var argsKey, encodedArgs []byte
	if len(in.Body.Args) > 0 {
		argsKey, err = endpointcrypto.DeriveKey(s.cfg.AuthSecret)
		if err != nil {
			return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "Hive 尚未配置参数加密，请联系管理员")
		}
		encodedArgs, err = json.Marshal(in.Body.Args)
		if err != nil {
			return nil, databaseError(err)
		}
	}
	if err := s.expireJobs(ctx); err != nil {
		return nil, databaseError(err)
	}

	var providerID, serviceName, preset string
	if err := s.pool.QueryRow(ctx, `SELECT p.provider_id::text,p.name,p.preset FROM private_services p
		WHERE id=$1 AND account_id=$2 AND group_name=$3 AND removed_at IS NULL
		AND ($4=ANY(p.allowed_devices) OR p.provider_id::text=$4)
		AND (p.preset<>'android-sign' OR p.android_package_id IS NOT NULL)
		AND (p.preset='command' OR EXISTS(
			SELECT 1 FROM service_signing_keys k WHERE k.id=p.signing_key_id AND k.account_id=p.account_id AND k.group_name=p.group_name
			AND k.provider_id=p.provider_id AND k.revoked_at IS NULL AND (k.valid_until IS NULL OR k.valid_until>now())
			AND k.kind=CASE WHEN p.preset='android-sign' THEN 'android' ELSE 'apple' END
			AND (p.preset<>'apple-notarize' OR k.notarization_configured)))
		AND (p.lineage_root_id IS NULL OR EXISTS(
			SELECT 1 FROM service_signing_keys root WHERE root.id=p.lineage_root_id AND root.account_id=p.account_id AND root.group_name=p.group_name
			AND root.provider_id=p.provider_id AND root.kind='android' AND root.revoked_at IS NULL AND root.valid_until>now()))
		AND NOT EXISTS (
			SELECT 1 FROM unnest(p.lineage_key_ids) lineage(key_id)
			LEFT JOIN service_signing_keys historical ON historical.id=lineage.key_id AND historical.account_id=p.account_id
				AND historical.group_name=p.group_name AND historical.provider_id=p.provider_id
			WHERE historical.id IS NULL OR historical.kind<>'android' OR historical.revoked_at IS NOT NULL OR historical.valid_until<=now())`,
		in.Body.ServiceID, actor.account, actor.group, actor.device).Scan(&providerID, &serviceName, &preset); err != nil {
		if isNoRows(err) {
			return nil, serviceDenied()
		}
		return nil, databaseError(err)
	}
	if (preset == "android-sign" && in.Body.InputFormat != "apk") ||
		((preset == "apple-sign" || preset == "apple-notarize") && in.Body.InputFormat != "dmg" && in.Body.InputFormat != "pkg") ||
		(preset != "command" && !in.Body.InputPresent) {
		return nil, validationError("输入文件格式与已注册签名预设不匹配", "body.inputFormat")
	}
	if preset != "command" && len(in.Body.Args) > 0 {
		return nil, validationError("签名预设不接受调用参数；身份与密钥仅由提供端本地配置", "body.args")
	}
	out := new(serviceJobCreateOutput)
	job := &out.Body.Job
	var transferID string
	err = s.write(ctx, "service.job.create", "创建内部服务任务", func(tx pgx.Tx) (string, error) {
		var lockedProvider string
		if err := tx.QueryRow(ctx, `SELECT provider_id::text FROM private_services
			WHERE id=$1 AND account_id=$2 AND group_name=$3 AND removed_at IS NULL`,
			in.Body.ServiceID, actor.account, actor.group).Scan(&lockedProvider); err != nil {
			return "", err
		}
		if err := lockServiceDevices(ctx, tx, actor.device, lockedProvider); err != nil {
			return "", err
		}
		var lockedService string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM private_services
			WHERE id=$1 AND account_id=$2 AND group_name=$3 AND removed_at IS NULL FOR UPDATE`,
			in.Body.ServiceID, actor.account, actor.group).Scan(&lockedService); err != nil {
			return "", err
		}
		var eligibleService string
		if err := tx.QueryRow(ctx, `SELECT p.id::text
			FROM private_services p
			JOIN service_devices caller ON caller.id=$4 AND caller.account_id=p.account_id AND caller.group_name=p.group_name
			JOIN service_devices provider ON provider.id=p.provider_id AND provider.revoked_at IS NULL
			WHERE p.id=$1 AND p.account_id=$2 AND p.group_name=$3 AND p.removed_at IS NULL
			AND caller.revoked_at IS NULL
			AND (caller.id::text=ANY(p.allowed_devices) OR provider.id=caller.id)
			AND (p.preset<>'android-sign' OR p.android_package_id IS NOT NULL)
			AND (p.preset='command' OR EXISTS(
				SELECT 1 FROM service_signing_keys k WHERE k.id=p.signing_key_id AND k.account_id=p.account_id AND k.group_name=p.group_name
				AND k.provider_id=p.provider_id AND k.revoked_at IS NULL AND (k.valid_until IS NULL OR k.valid_until>now())
				AND k.kind=CASE WHEN p.preset='android-sign' THEN 'android' ELSE 'apple' END
				AND (p.preset<>'apple-notarize' OR k.notarization_configured)))
			AND (p.lineage_root_id IS NULL OR EXISTS(
				SELECT 1 FROM service_signing_keys root WHERE root.id=p.lineage_root_id AND root.account_id=p.account_id AND root.group_name=p.group_name
				AND root.provider_id=p.provider_id AND root.kind='android' AND root.revoked_at IS NULL AND root.valid_until>now()))
			AND NOT EXISTS (
				SELECT 1 FROM unnest(p.lineage_key_ids) lineage(key_id)
				LEFT JOIN service_signing_keys historical ON historical.id=lineage.key_id AND historical.account_id=p.account_id
					AND historical.group_name=p.group_name AND historical.provider_id=p.provider_id
				WHERE historical.id IS NULL OR historical.kind<>'android' OR historical.revoked_at IS NOT NULL OR historical.valid_until<=now())
			FOR SHARE OF p,caller,provider`, in.Body.ServiceID, actor.account, actor.group, actor.device).Scan(&eligibleService); err != nil {
			if isNoRows(err) {
				return "", serviceDenied()
			}
			return "", err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO service_jobs(account_id,group_name,service_id,caller_id,input_bytes,input_hash,input_format,input_present)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id::text,state,created_at`,
			actor.account, actor.group, in.Body.ServiceID, actor.device, in.Body.InputBytes, in.Body.InputSHA256, in.Body.InputFormat, in.Body.InputPresent).
			Scan(&job.ID, &job.State, &job.CreatedAt); err != nil {
			return "", err
		}
		if in.Body.InputPresent {
			if err := tx.QueryRow(ctx, `INSERT INTO service_transfers(job_id,direction,expected_bytes)
				VALUES ($1,'upload',$2) RETURNING id::text`, job.ID, in.Body.InputBytes).Scan(&transferID); err != nil {
				return "", err
			}
		}
		job.ServiceID, job.ServiceName = in.Body.ServiceID, serviceName
		job.InputBytes, job.InputSHA256, job.InputPresent = in.Body.InputBytes, in.Body.InputSHA256, in.Body.InputPresent
		job.InputFormat = in.Body.InputFormat
		if len(encodedArgs) > 0 {
			sealed, err := sealServiceArgs(argsKey, job.ID, in.Body.ServiceID, encodedArgs)
			if err != nil {
				return "", err
			}
			if _, err := tx.Exec(ctx, `UPDATE service_jobs SET input_args_enc=$2 WHERE id=$1`, job.ID, sealed); err != nil {
				return "", err
			}
		}
		return job.ID, nil
	})
	if err != nil {
		return nil, s.serviceWriteError("create private service job", err)
	}
	out.Body.TransferID = transferID
	if err := s.publishJobToOnlineProvider(ctx, providerID, job.ID); err != nil {
		s.logger.Warn("private service: publish new job", "job_id", job.ID, "error", err)
	}
	return out, nil
}

func hashServiceLeaseToken(token string) string {
	digest := sha256.Sum256([]byte(token))
	return fmt.Sprintf("%x", digest[:])
}

func serviceLeaseCanClaim(state string, finished bool, leaseExpiresAt, now time.Time) bool {
	return !finished && (state == "uploading" || state == "running") && !leaseExpiresAt.After(now)
}

func serviceLeaseTokenMatches(token, storedHash string, expiresAt, now time.Time) bool {
	if token == "" || storedHash == "" || !expiresAt.After(now) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hashServiceLeaseToken(token)), []byte(storedHash)) == 1
}

func sealServiceArgs(key []byte, jobID, serviceID string, encoded []byte) ([]byte, error) {
	return endpointcrypto.Encrypt(key, encoded, serviceJobArgsAAD(jobID, serviceID))
}

func (s *serviceAPI) decryptServiceArgs(jobID, serviceID string, encrypted []byte) ([]string, error) {
	if len(encrypted) == 0 {
		return nil, nil
	}
	key, err := endpointcrypto.DeriveKey(s.cfg.AuthSecret)
	if err != nil {
		return nil, err
	}
	// Bind the envelope to the job as well as service to prevent ciphertext replay.
	plaintext, err := endpointcrypto.Decrypt(key, encrypted, serviceJobArgsAAD(jobID, serviceID))
	if err != nil {
		return nil, err
	}
	var args []string
	if err := json.Unmarshal(plaintext, &args); err != nil {
		return nil, err
	}
	return args, nil
}

func serviceJobArgsAAD(jobID, serviceID string) []byte {
	return []byte("service-job-args\x00" + jobID + "\x00" + serviceID)
}

func (s *serviceAPI) status(ctx context.Context, in *serviceJobInput) (*serviceJobOutput, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceUse)
	if err != nil {
		return nil, err
	}
	if err := s.expireJobs(ctx); err != nil {
		return nil, databaseError(err)
	}
	var out serviceJobOutput
	err = s.pool.QueryRow(ctx, `SELECT j.id::text,j.service_id::text,p.name,j.state,j.input_bytes,j.input_hash,j.input_format,j.input_present,
		j.output_bytes,j.output_hash,j.failure,j.created_at,j.finished_at
		FROM service_jobs j JOIN private_services p ON p.id=j.service_id
		JOIN service_devices requester ON requester.id=$4 AND requester.account_id=j.account_id AND requester.group_name=j.group_name AND requester.revoked_at IS NULL
		JOIN service_devices provider ON provider.id=p.provider_id AND provider.revoked_at IS NULL
		WHERE j.id=$1 AND j.account_id=$2 AND j.group_name=$3 AND p.removed_at IS NULL
		AND (requester.id::text=ANY(p.allowed_devices) OR p.provider_id=requester.id)
		AND (p.preset<>'android-sign' OR p.android_package_id IS NOT NULL)`,
		in.ID, actor.account, actor.group, actor.device).Scan(
		&out.Body.ID, &out.Body.ServiceID, &out.Body.ServiceName, &out.Body.State,
		&out.Body.InputBytes, &out.Body.InputSHA256, &out.Body.InputFormat, &out.Body.InputPresent, &out.Body.OutputBytes, &out.Body.OutputSHA256,
		&out.Body.Failure, &out.Body.CreatedAt, &out.Body.FinishedAt)
	if err != nil {
		if isNoRows(err) {
			return nil, notFoundError("任务不存在，或无权访问")
		}
		return nil, databaseError(err)
	}
	return &out, nil
}

func (s *serviceAPI) fetch(ctx context.Context, in *serviceJobInput) (*serviceFetchOutput, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceUse)
	if err != nil {
		return nil, err
	}
	out := new(serviceFetchOutput)
	err = s.write(ctx, "service.job.fetch", "申请领取内部服务制品", func(tx pgx.Tx) (string, error) {
		var providerID string
		if err := tx.QueryRow(ctx, `SELECT p.provider_id::text FROM service_jobs j
			JOIN private_services p ON p.id=j.service_id
			JOIN service_devices requester ON requester.id=$4 AND requester.account_id=j.account_id AND requester.group_name=j.group_name AND requester.revoked_at IS NULL
			WHERE j.id=$1 AND j.account_id=$2 AND j.group_name=$3 AND p.removed_at IS NULL
			AND (requester.id::text=ANY(p.allowed_devices) OR p.provider_id=requester.id)
			AND (p.preset<>'android-sign' OR p.android_package_id IS NOT NULL)`,
			in.ID, actor.account, actor.group, actor.device).Scan(&providerID); err != nil {
			return "", err
		}
		if err := lockServiceDevices(ctx, tx, actor.device, providerID); err != nil {
			return "", err
		}
		var outputBytes int64
		var outputHash string
		if err := tx.QueryRow(ctx, `SELECT j.output_bytes,j.output_hash FROM service_jobs j
			JOIN private_services p ON p.id=j.service_id AND p.removed_at IS NULL
			JOIN service_devices requester ON requester.id=$4 AND requester.account_id=j.account_id AND requester.group_name=j.group_name AND requester.revoked_at IS NULL
			JOIN service_devices provider ON provider.id=p.provider_id AND provider.revoked_at IS NULL
			WHERE j.id=$1 AND j.account_id=$2 AND j.group_name=$3 AND j.state='succeeded'
			AND (requester.id::text=ANY(p.allowed_devices) OR p.provider_id=requester.id)
			AND (p.preset<>'android-sign' OR p.android_package_id IS NOT NULL)
			FOR SHARE OF p,requester,provider`,
			in.ID, actor.account, actor.group, actor.device).Scan(&outputBytes, &outputHash); err != nil {
			return "", err
		}
		if !serviceSHA256.MatchString(outputHash) || outputBytes < 0 || outputBytes > serviceMaxFileBytes {
			return "", conflictError("任务尚无可领取的完整制品")
		}
		if err := tx.QueryRow(ctx, `INSERT INTO service_transfers(job_id,direction,requester_id,expected_bytes)
			VALUES ($1,'download',$2,$3) RETURNING id::text`, in.ID, actor.device, outputBytes).Scan(&out.Body.TransferID); err != nil {
			return "", err
		}
		out.Body.OutputBytes, out.Body.OutputSHA256 = outputBytes, outputHash
		return in.ID, nil
	})
	if err != nil {
		return nil, s.serviceWriteError("create private service download", err)
	}
	var providerID string
	if err := s.pool.QueryRow(ctx, `SELECT p.provider_id::text FROM service_jobs j JOIN private_services p ON p.id=j.service_id WHERE j.id=$1`, in.ID).Scan(&providerID); err == nil {
		s.hub.publish(providerID, serviceEvent{Type: "download", JobID: in.ID, TransferID: out.Body.TransferID})
	}
	return out, nil
}

func (s *serviceAPI) report(ctx context.Context, in *serviceJobReportInput) (*serviceOK, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceManage)
	if err != nil {
		return nil, err
	}
	if (in.Body.Action == "accepted" || in.Body.Action == "succeeded") &&
		(in.Body.InputBytes < 0 || in.Body.InputBytes > serviceMaxFileBytes || !serviceSHA256.MatchString(in.Body.InputSHA256)) {
		return nil, validationError("提供端必须报告验证后的输入大小和 SHA-256", "body.inputSha256")
	}
	if in.Body.Action == "succeeded" && (in.Body.OutputBytes < 0 || in.Body.OutputBytes > serviceMaxFileBytes || !serviceSHA256.MatchString(in.Body.OutputSHA256)) {
		return nil, validationError("成功任务必须报告输出大小和 SHA-256", "body.outputSha256")
	}
	if in.Body.Action == "failed" && in.Body.Failure == "" {
		return nil, validationError("失败任务必须提供失败类别", "body.failure")
	}

	err = s.write(ctx, "service.job.report", "提供端更新内部服务任务", func(tx pgx.Tx) (string, error) {
		var callerID, providerID string
		if err := tx.QueryRow(ctx, `SELECT j.caller_id::text,p.provider_id::text FROM service_jobs j
			JOIN private_services p ON p.id=j.service_id
			WHERE j.id=$1 AND p.provider_id=$2 AND p.removed_at IS NULL`, in.ID, actor.device).Scan(&callerID, &providerID); err != nil {
			return "", err
		}
		if err := lockServiceDevices(ctx, tx, callerID, providerID); err != nil {
			return "", err
		}
		var serviceID string
		if err := tx.QueryRow(ctx, `SELECT p.id::text FROM service_jobs j
			JOIN private_services p ON p.id=j.service_id
			WHERE j.id=$1 AND p.provider_id=$2 AND p.removed_at IS NULL
			FOR SHARE OF p`, in.ID, actor.device).Scan(&serviceID); err != nil {
			return "", err
		}
		var job serviceJob
		var transferComplete bool
		var leaseHash string
		var leaseExpiresAt, leaseNow time.Time
		if err := tx.QueryRow(ctx, `SELECT j.id::text,j.state,j.input_bytes,j.input_hash,j.input_present,
			COALESCE(j.execution_lease_hash,''),COALESCE(j.execution_lease_expires_at,to_timestamp(0)),clock_timestamp(),
			(j.input_present=false OR EXISTS(SELECT 1 FROM service_transfers t WHERE t.job_id=j.id AND t.direction='upload' AND t.completed_at IS NOT NULL))
			FROM service_jobs j JOIN private_services p ON p.id=j.service_id
			WHERE j.id=$1 AND p.provider_id=$2 AND p.removed_at IS NULL AND j.finished_at IS NULL
			FOR UPDATE OF j`, in.ID, actor.device).Scan(&job.ID, &job.State, &job.InputBytes, &job.InputSHA256, &job.InputPresent, &leaseHash, &leaseExpiresAt, &leaseNow, &transferComplete); err != nil {
			return "", err
		}
		if !serviceLeaseTokenMatches(in.Body.LeaseToken, leaseHash, leaseExpiresAt, leaseNow) {
			return "", conflictError("提供端任务领取租约已失效或不匹配")
		}
		if in.Body.Action == "accepted" {
			if job.State != "uploading" || !transferComplete || in.Body.InputBytes != job.InputBytes || in.Body.InputSHA256 != job.InputSHA256 {
				return "", conflictError("上传未完成或输入完整性校验失败，禁止启动服务")
			}
			_, err := tx.Exec(ctx, `UPDATE service_jobs SET state='running',attempts=attempts+1 WHERE id=$1`, in.ID)
			return in.ID, err
		}
		if in.Body.Action == "succeeded" {
			if job.State != "running" || in.Body.InputBytes != job.InputBytes || in.Body.InputSHA256 != job.InputSHA256 {
				return "", conflictError("任务未受理或输入校验不匹配")
			}
			_, err := tx.Exec(ctx, `UPDATE service_jobs SET state='succeeded',output_bytes=$2,output_hash=$3,finished_at=now(),
				execution_lease_hash=NULL,execution_lease_owner_hash=NULL,execution_lease_expires_at=NULL WHERE id=$1`,
				in.ID, in.Body.OutputBytes, in.Body.OutputSHA256)
			return in.ID, err
		}
		if job.State == "succeeded" || job.State == "failed" {
			return "", conflictError("任务已经结束")
		}
		_, err := tx.Exec(ctx, `UPDATE service_jobs SET state='failed',failure=$2,finished_at=now(),
			execution_lease_hash=NULL,execution_lease_owner_hash=NULL,execution_lease_expires_at=NULL WHERE id=$1`,
			in.ID, in.Body.Failure)
		return in.ID, err
	})
	if err != nil {
		return nil, s.serviceWriteError("report private service job", err)
	}
	var callerID string
	if err := s.pool.QueryRow(ctx, `SELECT caller_id::text FROM service_jobs WHERE id=$1`, in.ID).Scan(&callerID); err == nil {
		s.hub.publish(callerID, serviceEvent{Type: "job_state", JobID: in.ID, State: in.Body.Action})
	}
	out := new(serviceOK)
	out.Body.OK = true
	return out, nil
}

func (s *serviceAPI) serviceWriteError(action string, err error) error {
	if apiErr, ok := err.(*apierr.Error); ok {
		return apiErr
	}
	if isNoRows(err) {
		return notFoundError("设备、服务或任务不存在，或无权操作")
	}
	if _, duplicate := uniqueViolation(err); duplicate {
		return conflictError("此任务或传输记录已创建")
	}
	return internalError(s.logger, action, err)
}

func validateServiceHash(raw string) bool {
	return serviceSHA256.MatchString(raw)
}
