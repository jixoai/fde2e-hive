package cmd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// Confirmation gate shared by every destructive command (design §4): a plan is
// always printed, `--yes` skips the question, a non-interactive stdin without
// `--yes` refuses to run, and an interactive terminal must answer "y".

// addYesFlag registers the standard `--yes` flag.
func addYesFlag(command *cobra.Command, target *bool) {
	command.Flags().BoolVar(target, "yes", false, "跳过确认直接执行（非交互环境必须显式指定）")
}

// stdinIsTerminal reports whether the command's stdin is an interactive
// terminal. Tests inject IsTerminal; production inspects the underlying file so
// a piped/redirected stdin is never mistaken for a human answering "y".
func (a *App) stdinIsTerminal() bool {
	if a.IsTerminal != nil {
		return a.IsTerminal()
	}
	file, ok := a.In.(*os.File)
	if !ok || file == nil {
		return false
	}
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// confirmDestructive prints the plan and enforces the confirmation gate.
// A dry run stops at the plan: nothing will be sent, so demanding --yes would
// only add friction to the preview path.
func (a *App) confirmDestructive(plan string, yes bool) error {
	if trimmed := strings.TrimSpace(plan); trimmed != "" {
		fmt.Fprintf(a.Err, "计划：\n%s\n", indentLines(trimmed, "  "))
	}
	if yes || a.globalFlags().DryRun {
		return nil
	}
	if !a.stdinIsTerminal() {
		return newUsageError("破坏性操作未执行：未加 --yes，且当前不是交互终端").
			withHint("核对上面的计划无误后，追加 --yes 重新执行。")
	}
	fmt.Fprint(a.Err, "确认执行？输入 y 继续，其它任何输入取消：")
	reader := bufio.NewReader(a.In)
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return newCLIError("读取确认输入失败：" + err.Error())
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes", "是", "确认":
		return nil
	}
	return newUsageError("已取消（未执行任何变更）")
}

func indentLines(text, prefix string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}
