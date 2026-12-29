package cmd

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Management-surface commands added in phase 2 (2026-11-14). Every command maps
// to exactly one OpenAPI operation that already exists on the server; nothing
// here invents endpoints. One-time plaintext secrets (initial passwords) follow
// the same discipline as tokens: stderr by default, 0600 file via --password-out,
// never persisted by the CLI.

// maxAccountsPageSize mirrors the server's pageSize ceiling for account lists
// (1-1000 per OpenAPI). Other lists cap at 100; keeping the constants separate
// avoids copy-pasting a bound that does not match the contract.
const maxAccountsPageSize = 1000

// maxListPageSize is the ceiling for tokens/audit/invite-registrations/endpoints/apps lists.
const maxListPageSize = 100

func newCapabilitiesCommand(a *App) *cobra.Command {
	var group string
	command := &cobra.Command{
		Use:   "capabilities",
		Short: "能力目录与账号能力",
	}
	catalog := &cobra.Command{
		Use:   "catalog",
		Short: "列出能力目录（GET /api/capabilities/catalog）",
		Long:  "按分组列出全部能力（slug/中文名/说明/风险级），用于分配与自查。",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/capabilities/catalog", nil)
			if err != nil {
				return err
			}
			envelope := objectOf(value)
			groups, _ := envelope["groups"].([]any)
			names := map[string]string{}
			for _, g := range groups {
				item := objectOf(g)
				names[stringValue(item, "id")] = stringValue(item, "name")
			}
			items, _ := envelope["items"].([]any)
			filter := strings.TrimSpace(group)
			rows := make([][]string, 0, len(items))
			for _, raw := range items {
				item := objectOf(raw)
				key := stringValue(item, "group")
				if filter != "" && key != filter {
					continue
				}
				rows = append(rows, []string{
					stringValue(item, "slug"),
					stringValue(item, "name"),
					firstNonEmpty(names[key], key),
					stringValue(item, "risk"),
					stringValue(item, "description"),
				})
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				return output.Table(a.Out, []string{"SLUG", "NAME", "GROUP", "RISK", "DESCRIPTION"}, rows)
			})
		},
	}
	catalog.Flags().StringVar(&group, "group", "", "只显示指定分组 id")
	command.AddCommand(catalog)
	return command
}

func newOverviewCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "overview",
		Short: "控制台总览（GET /api/overview）",
		Long:  "一次取回账号、指标、最近活动与计数摘要；表格模式显示指标带与最近活动。",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/overview", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				payload := objectOf(value)
				account := objectOf(payload["account"])
				fmt.Fprintf(a.Out, "账号：%s（%s）\n\n",
					firstNonEmpty(stringValue(account, "username"), "-"),
					firstNonEmpty(stringValue(account, "roleLabel"), stringValue(account, "role"), "-"))
				metrics, _ := payload["metrics"].([]any)
				rows := make([][]string, 0, len(metrics))
				for _, raw := range metrics {
					metric := objectOf(raw)
					rows = append(rows, []string{
						stringValue(metric, "label"),
						output.Field(metric, "value") + firstNonEmpty(stringValue(metric, "unit")),
						stringValue(metric, "description"),
					})
				}
				if err := output.Table(a.Out, []string{"METRIC", "VALUE", "NOTE"}, rows); err != nil {
					return err
				}
				activity, _ := payload["recentActivity"].([]any)
				if len(activity) == 0 {
					return nil
				}
				fmt.Fprintln(a.Out)
				recent := make([][]string, 0, len(activity))
				for _, raw := range activity {
					entry := objectOf(raw)
					recent = append(recent, []string{
						firstNonEmpty(stringValue(entry, "relativeTime"), stringValue(entry, "occurredAt")),
						firstNonEmpty(stringValue(entry, "typeLabel"), stringValue(entry, "type")),
						stringValue(entry, "summary"),
					})
				}
				return output.Table(a.Out, []string{"WHEN", "TYPE", "SUMMARY"}, recent)
			})
		},
	}
}

// emitOneTimeSecret prints a one-time plaintext either to a 0600 file or to
// stderr. stdout stays machine-readable metadata only.
func (a *App) emitOneTimeSecret(secret, outPath, label string) error {
	a.warn("一次性" + label + "只显示这一次，离开本屏后无法再取回，请立即保存。")
	if strings.TrimSpace(outPath) != "" {
		if err := writeSecretFile(outPath, ensureTrailingNewline(secret)); err != nil {
			return err
		}
		fmt.Fprintf(a.Err, "%s已写入 %s（权限 0600；内容不打印）。\n", label, outPath)
		return nil
	}
	fmt.Fprintf(a.Err, "%s：%s\n", label, secret)
	return nil
}

// reportTotal prints paging metadata to stderr so table output stays clean but
// scripts and humans still see "how many are left".
func (a *App) reportTotal(envelope map[string]any) {
	total, totalOK := envelope["total"]
	page, pageOK := envelope["page"]
	pageSize, pageSizeOK := envelope["pageSize"]
	if !totalOK && !pageOK {
		return
	}
	parts := make([]string, 0, 3)
	if totalOK {
		parts = append(parts, fmt.Sprintf("total=%v", total))
	}
	if pageOK {
		parts = append(parts, fmt.Sprintf("page=%v", page))
	}
	if pageSizeOK {
		parts = append(parts, fmt.Sprintf("pageSize=%v", pageSize))
	}
	fmt.Fprintf(a.Err, "（%s）\n", strings.Join(parts, " "))
}
