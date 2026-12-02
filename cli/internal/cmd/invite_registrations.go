package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Invite registrations (admin). The redeemable plaintext is returned once at creation;
// list/detail only replay a non-redeemable hint, so the CLI warns before the
// screen scrolls.

func newInviteRegistrationsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "invite-registrations",
		Short: "邀请注册（管理员）",
		Long: `创建、查看、吊销邀请注册。邀请码明文只在创建时返回一次，
列表里的 code 是不可兑换的提示码；请创建后立即分发并妥善保存。`,
	}
	command.AddCommand(
		newInviteRegistrationsListCommand(a),
		newInviteRegistrationsCreateCommand(a),
		newInviteRegistrationsRevokeCommand(a),
	)
	return command
}

func newInviteRegistrationsListCommand(a *App) *cobra.Command {
	var (
		page     int
		pageSize int
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "列出邀请注册（GET /api/admin/invite-registrations）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > 100 {
				return newUsageError("--page-size 必须在 1-100 之间")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			query.Set("page", strconv.Itoa(page))
			query.Set("pageSize", strconv.Itoa(pageSize))
			path := apiclient.WithQuery("/api/admin/invite-registrations", query)
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: path})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "邀请注册列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				invite := objectOf(item)
				rows = append(rows, []string{
					output.Field(invite, "id"),
					output.Field(invite, "code"),
					output.Field(invite, "status"),
					output.Field(invite, "usedCount") + "/" + output.Field(invite, "maxUses"),
					output.Field(invite, "expiresAt"),
					output.Field(invite, "createdAt"),
					output.Field(invite, "note"),
				})
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"ID", "CODE(HINT)", "STATUS", "USES", "EXPIRES", "CREATED", "NOTE"}, rows)
		},
	}
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	command.Flags().IntVar(&pageSize, "page-size", 20, "每页条数（1-100）")
	return command
}

func newInviteRegistrationsCreateCommand(a *App) *cobra.Command {
	var (
		count   int
		ttl     string
		grants  []string
		note    string
		maxUses int
	)
	command := &cobra.Command{
		Use:   "create",
		Short: "创建邀请注册（POST /api/admin/invite-registrations）",
		Long: `创建邀请注册。--count 会顺序创建多个（API 没有批量端点）；
--ttl 支持 7d、168h 或 RFC3339，省略表示不过期。

邀请码明文只在创建响应中出现一次；列表里只有不可兑换的提示码。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if count < 1 || count > 100 {
				return newUsageError("--count 必须在 1-100 之间")
			}
			if maxUses < 0 || maxUses > 100 {
				return newUsageError("--max-uses 必须在 1-100 之间（省略＝服务端默认 1）")
			}
			expiresAt, expiresSet, err := parseExpiryFlag(ttl, a.now())
			if err != nil {
				return err
			}
			cleanedGrants := make([]string, 0, len(grants))
			for _, raw := range grants {
				slug := strings.TrimSpace(raw)
				if slug == "" {
					return newUsageError("--grant 不能为空")
				}
				cleanedGrants = append(cleanedGrants, slug)
			}
			note = strings.TrimSpace(note)
			if len(note) > 200 {
				return newUsageError("--note 不能超过 200 字")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}

			created := make([]any, 0, count)
			for index := 0; index < count; index++ {
				body := map[string]any{}
				if expiresSet && expiresAt != nil {
					body["expiresAt"] = *expiresAt
				}
				if len(cleanedGrants) > 0 {
					body["grants"] = cleanedGrants
				}
				if note != "" {
					body["note"] = note
				}
				if maxUses > 0 {
					body["maxUses"] = maxUses
				}
				value, callErr := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/admin/invite-registrations", body)
				if callErr != nil {
					if index > 0 {
						a.info("已成功创建 %d 个邀请注册；第 %d 个失败。", index, index+1)
					}
					return callErr
				}
				invite, unwrapErr := unwrapObject(value, "inviteRegistration", "创建邀请注册")
				if unwrapErr != nil {
					if index > 0 {
						a.info("已成功创建 %d 个邀请注册；第 %d 个响应无法解析。", index, index+1)
					}
					return unwrapErr
				}
				created = append(created, invite)
			}

			rows := make([][]string, 0, len(created))
			for _, item := range created {
				invite := objectOf(item)
				rows = append(rows, []string{
					output.Field(invite, "id"),
					output.Field(invite, "code"),
					output.Field(invite, "status"),
					output.Field(invite, "usedCount") + "/" + output.Field(invite, "maxUses"),
					output.Field(invite, "expiresAt"),
				})
			}
			if err := a.writeList(auth.Resolved, created,
				[]string{"ID", "CODE", "STATUS", "USES", "EXPIRES"}, rows); err != nil {
				return err
			}
			if len(created) > 0 {
				a.warn("邀请注册已创建：邀请码明文只在本次输出中出现一次（列表里只有不可兑换的提示码），请立即分发并妥善保存。")
			}
			return nil
		},
	}
	command.Flags().IntVar(&count, "count", 1, "创建数量（1-100，API 无批量端点，顺序创建）")
	command.Flags().StringVar(&ttl, "ttl", "", "有效期：7d、168h 或 RFC3339（省略＝不过期）")
	command.Flags().StringArrayVar(&grants, "grant", nil, "兑换时预置的能力 slug（可重复）")
	command.Flags().StringVar(&note, "note", "", "备注（≤200 字）")
	command.Flags().IntVar(&maxUses, "max-uses", 0, "最大兑换次数（1-100，默认 1）")
	return command
}

func newInviteRegistrationsRevokeCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "revoke <id>",
		Short: "吊销邀请注册（POST /api/admin/invite-registrations/{id}/revoke）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return newUsageError("邀请注册 id 不能为空")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			plan := "吊销邀请注册 " + id + "\n吊销后该邀请码不能再兑换；操作幂等。"
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost,
				"/api/admin/invite-registrations/"+url.PathEscape(id)+"/revoke", nil)
			if err != nil {
				return err
			}
			invite, err := unwrapObject(value, "inviteRegistration", "吊销邀请注册")
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, invite, "table", func() error {
				fmt.Fprintf(a.Out, "邀请注册 %s 已吊销（状态：%s）。\n", id, output.Field(invite, "status"))
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}
