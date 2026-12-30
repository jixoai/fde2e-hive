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
  hive tunnels list             隧道（HTTP 隧道 / 客户端隧道）
  hive tunnels create           创建隧道（客户端隧道返回令牌）
  hive tunnels connect <id>    本机直连隧道（进程内 frp client，无需安装 frpc）
  hive accounts list              列出账号（管理员）
  hive invite-registrations create 创建邀请注册（管理员）
  hive tokens create              创建 API 令牌（明文只显示一次）
  hive audit list                 查看审计事件
  hive bugsink issues             错误监控 issue（Bugsink BFF）
  hive skills catalog             技能库目录（Skills BFF）
  hive mail inbox                 工作邮箱（Webmail 自助面）
  hive mail send                  发信（--yes 确认后提交）
  hive mail admin mailboxes list  邮箱管理面（管理员）
  hive api GET /api/auth/me       任意 API 逃生口

输出：默认人类表格；-o json / -o yaml 供脚本使用。
破坏性操作默认只打印计划，确认后加 --yes 执行。

全局开关：
  --dry-run   只打印解析后的请求（方法/路径/体积），不发起任何网络请求
  --quiet     隐藏成功与进度提示（warning、确认提示不受影响）
  --debug     把请求/响应元数据（方法、路径、状态、字节数）打到 stderr

仅网页会话可用的操作（CLI 不提供，用浏览器完成）：
  /api/auth/login                 密码登录           → CLI 用 hive auth login（PKCE）
  /api/auth/password              修改密码           → 网页「账号设置」
  /api/auth/register/open         自助注册           → 网页注册页
  /api/auth/register/invite       邀请注册           → 网页注册页
  /api/auth/registration-policy   注册策略查询       → 网页注册页
  /api/auth/username-available    用户名校验         → 网页注册页
  /api/mail/me/password           自助改邮箱密码     → 网页「邮箱设置」
  /api/mail/webmail/events        SSE 实时事件流     → 用 hive mail list 轮询`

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
  hive tunnels list -o json
  hive tunnels bandwidth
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
	flags.StringVar(&g.Origin, "origin", "", "Hive API origin（覆盖 HIVE_ORIGIN 与 profile.origin）")
	flags.StringVar(&g.AccountsOrigin, "accounts-origin", "", "统一登录中心 origin（覆盖 HIVE_ACCOUNTS_ORIGIN/ACCOUNTS_ORIGIN 与 profile.accounts_origin）")
	flags.StringVar(&g.Config, "config", "", "配置文件路径（默认 ~/.hive/config.toml）")
	flags.StringVarP(&g.Output, "output", "o", "", "输出格式：table|json|yaml")
	flags.BoolVar(&g.Insecure, "insecure-skip-verify", false, "跳过 TLS 证书校验（仅测试环境）")
	flags.BoolVar(&g.Quiet, "quiet", false, "隐藏成功/进度类提示（warning 与确认提示仍显示）")
	flags.BoolVar(&g.Debug, "debug", false, "把请求/响应元数据（方法、路径、状态、字节数）打到 stderr")
	flags.BoolVar(&g.DryRun, "dry-run", false, "只打印解析后的请求（方法/路径/体积），不发起任何网络请求")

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
		newInviteRegistrationsCommand(a),
		newTunnelsCommand(a),
		newCapabilitiesCommand(a),
		newOverviewCommand(a),
		newOAuthCommand(a),
		newWebrtcCommand(a),
		newHealthCommand(a),
		newBugsinkCommand(a),
		newSkillsCommand(a),
		newMailCommand(a),
		newTokenAPICommand(a),
		newModelsCommand(a),
		newDiveCommand(a),
		newContactCommand(a),
		newChatCommand(a),
		newMagpieCommand(a),
		newSMSCommand(a),
		newAliyunRAMCommand(a),
		newPointsCommand(a),
		newDomainsCommand(a),
		newPayCommand(a),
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
