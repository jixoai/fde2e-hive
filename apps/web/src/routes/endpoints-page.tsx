// FDE2E Hive web —— 接入点 /endpoints（域名 + 通道合并后的单一资源）
//
// 形态：PageHeader + 配额带（额度/TURN 预留）→ Toolbar（搜索/状态/模式/admin 账号）→
// 官方 Table（行高 53、表头 40、sticky 操作列）或 390 卡片列表 → 服务端分页。
// 五态齐全：加载骨架与表格同形、空态带创建主操作、错误可重试、无权限就地说明、成功行内/ toast。
//
// 数据契约：`GET/POST /api/endpoints`、`/api/endpoints/options`、`/api/endpoints/bandwidth`、
// `PATCH /api/endpoints/{id}`、`POST .../revoke|rotate-token`（见 server/internal/httpapi/
// resources_endpoints.go）。筛选与分页全部进 URL（可分享/刷新保真）。
import { useState } from "react";
import {
  CableIcon,
  CopyIcon,
  DownloadIcon,
  ExternalLinkIcon,
  GlobeIcon,
  KeyRoundIcon,
  PlusIcon,
  RefreshCcwIcon,
  SearchIcon,
  Trash2Icon,
} from "lucide-react";
import { useSearchParams } from "react-router";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { CopyableId, copyToClipboard } from "@/components/blocks/copy-button";
import { DataPagination } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorBlock } from "@/components/blocks/error-block";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { PageHeader } from "@/components/blocks/page-header";
import { RowActions } from "@/components/blocks/row-actions";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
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
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Item, ItemActions, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useIsMobile } from "@/hooks/use-mobile";
import { ApiError, type CreateEndpointResponse, type Endpoint, type EndpointMode, type EndpointStatus, type RotateEndpointTokenResponse } from "@/lib/api";
import {
  endpointBandwidthText,
  endpointEffectiveKbps,
  endpointPublicAddress,
  endpointTargetText,
  expiresLabel,
  frpcFileName,
  hasEndpointCredentialPayload,
  isOpenableAddress,
} from "@/lib/endpoints";
import { downloadTextFile } from "@/lib/download";
import { errorMessage } from "@/lib/errors";
import { formatDateTime, formatRelative } from "@/lib/format";
import {
  useAdminAccounts,
  useEndpointBandwidth,
  useEndpoints,
  useEndpointsOptions,
  useRevokeEndpoint,
  useRotateEndpointToken,
} from "@/lib/hooks";
import { useListQueryState, useResetPageOnChange } from "@/lib/list-params";
import { useScope } from "@/lib/scope";
import { EndpointCreateSheet } from "@/routes/endpoints/endpoint-create-sheet";
import { EndpointDetailSheet } from "@/routes/endpoints/endpoint-detail-sheet";
import { EndpointsQuotaBand } from "@/routes/endpoints/endpoints-quota-band";
import { BandwidthBadge } from "@/routes/endpoints/endpoint-bandwidth";
import {
  EndpointClientBadge,
  EndpointModeBadge,
  EndpointStatusBadge,
  EndpointTargetCell,
} from "@/routes/endpoints/endpoint-shared";

const STATUS_VALUES = ["active", "revoked", "expired"] as const;

const STICKY_ACTIONS_HEAD = "sticky right-0 border-l bg-surface-header";
const STICKY_ACTIONS_CELL = "sticky right-0 border-l bg-surface-card group-hover:bg-row-hover";

type SecretState = {
  kind: "created" | "rotated";
  result: CreateEndpointResponse | RotateEndpointTokenResponse;
};

export function EndpointsPage() {
  const isMobile = useIsMobile();
  const { scope, isAdmin, setScope } = useScope();
  const [params, setParams] = useSearchParams();

  const list = useListQueryState({ basePath: "/endpoints", statusValues: STATUS_VALUES, searchable: true });
  useResetPageOnChange(scope, list.setPage);

  const rawMode = params.get("mode");
  const mode: EndpointMode | "all" =
    rawMode === "proxy" || rawMode === "tunnel" ? rawMode : "all";
  const userId = isAdmin ? (params.get("userId") ?? "") : "";

  /* 「全部账号」开关＝本页显式 URL 参数；未显式选择时跟随顶栏作用域（admin 默认全站）。 */
  const allParam = params.get("all");
  const all = isAdmin && (allParam === null ? scope === "all" : allParam === "true");
  const effectiveUserId = all ? userId : "";

  const query = useEndpoints({
    page: list.page,
    pageSize: list.pageSize,
    status: list.status,
    mode,
    search: list.search,
    all,
    userId: effectiveUserId,
  });
  const options = useEndpointsOptions();
  const bandwidth = useEndpointBandwidth();
  const adminAccounts = useAdminAccounts({ page: 1, pageSize: 50, search: "" }, isAdmin && all);

  const items = query.data?.items ?? [];
  const total = query.data?.total ?? 0;
  /* 池子「空闲」需要把全部生效弹性份额汇总；列表分页时无法汇总 → 传 null（UI 明说随接入点变化）。 */
  const claimedElasticKbps =
    query.data && items.length >= query.data.total
      ? items
          .filter((endpoint) => endpoint.bandwidthMode === "elastic" && endpoint.status === "active")
          .reduce((sum, endpoint) => sum + endpointEffectiveKbps(endpoint), 0)
      : null;
  const forbidden = query.isError && query.error instanceof ApiError && query.error.status === 403;

  const [createOpen, setCreateOpen] = useState(false);
  const [detailId, setDetailId] = useState<string | null>(null);
  const [secret, setSecret] = useState<SecretState | null>(null);
  const [proxyCreated, setProxyCreated] = useState<Endpoint | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<Endpoint | null>(null);
  const [rotateTarget, setRotateTarget] = useState<Endpoint | null>(null);
  const revoke = useRevokeEndpoint();
  const rotate = useRotateEndpointToken();

  const patchParams = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params);
    next.delete("page");
    for (const [key, value] of Object.entries(patch)) {
      if (value === null || value === "") next.delete(key);
      else next.set(key, value);
    }
    setParams(next, { replace: true });
  };

  const accountItems = [
    { label: "全部账号", value: "all" },
    ...(adminAccounts.data?.items ?? []).map((account) => ({
      label: `${account.username ?? account.id}${account.displayName ? `（${account.displayName}）` : ""}`,
      value: account.id,
    })),
  ];

  const onCreateResult = (result: CreateEndpointResponse) => {
    setCreateOpen(false);
    if (hasEndpointCredentialPayload(result)) {
      setSecret({ kind: "created", result });
    } else {
      setProxyCreated(result.endpoint);
      toast.success(`已创建 ${result.endpoint.label}`);
    }
    void query.refetch();
    void bandwidth.refetch();
  };

  /* 非 admin 不渲染管理列/账号开关（能力探测是服务端作用域，不是身份枚举）。 */
  const showAdminControls = isAdmin && options.data !== undefined;

  const toolbar = (
    <Toolbar>
      <InputGroup className="w-full sm:w-64">
        <InputGroupAddon>
          <SearchIcon />
        </InputGroupAddon>
        <InputGroupInput
          aria-label="搜索接入点"
          placeholder="搜索名称 / 地址 / 目标"
          value={list.searchInput}
          onChange={(event) => list.setSearchInput(event.target.value)}
        />
      </InputGroup>
      <Select
        value={list.status}
        onValueChange={(value) => list.setStatus(value as EndpointStatus | "all")}
        items={[
          { label: "全部状态", value: "all" },
          { label: "生效中", value: "active" },
          { label: "已停用", value: "revoked" },
          { label: "已过期", value: "expired" },
        ]}
      >
        <SelectTrigger className="w-32" aria-label="筛选接入点状态">
          <SelectValue placeholder="全部状态" />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value="all">全部状态</SelectItem>
            <SelectItem value="active">生效中</SelectItem>
            <SelectItem value="revoked">已停用</SelectItem>
            <SelectItem value="expired">已过期</SelectItem>
          </SelectGroup>
        </SelectContent>
      </Select>
      <Select
        value={mode}
        onValueChange={(value) => patchParams({ mode: value === "all" ? null : value })}
        items={[
          { label: "全部模式", value: "all" },
          { label: "代理", value: "proxy" },
          { label: "隧道", value: "tunnel" },
        ]}
      >
        <SelectTrigger className="w-32" aria-label="筛选接入模式">
          <SelectValue placeholder="全部模式" />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value="all">全部模式</SelectItem>
            <SelectItem value="proxy">代理</SelectItem>
            <SelectItem value="tunnel">隧道</SelectItem>
          </SelectGroup>
        </SelectContent>
      </Select>

      {showAdminControls ? (
        <>
          <label className="flex items-center gap-2 text-sm text-muted-foreground">
            <Switch
              checked={all}
              onCheckedChange={(checked) => {
                /* 与顶栏作用域保持同一事实：全部账号＝全站；同时写 URL 以便分享/刷新保真。 */
                setScope(checked ? "all" : "mine");
                patchParams({ all: checked ? "true" : "false", userId: null });
              }}
              aria-label="查看全部账号的接入点"
            />
            跨账号查看
          </label>
          {all ? (
            <Select
              value={userId || "all"}
              onValueChange={(value) => patchParams({ userId: value === "all" ? null : value })}
              items={accountItems}
            >
              <SelectTrigger className="w-44" aria-label="按账号筛选接入点">
                <SelectValue placeholder="全部账号" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {accountItems.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          ) : null}
        </>
      ) : null}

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

  const emptyView = (
    <EmptyState
      className="border-0"
      icon={<GlobeIcon />}
      title={list.status === "all" && mode === "all" ? "还没有接入点" : "没有匹配的接入点"}
      description={
        list.status === "all" && mode === "all"
          ? "创建一个接入点：代理线上服务，或把本机服务穿透到公网。"
          : "调整搜索或筛选条件，或直接创建新的接入点。"
      }
      action={
        <Button onClick={() => setCreateOpen(true)}>
          <PlusIcon data-icon="inline-start" />
          创建接入点
        </Button>
      }
      secondaryAction={
        list.status !== "all" || mode !== "all" || list.search !== "" ? (
          <Button
            variant="outline"
            onClick={() => patchParams({ status: null, mode: null, search: null })}
          >
            清除筛选
          </Button>
        ) : undefined
      }
    />
  );

  return (
    <>
      <ListPageLayout
        header={
          <div className="flex flex-col gap-4">
            <PageHeader
              title="接入点"
              description="把公网地址接到你的服务：代理转发线上服务，或把本机服务穿透到公网。"
              actions={
                !forbidden ? (
                  <Button onClick={() => setCreateOpen(true)}>
                    <PlusIcon data-icon="inline-start" />
                    创建接入点
                  </Button>
                ) : undefined
              }
            />
            {!forbidden ? (
              <EndpointsQuotaBand
                options={options.data}
                bandwidth={bandwidth.data}
                pending={options.isPending || bandwidth.isPending}
                error={bandwidth.error}
                onRetry={() => {
                  void bandwidth.refetch();
                  void options.refetch();
                }}
                claimedElasticKbps={claimedElasticKbps}
              />
            ) : null}
          </div>
        }
        toolbar={forbidden ? undefined : toolbar}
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
        {forbidden ? (
          <ErrorBlock
            error={query.error}
            icon={<KeyRoundIcon />}
            title="当前账号没有接入点权限"
            message="接入点读写权限由服务端下发；没有权限时列表、创建与停用都不可用。"
            hint="联系管理员分配「接入点」能力后再回来；已有接入点不会被此页面影响。"
          />
        ) : query.isError ? (
          <ErrorBlock
            error={query.error}
            title="接入点暂时无法加载"
            message="列表读取失败；已有公网地址与隧道连接不受影响，可稍后重试。"
            actions={
              <>
                <Button onClick={() => void query.refetch()}>
                  <RefreshCcwIcon data-icon="inline-start" />
                  重试
                </Button>
                <Button variant="outline" onClick={() => setCreateOpen(true)}>
                  <PlusIcon data-icon="inline-start" />
                  创建接入点
                </Button>
              </>
            }
          />
        ) : isMobile ? (
          query.isPending && items.length === 0 ? (
            <MobileCardSkeleton />
          ) : items.length === 0 ? (
            emptyView
          ) : (
            <MobileCardList>
              {items.map((endpoint) => (
                <Item variant="outline" key={endpoint.id}>
                  <ItemContent className="min-w-0">
                    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                      <ItemTitle className="min-w-0 truncate font-mono">{endpoint.label}</ItemTitle>
                      <EndpointStatusBadge status={endpoint.status} />
                    </div>
                    <ItemDescription>
                      <span className="font-mono text-xs break-words">
                        {(endpointPublicAddress(endpoint, options.data?.frps) ?? endpoint.fqdn).replace(
                          /^https?:\/\//,
                          "",
                        )}
                      </span>
                    </ItemDescription>
                    <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
                      <EndpointModeBadge mode={endpoint.mode} />
                      <EndpointClientBadge endpoint={endpoint} />
                      <span className="truncate font-mono">{endpointTargetText(endpoint)}</span>
                    </div>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                      <BandwidthBadge endpoint={endpoint} />
                      <span>{expiresLabel(endpoint.expiresAt)}</span>
                      {all ? <span>{endpoint.username ?? endpoint.userId}</span> : null}
                    </div>
                  </ItemContent>
                  <ItemActions>
                    <RowActions
                      label={`接入点 ${endpoint.label} 的更多操作`}
                      size="icon-lg"
                    >
                      <DropdownMenuItem onClick={() => setDetailId(endpoint.id)}>
                        <GlobeIcon />
                        查看详情
                      </DropdownMenuItem>
                      <EndpointMenuItems
                        endpoint={endpoint}
                        onRotate={() => setRotateTarget(endpoint)}
                        onRevoke={() => setRevokeTarget(endpoint)}
                      />
                    </RowActions>
                  </ItemActions>
                </Item>
              ))}
            </MobileCardList>
          )
        ) : (
          <div className="overflow-hidden rounded-lg border">
            <Table className="md:table">
              <TableCaption className="sr-only">接入点列表</TableCaption>
              <TableHeader className="bg-muted">
                <TableRow>
                  <TableHead scope="col">名称</TableHead>
                  {all ? (
                    <TableHead scope="col" className="max-2xl:hidden">
                      所有者
                    </TableHead>
                  ) : null}
                  <TableHead scope="col">模式</TableHead>
                  <TableHead scope="col">客户端</TableHead>
                  <TableHead scope="col">目标</TableHead>
                  <TableHead scope="col">带宽</TableHead>
                  <TableHead scope="col" className="max-xl:hidden">
                    过期
                  </TableHead>
                  <TableHead scope="col">状态</TableHead>
                  <TableHead scope="col" className="max-2xl:hidden">
                    最近连接
                  </TableHead>
                  <TableHead scope="col" className={STICKY_ACTIONS_HEAD}>
                    <span className="block text-right">操作</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {query.isPending && items.length === 0 ? (
                  <TableSkeletonRows columns={all ? 10 : 9} twoLineFirstCell />
                ) : items.length === 0 ? (
                  <TableStateRow columns={all ? 10 : 9}>{emptyView}</TableStateRow>
                ) : (
                  items.map((endpoint) => {
                    const address = endpointPublicAddress(endpoint, options.data?.frps);
                    return (
                      <TableRow key={endpoint.id} className="group">
                        <TableCell>
                          <div className="flex min-w-0 flex-col">
                            {/* 31 字符 label 在 1024 会把表格撑出横向滚动；与地址一样截断并给 title。 */}
                            <span
                              className="max-w-32 truncate font-mono text-sm font-medium xl:max-w-56"
                              title={endpoint.label}
                            >
                              {endpoint.label}
                            </span>
                            {address ? (
                              isOpenableAddress(address) ? (
                                <a
                                  href={address}
                                  target="_blank"
                                  rel="noreferrer"
                                  title={address}
                                  className="max-w-32 truncate text-xs text-muted-foreground underline-offset-4 hover:text-foreground hover:underline xl:max-w-56"
                                >
                                  {address}
                                </a>
                              ) : (
                                <span
                                  className="max-w-32 truncate font-mono text-xs text-muted-foreground xl:max-w-56"
                                  title={address}
                                >
                                  {address}
                                </span>
                              )
                            ) : (
                              <span className="text-xs text-muted-foreground">
                                TCP 地址待后端提供
                              </span>
                            )}
                          </div>
                        </TableCell>
                        {all ? (
                          <TableCell className="text-muted-foreground max-2xl:hidden">
                            {endpoint.username ?? endpoint.userId}
                          </TableCell>
                        ) : null}
                        <TableCell>
                          <EndpointModeBadge mode={endpoint.mode} />
                        </TableCell>
                        <TableCell>
                          <EndpointClientBadge endpoint={endpoint} />
                        </TableCell>
                        <TableCell>
                          <EndpointTargetCell endpoint={endpoint} />
                        </TableCell>
                        <TableCell>
                          <span className="xl:hidden">
                            <BandwidthBadge endpoint={endpoint} compact />
                          </span>
                          <span className="max-xl:hidden">
                            <BandwidthBadge endpoint={endpoint} />
                          </span>
                        </TableCell>
                        <TableCell className="text-muted-foreground max-xl:hidden">
                          {expiresLabel(endpoint.expiresAt)}
                        </TableCell>
                        <TableCell>
                          <EndpointStatusBadge status={endpoint.status} />
                        </TableCell>
                        <TableCell className="text-muted-foreground max-2xl:hidden">
                          {endpoint.lastSeenAt ? formatRelative(endpoint.lastSeenAt) : "尚未连接"}
                        </TableCell>
                        <TableCell className={STICKY_ACTIONS_CELL}>
                          <div className="flex justify-end">
                            <RowActions label={`接入点 ${endpoint.label} 的更多操作`}>
                              <DropdownMenuItem onClick={() => setDetailId(endpoint.id)}>
                                <GlobeIcon />
                                查看详情
                              </DropdownMenuItem>
                              <EndpointMenuItems
                                endpoint={endpoint}
                                onRotate={() => setRotateTarget(endpoint)}
                                onRevoke={() => setRevokeTarget(endpoint)}
                              />
                            </RowActions>
                          </div>
                        </TableCell>
                      </TableRow>
                    );
                  })
                )}
              </TableBody>
            </Table>
          </div>
        )}
      </ListPageLayout>

      <EndpointCreateSheet
        open={createOpen}
        onOpenChange={setCreateOpen}
        options={options.data}
        optionsPending={options.isPending}
        optionsError={options.error}
        onRetryOptions={() => void options.refetch()}
        onCreated={onCreateResult}
      />

      <EndpointDetailSheet
        endpointId={detailId}
        options={options.data}
        onOpenChange={(open) => {
          if (!open) setDetailId(null);
        }}
        onRotated={(result) => setSecret({ kind: "rotated", result })}
      />

      <ProxyCreatedDialog
        endpoint={proxyCreated}
        onOpenChange={(open) => {
          if (!open) setProxyCreated(null);
        }}
        onViewDetail={(id) => {
          setProxyCreated(null);
          setDetailId(id);
        }}
      />

      <OneTimeSecretDialog
        open={secret !== null}
        onOpenChange={(open) => {
          if (!open) setSecret(null);
        }}
        title={secret?.kind === "rotated" ? "隧道令牌已轮换" : "隧道接入点已创建"}
        description="把 frpc 配置保存到本机并启动 frpc，即可让公网访问到本机服务。"
        alertTitle="令牌与配置之后仍可再次查看"
        note="已加密保存在服务端：随时可在接入点详情 → 连接配置 再次查看（每次查看都会写入审计）。仍建议现在复制或下载一份，方便离机使用。"
        fields={secret ? secretFields(secret, options.data?.frps) : []}
        contentClassName="sm:max-w-2xl"
      >
        {secret?.result.frpcToml ? (
          <Button
            variant="outline"
            onClick={() =>
              downloadTextFile(
                frpcFileName(secret.result.endpoint.label),
                secret.result.frpcToml as string,
              )
            }
          >
            <DownloadIcon data-icon="inline-start" />
            下载 frpc.toml
          </Button>
        ) : null}
      </OneTimeSecretDialog>

      <ConfirmDestructive
        open={rotateTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRotateTarget(null);
        }}
        title="轮换隧道令牌？"
        description={
          <>
            将立即让「{rotateTarget?.label}」的旧令牌失效，正在运行的 frpc 会断开，需要用新配置重启。
            新令牌立即可用，之后也能在详情「连接配置」再次查看。
          </>
        }
        confirmLabel="轮换令牌"
        pending={rotate.isPending}
        onConfirm={() => {
          const target = rotateTarget;
          if (!target) return;
          rotate.mutate(target.id, {
            onSuccess: (result) => {
              setRotateTarget(null);
              setSecret({ kind: "rotated", result });
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />

      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
        title="停用接入点？"
        description={
          <>
            将立即停止「{revokeTarget?.label}」的公网路由，隧道令牌同时失效；记录保留供审计。
            此操作不可撤销（需要恢复请新建）。
          </>
        }
        confirmLabel="停用接入点"
        confirmWord={revokeTarget?.label}
        confirmWordHint="键入 label（区分大小写）；停用后不可撤销。"
        pending={revoke.isPending}
        onConfirm={() => {
          const target = revokeTarget;
          if (!target) return;
          revoke.mutate(target.id, {
            onSuccess: (result) => {
              setRevokeTarget(null);
              toast.success(result.revoked ? `已停用 ${target.label}` : "该接入点此前已停用");
              void query.refetch();
              void bandwidth.refetch();
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </>
  );
}

function EndpointMenuItems({
  endpoint,
  onRotate,
  onRevoke,
}: {
  endpoint: Endpoint;
  onRotate: () => void;
  onRevoke: () => void;
}) {
  const address = endpointPublicAddress(endpoint) ?? endpoint.url;
  return (
    <>
      <DropdownMenuItem
        onClick={() => {
          void copyToClipboard(address);
        }}
      >
        <CopyIcon />
        复制地址
      </DropdownMenuItem>
      {endpoint.mode === "tunnel" ? (
        <DropdownMenuItem
          onClick={() => {
            const frpc = endpoint.frpc;
            const payload = frpc
              ? [
                  `serverAddr = "${frpc.serverAddr}"`,
                  `serverPort = ${frpc.serverPort}`,
                  `transport.tls.enable = ${frpc.tls}`,
                  `subdomain = "${frpc.subdomain}"`,
                  `proxyName = "${frpc.proxyName}"`,
                  `localIP = "${frpc.targetHost}"`,
                  `localPort = ${frpc.targetPort}`,
                ].join("\n")
              : `target = "${endpointTargetText(endpoint)}"`;
            void copyToClipboard(payload);
          }}
        >
          <CableIcon />
          复制连接参数
        </DropdownMenuItem>
      ) : (
        <DropdownMenuItem
          onClick={() => {
            void copyToClipboard(endpoint.targetUrl ?? endpointTargetText(endpoint));
          }}
        >
          <ExternalLinkIcon />
          复制上游地址
        </DropdownMenuItem>
      )}
      {endpoint.mode === "tunnel" && endpoint.status === "active" ? (
        <DropdownMenuItem onClick={onRotate}>
          <KeyRoundIcon />
          轮换令牌
        </DropdownMenuItem>
      ) : null}
      {endpoint.status === "active" ? (
        <>
          <DropdownMenuSeparator />
          <DropdownMenuItem variant="destructive" onClick={onRevoke}>
            <Trash2Icon />
            停用接入点
          </DropdownMenuItem>
        </>
      ) : null}
    </>
  );
}

function secretFields(
  secret: SecretState,
  frps: { serverAddr: string } | undefined,
) {
  const endpoint = secret.result.endpoint;
  const address = endpointPublicAddress(endpoint, frps);
  const frpcToml = secret.result.frpcToml;
  const token = secret.result.token;
  return [
    ...(address ? [{ label: "公网地址", value: address }] : []),
    ...(token ? [{ label: "隧道令牌", value: token, copyLabel: "复制令牌" }] : []),
    ...(frpcToml
      ? [
          {
            label: "frpc 配置",
            value: frpcToml,
            multiline: true,
            copyLabel: "复制配置",
          },
        ]
      : []),
  ];
}

function ProxyCreatedDialog({
  endpoint,
  onOpenChange,
  onViewDetail,
}: {
  endpoint: Endpoint | null;
  onOpenChange: (open: boolean) => void;
  onViewDetail: (id: string) => void;
}) {
  return (
    <Dialog open={endpoint !== null} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>接入点已创建</DialogTitle>
          <DialogDescription>
            公网地址已就绪；Hive 会把请求转发到你填写的上游服务。
          </DialogDescription>
        </DialogHeader>
        {endpoint ? (
          <div className="flex flex-col gap-3">
            <Alert>
              <GlobeIcon />
              <AlertTitle>现在可以访问</AlertTitle>
              <AlertDescription>
                <span className="break-all font-mono text-xs">{endpoint.url}</span>
              </AlertDescription>
            </Alert>
            <CopyableId value={endpoint.url} masked={false} label="复制公网地址" />
            <p className="text-xs text-muted-foreground">
              创建于 {formatDateTime(endpoint.createdAt)}；带宽{" "}
              {endpointBandwidthText(endpoint)}；过期：{expiresLabel(endpoint.expiresAt)}。
            </p>
          </div>
        ) : null}
        <DialogFooter>
          <Button
            variant="outline"
            onClick={() => {
              if (endpoint) onViewDetail(endpoint.id);
            }}
          >
            查看详情
          </Button>
          <Button onClick={() => onOpenChange(false)}>完成</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
