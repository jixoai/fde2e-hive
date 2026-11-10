
// FDE2E Hive web —— 域名管理（change tenant-domains-and-site-worker）
//
// 组合层（官方件）：Card/Table/Dialog/AlertDialog/Badge/Field/Select/Empty/Skeleton/Alert。
// 契约：GET /api/domains/options、POST/GET /api/domains、POST /api/domains/:id/release；
//   admin 视图 all=true（全库），普通账号只看自己的域名。
import { useEffect, useMemo, useState } from "react";
import { format } from "date-fns";
import {
  CopyIcon,
  ExternalLinkIcon,
  GlobeIcon,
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
import { ApiError, type Domain, type DomainStatus, type TargetKind } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import {
  useApplyDomain,
  useDomainOptions,
  useDomains,
  useMe,
  useReleaseDomain,
} from "@/lib/hooks";

import { useScope } from "@/lib/scope";

const STICKY_ACTIONS_HEAD = "sticky right-0 border-l bg-muted";
const STICKY_ACTIONS_CELL = "sticky right-0 border-l bg-background group-hover:bg-muted/50";

const targetKindLabel: Record<TargetKind, string> = {
  channel: "通道（channel）",
  upstream: "直连（upstream）",
};

async function copyText(text: string, label = "已复制") {
  try {
    await navigator.clipboard.writeText(text);
    toast.success(label);
  } catch {
    toast.error("复制失败，请手动选择并复制");
  }
}

function StatusBadge({ status }: { status: DomainStatus }) {
  return status === "active" ? (
    <Badge variant="secondary">生效中</Badge>
  ) : (
    <Badge variant="outline" className="text-muted-foreground">
      已释放
    </Badge>
  );
}

export function DomainsPage() {
  const me = useMe();
  /* 作用域切换器（spec console-ux）：`全站` 视图才看得到「所有者」列与全库数据。 */
  const { scope } = useScope();
  const showOwner = scope === "all";

  const [page, setPage] = useState(1);
  const pageSize = 20;
  const [status, setStatus] = useState<DomainStatus | "all">("all");
  const [applyOpen, setApplyOpen] = useState(false);
  const [releaseTarget, setReleaseTarget] = useState<Domain | null>(null);

  useEffect(() => {
    setPage(1);
  }, [status]);

  const query = useDomains({ page, pageSize, status, all: showOwner });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const pageCount = Math.max(1, Math.ceil(total / pageSize));

  if (me.isPending) {
    return <DomainsSkeleton />;
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="cn-font-heading text-lg font-semibold">域名管理</h1>
          <p className="text-sm text-muted-foreground">
            {query.isError
              ? "列表暂不可用"
              : showOwner
                ? `共 ${total} 个域名（全站视图）；域名形如 <service>-<username>.site.fde2e.com`
                : `共 ${total} 个域名；域名形如 <service>-<username>.site.fde2e.com`}
          </p>
        </div>
        <Button size="sm" onClick={() => setApplyOpen(true)} disabled={!me.data?.account.username}>
          <PlusIcon data-icon="inline-start" />
          申请域名
        </Button>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <Select
          value={status}
          onValueChange={(value) => setStatus(value as DomainStatus | "all")}
          items={[
            { label: "全部状态", value: "all" },
            { label: "生效中", value: "active" },
            { label: "已释放", value: "released" },
          ]}
        >
          <SelectTrigger className="w-36" aria-label="筛选域名状态">
            <SelectValue placeholder="全部状态" />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value="all">全部状态</SelectItem>
              <SelectItem value="active">生效中</SelectItem>
              <SelectItem value="released">已释放</SelectItem>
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
          <AlertTitle>域名列表加载失败</AlertTitle>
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
                  <TableHead>目标</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>创建 / 释放</TableHead>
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
                            <GlobeIcon />
                          </EmptyMedia>
                          <EmptyTitle>{status === "all" ? "还没有域名" : "没有匹配的域名"}</EmptyTitle>
                          <EmptyDescription>
                            点击右上角「申请域名」为你的账号开通一个 site.fde2e.com 域名。
                          </EmptyDescription>
                        </EmptyHeader>
                      </Empty>
                    </TableCell>
                  </TableRow>
                ) : (
                  items.map((domain) => (
                    <TableRow key={domain.id} className="group">
                      <TableCell>
                        <div className="flex min-w-0 flex-col gap-1">
                          <span className="truncate font-mono text-sm">{domain.fqdn}</span>
                          <div className="flex items-center gap-1">
                            <Button
                              variant="ghost"
                              size="icon-xs"
                              aria-label={`复制 ${domain.fqdn}`}
                              onClick={() => void copyText(domain.url, "已复制完整域名")}
                            >
                              <CopyIcon />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon-xs"
                              aria-label={`打开 ${domain.fqdn}`}
                              render={<a href={domain.url} target="_blank" rel="noreferrer" />}
                              nativeButton={false}
                            >
                              <ExternalLinkIcon />
                            </Button>
                          </div>
                        </div>
                      </TableCell>
                      {showOwner && (
                        <TableCell className="text-muted-foreground">
                          {domain.username ?? domain.userId}
                        </TableCell>
                      )}
                      <TableCell>
                        <Badge variant="outline" className="font-mono">
                          {domain.serviceSlug}
                        </Badge>
                      </TableCell>
                      <TableCell className="max-w-56">
                        <div className="flex flex-col gap-1">
                          <span className="text-xs text-muted-foreground">
                            {targetKindLabel[domain.targetKind]}
                          </span>
                          <span className="truncate font-mono text-xs">{domain.target}</span>
                        </div>
                      </TableCell>
                      <TableCell>
                        <StatusBadge status={domain.status} />
                      </TableCell>
                      <TableCell className="text-muted-foreground">
                        <div className="flex flex-col gap-1 text-xs">
                          <span>创建 {format(new Date(domain.createdAt), "yyyy-MM-dd HH:mm")}</span>
                          {domain.releasedAt && (
                            <span>释放 {format(new Date(domain.releasedAt), "yyyy-MM-dd HH:mm")}</span>
                          )}
                          {domain.status === "released" && domain.cooldownUntil && (
                            <span className="text-warning">
                              冷却至 {format(new Date(domain.cooldownUntil), "yyyy-MM-dd HH:mm")}
                            </span>
                          )}
                        </div>
                      </TableCell>
                      <TableCell className={STICKY_ACTIONS_CELL}>
                        <div className="flex justify-end">
                          {domain.status === "active" ? (
                            <Button
                              variant="ghost"
                              size="sm"
                              onClick={() => setReleaseTarget(domain)}
                            >
                              <Trash2Icon data-icon="inline-start" />
                              释放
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

      <ApplyDomainDialog open={applyOpen} onOpenChange={setApplyOpen} />
      <ReleaseDomainDialog
        target={releaseTarget}
        onOpenChange={(open) => {
          if (!open) setReleaseTarget(null);
        }}
      />
    </div>
  );
}

function DomainsSkeleton() {
  return (
    <div className="flex flex-col gap-4">
      <Skeleton className="h-8 w-40" />
      <Skeleton className="h-10 w-full" />
      <Skeleton className="h-64 w-full rounded-xl" />
    </div>
  );
}

function ApplyDomainDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const optionsQuery = useDomainOptions();
  const me = useMe();
  const applyDomain = useApplyDomain();
  const [serviceSlug, setServiceSlug] = useState("");
  const [targetKind, setTargetKind] = useState<TargetKind>("upstream");
  const [target, setTarget] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);

  const options = optionsQuery.data;
  useEffect(() => {
    if (open && options && !serviceSlug) {
      setServiceSlug(options.serviceSlugs[0] ?? "");
    }
  }, [open, options, serviceSlug]);

  const username = me.data?.account.username ?? "";
  const preview =
    options && username && serviceSlug
      ? `${serviceSlug}-${username}.${options.siteDomain}`
      : options?.example ?? "—";

  const reset = () => {
    setServiceSlug("");
    setTargetKind("upstream");
    setTarget("");
    setFieldError(null);
    setServerError(null);
  };

  const submit = () => {
    if (!options) return;
    if (!options.serviceSlugs.includes(serviceSlug)) {
      setFieldError("请选择服务");
      return;
    }
    const trimmed = target.trim();
    if (!/^https?:\/\/\S+$/i.test(trimmed)) {
      setFieldError("目标须为 http(s):// 开头的完整地址");
      return;
    }
    setFieldError(null);
    setServerError(null);
    applyDomain.mutate(
      { serviceSlug, targetKind, target: trimmed },
      {
        onSuccess: (result) => {
          toast.success(`已开通 ${result.domain.fqdn}`);
          reset();
          onOpenChange(false);
        },
        onError: (error) => {
          if (error instanceof ApiError && error.code === "E_DOMAIN_CONFLICT") {
            setFieldError(error.message);
            return;
          }
          if (error instanceof ApiError && error.code === "E_DOMAIN_COOLDOWN") {
            setServerError(error.message);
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
          <DialogTitle>申请域名</DialogTitle>
          <DialogDescription>
            域名将绑定到当前账号的用户名；服务名来自白名单，完整域名即时预览。
          </DialogDescription>
        </DialogHeader>

        {optionsQuery.isError ? (
          <Alert variant="destructive">
            <AlertTitle>选项加载失败</AlertTitle>
            <AlertDescription>{errorMessage(optionsQuery.error)}</AlertDescription>
          </Alert>
        ) : optionsQuery.isPending || !options ? (
          <div className="flex items-center gap-2 text-sm text-muted-foreground">
            <Spinner /> 加载服务选项…
          </div>
        ) : (
          <div className="flex flex-col gap-4">
            {serverError && (
              <Alert variant="destructive">
                <AlertTitle>申请失败</AlertTitle>
                <AlertDescription>{serverError}</AlertDescription>
              </Alert>
            )}
            <div className="flex flex-col gap-1.5 rounded-lg border bg-muted/40 p-3">
              <span className="text-xs text-muted-foreground">完整域名预览</span>
              <span className="break-all font-mono text-sm">{preview}</span>
              <span className="text-xs text-muted-foreground">
                释放后同一域名有 {options.cooldownDays} 天冷却期（防抢注）。
              </span>
            </div>
            <Field>
              <FieldLabel htmlFor="domain-service">服务</FieldLabel>
              <Select
                value={serviceSlug}
                onValueChange={(value) => setServiceSlug(String(value))}
                items={options.serviceSlugs.map((slug) => ({ label: slug, value: slug }))}
              >
                <SelectTrigger id="domain-service" className="w-full">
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
            <Field>
              <FieldLabel htmlFor="domain-target-kind">目标类型</FieldLabel>
              <Select
                value={targetKind}
                onValueChange={(value) => setTargetKind(value as TargetKind)}
                items={[
                  { label: targetKindLabel.upstream, value: "upstream" },
                  { label: targetKindLabel.channel, value: "channel" },
                ]}
              >
                <SelectTrigger id="domain-target-kind" className="w-full">
                  <SelectValue placeholder="选择目标类型" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="upstream">{targetKindLabel.upstream}</SelectItem>
                    <SelectItem value="channel">{targetKindLabel.channel}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
              <FieldDescription>
                本期两种类型都按 http(s) 上游代理；tunnel 接入后 channel 将自动解析到隧道站点。
              </FieldDescription>
            </Field>
            <Field data-invalid={fieldError ? true : undefined}>
              <FieldLabel htmlFor="domain-target">目标地址</FieldLabel>
              <Input
                id="domain-target"
                className="font-mono"
                placeholder="http://127.0.0.1:8080"
                value={target}
                aria-invalid={fieldError ? true : undefined}
                onChange={(event) => setTarget(event.target.value)}
              />
              <FieldError>{fieldError}</FieldError>
            </Field>
          </div>
        )}

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button
            onClick={submit}
            disabled={!options || applyDomain.isPending || !username}
          >
            {applyDomain.isPending && <Spinner />}
            申请
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ReleaseDomainDialog({
  target,
  onOpenChange,
}: {
  target: Domain | null;
  onOpenChange: (open: boolean) => void;
}) {
  const release = useReleaseDomain();
  const options = useDomainOptions();
  return (
    <AlertDialog open={target !== null} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>释放域名？</AlertDialogTitle>
          <AlertDialogDescription>
            将立即从网关吊销「{target?.fqdn}」的路由；释放后进入冷却期，期间任何人都无法重新申请该
            域名。
          </AlertDialogDescription>
        </AlertDialogHeader>
        <Alert>
          <TriangleAlertIcon />
          <AlertTitle>释放后冷却 {options.data?.cooldownDays ?? 30} 天</AlertTitle>
          <AlertDescription>
            冷却期内同一域名不可重新申请（防抢注）；冷却期满后可再次申请。
          </AlertDescription>
        </Alert>
        <AlertDialogFooter>
          <AlertDialogCancel>取消</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={release.isPending}
            onClick={() => {
              if (!target) return;
              release.mutate(target.id, {
                onSuccess: () => {
                  toast.success(`已释放 ${target.fqdn}`);
                  onOpenChange(false);
                },
                onError: (error) => toast.error(errorMessage(error)),
              });
            }}
          >
            {release.isPending && <Spinner />}
            确认释放
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
