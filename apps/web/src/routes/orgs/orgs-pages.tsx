// FDE2E Hive web —— accounts 用户端「我的组织」（扁平导航：首页/我的应用/账号信息/登录与安全/关联的应用/我的组织）
//
// 扁平路由：
//   /orgs             我的组织列表（创建组织走「申请创建组织」→ Hive 管理员审核；账号类型不变）
//   /orgs/:id         成员
//   /orgs/:id/invitations  邀请
//   /orgs/:id/apps    应用
//   /orgs/:id/settings 设置（改名、所有者转让、退出、解散）
// 数据来自 /api/me/orgs* 与 /api/me/org-creation-requests*；后端未就绪时呈现错误/空态，不造假数据。
// 角色边界：成员列表/邀请/组织应用列表仅 owner/admin 可访问；member 不发请求，直接呈现权限说明。
import { useState, type ReactNode } from "react";
import { Link, NavLink, useNavigate, useParams } from "react-router";
import {
  ArrowLeftIcon,
  Building2Icon,
  CircleSlashIcon,
  ClockIcon,
  LayersIcon,
  LockIcon,
  PlusIcon,
  TriangleAlertIcon,
  UserPlusIcon,
} from "lucide-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { AppEntryAction } from "@/routes/accounts/app-entry-action";
import { useIsMobile } from "@/hooks/use-mobile";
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
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemTitle,
} from "@/components/ui/item";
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
  type OrgAppGrant,
  type OrgCreationRequest,
  type OrgInvitation,
  type OrgMember,
  type OrgRole,
  type OrgSummary,
} from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { useEntry } from "@/lib/entry-context";

const ROLE_LABEL: Record<OrgRole, string> = {
  owner: "所有者",
  admin: "管理员",
  member: "成员",
};

const ORG_REQUEST_KEY = ["me", "org-creation-requests"] as const;

/** 390 触控热区 ≥44px（业务容器 className，不覆盖官方组件几何）。 */
const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";
const TOUCH_TAB = "max-md:h-11 pointer-coarse:h-11";

const INVITATION_STATUS_LABEL: Record<OrgInvitation["status"], string> = {
  active: "待接受",
  expired: "已过期",
  revoked: "已吊销",
  used: "已使用",
};

type OrgDetailContext = { current: OrgSummary; canManage: boolean };

type OrgDetailShellProps = {
  tab: "members" | "invitations" | "apps" | "settings";
  /** 页头额外动作（主操作）；与「返回我的组织」并列。 */
  headerActions?: ReactNode;
  render: (context: OrgDetailContext) => ReactNode;
};

function inviteRoleLabel(role: OrgRole): string {
  return ROLE_LABEL[role];
}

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
  const [acceptOpen, setAcceptOpen] = useState(false);
  const [acceptCode, setAcceptCode] = useState("");
  const [acceptError, setAcceptError] = useState<string | null>(null);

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

  const acceptInvitation = useMutation({
    mutationFn: (code: string) => api.acceptOrgInvitation(code),
    onSuccess: (result) => {
      toast.success("已加入组织");
      setAcceptOpen(false);
      setAcceptCode("");
      setAcceptError(null);
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs"] });
      void queryClient.invalidateQueries({ queryKey: ["auth", "me"] });
      void queryClient.invalidateQueries({ queryKey: ["me", "apps"] });
      if (result?.orgId) {
        void queryClient.invalidateQueries({ queryKey: ["me", "orgs", result.orgId] });
      }
    },
    onError: (error) => {
      setAcceptError(errorMessage(error));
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
  const canAccept = !isPending && !isError;

  const openRequestDialog = () => {
    setNameError(null);
    setNoteError(null);
    setServerError(null);
    setRequestOpen(true);
  };

  const openAcceptDialog = () => {
    setAcceptError(null);
    setAcceptCode("");
    setAcceptOpen(true);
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

  const submitAccept = () => {
    const code = acceptCode.trim();
    if (code.length === 0) {
      setAcceptError("请输入邀请码");
      return;
    }
    setAcceptError(null);
    acceptInvitation.mutate(code);
  };

  const applyButton = (
    <Button className={TOUCH_BUTTON} onClick={openRequestDialog}>
      <PlusIcon data-icon="inline-start" />
      申请创建组织
    </Button>
  );

  const acceptButton = (
    <Button variant="outline" className={TOUCH_BUTTON} onClick={openAcceptDialog}>
      <UserPlusIcon data-icon="inline-start" />
      接受邀请
    </Button>
  );

  /* 空态：页头不渲染主按钮（主按钮只在空态内出现 1 个，避免双主按钮）。 */
  const headerActions = isEmpty ? undefined : (
    <div className="flex flex-wrap items-center gap-2">
      {canAccept ? acceptButton : null}
      {canApply ? applyButton : null}
    </div>
  );

  return (
    <ListPageLayout
      header={<PageHeader title="我的组织" actions={headerActions} />}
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
            <Button className={TOUCH_BUTTON} onClick={openRequestDialog}>
              <PlusIcon data-icon="inline-start" />
              申请创建组织
            </Button>
          }
          secondaryAction={acceptButton}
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
            <Button variant="outline" className={TOUCH_BUTTON} onClick={() => setRequestOpen(false)}>
              取消
            </Button>
            <Button
              className={TOUCH_BUTTON}
              onClick={submitRequest}
              disabled={createRequest.isPending}
            >
              提交申请
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={acceptOpen}
        onOpenChange={(open) => {
          if (!open && acceptInvitation.isPending) return;
          setAcceptOpen(open);
          if (!open) {
            setAcceptCode("");
            setAcceptError(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>接受邀请</DialogTitle>
            <DialogDescription>输入组织所有者或管理员发给你的邀请码。</DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field data-invalid={acceptError ? true : undefined}>
              <FieldLabel htmlFor="org-invite-code">邀请码</FieldLabel>
              <Input
                id="org-invite-code"
                value={acceptCode}
                maxLength={256}
                autoComplete="off"
                spellCheck={false}
                placeholder="输入邀请码"
                aria-invalid={acceptError ? true : undefined}
                onChange={(event) => setAcceptCode(event.target.value)}
              />
              {acceptError ? <FieldError>{acceptError}</FieldError> : null}
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" className={TOUCH_BUTTON} onClick={() => setAcceptOpen(false)}>
              取消
            </Button>
            <Button
              className={TOUCH_BUTTON}
              onClick={submitAccept}
              disabled={acceptInvitation.isPending}
            >
              接受邀请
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
          className={TOUCH_BUTTON}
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
  const rejectReason = request.rejectReason?.trim() || "—";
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
            <p className="text-muted-foreground">未通过原因：{rejectReason}</p>
          ) : null}
        </CardContent>
      ) : null}
      {isPending && onWithdraw ? (
        <CardFooter className="justify-end">
          <Button
            variant="outline"
            size="sm"
            className={TOUCH_BUTTON}
            disabled={pendingWithdraw}
            onClick={onWithdraw}
          >
            撤销申请
          </Button>
        </CardFooter>
      ) : null}
      {!isPending && onReapply ? (
        <CardFooter className="justify-end">
          <Button variant="outline" size="sm" className={TOUCH_BUTTON} onClick={onReapply}>
            重新申请
          </Button>
        </CardFooter>
      ) : null}
    </Card>
  );
}

/** 组织详情壳：页头 + 四页签（成员 / 邀请 / 应用 / 设置）。 */
function OrgDetailShell({ tab, headerActions, render }: OrgDetailShellProps) {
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
          <div className="flex flex-wrap items-center gap-2">
            {current && headerActions ? headerActions : null}
            <Button
              variant="outline"
              size="sm"
              className={TOUCH_BUTTON}
              render={<Link to="/orgs" />}
              nativeButton={false}
            >
              <ArrowLeftIcon data-icon="inline-start" />
              返回我的组织
            </Button>
          </div>
        }
      />
      <Tabs value={tab}>
        <TabsList aria-label="组织页面" className="max-md:h-12 max-md:w-full">
          <TabsTrigger
            value="members"
            className={TOUCH_TAB}
            render={<NavLink to={`/orgs/${encodeURIComponent(id)}`} end />}
          >
            成员
          </TabsTrigger>
          <TabsTrigger
            value="invitations"
            className={TOUCH_TAB}
            render={<NavLink to={`/orgs/${encodeURIComponent(id)}/invitations`} />}
          >
            邀请
          </TabsTrigger>
          <TabsTrigger
            value="apps"
            className={TOUCH_TAB}
            render={<NavLink to={`/orgs/${encodeURIComponent(id)}/apps`} />}
          >
            应用
          </TabsTrigger>
          <TabsTrigger
            value="settings"
            className={TOUCH_TAB}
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
            <Button
              variant="outline"
              className={TOUCH_BUTTON}
              render={<Link to="/orgs" />}
              nativeButton={false}
            >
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

function noManageState({
  title,
  description,
  backTo,
  backLabel,
}: {
  title: string;
  description: string;
  backTo: string;
  backLabel: string;
}) {
  return (
    <EmptyState
      icon={<LockIcon />}
      title={title}
      description={description}
      action={
        <Button
          variant="outline"
          className={TOUCH_BUTTON}
          render={<Link to={backTo} />}
          nativeButton={false}
        >
          {backLabel}
        </Button>
      }
    />
  );
}

/** 新建组织邀请弹窗：表单（邮箱或用户名 / 权限 / 有效期 / 使用次数）→ 一次性明文。 */
function OrgInvitationCreateDialog({
  orgId,
  open,
  title,
  onOpenChange,
  onCreated,
}: {
  orgId: string;
  open: boolean;
  title: string;
  onOpenChange: (open: boolean) => void;
  onCreated: () => void;
}) {
  const [target, setTarget] = useState("");
  const [role, setRole] = useState<OrgRole>("member");
  const [days, setDays] = useState("7");
  const [maxUses, setMaxUses] = useState("1");
  const [error, setError] = useState<string | null>(null);
  const [createdCode, setCreatedCode] = useState<string | null>(null);

  const create = useMutation({
    mutationFn: (input: {
      target?: string;
      role: OrgRole;
      expiresAt?: string;
      maxUses?: number;
    }) => api.createOrgInvitation(orgId, input),
    onSuccess: (result) => {
      onCreated();
      const code = result?.code ?? null;
      setTarget("");
      setRole("member");
      setDays("7");
      setMaxUses("1");
      setError(null);
      if (code) {
        setCreatedCode(code);
        onOpenChange(false);
      } else {
        toast.success("邀请已创建");
        onOpenChange(false);
      }
      setTarget("");
      setRole("member");
      setDays("7");
      setMaxUses("1");
      setError(null);
    },
    onError: (err) => {
      setError(errorMessage(err));
    },
  });

  const submit = () => {
    const trimmedTarget = target.trim();
    const parsedUses = Number.parseInt(maxUses, 10);
    const parsedDays = Number.parseInt(days, 10);
    if (trimmedTarget.length > 254) {
      setError("邮箱或用户名过长");
      return;
    }
    if (!Number.isInteger(parsedUses) || parsedUses < 1 || parsedUses > 100) {
      setError("使用次数须为 1–100 的整数");
      return;
    }
    if (!Number.isInteger(parsedDays) || parsedDays < 1) {
      setError("请选择有效期");
      return;
    }
    setError(null);
    create.mutate({
      ...(trimmedTarget ? { target: trimmedTarget } : {}),
      role,
      expiresAt: new Date(Date.now() + parsedDays * 24 * 60 * 60 * 1000).toISOString(),
      maxUses: parsedUses,
    });
  };

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (!next && create.isPending) return;
          onOpenChange(next);
          if (!next) {
            setError(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
            <DialogDescription>创建后会显示一次性邀请码，请复制并发送给受邀人。</DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="org-invite-target">邮箱或用户名</FieldLabel>
              <Input
                id="org-invite-target"
                value={target}
                maxLength={254}
                autoComplete="off"
                placeholder="name@example.com 或 username"
                onChange={(event) => setTarget(event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="org-invite-role">权限</FieldLabel>
              <Select
                value={role}
                onValueChange={(value) => setRole(value as OrgRole)}
                items={[
                  { label: ROLE_LABEL.member, value: "member" },
                  { label: ROLE_LABEL.admin, value: "admin" },
                ]}
              >
                <SelectTrigger id="org-invite-role" aria-label="权限" className="w-full">
                  <SelectValue placeholder="选择权限" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="member">{ROLE_LABEL.member}</SelectItem>
                    <SelectItem value="admin">{ROLE_LABEL.admin}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor="org-invite-days">有效期</FieldLabel>
              <Select
                value={days}
                onValueChange={(value) => setDays(value ?? "7")}
                items={[
                  { label: "7 天", value: "7" },
                  { label: "30 天", value: "30" },
                ]}
              >
                <SelectTrigger id="org-invite-days" aria-label="有效期" className="w-full">
                  <SelectValue placeholder="选择有效期" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="7">7 天</SelectItem>
                    <SelectItem value="30">30 天</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field data-invalid={error ? true : undefined}>
              <FieldLabel htmlFor="org-invite-max-uses">使用次数</FieldLabel>
              <Input
                id="org-invite-max-uses"
                type="number"
                min={1}
                max={100}
                value={maxUses}
                aria-invalid={error ? true : undefined}
                onChange={(event) => setMaxUses(event.target.value)}
              />
              {error ? <FieldError>{error}</FieldError> : null}
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" className={TOUCH_BUTTON} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button className={TOUCH_BUTTON} disabled={create.isPending} onClick={submit}>
              创建邀请
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <OneTimeSecretDialog
        open={createdCode !== null}
        onOpenChange={(next) => {
          if (!next) setCreatedCode(null);
        }}
        title="邀请已创建"
        description="将邀请码发送给受邀人；对方在「我的组织」中输入即可加入。"
        fields={createdCode ? [{ label: "邀请码", value: createdCode }] : []}
        confirmLabel="完成"
      />
    </>
  );
}

const MEMBER_STATUS_LABEL = { active: "生效中", suspended: "已停用" } as const;

export function OrgMembersPage() {
  const { id = "" } = useParams();
  const isMobile = useIsMobile();
  const queryClient = useQueryClient();
  const org = useQuery({
    queryKey: ["me", "orgs"],
    queryFn: () => api.myOrgs(),
    retry: false,
  });
  const current = org.data?.items.find((entry) => entry.id === id);
  const canManage = current?.role === "owner" || current?.role === "admin";
  const members = useQuery({
    queryKey: ["me", "orgs", id, "members"],
    queryFn: () => api.orgMembers(id),
    enabled: canManage,
    retry: false,
  });
  const items = members.data?.items ?? [];
  const [inviteOpen, setInviteOpen] = useState(false);
  const [target, setTarget] = useState<OrgMember | null>(null);
  const [roleTarget, setRoleTarget] = useState<OrgMember | null>(null);
  const [nextRole, setNextRole] = useState<OrgRole>("member");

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
    onError: (error) => {
      toast.error(errorMessage(error));
    },
  });

  const showHeaderInvite = canManage && items.length > 0;
  const inviteButton = (
    <Button className={TOUCH_BUTTON} onClick={() => setInviteOpen(true)}>
      <UserPlusIcon data-icon="inline-start" />
      邀请成员
    </Button>
  );
  const rowActions = (member: OrgMember) => {
    if (!canManage || member.role === "owner") return null;
    return (
      <div className="flex flex-wrap items-center justify-end gap-1.5">
        <Button
          variant="outline"
          size="sm"
          className={TOUCH_BUTTON}
          onClick={() => {
            setRoleTarget(member);
            setNextRole(member.role === "admin" ? "admin" : "member");
            changeRole.reset();
          }}
        >
          更改权限
        </Button>
        <Button
          variant="outline"
          size="sm"
          className={TOUCH_BUTTON}
          onClick={() => setTarget(member)}
        >
          移除成员
        </Button>
      </div>
    );
  };

  return (
    <>
      <OrgDetailShell
        tab="members"
        headerActions={showHeaderInvite ? inviteButton : undefined}
        render={({ current, canManage }) => {
          if (!canManage) {
            return noManageState({
              title: "只有所有者或管理员可以查看成员",
              description: "成员列表由组织所有者或管理员管理；如需调整权限，请联系组织所有者或管理员。",
              backTo: "/orgs",
              backLabel: "返回我的组织",
            });
          }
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
                {full ? (
                  <Alert>
                    <TriangleAlertIcon />
                    <AlertTitle>
                      成员已满（{activeCount} / {current.seatLimit}）
                    </AlertTitle>
                    <AlertDescription>新成员无法加入，请联系组织管理员调整。</AlertDescription>
                  </Alert>
                ) : null}
                {members.isPending ? (
                  isMobile ? (
                    <MobileCardSkeleton rows={3} />
                  ) : (
                    <Skeleton className="h-32 w-full" />
                  )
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
                    action={
                      <Button className={TOUCH_BUTTON} onClick={() => setInviteOpen(true)}>
                        <UserPlusIcon data-icon="inline-start" />
                        邀请成员
                      </Button>
                    }
                    secondaryAction={
                      <Button
                        variant="outline"
                        className={TOUCH_BUTTON}
                        render={<Link to={`/orgs/${encodeURIComponent(id)}/invitations`} />}
                        nativeButton={false}
                      >
                        查看邀请
                      </Button>
                    }
                  />
                ) : isMobile ? (
                  <MobileCardList>
                    {items.map((member) => (
                      <Item key={member.accountId} role="listitem" variant="outline">
                        <ItemContent className="min-w-0">
                          <ItemTitle>
                            {member.displayName || member.username || member.accountId}
                          </ItemTitle>
                          <ItemDescription>
                            {member.username ? `${member.username} · ` : ""}
                            {ROLE_LABEL[member.role]} ·{" "}
                            {member.status === "active" ? "生效中" : "已停用"}
                          </ItemDescription>
                        </ItemContent>
                        <ItemActions className="flex-wrap">
                          {rowActions(member)}
                        </ItemActions>
                      </Item>
                    ))}
                  </MobileCardList>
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
                              MEMBER_STATUS_LABEL.active
                            ) : (
                              <StatusBadge tone="warning" label="已停用" />
                            )}
                          </TableCell>
                          <TableCell>
                            <div className="flex items-center justify-end gap-1.5">
                              {rowActions(member)}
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

      <OrgInvitationCreateDialog
        orgId={id}
        open={inviteOpen}
        title="邀请成员"
        onOpenChange={setInviteOpen}
        onCreated={() => {
          void queryClient.invalidateQueries({ queryKey: ["me", "orgs", id, "invitations"] });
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
            <Button
              variant="outline"
              className={TOUCH_BUTTON}
              onClick={() => setRoleTarget(null)}
            >
              取消
            </Button>
            <Button
              className={TOUCH_BUTTON}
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
  const isMobile = useIsMobile();
  const queryClient = useQueryClient();
  const org = useQuery({
    queryKey: ["me", "orgs"],
    queryFn: () => api.myOrgs(),
    retry: false,
  });
  const current = org.data?.items.find((entry) => entry.id === id);
  const canManage = current?.role === "owner" || current?.role === "admin";
  const invitations = useQuery({
    queryKey: ["me", "orgs", id, "invitations"],
    queryFn: () => api.orgInvitations(id),
    enabled: canManage,
    retry: false,
  });
  const items = invitations.data?.items ?? [];
  const [createOpen, setCreateOpen] = useState(false);
  const [revokeTarget, setRevokeTarget] = useState<OrgInvitation | null>(null);

  const revoke = useMutation({
    mutationFn: (invitationId: string) => api.revokeOrgInvitation(id, invitationId),
    onSuccess: () => {
      toast.success("已吊销邀请");
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs", id, "invitations"] });
      setRevokeTarget(null);
    },
    onError: (error) => {
      toast.error(errorMessage(error));
    },
  });

  const createButton = (
    <Button className={TOUCH_BUTTON} onClick={() => setCreateOpen(true)}>
      <UserPlusIcon data-icon="inline-start" />
      新建邀请
    </Button>
  );
  const showHeaderCreate = canManage && items.length > 0;

  const revokeButton = (invitation: OrgInvitation) =>
    invitation.status === "active" ? (
      <Button
        variant="outline"
        size="sm"
        className={TOUCH_BUTTON}
        onClick={() => setRevokeTarget(invitation)}
      >
        吊销邀请
      </Button>
    ) : null;

  return (
    <>
      <OrgDetailShell
        tab="invitations"
        headerActions={showHeaderCreate ? createButton : undefined}
        render={({ canManage }) =>
          !canManage ? (
            noManageState({
              title: "只有所有者或管理员可以管理邀请",
              description: "邀请由组织所有者或管理员创建和吊销；如需加入，请向所有者或管理员索取邀请码。",
              backTo: `/orgs/${encodeURIComponent(id)}`,
              backLabel: "返回成员",
            })
          ) : (
            <Card>
              <CardHeader>
                <CardTitle className="text-base">邀请</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                {invitations.isPending ? (
                  isMobile ? (
                    <MobileCardSkeleton rows={2} />
                  ) : (
                    <Skeleton className="h-32 w-full" />
                  )
                ) : invitations.isError ? (
                  <ErrorState
                    title="邀请暂时无法加载"
                    message={errorMessage(invitations.error)}
                    onRetry={() => void invitations.refetch()}
                  />
                ) : items.length === 0 ? (
                  <EmptyState
                    icon={<Building2Icon />}
                    title="还没有组织邀请"
                    description="邀请成员加入后会出现在这里。"
                    action={
                      <Button className={TOUCH_BUTTON} onClick={() => setCreateOpen(true)}>
                        <UserPlusIcon data-icon="inline-start" />
                        新建邀请
                      </Button>
                    }
                  />
                ) : isMobile ? (
                  <MobileCardList>
                    {items.map((invitation) => (
                      <Item key={invitation.id} role="listitem" variant="outline">
                        <ItemContent className="min-w-0">
                          <ItemTitle>{invitation.target || "邀请链接"}</ItemTitle>
                          <ItemDescription>
                            {inviteRoleLabel(invitation.role)} ·{" "}
                            {INVITATION_STATUS_LABEL[invitation.status] ?? "已使用"}
                            {invitation.expiresAt
                              ? ` · 有效期至 ${formatDateTime(invitation.expiresAt)}`
                              : ""}
                          </ItemDescription>
                        </ItemContent>
                        <ItemActions className="flex-wrap">
                          {revokeButton(invitation)}
                        </ItemActions>
                      </Item>
                    ))}
                  </MobileCardList>
                ) : (
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>对方</TableHead>
                        <TableHead>权限</TableHead>
                        <TableHead>状态</TableHead>
                        <TableHead>有效期</TableHead>
                        <TableHead className="text-right">
                          <span className="sr-only">操作</span>
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {items.map((invitation) => (
                        <TableRow key={invitation.id}>
                          <TableCell>{invitation.target || "邀请链接"}</TableCell>
                          <TableCell>{inviteRoleLabel(invitation.role)}</TableCell>
                          <TableCell>
                            {INVITATION_STATUS_LABEL[invitation.status] ?? "已使用"}
                          </TableCell>
                          <TableCell>
                            {invitation.expiresAt ? formatDateTime(invitation.expiresAt) : "—"}
                          </TableCell>
                          <TableCell>
                            <div className="flex items-center justify-end gap-1.5">
                              {revokeButton(invitation)}
                            </div>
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

      <OrgInvitationCreateDialog
        orgId={id}
        open={createOpen}
        title="新建邀请"
        onOpenChange={setCreateOpen}
        onCreated={() => {
          void queryClient.invalidateQueries({ queryKey: ["me", "orgs", id, "invitations"] });
        }}
      />

      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(open) => !open && setRevokeTarget(null)}
        title="吊销邀请"
        description={
          revokeTarget
            ? `吊销「${revokeTarget.target || "邀请链接"}」后，该邀请码将无法再被使用。`
            : ""
        }
        confirmLabel="吊销邀请"
        pending={revoke.isPending}
        onConfirm={() => {
          if (!revokeTarget) return;
          revoke.mutate(revokeTarget.id);
        }}
      />
    </>
  );
}

export function OrgAppsPage() {
  const { id = "" } = useParams();
  const isMobile = useIsMobile();
  const entry = useEntry();
  const queryClient = useQueryClient();
  const org = useQuery({
    queryKey: ["me", "orgs"],
    queryFn: () => api.myOrgs(),
    retry: false,
  });
  const current = org.data?.items.find((entry) => entry.id === id);
  const canManage = current?.role === "owner" || current?.role === "admin";
  const apps = useQuery({
    queryKey: ["me", "orgs", id, "apps"],
    queryFn: () => api.orgApps(id),
    enabled: canManage,
    retry: false,
  });
  const items = apps.data?.items ?? [];
  const [grantOpen, setGrantOpen] = useState(false);
  const [grantKey, setGrantKey] = useState("");
  const [grantError, setGrantError] = useState<string | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<OrgAppGrant | null>(null);

  const availableApps = useQuery({
    queryKey: ["me", "apps"],
    queryFn: () => api.myApps(),
    enabled: canManage && grantOpen,
    retry: false,
  });
  const existingKeys = new Set(items.map((item) => item.key));
  const candidates = (availableApps.data?.items ?? []).filter(
    (app) =>
      (app.state === "public_on" || app.state === "beta") && !existingKeys.has(app.key),
  );

  const grant = useMutation({
    mutationFn: (key: string) => api.grantOrgApp(id, key),
    onSuccess: () => {
      toast.success("已开通应用");
      setGrantOpen(false);
      setGrantKey("");
      setGrantError(null);
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs", id, "apps"] });
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs"] });
    },
    onError: (error) => {
      setGrantError(errorMessage(error));
    },
  });
  const revoke = useMutation({
    mutationFn: (key: string) => api.revokeOrgApp(id, key),
    onSuccess: () => {
      toast.success("已移除应用");
      setRevokeTarget(null);
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs", id, "apps"] });
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs"] });
    },
    onError: (error) => {
      toast.error(errorMessage(error));
    },
  });

  const openGrantDialog = () => {
    setGrantKey("");
    setGrantError(null);
    setGrantOpen(true);
  };
  const grantButton = (
    <Button className={TOUCH_BUTTON} onClick={openGrantDialog}>
      <PlusIcon data-icon="inline-start" />
      开通应用
    </Button>
  );
  const showHeaderGrant = canManage && items.length > 0;

  const rowActions = (app: OrgAppGrant) => (
    <div className="flex flex-wrap items-center justify-end gap-1.5">
      <AppEntryAction
        app={{ key: app.key, state: app.state }}
        entry={entry}
        isInternalAdmin={false}
        touchClassName={TOUCH_BUTTON}
      />
      <Button
        variant="outline"
        size="sm"
        className={TOUCH_BUTTON}
        onClick={() => setRevokeTarget(app)}
      >
        移除应用
      </Button>
    </div>
  );

  return (
    <>
      <OrgDetailShell
        tab="apps"
        headerActions={showHeaderGrant ? grantButton : undefined}
        render={({ canManage }) =>
          !canManage ? (
            noManageState({
              title: "只有所有者或管理员可以管理应用",
              description: "组织应用由所有者或管理员开通和移除。",
              backTo: `/orgs/${encodeURIComponent(id)}`,
              backLabel: "返回成员",
            })
          ) : (
            <Card>
              <CardHeader>
                <CardTitle className="text-base">应用</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                {apps.isPending ? (
                  isMobile ? (
                    <MobileCardSkeleton rows={2} />
                  ) : (
                    <Skeleton className="h-32 w-full" />
                  )
                ) : apps.isError ? (
                  <ErrorState
                    title="组织应用暂时无法加载"
                    message={errorMessage(apps.error)}
                    onRetry={() => void apps.refetch()}
                  />
                ) : items.length === 0 ? (
                  <EmptyState
                    icon={<LayersIcon />}
                    title="还没有组织应用"
                    description="为组织开通应用后，成员即可使用。"
                    action={
                      <Button className={TOUCH_BUTTON} onClick={openGrantDialog}>
                        <PlusIcon data-icon="inline-start" />
                        开通应用
                      </Button>
                    }
                  />
                ) : isMobile ? (
                  <MobileCardList>
                    {items.map((app) => (
                      <Item key={app.key} role="listitem" variant="outline">
                        <ItemContent className="min-w-0">
                          <ItemTitle>{app.name}</ItemTitle>
                          <ItemDescription>
                            {app.state === "public_off" ? "停止服务" : "可用"}
                            {app.grantedAt ? ` · 开通于 ${formatDateTime(app.grantedAt)}` : ""}
                          </ItemDescription>
                        </ItemContent>
                        <ItemActions className="flex-wrap">
                          {rowActions(app)}
                        </ItemActions>
                      </Item>
                    ))}
                  </MobileCardList>
                ) : (
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>应用</TableHead>
                        <TableHead>状态</TableHead>
                        <TableHead>开通时间</TableHead>
                        <TableHead className="text-right">
                          <span className="sr-only">操作</span>
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {items.map((app) => (
                        <TableRow key={app.key}>
                          <TableCell>{app.name}</TableCell>
                          <TableCell>
                            {app.state === "public_off" ? "停止服务" : "可用"}
                          </TableCell>
                          <TableCell>
                            {app.grantedAt ? formatDateTime(app.grantedAt) : "—"}
                          </TableCell>
                          <TableCell>
                            <div className="flex items-center justify-end gap-1.5">
                              {rowActions(app)}
                            </div>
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

      <Dialog
        open={grantOpen}
        onOpenChange={(open) => {
          if (!open && grant.isPending) return;
          setGrantOpen(open);
          if (!open) {
            setGrantKey("");
            setGrantError(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>开通应用</DialogTitle>
            <DialogDescription>选择要为组织开通的应用；开通后组织成员即可使用。</DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field data-invalid={grantError ? true : undefined}>
              <FieldLabel htmlFor="org-grant-app">应用</FieldLabel>
              {availableApps.isPending ? (
                <Skeleton className="h-9 w-full" />
              ) : availableApps.isError ? (
                <FieldError>{errorMessage(availableApps.error)}</FieldError>
              ) : candidates.length === 0 ? (
                <p className="text-sm text-muted-foreground">暂无可开通的应用</p>
              ) : (
                <Select
                  value={grantKey}
                  onValueChange={(value) => setGrantKey(value ?? "")}
                  items={candidates.map((app) => ({ label: app.name, value: app.key }))}
                >
                  <SelectTrigger id="org-grant-app" aria-label="应用" className="w-full">
                    <SelectValue placeholder="选择应用" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {candidates.map((app) => (
                        <SelectItem key={app.key} value={app.key}>
                          {app.name}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              )}
              {grantError ? <FieldError>{grantError}</FieldError> : null}
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" className={TOUCH_BUTTON} onClick={() => setGrantOpen(false)}>
              取消
            </Button>
            <Button
              className={TOUCH_BUTTON}
              disabled={grant.isPending || candidates.length === 0}
              onClick={() => {
                if (!grantKey) {
                  setGrantError("请选择应用");
                  return;
                }
                setGrantError(null);
                grant.mutate(grantKey);
              }}
            >
              开通应用
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(open) => !open && setRevokeTarget(null)}
        title="移除应用"
        description={
          revokeTarget
            ? `将「${revokeTarget.name}」从组织移除后，组织成员将无法继续使用该应用。`
            : ""
        }
        confirmLabel="移除应用"
        pending={revoke.isPending}
        onConfirm={() => {
          if (!revokeTarget) return;
          revoke.mutate(revokeTarget.key);
        }}
      />
    </>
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
    onError: (error) => {
      toast.error(errorMessage(error));
    },
  });
  const transfer = useMutation({
    mutationFn: (accountId: string) => api.transferOrgOwner(id, accountId),
    onSuccess: () => {
      toast.success("已转移所有者");
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs"] });
    },
    onError: (error) => {
      toast.error(errorMessage(error));
    },
  });
  const leave = useMutation({
    mutationFn: () => api.leaveOrg(id),
    onSuccess: () => {
      toast.success("已退出组织");
      navigate("/orgs", { replace: true });
    },
    onError: (error) => {
      toast.error(errorMessage(error));
    },
  });
  const dissolve = useMutation({
    mutationFn: (confirmName: string) => api.dissolveOrg(id, confirmName),
    onSuccess: () => {
      toast.success("已解散组织");
      setDissolveOpen(false);
      navigate("/orgs", { replace: true });
    },
    onError: (error) => {
      toast.error(errorMessage(error));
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
              <Alert>
                <LockIcon />
                <AlertTitle>只有所有者或管理员可以管理组织设置</AlertTitle>
                <AlertDescription>你可以退出组织。</AlertDescription>
              </Alert>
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
                    className={TOUCH_BUTTON}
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
                      className="h-9 w-full rounded-md border bg-background px-2 text-sm max-md:min-h-11 pointer-coarse:min-h-11"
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
                    className={TOUCH_BUTTON}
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
                  <Button
                    variant="destructive"
                    className={TOUCH_BUTTON}
                    onClick={() => setDissolveOpen(true)}
                  >
                    解散组织
                  </Button>
                ) : (
                  <Button
                    variant="destructive"
                    className={TOUCH_BUTTON}
                    onClick={() => setLeaveOpen(true)}
                  >
                    退出组织
                  </Button>
                )}
              </CardContent>
            </Card>
          </div>
        )}
      />

      <ConfirmDestructive
        open={dissolveOpen}
        onOpenChange={setDissolveOpen}
        title="解散组织？"
        description="解散后成员与邀请全部失效，组织提供的应用与权限停止生效，此操作不可撤销。"
        confirmLabel="解散组织"
        confirmWord={current?.name ?? ""}
        confirmWordHint="组织名称区分大小写；解散后不可恢复。"
        pending={dissolve.isPending}
        onConfirm={() => {
          if (!current) return;
          dissolve.mutate(current.name);
        }}
      />

      <AlertDialog open={leaveOpen} onOpenChange={setLeaveOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>退出组织？</AlertDialogTitle>
            <AlertDialogDescription>
              退出后将不再属于该组织，并释放你的成员名额。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel className={TOUCH_BUTTON}>取消</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              className={TOUCH_BUTTON}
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
