package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newCompletionCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "completion [bash|zsh|fish|powershell]",
		Short: "生成 shell 补全脚本",
		Long:  "生成 shell 补全脚本并输出到 stdout。例如：\n  hive completion zsh > \"${fpath[1]}/_hive\"",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return newUsageError("用法：hive completion bash|zsh|fish|powershell")
			}
			switch args[0] {
			case "bash", "zsh", "fish", "powershell":
				return nil
			default:
				return newUsageError(fmt.Sprintf("不支持的 shell：%q", args[0]))
			}
		},
		ValidArgs: []string{"bash", "zsh", "fish", "powershell"},
		RunE: func(cmd *cobra.Command, args []string) error {
			switch args[0] {
			case "bash":
				return cmd.Root().GenBashCompletionV2(a.Out, true)
			case "zsh":
				return cmd.Root().GenZshCompletion(a.Out)
			case "fish":
				return cmd.Root().GenFishCompletion(a.Out, true)
			case "powershell":
				return cmd.Root().GenPowerShellCompletionWithDesc(a.Out)
			default:
				return newUsageError(fmt.Sprintf("不支持的 shell：%q", args[0]))
			}
		},
	}
	return command
}
