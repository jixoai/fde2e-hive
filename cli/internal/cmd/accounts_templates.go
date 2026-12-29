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

// `hive accounts templates …`: permission templates (PRD permission-templates).
// Wire contract (provided by the server slice):
//
//	GET    /api/admin/permission-templates
//	POST   /api/admin/permission-templates
//	GET    /api/admin/permission-templates/{id}
//	PUT    /api/admin/permission-templates/{id}         完整 body（name/scope/slugs/description）
//	DELETE /api/admin/permission-templates/{id}
//	POST   /api/admin/permission-templates/{id}/apply         (dryRun/confirmed/previewHash)
//	POST   /api/admin/permission-templates/{id}/batch-apply   (accountIds/orgIds)
//
// apply targets one account or one org; batch-apply sends multiple accountIds in
// one request (per-subject independent transactions).

const permissionTemplatesPath = "/api/admin/permission-templates"

func newAccountsTemplatesCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "templates",
		Short: "权限模板（能力包）",
		Long: `权限模板管理（管理员）。

  list          GET    /api/admin/permission-templates（服务端无筛选参数，CLI 本地过滤）
  show <id>     GET    /api/admin/permission-templates/{id}
  create        POST   /api/admin/permission-templates
  update <id>   GET + PUT /api/admin/permission-templates/{id}（完整 body）
  delete <id>   DELETE /api/admin/permission-templates/{id}（种子或被引用返回 409）
  apply <id>    POST   /api/admin/permission-templates/{id}/apply
  batch-apply <id>  POST /api/admin/permission-templates/{id}/batch-apply（accountIds 数组）`,
		Args: cobra.ArbitraryArgs,
	}
	command.AddCommand(
		newTemplatesListCommand(a),
		newTemplatesShowCommand(a),
		newTemplatesCreateCommand(a),
		newTemplatesUpdateCommand(a),
		newTemplatesDeleteCommand(a),
		newTemplatesApplyCommand(a),
		newTemplatesBatchApplyCommand(a),
	)
	command.RunE = groupRunE(command, nil)
	return command
}

func templatePath(id string) string {
	return permissionTemplatesPath + "/" + url.PathEscape(id)
}

func templateApplyPath(id string) string {
	return templatePath(id) + "/apply"
}

func templateBatchApplyPath(id string) string {
	return templatePath(id) + "/batch-apply"
}

// unwrapTemplate accepts either a bare template object or {template: {...}}.
func unwrapTemplate(value any) map[string]any {
	object := objectOf(value)
	if inner, ok := object["template"].(map[string]any); ok && len(inner) > 0 {
		return inner
	}
	return object
}

func templateRows(template map[string]any) [][2]string {
	return [][2]string{
		{"ID", output.Field(template, "id")},
		{"NAME", output.Field(template, "name")},
		{"DESCRIPTION", output.Field(template, "description")},
		{"SCOPE", output.Field(template, "scope")},
		{"BUILTIN", output.Field(template, "builtin")},
		{"SLUGS", strings.Join(stringSliceField(template, "slugs"), ", ")},
		{"CREATED-AT", output.Field(template, "createdAt")},
		{"UPDATED-AT", output.Field(template, "updatedAt")},
	}
}

func newTemplatesListCommand(a *App) *cobra.Command {
	var (
		scope    string
		search   string
		page     int
		pageSize int
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "列出权限模板（GET /api/admin/permission-templates）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > maxListPageSize {
				return newUsageError(fmt.Sprintf("--page-size 必须在 1-%d 之间", maxListPageSize))
			}
			scopeValue, err := validateEnum("scope", scope, true, "internal", "external", "both")
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			// Server contract: GET /api/admin/permission-templates takes no query
			// parameters and returns the full list ({items}). Scope/search filters
			// are applied locally.
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: permissionTemplatesPath})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "权限模板列表")
			if err != nil {
				return err
			}
			searchFilter := strings.ToLower(strings.TrimSpace(search))
			filtered := make([]any, 0, len(envelope.Items))
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				template := objectOf(item)
				if scopeValue != "" && stringValue(template, "scope") != scopeValue {
					continue
				}
				if searchFilter != "" && !strings.Contains(strings.ToLower(stringValue(template, "name")), searchFilter) {
					continue
				}
				filtered = append(filtered, item)
				rows = append(rows, []string{
					output.Field(template, "id"),
					output.Field(template, "name"),
					output.Field(template, "scope"),
					builtinLabel(template),
					fmt.Sprint(len(stringSliceField(template, "slugs"))),
					output.Field(template, "updatedAt"),
				})
			}
			return a.writeList(auth.Resolved, filtered,
				[]string{"ID", "NAME", "SCOPE", "BUILTIN", "SLUGS", "UPDATED"}, rows)
		},
	}
	command.Flags().StringVar(&scope, "scope", "", "按范围筛选：internal|external|both")
	command.Flags().StringVar(&search, "search", "", "按名称搜索")
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	command.Flags().IntVar(&pageSize, "page-size", 20, fmt.Sprintf("每页条数（1-%d）", maxListPageSize))
	return command
}

func builtinLabel(template map[string]any) string {
	if templateBool(template, "builtin") {
		return "种子"
	}
	return "-"
}

func templateBool(object map[string]any, key string) bool {
	value, _ := object[key].(bool)
	return value
}

func newTemplatesShowCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "查看权限模板（GET /api/admin/permission-templates/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("模板 id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, templatePath(id), nil)
			if err != nil {
				return err
			}
			template := unwrapTemplate(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, templateRows(template))
			})
		},
	}
}

func newTemplatesCreateCommand(a *App) *cobra.Command {
	var (
		name        string
		description string
		scope       string
		slugs       []string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "创建权限模板（POST /api/admin/permission-templates）",
		Long: `创建权限模板（管理员）。

--scope internal|external|both 决定可授予范围；--slug 可重复（能力 slug）。
模板内 MUST NOT 包含操作者自身没有的能力（服务端校验）。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			nameValue := strings.TrimSpace(name)
			if nameValue == "" {
				return newUsageError("--name 不能为空")
			}
			scopeValue, err := validateEnum("scope", scope, false, "internal", "external", "both")
			if err != nil {
				return err
			}
			slugValues := trimValues(slugs)
			if len(slugValues) == 0 {
				return newUsageError("至少需要一个 --slug（能力 slug）")
			}
			body := map[string]any{
				"name":  nameValue,
				"scope": scopeValue,
				"slugs": slugValues,
			}
			if v := strings.TrimSpace(description); v != "" {
				body["description"] = v
			}
			if err := a.confirmDestructive("创建权限模板 "+nameValue+"（scope="+scopeValue+"）", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, permissionTemplatesPath, body)
			if err != nil {
				return err
			}
			template := unwrapTemplate(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, templateRows(template))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "模板名称（必填）")
	command.Flags().StringVar(&description, "description", "", "模板说明")
	command.Flags().StringVar(&scope, "scope", "", "可授予范围：internal|external|both（必填）")
	command.Flags().StringArrayVar(&slugs, "slug", nil, "能力 slug（可重复，至少一个）")
	addYesFlag(command, &yes)
	return command
}

func newTemplatesUpdateCommand(a *App) *cobra.Command {
	var (
		name        string
		description string
		scope       string
		slugs       []string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "更新权限模板（GET 现状后 PUT /api/admin/permission-templates/{id}）",
		Long: `更新权限模板名称/说明/范围/能力列表。

服务端 PUT 要求完整 body（name/scope/slugs，description 可选）：CLI 先 GET
现状，再用显式给出的 flag 覆盖对应字段后整包提交。
编辑模板不追溯已套用主体或组织的既有 grants（只有后续套用使用新内容）。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("模板 id 不能为空")
			}
			changed := cmd.Flags().Changed("name") || cmd.Flags().Changed("description") ||
				cmd.Flags().Changed("scope") || cmd.Flags().Changed("slug")
			if !changed {
				return newUsageError("没有需要更新的字段")
			}
			var scopeValue string
			if cmd.Flags().Changed("scope") {
				var err error
				scopeValue, err = validateEnum("scope", scope, false, "internal", "external", "both")
				if err != nil {
					return err
				}
			}
			if err := a.confirmDestructive("更新权限模板 "+id, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			currentValue, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, templatePath(id), nil)
			if err != nil {
				return err
			}
			current := unwrapTemplate(currentValue)
			body := map[string]any{
				"name":  stringValue(current, "name"),
				"scope": stringValue(current, "scope"),
				"slugs": stringSliceField(current, "slugs"),
			}
			if v := stringValue(current, "description"); v != "" {
				body["description"] = v
			}
			if cmd.Flags().Changed("name") {
				body["name"] = strings.TrimSpace(name)
			}
			if cmd.Flags().Changed("description") {
				body["description"] = strings.TrimSpace(description)
			}
			if cmd.Flags().Changed("scope") {
				body["scope"] = scopeValue
			}
			if cmd.Flags().Changed("slug") {
				body["slugs"] = trimValues(slugs)
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, templatePath(id), body)
			if err != nil {
				return err
			}
			template := unwrapTemplate(value)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return writeDetailTable(a.Out, templateRows(template))
			})
		},
	}
	command.Flags().StringVar(&name, "name", "", "模板名称")
	command.Flags().StringVar(&description, "description", "", "模板说明")
	command.Flags().StringVar(&scope, "scope", "", "可授予范围：internal|external|both")
	command.Flags().StringArrayVar(&slugs, "slug", nil, "能力 slug（可重复，整体替换）")
	addYesFlag(command, &yes)
	return command
}

func newTemplatesDeleteCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "delete <id>",
		Short: "删除权限模板（DELETE /api/admin/permission-templates/{id}）",
		Long: `删除权限模板。种子模板或被邀请/应用引用的模板会被服务端拒绝（409），
模板保留并写失败审计。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("模板 id 不能为空")
			}
			if err := a.confirmDestructive("删除权限模板 "+id+"\n种子模板或被引用的模板会被服务端拒绝（409）。", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodDelete, templatePath(id), nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "权限模板 %s 已删除。\n", id)
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newTemplatesApplyCommand(a *App) *cobra.Command {
	var (
		accounts    []string
		orgID       string
		mode        string
		dryRun      bool
		previewHash string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "apply <id>",
		Short: "套用权限模板（POST /api/admin/permission-templates/{id}/apply）",
		Long: `把权限模板套用到单个主体或组织。

--account <accountId> 或 --org <orgId> 二选一；--mode replace|append（必填语义，
默认 replace）；--preview 只返回差异预览（added/removed/unchanged/skipped 与
previewHash），不写库。实际写入前 CLI 会先预览差异，再带 --yes 确认并以
confirmed:true 提交（服务端重算 diff，不一致返回 409）。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("模板 id 不能为空")
			}
			targetAccounts := trimValues(accounts)
			targetOrg := strings.TrimSpace(orgID)
			if len(targetAccounts) == 0 && targetOrg == "" {
				return newUsageError("需要 --account <accountId> 或 --org <orgId>")
			}
			if len(targetAccounts) > 0 && targetOrg != "" {
				return newUsageError("--account 与 --org 不能同时使用")
			}
			if len(targetAccounts) > 1 {
				return newUsageError("apply 只接受一个 --account；多主体请用 `hive accounts templates batch-apply <id> --account …`")
			}
			modeValue, err := validateEnum("mode", mode, false, "replace", "append")
			if err != nil {
				return err
			}
			body := map[string]any{"mode": modeValue}
			if targetOrg != "" {
				body["orgId"] = targetOrg
			} else {
				body["accountIds"] = targetAccounts
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if dryRun {
				body["dryRun"] = true
				if strings.TrimSpace(previewHash) != "" {
					body["previewHash"] = strings.TrimSpace(previewHash)
				}
				value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, templateApplyPath(id), body)
				if err != nil {
					return err
				}
				return a.renderApplyResult(auth.Resolved, value)
			}
			plan := "套用权限模板 " + id + "（" + modeValue + "）"
			if targetOrg != "" {
				plan += "\n目标组织：" + targetOrg
			} else {
				plan += "\n目标账号：" + targetAccounts[0]
			}
			plan += "\n先预览差异，再以 confirmed=true 写入；写操作不可自动回滚。"
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			previewBody := cloneMap(body)
			previewBody["dryRun"] = true
			preview, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, templateApplyPath(id), previewBody)
			if err != nil {
				return err
			}
			if err := a.renderApplyResult(auth.Resolved, preview); err != nil {
				return err
			}
			applyBody := cloneMap(body)
			applyBody["confirmed"] = true
			if hash := applyPreviewHash(preview); hash != "" {
				applyBody["previewHash"] = hash
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, templateApplyPath(id), applyBody)
			if err != nil {
				return err
			}
			return a.renderApplyResult(auth.Resolved, value)
		},
	}
	command.Flags().StringArrayVar(&accounts, "account", nil, "目标账号 id（宿主套用只给一个）")
	command.Flags().StringVar(&orgID, "org", "", "目标组织 id")
	command.Flags().StringVar(&mode, "mode", "replace", "套用方式：replace（整套替换）|append（合并追加）")
	command.Flags().BoolVar(&dryRun, "preview", false, "只预览差异（dryRun=true，不写库、不需要 --yes）")
	command.Flags().StringVar(&previewHash, "preview-hash", "", "预览返回的 previewHash（服务端校验 409）")
	addYesFlag(command, &yes)
	return command
}

func newTemplatesBatchApplyCommand(a *App) *cobra.Command {
	var (
		accounts    []string
		mode        string
		dryRun      bool
		previewHash string
		yes         bool
	)
	command := &cobra.Command{
		Use:   "batch-apply <id>",
		Short: "批量套用权限模板（POST /api/admin/permission-templates/{id}/batch-apply，accountIds 数组）",
		Long: `批量把权限模板套用到多个账号（逐主体独立事务、逐项结果）。

--account 可重复（至少一个）；--mode replace|append；--preview 只返回逐目标差异，
不写库。实际写入同样先预览再 confirmed:true 提交。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("模板 id 不能为空")
			}
			targetAccounts := trimValues(accounts)
			if len(targetAccounts) < 1 {
				return newUsageError("至少需要一个 --account <accountId>")
			}
			modeValue, err := validateEnum("mode", mode, false, "replace", "append")
			if err != nil {
				return err
			}
			body := map[string]any{"mode": modeValue, "accountIds": targetAccounts}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if dryRun {
				body["dryRun"] = true
				if strings.TrimSpace(previewHash) != "" {
					body["previewHash"] = strings.TrimSpace(previewHash)
				}
				value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, templateBatchApplyPath(id), body)
				if err != nil {
					return err
				}
				return a.renderApplyResult(auth.Resolved, value)
			}
			plan := fmt.Sprintf("批量套用权限模板 %s（%s）\n目标 %d 个账号：%s\n逐主体独立事务，逐项返回结果。",
				id, modeValue, len(targetAccounts), strings.Join(targetAccounts, ", "))
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			previewBody := cloneMap(body)
			previewBody["dryRun"] = true
			preview, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, templateBatchApplyPath(id), previewBody)
			if err != nil {
				return err
			}
			if err := a.renderApplyResult(auth.Resolved, preview); err != nil {
				return err
			}
			applyBody := cloneMap(body)
			applyBody["confirmed"] = true
			// 服务端按每个目标各自的 previewHash 校验；多目标时各哈希不同，
			// 顶层 previewHash 只适用于单目标，多目标交给服务端重算 diff 校验。
			if len(targetAccounts) == 1 {
				if hash := applyPreviewHash(preview); hash != "" {
					applyBody["previewHash"] = hash
				}
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, templateBatchApplyPath(id), applyBody)
			if err != nil {
				return err
			}
			return a.renderApplyResult(auth.Resolved, value)
		},
	}
	command.Flags().StringArrayVar(&accounts, "account", nil, "目标账号 id（可重复，至少一个）")
	command.Flags().StringVar(&mode, "mode", "replace", "套用方式：replace（整套替换）|append（合并追加）")
	command.Flags().BoolVar(&dryRun, "preview", false, "只预览逐目标差异（dryRun=true，不写库、不需要 --yes）")
	command.Flags().StringVar(&previewHash, "preview-hash", "", "预览返回的 previewHash（服务端校验 409）")
	addYesFlag(command, &yes)
	return command
}

func cloneMap(source map[string]any) map[string]any {
	out := make(map[string]any, len(source))
	for key, value := range source {
		out[key] = value
	}
	return out
}

func applyPreviewHash(value any) string {
	object := objectOf(value)
	if hash := stringValue(object, "previewHash"); hash != "" {
		return hash
	}
	if hash := stringValue(object, "hash"); hash != "" {
		return hash
	}
	// Server templateApplyOutput carries previewHash per result item:
	// {results:[{targetType,targetId,...,previewHash}]}.
	for _, row := range objectSlice(object["results"]) {
		if hash := stringValue(row, "previewHash"); hash != "" {
			return hash
		}
	}
	return ""
}

// applyDiffRows extracts per-target diff entries from either the single-target
// shape ({accountId|orgId, added, removed, unchanged, skipped}) or the batch
// shape ({results:[{...}]} / {items:[{...}]}).
func applyDiffRows(value any) []map[string]any {
	object := objectOf(value)
	for _, key := range []string{"results", "items", "targets"} {
		if rows := objectSlice(object[key]); len(rows) > 0 {
			return rows
		}
	}
	if _, ok := object["added"]; ok || object["removed"] != nil || object["unchanged"] != nil {
		return []map[string]any{object}
	}
	return nil
}

func (a *App) renderApplyResult(r *resolved, value any) error {
	return a.renderValue(r, value, "table", func() error {
		if hash := applyPreviewHash(value); hash != "" {
			fmt.Fprintf(a.Out, "previewHash: %s\n", hash)
		}
		rows := applyDiffRows(value)
		table := make([][]string, 0, len(rows))
		for _, row := range rows {
			target := firstNonEmpty(
				stringValue(row, "accountId"),
				stringValue(row, "orgId"),
				stringValue(row, "targetId"),
				stringValue(row, "id"),
			)
			table = append(table, []string{
				target,
				strings.Join(stringSliceField(row, "added"), ", "),
				strings.Join(stringSliceField(row, "removed"), ", "),
				strings.Join(stringSliceField(row, "unchanged"), ", "),
				strings.Join(stringSliceField(row, "skipped"), ", "),
				applyResultStatus(row),
			})
		}
		if len(table) == 0 {
			fmt.Fprintln(a.Out, "（没有差异）")
			return nil
		}
		if err := output.Table(a.Out, []string{"TARGET", "ADDED", "REMOVED", "UNCHANGED", "SKIPPED", "STATUS"}, table); err != nil {
			return err
		}
		return nil
	})
}

func applyResultStatus(row map[string]any) string {
	if errText := stringValue(row, "error"); errText != "" {
		return "error: " + errText
	}
	for _, key := range []string{"status", "result", "outcome"} {
		if v := stringValue(row, key); v != "" {
			return v
		}
	}
	if applied, ok := row["applied"].(bool); ok {
		if applied {
			return "applied"
		}
		return "not-applied"
	}
	return "-"
}
