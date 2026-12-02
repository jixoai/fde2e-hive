// Package tunnelclient runs the official frp client in-process so `hive
// tunnels connect` needs no external frpc binary.
//
// Boundaries this package keeps:
//   - the server renders the frpc document; this package never builds a
//     credential or invents routing fields, it only loads what the API returned;
//   - the tunnel token lives in memory only: it is never printed, never written
//     to a file and never passed through argv (--config-out stays in the
//     `credentials`/`rotate-token` commands where the user explicitly asks for
//     an frpc file);
//   - frp is pinned to the same version the deployment runs for frps
//     (deploy/tunnel/docker-compose.frps.yml: fatedier/frps:v0.62.1), so protocol
//     and plugin behaviour cannot drift.
package tunnelclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	frpclient "github.com/fatedier/frp/client"
	frpconfig "github.com/fatedier/frp/pkg/config"
	"github.com/fatedier/frp/pkg/config/v1"
	frplog "github.com/fatedier/frp/pkg/util/log"
	"github.com/fatedier/frp/pkg/util/xlog"
	goliblog "github.com/fatedier/golib/log"
)

// Version is the pinned frp client version. It MUST match the frps image the
// deployment runs.
const Version = "0.62.1"

// Proxy phase strings reported by frp's proxy wrapper (client/proxy).
const (
	phaseNew        = "new"
	phaseWaitStart  = "wait start"
	phaseRunning    = "running"
	phaseStartError = "start error"
	phaseCheckFail  = "check failed"
	phaseClosed     = "closed"
)

// Options describe one tunnel connection attempt.
type Options struct {
	// Fqdn is the tunnel's public host (printed, never used for routing here).
	Fqdn string
	// PublicURL is the server-rendered public address (https:// or tcp://).
	PublicURL string
	// FrpcToml is the server-rendered frpc document; it carries the token.
	FrpcToml string
	// LocalHost/LocalPort override the target recorded on the tunnel. Empty/zero
	// means "use the server value".
	LocalHost string
	LocalPort int
	// EffectiveHost/EffectivePort are what the tunnel will actually dial (the
	// server value, or the override). They are printed; they never change the
	// proxy config beyond LocalHost/LocalPort above.
	EffectiveHost string
	EffectivePort int
	// ProxyName is the frp proxy name the server pinned (tunnel-<id>).
	ProxyName string
	// ServerAddr/ServerPort are printed so the user can see where it dials.
	ServerAddr string
	ServerPort int
	// Out receives user-facing progress lines (stdout).
	Out io.Writer
	// LogOut receives frp's own logs (stderr by default; detail only in --debug).
	LogOut io.Writer
	// Debug raises frp's log level to debug.
	Debug bool
	// StatusInterval is how often the proxy phase is polled (default 2s).
	StatusInterval time.Duration
	// ReadyTimeout bounds the wait for the first "running" phase (default 30s).
	ReadyTimeout time.Duration
}

// Result is the terminal state of a connection.
type Result struct {
	// Connected is true once the proxy reached its running phase at least once.
	Connected bool
	// Reconnects counts observed interrupt → reconnect cycles.
	Reconnects int
}

// Run loads the server-rendered frpc document, applies local target overrides
// and runs the client until ctx is cancelled. A cancelled context returns the
// observed Result and no error: stopping the tunnel is a normal exit.
func Run(ctx context.Context, options Options) (Result, error) {
	if strings.TrimSpace(options.FrpcToml) == "" {
		return Result{}, errors.New("服务端没有返回 frpc 配置，无法建立隧道")
	}
	if options.Out == nil {
		options.Out = os.Stdout
	}
	if options.LogOut == nil {
		options.LogOut = io.Discard
	}
	if options.StatusInterval <= 0 {
		options.StatusInterval = 2 * time.Second
	}
	if options.ReadyTimeout <= 0 {
		options.ReadyTimeout = 30 * time.Second
	}

	common, proxyCfgs, err := loadClientConfig(options.FrpcToml)
	if err != nil {
		return Result{}, err
	}
	if len(proxyCfgs) != 1 {
		return Result{}, fmt.Errorf("frpc 配置含 %d 个 proxies；一个隧道只允许一个", len(proxyCfgs))
	}
	if err := applyLocalOverride(proxyCfgs[0], options.LocalHost, options.LocalPort); err != nil {
		return Result{}, err
	}

	// frp's own logger writes to LogOut; the CLI's status lines stay on Out.
	// frp wraps golib's logger, whose output is configured via WithOutput on a
	// fresh Logger (InitLogger would force a rotating file/console writer).
	level := "warn"
	if options.Debug {
		level = "debug"
	}
	logLevel, _ := goliblog.ParseLevel(level)
	goliblog.DefaultLogger = goliblog.New(
		goliblog.WithOutput(options.LogOut),
		goliblog.WithLevel(logLevel),
		goliblog.WithCaller(false),
	)
	frplog.Logger = goliblog.DefaultLogger

	service, err := frpclient.NewService(frpclient.ServiceOptions{
		Common:    common,
		ProxyCfgs: proxyCfgs,
	})
	if err != nil {
		return Result{}, fmt.Errorf("初始化 frp 客户端失败：%w", err)
	}

	printStart(options)

	runCtx, cancel := context.WithCancel(xlog.NewContext(ctx, xlog.New()))
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- service.Run(runCtx) }()
	defer service.GracefulClose(time.Second)

	result, waitErr := waitForRunning(runCtx, service, options, runDone)
	if waitErr != nil {
		// A rejected login (rotated token, revoked/expired tunnel, disabled
		// account) makes frp's first login fail hard, so Run already returned
		// the plugin's reject reason; the wait loop surfaces it instead of a
		// generic timeout. Cancelling here only covers the ready-timeout case,
		// where frp would otherwise keep retrying forever.
		cancel()
		select {
		case <-runDone:
		case <-time.After(10 * time.Second):
		}
		return result, waitErr
	}
	cancel()
	select {
	case <-runDone:
	case <-time.After(10 * time.Second):
		return result, errors.New("frp 客户端在超时内未停止，请重试")
	}
	return result, nil
}

// loadClientConfig parses the server-rendered document with frp's own loader,
// so the CLI cannot drift from the frpc schema.
func loadClientConfig(document string) (*v1.ClientCommonConfig, []v1.ProxyConfigurer, error) {
	var parsed v1.ClientConfig
	if err := frpconfig.LoadConfigure([]byte(document), &parsed, false); err != nil {
		return nil, nil, fmt.Errorf("解析服务端下发的 frpc 配置失败：%w", err)
	}
	common := &parsed.ClientCommonConfig
	common.Complete()
	proxies := make([]v1.ProxyConfigurer, 0, len(parsed.Proxies))
	for _, proxy := range parsed.Proxies {
		proxy.Complete(common.User)
		proxies = append(proxies, proxy.ProxyConfigurer)
	}
	if len(proxies) == 0 {
		return nil, nil, errors.New("frpc 配置里没有 [[proxies]]：服务端渲染异常")
	}
	return common, proxies, nil
}

// applyLocalOverride rewrites the local dial target. The server's target stays
// authoritative unless the user explicitly overrides it.
func applyLocalOverride(proxy v1.ProxyConfigurer, host string, port int) error {
	base := proxy.GetBaseConfig()
	if base == nil {
		return errors.New("frpc 配置缺少 proxy 基础字段")
	}
	if host = strings.TrimSpace(host); host != "" {
		base.LocalIP = host
	}
	if port != 0 {
		if port < 1 || port > 65535 {
			return fmt.Errorf("--local-port 必须在 1-65535 之间（收到 %d）", port)
		}
		base.LocalPort = port
	}
	return nil
}

// waitForRunning polls frp's own StatusExporter and reports phase transitions,
// so disconnect/reconnect is visible without mirroring frp logs.
func waitForRunning(ctx context.Context, service *frpclient.Service, options Options, runDone <-chan error) (Result, error) {
	ticker := time.NewTicker(options.StatusInterval)
	defer ticker.Stop()
	ready := time.NewTimer(options.ReadyTimeout)
	defer ready.Stop()

	result := Result{}
	state := ""
	lastErr := ""
	for {
		select {
		case <-ctx.Done():
			fmt.Fprintln(options.Out, "已断开。")
			return result, nil
		case runErr := <-runDone:
			// A concurrent Ctrl-C can make both channels ready; the operator
			// stop always wins, so it never surfaces as an frp failure.
			if ctx.Err() != nil {
				fmt.Fprintln(options.Out, "已断开。")
				return result, nil
			}
			// frp exited on its own: a hard login rejection (the first-login
			// failure path) or an unrecoverable control error. Return the real
			// reason so the command can map it to a human message.
			if runErr == nil {
				runErr = errors.New("frp 客户端已退出")
			}
			return result, fmt.Errorf("frp 登录失败：%w", runErr)
		case <-ready.C:
			if state != phaseRunning {
				return result, fmt.Errorf("在 %s 内未建立隧道（当前状态：%s）",
					options.ReadyTimeout, phaseLabel(state))
			}
		case <-ticker.C:
			phase, detail := proxyPhase(service, options.ProxyName)
			if phase == state {
				continue
			}
			switch phase {
			case phaseRunning:
				if result.Connected {
					result.Reconnects++
					fmt.Fprintln(options.Out, "已重新连接。")
				}
				fmt.Fprintf(options.Out, "已连接：%s\n", options.PublicURL)
				result.Connected = true
			case phaseStartError:
				if detail != "" && detail != lastErr {
					lastErr = detail
					fmt.Fprintf(options.Out, "连接未建立（%s）：%s\n", phaseLabel(phase), detail)
				}
			case phaseWaitStart, phaseNew, phaseCheckFail:
				if state == phaseRunning {
					fmt.Fprintln(options.Out, "连接中断，正在重连…")
				}
			}
			state = phase
		}
	}
}

func proxyPhase(service *frpclient.Service, proxyName string) (string, string) {
	status, ok := service.StatusExporter().GetProxyStatus(proxyName)
	if !ok || status == nil {
		return "", ""
	}
	return status.Phase, strings.TrimSpace(status.Err)
}

func printStart(options Options) {
	fmt.Fprintf(options.Out, "隧道 %s\n", options.Fqdn)
	if options.PublicURL != "" {
		fmt.Fprintf(options.Out, "  公网地址  %s\n", options.PublicURL)
	}
	effectiveHost := options.EffectiveHost
	effectivePort := options.EffectivePort
	if effectiveHost == "" && options.LocalHost != "" {
		effectiveHost = options.LocalHost
	}
	if effectivePort == 0 && options.LocalPort > 0 {
		effectivePort = options.LocalPort
	}
	if effectiveHost != "" || effectivePort > 0 {
		fmt.Fprintf(options.Out, "  本地目标  %s:%d\n", effectiveHost, effectivePort)
	}
	if options.ServerAddr != "" {
		fmt.Fprintf(options.Out, "  客户端    hive 内置 frp client v%s → %s:%d\n",
			Version, options.ServerAddr, options.ServerPort)
	}
	fmt.Fprintln(options.Out, "  状态      连接中（Ctrl-C 断开）")
}

func phaseLabel(phase string) string {
	switch phase {
	case "":
		return "等待登录"
	case phaseNew:
		return "初始化"
	case phaseWaitStart:
		return "注册代理"
	case phaseRunning:
		return "运行中"
	case phaseStartError:
		return "代理启动失败"
	case phaseCheckFail:
		return "健康检查失败"
	case phaseClosed:
		return "已关闭"
	default:
		return phase
	}
}
