package cmd

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// WebRTC self-service and health commands (phase 2, 2026-11-14).
//
// ice returns live TURN credentials: the plaintext credential never goes to
// stdout (which may be piped into logs); it goes to stderr or a 0600 file via
// --out. Everything else is metadata.

func newWebrtcCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "webrtc",
		Short: "WebRTC / TURN 自助（凭证、用量、吊销）",
	}
	command.AddCommand(newWebrtcIceCommand(a))
	command.AddCommand(newWebrtcUsageCommand(a))
	command.AddCommand(newWebrtcRevokeCommand(a))
	return command
}

func newWebrtcIceCommand(a *App) *cobra.Command {
	var (
		outPath string
	)
	command := &cobra.Command{
		Use:   "ice",
		Short: "获取 TURN 凭证与 ICE 配置（GET /api/webrtc/ice）",
		Long: `领取当前账号的 TURN 凭证。

凭证默认长期有效（服务端签发到固定远期），带宽是唯一限制——没有每日签发次数或并发
上限。明文凭证不打印到 stdout：默认写 stderr，或用 --out <path> 写入 0600 文件。
需要 turn:read 能力；缺失时服务端返回 403，CLI 原文透出。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(outPath) != "" {
				if err := validateSecretPath(outPath); err != nil {
					return err
				}
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/webrtc/ice", nil)
			if err != nil {
				return err
			}
			payload := objectOf(value)
			quota := objectOf(payload["quota"])
			servers, _ := payload["iceServers"].([]any)

			if err := a.renderValue(auth.Resolved, value, "table", func() error {
				rows := make([][2]string, 0, 8)
				rows = append(rows,
					[2]string{"MODE", output.Field(payload, "mode")},
					[2]string{"EXPIRES", output.Field(payload, "expiresAt")},
					[2]string{"BANDWIDTH", output.Field(quota, "bandwidthKbps") + " kbps"},
					[2]string{"ACCOUNT-LIMIT", output.Field(quota, "accountBandwidthKbps") + " kbps"},
					[2]string{"AVAILABLE", output.Field(quota, "availableKbps") + " kbps"},
					[2]string{"ACTIVE-CREDS", output.Field(quota, "activeCredentials")},
				)
				for index, raw := range servers {
					server := objectOf(raw)
					urls, _ := server["urls"].([]any)
					parts := make([]string, 0, len(urls))
					for _, u := range urls {
						if text, ok := u.(string); ok {
							parts = append(parts, text)
						}
					}
					rows = append(rows, [2]string{
						fmt.Sprintf("ICE-%d", index+1),
						strings.Join(parts, " , "),
					})
				}
				return writeDetailTable(a.Out, rows)
			}); err != nil {
				return err
			}

			// Extract the TURN username/credential without printing the whole
			// JSON (which would land in shell history/logs).
			username, credential := "", ""
			for _, raw := range servers {
				server := objectOf(raw)
				if user := stringValue(server, "username"); user != "" {
					username = user
					credential = stringValue(server, "credential")
					break
				}
			}
			if username == "" {
				a.warn("响应中没有 TURN 凭证（可能只下发了 STUN）。")
				return nil
			}
			secret := fmt.Sprintf("username=%s\ncredential=%s\n", username, credential)
			return a.emitOneTimeSecret(strings.TrimRight(secret, "\n"), outPath, "TURN 凭证")
		},
	}
	command.Flags().StringVar(&outPath, "out", "", "把 TURN 凭证写入该路径（0600，不打印内容）")
	return command
}

func newWebrtcUsageCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "usage",
		Short: "TURN 用量（GET /api/webrtc/usage）",
		Long:  "查看当前 TURN 预留带宽与有效凭据数；口径与 `hive endpoints bandwidth` 共用同一账号池。",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/webrtc/usage", nil)
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				payload := objectOf(value)
				active := objectOf(payload["activeCredential"])
				return writeDetailTable(a.Out, [][2]string{
					{"TURN-BANDWIDTH", output.Field(payload, "bandwidthKbps") + " kbps"},
					{"ACCOUNT-LIMIT", output.Field(payload, "accountBandwidthKbps") + " kbps"},
					{"FIXED-ALLOCATED", output.Field(payload, "allocatedKbps") + " kbps"},
					{"AVAILABLE", output.Field(payload, "availableKbps") + " kbps"},
					{"ACTIVE-CREDS", output.Field(payload, "activeCredentials")},
					{"CRED-USERNAME", output.Field(active, "username")},
					{"CRED-CREATED", output.Field(active, "createdAt")},
					{"CRED-EXPIRES", output.Field(active, "expiresAt")},
				})
			})
		},
	}
}

func newWebrtcRevokeCommand(a *App) *cobra.Command {
	var yes bool
	command := &cobra.Command{
		Use:   "revoke",
		Short: "吊销本人全部 TURN 凭证（POST /api/webrtc/credentials/revoke）",
		Long: "吊销当前账号所有有效 TURN 凭证，即时关闭存量 allocation。\n\n" +
			"不可撤销：需要继续使用时重新 `hive webrtc ice` 领取。\n" +
			"已无有效凭据时返回 revoked=0（幂等，不报错）。",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			plan := "吊销本人全部 TURN 凭证\n正在进行的 WebRTC 通话会中断；需要时重新领取。"
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/webrtc/credentials/revoke", map[string]any{})
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, value, "table", func() error {
				payload := objectOf(value)
				if output.Field(payload, "revoked") == "0" {
					fmt.Fprintln(a.Out, "此前已无有效 TURN 凭证（revoked=0）。")
					return nil
				}
				fmt.Fprintf(a.Out, "已吊销 %s 个 TURN 凭证。\n", output.Field(payload, "revoked"))
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

// health does not require a stored credential: it is the one command meant to
// diagnose "can I even reach this origin", including before login.
func newHealthCommand(a *App) *cobra.Command {
	var origin string
	command := &cobra.Command{
		Use:   "health [--origin <url>]",
		Short: "探活 Hive 服务（GET /healthz，无需登录）",
		Long: `探测 origin 的 /healthz 与 /v1/healthz（readyz）。

不读取、不发送任何凭据：未登录也能用，适合排障与 CI 前置检查。
退出码：两者都 200 才是 0；任一失败返回 1 并说明是哪一段。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.resolve()
			if err != nil {
				return err
			}
			target := strings.TrimRight(r.Origin, "/")
			if trimmed := strings.TrimSpace(origin); trimmed != "" {
				target = strings.TrimRight(trimmed, "/")
			}
			if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
				return newUsageError("--origin 必须以 http:// 或 https:// 开头")
			}
			client := apiclient.New(target, "", a.httpClient(r.Timeout), a.userAgent())
			results := make([][2]string, 0, 2)
			failed := false
			for _, path := range []string{"/healthz", "/v1/healthz"} {
				response, err := client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: path})
				if err != nil {
					results = append(results, [2]string{path, "ERROR: " + err.Error()})
					failed = true
					continue
				}
				status := http.StatusText(response.Status)
				if status == "" {
					status = fmt.Sprintf("HTTP %d", response.Status)
				}
				results = append(results, [2]string{path, fmt.Sprintf("%d %s", response.Status, status)})
				if response.Status != http.StatusOK {
					failed = true
				}
			}
			if err := a.renderValue(r, nil, "table", func() error {
				return writeDetailTable(a.Out, results)
			}); err != nil {
				return err
			}
			if failed {
				return newCLIError("健康检查未全部通过").
					withHint("确认 origin 可达、反向代理指向 Hive api；`/healthz` 应返回 200。")
			}
			return nil
		},
	}
	command.Flags().StringVar(&origin, "origin", "", "临时指定 origin（不读取配置）")
	return command
}
