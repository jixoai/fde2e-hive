package cmd

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

func newVersionCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "打印版本信息",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			payload := map[string]any{
				"version":   a.Version,
				"commit":    a.Commit,
				"buildDate": a.BuildDate,
				"goVersion": runtime.Version(),
				"os":        runtime.GOOS,
				"arch":      runtime.GOARCH,
			}
			switch a.globalFlags().Output {
			case "", "table":
				fmt.Fprintf(a.Out, "hive %s\n", a.Version)
				fmt.Fprintf(a.Out, "commit: %s\n", a.Commit)
				fmt.Fprintf(a.Out, "built: %s\n", a.BuildDate)
				fmt.Fprintf(a.Out, "go: %s %s/%s\n", runtime.Version(), runtime.GOOS, runtime.GOARCH)
				return nil
			case "json":
				return output.JSON(a.Out, payload)
			case "yaml":
				return output.YAML(a.Out, payload)
			default:
				return newUsageError(fmt.Sprintf("输出格式只能是 table、json 或 yaml：%q", a.globalFlags().Output))
			}
		},
	}
}
