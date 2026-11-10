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
  CopyIcon,
  ExternalLinkIcon,
  PlusIcon,
  RefreshCcwIcon,
  Trash2Icon,
  TriangleAlertIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { DataPagination } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { RowActions } from "@/components/blocks/row-actions";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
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
import { DropdownMenuItem, DropdownMenuSeparator } from "@/components/ui/dropdown-menu";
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

const STATUS_VALUES = ["active", "revoked", "expired"] as const;

const STICKY_ACTIONS_HEAD = "sticky right-0 border-l bg-muted";
const STICKY_ACTIONS_CELL = "sticky right-0 border-l bg-background group-hover:bg-row-hover";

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

function StatusBadge({ status }: { status: TunnelStatus }) {
  return status === "active" ? (
    <Badge variant="secondary">{statusLabel.active}</Badge>
  ) : (
    <Badge variant="outline" className="text-muted-foreground">
      {statusLabel[status]}
    </Badge>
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
        description="创建通道后复制 frpc 配置即可把本机服务接入公网；到期自动吊销。"
        actions={
          <Button onClick={() => setCreateOpen(true)}>
            <PlusIcon data-icon="inline-start" />
            创建通道
          </Button>
        }
      />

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

      {query.isError ? (
        <ErrorState
          title="通道暂时无法加载"
          message={errorMessage(query.error)}
          code={query.error instanceof ApiError ? query.error.code : null}
          onRetry={() => void query.refetch()}
        />
      ) : (
        <>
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
                            <StatusBadge status={channel.status} />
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
                        <StatusBadge status={channel.status} />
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

          <DataPagination
            page={list.page}
            pageSize={list.pageSize}
            total={total}
            hrefFor={list.hrefFor}
            onPageChange={list.setPage}
            onPageSizeChange={list.setPageSize}
          />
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
            将立即吊销「{revokeTarget?.fqdn}」的网关路由（公网请求返回 404），并拒绝该通道的后续
            frpc 登录；请同时停止本机 frpc。此操作不可撤销。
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
            通道把本机服务接入 <span className="font-mono">&lt;service&gt;-&lt;username&gt;.site.fde2e.com</span>
            ；创建后按提示在本机运行 frpc。
          </DialogDescription>
        </DialogHeader>

        {optionsQuery.isError ? (
          <Alert variant="destructive">
            <AlertTitle>通道选项暂时无法加载</AlertTitle>
            <AlertDescription>{errorMessage(optionsQuery.error)}</AlertDescription>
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
