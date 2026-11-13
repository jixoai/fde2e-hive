// FDE2E Hive web —— 接入点详情抽屉（概览 / 连接配置 / 编辑 + 停用 + 轮换）
//
// 纪律：
// - 详情台账永不含令牌与自定义头值；令牌只在「连接配置」按需受控回显
//   （`GET /api/endpoints/{id}/credentials`，每次成功查看服务端都写审计）。
// - label 与 mode 不可改（改名＝停用后重建），只读并就地解释原因。
// - 所有破坏性动作二次确认；轮换后的新凭据立即可用，也能再次查看。
// - 带宽编辑与创建向导共用同一套组件（固定预留 / 弹性权重 + 保存前影响预览）。
import { useEffect, useState } from "react";
import {
  DownloadIcon,
  ExternalLinkIcon,
  EyeIcon,
  EyeOffIcon,
  GlobeIcon,
  KeyRoundIcon,
  RefreshCcwIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { CopyButton, CopyableId } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupInput,
} from "@/components/ui/input-group";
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
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import type {
  Endpoint,
  EndpointBandwidthMode,
  EndpointCredentialsResponse,
  EndpointPathMode,
  EndpointProtocol,
  EndpointsOptions,
  RotateEndpointTokenResponse,
  UpdateEndpointInput,
} from "@/lib/api";
import { ApiError } from "@/lib/api";
import { downloadTextFile } from "@/lib/download";
import {
  ENDPOINT_PROTOCOL_LABEL,
  bandwidthIssue,
  endpointErrorInfo,
  endpointPublicAddress,
  endpointTargetText,
  expiresLabel,
  formatBandwidth,
  frpcFileName,
  headersFromRows,
  isOpenableAddress,
  PATH_MODE_OPTIONS,
  poolFromOptions,
  tunnelProtocols,
  weightIssue,
  type HeaderRow,
} from "@/lib/endpoints";
import { errorMessage } from "@/lib/errors";
import { formatDateTime, formatRelative } from "@/lib/format";
import {
  useEndpointCredentials,
  useEndpointDetail,
  useRevokeEndpoint,
  useRotateEndpointToken,
  useUpdateEndpoint,
} from "@/lib/hooks";
import {
  BandwidthBadge,
  BandwidthImpactPreview,
  BandwidthModePicker,
  BandwidthOverCommittedAlert,
  ElasticWeightField,
  FixedBandwidthField,
} from "@/routes/endpoints/endpoint-bandwidth";
import {
  EndpointClientBadge,
  EndpointModeBadge,
  EndpointProtocolBadge,
  EndpointStatusBadge,
  HeaderRowsEditor,
} from "@/routes/endpoints/endpoint-shared";

type DetailTab = "overview" | "connection" | "edit";

const TOKEN_MASK = "••••••••••••••••";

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
      <SheetContent
        side="right"
        className="w-full data-[side=right]:w-full data-[side=right]:sm:max-w-[480px]"
      >
        <SheetHeader>
          <SheetTitle>接入点详情</SheetTitle>
          <SheetDescription>
            概览、连接配置与可编辑项；令牌默认打码，按需查看并记录审计。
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
                <EndpointClientBadge endpoint={endpoint} />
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
                  <ConnectionTab
                    endpoint={endpoint}
                    options={options}
                    onRotated={onRotated}
                  />
                </TabsContent>
                <TabsContent value="edit" className="mt-3">
                  <EditTab
                    endpoint={endpoint}
                    options={options}
                    onSaved={() => {
                      setTab("overview");
                    }}
                  />
                </TabsContent>
              </div>
            </Tabs>

            <SheetFooter className="flex-row justify-end border-t">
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
  const pool = options ? poolFromOptions(options) : null;
  return (
    <div className="flex flex-col gap-4">
      {pool ? <BandwidthOverCommittedAlert pool={pool} /> : null}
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
        <DetailRow label="客户端">
          <span className="flex flex-wrap items-center gap-2">
            <EndpointClientBadge endpoint={endpoint} />
            <span className="text-xs text-muted-foreground">
              {endpoint.mode === "proxy"
                ? "代理没有客户端，由 Hive 直接转发"
                : "本机运行 frpc 主动连接"}
            </span>
          </span>
        </DetailRow>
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
                    <Badge
                      key={name}
                      variant="outline"
                      title={name}
                      className="max-w-full truncate font-mono text-xs font-normal"
                    >
                      {name}
                    </Badge>
                  ))}
                </span>
              )}
            </DetailRow>
          </>
        ) : null}
        <DetailRow label="带宽">
          <span className="flex flex-wrap items-center gap-2">
            <BandwidthBadge endpoint={endpoint} />
            {endpoint.bandwidthMode === "elastic" ? (
              <span className="text-xs text-muted-foreground">
                共享池 {formatBandwidth(pool?.elasticPoolKbps)}，权重和 {pool?.elasticWeightTotal}
              </span>
            ) : null}
          </span>
        </DetailRow>
        <DetailRow label="过期">{expiresLabel(endpoint.expiresAt)}</DetailRow>
        <DetailRow label="最近连接">
          {endpoint.lastSeenAt ? formatRelative(endpoint.lastSeenAt) : "尚未连接"}
        </DetailRow>
      </dl>

      <div className="flex flex-col gap-2 rounded-lg bg-muted/40 p-3">
        <span className="text-sm font-medium">技术信息</span>
        <dl className="grid gap-x-4 gap-y-2 text-xs sm:grid-cols-[6rem_minmax(0,1fr)]">
          <dt className="text-muted-foreground">协议（frp 代理类型）</dt>
          <dd>
            <EndpointProtocolBadge protocol={endpoint.protocol} />
          </dd>
          {endpoint.frpc ? (
            <>
              <dt className="text-muted-foreground">代理名（proxy）</dt>
              <dd className="break-all font-mono">{endpoint.frpc.proxyName}</dd>
              <dt className="text-muted-foreground">子域根（subdomainHost）</dt>
              <dd className="break-all font-mono">{endpoint.frpc.subdomainHost}</dd>
            </>
          ) : null}
          <dt className="text-muted-foreground">创建时间</dt>
          <dd>{formatDateTime(endpoint.createdAt)}</dd>
          {endpoint.revokedAt ? (
            <>
              <dt className="text-muted-foreground">停用时间</dt>
              <dd>{formatDateTime(endpoint.revokedAt)}</dd>
            </>
          ) : null}
          <dt className="text-muted-foreground">接入点 ID</dt>
          <dd className="break-all font-mono">{endpoint.id}</dd>
        </dl>
      </div>
    </div>
  );
}

// ---------------------------------------------------------------------------
// 连接配置（含令牌受控回显）
// ---------------------------------------------------------------------------

function ConnectionTab({
  endpoint,
  options,
  onRotated,
}: {
  endpoint: Endpoint;
  options: EndpointsOptions | undefined;
  onRotated: (result: RotateEndpointTokenResponse) => void;
}) {
  if (endpoint.mode === "proxy") {
    return <ProxyConnection endpoint={endpoint} />;
  }
  return (
    <TunnelConnection
      key={endpoint.id}
      endpoint={endpoint}
      options={options}
      onRotated={onRotated}
    />
  );
}

function ProxyConnection({ endpoint }: { endpoint: Endpoint }) {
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
        <AlertTitle>代理接入点没有令牌</AlertTitle>
        <AlertDescription>
          代理由 Hive 直接转发，不需要客户端配置。自定义请求头的值加密保存且不回显；
          如需修改请到「编辑」页整体替换。
        </AlertDescription>
      </Alert>
    </div>
  );
}

function TunnelConnection({
  endpoint,
  options,
  onRotated,
}: {
  endpoint: Endpoint;
  options: EndpointsOptions | undefined;
  onRotated: (result: RotateEndpointTokenResponse) => void;
}) {
  const rotate = useRotateEndpointToken();
  const credentials = useEndpointCredentials();
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [payload, setPayload] = useState<EndpointCredentialsResponse | null>(null);
  const [revealed, setRevealed] = useState(false);
  const frpc = endpoint.frpc;
  const fqdn = frpc?.fqdn ?? endpoint.fqdn;

  const reveal = () => {
    credentials.mutate(endpoint.id, {
      onSuccess: (result) => {
        setPayload(result);
        setRevealed(false);
      },
    });
  };

  const errorView = credentials.error ? endpointErrorInfo(credentials.error) : null;
  const notRevealable =
    credentials.error instanceof ApiError &&
    credentials.error.code === "E_CREDENTIAL_NOT_REVEALABLE";

  return (
    <div className="flex flex-col gap-4">
      <dl className="flex flex-col gap-3">
        <DetailRow label="客户端">
          <span className="flex flex-wrap items-center gap-2">
            <EndpointClientBadge endpoint={endpoint} />
            <span className="text-xs text-muted-foreground">本机运行 frpc 主动连接 Hive</span>
          </span>
        </DetailRow>
        <DetailRow label="frps 服务器">
          {options?.frps.serverAddr ?? frpc?.serverAddr ?? "—"}:
          {options?.frps.serverPort ?? frpc?.serverPort ?? "—"}
          {options?.frps.tls ?? frpc?.tls ? "（TLS）" : ""}
        </DetailRow>
        <DetailRow label="公网域名">
          <span className="font-mono text-xs">{fqdn}</span>
        </DetailRow>
        <DetailRow label="子域（subdomain）">
          <span className="font-mono text-xs">{frpc?.subdomain ?? endpoint.label}</span>
        </DetailRow>
        <DetailRow label="代理名（proxy）">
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

      <section aria-label="连接凭据" className="flex flex-col gap-3 rounded-lg border p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-sm font-medium">令牌与 frpc 配置</span>
          {payload ? (
            <Button variant="ghost" size="xs" onClick={reveal} disabled={credentials.isPending}>
              <RefreshCcwIcon data-icon="inline-start" />
              重新读取
            </Button>
          ) : null}
        </div>

        {!payload ? (
          <>
            <p className="text-sm text-muted-foreground">
              令牌默认打码；点「查看」时服务端会解密并记录一次审计（endpoint.credentials.reveal）。
            </p>
            <Button variant="outline" onClick={reveal} disabled={credentials.isPending}>
              {credentials.isPending ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <EyeIcon data-icon="inline-start" />
              )}
              查看令牌与配置
            </Button>
          </>
        ) : (
          <>
            <Field>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <FieldLabel htmlFor="endpoint-token">隧道令牌</FieldLabel>
                <div className="flex items-center gap-1">
                  <Button
                    variant="ghost"
                    size="xs"
                    onClick={() => setRevealed((previous) => !previous)}
                  >
                    {revealed ? (
                      <EyeOffIcon data-icon="inline-start" />
                    ) : (
                      <EyeIcon data-icon="inline-start" />
                    )}
                    {revealed ? "隐藏" : "显示"}
                  </Button>
                  <CopyButton
                    value={payload.token}
                    label="复制令牌"
                    size="xs"
                    variant="ghost"
                    showLabel
                  />
                </div>
              </div>
              <InputGroup>
                <InputGroupInput
                  id="endpoint-token"
                  readOnly
                  value={revealed ? payload.token : TOKEN_MASK}
                  aria-label="隧道令牌"
                  className="font-mono"
                />
              </InputGroup>
              <FieldDescription>
                令牌等同接入凭据：拿到即可连入你的公网地址，请通过安全渠道传播。
              </FieldDescription>
            </Field>

            <Field>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <FieldLabel htmlFor="endpoint-frpc-toml">frpc 配置</FieldLabel>
                <div className="flex items-center gap-1">
                  <Button
                    variant="ghost"
                    size="xs"
                    onClick={() =>
                      downloadTextFile(frpcFileName(endpoint.label), payload.frpcToml)
                    }
                  >
                    <DownloadIcon data-icon="inline-start" />
                    下载
                  </Button>
                  <CopyButton
                    value={payload.frpcToml}
                    label="复制 frpc 配置"
                    size="xs"
                    variant="ghost"
                    showLabel
                  />
                </div>
              </div>
              <Textarea
                id="endpoint-frpc-toml"
                readOnly
                rows={14}
                value={payload.frpcToml}
                aria-label="frpc 配置"
                className="max-h-64 overflow-y-auto font-mono"
              />
              <FieldDescription>
                保存为 {frpcFileName(endpoint.label)} 并用本机 frpc 启动；改完带宽或目标后需重启 frpc 生效。
              </FieldDescription>
            </Field>
          </>
        )}

        {errorView ? (
          <Alert variant="destructive">
            <AlertTitle>{errorView.title}</AlertTitle>
            <AlertDescription>
              <p>{errorView.message}</p>
              {errorView.action ? <p className="mt-1">{errorView.action}</p> : null}
              {notRevealable && endpoint.status === "active" ? (
                <p className="mt-2">
                  可以直接在下方轮换令牌：新令牌立即可读，旧令牌同时失效。
                </p>
              ) : null}
            </AlertDescription>
          </Alert>
        ) : (
          <p className="text-xs text-muted-foreground">
            每次成功查看都会写入审计（操作人、时间、接入点）。已停用的接入点仍可读取配置，只是公网路由已关闭。
          </p>
        )}
      </section>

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
        description="旧令牌会立即失效，正在运行的 frpc 会断开，需用新配置重启。新令牌立即可用，之后也能在「连接配置」再次查看。"
        confirmLabel="轮换令牌"
        pending={rotate.isPending}
        onConfirm={() => {
          rotate.mutate(endpoint.id, {
            onSuccess: (result) => {
              setConfirmOpen(false);
              /* 旧 payload 立即作废：否则停留在本页会继续显示/可复制已失效的旧令牌。 */
              setPayload({ token: result.token, frpcToml: result.frpcToml });
              setRevealed(false);
              onRotated(result);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </div>
  );
}

// ---------------------------------------------------------------------------
// 编辑
// ---------------------------------------------------------------------------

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
  const [bandwidthMode, setBandwidthMode] = useState<EndpointBandwidthMode>(
    endpoint.bandwidthMode,
  );
  const [bandwidthKbps, setBandwidthKbps] = useState(endpoint.bandwidthKbps);
  const [bandwidthWeight, setBandwidthWeight] = useState(endpoint.bandwidthWeight);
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
    setBandwidthMode(endpoint.bandwidthMode);
    setBandwidthKbps(endpoint.bandwidthKbps);
    setBandwidthWeight(endpoint.bandwidthWeight);
    setExpiryMode(endpoint.expiresAt ? "at" : "never");
    setExpiresAtLocal(localInputFromIso(endpoint.expiresAt));
    setReplaceHeaders(false);
    setHeaderRows([]);
    setFieldError(null);
    setServerError(null);
  }, [
    endpoint.id,
    endpoint.protocol,
    endpoint.targetUrl,
    endpoint.upstreamPathMode,
    endpoint.targetHost,
    endpoint.targetPort,
    endpoint.bandwidthMode,
    endpoint.bandwidthKbps,
    endpoint.bandwidthWeight,
    endpoint.expiresAt,
  ]);

  const protocols = endpoint.mode === "tunnel" ? tunnelProtocols(options ?? {}) : [];
  const pool = options ? poolFromOptions(options) : null;
  /* 编辑态可预留上限＝账号剩余 + 本接入点当前固定预留（正在被自己占用的那部分不算被别的对象占了）。 */
  const ownFixed =
    endpoint.status === "active" && endpoint.bandwidthMode === "fixed"
      ? endpoint.bandwidthKbps
      : 0;
  const availableForEdit = (options?.availableKbps ?? 0) + ownFixed;
  const bandwidthMax = Math.min(
    options?.maxBandwidthKbps ?? endpoint.bandwidthKbps,
    Math.max(availableForEdit, options?.minBandwidthKbps ?? endpoint.bandwidthKbps),
  );

  const errorView = serverError ? endpointErrorInfo(serverError) : null;

  const submit = () => {
    setFieldError(null);
    setServerError(null);

    /* options 缺失（带宽池接口失败）时仍允许保存非带宽字段，与就地文案一致；
       带宽字段整组省略，避免用未校验的本地值覆盖服务端。 */
    const input: UpdateEndpointInput = options
      ? {
          bandwidthMode,
          ...(bandwidthMode === "fixed"
            ? { bandwidthKbps }
            : { bandwidthWeight: bandwidthWeight }),
        }
      : {};

    if (options && bandwidthMode === "fixed") {
      const quotaText =
        bandwidthKbps > availableForEdit
          ? `超过账号可固定预留（最多 ${formatBandwidth(availableForEdit)}）`
          : bandwidthIssue(bandwidthKbps, {
              ...options,
              availableKbps: availableForEdit,
            });
      if (quotaText) {
        setFieldError(quotaText);
        return;
      }
    } else if (options) {
      const weightText = weightIssue(bandwidthWeight, options);
      if (weightText) {
        setFieldError(weightText);
        return;
      }
    }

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
        /* 与创建向导共用同一校验器：重名行不再静默覆盖，而是明确报错。 */
        const result = headersFromRows(headerRows, {
          maxHeaders: options?.maxHeaders ?? 20,
          maxHeaderValueBytes: options?.maxHeaderValueBytes ?? 4096,
        });
        if (!result.ok) {
          setFieldError(result.message);
          return;
        }
        input.headers = result.headers;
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
      {
        onSuccess: (result) => {
          toast.success(
            result.clientRestartRequired
              ? "已保存；重启 frpc 后按新配置生效"
              : "接入点已更新",
          );
          onSaved();
        },
        onError: (error) => setServerError(error),
      },
    );
  };

  return (
    <FieldGroup>
      <div className="flex flex-col gap-1 rounded-lg bg-muted/40 p-3 text-sm">
        <span className="font-medium">名称与模式不可修改</span>
        <span className="text-muted-foreground">
          label 决定公网地址（{endpoint.fqdn}），模式决定数据通路；改名或换模式请停用后重建。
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

      {options && pool ? (
        <>
          <BandwidthModePicker
            idPrefix="edit-bandwidth-mode"
            value={bandwidthMode}
            onChange={setBandwidthMode}
            options={options}
            pool={pool}
            fixedKbps={bandwidthKbps}
            weight={bandwidthWeight}
            replacingWeight={endpoint.bandwidthMode === "elastic" ? endpoint.bandwidthWeight : null}
          />
          {bandwidthMode === "fixed" ? (
            <FixedBandwidthField
              id="edit-bandwidth"
              valueKbps={bandwidthKbps}
              onChange={setBandwidthKbps}
              options={options}
              pool={pool}
              maxKbps={bandwidthMax}
            />
          ) : (
            <ElasticWeightField
              id="edit-bandwidth-weight"
              weight={bandwidthWeight}
              onChange={setBandwidthWeight}
              options={options}
              pool={pool}
              replacingWeight={
                endpoint.bandwidthMode === "elastic" ? endpoint.bandwidthWeight : null
              }
            />
          )}
          <BandwidthImpactPreview
            pool={pool}
            next={{ mode: bandwidthMode, fixedKbps: bandwidthKbps, weight: bandwidthWeight }}
            current={{
              mode: endpoint.bandwidthMode,
              fixedKbps: endpoint.bandwidthKbps,
              weight: endpoint.bandwidthWeight,
            }}
          />
          {endpoint.bandwidthMode !== bandwidthMode ? (
            <Alert>
              <KeyRoundIcon />
              <AlertTitle>切换分配模式</AlertTitle>
              <AlertDescription>
                {bandwidthMode === "fixed"
                  ? `转为固定：从额度预留 ${formatBandwidth(bandwidthKbps)}，弹性池相应变小。`
                  : "转为弹性：固定预留立即释放回池，之后按权重共享。"}
                保存后需要重启 frpc 才会按新带宽限速。
              </AlertDescription>
            </Alert>
          ) : null}
        </>
      ) : (
        <p className="text-sm text-muted-foreground">
          带宽池信息尚未就绪，暂不能改带宽；其余字段可正常保存。
        </p>
      )}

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
      <Button variant="destructive" size="sm" onClick={() => setOpen(true)}>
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
