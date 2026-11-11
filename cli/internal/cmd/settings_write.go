package cmd

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Authentication settings (admin). PUT /api/admin/settings/auth is an
// idempotent partial update: only the touched key is sent.

func newSettingsSetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "set <key> <value>",
		Short: "更新认证设置（PUT /api/admin/settings/auth）",
		Long: `更新认证设置。支持的键（与 OpenAPI AuthSettingsPutInputBody 一致）：

  registrationMode        注册策略：open|invite|closed
  initialPasswordTtlHours 初始密码有效小时数（1-720）

只发送被修改的键；未列出的键保持不变。这是幂等 PUT（可再改回），
不属于不可逆操作，因此不设 --yes 确认门。`,
		Example: `  hive settings set registrationMode invite
  hive settings set initialPasswordTtlHours 48`,
		Args: exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := strings.TrimSpace(args[0])
			rawValue := strings.TrimSpace(args[1])
			body := map[string]any{}
			switch key {
			case "registrationMode":
				switch rawValue {
				case "open", "invite", "closed":
				default:
					return newUsageError("registrationMode 只能是 open、invite 或 closed")
				}
				body[key] = rawValue
			case "initialPasswordTtlHours":
				hours, err := strconv.Atoi(rawValue)
				if err != nil || hours < 1 || hours > 720 {
					return newUsageError("initialPasswordTtlHours 必须是 1-720 的整数")
				}
				body[key] = hours
			default:
				return newUsageError(fmt.Sprintf("不支持的设置键：%q", key)).
					withHint("支持：registrationMode、initialPasswordTtlHours（其余键暂未开放）。")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, "/api/admin/settings/auth", body)
			if err != nil {
				return err
			}
			a.info("已更新 %s=%s（立即生效）。", key, rawValue)
			return a.renderAuthSettingsValue(auth.Resolved, objectOf(value))
		},
	}
}

func (a *App) renderAuthSettingsValue(r *resolved, settings map[string]any) error {
	return a.renderValue(r, settings, "table", func() error {
		keys := make([]string, 0, len(settings))
		for key := range settings {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		rows := make([][]string, 0, len(keys))
		for _, key := range keys {
			rows = append(rows, []string{key, output.Cell(settings[key])})
		}
		return output.Table(a.Out, []string{"KEY", "VALUE"}, rows)
	})
}
