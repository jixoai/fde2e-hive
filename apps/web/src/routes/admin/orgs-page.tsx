// FDE2E Hive web —— 管理端「企业管理」/orgs（hive-account-domains org-management）
//
// 组织列表（GET /api/admin/orgs）；status 含 active/suspended/dissolved，中文映射。
// 页头提供「创建申请审核（N）」入口（/org-requests）与「创建组织」对话框（POST /api/admin/orgs，
// 视为已审核；默认席位上限 5）。后端切片未就绪时保持可重试错误/空态，不伪造组织数据。
import { useState } from "react";
import { Link } from "react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Building2Icon, InboxIcon, PlusIcon, RefreshCcwIcon, SearchIcon, ArrowRightIcon } from "lucide-react";
import { toast } from "sonner";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { PageHeader } from "@/components/blocks/page-header";
import { Toolbar } from "@/components/blocks/toolbar";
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
import { Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import {
  api,
  type AdminOrgSummary,
  type OrgCreationRequest,
  type OrgStatus,
} from "@/lib/api";
import { errorMessage } from "@/lib/errors";

const STATUS_LABEL: Record<OrgStatus, string> = {
  active: "生效中",
  suspended: "已停用",
  dissolved: "已解散",
};

/** 兼容 `{ items }` 与裸数组两种列表响应形状。 */
function normalizeRequestList(
  data: { items: OrgCreationRequest[]; total?: number } | OrgCreationRequest[] | undefined,
): { items: OrgCreationRequest[]; total: number } {
  if (!data) return { items: [], total: 0 };
  if (Array.isArray(data)) return { items: data, total: data.length };
  return { items: data.items ?? [], total: data.total ?? data.items?.length ?? 0 };
}

export function AdminOrgsPage() {
  const queryClient = useQueryClient();
  const [search, setSearch] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [ownerAccountId, setOwnerAccountId] = useState("");
  const [seatLimit, setSeatLimit] = useState("5");
  const [formError, setFormError] = useState<string | null>(null);

  const query = useQuery({
    queryKey: ["admin", "orgs", search],
    queryFn: () => api.adminOrgs({ page: 1, pageSize: 50, search: search.trim() || undefined }),
    retry: false,
  });
  const requestsQuery = useQuery({
    queryKey: ["admin", "org-creation-requests", "pending-count"],
    queryFn: () => api.adminOrgCreationRequests({ status: "pending", page: 1, pageSize: 100 }),
    retry: false,
  });
  const customersQuery = useQuery({
    queryKey: ["admin", "customers", "all-active"],
    queryFn: () => api.adminCustomers({ page: 1, pageSize: 100 }),
    retry: false,
  });
  const createOrg = useMutation({
    mutationFn: (input: { name: string; ownerAccountId: string; seatLimit?: number }) =>
      api.adminCreateOrg(input),
    onSuccess: () => {
      toast.success("组织已创建");
      setCreateOpen(false);
      setName("");
      setOwnerAccountId("");
      setSeatLimit("5");
      setFormError(null);
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs"] });
      void queryClient.invalidateQueries({ queryKey: ["admin", "customers"] });
    },
    onError: (error) => {
      setFormError(errorMessage(error));
    },
  });

  const items: AdminOrgSummary[] = query.data?.items ?? [];
  const pendingCount = normalizeRequestList(requestsQuery.data).total;
  const customers = (customersQuery.data?.items ?? []).filter((customer) => !customer.banned);

  const openCreateDialog = () => {
    setFormError(null);
    setCreateOpen(true);
  };

  const submitCreate = () => {
    const trimmedName = name.trim();
    const parsedSeat = Number.parseInt(seatLimit, 10);
    if (trimmedName.length === 0) {
      setFormError("请输入组织名称");
      return;
    }
    if (trimmedName.length > 64) {
      setFormError("组织名称最多 64 个字");
      return;
    }
    if (!ownerAccountId) {
      setFormError("请选择所有者");
      return;
    }
    if (!Number.isFinite(parsedSeat) || parsedSeat < 1 || parsedSeat > 100) {
      setFormError("席位上限须为 1–100 的整数");
      return;
    }
    setFormError(null);
    createOrg.mutate({
      name: trimmedName,
      ownerAccountId,
      seatLimit: parsedSeat,
    });
  };

  return (
    <>
      <ListPageLayout
        header={
          <PageHeader
            title="组织列表"
            actions={
              <>
                <Button
                  variant="outline"
                  render={<Link to="/org-requests" className="max-md:h-11 pointer-coarse:h-11" />}
                  nativeButton={false}
                >
                  <InboxIcon data-icon="inline-start" />
                  创建申请审核（{pendingCount}）
                </Button>
                <Button onClick={openCreateDialog} className="max-md:h-11 pointer-coarse:h-11">
                  <PlusIcon data-icon="inline-start" />
                  创建组织
                </Button>
              </>
            }
          />
        }
        toolbar={
          <Toolbar>
            <InputGroup className="max-w-xs">
              <InputGroupAddon>
                <SearchIcon />
              </InputGroupAddon>
              <InputGroupInput
                placeholder="搜索组织名称"
                aria-label="搜索组织"
                value={search}
                onChange={(event) => setSearch(event.target.value)}
              />
            </InputGroup>
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11 ml-auto"
              onClick={() => void query.refetch()}
              disabled={query.isFetching}
            >
              <RefreshCcwIcon data-icon="inline-start" />
              刷新
            </Button>
          </Toolbar>
        }
        isEmpty={items.length === 0}
      >
        {query.isPending ? (
          <div className="flex flex-col gap-2" aria-busy="true">
            <Skeleton className="h-16 w-full rounded-xl" />
            <Skeleton className="h-16 w-full rounded-xl" />
          </div>
        ) : query.isError ? (
          <ErrorState
            title="组织列表暂时无法加载"
            message={errorMessage(query.error)}
            onRetry={() => void query.refetch()}
          />
        ) : items.length === 0 ? (
          <EmptyState
            icon={<Building2Icon />}
            title="还没有组织"
            description="客户创建组织后会出现在这里。"
          />
        ) : (
          <ItemGroup>
            {items.map((org) => (
              <Item key={org.id} variant="outline" size="sm" role="listitem">
                <ItemContent className="min-w-0">
                  <ItemTitle>{org.name}</ItemTitle>
                  <ItemDescription className="flex flex-wrap gap-x-3">
                    <span>{STATUS_LABEL[org.status]}</span>
                    {org.seatLimit !== null ? (
                      <span>
                        席位 {org.seatsUsed}/{org.seatLimit}
                      </span>
                    ) : null}
                    {org.ownerDisplayName || org.ownerUsername ? (
                      <span>所有者 {org.ownerDisplayName || org.ownerUsername}</span>
                    ) : null}
                  </ItemDescription>
                </ItemContent>
                <ItemActions>
                  <Button
                    variant="outline"
                    size="sm"
                    className="max-md:h-11 pointer-coarse:h-11"
                    render={<Link to={`/orgs/${encodeURIComponent(org.id)}`} />}
                    nativeButton={false}
                  >
                    <ArrowRightIcon data-icon="inline-start" />
                    管理组织
                  </Button>
                </ItemActions>
              </Item>
            ))}
          </ItemGroup>
        )}
      </ListPageLayout>

      <Dialog
        open={createOpen}
        onOpenChange={(open) => {
          if (!open && createOrg.isPending) return;
          setCreateOpen(open);
          if (!open) setFormError(null);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>创建组织</DialogTitle>
            <DialogDescription>
              管理员直接创建视为已审核：写入组织与所有者成员关系，默认席位上限 5。
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="admin-org-name">组织名称</FieldLabel>
              <Input
                id="admin-org-name"
                value={name}
                maxLength={64}
                placeholder="例如：南屿民宿"
                onChange={(event) => setName(event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="admin-org-owner">所有者（外部账号）</FieldLabel>
              <Select
                value={ownerAccountId}
                onValueChange={(value) => setOwnerAccountId(value ?? "")}
                items={customers.map((customer) => ({
                  label: `${customer.displayName || customer.username || customer.id}（${customer.username ?? customer.id}）`,
                  value: customer.id,
                }))}
              >
                <SelectTrigger id="admin-org-owner" aria-label="所有者" className="max-md:min-h-11 pointer-coarse:min-h-11 w-full">
                  <SelectValue placeholder="选择外部客户" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {customers.map((customer) => (
                      <SelectItem key={customer.id} value={customer.id}>
                        {customer.displayName || customer.username || customer.id}（
                        {customer.username ?? customer.id}）
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
              {customersQuery.isError ? (
                <FieldError>客户列表暂时无法加载，请稍后重试</FieldError>
              ) : customers.length === 0 && customersQuery.isSuccess ? (
                <FieldError>还没有可用的外部客户</FieldError>
              ) : null}
            </Field>
            <Field>
              <FieldLabel htmlFor="admin-org-seat-limit">席位上限</FieldLabel>
              <Input
                id="admin-org-seat-limit"
                type="number"
                min={1}
                max={100}
                value={seatLimit}
                onChange={(event) => setSeatLimit(event.target.value)}
              />
            </Field>
            {formError ? <FieldError>{formError}</FieldError> : null}
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)} className="max-md:h-11 pointer-coarse:h-11" >
              取消
            </Button>
            <Button
              onClick={submitCreate}
              disabled={createOrg.isPending}
              className="max-md:h-11 pointer-coarse:h-11"
            >
              创建组织
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
