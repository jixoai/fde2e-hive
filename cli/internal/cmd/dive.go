package cmd

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Dive remote config sync commands (profiles / devices / sync). Command paths
// mirror the server's x-hive-* projection; the server enforces account scoping,
// the dive:read / dive:write scopes and (for device-scoped machine calls)
// X-Dive-Device-Secret. `dive devices sync` is the device-side pull (long-poll
// ≤25s); a profile's api_keys are masked in list/get responses.
func newDiveCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "dive",
		Short: "Dive 远程配置同步（配置档、设备与快照）",
	}
	command.AddCommand(
		newDiveProfilesCommand(a),
		newDiveDevicesCommand(a),
	)
	return command
}

func divePath(parts ...string) string {
	escaped := make([]string, 0, len(parts))
	for _, part := range parts {
		escaped = append(escaped, url.PathEscape(part))
	}
	return "/api/dive/" + strings.Join(escaped, "/")
}

// ---------------------------------------------------------------------------
// profiles
// ---------------------------------------------------------------------------

func newDiveProfilesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "profiles",
		Short: "Dive 配置档",
	}
	command.AddCommand(
		newDiveProfilesListCommand(a),
		newDiveProfilesGetCommand(a),
		newDiveProfilesCreateCommand(a),
		newDiveProfilesUpdateCommand(a),
		newDiveProfilesDeleteCommand(a),
		newDiveProfilesCopyCommand(a),
	)
	return command
}

func newDiveProfilesListCommand(a *App) *cobra.Command {
	var deviceID, deviceSecret string
	command := &cobra.Command{
		Use:   "list",
		Short: "列出 Dive 配置档（GET /api/dive/profiles）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := "/api/dive/profiles"
			headers := http.Header{}
			if strings.TrimSpace(deviceID) != "" {
				path += "?deviceId=" + url.QueryEscape(strings.TrimSpace(deviceID))
				if deviceSecret != "" {
					headers.Set("X-Dive-Device-Secret", deviceSecret)
				}
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodGet, path, nil, headers)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				rows := make([][]string, 0)
				for _, raw := range diveListItems(value) {
					item := objectOf(raw)
					rows = append(rows, []string{
						stringValue(item, "id"), stringValue(item, "name"), stringValue(item, "scope"),
						stringValue(item, "deviceId"), stringValue(item, "version"), stringValue(item, "updatedAt"),
					})
				}
				return output.Table(a.Out, []string{"ID", "NAME", "SCOPE", "DEVICE", "VERSION", "UPDATED"}, rows)
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device-id", "", "设备 id（只返回该设备可见的配置档）")
	command.Flags().StringVar(&deviceSecret, "device-secret", "", "设备凭据明文 secret（机器令牌带 --device-id 时必填）")
	return command
}

func newDiveProfilesGetCommand(a *App) *cobra.Command {
	var deviceID, deviceSecret string
	command := &cobra.Command{
		Use:   "get <id>",
		Short: "查看 Dive 配置档详情（GET /api/dive/profiles/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := divePath("profiles", args[0])
			headers := http.Header{}
			if strings.TrimSpace(deviceID) != "" {
				path += "?deviceId=" + url.QueryEscape(strings.TrimSpace(deviceID))
				if deviceSecret != "" {
					headers.Set("X-Dive-Device-Secret", deviceSecret)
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

func newDiveProfilesCreateCommand(a *App) *cobra.Command {
	var (
		name        string
		description string
		configPath  string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "创建 Dive 配置档（POST /api/dive/profiles）",
		Long: `创建账号级 shared Dive 配置档。--config @file.json 读取模型/服务配置
（base_urls、api_keys 等；api_keys 省略/空对象＝无密钥）。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			config, err := readJSONFlag(configPath, "config")
			if err != nil {
				return err
			}
			if err := a.confirmDestructive("创建 Dive 配置档 "+name, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/dive/profiles", map[string]any{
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
	command.Flags().StringVar(&configPath, "config", "", "配置 JSON 文件路径（必填）")
	addYesFlag(command, &yes)
	_ = command.MarkFlagRequired("name")
	_ = command.MarkFlagRequired("config")
	return command
}

func newDiveProfilesUpdateCommand(a *App) *cobra.Command {
	var (
		name         string
		description  string
		configPath   string
		deviceID     string
		deviceSecret string
		yes          bool
	)
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新 Dive 配置档（PUT /api/dive/profiles/{id}）",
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
			if err := a.confirmDestructive("更新 Dive 配置档 "+args[0]+"（使用该档的设备下次同步生效）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := divePath("profiles", args[0])
			headers := http.Header{}
			if strings.TrimSpace(deviceID) != "" {
				path += "?deviceId=" + url.QueryEscape(strings.TrimSpace(deviceID))
				if deviceSecret != "" {
					headers.Set("X-Dive-Device-Secret", deviceSecret)
				}
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodPut, path, payload, headers)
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
	command.Flags().StringVar(&configPath, "config", "", "配置 JSON 文件路径")
	command.Flags().StringVar(&deviceID, "device-id", "", "设备 id（device 档的机器凭据必填）")
	command.Flags().StringVar(&deviceSecret, "device-secret", "", "设备凭据明文 secret")
	addYesFlag(command, &yes)
	return command
}

func newDiveProfilesDeleteCommand(a *App) *cobra.Command {
	var deviceID, deviceSecret string
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除 Dive 配置档（DELETE /api/dive/profiles/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.confirmDestructive("删除 Dive 配置档 "+args[0], yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := divePath("profiles", args[0])
			headers := http.Header{}
			if strings.TrimSpace(deviceID) != "" {
				path += "?deviceId=" + url.QueryEscape(strings.TrimSpace(deviceID))
				if deviceSecret != "" {
					headers.Set("X-Dive-Device-Secret", deviceSecret)
				}
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodDelete, path, nil, headers)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"OK", tokenAPIField(objectOf(value), "ok")}})
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device-id", "", "设备 id")
	command.Flags().StringVar(&deviceSecret, "device-secret", "", "设备凭据明文 secret")
	addYesFlag(command, &yes)
	return command
}

func newDiveProfilesCopyCommand(a *App) *cobra.Command {
	var (
		deviceID     string
		deviceSecret string
		name         string
		yes          bool
	)
	command := &cobra.Command{
		Use:   "copy <id>",
		Short: "另存 Dive 配置档副本到设备（POST /api/dive/profiles/{id}/copy）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(deviceID) == "" {
				return newUsageError("--device-id 不能为空")
			}
			if err := a.confirmDestructive("另存 Dive 配置档 "+args[0]+" 为设备 "+deviceID+" 的私有副本", yes); err != nil {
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
				headers.Set("X-Dive-Device-Secret", deviceSecret)
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodPost, divePath("profiles", args[0], "copy"), payload, headers)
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

func newDiveDevicesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "devices",
		Short: "Dive 设备（注册、选档、心跳、同步、离线）",
	}
	command.AddCommand(
		newDiveDevicesListCommand(a),
		newDiveDevicesRegisterCommand(a),
		newDiveDevicesSelectCommand(a),
		newDiveDevicesHeartbeatCommand(a),
		newDiveDevicesSyncCommand(a),
		newDiveDevicesSaveProfileCommand(a),
		newDiveDevicesOfflineCommand(a),
	)
	return command
}

func newDiveDevicesListCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "list",
		Short: "列出 Dive 设备（GET /api/dive/devices）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/dive/devices", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				rows := make([][]string, 0)
				for _, raw := range diveListItems(value) {
					item := objectOf(raw)
					rows = append(rows, []string{
						stringValue(item, "deviceId"), stringValue(item, "name"), stringValue(item, "platform"),
						stringValue(item, "online"), stringValue(item, "activeProfileId"), stringValue(item, "lastSeenAt"),
					})
				}
				return output.Table(a.Out, []string{"DEVICE", "NAME", "PLATFORM", "ONLINE", "ACTIVE-PROFILE", "LAST-SEEN"}, rows)
			})
		},
	}
	return command
}

func newDiveDevicesRegisterCommand(a *App) *cobra.Command {
	var (
		deviceID   string
		name       string
		platform   string
		appVersion string
		secret     string
		secretOut  string
		secretHash string
	)
	command := &cobra.Command{
		Use:   "register",
		Short: "注册 Dive 设备（POST /api/dive/devices/register）",
		Long: `按当前账号绑定 Dive 设备。可传 --secret-hash（64 位 sha256 hex）或 --secret <明文>
（CLI 本地计算 sha256，明文不发送）；--secret-out <path> 把明文写入 0600 文件。`,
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
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/dive/devices/register", map[string]any{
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
	command.Flags().StringVar(&appVersion, "app-version", "", "Dive 版本")
	command.Flags().StringVar(&secret, "secret", "", "设备凭据明文（CLI 本地计算 sha256，不发送明文）")
	command.Flags().StringVar(&secretOut, "secret-out", "", "把 --secret 明文写入该路径（0600）")
	command.Flags().StringVar(&secretHash, "secret-hash", "", "sha256(deviceSecret) 的 64 位小写 hex")
	_ = command.MarkFlagRequired("device-id")
	return command
}

func newDiveDevicesSelectCommand(a *App) *cobra.Command {
	var (
		deviceSecret string
		profileID    string
		yes          bool
	)
	command := &cobra.Command{
		Use:   "select-profile <deviceId>",
		Short: "Dive 设备选择配置档（POST /api/dive/devices/{deviceId}/active-profile）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(profileID) == "" {
				return newUsageError("--profile-id 不能为空")
			}
			if err := a.confirmDestructive("Dive 设备 "+args[0]+" 切换到配置档 "+profileID, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			headers := http.Header{}
			if deviceSecret != "" {
				headers.Set("X-Dive-Device-Secret", deviceSecret)
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodPost,
				divePath("devices", args[0], "active-profile"), map[string]any{"profileId": profileID}, headers)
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

func newDiveDevicesHeartbeatCommand(a *App) *cobra.Command {
	var deviceSecret string
	command := &cobra.Command{
		Use:   "heartbeat <deviceId>",
		Short: "Dive 设备心跳（POST /api/dive/devices/{deviceId}/heartbeat）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			headers := http.Header{}
			if deviceSecret != "" {
				headers.Set("X-Dive-Device-Secret", deviceSecret)
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodPost, divePath("devices", args[0], "heartbeat"), nil, headers)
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

func newDiveDevicesSyncCommand(a *App) *cobra.Command {
	var (
		deviceSecret string
		revision     int64
		wait         int
	)
	command := &cobra.Command{
		Use:   "sync <deviceId>",
		Short: "拉取 Dive 同步快照（GET /api/dive/devices/{deviceId}/sync）",
		Long: `返回账号 revision、设备状态、可见配置档（掩码）与 activeProfile（明文配置）。
revision 未变且 --wait>0 时服务端长轮询等待变更（0–25 秒）。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if wait < 0 || wait > 25 {
				return newUsageError("--wait 须为 0–25")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := divePath("devices", args[0], "sync") + "?revision=" + strconv.FormatInt(revision, 10) + "&wait=" + strconv.Itoa(wait)
			headers := http.Header{}
			if deviceSecret != "" {
				headers.Set("X-Dive-Device-Secret", deviceSecret)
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

func newDiveDevicesSaveProfileCommand(a *App) *cobra.Command {
	var (
		deviceSecret string
		mode         string
		profileID    string
		name         string
		configPath   string
		yes          bool
	)
	command := &cobra.Command{
		Use:   "save-profile <deviceId>",
		Short: "Dive 设备保存配置档（POST /api/dive/devices/{deviceId}/save-profile）",
		Long: `将修改后的配置保存回原档（--mode shared，多设备同步）或另存为设备私有副本
（--mode copy）。--config @file.json 提供修改后的配置；api_keys 规则与更新档一致。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(profileID) == "" {
				return newUsageError("--profile-id 不能为空")
			}
			targetMode := strings.TrimSpace(mode)
			if targetMode == "" {
				targetMode = "shared"
			}
			if targetMode != "shared" && targetMode != "copy" {
				return newUsageError("--mode 只能是 shared 或 copy")
			}
			config, err := readJSONFlag(configPath, "config")
			if err != nil {
				return err
			}
			if err := a.confirmDestructive("Dive 设备 "+args[0]+" 保存配置档 "+profileID+"（"+targetMode+"）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			payload := map[string]any{"mode": targetMode, "profileId": profileID, "config": config}
			if strings.TrimSpace(name) != "" {
				payload["name"] = strings.TrimSpace(name)
			}
			headers := http.Header{}
			if deviceSecret != "" {
				headers.Set("X-Dive-Device-Secret", deviceSecret)
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodPost,
				divePath("devices", args[0], "save-profile"), payload, headers)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				profile := tokenAPIInner(value, "profile")
				return writeDetailTable(a.Out, tokenAPIRows(profile, "id", "name", "scope", "deviceId", "version"))
			})
		},
	}
	command.Flags().StringVar(&deviceSecret, "device-secret", "", "设备凭据明文 secret（机器令牌必填）")
	command.Flags().StringVar(&mode, "mode", "shared", "shared（保存回原档）或 copy（另存设备副本）")
	command.Flags().StringVar(&profileID, "profile-id", "", "源配置档 id（必填）")
	command.Flags().StringVar(&name, "name", "", "另存副本时的名称")
	command.Flags().StringVar(&configPath, "config", "", "修改后的配置 JSON 文件路径（必填）")
	addYesFlag(command, &yes)
	_ = command.MarkFlagRequired("profile-id")
	_ = command.MarkFlagRequired("config")
	return command
}

func newDiveDevicesOfflineCommand(a *App) *cobra.Command {
	var deviceSecret string
	command := &cobra.Command{
		Use:   "offline <deviceId>",
		Short: "标记 Dive 设备离线（POST /api/dive/devices/{deviceId}/offline）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			headers := http.Header{}
			if deviceSecret != "" {
				headers.Set("X-Dive-Device-Secret", deviceSecret)
			}
			value, err := a.callAPIRequest(cmd.Context(), auth.Client, http.MethodPost, divePath("devices", args[0], "offline"), nil, headers)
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

func diveListItems(value any) []any {
	items, _ := objectOf(value)["items"].([]any)
	return items
}
