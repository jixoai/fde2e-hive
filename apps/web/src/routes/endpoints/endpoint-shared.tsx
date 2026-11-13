// FDE2E Hive web —— 接入点共用展示件（模式/状态徽章、目标列、请求头编辑器）
//
// 只组合官方件（Badge / Field / Input / Button），不自造几何与材质；
// 颜色一律走语义令牌（StatusBadge 的 tone 映射在 lib/status.ts）。
import { PlusIcon, Trash2Icon } from "lucide-react";

import { StatusBadge } from "@/components/blocks/status-badge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import type { Endpoint, EndpointMode } from "@/lib/api";
import {
  ENDPOINT_MODE_LABEL,
  ENDPOINT_PROTOCOL_LABEL,
  endpointClientDescription,
  endpointClientText,
  endpointHeaderCountText,
  endpointTargetText,
  type HeaderRow,
  newHeaderRow,
} from "@/lib/endpoints";
import { toneFor } from "@/lib/status";

/** 模式徽章：代理＝中性描边；隧道＝信息色弱底（语义区分，不是第二套色票）。 */
export function EndpointModeBadge({ mode }: { mode: EndpointMode }) {
  if (mode === "tunnel") {
    return <StatusBadge tone="info" label={ENDPOINT_MODE_LABEL.tunnel} />;
  }
  return (
    <Badge variant="outline" className="font-normal">
      {ENDPOINT_MODE_LABEL.proxy}
    </Badge>
  );
}

export function EndpointStatusBadge({ status }: { status: Endpoint["status"] }) {
  const meta = toneFor("endpoint", status);
  return <StatusBadge tone={meta.tone} label={meta.label} description={meta.description} />;
}

export function EndpointProtocolBadge({ protocol }: { protocol: Endpoint["protocol"] }) {
  return (
    <Badge variant="outline" className="font-mono text-xs font-normal">
      {ENDPOINT_PROTOCOL_LABEL[protocol]}
    </Badge>
  );
}

/**
 * 客户端形态徽章：隧道＝FRPC；代理＝HTTP/HTTPS（代理没有客户端）。
 *
 * 产品口径（2026-11-13）：隧道必须显示 FRPC 而不是协议——`protocol` 只是 frp 代理类型，
 * 只出现在详情的「技术信息」里。
 */
export function EndpointClientBadge({ endpoint }: { endpoint: Endpoint }) {
  return (
    <Badge
      variant="outline"
      className="font-mono text-xs font-normal"
      title={endpointClientDescription(endpoint)}
      data-client={endpoint.mode === "tunnel" ? "frpc" : endpoint.protocol}
    >
      {endpointClientText(endpoint)}
    </Badge>
  );
}

/** 目标列：proxy＝host+path 且列出「自定义头 N 个」；tunnel＝host:port。 */
export function EndpointTargetCell({ endpoint }: { endpoint: Endpoint }) {
  const headerText = endpointHeaderCountText(endpoint);
  return (
    <div className="flex flex-col gap-0.5">
      <span
        className="max-w-32 truncate font-mono text-xs xl:max-w-56"
        title={endpointTargetText(endpoint)}
      >
        {endpointTargetText(endpoint)}
      </span>
      {headerText ? (
        <span className="text-xs text-muted-foreground">{headerText}</span>
      ) : null}
    </div>
  );
}

/**
 * 请求头行编辑器（创建/编辑共用）。
 * 值输入 `type="password"`：只写不回显；编辑已有头时调用方在外部说明「保存将整体替换」。
 */
export function HeaderRowsEditor({
  rows,
  onChange,
  maxHeaders,
  maxHeaderValueBytes,
  invalid = false,
}: {
  rows: readonly HeaderRow[];
  onChange: (rows: HeaderRow[]) => void;
  maxHeaders: number;
  maxHeaderValueBytes: number;
  invalid?: boolean;
}) {
  const update = (id: string, patch: Partial<HeaderRow>) => {
    onChange(rows.map((row) => (row.id === id ? { ...row, ...patch } : row)));
  };
  const remove = (id: string) => onChange(rows.filter((row) => row.id !== id));
  const add = () => {
    if (rows.length >= maxHeaders) return;
    onChange([...rows, newHeaderRow()]);
  };

  return (
    <div className="flex flex-col gap-3" data-invalid={invalid ? true : undefined}>
      {rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          没有自定义请求头。需要给上游带固定凭据或标识时再加。
        </p>
      ) : (
        <div className="flex flex-col gap-3">
          {rows.map((row, index) => (
            <div key={row.id} className="flex flex-col gap-2 sm:flex-row sm:items-start">
              <Field className="sm:flex-1">
                <FieldLabel className="sr-only">第 {index + 1} 行请求头名称</FieldLabel>
                <Input
                  value={row.name}
                  placeholder="x-api-key"
                  autoComplete="off"
                  spellCheck={false}
                  className="font-mono"
                  aria-label={`第 ${index + 1} 行请求头名称`}
                  onChange={(event) => update(row.id, { name: event.target.value })}
                />
              </Field>
              <Field className="sm:flex-1">
                <FieldLabel className="sr-only">第 {index + 1} 行请求头值</FieldLabel>
                <Input
                  type="password"
                  value={row.value}
                  placeholder="值只写不回显"
                  autoComplete="new-password"
                  spellCheck={false}
                  className="font-mono"
                  aria-label={`第 ${index + 1} 行请求头值`}
                  onChange={(event) => update(row.id, { value: event.target.value })}
                />
              </Field>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={`删除第 ${index + 1} 行请求头`}
                onClick={() => remove(row.id)}
              >
                <Trash2Icon />
              </Button>
            </div>
          ))}
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={rows.length >= maxHeaders}
          onClick={add}
        >
          <PlusIcon data-icon="inline-start" />
          添加请求头
        </Button>
        <FieldDescription>
          最多 {maxHeaders} 个；单个值最多 {maxHeaderValueBytes} 字节，值加密存储且永不回显。
        </FieldDescription>
      </div>
      {invalid ? <FieldError>请检查请求头名称/值（服务端为准）。</FieldError> : null}
    </div>
  );
}
