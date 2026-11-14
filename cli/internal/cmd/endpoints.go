package cmd

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// The endpoints surface mirrors server/api/openapi.json (tags: resources,
// endpoints). Field names, enums and one-shot credential semantics follow the
// contract; nothing here is invented client-side.

func newEndpointsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "endpoints",
		Short: "接入点（公网代理 / frpc 隧道）",
		Long: `管理接入点：把 https://<label>.<站点根域> 代理到上游服务（proxy），
或通过 frpc 隧道把本机端口暴露到公网（tunnel）。

普通账号只能看到自己的接入点；管理员可用 --all / --user-id 跨账号查看。
隧道令牌在创建与轮换时返回，也可随时用 credentials 受控回显（默认隐藏令牌，
--show-token 打印或 --config-out 落盘 0600）。`,
		Example: `  hive endpoints list
  hive endpoints create --mode proxy --label my-app --target-url http://127.0.0.1:8080 --yes
  hive endpoints create --mode tunnel --label my-app --target-host 127.0.0.1 --target-port 8080 --config-out ./frpc.toml --yes
  hive endpoints credentials <id> --config-out ./frpc.toml
  hive endpoints rotate-token <id> --config-out ./frpc.toml --yes
  hive endpoints revoke <id> --yes`,
	}
	command.AddCommand(
		newEndpointsListCommand(a),
		newEndpointsGetCommand(a),
		newEndpointsCreateCommand(a),
		newEndpointsUpdateCommand(a),
		newEndpointsRevokeCommand(a, "revoke"),
		newEndpointsRevokeCommand(a, "release"),
		newEndpointsRotateTokenCommand(a),
		newEndpointsCredentialsCommand(a),
		newEndpointsBandwidthCommand(a),
		newEndpointsSetTurnCommand(a),
		newEndpointsOptionsCommand(a),
	)
	return command
}

func endpointID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", newUsageError("接入点 id 不能为空")
	}
	return id, nil
}

func endpointPath(id, suffix string) string {
	return "/api/endpoints/" + url.PathEscape(id) + suffix
}

func newEndpointsListCommand(a *App) *cobra.Command {
	var (
		page     int
		pageSize int
		status   string
		mode     string
		search   string
		all      bool
		userID   string
	)
	command := &cobra.Command{
		Use:   "list",
		Short: "列出接入点（GET /api/endpoints）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > 100 {
				return newUsageError("--page-size 必须在 1-100 之间")
			}
			status = strings.TrimSpace(status)
			switch status {
			case "", "active", "revoked", "expired":
			default:
				return newUsageError("--status 只能是 active、revoked 或 expired")
			}
			mode = strings.TrimSpace(mode)
			switch mode {
			case "", "proxy", "tunnel":
			default:
				return newUsageError("--mode 只能是 proxy 或 tunnel")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			query := url.Values{}
			query.Set("page", strconv.Itoa(page))
			query.Set("pageSize", strconv.Itoa(pageSize))
			if status != "" {
				query.Set("status", status)
			}
			if mode != "" {
				query.Set("mode", mode)
			}
			if strings.TrimSpace(search) != "" {
				query.Set("search", strings.TrimSpace(search))
			}
			if all {
				query.Set("all", "true")
			}
			if strings.TrimSpace(userID) != "" {
				query.Set("userId", strings.TrimSpace(userID))
			}
			path := apiclient.WithQuery("/api/endpoints", query)
			response, err := auth.Client.Do(cmd.Context(), apiclient.Request{Method: http.MethodGet, Path: path})
			if err != nil {
				return err
			}
			envelope, err := a.decodeItems(response.Body, "接入点列表")
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(envelope.Items))
			for _, item := range envelope.Items {
				endpoint := objectOf(item)
				rows = append(rows, []string{
					shortID(output.Field(endpoint, "id")),
					output.Field(endpoint, "label"),
					output.Field(endpoint, "fqdn"),
					output.Field(endpoint, "mode"),
					clientCell(endpoint),
					bandwidthCell(endpoint),
					expiresCell(endpoint),
					output.Field(endpoint, "status"),
				})
			}
			if len(envelope.Items) == 0 {
				a.info("提示：暂无接入点。下一步可以创建：\n" +
					"  hive endpoints create --mode proxy --label <label> --target-url <url> --yes\n" +
					"  hive endpoints create --mode tunnel --label <label> --target-port <port> --yes\n" +
					"查看可用选项：hive endpoints options")
			}
			return a.writeList(auth.Resolved, envelope.Items,
				[]string{"ID", "LABEL", "FQDN", "MODE", "CLIENT", "BANDWIDTH", "EXPIRES", "STATUS"}, rows)
		},
	}
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	command.Flags().IntVar(&pageSize, "page-size", 20, "每页条数（1-100）")
	command.Flags().StringVar(&status, "status", "", "状态过滤：active|revoked|expired")
	command.Flags().StringVar(&mode, "mode", "", "模式过滤：proxy|tunnel")
	command.Flags().StringVar(&search, "search", "", "按 label/fqdn/目标模糊搜索")
	command.Flags().BoolVar(&all, "all", false, "仅管理员：跨账号查看全部接入点")
	command.Flags().StringVar(&userID, "user-id", "", "仅管理员：按归属账号 id 过滤")
	return command
}

func newEndpointsGetCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "get <id>",
		Short: "查看接入点详情（GET /api/endpoints/{id}）",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := endpointID(args[0])
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, endpointPath(id, ""), nil)
			if err != nil {
				return err
			}
			endpoint, err := unwrapObject(value, "endpoint", "接入点详情")
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, endpoint, "table", func() error {
				return writeDetailTable(a.Out, endpointDetailRows(endpoint))
			})
		},
	}
}

type endpointCreateFlags struct {
	mode            string
	label           string
	targetURL       string
	pathMode        string
	targetHost      string
	targetPort      int
	protocol        string
	bandwidthMode   string
	bandwidthKbps   int
	bandwidthWeight int
	expiresIn       string
	headers         []string
	configOut       string
	yes             bool
}

func newEndpointsCreateCommand(a *App) *cobra.Command {
	flags := &endpointCreateFlags{}
	command := &cobra.Command{
		Use:   "create",
		Short: "创建接入点（POST /api/endpoints）",
		Long: `创建接入点。proxy 模式把公网子域代理到上游 http(s) URL；
tunnel 模式返回隧道令牌与 frpc 配置（也可稍后用 credentials 再次查看）。

带宽两种分配：fixed（默认）用 --bandwidth-kbps 固定预留；elastic 用
--bandwidth-weight 按权重共享剩余弹性池（不传权重时服务端默认 1）。
elastic 不发送 --bandwidth-kbps。

未加 --yes 时只打印计划、不发起请求；非交互环境必须显式 --yes。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := strings.TrimSpace(flags.mode)
			label := strings.TrimSpace(flags.label)
			if label == "" {
				return newUsageError("--label 不能为空")
			}
			if mode != "proxy" && mode != "tunnel" {
				return newUsageError("--mode 必须是 proxy 或 tunnel")
			}
			protocol := strings.TrimSpace(flags.protocol)
			switch protocol {
			case "", "http", "https", "tcp":
			default:
				return newUsageError("--protocol 只能是 http、https 或 tcp")
			}
			pathMode := strings.TrimSpace(flags.pathMode)
			switch pathMode {
			case "", "prefix", "strip":
			default:
				return newUsageError("--path-mode 只能是 prefix 或 strip")
			}
			if cmd.Flags().Changed("target-port") && (flags.targetPort < 1 || flags.targetPort > 65535) {
				return newUsageError("--target-port 必须在 1-65535 之间")
			}
			bandwidthMode := strings.TrimSpace(flags.bandwidthMode)
			switch bandwidthMode {
			case "", "fixed", "elastic":
			default:
				return newUsageError("--bandwidth-mode 只能是 fixed 或 elastic")
			}
			if cmd.Flags().Changed("bandwidth-weight") {
				if bandwidthMode != "elastic" {
					return newUsageError("--bandwidth-weight 只用于弹性带宽：请同时指定 --bandwidth-mode elastic")
				}
				if flags.bandwidthWeight < 1 || flags.bandwidthWeight > 100 {
					return newUsageError("--bandwidth-weight 必须在 1-100 之间")
				}
			}
			if cmd.Flags().Changed("bandwidth-kbps") {
				if bandwidthMode == "elastic" {
					return newUsageError("elastic 模式按权重共享弹性池，不接受 --bandwidth-kbps").
						withHint("去掉 --bandwidth-kbps；需要固定预留请用 --bandwidth-mode fixed。")
				}
				if flags.bandwidthKbps < 1 {
					return newUsageError("--bandwidth-kbps 必须是正整数（kbps）")
				}
			}
			headers, err := parseHeaderFlags(flags.headers)
			if err != nil {
				return err
			}

			targetURL := strings.TrimSpace(flags.targetURL)
			targetHost := strings.TrimSpace(flags.targetHost)
			switch mode {
			case "proxy":
				if targetURL == "" {
					return newUsageError("proxy 模式需要 --target-url（上游 http(s) URL）")
				}
				if targetHost != "" || cmd.Flags().Changed("target-port") {
					return newUsageError("proxy 模式不支持 --target-host / --target-port")
				}
				if strings.TrimSpace(flags.configOut) != "" {
					return newUsageError("--config-out 仅用于 tunnel 模式（proxy 没有隧道令牌）")
				}
			case "tunnel":
				if targetURL != "" {
					return newUsageError("tunnel 模式不支持 --target-url（用 --target-host / --target-port 指定本地服务）")
				}
				if len(headers) > 0 {
					return newUsageError("tunnel 模式不支持 --header（自定义头仅用于 proxy 模式）")
				}
				if pathMode != "" {
					return newUsageError("tunnel 模式不支持 --path-mode")
				}
				if protocol != "" && protocol != "http" {
					return newUsageError("隧道模式当前仅支持 --protocol http")
				}
			}

			expiresAt, expiresSet, err := parseExpiryFlag(flags.expiresIn, a.now())
			if err != nil {
				return err
			}
			if strings.TrimSpace(flags.configOut) != "" {
				// Validate before creating: a failed write would orphan the
				// endpoint and lose its one-time tunnel token.
				if err := validateSecretPath(flags.configOut); err != nil {
					return err
				}
			}

			body := map[string]any{"mode": mode, "label": label}
			if protocol != "" {
				body["protocol"] = protocol
			}
			if targetURL != "" {
				body["targetUrl"] = targetURL
			}
			if pathMode != "" {
				body["upstreamPathMode"] = pathMode
			}
			if targetHost != "" {
				body["targetHost"] = targetHost
			}
			if cmd.Flags().Changed("target-port") {
				body["targetPort"] = flags.targetPort
			}
			if len(headers) > 0 {
				body["headers"] = headers
			}
			if bandwidthMode != "" {
				body["bandwidthMode"] = bandwidthMode
			}
			if cmd.Flags().Changed("bandwidth-kbps") {
				body["bandwidthKbps"] = flags.bandwidthKbps
			}
			if cmd.Flags().Changed("bandwidth-weight") {
				body["bandwidthWeight"] = flags.bandwidthWeight
			}
			if expiresSet && expiresAt != nil {
				body["expiresAt"] = *expiresAt
			}

			plan := []string{fmt.Sprintf("创建接入点（%s）", mode), "label：" + label}
			if targetURL != "" {
				plan = append(plan, "上游："+targetURL)
			}
			if pathMode != "" {
				plan = append(plan, "路径拼接："+pathMode)
			}
			if targetHost != "" {
				plan = append(plan, "隧道目标："+targetHost)
			}
			if cmd.Flags().Changed("target-port") {
				plan = append(plan, fmt.Sprintf("隧道端口：%d", flags.targetPort))
			}
			if protocol != "" {
				plan = append(plan, "协议："+protocol)
			}
			if bandwidthMode != "" {
				plan = append(plan, "带宽模式："+bandwidthModeLabel(bandwidthMode))
			}
			if cmd.Flags().Changed("bandwidth-kbps") {
				plan = append(plan, fmt.Sprintf("带宽：%d kbps（固定预留）", flags.bandwidthKbps))
			}
			if bandwidthMode == "elastic" {
				plan = append(plan, "带宽权重："+elasticWeightPlan(cmd.Flags().Changed("bandwidth-weight"), flags.bandwidthWeight)+
					"（共享弹性池，不占固定额度）")
			}
			if len(headers) > 0 {
				plan = append(plan, "自定义头："+joinSortedKeys(headers)+"（值不显示）")
			}
			plan = append(plan, "到期："+expiresPlan(expiresAt, expiresSet))
			if mode == "tunnel" {
				plan = append(plan, "响应会包含隧道令牌；建议用 --config-out 落盘，之后也可用 credentials 受控回显。")
			}

			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if err := a.confirmDestructive(strings.Join(plan, "\n"), flags.yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, "/api/endpoints", body)
			if err != nil {
				return err
			}
			response := objectOf(value)
			endpoint, err := unwrapObject(value, "endpoint", "创建接入点")
			if err != nil {
				return err
			}
			if err := a.renderValue(auth.Resolved, endpoint, "table", func() error {
				return writeDetailTable(a.Out, endpointDetailRows(endpoint))
			}); err != nil {
				return err
			}
			return a.printOneTimeSecrets(oneTimeSecrets{
				Token:     stringValue(response, "token"),
				FrpcToml:  stringValue(response, "frpcToml"),
				ConfigOut: flags.configOut,
			})
		},
	}
	command.Flags().StringVar(&flags.mode, "mode", "", "接入模式：proxy|tunnel（必填）")
	command.Flags().StringVar(&flags.label, "label", "", "公网子域 label（小写，2-31 位，必填）")
	command.Flags().StringVar(&flags.targetURL, "target-url", "", "proxy 模式：上游 http(s) URL（禁 query/fragment）")
	command.Flags().StringVar(&flags.pathMode, "path-mode", "", "proxy 模式：路径拼接 prefix|strip（默认 prefix）")
	command.Flags().StringVar(&flags.targetHost, "target-host", "", "tunnel 模式：本地服务 host（省略用服务端默认）")
	command.Flags().IntVar(&flags.targetPort, "target-port", 0, "tunnel 模式：本地服务端口（1-65535）")
	command.Flags().StringVar(&flags.protocol, "protocol", "", "协议：http|https|tcp（proxy 默认按 URL 推导，tunnel 仅 http）")
	command.Flags().StringVar(&flags.bandwidthMode, "bandwidth-mode", "", "带宽分配：fixed（固定预留，默认）|elastic（按权重共享剩余池）")
	command.Flags().IntVar(&flags.bandwidthKbps, "bandwidth-kbps", 0, "固定预留带宽（kbps，fixed 模式；默认由服务端决定）")
	command.Flags().IntVar(&flags.bandwidthWeight, "bandwidth-weight", 0, "弹性权重（1-100，仅 elastic 模式；默认 1，上限见 options.maxBandwidthWeight）")
	command.Flags().StringVar(&flags.expiresIn, "expires-in", "", "到期：30d、720h、RFC3339 或 never（默认不过期）")
	command.Flags().StringArrayVar(&flags.headers, "header", nil, "proxy 模式：自定义请求头 key=value（可重复；值不显示）")
	command.Flags().StringVar(&flags.configOut, "config-out", "", "tunnel 模式：把 frpc 配置写入该路径（0600，不打印内容）")
	addYesFlag(command, &flags.yes)
	return command
}

type endpointUpdateFlags struct {
	targetURL       string
	pathMode        string
	targetHost      string
	targetPort      int
	protocol        string
	bandwidthMode   string
	bandwidthKbps   int
	bandwidthWeight int
	expiresIn       string
	headers         []string
	clearHeaders    bool
	yes             bool
}

func newEndpointsUpdateCommand(a *App) *cobra.Command {
	flags := &endpointUpdateFlags{}
	command := &cobra.Command{
		Use:   "update <id>",
		Short: "修改接入点（PATCH /api/endpoints/{id}）",
		Long: `修改接入点可改项：协议、目标、路径拼接、自定义头、带宽分配、到期时间。
label 与 mode 不可改（需要换名请 revoke 后重建）。

带宽分配：--bandwidth-mode fixed|elastic 切换模式（转 elastic 会释放固定预留，
转 fixed 时未给 --bandwidth-kbps 用服务端默认值）；--bandwidth-weight 只在
elastic 模式有效，--bandwidth-kbps 只在 fixed 模式有效。

--header 会整体替换自定义头；--clear-headers 清空。
--expires-in never 表示永不过期（清除到期时间）。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := endpointID(args[0])
			if err != nil {
				return err
			}
			protocol := strings.TrimSpace(flags.protocol)
			switch protocol {
			case "", "http", "https", "tcp":
			default:
				return newUsageError("--protocol 只能是 http、https 或 tcp")
			}
			if cmd.Flags().Changed("protocol") && protocol == "" {
				return newUsageError("--protocol 不能为空")
			}
			pathMode := strings.TrimSpace(flags.pathMode)
			switch pathMode {
			case "", "prefix", "strip":
			default:
				return newUsageError("--path-mode 只能是 prefix 或 strip")
			}
			if cmd.Flags().Changed("path-mode") && pathMode == "" {
				return newUsageError("--path-mode 不能为空")
			}
			if cmd.Flags().Changed("target-port") && (flags.targetPort < 1 || flags.targetPort > 65535) {
				return newUsageError("--target-port 必须在 1-65535 之间")
			}
			bandwidthMode := strings.TrimSpace(flags.bandwidthMode)
			switch bandwidthMode {
			case "", "fixed", "elastic":
			default:
				return newUsageError("--bandwidth-mode 只能是 fixed 或 elastic")
			}
			if cmd.Flags().Changed("bandwidth-mode") && bandwidthMode == "" {
				return newUsageError("--bandwidth-mode 不能为空")
			}
			if cmd.Flags().Changed("bandwidth-weight") {
				if bandwidthMode == "fixed" {
					return newUsageError("fixed 模式的权重恒为 1；弹性共享请用 --bandwidth-mode elastic")
				}
				if flags.bandwidthWeight < 1 || flags.bandwidthWeight > 100 {
					return newUsageError("--bandwidth-weight 必须在 1-100 之间")
				}
			}
			if cmd.Flags().Changed("bandwidth-kbps") {
				if bandwidthMode == "elastic" {
					return newUsageError("elastic 模式按权重共享弹性池，不接受 --bandwidth-kbps").
						withHint("去掉 --bandwidth-kbps；需要固定预留请用 --bandwidth-mode fixed。")
				}
				if flags.bandwidthKbps < 1 {
					return newUsageError("--bandwidth-kbps 必须是正整数（kbps）")
				}
			}
			if flags.clearHeaders && len(flags.headers) > 0 {
				return newUsageError("--clear-headers 与 --header 不能同时使用")
			}
			headers, err := parseHeaderFlags(flags.headers)
			if err != nil {
				return err
			}

			body := map[string]any{}
			plan := []string{"修改接入点 " + id}
			if cmd.Flags().Changed("protocol") {
				body["protocol"] = protocol
				plan = append(plan, "协议："+protocol)
			}
			if cmd.Flags().Changed("target-url") {
				targetURL := strings.TrimSpace(flags.targetURL)
				if targetURL == "" {
					return newUsageError("--target-url 不能为空")
				}
				body["targetUrl"] = targetURL
				plan = append(plan, "上游："+targetURL)
			}
			if cmd.Flags().Changed("path-mode") {
				body["upstreamPathMode"] = pathMode
				plan = append(plan, "路径拼接："+pathMode)
			}
			if cmd.Flags().Changed("target-host") {
				targetHost := strings.TrimSpace(flags.targetHost)
				if targetHost == "" {
					return newUsageError("--target-host 不能为空")
				}
				body["targetHost"] = targetHost
				plan = append(plan, "隧道目标 host："+targetHost)
			}
			if cmd.Flags().Changed("target-port") {
				body["targetPort"] = flags.targetPort
				plan = append(plan, fmt.Sprintf("隧道端口：%d", flags.targetPort))
			}
			if flags.clearHeaders {
				body["headers"] = map[string]string{}
				plan = append(plan, "自定义头：清空")
			} else if len(headers) > 0 {
				body["headers"] = headers
				plan = append(plan, "自定义头："+joinSortedKeys(headers)+"（值不显示，整体替换）")
			}
			if cmd.Flags().Changed("bandwidth-mode") {
				body["bandwidthMode"] = bandwidthMode
				plan = append(plan, "带宽模式："+bandwidthModeLabel(bandwidthMode))
				if bandwidthMode == "elastic" {
					plan = append(plan, "固定预留将被清零，改为按权重共享弹性池")
				} else {
					plan = append(plan, "重新校验固定预留额度（未给 --bandwidth-kbps 时用服务端默认值）")
				}
			}
			if cmd.Flags().Changed("bandwidth-kbps") {
				body["bandwidthKbps"] = flags.bandwidthKbps
				plan = append(plan, fmt.Sprintf("带宽：%d kbps（固定预留）", flags.bandwidthKbps))
			}
			if cmd.Flags().Changed("bandwidth-weight") {
				body["bandwidthWeight"] = flags.bandwidthWeight
				plan = append(plan, fmt.Sprintf("带宽权重：%d（共享弹性池）", flags.bandwidthWeight))
			}
			if cmd.Flags().Changed("expires-in") {
				expiresAt, _, expiryErr := parseExpiryFlag(flags.expiresIn, a.now())
				if expiryErr != nil {
					return expiryErr
				}
				if expiresAt == nil {
					body["expiresAt"] = nil
					plan = append(plan, "到期：永不过期（清除到期时间）")
				} else {
					body["expiresAt"] = *expiresAt
					plan = append(plan, "到期："+*expiresAt)
				}
			}
			if len(body) == 0 {
				return newUsageError("没有需要修改的字段").
					withHint("可用参数：--protocol、--target-url、--path-mode、--target-host、--target-port、--header、--clear-headers、--bandwidth-mode、--bandwidth-kbps、--bandwidth-weight、--expires-in")
			}
			if _, ok := body["expiresAt"]; !ok {
				plan = append(plan, "到期：保持不变")
			}

			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			if err := a.confirmDestructive(strings.Join(plan, "\n"), flags.yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPatch, endpointPath(id, ""), body)
			if err != nil {
				return err
			}
			endpoint, err := unwrapObject(value, "endpoint", "修改接入点")
			if err != nil {
				return err
			}
			return a.renderValue(auth.Resolved, endpoint, "table", func() error {
				return writeDetailTable(a.Out, endpointDetailRows(endpoint))
			})
		},
	}
	command.Flags().StringVar(&flags.protocol, "protocol", "", "协议：http|https|tcp")
	command.Flags().StringVar(&flags.targetURL, "target-url", "", "proxy 模式：上游 http(s) URL")
	command.Flags().StringVar(&flags.pathMode, "path-mode", "", "proxy 模式：路径拼接 prefix|strip")
	command.Flags().StringVar(&flags.targetHost, "target-host", "", "tunnel 模式：本地 host")
	command.Flags().IntVar(&flags.targetPort, "target-port", 0, "tunnel 模式：本地端口（1-65535）")
	command.Flags().StringArrayVar(&flags.headers, "header", nil, "proxy 模式：自定义头 key=value（整体替换；值不显示）")
	command.Flags().BoolVar(&flags.clearHeaders, "clear-headers", false, "proxy 模式：清空全部自定义头")
	command.Flags().StringVar(&flags.bandwidthMode, "bandwidth-mode", "", "带宽分配：fixed|elastic（切换模式）")
	command.Flags().IntVar(&flags.bandwidthKbps, "bandwidth-kbps", 0, "固定预留带宽（kbps，fixed 模式）")
	command.Flags().IntVar(&flags.bandwidthWeight, "bandwidth-weight", 0, "弹性权重（1-100；当前为 elastic 时可直接改，否则配合 --bandwidth-mode elastic）")
	command.Flags().StringVar(&flags.expiresIn, "expires-in", "", "到期：30d、720h、RFC3339 或 never（清除到期）")
	addYesFlag(command, &flags.yes)
	return command
}

func newEndpointsRevokeCommand(a *App, action string) *cobra.Command {
	suffix := "/revoke"
	verb := "停用"
	if action == "release" {
		suffix = "/release"
		verb = "释放"
	}
	var yes bool
	command := &cobra.Command{
		Use:   action + " <id>",
		Short: verb + "接入点（POST /api/endpoints/{id}" + suffix + "）",
		Long: verb + `接入点。停用立即生效且幂等：重复执行返回 revoked=false，
CLI 会说明「此前已停用」。release 是 revoke 的语义别名。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := endpointID(args[0])
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			plan := fmt.Sprintf("%s接入点 %s", verb, id) + "\n执行后该接入点的代理/隧道立即失效；操作幂等。"
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, endpointPath(id, suffix), nil)
			if err != nil {
				return err
			}
			response := objectOf(value)
			revoked, _ := response["revoked"].(bool)
			endpoint, _ := response["endpoint"].(map[string]any)
			endpoint = objectOf(endpoint)
			return a.renderValue(auth.Resolved, value, "table", func() error {
				fmt.Fprintf(a.Out, "接入点：%s（%s）\n", output.Field(endpoint, "label"), output.Field(endpoint, "fqdn"))
				fmt.Fprintf(a.Out, "状态：%s\n", output.Field(endpoint, "status"))
				if revoked {
					fmt.Fprintln(a.Out, "本次"+verb+"：已生效。")
				} else {
					fmt.Fprintln(a.Out, "本次"+verb+"：此前已停用（幂等，无额外变更）。")
				}
				return nil
			})
		},
	}
	addYesFlag(command, &yes)
	return command
}

func newEndpointsRotateTokenCommand(a *App) *cobra.Command {
	var (
		yes       bool
		configOut string
	)
	command := &cobra.Command{
		Use:   "rotate-token <id>",
		Short: "轮换隧道令牌（POST /api/endpoints/{id}/rotate-token）",
		Long: `仅 tunnel 模式、仅生效中的接入点可用。旧令牌立即失效，正在运行的 frpc
必须换成新令牌并重启。新令牌与 frpc 配置只显示一次；用 --config-out 落盘（0600）。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := endpointID(args[0])
			if err != nil {
				return err
			}
			if strings.TrimSpace(configOut) != "" {
				// Fail before rotating: a bad path would invalidate the old
				// token and lose the new one in the same run.
				if err := validateSecretPath(configOut); err != nil {
					return err
				}
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			plan := "轮换接入点 " + id + " 的隧道令牌\n旧令牌立即失效；正在运行的 frpc 需要更新配置后重启。"
			if strings.TrimSpace(configOut) == "" {
				plan += "\n未指定 --config-out：frpc 配置与令牌会打印到终端（仅一次）。"
			} else {
				plan += "\nfrpc 配置将写入 " + configOut + "（0600），不打印内容。"
			}
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPost, endpointPath(id, "/rotate-token"), nil)
			if err != nil {
				return err
			}
			response := objectOf(value)
			endpoint, err := unwrapObject(value, "endpoint", "轮换令牌")
			if err != nil {
				return err
			}
			token := stringValue(response, "token")
			frpc := stringValue(response, "frpcToml")
			if strings.TrimSpace(token) == "" && strings.TrimSpace(frpc) == "" {
				return newCLIError("轮换响应缺少一次性令牌").
					withHint("确认服务端版本支持令牌轮换，或改用 `hive api POST /api/endpoints/{id}/rotate-token` 排查。")
			}
			if err := a.renderValue(auth.Resolved, endpoint, "table", func() error {
				return writeDetailTable(a.Out, endpointDetailRows(endpoint))
			}); err != nil {
				return err
			}
			return a.printOneTimeSecrets(oneTimeSecrets{Token: token, FrpcToml: frpc, ConfigOut: configOut})
		},
	}
	command.Flags().StringVar(&configOut, "config-out", "", "把 frpc 配置写入该路径（0600，不打印内容）")
	addYesFlag(command, &yes)
	return command
}

func newEndpointsBandwidthCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "bandwidth",
		Short: "账号接入点带宽总览（GET /api/endpoints/bandwidth）",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/endpoints/bandwidth", nil)
			if err != nil {
				return err
			}
			return a.renderBandwidth(auth.Resolved, objectOf(value))
		},
	}
}

// newEndpointsSetTurnCommand adjusts the account-level TURN reservation. It is
// a sibling of `bandwidth` (not a subcommand) so the documented path
// `hive endpoints set-turn` stays the executable one.
func newEndpointsSetTurnCommand(a *App) *cobra.Command {
	var (
		turnKbps int
		yes      bool
	)
	command := &cobra.Command{
		Use:   "set-turn",
		Short: "调整 TURN 预留带宽（PUT /api/endpoints/bandwidth）",
		Long: `调整账号的 TURN 预留带宽。预留带宽会从账号总额度中扣除，
剩余可分配带宽随之变化；减少预留可释放额度给接入点。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("kbps") {
				return newUsageError("需要 --kbps（TURN 预留带宽，0-10000000）")
			}
			if turnKbps < 0 || turnKbps > 10000000 {
				return newUsageError("--kbps 必须在 0-10000000 之间")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			plan := fmt.Sprintf("将 TURN 预留带宽调整为 %d kbps\n该额度会从账号总带宽中预留，剩余可分配带宽随之变化。", turnKbps)
			if err := a.confirmDestructive(plan, yes); err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodPut, "/api/endpoints/bandwidth",
				map[string]any{"turnBandwidthKbps": turnKbps})
			if err != nil {
				return err
			}
			return a.renderBandwidth(auth.Resolved, objectOf(value))
		},
	}
	command.Flags().IntVar(&turnKbps, "kbps", 0, "TURN 预留带宽（kbps，0-10000000）")
	addYesFlag(command, &yes)
	return command
}

func (a *App) renderBandwidth(r *resolved, value map[string]any) error {
	return a.renderValue(r, value, "table", func() error {
		return writeDetailTable(a.Out, [][2]string{
			{"总额度", kbps(value["limitKbps"])},
			{"固定已预留", kbps(firstCell(value, "fixedKbps", "allocatedKbps"))},
			{"弹性共享池", kbps(firstCell(value, "elasticPoolKbps", "availableKbps"))},
			{"弹性权重和", output.Cell(value["elasticWeightTotal"])},
			{"TURN 预留", kbps(value["turnKbps"])},
			{"剩余可固定", kbps(firstCell(value, "availableKbps", "elasticPoolKbps"))},
		})
	})
}

// bandwidthModeLabel spells out the allocation mode for plans and tables.
func bandwidthModeLabel(mode string) string {
	switch mode {
	case "elastic":
		return "elastic（按权重共享弹性池）"
	case "fixed":
		return "fixed（固定预留）"
	default:
		return mode
	}
}

// elasticWeightPlan renders the weight that will be sent: an omitted flag lets
// the server apply its default (contract default 1).
func elasticWeightPlan(changed bool, weight int) string {
	if !changed {
		return "默认（1）"
	}
	return strconv.Itoa(weight)
}

func newEndpointsOptionsCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "options",
		Short: "接入点选项（GET /api/endpoints/options；默认 JSON）",
		Long: `读取站点根域、label 规则、保留 label、带宽范围、默认目标与 frps 连接信息。
默认 -o json，方便脚本取字段（例如：hive endpoints options | jq -r .siteDomain）。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callAPI(cmd.Context(), auth.Client, http.MethodGet, "/api/endpoints/options", nil)
			if err != nil {
				return err
			}
			options := objectOf(value)
			return a.renderValue(auth.Resolved, options, "json", func() error {
				keys := make([]string, 0, len(options))
				for key := range options {
					keys = append(keys, key)
				}
				sort.Strings(keys)
				rows := make([][2]string, 0, len(keys))
				for _, key := range keys {
					cell := output.Cell(options[key])
					if cell == "-" {
						cell = output.JoinScopes(options[key])
					}
					rows = append(rows, [2]string{key, cell})
				}
				return writeDetailTable(a.Out, rows)
			})
		},
	}
}

func endpointDetailRows(endpoint map[string]any) [][2]string {
	rows := [][2]string{
		{"ID", output.Field(endpoint, "id")},
		{"LABEL", output.Field(endpoint, "label")},
		{"FQDN", output.Field(endpoint, "fqdn")},
		{"URL", output.Field(endpoint, "url")},
		{"MODE", output.Field(endpoint, "mode")},
		{"CLIENT", clientCell(endpoint)},
		{"PROTOCOL", output.Field(endpoint, "protocol")},
		{"STATUS", output.Field(endpoint, "status")},
		{"TARGET", endpointTarget(endpoint)},
		{"PATH MODE", output.Field(endpoint, "upstreamPathMode")},
		{"HEADERS", output.JoinScopes(endpoint["headerNames"])},
		{"BANDWIDTH", bandwidthCell(endpoint)},
	}
	if mode := output.Field(endpoint, "bandwidthMode"); mode != "" && mode != "-" {
		rows = append(rows, [2]string{"BANDWIDTH MODE", mode})
		if mode == "elastic" {
			rows = append(rows, [2]string{"BANDWIDTH WEIGHT", weightCell(endpoint)})
		}
	}
	return append(rows, [][2]string{
		{"EXPIRES", expiresCell(endpoint)},
		{"OWNER", firstNonEmpty(output.Field(endpoint, "username"), output.Field(endpoint, "userId"))},
		{"CREATED", output.Field(endpoint, "createdAt")},
		{"REVOKED", output.Field(endpoint, "revokedAt")},
		{"LAST SEEN", output.Field(endpoint, "lastSeenAt")},
	}...)
}

// clientCell names the client form: the DTO's client field (frpc for tunnels,
// empty for proxies), falling back to the access protocol for proxy rows.
func clientCell(endpoint map[string]any) string {
	if client := output.Field(endpoint, "client"); client != "" && client != "-" {
		return strings.ToUpper(client)
	}
	if output.Field(endpoint, "mode") == "tunnel" {
		return "FRPC"
	}
	if protocol := output.Field(endpoint, "protocol"); protocol != "" && protocol != "-" {
		return strings.ToUpper(protocol)
	}
	return "-"
}

// bandwidthCell renders the allocation mode plus the currently effective cap:
// fixed reservations as "4 Mbps", elastic shares as "弹性 ×2 · 约5.3 Mbps".
func bandwidthCell(endpoint map[string]any) string {
	switch output.Field(endpoint, "bandwidthMode") {
	case "elastic":
		return "弹性 ×" + weightCell(endpoint) + " · 约" + mbps(firstCell(endpoint, "effectiveBandwidthKbps"))
	case "fixed":
		return mbps(firstCell(endpoint, "effectiveBandwidthKbps", "bandwidthKbps"))
	}
	// Endpoints created before bandwidthMode existed always had a fixed value.
	return mbps(firstCell(endpoint, "effectiveBandwidthKbps", "bandwidthKbps"))
}

func weightCell(endpoint map[string]any) string {
	if weight := output.Cell(endpoint["bandwidthWeight"]); weight != "-" && weight != "" {
		return weight
	}
	return "1"
}

// firstCell returns the first present, non-empty cell among keys.
func firstCell(object map[string]any, keys ...string) string {
	for _, key := range keys {
		if cell := output.Cell(object[key]); cell != "-" && cell != "" {
			return cell
		}
	}
	return "-"
}

// mbps renders a kbps cell in Mbps (dropping trailing zeros); sub-Mbps values
// stay in kbps so small caps are not rounded away.
func mbps(cell string) string {
	if cell == "-" || cell == "" {
		return "-"
	}
	value, err := strconv.ParseFloat(cell, 64)
	if err != nil {
		return cell + " kbps"
	}
	if value < 1000 {
		return strconv.FormatFloat(value, 'f', 0, 64) + " kbps"
	}
	text := strings.TrimRight(strconv.FormatFloat(value/1000, 'f', 2, 64), "0")
	return strings.TrimRight(text, ".") + " Mbps"
}

func endpointTarget(endpoint map[string]any) string {
	if targetURL := output.Field(endpoint, "targetUrl"); targetURL != "-" && targetURL != "" {
		return targetURL
	}
	host := output.Field(endpoint, "targetHost")
	port := output.Field(endpoint, "targetPort")
	if host == "-" && port == "-" {
		return "-"
	}
	if port == "-" {
		return host
	}
	return host + ":" + port
}

func expiresCell(endpoint map[string]any) string {
	value := output.Field(endpoint, "expiresAt")
	if value == "-" || value == "" {
		return "永不过期"
	}
	return value
}

func expiresPlan(value *string, set bool) string {
	if !set || value == nil {
		return "永不过期"
	}
	return *value
}

func stringValue(object map[string]any, key string) string {
	value, _ := object[key].(string)
	return value
}

func joinSortedKeys(headers map[string]string) string {
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}
