// FDE2E Hive web —— 通道管理（官方通道，change tunnel-worker-service）
//
// 组合层（shadcn 官方底座件）：Card/Table/Dialog/AlertDialog/Badge/Field/Select/Input/
// Textarea/Empty/Skeleton/Alert/Button。契约：GET /api/tunnels/options、POST/GET /api/tunnels、
// DELETE /api/tunnels/:id；创建响应中的 token/frpcToml 只展示一次。
import { useEffect, useMemo, useState } from "react";
import { format } from "date-fns";
import {
  CableIcon,
  CopyIcon,
  ExternalLinkIcon,
  PlusIcon,
  RefreshCcwIcon,
  Trash2Icon,
  TriangleAlertIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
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
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import {
  ApiError,
  type CreateTunnelResponse,
  type TunnelChannel,
  type TunnelStatus,
} from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import {
  useCreateTunnel,
  useMe,
  useRevokeTunnel,
  useTunnelOptions,
  useTunnels,
} from "@/lib/hooks";

import { useScope } from "@/lib/scope";

const STICKY_ACTIONS_HEAD = "sticky right-0 border-l bg-muted";
const STICKY_ACTIONS_CELL = "sticky right-0 border-l bg-background group-hover:bg-muted/50";

const statusLabel: Record<TunnelStatus, string> = {
  active: "生效中",
  revoked: "已吊销",
  expired: "已过期",
};

async function copyText(text: string, label = "已复制") {
  try {
    await navigator.clipboard.writeText(text);
    toast.success(label);
  } catch {
    toast.error("复制失败，请手动选择并复制");
  }
}

function StatusBadge({ status }: { status: TunnelStatus }) {
  if (status === "active") return <Badge variant="secondary">{statusLabel.active}</Badge>;
  if (status === "revoked")
    return (
      <Badge variant="outline" className="text-muted-foreground">
        {statusLabel.revoked}
      </Badge>
    );
  return (
    <Badge variant="outline" className="text-muted-foreground">
      {statusLabel.expired}
    </Badge>
  );
}

export function TunnelsPage() {
  const me = useMe();
  /* 作用域切换器（spec console-ux）：`全站` 视图才看得到「所有者」列与全库数据。 */
  const { scope } = useScope();
  const showOwner = scope === "all";

  const [page, setPage] = useState(1);
  const pageSize = 20;
  const [status, setStatus] = useState<TunnelStatus | "all">("all");
  const [createOpen, setCreateOpen] = useState(false);
  const [created, setCreated] = useState<CreateTunnelResponse | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<TunnelChannel | null>(null);

  useEffect(() => {
    setPage(1);
  }, [status]);

  const query = useTunnels({ page, pageSize, status, all: showOwner });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const pageCount = Math.max(1, Math.ceil(total / pageSize));

  if (me.isPending) {
    return <TunnelsSkeleton />;
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="cn-font-heading text-lg font-semibold">通道管理</h1>
          <p className="text-sm text-muted-foreground">
            {query.isError
              ? "列表暂不可用"
              : `共 ${total} 条通道${showOwner ? "（全站视图）" : ""}；域名形如 <service>-<username>.site.fde2e.com`}
          </p>
        </div>
        <Button size="sm" onClick={() => setCreateOpen(true)} disabled={!me.data?.account.username}>
          <PlusIcon data-icon="inline-start" />
          创建通道
        </Button>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <Select
          value={status}
          onValueChange={(value) => setStatus(value as TunnelStatus | "all")}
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
          size="sm"
          onClick={() => void query.refetch()}
          disabled={query.isFetching}
        >
          <RefreshCcwIcon data-icon="inline-start" />
          刷新
        </Button>
      </div>

      {query.isError && (
        <Alert variant="destructive">
          <AlertTitle>通道列表加载失败</AlertTitle>
          <AlertDescription>
            {errorMessage(query.error)}
            <Button variant="outline" size="sm" className="ml-2" onClick={() => void query.refetch()}>
              重试
            </Button>
          </AlertDescription>
        </Alert>
      )}

      {!query.isError && (
        <>
          <p className="text-xs text-muted-foreground md:hidden">
            左右滑动查看全部列（「操作」固定在右侧）
          </p>
          <div className="overflow-hidden rounded-lg border">
            <Table className="min-w-4xl">
              <TableHeader className="bg-muted">
                <TableRow>
                  <TableHead>域名</TableHead>
                  {showOwner && <TableHead>所有者</TableHead>}
                  <TableHead>服务</TableHead>
                  <TableHead>本地目标</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>有效期</TableHead>
                  <TableHead className={STICKY_ACTIONS_HEAD}>
                    <div className="text-right">操作</div>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {query.isPending && items.length === 0 ? (
                  Array.from({ length: 4 }).map((_, index) => (
                    <TableRow key={`skeleton-${index}`}>
                      <TableCell colSpan={showOwner ? 7 : 6}>
                        <Skeleton className="h-6 w-full" />
                      </TableCell>
                    </TableRow>
                  ))
                ) : items.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={showOwner ? 7 : 6} className="whitespace-normal">
                      <Empty className="border-0">
                        <EmptyHeader>
                          <EmptyMedia variant="icon">
                            <CableIcon />
                          </EmptyMedia>
                          <EmptyTitle>{status === "all" ? "还没有通道" : "没有匹配的通道"}</EmptyTitle>
                          <EmptyDescription>
                            点击右上角「创建通道」把本机服务接入官方域名；创建后可复制 frpc 配置。
                          </EmptyDescription>
                        </EmptyHeader>
                      </Empty>
                    </TableCell>
                  </TableRow>
                ) : (
                  items.map((channel) => (
                    <TableRow key={channel.id} className="group">
                      <TableCell>
                        <div className="flex min-w-0 flex-col gap-1">
                          <span className="truncate font-mono text-sm">{channel.fqdn}</span>
                          <div className="flex items-center gap-1">
                            <Button
                              variant="ghost"
                              size="icon-xs"
                              aria-label={`复制 ${channel.fqdn}`}
                              onClick={() => void copyText(channel.url, "已复制完整域名")}
                            >
                              <CopyIcon />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon-xs"
                              aria-label={`打开 ${channel.fqdn}`}
                              render={<a href={channel.url} target="_blank" rel="noreferrer" />}
                            >
                              <ExternalLinkIcon />
                            </Button>
                          </div>
                        </div>
                      </TableCell>
                      {showOwner && (
                        <TableCell className="text-muted-foreground">{channel.username}</TableCell>
                      )}
                      <TableCell>
                        <Badge variant="outline" className="font-mono">
                          {channel.serviceSlug}
                        </Badge>
                      </TableCell>
                      <TableCell className="font-mono text-xs">
                        {channel.targetHost}:{channel.targetPort}
                      </TableCell>
                      <TableCell>
                        <StatusBadge status={channel.status} />
                      </TableCell>
                      <TableCell className="text-muted-foreground">
                        <div className="flex flex-col gap-1 text-xs">
                          <span>到期 {format(new Date(channel.expiresAt), "yyyy-MM-dd HH:mm")}</span>
                          <span>创建 {format(new Date(channel.createdAt), "yyyy-MM-dd HH:mm")}</span>
                          {channel.revokedAt && (
                            <span>吊销 {format(new Date(channel.revokedAt), "yyyy-MM-dd HH:mm")}</span>
                          )}
                        </div>
                      </TableCell>
                      <TableCell className={STICKY_ACTIONS_CELL}>
                        <div className="flex justify-end">
                          {channel.status === "active" ? (
                            <Button variant="ghost" size="sm" onClick={() => setRevokeTarget(channel)}>
                              <Trash2Icon data-icon="inline-start" />
                              吊销
                            </Button>
                          ) : (
                            <span className="text-xs text-muted-foreground">—</span>
                          )}
                        </div>
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>

          <div className="flex items-center justify-between px-1">
            <div className="text-sm text-muted-foreground">
              {query.isFetching && items.length > 0 ? (
                <span className="inline-flex items-center gap-1">
                  <Spinner className="size-3" /> 刷新中
                </span>
              ) : (
                `第 ${total === 0 ? 0 : (page - 1) * pageSize + 1}-${Math.min(page * pageSize, total)} 条，共 ${total} 条`
              )}
            </div>
            <div className="flex items-center gap-2">
              <Button
                variant="outline"
                size="sm"
                onClick={() => setPage((current) => Math.max(1, current - 1))}
                disabled={page <= 1}
              >
                上一页
              </Button>
              <span className="text-sm font-medium">
                第 {page} / {pageCount} 页
              </span>
              <Button
                variant="outline"
                size="sm"
                onClick={() => setPage((current) => Math.min(pageCount, current + 1))}
                disabled={page >= pageCount}
              >
                下一页
              </Button>
            </div>
          </div>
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
      <RevokeTunnelDialog
        target={revokeTarget}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
      />
    </div>
  );
}

function TunnelsSkeleton() {
  return (
    <div className="flex flex-col gap-4">
      <Skeleton className="h-8 w-40" />
      <Skeleton className="h-10 w-full" />
      <Skeleton className="h-64 w-full rounded-xl" />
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
      : options?.example ?? "—";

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
      setFieldError("本地目标须为主机名或 IP（不含 http:// 或端口）");
      return;
    }
    const port = Number.parseInt(targetPort.trim(), 10);
    if (!Number.isInteger(port) || port < 1 || port > 65_535) {
      setFieldError("本地端口须为 1–65535 的整数");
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
          setServerError(errorMessage(error));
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
            通道把本机服务接入 <span className="font-mono">&lt;service&gt;-&lt;username&gt;.site.fde2e.com</span>；
            创建后按提示在本机运行 frpc。
          </DialogDescription>
        </DialogHeader>

        {optionsQuery.isError ? (
          <Alert variant="destructive">
            <AlertTitle>选项加载失败</AlertTitle>
            <AlertDescription>{errorMessage(optionsQuery.error)}</AlertDescription>
          </Alert>
        ) : optionsQuery.isPending || !options ? (
          <div className="flex items-center gap-2 text-sm text-muted-foreground">
            <Spinner /> 加载通道选项…
          </div>
        ) : (
          <div className="flex flex-col gap-4">
            {serverError && (
              <Alert variant="destructive">
                <AlertTitle>创建失败</AlertTitle>
                <AlertDescription>{serverError}</AlertDescription>
              </Alert>
            )}
            <div className="flex flex-col gap-1.5 rounded-lg border bg-muted/40 p-3">
              <span className="text-xs text-muted-foreground">完整域名预览</span>
              <span className="break-all font-mono text-sm">{preview}</span>
              <span className="text-xs text-muted-foreground">
                官方通道服务器 {options.frps.serverAddr}:{options.frps.serverPort}
                {options.frps.tls ? "（TLS）" : ""}；每账号最多 {options.maxActiveChannels} 条生效通道。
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
            <div className="grid gap-4 sm:grid-cols-[1fr_8rem]">
              <Field data-invalid={fieldError ? true : undefined}>
                <FieldLabel htmlFor="tunnel-target-host">本地目标主机</FieldLabel>
                <Input
                  id="tunnel-target-host"
                  className="font-mono"
                  placeholder="127.0.0.1"
                  value={targetHost}
                  aria-invalid={fieldError ? true : undefined}
                  onChange={(event) => setTargetHost(event.target.value)}
                />
              </Field>
              <Field data-invalid={fieldError ? true : undefined}>
                <FieldLabel htmlFor="tunnel-target-port">本地端口</FieldLabel>
                <Input
                  id="tunnel-target-port"
                  inputMode="numeric"
                  className="font-mono"
                  placeholder="8788"
                  value={targetPort}
                  aria-invalid={fieldError ? true : undefined}
                  onChange={(event) => setTargetPort(event.target.value)}
                />
              </Field>
            </div>
            <FieldError>{fieldError}</FieldError>
            <FieldDescription>
              24 小时内最多创建 {options.dailyCreateLimit} 条；默认有效期 {options.expiresDays} 天，
              到期后路由自动吊销。
            </FieldDescription>
          </div>
        )}

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button onClick={submit} disabled={!options || create.isPending || !username}>
            {create.isPending && <Spinner />}
            创建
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
            在本机安装 frpc 后，将下面的配置保存为 <span className="font-mono">frpc.toml</span> 并启动；
            Hive 也支持在 omni 设置向导中一键回填。
          </DialogDescription>
        </DialogHeader>
        {result && (
          <div className="flex flex-col gap-4">
            <Alert>
              <TriangleAlertIcon />
              <AlertTitle>令牌仅本次显示</AlertTitle>
              <AlertDescription>
                关闭后无法再次查看；遗失令牌请吊销本通道后重新创建。请勿把配置发到公开渠道。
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
        )}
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

function RevokeTunnelDialog({
  target,
  onOpenChange,
}: {
  target: TunnelChannel | null;
  onOpenChange: (open: boolean) => void;
}) {
  const revoke = useRevokeTunnel();
  return (
    <AlertDialog open={target !== null} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>吊销通道？</AlertDialogTitle>
          <AlertDialogDescription>
            将立即吊销「{target?.fqdn}」的网关路由（公网请求 404），并拒绝该通道的后续 frpc 登录。
            请同时停止本机 frpc；该通道令牌随后失效。
          </AlertDialogDescription>
        </AlertDialogHeader>
        <Alert>
          <TriangleAlertIcon />
          <AlertTitle>吊销后不可恢复</AlertTitle>
          <AlertDescription>如需继续使用，请重新创建通道并更新本机 frpc 配置。</AlertDescription>
        </Alert>
        <AlertDialogFooter>
          <AlertDialogCancel>取消</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={revoke.isPending}
            onClick={() => {
              if (!target) return;
              revoke.mutate(target.id, {
                onSuccess: () => {
                  toast.success(`已吊销 ${target.fqdn}`);
                  onOpenChange(false);
                },
                onError: (error) => toast.error(errorMessage(error)),
              });
            }}
          >
            {revoke.isPending && <Spinner />}
            确认吊销
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
