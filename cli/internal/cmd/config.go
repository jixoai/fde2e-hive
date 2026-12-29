package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

func newConfigCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "config",
		Short: "查看和修改 ~/.hive/config.toml",
		Long: `查看和修改 ~/.hive/config.toml。

支持的多 profile 键：
  default_profile             默认 profile
  output                     默认输出格式（table|json|yaml）
  timeout                    默认请求超时（例如 30s、2m）
  profiles.<name>.origin     Hive API 地址（默认 https://hive.fde2e.com）
  profiles.<name>.accounts_origin  统一登录中心地址（默认 https://accounts.fde2e.com）
  profiles.<name>.output     该 profile 的输出格式
  profiles.<name>.timeout    该 profile 的请求超时

登录中心也可用环境变量覆盖：HIVE_ACCOUNTS_ORIGIN（优先）或 ACCOUNTS_ORIGIN；
CLI 全局 --accounts-origin 优先级最高。

已知键有校验（origin 规范化、output 枚举、timeout 时长）；未知键会原样保留，
但注释不会保留（TOML 库限制）。

config set 写入 / config unset 删除（键不存在视为成功，幂等）。删除后回到
内置默认值或继承值。

凭据后端由环境变量选择（不属于 config.toml）：
  HIVE_CREDENTIAL_STORE=auto      默认：优先系统钥匙串，不可用时回退 ~/.hive/credentials.json（0600）
  HIVE_CREDENTIAL_STORE=file      强制 0600 文件，不触碰钥匙串（CI / 无 TTY 环境）
  HIVE_CREDENTIAL_STORE=keychain  强制系统凭据后端，平台无后端时直接报错（不回退）`,
	}
	command.AddCommand(
		&cobra.Command{
			Use:   "path",
			Short: "打印配置文件路径",
			Args:  noArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				path, err := a.configPath()
				if err != nil {
					return newCLIError(err.Error())
				}
				fmt.Fprintln(a.Out, path)
				return nil
			},
		},
		&cobra.Command{
			Use:   "list",
			Short: "列出生效配置（合并内置默认值）",
			Args:  noArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				cfg, err := a.loadConfig()
				if err != nil {
					return err
				}
				format := a.globalFlags().Output
				if format == "" {
					format = "table"
				}
				switch format {
				case "json":
					return output.JSON(a.Out, cfg.Effective())
				case "yaml":
					return output.YAML(a.Out, cfg.Effective())
				case "table":
					for _, entry := range cfg.Entries() {
						fmt.Fprintf(a.Out, "%s = %s\n", entry.Key, entry.Value)
					}
					return nil
				default:
					return newUsageError(fmt.Sprintf("输出格式只能是 table、json 或 yaml：%q", format))
				}
			},
		},
		&cobra.Command{
			Use:   "get <key>",
			Short: "读取一个配置键",
			Args:  exactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				cfg, err := a.loadConfig()
				if err != nil {
					return err
				}
				value, found, err := cfg.Get(args[0])
				if err != nil {
					return newUsageError(err.Error())
				}
				if !found {
					return newCLIError(fmt.Sprintf("配置键不存在：%s", args[0])).
						withHint("运行 `hive config list` 查看可用键。")
				}
				fmt.Fprintln(a.Out, value)
				return nil
			},
		},
		&cobra.Command{
			Use:   "set <key> <value>",
			Short: "写入一个配置键（创建文件/表）",
			Args:  exactArgs(2),
			RunE: func(cmd *cobra.Command, args []string) error {
				cfg, err := a.loadConfig()
				if err != nil {
					return err
				}
				if err := cfg.Set(args[0], args[1]); err != nil {
					return newUsageError(err.Error())
				}
				if err := cfg.Save(); err != nil {
					return newCLIError(err.Error())
				}
				stored, _, _ := cfg.Get(args[0])
				a.info("已写入 %s（%s = %s）", cfg.Path, args[0], stored)
				return nil
			},
		},
		&cobra.Command{
			Use:   "unset <key>",
			Short: "删除一个配置键",
			Long: `删除一个配置键。键不存在视为成功（幂等），并在 stderr 说明未发生变更。

删除默认值（如 profiles.acme.origin）后，该 key 回到内置默认值/继承值。`,
			Args: exactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				cfg, err := a.loadConfig()
				if err != nil {
					return err
				}
				found, err := cfg.Unset(args[0])
				if err != nil {
					return newUsageError(err.Error())
				}
				if !found {
					a.info("配置键不存在（无需删除）：%s", args[0])
					return nil
				}
				if err := cfg.Save(); err != nil {
					return newCLIError(err.Error())
				}
				a.info("已删除 %s（%s）", cfg.Path, args[0])
				return nil
			},
		},
	)
	return command
}
