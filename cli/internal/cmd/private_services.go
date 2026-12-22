package cmd

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/shlex"
	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Device credentials and local executable definitions live under the user's
// home directory. The server sees neither the executable argv nor device
// secrets after the one-time bind response.
type localServiceDevice struct {
	ID                    string `json:"id"`
	Name                  string `json:"name"`
	Group                 string `json:"group"`
	Secret                string `json:"secret"`
	CredentialRotationKey string `json:"credentialRotationKey,omitempty"`
	Origin                string `json:"origin"`
}

type localServiceDefinition struct {
	ID                        string                      `json:"id"`
	Name                      string                      `json:"name"`
	Group                     string                      `json:"group"`
	Preset                    string                      `json:"preset"`
	DeviceID                  string                      `json:"deviceId"`
	SigningKeyID              string                      `json:"signingKeyId,omitempty"`
	AndroidLineageFile        string                      `json:"androidLineageFile,omitempty"`
	AndroidLineageRootID      string                      `json:"androidLineageRootId,omitempty"`
	AndroidLineageKeyIDs      []string                    `json:"androidLineageKeyIds,omitempty"`
	AndroidPackageID          string                      `json:"androidPackageId,omitempty"`
	AndroidSmokeAPK           bool                        `json:"androidSmokeApk,omitempty"`
	SigningKeyRotationPending bool                        `json:"signingKeyRotationPending,omitempty"`
	PendingPreviousBinding    *localServiceSigningBinding `json:"pendingPreviousBinding,omitempty"`
	Command                   []string                    `json:"command,omitempty"`
	WorkingDirectory          string                      `json:"workingDirectory,omitempty"`
	// These fields contain runtime-resolved local signing identities and are
	// intentionally excluded from the on-disk service definition.
	AndroidBundle *androidSigningBundle `json:"-"`
	AppleIdentity string                `json:"-"`
	NotaryProfile string                `json:"-"`
	Origin        string                `json:"origin"`
}

type localServiceSigningBinding struct {
	SigningKeyID         string   `json:"signingKeyId,omitempty"`
	AndroidLineageFile   string   `json:"androidLineageFile,omitempty"`
	AndroidLineageRootID string   `json:"androidLineageRootId,omitempty"`
	AndroidLineageKeyIDs []string `json:"androidLineageKeyIds,omitempty"`
	AndroidPackageID     string   `json:"androidPackageId,omitempty"`
}

const (
	serviceMaxTransferBytes = int64(8 << 30)
	serviceWSChunkBytes     = 256 << 10
)

type serviceEventMessage struct {
	Type             string   `json:"type"`
	JobID            string   `json:"jobId"`
	TransferID       string   `json:"transferId"`
	ServiceID        string   `json:"serviceId"`
	SigningKeyID     string   `json:"signingKeyId"`
	LineageRootID    string   `json:"lineageRootId"`
	LineageKeyIDs    []string `json:"lineageKeyIds"`
	Name             string   `json:"name"`
	Preset           string   `json:"preset"`
	AndroidPackageID string   `json:"androidPackageId"`
	InputBytes       int64    `json:"inputBytes"`
	InputSHA256      string   `json:"inputSha256"`
	InputFormat      string   `json:"inputFormat"`
	InputPresent     bool     `json:"inputPresent"`
	LeaseToken       string   `json:"leaseToken"`
	Args             []string `json:"args,omitempty"`
	Failure          string   `json:"failure"`
	State            string   `json:"state"`
}

type serviceJobResult struct {
	ID           string `json:"id"`
	ServiceID    string `json:"serviceId"`
	ServiceName  string `json:"serviceName"`
	State        string `json:"state"`
	InputBytes   int64  `json:"inputBytes"`
	InputSHA256  string `json:"inputSha256"`
	OutputBytes  int64  `json:"outputBytes"`
	OutputSHA256 string `json:"outputSha256"`
	Failure      string `json:"failure"`
}

func newDeviceCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "device",
		Short: "管理本组内部服务设备",
	}
	command.AddCommand(newDeviceBindCommand(a), newDeviceListCommand(a), newDeviceCredentialRotateCommand(a), newDeviceRevokeCommand(a))
	return command
}

func newDeviceBindCommand(a *App) *cobra.Command {
	var name, group string
	command := &cobra.Command{
		Use:   "bind",
		Short: "绑定本机为内部服务设备",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			name = strings.TrimSpace(name)
			group = strings.TrimSpace(group)
			if !validDeviceName(name) {
				return newUsageError("--name 需要 1-63 位字母、数字、点、下划线或短横线，且以字母或数字开头")
			}
			if !validServiceGroup(group) {
				return newUsageError("--group 需要 1-63 位小写字母、数字、下划线或短横线，且以字母或数字开头")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/devices", map[string]any{
				"name":  name,
				"group": group,
			})
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			response := objectOf(value)
			device := objectOf(response["device"])
			id := output.Field(device, "id")
			secret, _ := response["secret"].(string)
			if id == "" || secret == "" {
				return newCLIError("绑定设备响应缺少设备 ID 或一次性凭据，未输出任何凭据；请在服务端撤销该设备后重试。")
			}
			local := localServiceDevice{
				ID: id, Name: output.Field(device, "name"), Group: output.Field(device, "group"),
				Secret: secret, Origin: auth.Resolved.Origin,
			}
			path, err := privateServiceFile(a, auth.Resolved.Profile, "devices", id)
			if err != nil {
				return err
			}
			if err := writePrivateJSON(path, local); err != nil {
				return newCLIError("设备已绑定，但无法安全保存一次性凭据；请立即撤销该设备后重试：" + err.Error())
			}
			safeDevice := map[string]any{
				"id":    id,
				"name":  local.Name,
				"group": local.Group,
			}
			result := map[string]any{"device": safeDevice, "credentialStored": true}
			return a.renderValue(auth.Resolved, result, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"ID", id}, {"NAME", local.Name}, {"GROUP", local.Group}, {"DEVICE CREDENTIAL", "stored locally (0600)"},
				})
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "设备名称（必填）")
	command.Flags().StringVar(&group, "group", "default", "所属服务组（默认 default）")
	_ = command.MarkFlagRequired("name")
	return command
}

func newDeviceListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出已绑定设备",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/devices", nil)
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			items, err := responseItems(value, "设备列表")
			if err != nil {
				return err
			}
			return a.writeList(auth.Resolved, items, []string{"ID", "NAME", "GROUP", "LAST SEEN", "REVOKED"}, mapRows(items, "id", "name", "group", "lastSeenAt", "revokedAt"))
		},
	}
}

func newDeviceCredentialRotateCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "rotate-credential <device-id>",
		Short: "轮换设备凭据并更新本机安全存储",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if !signingKeyIDPattern.MatchString(id) {
				return newUsageError("device id 必须是 UUID")
			}
			if err := a.confirmDestructive("轮换设备 "+id+" 的服务凭据", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			devicePath, err := privateServiceFile(a, auth.Resolved.Profile, "devices", id)
			if err != nil {
				return err
			}
			device, err := readLocalDevice(devicePath)
			if err != nil {
				return newCLIError("读取设备本地凭据失败：" + err.Error())
			}
			if device.ID != id || strings.TrimRight(device.Origin, "/") != strings.TrimRight(auth.Resolved.Origin, "/") {
				return newCLIError("本地设备凭据与目标设备或 Hive origin 不匹配")
			}
			if auth.Client.DryRun {
				return nil
			}
			if device.CredentialRotationKey == "" {
				var keyBytes [32]byte
				if _, err := rand.Read(keyBytes[:]); err != nil {
					return newCLIError("无法生成设备凭据轮换重试键：" + err.Error())
				}
				device.CredentialRotationKey = base64.RawURLEncoding.EncodeToString(keyBytes[:])
				for i := range keyBytes {
					keyBytes[i] = 0
				}
				if err := writePrivateJSON(devicePath, device); err != nil {
					return newCLIError("无法安全保存凭据轮换重试状态；Hive 尚未收到轮换请求：" + err.Error())
				}
			}
			headers := http.Header{"Idempotency-Key": []string{device.CredentialRotationKey}}
			value, err := callAPIWithHeaders(cmd, auth.Client, http.MethodPost, "/api/devices/"+url.PathEscape(id)+"/rotate-secret", map[string]any{}, headers)
			if err != nil {
				return newCLIError("设备凭据轮换结果未确认；本地已保存同一重试键。检查网络后再次运行该命令可安全取回同一凭据：" + err.Error())
			}
			response := objectOf(value)
			remoteDevice := objectOf(response["device"])
			secret, _ := response["secret"].(string)
			if output.Field(remoteDevice, "id") != id || secret == "" {
				return newCLIError("Hive 已可能轮换凭据，但响应不完整；本地保留了同一重试键，再次运行该命令可安全取回同一凭据。")
			}
			device.Secret = secret
			device.CredentialRotationKey = ""
			if err := writePrivateJSON(devicePath, device); err != nil {
				return newCLIError("Hive 已轮换凭据，但新凭据未能安全保存；本地仍保留同一重试键，再次运行该命令可安全重取凭据：" + err.Error())
			}
			return a.renderValue(auth.Resolved, map[string]any{
				"deviceId": id, "credentialStored": true,
				"secretExpiresAt": remoteDevice["secretExpiresAt"], "previousSecretExpiresAt": remoteDevice["previousSecretExpiresAt"],
			}, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"DEVICE", id}, {"CREDENTIAL", "rotated and stored locally (0600)"},
					{"EXPIRES", output.Field(remoteDevice, "secretExpiresAt")},
				})
			})
		},
	}
	command.Flags().BoolVar(&yes, "yes", false, "确认轮换设备凭据")
	return command
}

func newDeviceRevokeCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "revoke <device-id>",
		Short: "撤销设备并停用其服务",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("device id 不能为空")
			}
			if err := a.confirmDestructive("撤销设备 "+id+" 并停用其服务", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			_, err = a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, "/api/devices/"+url.PathEscape(id), nil)
			if err != nil {
				return err
			}
			if !auth.Client.DryRun {
				if err := removePrivateServiceDevice(a, auth.Resolved.Profile, id); err != nil {
					a.warn("设备已在 Hive 撤销，但清理本地凭据失败：%s", err)
				}
			}
			a.info("已撤销设备 %s", id)
			return nil
		},
	}
	command.Flags().BoolVar(&yes, "yes", false, "确认撤销设备")
	return command
}

func newServiceCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "service",
		Short: "注册和发现本组内部服务",
	}
	command.AddCommand(
		newServiceAddCommand(a),
		newServiceKeyCommand(a),
		newServiceListCommand(a),
		newServiceRemoveCommand(a),
		newServiceUseCommand(a),
		newServiceStatusCommand(a),
		newServiceFetchCommand(a),
		newServiceServeCommand(a),
		newServiceDoctorCommand(a),
	)
	return command
}

func newServiceAddCommand(a *App) *cobra.Command {
	var group, deviceID, preset, signingKeyID, androidPackageID string
	var smokeAPK bool
	var allowed []string
	command := &cobra.Command{
		Use:   "add <name> [local-command]",
		Short: "注册本机服务（程序与密钥引用仅保存在本机）",
		Long: `注册一个仅在本机执行的服务。服务端只收到名称、分组、预设和允许设备列表；
命令会安全拆成 argv 后保存在本机，运行时不得经 shell 执行。单个带空格命令参数
（例如 "node my-server.js"）会按 shell 引号规则解析，但不执行 shell 展开。
签名预设必须先用 hive service key generate 或 import 登记提供端密钥，再通过 --key-id 引用；签名密钥和身份仍留在提供端。`,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) < 1 {
				return newUsageError("需要服务名")
			}
			if preset == "command" && len(args) < 2 {
				return newUsageError("command 预设需要本地命令，例如 hive service add build --group=default \"node my-server.js\"")
			}
			if preset != "command" && len(args) != 1 {
				return newUsageError("签名预设不接受远端命令参数；请使用 --key-id 引用本机已登记密钥")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			group = strings.TrimSpace(group)
			preset = strings.TrimSpace(preset)
			if !validServiceName(name) {
				return newUsageError("服务名需要 1-63 位小写字母、数字、点、下划线或短横线，且以字母或数字开头")
			}
			if !validServiceGroup(group) {
				return newUsageError("--group 需要 1-63 位小写字母、数字、下划线或短横线，且以字母或数字开头")
			}
			switch preset {
			case "command", "android-sign", "apple-sign", "apple-notarize":
			default:
				return newUsageError("--preset 只能是 command、android-sign、apple-sign 或 apple-notarize")
			}
			var argv []string
			workingDirectory := ""
			var err error
			if preset == "command" {
				argv, err = parseLocalCommand(args[1:])
				if err != nil {
					return err
				}
				workingDirectory, err = serviceWorkingDirectoryAtRegistration()
				if err != nil {
					return newUsageError("无法安全确定提供端工作目录：" + err.Error())
				}
			}
			if preset != "command" && !signingKeyIDPattern.MatchString(strings.TrimSpace(signingKeyID)) {
				return newUsageError("签名预设必须通过 --key-id 引用有效的本机密钥 UUID")
			}
			androidPackageID = strings.TrimSpace(androidPackageID)
			if preset == "android-sign" && !androidPackageIDPattern.MatchString(androidPackageID) {
				return newUsageError("android-sign 预设必须指定有效的 --package-id 应用包名")
			}
			if preset != "android-sign" && androidPackageID != "" {
				return newUsageError("--package-id 只适用于 android-sign 预设")
			}
			if smokeAPK {
				if preset != "android-sign" {
					return newUsageError("--smoke-apksim 只适用于 android-sign 预设")
				}
				// Refuse to register a smoke run that cannot possibly succeed, so
				// every signing job is not doomed by a missing pack or platform.
				if !androidSmokeSupportedPlatform(runtimeGOOS(), runtimeGOARCH()) {
					return newUsageError("--smoke-apksim 仅支持 macOS arm64 与 Linux amd64")
				}
				probe := probeAndroidCLI(cmd.Context(), androidSDKPaths(a.env), a.env)
				if apkSim := probeAndroidAPKSim(probe, a.env); !apkSim.Available {
					return newUsageError("--smoke-apksim 需要已预热的 apksim 组件包：" + apkSim.Problem +
						"；请先手动执行一次 `" + androidAPKSimEnv + "=1 android apksim -- --version`")
				}
			}
			if len(allowed) > 64 {
				return newUsageError("--allow-device 最多可重复 64 次")
			}
			for i := range allowed {
				allowed[i] = strings.TrimSpace(allowed[i])
				if allowed[i] == "" {
					return newUsageError("--allow-device 不能为空")
				}
			}
			if len(allowed) == 0 {
				return newUsageError("所有服务预设必须至少指定一个 --allow-device")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			if device.Group != group {
				return newUsageError("所选设备不属于 --group 指定的服务组")
			}
			if preset != "command" && !auth.Client.DryRun {
				key, keyErr := verifyLocalSigningKey(cmd.Context(), a, auth, device, strings.TrimSpace(signingKeyID))
				if keyErr != nil {
					return newCLIError("--key-id 指向的本地密钥不可用：" + keyErr.Error())
				}
				if preset == "android-sign" && key.Kind != "android" || preset != "android-sign" && key.Kind != "apple" {
					return newUsageError("--key-id 密钥类型与服务预设不匹配")
				}
				if preset == "apple-notarize" && !key.NotarizationConfigured {
					return newUsageError("apple-notarize 需要登记有本机公证 profile 的 Apple 密钥")
				}
			}
			request := map[string]any{
				"name":           name,
				"group":          group,
				"preset":         preset,
				"allowedDevices": allowed,
			}
			if preset != "command" {
				request["signingKeyId"] = strings.TrimSpace(signingKeyID)
			}
			if preset == "android-sign" {
				request["androidPackageId"] = androidPackageID
			}
			value, err := callAPIWithHeaders(cmd, auth.Client, http.MethodPost, "/api/services", request, http.Header{"X-Hive-Device": []string{device.Secret}})
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			service := objectOf(value)
			id := output.Field(service, "id")
			if id == "" {
				return newCLIError("服务注册响应缺少 service ID；本地命令未保存。")
			}
			servicePath, err := privateServiceFile(a, auth.Resolved.Profile, "services", id)
			if err != nil {
				_, _ = callAPIWithHeaders(cmd, auth.Client, http.MethodDelete, "/api/services/"+url.PathEscape(id), nil, http.Header{"X-Hive-Device": []string{device.Secret}})
				return newCLIError("服务注册响应包含非法 ID；已尝试回滚注册。")
			}
			definition := localServiceDefinition{
				ID: id, Name: name, Group: group, Preset: preset, DeviceID: device.ID,
				SigningKeyID: strings.TrimSpace(signingKeyID), AndroidPackageID: androidPackageID,
				AndroidSmokeAPK: smokeAPK, Command: argv,
				WorkingDirectory: workingDirectory, Origin: auth.Resolved.Origin,
			}
			err = writePrivateJSON(servicePath, definition)
			if err != nil {
				// Do not leave a provider registration behind when its local
				// executable definition could not be saved.
				_, _ = callAPIWithHeaders(cmd, auth.Client, http.MethodDelete, "/api/services/"+url.PathEscape(id), nil, http.Header{"X-Hive-Device": []string{device.Secret}})
				return newCLIError("Hive 已注册服务，但本地命令保存失败；已尝试回滚注册：" + err.Error())
			}
			result := map[string]any{"service": service, "localCommandStored": true}
			return a.renderValue(auth.Resolved, result, "table", func() error {
				rows := [][2]string{
					{"ID", id}, {"NAME", name}, {"GROUP", group}, {"PRESET", preset},
					{"PROVIDER DEVICE", device.ID}, {"LOCAL EXECUTION CONFIG", "stored locally (0600)"},
					{"LOCAL DEFINITION", servicePath},
				}
				if smokeAPK {
					rows = append(rows, [2]string{"APKSIM SMOKE", "每次签名发布前运行（失败不发布）"})
				}
				return writeDetailTable(a.Out, rows)
			})
		},
	}
	command.Flags().StringVar(&group, "group", "default", "服务组（默认 default）")
	command.Flags().StringVar(&deviceID, "device", "", "提供服务的本地设备 ID（多个时必填）")
	command.Flags().StringVar(&preset, "preset", "command", "服务预设：command|android-sign|apple-sign|apple-notarize")
	command.Flags().StringVar(&signingKeyID, "key-id", "", "签名预设引用的本地服务密钥 UUID")
	command.Flags().StringVar(&androidPackageID, "package-id", "", "Android 应用包名；android-sign 预设必填")
	command.Flags().BoolVar(&smokeAPK, "smoke-apksim", false, "android-sign 发布前用 apksim 跑一次产物冒烟（需已预热组件包）")
	command.Flags().StringArrayVar(&allowed, "allow-device", nil, "可调用设备 ID；必填，可重复")
	return command
}

func newServiceListCommand(a *App) *cobra.Command {
	var deviceID string
	command := &cobra.Command{
		Use:   "list",
		Short: "列出本设备可调用的服务",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			value, err := callAPIWithHeaders(cmd, auth.Client, http.MethodGet, "/api/services", nil, http.Header{"X-Hive-Device": []string{device.Secret}})
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			items, err := responseItems(value, "服务目录")
			if err != nil {
				return err
			}
			return a.writeList(auth.Resolved, items, []string{"ID", "NAME", "GROUP", "PRESET", "PROVIDER", "ONLINE"}, mapRows(items, "id", "name", "group", "preset", "providerId", "online"))
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "用于查询目录的已绑定设备 ID（多个时必填）")
	return command
}

func newServiceRemoveCommand(a *App) *cobra.Command {
	var deviceID string
	var yes bool
	command := &cobra.Command{
		Use:   "remove <service-id>",
		Short: "停用本设备注册的服务",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("service id 不能为空")
			}
			if err := a.confirmDestructive("停用内部服务 "+id, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			_, err = callAPIWithHeaders(cmd, auth.Client, http.MethodDelete, "/api/services/"+url.PathEscape(id), nil, http.Header{"X-Hive-Device": []string{device.Secret}})
			if err != nil {
				return err
			}
			if !auth.Client.DryRun {
				path, pathErr := privateServiceFile(a, auth.Resolved.Profile, "services", id)
				if pathErr == nil {
					if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
						a.warn("服务已在 Hive 停用，但本地定义清理失败：%s", err)
					}
				}
			}
			a.info("已停用服务 %s", id)
			return nil
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "提供服务的本地设备 ID（多个时必填）")
	command.Flags().BoolVar(&yes, "yes", false, "确认停用服务")
	return command
}

func (a *App) selectServiceDevice(auth *authContext, requestedID string) (*localServiceDevice, string, error) {
	requestedID = strings.TrimSpace(requestedID)
	if requestedID != "" {
		path, err := privateServiceFile(a, auth.Resolved.Profile, "devices", requestedID)
		if err != nil {
			return nil, "", err
		}
		device, err := readLocalDevice(path)
		if err != nil {
			return nil, "", newCLIError("读取设备凭据失败：" + err.Error()).withHint("在本机运行 `hive device bind`，或检查设备凭据文件权限。")
		}
		if strings.TrimRight(device.Origin, "/") != strings.TrimRight(auth.Resolved.Origin, "/") {
			return nil, "", newCLIError("设备凭据属于另一个 Hive origin，已拒绝发送。")
		}
		return device, path, nil
	}
	directory, err := privateServiceDir(a, auth.Resolved.Profile, "devices")
	if err != nil {
		return nil, "", err
	}
	entries, err := os.ReadDir(directory)
	if err != nil && !os.IsNotExist(err) {
		return nil, "", newCLIError("读取本地设备列表失败：" + err.Error())
	}
	var found []struct {
		device *localServiceDevice
		path   string
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() && entry.Type() != 0 {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		device, err := readLocalDevice(path)
		if err != nil || strings.TrimRight(device.Origin, "/") != strings.TrimRight(auth.Resolved.Origin, "/") {
			continue
		}
		found = append(found, struct {
			device *localServiceDevice
			path   string
		}{device: device, path: path})
	}
	switch len(found) {
	case 0:
		return nil, "", newCLIError("当前 profile 没有本机设备凭据。").withHint("先运行 `hive device bind --name <name> --group <group>`。")
	case 1:
		return found[0].device, found[0].path, nil
	default:
		return nil, "", newUsageError("本机保存了多个设备凭据，请用 --device 指定设备 ID。")
	}
}

func readLocalDevice(path string) (*localServiceDevice, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !privateFileIsProtected(info, path) || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("设备凭据不是普通文件")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var device localServiceDevice
	if err := json.Unmarshal(data, &device); err != nil {
		return nil, err
	}
	if device.ID == "" || device.Secret == "" || device.Origin == "" {
		return nil, fmt.Errorf("设备凭据缺少必要字段")
	}
	return &device, nil
}

func privateServiceDir(a *App, profile, category string) (string, error) {
	home, err := a.home()
	if err != nil {
		return "", newCLIError("无法定位用户主目录：" + err.Error())
	}
	profileKey := base64.RawURLEncoding.EncodeToString([]byte(profile))
	return filepath.Join(home, ".hive", "services", profileKey, category), nil
}

func privateServiceFile(a *App, profile, category, id string) (string, error) {
	if strings.TrimSpace(id) == "" || filepath.Base(id) != id || id == "." || id == ".." {
		return "", newUsageError("资源 ID 不能为空或包含路径分隔符")
	}
	directory, err := privateServiceDir(a, profile, category)
	if err != nil {
		return "", err
	}
	return filepath.Join(directory, id+".json"), nil
}

func serviceWorkingDirectoryAtRegistration() (string, error) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(workingDirectory)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	if err := validateServiceWorkingDirectoryPath(resolved); err != nil {
		return "", err
	}
	return resolved, nil
}

func validateServiceWorkingDirectoryPath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("工作目录必须是规范化的绝对路径")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("工作目录无法解析：%w", err)
	}
	if filepath.Clean(resolved) != path {
		return fmt.Errorf("工作目录路径含符号链接")
	}
	if err := rejectServiceWorkingDirectorySymlinkComponents(path); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("工作目录必须是普通目录，且不能是符号链接")
	}
	return nil
}

func rejectServiceWorkingDirectorySymlinkComponents(path string) error {
	volume := filepath.VolumeName(path)
	remainder := strings.TrimPrefix(path, volume)
	current := volume
	if strings.HasPrefix(remainder, string(filepath.Separator)) {
		current += string(filepath.Separator)
		remainder = strings.TrimLeft(remainder, string(filepath.Separator))
	}
	for _, component := range strings.Split(remainder, string(filepath.Separator)) {
		if component == "" || component == "." {
			continue
		}
		current = filepath.Join(current, component)
		info, err := os.Lstat(current)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("工作目录路径组件 %q 是符号链接", current)
		}
	}
	return nil
}

func writePrivateJSON(path string, value any) error {
	directory := filepath.Dir(path)
	if err := ensurePrivateDirectory(directory); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(directory, ".hive-private-*.tmp")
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
	if _, err := temporary.Write(data); err != nil {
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
	if err := os.Rename(temporaryPath, path); err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	if err := protectPrivateFileACL(path); err != nil {
		return err
	}
	return syncPrivateDirectory(directory)
}

func removePrivateServiceDevice(a *App, profile, id string) error {
	devicePath, err := privateServiceFile(a, profile, "devices", id)
	if err != nil {
		return err
	}
	var failures []string
	if err := os.Remove(devicePath); err != nil && !os.IsNotExist(err) {
		failures = append(failures, err.Error())
	}
	directory, err := privateServiceDir(a, profile, "services")
	if err != nil {
		failures = append(failures, err.Error())
	} else if entries, readErr := os.ReadDir(directory); readErr == nil {
		for _, entry := range entries {
			if !entry.Type().IsRegular() && entry.Type() != 0 {
				continue
			}
			path := filepath.Join(directory, entry.Name())
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				failures = append(failures, readErr.Error())
				continue
			}
			var service localServiceDefinition
			if json.Unmarshal(data, &service) == nil && service.DeviceID == id {
				if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
					failures = append(failures, removeErr.Error())
				}
			}
		}
	} else if !os.IsNotExist(readErr) {
		failures = append(failures, readErr.Error())
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s", strings.Join(failures, "; "))
	}
	return nil
}

func ensurePrivateDirectory(directory string) error {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("private data path must be a real directory")
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return err
	}
	return protectPrivateDirectoryACL(directory)
}

func callAPIWithHeaders(cmd *cobra.Command, client *apiclient.Client, method, path string, body any, headers http.Header) (any, error) {
	var payload []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, newCLIError("构造请求体失败：" + err.Error())
		}
		payload = encoded
	}
	response, err := client.Do(cmd.Context(), apiclient.Request{Method: method, Path: path, Body: payload, Headers: headers})
	if err != nil {
		return nil, err
	}
	if len(response.Body) == 0 {
		return nil, nil
	}
	value, err := output.DecodeAny(response.Body)
	if err != nil {
		return nil, newCLIError("解析响应失败：" + err.Error())
	}
	return value, nil
}

func responseItems(value any, label string) ([]any, error) {
	items, ok := objectOf(value)["items"].([]any)
	if !ok {
		return nil, newCLIError("解析" + label + "响应失败：缺少 items 字段")
	}
	return items, nil
}

func mapRows(items []any, fields ...string) [][]string {
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		object := objectOf(item)
		row := make([]string, 0, len(fields))
		for _, field := range fields {
			row = append(row, output.Field(object, field))
		}
		rows = append(rows, row)
	}
	return rows
}

func parseLocalCommand(raw []string) ([]string, error) {
	var argv []string
	if len(raw) == 1 {
		parsed, err := shlex.Split(raw[0])
		if err != nil {
			return nil, newUsageError("无法解析本地命令的引号：" + err.Error())
		}
		argv = parsed
	} else {
		argv = append([]string(nil), raw...)
	}
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return nil, newUsageError("本地命令不能为空")
	}
	for _, arg := range argv {
		if strings.IndexByte(arg, 0) >= 0 {
			return nil, newUsageError("本地命令参数不能包含 NUL 字节")
		}
	}
	return argv, nil
}

func validDeviceName(value string) bool  { return validName(value, true) }
func validServiceName(value string) bool { return validName(value, false) }
func validServiceGroup(value string) bool {
	if len(value) < 1 || len(value) > 63 {
		return false
	}
	for i, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || i > 0 && (r == '_' || r == '-')) {
			return false
		}
	}
	return true
}

func validName(value string, upper bool) bool {
	if len(value) < 1 || len(value) > 63 {
		return false
	}
	for i, r := range value {
		allowed := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || (i > 0 && (r == '.' || r == '_' || r == '-'))
		if upper && i == 0 {
			allowed = allowed || r >= 'A' && r <= 'Z'
		}
		if upper && i > 0 {
			allowed = allowed || r >= 'A' && r <= 'Z'
		}
		if !allowed {
			return false
		}
	}
	return true
}
