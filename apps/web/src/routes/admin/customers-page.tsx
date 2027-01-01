// FDE2E Hive web —— 管理端「客户管理」/customers（hive-account-domains）
//
// 外部客户列表（GET /api/admin/customers）；个人/企业由服务端按「拥有或属于非 dissolved 组织」
// 判定。列表 → 客户详情 Sheet（GET /api/admin/customers/:id）/ 线索转客户 / 套用权限模板。
// 五态：加载骨架 / 空态 / 可重试错误 / 权限不足（路由 AdminOnly）/ 成功 Toast。
import { useMemo, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { RefreshCcwIcon, SearchIcon, UserPlusIcon, UserRoundIcon } from "lucide-react";
import { toast } from "sonner";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TemplateApplyDialog } from "@/components/blocks/template-apply-dialog";
import { Toolbar } from "@/components/blocks/toolbar";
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
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type CustomerSummary } from "@/lib/api";
import { capabilityBySlug } from "@/lib/capability-catalog";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";

function capabilityLabel(slug: string): string {
  return capabilityBySlug(slug)?.name ?? slug;
}

const ORG_ROLE_LABEL: Record<string, string> = {
  owner: "所有者",
  admin: "管理员",
  member: "成员",
};

const ORG_STATUS_LABEL: Record<string, string> = {
  active: "生效中",
  suspended: "已停用",
  dissolved: "已解散",
};

const AUTH_STATUS_LABEL: Record<string, string> = {
  active: "生效中",
  revoked: "已回收",
  expired: "已过期",
};

export function AdminCustomersPage() {
  const queryClient = useQueryClient();
  const [search, setSearch] = useState("");
  const [detailTarget, setDetailTarget] = useState<CustomerSummary | null>(null);
  const [templateTarget, setTemplateTarget] = useState<CustomerSummary | null>(null);
  const [convertOpen, setConvertOpen] = useState(false);
  const [submissionId, setSubmissionId] = useState("");
  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [password, setPassword] = useState("");
  const [linkedAccountId, setLinkedAccountId] = useState("");
  const [convertError, setConvertError] = useState<string | null>(null);
  const [convertSecret, setConvertSecret] = useState<{ username: string; password: string } | null>(null);

  const query = useQuery({
    queryKey: ["admin", "customers", search],
    queryFn: () => api.adminCustomers({ page: 1, pageSize: 20, search: search.trim() || undefined }),
    retry: false,
  });
  const templatesQuery = useQuery({
    queryKey: ["admin", "permission-templates"],
    queryFn: () => api.adminPermissionTemplates(),
    retry: false,
    enabled: templateTarget !== null,
  });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);

  const submitConvert = async () => {
    const trimmedSubmission = submissionId.trim();
    if (trimmedSubmission === "") {
      setConvertError("请输入线索 id");
      return;
    }
    setConvertError(null);
    try {
      const result = await api.adminCustomerConvertLead({
        submissionId: trimmedSubmission,
        username: username.trim() || undefined,
        displayName: displayName.trim() || undefined,
        password: password || undefined,
        linkedAccountId: linkedAccountId.trim() || undefined,
      });
      toast.success(result.created ? "已开户并关联线索" : "线索已关联客户");
      setConvertOpen(false);
      if (result.created && result.initialPassword) {
        setConvertSecret({
          username: username.trim(),
          password: result.initialPassword,
        });
      }
      setSubmissionId("");
      setUsername("");
      setDisplayName("");
      setPassword("");
      setLinkedAccountId("");
      void queryClient.invalidateQueries({ queryKey: ["admin", "customers"] });
    } catch (error) {
      setConvertError(errorMessage(error));
    }
  };

  return (
    <>
      <ListPageLayout
        header={<PageHeader title="客户列表" />}
        toolbar={
          <Toolbar>
            <InputGroup className="max-w-xs max-md:w-full">
              <InputGroupAddon>
                <SearchIcon />
              </InputGroupAddon>
              <InputGroupInput
                placeholder="搜索用户名或显示名"
                aria-label="搜索客户"
                value={search}
                onChange={(event) => setSearch(event.target.value)}
              />
            </InputGroup>
            <div className="ml-auto flex flex-wrap items-center gap-2">
              <Button
                variant="outline"
                className="max-md:h-11 pointer-coarse:h-11"
                onClick={() => void query.refetch()}
                disabled={query.isFetching}
              >
                <RefreshCcwIcon data-icon="inline-start" />
                刷新
              </Button>
              <Button
                className="max-md:h-11 pointer-coarse:h-11"
                onClick={() => {
                  setConvertError(null);
                  setConvertOpen(true);
                }}
              >
                <UserPlusIcon data-icon="inline-start" />
                线索转客户
              </Button>
            </div>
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
            title="客户列表暂时无法加载"
            message={errorMessage(query.error)}
            onRetry={() => void query.refetch()}
          />
        ) : items.length === 0 ? (
          <EmptyState
            icon={<UserRoundIcon />}
            title="还没有客户"
            description="外部客户注册或由管理员开通后会显示在这里。"
          />
        ) : (
          <ItemGroup>
            {items.map((customer) => (
              <Item key={customer.id} variant="outline" size="sm" role="listitem">
                <ItemContent className="min-w-0">
                  <ItemTitle>{customer.displayName || customer.username || customer.id}</ItemTitle>
                  <ItemDescription className="flex flex-wrap gap-x-3">
                    <span className="font-mono">{customer.username ?? "—"}</span>
                    <span>{customer.kind === "enterprise" ? "企业客户" : "个人客户"}</span>
                    {customer.orgCount ? <span>{customer.orgCount} 个组织</span> : null}
                  </ItemDescription>
                </ItemContent>
                <ItemActions>
                  <Button
                    variant="outline"
                    size="sm"
                    className="max-md:h-11 pointer-coarse:h-11"
                    onClick={() => setDetailTarget(customer)}
                  >
                    查看详情
                  </Button>
                </ItemActions>
              </Item>
            ))}
          </ItemGroup>
        )}
      </ListPageLayout>

      <CustomerDetailSheet
        target={detailTarget}
        onOpenChange={(open) => {
          if (!open) setDetailTarget(null);
        }}
        onApplyTemplate={(customer) => setTemplateTarget(customer)}
      />

      <Dialog
        open={convertOpen}
        onOpenChange={(next) => {
          setConvertOpen(next);
          if (!next) {
            setConvertError(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>线索转客户</DialogTitle>
            <DialogDescription>
              填入联系线索 id；可开户（用户名 + 可选初始密码）或关联已有客户 id，二者二选一。
            </DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel htmlFor="convert-submission-id">线索 id</FieldLabel>
            <Input
              id="convert-submission-id"
              value={submissionId}
              placeholder="联系线索的 id"
              autoComplete="off"
              onChange={(event) => setSubmissionId(event.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="convert-username">开户用户名（可选）</FieldLabel>
            <Input
              id="convert-username"
              value={username}
              placeholder="例如 linxiao"
              autoComplete="off"
              onChange={(event) => setUsername(event.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="convert-display-name">显示名（可选）</FieldLabel>
            <Input
              id="convert-display-name"
              value={displayName}
              placeholder="默认为线索联系人名"
              autoComplete="off"
              onChange={(event) => setDisplayName(event.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="convert-password">初始密码（可选）</FieldLabel>
            <Input
              id="convert-password"
              type="password"
              value={password}
              placeholder="留空则生成一次性初始密码"
              autoComplete="new-password"
              onChange={(event) => setPassword(event.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="convert-linked-account">关联已有客户 id（可选）</FieldLabel>
            <Input
              id="convert-linked-account"
              value={linkedAccountId}
              placeholder="与开户用户名二选一"
              autoComplete="off"
              onChange={(event) => setLinkedAccountId(event.target.value)}
            />
          </Field>
          {convertError ? <FieldError>{convertError}</FieldError> : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setConvertOpen(false)} className="max-md:h-11 pointer-coarse:h-11" >
              取消
            </Button>
            <Button onClick={() => void submitConvert()} className="max-md:h-11 pointer-coarse:h-11" >
              转换
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <OneTimeSecretDialog
        open={convertSecret !== null}
        onOpenChange={(open) => {
          if (!open) setConvertSecret(null);
        }}
        title="客户已开户"
        description="以下初始密码只显示一次，请通过安全渠道发给对方；对方首次登录须修改密码。"
        fields={
          convertSecret
            ? [
                { label: "用户名", value: convertSecret.username },
                { label: "初始密码", value: convertSecret.password },
              ]
            : []
        }
      />

      <TemplateApplyDialog
        open={templateTarget !== null}
        onOpenChange={(open) => {
          if (!open) setTemplateTarget(null);
        }}
        targetLabel={`客户「${templateTarget?.displayName || templateTarget?.username || ""}」`}
        templates={templatesQuery.data?.items ?? []}
        templatesLoading={templatesQuery.isPending}
        templatesError={templatesQuery.isError ? errorMessage(templatesQuery.error) : null}
        apply={(input) => api.adminCustomerApplyTemplate(templateTarget?.id ?? "", input)}
        onApplied={(response) => {
          toast.success(`已套用模板（${response.applied} 项写入）`);
          setTemplateTarget(null);
          void queryClient.invalidateQueries({ queryKey: ["admin", "customers"] });
        }}
      />
    </>
  );
}

function CustomerDetailSheet({
  target,
  onOpenChange,
  onApplyTemplate,
}: {
  target: CustomerSummary | null;
  onOpenChange: (open: boolean) => void;
  onApplyTemplate: (customer: CustomerSummary) => void;
}) {
  const detailQuery = useQuery({
    queryKey: ["admin", "customer-detail", target?.id ?? ""],
    queryFn: () => api.adminCustomerGet(target?.id ?? ""),
    enabled: target !== null,
    retry: false,
  });
  const detail = target ? detailQuery.data : undefined;

  return (
    <Sheet open={target !== null} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="w-full sm:max-w-lg">
        <SheetHeader>
          <SheetTitle>客户详情</SheetTitle>
          <SheetDescription>
            {target?.displayName || target?.username || ""}
          </SheetDescription>
        </SheetHeader>
        <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-4">
          {detailQuery.isPending ? (
            <Skeleton className="h-48 w-full" />
          ) : detailQuery.isError ? (
            <ErrorState
              title="客户详情暂时无法加载"
              message={errorMessage(detailQuery.error)}
              onRetry={() => void detailQuery.refetch()}
            />
          ) : detail ? (
            <>
              <dl className="flex flex-col gap-2 text-sm">
                <div className="flex gap-2">
                  <dt className="w-20 shrink-0 text-muted-foreground">用户名</dt>
                  <dd className="min-w-0 font-mono break-words">{detail.customer.username ?? "—"}</dd>
                </div>
                <div className="flex gap-2">
                  <dt className="w-20 shrink-0 text-muted-foreground">显示名</dt>
                  <dd className="min-w-0">{detail.customer.displayName || "—"}</dd>
                </div>
                <div className="flex gap-2">
                  <dt className="w-20 shrink-0 text-muted-foreground">类型</dt>
                  <dd>{detail.customer.kind === "enterprise" ? "企业客户" : "个人客户"}</dd>
                </div>
                <div className="flex gap-2">
                  <dt className="w-20 shrink-0 text-muted-foreground">状态</dt>
                  <dd>
                    {detail.customer.banned ? (
                      <StatusBadge tone="danger" label="已禁用" />
                    ) : (
                      "生效中"
                    )}
                  </dd>
                </div>
                {detail.contactName ? (
                  <div className="flex gap-2">
                    <dt className="w-20 shrink-0 text-muted-foreground">联系人</dt>
                    <dd className="min-w-0">{detail.contactName}</dd>
                  </div>
                ) : null}
                {detail.contactEmail ? (
                  <div className="flex gap-2">
                    <dt className="w-20 shrink-0 text-muted-foreground">联系邮箱</dt>
                    <dd className="min-w-0 break-words">{detail.contactEmail}</dd>
                  </div>
                ) : null}
                {detail.contactPhone ? (
                  <div className="flex gap-2">
                    <dt className="w-20 shrink-0 text-muted-foreground">联系电话</dt>
                    <dd className="min-w-0">{detail.contactPhone}</dd>
                  </div>
                ) : null}
                {detail.customer.createdAt ? (
                  <div className="flex gap-2">
                    <dt className="w-20 shrink-0 text-muted-foreground">创建时间</dt>
                    <dd>{formatDateTime(detail.customer.createdAt)}</dd>
                  </div>
                ) : null}
              </dl>

              <section className="flex flex-col gap-2">
                <h3 className="text-sm font-medium">所属组织</h3>
                {detail.orgs.length === 0 ? (
                  <p className="text-sm text-muted-foreground">未加入组织。</p>
                ) : (
                  <ul className="flex flex-col divide-y rounded-md border">
                    {detail.orgs.map((org) => (
                      <li key={org.id} className="flex items-center justify-between gap-2 px-3 py-2 text-sm">
                        <span className="min-w-0 truncate font-medium">{org.name}</span>
                        <span className="shrink-0 text-muted-foreground">
                          {ORG_ROLE_LABEL[org.role] ?? "成员"} · {ORG_STATUS_LABEL[org.status] ?? "未知"}
                        </span>
                      </li>
                    ))}
                  </ul>
                )}
              </section>

              <section className="flex flex-col gap-2">
                <h3 className="text-sm font-medium">直接能力</h3>
                {detail.directCapabilities.length === 0 ? (
                  <p className="text-sm text-muted-foreground">无直接能力。</p>
                ) : (
                  <div className="flex flex-wrap gap-1">
                    {detail.directCapabilities.map((slug) => (
                      <Badge key={slug} variant="outline">
                        {capabilityLabel(slug)}
                      </Badge>
                    ))}
                  </div>
                )}
              </section>

              <section className="flex flex-col gap-2">
                <h3 className="text-sm font-medium">有效能力</h3>
                {detail.effectiveCapabilities.length === 0 ? (
                  <p className="text-sm text-muted-foreground">暂无有效能力。</p>
                ) : (
                  <div className="flex flex-wrap gap-1">
                    {detail.effectiveCapabilities.map((slug) => (
                      <Badge key={slug} variant="outline">
                        {capabilityLabel(slug)}
                      </Badge>
                    ))}
                  </div>
                )}
              </section>

              <section className="flex flex-col gap-2">
                <h3 className="text-sm font-medium">应用授权</h3>
                {detail.appAuthorizations.length === 0 ? (
                  <p className="text-sm text-muted-foreground">还没有应用授权。</p>
                ) : (
                  <ul className="flex flex-col divide-y rounded-md border">
                    {detail.appAuthorizations.map((auth) => (
                      <li key={auth.id} className="flex items-center justify-between gap-2 px-3 py-2 text-sm">
                        <span className="font-medium">{auth.appKey}</span>
                        <span className="text-muted-foreground">
                          {AUTH_STATUS_LABEL[auth.status] ?? "未知"}
                          {auth.createdAt ? ` · ${formatDateTime(auth.createdAt)}` : ""}
                        </span>
                      </li>
                    ))}
                  </ul>
                )}
              </section>
            </>
          ) : null}
        </div>
        <SheetFooter className="flex-row justify-between gap-2 border-t">
          <Button
            variant="outline"
            className="max-md:h-11 pointer-coarse:h-11"
            disabled={!target}
            onClick={() => {
              if (target) onApplyTemplate(target);
            }}
          >
            套用模板
          </Button>
          <Button
            variant="outline"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => onOpenChange(false)}
          >
            关闭
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  );
}
