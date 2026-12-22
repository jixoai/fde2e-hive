package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/jixoai/fde2e-hive/cli/internal/output"
	"github.com/spf13/cobra"
)

// newServiceDoctorCommand reports, locally and read-only, which Android
// signing tools are available. It never installs or updates SDK components,
// never logs in to Google, and never touches signing material.
func newServiceDoctorCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "doctor",
		Short: "诊断本机签名工具链（只读）",
	}
	command.AddCommand(newServiceDoctorAndroidCommand(a))
	return command
}

func newServiceDoctorAndroidCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "android",
		Short: "诊断 Android CLI / SDK / 签名工具链",
		Long: `只在本地读取并报告 Android CLI、Android SDK、keytool、apksigner、apkanalyzer 与
apksim 的可用性和版本，不下载、不安装、不更新任何组件，不登录 Google，也不读取密钥或口令。

` + androidDoctorExplanation,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := a.resolve()
			if err != nil {
				return err
			}
			report := doctorAndroidReport(cmd.Context(), a.env)
			return a.renderValue(r, report, "table", func() error {
				return writeAndroidDoctorTable(a.Out, report)
			})
		},
	}
}

const androidDoctorExplanation = `能力区分：
- diagnose：本命令可运行（永远可用）
- apkMetadata：签名前能确认 APK application ID（Android CLI 或 apkanalyzer 至少一个可用）
- createKey：能用 keytool 生成/检查 Android 密钥库
- signApk：能用 apksigner 签名并验签（还需 keytool 与至少一条 apkMetadata 路径）
- verifyApk：能用 apksigner verify/print-certs
- smokeApk：能用 apksim 对签名产物做运行冒烟（需已预热组件包与受支持平台）

Android CLI 只是可选的诊断/元数据适配器；签名与验签始终由 keytool + apksigner 完成。
apksim 冒烟默认关闭，只在服务显式登记 --smoke-apksim 且组件包已预热时运行。`

func writeAndroidDoctorTable(w io.Writer, report androidDoctorReport) error {
	tools := []androidToolReport{report.AndroidCLI, report.SDK, report.Keytool, report.Apksigner, report.ApkAnalyzer, report.APKSim}
	rows := make([][]string, 0, len(tools))
	for _, tool := range tools {
		rows = append(rows, []string{tool.Name, tool.Role, availabilityCell(tool), versionCell(tool), tool.Path, tool.Problem})
	}
	if err := output.Table(w, []string{"TOOL", "ROLE", "AVAILABLE", "VERSION", "PATH", "PROBLEM"}, rows); err != nil {
		return err
	}
	if report.AndroidCLI.Executable != "" {
		fmt.Fprintf(w, "Android CLI 实际执行: %s（不调用 PATH 上的自更新启动器）\n", report.AndroidCLI.Executable)
	}
	for _, capability := range []struct{ key, label string }{
		{"diagnose", "diagnose（诊断）"},
		{"apkMetadata", "apkMetadata（确认 APK 包名）"},
		{"apkMetadataCLI", "apkMetadataCLI（Android CLI 路径）"},
		{"createKey", "createKey（keytool 密钥库）"},
		{"signApk", "signApk（apksigner 签名+验签）"},
		{"verifyApk", "verifyApk（apksigner verify）"},
		{"smokeApk", "smokeApk（apksim 产物运行冒烟）"},
	} {
		state := "no"
		if report.Capabilities[capability.key] {
			state = "yes"
		}
		fmt.Fprintf(w, "%s: %s\n", capability.label, state)
	}
	if len(report.Missing) > 0 {
		fmt.Fprintf(w, "缺少: %s\n", strings.Join(report.Missing, "; "))
	} else {
		fmt.Fprintln(w, "缺少: 无（签名工具链完整）")
	}
	for _, tool := range tools {
		if tool.Fix != "" {
			fmt.Fprintf(w, "本地修复建议（%s）: %s\n", tool.Name, tool.Fix)
		}
	}
	return nil
}

func availabilityCell(report androidToolReport) string {
	if report.Available {
		return "yes"
	}
	return "no"
}

func versionCell(report androidToolReport) string {
	if report.Version == "" {
		return "-"
	}
	return report.Version
}
