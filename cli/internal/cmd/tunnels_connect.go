package cmd

// `hive tunnels connect <id>` runs the official frp client in-process: one
// command takes the server-rendered tunnel document and dials the local target.
// Braindump of the contract this file enforces:
//
//   - the token never leaves memory: it is fetched from
//     GET /api/tunnels/{id}/credentials (audited server-side), handed to
//     `tunnelclient` and dropped. It is not printed, not written to disk and not
//     placed in argv. --config-out (an frpc file) lives on `credentials` /
//     `rotate-token` instead.
//   - proxy-mode tunnels have no client: `connect` refuses with a human message
//     and a next step, instead of pretending to dial.
//   - lifecycle failures (rotated token, revoked/expired tunnel, disabled
//     account) surface frp's reject reason in plain language plus a fix command.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/tunnelclient"
)

func newTunnelsConnectCommand(a *App) *cobra.Command {
	var (
		localHost   string
		localPort   int
		noWaitReady bool
	)
	command := &cobra.Command{
		Use:   "connect <id>",
		Short: "本机直连隧道（进程内 frp client，无需安装 frpc）",
		Long: `用一条命令把隧道接到本机：CLI 在进程内启动与生产 frps 同版本的官方 frp
客户端（v` + tunnelclient.Version + `），从服务端取回隧道配置并运行到 Ctrl-C。

令牌只在内存中：不打印、不落盘、不进 argv（每次取配置都由服务端写审计）。
--local-host / --local-port 覆盖本机目标（默认用隧道登记的目标）。
需要 frpc 配置备用时用：hive tunnels credentials <id> --config-out <path>

只适用于客户端隧道（mode=tunnel）；HTTP 隧道（代理）没有客户端。`,
		Example: `  hive tunnels connect <id>
  hive tunnels connect <id> --local-port 8787
  hive tunnels connect <id> --local-host 127.0.0.1 --local-port 8080`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := tunnelID(args[0])
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("local-port") && (localPort < 1 || localPort > 65535) {
				return newUsageError("--local-port 必须在 1-65535 之间")
			}
			localHost = strings.TrimSpace(localHost)

			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			if a.globalFlags().DryRun {
				a.info("--dry-run：connect 是长运行命令，只打印计划、不发起连接。")
				a.info("  隧道 ID  " + id)
				if localHost != "" || localPort != 0 {
					a.info("  本地覆盖  " + fmt.Sprintf("%s:%d", localHost, localPort))
				}
				return nil
			}

			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			detail, err := a.callAPI(ctx, auth.Client, http.MethodGet, tunnelPath(id, ""), nil)
			if err != nil {
				return tunnelConnectError(err, id)
			}
			tunnel, err := unwrapObject(detail, "tunnel", "隧道详情")
			if err != nil {
				return err
			}
			mode := stringValue(tunnel, "mode")
			status := stringValue(tunnel, "status")
			fqdn := stringValue(tunnel, "fqdn")
			publicURL := stringValue(tunnel, "publicUrl")
			if publicURL == "" {
				publicURL = stringValue(tunnel, "url")
			}

			if mode != "tunnel" {
				return newCLIError("这是 HTTP 隧道（代理形态）：Hive 直接转发上游，没有客户端，不需要 connect。").
					withHint("用 `hive tunnels get " + id + "` 查看上游地址与自定义请求头；只有客户端隧道（mode=tunnel）可以 connect。")
			}
			if status != "active" {
				message := "隧道当前状态是「" + status + "」，不能连接。"
				if status == "expired" {
					message = "隧道已过期，不能连接。"
				}
				return newCLIError(message).
					withHint("恢复或新建隧道后再连接：`hive tunnels get " + id + "` 查看详情，`hive tunnels create ...` 新建。")
			}

			// Server-side connection facts are printed as-is; missing values are
			// omitted rather than fabricated.
			serverAddr, serverPort := "", 0
			if frpc := objectOf(tunnel["frpc"]); len(frpc) > 0 {
				serverAddr = stringValue(frpc, "serverAddr")
				serverPort = intValue(frpc, "serverPort")
			}

			effectiveHost, effectivePort := localHost, localPort
			if effectiveHost == "" {
				effectiveHost = stringValue(tunnel, "targetHost")
			}
			if effectivePort == 0 {
				effectivePort = intValue(tunnel, "targetPort")
			}
			if effectiveHost == "" || effectivePort == 0 {
				return newCLIError("隧道没有登记本机目标，无法默认连接。").
					withHint("用 --local-host / --local-port 指定本机服务，或 `hive tunnels update` 补齐目标。")
			}

			// Credentials is the audited read; it carries the token the server
			// sealed, plus the exact frpc document the deployment expects. It runs
			// after the local-failure checks so a doomed connect never burns an
			// audited reveal.
			credentialValue, err := a.callAPI(ctx, auth.Client, http.MethodGet, tunnelPath(id, "/credentials"), nil)
			if err != nil {
				return tunnelCredentialError(err, id)
			}
			credentials := objectOf(credentialValue)
			token := strings.TrimSpace(stringValue(credentials, "token"))
			frpcToml := stringValue(credentials, "frpcToml")
			if token == "" || strings.TrimSpace(frpcToml) == "" {
				return newCLIError("凭据响应缺少令牌或 frpc 配置，无法建立隧道。").
					withHint("服务端版本可能过旧；或用 `hive tunnels rotate-token " + id + " --config-out <path> --yes` 重新生成配置。")
			}

			a.info("获取隧道配置成功（本次读取已写服务端审计）；启动内置 frp client…")

			result, runErr := tunnelclient.Run(ctx, tunnelclient.Options{
				Fqdn:          fqdn,
				PublicURL:     publicURL,
				FrpcToml:      frpcToml,
				LocalHost:     localHost,
				LocalPort:     localPort,
				EffectiveHost: effectiveHost,
				EffectivePort: effectivePort,
				ProxyName:     "tunnel-" + id,
				ServerAddr:    serverAddr,
				ServerPort:    serverPort,
				Out:           a.Out,
				LogOut:        a.Err,
				Debug:         a.globalFlags().Debug,
			})
			if runErr != nil {
				return tunnelRunError(runErr, id, effectiveHost, effectivePort)
			}
			if !result.Connected && !noWaitReady {
				// Run only returns without error on ctx cancellation; a cancelled
				// connect before "running" is still a clean operator stop.
				a.warn("隧道在断开前没有进入运行状态；确认 frps 可达与本机服务在监听。")
			}
			return nil
		},
	}
	command.Flags().StringVar(&localHost, "local-host", "", "覆盖本机目标 host（默认用隧道登记值）")
	command.Flags().IntVar(&localPort, "local-port", 0, "覆盖本机目标端口（默认用隧道登记值）")
	// Hidden compatibility knob: tests and scripts that assert the first status
	// line can skip the ready-state warning.
	command.Flags().BoolVar(&noWaitReady, "no-ready-warning", false, "连接结束时不提示未进入运行状态（脚本用）")
	_ = command.Flags().MarkHidden("no-ready-warning")
	return command
}

// tunnelConnectError sharpens the two failures that are specific to `connect`
// before any credential is fetched.
func tunnelConnectError(err error, id string) error {
	var apiErr *apiclient.Error
	if !errors.As(err, &apiErr) {
		return err
	}
	switch apiErr.Status {
	case http.StatusNotFound:
		apiErr.OverrideAction(fmt.Sprintf(
			"隧道不存在或不属于当前账号：`hive tunnels list` 换个 id。"))
	case http.StatusForbidden:
		apiErr.OverrideAction(fmt.Sprintf(
			"当前令牌没有 tunnels:read；`hive auth whoami` 查看账号，或新建含 tunnels:read 的令牌。"))
	}
	return err
}

// tunnelRunError maps frp's reject reasons to human messages. frp reports the
// plugin's reject_reason verbatim, so the mapping keys are the strings the
// tunnel data plane emits (server/internal/edge/tunnel).
func tunnelRunError(err error, id, host string, port int) error {
	message := err.Error()
	lower := strings.ToLower(message)
	switch {
	// Reject reasons first: they can also contain connection-ish words, and a
	// rejected login is actionable while "timeout" is generic.
	case strings.Contains(message, "隧道已停用") || strings.Contains(message, "隧道已失效"):
		return newCLIError("隧道已停用或已失效，服务端拒绝登录。").
			withHint("在控制台/`hive tunnels list` 确认状态；需要继续使用时新建隧道。")
	case strings.Contains(message, "隧道已过期"):
		return newCLIError("隧道已过期，服务端拒绝登录。").
			withHint("`hive tunnels update " + id + " --expires-in 30d --yes` 或新建隧道。")
	case strings.Contains(message, "隧道令牌无效") || strings.Contains(message, "invalid_token"):
		return newCLIError("隧道令牌已失效（可能已轮换）。").
			withHint("重新运行 `hive tunnels connect " + id + "` 会取回最新凭据；若仍失败，用 `hive tunnels rotate-token " + id + " --yes` 轮换。")
	case strings.Contains(message, "账号已停用") || strings.Contains(message, "account_disabled"):
		return newCLIError("账号已停用，隧道登录被拒绝。").
			withHint("联系 Hive 管理员解除账号限制。")
	case strings.Contains(message, "缺少隧道凭据") || strings.Contains(message, "missing_credentials"):
		return newCLIError("服务端拒绝了登录：缺少隧道凭据。").
			withHint("用 `hive tunnels credentials " + id + " --show-token` 检查凭据，或用 `hive tunnels rotate-token " + id + " --config-out <path> --yes` 重新生成。")
	case strings.Contains(message, "未建立隧道") || strings.Contains(lower, "timeout"):
		return newCLIError("连接 frps 超时：网络不可达或 frps 未运行。").
			withHint("确认能访问 options.frps 里的地址与端口，并检查本机防火墙出站规则。")
	case strings.Contains(lower, "connect to server error") || strings.Contains(lower, "login to server failed"):
		return newCLIError("无法连接 frps 服务端：地址/端口不可达或被拒绝。").
			withHint("用 `hive tunnels get " + id + "` 核对 frpc.serverAddr/serverPort，并确认本机可访问该地址。")
	case strings.Contains(message, "本机目标") ||
		(strings.Contains(lower, "connection refused") && strings.Contains(message, fmt.Sprintf("%s:%d", host, port))):
		return newCLIError(fmt.Sprintf("无法连接本机目标 %s:%d。", host, port)).
			withHint(fmt.Sprintf("先启动本机服务，或用 `hive tunnels connect %s --local-port <port>` 指定正确端口。", id))
	case strings.Contains(message, "解析服务端下发的 frpc 配置失败"):
		return newCLIError("服务端下发的 frpc 配置无法解析。").
			withHint("服务端与 CLI 的 frp 版本可能不一致（CLI " + tunnelclient.Version + "）；升级到匹配版本后重试。")
	}
	return err
}

// intValue reads a JSON number field (huma emits numbers for int fields).
func intValue(object map[string]any, key string) int {
	switch value := object[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	}
	return 0
}
