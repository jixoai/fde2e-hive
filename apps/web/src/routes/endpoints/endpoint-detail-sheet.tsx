// FDE2E Hive web —— 接入点详情抽屉（概览 / 连接配置 / 编辑 + 停用 + 轮换令牌）
//
// 纪律：
// - 详情永不含令牌与自定义头值（服务端契约）；编辑请求头时只回显名称，并明示「保存将整体替换」。
// - label 与 mode 不可改（改名＝停用后重建），只读并就地解释原因。
// - 所有破坏性动作二次确认；轮换令牌的新凭据只在响应中出现一次（由父组件展示）。
import { useEffect, useState } from "react";
import {
  ExternalLinkIcon,
  GlobeIcon,
  KeyRoundIcon,
  RefreshCcwIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { CopyableId } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { Slider } from "@/components/ui/slider";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type {
  Endpoint,
  EndpointPathMode,
  EndpointProtocol,
  EndpointsOptions,
  RotateEndpointTokenResponse,
  UpdateEndpointInput,
} from "@/lib/api";
import { ApiError } from "@/lib/api";
import {
  ENDPOINT_PROTOCOL_LABEL,
  endpointErrorInfo,
  endpointPublicAddress,
  endpointTargetText,
  expiresLabel,
  formatBandwidth,
  headerNameIssue,
  isOpenableAddress,
  headerValueIssue,
  kbpsToMbps,
  mbpsToKbps,
  normalizeLabel,
  PATH_MODE_OPTIONS,
  tunnelProtocols,
  type HeaderRow,
} from "@/lib/endpoints";
import { errorMessage } from "@/lib/errors";
import { formatDateTime, formatRelative } from "@/lib/format";
import {
  useEndpointDetail,
  useRevokeEndpoint,
  useRotateEndpointToken,
  useUpdateEndpoint,
} from "@/lib/hooks";
import {
  EndpointModeBadge,
  EndpointProtocolBadge,
  EndpointStatusBadge,
  HeaderRowsEditor,
} from "@/routes/endpoints/endpoint-shared";

type DetailTab = "overview" | "connection" | "edit";

function localInputFromIso(iso: string | null): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (value: number) => String(value).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(
    date.getHours(),
  )}:${pad(date.getMinutes())}`;
}

function todayInputMin(): string {
  return localInputFromIso(new Date().toISOString());
}

export function EndpointDetailSheet({
  endpointId,
  options,
  onOpenChange,
  onRotated,
}: {
  endpointId: string | null;
  options: EndpointsOptions | undefined;
  onOpenChange: (open: boolean) => void;
  onRotated: (result: RotateEndpointTokenResponse) => void;
}) {
  const detail = useEndpointDetail(endpointId);
  const endpoint = detail.data?.endpoint ?? null;
  const [tab, setTab] = useState<DetailTab>("overview");

  useEffect(() => {
    if (endpointId) {
      setTab("overview");
    }
  }, [endpointId]);

  return (
    <Sheet open={endpointId !== null} onOpenChange={onOpenChange}>
      {/* oxlint-disable-next-line agent-ui/no-raw-arbitrary-value -- 契约要求详情抽屉 480px；官方 max-w 档位为 448/512，无 480 */}
      <SheetContent side="right" className="w-full data-[side=right]:w-full sm:max-w-[480px]">
        <SheetHeader>
          <SheetTitle>接入点详情</SheetTitle>
          <SheetDescription>
            概览、连接参数与可编辑项；令牌与自定义头值永不回显。
          </SheetDescription>
        </SheetHeader>

        {detail.isPending ? (
          <div className="flex flex-col gap-3 px-4" role="status" aria-label="接入点详情加载中">
            <Skeleton className="h-6 w-48" />
            <Skeleton className="h-24 w-full rounded-xl" />
            <Skeleton className="h-24 w-full rounded-xl" />
          </div>
        ) : detail.isError ? (
          <div className="px-4">
            <ErrorState
              title="接入点详情暂时无法加载"
              message={errorMessage(detail.error)}
              code={detail.error instanceof ApiError ? detail.error.code : null}
              onRetry={() => void detail.refetch()}
            />
          </div>
        ) : !endpoint ? (
          <div className="px-4">
            <EmptyState
              icon={<GlobeIcon />}
              title="接入点不存在"
              description="对象可能已被停用或删除，刷新列表后再试。"
            />
          </div>
        ) : (
          <>
            <div className="flex flex-col gap-3 px-4">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-sm font-medium">{endpoint.label}</span>
                <EndpointModeBadge mode={endpoint.mode} />
                <EndpointProtocolBadge protocol={endpoint.protocol} />
                <EndpointStatusBadge status={endpoint.status} />
              </div>
              {endpointPublicAddress(endpoint, options?.frps) ? (
                <CopyableId
                  value={endpointPublicAddress(endpoint, options?.frps) ?? ""}
                  masked={false}
                  label="复制接入点地址"
                  className="break-all"
                />
              ) : (
                <span className="text-sm text-muted-foreground">
                  TCP 公网地址待后端提供（Wave 1b）
                </span>
              )}
            </div>

            <Tabs
              value={tab}
              onValueChange={(value) => setTab(value as DetailTab)}
              className="min-h-0 flex-1"
            >
              <div className="px-4">
                <TabsList className="w-full">
                  <TabsTrigger value="overview">概览</TabsTrigger>
                  <TabsTrigger value="connection">连接配置</TabsTrigger>
                  <TabsTrigger value="edit">编辑</TabsTrigger>
                </TabsList>
              </div>
              <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-4">
                <TabsContent value="overview" className="mt-3">
                  <OverviewTab endpoint={endpoint} options={options} />
                </TabsContent>
                <TabsContent value="connection" className="mt-3">
                  <ConnectionTab endpoint={endpoint} options={options} onRotated={onRotated} />
                </TabsContent>
                <TabsContent value="edit" className="mt-3">
                  <EditTab
                    endpoint={endpoint}
                    options={options}
                    onSaved={() => {
                      toast.success("接入点已更新");
                      setTab("overview");
                    }}
                  />
                </TabsContent>
              </div>
            </Tabs>

            <SheetFooter className="border-t">
              <RevokeAction endpoint={endpoint} onRevoked={() => onOpenChange(false)} />
            </SheetFooter>
          </>
        )}
      </SheetContent>
    </Sheet>
  );
}

function DetailRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="text-sm break-all">{children}</dd>
    </div>
  );
}

function OverviewTab({
  endpoint,
  options,
}: {
  endpoint: Endpoint;
  options: EndpointsOptions | undefined;
}) {
  const publicAddress = endpointPublicAddress(endpoint, options?.frps);
  return (
    <dl className="flex flex-col gap-3">
      <DetailRow label="访问地址">
        {publicAddress ? (
          <span className="flex flex-wrap items-center gap-2">
            <span className="font-mono text-xs">{publicAddress}</span>
            {isOpenableAddress(publicAddress) ? (
              <Button
                variant="ghost"
                size="xs"
                render={<a href={publicAddress} target="_blank" rel="noreferrer" />}
                nativeButton={false}
              >
                <ExternalLinkIcon data-icon="inline-start" />
                打开
              </Button>
            ) : null}
          </span>
        ) : (
          <span className="text-muted-foreground">TCP 公网地址待后端提供（Wave 1b）</span>
        )}
      </DetailRow>
      <DetailRow label="模式">
        <span className="flex flex-wrap items-center gap-2">
          <EndpointModeBadge mode={endpoint.mode} />
          <span className="text-xs text-muted-foreground">
            {endpoint.mode === "proxy"
              ? "Hive 把公网请求转发到上游服务"
              : "本机 frpc 主动连接 Hive"}
          </span>
        </span>
      </DetailRow>
      <DetailRow label="协议">{ENDPOINT_PROTOCOL_LABEL[endpoint.protocol]}</DetailRow>
      <DetailRow label="目标">
        <span className="font-mono text-xs">{endpointTargetText(endpoint)}</span>
      </DetailRow>
      {endpoint.mode === "proxy" ? (
        <>
          <DetailRow label="路径拼接">
            {endpoint.upstreamPathMode === "strip" ? "剥离上游前缀" : "保留请求路径"}
          </DetailRow>
          <DetailRow label="自定义请求头">
            {endpoint.headerNames.length === 0 ? (
              "无"
            ) : (
              <span className="flex flex-wrap gap-1">
                {endpoint.headerNames.map((name) => (
                  <Badge key={name} variant="outline" className="font-mono text-xs font-normal">
                    {name}
                  </Badge>
                ))}
              </span>
            )}
          </DetailRow>
        </>
      ) : null}
      <DetailRow label="带宽">{formatBandwidth(endpoint.bandwidthKbps)}</DetailRow>
      <DetailRow label="过期">{expiresLabel(endpoint.expiresAt)}</DetailRow>
      <DetailRow label="最近连接">
        {endpoint.lastSeenAt ? formatRelative(endpoint.lastSeenAt) : "尚未连接"}
      </DetailRow>
      <DetailRow label="创建时间">{formatDateTime(endpoint.createdAt)}</DetailRow>
      {endpoint.revokedAt ? (
        <DetailRow label="停用时间">{formatDateTime(endpoint.revokedAt)}</DetailRow>
      ) : null}
      <DetailRow label="接入点 ID">
        <span className="font-mono text-xs">{endpoint.id}</span>
      </DetailRow>
    </dl>
  );
}

function ConnectionTab({
  endpoint,
  options,
  onRotated,
}: {
  endpoint: Endpoint;
  options: EndpointsOptions | undefined;
  onRotated: (result: RotateEndpointTokenResponse) => void;
}) {
  const rotate = useRotateEndpointToken();
  const [confirmOpen, setConfirmOpen] = useState(false);
  const frpc = endpoint.frpc;

  if (endpoint.mode === "proxy") {
    return (
      <div className="flex flex-col gap-4">
        <dl className="flex flex-col gap-3">
          <DetailRow label="上游地址">
            <span className="font-mono text-xs">{endpoint.targetUrl ?? "—"}</span>
          </DetailRow>
          <DetailRow label="路径拼接">
            {endpoint.upstreamPathMode === "strip" ? "剥离上游前缀" : "保留请求路径"}
          </DetailRow>
          <DetailRow label="自定义请求头名称">
            {endpoint.headerNames.length === 0 ? "无" : endpoint.headerNames.join("、")}
          </DetailRow>
        </dl>
        <Alert>
          <KeyRoundIcon />
          <AlertTitle>请求头值不回显</AlertTitle>
          <AlertDescription>
            值已加密保存在服务端，页面只能看到名称。如需修改，请到「编辑」页整体替换。
          </AlertDescription>
        </Alert>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <dl className="flex flex-col gap-3">
        <DetailRow label="frps 服务器">
          {options?.frps.serverAddr ?? frpc?.serverAddr ?? "—"}:
          {options?.frps.serverPort ?? frpc?.serverPort ?? "—"}
          {options?.frps.tls ?? frpc?.tls ? "（TLS）" : ""}
        </DetailRow>
        <DetailRow label="subdomain（label）">
          <span className="font-mono text-xs">{frpc?.subdomain ?? endpoint.label}</span>
        </DetailRow>
        <DetailRow label="subdomainHost">
          <span className="font-mono text-xs">{frpc?.subdomainHost ?? options?.siteDomain ?? "—"}</span>
        </DetailRow>
        <DetailRow label="proxy 名">
          <span className="font-mono text-xs">{frpc?.proxyName ?? "—"}</span>
        </DetailRow>
        <DetailRow label="本地目标">
          <span className="font-mono text-xs">
            {frpc ? `${frpc.targetHost}:${frpc.targetPort}` : endpointTargetText(endpoint)}
          </span>
        </DetailRow>
        {endpoint.protocol === "tcp" ? (
          <DetailRow label="公网端口">
            {endpoint.remotePort ?? "待分配（Wave 1b）"}
          </DetailRow>
        ) : null}
      </dl>

      <Alert>
        <KeyRoundIcon />
        <AlertTitle>令牌不在详情页展示</AlertTitle>
        <AlertDescription>
          frpc 配置与令牌只在创建或轮换时出现一次。遗失令牌时轮换即可：旧令牌立即失效。
        </AlertDescription>
      </Alert>

      <Button
        variant="outline"
        onClick={() => setConfirmOpen(true)}
        disabled={endpoint.status !== "active" || rotate.isPending}
      >
        {rotate.isPending ? <Spinner data-icon="inline-start" /> : <RefreshCcwIcon data-icon="inline-start" />}
        轮换隧道令牌
      </Button>
      {endpoint.status !== "active" ? (
        <p className="text-xs text-muted-foreground">只有生效中的隧道接入点可以轮换令牌。</p>
      ) : null}

      <ConfirmDestructive
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title="轮换隧道令牌？"
        description="旧令牌会立即失效，正在运行的 frpc 会断开，需用新配置重启。新令牌只显示这一次。"
        confirmLabel="轮换令牌"
        pending={rotate.isPending}
        onConfirm={() => {
          rotate.mutate(endpoint.id, {
            onSuccess: (result) => {
              setConfirmOpen(false);
              onRotated(result);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </div>
  );
}

function EditTab({
  endpoint,
  options,
  onSaved,
}: {
  endpoint: Endpoint;
  options: EndpointsOptions | undefined;
  onSaved: () => void;
}) {
  const update = useUpdateEndpoint();
  const [protocol, setProtocol] = useState<EndpointProtocol>(endpoint.protocol);
  const [targetUrl, setTargetUrl] = useState(endpoint.targetUrl ?? "");
  const [pathMode, setPathMode] = useState<EndpointPathMode>(endpoint.upstreamPathMode);
  const [targetHost, setTargetHost] = useState(endpoint.targetHost ?? "");
  const [targetPort, setTargetPort] = useState(String(endpoint.targetPort ?? ""));
  const [bandwidthKbps, setBandwidthKbps] = useState(endpoint.bandwidthKbps);
  const [expiryMode, setExpiryMode] = useState<"never" | "at">(
    endpoint.expiresAt ? "at" : "never",
  );
  const [expiresAtLocal, setExpiresAtLocal] = useState(localInputFromIso(endpoint.expiresAt));
  const [replaceHeaders, setReplaceHeaders] = useState(false);
  const [headerRows, setHeaderRows] = useState<HeaderRow[]>([]);
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<unknown>(null);

  useEffect(() => {
    setProtocol(endpoint.protocol);
    setTargetUrl(endpoint.targetUrl ?? "");
    setPathMode(endpoint.upstreamPathMode);
    setTargetHost(endpoint.targetHost ?? "");
    setTargetPort(String(endpoint.targetPort ?? ""));
    setBandwidthKbps(endpoint.bandwidthKbps);
    setExpiryMode(endpoint.expiresAt ? "at" : "never");
    setExpiresAtLocal(localInputFromIso(endpoint.expiresAt));
    setReplaceHeaders(false);
    setHeaderRows([]);
    setFieldError(null);
    setServerError(null);
  }, [endpoint.id, endpoint.protocol, endpoint.targetUrl, endpoint.upstreamPathMode, endpoint.targetHost, endpoint.targetPort, endpoint.bandwidthKbps, endpoint.expiresAt]);

  const protocols = endpoint.mode === "tunnel" ? tunnelProtocols(options ?? {}) : [];
  const availableForEdit =
    (options?.availableKbps ?? 0) +
    (endpoint.status === "active" ? endpoint.bandwidthKbps : 0);
  const bandwidthMax = Math.min(
    options?.maxBandwidthKbps ?? endpoint.bandwidthKbps,
    Math.max(availableForEdit, options?.minBandwidthKbps ?? endpoint.bandwidthKbps),
  );

  const errorView = serverError ? endpointErrorInfo(serverError) : null;

  const submit = () => {
    if (!options) return;
    setFieldError(null);
    setServerError(null);
    const input: UpdateEndpointInput = { bandwidthKbps };

    if (expiryMode === "at") {
      if (!expiresAtLocal) {
        setFieldError("请选择到期时间，或改为永不过期");
        return;
      }
      const date = new Date(expiresAtLocal);
      if (Number.isNaN(date.getTime()) || date.getTime() <= Date.now()) {
        setFieldError("到期时间必须晚于当前时间");
        return;
      }
      input.expiresAt = date.toISOString();
    } else {
      input.expiresAt = null;
    }

    if (endpoint.mode === "proxy") {
      if (!/^https?:\/\//i.test(targetUrl.trim())) {
        setFieldError("上游地址须以 http:// 或 https:// 开头");
        return;
      }
      input.targetUrl = targetUrl.trim();
      input.protocol = /^http:\/\//i.test(targetUrl.trim()) ? "http" : "https";
      input.upstreamPathMode = pathMode;
      if (replaceHeaders) {
        const headers: Record<string, string> = {};
        for (const [index, row] of headerRows.entries()) {
          const nameIssueText = headerNameIssue(row.name);
          if (nameIssueText) {
            setFieldError(`第 ${index + 1} 行：${nameIssueText}`);
            return;
          }
          const valueIssueText = headerValueIssue(row.value, options.maxHeaderValueBytes);
          if (valueIssueText) {
            setFieldError(`请求头 ${row.name}：${valueIssueText}`);
            return;
          }
          headers[row.name.trim().toLowerCase()] = row.value;
        }
        input.headers = headers;
      }
    } else {
      input.protocol = protocol;
      input.targetHost = targetHost.trim();
      const port = Number.parseInt(targetPort.trim(), 10);
      if (!Number.isInteger(port) || port < 1 || port > 65_535) {
        setFieldError("端口须为 1–65535 的整数");
        return;
      }
      input.targetPort = port;
    }

    update.mutate(
      { id: endpoint.id, input },
      { onSuccess: () => onSaved(), onError: (error) => setServerError(error) },
    );
  };

  return (
    <FieldGroup>
      <div className="flex flex-col gap-1 rounded-lg bg-muted/40 p-3 text-sm">
        <span className="font-medium">名称与模式不可修改</span>
        <span className="text-muted-foreground">
          label 决定公网地址（{normalizeLabel(endpoint.label)}），模式决定数据通路；改名或换模式请停用后重建。
        </span>
      </div>

      {errorView ? (
        <Alert variant="destructive">
          <AlertTitle>{errorView.title}</AlertTitle>
          <AlertDescription>
            <p>{errorView.message}</p>
            {errorView.action ? <p className="mt-1">{errorView.action}</p> : null}
          </AlertDescription>
        </Alert>
      ) : null}

      {endpoint.mode === "proxy" ? (
        <>
          <Field>
            <FieldLabel htmlFor="edit-target-url">上游地址</FieldLabel>
            <Input
              id="edit-target-url"
              className="font-mono"
              value={targetUrl}
              onChange={(event) => setTargetUrl(event.target.value)}
            />
            <FieldDescription>
              协议随地址 scheme 推导；可带路径，不能带 query/fragment。
            </FieldDescription>
          </Field>
          <FieldSet>
            <FieldLegend variant="label">路径拼接</FieldLegend>
            <RadioGroup
              value={pathMode}
              onValueChange={(value) => setPathMode(value as EndpointPathMode)}
              className="gap-2"
            >
              {PATH_MODE_OPTIONS.filter((option) =>
                (options?.pathModes ?? ["prefix", "strip"]).includes(option.value),
              ).map((option) => (
                <Field key={option.value} orientation="horizontal" className="items-start gap-3">
                  <RadioGroupItem
                    id={`edit-path-${option.value}`}
                    value={option.value}
                    className="mt-0.5"
                  />
                  <FieldLabel
                    htmlFor={`edit-path-${option.value}`}
                    className="flex min-w-0 flex-1 flex-col items-start gap-0.5 font-normal"
                  >
                    <span className="font-medium">{option.label}</span>
                    <span className="text-sm text-muted-foreground">{option.description}</span>
                  </FieldLabel>
                </Field>
              ))}
            </RadioGroup>
          </FieldSet>

          <Field>
            <div className="flex items-center justify-between gap-3">
              <div className="flex flex-col gap-0.5">
                <FieldLabel htmlFor="edit-replace-headers">替换自定义请求头</FieldLabel>
                <FieldDescription>
                  现有名称：{endpoint.headerNames.length === 0 ? "无" : endpoint.headerNames.join("、")}。
                  值不回显；打开后保存将整体替换为空集再写入新列表。
                </FieldDescription>
              </div>
              <Switch
                id="edit-replace-headers"
                checked={replaceHeaders}
                onCheckedChange={setReplaceHeaders}
              />
            </div>
            {replaceHeaders ? (
              <HeaderRowsEditor
                rows={headerRows}
                maxHeaders={options?.maxHeaders ?? 20}
                maxHeaderValueBytes={options?.maxHeaderValueBytes ?? 4096}
                invalid={false}
                onChange={setHeaderRows}
              />
            ) : null}
          </Field>
        </>
      ) : (
        <>
          {protocols.length > 1 ? (
            <Field>
              <FieldLabel htmlFor="edit-tunnel-protocol">隧道协议</FieldLabel>
              <Select
                value={protocol}
                onValueChange={(value) => setProtocol(value as EndpointProtocol)}
                items={protocols.map((item) => ({
                  label: ENDPOINT_PROTOCOL_LABEL[item],
                  value: item,
                }))}
              >
                <SelectTrigger id="edit-tunnel-protocol" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {protocols.map((item) => (
                      <SelectItem key={item} value={item}>
                        {ENDPOINT_PROTOCOL_LABEL[item]}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
              <FieldDescription>修改后需重启本机 frpc 才能生效。</FieldDescription>
            </Field>
          ) : null}
          <div className="grid gap-4 sm:grid-cols-3">
            <Field className="sm:col-span-2">
              <FieldLabel htmlFor="edit-target-host">本机服务地址</FieldLabel>
              <Input
                id="edit-target-host"
                className="font-mono"
                value={targetHost}
                onChange={(event) => setTargetHost(event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="edit-target-port">端口</FieldLabel>
              <Input
                id="edit-target-port"
                inputMode="numeric"
                className="font-mono"
                value={targetPort}
                onChange={(event) => setTargetPort(event.target.value)}
              />
            </Field>
          </div>
        </>
      )}

      <Field>
        <FieldLabel htmlFor="edit-bandwidth">带宽</FieldLabel>
        <div className="flex flex-col gap-3">
          <Slider
            value={[Math.min(Math.max(bandwidthKbps, options?.minBandwidthKbps ?? 0), bandwidthMax)]}
            min={options?.minBandwidthKbps ?? 0}
            max={Math.max(bandwidthMax, options?.minBandwidthKbps ?? 1)}
            step={100}
            aria-label="编辑带宽滑块"
            onValueChange={(value) =>
              setBandwidthKbps(Array.isArray(value) ? Number(value[0]) : Number(value))
            }
          />
          <div className="flex flex-wrap items-center gap-2">
            <Input
              id="edit-bandwidth"
              inputMode="decimal"
              className="w-28 font-mono"
              value={String(kbpsToMbps(bandwidthKbps))}
              aria-label="带宽（Mbps）"
              onChange={(event) => {
                const parsed = Number.parseFloat(event.target.value);
                if (!Number.isFinite(parsed) || parsed < 0) return;
                setBandwidthKbps(mbpsToKbps(parsed));
              }}
            />
            <span className="text-sm text-muted-foreground">
              Mbps（{formatBandwidth(bandwidthKbps)}）
            </span>
          </div>
          <FieldDescription>
            可提高到 {formatBandwidth(bandwidthMax)}（含本接入点当前占用；账号剩余{" "}
            {formatBandwidth(options?.availableKbps ?? 0)}）。
          </FieldDescription>
        </div>
        {bandwidthKbps > availableForEdit ? (
          <FieldError>超过账号可用带宽。</FieldError>
        ) : null}
      </Field>

      <Field>
        <div className="flex items-center justify-between gap-3">
          <div className="flex flex-col gap-0.5">
            <FieldLabel htmlFor="edit-never-expires">永不过期</FieldLabel>
            <FieldDescription>关闭后必须选择未来时间；到期自动停用。</FieldDescription>
          </div>
          <Switch
            id="edit-never-expires"
            checked={expiryMode === "never"}
            onCheckedChange={(checked) => setExpiryMode(checked ? "never" : "at")}
          />
        </div>
        {expiryMode === "at" ? (
          <Field>
            <FieldLabel htmlFor="edit-expires-at">到期时间</FieldLabel>
            <Input
              id="edit-expires-at"
              type="datetime-local"
              min={todayInputMin()}
              value={expiresAtLocal}
              onChange={(event) => setExpiresAtLocal(event.target.value)}
            />
          </Field>
        ) : null}
      </Field>

      {fieldError ? (
        <Alert variant="destructive">
          <AlertTitle>请先修正表单</AlertTitle>
          <AlertDescription>{fieldError}</AlertDescription>
        </Alert>
      ) : null}

      <Button onClick={submit} disabled={update.isPending || endpoint.status === "revoked"}>
        {update.isPending ? <Spinner data-icon="inline-start" /> : null}
        保存修改
      </Button>
      {endpoint.status === "revoked" ? (
        <p className="text-xs text-muted-foreground">已停用的接入点不能修改，请新建。</p>
      ) : null}
    </FieldGroup>
  );
}

function RevokeAction({
  endpoint,
  onRevoked,
}: {
  endpoint: Endpoint;
  onRevoked: () => void;
}) {
  const revoke = useRevokeEndpoint();
  const [open, setOpen] = useState(false);
  if (endpoint.status !== "active") return null;

  return (
    <>
      <Button variant="destructive" onClick={() => setOpen(true)}>
        <Trash2Icon data-icon="inline-start" />
        停用接入点
      </Button>
      <ConfirmDestructive
        open={open}
        onOpenChange={setOpen}
        title="停用接入点？"
        description={
          <>
            将立即停止「{endpoint.fqdn}」的公网路由；隧道令牌同时失效，正在运行的 frpc
            会断开。记录保留供审计，此操作不可撤销（需要恢复请新建）。
          </>
        }
        confirmLabel="停用接入点"
        confirmWord={endpoint.label}
        confirmWordHint="键入 label（区分大小写）；停用后不可撤销。"
        pending={revoke.isPending}
        onConfirm={() => {
          revoke.mutate(endpoint.id, {
            onSuccess: (result) => {
              setOpen(false);
              toast.success(result.revoked ? `已停用 ${endpoint.label}` : "该接入点此前已停用");
              onRevoked();
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </>
  );
}
