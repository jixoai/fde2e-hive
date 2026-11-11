// FDE2E Hive web —— 域名（design §2.3 域名为 canonical 页，作用域自适应）
//
// 形态：PageHeader（标题/说明/主操作）+ Toolbar（状态筛选/刷新）+ 官方 Table（行操作收敛为
// 单一 `⋯` 菜单）+ 服务端分页。危险操作「释放域名」＝ type-to-confirm（键入完整域名）。
// 作用域：`全站`（仅 admin）下追加「所有者」列与全库数据；切换不换页。
//
// 契约沿用 `lib/api.ts`（GET/POST /api/domains、POST /api/domains/:id/release）——
// 后端无搜索/排序参数，故本页**不呈现**搜索框与表头排序（禁假数据；design §3.2）。
import { useState } from "react";
import {
  ChevronDownIcon,
  CopyIcon,
  ExternalLinkIcon,
  GlobeIcon,
  PlusIcon,
  RefreshCcwIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import {
  CopyableId,
  copyToClipboard,
} from "@/components/blocks/copy-button";
import { DataPagination } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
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
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu";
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
import { ApiError, type Domain, type DomainStatus, type TargetKind } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import {
  useApplyDomain,
  useDomainOptions,
  useDomains,
  useMe,
  useReleaseDomain,
} from "@/lib/hooks";
import { useListQueryState, useResetPageOnChange } from "@/lib/list-params";
import { useScope } from "@/lib/scope";
import { toneFor } from "@/lib/status";

const STATUS_VALUES = ["active", "released"] as const;

/** 一级视图文案（语义色调由 `toneFor("domain", …)` 决定；文案与筛选下拉同源）。 */
const statusLabel: Record<DomainStatus, string> = {
  active: "生效中",
  released: "已释放",
};

const STICKY_ACTIONS_HEAD = "sticky right-0 border-l bg-surface-header";
const STICKY_ACTIONS_CELL = "sticky right-0 border-l bg-surface-card group-hover:bg-row-hover";

/** 目标类型人话标签；原始枚举值只在对话框的「技术说明」折叠区出现。 */
const targetKindLabel: Record<TargetKind, string> = {
  channel: "经通道转发",
  upstream: "直连地址",
};

const targetKindHint: Record<TargetKind, string> = {
  upstream: "直连：把域名访问直接转发到你填写的服务地址（本机或内网服务）。",
  channel: "经通道：填写一个通道站点地址；通道域名变化时按新地址重新申请。",
};

const targetKindPlaceholder: Record<TargetKind, string> = {
  upstream: "http://127.0.0.1:8080",
  channel: "https://app-alice.site.fde2e.com",
};

export function DomainsPage() {
  const { scope } = useScope();
  const showOwner = scope === "all";

  const list = useListQueryState({ basePath: "/domains", statusValues: STATUS_VALUES });
  useResetPageOnChange(scope, list.setPage);

  const query = useDomains({
    page: list.page,
    pageSize: list.pageSize,
    status: list.status,
    all: showOwner,
  });
  const options = useDomainOptions();
  const items = query.data?.items ?? [];
  const total = query.data?.total ?? 0;
  const columns = showOwner ? 7 : 6;

  const [applyOpen, setApplyOpen] = useState(false);
  const [releaseTarget, setReleaseTarget] = useState<Domain | null>(null);
  const release = useReleaseDomain();

  /* 工具行（状态筛选/刷新）：错误态也保留（与改版前一致，错误块替换的是表格区）。 */
  const toolbar = (
    <Toolbar>
      <Select
        value={list.status}
        onValueChange={(value) => list.setStatus(value as DomainStatus | "all")}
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
  );

  return (
    <>
      <ListPageLayout
        header={
          <PageHeader
            title="域名"
            description="为你的服务开通 site.fde2e.com 子域名，把本机服务接上公网。"
            actions={
              <Button onClick={() => setApplyOpen(true)}>
                <PlusIcon data-icon="inline-start" />
                申请域名
              </Button>
            }
          />
        }
        toolbar={toolbar}
        isEmpty={total === 0}
        footer={
          <DataPagination
            page={list.page}
            pageSize={list.pageSize}
            total={total}
            hrefFor={list.hrefFor}
            onPageChange={list.setPage}
            onPageSizeChange={list.setPageSize}
          />
        }
      >
        {query.isError ? (
          <ErrorState
            title="域名暂时无法加载"
            message={errorMessage(query.error)}
            code={query.error instanceof ApiError ? query.error.code : null}
            onRetry={() => void query.refetch()}
          />
        ) : (
          <div className="overflow-hidden rounded-lg border">
            <Table className="md:min-w-4xl">
              <TableCaption className="sr-only">域名列表</TableCaption>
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
                    目标
                  </TableHead>
                  <TableHead scope="col" className="max-md:hidden">
                    状态
                  </TableHead>
                  <TableHead scope="col" className="max-md:hidden">
                    时间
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
                      icon={<GlobeIcon />}
                      title={list.status === "all" ? "还没有域名" : "没有匹配的域名"}
                      description={
                        list.status === "all"
                          ? "申请一个 site.fde2e.com 域名，把本机服务接上公网。"
                          : "切换状态筛选可查看其他域名。"
                      }
                      action={
                        list.status === "all" ? (
                          <Button onClick={() => setApplyOpen(true)}>
                            <PlusIcon data-icon="inline-start" />
                            申请域名
                          </Button>
                        ) : (
                          <Button variant="outline" onClick={() => list.setStatus("all")}>
                            查看全部域名
                          </Button>
                        )
                      }
                    />
                  </TableStateRow>
                ) : (
                  items.map((domain) => (
                    <TableRow key={domain.id} className="group">
                      <TableCell className="font-mono text-sm">
                        <div className="flex flex-col gap-1">
                          {/* 域名是一级可复制标识：点击即复制全文（不遮码——域名本身不敏感）。 */}
                          <CopyableId
                            value={domain.fqdn}
                            masked={false}
                            label="复制域名"
                            className="break-all md:whitespace-nowrap"
                          />
                          {/* 窄屏列删减：服务并入主列，避免为次要列横滚。 */}
                          <Badge variant="outline" className="w-fit font-mono md:hidden">
                            {domain.serviceSlug}
                          </Badge>
                          {showOwner ? (
                            <span className="text-xs text-muted-foreground md:hidden">
                              {domain.username ?? domain.userId}
                            </span>
                          ) : null}
                          {/* 状态也是窄屏主字段：并入主列，窄屏表格只剩「域名 + 操作」两列。 */}
                          <span className="md:hidden">
                            <StatusBadge
                              tone={toneFor("domain", domain.status).tone}
                              label={statusLabel[domain.status]}
                            />
                          </span>
                        </div>
                      </TableCell>
                      {showOwner ? (
                        <TableCell className="text-muted-foreground max-md:hidden">
                          {domain.username ?? domain.userId}
                        </TableCell>
                      ) : null}
                      <TableCell className="max-md:hidden">
                        <Badge variant="outline" className="font-mono">
                          {domain.serviceSlug}
                        </Badge>
                      </TableCell>
                      <TableCell className="max-w-56 max-md:hidden">
                        <div className="flex flex-col gap-1">
                          <span className="text-xs text-muted-foreground">
                            {targetKindLabel[domain.targetKind]}
                          </span>
                          <span className="truncate font-mono text-xs">{domain.target}</span>
                        </div>
                      </TableCell>
                      <TableCell className="max-md:hidden">
                        <StatusBadge
                          tone={toneFor("domain", domain.status).tone}
                          label={statusLabel[domain.status]}
                        />
                      </TableCell>
                      <TableCell className="text-muted-foreground max-md:hidden">
                        <div className="flex flex-col gap-1 text-xs">
                          <span>创建 {formatDateTime(domain.createdAt)}</span>
                          {domain.releasedAt ? (
                            <span>释放 {formatDateTime(domain.releasedAt)}</span>
                          ) : null}
                          {domain.status === "released" && domain.cooldownUntil ? (
                            <span className="text-warning">
                              冷却至 {formatDateTime(domain.cooldownUntil)}
                            </span>
                          ) : null}
                        </div>
                      </TableCell>
                      <TableCell className={STICKY_ACTIONS_CELL}>
                        <div className="flex justify-end">
                          <RowActions label={`域名 ${domain.fqdn} 的更多操作`}>
                            <DropdownMenuItem
                              onClick={() => {
                                /* 菜单项保持 menuitem 语义（不嵌按钮）；复制与回执走共享 copyToClipboard。 */
                                void copyToClipboard(domain.fqdn);
                              }}
                            >
                              <CopyIcon />
                              复制域名
                            </DropdownMenuItem>
                            <DropdownMenuItem
                              render={<a href={domain.url} target="_blank" rel="noreferrer" />}
                            >
                              <ExternalLinkIcon />
                              打开域名
                            </DropdownMenuItem>
                            {domain.status === "active" ? (
                              <>
                                <DropdownMenuSeparator />
                                <DropdownMenuItem
                                  variant="destructive"
                                  onClick={() => setReleaseTarget(domain)}
                                >
                                  <Trash2Icon />
                                  释放域名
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
        )}
      </ListPageLayout>

      <ApplyDomainDialog open={applyOpen} onOpenChange={setApplyOpen} />
      <ConfirmDestructive
        open={releaseTarget !== null}
        onOpenChange={(open) => {
          if (!open) setReleaseTarget(null);
        }}
        title="释放域名？"
        description={
          <>
            将立即从网关吊销「{releaseTarget?.fqdn}」的路由；释放后进入{" "}
            {options.data?.cooldownDays ?? 30} 天冷却期，期间任何人都无法重新申请该域名。
            此操作不可撤销。
          </>
        }
        confirmLabel="释放域名"
        confirmWord={releaseTarget?.fqdn}
        confirmWordHint="键入完整域名（区分大小写）；释放后不可撤销。"
        pending={release.isPending}
        onConfirm={() => {
          const target = releaseTarget;
          if (!target) return;
          release.mutate(target.id, {
            onSuccess: () => {
              toast.success(`已释放 ${target.fqdn}`);
              setReleaseTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </>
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
  const username = me.data?.account.username ?? "";
  const effectSlug = serviceSlug || (options?.serviceSlugs[0] ?? "");
  const preview =
    options && username && effectSlug
      ? `${effectSlug}-${username}.${options.siteDomain}`
      : (options?.example ?? "—");

  const reset = () => {
    setServiceSlug("");
    setTargetKind("upstream");
    setTarget("");
    setFieldError(null);
    setServerError(null);
  };

  const submit = () => {
    if (!options) return;
    if (!options.serviceSlugs.includes(effectSlug)) {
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
      { serviceSlug: effectSlug, targetKind, target: trimmed },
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
            域名绑定到当前账号的用户名；服务名来自白名单，完整域名即时预览。
          </DialogDescription>
        </DialogHeader>

        {optionsQuery.isError ? (
          <Alert variant="destructive">
            <AlertTitle>服务选项暂时无法加载</AlertTitle>
            <AlertDescription>{errorMessage(optionsQuery.error)}</AlertDescription>
          </Alert>
        ) : optionsQuery.isPending || !options ? (
          <div className="flex items-center gap-2 text-sm text-muted-foreground">
            <Spinner /> 加载服务选项…
          </div>
        ) : (
          <div className="flex flex-col gap-4">
            {serverError ? (
              <Alert variant="destructive">
                <AlertTitle>申请失败</AlertTitle>
                <AlertDescription>{serverError}</AlertDescription>
              </Alert>
            ) : null}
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
                value={effectSlug}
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
              <FieldDescription>{targetKindHint[targetKind]}</FieldDescription>
              <Collapsible>
                <CollapsibleTrigger className="inline-flex items-center gap-1 text-xs text-muted-foreground underline-offset-4 hover:underline">
                  技术说明
                  <ChevronDownIcon className="size-3" />
                </CollapsibleTrigger>
                <CollapsibleContent className="mt-1 flex flex-col gap-1 text-xs text-muted-foreground">
                  <span className="font-mono">targetKind={targetKind}</span>
                  <span>
                    当前网关对两种类型都按 http(s) 地址代理；channel 为后续通道自动解析预留。
                  </span>
                </CollapsibleContent>
              </Collapsible>
            </Field>
            <Field data-invalid={fieldError ? true : undefined}>
              <FieldLabel htmlFor="domain-target">目标地址</FieldLabel>
              <Input
                id="domain-target"
                className="font-mono"
                placeholder={targetKindPlaceholder[targetKind]}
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
            {applyDomain.isPending ? <Spinner data-icon="inline-start" /> : null}
            申请域名
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
