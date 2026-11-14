package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

const rootLong = `FDE2E Hive 命令行客户端。

配置文件：~/.hive/config.toml（可用 --config 覆盖）
凭据存储：系统钥匙串；不可用时回退 ~/.hive/credentials.json（0600）
          环境变量 HIVE_CREDENTIAL_STORE=auto|file|keychain 可强制后端
          （file 不触碰钥匙串，适合 CI / 无 TTY 环境）

常用命令：
  hive auth login                 浏览器授权（本机回环 + PKCE S256）
  hive auth whoami                查看当前账号
  hive endpoints list             接入点（代理/隧道）
  hive endpoints create           创建接入点（tunnel 返回一次性令牌）
  hive accounts list              列出账号（管理员）
  hive invites create             创建邀请码（管理员）
  hive tokens create              创建 API 令牌（明文只显示一次）
  hive audit list                 查看审计事件
  hive bugsink issues             错误监控 issue（Bugsink BFF）
  hive skills catalog             技能库目录（Skills BFF）
  hive api GET /api/auth/me       任意 API 逃生口

输出：默认人类表格；-o json / -o yaml 供脚本使用。
破坏性操作默认只打印计划，确认后加 --yes 执行。`

func (a *App) newRootCommand() *cobra.Command {
	g := &globalFlags{}
	a.flags = g

	root := &cobra.Command{
		Use:   "hive",
		Short: "FDE2E Hive 命令行客户端",
		Long:  rootLong,
		Example: `  hive auth login
  hive auth whoami
  hive --profile acme accounts list
  hive endpoints list -o json
  hive endpoints bandwidth
  hive tokens list -o json
  hive bugsink issues --project omni-web --status open
  hive skills catalog --q bugsink
  hive api GET /api/auth/me`,
		Version:       a.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// Validate the format flag early so every subcommand reports the
			// same usage error instead of silently ignoring a typo.
			if g.Output != "" {
				switch g.Output {
				case "table", "json", "yaml":
				default:
					return newUsageError(fmt.Sprintf("输出格式只能是 table、json 或 yaml：%q", g.Output))
				}
			}
			return nil
		},
	}
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return newUsageError(err.Error())
	})

	flags := root.PersistentFlags()
	flags.StringVar(&g.Profile, "profile", "", "配置 profile（覆盖 HIVE_PROFILE）")
	flags.StringVar(&g.Origin, "origin", "", "Hive origin（覆盖 HIVE_ORIGIN 与 profile.origin）")
	flags.StringVar(&g.Config, "config", "", "配置文件路径（默认 ~/.hive/config.toml）")
	flags.StringVarP(&g.Output, "output", "o", "", "输出格式：table|json|yaml")
	flags.BoolVar(&g.Insecure, "insecure-skip-verify", false, "跳过 TLS 证书校验（仅测试环境）")

	root.AddCommand(
		newVersionCommand(a),
		newCompletionCommand(a),
		newConfigCommand(a),
		newAuthCommand(a),
		newAPICommand(a),
		newAccountsCommand(a),
		newTokensCommand(a),
		newAuditCommand(a),
		newSettingsCommand(a),
		newInvitesCommand(a),
		newEndpointsCommand(a),
		newCapabilitiesCommand(a),
		newOverviewCommand(a),
		newSubAccountsCommand(a),
		newWebrtcCommand(a),
		newHealthCommand(a),
		newBugsinkCommand(a),
		newSkillsCommand(a),
		newGenCommand(a),
	)
	return root
}

func exactArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) != n {
			return newUsageError(fmt.Sprintf("命令 %s 需要 %d 个参数（收到 %d 个）", cmd.CommandPath(), n, len(args)))
		}
		return nil
	}
}

func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) != 0 {
		return newUsageError(fmt.Sprintf("命令 %s 不接受参数（收到 %d 个）", cmd.CommandPath(), len(args)))
	}
	return nil
}
