// FDE2E Hive web —— 通道（design §2.3 通道为 canonical 页，作用域自适应）
//
// 形态：PageHeader + Toolbar（状态筛选/刷新）+ 官方 Table（行操作收敛为单一 `⋯` 菜单）+
// 服务端分页。危险操作「吊销通道」＝ ConfirmDestructive（键入子域标签）；创建后一次性
// frpc 配置对话框（令牌仅显示一次）。`全站`（仅 admin）下追加「所有者」列与全库数据。
//
// 契约沿用 `lib/api.ts`（GET/POST /api/tunnels、DELETE /api/tunnels/:id）——后端无搜索/
// 排序参数，故本页**不呈现**搜索框与表头排序（禁假数据；design §3.2）。
import { useEffect, useState } from "react";
import { format } from "date-fns";
import {
  CableIcon,
  ChevronDownIcon,
  CloudOffIcon,
  CopyIcon,
  ExternalLinkIcon,
  PlusIcon,
  RefreshCcwIcon,
  Trash2Icon,
  TriangleAlertIcon,
} from "lucide-react";
import { Link } from "react-router";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { DataPagination } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";
import { RowActions } from "@/components/blocks/row-actions";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { DropdownMenuItem, DropdownMenuSeparator } from "@/components/ui/dropdown-menu";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { ApiError, type CreateTunnelResponse, type TunnelChannel, type TunnelStatus } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import {
  useCreateTunnel,
  useMe,
  useRevokeTunnel,
  useTunnelOptions,
  useTunnels,
} from "@/lib/hooks";
import { useListQueryState, useResetPageOnChange } from "@/lib/list-params";
import { useScope } from "@/lib/scope";
import { toneFor } from "@/lib/status";

const STATUS_VALUES = ["active", "revoked", "expired"] as const;

const STICKY_ACTIONS_HEAD = "sticky right-0 border-l bg-surface-header";
const STICKY_ACTIONS_CELL = "sticky right-0 border-l bg-surface-card group-hover:bg-row-hover";

const statusLabel: Record<TunnelStatus, string> = {
  active: "生效中",
  revoked: "已吊销",
  expired: "已过期",
};

function formatTime(value: string): string {
  return format(new Date(value), "yyyy-MM-dd HH:mm");
}

async function copyText(text: string, label: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
    toast.success(label);
  } catch {
    toast.error("复制失败，请手动选择并复制");
  }
}

/** 创建通道的错误人话化：E_UNAVAILABLE 不把「隧道服务」原句铺到正文。 */
function tunnelErrorMessage(error: unknown): string {
  if (error instanceof ApiError && error.code === "E_UNAVAILABLE") {
    return "通道服务暂时不可用，请稍后重试。";
  }
  return errorMessage(error);
}

/**
 * 通道页专用错误态（基线 §3）：整块替换内容区（含筛选/表头），
 * 人话标题 + 影响面 + 重试主按钮 + 状态/联系入口，错误码与原句折叠进「技术详情」。
 */
function TunnelsErrorState({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const apiError = error instanceof ApiError ? error : null;
  const unavailable =
    apiError?.code === "E_UNAVAILABLE" || (apiError !== null && apiError.status >= 500);
  const title = unavailable ? "通道服务暂时不可用" : "通道加载失败";
  const description = unavailable
    ? "创建、查看与吊销通道暂时不可用；你已有的通道和本机 frpc 配置不受影响，服务恢复后即可继续使用。"
    : "暂时无法读取通道列表。请检查网络后重试；若持续失败请联系管理员。";
  const rawMessage = error instanceof Error ? error.message : null;

  return (
    <div className="flex flex-col gap-4 rounded-xl border border-dashed p-6">
      <Empty className="border-0 p-0">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <CloudOffIcon />
          </EmptyMedia>
          <EmptyTitle>{title}</EmptyTitle>
          <EmptyDescription>{description}</EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          <div className="flex flex-wrap items-center justify-center gap-2">
            <Button onClick={onRetry}>
              <RefreshCcwIcon data-icon="inline-start" />
              重试
            </Button>
            <Button variant="outline" render={<Link to="/" />} nativeButton={false}>
              查看总览
            </Button>
          </div>
        </EmptyContent>
      </Empty>
      <div className="flex flex-col gap-2 border-t pt-3 text-xs text-muted-foreground">
        <p>服务恢复状态可到总览查看；持续不可用请联系管理员。</p>
        {apiError || rawMessage ? (
          <Collapsible>
            <CollapsibleTrigger className="inline-flex items-center gap-1 underline-offset-4 hover:underline">
              技术详情
              <ChevronDownIcon className="size-3" />
            </CollapsibleTrigger>
            <CollapsibleContent className="mt-1 flex flex-col gap-1 font-mono">
              {apiError ? <span>错误码：{apiError.code}</span> : null}
              {rawMessage ? <span className="break-all">原始信息：{rawMessage}</span> : null}
            </CollapsibleContent>
          </Collapsible>
        ) : null}
      </div>
    </div>
  );
}

export function TunnelsPage() {
  const { scope } = useScope();
  const showOwner = scope === "all";

  const list = useListQueryState({ basePath: "/tunnels", statusValues: STATUS_VALUES });
  useResetPageOnChange(scope, list.setPage);

  const query = useTunnels({
    page: list.page,
    pageSize: list.pageSize,
    status: list.status,
    all: showOwner,
  });
  const items = query.data?.items ?? [];
  const total = query.data?.total ?? 0;
  const columns = showOwner ? 7 : 6;

  const [createOpen, setCreateOpen] = useState(false);
  const [created, setCreated] = useState<CreateTunnelResponse | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<TunnelChannel | null>(null);
  const revoke = useRevokeTunnel();

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="通道"
        description="创建通道后按提示在本机运行 frpc，即可把本机服务接入公网；到期自动吊销。"
        actions={
          <Button onClick={() => setCreateOpen(true)}>
            <PlusIcon data-icon="inline-start" />
            创建通道
          </Button>
        }
      />

      {query.isError ? (
        <TunnelsErrorState error={query.error} onRetry={() => void query.refetch()} />
      ) : (
        <>
          <Toolbar>
            <Select
              value={list.status}
              onValueChange={(value) => list.setStatus(value as TunnelStatus | "all")}
              items={[
                { label: "全部状态", value: "all" },
                { label: "生效中", value: "active" },
                { label: "已吊销", value: "revoked" },
                { label: "已过期", value: "expired" },
              ]}
            >
              <SelectTrigger className="w-36" aria-label="筛选通道状态">
                <SelectValue placeholder="全部状态" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="all">全部状态</SelectItem>
                  <SelectItem value="active">生效中</SelectItem>
                  <SelectItem value="revoked">已吊销</SelectItem>
                  <SelectItem value="expired">已过期</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
            <Button
              variant="outline"
              className="ml-auto"
              onClick={() => void query.refetch()}
              disabled={query.isFetching}
            >
              {query.isFetching ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCcwIcon data-icon="inline-start" />
              )}
              刷新
            </Button>
          </Toolbar>

          <div className="overflow-hidden rounded-lg border">
            <Table className="md:min-w-4xl">
              <TableCaption className="sr-only">通道列表</TableCaption>
              <TableHeader className="bg-muted">
                <TableRow>
                  <TableHead scope="col">域名</TableHead>
                  {showOwner ? (
                    <TableHead scope="col" className="max-md:hidden">
                      所有者
                    </TableHead>
                  ) : null}
                  <TableHead scope="col" className="max-md:hidden">
                    服务
                  </TableHead>
                  <TableHead scope="col" className="max-md:hidden">
                    本地目标
                  </TableHead>
                  <TableHead scope="col" className="max-md:hidden">
                    状态
                  </TableHead>
                  <TableHead scope="col" className="max-md:hidden">
                    有效期
                  </TableHead>
                  <TableHead scope="col" className={STICKY_ACTIONS_HEAD}>
                    <span className="block text-right">操作</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {query.isPending && items.length === 0 ? (
                  <TableSkeletonRows columns={columns} />
                ) : items.length === 0 ? (
                  <TableStateRow columns={columns}>
                    <EmptyState
                      className="border-0"
                      icon={<CableIcon />}
                      title={list.status === "all" ? "还没有通道" : "没有匹配的通道"}
                      description={
                        list.status === "all"
                          ? "创建通道后复制 frpc 配置即可接入；令牌仅在创建时显示一次。"
                          : "切换状态筛选可查看其他通道。"
                      }
                      action={
                        list.status === "all" ? (
                          <Button onClick={() => setCreateOpen(true)}>
                            <PlusIcon data-icon="inline-start" />
                            创建通道
                          </Button>
                        ) : (
                          <Button variant="outline" onClick={() => list.setStatus("all")}>
                            查看全部通道
                          </Button>
                        )
                      }
                    />
                  </TableStateRow>
                ) : (
                  items.map((channel) => (
                    <TableRow key={channel.id} className="group">
                      <TableCell className="font-mono text-sm">
                        <div className="flex flex-col gap-1">
                          <span className="break-all md:whitespace-nowrap">{channel.fqdn}</span>
                          {/* 窄屏列删减：服务/所有者/到期并入主列，避免为次要列横滚。 */}
                          <Badge variant="outline" className="w-fit font-mono md:hidden">
                            {channel.serviceSlug}
                          </Badge>
                          {showOwner ? (
                            <span className="text-xs text-muted-foreground md:hidden">
                              {channel.username}
                            </span>
                          ) : null}
                          <span className="text-xs text-muted-foreground md:hidden">
                            到期 {formatTime(channel.expiresAt)}
                          </span>
                          {/* 状态也是窄屏主字段：并入主列，窄屏表格只剩「域名 + 操作」两列。 */}
                          <span className="md:hidden">
                            <StatusBadge
                              tone={toneFor("tunnel", channel.status).tone}
                              label={statusLabel[channel.status]}
                            />
                          </span>
                        </div>
                      </TableCell>
                      {showOwner ? (
                        <TableCell className="text-muted-foreground max-md:hidden">
                          {channel.username}
                        </TableCell>
                      ) : null}
                      <TableCell className="max-md:hidden">
                        <Badge variant="outline" className="font-mono">
                          {channel.serviceSlug}
                        </Badge>
                      </TableCell>
                      <TableCell className="font-mono text-xs max-md:hidden">
                        {channel.targetHost}:{channel.targetPort}
                      </TableCell>
                      <TableCell className="max-md:hidden">
                        <StatusBadge
                          tone={toneFor("tunnel", channel.status).tone}
                          label={statusLabel[channel.status]}
                        />
                      </TableCell>
                      <TableCell className="text-muted-foreground max-md:hidden">
                        <div className="flex flex-col gap-1 text-xs">
                          <span>到期 {formatTime(channel.expiresAt)}</span>
                          <span>创建 {formatTime(channel.createdAt)}</span>
                          {channel.revokedAt ? (
                            <span>吊销 {formatTime(channel.revokedAt)}</span>
                          ) : null}
                        </div>
                      </TableCell>
                      <TableCell className={STICKY_ACTIONS_CELL}>
                        <div className="flex justify-end">
                          <RowActions label={`通道 ${channel.fqdn} 的更多操作`}>
                            <DropdownMenuItem
                              onClick={() => void copyText(channel.fqdn, "已复制域名")}
                            >
                              <CopyIcon />
                              复制域名
                            </DropdownMenuItem>
                            <DropdownMenuItem
                              render={<a href={channel.url} target="_blank" rel="noreferrer" />}
                            >
                              <ExternalLinkIcon />
                              打开通道
                            </DropdownMenuItem>
                            {channel.status === "active" ? (
                              <>
                                <DropdownMenuSeparator />
                                <DropdownMenuItem
                                  variant="destructive"
                                  onClick={() => setRevokeTarget(channel)}
                                >
                                  <Trash2Icon />
                                  吊销通道
                                </DropdownMenuItem>
                              </>
                            ) : null}
                          </RowActions>
                        </div>
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>

          {total > 0 ? (
            <DataPagination
              page={list.page}
              pageSize={list.pageSize}
              total={total}
              hrefFor={list.hrefFor}
              onPageChange={list.setPage}
              onPageSizeChange={list.setPageSize}
            />
          ) : null}
        </>
      )}

      <CreateTunnelDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={(result) => {
          setCreateOpen(false);
          setCreated(result);
        }}
      />
      <TunnelConfigDialog result={created} onOpenChange={(open) => !open && setCreated(null)} />
      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
        title="吊销通道？"
        description={
          <>
            将立即关闭「{revokeTarget?.fqdn}」的公网访问（域名请求返回 404），并拒绝该通道的后续
            连接；请同时停止本机的 frpc 客户端。此操作不可撤销。
          </>
        }
        confirmLabel="吊销通道"
        confirmWord={revokeTarget?.subdomain}
        confirmWordHint="键入该通道的子域标签（区分大小写）；吊销后不可撤销。"
        pending={revoke.isPending}
        onConfirm={() => {
          const target = revokeTarget;
          if (!target) return;
          revoke.mutate(target.id, {
            onSuccess: () => {
              toast.success(`已吊销 ${target.fqdn}`);
              setRevokeTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </div>
  );
}

function CreateTunnelDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (result: CreateTunnelResponse) => void;
}) {
  const optionsQuery = useTunnelOptions();
  const me = useMe();
  const create = useCreateTunnel();
  const [serviceSlug, setServiceSlug] = useState("");
  const [targetHost, setTargetHost] = useState("");
  const [targetPort, setTargetPort] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);

  const options = optionsQuery.data;
  useEffect(() => {
    if (open && options && !serviceSlug) setServiceSlug(options.serviceSlugs[0] ?? "");
  }, [open, options, serviceSlug]);
  useEffect(() => {
    if (!open || !options) return;
    if (!targetHost) setTargetHost(options.defaultTarget.host);
    if (!targetPort) setTargetPort(String(options.defaultTarget.port));
  }, [open, options, targetHost, targetPort]);

  const username = me.data?.account.username ?? "";
  const preview =
    options && username && serviceSlug
      ? `${serviceSlug}-${username}.${options.siteDomain}`
      : (options?.example ?? "—");

  const reset = () => {
    setServiceSlug("");
    setTargetHost("");
    setTargetPort("");
    setFieldError(null);
    setServerError(null);
  };

  const submit = () => {
    if (!options) return;
    if (!options.serviceSlugs.includes(serviceSlug)) {
      setFieldError("请选择服务");
      return;
    }
    const host = targetHost.trim();
    if (!/^[a-zA-Z0-9.-]+$/.test(host) || host.includes("..")) {
      setFieldError("本机服务地址只填主机名或 IP（不要带 http:// 和端口）");
      return;
    }
    const port = Number.parseInt(targetPort.trim(), 10);
    if (!Number.isInteger(port) || port < 1 || port > 65_535) {
      setFieldError("本机服务端口须为 1–65535 的整数");
      return;
    }
    setFieldError(null);
    setServerError(null);
    create.mutate(
      { serviceSlug, targetHost: host, targetPort: port },
      {
        onSuccess: (result) => {
          toast.success(`已开通 ${result.channel.fqdn}`);
          reset();
          onCreated(result);
        },
        onError: (error) => {
          if (error instanceof ApiError && error.code === "E_TUNNEL_QUOTA") {
            setServerError(
              `${error.message}（每账号最多 ${options.maxActiveChannels} 条生效通道，24 小时内最多创建 ${options.dailyCreateLimit} 条）`,
            );
            return;
          }
          setServerError(tunnelErrorMessage(error));
        },
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) reset();
        onOpenChange(next);
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>创建通道</DialogTitle>
          <DialogDescription>
            通道把本机服务接入公网；域名按「服务名-用户名」自动生成，创建后按提示在本机运行 frpc
            即可生效。
          </DialogDescription>
        </DialogHeader>

        {optionsQuery.isError ? (
          <Alert variant="destructive">
            <AlertTitle>通道选项暂时无法加载</AlertTitle>
            <AlertDescription>{tunnelErrorMessage(optionsQuery.error)}</AlertDescription>
          </Alert>
        ) : optionsQuery.isPending || !options ? (
          <div className="flex items-center gap-2 text-sm text-muted-foreground">
            <Spinner /> 加载通道选项…
          </div>
        ) : (
          <div className="flex flex-col gap-4">
            {serverError ? (
              <Alert variant="destructive">
                <AlertTitle>创建失败</AlertTitle>
                <AlertDescription>{serverError}</AlertDescription>
              </Alert>
            ) : null}
            <div className="flex flex-col gap-1.5 rounded-lg border bg-muted/40 p-3">
              <span className="text-xs text-muted-foreground">完整域名预览</span>
              <span className="break-all font-mono text-sm">{preview}</span>
              <span className="text-xs text-muted-foreground">
                每账号最多 {options.maxActiveChannels} 条生效通道，24 小时内最多创建{" "}
                {options.dailyCreateLimit} 条；默认 {options.expiresDays} 天后到期自动吊销。
              </span>
              <span className="text-xs text-muted-foreground">
                通道服务器 {options.frps.serverAddr}:{options.frps.serverPort}
                {options.frps.tls ? "（TLS 加密）" : ""}。
              </span>
            </div>
            <Field>
              <FieldLabel htmlFor="tunnel-service">服务</FieldLabel>
              <Select
                value={serviceSlug}
                onValueChange={(value) => setServiceSlug(String(value))}
                items={options.serviceSlugs.map((slug) => ({ label: slug, value: slug }))}
              >
                <SelectTrigger id="tunnel-service" className="w-full">
                  <SelectValue placeholder="选择服务" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {options.serviceSlugs.map((slug) => (
                      <SelectItem key={slug} value={slug}>
                        {slug}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <div className="grid gap-4 sm:grid-cols-3">
              <Field className="sm:col-span-2" data-invalid={fieldError ? true : undefined}>
                <FieldLabel htmlFor="tunnel-target-host">本机服务地址</FieldLabel>
                <Input
                  id="tunnel-target-host"
                  className="font-mono"
                  placeholder="127.0.0.1"
                  value={targetHost}
                  aria-invalid={fieldError ? true : undefined}
                  onChange={(event) => setTargetHost(event.target.value)}
                />
                <FieldDescription>
                  127.0.0.1 表示这台电脑；服务跑在同一台机器上保持默认即可。
                </FieldDescription>
              </Field>
              <Field data-invalid={fieldError ? true : undefined}>
                <FieldLabel htmlFor="tunnel-target-port">本机服务端口</FieldLabel>
                <Input
                  id="tunnel-target-port"
                  inputMode="numeric"
                  className="font-mono"
                  placeholder="8788"
                  value={targetPort}
                  aria-invalid={fieldError ? true : undefined}
                  onChange={(event) => setTargetPort(event.target.value)}
                />
                <FieldDescription>
                  8788 是 Hive 示例服务的默认端口；填你服务实际监听的端口。
                </FieldDescription>
              </Field>
            </div>
            <FieldError>{fieldError}</FieldError>
          </div>
        )}

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button onClick={submit} disabled={!options || create.isPending || !username}>
            {create.isPending ? <Spinner data-icon="inline-start" /> : null}
            创建通道
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function TunnelConfigDialog({
  result,
  onOpenChange,
}: {
  result: CreateTunnelResponse | null;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={result !== null} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>通道已创建 · frpc 配置</DialogTitle>
          <DialogDescription>
            在本机安装 frpc，将下面的配置保存为 <span className="font-mono">frpc.toml</span> 并启动；
            omni 设置向导也支持一键回填。
          </DialogDescription>
        </DialogHeader>
        {result ? (
          <div className="flex flex-col gap-4">
            <Alert>
              <TriangleAlertIcon />
              <AlertTitle>仅显示一次</AlertTitle>
              <AlertDescription>
                关闭后无法再次查看，请复制并通过安全渠道保存；遗失令牌需吊销本通道后重新创建。
              </AlertDescription>
            </Alert>
            <div className="flex flex-col gap-1.5">
              <span className="text-xs text-muted-foreground">通道域名</span>
              <span className="break-all font-mono text-sm">{result.channel.fqdn}</span>
            </div>
            <Textarea
              readOnly
              value={result.frpcToml}
              className="min-h-72 font-mono"
              aria-label="frpc 配置"
            />
          </div>
        ) : null}
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            关闭
          </Button>
          <Button
            onClick={() => {
              if (result) void copyText(result.frpcToml, "已复制 frpc 配置");
            }}
          >
            <CopyIcon data-icon="inline-start" />
            复制配置
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
