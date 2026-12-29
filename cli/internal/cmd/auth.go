package cmd

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/credentials"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
	"github.com/jixoai/fde2e-hive/cli/internal/pkce"
)

const (
	loginTimeoutDefault = 120 * time.Second
	loginTimeoutMax     = 10 * time.Minute
	deviceNameMaxRunes  = 64
	maxCallbackCode     = 4096
)

func newAuthCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "auth",
		Short: "登录、登出与账号信息",
	}
	command.AddCommand(newLoginCommand(a), newLogoutCommand(a), newWhoamiCommand(a))
	return command
}

type loginOptions struct {
	tokenStdin   bool
	noBrowser    bool
	timeout      time.Duration
	callbackPort int
	deviceName   string
}

func newLoginCommand(a *App) *cobra.Command {
	options := &loginOptions{}
	command := &cobra.Command{
		Use:   "login",
		Short: "浏览器授权登录（FDE2E 统一登录中心，本机回环 + PKCE S256）",
		Long: `浏览器授权登录（登录 FDE2E）。

CLI 在本机 127.0.0.1 随机端口启动回环监听，生成 state 与 PKCE S256，
打开 <accounts-origin>/cli/authorize（默认 https://accounts.fde2e.com，
即 FDE2E 统一登录中心；可用 --accounts-origin / HIVE_ACCOUNTS_ORIGIN /
ACCOUNTS_ORIGIN 或 profile 的 accounts_origin 覆盖）；浏览器批准后回跳一次性
code，CLI 用 code + codeVerifier 调 <accounts-origin> POST /api/cli/token
换取令牌，随后以 <origin> 的 GET /api/auth/me 校验并写入系统凭据存储
（不可用时回退 ~/.hive/credentials.json，0600）。之后所有业务 API 请求仍发往
<origin>（默认 https://hive.fde2e.com）并携带 Bearer 令牌。

CI / 无浏览器环境可用 --token-stdin 从标准输入读取令牌；完全避免系统钥匙串
（例如 macOS 无 TTY 时的授权弹窗）可设 HIVE_CREDENTIAL_STORE=file。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runLogin(cmd.Context(), options)
		},
	}
	flags := command.Flags()
	flags.BoolVar(&options.tokenStdin, "token-stdin", false, "从 stdin 读取令牌（CI 兜底，不打开浏览器）")
	flags.BoolVar(&options.noBrowser, "no-browser", false, "不自动打开浏览器，只打印授权 URL")
	flags.DurationVar(&options.timeout, "timeout", loginTimeoutDefault, "等待浏览器授权的超时（例如 2m）")
	flags.IntVar(&options.callbackPort, "callback-port", 0, "回环回调端口（0 = 随机；占用时回退随机）")
	flags.StringVar(&options.deviceName, "device-name", "", "设备展示名（默认取主机名，最多 64 字符）")
	return command
}

func (a *App) runLogin(ctx context.Context, options *loginOptions) error {
	if options.timeout <= 0 || options.timeout > loginTimeoutMax {
		return newUsageError(fmt.Sprintf("--timeout 必须在 0 到 %s 之间", loginTimeoutMax))
	}
	if options.callbackPort < 0 || options.callbackPort > 65535 {
		return newUsageError("--callback-port 必须在 0-65535 之间")
	}
	r, err := a.resolve()
	if err != nil {
		return err
	}
	if options.tokenStdin {
		return a.loginWithToken(ctx, r)
	}

	verifier, challenge, state, err := pkce.NewPair(a.Rand)
	if err != nil {
		return newCLIError(err.Error())
	}
	listener, port, err := listenLoopback(options.callbackPort, a)
	if err != nil {
		return err
	}
	server, outcomes := startCallbackServer(listener, state)
	defer func() { _ = server.Close() }()

	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	deviceName := resolveDeviceName(options.deviceName)
	authorizeURL, err := buildAuthorizeURL(r.AccountsOrigin, state, challenge, redirectURI, deviceName)
	if err != nil {
		return newCLIError(err.Error())
	}

	a.info("在浏览器中打开以下地址完成授权：\n  %s", authorizeURL)
	if !options.noBrowser && a.OpenBrowser != nil {
		if openErr := a.OpenBrowser(authorizeURL); openErr != nil {
			a.warn("无法自动打开浏览器（%v）；请手动访问上面的地址。", openErr)
		}
	}
	a.info("等待浏览器授权（超时 %s）…", options.timeout.String())

	code, err := waitForAuthorization(ctx, outcomes, server, options.timeout)
	if err != nil {
		return err
	}

	exchangePayload, _ := json.Marshal(map[string]string{
		"code":         code,
		"codeVerifier": verifier,
	})
	exchangeClient := a.apiClientAt(r, r.AccountsOrigin, "")
	response, err := exchangeClient.Do(ctx, apiclient.Request{
		Method: http.MethodPost,
		Path:   "/api/cli/token",
		Body:   exchangePayload,
	})
	if err != nil {
		return err
	}
	var exchanged struct {
		Token     string   `json:"token"`
		TokenID   string   `json:"tokenId"`
		Name      string   `json:"name"`
		Scopes    []string `json:"scopes"`
		ExpiresAt string   `json:"expiresAt"`
	}
	if err := output.Decode(response.Body, &exchanged); err != nil {
		return newCLIError("解析令牌兑换响应失败：" + err.Error())
	}
	if strings.TrimSpace(exchanged.Token) == "" {
		return newCLIError("令牌兑换失败：服务端未返回 token").
			withHint("确认后端 /api/cli/token 已上线，且 accounts origin 指向正确的 FDE2E 登录中心。")
	}

	tokenClient := a.apiClient(r, exchanged.Token)
	me, err := a.fetchMe(ctx, tokenClient)
	if err != nil {
		return err
	}

	now := time.Now()
	if a.Now != nil {
		now = a.Now()
	}
	credential := credentials.Credential{
		Token:     exchanged.Token,
		TokenID:   exchanged.TokenID,
		Name:      exchanged.Name,
		Scopes:    exchanged.Scopes,
		ExpiresAt: exchanged.ExpiresAt,
		Origin:    r.Origin,
		CreatedAt: now.UTC().Format(time.RFC3339),
	}
	store, err := a.credentialStore()
	if err != nil {
		return newCLIError(err.Error())
	}
	if err := store.Set(r.Profile, credential); err != nil {
		return newCLIError("保存凭据失败：" + err.Error()).
			withHint("检查系统凭据存储或 ~/.hive/credentials.json 的权限。")
	}

	a.info("登录成功（profile: %s, accounts: %s, origin: %s）", r.Profile, r.AccountsOrigin, r.Origin)
	if me.MustChangePassword {
		a.warn("该账号仍需修改初始密码；部分命令可能被服务端拒绝。")
	}
	return a.writeWhoami(r, me, &credential)
}

func (a *App) loginWithToken(ctx context.Context, r *resolved) error {
	scanner := bufio.NewScanner(a.In)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return newCLIError("读取 stdin 失败：" + err.Error())
		}
		return newUsageError("未从 stdin 读到令牌").
			withHint("用法：printf '%s' \"$HIVE_TOKEN\" | hive auth login --token-stdin")
	}
	token := strings.TrimSpace(scanner.Text())
	if token == "" {
		return newUsageError("stdin 中的令牌为空").
			withHint("用法：printf '%s' \"$HIVE_TOKEN\" | hive auth login --token-stdin")
	}

	client := a.apiClient(r, token)
	me, err := a.fetchMe(ctx, client)
	if err != nil {
		return err
	}

	now := time.Now()
	if a.Now != nil {
		now = a.Now()
	}
	credential := credentials.Credential{
		Token:     token,
		Origin:    r.Origin,
		CreatedAt: now.UTC().Format(time.RFC3339),
	}
	store, err := a.credentialStore()
	if err != nil {
		return newCLIError(err.Error())
	}
	if err := store.Set(r.Profile, credential); err != nil {
		return newCLIError("保存凭据失败：" + err.Error())
	}
	a.info("登录成功（profile: %s, origin: %s；来源：stdin 令牌）", r.Profile, r.Origin)
	a.warn("手动令牌没有令牌 id，`hive auth logout` 只能清除本地凭据；如需吊销请在网页端操作。")
	return a.writeWhoami(r, me, &credential)
}

func newLogoutCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "吊销本机令牌并清除本地凭据",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runLogout(cmd.Context())
		},
	}
}

func (a *App) runLogout(ctx context.Context) error {
	r, err := a.resolve()
	if err != nil {
		return err
	}
	store, err := a.credentialStore()
	if err != nil {
		return newCLIError(err.Error())
	}
	credential, found, err := store.Get(r.Profile)
	if err != nil {
		return newCLIError("读取凭据失败：" + err.Error())
	}
	if !found {
		a.info("本地无凭据（已是登出状态）。")
		return nil
	}

	if strings.TrimSpace(credential.TokenID) == "" {
		a.warn("本地凭据没有令牌 id（例如手动导入），仅清除本地；如需吊销请在网页端操作。")
	} else if storedOrigin := strings.TrimRight(credential.Origin, "/"); storedOrigin != "" && storedOrigin != r.Origin {
		a.warn("本地凭据属于 %s，与当前 origin %s 不一致；跳过服务端吊销，仅清除本地。", storedOrigin, r.Origin)
	} else {
		client := a.apiClient(r, credential.Token)
		path := "/api/tokens/" + url.PathEscape(credential.TokenID)
		if _, err := client.Do(ctx, apiclient.Request{Method: http.MethodDelete, Path: path}); err != nil {
			a.warn("服务端令牌吊销未完成（本地凭据仍会删除）：%v", err)
		} else {
			a.info("服务端令牌已吊销。")
		}
	}

	if err := store.Delete(r.Profile); err != nil {
		return newCLIError("删除本地凭据失败：" + err.Error())
	}
	a.info("已退出登录（本地凭据已删除）。")
	return nil
}

func newWhoamiCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "显示当前登录账号、角色与能力摘要",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			me, err := a.fetchMe(cmd.Context(), auth.Client)
			if err != nil {
				return err
			}
			return a.writeWhoami(auth.Resolved, me, &auth.Credential)
		},
	}
}

// meResponse mirrors GET /api/auth/me (only the fields the CLI displays).
type meResponse struct {
	Account struct {
		ID             string `json:"id"`
		Username       string `json:"username"`
		DisplayName    string `json:"displayName"`
		Email          string `json:"email"`
		Role           string `json:"role"`
		RoleLabel      string `json:"roleLabel"`
		Realm          string `json:"realm"`
		RealmLabel     string `json:"realmLabel"`
		ActorKind      string `json:"actorKind"`
		ActorKindLabel string `json:"actorKindLabel"`
		Status         string `json:"status"`
		StatusLabel    string `json:"statusLabel"`
		CreatedAt      string `json:"createdAt"`
	} `json:"account"`
	Capabilities []struct {
		Slug       string `json:"slug"`
		Capability string `json:"capability"`
	} `json:"capabilities"`
	MustChangePassword bool `json:"mustChangePassword"`
}

func (a *App) fetchMe(ctx context.Context, client *apiclient.Client) (*meResponse, error) {
	response, err := client.Do(ctx, apiclient.Request{Method: http.MethodGet, Path: "/api/auth/me"})
	if err != nil {
		return nil, err
	}
	var payload meResponse
	if err := output.Decode(response.Body, &payload); err != nil {
		return nil, newCLIError("解析 /api/auth/me 响应失败：" + err.Error())
	}
	if strings.TrimSpace(payload.Account.Username) == "" {
		return nil, newCLIError("/api/auth/me 响应缺少 account.username").
			withHint("确认 origin 指向的是 FDE2E Hive 部署。")
	}
	return &payload, nil
}

type whoamiSnapshot struct {
	Profile            string          `json:"profile"`
	Origin             string          `json:"origin"`
	Account            accountSnapshot `json:"account"`
	Capabilities       []string        `json:"capabilities"`
	MustChangePassword bool            `json:"mustChangePassword"`
	Token              *tokenSnapshot  `json:"token"`
}

type accountSnapshot struct {
	ID             string `json:"id"`
	Username       string `json:"username"`
	DisplayName    string `json:"displayName"`
	Email          string `json:"email,omitempty"`
	Role           string `json:"role"`
	RoleLabel      string `json:"roleLabel,omitempty"`
	Realm          string `json:"realm"`
	RealmLabel     string `json:"realmLabel,omitempty"`
	ActorKind      string `json:"actorKind"`
	ActorKindLabel string `json:"actorKindLabel,omitempty"`
	Status         string `json:"status"`
	StatusLabel    string `json:"statusLabel,omitempty"`
	CreatedAt      string `json:"createdAt,omitempty"`
}

type tokenSnapshot struct {
	ID        string   `json:"id,omitempty"`
	Name      string   `json:"name,omitempty"`
	Scopes    []string `json:"scopes,omitempty"`
	ExpiresAt string   `json:"expiresAt,omitempty"`
}

func buildWhoamiSnapshot(r *resolved, me *meResponse, credential *credentials.Credential) whoamiSnapshot {
	capabilities := make([]string, 0, len(me.Capabilities))
	for _, capability := range me.Capabilities {
		slug := capability.Slug
		if slug == "" {
			slug = capability.Capability
		}
		if slug != "" {
			capabilities = append(capabilities, slug)
		}
	}
	sort.Strings(capabilities)

	snapshot := whoamiSnapshot{
		Profile: r.Profile,
		Origin:  r.Origin,
		Account: accountSnapshot{
			ID:             me.Account.ID,
			Username:       me.Account.Username,
			DisplayName:    me.Account.DisplayName,
			Email:          me.Account.Email,
			Role:           me.Account.Role,
			RoleLabel:      me.Account.RoleLabel,
			Realm:          me.Account.Realm,
			RealmLabel:     me.Account.RealmLabel,
			ActorKind:      me.Account.ActorKind,
			ActorKindLabel: me.Account.ActorKindLabel,
			Status:         me.Account.Status,
			StatusLabel:    me.Account.StatusLabel,
			CreatedAt:      me.Account.CreatedAt,
		},
		Capabilities:       capabilities,
		MustChangePassword: me.MustChangePassword,
	}
	if credential != nil {
		if credential.TokenID != "" || credential.Name != "" || len(credential.Scopes) > 0 || credential.ExpiresAt != "" {
			snapshot.Token = &tokenSnapshot{
				ID:        credential.TokenID,
				Name:      credential.Name,
				Scopes:    credential.Scopes,
				ExpiresAt: credential.ExpiresAt,
			}
		}
	}
	return snapshot
}

// writeWhoami renders the snapshot. announceToStderr is true for `auth whoami`
// so a successful call still tells interactive users where they are logged in;
// human output already carries that context, so it stays quiet for JSON/YAML.
func (a *App) writeWhoami(r *resolved, me *meResponse, credential *credentials.Credential) error {
	snapshot := buildWhoamiSnapshot(r, me, credential)
	format, err := a.resolveOutput(r, "table")
	if err != nil {
		return err
	}
	switch format {
	case "json":
		return output.JSON(a.Out, snapshot)
	case "yaml":
		return output.YAML(a.Out, snapshot)
	case "table":
		account := snapshot.Account
		display := account.DisplayName
		if display == "" {
			display = account.Username
		}
		fmt.Fprintf(a.Out, "Profile: %s\n", snapshot.Profile)
		fmt.Fprintf(a.Out, "Origin: %s\n", snapshot.Origin)
		fmt.Fprintf(a.Out, "账号: %s（%s）\n", account.Username, display)
		fmt.Fprintf(a.Out, "角色: %s（%s）\n", labelOr(account.RoleLabel, account.Role), account.Role)
		fmt.Fprintf(a.Out, "Realm: %s（%s）\n", labelOr(account.RealmLabel, account.Realm), account.Realm)
		fmt.Fprintf(a.Out, "主体: %s（%s）\n", labelOr(account.ActorKindLabel, account.ActorKind), account.ActorKind)
		fmt.Fprintf(a.Out, "状态: %s（%s）\n", labelOr(account.StatusLabel, account.Status), account.Status)
		if len(snapshot.Capabilities) == 0 {
			fmt.Fprintln(a.Out, "能力: -")
		} else {
			fmt.Fprintf(a.Out, "能力: %s\n", strings.Join(snapshot.Capabilities, ", "))
		}
		if snapshot.Token != nil {
			name := labelOr(snapshot.Token.Name, "-")
			if snapshot.Token.ExpiresAt != "" {
				fmt.Fprintf(a.Out, "令牌: %s（到期 %s）\n", name, snapshot.Token.ExpiresAt)
			} else {
				fmt.Fprintf(a.Out, "令牌: %s\n", name)
			}
		} else {
			fmt.Fprintln(a.Out, "令牌: -")
		}
		if snapshot.MustChangePassword {
			fmt.Fprintln(a.Out, "注意: 首次登录须先修改初始密码")
		}
		return nil
	default:
		return newUsageError(fmt.Sprintf("输出格式只能是 table、json 或 yaml：%q", format))
	}
}

func labelOr(label, fallback string) string {
	if strings.TrimSpace(label) != "" {
		return label
	}
	if strings.TrimSpace(fallback) != "" {
		return fallback
	}
	return "-"
}

// listenLoopback opens 127.0.0.1:port. A requested port that is busy falls back
// to a random port with a warning (the redirect URI is sent to the server only
// after the listener is bound, so this is safe).
func listenLoopback(requested int, a *App) (net.Listener, int, error) {
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", requested))
	if err != nil && requested != 0 {
		a.warn("回调端口 %d 不可用（%v）；改用随机端口。", requested, err)
		listener, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		return nil, 0, newCLIError("无法监听本机回环端口：" + err.Error()).
			withHint("检查本机防火墙或端口占用后重试。")
	}
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		return nil, 0, newCLIError("无法确定回环监听端口")
	}
	return listener, address.Port, nil
}

type callbackOutcome struct {
	code string
	err  error
}

func startCallbackServer(listener net.Listener, expectedState string) (*http.Server, <-chan callbackOutcome) {
	outcomes := make(chan callbackOutcome, 1)
	handler := http.NewServeMux()
	handler.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = w.Write([]byte(callbackPage("授权失败", "只接受 GET 回调。")))
			return
		}
		query := r.URL.Query()
		state := query.Get("state")
		if subtle.ConstantTimeCompare([]byte(state), []byte(expectedState)) != 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(callbackPage("授权失败", "state 校验失败，请回到终端重新登录。")))
			writeCallbackOutcome(outcomes, callbackOutcome{err: newCLIError(
				"state 校验失败：回调请求与本次登录不匹配（已拒绝落盘）").
				withHint("重新运行 `hive auth login`。")})
			return
		}
		if errorCode := query.Get("error"); errorCode != "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(callbackPage("授权已取消", "浏览器拒绝了本次授权，可以关闭本页。")))
			writeCallbackOutcome(outcomes, callbackOutcome{err: newCLIError(
				fmt.Sprintf("授权被拒绝（%s）", errorCode)).
				withHint("如非本人操作，请忽略；必要时重新运行 `hive auth login`。")})
			return
		}
		code := query.Get("code")
		if code == "" || len(code) > maxCallbackCode {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(callbackPage("授权失败", "回调缺少 code，请回到终端重新登录。")))
			writeCallbackOutcome(outcomes, callbackOutcome{err: newCLIError("回调缺少有效的 code 参数")})
			return
		}
		_, _ = w.Write([]byte(callbackPage("授权成功", "请返回终端（本页可以关闭）。")))
		writeCallbackOutcome(outcomes, callbackOutcome{code: code})
	})

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = server.Serve(listener)
	}()
	return server, outcomes
}

func writeCallbackOutcome(outcomes chan<- callbackOutcome, outcome callbackOutcome) {
	select {
	case outcomes <- outcome:
	default:
	}
}

func waitForAuthorization(ctx context.Context, outcomes <-chan callbackOutcome, server *http.Server, timeout time.Duration) (string, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case outcome := <-outcomes:
		stopCallbackServer(server)
		if outcome.err != nil {
			return "", outcome.err
		}
		return outcome.code, nil
	case <-timer.C:
		stopCallbackServer(server)
		return "", newCLIError(fmt.Sprintf("等待授权超时（%s）", timeout.String())).
			withHint("重试 `hive auth login`，或在 CI 中使用 `hive auth login --token-stdin`。")
	case <-ctx.Done():
		stopCallbackServer(server)
		return "", ctx.Err()
	}
}

// stopCallbackServer gives the handler a bounded moment to flush its HTML
// response before the listener is closed.
func stopCallbackServer(server *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = server.Shutdown(ctx)
}

func buildAuthorizeURL(origin, state, challenge, redirectURI, deviceName string) (string, error) {
	base := strings.TrimRight(origin, "/") + "/cli/authorize"
	parsed, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("构造授权地址失败：%w", err)
	}
	query := parsed.Query()
	query.Set("state", state)
	query.Set("code_challenge", challenge)
	query.Set("method", "S256")
	query.Set("redirect_uri", redirectURI)
	if deviceName != "" {
		query.Set("device_name", deviceName)
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func resolveDeviceName(flagValue string) string {
	name := strings.TrimSpace(flagValue)
	if name == "" {
		if hostname, err := hostnameForDevice(); err == nil {
			name = strings.TrimSpace(hostname)
		}
	}
	if name == "" {
		name = "local"
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	if utf8.RuneCountInString(name) > deviceNameMaxRunes {
		name = string([]rune(name)[:deviceNameMaxRunes])
	}
	if name == "" {
		return "local"
	}
	return name
}

// hostnameForDevice is a variable so tests can pin the device name.
var hostnameForDevice = os.Hostname

func callbackPage(title, message string) string {
	return "<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\">" +
		"<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">" +
		"<title>" + html.EscapeString(title) + "</title></head>" +
		"<body style=\"font-family:system-ui,-apple-system,sans-serif;max-width:32rem;margin:12vh auto;padding:0 1.5rem;color:#111\">" +
		"<h1 style=\"font-size:1.5rem\">" + html.EscapeString(title) + "</h1>" +
		"<p style=\"color:#444;line-height:1.7\">" + html.EscapeString(message) + "</p>" +
		"</body></html>"
}

// openBrowser launches the platform browser. Failure is non-fatal; the caller
// has already printed the URL.
func openBrowser(target string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", target)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		command = exec.Command("xdg-open", target)
	}
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}
