package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// One-time credentials (endpoint tunnel tokens, api tokens) are shown exactly
// once: stdout stays the machine channel and may be redirected or captured by
// logs, so secrets go to stderr (or a 0600 file via --config-out / --token-out)
// and are never echoed again by later commands.

type oneTimeSecrets struct {
	// Token is the bearer-style secret printed once.
	Token string
	// FrpcToml is the paste-ready frpc configuration. It embeds Token, so it
	// is either written to disk (ConfigOut) or printed instead of the bare
	// token: the secret must not appear twice on one screen.
	FrpcToml string
	// ConfigOut is the optional destination for FrpcToml.
	ConfigOut string
}

// printOneTimeSecrets renders the one-time material, guaranteeing that the
// secret reaches the terminal at most once.
func (a *App) printOneTimeSecrets(secrets oneTimeSecrets) error {
	token := strings.TrimSpace(secrets.Token)
	frpcToml := secrets.FrpcToml
	hasFrpc := strings.TrimSpace(frpcToml) != ""
	if token == "" && !hasFrpc {
		return nil
	}
	a.warn("一次性凭据只显示这一次，离开本屏后无法再取回，请立即保存。")

	if hasFrpc && strings.TrimSpace(secrets.ConfigOut) != "" {
		if err := writeSecretFile(secrets.ConfigOut, frpcToml); err != nil {
			return err
		}
		fmt.Fprintf(a.Err, "frpc 配置已写入 %s（权限 0600；内容与令牌都不打印）。\n", secrets.ConfigOut)
		return nil
	}
	if hasFrpc {
		fmt.Fprintln(a.Err, "以下 frpc 配置包含令牌（仅显示这一次；需要落盘请用 --config-out <path>）：")
		if _, err := fmt.Fprint(a.Err, ensureTrailingNewline(frpcToml)); err != nil {
			return newCLIError("写入输出失败：" + err.Error())
		}
		return nil
	}
	fmt.Fprintf(a.Err, "令牌：%s\n", token)
	return nil
}

// validateSecretPath fails fast when the destination cannot possibly accept the
// one-time secret. It runs before the write API call so a bad path never leaves
// an orphaned endpoint/token whose plaintext cannot be recovered.
func validateSecretPath(path string) error {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return newUsageError("凭据输出路径不能为空")
	}
	dir := filepath.Dir(trimmed)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return newUsageError("凭据输出目录不可用：" + dir).
			withHint("先创建目录，或改用可写路径；CLI 不会在目标不可写时发起创建请求。")
	}
	if existing, statErr := os.Stat(trimmed); statErr == nil && !existing.Mode().IsRegular() {
		return newUsageError("凭据输出路径不是普通文件：" + trimmed)
	}
	return nil
}

// writeSecretFile writes secret material with 0600 permissions, fixing the mode
// of a pre-existing file (OpenFile's perm only applies on creation).
func writeSecretFile(path, content string) error {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return newUsageError("凭据输出路径不能为空")
	}
	file, err := os.OpenFile(trimmed, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return newCLIError("写入凭据文件失败：" + err.Error()).
			withHint("确认目标目录存在且当前用户可写；凭据文件不会打印到终端。")
	}
	if chmodErr := file.Chmod(0o600); chmodErr != nil {
		_ = file.Close()
		return newCLIError("设置凭据文件权限失败：" + chmodErr.Error())
	}
	if _, writeErr := file.WriteString(content); writeErr != nil {
		_ = file.Close()
		return newCLIError("写入凭据文件失败：" + writeErr.Error())
	}
	if closeErr := file.Close(); closeErr != nil {
		return newCLIError("关闭凭据文件失败：" + closeErr.Error())
	}
	return nil
}

func ensureTrailingNewline(text string) string {
	if strings.HasSuffix(text, "\n") {
		return text
	}
	return text + "\n"
}
