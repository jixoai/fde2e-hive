package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

var emptyServiceInputSHA256 = sha256.Sum256(nil)
var serviceIdempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{16,128}$`)

const (
	serviceTaskWorkerCount     = 4
	serviceDownloadWorkerCount = 2
	serviceWorkerQueueSize     = 32
)

var (
	errServiceSigningKeyRotationPending = errors.New("service signing key rotation is pending")
	errSigningIdentityUnverified        = errors.New("signing identity verification failed")
	errServiceTransientWorker           = errors.New("transient service worker failure")
	// errServiceAcceptancePending marks a transient failure while reporting the
	// provider's "accepted" acknowledgement. No command has run yet, so the
	// reconciler resumes at input_ready and retries acceptance instead of
	// treating the job as an ambiguous execution.
	errServiceAcceptancePending = errors.New("service job acceptance report pending")
)

type boundedServiceWriter struct {
	writer       io.Writer
	limit        int64
	wrote        int64
	limitReached chan struct{}
	onLimit      func()
	limitOnce    sync.Once
}

// backgroundPipeWaitDelay bounds how long exec.Cmd.Wait may block on a
// descendant that inherited stdout/stderr after the direct command exited.
var backgroundPipeWaitDelay = 250 * time.Millisecond

func runServiceCommandWithOutputLimit(ctx context.Context, process *exec.Cmd, outputPath string, limit int64) error {
	configureServiceProcessGroup(process)
	// A background child that inherits stdout/stderr keeps the copy goroutine
	// alive even after the direct process exits. WaitDelay makes Wait return
	// exec.ErrWaitDelay at that boundary instead of hanging until the job
	// timeout; callers treat it as a failure and never publish partial output.
	process.WaitDelay = backgroundPipeWaitDelay
	var limitReached <-chan struct{}
	if writer, ok := process.Stdout.(*boundedServiceWriter); ok {
		if writer.limitReached == nil {
			writer.limitReached = make(chan struct{})
		}
		if writer.onLimit == nil {
			writer.onLimit = func() { killServiceProcessGroup(process) }
		}
		limitReached = writer.limitReached
	}
	if err := process.Start(); err != nil {
		return err
	}
	if err := attachServiceProcessGroup(process); err != nil {
		_ = process.Process.Kill()
		_ = process.Wait()
		return fmt.Errorf("不能建立任务进程树隔离，已拒绝启动本机服务：%w", err)
	}
	defer releaseServiceProcessGroup(process)
	done := make(chan error, 1)
	go func() { done <- process.Wait() }()
	ticker := time.NewTicker(2 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			// The direct process may exit while its children keep writing to a
			// caller-visible output path. The service job owns the whole process
			// group, so no descendant survives the reported command result.
			killServiceProcessGroup(process)
			if limitReached != nil {
				select {
				case <-limitReached:
					return fmt.Errorf("服务输出超过 8 GiB 限制")
				default:
				}
			}
			if info, statErr := os.Stat(outputPath); statErr == nil && info.Size() > limit {
				return fmt.Errorf("服务输出超过 8 GiB 限制")
			}
			return err
		case <-limitReached:
			killServiceProcessGroup(process)
			<-done
			return fmt.Errorf("服务输出超过 8 GiB 限制")
		case <-ctx.Done():
			killServiceProcessGroup(process)
			<-done
			return ctx.Err()
		case <-ticker.C:
			info, err := os.Stat(outputPath)
			if err == nil && info.Size() > limit {
				killServiceProcessGroup(process)
				<-done
				return fmt.Errorf("服务输出超过 8 GiB 限制")
			}
		}
	}
}

func (w *boundedServiceWriter) Write(data []byte) (int, error) {
	if int64(len(data)) > w.limit-w.wrote {
		w.limitOnce.Do(func() {
			if w.limitReached != nil {
				close(w.limitReached)
			}
			if w.onLimit != nil {
				w.onLimit()
			}
		})
		return 0, fmt.Errorf("服务 stdout 超过 8 GiB 限制")
	}
	n, err := w.writer.Write(data)
	w.wrote += int64(n)
	return n, err
}

type privateServiceUseOptions struct {
	Name               string
	InputPath          string
	DeviceID           string
	IdempotencyKey     string
	CallbackURL        string
	CallbackTunnelID   string
	CallbackEventType  string
	CallbackSecretFile string
	CallbackHeaders    []string
	ServiceArgs        []string
}

func newServiceUseCommand(a *App) *cobra.Command {
	var inputPath, deviceID, idempotencyKey string
	var callbackURL, callbackTunnel, callbackEventType, callbackSecretFile string
	var callbackHeaders []string
	command := &cobra.Command{
		Use:                "use <name>",
		Short:              "异步调用内部服务并上传输入制品",
		DisableFlagParsing: true,
		Long: `创建任务、通过 Hive DataChannel / WebSocket 传送可选的 --input 文件，并在提供端持久受理后返回任务 ID。
提供端可在 hive service serve 中接收并运行已登记的本地服务。
无 --input 时只调用登记的 command argv + 服务名后的参数，提供端把 stdout 作为任务产物。
--input、--device、--idempotency-key 与 --callback-* 是 Hive 选项；若服务本身也要使用这些名称，可用 -- 分隔。
重试同一调用时传入相同的 --idempotency-key，可避免创建重复任务。
长耗时任务可指定 --callback-url（公网 HTTPS Webhook 或 GitHub repository_dispatch）或 --callback-tunnel（本账号活跃 HTTP/HTTPS 隧道 ID），配合 --callback-secret-file 与 --callback-header（支持 Name: @/path/to/secret）在终态异步通知。`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
				return nil
			}
			_, err := parsePrivateServiceUseOptions(a.flags, args)
			return err
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
				return cmd.Help()
			}
			opts, err := parsePrivateServiceUseOptions(a.flags, args)
			if err != nil {
				return err
			}
			name, inputPath, deviceID, idempotencyKey, serviceArgs := opts.Name, opts.InputPath, opts.DeviceID, opts.IdempotencyKey, opts.ServiceArgs
			resolvedCallbackHeaders, resolvedCallbackSecret, err := resolveServiceUseCallbackSecrets(opts)
			if err != nil {
				return err
			}
			inputPresent := strings.TrimSpace(inputPath) != ""
			var input *os.File
			inputBytes := int64(0)
			emptyInputHash := sha256.Sum256(nil)
			inputHash := hex.EncodeToString(emptyInputHash[:])
			if inputPresent {
				input, err = openInputArtifact(inputPath)
				if err != nil {
					return newUsageError("无法读取输入制品：" + err.Error())
				}
				defer input.Close()
				inputBytes, inputHash, err = hashReader(input)
				if err != nil {
					return newCLIError("计算输入制品 SHA-256 失败：" + err.Error())
				}
				if _, err := input.Seek(0, io.SeekStart); err != nil {
					return newCLIError("重置输入制品读取位置失败：" + err.Error())
				}
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			services, err := callAPIWithHeaders(cmd, auth.Client, http.MethodGet, "/api/services", nil, http.Header{"X-Hive-Device": []string{device.Secret}})
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			items, err := responseItems(services, "服务目录")
			if err != nil {
				return err
			}
			serviceID, servicePreset := "", ""
			for _, item := range items {
				service := objectOf(item)
				if output.Field(service, "name") == name {
					serviceID = output.Field(service, "id")
					servicePreset = output.Field(service, "preset")
					break
				}
			}
			if serviceID == "" {
				return newCLIError("当前设备无权调用该服务，或服务不存在：" + name)
			}
			inputFormat := "bin"
			if inputPresent {
				var formatErr error
				inputFormat, formatErr = localInputFormat(inputPath, servicePreset)
				if formatErr != nil {
					return newUsageError(formatErr.Error())
				}
			} else if servicePreset != "command" {
				return newUsageError("签名预设必须提供 --input 制品")
			}
			if servicePreset != "command" && len(serviceArgs) > 0 {
				return newUsageError("签名预设不接受自定义 argv；参数仅支持本地 command 预设")
			}
			jobRequest := map[string]any{"serviceId": serviceID, "inputBytes": inputBytes, "inputSha256": inputHash, "inputFormat": inputFormat, "inputPresent": inputPresent, "args": serviceArgs}
			if idempotencyKey != "" {
				jobRequest["idempotencyKey"] = idempotencyKey
			}
			if opts.CallbackURL != "" {
				jobRequest["callbackUrl"] = opts.CallbackURL
			}
			if opts.CallbackTunnelID != "" {
				jobRequest["callbackTunnelId"] = opts.CallbackTunnelID
			}
			if opts.CallbackEventType != "" {
				jobRequest["callbackEventType"] = opts.CallbackEventType
			}
			if len(resolvedCallbackHeaders) > 0 {
				jobRequest["callbackHeaders"] = resolvedCallbackHeaders
			}
			if resolvedCallbackSecret != "" {
				jobRequest["callbackSecret"] = resolvedCallbackSecret
			}
			created, err := callAPIWithHeaders(cmd, auth.Client, http.MethodPost, "/api/service-jobs", jobRequest,
				http.Header{"X-Hive-Device": []string{device.Secret}})
			if err != nil {
				return err
			}
			createdBody := objectOf(created)
			job := objectOf(createdBody["job"])
			jobID := output.Field(job, "id")
			transferID := output.Field(createdBody, "uploadTransferId")
			if jobID == "" || !inputPresent && transferID != "" {
				return newCLIError("创建任务响应与 inputPresent 状态不一致")
			}
			transferCtx, cancel := context.WithTimeout(cmd.Context(), 6*time.Hour)
			defer cancel()
			if transferID != "" {
				if err := streamUpload(transferCtx, auth, device, transferID, input, inputBytes, inputHash, "caller"); err != nil {
					return newCLIError(fmt.Sprintf("任务 %s 已创建，但输入上传失败：%v", jobID, err)).withHint("上传未完成时提供端不会执行服务；查询任务：hive service status " + jobID)
				}
			}
			state, err := waitPrivateServiceAcceptance(cmd.Context(), auth.Client, device, jobID)
			if err != nil {
				return newCLIError(fmt.Sprintf("任务 %s 已创建，但提供端尚未确认持久受理：%v", jobID, err)).withHint("保持提供端在线后查询任务状态：hive service status " + jobID)
			}
			view := map[string]any{"jobId": jobID, "service": name, "state": state}
			rows := [][2]string{{"JOB ID", jobID}, {"SERVICE", name}, {"STATE", state}}
			if cbSummary := formatServiceJobCallbackSummary(objectOf(job["callback"])); cbSummary != "" {
				view["callback"] = objectOf(job["callback"])
				rows = append(rows, [2]string{"CALLBACK", cbSummary})
			}
			return a.renderValue(auth.Resolved, view, "table", func() error {
				return writeDetailTable(a.Out, rows)
			})
		},
	}
	command.Flags().StringVar(&inputPath, "input", "", "可选输入制品；省略时命令 stdout 为产物")
	command.Flags().StringVar(&deviceID, "device", "", "调用方本地设备 ID（多个时必填）")
	command.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "安全重试用的 16–128 位幂等键，避免重复创建任务")
	command.Flags().StringVar(&callbackURL, "callback-url", "", "任务终态异步回调 HTTPS 地址（支持 GitHub Webhook / repository_dispatch 或 Hive Tunnel 域名）")
	command.Flags().StringVar(&callbackTunnel, "callback-tunnel", "", "同账号下活跃 HTTP/HTTPS Hive Tunnel 的 UUID")
	command.Flags().StringVar(&callbackEventType, "callback-event-type", "", "可选事件类型；设置后按 GitHub repository_dispatch 载荷封装")
	command.Flags().StringVar(&callbackSecretFile, "callback-secret-file", "", "可选 HMAC-SHA256 回调签名密钥文件（16–256 字节，权限受限）")
	command.Flags().StringArrayVar(&callbackHeaders, "callback-header", nil, "可选自定义回调请求头（可重复），格式为 Name: Value 或 Name: @/path/to/secret")
	return command
}

func formatServiceJobCallbackSummary(cb map[string]any) string {
	if len(cb) == 0 {
		return ""
	}
	status := output.Field(cb, "status")
	if status == "" || status == "none" {
		return ""
	}
	parts := []string{status}
	if kind := output.Field(cb, "kind"); kind != "" {
		parts = append(parts, kind)
	}
	if host := output.Field(cb, "urlHost"); host != "" {
		parts = append(parts, host)
	}
	if eventType := output.Field(cb, "eventType"); eventType != "" {
		parts = append(parts, "event="+eventType)
	}
	if attempts := output.Field(cb, "attempts"); attempts != "" && attempts != "0" {
		parts = append(parts, "attempts="+attempts)
	}
	if lastStatus := output.Field(cb, "lastStatus"); lastStatus != "" {
		parts = append(parts, "http="+lastStatus)
	}
	if lastErr := output.Field(cb, "lastError"); lastErr != "" {
		parts = append(parts, "error="+lastErr)
	}
	return strings.Join(parts, " | ")
}

func resolveServiceUseCallbackSecrets(opts privateServiceUseOptions) (map[string]string, string, error) {
	var headers map[string]string
	if len(opts.CallbackHeaders) > 0 {
		headers = make(map[string]string, len(opts.CallbackHeaders))
		for _, raw := range opts.CallbackHeaders {
			colon := strings.IndexByte(raw, ':')
			if colon <= 0 {
				return nil, "", newUsageError("--callback-header 格式须为 Name: Value 或 Name: @/path/to/secret")
			}
			name := strings.TrimSpace(raw[:colon])
			value := strings.TrimSpace(raw[colon+1:])
			if name == "" || value == "" {
				return nil, "", newUsageError("--callback-header 的名称与值不能为空")
			}
			if strings.HasPrefix(value, "@") {
				secretPath := strings.TrimSpace(strings.TrimPrefix(value, "@"))
				if secretPath == "" {
					return nil, "", newUsageError("--callback-header @ 后必须提供密钥文件路径")
				}
				secretBytes, err := readImportPassword(secretPath)
				if err != nil {
					return nil, "", newUsageError("读取 --callback-header 密钥文件失败：" + err.Error())
				}
				value = string(secretBytes)
				zeroSigningSecret(secretBytes)
			}
			if strings.ContainsAny(name, "\x00\r\n") || strings.ContainsAny(value, "\x00\r\n") {
				return nil, "", newUsageError("--callback-header 不能包含控制字符")
			}
			headers[name] = value
		}
	}
	var secret string
	if opts.CallbackSecretFile != "" {
		secretBytes, err := readImportPassword(opts.CallbackSecretFile)
		if err != nil {
			return nil, "", newUsageError("读取 --callback-secret-file 失败：" + err.Error())
		}
		secret = string(secretBytes)
		zeroSigningSecret(secretBytes)
		if len(secret) < 16 || len(secret) > 256 || strings.ContainsAny(secret, "\x00\r\n") {
			return nil, "", newUsageError("--callback-secret-file 内容长度须为 16–256 字节且不能包含控制字符")
		}
	}
	return headers, secret, nil
}

func parsePrivateServiceUseArgs(global *globalFlags, args []string) (name, inputPath, deviceID string, serviceArgs []string, err error) {
	opts, err := parsePrivateServiceUseOptions(global, args)
	return opts.Name, opts.InputPath, opts.DeviceID, opts.ServiceArgs, err
}

func parsePrivateServiceUseArgsWithKey(global *globalFlags, args []string) (name, inputPath, deviceID, idempotencyKey string, serviceArgs []string, err error) {
	opts, err := parsePrivateServiceUseOptions(global, args)
	return opts.Name, opts.InputPath, opts.DeviceID, opts.IdempotencyKey, opts.ServiceArgs, err
}

func parsePrivateServiceUseOptions(global *globalFlags, args []string) (privateServiceUseOptions, error) {
	var opts privateServiceUseOptions
	if len(args) < 1 {
		return opts, newUsageError("需要服务名")
	}
	opts.Name = strings.TrimSpace(args[0])
	consumeValue := func(flag string, index *int) (string, bool, error) {
		arg := args[*index]
		if strings.HasPrefix(arg, flag+"=") {
			val := strings.TrimPrefix(arg, flag+"=")
			if val == "" {
				return "", true, newUsageError(flag + " 不能为空")
			}
			return val, true, nil
		}
		if arg == flag {
			if *index+1 >= len(args) || args[*index+1] == "--" {
				return "", true, newUsageError(flag + " 需要一个值")
			}
			if args[*index+1] == "" {
				return "", true, newUsageError(flag + " 不能为空")
			}
			*index++
			return args[*index], true, nil
		}
		return "", false, nil
	}
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			opts.ServiceArgs = append(opts.ServiceArgs, args[i+1:]...)
			break
		}
		if consumed, parseErr := parseServiceUseGlobalFlag(global, args, &i); consumed {
			if parseErr != nil {
				return opts, parseErr
			}
			continue
		}
		if val, ok, err := consumeValue("--input", &i); ok {
			if err != nil {
				return opts, err
			}
			opts.InputPath = val
			continue
		}
		if val, ok, err := consumeValue("--device", &i); ok {
			if err != nil {
				return opts, err
			}
			opts.DeviceID = val
			continue
		}
		if val, ok, err := consumeValue("--idempotency-key", &i); ok {
			if err != nil {
				return opts, err
			}
			if !serviceIdempotencyKeyPattern.MatchString(val) {
				return opts, newUsageError("--idempotency-key 需要 16–128 位字母、数字、点、下划线、冒号或短横线")
			}
			opts.IdempotencyKey = val
			continue
		}
		if val, ok, err := consumeValue("--callback-url", &i); ok {
			if err != nil {
				return opts, err
			}
			opts.CallbackURL = strings.TrimSpace(val)
			continue
		}
		if val, ok, err := consumeValue("--callback-tunnel", &i); ok {
			if err != nil {
				return opts, err
			}
			opts.CallbackTunnelID = strings.TrimSpace(val)
			continue
		}
		if val, ok, err := consumeValue("--callback-event-type", &i); ok {
			if err != nil {
				return opts, err
			}
			opts.CallbackEventType = strings.TrimSpace(val)
			continue
		}
		if val, ok, err := consumeValue("--callback-secret-file", &i); ok {
			if err != nil {
				return opts, err
			}
			opts.CallbackSecretFile = strings.TrimSpace(val)
			continue
		}
		if val, ok, err := consumeValue("--callback-header", &i); ok {
			if err != nil {
				return opts, err
			}
			opts.CallbackHeaders = append(opts.CallbackHeaders, val)
			continue
		}
		opts.ServiceArgs = append(opts.ServiceArgs, arg)
	}
	if !validServiceName(opts.Name) {
		return opts, newUsageError("服务名需要 1-63 位小写字母、数字、点、下划线或短横线，且以字母或数字开头")
	}
	if opts.CallbackTunnelID != "" && !signingKeyIDPattern.MatchString(opts.CallbackTunnelID) {
		return opts, newUsageError("--callback-tunnel 必须是有效 UUID")
	}
	if opts.CallbackURL == "" && opts.CallbackTunnelID == "" && (opts.CallbackEventType != "" || opts.CallbackSecretFile != "" || len(opts.CallbackHeaders) > 0) {
		return opts, newUsageError("设置回调事件类型、签名密钥或自定义请求头时必须指定 --callback-url 或 --callback-tunnel")
	}
	if len(opts.CallbackHeaders) > 8 {
		return opts, newUsageError("--callback-header 最多允许 8 个自定义请求头")
	}
	if len(opts.ServiceArgs) > 64 {
		return opts, newUsageError("服务名之后最多允许 64 个服务参数")
	}
	total := 0
	for _, arg := range opts.ServiceArgs {
		if strings.IndexByte(arg, 0) >= 0 || len(arg) > 4096 {
			return opts, newUsageError("服务参数不能含 NUL，且单个参数不能超过 4096 字节")
		}
		total += len(arg)
	}
	if total > 8<<10 {
		return opts, newUsageError("服务参数总长度不能超过 8 KiB")
	}
	return opts, nil
}

func parseServiceUseGlobalFlag(global *globalFlags, args []string, index *int) (bool, error) {
	if global == nil {
		return false, nil
	}
	arg := args[*index]
	setString := func(name string, target *string) (bool, error) {
		if arg == name {
			if *index+1 >= len(args) || args[*index+1] == "--" {
				return true, newUsageError(name + " 需要一个值")
			}
			*target = args[*index+1]
			*index++
			return true, nil
		}
		if strings.HasPrefix(arg, name+"=") {
			*target = strings.TrimPrefix(arg, name+"=")
			return true, nil
		}
		return false, nil
	}
	for _, option := range []struct {
		name   string
		target *string
	}{
		{"--profile", &global.Profile}, {"--origin", &global.Origin}, {"--config", &global.Config}, {"--output", &global.Output}, {"-o", &global.Output},
	} {
		if consumed, err := setString(option.name, option.target); consumed {
			return true, err
		}
	}
	setBool := func(name string, target *bool) (bool, error) {
		if arg == name {
			*target = true
			return true, nil
		}
		if strings.HasPrefix(arg, name+"=") {
			value := strings.TrimPrefix(arg, name+"=")
			parsed, err := strconv.ParseBool(value)
			if err != nil {
				return true, newUsageError(name + " 需要 true 或 false")
			}
			*target = parsed
			return true, nil
		}
		return false, nil
	}
	for _, option := range []struct {
		name   string
		target *bool
	}{
		{"--insecure-skip-verify", &global.Insecure}, {"--quiet", &global.Quiet}, {"--debug", &global.Debug}, {"--dry-run", &global.DryRun},
	} {
		if consumed, err := setBool(option.name, option.target); consumed {
			return true, err
		}
	}
	return false, nil
}

const serviceAcceptanceTimeout = 90 * time.Second

func waitPrivateServiceAcceptance(ctx context.Context, client *apiclient.Client, device *localServiceDevice, jobID string) (string, error) {
	if client == nil || device == nil || jobID == "" {
		return "", fmt.Errorf("任务或设备凭据缺失")
	}
	waitCtx, cancel := context.WithTimeout(ctx, serviceAcceptanceTimeout)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		response, err := client.Do(waitCtx, apiclient.Request{
			Method:  http.MethodGet,
			Path:    "/api/service-jobs/" + url.PathEscape(jobID),
			Headers: http.Header{"X-Hive-Device": []string{device.Secret}},
		})
		if err != nil {
			return "", err
		}
		var value any
		if err := json.Unmarshal(response.Body, &value); err != nil {
			return "", fmt.Errorf("无法解析服务任务状态")
		}
		job := objectOf(value)
		if nested, ok := job["job"].(map[string]any); ok {
			job = nested
		}
		state := strings.TrimSpace(output.Field(job, "state"))
		switch state {
		case "running", "succeeded", "failed":
			if state == "failed" {
				return "", fmt.Errorf("提供端任务失败：%s", output.Field(job, "failure"))
			}
			return state, nil
		case "uploading":
		default:
			return "", fmt.Errorf("服务端返回未知任务状态 %q", state)
		}
		select {
		case <-waitCtx.Done():
			return "", waitCtx.Err()
		case <-ticker.C:
		}
	}
}

func newServiceStatusCommand(a *App) *cobra.Command {
	var deviceID string
	command := &cobra.Command{
		Use:   "status <job-id>",
		Short: "查询内部服务任务状态",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("job id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			value, err := callAPIWithHeaders(cmd, auth.Client, http.MethodGet, "/api/service-jobs/"+url.PathEscape(id), nil,
				http.Header{"X-Hive-Device": []string{device.Secret}})
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			job := objectOf(value)
			if len(job) == 0 {
				return newCLIError("解析任务状态响应失败：对象为空")
			}
			return a.renderValue(auth.Resolved, job, "table", func() error {
				rows := [][2]string{
					{"JOB ID", output.Field(job, "id")},
					{"SERVICE", output.Field(job, "serviceName")},
					{"STATE", output.Field(job, "state")},
					{"INPUT", fmt.Sprintf("%s bytes / %s", output.Field(job, "inputBytes"), output.Field(job, "inputSha256"))},
					{"OUTPUT", fmt.Sprintf("%s bytes / %s", output.Field(job, "outputBytes"), output.Field(job, "outputSha256"))},
					{"FAILURE", output.Field(job, "failure")},
				}
				if cbSummary := formatServiceJobCallbackSummary(objectOf(job["callback"])); cbSummary != "" {
					rows = append(rows, [2]string{"CALLBACK", cbSummary})
				}
				return writeDetailTable(a.Out, rows)
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "创建任务的本地设备 ID（多个时必填）")
	return command
}

func newServiceFetchCommand(a *App) *cobra.Command {
	var deviceID, destination, idempotencyKey string
	command := &cobra.Command{
		Use:   "fetch <job-id>",
		Short: "领取并校验服务任务产物",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("job id 不能为空")
			}
			if strings.TrimSpace(destination) == "" {
				return newUsageError("--out 必填")
			}
			if idempotencyKey != "" && !serviceIdempotencyKeyPattern.MatchString(idempotencyKey) {
				return newUsageError("--idempotency-key 需要 16–128 位字母、数字、点、下划线、冒号或短横线")
			}
			outputFile, err := prepareOutputFile(destination)
			if err != nil {
				return newUsageError("无法准备输出文件：" + err.Error())
			}
			defer outputFile.cleanup()
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			headers := http.Header{"X-Hive-Device": []string{device.Secret}}
			if idempotencyKey != "" {
				headers.Set("Idempotency-Key", idempotencyKey)
			}
			value, err := callAPIWithHeaders(cmd, auth.Client, http.MethodPost, "/api/service-jobs/"+url.PathEscape(id)+"/downloads", map[string]any{}, headers)
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			response := objectOf(value)
			transferID := output.Field(response, "downloadTransferId")
			if transferID == "" {
				return newCLIError("领取响应缺少下载传输 ID")
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Minute)
			defer cancel()
			bytes, digest, err := receiveTransfer(ctx, auth, device, transferID, outputFile.file, "caller", int64Number(response["outputBytes"]), output.Field(response, "outputSha256"), "")
			if err != nil {
				return newCLIError("下载服务产物失败：" + err.Error())
			}
			if bytes != int64Number(response["outputBytes"]) || digest != output.Field(response, "outputSha256") {
				return newCLIError("下载产物与 Hive 记录的长度或 SHA-256 不一致，文件未安装到目标路径")
			}
			if err := outputFile.commit(); err != nil {
				return newCLIError("产物校验通过，但无法安装到目标路径：" + err.Error())
			}
			return a.renderValue(auth.Resolved, map[string]any{"jobId": id, "path": destination, "bytes": bytes, "sha256": digest}, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"JOB ID", id}, {"OUTPUT", destination}, {"BYTES", fmt.Sprint(bytes)}, {"SHA-256", digest}})
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "创建任务的本地设备 ID（多个时必填）")
	command.Flags().StringVar(&destination, "out", "", "产物保存路径（必填）")
	command.Flags().StringVar(&idempotencyKey, "idempotency-key", "", "领取结果时用于安全重试的幂等键")
	_ = command.MarkFlagRequired("out")
	return command
}

func newServiceServeCommand(a *App) *cobra.Command {
	var deviceID string
	command := &cobra.Command{
		Use:   "serve",
		Short: "长期监听任务并在本机运行已登记服务",
		Long: `连接 Hive 提供端 WebSocket。收到任务后按本地 0600 服务定义定位 argv，
通过 exec.CommandContext 直接运行，不经过 shell。命令收到 inputPath outputPath 两个
末尾参数，且提供 HIVE_SERVICE_INPUT_FILE / HIVE_SERVICE_OUTPUT_FILE 环境变量。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return newCLIError("hive service serve 不支持 --dry-run")
			}
			a.info("正在监听设备 %s 的内部服务任务；按 Ctrl-C 退出。", device.ID)
			return servePrivateServices(cmd.Context(), auth, device, a)
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "监听的提供端设备 ID（多个时必填）")
	return command
}

type serviceWorkerResult struct {
	jobID      string
	transferID string
	download   bool
	err        error
	event      serviceEventMessage
}

// serviceJobReconciler retries a failed worker against the same job. An
// acceptance-report failure resumes at input_ready so the command is not
// executed before the server acknowledges the job; all other transient
// failures resume at resume_running. It never replays the original job event,
// so a custom command is not executed a second time. Attempts are bounded per
// connection; once exhausted the server lease expiry path remains the only
// recovery.
type serviceReconcileState struct {
	event    serviceEventMessage
	attempts int
	due      time.Time
	inflight bool
}

type serviceJobReconciler struct {
	entries     map[string]*serviceReconcileState
	maxAttempts int
	baseDelay   time.Duration
}

func newServiceJobReconciler() *serviceJobReconciler {
	return &serviceJobReconciler{entries: make(map[string]*serviceReconcileState), maxAttempts: 3, baseDelay: time.Second}
}

func (r *serviceJobReconciler) Schedule(event serviceEventMessage, cause error, now time.Time) bool {
	if event.JobID == "" {
		return false
	}
	state := r.entries[event.JobID]
	if state == nil {
		state = &serviceReconcileState{}
		r.entries[event.JobID] = state
	}
	state.attempts++
	if state.attempts > r.maxAttempts {
		delete(r.entries, event.JobID)
		return false
	}
	if errors.Is(cause, errServiceAcceptancePending) {
		event.Type = "input_ready"
	} else {
		event.Type = "resume_running"
	}
	state.event = event
	state.inflight = false
	delay := r.baseDelay * time.Duration(1<<(state.attempts-1))
	if delay > 5*time.Second {
		delay = 5 * time.Second
	}
	state.due = now.Add(delay)
	return true
}

func (r *serviceJobReconciler) Due(now time.Time) []serviceEventMessage {
	out := make([]serviceEventMessage, 0)
	for _, state := range r.entries {
		if state.inflight || state.due.After(now) {
			continue
		}
		state.inflight = true
		out = append(out, state.event)
	}
	return out
}

func (r *serviceJobReconciler) Finish(jobID string) {
	delete(r.entries, jobID)
}

// isTransientServiceWorkerError decides whether the same job may be
// reconciled locally. Explicit 4xx/business outcomes and local validation
// failures are terminal for this attempt.
func isTransientServiceWorkerError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errServiceTransientWorker) {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var apiErr *apiclient.Error
	if errors.As(err, &apiErr) {
		return apiErr.Status >= 500 || apiErr.Status == http.StatusTooManyRequests || apiErr.Status == http.StatusRequestTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	return false
}

type privateServiceOutputManifest struct {
	JobID         string   `json:"jobId"`
	ServiceID     string   `json:"serviceId"`
	Preset        string   `json:"preset"`
	SigningKeyID  string   `json:"signingKeyId,omitempty"`
	LineageRootID string   `json:"lineageRootId,omitempty"`
	LineageKeyIDs []string `json:"lineageKeyIds,omitempty"`
	InputPresent  bool     `json:"inputPresent"`
	InputBytes    int64    `json:"inputBytes"`
	InputSHA256   string   `json:"inputSha256"`
	OutputBytes   int64    `json:"outputBytes"`
	OutputSHA256  string   `json:"outputSha256"`
}

func privateServiceOutputManifestPath(workDir, jobID string) string {
	return filepath.Join(workDir, jobID+".output.manifest.json")
}

func verifyPrivateServiceOutput(outputPath, manifestPath string) (*privateServiceOutputManifest, error) {
	if err := requirePrivateRegularFile(manifestPath); err != nil {
		return nil, fmt.Errorf("result manifest is missing or unsafe")
	}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}
	var manifest privateServiceOutputManifest
	if err := json.Unmarshal(data, &manifest); err != nil || manifest.JobID == "" || manifest.ServiceID == "" || len(manifest.InputSHA256) != 64 || len(manifest.OutputSHA256) != 64 || manifest.OutputBytes < 0 || manifest.OutputBytes > serviceMaxTransferBytes {
		return nil, fmt.Errorf("result manifest is invalid")
	}
	if (manifest.SigningKeyID != "" && !signingKeyIDPattern.MatchString(manifest.SigningKeyID)) ||
		(manifest.Preset != "command" && manifest.SigningKeyID == "") ||
		(manifest.LineageRootID == "" && len(manifest.LineageKeyIDs) != 0) ||
		(manifest.LineageRootID != "" && (len(manifest.LineageKeyIDs) == 0 || !strings.EqualFold(manifest.LineageRootID, manifest.LineageKeyIDs[0]))) {
		return nil, fmt.Errorf("result manifest signing key history is invalid")
	}
	seenLineage := make(map[string]bool, len(manifest.LineageKeyIDs))
	for _, id := range manifest.LineageKeyIDs {
		if !signingKeyIDPattern.MatchString(id) || seenLineage[strings.ToLower(id)] {
			return nil, fmt.Errorf("result manifest signing key history contains an invalid key ID")
		}
		seenLineage[strings.ToLower(id)] = true
	}
	if err := requirePrivateRegularFile(outputPath); err != nil {
		return nil, fmt.Errorf("result output is missing or unsafe")
	}
	file, err := os.Open(outputPath)
	if err != nil {
		return nil, err
	}
	actualBytes, actualHash, err := hashReader(file)
	_ = file.Close()
	if err != nil || actualBytes != manifest.OutputBytes || actualHash != manifest.OutputSHA256 {
		return nil, fmt.Errorf("result output does not match its durable manifest")
	}
	return &manifest, nil
}

type serviceTaskControllers struct {
	mu        sync.Mutex
	active    map[string]context.CancelFunc
	cancelled map[string]struct{}
}

func newServiceTaskControllers() *serviceTaskControllers {
	return &serviceTaskControllers{active: make(map[string]context.CancelFunc), cancelled: make(map[string]struct{})}
}

func (c *serviceTaskControllers) start(parent context.Context, jobID string) (context.Context, context.CancelFunc, bool) {
	ctx, cancel := context.WithCancel(parent)
	c.mu.Lock()
	if _, stopped := c.cancelled[jobID]; stopped {
		c.mu.Unlock()
		cancel()
		return nil, func() {}, false
	}
	c.active[jobID] = cancel
	c.mu.Unlock()
	return ctx, cancel, true
}

func (c *serviceTaskControllers) finish(jobID string) {
	c.mu.Lock()
	delete(c.active, jobID)
	delete(c.cancelled, jobID)
	c.mu.Unlock()
}

func (c *serviceTaskControllers) wasCancelled(jobID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, cancelled := c.cancelled[jobID]
	return cancelled
}

func (c *serviceTaskControllers) cancel(jobID string) {
	if jobID == "" {
		return
	}
	c.mu.Lock()
	c.cancelled[jobID] = struct{}{}
	cancel := c.active[jobID]
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func cleanupCancelledPrivateServiceJob(app *App, auth *authContext, event serviceEventMessage) {
	if !signingKeyIDPattern.MatchString(event.JobID) {
		return
	}
	workDir, err := privateServiceDir(app, auth.Resolved.Profile, "jobs")
	if err != nil {
		app.warn("已撤销任务的本机文件未能清理：%s", err)
		return
	}
	statePath := filepath.Join(workDir, event.JobID+".notary-state.json")
	outputTempPath := serviceOutputTempPath(workDir, event.JobID, event.InputFormat)
	for _, path := range []string{
		filepath.Join(workDir, event.JobID+".input"),
		filepath.Join(workDir, event.JobID+".output"),
		privateServiceOutputManifestPath(workDir, event.JobID),
		outputTempPath,
		statePath,
		appleStagingArtifactPath(statePath, outputTempPath),
	} {
		info, statErr := os.Lstat(path)
		if errors.Is(statErr, os.ErrNotExist) {
			continue
		}
		if statErr != nil {
			app.warn("已撤销任务的本机文件状态无法读取：%s", statErr)
			continue
		}
		if info.IsDir() {
			app.warn("已撤销任务遗留目录未自动删除：%s", path)
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			app.warn("已撤销任务的本机文件未能清理：%s", err)
		}
	}
}

type privateServiceLockedWriter struct {
	mu  sync.Mutex
	dst io.Writer
}

func (w *privateServiceLockedWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dst.Write(data)
}

func servePrivateServices(ctx context.Context, auth *authContext, device *localServiceDevice, app *App) error {
	artifactCleaner, err := newServiceArtifactCleaner(app, auth.Resolved.Profile)
	if err != nil {
		return err
	}
	defer artifactCleaner.close()
	backoff := time.Second
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		cleanServiceArtifactBatch(artifactCleaner, app)
		// Re-read the device credential before every websocket attempt so a rotation
		// that happened while serve was running (and whose old overlap ended) is
		// picked up instead of retrying forever with the revoked secret.
		refreshed, _, reloadErr := app.selectServiceDevice(auth, device.ID)
		if reloadErr != nil {
			// In-memory devices (tests and ephemeral callers) need no file reload;
			// only a stored credential is refreshed between connections.
			if device.ID == "" || device.Secret == "" {
				app.warn("服务设备凭据读取失败：%v；%s 后重试", reloadErr, backoff)
				if !waitContext(ctx, backoff) {
					return nil
				}
				if backoff < 30*time.Second {
					backoff *= 2
				}
				continue
			}
		} else if refreshed != nil && refreshed.Secret != "" {
			device = refreshed
		}
		if device.Secret == "" {
			app.warn("服务设备凭据为空；%s 后重试", backoff)
			if !waitContext(ctx, backoff) {
				return nil
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		conn, _, err := dialPrivateWebSocket(ctx, auth, "/api/services/listen", url.Values{}, device.Secret)
		if err != nil {
			app.warn("服务任务连接失败：%v；%s 后重试", err, backoff)
			if !waitContext(ctx, backoff) {
				return nil
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
		connectionApp := *app
		connectionApp.Err = &privateServiceLockedWriter{dst: app.Err}
		providerCtx, providerCancel := context.WithCancel(ctx)
		events := make(chan serviceEventMessage, 32)
		readErrors := make(chan error, 1)
		go func() {
			defer close(events)
			for {
				_, data, err := conn.Read(providerCtx)
				if err != nil {
					select {
					case readErrors <- err:
					default:
					}
					providerCancel()
					return
				}
				var event serviceEventMessage
				if json.Unmarshal(data, &event) != nil || event.Type == "" {
					continue
				}
				select {
				case events <- event:
				case <-providerCtx.Done():
					return
				default:
					select {
					case readErrors <- fmt.Errorf("服务任务事件队列已满"):
					default:
					}
					providerCancel()
					return
				}
			}
		}()
		taskEvents := make(chan serviceEventMessage, serviceWorkerQueueSize)
		downloadEvents := make(chan serviceEventMessage, serviceWorkerQueueSize)
		workerResults := make(chan serviceWorkerResult, serviceWorkerQueueSize*2)
		workerDone := make(chan struct{})
		taskControllers := newServiceTaskControllers()
		var workers sync.WaitGroup
		for range serviceTaskWorkerCount {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for {
					select {
					case <-providerCtx.Done():
						return
					case event := <-taskEvents:
						taskCtx, taskCancel, allowed := taskControllers.start(providerCtx, event.JobID)
						if !allowed {
							select {
							case workerResults <- serviceWorkerResult{jobID: event.JobID}:
							case <-providerCtx.Done():
								return
							}
							continue
						}
						var taskErr error
						switch event.Type {
						case "job":
							taskErr = processPrivateServiceJob(taskCtx, auth, device, event, &connectionApp)
						case "resume_running", "input_ready":
							taskErr = recoverPrivateServiceJob(taskCtx, auth, device, event, &connectionApp)
						case "job_error":
							taskErr = reportPrivateServiceJobError(taskCtx, auth, device, event)
						}
						wasCancelled := taskCtx.Err() != nil
						explicitlyCancelled := taskControllers.wasCancelled(event.JobID)
						taskControllers.finish(event.JobID)
						taskCancel()
						if explicitlyCancelled {
							cleanupCancelledPrivateServiceJob(&connectionApp, auth, event)
						}
						result := serviceWorkerResult{jobID: event.JobID, event: event}
						if taskErr != nil && !wasCancelled {
							result.err = taskErr
						}
						select {
						case workerResults <- result:
						case <-providerCtx.Done():
							return
						}
					}
				}
			}()
		}
		for range serviceDownloadWorkerCount {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for {
					select {
					case <-providerCtx.Done():
						return
					case event := <-downloadEvents:
						err := servePrivateServiceDownload(providerCtx, auth, device, event, &connectionApp)
						result := serviceWorkerResult{jobID: event.JobID, transferID: event.TransferID, download: true, err: err}
						select {
						case workerResults <- result:
						case <-providerCtx.Done():
							return
						}
					}
				}
			}()
		}
		go func() {
			workers.Wait()
			close(workerDone)
		}()
		scheduledJobs := make(map[string]struct{})
		scheduledDownloads := make(map[string]struct{})
		reconciler := newServiceJobReconciler()
		reconcileTicker := time.NewTicker(250 * time.Millisecond)
		artifactGCTicker := time.NewTicker(time.Minute)
		connected := true
		for connected {
			select {
			case <-ctx.Done():
				connected = false
			case <-providerCtx.Done():
				connected = false
			case err := <-readErrors:
				if err != nil {
					connectionApp.warn("服务任务连接已断开：%v", err)
				}
				connected = false
			case <-artifactGCTicker.C:
				cleanServiceArtifactBatch(artifactCleaner, &connectionApp)
			case <-reconcileTicker.C:
				for _, event := range reconciler.Due(time.Now()) {
					select {
					case taskEvents <- event:
					case <-providerCtx.Done():
						connected = false
					}
				}
			case result := <-workerResults:
				if result.download {
					delete(scheduledDownloads, result.transferID)
					if result.err != nil && providerCtx.Err() == nil {
						connectionApp.warn("任务 %s 产物发送失败，将由服务端轮询补投：%v", result.jobID, result.err)
					}
					continue
				}
				if result.err != nil && providerCtx.Err() == nil && isTransientServiceWorkerError(result.err) && result.event.JobID != "" && result.event.Type != "job_error" {
					if reconciler.Schedule(result.event, result.err, time.Now()) {
						connectionApp.warn("任务 %s 暂时失败，将在同一任务上有限重试：%v", result.jobID, result.err)
						continue
					}
					connectionApp.warn("任务 %s 临时错误重试已耗尽，将继续依赖服务端租约恢复：%v", result.jobID, result.err)
				}
				reconciler.Finish(result.jobID)
				delete(scheduledJobs, result.jobID)
				if result.err != nil && providerCtx.Err() == nil {
					connectionApp.warn("任务 %s 执行未完成：%v", result.jobID, result.err)
				}
			case event, ok := <-events:
				if !ok {
					connected = false
					continue
				}
				if event.Type == "cancel" {
					reconciler.Finish(event.JobID)
					if _, exists := scheduledJobs[event.JobID]; exists {
						taskControllers.cancel(event.JobID)
					}
					continue
				}
				if event.Type == "job" || event.Type == "resume_running" || event.Type == "input_ready" || event.Type == "job_error" {
					if event.JobID != "" {
						if _, exists := scheduledJobs[event.JobID]; exists {
							continue
						}
						scheduledJobs[event.JobID] = struct{}{}
					}
					select {
					case taskEvents <- event:
					case <-providerCtx.Done():
						connected = false
					}
				} else if event.Type == "download" {
					if event.TransferID == "" {
						continue
					}
					if _, exists := scheduledDownloads[event.TransferID]; exists {
						continue
					}
					scheduledDownloads[event.TransferID] = struct{}{}
					select {
					case downloadEvents <- event:
					case <-providerCtx.Done():
						connected = false
					}
				}
			}
		}
		providerCancel()
		reconcileTicker.Stop()
		artifactGCTicker.Stop()
		_ = conn.CloseNow()
		<-workerDone
		if ctx.Err() != nil {
			return nil
		}
		if !waitContext(ctx, backoff) {
			return nil
		}
	}
}

func cleanServiceArtifactBatch(cleaner *serviceArtifactCleaner, app *App) {
	removed, err := cleaner.cleanBatch(time.Now(), serviceLocalGCBatchSize)
	if err != nil {
		app.warn("旧服务任务文件清理失败：%v", err)
		return
	}
	if removed > 0 {
		app.info("已清理 %d 个超过 14 天的服务任务文件。", removed)
	}
}

func reportPrivateServiceJobError(ctx context.Context, auth *authContext, device *localServiceDevice, event serviceEventMessage) error {
	if strings.TrimSpace(event.JobID) == "" {
		return fmt.Errorf("job_error 事件缺少 jobId")
	}
	return reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{
		"action":  "failed",
		"failure": "execution_failed",
	})
}

func processPrivateServiceJob(ctx context.Context, auth *authContext, device *localServiceDevice, event serviceEventMessage, app *App) error {
	if event.Type == "input_ready" {
		return recoverPrivateServiceJob(ctx, auth, device, event, app)
	}
	if event.LeaseToken == "" {
		return fmt.Errorf("任务事件缺少执行租约令牌")
	}
	if !signingKeyIDPattern.MatchString(event.JobID) || !signingKeyIDPattern.MatchString(event.ServiceID) ||
		(event.InputPresent && event.TransferID == "") || (!event.InputPresent && event.TransferID != "") {
		return fmt.Errorf("任务事件缺少 jobId/serviceId，或 transferId 与 inputPresent 不一致")
	}
	definition, err := readStableLocalServiceDefinition(ctx, app, auth, event.ServiceID)
	if err != nil {
		return reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
	}
	if err := verifyServiceDefinitionSigningKey(ctx, app, auth, device, event, definition); err != nil {
		failure := "execution_failed"
		if definition.Preset != "command" {
			failure = "signing_failed"
		}
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": failure})
		return fmt.Errorf("本地签名密钥未通过 Hive 清单和证书校验：%w", err)
	}
	if !servicePresetAcceptsFormat(definition.Preset, event.InputFormat) {
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
		return fmt.Errorf("输入制品格式与服务预设不匹配")
	}
	if !event.InputPresent && definition.Preset != "command" {
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
		return fmt.Errorf("签名预设需要输入制品")
	}
	if !event.InputPresent && (event.InputBytes != 0 || event.InputSHA256 != hex.EncodeToString(emptyServiceInputSHA256[:])) {
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
		return fmt.Errorf("无输入任务的长度或摘要无效")
	}
	if len(event.Args) > 64 {
		return fmt.Errorf("任务参数数量超过限制")
	}
	workDir, err := privateServiceDir(app, auth.Resolved.Profile, "jobs")
	if err != nil {
		return err
	}
	if err := ensurePrivateDirectory(workDir); err != nil {
		return err
	}
	inputPath := ""
	inputBytes := int64(0)
	inputHash := hex.EncodeToString(emptyServiceInputSHA256[:])
	if event.InputPresent {
		inputPath = filepath.Join(workDir, event.JobID+".input")
		inputFile, err := os.OpenFile(inputPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			if !os.IsExist(err) {
				return err
			}
			info, statErr := os.Lstat(inputPath)
			if statErr != nil || !privateFileIsProtected(info, inputPath) || info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("拒绝覆盖非普通任务临时文件")
			}
			if removeErr := os.Remove(inputPath); removeErr != nil {
				return removeErr
			}
			inputFile, err = os.OpenFile(inputPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}
		}
		if err := inputFile.Chmod(0o600); err != nil {
			_ = inputFile.Close()
			_ = os.Remove(inputPath)
			return err
		}
		if err := protectPrivateFileACL(inputPath); err != nil {
			_ = inputFile.Close()
			_ = os.Remove(inputPath)
			return err
		}
		defer func() { _ = inputFile.Close() }()
		transferCtx, cancel := context.WithTimeout(ctx, 6*time.Hour)
		inputBytes, inputHash, err = receiveTransfer(transferCtx, auth, device, event.TransferID, inputFile, "provider", event.InputBytes, event.InputSHA256, event.LeaseToken)
		cancel()
		if err != nil {
			_ = os.Remove(inputPath)
			_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
			return err
		}
		if inputBytes != event.InputBytes || inputHash != event.InputSHA256 {
			_ = os.Remove(inputPath)
			_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
			return fmt.Errorf("输入文件与任务事件中的长度或摘要不一致")
		}
		if err := inputFile.Sync(); err != nil {
			_ = os.Remove(inputPath)
			_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
			return err
		}
		if err := inputFile.Close(); err != nil {
			_ = os.Remove(inputPath)
			_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
			return err
		}
		if err := syncPrivateDirectory(workDir); err != nil {
			_ = os.Remove(inputPath)
			_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
			return fmt.Errorf("输入文件目录项未能持久化")
		}
	}
	if err := reportServiceJobAccepted(ctx, auth, device, event.JobID, event.LeaseToken, inputBytes, inputHash); err != nil {
		return err
	}
	return executeVerifiedPrivateService(ctx, auth, device, event, definition, inputPath, workDir, inputBytes, inputHash, app)
}

func localInputFormat(inputPath, preset string) (string, error) {
	extension := strings.ToLower(filepath.Ext(inputPath))
	format := "bin"
	switch extension {
	case ".apk":
		format = "apk"
	case ".dmg":
		format = "dmg"
	case ".pkg":
		format = "pkg"
	case ".zip":
		format = "zip"
	case ".tar":
		format = "tar"
	}
	switch preset {
	case "command":
		return format, nil
	case "android-sign":
		if format != "apk" {
			return "", fmt.Errorf("android-sign 仅接受 .apk 文件")
		}
	case "apple-sign", "apple-notarize":
		if format != "dmg" && format != "pkg" {
			return "", fmt.Errorf("Apple 签名预设仅接受 .dmg 或 .pkg 文件")
		}
	default:
		return "", fmt.Errorf("未知服务预设")
	}
	return format, nil
}

func servicePresetAcceptsFormat(preset, format string) bool {
	switch preset {
	case "command":
		return format == "bin" || format == "apk" || format == "dmg" || format == "pkg" || format == "zip" || format == "tar"
	case "android-sign":
		return format == "apk"
	case "apple-sign", "apple-notarize":
		return format == "dmg" || format == "pkg"
	default:
		return false
	}
}

func recoverPrivateServiceJob(ctx context.Context, auth *authContext, device *localServiceDevice, event serviceEventMessage, app *App) error {
	if !signingKeyIDPattern.MatchString(event.JobID) || !signingKeyIDPattern.MatchString(event.ServiceID) {
		return fmt.Errorf("input_ready 事件缺少 jobId 或 serviceId")
	}
	if event.LeaseToken == "" {
		return fmt.Errorf("恢复事件缺少执行租约令牌")
	}
	workDir, err := privateServiceDir(app, auth.Resolved.Profile, "jobs")
	if err != nil {
		return err
	}
	definition, err := readStableLocalServiceDefinition(ctx, app, auth, event.ServiceID)
	if err != nil {
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return err
	}
	inputPath := filepath.Join(workDir, event.JobID+".input")
	outputPath := filepath.Join(workDir, event.JobID+".output")
	if info, statErr := os.Lstat(outputPath); statErr == nil {
		if !privateFileIsProtected(info, outputPath) || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("恢复发现的输出制品权限不安全")
		}
		manifest, verifyErr := verifyPrivateServiceOutput(outputPath, privateServiceOutputManifestPath(workDir, event.JobID))
		if verifyErr != nil || manifest.JobID != event.JobID || manifest.ServiceID != event.ServiceID || manifest.Preset != definition.Preset || !serviceOutputManifestMatchesEvent(manifest, event) {
			_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
			return fmt.Errorf("本地任务结果缺少匹配的持久化完成证明")
		}
		if manifest.InputPresent != event.InputPresent || manifest.InputBytes != event.InputBytes || manifest.InputSHA256 != event.InputSHA256 {
			_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
			return fmt.Errorf("本地任务结果的输入摘要与服务端事件不匹配")
		}
		if definition.Preset == "apple-notarize" {
			state, stateErr := readAppleNotaryState(filepath.Join(workDir, event.JobID+".notary-state.json"))
			outputHash, hashErr := signingFileSHA256(outputPath)
			if stateErr != nil || hashErr != nil || state.FinalSHA == "" || state.FinalSHA != outputHash {
				return fmt.Errorf("恢复发现的 Apple 产物与已验签公证状态不匹配")
			}
		}
		return reportServiceOutput(ctx, auth, device, event, outputPath, app)
	} else if !os.IsNotExist(statErr) {
		return fmt.Errorf("读取本地任务结果状态：%w", statErr)
	}
	if err := verifyServiceDefinitionSigningKey(ctx, app, auth, device, event, definition); err != nil {
		failure := "execution_failed"
		if definition.Preset != "command" {
			failure = "signing_failed"
		}
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": failure})
		return fmt.Errorf("本地签名密钥未通过 Hive 清单和证书校验：%w", err)
	}
	if event.Type == "resume_running" && definition.Preset == "command" {
		// Arbitrary registered commands can have non-idempotent external side
		// effects. If the provider lost its lease without a durable result, do
		// not invoke the command a second time. A finished local result above is
		// safe to report, while an ambiguous run ends visibly and can be retried
		// as a new caller-created job.
		_ = os.Remove(inputPath)
		_ = os.Remove(privateServiceOutputManifestPath(workDir, event.JobID))
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return fmt.Errorf("自定义命令在提供端断开前没有留下可恢复结果，为避免重复外部操作已停止重放；请查询状态并按需新建任务")
	}
	if !event.InputPresent {
		if definition.Preset != "command" || event.TransferID != "" || event.InputBytes != 0 || event.InputSHA256 != hex.EncodeToString(emptyServiceInputSHA256[:]) || event.InputFormat != "bin" {
			_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
			return fmt.Errorf("无输入恢复任务元数据无效")
		}
		if event.Type != "resume_running" {
			if err := reportServiceJobAccepted(ctx, auth, device, event.JobID, event.LeaseToken, 0, event.InputSHA256); err != nil {
				return fmt.Errorf("受理无输入服务任务失败：%w", err)
			}
		}
		return executeVerifiedPrivateService(ctx, auth, device, event, definition, "", workDir, 0, event.InputSHA256, app)
	}
	info, err := os.Lstat(inputPath)
	if err != nil {
		failure := "任务输入没有安全的本地恢复文件；请重新提交服务任务"
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
		return fmt.Errorf("%s", failure)
	}
	if !privateFileIsProtected(info, inputPath) || info.Mode()&os.ModeSymlink != 0 {
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
		return fmt.Errorf("恢复输入必须是权限为 0600 的普通文件")
	}
	if event.InputBytes < 0 || event.InputBytes > serviceMaxTransferBytes || len(event.InputSHA256) != 64 {
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
		return fmt.Errorf("input_ready 事件的输入摘要无效")
	}
	if !servicePresetAcceptsFormat(definition.Preset, event.InputFormat) {
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
		return fmt.Errorf("输入制品格式与服务预设不匹配")
	}
	input, err := os.Open(inputPath)
	if err != nil {
		return err
	}
	inputBytes, inputHash, hashErr := hashReader(input)
	_ = input.Close()
	if hashErr != nil || inputBytes != event.InputBytes || inputHash != event.InputSHA256 {
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
		return fmt.Errorf("本地恢复输入的长度或 SHA-256 与事件不符")
	}
	if len(event.Args) > 64 {
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "invalid_input"})
		return fmt.Errorf("恢复事件的参数数量超过限制")
	}
	if event.Type != "resume_running" {
		if err := reportServiceJobAccepted(ctx, auth, device, event.JobID, event.LeaseToken, inputBytes, inputHash); err != nil {
			return fmt.Errorf("重新受理已完成上传的任务失败：%w", err)
		}
	}
	return executeVerifiedPrivateService(ctx, auth, device, event, definition, inputPath, workDir, inputBytes, inputHash, app)
}

func executeVerifiedPrivateService(ctx context.Context, auth *authContext, device *localServiceDevice, event serviceEventMessage, definition *localServiceDefinition, inputPath, workDir string, inputBytes int64, inputHash string, app *App) error {
	outputPath := serviceOutputTempPath(workDir, event.JobID, event.InputFormat)
	statePath := filepath.Join(workDir, event.JobID+".notary-state.json")
	resumingStapledOutput := false
	if definition.Preset == "apple-notarize" {
		resumingStapledOutput = hasMatchingAppleOutput(outputPath, statePath)
	}
	if !resumingStapledOutput {
		if err := removeRegularFileIfPresent(outputPath); err != nil {
			_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
			return err
		}
	}
	var executeErr error
	switch definition.Preset {
	case "command":
		execCtx, execCancel := context.WithTimeout(ctx, 6*time.Hour)
		argv := append([]string(nil), definition.Command[1:]...)
		argv = append(argv, event.Args...)
		process := exec.CommandContext(execCtx, definition.Command[0], argv...)
		process.Dir = definition.WorkingDirectory
		if event.InputPresent {
			argv = append(argv, inputPath, outputPath)
			process = exec.CommandContext(execCtx, definition.Command[0], argv...)
			process.Dir = definition.WorkingDirectory
			process.Env = serviceCommandEnvironment(inputPath, outputPath, event.JobID)
			executeErr = runServiceCommandWithOutputLimit(execCtx, process, outputPath, serviceMaxTransferBytes)
		} else {
			stdout, openErr := os.OpenFile(outputPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if openErr != nil {
				executeErr = openErr
			} else {
				if aclErr := protectPrivateFileACL(outputPath); aclErr != nil {
					_ = stdout.Close()
					_ = os.Remove(outputPath)
					executeErr = aclErr
					execCancel()
					break
				}
				process.Stdout = &boundedServiceWriter{writer: stdout, limit: serviceMaxTransferBytes}
				process.Stderr = io.Discard
				process.Env = serviceCommandEnvironment("", "", event.JobID)
				executeErr = runServiceCommandWithOutputLimit(execCtx, process, outputPath, serviceMaxTransferBytes)
				if syncErr := stdout.Sync(); executeErr == nil {
					executeErr = syncErr
				}
				if closeErr := stdout.Close(); executeErr == nil {
					executeErr = closeErr
				}
			}
		}
		execCancel()
	case "android-sign":
		if err := verifyServiceDefinitionSigningKey(ctx, app, auth, device, event, definition); err != nil {
			executeErr = fmt.Errorf("%w: %v", errSigningIdentityUnverified, err)
		} else if definition.AndroidBundle == nil {
			executeErr = fmt.Errorf("Android signing bundle is missing")
		} else {
			execCtx, execCancel := context.WithTimeout(ctx, 6*time.Hour)
			executeErr = signAndroidArtifact(execCtx, inputPath, outputPath, *definition.AndroidBundle)
			execCancel()
		}
	case "apple-sign":
		if err := verifyServiceDefinitionSigningKey(ctx, app, auth, device, event, definition); err != nil {
			executeErr = fmt.Errorf("%w: %v", errSigningIdentityUnverified, err)
		} else {
			execCtx, execCancel := context.WithTimeout(ctx, appleSigningTimeout)
			executeErr = signAppleArtifactOnly(execCtx, inputPath, outputPath, definition.AppleIdentity)
			execCancel()
		}
	case "apple-notarize":
		if err := verifyServiceDefinitionSigningKey(ctx, app, auth, device, event, definition); err != nil {
			executeErr = fmt.Errorf("%w: %v", errSigningIdentityUnverified, err)
		} else {
			execCtx, execCancel := context.WithTimeout(ctx, appleSigningTimeout)
			executeErr = signAppleArtifactResumable(execCtx, inputPath, outputPath, statePath, definition.AppleIdentity, definition.NotaryProfile)
			execCancel()
		}
	default:
		executeErr = fmt.Errorf("unsupported service preset")
	}
	if executeErr != nil {
		if ctx.Err() != nil {
			_ = os.Remove(outputPath)
			// The provider lease is tied to this listener connection. Preserve a
			// verified local input so a later lease can resume the same job.
			return fmt.Errorf("local %s execution interrupted by provider disconnect", definition.Preset)
		}
		if definition.Preset == "apple-notarize" && hasResumableAppleNotaryState(statePath) && !errors.Is(executeErr, errSigningIdentityUnverified) {
			_ = os.Remove(outputPath)
			// The submission ID and signed artifact are durable local state. Keep
			// the input and running task so a later provider lease can retry polling
			// or stapling without submitting a second notarization request.
			return fmt.Errorf("Apple notarization is pending or temporarily unavailable; local state was retained")
		}
		_ = os.Remove(outputPath)
		if errors.Is(executeErr, errSigningIdentityUnverified) {
			_ = os.Remove(statePath)
		}
		failure := "execution_failed"
		if errors.Is(executeErr, errAppleNotaryRejected) {
			failure = "notarization_rejected"
		} else if definition.Preset != "command" {
			failure = "signing_failed"
		}
		_ = os.Remove(inputPath)
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": failure})
		return fmt.Errorf("local %s execution failed", definition.Preset)
	}
	info, err := os.Lstat(outputPath)
	if err != nil || !info.Mode().IsRegular() {
		_ = os.Remove(outputPath)
		_ = os.Remove(inputPath)
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return fmt.Errorf("本地程序没有产生普通输出文件")
	}
	if info.Size() > serviceMaxTransferBytes {
		_ = os.Remove(outputPath)
		_ = os.Remove(inputPath)
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return fmt.Errorf("本地输出超过 8 GiB 限制")
	}
	if err := os.Chmod(outputPath, 0o600); err != nil {
		_ = os.Remove(outputPath)
		_ = os.Remove(inputPath)
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return err
	}
	if err := protectPrivateFileACL(outputPath); err != nil {
		_ = os.Remove(outputPath)
		_ = os.Remove(inputPath)
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return err
	}
	if err := syncPrivateFile(outputPath); err != nil {
		_ = os.Remove(outputPath)
		_ = os.Remove(inputPath)
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return fmt.Errorf("本机结果文件未能持久化")
	}
	outputFile, err := os.Open(outputPath)
	if err != nil {
		_ = os.Remove(inputPath)
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return err
	}
	outputBytes, outputHash, hashErr := hashReader(outputFile)
	_ = outputFile.Close()
	if hashErr != nil {
		_ = os.Remove(inputPath)
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return hashErr
	}
	finalPath := filepath.Join(workDir, event.JobID+".output")
	if err := os.Rename(outputPath, finalPath); err != nil {
		_ = os.Remove(inputPath)
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return err
	}
	if err := os.Chmod(finalPath, 0o600); err != nil {
		_ = os.Remove(inputPath)
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return err
	}
	if err := protectPrivateFileACL(finalPath); err != nil {
		_ = os.Remove(inputPath)
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return err
	}
	if err := syncPrivateDirectory(workDir); err != nil {
		_ = os.Remove(inputPath)
		return fmt.Errorf("任务结果目录项未能持久化")
	}
	manifest := privateServiceOutputManifest{
		JobID: event.JobID, ServiceID: event.ServiceID, Preset: definition.Preset,
		SigningKeyID: definition.SigningKeyID, LineageRootID: definition.AndroidLineageRootID,
		LineageKeyIDs: append([]string(nil), definition.AndroidLineageKeyIDs...),
		InputPresent:  event.InputPresent, InputBytes: inputBytes, InputSHA256: inputHash,
		OutputBytes: outputBytes, OutputSHA256: outputHash,
	}
	if err := writePrivateJSON(privateServiceOutputManifestPath(workDir, event.JobID), manifest); err != nil {
		_ = reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{"action": "failed", "failure": "execution_failed"})
		return fmt.Errorf("任务输出完成证明未能持久化")
	}
	if err := reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{
		"action": "succeeded", "inputBytes": inputBytes, "inputSha256": inputHash,
		"outputBytes": outputBytes, "outputSha256": outputHash,
	}); err != nil {
		return err
	}
	if definition.Preset == "apple-notarize" {
		_ = os.Remove(statePath)
	}
	_ = os.Remove(inputPath)
	app.info("任务 %s 已完成（%d bytes 输出）。", event.JobID, outputBytes)
	return nil
}

func hasResumableAppleNotaryState(path string) bool {
	state, err := readAppleNotaryState(path)
	return err == nil && safeNotarySubmissionID(state.SubmissionID) && len(state.ArtifactSHA) == 64
}

func hasMatchingAppleOutput(outputPath, statePath string) bool {
	info, err := os.Lstat(outputPath)
	if err != nil || !privateFileIsProtected(info, outputPath) || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	state, err := readAppleNotaryState(statePath)
	if err != nil || state.FinalSHA == "" {
		return false
	}
	digest, err := signingFileSHA256(outputPath)
	return err == nil && digest == state.FinalSHA
}

func serviceOutputTempPath(workDir, jobID, format string) string {
	if format != "apk" && format != "dmg" && format != "pkg" && format != "zip" {
		return filepath.Join(workDir, jobID+".output.tmp")
	}
	return filepath.Join(workDir, jobID+".output.tmp."+format)
}

func reportServiceOutput(ctx context.Context, auth *authContext, device *localServiceDevice, event serviceEventMessage, outputPath string, app *App) error {
	workDir, err := privateServiceDir(app, auth.Resolved.Profile, "jobs")
	if err != nil {
		return err
	}
	manifest, err := verifyPrivateServiceOutput(outputPath, privateServiceOutputManifestPath(workDir, event.JobID))
	if err != nil || manifest.JobID != event.JobID || manifest.ServiceID != event.ServiceID || !serviceOutputManifestMatchesEvent(manifest, event) || manifest.InputPresent != event.InputPresent ||
		manifest.InputBytes != event.InputBytes || manifest.InputSHA256 != event.InputSHA256 || manifest.Preset != event.Preset {
		return fmt.Errorf("恢复结果与任务完成证明不匹配")
	}
	file, err := os.Open(outputPath)
	if err != nil {
		return err
	}
	outputBytes, outputHash, hashErr := hashReader(file)
	_ = file.Close()
	if hashErr != nil {
		return hashErr
	}
	if err := reportServiceJob(ctx, auth, device, event.JobID, event.LeaseToken, map[string]any{
		"action": "succeeded", "inputBytes": event.InputBytes, "inputSha256": event.InputSHA256,
		"outputBytes": outputBytes, "outputSha256": outputHash,
	}); err != nil {
		return err
	}
	if event.Preset == "apple-notarize" {
		if workDir, err := privateServiceDir(app, auth.Resolved.Profile, "jobs"); err == nil {
			_ = os.Remove(filepath.Join(workDir, event.JobID+".notary-state.json"))
		}
	}
	return nil
}

func serviceOutputManifestMatchesEvent(manifest *privateServiceOutputManifest, event serviceEventMessage) bool {
	return manifest != nil && strings.EqualFold(manifest.SigningKeyID, event.SigningKeyID) &&
		strings.EqualFold(manifest.LineageRootID, event.LineageRootID) &&
		equalCaseInsensitiveStrings(manifest.LineageKeyIDs, event.LineageKeyIDs)
}

func servePrivateServiceDownload(ctx context.Context, auth *authContext, device *localServiceDevice, event serviceEventMessage, app *App) error {
	if !signingKeyIDPattern.MatchString(event.JobID) || event.TransferID == "" {
		return fmt.Errorf("下载事件缺少 jobId 或 transferId")
	}
	workDir, err := privateServiceDir(app, auth.Resolved.Profile, "jobs")
	if err != nil {
		return err
	}
	path := filepath.Join(workDir, event.JobID+".output")
	if _, err := verifyPrivateServiceOutput(path, privateServiceOutputManifestPath(workDir, event.JobID)); err != nil {
		return fmt.Errorf("没有与持久化完成证明匹配的本地任务产物：%w", err)
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	bytes, digest, err := hashReader(file)
	if err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	transferCtx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	return streamUpload(transferCtx, auth, device, event.TransferID, file, bytes, digest, "provider")
}

func readLocalServiceDefinition(app *App, auth *authContext, id string) (*localServiceDefinition, error) {
	return readLocalServiceDefinitionWithOptions(app, auth, id, false)
}

func readLocalServiceDefinitionAllowPending(app *App, auth *authContext, id string) (*localServiceDefinition, error) {
	return readLocalServiceDefinitionWithOptions(app, auth, id, true)
}

func readLocalServiceDefinitionWithOptions(app *App, auth *authContext, id string, allowPending bool) (*localServiceDefinition, error) {
	path, err := privateServiceFile(app, auth.Resolved.Profile, "services", id)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !privateFileIsProtected(info, path) || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("本地服务定义必须是 0600 普通文件")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var definition localServiceDefinition
	if err := json.Unmarshal(data, &definition); err != nil {
		return nil, err
	}
	if definition.ID != id {
		return nil, fmt.Errorf("本地服务定义 ID 不匹配")
	}
	if definition.SigningKeyRotationPending && !allowPending {
		return nil, errServiceSigningKeyRotationPending
	}
	switch definition.Preset {
	case "command":
		if len(definition.Command) == 0 || strings.TrimSpace(definition.Command[0]) == "" {
			return nil, fmt.Errorf("本地 command 服务定义缺少有效 argv")
		}
		if definition.WorkingDirectory == "" {
			definition.WorkingDirectory, err = serviceWorkingDirectoryAtRegistration()
			if err != nil {
				return nil, fmt.Errorf("旧版 command 服务缺少安全工作目录")
			}
		} else if err := validateServiceWorkingDirectoryPath(definition.WorkingDirectory); err != nil {
			return nil, fmt.Errorf("本地 command 工作目录不安全：%w", err)
		}
	case "android-sign":
		if definition.SigningKeyID == "" {
			return nil, fmt.Errorf("旧版 Android 签名服务缺少 key ID，请登记本机密钥并重新绑定服务")
		}
		if !androidPackageIDPattern.MatchString(definition.AndroidPackageID) {
			return nil, fmt.Errorf("Android 签名服务缺少有效应用包名，请重新注册并指定 --package-id")
		}
		bundle, _, keyErr := readLocalServiceSigningBundle(app, auth, &definition)
		if keyErr != nil {
			return nil, keyErr
		}
		if definition.AndroidLineageFile != "" {
			if filepath.Base(definition.AndroidLineageFile) != definition.AndroidLineageFile || definition.AndroidLineageFile == "." || definition.AndroidLineageFile == ".." {
				return nil, fmt.Errorf("本地 Android lineage 文件引用无效")
			}
			lineagePath := filepath.Join(filepath.Dir(path), id, definition.AndroidLineageFile)
			if err := requirePrivateRegularFile(lineagePath); err != nil {
				return nil, fmt.Errorf("本地 Android lineage 文件缺失或权限不安全")
			}
			bundle.LineagePath = lineagePath
		}
		if definition.AndroidLineageRootID != "" {
			if definition.AndroidLineageFile == "" {
				return nil, fmt.Errorf("Android lineage 根密钥已设置但本地 lineage 文件缺失")
			}
			if len(definition.AndroidLineageKeyIDs) == 0 || len(definition.AndroidLineageKeyIDs) > 32 || !strings.EqualFold(definition.AndroidLineageRootID, definition.AndroidLineageKeyIDs[0]) || strings.EqualFold(definition.SigningKeyID, definition.AndroidLineageKeyIDs[len(definition.AndroidLineageKeyIDs)-1]) {
				return nil, fmt.Errorf("Android lineage 根密钥和历史 key ID 列表无效")
			}
			seenLineageKeys := make(map[string]bool, len(definition.AndroidLineageKeyIDs))
			bundle.AllowedLineageFingerprints = make([]string, 0, len(definition.AndroidLineageKeyIDs))
			for _, keyID := range definition.AndroidLineageKeyIDs {
				if !signingKeyIDPattern.MatchString(keyID) || seenLineageKeys[strings.ToLower(keyID)] {
					return nil, fmt.Errorf("Android lineage key ID 重复或格式无效")
				}
				seenLineageKeys[strings.ToLower(keyID)] = true
				historicalKey, historicalErr := readLocalSigningKey(app, auth.Resolved.Profile, keyID)
				if historicalErr != nil || historicalKey.Kind != "android" || historicalKey.ProviderID != definition.DeviceID || historicalKey.Group != definition.Group || !signingFingerprintPattern.MatchString(historicalKey.Fingerprint) {
					return nil, fmt.Errorf("Android lineage 历史密钥记录缺失或不匹配")
				}
				bundle.AllowedLineageFingerprints = append(bundle.AllowedLineageFingerprints, historicalKey.Fingerprint)
			}
			rootKey, rootErr := readLocalSigningKey(app, auth.Resolved.Profile, definition.AndroidLineageRootID)
			if rootErr != nil || rootKey.Android == nil || rootKey.Kind != "android" || rootKey.ProviderID != definition.DeviceID || rootKey.Group != definition.Group {
				return nil, fmt.Errorf("Android lineage 根签名密钥记录缺失或不匹配")
			}
			rootDir, rootErr := privateSigningKeyDirectory(app, auth.Resolved.Profile, rootKey.ID)
			if rootErr != nil {
				return nil, rootErr
			}
			bundle.LineageSignerKeystorePath = filepath.Join(rootDir, rootKey.Android.KeystoreFile)
			bundle.LineageSignerPasswordPath = filepath.Join(rootDir, rootKey.Android.PasswordFile)
			bundle.LineageSignerAlias = rootKey.Android.Alias
		} else if definition.AndroidLineageFile != "" || len(definition.AndroidLineageKeyIDs) != 0 {
			return nil, fmt.Errorf("Android lineage 文件缺少根密钥 ID 或历史 key ID")
		}
		bundle.ExpectedPackageID = definition.AndroidPackageID
		bundle.SmokeAPK = definition.AndroidSmokeAPK
		activeKey, activeKeyErr := readLocalSigningKey(app, auth.Resolved.Profile, definition.SigningKeyID)
		if activeKeyErr != nil || activeKey.Kind != "android" || !signingFingerprintPattern.MatchString(activeKey.Fingerprint) {
			return nil, fmt.Errorf("本地 Android 活动签名密钥指纹无效")
		}
		bundle.ExpectedFingerprint = activeKey.Fingerprint
		definition.AndroidBundle = &bundle
	case "apple-sign":
		if definition.SigningKeyID == "" {
			return nil, fmt.Errorf("旧版 Apple 签名服务缺少 key ID，请登记本机钥匙串身份并重新绑定服务")
		}
		_, key, keyErr := readLocalServiceSigningBundle(app, auth, &definition)
		if keyErr != nil || key == nil || key.Apple == nil {
			return nil, fmt.Errorf("本地 Apple 密钥记录缺失或无效")
		}
		definition.AppleIdentity = key.Apple.Identity
	case "apple-notarize":
		if definition.SigningKeyID == "" {
			return nil, fmt.Errorf("旧版 Apple 公证服务缺少 key ID，请登记本机身份并重新绑定服务")
		}
		_, key, keyErr := readLocalServiceSigningBundle(app, auth, &definition)
		if keyErr != nil || key == nil || key.Apple == nil || !key.NotarizationConfigured {
			return nil, fmt.Errorf("本地 Apple 公证密钥记录缺失或无效")
		}
		definition.AppleIdentity = key.Apple.Identity
		definition.NotaryProfile = key.Apple.NotaryProfile
	default:
		return nil, fmt.Errorf("本地服务预设未知")
	}
	if strings.TrimRight(definition.Origin, "/") != strings.TrimRight(auth.Resolved.Origin, "/") {
		return nil, fmt.Errorf("本地服务定义属于另一个 Hive origin")
	}
	return &definition, nil
}

func readStableLocalServiceDefinition(ctx context.Context, app *App, auth *authContext, id string) (*localServiceDefinition, error) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		definition, err := readLocalServiceDefinition(app, auth, id)
		if !errors.Is(err, errServiceSigningKeyRotationPending) {
			return definition, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return nil, fmt.Errorf("服务签名密钥轮换状态持续未确认，已停止等待")
		case <-ticker.C:
		}
	}
}

func verifyServiceDefinitionSigningKey(ctx context.Context, app *App, auth *authContext, device *localServiceDevice, event serviceEventMessage, definition *localServiceDefinition) error {
	if definition == nil {
		return nil
	}
	if event.Preset != "" && event.Preset != definition.Preset {
		return fmt.Errorf("Hive 服务预设与本地服务配置不一致")
	}
	if definition.Preset == "android-sign" && (!androidPackageIDPattern.MatchString(event.AndroidPackageID) || !strings.EqualFold(event.AndroidPackageID, definition.AndroidPackageID)) {
		return fmt.Errorf("Hive 服务 Android 包名与本地服务配置不一致")
	}
	if definition.Preset == "command" {
		if event.SigningKeyID != "" || event.LineageRootID != "" || len(event.LineageKeyIDs) != 0 {
			return fmt.Errorf("Hive command 服务事件包含签名密钥绑定")
		}
		return nil
	}
	if definition.SigningKeyID == "" {
		if event.SigningKeyID != "" || event.LineageRootID != "" || len(event.LineageKeyIDs) != 0 {
			return fmt.Errorf("Hive 签名服务已绑定密钥，但本地服务定义没有 key ID")
		}
		return nil
	}
	if !strings.EqualFold(definition.SigningKeyID, event.SigningKeyID) || !strings.EqualFold(definition.AndroidLineageRootID, event.LineageRootID) || !equalCaseInsensitiveStrings(definition.AndroidLineageKeyIDs, event.LineageKeyIDs) {
		return fmt.Errorf("Hive 服务密钥绑定与本地服务配置不一致")
	}
	metadata, err := verifyLocalSigningKey(ctx, app, auth, device, definition.SigningKeyID)
	if err != nil {
		return err
	}
	if definition.Preset == "android-sign" && metadata.Kind != "android" || definition.Preset != "android-sign" && metadata.Kind != "apple" {
		return fmt.Errorf("Hive 密钥类型与服务预设不匹配")
	}
	if definition.Preset == "apple-notarize" && !metadata.NotarizationConfigured {
		return fmt.Errorf("Hive 密钥没有登记本机公证 profile")
	}
	if len(definition.AndroidLineageKeyIDs) > 0 {
		if definition.AndroidBundle == nil || definition.AndroidBundle.LineagePath == "" {
			return fmt.Errorf("本地 Android signing lineage 缺失")
		}
		chain, err := readAndroidSigningLineage(ctx, definition.AndroidBundle.LineagePath)
		if err != nil || len(chain) != len(definition.AndroidLineageKeyIDs)+1 || !strings.EqualFold(definition.AndroidLineageRootID, definition.AndroidLineageKeyIDs[0]) || !strings.EqualFold(chain[len(chain)-1], metadata.Fingerprint) {
			return fmt.Errorf("Android signing lineage 与 Hive 密钥历史不匹配")
		}
		for i, keyID := range definition.AndroidLineageKeyIDs {
			historical, err := verifyLocalSigningKeyWithExpiredHistory(ctx, app, auth, device, keyID, true)
			if err != nil {
				return fmt.Errorf("Android lineage 历史密钥校验失败：%w", err)
			}
			if historical.Kind != "android" || !strings.EqualFold(chain[i], historical.Fingerprint) {
				return fmt.Errorf("Android lineage 历史证书与 Hive key ID 不匹配")
			}
		}
	} else if definition.AndroidLineageRootID != "" {
		return fmt.Errorf("Android lineage 根密钥缺少已登记历史 key ID")
	}
	return nil
}

func equalCaseInsensitiveStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if !strings.EqualFold(left[i], right[i]) {
			return false
		}
	}
	return true
}

func reportServiceJobAccepted(ctx context.Context, auth *authContext, device *localServiceDevice, jobID, leaseToken string, inputBytes int64, inputHash string) error {
	err := reportServiceJob(ctx, auth, device, jobID, leaseToken, map[string]any{
		"action": "accepted", "inputBytes": inputBytes, "inputSha256": inputHash,
	})
	if err != nil && isTransientServiceWorkerError(err) {
		return fmt.Errorf("%w: %w", errServiceAcceptancePending, err)
	}
	return err
}

func reportServiceJob(ctx context.Context, auth *authContext, device *localServiceDevice, jobID, leaseToken string, body map[string]any) error {
	if strings.TrimSpace(leaseToken) == "" {
		return fmt.Errorf("任务报告缺少执行租约令牌")
	}
	body["leaseToken"] = leaseToken
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_, err = auth.Client.Do(ctx, apiclient.Request{
		Method: http.MethodPost, Path: "/api/service-jobs/" + url.PathEscape(jobID) + "/report", Body: encoded,
		Headers: http.Header{"X-Hive-Device": []string{device.Secret}},
	})
	if err == nil {
		return nil
	}
	var apiErr *apiclient.Error
	if errors.As(err, &apiErr) && apiErr.Status < 500 && apiErr.Status != http.StatusTooManyRequests && apiErr.Status != http.StatusRequestTimeout {
		return err
	}
	return fmt.Errorf("%w: %v", errServiceTransientWorker, err)
}

type preparedOutput struct {
	file        *os.File
	temporary   string
	destination string
}

func prepareOutputFile(destination string) (*preparedOutput, error) {
	absolute, err := filepath.Abs(destination)
	if err != nil {
		return nil, err
	}
	if info, err := os.Lstat(absolute); err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("输出路径必须是普通文件")
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	directory := filepath.Dir(absolute)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	temporary, err := os.CreateTemp(directory, ".hive-fetch-*.tmp")
	if err != nil {
		return nil, err
	}
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		_ = os.Remove(temporary.Name())
		return nil, err
	}
	if err := protectPrivateFileACL(temporary.Name()); err != nil {
		_ = temporary.Close()
		_ = os.Remove(temporary.Name())
		return nil, err
	}
	return &preparedOutput{file: temporary, temporary: temporary.Name(), destination: absolute}, nil
}

func (p *preparedOutput) commit() error {
	if err := p.file.Sync(); err != nil {
		return err
	}
	if err := p.file.Close(); err != nil {
		return err
	}
	if err := os.Rename(p.temporary, p.destination); err != nil {
		return err
	}
	if err := os.Chmod(p.destination, 0o600); err != nil {
		return err
	}
	return protectPrivateFileACL(p.destination)
}

func (p *preparedOutput) cleanup() {
	if p.file != nil {
		_ = p.file.Close()
	}
	if p.temporary != "" {
		_ = os.Remove(p.temporary)
	}
}

func preflightAtomicSecretPath(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if existing, err := os.Lstat(abs); err == nil && !existing.Mode().IsRegular() {
		return fmt.Errorf("目标必须是普通文件")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	probe, err := os.CreateTemp(filepath.Dir(abs), ".hive-secret-probe-*.tmp")
	if err != nil {
		return err
	}
	probePath := probe.Name()
	if err := probe.Chmod(0o600); err != nil {
		_ = probe.Close()
		_ = os.Remove(probePath)
		return err
	}
	if err := probe.Close(); err != nil {
		_ = os.Remove(probePath)
		return err
	}
	return os.Remove(probePath)
}

func writeSecretFileAtomic(path, content string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if existing, err := os.Lstat(abs); err == nil && !existing.Mode().IsRegular() {
		return fmt.Errorf("目标必须是普通文件")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	directory := filepath.Dir(abs)
	temporary, err := os.CreateTemp(directory, ".hive-secret-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := protectPrivateFileACL(temporaryPath); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.WriteString(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, abs); err != nil {
		return err
	}
	if err := os.Chmod(abs, 0o600); err != nil {
		return err
	}
	return protectPrivateFileACL(abs)
}

func openInputArtifact(path string) (*os.File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > serviceMaxTransferBytes {
		_ = file.Close()
		return nil, fmt.Errorf("输入必须是 0 至 8 GiB 的普通文件")
	}
	return file, nil
}

func hashReader(reader io.Reader) (int64, string, error) {
	hash := sha256.New()
	bytes, err := io.Copy(hash, reader)
	if err != nil {
		return 0, "", err
	}
	return bytes, hex.EncodeToString(hash.Sum(nil)), nil
}

func syncPrivateFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func streamUpload(ctx context.Context, auth *authContext, device *localServiceDevice, transferID string, input *os.File, expectedBytes int64, expectedHash, side string) error {
	if completed, _ := tryP2PTransfer(ctx, auth, device, transferID, side, expectedBytes, expectedHash, input, nil, ""); completed {
		return nil
	} else {
		// P2P failures are safe to retry because the server resets this transfer
		// row and does not publish execution until one transport commits.
		if _, seekErr := input.Seek(0, io.SeekStart); seekErr != nil {
			return seekErr
		}
	}
	conn, err := dialTransfer(ctx, auth, device, transferID, side, "")
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	hash := sha256.New()
	buffer := make([]byte, serviceWSChunkBytes)
	var sent int64
	for {
		count, readErr := input.Read(buffer)
		if count > 0 {
			if sent+int64(count) > expectedBytes {
				_ = conn.Close(websocket.StatusPolicyViolation, "input changed")
				return fmt.Errorf("输入文件大小在上传期间发生变化")
			}
			if err := conn.Write(ctx, websocket.MessageBinary, buffer[:count]); err != nil {
				return err
			}
			sent += int64(count)
			_, _ = hash.Write(buffer[:count])
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return readErr
			}
			break
		}
	}
	actualHash := hex.EncodeToString(hash.Sum(nil))
	if sent != expectedBytes || actualHash != expectedHash {
		_ = conn.Close(websocket.StatusPolicyViolation, "input changed")
		return fmt.Errorf("输入文件在创建任务后发生变化")
	}
	return conn.Close(websocket.StatusNormalClosure, "upload complete")
}

func receiveTransfer(ctx context.Context, auth *authContext, device *localServiceDevice, transferID string, destination io.Writer, side string, expectedBytes int64, expectedHash, leaseToken string) (int64, string, error) {
	if file, ok := destination.(*os.File); ok {
		if completed, err := tryP2PTransfer(ctx, auth, device, transferID, side, expectedBytes, expectedHash, nil, file, leaseToken); completed {
			return expectedBytes, expectedHash, nil
		} else if err != nil {
			// The same transfer is retried over WebSocket below.
		}
		if err := file.Truncate(0); err != nil {
			return 0, "", err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return 0, "", err
		}
	}
	conn, err := dialTransfer(ctx, auth, device, transferID, side, leaseToken)
	if err != nil {
		return 0, "", err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(serviceWSChunkBytes + 4096)
	hash := sha256.New()
	var received int64
	for {
		typ, payload, readErr := conn.Read(ctx)
		if readErr != nil {
			if websocket.CloseStatus(readErr) == websocket.StatusNormalClosure {
				return received, hex.EncodeToString(hash.Sum(nil)), nil
			}
			return received, "", readErr
		}
		if typ == websocket.MessageText {
			var event serviceEventMessage
			if json.Unmarshal(payload, &event) == nil && event.Type == "error" {
				return received, "", fmt.Errorf("传输中继失败：%s", event.Failure)
			}
			return received, "", fmt.Errorf("传输收到非预期文本帧")
		}
		if typ != websocket.MessageBinary || received+int64(len(payload)) > serviceMaxTransferBytes {
			return received, "", fmt.Errorf("传输帧类型或累计大小无效")
		}
		if _, err := destination.Write(payload); err != nil {
			return received, "", err
		}
		received += int64(len(payload))
		_, _ = hash.Write(payload)
	}
}

func dialTransfer(ctx context.Context, auth *authContext, device *localServiceDevice, transferID, side, leaseToken string) (*websocket.Conn, error) {
	query := url.Values{"side": []string{side}}
	path := "/api/service-transfers/" + url.PathEscape(transferID)
	conn, _, err := dialPrivateWebSocket(ctx, auth, path, query, device.Secret, leaseToken)
	return conn, err
}

func dialPrivateWebSocket(ctx context.Context, auth *authContext, path string, query url.Values, deviceSecret string, leaseTokens ...string) (*websocket.Conn, *http.Response, error) {
	parsed, err := url.Parse(auth.Resolved.Origin)
	if err != nil {
		return nil, nil, err
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		parsed.Scheme = "wss"
	case "http":
		parsed.Scheme = "ws"
	default:
		return nil, nil, fmt.Errorf("Hive origin 必须使用 HTTP 或 HTTPS")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + path
	parsed.RawQuery = query.Encode()
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+auth.Credential.Token)
	headers.Set("X-Hive-Device", deviceSecret)
	headers.Set("User-Agent", "hive-cli/"+auth.Credential.TokenID)
	if len(leaseTokens) > 0 && leaseTokens[0] != "" {
		headers.Set("X-Hive-Execution-Lease", leaseTokens[0])
	}
	client := *auth.Client.HTTP
	client.Timeout = 0 // Long-lived serve and large transfers must outlive the REST timeout.
	return websocket.Dial(ctx, parsed.String(), &websocket.DialOptions{HTTPClient: &client, HTTPHeader: headers})
}

func serviceCommandEnvironment(inputPath, outputPath, jobID string) []string {
	const prefix = "HIVE_SERVICE_"
	env := make([]string, 0, len(os.Environ())+3)
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if strings.HasPrefix(key, prefix) {
			switch key {
			case "HIVE_SERVICE_INPUT_FILE", "HIVE_SERVICE_OUTPUT_FILE", "HIVE_SERVICE_JOB_ID":
				continue
			}
		}
		if key == "HIVE_ANDROID_SIGNING_PASSWORD" || key == "HIVE_TOKEN" {
			continue
		}
		env = append(env, item)
	}
	return append(env,
		"HIVE_SERVICE_INPUT_FILE="+inputPath,
		"HIVE_SERVICE_OUTPUT_FILE="+outputPath,
		"HIVE_SERVICE_JOB_ID="+jobID,
	)
}

func prepareInputTemp(directory string, jobID string) (*os.File, string, error) {
	if jobID == "" || filepath.Base(jobID) != jobID {
		return nil, "", fmt.Errorf("无效 job id")
	}
	if err := ensurePrivateDirectory(directory); err != nil {
		return nil, "", err
	}
	file, err := os.OpenFile(filepath.Join(directory, jobID+".input"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, "", err
	}
	if err := protectPrivateFileACL(file.Name()); err != nil {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return nil, "", err
	}
	return file, file.Name(), nil
}

func removeRegularFileIfPresent(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("拒绝覆盖非普通文件")
	}
	return os.Remove(path)
}

func waitContext(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func int64Number(value any) int64 {
	switch number := value.(type) {
	case json.Number:
		parsed, _ := number.Int64()
		return parsed
	case float64:
		return int64(number)
	case int64:
		return number
	case int:
		return int64(number)
	default:
		return 0
	}
}
