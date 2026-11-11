package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
)

// callAPI performs one JSON request and returns the decoded response. A nil
// body sends no request body; an empty successful response yields nil.
func (a *App) callAPI(ctx context.Context, client *apiclient.Client, method, path string, body any) (any, error) {
	var payload []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, newCLIError("构造请求体失败：" + err.Error())
		}
		payload = encoded
	}
	response, err := client.Do(ctx, apiclient.Request{Method: method, Path: path, Body: payload})
	if err != nil {
		return nil, err
	}
	if len(response.Body) == 0 {
		return nil, nil
	}
	value, err := output.DecodeAny(response.Body)
	if err != nil {
		return nil, newCLIError("解析响应失败：" + err.Error())
	}
	return value, nil
}

// outputFormat resolves the effective format, defaulting per command.
func (a *App) outputFormat(r *resolved, fallback string) (string, error) {
	format, err := a.resolveOutput(r, fallback)
	if err != nil {
		return "", err
	}
	switch format {
	case "table", "json", "yaml":
		return format, nil
	default:
		return "", newUsageError(fmt.Sprintf("输出格式只能是 table、json 或 yaml：%q", format))
	}
}

// renderValue writes value as JSON/YAML or delegates to table for human output.
func (a *App) renderValue(r *resolved, value any, fallback string, table func() error) error {
	format, err := a.outputFormat(r, fallback)
	if err != nil {
		return err
	}
	switch format {
	case "json":
		return output.JSON(a.Out, value)
	case "yaml":
		return output.YAML(a.Out, value)
	default:
		return table()
	}
}

// writeDetailTable renders one object as a two-column KEY/VALUE table.
func writeDetailTable(w io.Writer, rows [][2]string) error {
	table := make([][]string, 0, len(rows))
	for _, row := range rows {
		table = append(table, []string{row[0], row[1]})
	}
	return output.Table(w, []string{"KEY", "VALUE"}, table)
}

// unwrapObject extracts a single-key object payload such as {"endpoint": {...}}.
func unwrapObject(value any, key, label string) (map[string]any, error) {
	object := objectOf(value)
	inner, ok := object[key].(map[string]any)
	if !ok || len(inner) == 0 {
		return nil, newCLIError("解析" + label + "响应失败：缺少 " + key + " 字段").
			withHint("确认 origin 指向的是 FDE2E Hive 部署，且 API 版本与 CLI 匹配。")
	}
	return inner, nil
}

// parseExpiryFlag accepts "never", "<N>d" day counts, Go durations ("720h") and
// RFC3339 timestamps. set=false means the flag was omitted; a nil value with
// set=true means "never expires".
func parseExpiryFlag(raw string, now time.Time) (value *string, set bool, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false, nil
	}
	if strings.EqualFold(trimmed, "never") {
		return nil, true, nil
	}
	var deadline time.Time
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "d") {
		days, convErr := strconv.Atoi(strings.TrimSpace(trimmed[:len(trimmed)-1]))
		if convErr != nil || days <= 0 {
			return nil, false, newUsageError(fmt.Sprintf("无法解析到期时间：%q（天数示例：30d）", raw))
		}
		deadline = now.Add(time.Duration(days) * 24 * time.Hour)
	} else if parsed, timeErr := time.Parse(time.RFC3339, trimmed); timeErr == nil {
		deadline = parsed
	} else if duration, durErr := time.ParseDuration(trimmed); durErr == nil {
		deadline = now.Add(duration)
	} else {
		return nil, false, newUsageError(
			fmt.Sprintf("无法解析到期时间：%q（支持 never、30d、720h 或 RFC3339）", raw))
	}
	if !deadline.After(now) {
		return nil, false, newUsageError("到期时间必须晚于当前时间")
	}
	formatted := deadline.UTC().Format(time.RFC3339)
	return &formatted, true, nil
}

// parseHeaderFlags parses repeated key=value flags. Values are never echoed in
// errors: they routinely carry API keys.
func parseHeaderFlags(values []string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	headers := make(map[string]string, len(values))
	for _, raw := range values {
		key, value, found := strings.Cut(raw, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			return nil, newUsageError("--header 需要 key=value 形式（例如 X-Api-Key=…；值不会回显）")
		}
		if _, exists := headers[key]; exists {
			return nil, newUsageError("--header 重复：" + key)
		}
		headers[key] = value
	}
	return headers, nil
}

func shortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

// objectSlice normalizes a decoded JSON array into objects.
func objectSlice(value any) []map[string]any {
	items, _ := value.([]any)
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, objectOf(item))
	}
	return out
}

func kbps(value any) string {
	cell := output.Cell(value)
	if cell == "-" {
		return "-"
	}
	return cell + " kbps"
}
