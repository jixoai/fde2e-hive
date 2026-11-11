package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

var allowedMethods = map[string]bool{
	http.MethodGet:     true,
	http.MethodPost:    true,
	http.MethodPut:     true,
	http.MethodPatch:   true,
	http.MethodDelete:  true,
	http.MethodHead:    true,
	http.MethodOptions: true,
}

func newAPICommand(a *App) *cobra.Command {
	var data string
	command := &cobra.Command{
		Use:   "api <METHOD> <PATH>",
		Short: "带认证调用任意 Hive API（逃生口）",
		Long: `带认证调用任意 Hive API。

PATH 必须以 / 开头，可包含 query（例如 /api/audit?page=1）。
请求失败时按 Hive 错误契约（E_*）输出人话并返回非 0 退出码。`,
		Example: `  hive api GET /api/auth/me
  hive api GET '/api/audit?page=1&pageSize=5'
  hive api POST /api/tokens -d '{"name":"ci","expiresInDays":7}'`,
		Args: exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			method := strings.ToUpper(strings.TrimSpace(args[0]))
			if !allowedMethods[method] {
				return newUsageError(fmt.Sprintf("不支持的 HTTP 方法：%q", args[0]))
			}
			path := strings.TrimSpace(args[1])
			if !strings.HasPrefix(path, "/") {
				return newUsageError("PATH 必须以 / 开头，例如 /api/auth/me")
			}
			if strings.Contains(path, "://") {
				return newUsageError("PATH 只接受相对路径；origin 请用 --origin 或 profile 配置")
			}

			var body []byte
			if strings.TrimSpace(data) != "" {
				raw := data
				if strings.HasPrefix(raw, "@") {
					file := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
					if file == "" {
						return newUsageError("--data @<file> 缺少文件名")
					}
					payload, err := os.ReadFile(file)
					if err != nil {
						return newCLIError("读取请求体文件失败：" + err.Error())
					}
					body = payload
				} else {
					body = []byte(raw)
				}
				if !json.Valid(body) {
					return newUsageError("--data 必须是合法 JSON（或使用 @file）")
				}
			}

			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			format, err := a.resolveOutput(auth.Resolved, "json")
			if err != nil {
				return err
			}
			if format != "json" && format != "yaml" {
				return newUsageError("api 命令只支持 -o json 或 -o yaml")
			}
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{
				Method: method,
				Path:   path,
				Body:   body,
			})
			if err != nil {
				return err
			}
			return a.writeAPIResponse(response, format)
		},
	}
	command.Flags().StringVarP(&data, "data", "d", "", "请求体 JSON（@file 从文件读取）")
	return command
}

func (a *App) writeAPIResponse(response *apiclient.Response, format string) error {
	if response.Status == http.StatusNoContent || len(response.Body) == 0 {
		return nil
	}
	switch format {
	case "json":
		value, decodeErr := output.DecodeAny(response.Body)
		if decodeErr != nil {
			// Non-JSON success bodies are passed through byte-for-byte; this is
			// the escape hatch, so fidelity matters more than pretty printing.
			if _, writeErr := a.Out.Write(response.Body); writeErr != nil {
				return newCLIError("写入响应失败：" + writeErr.Error())
			}
			if !strings.HasSuffix(string(response.Body), "\n") {
				fmt.Fprintln(a.Out)
			}
			return nil
		}
		return output.JSON(a.Out, value)
	case "yaml":
		value, decodeErr := output.DecodeAny(response.Body)
		if decodeErr != nil {
			return newCLIError("响应不是 JSON，无法输出 YAML")
		}
		return output.YAML(a.Out, value)
	default:
		return newUsageError("api 命令只支持 -o json 或 -o yaml")
	}
}
