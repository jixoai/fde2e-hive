package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Hive Magpie 服务管理（管理员）：实例、分组、用户专属 Key 绑定与余额分发。
// Web Key 只写不读：CLI 不回显明文（服务端只回掩码）。

func newMagpieCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "magpie",
		Short: "Hive Magpie 服务管理（实例 / 分组 / 用户 Key 绑定 / 余额分发，管理员）",
	}
	command.AddCommand(
		newMagpieServicesCommand(a),
		newMagpieGroupsCommand(a),
		newMagpieBindingsCommand(a),
		newMagpieAccountsCommand(a),
		newMagpieBalancesCommand(a),
	)
	return command
}

func magpieServiceRows(svc map[string]any) [][2]string {
	return [][2]string{
		{"ID", tokenAPIField(svc, "id")},
		{"SLUG", tokenAPIField(svc, "slug")},
		{"NAME", tokenAPIField(svc, "name")},
		{"BASEURL", tokenAPIField(svc, "baseUrl")},
		{"ENABLED", tokenAPIField(svc, "enabled")},
		{"DEFAULT", tokenAPIField(svc, "isDefault")},
		{"WEBKEYCONFIGURED", tokenAPIField(svc, "webKeyConfigured")},
		{"WEBKEYMASK", tokenAPIField(svc, "webKeyMask")},
		{"USERKEYCOUNT", tokenAPIField(svc, "userKeyCount")},
	}
}

func newMagpieServicesCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "services", Short: "Magpie 实例管理"}
	command.AddCommand(
		newMagpieServicesListCommand(a),
		newMagpieServicesCreateCommand(a),
		newMagpieServicesUpdateCommand(a),
		newMagpieServicesDeleteCommand(a),
		newMagpieServicesTestCommand(a),
	)
	return command
}

func newMagpieServicesListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出 Magpie 服务（GET /api/apps/magpie/services）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/apps/magpie/services", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					item := objectOf(raw)
					rows = append(rows, []string{
						tokenAPIField(item, "id"),
						tokenAPIField(item, "slug"),
						tokenAPIField(item, "name"),
						tokenAPIField(item, "baseUrl"),
						tokenAPIField(item, "enabled"),
						tokenAPIField(item, "isDefault"),
						tokenAPIField(item, "userKeyCount"),
					})
				}
				return output.Table(a.Out, []string{"ID", "SLUG", "NAME", "BASEURL", "ENABLED", "DEFAULT", "KEYS"}, rows)
			})
		},
	}
}

func newMagpieServicesCreateCommand(a *App) *cobra.Command {
	var (
		slug, name, baseURL, webKey, webKeyFile string
		enabled, isDefault                      bool
		yes                                     bool
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "新增 Magpie 服务（POST /api/apps/magpie/services）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			if strings.TrimSpace(slug) == "" || strings.TrimSpace(name) == "" || strings.TrimSpace(baseURL) == "" {
				return newUsageError("--slug、--name、--base-url 必填")
			}
			key, err := readSecretFlag(webKey, webKeyFile, "--web-key", "--web-key-file")
			if err != nil {
				return err
			}
			if key == "" {
				return newUsageError("--web-key 或 --web-key-file 必填（Magpie Web Key）")
			}
			plan := fmt.Sprintf("新增 Magpie 服务 %s（%s）\n地址：%s\nWeb Key：只写入不回显", strings.TrimSpace(slug), strings.TrimSpace(name), strings.TrimSpace(baseURL))
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			body := map[string]any{
				"slug":    strings.TrimSpace(slug),
				"name":    strings.TrimSpace(name),
				"baseUrl": strings.TrimSpace(baseURL),
				"webKey":  key,
			}
			if flags.Changed("enabled") {
				body["enabled"] = enabled
			}
			if flags.Changed("default") {
				body["isDefault"] = isDefault
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/apps/magpie/services", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, magpieServiceRows(tokenAPIInner(value, "service")))
			})
		},
	}
	flags := command.Flags()
	flags.StringVar(&slug, "slug", "", "服务唯一标识（小写字母/数字/_/-）")
	flags.StringVar(&name, "name", "", "服务名称")
	flags.StringVar(&baseURL, "base-url", "", "Magpie Web/网关地址")
	flags.StringVar(&webKey, "web-key", "", "Magpie Web Key（不落盘不回显）")
	flags.StringVar(&webKeyFile, "web-key-file", "", "从文件读取 Magpie Web Key")
	flags.BoolVar(&enabled, "enabled", true, "是否启用")
	flags.BoolVar(&isDefault, "default", false, "是否设为默认服务")
	addYesFlag(command, &yes)
	return command
}

func readFileTrimmed(path string) (string, error) {
	raw, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func readSecretFlag(value, fileFlag, valueName, fileName string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if strings.TrimSpace(fileFlag) != "" {
		if trimmed != "" {
			return "", newUsageError(valueName + " 与 " + fileName + " 只能二选一")
		}
		raw, err := readFileTrimmed(fileFlag)
		if err != nil {
			return "", newUsageError("读取 " + fileName + " 失败：" + err.Error())
		}
		if raw == "" {
			return "", newUsageError(fileName + " 内容为空")
		}
		return raw, nil
	}
	return trimmed, nil
}

func newMagpieServicesUpdateCommand(a *App) *cobra.Command {
	var (
		name, baseURL, webKey, webKeyFile string
		clearWebKey, enabled, isDefault   bool
		yes                               bool
	)
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "修改 Magpie 服务（PUT /api/apps/magpie/services/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("服务 id 不能为空")
			}
			flags := cmd.Flags()
			key, err := readSecretFlag(webKey, webKeyFile, "--web-key", "--web-key-file")
			if err != nil {
				return err
			}
			if !flags.Changed("name") && !flags.Changed("base-url") && key == "" &&
				!clearWebKey && !flags.Changed("enabled") && !flags.Changed("default") {
				return newUsageError("至少提供一个要修改的字段")
			}
			if key != "" && clearWebKey {
				return newUsageError("--web-key 与 --clear-web-key 不能同时提供")
			}
			plan := "修改 Magpie 服务 " + id
			if key != "" {
				plan += "（替换 Web Key，不回显）"
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			body := map[string]any{}
			if flags.Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if flags.Changed("base-url") {
				body["baseUrl"] = strings.TrimSpace(baseURL)
			}
			if key != "" {
				body["webKey"] = key
			}
			if clearWebKey {
				body["clearWebKey"] = true
			}
			if flags.Changed("enabled") {
				body["enabled"] = enabled
			}
			if flags.Changed("default") {
				body["isDefault"] = isDefault
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, "/api/apps/magpie/services/"+url.PathEscape(id), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, magpieServiceRows(tokenAPIInner(value, "service")))
			})
		},
	}
	flags := command.Flags()
	flags.StringVar(&name, "name", "", "新名称")
	flags.StringVar(&baseURL, "base-url", "", "新地址（已有绑定用户 Key 时不可修改）")
	flags.StringVar(&webKey, "web-key", "", "新 Web Key（不回显）")
	flags.StringVar(&webKeyFile, "web-key-file", "", "从文件读取新 Web Key")
	flags.BoolVar(&clearWebKey, "clear-web-key", false, "清除 Web Key（仅禁用时允许）")
	flags.BoolVar(&enabled, "enabled", true, "是否启用")
	flags.BoolVar(&isDefault, "default", false, "是否设为默认")
	addYesFlag(command, &yes)
	return command
}

func newMagpieServicesDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除 Magpie 服务（DELETE /api/apps/magpie/services/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("服务 id 不能为空")
			}
			if err := a.confirmDestructive("删除 Magpie 服务 "+id+"（仅无绑定 Key 时允许）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, "/api/apps/magpie/services/"+url.PathEscape(id), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "Magpie 服务 %s 已删除。\n", id)
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newMagpieServicesTestCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "test <id>",
		Short: "测试 Magpie 服务连通性（POST /api/apps/magpie/services/{id}/test）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("服务 id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/apps/magpie/services/"+url.PathEscape(id)+"/test", map[string]any{})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				object := objectOf(value)
				a.info("连接成功：%s 个网关 Key（%s ms）", tokenAPIField(object, "keyCount"), tokenAPIField(object, "latencyMs"))
				return writeDetailTable(a.Out, [][2]string{
					{"BASEURL", tokenAPIField(object, "baseUrl")},
					{"KEYCOUNT", tokenAPIField(object, "keyCount")},
					{"LATENCYMS", tokenAPIField(object, "latencyMs")},
				})
			})
		},
	}
}

// ---------------------------------------------------------------------------
// groups
// ---------------------------------------------------------------------------

func newMagpieGroupsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "groups", Short: "Magpie 用户分组管理"}
	command.AddCommand(
		newMagpieGroupsListCommand(a),
		newMagpieGroupsUpdateCommand(a),
	)
	return command
}

func newMagpieGroupsListCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "列出 Magpie 分组（GET /api/apps/magpie/groups）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/apps/magpie/groups", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					item := objectOf(raw)
					rows = append(rows, []string{
						tokenAPIField(item, "key"),
						tokenAPIField(item, "name"),
						tokenAPIField(item, "defaultBalanceCents"),
						tokenAPIField(item, "concurrency"),
						tokenAPIField(item, "memberCount"),
					})
				}
				return output.Table(a.Out, []string{"KEY", "NAME", "DEFAULT-BALANCE-CENTS", "CONCURRENCY", "MEMBERS"}, rows)
			})
		},
	}
}

func newMagpieGroupsUpdateCommand(a *App) *cobra.Command {
	var (
		name                string
		defaultBalanceCents int
		concurrency         int
		yes                 bool
	)
	command := &cobra.Command{
		Use:   "update <key>",
		Short: "修改 Magpie 分组（PUT /api/apps/magpie/groups/{key}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := strings.TrimSpace(args[0])
			if key == "" {
				return newUsageError("分组 key 不能为空")
			}
			flags := cmd.Flags()
			if !flags.Changed("name") && !flags.Changed("default-balance-cents") && !flags.Changed("concurrency") {
				return newUsageError("至少提供一个要修改的字段")
			}
			plan := "修改 Magpie 分组 " + key
			if flags.Changed("concurrency") {
				plan += fmt.Sprintf("\n并发将批量下发到该组内所有用户 Key（concurrency=%d）", concurrency)
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			body := map[string]any{}
			if flags.Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if flags.Changed("default-balance-cents") {
				body["defaultBalanceCents"] = defaultBalanceCents
			}
			if flags.Changed("concurrency") {
				body["concurrency"] = concurrency
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, "/api/apps/magpie/groups/"+url.PathEscape(key), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				object := objectOf(value)
				group := objectOf(object["group"])
				if err := writeDetailTable(a.Out, [][2]string{
					{"KEY", tokenAPIField(group, "key")},
					{"NAME", tokenAPIField(group, "name")},
					{"DEFAULTBALANCECENTS", tokenAPIField(group, "defaultBalanceCents")},
					{"CONCURRENCY", tokenAPIField(group, "concurrency")},
					{"MEMBERCOUNT", tokenAPIField(group, "memberCount")},
				}); err != nil {
					return err
				}
				if apply, ok := object["apply"].(map[string]any); ok {
					a.info("并发批量下发：成功 %s / 共 %s", tokenAPIField(apply, "succeeded"), tokenAPIField(apply, "total"))
					if failed, ok := apply["failed"].([]any); ok && len(failed) > 0 {
						for _, raw := range failed {
							item := objectOf(raw)
							fmt.Fprintf(a.Err, "失败：%s（%s）%s\n", tokenAPIField(item, "username"), tokenAPIField(item, "accountId"), tokenAPIField(item, "error"))
						}
					}
				}
				return nil
			})
		},
	}
	flags := command.Flags()
	flags.StringVar(&name, "name", "", "新名称")
	flags.IntVar(&defaultBalanceCents, "default-balance-cents", 0, "新绑定用户的初始积分余额（分）")
	flags.IntVar(&concurrency, "concurrency", 0, "新并发（批量下发到组内所有用户 Key）")
	addYesFlag(command, &yes)
	return command
}

// ---------------------------------------------------------------------------
// bindings / accounts
// ---------------------------------------------------------------------------

func newMagpieBindingsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "bindings", Short: "用户 Magpie Key 绑定"}
	command.AddCommand(
		newMagpieBindingsListCommand(a),
		newMagpieBindingsUpdateCommand(a),
	)
	return command
}

func newMagpieBindingsListCommand(a *App) *cobra.Command {
	var query, groupKey string
	command := &cobra.Command{
		Use:   "list",
		Short: "列出用户 Magpie Key 绑定（GET /api/apps/magpie/bindings）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := "/api/apps/magpie/bindings"
			params := url.Values{}
			if strings.TrimSpace(query) != "" {
				params.Set("q", strings.TrimSpace(query))
			}
			if strings.TrimSpace(groupKey) != "" {
				params.Set("groupKey", strings.TrimSpace(groupKey))
			}
			if encoded := params.Encode(); encoded != "" {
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
					item := objectOf(raw)
					rows = append(rows, []string{
						tokenAPIField(item, "accountId"),
						tokenAPIField(item, "username"),
						tokenAPIField(item, "groupKey"),
						tokenAPIField(item, "balanceCents"),
						tokenAPIField(item, "concurrency"),
						tokenAPIField(item, "magpieKeyMasked"),
					})
				}
				return output.Table(a.Out, []string{"ACCOUNT-ID", "USERNAME", "GROUP", "BALANCE-CENTS", "CONCURRENCY", "KEY-MASK"}, rows)
			})
		},
	}
	command.Flags().StringVar(&query, "q", "", "搜索用户名、展示名或 Key 名称")
	command.Flags().StringVar(&groupKey, "group", "", "按分组过滤")
	return command
}

func newMagpieBindingsUpdateCommand(a *App) *cobra.Command {
	var (
		groupKey     string
		balanceCents int
		yes          bool
	)
	command := &cobra.Command{
		Use:   "update <accountId>",
		Short: "调整用户 Magpie Key（PUT /api/apps/magpie/bindings/{accountId}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			accountID := strings.TrimSpace(args[0])
			if accountID == "" {
				return newUsageError("accountId 不能为空")
			}
			flags := cmd.Flags()
			if !flags.Changed("group") && !flags.Changed("balance-cents") {
				return newUsageError("至少提供 --group 或 --balance-cents")
			}
			plan := "调整用户 Magpie Key " + accountID
			if flags.Changed("group") {
				plan += "\n分组： " + groupKey + "（同步并发；未指定余额时保留现有余额）"
			}
			if flags.Changed("balance-cents") {
				plan += fmt.Sprintf("\n积分余额：%d 分（直接改积分余额，内部会同步 Magpie 限额）", balanceCents)
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			body := map[string]any{}
			if flags.Changed("group") {
				body["groupKey"] = strings.TrimSpace(groupKey)
			}
			if flags.Changed("balance-cents") {
				body["balanceCents"] = balanceCents
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, "/api/apps/magpie/bindings/"+url.PathEscape(accountID), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				binding := tokenAPIInner(value, "binding")
				return writeDetailTable(a.Out, [][2]string{
					{"ACCOUNTID", tokenAPIField(binding, "accountId")},
					{"USERNAME", tokenAPIField(binding, "username")},
					{"GROUPKEY", tokenAPIField(binding, "groupKey")},
					{"GROUPNAME", tokenAPIField(binding, "groupName")},
					{"BALANCECENTS", tokenAPIField(binding, "balanceCents")},
					{"CONCURRENCY", tokenAPIField(binding, "concurrency")},
					{"KEYMASK", tokenAPIField(binding, "magpieKeyMasked")},
				})
			})
		},
	}
	flags := command.Flags()
	flags.StringVar(&groupKey, "group", "", "新分组 key")
	flags.IntVar(&balanceCents, "balance-cents", 0, "新积分余额（分）")
	addYesFlag(command, &yes)
	return command
}

func newMagpieAccountsCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "accounts", Short: "账号（附 Magpie 绑定状态）"}
	command.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "列出账号及 Magpie 绑定状态（GET /api/apps/magpie/accounts）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/apps/magpie/accounts", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				items := tokenAPIListItems(value)
				rows := make([][]string, 0, len(items))
				for _, raw := range items {
					item := objectOf(raw)
					rows = append(rows, []string{
						tokenAPIField(item, "id"),
						tokenAPIField(item, "username"),
						tokenAPIField(item, "bound"),
						tokenAPIField(item, "groupKey"),
						tokenAPIField(item, "balanceCents"),
					})
				}
				return output.Table(a.Out, []string{"ID", "USERNAME", "BOUND", "GROUP", "BALANCE-CENTS"}, rows)
			})
		},
	})
	return command
}

func newMagpieBalancesCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "balances", Short: "Magpie 积分余额分发（直接改积分余额）"}
	command.AddCommand(newMagpieBalancesGrantCommand(a))
	return command
}

func newMagpieBalancesGrantCommand(a *App) *cobra.Command {
	var (
		groupKey    string
		accountIDs  []string
		amountCents int
		mode        string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "grant",
		Short: "批量分发余额（POST /api/apps/magpie/balances/grant）",
		Long: `按分组或账号列表调整积分余额（充值/调整都直接改余额；Magpie limit 仅内部派生为 余额+已用）。

--mode set 把积分余额设为指定余额；--mode add（默认）在现有余额上累加。
目标二选一：--group <key> 或 --account <id>（可重复/逗号分隔）。
逐用户执行，成功的落库，失败的在 stderr 逐条列出。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			groupKey = strings.TrimSpace(groupKey)
			cleanedAccounts := make([]string, 0, len(accountIDs))
			for _, raw := range accountIDs {
				for _, part := range strings.Split(raw, ",") {
					item := strings.TrimSpace(part)
					if item != "" {
						cleanedAccounts = append(cleanedAccounts, item)
					}
				}
			}
			if (groupKey == "") == (len(cleanedAccounts) == 0) {
				return newUsageError("--group 与 --account 必须且只能提供一个")
			}
			mode = strings.ToLower(strings.TrimSpace(mode))
			if mode == "" {
				mode = "add"
			}
			if mode != "add" && mode != "set" {
				return newUsageError("--mode 只能是 add 或 set")
			}
			if amountCents < 0 {
				return newUsageError("--amount-cents 不能为负")
			}
			targetLabel := "分组 " + groupKey
			if groupKey == "" {
				targetLabel = fmt.Sprintf("%d 个账号", len(cleanedAccounts))
			}
			plan := fmt.Sprintf("向%s分发 Magpie 余额：%s %d 分（mode=%s）", targetLabel, mode, amountCents, mode)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			body := map[string]any{"amountCents": amountCents, "mode": mode}
			if groupKey != "" {
				body["groupKey"] = groupKey
			} else {
				body["accountIds"] = cleanedAccounts
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/apps/magpie/balances/grant", body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				object := objectOf(value)
				a.info("余额分发：成功 %s / 共 %s", tokenAPIField(object, "succeeded"), tokenAPIField(object, "total"))
				if failed, ok := object["failed"].([]any); ok && len(failed) > 0 {
					for _, raw := range failed {
						item := objectOf(raw)
						fmt.Fprintf(a.Err, "失败：%s（%s）：%s\n", tokenAPIField(item, "username"), tokenAPIField(item, "accountId"), tokenAPIField(item, "error"))
					}
				}
				return writeDetailTable(a.Out, [][2]string{
					{"MODE", tokenAPIField(object, "mode")},
					{"AMOUNTCENTS", tokenAPIField(object, "amountCents")},
					{"TOTAL", tokenAPIField(object, "total")},
					{"SUCCEEDED", tokenAPIField(object, "succeeded")},
				})
			})
		},
	}
	flags := command.Flags()
	flags.StringVar(&groupKey, "group", "", "目标分组 key")
	flags.StringSliceVar(&accountIDs, "account", nil, "目标账号 id（可重复或逗号分隔）")
	flags.IntVar(&amountCents, "amount-cents", 0, "分发积分（分）")
	flags.StringVar(&mode, "mode", "add", "add＝累加（默认）；set＝设为指定余额")
	addYesFlag(command, &yes)
	return command
}
