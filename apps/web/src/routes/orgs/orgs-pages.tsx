// FDE2E Hive web —— accounts 用户端「我的组织」（扁平导航：首页/我的应用/账号信息/登录与安全/关联的应用/我的组织）
//
// 扁平路由：
//   /orgs             我的组织列表（创建组织走「申请创建组织」→ Hive 管理员审核；账号类型不变）
//   /orgs/:id         成员
//   /orgs/:id/invitations  邀请
//   /orgs/:id/apps    应用
//   /orgs/:id/settings 设置（改名、所有者转让、退出、解散）
// 数据来自 /api/me/orgs* 与 /api/me/org-creation-requests*；后端未就绪时呈现错误/空态，不造假数据。
import { useState } from "react";
import { Link, NavLink, useNavigate, useParams } from "react-router";
import {
  Building2Icon,
  CircleSlashIcon,
  ClockIcon,
  LockIcon,
  PlusIcon,
  TriangleAlertIcon,
} from "lucide-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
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
import { Progress } from "@/components/ui/progress";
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
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import {
  api,
  type OrgCreationRequest,
  type OrgMember,
  type OrgRole,
  type OrgSummary,
} from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";

const ROLE_LABEL: Record<OrgRole, string> = {
  owner: "所有者",
  admin: "管理员",
  member: "成员",
};

const ORG_REQUEST_KEY = ["me", "org-creation-requests"] as const;

type OrgDetailContext = { current: OrgSummary; canManage: boolean };

type OrgDetailShellProps = {
  tab: "members" | "invitations" | "apps" | "settings";
  render: (context: OrgDetailContext) => React.ReactNode;
};

export function MyOrgsPage() {
  const orgsQuery = useQuery({
    queryKey: ["me", "orgs"],
    queryFn: () => api.myOrgs(),
    retry: false,
  });
  const requestsQuery = useQuery({
    queryKey: ORG_REQUEST_KEY,
    queryFn: () => api.myOrgCreationRequests(),
    retry: false,
  });
  const queryClient = useQueryClient();
  const [requestOpen, setRequestOpen] = useState(false);
  const [requestName, setRequestName] = useState("");
  const [requestNote, setRequestNote] = useState("");
  const [nameError, setNameError] = useState<string | null>(null);
  const [noteError, setNoteError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);

  const createRequest = useMutation({
    mutationFn: (input: { name: string; note?: string }) => api.createOrgCreationRequest(input),
    onSuccess: () => {
      toast.success("已提交申请，等待审核");
      setRequestOpen(false);
      setRequestName("");
      setRequestNote("");
      setNameError(null);
      setNoteError(null);
      setServerError(null);
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs"] });
      void queryClient.invalidateQueries({ queryKey: ORG_REQUEST_KEY });
    },
    onError: (error) => {
      setServerError(errorMessage(error));
    },
  });

  const withdraw = useMutation({
    mutationFn: (id: string) => api.withdrawOrgCreationRequest(id),
    onSuccess: () => {
      toast.success("已撤销申请");
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs"] });
      void queryClient.invalidateQueries({ queryKey: ORG_REQUEST_KEY });
    },
    onError: (error) => {
      toast.error(errorMessage(error));
    },
  });

  const items = orgsQuery.data?.items ?? [];
  const requests = (requestsQuery.data?.items ?? []).filter(
    (request) => request.status === "pending" || request.status === "rejected",
  );
  const pending = requests.filter((request) => request.status === "pending");
  const rejected = requests.filter((request) => request.status === "rejected");
  const hasPending = pending.length > 0;
  const isPending = orgsQuery.isPending || requestsQuery.isPending;
  const isError = orgsQuery.isError || requestsQuery.isError;
  const error = orgsQuery.error ?? requestsQuery.error;
  const isEmpty = items.length === 0 && requests.length === 0;
  const canApply = !hasPending && !isPending && !isError;

  const openRequestDialog = () => {
    setNameError(null);
    setNoteError(null);
    setServerError(null);
    setRequestOpen(true);
  };

  const submitRequest = () => {
    const trimmedName = requestName.trim();
    const trimmedNote = requestNote.trim();
    let valid = true;
    if (trimmedName.length === 0) {
      setNameError("请输入组织名称");
      valid = false;
    } else if (trimmedName.length > 80) {
      setNameError("组织名称最多 80 个字");
      valid = false;
    } else {
      setNameError(null);
    }
    if (trimmedNote.length > 500) {
      setNoteError("用途说明最多 500 个字");
      valid = false;
    } else {
      setNoteError(null);
    }
    if (!valid) return;
    setServerError(null);
    createRequest.mutate({
      name: trimmedName,
      ...(trimmedNote.length > 0 ? { note: trimmedNote } : {}),
    });
  };

  const applyButton = (
    <Button onClick={openRequestDialog}>
      <PlusIcon data-icon="inline-start" />
      申请创建组织
    </Button>
  );

  return (
    <ListPageLayout
      header={<PageHeader title="我的组织" actions={canApply ? applyButton : undefined} />}
      isEmpty={isEmpty}
    >
      {isPending ? (
        <div className="flex flex-col gap-2" aria-busy="true">
          <Skeleton className="h-24 w-full rounded-xl" />
          <Skeleton className="h-24 w-full rounded-xl" />
        </div>
      ) : isError ? (
        <ErrorState
          title="组织列表暂时无法加载"
          message={errorMessage(error)}
          onRetry={() => {
            void orgsQuery.refetch();
            void requestsQuery.refetch();
          }}
        />
      ) : isEmpty ? (
        <EmptyState
          icon={<Building2Icon />}
          title="还没有加入组织"
          description="申请创建组织，审核通过后你会成为所有者；也可以接受邀请加入别人的组织。"
          action={
            <Button onClick={openRequestDialog}>
              <PlusIcon data-icon="inline-start" />
              申请创建组织
            </Button>
          }
        />
      ) : (
        <div className="flex flex-col gap-4">
          {items.length > 0 ? (
            <div className="grid gap-3 md:grid-cols-2" role="list" aria-label="我的组织">
              {items.map((org) => (
                <OrgCard key={org.id} org={org} />
              ))}
            </div>
          ) : null}
          {requests.length > 0 ? (
            <div className="flex flex-col gap-3" role="list" aria-label="组织创建申请">
              {pending.map((request) => (
                <OrgRequestCard
                  key={request.id}
                  request={request}
                  pendingWithdraw={withdraw.isPending}
                  onWithdraw={() => withdraw.mutate(request.id)}
                />
              ))}
              {rejected.map((request) => (
                <OrgRequestCard
                  key={request.id}
                  request={request}
                  onReapply={openRequestDialog}
                />
              ))}
            </div>
          ) : null}
        </div>
      )}

      <Dialog
        open={requestOpen}
        onOpenChange={(open) => {
          if (!open && createRequest.isPending) return;
          setRequestOpen(open);
          if (!open) {
            setRequestName("");
            setRequestNote("");
            setNameError(null);
            setNoteError(null);
            setServerError(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>申请创建组织</DialogTitle>
            <DialogDescription>
              提交后由 Hive 管理员审核；审核通过后你会成为该组织的所有者。
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field data-invalid={nameError ? true : undefined}>
              <FieldLabel htmlFor="org-request-name">组织名称</FieldLabel>
              <Input
                id="org-request-name"
                value={requestName}
                maxLength={80}
                placeholder="例如：远山设计"
                autoComplete="organization"
                aria-invalid={nameError ? true : undefined}
                onChange={(event) => setRequestName(event.target.value)}
              />
              {nameError ? <FieldError>{nameError}</FieldError> : null}
            </Field>
            <Field data-invalid={noteError ? true : undefined}>
              <FieldLabel htmlFor="org-request-note">
                用途说明
                <span className="text-xs font-normal text-muted-foreground">可选</span>
              </FieldLabel>
              <Textarea
                id="org-request-note"
                value={requestNote}
                maxLength={500}
                rows={3}
                placeholder="例如：团队协作使用 Chat"
                aria-invalid={noteError ? true : undefined}
                onChange={(event) => setRequestNote(event.target.value)}
              />
              {noteError ? <FieldError>{noteError}</FieldError> : null}
            </Field>
            {serverError ? <FieldError>{serverError}</FieldError> : null}
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" onClick={() => setRequestOpen(false)}>
              取消
            </Button>
            <Button onClick={submitRequest} disabled={createRequest.isPending}>
              提交申请
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </ListPageLayout>
  );
}

function OrgCard({ org }: { org: OrgSummary }) {
  const used = org.memberCount ?? org.seatsUsed;
  const seatLimit = org.seatLimit;
  const percent =
    seatLimit === null || seatLimit === undefined
      ? 100
      : seatLimit > 0
        ? Math.min(100, Math.round((used / seatLimit) * 100))
        : 0;
  return (
    <Card data-slot="org-card" role="listitem">
      <CardHeader>
        <div className="flex items-start gap-3">
          <span
            className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground"
            aria-hidden="true"
          >
            <Building2Icon className="size-4" />
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <CardTitle className="truncate text-base">{org.name}</CardTitle>
            <CardDescription>{ROLE_LABEL[org.role]}</CardDescription>
          </div>
          {org.status === "suspended" ? (
            <StatusBadge tone="warning" label="已停用" description="该组织已被管理员停用。" />
          ) : null}
        </div>
      </CardHeader>
      <CardContent className="flex flex-col gap-2">
        <span className="text-xs text-muted-foreground tabular-nums">
          成员 {used} / {seatLimit ?? "不限"}
        </span>
        <Progress
          value={percent}
          aria-label={`${org.name} 成员用量`}
          aria-valuetext={`${used} / ${seatLimit ?? "不限"}`}
        />
      </CardContent>
      <CardFooter className="justify-end">
        <Button
          variant="outline"
          size="sm"
          render={<Link to={`/orgs/${encodeURIComponent(org.id)}`} />}
          nativeButton={false}
        >
          进入组织
        </Button>
      </CardFooter>
    </Card>
  );
}

function OrgRequestCard({
  request,
  pendingWithdraw = false,
  onWithdraw,
  onReapply,
}: {
  request: OrgCreationRequest;
  pendingWithdraw?: boolean;
  onWithdraw?: () => void;
  onReapply?: () => void;
}) {
  const isPending = request.status === "pending";
  return (
    <Card data-slot="org-request-card" role="listitem">
      <CardHeader>
        <div className="flex items-start gap-3">
          <span
            className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground"
            aria-hidden="true"
          >
            {isPending ? <ClockIcon className="size-4" /> : <CircleSlashIcon className="size-4" />}
          </span>
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <CardTitle className="truncate text-base">{request.name}</CardTitle>
            <CardDescription>提交于 {formatDateTime(request.createdAt)}</CardDescription>
          </div>
          {isPending ? (
            <StatusBadge tone="warning" label="待审核" description="申请正在等待管理员审核。" />
          ) : (
            <StatusBadge tone="danger" label="未通过" description="申请未通过，可重新申请。" />
          )}
        </div>
      </CardHeader>
      {request.note || !isPending ? (
        <CardContent className="flex flex-col gap-1 text-sm">
          {request.note ? <p className="text-muted-foreground">{request.note}</p> : null}
          {!isPending ? (
            <p className="text-muted-foreground">未通过原因：{request.rejectReason ?? ""}</p>
          ) : null}
        </CardContent>
      ) : null}
      {isPending && onWithdraw ? (
        <CardFooter className="justify-end">
          <Button variant="outline" size="sm" disabled={pendingWithdraw} onClick={onWithdraw}>
            撤销申请
          </Button>
        </CardFooter>
      ) : null}
      {!isPending && onReapply ? (
        <CardFooter className="justify-end">
          <Button variant="outline" size="sm" onClick={onReapply}>
            重新申请
          </Button>
        </CardFooter>
      ) : null}
    </Card>
  );
}

/** 组织详情壳：页头 + 四页签（成员 / 邀请 / 应用 / 设置）。 */
function OrgDetailShell({ tab, render }: OrgDetailShellProps) {
  const { id = "" } = useParams();
  const org = useQuery({
    queryKey: ["me", "orgs"],
    queryFn: () => api.myOrgs(),
    retry: false,
  });
  const current = org.data?.items.find((entry) => entry.id === id);
  const canManage = current?.role === "owner" || current?.role === "admin";

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={current?.name ?? "组织"}
        actions={
          <Button variant="outline" size="sm" render={<Link to="/orgs" />} nativeButton={false}>
            返回我的组织
          </Button>
        }
      />
      <Tabs value={tab}>
        <TabsList aria-label="组织页面">
          <TabsTrigger
            value="members"
            render={<NavLink to={`/orgs/${encodeURIComponent(id)}`} end />}
          >
            成员
          </TabsTrigger>
          <TabsTrigger
            value="invitations"
            render={<NavLink to={`/orgs/${encodeURIComponent(id)}/invitations`} />}
          >
            邀请
          </TabsTrigger>
          <TabsTrigger
            value="apps"
            render={<NavLink to={`/orgs/${encodeURIComponent(id)}/apps`} />}
          >
            应用
          </TabsTrigger>
          <TabsTrigger
            value="settings"
            render={<NavLink to={`/orgs/${encodeURIComponent(id)}/settings`} />}
          >
            设置
          </TabsTrigger>
        </TabsList>
      </Tabs>
      {org.isPending ? (
        <Skeleton className="h-40 w-full rounded-xl" />
      ) : org.isError ? (
        <ErrorState
          title="组织暂时无法加载"
          message={errorMessage(org.error)}
          onRetry={() => void org.refetch()}
        />
      ) : !current ? (
        <EmptyState
          icon={<Building2Icon />}
          title="找不到这个组织"
          description="它可能已被解散，或你已不在其中。"
          action={
            <Button variant="outline" render={<Link to="/orgs" />} nativeButton={false}>
              返回我的组织
            </Button>
          }
        />
      ) : (
        <>{render({ current, canManage })}</>
      )}
    </div>
  );
}

function ManageGate({ title, description }: { title: string; description: React.ReactNode }) {
  return (
    <Alert>
      <LockIcon />
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription>{description}</AlertDescription>
    </Alert>
  );
}

export function OrgMembersPage() {
  const { id = "" } = useParams();
  const members = useQuery({
    queryKey: ["me", "orgs", id, "members"],
    queryFn: () => api.orgMembers(id),
    retry: false,
  });
  const items = members.data?.items ?? [];
  const queryClient = useQueryClient();
  const removeMember = useMutation({
    mutationFn: (accountId: string) => api.removeOrgMember(id, accountId),
    onSuccess: () => {
      toast.success("已移除成员");
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs", id, "members"] });
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs"] });
    },
    onError: (error) => {
      toast.error(errorMessage(error));
    },
  });
  const changeRole = useMutation({
    mutationFn: (input: { accountId: string; role: OrgRole }) =>
      api.setOrgMemberRole(id, input.accountId, input.role),
    onSuccess: () => {
      toast.success("已更新权限");
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs", id, "members"] });
      setRoleTarget(null);
    },
  });
  const [target, setTarget] = useState<OrgMember | null>(null);
  const [roleTarget, setRoleTarget] = useState<OrgMember | null>(null);
  const [nextRole, setNextRole] = useState<OrgRole>("member");

  return (
    <>
      <OrgDetailShell
        tab="members"
        render={({ current, canManage }) => {
        const activeCount = items.filter((member) => member.status === "active").length;
        const seatLabel = current.seatLimit ?? "不限";
        const full =
          current.seatLimit !== null &&
          current.seatLimit !== undefined &&
          activeCount >= current.seatLimit;
        return (
          <Card>
            <CardHeader className="flex flex-row items-start justify-between gap-3">
              <CardTitle className="text-base">成员</CardTitle>
              <span className="text-xs tabular-nums text-muted-foreground">
                {activeCount} / {seatLabel} 人
              </span>
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              {!canManage ? (
                <ManageGate
                  title="只有所有者或管理员可以管理成员"
                  description="你可以查看成员。"
                />
              ) : full ? (
                <Alert>
                  <TriangleAlertIcon />
                  <AlertTitle>
                    成员已满（{activeCount} / {current.seatLimit}）
                  </AlertTitle>
                  <AlertDescription>新成员无法加入，请联系组织管理员调整。</AlertDescription>
                </Alert>
              ) : null}
              {members.isPending ? (
                <Skeleton className="h-32 w-full" />
              ) : members.isError ? (
                <ErrorState
                  title="成员暂时无法加载"
                  message={errorMessage(members.error)}
                  onRetry={() => void members.refetch()}
                />
              ) : items.length === 0 ? (
                <EmptyState
                  icon={<Building2Icon />}
                  title="还没有成员"
                  description="邀请成员加入组织。"
                />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>成员</TableHead>
                      <TableHead>权限</TableHead>
                      <TableHead>状态</TableHead>
                      <TableHead className="text-right">
                        <span className="sr-only">操作</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {items.map((member) => (
                      <TableRow key={member.accountId}>
                        <TableCell>
                          <div className="flex flex-col">
                            <span className="font-medium">
                              {member.displayName || member.username || member.accountId}
                            </span>
                            {member.username ? (
                              <span className="text-xs text-muted-foreground">
                                {member.username}
                              </span>
                            ) : null}
                          </div>
                        </TableCell>
                        <TableCell>{ROLE_LABEL[member.role]}</TableCell>
                        <TableCell>
                          {member.status === "active" ? (
                            "生效中"
                          ) : (
                            <StatusBadge tone="warning" label="已停用" />
                          )}
                        </TableCell>
                        <TableCell>
                          <div className="flex items-center justify-end gap-1.5">
                            {canManage && member.role !== "owner" ? (
                              <>
                                <Button
                                  variant="outline"
                                  size="sm"
                                  onClick={() => {
                                    setRoleTarget(member);
                                    setNextRole(member.role);
                                    changeRole.reset();
                                  }}
                                >
                                  更改权限
                                </Button>
                                <Button
                                  variant="outline"
                                  size="sm"
                                  onClick={() => setTarget(member)}
                                >
                                  移除成员
                                </Button>
                              </>
                            ) : null}
                          </div>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </CardContent>
          </Card>
        );
        }}
      />
      <ConfirmDestructive
        open={target !== null}
        onOpenChange={(open) => !open && setTarget(null)}
        title="移除成员"
        description={
          target
            ? `将「${target.displayName || target.username || target.accountId}」移出组织，并释放 1 个名额。`
            : ""
        }
        confirmLabel="移除成员"
        pending={removeMember.isPending}
        onConfirm={() => {
          if (!target) return;
          removeMember.mutate(target.accountId, { onSuccess: () => setTarget(null) });
        }}
      />
      <Dialog
        open={roleTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setRoleTarget(null);
            changeRole.reset();
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>
              更改「{roleTarget?.displayName || roleTarget?.username || ""}」的权限
            </DialogTitle>
          </DialogHeader>
          <Field>
            <FieldLabel htmlFor="org-member-new-role">新权限</FieldLabel>
            <Select
              value={nextRole}
              onValueChange={(value) => setNextRole(value as OrgRole)}
              items={[
                { label: ROLE_LABEL.member, value: "member" },
                { label: ROLE_LABEL.admin, value: "admin" },
              ]}
            >
              <SelectTrigger id="org-member-new-role" aria-label="新权限" className="w-full">
                <SelectValue placeholder="选择新权限" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="member">{ROLE_LABEL.member}</SelectItem>
                  <SelectItem value="admin">{ROLE_LABEL.admin}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
          {changeRole.isError ? <FieldError>{errorMessage(changeRole.error)}</FieldError> : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setRoleTarget(null)}>
              取消
            </Button>
            <Button
              disabled={changeRole.isPending}
              onClick={() => {
                if (!roleTarget) return;
                changeRole.mutate({ accountId: roleTarget.accountId, role: nextRole });
              }}
            >
              保存权限
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

export function OrgInvitationsPage() {
  const { id = "" } = useParams();
  const invitations = useQuery({
    queryKey: ["me", "orgs", id, "invitations"],
    queryFn: () => api.orgInvitations(id),
    retry: false,
  });
  const items = invitations.data?.items ?? [];

  return (
    <OrgDetailShell
      tab="invitations"
      render={({ canManage }) =>
        !canManage ? (
          <ManageGate
            title="只有所有者或管理员可以管理邀请"
            description="你可以查看成员。"
          />
        ) : (
          <Card>
            <CardHeader>
              <CardTitle className="text-base">邀请</CardTitle>
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              {invitations.isPending ? (
                <Skeleton className="h-32 w-full" />
              ) : invitations.isError ? (
                <ErrorState
                  title="邀请暂时无法加载"
                  message={errorMessage(invitations.error)}
                  onRetry={() => void invitations.refetch()}
                />
              ) : items.length === 0 ? (
                <EmptyState
                  icon={<Building2Icon />}
                  title="还没有邀请"
                  description="邀请成员加入组织。"
                />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>成员</TableHead>
                      <TableHead>权限</TableHead>
                      <TableHead>状态</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {items.map((invitation) => (
                      <TableRow key={invitation.id}>
                        <TableCell>{invitation.target || "邀请链接"}</TableCell>
                        <TableCell>{ROLE_LABEL[invitation.role]}</TableCell>
                        <TableCell>
                          {invitation.status === "active"
                            ? "待接受"
                            : invitation.status === "expired"
                              ? "已过期"
                              : invitation.status === "revoked"
                                ? "已吊销"
                                : "已使用"}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              )}
            </CardContent>
          </Card>
        )
      }
    />
  );
}

export function OrgAppsPage() {
  const { id = "" } = useParams();
  const apps = useQuery({
    queryKey: ["me", "orgs", id, "apps"],
    queryFn: () => api.orgApps(id),
    retry: false,
  });
  const items = apps.data?.items ?? [];

  return (
    <OrgDetailShell
      tab="apps"
      render={({ canManage }) => (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">应用</CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            {!canManage ? (
              <ManageGate
                title="只有所有者或管理员可以管理应用"
                description="你可以查看组织当前开通的应用。"
              />
            ) : null}
            {apps.isPending ? (
              <Skeleton className="h-32 w-full" />
            ) : apps.isError ? (
              <ErrorState
                title="组织应用暂时无法加载"
                message={errorMessage(apps.error)}
                onRetry={() => void apps.refetch()}
              />
            ) : items.length === 0 ? (
              <EmptyState
                icon={<Building2Icon />}
                title="还没有应用"
                description="组织开通的应用会出现在这里。"
              />
            ) : (
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>应用</TableHead>
                    <TableHead>状态</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((app) => (
                    <TableRow key={app.key}>
                      <TableCell>{app.name}</TableCell>
                      <TableCell>{app.state === "public_off" ? "停止服务" : "可用"}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )}
          </CardContent>
        </Card>
      )}
    />
  );
}

export function OrgSettingsPage() {
  const { id = "" } = useParams();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const org = useQuery({
    queryKey: ["me", "orgs"],
    queryFn: () => api.myOrgs(),
    retry: false,
  });
  const current = org.data?.items.find((entry) => entry.id === id);
  const members = useQuery({
    queryKey: ["me", "orgs", id, "members"],
    queryFn: () => api.orgMembers(id),
    enabled: current?.role === "owner",
    retry: false,
  });
  const [name, setName] = useState("");
  const [ownerTarget, setOwnerTarget] = useState<string>("");
  const [dissolveOpen, setDissolveOpen] = useState(false);
  const [leaveOpen, setLeaveOpen] = useState(false);

  const rename = useMutation({
    mutationFn: (value: string) => api.renameOrg(id, value),
    onSuccess: () => {
      toast.success("已保存组织名称");
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs"] });
    },
  });
  const transfer = useMutation({
    mutationFn: (accountId: string) => api.transferOrgOwner(id, accountId),
    onSuccess: () => {
      toast.success("已转移所有者");
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs"] });
    },
  });
  const leave = useMutation({
    mutationFn: () => api.leaveOrg(id),
    onSuccess: () => {
      toast.success("已退出组织");
      navigate("/orgs", { replace: true });
    },
  });
  const dissolve = useMutation({
    mutationFn: () => api.dissolveOrg(id),
    onSuccess: () => {
      toast.success("已解散组织");
      navigate("/orgs", { replace: true });
    },
  });

  const isOwner = current?.role === "owner";
  const candidateMembers = (members.data?.items ?? []).filter(
    (member) => member.role !== "owner" && member.accountId !== ownerTarget,
  );

  return (
    <>
      <OrgDetailShell
        tab="settings"
        render={({ canManage }) => (
        <div className="flex flex-col gap-4">
          {!canManage ? (
            <ManageGate
              title="只有所有者或管理员可以管理设置"
              description="你可以退出组织。"
            />
          ) : null}
          {canManage ? (
            <Card>
              <CardHeader>
                <CardTitle className="text-base">组织名称</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-3 sm:flex-row sm:items-end">
                <Field className="max-w-sm">
                  <FieldLabel htmlFor="org-rename">组织名称</FieldLabel>
                  <Input
                    id="org-rename"
                    value={name}
                    placeholder={current?.name ?? "组织名称"}
                    onChange={(event) => setName(event.target.value)}
                  />
                </Field>
                <Button
                  variant="outline"
                  disabled={name.trim().length === 0 || rename.isPending}
                  onClick={() => rename.mutate(name.trim())}
                >
                  保存名称
                </Button>
              </CardContent>
            </Card>
          ) : null}

          {isOwner ? (
            <Card>
              <CardHeader>
                <CardTitle className="text-base">所有者转让</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-3 sm:flex-row sm:items-end">
                <Field className="max-w-sm">
                  <FieldLabel htmlFor="org-owner">新的所有者</FieldLabel>
                  <select
                    id="org-owner"
                    className="h-9 w-full rounded-md border bg-background px-2 text-sm"
                    value={ownerTarget}
                    onChange={(event) => setOwnerTarget(event.target.value)}
                  >
                    <option value="">选择成员</option>
                    {candidateMembers.map((member) => (
                      <option key={member.accountId} value={member.accountId}>
                        {member.displayName || member.username || member.accountId}
                      </option>
                    ))}
                  </select>
                </Field>
                <Button
                  variant="outline"
                  disabled={!ownerTarget || transfer.isPending}
                  onClick={() => transfer.mutate(ownerTarget)}
                >
                  转移所有者
                </Button>
              </CardContent>
            </Card>
          ) : null}

          <Card>
            <CardHeader>
              <CardTitle className="text-base">退出与解散</CardTitle>
            </CardHeader>
            <CardContent className="flex flex-wrap gap-2">
              {isOwner ? (
                <Button variant="destructive" onClick={() => setDissolveOpen(true)}>
                  解散组织
                </Button>
              ) : (
                <Button variant="destructive" onClick={() => setLeaveOpen(true)}>
                  退出组织
                </Button>
              )}
            </CardContent>
          </Card>
          </div>
        )}
      />

      <AlertDialog open={dissolveOpen} onOpenChange={setDissolveOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>解散组织？</AlertDialogTitle>
            <AlertDialogDescription>
              解散后成员与邀请全部失效，组织提供的应用与权限停止生效，此操作不可撤销。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={dissolve.isPending}
              onClick={() => dissolve.mutate()}
            >
              解散组织
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={leaveOpen} onOpenChange={setLeaveOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>退出组织？</AlertDialogTitle>
            <AlertDialogDescription>
              退出后将不再属于该组织，并释放你的成员名额。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={leave.isPending}
              onClick={() => leave.mutate()}
            >
              退出组织
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
