package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Model manager commands (profiles / devices / sync). Command paths mirror the
// server's x-hive-* projection; the server enforces account scoping and the
// models:read / models:write scopes. `models devices sync` is the device-side
// pull; a future WS notifier (`/api/models/ws`) is the recommended trigger.
func newModelsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "models",
		Short: "独立模型管理（Keel 归一配置档、设备与同步）",
	}
	command.AddCommand(
		newModelsProfilesCommand(a),
		newModelsDevicesCommand(a),
	)
	return command
}

func modelsPath(parts ...string) string {
	escaped := make([]string, 0, len(parts))
	for _, part := range parts {
		escaped = append(escaped, url.PathEscape(part))
	}
	return "/api/models/" + strings.Join(escaped, "/")
}

// callAPIRequest is callAPI plus caller-supplied headers (device secret).
func (a *App) callAPIRequest(ctx context.Context, client *apiclient.Client, method, path string, body any, headers http.Header) (any, error) {
	var payload []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, newCLIError("构造请求体失败：" + err.Error())
		}
		payload = encoded
	}
	response, err := client.Do(ctx, apiclient.Request{Method: method, Path: path, Body: payload, Headers: headers})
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

// readJSONFlag reads a JSON file path into a generic value (used by --config).
func readJSONFlag(path, flagName string) (any, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil, newUsageError("--" + flagName + " 不能为空")
	}
	raw, err := os.ReadFile(trimmed)
	if err != nil {
		return nil, newCLIError("读取 --" + flagName + " 文件失败：" + err.Error())
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, newUsageError("--" + flagName + " 不是合法 JSON：" + err.Error())
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, newUsageError("--" + flagName + " 必须是 JSON 对象")
	}
	return value, nil
}

func sha256HexCLI(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------------------
// profiles
// ---------------------------------------------------------------------------

func newModelsProfilesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "profiles",
		Short: "模型配置档（Keel 归一模型文档）",
	}
	command.AddCommand(
		newModelsProfilesListCommand(a),
		newModelsProfilesGetCommand(a),
		newModelsProfilesCreateCommand(a),
		newModelsProfilesUpdateCommand(a),
		newModelsProfilesDeleteCommand(a),
		newModelsProfilesCopyCommand(a),
	)
	return command
}

func newModelsProfilesListCommand(a *App) *cobra.Command {
	var deviceID, deviceSecret string
	command := &cobra.Command{
		Use:   "list",
		Short: "列出模型配置档（GET /api/models/profiles）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := "/api/models/profiles"
			headers := http.Header{}
			if strings.TrimSpace(deviceID) != "" {
				path += "?deviceId=" + url.QueryEscape(strings.TrimSpace(deviceID))
				if deviceSecret != "" {
					headers.Set("X-Model-Device-Secret", deviceSecret)
				}
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodGet, path, nil, headers)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				rows := make([][]string, 0)
				for _, raw := range modelsListItems(value) {
					item := objectOf(raw)
					rows = append(rows, []string{
						stringValue(item, "id"), stringValue(item, "name"), stringValue(item, "scope"),
						stringValue(item, "version"), stringValue(item, "updatedAt"),
					})
				}
				return output.Table(a.Out, []string{"ID", "NAME", "SCOPE", "VERSION", "UPDATED"}, rows)
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device-id", "", "设备 id（只返回该设备可见的配置档）")
	command.Flags().StringVar(&deviceSecret, "device-secret", "", "设备凭据明文 secret（机器令牌带 --device-id 时必填）")
	return command
}

func newModelsProfilesGetCommand(a *App) *cobra.Command {
	var deviceID, deviceSecret string
	command := &cobra.Command{
		Use:   "get <id>",
		Short: "查看模型配置档详情（GET /api/models/profiles/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := modelsPath("profiles", args[0])
			headers := http.Header{}
			if strings.TrimSpace(deviceID) != "" {
				path += "?deviceId=" + url.QueryEscape(strings.TrimSpace(deviceID))
				if deviceSecret != "" {
					headers.Set("X-Model-Device-Secret", deviceSecret)
				}
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodGet, path, nil, headers)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				profile := tokenAPIInner(value, "profile")
				return writeDetailTable(a.Out, tokenAPIRows(profile,
					"id", "name", "description", "scope", "deviceId", "version", "config", "updatedAt"))
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device-id", "", "设备 id")
	command.Flags().StringVar(&deviceSecret, "device-secret", "", "设备凭据明文 secret")
	return command
}

func newModelsProfilesCreateCommand(a *App) *cobra.Command {
	var (
		name        string
		description string
		configPath  string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "创建模型配置档（POST /api/models/profiles）",
		Long: `创建账号级 shared 模型配置档。--config @file.json 读取 Keel 归一模型文档
（schemaVersion=2 / providers / models / routes / credentials）。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			config, err := readJSONFlag(configPath, "config")
			if err != nil {
				return err
			}
			if err := a.confirmDestructive("创建模型配置档 "+name, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/models/profiles", map[string]any{
				"name": name, "description": description, "config": config,
			})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				profile := tokenAPIInner(value, "profile")
				return writeDetailTable(a.Out, tokenAPIRows(profile, "id", "name", "scope", "version", "config"))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "配置档名称（1–64）")
	command.Flags().StringVar(&description, "description", "", "描述（≤500）")
	command.Flags().StringVar(&configPath, "config", "", "模型文档 JSON 文件路径（必填）")
	addYesFlag(command, &yes)
	_ = command.MarkFlagRequired("name")
	_ = command.MarkFlagRequired("config")
	return command
}

func newModelsProfilesUpdateCommand(a *App) *cobra.Command {
	var (
		name        string
		description string
		configPath  string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新模型配置档（PUT /api/models/profiles/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			payload := map[string]any{}
			if cmd.Flags().Changed("name") {
				payload["name"] = name
			}
			if cmd.Flags().Changed("description") {
				payload["description"] = description
			}
			if cmd.Flags().Changed("config") {
				config, err := readJSONFlag(configPath, "config")
				if err != nil {
					return err
				}
				payload["config"] = config
			}
			if len(payload) == 0 {
				return newUsageError("至少提供 --name / --description / --config 之一")
			}
			if err := a.confirmDestructive("更新模型配置档 "+args[0]+"（使用它的设备下次同步生效）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, modelsPath("profiles", args[0]), payload)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				profile := tokenAPIInner(value, "profile")
				return writeDetailTable(a.Out, tokenAPIRows(profile, "id", "name", "scope", "version", "config"))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "新名称")
	command.Flags().StringVar(&description, "description", "", "新描述")
	command.Flags().StringVar(&configPath, "config", "", "模型文档 JSON 文件路径")
	addYesFlag(command, &yes)
	return command
}

func newModelsProfilesDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除模型配置档（DELETE /api/models/profiles/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirmDestructive("删除模型配置档 "+args[0], yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, modelsPath("profiles", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"OK", tokenAPIField(objectOf(value), "ok")}})
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newModelsProfilesCopyCommand(a *App) *cobra.Command {
	var (
		deviceID     string
		deviceSecret string
		name         string
		yes          bool
	)
	command := &cobra.Command{
		Use:   "copy <id>",
		Short: "另存配置档副本到设备（POST /api/models/profiles/{id}/copy）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(deviceID) == "" {
				return newUsageError("--device-id 不能为空")
			}
			if err := a.confirmDestructive("另存模型配置档 "+args[0]+" 为设备 "+deviceID+" 的私有副本", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			payload := map[string]any{"deviceId": strings.TrimSpace(deviceID)}
			if strings.TrimSpace(name) != "" {
				payload["name"] = strings.TrimSpace(name)
			}
			headers := http.Header{}
			if deviceSecret != "" {
				headers.Set("X-Model-Device-Secret", deviceSecret)
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodPost, modelsPath("profiles", args[0], "copy"), payload, headers)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				profile := tokenAPIInner(value, "profile")
				return writeDetailTable(a.Out, tokenAPIRows(profile, "id", "name", "scope", "deviceId", "version"))
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device-id", "", "目标设备 id（必填）")
	command.Flags().StringVar(&deviceSecret, "device-secret", "", "目标设备凭据明文 secret（机器令牌必填）")
	command.Flags().StringVar(&name, "name", "", "副本名称（默认“<原名> 副本”）")
	addYesFlag(command, &yes)
	_ = command.MarkFlagRequired("device-id")
	return command
}

// ---------------------------------------------------------------------------
// devices
// ---------------------------------------------------------------------------

func newModelsDevicesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "devices",
		Short: "模型设备（注册、选档、心跳、同步、离线）",
	}
	command.AddCommand(
		newModelsDevicesListCommand(a),
		newModelsDevicesRegisterCommand(a),
		newModelsDevicesSelectCommand(a),
		newModelsDevicesHeartbeatCommand(a),
		newModelsDevicesSyncCommand(a),
		newModelsDevicesOfflineCommand(a),
	)
	return command
}

func newModelsDevicesListCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "list",
		Short: "列出模型设备（GET /api/models/devices）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/models/devices", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				rows := make([][]string, 0)
				for _, raw := range modelsListItems(value) {
					item := objectOf(raw)
					rows = append(rows, []string{
						stringValue(item, "deviceId"), stringValue(item, "name"), stringValue(item, "platform"),
						stringValue(item, "online"), stringValue(item, "activeProfileId"),
					})
				}
				return output.Table(a.Out, []string{"DEVICE", "NAME", "PLATFORM", "ONLINE", "ACTIVE-PROFILE"}, rows)
			})
		},
	}
	return command
}

func newModelsDevicesRegisterCommand(a *App) *cobra.Command {
	var (
		deviceID     string
		name         string
		platform     string
		appVersion   string
		secret       string
		secretOut    string
		secretHash   string
	)
	command := &cobra.Command{
		Use:   "register",
		Short: "注册/更新模型设备（POST /api/models/devices/register）",
		Long: `按当前账号绑定设备。可传 --secret-hash（64 位 sha256 hex）或 --secret <明文>（CLI 本地计算 sha256，
明文不发送），也可传 --secret <明文> --secret-out <path> 把新生成的设备凭据写入 0600 文件。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			plainSecret := strings.TrimSpace(secret)
			hash := strings.ToLower(strings.TrimSpace(secretHash))
			if plainSecret != "" && hash != "" {
				return newUsageError("--secret 与 --secret-hash 只能二选一")
			}
			if plainSecret != "" {
				hash = sha256HexCLI(plainSecret)
				if strings.TrimSpace(secretOut) != "" {
					if err := validateSecretPath(secretOut); err != nil {
						return err
					}
					if err := writeSecretFile(secretOut, plainSecret); err != nil {
						return err
					}
				}
			}
			if hash == "" {
				return newUsageError("需要 --secret <明文>（本地计算 sha256）或 --secret-hash <64位hex>")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/models/devices/register", map[string]any{
				"deviceId": deviceID, "name": name, "platform": platform, "appVersion": appVersion, "secretHash": hash,
			})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				device := tokenAPIInner(value, "device")
				return writeDetailTable(a.Out, tokenAPIRows(device, "deviceId", "name", "platform", "online", "activeProfileId"))
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device-id", "", "设备稳定 id（8–128）")
	command.Flags().StringVar(&name, "name", "", "设备名称")
	command.Flags().StringVar(&platform, "platform", "", "平台（macOS/Windows/Linux）")
	command.Flags().StringVar(&appVersion, "app-version", "", "应用版本")
	command.Flags().StringVar(&secret, "secret", "", "设备凭据明文（CLI 本地计算 sha256，不发送明文）")
	command.Flags().StringVar(&secretOut, "secret-out", "", "把 --secret 明文写入该路径（0600）")
	command.Flags().StringVar(&secretHash, "secret-hash", "", "sha256(deviceSecret) 的 64 位小写 hex")
	_ = command.MarkFlagRequired("device-id")
	return command
}

func newModelsDevicesSelectCommand(a *App) *cobra.Command {
	var (
		deviceSecret string
		profileID    string
		yes          bool
	)
	command := &cobra.Command{
		Use:   "select-profile <deviceId>",
		Short: "设备选择配置档（POST /api/models/devices/{deviceId}/active-profile）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(profileID) == "" {
				return newUsageError("--profile-id 不能为空")
			}
			if err := a.confirmDestructive("设备 "+args[0]+" 切换到模型配置档 "+profileID, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			headers := http.Header{}
			if deviceSecret != "" {
				headers.Set("X-Model-Device-Secret", deviceSecret)
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodPost,
				modelsPath("devices", args[0], "active-profile"), map[string]any{"profileId": profileID}, headers)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				device := tokenAPIInner(value, "device")
				return writeDetailTable(a.Out, tokenAPIRows(device, "deviceId", "activeProfileId", "online"))
			})
		},
	}
	command.Flags().StringVar(&profileID, "profile-id", "", "配置档 id（必填）")
	command.Flags().StringVar(&deviceSecret, "device-secret", "", "设备凭据明文 secret（机器令牌必填）")
	addYesFlag(command, &yes)
	_ = command.MarkFlagRequired("profile-id")
	return command
}

func newModelsDevicesHeartbeatCommand(a *App) *cobra.Command {
	var deviceSecret string
	command := &cobra.Command{
		Use:   "heartbeat <deviceId>",
		Short: "模型设备心跳（POST /api/models/devices/{deviceId}/heartbeat）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			headers := http.Header{}
			if deviceSecret != "" {
				headers.Set("X-Model-Device-Secret", deviceSecret)
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodPost, modelsPath("devices", args[0], "heartbeat"), nil, headers)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, tokenAPIRows(objectOf(value), "online", "revision", "serverTime"))
			})
		},
	}
	command.Flags().StringVar(&deviceSecret, "device-secret", "", "设备凭据明文 secret（机器令牌必填）")
	return command
}

func newModelsDevicesSyncCommand(a *App) *cobra.Command {
	var (
		deviceSecret string
		revision     int64
		wait         int
	)
	command := &cobra.Command{
		Use:   "sync <deviceId>",
		Short: "拉取设备模型同步快照（GET /api/models/devices/{deviceId}/sync）",
		Long: `返回账号 revision、设备状态、可见配置档（掩码）与 activeProfile（明文 credentials）。
revision 未变且 --wait>0 时服务端长轮询等待变更（0–25 秒）；WS 订阅（/api/models/ws）为推荐通知通道。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if wait < 0 || wait > 25 {
				return newUsageError("--wait 须为 0–25")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := fmt.Sprintf("%s?revision=%d&wait=%d", modelsPath("devices", args[0], "sync"), revision, wait)
			headers := http.Header{}
			if deviceSecret != "" {
				headers.Set("X-Model-Device-Secret", deviceSecret)
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodGet, path, nil, headers)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				body := objectOf(value)
				rows := tokenAPIRows(body, "revision", "changed")
				if active := tokenAPIInner(body, "activeProfile"); len(active) > 0 {
					rows = append(rows, [2]string{"ACTIVE-PROFILE", tokenAPIField(active, "id")},
						[2]string{"ACTIVE-CONFIG", tokenAPIField(active, "config")})
				}
				return writeDetailTable(a.Out, rows)
			})
		},
	}
	command.Flags().StringVar(&deviceSecret, "device-secret", "", "设备凭据明文 secret（机器令牌必填）")
	command.Flags().Int64Var(&revision, "revision", -1, "客户端上次拿到的 revision（省略/负数＝强制返回快照）")
	command.Flags().IntVar(&wait, "wait", 0, "长轮询等待秒数（0–25）")
	return command
}

func newModelsDevicesOfflineCommand(a *App) *cobra.Command {
	var deviceSecret string
	command := &cobra.Command{
		Use:   "offline <deviceId>",
		Short: "标记模型设备离线（POST /api/models/devices/{deviceId}/offline）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			headers := http.Header{}
			if deviceSecret != "" {
				headers.Set("X-Model-Device-Secret", deviceSecret)
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodPost, modelsPath("devices", args[0], "offline"), nil, headers)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"OK", tokenAPIField(objectOf(value), "ok")}})
			})
		},
	}
	command.Flags().StringVar(&deviceSecret, "device-secret", "", "设备凭据明文 secret（机器令牌必填）")
	return command
}

func modelsListItems(value any) []any {
	items, _ := objectOf(value)["items"].([]any)
	return items
}
