package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Hive 短信标准服务：分组（频道）/成员/通道/签名/模板/发送/消息/用量。
// 与 operations_generated.go 的命令路径一一对应；权限由服务端按分组成员角色
// 与 sms:* 能力/令牌 scope 判定（admin 直通）。通道 AccessKey 只写不读。

func newSMSCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "sms",
		Short: "Hive 短信服务（分组/频道、上游通道、签名、模板、发送、记录、用量）",
	}
	command.AddCommand(
		newSMSGroupsCommand(a),
		newSMSMembersCommand(a),
		newSMSChannelsCommand(a),
		newSMSSignaturesCommand(a),
		newSMSTemplatesCommand(a),
		newSMSSendCommand(a),
		newSMSMessagesCommand(a),
		newSMSUsageCommand(a),
	)
	return command
}

func smsPath(parts ...string) string {
	escaped := make([]string, 0, len(parts))
	for _, part := range parts {
		escaped = append(escaped, url.PathEscape(part))
	}
	return "/api/sms/" + strings.Join(escaped, "/")
}

func smsGroupRows(item map[string]any) []string {
	return []string{
		tokenAPIField(item, "id"),
		tokenAPIField(item, "slug"),
		tokenAPIField(item, "name"),
		tokenAPIField(item, "status"),
		tokenAPIField(item, "myRole"),
		tokenAPIField(item, "channelCount"),
		tokenAPIField(item, "templateCount"),
	}
}

func smsGroupHeader() []string {
	return []string{"ID", "SLUG", "NAME", "STATUS", "ROLE", "CHANNELS", "TEMPLATES"}
}

// ---------------------------------------------------------------------------
// groups
// ---------------------------------------------------------------------------

func newSMSGroupsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "groups", Short: "短信分组（频道）管理"}
	command.AddCommand(
		newSMSGroupsListCommand(a),
		newSMSGroupsCreateCommand(a),
		newSMSGroupsGetCommand(a),
		newSMSGroupsUpdateCommand(a),
		newSMSGroupsDeleteCommand(a),
	)
	return command
}

func newSMSGroupsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出可访问的短信分组（GET /api/sms/groups）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/sms/groups", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					rows = append(rows, smsGroupRows(objectOf(raw)))
				}
				return output.Table(a.Out, smsGroupHeader(), rows)
			})
		},
	}
}

func newSMSGroupsCreateCommand(a *App) *cobra.Command {
	var slug, name, description string
	var yes bool
	command := &cobra.Command{
		Use:   "create",
		Short: "创建短信分组（POST /api/sms/groups；需 sms:admin 或 admin）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(slug) == "" || strings.TrimSpace(name) == "" {
				return newUsageError("--slug、--name 必填")
			}
			plan := fmt.Sprintf("创建短信分组 %s（%s）", strings.TrimSpace(slug), strings.TrimSpace(name))
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			body := map[string]any{"slug": strings.TrimSpace(slug), "name": strings.TrimSpace(name)}
			if strings.TrimSpace(description) != "" {
				body["description"] = strings.TrimSpace(description)
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/sms/groups", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				group, err := unwrapObject(value, "group", "创建短信分组")
				if err != nil {
					return err
				}
				return output.Table(a.Out, smsGroupHeader(), [][]string{smsGroupRows(group)})
			})
		},
	}
	command.Flags().StringVar(&slug, "slug", "", "分组标识（小写字母/数字/_/-，2–32，必填）")
	command.Flags().StringVar(&name, "name", "", "分组名称（1–64，必填）")
	command.Flags().StringVar(&description, "description", "", "描述（≤500）")
	addYesFlag(command, &yes)
	return command
}

func newSMSGroupsGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "读取短信分组详情（GET /api/sms/groups/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, smsPath("groups", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				group, err := unwrapObject(value, "group", "读取短信分组")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(group,
					"id", "slug", "name", "description", "status", "myRole",
					"memberCount", "channelCount", "signatureCount", "templateCount",
					"canSend", "canWrite", "canManage"))
			})
		},
	}
}

func newSMSGroupsUpdateCommand(a *App) *cobra.Command {
	var name, description, status string
	var yes bool
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新短信分组（PATCH /api/sms/groups/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cmd.Flags()
			if !flags.Changed("name") && !flags.Changed("description") && !flags.Changed("status") {
				return newUsageError("至少提供一个要修改的字段（--name/--description/--status）")
			}
			body := map[string]any{}
			if flags.Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if flags.Changed("description") {
				body["description"] = strings.TrimSpace(description)
			}
			if flags.Changed("status") {
				body["status"] = strings.TrimSpace(status)
			}
			plan := "更新短信分组 " + args[0]
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, smsPath("groups", args[0]), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				group, err := unwrapObject(value, "group", "更新短信分组")
				if err != nil {
					return err
				}
				return output.Table(a.Out, smsGroupHeader(), [][]string{smsGroupRows(group)})
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "新名称")
	command.Flags().StringVar(&description, "description", "", "新描述")
	command.Flags().StringVar(&status, "status", "", "新状态：active|disabled")
	addYesFlag(command, &yes)
	return command
}

func newSMSGroupsDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除短信分组（DELETE /api/sms/groups/{id}；级联删除组内资源）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			plan := "删除短信分组 " + args[0] + "（级联删除组内通道、签名、模板、消息与成员，不可恢复）"
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, smsPath("groups", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return output.JSON(a.Out, value)
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

// ---------------------------------------------------------------------------
// members
// ---------------------------------------------------------------------------

func newSMSMembersCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "members", Short: "短信分组成员授权管理"}
	command.AddCommand(
		newSMSMembersListCommand(a),
		newSMSMembersSetCommand(a),
		newSMSMembersRemoveCommand(a),
	)
	return command
}

func newSMSMembersListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list <groupId>",
		Short: "列出分组成员（GET /api/sms/groups/{groupId}/members）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet,
				smsPath("groups", args[0], "members"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					m := objectOf(raw)
					rows = append(rows, []string{
						tokenAPIField(m, "accountId"), tokenAPIField(m, "username"),
						tokenAPIField(m, "displayName"), tokenAPIField(m, "role"),
					})
				}
				return output.Table(a.Out, []string{"ACCOUNT", "USERNAME", "DISPLAY", "ROLE"}, rows)
			})
		},
	}
}

func newSMSMembersSetCommand(a *App) *cobra.Command {
	var role string
	var yes bool
	command := &cobra.Command{
		Use:   "set <groupId> <accountId>",
		Short: "设置分组成员角色（PUT /api/sms/groups/{groupId}/members/{accountId}）",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			role = strings.TrimSpace(role)
			if role != "viewer" && role != "operator" && role != "manager" {
				return newUsageError("--role 必须是 viewer、operator 或 manager")
			}
			plan := fmt.Sprintf("设置分组 %s 的成员 %s 角色为 %s", args[0], args[1], role)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut,
				smsPath("groups", args[0], "members", args[1]), map[string]any{"role": role})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				member, err := unwrapObject(value, "member", "设置分组成员")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(member, "accountId", "username", "displayName", "role"))
			})
		},
	}
	command.Flags().StringVar(&role, "role", "", "角色：viewer|operator|manager（必填）")
	addYesFlag(command, &yes)
	return command
}

func newSMSMembersRemoveCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "remove <groupId> <accountId>",
		Short: "移除分组成员（DELETE /api/sms/groups/{groupId}/members/{accountId}）",
		Args:  exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			plan := fmt.Sprintf("移除分组 %s 的成员 %s", args[0], args[1])
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete,
				smsPath("groups", args[0], "members", args[1]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return output.JSON(a.Out, value)
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

// ---------------------------------------------------------------------------
// channels
// ---------------------------------------------------------------------------

func newSMSChannelsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "channels", Short: "上游短信通道（适配器实例）管理"}
	command.AddCommand(
		newSMSChannelsListCommand(a),
		newSMSChannelsCreateCommand(a),
		newSMSChannelsGetCommand(a),
		newSMSChannelsUpdateCommand(a),
		newSMSChannelsDeleteCommand(a),
		newSMSChannelsTestCommand(a),
	)
	return command
}

func smsChannelRows(item map[string]any) []string {
	config := objectOf(item["config"])
	return []string{
		tokenAPIField(item, "id"),
		tokenAPIField(item, "name"),
		tokenAPIField(item, "provider"),
		tokenAPIField(item, "region"),
		tokenAPIField(item, "status"),
		tokenAPIField(item, "priority"),
		tokenAPIField(item, "accessKeyIdMask"),
		tokenAPIField(config, "endpoint"),
	}
}

func newSMSChannelsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list <groupId>",
		Short: "列出分组通道（GET /api/sms/groups/{groupId}/channels）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet,
				smsPath("groups", args[0], "channels"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					rows = append(rows, smsChannelRows(objectOf(raw)))
				}
				return output.Table(a.Out,
					[]string{"ID", "NAME", "PROVIDER", "REGION", "STATUS", "PRIORITY", "ACCESSKEY", "ENDPOINT"}, rows)
			})
		},
	}
}

func newSMSChannelsCreateCommand(a *App) *cobra.Command {
	var name, provider, region, endpoint, defaultSign string
	var akID, akSecret, akIDFile, akSecretFile, status string
	var priority int
	var yes bool
	command := &cobra.Command{
		Use:   "create <groupId>",
		Short: "创建上游通道（POST /api/sms/groups/{groupId}/channels；密钥只写不回显）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(name) == "" {
				return newUsageError("--name 必填")
			}
			idVal, err := readSecretFlag(akID, akIDFile, "--access-key-id", "--access-key-id-file")
			if err != nil {
				return err
			}
			secretVal, err := readSecretFlag(akSecret, akSecretFile, "--access-key-secret", "--access-key-secret-file")
			if err != nil {
				return err
			}
			if (idVal != "") != (secretVal != "") {
				return newUsageError("--access-key-id 与 --access-key-secret 必须同时提供")
			}
			config := map[string]any{}
			if strings.TrimSpace(endpoint) != "" {
				config["endpoint"] = strings.TrimSpace(endpoint)
			}
			if strings.TrimSpace(defaultSign) != "" {
				config["defaultSignName"] = strings.TrimSpace(defaultSign)
			}
			body := map[string]any{
				"name":     strings.TrimSpace(name),
				"provider": orDefault(strings.TrimSpace(provider), "aliyun"),
				"config":   config,
			}
			if strings.TrimSpace(region) != "" {
				body["region"] = strings.TrimSpace(region)
			}
			if strings.TrimSpace(status) != "" {
				body["status"] = strings.TrimSpace(status)
			}
			if cmd.Flags().Changed("priority") {
				body["priority"] = priority
			}
			if idVal != "" {
				body["accessKeyId"] = idVal
				body["accessKeySecret"] = secretVal
			}
			plan := fmt.Sprintf("在分组 %s 创建通道 %s（%s）", args[0], strings.TrimSpace(name), orDefault(strings.TrimSpace(provider), "aliyun"))
			if idVal != "" {
				plan += "\nAccessKey：只写入不回显"
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost,
				smsPath("groups", args[0], "channels"), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				channel, err := unwrapObject(value, "channel", "创建通道")
				if err != nil {
					return err
				}
				return output.Table(a.Out,
					[]string{"ID", "NAME", "PROVIDER", "REGION", "STATUS", "PRIORITY", "ACCESSKEY", "ENDPOINT"},
					[][]string{smsChannelRows(channel)})
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "通道名称（1–64，必填）")
	command.Flags().StringVar(&provider, "provider", "aliyun", "上游适配器（默认 aliyun）")
	command.Flags().StringVar(&region, "region", "", "区域（默认 cn-hangzhou）")
	command.Flags().StringVar(&endpoint, "endpoint", "", "自定义上游地址（https）")
	command.Flags().StringVar(&defaultSign, "default-sign", "", "默认签名名称")
	command.Flags().StringVar(&akID, "access-key-id", "", "AccessKeyId（写只，加密存储）")
	command.Flags().StringVar(&akIDFile, "access-key-id-file", "", "从文件读取 AccessKeyId")
	command.Flags().StringVar(&akSecret, "access-key-secret", "", "AccessKeySecret（写只，加密存储）")
	command.Flags().StringVar(&akSecretFile, "access-key-secret-file", "", "从文件读取 AccessKeySecret")
	command.Flags().StringVar(&status, "status", "", "状态：draft|active|disabled（默认 draft）")
	command.Flags().IntVar(&priority, "priority", 100, "优先级（0–10000，默认 100）")
	addYesFlag(command, &yes)
	return command
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func newSMSChannelsGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "读取通道详情（GET /api/sms/channels/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, smsPath("channels", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				channel, err := unwrapObject(value, "channel", "读取通道")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(channel,
					"id", "groupId", "name", "provider", "region", "status", "priority",
					"secretsConfigured", "accessKeyIdMask", "config"))
			})
		},
	}
}

func newSMSChannelsUpdateCommand(a *App) *cobra.Command {
	var name, region, endpoint, defaultSign, akID, akSecret, akIDFile, akSecretFile, status string
	var clearSecrets bool
	var priority int
	var yes bool
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新上游通道（PUT /api/sms/channels/{id}；凭据只写不读）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cmd.Flags()
			idVal, err := readSecretFlag(akID, akIDFile, "--access-key-id", "--access-key-id-file")
			if err != nil {
				return err
			}
			secretVal, err := readSecretFlag(akSecret, akSecretFile, "--access-key-secret", "--access-key-secret-file")
			if err != nil {
				return err
			}
			if (idVal != "") != (secretVal != "") {
				return newUsageError("--access-key-id 与 --access-key-secret 必须同时提供")
			}
			if clearSecrets && idVal != "" {
				return newUsageError("--clear-secrets 与 AccessKey 不能同时提供")
			}
			body := map[string]any{}
			if flags.Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if flags.Changed("region") {
				body["region"] = strings.TrimSpace(region)
			}
			if flags.Changed("status") {
				body["status"] = strings.TrimSpace(status)
			}
			if flags.Changed("priority") {
				body["priority"] = priority
			}
			if flags.Changed("endpoint") || flags.Changed("default-sign") {
				config := map[string]any{}
				if flags.Changed("endpoint") {
					config["endpoint"] = strings.TrimSpace(endpoint)
				}
				if flags.Changed("default-sign") {
					config["defaultSignName"] = strings.TrimSpace(defaultSign)
				}
				body["config"] = config
			}
			if idVal != "" {
				body["accessKeyId"] = idVal
				body["accessKeySecret"] = secretVal
			}
			if clearSecrets {
				body["clearSecrets"] = true
			}
			if len(body) == 0 {
				return newUsageError("至少提供一个要修改的字段")
			}
			plan := "更新短信通道 " + args[0]
			if idVal != "" {
				plan += "（替换 AccessKey，不回显）"
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, smsPath("channels", args[0]), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				channel, err := unwrapObject(value, "channel", "更新通道")
				if err != nil {
					return err
				}
				return output.Table(a.Out,
					[]string{"ID", "NAME", "PROVIDER", "REGION", "STATUS", "PRIORITY", "ACCESSKEY", "ENDPOINT"},
					[][]string{smsChannelRows(channel)})
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "新名称")
	command.Flags().StringVar(&region, "region", "", "新区域")
	command.Flags().StringVar(&status, "status", "", "新状态：draft|active|disabled")
	command.Flags().IntVar(&priority, "priority", 100, "新优先级")
	command.Flags().StringVar(&endpoint, "endpoint", "", "新上游地址")
	command.Flags().StringVar(&defaultSign, "default-sign", "", "新默认签名")
	command.Flags().StringVar(&akID, "access-key-id", "", "新 AccessKeyId（写只）")
	command.Flags().StringVar(&akIDFile, "access-key-id-file", "", "从文件读取新 AccessKeyId")
	command.Flags().StringVar(&akSecret, "access-key-secret", "", "新 AccessKeySecret（写只）")
	command.Flags().StringVar(&akSecretFile, "access-key-secret-file", "", "从文件读取新 AccessKeySecret")
	command.Flags().BoolVar(&clearSecrets, "clear-secrets", false, "清除已保存凭据（仅停用时允许）")
	addYesFlag(command, &yes)
	return command
}

func newSMSChannelsDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除上游通道（DELETE /api/sms/channels/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			plan := "删除短信通道 " + args[0]
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, smsPath("channels", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return output.JSON(a.Out, value)
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newSMSChannelsTestCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "test <id>",
		Short: "测试通道凭据连通性（POST /api/sms/channels/{id}/test）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, smsPath("channels", args[0], "test"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				obj := objectOf(value)
				return writeDetailTable(a.Out, [][2]string{
					{"OK", tokenAPIField(obj, "ok")},
					{"PROVIDER", tokenAPIField(obj, "provider")},
					{"LATENCYMS", tokenAPIField(obj, "latencyMs")},
				})
			})
		},
	}
}

// ---------------------------------------------------------------------------
// signatures
// ---------------------------------------------------------------------------

func newSMSSignaturesCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "signatures", Short: "短信签名登记与审核状态"}
	command.AddCommand(
		newSMSSignaturesListCommand(a),
		newSMSSignaturesCreateCommand(a),
		newSMSSignaturesUpdateCommand(a),
		newSMSSignaturesDeleteCommand(a),
	)
	return command
}

func newSMSSignaturesListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list <groupId>",
		Short: "列出分组签名（GET /api/sms/groups/{groupId}/signatures）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet,
				smsPath("groups", args[0], "signatures"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					sig := objectOf(raw)
					rows = append(rows, []string{
						tokenAPIField(sig, "id"), tokenAPIField(sig, "name"),
						tokenAPIField(sig, "provider"), tokenAPIField(sig, "status"), tokenAPIField(sig, "notes"),
					})
				}
				return output.Table(a.Out, []string{"ID", "NAME", "PROVIDER", "STATUS", "NOTES"}, rows)
			})
		},
	}
}

func newSMSSignaturesCreateCommand(a *App) *cobra.Command {
	var name, provider, notes string
	var yes bool
	command := &cobra.Command{
		Use:   "create <groupId>",
		Short: "登记短信签名（POST /api/sms/groups/{groupId}/signatures）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(name) == "" {
				return newUsageError("--name 必填")
			}
			plan := fmt.Sprintf("在分组 %s 登记签名 %s", args[0], strings.TrimSpace(name))
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			body := map[string]any{"name": strings.TrimSpace(name)}
			if strings.TrimSpace(provider) != "" {
				body["provider"] = strings.TrimSpace(provider)
			}
			if strings.TrimSpace(notes) != "" {
				body["notes"] = strings.TrimSpace(notes)
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost,
				smsPath("groups", args[0], "signatures"), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				sig, err := unwrapObject(value, "signature", "登记签名")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(sig, "id", "groupId", "name", "provider", "status", "notes"))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "签名名称（2–25，必填）")
	command.Flags().StringVar(&provider, "provider", "", "上游（默认 aliyun）")
	command.Flags().StringVar(&notes, "notes", "", "备注")
	addYesFlag(command, &yes)
	return command
}

func newSMSSignaturesUpdateCommand(a *App) *cobra.Command {
	var name, status, notes string
	var yes bool
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新签名状态/名称（PUT /api/sms/signatures/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cmd.Flags()
			if !flags.Changed("name") && !flags.Changed("status") && !flags.Changed("notes") {
				return newUsageError("至少提供一个要修改的字段（--name/--status/--notes）")
			}
			body := map[string]any{}
			if flags.Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if flags.Changed("status") {
				body["status"] = strings.TrimSpace(status)
			}
			if flags.Changed("notes") {
				body["notes"] = strings.TrimSpace(notes)
			}
			plan := "更新短信签名 " + args[0]
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut,
				smsPath("signatures", args[0]), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				sig, err := unwrapObject(value, "signature", "更新签名")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(sig, "id", "groupId", "name", "provider", "status", "notes"))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "新名称")
	command.Flags().StringVar(&status, "status", "", "新状态：draft|submitted|approved|rejected|disabled")
	command.Flags().StringVar(&notes, "notes", "", "新备注")
	addYesFlag(command, &yes)
	return command
}

func newSMSSignaturesDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除短信签名（DELETE /api/sms/signatures/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			plan := "删除短信签名 " + args[0]
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, smsPath("signatures", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return output.JSON(a.Out, value)
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

// ---------------------------------------------------------------------------
// templates
// ---------------------------------------------------------------------------

func newSMSTemplatesCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "templates", Short: "短信模板（{{var}} 标准方言）"}
	command.AddCommand(
		newSMSTemplatesListCommand(a),
		newSMSTemplatesGetCommand(a),
		newSMSTemplatesCreateCommand(a),
		newSMSTemplatesUpdateCommand(a),
		newSMSTemplatesApproveCommand(a),
		newSMSTemplatesDeleteCommand(a),
	)
	return command
}

func smsTemplateRows(item map[string]any) []string {
	return []string{
		tokenAPIField(item, "id"),
		tokenAPIField(item, "name"),
		tokenAPIField(item, "category"),
		tokenAPIField(item, "status"),
		tokenAPIField(item, "version"),
		tokenAPIField(item, "content"),
	}
}

func newSMSTemplatesListCommand(a *App) *cobra.Command {
	var category, status string
	command := &cobra.Command{
		Use:   "list <groupId>",
		Short: "列出分组模板（GET /api/sms/groups/{groupId}/templates）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			if strings.TrimSpace(category) != "" {
				query.Set("category", strings.TrimSpace(category))
			}
			if strings.TrimSpace(status) != "" {
				query.Set("status", strings.TrimSpace(status))
			}
			path := smsPath("groups", args[0], "templates")
			if encoded := query.Encode(); encoded != "" {
				path += "?" + encoded
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					rows = append(rows, smsTemplateRows(objectOf(raw)))
				}
				return output.Table(a.Out, []string{"ID", "NAME", "CATEGORY", "STATUS", "VERSION", "CONTENT"}, rows)
			})
		},
	}
	command.Flags().StringVar(&category, "category", "", "分类过滤：otp|notification|marketing")
	command.Flags().StringVar(&status, "status", "", "状态过滤：draft|approved|disabled")
	return command
}

func newSMSTemplatesGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "读取模板详情（GET /api/sms/templates/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, smsPath("templates", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				tpl, err := unwrapObject(value, "template", "读取模板")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(tpl,
					"id", "groupId", "name", "description", "category", "content", "variables", "status", "providerRefs", "version"))
			})
		},
	}
}

func newSMSTemplatesCreateCommand(a *App) *cobra.Command {
	var name, description, category, content, contentFile, templateCode, signName string
	var yes bool
	command := &cobra.Command{
		Use:   "create <groupId>",
		Short: "创建短信模板（POST /api/sms/groups/{groupId}/templates）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(name) == "" {
				return newUsageError("--name 必填")
			}
			text, err := readTextFlag(content, contentFile, "--content", "--content-file")
			if err != nil {
				return err
			}
			if text == "" {
				return newUsageError("--content 或 --content-file 必填")
			}
			body := map[string]any{
				"name":     strings.TrimSpace(name),
				"category": orDefault(strings.TrimSpace(category), "notification"),
				"content":  text,
			}
			if strings.TrimSpace(description) != "" {
				body["description"] = strings.TrimSpace(description)
			}
			if strings.TrimSpace(templateCode) != "" || strings.TrimSpace(signName) != "" {
				body["providerRefs"] = map[string]any{"aliyun": map[string]any{
					"templateCode": strings.TrimSpace(templateCode),
					"signName":     strings.TrimSpace(signName),
				}}
			}
			plan := fmt.Sprintf("在分组 %s 创建模板 %s（%s）", args[0], strings.TrimSpace(name), orDefault(strings.TrimSpace(category), "notification"))
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost,
				smsPath("groups", args[0], "templates"), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				tpl, err := unwrapObject(value, "template", "创建模板")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(tpl,
					"id", "groupId", "name", "category", "status", "version", "content", "variables"))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "模板名称（1–64，必填）")
	command.Flags().StringVar(&description, "description", "", "描述")
	command.Flags().StringVar(&category, "category", "notification", "分类：otp|notification|marketing")
	command.Flags().StringVar(&content, "content", "", "模板内容（{{var}} 方言）")
	command.Flags().StringVar(&contentFile, "content-file", "", "从文件读取模板内容")
	command.Flags().StringVar(&templateCode, "template-code", "", "阿里云模板 code（providerRefs.aliyun.templateCode）")
	command.Flags().StringVar(&signName, "sign-name", "", "默认签名（providerRefs.aliyun.signName）")
	addYesFlag(command, &yes)
	return command
}

func readTextFlag(value, fileFlag, valueName, fileName string) (string, error) {
	if strings.TrimSpace(fileFlag) != "" {
		if strings.TrimSpace(value) != "" {
			return "", newUsageError(valueName + " 与 " + fileName + " 只能二选一")
		}
		raw, err := readFileTrimmed(fileFlag)
		if err != nil {
			return "", newUsageError("读取 " + fileName + " 失败：" + err.Error())
		}
		return raw, nil
	}
	return value, nil
}

func newSMSTemplatesUpdateCommand(a *App) *cobra.Command {
	var name, description, category, content, contentFile, templateCode, signName string
	var yes bool
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新短信模板（PUT /api/sms/templates/{id}；内容改动重置 draft 并递增 version）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cmd.Flags()
			body := map[string]any{}
			if flags.Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if flags.Changed("description") {
				body["description"] = strings.TrimSpace(description)
			}
			if flags.Changed("category") {
				body["category"] = strings.TrimSpace(category)
			}
			if flags.Changed("content") || flags.Changed("content-file") {
				text, err := readTextFlag(content, contentFile, "--content", "--content-file")
				if err != nil {
					return err
				}
				body["content"] = text
			}
			if flags.Changed("template-code") || flags.Changed("sign-name") {
				// Send only the fields being changed; the server merges into the
				// existing mapping so a partial update cannot wipe the other field.
				aliyun := map[string]any{}
				if flags.Changed("template-code") {
					aliyun["templateCode"] = strings.TrimSpace(templateCode)
				}
				if flags.Changed("sign-name") {
					aliyun["signName"] = strings.TrimSpace(signName)
				}
				body["providerRefs"] = map[string]any{"aliyun": aliyun}
			}
			if len(body) == 0 {
				return newUsageError("至少提供一个要修改的字段")
			}
			plan := "更新短信模板 " + args[0]
			if _, ok := body["content"]; ok {
				plan += "（内容改动会递增 version 并重置为 draft，需重新审核）"
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut,
				smsPath("templates", args[0]), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				tpl, err := unwrapObject(value, "template", "更新模板")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(tpl,
					"id", "groupId", "name", "category", "status", "version", "content"))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "新名称")
	command.Flags().StringVar(&description, "description", "", "新描述")
	command.Flags().StringVar(&category, "category", "", "新分类：otp|notification|marketing")
	command.Flags().StringVar(&content, "content", "", "新内容")
	command.Flags().StringVar(&contentFile, "content-file", "", "从文件读取新内容")
	command.Flags().StringVar(&templateCode, "template-code", "", "阿里云模板 code")
	command.Flags().StringVar(&signName, "sign-name", "", "默认签名")
	addYesFlag(command, &yes)
	return command
}

func newSMSTemplatesApproveCommand(a *App) *cobra.Command {
	var templateCode, signName string
	var yes bool
	command := &cobra.Command{
		Use:   "approve <id>",
		Short: "审核通过模板并写入厂商映射（POST /api/sms/templates/{id}/approve）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if strings.TrimSpace(templateCode) != "" || strings.TrimSpace(signName) != "" {
				body["providerRefs"] = map[string]any{"aliyun": map[string]any{
					"templateCode": strings.TrimSpace(templateCode),
					"signName":     strings.TrimSpace(signName),
				}}
			}
			plan := "审核通过短信模板 " + args[0]
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost,
				smsPath("templates", args[0], "approve"), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				tpl, err := unwrapObject(value, "template", "审核模板")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(tpl,
					"id", "name", "category", "status", "version", "providerRefs"))
			})
		},
	}
	command.Flags().StringVar(&templateCode, "template-code", "", "阿里云模板 code（必填，除非模板已存有）")
	command.Flags().StringVar(&signName, "sign-name", "", "默认签名名称")
	addYesFlag(command, &yes)
	return command
}

func newSMSTemplatesDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除短信模板（DELETE /api/sms/templates/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			plan := "删除短信模板 " + args[0]
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, smsPath("templates", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return output.JSON(a.Out, value)
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

// ---------------------------------------------------------------------------
// send / messages / usage
// ---------------------------------------------------------------------------

func parseParamFlags(values []string) (map[string]string, error) {
	params := map[string]string{}
	for _, raw := range values {
		key, value, ok := strings.Cut(raw, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, newUsageError("--param 格式须为 key=value：" + raw)
		}
		params[strings.TrimSpace(key)] = value
	}
	return params, nil
}

func newSMSSendCommand(a *App) *cobra.Command {
	var groupID, templateID, signatureID, signatureName, to, requestID, channelID, paramsJSON string
	var params []string
	var yes bool
	command := &cobra.Command{
		Use:   "send",
		Short: "通过已审核模板发送短信（POST /api/sms/send；需 --yes）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(groupID) == "" || strings.TrimSpace(templateID) == "" || strings.TrimSpace(to) == "" {
				return newUsageError("--group-id、--template-id、--to 必填")
			}
			paramMap, err := parseParamFlags(params)
			if err != nil {
				return err
			}
			if strings.TrimSpace(paramsJSON) != "" {
				var parsed map[string]string
				if err := json.Unmarshal([]byte(paramsJSON), &parsed); err != nil {
					return newUsageError("--params-json 不是合法的 JSON 字符串映射：" + err.Error())
				}
				for k, v := range parsed {
					paramMap[k] = v
				}
			}
			body := map[string]any{
				"groupId":    strings.TrimSpace(groupID),
				"templateId": strings.TrimSpace(templateID),
				"to":         strings.TrimSpace(to),
				"params":     paramMap,
			}
			if strings.TrimSpace(signatureID) != "" {
				body["signatureId"] = strings.TrimSpace(signatureID)
			}
			if strings.TrimSpace(signatureName) != "" {
				body["signatureName"] = strings.TrimSpace(signatureName)
			}
			if strings.TrimSpace(requestID) != "" {
				body["requestId"] = strings.TrimSpace(requestID)
			}
			if strings.TrimSpace(channelID) != "" {
				body["channelId"] = strings.TrimSpace(channelID)
			}
			plan := fmt.Sprintf("发送短信：分组 %s 模板 %s 号码 %s", strings.TrimSpace(groupID), strings.TrimSpace(templateID), maskPhoneForPlan(to))
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/sms/send", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				message, err := unwrapObject(value, "message", "发送短信")
				if err != nil {
					return err
				}
				dup := tokenAPIField(objectOf(value), "duplicate")
				return writeDetailTable(a.Out, [][2]string{
					{"ID", tokenAPIField(message, "id")},
					{"STATUS", tokenAPIField(message, "status")},
					{"TO", tokenAPIField(message, "toMasked")},
					{"PROVIDERMESSAGEID", tokenAPIField(message, "providerMessageId")},
					{"DUPLICATE", dup},
				})
			})
		},
	}
	command.Flags().StringVar(&groupID, "group-id", "", "短信分组 id（必填）")
	command.Flags().StringVar(&templateID, "template-id", "", "已审核模板 id（必填）")
	command.Flags().StringVar(&to, "to", "", "接收号码（必填）")
	command.Flags().StringVar(&signatureID, "signature-id", "", "已审核签名 id")
	command.Flags().StringVar(&signatureName, "signature-name", "", "已审核签名名称")
	command.Flags().StringArrayVar(&params, "param", nil, "模板变量（可重复：--param code=123456）")
	command.Flags().StringVar(&paramsJSON, "params-json", "", "模板变量 JSON 对象（与 --param 合并）")
	command.Flags().StringVar(&requestID, "request-id", "", "幂等请求 id")
	command.Flags().StringVar(&channelID, "channel-id", "", "指定通道 id")
	addYesFlag(command, &yes)
	return command
}

func maskPhoneForPlan(to string) string {
	trimmed := strings.TrimSpace(to)
	if len(trimmed) <= 4 {
		return trimmed
	}
	return trimmed[:2] + "•••" + trimmed[len(trimmed)-2:]
}

func newSMSMessagesCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "messages", Short: "短信发送记录"}
	command.AddCommand(
		newSMSMessagesListCommand(a),
		newSMSMessagesGetCommand(a),
		newSMSMessagesSyncCommand(a),
	)
	return command
}

func newSMSMessagesListCommand(a *App) *cobra.Command {
	var groupID, status, requestID string
	var page, pageSize int
	command := &cobra.Command{
		Use:   "list",
		Short: "列出短信发送记录（GET /api/sms/messages；号码只回掩码）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			if strings.TrimSpace(groupID) != "" {
				query.Set("groupId", strings.TrimSpace(groupID))
			}
			if strings.TrimSpace(status) != "" {
				query.Set("status", strings.TrimSpace(status))
			}
			if strings.TrimSpace(requestID) != "" {
				query.Set("requestId", strings.TrimSpace(requestID))
			}
			query.Set("page", fmt.Sprint(page))
			query.Set("pageSize", fmt.Sprint(pageSize))
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/sms/messages?"+query.Encode(), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					msg := objectOf(raw)
					rows = append(rows, []string{
						tokenAPIField(msg, "id"), tokenAPIField(msg, "status"),
						tokenAPIField(msg, "toMasked"), tokenAPIField(msg, "provider"),
						tokenAPIField(msg, "errorCode"), tokenAPIField(msg, "createdAt"),
					})
				}
				return output.Table(a.Out, []string{"ID", "STATUS", "TO", "PROVIDER", "ERROR", "CREATED"}, rows)
			})
		},
	}
	command.Flags().StringVar(&groupID, "group-id", "", "分组 id 过滤")
	command.Flags().StringVar(&status, "status", "", "状态过滤：sent|delivered|failed|delivery_failed")
	command.Flags().StringVar(&requestID, "request-id", "", "requestId 过滤")
	command.Flags().IntVar(&page, "page", 1, "页码")
	command.Flags().IntVar(&pageSize, "page-size", 20, "每页数量（≤100）")
	return command
}

func newSMSMessagesGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "读取短信记录详情（GET /api/sms/messages/{id}；含尝试记录）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, smsPath("messages", args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				msg, err := unwrapObject(value, "message", "读取短信记录")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(msg,
					"id", "groupId", "channelId", "signatureId", "templateId", "provider",
					"providerMessageId", "toMasked", "bodyMasked", "status",
					"errorCode", "errorMessage", "requestId", "sentAt", "deliveredAt", "attempts"))
			})
		},
	}
}

func newSMSMessagesSyncCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "sync <id>",
		Short: "向上游同步送达状态（POST /api/sms/messages/{id}/sync）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, smsPath("messages", args[0], "sync"), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				body := objectOf(value)
				msg := objectOf(body["message"])
				return writeDetailTable(a.Out, [][2]string{
					{"ID", tokenAPIField(msg, "id")},
					{"STATUS", tokenAPIField(msg, "status")},
					{"SYNCED", tokenAPIField(body, "synced")},
					{"CHANGED", tokenAPIField(body, "changed")},
				})
			})
		},
	}
}

func newSMSUsageCommand(a *App) *cobra.Command {
	var groupID, from, to string
	command := &cobra.Command{
		Use:   "usage",
		Short: "短信用量汇总（GET /api/sms/usage；只含条数与分段，不含价格）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			if strings.TrimSpace(groupID) != "" {
				query.Set("groupId", strings.TrimSpace(groupID))
			}
			if strings.TrimSpace(from) != "" {
				query.Set("from", strings.TrimSpace(from))
			}
			if strings.TrimSpace(to) != "" {
				query.Set("to", strings.TrimSpace(to))
			}
			path := "/api/sms/usage"
			if encoded := query.Encode(); encoded != "" {
				path += "?" + encoded
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				body := objectOf(value)
				summary := objectOf(body["summary"])
				if err := writeDetailTable(a.Out, tokenAPIRows(summary,
					"total", "sent", "delivered", "failed", "deliveryFailed", "segments")); err != nil {
					return err
				}
				items, _ := body["items"].([]any)
				if len(items) == 0 {
					return nil
				}
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					item := objectOf(raw)
					rows = append(rows, []string{
						tokenAPIField(item, "provider"), tokenAPIField(item, "groupId"),
						tokenAPIField(item, "outcome"), tokenAPIField(item, "count"),
						tokenAPIField(item, "segments"),
					})
				}
				return output.Table(a.Out, []string{"PROVIDER", "GROUP", "OUTCOME", "COUNT", "SEGMENTS"}, rows)
			})
		},
	}
	command.Flags().StringVar(&groupID, "group-id", "", "分组 id 过滤")
	command.Flags().StringVar(&from, "from", "", "开始时间（RFC3339）")
	command.Flags().StringVar(&to, "to", "", "结束时间（RFC3339，不含）")
	return command
}
