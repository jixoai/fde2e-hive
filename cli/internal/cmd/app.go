package cmd

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/buildinfo"
	"github.com/jixoai/fde2e-hive/cli/internal/config"
	"github.com/jixoai/fde2e-hive/cli/internal/credentials"
)

// exit codes (change hive-cli design §6.5). 1 is the generic runtime failure,
// 2 is a usage error, 130 is SIGINT.
const (
	exitSuccess     = 0
	exitFailure     = 1
	exitUsage       = 2
	exitInterrupted = 130
)

// defaultRequestTimeout applies to API commands when neither the profile nor
// the top-level config sets `timeout`.
const defaultRequestTimeout = 30 * time.Second

// App is one CLI invocation. The exported fields exist for tests; production
// values come from NewApp.
type App struct {
	Version   string
	Commit    string
	BuildDate string

	Out io.Writer
	Err io.Writer
	In  io.Reader

	Getenv  func(string) string
	HomeDir func() (string, error)
	Ctx     context.Context

	// HTTPClient overrides the default client (tests use an httptest client).
	HTTPClient *http.Client
	// OpenBrowser is called with the authorization URL. Returning an error is
	// non-fatal: the URL is already printed and the CLI keeps waiting.
	OpenBrowser func(string) error
	// CredStore overrides the default hybrid credential store.
	CredStore credentials.Store
	// Now is the clock used for credential-expiry checks.
	Now func() time.Time
	// IsTerminal overrides stdin terminal detection (tests). Production infers
	// it from In when it is an *os.File.
	IsTerminal func() bool
	// Rand supplies PKCE/state randomness.
	Rand io.Reader

	flags          *globalFlags
	warnedInsecure bool
	lastArgs       []string
}

// NewApp returns an App wired to the real process environment.
func NewApp() *App {
	return &App{
		Version:     buildinfo.Version,
		Commit:      buildinfo.Commit,
		BuildDate:   buildinfo.BuildDate,
		Out:         os.Stdout,
		Err:         os.Stderr,
		In:          os.Stdin,
		Getenv:      os.Getenv,
		HomeDir:     os.UserHomeDir,
		Ctx:         context.Background(),
		OpenBrowser: openBrowser,
		Now:         time.Now,
		Rand:        nil, // crypto/rand.Reader
	}
}

// globalFlags is the bound state of the root persistent flags.
type globalFlags struct {
	Profile        string
	Origin         string
	AccountsOrigin string
	Config         string
	Output         string
	Insecure       bool
	Quiet          bool
	Debug          bool
	DryRun         bool
}

// Run executes args and returns the process exit code.
func (a *App) Run(args []string) int {
	a.lastArgs = append([]string(nil), args...)
	root := a.newRootCommand()
	root.SetArgs(args)
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	root.SetIn(a.In)

	ctx := a.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if err := root.ExecuteContext(ctx); err != nil {
		return a.reportError(err)
	}
	return exitSuccess
}

func (a *App) globalFlags() *globalFlags {
	if a.flags == nil {
		a.flags = &globalFlags{}
	}
	return a.flags
}

func (a *App) env(key string) string {
	if a.Getenv == nil {
		return os.Getenv(key)
	}
	return a.Getenv(key)
}

func (a *App) home() (string, error) {
	if a.HomeDir != nil {
		return a.HomeDir()
	}
	return os.UserHomeDir()
}

func (a *App) configPath() (string, error) {
	if value := strings.TrimSpace(a.globalFlags().Config); value != "" {
		absolute, err := filepath.Abs(value)
		if err != nil {
			return "", fmt.Errorf("解析 --config 路径失败：%w", err)
		}
		return absolute, nil
	}
	home, err := a.home()
	if err != nil {
		return "", fmt.Errorf("无法定位用户主目录：%w", err)
	}
	return config.DefaultPath(home), nil
}

func (a *App) loadConfig() (*config.Config, error) {
	path, err := a.configPath()
	if err != nil {
		return nil, newCLIError(err.Error())
	}
	cfg, err := config.Load(path)
	if err != nil {
		return nil, newCLIError(err.Error()).withHint("检查 `hive config path` 指向的文件，或修正后重试。")
	}
	return cfg, nil
}

func (a *App) credentialStore() (credentials.Store, error) {
	if a.CredStore != nil {
		return a.CredStore, nil
	}
	home, err := a.home()
	if err != nil {
		return nil, fmt.Errorf("无法定位用户主目录：%w", err)
	}
	store, err := credentials.NewFromEnv(home, a.env)
	if err != nil {
		return nil, err
	}
	a.CredStore = store
	return a.CredStore, nil
}

// resolved is the effective configuration for one command invocation.
type resolved struct {
	Profile string
	Origin  string
	// AccountsOrigin is the unified FDE2E login center (accounts domain).
	// `hive auth login` authorizes and exchanges tokens there; business API
	// calls always use Origin.
	AccountsOrigin string
	// Output is empty when no flag/env/config value selected a format.
	Output  string
	Timeout time.Duration
}

func (a *App) resolve() (*resolved, error) {
	cfg, err := a.loadConfig()
	if err != nil {
		return nil, err
	}
	flags := a.globalFlags()
	profile, err := cfg.ResolveProfile(flags.Profile, a.env("HIVE_PROFILE"))
	if err != nil {
		return nil, newCLIError(err.Error()).withHint("检查 `--profile`、`HIVE_PROFILE` 或 config.toml 的 default_profile。")
	}
	origin, err := cfg.ResolveOrigin(profile, flags.Origin, a.env("HIVE_ORIGIN"))
	if err != nil {
		return nil, newCLIError(err.Error()).withHint("检查 `--origin`、`HIVE_ORIGIN` 或 config.toml 的 profiles.<name>.origin。")
	}
	accountsOrigin, err := cfg.ResolveAccountsOrigin(profile, flags.AccountsOrigin, a.env("HIVE_ACCOUNTS_ORIGIN"), a.env("ACCOUNTS_ORIGIN"))
	if err != nil {
		return nil, newCLIError(err.Error()).withHint("检查 `--accounts-origin`、`HIVE_ACCOUNTS_ORIGIN`、`ACCOUNTS_ORIGIN` 或 config.toml 的 profiles.<name>.accounts_origin。")
	}
	output, err := cfg.ResolveOutput(profile, flags.Output, a.env("HIVE_OUTPUT"), "")
	if err != nil {
		return nil, newUsageError(err.Error())
	}
	timeout, err := cfg.ResolveTimeout(profile, defaultRequestTimeout)
	if err != nil {
		return nil, newCLIError(err.Error()).withHint("timeout 使用 Go 时长格式，例如 30s 或 2m。")
	}
	return &resolved{
		Profile:        profile,
		Origin:         origin,
		AccountsOrigin: accountsOrigin,
		Output:         output,
		Timeout:        timeout,
	}, nil
}

func (a *App) resolveOutput(r *resolved, fallback string) (string, error) {
	if r.Output != "" {
		return r.Output, nil
	}
	return fallback, nil
}

func (a *App) httpClient(timeout time.Duration) *http.Client {
	if a.HTTPClient != nil {
		return a.HTTPClient
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if a.globalFlags().Insecure {
		if transport.TLSClientConfig == nil {
			transport.TLSClientConfig = &tls.Config{}
		}
		a.warnInsecure()
		//nolint:gosec // explicit, documented test-only escape hatch
		transport.TLSClientConfig.InsecureSkipVerify = true
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		// Never follow redirects: a bearer token must not be replayed to a
		// different host because of a misconfigured reverse proxy.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func (a *App) warnInsecure() {
	if a.warnedInsecure {
		return
	}
	a.warnedInsecure = true
	fmt.Fprintln(a.Err, "警告：--insecure-skip-verify 已禁用 TLS 证书校验，仅用于测试环境。")
}

// now returns the injected clock or the wall clock.
func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *App) userAgent() string {
	return "hive-cli/" + a.Version
}

// apiClient builds the per-command API caller, applying the global --dry-run
// and --debug switches. Both write to stderr so stdout stays pure data.
func (a *App) apiClient(r *resolved, token string) *apiclient.Client {
	return a.apiClientAt(r, r.Origin, token)
}

// apiClientAt is apiClient bound to an explicit origin. It exists for the
// login flow: authorization and the CLI token exchange go to AccountsOrigin
// (the unified FDE2E login center), while every business API call uses Origin.
func (a *App) apiClientAt(r *resolved, origin, token string) *apiclient.Client {
	client := apiclient.New(origin, token, a.httpClient(r.Timeout), a.userAgent())
	flags := a.globalFlags()
	if flags.DryRun {
		client.DryRun = true
		client.Trace = a.Err
	}
	if flags.Debug {
		client.Debug = true
		client.Trace = a.Err
	}
	return client
}

// authContext bundles the resolved configuration and stored credential.
type authContext struct {
	Resolved   *resolved
	Credential credentials.Credential
	Client     *apiclient.Client
}

func (a *App) requireAuth() (*authContext, error) {
	r, err := a.resolve()
	if err != nil {
		return nil, err
	}
	store, err := a.credentialStore()
	if err != nil {
		return nil, newCLIError(err.Error())
	}
	credential, found, err := store.Get(r.Profile)
	if err != nil {
		return nil, newCLIError("读取凭据失败：" + err.Error()).withHint("检查系统凭据存储或 ~/.hive/credentials.json 的权限。")
	}
	if !found {
		return nil, newCLIError(fmt.Sprintf("未登录（profile: %s）", r.Profile)).
			withHint("运行 `hive auth login` 完成浏览器授权；CI 可用 `--token-stdin`。")
	}
	if stored := strings.TrimRight(credential.Origin, "/"); stored != "" && stored != r.Origin {
		return nil, newCLIError(fmt.Sprintf(
			"profile %q 的凭据属于 %s，与当前 origin %s 不一致（已拒绝发送令牌）", r.Profile, stored, r.Origin)).
			withHint("使用对应 profile，或重新运行 `hive auth login` 为该 origin 授权。")
	}
	now := time.Now()
	if a.Now != nil {
		now = a.Now()
	}
	if credential.Expired(now) {
		return nil, newCLIError(fmt.Sprintf("凭据已过期（%s）", credential.ExpiresAt)).
			withHint("运行 `hive auth login` 重新登录。")
	}
	return &authContext{
		Resolved:   r,
		Credential: credential,
		Client:     a.apiClient(r, credential.Token),
	}, nil
}

func (a *App) info(format string, args ...any) {
	if a.globalFlags().Quiet {
		return
	}
	fmt.Fprintf(a.Err, format+"\n", args...)
}

func (a *App) warn(format string, args ...any) {
	fmt.Fprintf(a.Err, "警告："+format+"\n", args...)
}

// usageError marks a syntax/argument problem (exit 2).
type usageError struct {
	message string
	hint    string
}

func (e *usageError) Error() string { return e.message }

func newUsageError(message string) *usageError {
	return &usageError{message: message}
}

func (e *usageError) withHint(hint string) *usageError {
	e.hint = hint
	return e
}

// cliError is a runtime failure (exit 1 by default).
type cliError struct {
	message string
	hint    string
	code    int
}

func (e *cliError) Error() string { return e.message }

func newCLIError(message string) *cliError {
	return &cliError{message: message, code: exitFailure}
}

func (e *cliError) withHint(hint string) *cliError {
	e.hint = hint
	return e
}

func (a *App) reportError(err error) int {
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(a.Err, "已中断。")
		return exitInterrupted
	}
	// --dry-run prints the request plan (in the apiclient) and then stops; there
	// is no response to decode, so this is a successful preview.
	if errors.Is(err, apiclient.ErrDryRun) {
		return exitSuccess
	}

	var usage *usageError
	if errors.As(err, &usage) {
		fmt.Fprintf(a.Err, "错误：%s\n", usage.message)
		hint := usage.hint
		if hint == "" && (strings.HasPrefix(usage.message, "unknown command") ||
			strings.HasPrefix(usage.message, "unknown flag")) {
			if legacy := legacyCommandHint(usage.message); legacy != "" {
				hint = legacy
			} else {
				hint = legacyHintForArgs(a.lastArgs)
			}
		}
		if hint != "" {
			fmt.Fprintf(a.Err, "提示：%s\n", hint)
		}
		fmt.Fprintln(a.Err, "运行 `hive --help` 查看用法。")
		return exitUsage
	}

	var apiErr *apiclient.Error
	if errors.As(err, &apiErr) {
		fmt.Fprintf(a.Err, "错误：%s\n", apiErr.Error())
		if hint := apiErr.HintText(); hint != "" {
			fmt.Fprintf(a.Err, "提示：%s\n", hint)
		}
		if action := apiErr.ActionText(); action != "" {
			fmt.Fprintf(a.Err, "建议：%s\n", action)
		}
		for i, detail := range apiErr.Details {
			if i >= 10 {
				break
			}
			if detail.Location != "" {
				fmt.Fprintf(a.Err, "  细节：[%s] %s\n", detail.Location, detail.Message)
			} else {
				fmt.Fprintf(a.Err, "  细节：%s\n", detail.Message)
			}
		}
		return exitFailure
	}

	var cli *cliError
	if errors.As(err, &cli) {
		fmt.Fprintf(a.Err, "错误：%s\n", cli.message)
		if cli.hint != "" {
			fmt.Fprintf(a.Err, "提示：%s\n", cli.hint)
		}
		if cli.code == 0 {
			return exitFailure
		}
		return cli.code
	}

	message := err.Error()
	// Cobra reports unknown commands/flags as plain errors; in this CLI all of
	// our own errors are typed, so these are genuine usage problems.
	if strings.HasPrefix(message, "unknown command") || strings.HasPrefix(message, "unknown flag") {
		fmt.Fprintf(a.Err, "错误：%s\n", message)
		hint := legacyCommandHint(message)
		if hint == "" {
			hint = legacyHintForArgs(a.lastArgs)
		}
		if hint != "" {
			fmt.Fprintf(a.Err, "提示：%s\n", hint)
		}
		fmt.Fprintln(a.Err, "运行 `hive --help` 查看用法。")
		return exitUsage
	}
	fmt.Fprintf(a.Err, "错误：%s\n", message)
	return exitFailure
}
