package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// Skills surface (openspec/changes/hive-app-integrations §4.1, tags: apps,
// skills). Public reads need skills:read; governance reads (inbox, activity,
// network) need administrator + skills:manage. The CLI never stores or edits
// skill content: publish/deprecate/revoke stay out of scope until the
// governance truth is settled upstream.

func newSkillsCommand(a *App) *cobra.Command {
	command := &cobra.Command{
		Use:   "skills",
		Short: "技能库（Skills BFF）",
		Long: `经 Hive BFF 浏览技能库：目录、详情、正文、文件树、下载，以及治理面只读视图。

能力（服务端校验，CLI 只提示）：
  skills:read    目录 / 详情 / 正文 / 文件树 / 下载
  skills:manage  治理收件箱 / 使用账本 / 对等网络（另需管理员）

下载与正文按原样取回：download 必填 --out（0600，流式写盘并打印大小与 sha256）；
content 默认把 SKILL.md 原文写到 stdout，也可 --out 落盘。`,
		Example: `  hive skills catalog --q bugsink --tag fde2e.com
  hive skills show bugsink-triage
  hive skills content bugsink-triage
  hive skills content bugsink-triage --out /tmp/SKILL.md
  hive skills files bugsink-triage
  hive skills download bugsink-triage --out /tmp/bugsink-triage.tar.gz
  hive skills inbox
  hive skills activity --type download --skill bugsink-triage
  hive skills network`,
	}
	command.AddCommand(
		newSkillsCatalogCommand(a),
		newSkillsShowCommand(a),
		newSkillsContentCommand(a),
		newSkillsFilesCommand(a),
		newSkillsDownloadCommand(a),
		newSkillsInboxCommand(a),
		newSkillsActivityCommand(a),
		newSkillsNetworkCommand(a),
	)
	return command
}

// skillRef escapes a category-tree skill name into a single logical path
// identifier (a/b/c stays one name, not three route segments).
func skillRef(raw string) (string, error) {
	segments, err := escapedSegments(raw)
	if err != nil {
		return "", newUsageError("技能名无效：" + err.Error()).
			withHint("技能名是类别树（例如 bugsink-triage 或 a/b/c）；用 `hive skills catalog` 查看可用名称。")
	}
	return "/api/apps/skills/skills/" + segments, nil
}

const skillNotFound = "用 `hive skills catalog --q <关键字>` 确认技能名（草稿/未发布/已撤回在上游即 404）。"

// skillState prefers the revoked marker over the upstream state so a revoked
// skill never reads as published.
func skillState(card map[string]any) string {
	if optionalField(card, "revokedAt") != "" {
		return "revoked"
	}
	state := output.Field(card, "state")
	if state == "" || state == "-" {
		return "unknown"
	}
	return state
}

func newSkillsCatalogCommand(a *App) *cobra.Command {
	var (
		query    string
		tag      string
		page     int
		pageSize int
	)
	command := &cobra.Command{
		Use:   "catalog",
		Short: "技能库目录（GET /api/apps/skills/catalog）",
		Long: `读取公开目录（仅 published 且未撤回）。

--tag 映射到上游 domain 精确过滤（tags_json LIKE）；--q 搜索名称与描述。
分页是页码式：CLI 在 stderr 打印 total，stdout 只输出本页数组。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > 100 {
				return newUsageError("--page-size 必须在 1-100 之间")
			}
			queryParams := url.Values{}
			queryParams.Set("page", strconv.Itoa(page))
			queryParams.Set("page_size", strconv.Itoa(pageSize))
			if trimmed := strings.TrimSpace(query); trimmed != "" {
				queryParams.Set("q", trimmed)
			}
			if trimmed := strings.TrimSpace(tag); trimmed != "" {
				queryParams.Set("tag", trimmed)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       apiclient.WithQuery("/api/apps/skills/catalog", queryParams),
				Capability: capabilitySkillsRead,
			})
			if err != nil {
				return err
			}
			response := objectOf(value)
			items, _ := response["items"].([]any)
			if total := optionalField(response, "total"); total != "" {
				a.info("共 %s 条；第 %s 页（每页 %s 条）。",
					total, firstNonEmpty(optionalField(response, "page"), strconv.Itoa(page)),
					firstNonEmpty(optionalField(response, "pageSize"), strconv.Itoa(pageSize)))
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				card := objectOf(item)
				rows = append(rows, []string{
					output.Field(card, "name"),
					skillState(card),
					output.Field(card, "version"),
					output.Field(card, "deliveryClass"),
					tagsCell(card["tags"]),
					output.Field(card, "updatedAt"),
					truncateCell(output.Field(card, "description"), 60),
				})
			}
			return a.renderAppList(auth.Resolved, items,
				[]string{"NAME", "STATE", "VERSION", "DELIVERY", "TAGS", "UPDATED", "DESCRIPTION"}, rows,
				"技能库暂无匹配技能。用 `hive skills catalog --q <关键字>` 或去掉 --tag 再试。")
		},
	}
	command.Flags().StringVar(&query, "q", "", "名称/描述搜索")
	command.Flags().StringVar(&tag, "tag", "", "标签精确过滤（domain）")
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	command.Flags().IntVar(&pageSize, "page-size", 20, "每页条数（1-100）")
	return command
}

func newSkillsShowCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "show <name>",
		Short: "技能详情（GET /api/apps/skills/skills/{name}）",
		Long: `读取技能元数据：版本、状态、投递档、标签、出身履历（lineage）、内容指纹等。
技能名是类别树（小写，允许 /）；URL 里会被转义，不会拆成额外路由段。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			base, err := skillRef(args[0])
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       base,
				Capability: capabilitySkillsRead,
				NotFound:   skillNotFound,
			})
			if err != nil {
				return err
			}
			card := objectOf(value)
			files, _ := card["files"].([]any)
			return a.renderAppObject(auth.Resolved, card, [][2]string{
				{"NAME", output.Field(card, "name")},
				{"VERSION", output.Field(card, "version")},
				{"STATE", skillState(card)},
				{"DESCRIPTION", truncateCell(output.Field(card, "description"), 200)},
				{"DELIVERY", output.Field(card, "deliveryClass")},
				{"LICENSE", output.Field(card, "license")},
				{"CONTENT HASH", output.Field(card, "contentHash")},
				{"CREATED", output.Field(card, "createdAt")},
				{"UPDATED", output.Field(card, "updatedAt")},
				{"REVOKED", output.Field(card, "revokedAt")},
				{"REVOKE REASON", truncateCell(output.Field(card, "revokeReason"), 120)},
				{"TAGS", jsonCell(card["tags"])},
				{"LINEAGE", jsonCell(card["lineage"])},
				{"FILES", fmt.Sprintf("%d 个", len(files))},
				{"EXEC", jsonCell(card["exec"])},
				{"SCAN FINDINGS", jsonCell(card["scanFindings"])},
				{"METADATA", jsonCell(card["metadata"])},
			})
		},
	}
}

func newSkillsContentCommand(a *App) *cobra.Command {
	var out string
	command := &cobra.Command{
		Use:   "content <name>",
		Short: "技能正文 SKILL.md（GET /api/apps/skills/skills/{name}/content）",
		Long: `取回技能正文 SKILL.md。

默认把原文原样写到 stdout（不加换行、不加包装），适合 ` + "`> SKILL.md`" + ` 或管道；
--out <path> 写入 0600 文件（只回显路径与 sha256，不打印内容）；
-o json / -o yaml 输出完整 DTO（name/version/content/contentHash）。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			base, err := skillRef(args[0])
			if err != nil {
				return err
			}
			destination := strings.TrimSpace(out)
			if destination != "" {
				if validateErr := validateSecretPath(destination); validateErr != nil {
					return validateErr
				}
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       base + "/content",
				Capability: capabilitySkillsRead,
				NotFound:   skillNotFound,
			})
			if err != nil {
				return err
			}
			response := objectOf(value)
			content := stringValue(response, "content")
			if strings.TrimSpace(content) == "" {
				a.warn("上游返回了空正文；用 `hive skills show %s` 确认技能状态。", args[0])
			}
			// --out wins over the format switch: the file is the deliverable and
			// the command reports its digest, so `-o json` still writes it.
			if destination != "" {
				if writeErr := writeSecretFile(destination, content); writeErr != nil {
					return writeErr
				}
				sum := sha256.Sum256([]byte(content))
				payload := map[string]any{
					"path":       destination,
					"bytes":      len(content),
					"sha256":     hex.EncodeToString(sum[:]),
					"serverHash": output.Field(response, "contentHash"),
					"version":    output.Field(response, "version"),
				}
				if renderErr := a.renderValue(auth.Resolved, payload, "table", func() error {
					return writeDetailTable(a.Out, [][2]string{
						{"PATH", destination},
						{"BYTES", strconv.Itoa(len(content))},
						{"SHA256", hex.EncodeToString(sum[:])},
						{"SERVER HASH", output.Field(response, "contentHash")},
						{"VERSION", output.Field(response, "version")},
					})
				}); renderErr != nil {
					return renderErr
				}
				a.info("正文已写入 %s（0600；内容不打印）。", destination)
				return nil
			}
			format, err := a.outputFormat(auth.Resolved, "table")
			if err != nil {
				return err
			}
			if format == "json" || format == "yaml" {
				return a.renderValue(auth.Resolved, value, format, func() error { return nil })
			}
			if _, writeErr := io.WriteString(a.Out, content); writeErr != nil {
				return newCLIError("写入正文失败：" + writeErr.Error())
			}
			return nil
		},
	}
	command.Flags().StringVar(&out, "out", "", "把正文写入该路径（0600，不打印内容）")
	return command
}

func newSkillsFilesCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "files <name>",
		Short: "技能文件树（GET /api/apps/skills/skills/{name}/files）",
		Long: `列出技能包内文件（相对路径 / file|directory / 字节数）。

该接口使用 Hive 持有的技能库用户凭据；凭据缺失或不被接受时会返回
E_APP_NOT_CONFIGURED / E_APP_UPSTREAM_DENIED，CLI 会说明需要管理员补充授权。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			base, err := skillRef(args[0])
			if err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       base + "/files",
				Capability: capabilitySkillsRead,
				NotFound:   skillNotFound,
			})
			if err != nil {
				return err
			}
			entries, _ := objectOf(value)["entries"].([]any)
			rows := make([][]string, 0, len(entries))
			for _, item := range entries {
				entry := objectOf(item)
				rows = append(rows, []string{
					output.Field(entry, "path"),
					output.Field(entry, "type"),
					numberCell(entry, "size"),
				})
			}
			return a.renderAppList(auth.Resolved, entries,
				[]string{"PATH", "TYPE", "SIZE (BYTES)"}, rows,
				"该技能没有可浏览的文件，或 Hive 的应用凭据缺少文件浏览能力（见 stderr）。")
		},
	}
}

func newSkillsDownloadCommand(a *App) *cobra.Command {
	var out string
	command := &cobra.Command{
		Use:   "download <name> --out <path>",
		Short: "下载技能包 tar.gz（GET /api/apps/skills/skills/{name}/download）",
		Long: `流式下载技能包（tar.gz），不落内存、不打印内容。

--out 必填：先写同目录临时文件，成功后才重命名到目标路径（失败不留半成品），
权限固定 0600。完成后打印字节数与 sha256，便于与其它副本对表。`,
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			base, err := skillRef(args[0])
			if err != nil {
				return err
			}
			destination := strings.TrimSpace(out)
			if destination == "" {
				return newUsageError("需要 --out <path>：CLI 不会把二进制技能包打印到终端").
					withHint("例如 `hive skills download <name> --out ./skill.tar.gz`。")
			}
			if validateErr := validateSecretPath(destination); validateErr != nil {
				return validateErr
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			size, sum, err := a.downloadToFile(cmd, auth, base+"/download", destination)
			if err != nil {
				return err
			}
			return a.renderAppObject(auth.Resolved,
				map[string]any{"path": destination, "size": size, "sha256": sum},
				[][2]string{
					{"PATH", destination},
					{"BYTES", strconv.FormatInt(size, 10)},
					{"SHA256", sum},
				})
		},
	}
	command.Flags().StringVar(&out, "out", "", "下载目标路径（必填；0600）")
	return command
}

// downloadToFile streams the response into a 0600 temp file next to the target
// and renames it on success, so a failed or interrupted download never leaves a
// truncated artifact (or destroys a previous copy).
func (a *App) downloadToFile(cmd *cobra.Command, auth *authContext, path, destination string) (int64, string, error) {
	return a.streamDownloadToFile(cmd, auth, path, destination, downloadTarget{
		Capability: capabilitySkillsRead,
		NotFound:   skillNotFound,
		Label:      "技能包",
	})
}

// downloadTarget describes one binary download so the shared streaming code can
// stay generic: which capability a 403 mentions, which 404 recovery action to
// suggest and how the success line names the artifact.
type downloadTarget struct {
	Capability string
	NotFound   string
	Label      string
}

// streamDownloadToFile is the generic download: 0600 temp file + hash + atomic
// rename, with a per-command error annotation and success label.
func (a *App) streamDownloadToFile(cmd *cobra.Command, auth *authContext, path, destination string, target downloadTarget) (int64, string, error) {
	// Dry run: report the request that would be made and touch no files. The
	// sentinel stops the command right after the plan is printed.
	if auth.Client.DryRun {
		if _, _, dryErr := auth.Client.Stream(cmd.Context(),
			apiclient.Request{Method: http.MethodGet, Path: path}, io.Discard); dryErr != nil {
			return 0, "", dryErr
		}
		return 0, "", nil
	}
	dir := filepath.Dir(destination)
	temp, err := os.CreateTemp(dir, ".hive-download-*")
	if err != nil {
		return 0, "", newCLIError("创建下载临时文件失败：" + err.Error()).
			withHint("确认目标目录存在且当前用户可写。")
	}
	tempName := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}
	if chmodErr := temp.Chmod(0o600); chmodErr != nil {
		cleanup()
		return 0, "", newCLIError("设置下载文件权限失败：" + chmodErr.Error())
	}
	hasher := sha256.New()
	size, _, streamErr := auth.Client.Stream(cmd.Context(),
		apiclient.Request{Method: http.MethodGet, Path: path},
		io.MultiWriter(temp, hasher))
	if streamErr != nil {
		cleanup()
		// A download is one request: annotate it with the caller's capability so
		// a 403 explains which scope/ability the command needs.
		return 0, "", annotateAppError(streamErr, appRequest{
			Capability: target.Capability,
			NotFound:   target.NotFound,
		})
	}
	if closeErr := temp.Close(); closeErr != nil {
		_ = os.Remove(tempName)
		return 0, "", newCLIError("关闭下载文件失败：" + closeErr.Error())
	}
	if renameErr := os.Rename(tempName, destination); renameErr != nil {
		// Windows cannot rename over an existing file; drop the old copy and
		// retry once. The download itself already succeeded, so this loses no
		// new data.
		if removeErr := os.Remove(destination); removeErr != nil {
			_ = os.Remove(tempName)
			return 0, "", newCLIError("写入下载文件失败：" + renameErr.Error()).
				withHint("确认目标路径不是目录且与临时文件在同一目录。")
		}
		if retryErr := os.Rename(tempName, destination); retryErr != nil {
			_ = os.Remove(tempName)
			return 0, "", newCLIError("写入下载文件失败：" + retryErr.Error()).
				withHint("确认目标路径不是目录且与临时文件在同一目录。")
		}
	}
	if target.Label != "" {
		a.info("%s已下载到 %s（0600；内容不打印）。", target.Label, destination)
	}
	return size, hex.EncodeToString(hasher.Sum(nil)), nil
}

func newSkillsInboxCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "inbox",
		Short: "治理收件箱（GET /api/apps/skills/inbox）",
		Long: `只读聚合三块：待发布（scanned）、新反馈、缺口榜。

单块读取失败会按块降级（该块显示为空，stderr 说明哪几块失败）；
需要管理员 + skills:manage 能力。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       "/api/apps/skills/inbox",
				Capability: capabilitySkillsManage,
			})
			if err != nil {
				return err
			}
			response := objectOf(value)
			pending, _ := response["pendingPublish"].([]any)
			feedback, _ := response["feedback"].([]any)
			miss, _ := response["miss"].([]any)
			if degraded, _ := response["degraded"].([]any); len(degraded) > 0 {
				a.warn("以下聚合块读取失败（已降级为空）：%s", output.JoinScopes(degraded))
			}
			pendingRows := make([][]string, 0, len(pending))
			for _, item := range pending {
				card := objectOf(item)
				pendingRows = append(pendingRows, []string{
					output.Field(card, "name"),
					skillState(card),
					output.Field(card, "version"),
					output.Field(card, "updatedAt"),
					truncateCell(output.Field(card, "description"), 60),
				})
			}
			feedbackRows := make([][]string, 0, len(feedback))
			for _, item := range feedback {
				entry := objectOf(item)
				feedbackRows = append(feedbackRows, []string{
					numberCell(entry, "id"),
					firstNonEmpty(output.Field(entry, "kind"), "-"),
					firstNonEmpty(output.Field(entry, "status"), "-"),
					firstNonEmpty(output.Field(entry, "skillName"), "-"),
					output.Field(entry, "createdAt"),
					truncateCell(output.Field(entry, "message"), 80),
				})
			}
			missRows := make([][]string, 0, len(miss))
			for _, item := range miss {
				entry := objectOf(item)
				missRows = append(missRows, []string{
					output.Field(entry, "domain"),
					numberCell(entry, "count"),
					output.Field(entry, "lastAt"),
				})
			}
			return a.renderAppSections(auth.Resolved, response, []appSection{
				{
					Title:   "待发布（scanned）",
					Headers: []string{"NAME", "STATE", "VERSION", "UPDATED", "DESCRIPTION"},
					Rows:    pendingRows,
				},
				{
					Title:   "新反馈",
					Headers: []string{"ID", "KIND", "STATUS", "SKILL", "CREATED", "MESSAGE"},
					Rows:    feedbackRows,
				},
				{
					Title:   "缺口榜",
					Headers: []string{"DOMAIN", "COUNT", "LAST AT"},
					Rows:    missRows,
				},
			})
		},
	}
}

func newSkillsActivityCommand(a *App) *cobra.Command {
	var (
		page      int
		pageSize  int
		eventType string
		skill     string
	)
	command := &cobra.Command{
		Use:   "activity",
		Short: "技能使用记录（GET /api/apps/skills/activity）",
		Long: `读取治理面使用账本（只读）。上游账本没有 actor，CLI 统一显示「系统」；
--skill 过滤在 BFF 侧执行（上游没有该参数），此时本页条目可能少于 --page-size。

需要管理员 + skills:manage 能力。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if page < 1 {
				return newUsageError("--page 必须 >= 1")
			}
			if pageSize < 1 || pageSize > 100 {
				return newUsageError("--page-size 必须在 1-100 之间")
			}
			queryParams := url.Values{}
			queryParams.Set("page", strconv.Itoa(page))
			queryParams.Set("page_size", strconv.Itoa(pageSize))
			if trimmed := strings.TrimSpace(eventType); trimmed != "" {
				queryParams.Set("type", trimmed)
			}
			if trimmed := strings.TrimSpace(skill); trimmed != "" {
				queryParams.Set("skill", trimmed)
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       apiclient.WithQuery("/api/apps/skills/activity", queryParams),
				Capability: capabilitySkillsManage,
			})
			if err != nil {
				return err
			}
			response := objectOf(value)
			items, _ := response["items"].([]any)
			if boolField(response, "filtered") {
				a.info("技能过滤在 BFF 侧执行：本页条目可能少于 --page-size。")
			}
			if total := optionalField(response, "total"); total != "" {
				a.info("共 %s 条；第 %s 页（每页 %s 条）。",
					total, firstNonEmpty(optionalField(response, "page"), strconv.Itoa(page)),
					firstNonEmpty(optionalField(response, "pageSize"), strconv.Itoa(pageSize)))
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				event := objectOf(item)
				rows = append(rows, []string{
					numberCell(event, "id"),
					output.Field(event, "ts"),
					output.Field(event, "type"),
					firstNonEmpty(output.Field(event, "skillId"), "-"),
					firstNonEmpty(output.Field(event, "source"), "-"),
					numberCell(event, "count"),
					firstNonEmpty(output.Field(event, "actor"), "系统"),
				})
			}
			return a.renderAppList(auth.Resolved, items,
				[]string{"ID", "TIME", "TYPE", "SKILL", "SOURCE", "COUNT", "ACTOR"}, rows,
				"账本暂无事件。可去掉 --type / --skill 过滤后再试。")
		},
	}
	command.Flags().IntVar(&page, "page", 1, "页码（从 1 开始）")
	command.Flags().IntVar(&pageSize, "page-size", 20, "每页条数（1-100）")
	command.Flags().StringVar(&eventType, "type", "", "事件类型过滤")
	command.Flags().StringVar(&skill, "skill", "", "按技能名过滤（BFF 侧过滤）")
	return command
}

func newSkillsNetworkCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "network",
		Short: "节点身份与对等网络（GET /api/apps/skills/network）",
		Long: `只读展示本节点身份（服务名、公钥指纹、算法）与对等节点列表。

不返回任何私钥/密钥；节点信息来自公开 /api/node-info，peers 来自治理面。
读取失败按块降级并在 stderr 说明。需要管理员 + skills:manage 能力。`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			value, err := a.callApp(cmd.Context(), auth, appRequest{
				Method:     http.MethodGet,
				Path:       "/api/apps/skills/network",
				Capability: capabilitySkillsManage,
			})
			if err != nil {
				return err
			}
			response := objectOf(value)
			node := objectOf(response["node"])
			peers, _ := response["peers"].([]any)
			if boolField(response, "nodeDegraded") {
				a.warn("节点身份读取降级（公开 /api/node-info 不可用）。")
			}
			if boolField(response, "peersDegraded") {
				a.warn("对等节点列表读取降级（治理面不可用）。")
			}
			nodeRows := [][]string{
				{
					firstNonEmpty(output.Field(node, "service"), "-"),
					firstNonEmpty(output.Field(node, "ok"), "-"),
					firstNonEmpty(output.Field(node, "originPeer"), "-"),
				},
			}
			peerRows := make([][]string, 0, len(peers))
			for _, item := range peers {
				peer := objectOf(item)
				peerRows = append(peerRows, []string{
					output.Field(peer, "peerKey"),
					firstNonEmpty(output.Field(peer, "policyConfigured"), "-"),
					firstNonEmpty(optionalField(peer, "lastSeenAt"), "-"),
				})
			}
			return a.renderAppSections(auth.Resolved, response, []appSection{
				{
					Title:   "节点身份",
					Headers: []string{"SERVICE", "OK", "ORIGIN PEER"},
					Rows:    nodeRows,
				},
				{
					Title:   "节点密钥（公开信息）",
					Headers: []string{"ALGORITHM", "KEY FINGERPRINT", "PUBLIC KEY"},
					Rows: [][]string{{
						firstNonEmpty(output.Field(node, "algorithm"), "-"),
						firstNonEmpty(output.Field(node, "keyFingerprint"), "-"),
						firstNonEmpty(output.Field(node, "publicKey"), "-"),
					}},
				},
				{
					Title:   "对等节点",
					Headers: []string{"PEER KEY", "POLICY", "LAST SEEN"},
					Rows:    peerRows,
				},
			})
		},
	}
}
