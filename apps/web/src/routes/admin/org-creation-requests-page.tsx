// FDE2E Hive web —— 管理端 · 企业管理 · 创建申请审核（/org-requests；hive-account-domains org-management）
//
// 外部用户提交「申请创建组织」→ Hive 管理员在此批准（创建组织，默认席位上限 5）或拒绝（原因必填）。
// 契约：GET /api/admin/org-creation-requests（服务端 status/search/page/pageSize）、
//       POST .../:id/approve、POST .../:id/reject。
// tab / 搜索 / 分页均写入 URL（可分享 / 刷新保留）；每 tab 的计数由服务端按 status 查询给出。
// 五态：加载骨架 / 空态 / 可重试错误 / 权限不足（由路由 AdminOnly 兜底）/ 成功 Toast。
import { useEffect, useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowRightIcon,
  Building2Icon,
  CheckIcon,
  InboxIcon,
  RefreshCcwIcon,
  SearchIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { PaginationFooter } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows } from "@/components/blocks/table-states";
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
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemTitle,
} from "@/components/ui/item";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { useIsMobile } from "@/hooks/use-mobile";
import { api, type OrgCreationRequest } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { PAGE_SIZE_OPTIONS, DEFAULT_PAGE_SIZE } from "@/lib/list-params";
import { useDebouncedValue } from "@/lib/hooks";

type RequestTab = "pending" | "approved" | "rejected" | "all";

const TAB_LABEL: Record<RequestTab, string> = {
  pending: "待审核",
  approved: "已通过",
  rejected: "已拒绝",
  all: "全部",
};
const TAB_VALUES: readonly RequestTab[] = ["pending", "approved", "rejected", "all"];

/** 兼容 `{ items }` 分页响应与裸数组两种列表形状。 */
function normalizeRequests(
  data:
    | { items?: OrgCreationRequest[]; total?: number }
    | OrgCreationRequest[]
    | undefined,
): { items: OrgCreationRequest[]; total: number } {
  if (!data) return { items: [], total: 0 };
  if (Array.isArray(data)) return { items: data, total: data.length };
  const items = data.items ?? [];
  return { items, total: data.total ?? items.length };
}

function parseTab(raw: string | null): RequestTab {
  return raw !== null && (TAB_VALUES as readonly string[]).includes(raw)
    ? (raw as RequestTab)
    : "pending";
}

function parsePage(raw: string | null): number {
  const value = Number(raw);
  return Number.isInteger(value) && value > 0 ? value : 1;
}

function parsePageSize(raw: string | null): number {
  const value = Number(raw);
  return (PAGE_SIZE_OPTIONS as readonly number[]).includes(value) ? value : DEFAULT_PAGE_SIZE;
}

function RequestStatus({ request }: { request: OrgCreationRequest }) {
  if (request.status === "pending") return <StatusBadge tone="warning" label="待审核" />;
  if (request.status === "rejected") return <StatusBadge tone="danger" label="已拒绝" />;
  return (
    <span className="text-muted-foreground">
      {request.status === "approved" ? "已通过" : "已撤销"}
    </span>
  );
}

function RequesterName({ request }: { request: OrgCreationRequest }) {
  return (
    <span className="inline-flex flex-col">
      <span className="font-medium">{request.requesterName || request.requesterUsername || "—"}</span>
      {request.requesterUsername ? (
        <span className="text-xs text-muted-foreground">{request.requesterUsername}</span>
      ) : null}
    </span>
  );
}

export function AdminOrgCreationRequestsPage() {
  const isMobile = useIsMobile();
  const queryClient = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const tab = parseTab(searchParams.get("tab"));
  const page = parsePage(searchParams.get("page"));
  const pageSize = parsePageSize(searchParams.get("pageSize"));
  const qParam = searchParams.get("q") ?? "";
  const [search, setSearch] = useState(qParam);
  const debouncedSearch = useDebouncedValue(search.trim(), 400);

  const updateParams = (patch: Record<string, string | undefined>, replace = false) => {
    const next = new URLSearchParams(searchParams);
    for (const [key, value] of Object.entries(patch)) {
      if (!value) next.delete(key);
      else next.set(key, value);
    }
    setSearchParams(next, { replace });
  };

  /* URL → 搜索框：外部导航 / 刷新 / 回退时对齐。 */
  useEffect(() => {
    setSearch((current) => (current.trim() === qParam ? current : qParam));
  }, [qParam]);

  /* 输入框 → URL：防抖回写并回到第 1 页。 */
  useEffect(() => {
    if (debouncedSearch === qParam) return;
    const next = new URLSearchParams(searchParams);
    if (debouncedSearch) next.set("q", debouncedSearch);
    else next.delete("q");
    next.delete("page");
    setSearchParams(next, { replace: true });
  }, [debouncedSearch, qParam, searchParams, setSearchParams]);

  const query = useQuery({
    queryKey: ["admin", "org-creation-requests", { tab, page, pageSize, search: qParam }],
    queryFn: () =>
      api.adminOrgCreationRequests({
        status: tab === "all" ? undefined : tab,
        page,
        pageSize,
        search: qParam || undefined,
      }),
    retry: false,
  });

  /* 每个 tab 的计数由服务端按 status 的 total 给出（不依赖当前页样本）。 */
  const countsQuery = useQuery({
    queryKey: ["admin", "org-creation-requests-counts", qParam],
    queryFn: async () => {
      const statuses = ["pending", "approved", "rejected"] as const;
      const results = await Promise.all(
        [...statuses, "all" as const].map(async (status) => {
          const data = await api.adminOrgCreationRequests({
            status: status === "all" ? undefined : status,
            page: 1,
            pageSize: 1,
            search: qParam || undefined,
          });
          return [status, normalizeRequests(data).total] as const;
        }),
      );
      const result: Record<RequestTab, number> = { pending: 0, approved: 0, rejected: 0, all: 0 };
      for (const [key, total] of results) result[key] = total;
      return result;
    },
    retry: false,
  });

  const [approveTarget, setApproveTarget] = useState<OrgCreationRequest | null>(null);
  const [rejectTarget, setRejectTarget] = useState<OrgCreationRequest | null>(null);
  const [seatLimit, setSeatLimit] = useState("5");
  const [approveError, setApproveError] = useState<string | null>(null);
  const [rejectReason, setRejectReason] = useState("");
  const [rejectError, setRejectError] = useState<string | null>(null);

  const approve = useMutation({
    mutationFn: (input: { id: string; seatLimit?: number }) =>
      api.approveOrgCreationRequest(input.id, { seatLimit: input.seatLimit }),
    onSuccess: () => {
      toast.success("已批准并创建组织");
      setApproveTarget(null);
      setSeatLimit("5");
      setApproveError(null);
      void queryClient.invalidateQueries({ queryKey: ["admin", "org-creation-requests"] });
      void queryClient.invalidateQueries({
        queryKey: ["admin", "org-creation-requests-counts"],
      });
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs"] });
    },
    onError: (error) => setApproveError(errorMessage(error)),
  });

  const reject = useMutation({
    mutationFn: (input: { id: string; reason: string }) =>
      api.rejectOrgCreationRequest(input.id, { reason: input.reason }),
    onSuccess: () => {
      toast.success("申请已拒绝");
      setRejectTarget(null);
      setRejectReason("");
      setRejectError(null);
      void queryClient.invalidateQueries({ queryKey: ["admin", "org-creation-requests"] });
      void queryClient.invalidateQueries({
        queryKey: ["admin", "org-creation-requests-counts"],
      });
    },
    onError: (error) => setRejectError(errorMessage(error)),
  });

  const { items, total } = normalizeRequests(query.data);
  const counts: Record<RequestTab, number> = useMemo(() => {
    if (countsQuery.data) return countsQuery.data;
    const fallback: Record<RequestTab, number> = { pending: 0, approved: 0, rejected: 0, all: 0 };
    fallback[tab] = total;
    return fallback;
  }, [countsQuery.data, tab, total]);

  const filtersActive = Boolean(qParam);
  const isFilteredEmpty = items.length === 0 && filtersActive;

  const tabs = (
    <Tabs
      value={tab}
      onValueChange={(value) => {
        updateParams({ tab: value, page: undefined });
      }}
    >
      <TabsList aria-label="申请状态" className="max-md:h-12 max-md:w-full max-md:justify-start">
        {(Object.keys(TAB_LABEL) as RequestTab[]).map((key) => (
          <TabsTrigger
            key={key}
            value={key}
            className="max-md:h-11 pointer-coarse:h-11"
          >
            {TAB_LABEL[key]}（{counts[key]}）
          </TabsTrigger>
        ))}
      </TabsList>
    </Tabs>
  );

  const openApprove = (request: OrgCreationRequest) => {
    setApproveTarget(request);
    setSeatLimit("5");
    setApproveError(null);
  };

  const openReject = (request: OrgCreationRequest) => {
    setRejectTarget(request);
    setRejectReason("");
    setRejectError(null);
  };

  const submitApprove = () => {
    if (!approveTarget) return;
    const parsed = Number.parseInt(seatLimit, 10);
    if (!Number.isFinite(parsed) || parsed < 1 || parsed > 100) {
      setApproveError("席位上限须为 1–100 的整数");
      return;
    }
    setApproveError(null);
    approve.mutate({ id: approveTarget.id, seatLimit: parsed });
  };

  const submitReject = () => {
    if (!rejectTarget) return;
    const reason = rejectReason.trim();
    if (reason.length === 0) {
      setRejectError("请填写拒绝原因");
      return;
    }
    setRejectError(null);
    reject.mutate({ id: rejectTarget.id, reason });
  };

  const rowActions = (request: OrgCreationRequest) => {
    if (request.status === "pending") {
      return (
        <div className="flex flex-wrap justify-end gap-1.5">
          <Button
            variant="outline"
            size="sm"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => openApprove(request)}
          >
            <CheckIcon data-icon="inline-start" />
            批准
          </Button>
          <Button
            variant="outline"
            size="sm"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => openReject(request)}
          >
            <XIcon data-icon="inline-start" />
            拒绝
          </Button>
        </div>
      );
    }
    if (request.status === "approved" && request.orgId) {
      return (
        <Button
          variant="outline"
          size="sm"
          className="max-md:h-11 pointer-coarse:h-11"
          render={<Link to={`/orgs/${encodeURIComponent(request.orgId)}`} />}
          nativeButton={false}
        >
          <ArrowRightIcon data-icon="inline-start" />
          查看组织
        </Button>
      );
    }
    return (
      <span className="text-xs text-muted-foreground">
        {request.reviewedAt ? formatDateTime(request.reviewedAt) : "—"}
      </span>
    );
  };

  return (
    <>
      <ListPageLayout
        header={<PageHeader title="创建申请审核" />}
        toolbar={
          <>
            {tabs}
            <Toolbar>
              <InputGroup className="max-w-xs max-md:w-full">
                <InputGroupAddon>
                  <SearchIcon />
                </InputGroupAddon>
                <InputGroupInput
                  placeholder="搜索组织名称、申请人或说明"
                  aria-label="搜索创建申请"
                  value={search}
                  onChange={(event) => setSearch(event.target.value)}
                />
              </InputGroup>
              <Button
                variant="outline"
                className="ml-auto max-md:h-11 pointer-coarse:h-11"
                onClick={() => void query.refetch()}
                disabled={query.isFetching}
              >
                <RefreshCcwIcon data-icon="inline-start" />
                刷新
              </Button>
            </Toolbar>
          </>
        }
        isEmpty={items.length === 0}
      >
        {query.isPending ? (
          isMobile ? (
            <MobileCardSkeleton rows={4} />
          ) : (
            <div className="rounded-lg border">
              <Table>
                <TableBody>
                  <TableSkeletonRows rows={4} columns={5} />
                </TableBody>
              </Table>
            </div>
          )
        ) : query.isError ? (
          <ErrorState
            title="创建申请加载失败"
            message={errorMessage(query.error)}
            onRetry={() => void query.refetch()}
          />
        ) : items.length === 0 ? (
          isFilteredEmpty ? (
            <EmptyState
              icon={<SearchIcon />}
              title="没有匹配的创建申请"
              description="当前状态下还没有申请；可切换申请状态或清空搜索。"
              action={
                <Button
                  variant="outline"
                  onClick={() => updateParams({ q: undefined, tab: undefined, page: undefined }, true)} className="max-md:h-11 pointer-coarse:h-11" >
                  清空筛选
                </Button>
              }
            />
          ) : (
            <EmptyState
              icon={<InboxIcon />}
              title="还没有组织创建申请"
              description="外部用户提交创建组织申请后会出现在这里，等待管理员审核。"
              action={
                <Button
                  variant="outline"
                  className="max-md:h-11 pointer-coarse:h-11"
                  render={<Link to="/orgs" />}
                  nativeButton={false}
                >
                  <Building2Icon data-icon="inline-start" />
                  前往组织列表
                </Button>
              }
            />
          )
        ) : isMobile ? (
          <MobileCardList>
            {items.map((request) => (
              <Item key={request.id} variant="outline" role="listitem">
                <ItemContent className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <ItemTitle className="min-w-0 truncate">{request.name}</ItemTitle>
                    <RequestStatus request={request} />
                  </div>
                  <ItemDescription>
                    <RequesterName request={request} />
                  </ItemDescription>
                  <ItemDescription>提交时间 {formatDateTime(request.createdAt)}</ItemDescription>
                  {request.note ? <ItemDescription>{request.note}</ItemDescription> : null}
                  {request.status === "rejected" ? (
                    <ItemDescription>拒绝原因：{request.rejectReason || "—"}</ItemDescription>
                  ) : null}
                </ItemContent>
                <ItemActions>{rowActions(request)}</ItemActions>
              </Item>
            ))}
          </MobileCardList>
        ) : (
          <div className="rounded-lg border">
            <Table>
              <TableCaption className="sr-only">组织创建申请列表</TableCaption>
              <TableHeader>
                <TableRow>
                  <TableHead>申请人</TableHead>
                  <TableHead>申请组织</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>提交时间</TableHead>
                  <TableHead className="text-right">
                    <span className="sr-only">操作</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((request) => (
                  <TableRow key={request.id}>
                    <TableCell>
                      <RequesterName request={request} />
                    </TableCell>
                    <TableCell className="max-w-72 whitespace-normal">
                      <div className="flex flex-col gap-0.5">
                        <span className="font-medium">{request.name}</span>
                        {request.note ? (
                          <span className="text-xs text-muted-foreground">{request.note}</span>
                        ) : null}
                        {request.status === "rejected" ? (
                          <span className="text-xs text-muted-foreground">
                            拒绝原因：{request.rejectReason || "—"}
                          </span>
                        ) : null}
                      </div>
                    </TableCell>
                    <TableCell>
                      <RequestStatus request={request} />
                    </TableCell>
                    <TableCell>
                      <span className="whitespace-nowrap text-muted-foreground">
                        {formatDateTime(request.createdAt)}
                      </span>
                    </TableCell>
                    <TableCell>
                      <div className="flex justify-end">{rowActions(request)}</div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </ListPageLayout>

      {!query.isError ? (
        <PaginationFooter
          page={page}
          pageSize={pageSize}
          total={total}
          hrefFor={(nextPage, nextPageSize) => {
          const next = new URLSearchParams(searchParams);
          if (nextPage <= 1) next.delete("page");
          else next.set("page", String(nextPage));
          if (nextPageSize === DEFAULT_PAGE_SIZE) next.delete("pageSize");
          else next.set("pageSize", String(nextPageSize));
          const suffix = next.toString();
          return suffix ? `/org-requests?${suffix}` : "/org-requests";
        }}
          onPageChange={(nextPage) =>
            updateParams({ page: nextPage <= 1 ? undefined : String(nextPage) }, true)
          }
          onPageSizeChange={(nextPageSize) =>
            updateParams(
              {
                pageSize: nextPageSize === DEFAULT_PAGE_SIZE ? undefined : String(nextPageSize),
                page: undefined,
              },
              true,
            )
          }
        />
      ) : null}

      <Dialog
        open={approveTarget !== null}
        onOpenChange={(open) => {
          if (!open && approve.isPending) return;
          if (!open) {
            setApproveTarget(null);
            setApproveError(null);
            setSeatLimit("5");
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>批准创建组织申请</DialogTitle>
            <DialogDescription>
              批准后为申请人创建组织并设为所有者；申请置为已通过。
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <dl className="flex flex-col gap-1.5 text-sm">
              <div className="flex gap-2">
                <dt className="w-20 shrink-0 text-muted-foreground">申请人</dt>
                <dd className="min-w-0 flex-1">
                  {approveTarget?.requesterName || approveTarget?.requesterUsername || "—"}
                  {approveTarget?.requesterUsername ? (
                    <span className="ml-1 font-mono text-xs text-muted-foreground">
                      {approveTarget.requesterUsername}
                    </span>
                  ) : null}
                </dd>
              </div>
              <div className="flex gap-2">
                <dt className="w-20 shrink-0 text-muted-foreground">提交时间</dt>
                <dd className="min-w-0 flex-1">
                  {approveTarget ? formatDateTime(approveTarget.createdAt) : "—"}
                </dd>
              </div>
              <div className="flex gap-2">
                <dt className="w-20 shrink-0 text-muted-foreground">申请组织</dt>
                <dd className="min-w-0 flex-1 font-medium">{approveTarget?.name}</dd>
              </div>
              {approveTarget?.note ? (
                <div className="flex gap-2">
                  <dt className="w-20 shrink-0 text-muted-foreground">用途说明</dt>
                  <dd className="min-w-0 flex-1 break-words">{approveTarget.note}</dd>
                </div>
              ) : null}
            </dl>
            <Field>
              <FieldLabel htmlFor="org-request-seat-limit">成员席位上限</FieldLabel>
              <Input
                id="org-request-seat-limit"
                type="number"
                min={1}
                max={100}
                value={seatLimit}
                onChange={(event) => setSeatLimit(event.target.value)}
              />
            </Field>
            <Alert>
              <AlertTitle>同意创建组织</AlertTitle>
              <AlertDescription>
                申请人成为所有者并占用 1 个席位，默认席位上限 5（范围 1–100）。
              </AlertDescription>
            </Alert>
            {approveError ? <FieldError>{approveError}</FieldError> : null}
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" onClick={() => setApproveTarget(null)} className="max-md:h-11 pointer-coarse:h-11" >
              取消
            </Button>
            <Button onClick={submitApprove} disabled={approve.isPending} className="max-md:h-11 pointer-coarse:h-11">
              批准并创建组织
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={rejectTarget !== null}
        onOpenChange={(open) => {
          if (!open && reject.isPending) return;
          if (!open) {
            setRejectTarget(null);
            setRejectReason("");
            setRejectError(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>拒绝创建组织申请</DialogTitle>
            <DialogDescription>
              拒绝后不会创建组织，申请人的账号保持个人客户；申请人会看到该原因并可重新申请。
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <dl className="flex flex-col gap-1.5 text-sm">
              <div className="flex gap-2">
                <dt className="w-20 shrink-0 text-muted-foreground">申请人</dt>
                <dd className="min-w-0 flex-1">
                  {rejectTarget?.requesterName || rejectTarget?.requesterUsername || "—"}
                </dd>
              </div>
              <div className="flex gap-2">
                <dt className="w-20 shrink-0 text-muted-foreground">申请组织</dt>
                <dd className="min-w-0 flex-1 font-medium">{rejectTarget?.name}</dd>
              </div>
              {rejectTarget?.note ? (
                <div className="flex gap-2">
                  <dt className="w-20 shrink-0 text-muted-foreground">用途说明</dt>
                  <dd className="min-w-0 flex-1 break-words">{rejectTarget.note}</dd>
                </div>
              ) : null}
            </dl>
            <Field data-invalid={rejectError ? true : undefined}>
              <FieldLabel htmlFor="org-request-reject-reason">拒绝原因</FieldLabel>
              <Textarea
                id="org-request-reject-reason"
                rows={3}
                value={rejectReason}
                placeholder="例如：组织名称与已有组织冲突，请更换名称后重新申请"
                aria-invalid={rejectError ? true : undefined}
                onChange={(event) => setRejectReason(event.target.value)}
              />
              {rejectError ? <FieldError>{rejectError}</FieldError> : null}
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" onClick={() => setRejectTarget(null)} className="max-md:h-11 pointer-coarse:h-11" >
              取消
            </Button>
            <Button onClick={submitReject} disabled={reject.isPending} className="max-md:h-11 pointer-coarse:h-11">
              拒绝申请
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
