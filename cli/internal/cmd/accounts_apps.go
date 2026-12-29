package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// `hive accounts apps …`: app catalog and publish state (PRD app-catalog).
// Wire contract (provided by the server slice):
//
//	GET    /api/admin/apps
//	GET    /api/admin/apps/{key}
//	PATCH  /api/admin/apps/{key}                     set-status（body {state}）
//	POST   /api/admin/apps/{key}/beta-subjects
//	DELETE /api/admin/apps/{key}/beta-subjects/{subjectType}/{subjectId}

const adminAppsPath = "/api/admin/apps"

var appPublishStates = []string{"internal_only", "beta", "public_on", "public_off"}

func newAccountsAppsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "apps",
		Short: "应用目录与发布状态",
		Long: `应用目录与发布状态（管理员）。

  list                       GET    /api/admin/apps（服务端无筛选参数，CLI 本地过滤）
  show <key>                 GET    /api/admin/apps/{key}
  set-status <key>           PATCH  /api/admin/apps/{key}
  beta-add <key>             POST   /api/admin/apps/{key}/beta-subjects
  beta-remove <key>          DELETE /api/admin/apps/{key}/beta-subjects/{subjectType}/{subjectId}`,
		Args: cobra.ArbitraryArgs,
	}
	command.AddCommand(
		newAppsListCommand(a),
		newAppsShowCommand(a),
		newAppsSetStatusCommand(a),
		newAppsBetaAddCommand(a),
		newAppsBetaRemoveCommand(a),
	)
	command.RunE = groupRunE(command, nil)
	return command
}

func appPath(key, suffix string) string {
	return adminAppsPath + "/" + url.PathEscape(key) + suffix
}

func appStateLabel(app map[string]any) string {
	return firstNonEmpty(output.Field(app, "stateLabel"), output.Field(app, "state"))
}

func newAppsListCommand(a *App) *cobra.Command {
	var (
		category string
		state    string
		realm    string
		search   string
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "列出应用目录（GET /api/admin/apps）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			stateValue, err := validateEnum("state", state, true, appPublishStates...)
			if err != nil {
				return err
			}
			realmValue, err := validateEnum("realm", realm, true, "internal", "external")
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			// Server contract: GET /api/admin/apps takes no query parameters and
			// returns the full catalog ({items: [adminAppDTO]}). Filters are
			// applied locally so every flag still narrows the same response.
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: adminAppsPath})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "应用目录")
			if err != nil {
				return err
			}
			categoryFilter := strings.TrimSpace(category)
			searchFilter := strings.ToLower(strings.TrimSpace(search))
			filtered := make([]any, 0, len(envelope.Items))
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				app := objectOf(item)
				if stateValue != "" && stringValue(app, "state") != stateValue {
					continue
				}
				if categoryFilter != "" && stringValue(app, "category") != categoryFilter {
					continue
				}
				if realmValue != "" && !stringInSlice(stringSliceField(app, "visibleRealms"), realmValue) {
					continue
				}
				if searchFilter != "" {
					key := strings.ToLower(stringValue(app, "key"))
					name := strings.ToLower(stringValue(app, "name"))
					if !strings.Contains(key, searchFilter) && !strings.Contains(name, searchFilter) {
						continue
					}
				}
				filtered = append(filtered, item)
				rows = append(rows, []string{
					output.Field(app, "key"),
					output.Field(app, "name"),
					output.Field(app, "category"),
					appStateLabel(app),
					output.Field(app, "defaultTemplateId"),
					fmt.Sprint(len(stringSliceField(app, "allowedCapabilities"))),
				})
			}
			return a.writeList(auth.Resolved, filtered,
				[]string{"KEY", "NAME", "CATEGORY", "STATE", "DEFAULT-TEMPLATE", "CAPABILITIES"}, rows)
		},
	}
	command.Flags().StringVar(&category, "category", "", "按分类筛选（产品应用/集成服务/业务模块/接入应用）")
	command.Flags().StringVar(&state, "state", "", "按发布状态筛选：internal_only|beta|public_on|public_off")
	command.Flags().StringVar(&realm, "realm", "", "按可见 realm 筛选：internal|external")
	command.Flags().StringVar(&search, "search", "", "按名称/key 搜索")
	return command
}

func newAppsShowCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "show <key>",
		Short: "查看应用（GET /api/admin/apps/{key}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := strings.TrimSpace(args[0])
			if key == "" {
				return newUsageError("应用 key 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, appPath(key, ""), nil)
			if err != nil {
				return err
			}
			app := unwrapApp(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, appDetailRows(app))
			})
		},
	}
}

func unwrapApp(value any) map[string]any {
	object := objectOf(value)
	if inner, ok := object["app"].(map[string]any); ok && len(inner) > 0 {
		return inner
	}
	return object
}

func appDetailRows(app map[string]any) [][2]string {
	return [][2]string{
		{"KEY", output.Field(app, "key")},
		{"NAME", output.Field(app, "name")},
		{"DESCRIPTION", output.Field(app, "description")},
		{"CATEGORY", output.Field(app, "category")},
		{"STATE", appStateLabel(app)},
		{"ENTRY-ROUTE", output.Field(app, "entryRoute")},
		{"VISIBLE-REALMS", strings.Join(stringSliceField(app, "visibleRealms"), ", ")},
		{"DEFAULT-TEMPLATE", output.Field(app, "defaultTemplateId")},
		{"ALLOWED-CAPABILITIES", strings.Join(stringSliceField(app, "allowedCapabilities"), ", ")},
		{"BETA-SUBJECT-COUNT", output.Field(app, "betaSubjectCount")},
		{"AUTHORIZATION-COUNT", output.Field(app, "authorizationCount")},
		{"UPDATED-AT", output.Field(app, "updatedAt")},
	}
}

func stringInSlice(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func newAppsSetStatusCommand(a *App) *cobra.Command {
	var (
		state string
		yes   bool
	)
	command := &cobra.Command{
		Use:   "set-status <key>",
		Short: "切换应用发布状态（PATCH /api/admin/apps/{key}）",
		Long: `切换应用发布状态（管理员）。

状态：internal_only（仅内部）| beta（尝鲜名单）| public_on（公开）|
public_off（停止服务，对 external 立即生效并按各应用契约吊销既有凭证；
internal 仍可管理/迭代使用，数据与状态保留）。未加 --yes 只打印计划。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := strings.TrimSpace(args[0])
			if key == "" {
				return newUsageError("应用 key 不能为空")
			}
			stateValue, err := validateEnum("state", state, false, appPublishStates...)
			if err != nil {
				return err
			}
			plan := fmt.Sprintf("切换应用 %s 的发布状态为 %s", key, stateValue)
			if stateValue == "public_off" {
				plan += "\n停止服务对全部 external 账号立即生效并写审计；内部仍可管理与迭代使用。"
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, appPath(key, ""), map[string]any{"state": stateValue})
			if err != nil {
				return err
			}
			if app := unwrapApp(value); len(app) > 1 {
				return a.renderValue(auth.Resolved, value, "table", func() error {
					return writeDetailTable(a.Out, appDetailRows(app))
				})
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "应用 %s 发布状态已切换为 %s。\n", key, stateValue)
				return nil
			})
		},
	}
	command.Flags().StringVar(&state, "state", "", "目标状态：internal_only|beta|public_on|public_off（必填）")
	addYesFlag(command, &yes)
	return command
}

func newAppsBetaAddCommand(a *App) *cobra.Command {
	var (
		account string
		orgID   string
		yes     bool
	)
	command := &cobra.Command{
		Use:   "beta-add <key>",
		Short: "把主体或组织加入尝鲜名单（POST /api/admin/apps/{key}/beta-subjects）",
		Long: `把主体（--account <id>）或组织（--org <id>）加入应用尝鲜名单。

名单内的 external 主体或其所属 active 组织在 beta 状态下可用该应用；
名单外 403。未加 --yes 只打印计划。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := strings.TrimSpace(args[0])
			if key == "" {
				return newUsageError("应用 key 不能为空")
			}
			accountID := strings.TrimSpace(account)
			orgIDValue := strings.TrimSpace(orgID)
			if accountID == "" && orgIDValue == "" {
				return newUsageError("需要 --account <accountId> 或 --org <orgId>")
			}
			if accountID != "" && orgIDValue != "" {
				return newUsageError("--account 与 --org 不能同时使用")
			}
			subjectType, subjectID := "account", accountID
			if orgIDValue != "" {
				subjectType, subjectID = "org", orgIDValue
			}
			if err := a.confirmDestructive(fmt.Sprintf("把 %s %s 加入应用 %s 尝鲜名单", subjectType, subjectID, key), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			body := map[string]any{"subjectType": subjectType, "subjectId": subjectID}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, appPath(key, "/beta-subjects"), body)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "已把 %s %s 加入应用 %s 尝鲜名单。\n", subjectType, subjectID, key)
				return nil
			})
		},
	}
	command.Flags().StringVar(&account, "account", "", "账号 id（主体）")
	command.Flags().StringVar(&orgID, "org", "", "组织 id")
	addYesFlag(command, &yes)
	return command
}

func newAppsBetaRemoveCommand(a *App) *cobra.Command {
	var (
		account string
		orgID   string
		yes     bool
	)
	command := &cobra.Command{
		Use:   "beta-remove <key>",
		Short: "把主体或组织移出尝鲜名单（DELETE /api/admin/apps/{key}/beta-subjects/{subjectType}/{subjectId}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := strings.TrimSpace(args[0])
			if key == "" {
				return newUsageError("应用 key 不能为空")
			}
			accountID := strings.TrimSpace(account)
			orgIDValue := strings.TrimSpace(orgID)
			if accountID == "" && orgIDValue == "" {
				return newUsageError("需要 --account <accountId> 或 --org <orgId>")
			}
			if accountID != "" && orgIDValue != "" {
				return newUsageError("--account 与 --org 不能同时使用")
			}
			subjectType, subjectID := "account", accountID
			if orgIDValue != "" {
				subjectType, subjectID = "org", orgIDValue
			}
			if err := a.confirmDestructive(fmt.Sprintf("把 %s %s 移出应用 %s 尝鲜名单", subjectType, subjectID, key), yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			path := appPath(key, "/beta-subjects/"+url.PathEscape(subjectType)+"/"+url.PathEscape(subjectID))
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, path, nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "已把 %s %s 移出应用 %s 尝鲜名单。\n", subjectType, subjectID, key)
				return nil
			})
		},
	}
	command.Flags().StringVar(&account, "account", "", "账号 id（主体）")
	command.Flags().StringVar(&orgID, "org", "", "组织 id")
	addYesFlag(command, &yes)
	return command
}
