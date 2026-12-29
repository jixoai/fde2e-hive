package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Hive 阿里云 RAM 管理（管理员）：集中保存 RAM AccessKey（只写不读，列表只回掩码），
// 供短信通道绑定。命令路径对应 /api/aliyun-ram/accounts*。

func newAliyunRAMCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "aliyun-ram",
		Short: "阿里云 RAM 账户管理（AccessKey 只写不读，供短信通道绑定，管理员）",
	}
	command.AddCommand(newAliyunRAMAccountsCommand(a))
	return command
}

func aliyunRAMAccountsPath(parts ...string) string {
	escaped := make([]string, 0, len(parts)+1)
	for _, part := range parts {
		escaped = append(escaped, url.PathEscape(part))
	}
	return "/api/aliyun-ram/accounts/" + strings.Join(escaped, "/")
}

func aliyunRAMAccountHeader() []string {
	return []string{"ID", "NAME", "REGION", "STATUS", "ACCESSKEY", "CHANNELS", "CONFIGURED", "LASTCHECK"}
}

func aliyunRAMLastCheck(item map[string]any) string {
	at := tokenAPIField(item, "lastCheckedAt")
	if at == "" {
		return ""
	}
	switch tokenAPIField(item, "lastCheckOk") {
	case "true":
		return at + " ok"
	case "false":
		return at + " fail"
	default:
		return at
	}
}

func aliyunRAMAccountRows(item map[string]any) []string {
	return []string{
		tokenAPIField(item, "id"),
		tokenAPIField(item, "name"),
		tokenAPIField(item, "region"),
		tokenAPIField(item, "status"),
		tokenAPIField(item, "accessKeyIdMask"),
		tokenAPIField(item, "channelCount"),
		tokenAPIField(item, "secretsConfigured"),
		aliyunRAMLastCheck(item),
	}
}

func newAliyunRAMAccountsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "accounts", Short: "阿里云 RAM 账户管理"}
	command.AddCommand(
		newAliyunRAMAccountsListCommand(a),
		newAliyunRAMAccountsGetCommand(a),
		newAliyunRAMAccountsCreateCommand(a),
		newAliyunRAMAccountsUpdateCommand(a),
		newAliyunRAMAccountsDeleteCommand(a),
		newAliyunRAMAccountsTestCommand(a),
	)
	return command
}

func newAliyunRAMAccountsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出阿里云 RAM 账户（GET /api/aliyun-ram/accounts）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/aliyun-ram/accounts", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					rows = append(rows, aliyunRAMAccountRows(objectOf(raw)))
				}
				return output.Table(a.Out, aliyunRAMAccountHeader(), rows)
			})
		},
	}
}

func newAliyunRAMAccountsGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "读取阿里云 RAM 账户详情（GET /api/aliyun-ram/accounts/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, aliyunRAMAccountsPath(args[0]), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				account, err := unwrapObject(value, "account", "读取阿里云 RAM 账户")
				if err != nil {
					return err
				}
				return writeDetailTable(a.Out, tokenAPIRows(account,
					"id", "name", "description", "accessKeyIdMask", "secretsConfigured",
					"region", "endpoint", "status", "channelCount",
					"lastCheckedAt", "lastCheckOk", "createdAt", "updatedAt"))
			})
		},
	}
}

func newAliyunRAMAccountsCreateCommand(a *App) *cobra.Command {
	var name, description, akID, akIDFile, akSecret, akSecretFile, region, endpoint, status string
	var yes bool
	command := &cobra.Command{
		Use:   "create",
		Short: "创建阿里云 RAM 账户（POST /api/aliyun-ram/accounts；密钥只写不回显）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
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
			if idVal == "" || secretVal == "" {
				return newUsageError("--access-key-id 与 --access-key-secret 必填（可用对应的 --*-file）")
			}
			status = orDefault(strings.TrimSpace(status), "active")
			if status != "active" && status != "disabled" {
				return newUsageError("--status 只能是 active 或 disabled")
			}
			body := map[string]any{
				"name":            strings.TrimSpace(name),
				"accessKeyId":     idVal,
				"accessKeySecret": secretVal,
				"status":          status,
			}
			if strings.TrimSpace(description) != "" {
				body["description"] = strings.TrimSpace(description)
			}
			if strings.TrimSpace(region) != "" {
				body["region"] = strings.TrimSpace(region)
			}
			if strings.TrimSpace(endpoint) != "" {
				body["endpoint"] = strings.TrimSpace(endpoint)
			}
			plan := fmt.Sprintf("创建阿里云 RAM 账户 %s（密钥不回显）", strings.TrimSpace(name))
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/aliyun-ram/accounts", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				account, err := unwrapObject(value, "account", "创建阿里云 RAM 账户")
				if err != nil {
					return err
				}
				return output.Table(a.Out, aliyunRAMAccountHeader(), [][]string{aliyunRAMAccountRows(account)})
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "账户名称（1–64，必填）")
	command.Flags().StringVar(&description, "description", "", "描述（≤500）")
	command.Flags().StringVar(&akID, "access-key-id", "", "AccessKeyId（只写，加密存储）")
	command.Flags().StringVar(&akIDFile, "access-key-id-file", "", "从文件读取 AccessKeyId")
	command.Flags().StringVar(&akSecret, "access-key-secret", "", "AccessKeySecret（只写，加密存储）")
	command.Flags().StringVar(&akSecretFile, "access-key-secret-file", "", "从文件读取 AccessKeySecret")
	command.Flags().StringVar(&region, "region", "", "区域（默认 cn-hangzhou）")
	command.Flags().StringVar(&endpoint, "endpoint", "", "自定义上游地址（默认 https://dysmsapi.aliyuncs.com/）")
	command.Flags().StringVar(&status, "status", "active", "状态：active|disabled（默认 active）")
	addYesFlag(command, &yes)
	return command
}

func newAliyunRAMAccountsUpdateCommand(a *App) *cobra.Command {
	var name, description, region, endpoint, status string
	var akID, akIDFile, akSecret, akSecretFile string
	var yes bool
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新阿里云 RAM 账户（PUT /api/aliyun-ram/accounts/{id}；密钥只写不回显）",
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
			if flags.Changed("status") {
				value := strings.TrimSpace(status)
				if value != "active" && value != "disabled" {
					return newUsageError("--status 只能是 active 或 disabled")
				}
			}
			body := map[string]any{}
			if flags.Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if flags.Changed("description") {
				body["description"] = strings.TrimSpace(description)
			}
			if flags.Changed("region") {
				body["region"] = strings.TrimSpace(region)
			}
			if flags.Changed("endpoint") {
				body["endpoint"] = strings.TrimSpace(endpoint)
			}
			if flags.Changed("status") {
				body["status"] = strings.TrimSpace(status)
			}
			if idVal != "" {
				body["accessKeyId"] = idVal
				body["accessKeySecret"] = secretVal
			}
			if len(body) == 0 {
				return newUsageError("至少提供一个要修改的字段（--name/--description/--region/--endpoint/--status/--access-key-id/--access-key-secret）")
			}
			plan := "更新阿里云 RAM 账户 " + args[0]
			if idVal != "" {
				plan += "（替换密钥，不回显）"
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, aliyunRAMAccountsPath(args[0]), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				account, err := unwrapObject(value, "account", "更新阿里云 RAM 账户")
				if err != nil {
					return err
				}
				return output.Table(a.Out, aliyunRAMAccountHeader(), [][]string{aliyunRAMAccountRows(account)})
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "新名称")
	command.Flags().StringVar(&description, "description", "", "新描述")
	command.Flags().StringVar(&region, "region", "", "新区域")
	command.Flags().StringVar(&endpoint, "endpoint", "", "新上游地址（空串保持原值）")
	command.Flags().StringVar(&status, "status", "", "新状态：active|disabled")
	command.Flags().StringVar(&akID, "access-key-id", "", "新 AccessKeyId（只写，与 --access-key-secret 成对）")
	command.Flags().StringVar(&akIDFile, "access-key-id-file", "", "从文件读取新 AccessKeyId")
	command.Flags().StringVar(&akSecret, "access-key-secret", "", "新 AccessKeySecret（只写，与 --access-key-id 成对）")
	command.Flags().StringVar(&akSecretFile, "access-key-secret-file", "", "从文件读取新 AccessKeySecret")
	addYesFlag(command, &yes)
	return command
}

func newAliyunRAMAccountsDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除阿里云 RAM 账户（DELETE /api/aliyun-ram/accounts/{id}；有通道绑定时拒绝）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			plan := "删除阿里云 RAM 账户 " + args[0] + "（不可恢复；仍被短信通道绑定时会被拒绝）"
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, aliyunRAMAccountsPath(args[0]), nil)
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

func newAliyunRAMAccountsTestCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "test <id>",
		Short: "测试阿里云 RAM 账户凭据连通性（POST /api/aliyun-ram/accounts/{id}/test）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, aliyunRAMAccountsPath(args[0], "test"), nil)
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
