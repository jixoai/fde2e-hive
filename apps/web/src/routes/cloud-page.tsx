// FDE2E Hive web —— 云资源 `/cloud`（UCloud V1：ULightHost / UHost 只读盘点 + start/stop/reboot）
//
// 权限：路由层 AdminOnly（仅 admin）；页面内再按能力门判定（cloud:read 查看 / cloud:operate 操作），
// 缺少能力时给出能力不足说明；机器令牌与 URL 令牌由后端拒绝。
// 五态：加载骨架 / 空（账号已连通，暂无云主机）/ 错误可重试 / 权限不足 / 成功；未配置 UCloud 时
// 显示 env 键名配置指引（不显示值）。动作退回 start/stop/reboot 三类：start 轻确认，
// stop/reboot 对话框明示「会中断服务」并要求确认；成功后乐观更新 + 局部刷新。
// 移动端（<1024）：轻量云主机与云主机分组卡片单列，操作按钮 44px 热区。
import { useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useIsMobile } from "@/hooks/use-mobile";
import {
  CloudIcon,
  CloudOffIcon,
  PlayIcon,
  RefreshCwIcon,
  RotateCwIcon,
  ServerIcon,
  SquareIcon,
  TriangleAlertIcon,
  ZapIcon,
  type LucideIcon,
} from "lucide-react";
import { toast } from "sonner";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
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
  Item,
  ItemActions,
  ItemContent,
  ItemTitle,
} from "@/components/ui/item";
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
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ApiError } from "@/lib/api";
import { CapabilityDenied, useCapabilities } from "@/lib/capability-gate";
import { capabilityLabel } from "@/lib/capability-labels";
import type {
  CloudAction,
  CloudInstance,
  CloudInstanceKind,
  CloudInstanceState,
  CloudRegionError,
  CloudSpecs,
} from "@/lib/cloud-api";
import {
  applyOptimisticState,
  useCloudAction,
  useCloudInstances,
  useCloudProviders,
} from "@/lib/cloud-hooks";
import { errorInfo, humanizeErrorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { toneFor } from "@/lib/status";
import { cn } from "@/lib/utils";

const PAGE_TITLE = "云资源";
const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

const KIND_LABEL: Record<CloudInstanceKind, string> = {
  ulighthost: "轻量云主机",
  uhost: "云主机",
};

const KIND_GROUPS: ReadonlyArray<{ kind: CloudInstanceKind; label: string; icon: LucideIcon }> = [
  { kind: "ulighthost", label: "轻量云主机", icon: ZapIcon },
  { kind: "uhost", label: "云主机", icon: ServerIcon },
];

const ACTION_LABEL: Record<CloudAction, string> = {
  start: "启动",
  stop: "停止",
  reboot: "重启",
};

const ACTION_ICON: Record<CloudAction, LucideIcon> = {
  start: PlayIcon,
  stop: SquareIcon,
  reboot: RotateCwIcon,
};

const ACTION_DIALOG_META: Record<
  CloudAction,
  { title: string; confirmLabel: string; destructive: boolean; successLabel: string; failureLabel: string }
> = {
  start: {
    title: "启动云主机",
    confirmLabel: "启动实例",
    destructive: false,
    successLabel: "已启动",
    failureLabel: "启动失败",
  },
  stop: {
    title: "停止云主机",
    confirmLabel: "停止实例",
    destructive: true,
    successLabel: "已停止",
    failureLabel: "停止失败",
  },
  reboot: {
    title: "重启云主机",
    confirmLabel: "重启实例",
    destructive: true,
    successLabel: "已重启",
    failureLabel: "重启失败",
  },
};

/** 各状态下可执行的 V1 非破坏性生命周期动作（过渡态/未知态不提供动作）。 */
const STATE_ACTIONS: Record<CloudInstanceState, CloudAction[]> = {
  running: ["stop", "reboot"],
  stopped: ["start"],
  starting: [],
  stopping: [],
  unknown: [],
};

const STATE_FILTER_OPTIONS = [
  { value: "all", label: "全部状态" },
  { value: "running", label: "运行中" },
  { value: "stopped", label: "已停止" },
  { value: "starting", label: "启动中" },
  { value: "stopping", label: "停止中" },
  { value: "unknown", label: "未知状态" },
] as const;

const KIND_FILTER_OPTIONS = [
  { value: "all", label: "全部类型" },
  { value: "ulighthost", label: "轻量云主机" },
  { value: "uhost", label: "云主机" },
] as const;

/**
 * `errors[].code` 稳定错误码 → 可读中文（与 backend `ucloudrpc.ErrorText` 同口径）。
 * 绝不透出上游 Message；未知码回退通用人话。
 */
export function cloudRegionErrorText(code: string): string {
  const raw = code.trim().toLowerCase();
  switch (raw) {
    case "invalid_response":
      return "UCloud 服务响应异常";
    case "transport_error":
    case "network":
      return "无法连接 UCloud 服务";
    case "timeout":
      return "UCloud 请求超时";
    case "response_too_large":
      return "UCloud 服务响应过大";
    case "missing_credentials":
      return "UCloud 凭证未配置";
    case "invalid_request":
      return "请求构造失败";
    case "provider_error":
      return "云服务拒绝请求";
    case "region_discovery_failed":
      return "无法获取 UCloud 地域列表";
  }
  const retCode = /^retcode_(-?\d+)$/.exec(raw);
  if (retCode) {
    const n = Number(retCode[1]);
    if ([170, 171, 172].includes(n)) return "UCloud 凭证校验失败";
    if ([150, 173, 178, 240].includes(n)) return "UCloud 账号权限不足";
    if ([162, 163].includes(n)) return "UCloud 地域不存在";
    if ([140, 154, 229, 230].includes(n)) return "UCloud 请求参数不合法";
    if (n === 160) return "UCloud 账户余额不足";
    if (n === 161) return "UCloud 配额不足";
    if (n === 164) return "UCloud 禁止操作该资源";
    if (n === 165) return "UCloud 请求过于频繁";
    if ([-1, 100, 110, 130, 151, 152, 153].includes(n)) return "UCloud 服务暂时不可用";
    if (n === 301) return "UCloud 登录 IP 受限";
    return "UCloud 拒绝请求";
  }
  if (raw === "http_429") return "UCloud 请求过于频繁";
  if (/^http_5\d\d$/.test(raw)) return "UCloud 服务暂时不可用";
  if (/^http_\d+$/.test(raw)) return "UCloud 拒绝请求";
  return "云服务拒绝请求";
}

/**
 * 扫描失败地域的展示文案：`<地域>：<稳定码人话>`（不出现上游原文）。
 * 按地域去重并稳定排序，保证多地域输出可预期。
 */
export function formatRegionErrors(errors: readonly CloudRegionError[]): string {
  const unique = new Map<string, string>();
  for (const entry of errors) {
    unique.set(entry.region, cloudRegionErrorText(entry.code));
  }
  return [...unique.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([region, text]) => `${region}（${[...errors].find((e) => e.region === region)?.code ?? "unknown"}）：${text}`)
    .join("；");
}

type ActionTarget = { instance: CloudInstance; action: CloudAction };

function isForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

/** 动作失败的人话理由：优先业务中文原句，其次错误分型的建议动作；永不透出上游英文原文。 */
function actionErrorMessage(error: unknown): string {
  return humanizeErrorMessage(error, "操作失败，请稍后重试。");
}

/** 页面级错误文案：只取错误分型的人话信息（不透出上游英文原文）。 */
function loadErrorMessage(error: unknown): string {
  return errorInfo(error).message;
}

function formatSpecs(specs: CloudSpecs): string {
  return `${specs.cpu} 核 · ${specs.memoryGb} GB 内存 · ${specs.diskGb} GB 磁盘`;
}

function formatIps(ips: readonly string[]): string {
  return ips.length > 0 ? ips.join(", ") : "—";
}

function regionZoneText(item: CloudInstance): string {
  return item.zone ? `${item.region} / ${item.zone}` : item.region;
}

function actionDescription(action: CloudAction, instance: CloudInstance): string {
  const name = instance.name;
  const place = regionZoneText(instance);
  switch (action) {
    case "start":
      return `启动「${name}」（${place}）；启动完成后实例恢复对外服务。`;
    case "stop":
      return `停止「${name}」（${place}）会中断服务，实例上的业务将不可用。`;
    case "reboot":
      return `重启「${name}」（${place}）会中断服务，重启期间实例上的业务将不可用。`;
  }
}

function refreshMetaText(query: {
  isPending: boolean;
  isFetching: boolean;
  isError: boolean;
  dataUpdatedAt: number;
}): string {
  if (query.isPending || query.isFetching) return "加载中…";
  if (query.isError && query.dataUpdatedAt <= 0) return "上次刷新失败";
  if (query.dataUpdatedAt > 0) {
    return `上次刷新 ${formatDateTime(query.dataUpdatedAt)} · 60 秒内复用缓存`;
  }
  return "尚未刷新";
}

function CloudSkeleton({ isMobile }: { isMobile: boolean }) {
  return (
    <div role="status" aria-label="加载中" className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <Skeleton className="h-8 w-36" />
        <Skeleton className="h-8 w-28" />
        <Skeleton className="h-8 w-28" />
      </div>
      {isMobile ? (
        <MobileCardSkeleton rows={2} />
      ) : (
        <div className="overflow-hidden rounded-lg border">
          <Table>
            <TableBody>
              <TableSkeletonRows rows={3} columns={8} />
            </TableBody>
          </Table>
        </div>
      )}
    </div>
  );
}

function InstanceActionButtons({
  item,
  actions,
  pendingAction,
  canOperate,
  onAction,
  className,
}: {
  item: CloudInstance;
  actions: CloudAction[];
  /** 该实例当前正在执行的动作（无则 null）。 */
  pendingAction: CloudAction | null;
  /** 是否有 cloud:operate：无能力时按钮禁用并带说明，不静默消失。 */
  canOperate: boolean;
  onAction: (item: CloudInstance, action: CloudAction) => void;
  className?: string;
}) {
  if (!canOperate) {
    return (
      <span
        data-slot="cloud-operate-denied"
        title="操作需要 cloud:operate 能力"
        className={cn("text-xs text-muted-foreground", className)}
      >
        仅可查看
      </span>
    );
  }
  return (
    <div className={cn("flex flex-nowrap items-center justify-end gap-1.5", className)}>
      {actions.map((action) => {
        const ActionIcon = ACTION_ICON[action];
        const busy = pendingAction === action;
        return (
          <Button
            key={action}
            size="sm"
            variant="outline"
            className={TOUCH_BUTTON}
            aria-label={`${ACTION_LABEL[action]} ${item.name}`}
            disabled={pendingAction !== null}
            onClick={() => onAction(item, action)}
          >
            {busy ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <ActionIcon data-icon="inline-start" />
            )}
            {ACTION_LABEL[action]}
          </Button>
        );
      })}
    </div>
  );
}

export function CloudPage() {
  const queryClient = useQueryClient();
  const isMobile = useIsMobile(1024);
  const { can, isLoading: capabilitiesLoading } = useCapabilities();
  // 页面直接读 /me 的 capabilities（后端对 cloud:operate 蕴含 cloud:read，/me 下发 implied 项）。
  const canRead = can("cloud:read");
  const canOperate = can("cloud:operate");

  const providersQuery = useCloudProviders(!capabilitiesLoading && canRead);
  const providers = providersQuery.data?.providers ?? [];
  const provider = providers.find((entry) => entry.id === "ucloud") ?? providers[0] ?? null;
  const configured = provider?.configured === true;

  const { query: instancesQuery, refresh: refreshInstances } = useCloudInstances(
    configured ? provider.id : null,
    !capabilitiesLoading && canRead && configured,
  );
  const actionMutation = useCloudAction();

  const [regionFilter, setRegionFilter] = useState("all");
  const [stateFilter, setStateFilter] = useState("all");
  const [kindFilter, setKindFilter] = useState("all");
  const [target, setTarget] = useState<ActionTarget | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const inventory = instancesQuery.data;
  const items = inventory?.items ?? [];

  const regionOptions = useMemo(() => {
    const seen = new Set<string>();
    const list: string[] = [];
    for (const region of provider?.regions ?? []) {
      if (region && !seen.has(region)) {
        seen.add(region);
        list.push(region);
      }
    }
    for (const item of items) {
      if (item.region && !seen.has(item.region)) {
        seen.add(item.region);
        list.push(item.region);
      }
    }
    return list;
  }, [provider?.regions, items]);

  const activeRegion =
    regionFilter === "all" || regionOptions.includes(regionFilter) ? regionFilter : "all";
  const regionSelectItems = useMemo(
    () => [
      { value: "all", label: "全部地域" },
      ...regionOptions.map((region) => ({ value: region, label: region })),
    ],
    [regionOptions],
  );

  const filteredItems = useMemo(
    () =>
      items.filter(
        (item) =>
          (activeRegion === "all" || item.region === activeRegion) &&
          (stateFilter === "all" || item.state === stateFilter) &&
          (kindFilter === "all" || item.kind === kindFilter),
      ),
    [items, activeRegion, stateFilter, kindFilter],
  );

  const filtersActive =
    activeRegion !== "all" || stateFilter !== "all" || kindFilter !== "all";
  const clearFilters = () => {
    setRegionFilter("all");
    setStateFilter("all");
    setKindFilter("all");
  };

  const isRefreshing = providersQuery.isFetching || instancesQuery.isFetching;
  const handleRefresh = () => {
    if (!configured) {
      void providersQuery.refetch();
      return;
    }
    void refreshInstances();
  };

  const refreshActions = (meta: string) => (
    <div className="flex flex-wrap items-center gap-2">
      {meta ? (
        <span data-slot="cloud-refresh-meta" className="text-xs text-muted-foreground">
          {meta}
        </span>
      ) : null}
      <Button
        variant="outline"
        className={TOUCH_BUTTON}
        disabled={isRefreshing}
        onClick={handleRefresh}
      >
        {isRefreshing ? (
          <Spinner data-icon="inline-start" />
        ) : (
          <RefreshCwIcon data-icon="inline-start" />
        )}
        刷新
      </Button>
    </div>
  );

  const openAction = (instance: CloudInstance, action: CloudAction) => {
    setActionError(null);
    setTarget({ instance, action });
  };

  const runAction = (next: ActionTarget) => {
    setActionError(null);
    const meta = ACTION_DIALOG_META[next.action];
    const input = {
      provider: next.instance.provider,
      kind: next.instance.kind,
      id: next.instance.id,
      region: next.instance.region,
      action: next.action,
    };
    actionMutation.mutate(input, {
      onSuccess: () => {
        toast.success(`${meta.successLabel} ${next.instance.name}`);
        applyOptimisticState(queryClient, input);
        setTarget(null);
        void refreshInstances();
      },
      onError: (error) => {
        const message = actionErrorMessage(error);
        setActionError(message);
        toast.error(`${meta.failureLabel}「${next.instance.name}」：${message}`);
      },
    });
  };

  const pendingTarget =
    actionMutation.isPending && actionMutation.variables
      ? {
          kind: actionMutation.variables.kind,
          id: actionMutation.variables.id,
          action: actionMutation.variables.action,
        }
      : null;

  const headerMeta = capabilitiesLoading
    ? "加载中…"
    : !canRead
      ? ""
      : providersQuery.isPending
        ? "加载中…"
        : providersQuery.isError
          ? isForbidden(providersQuery.error)
            ? "无权限"
            : "加载失败"
          : !provider || !provider.configured
            ? "未配置"
            : instancesQuery.isPending
              ? "加载中…"
              : instancesQuery.isError
                ? isForbidden(instancesQuery.error)
                  ? "无权限"
                  : "加载失败"
                : `${items.length} 台 · ${inventory?.scannedRegions ?? 0} 个地域`;

  const deniedView = (
    <CapabilityDenied
      need="cloud:read"
      title="无法查看云资源"
      description={`查看云资源需要「${capabilityLabel("cloud:read")}」（cloud:read）能力；请联系管理员为你的账号开通。`}
    />
  );

  const dialog = target ? (
    <AlertDialog
      open={target !== null}
      onOpenChange={(next) => {
        if (!next && !actionMutation.isPending) {
          setTarget(null);
          setActionError(null);
        }
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{ACTION_DIALOG_META[target.action].title}</AlertDialogTitle>
          <AlertDialogDescription>
            {actionDescription(target.action, target.instance)}
          </AlertDialogDescription>
        </AlertDialogHeader>
        {actionError ? (
          <Alert variant="destructive">
            <TriangleAlertIcon />
            <AlertTitle>操作失败</AlertTitle>
            <AlertDescription>{actionError}</AlertDescription>
          </Alert>
        ) : null}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={actionMutation.isPending} className={TOUCH_BUTTON}>
            取消
          </AlertDialogCancel>
          <AlertDialogAction
            variant={ACTION_DIALOG_META[target.action].destructive ? "destructive" : "default"}
            className={TOUCH_BUTTON}
            disabled={actionMutation.isPending}
            onClick={() => runAction(target)}
          >
            {actionMutation.isPending ? <Spinner data-icon="inline-start" /> : null}
            {actionMutation.isPending
              ? "处理中…"
              : ACTION_DIALOG_META[target.action].confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  ) : null;

  if (capabilitiesLoading) {
    return (
      <div className="@container flex flex-col gap-4" data-app="cloud">
        <PageHeader title={PAGE_TITLE} meta={headerMeta} />
        <CloudSkeleton isMobile={isMobile} />
      </div>
    );
  }

  if (!canRead) {
    return (
      <div className="@container flex flex-col gap-4" data-app="cloud">
        <PageHeader title={PAGE_TITLE} />
        {deniedView}
      </div>
    );
  }

  if (providersQuery.isPending) {
    return (
      <div className="@container flex flex-col gap-4" data-app="cloud">
        <PageHeader title={PAGE_TITLE} meta={headerMeta} />
        <CloudSkeleton isMobile={isMobile} />
      </div>
    );
  }

  if (providersQuery.isError) {
    if (isForbidden(providersQuery.error)) {
      return (
        <div className="@container flex flex-col gap-4" data-app="cloud">
          <PageHeader title={PAGE_TITLE} />
          {deniedView}
        </div>
      );
    }
    const info = errorInfo(providersQuery.error);
    return (
      <div className="@container flex flex-col gap-4" data-app="cloud">
        <PageHeader
          title={PAGE_TITLE}
          meta={headerMeta}
          actions={refreshActions("")}
        />
        <ErrorState
          title="云资源服务暂时无法加载"
          message={loadErrorMessage(providersQuery.error)}
          code={info.code}
          onRetry={() => void providersQuery.refetch()}
        />
      </div>
    );
  }

  if (!provider || !provider.configured) {
    return (
      <div className="@container flex flex-col gap-4" data-app="cloud">
        <PageHeader
          title={PAGE_TITLE}
          meta={headerMeta}
          actions={refreshActions("")}
        />
        <EmptyState
          icon={<CloudOffIcon />}
          title="尚未配置 UCloud"
          description={
            <span className="flex flex-col items-center gap-1.5">
              <span>在服务端环境变量中配置以下键名后刷新：</span>
              <span className="flex flex-wrap items-center justify-center gap-1.5 font-mono text-xs">
                <code className="rounded bg-muted px-1.5 py-0.5">UCLOUD_ACCESS_KEY_ID</code>
                <code className="rounded bg-muted px-1.5 py-0.5">UCLOUD_ACCESS_KEY_SECRET</code>
              </span>
            </span>
          }
        />
      </div>
    );
  }

  if (instancesQuery.isPending) {
    return (
      <div className="@container flex flex-col gap-4" data-app="cloud">
        <PageHeader
          title={PAGE_TITLE}
          meta={headerMeta}
          actions={refreshActions(refreshMetaText(instancesQuery))}
        />
        <CloudSkeleton isMobile={isMobile} />
      </div>
    );
  }

  if (instancesQuery.isError) {
    if (isForbidden(instancesQuery.error)) {
      return (
        <div className="@container flex flex-col gap-4" data-app="cloud">
          <PageHeader title={PAGE_TITLE} />
          {deniedView}
        </div>
      );
    }
    const info = errorInfo(instancesQuery.error);
    return (
      <div className="@container flex flex-col gap-4" data-app="cloud">
        <PageHeader
          title={PAGE_TITLE}
          meta={headerMeta}
          actions={refreshActions(refreshMetaText(instancesQuery))}
        />
        <ErrorState
          title="云资源暂时无法加载"
          message={loadErrorMessage(instancesQuery.error)}
          code={info.code}
          onRetry={() => void refreshInstances()}
        />
      </div>
    );
  }

  const grouped = KIND_GROUPS.map((group) => ({
    ...group,
    items: filteredItems.filter((item) => item.kind === group.kind),
  })).filter((group) => group.items.length > 0);

  return (
    <div className="@container flex flex-col gap-4" data-app="cloud">
      <PageHeader
        title={PAGE_TITLE}
        meta={headerMeta}
        actions={refreshActions(refreshMetaText(instancesQuery))}
      />

      {inventory && inventory.errors.length > 0 ? (
        <Alert>
          <TriangleAlertIcon />
          <AlertTitle>部分地域扫描失败</AlertTitle>
          <AlertDescription>
            {inventory.errors.length} 个地域未能完成扫描：{formatRegionErrors(inventory.errors)}。
            其余地域结果不受影响。
          </AlertDescription>
        </Alert>
      ) : null}

      {items.length > 0 && !canOperate ? (
        <Alert>
          <TriangleAlertIcon />
          <AlertTitle>仅查看权限</AlertTitle>
          <AlertDescription>
            当前账号只有查看权限；启动/停止/重启需要「操作云资源」（cloud:operate）能力，请联系管理员开通。
          </AlertDescription>
        </Alert>
      ) : null}

      {items.length === 0 ? (
        <EmptyState
          icon={<CloudIcon />}
          title="账号已连通，暂无云主机"
          action={
            <Button variant="outline" className={TOUCH_BUTTON} onClick={() => void refreshInstances()}>
              <RefreshCwIcon data-icon="inline-start" />
              刷新
            </Button>
          }
        />
      ) : (
        <>
          <Toolbar>
            <Select
              value={activeRegion}
              onValueChange={(value) => setRegionFilter(value ?? "all")}
              items={regionSelectItems}
            >
              <SelectTrigger className="w-full sm:w-44" aria-label="筛选地域">
                <SelectValue placeholder="全部地域" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {regionSelectItems.map((option) => (
                    <SelectItem key={option.value} value={option.value} label={option.label}>
                      {option.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <Select
              value={stateFilter}
              onValueChange={(value) => setStateFilter(value ?? "all")}
              items={STATE_FILTER_OPTIONS.map((option) => ({ ...option }))}
            >
              <SelectTrigger className="w-full sm:w-36" aria-label="筛选状态">
                <SelectValue placeholder="全部状态" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {STATE_FILTER_OPTIONS.map((option) => (
                    <SelectItem key={option.value} value={option.value} label={option.label}>
                      {option.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <Select
              value={kindFilter}
              onValueChange={(value) => setKindFilter(value ?? "all")}
              items={KIND_FILTER_OPTIONS.map((option) => ({ ...option }))}
            >
              <SelectTrigger className="w-full sm:w-36" aria-label="筛选类型">
                <SelectValue placeholder="全部类型" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {KIND_FILTER_OPTIONS.map((option) => (
                    <SelectItem key={option.value} value={option.value} label={option.label}>
                      {option.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            {filtersActive ? (
              <Button
                size="sm"
                variant="outline"
                className={cn(TOUCH_BUTTON, "sm:ml-auto")}
                onClick={clearFilters}
              >
                清除筛选
              </Button>
            ) : null}
          </Toolbar>

          {filteredItems.length === 0 ? (
            <EmptyState
              icon={<CloudIcon />}
              title="没有符合条件的云主机"
              action={
                <Button variant="outline" className={TOUCH_BUTTON} onClick={clearFilters}>
                  清除筛选
                </Button>
              }
            />
          ) : (
            grouped.map((group) => {
              const GroupIcon = group.icon;
              return (
                <section
                  key={group.kind}
                  aria-label={group.label}
                  className="flex flex-col gap-2"
                >
                  <div className="flex items-center gap-2">
                    <GroupIcon className="size-4 text-muted-foreground" />
                    <h2 className="text-sm font-medium">{group.label}</h2>
                    <Badge variant="secondary">{group.items.length}</Badge>
                  </div>

                  {isMobile ? (
                    <MobileCardList>
                      {group.items.map((item) => {
                        const stateMeta = toneFor("cloud-instance", item.state);
                        const actions = STATE_ACTIONS[item.state] ?? [];
                        const pendingAction =
                          pendingTarget &&
                          pendingTarget.kind === item.kind &&
                          pendingTarget.id === item.id
                            ? pendingTarget.action
                            : null;
                        return (
                          <Item
                            key={`${item.kind}:${item.id}`}
                            variant="outline"
                            role="listitem"
                            data-instance-id={item.id}
                            data-kind={item.kind}
                            className="min-w-0"
                          >
                            <ItemContent className="min-w-0">
                              <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                                <ItemTitle className="min-w-0 truncate">{item.name}</ItemTitle>
                                <Badge variant="outline">{KIND_LABEL[item.kind] ?? item.kind}</Badge>
                                <StatusBadge
                                  tone={stateMeta.tone}
                                  label={stateMeta.label}
                                  description={stateMeta.description}
                                />
                              </div>
                              <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-muted-foreground">
                                <span className="font-mono whitespace-nowrap">{regionZoneText(item)}</span>
                                <span>{formatSpecs(item.specs)}</span>
                                {item.specs.diskType ? (
                                  <span className="font-mono">{item.specs.diskType}</span>
                                ) : null}
                              </div>
                              <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-0.5 text-xs">
                                <dt className="text-muted-foreground">公网</dt>
                                <dd className="min-w-0 font-mono break-all">
                                  {formatIps(item.publicIps)}
                                </dd>
                                <dt className="text-muted-foreground">私网</dt>
                                <dd className="min-w-0 font-mono break-all">
                                  {formatIps(item.privateIps)}
                                </dd>
                              </dl>
                            </ItemContent>
                            {actions.length > 0 ? (
                              <ItemActions className="w-full justify-end">
                                <InstanceActionButtons
                                  item={item}
                                  actions={actions}
                                  pendingAction={pendingAction}
                                  canOperate={canOperate}
                                  onAction={openAction}
                                />
                              </ItemActions>
                            ) : null}
                          </Item>
                        );
                      })}
                    </MobileCardList>
                  ) : (
                    <div className="overflow-hidden rounded-lg border">
                      <Table>
                        <TableCaption className="sr-only">{group.label}列表</TableCaption>
                        <TableHeader className="bg-muted">
                          <TableRow>
                            <TableHead scope="col">名称</TableHead>
                            <TableHead scope="col">类型</TableHead>
                            <TableHead scope="col">地域 / 可用区</TableHead>
                            <TableHead scope="col">状态</TableHead>
                            <TableHead scope="col">规格</TableHead>
                            <TableHead scope="col">公网 IP</TableHead>
                            <TableHead scope="col">私网 IP</TableHead>
                            <TableHead scope="col" className="text-right">
                              操作
                            </TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {group.items.map((item) => {
                            const stateMeta = toneFor("cloud-instance", item.state);
                            const actions = STATE_ACTIONS[item.state] ?? [];
                            const pendingAction =
                              pendingTarget &&
                              pendingTarget.kind === item.kind &&
                              pendingTarget.id === item.id
                                ? pendingTarget.action
                                : null;
                            return (
                              <TableRow
                                key={`${item.kind}:${item.id}`}
                                data-instance-id={item.id}
                                data-kind={item.kind}
                              >
                                <TableCell>
                                  <div className="flex min-w-0 flex-col gap-0.5">
                                    <span
                                      className="max-w-56 truncate font-medium"
                                      title={item.name}
                                    >
                                      {item.name}
                                    </span>
                                    <span
                                      className="max-w-56 truncate font-mono text-xs text-muted-foreground"
                                      title={item.id}
                                    >
                                      {item.id}
                                    </span>
                                  </div>
                                </TableCell>
                                <TableCell>
                                  <Badge variant="outline">
                                    {KIND_LABEL[item.kind] ?? item.kind}
                                  </Badge>
                                </TableCell>
                                <TableCell>
                                  <span className="font-mono text-xs whitespace-nowrap">
                                    {regionZoneText(item)}
                                  </span>
                                </TableCell>
                                <TableCell>
                                  <StatusBadge
                                    tone={stateMeta.tone}
                                    label={stateMeta.label}
                                    description={stateMeta.description}
                                  />
                                </TableCell>
                                <TableCell className="whitespace-normal">
                                  <div className="flex min-w-0 flex-col gap-0.5">
                                    <span className="text-xs whitespace-nowrap">
                                      {formatSpecs(item.specs)}
                                    </span>
                                    {item.specs.diskType ? (
                                      <span className="font-mono text-xs text-muted-foreground">
                                        {item.specs.diskType}
                                      </span>
                                    ) : null}
                                  </div>
                                </TableCell>
                                <TableCell>
                                  <span className="font-mono text-xs whitespace-nowrap">
                                    {formatIps(item.publicIps)}
                                  </span>
                                </TableCell>
                                <TableCell>
                                  <span className="font-mono text-xs whitespace-nowrap">
                                    {formatIps(item.privateIps)}
                                  </span>
                                </TableCell>
                                <TableCell className="text-right">
                                  {actions.length > 0 ? (
                                    <InstanceActionButtons
                                      item={item}
                                      actions={actions}
                                      pendingAction={pendingAction}
                                      canOperate={canOperate}
                                      onAction={openAction}
                                    />
                                  ) : null}
                                </TableCell>
                              </TableRow>
                            );
                          })}
                        </TableBody>
                      </Table>
                    </div>
                  )}
                </section>
              );
            })
          )}
        </>
      )}

      {dialog}
    </div>
  );
}
