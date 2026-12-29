// FDE2E Hive web —— 管理端 · 组织详情（/orgs/:id；hive-account-domains org-management）
//
// 组织治理一页承载：组织信息（席位上限/停用/恢复）、成员（加成员/改角色/移除）、
// 组织能力授权（添加/回收/套用模板）、组织邀请（创建/吊销）、组织应用授权（开通/回收）。
// 契约：GET /api/admin/orgs/:id、PATCH、.../members*、.../grants*、.../invitations*、
//       POST/DELETE /api/admin/apps/:key/authorizations（orgId）。
// 五态：加载骨架 / 空态（成员/邀请/授权各自）/ 可重试错误 / 权限不足（路由 AdminOnly）/ 成功 Toast。
import { useMemo, useState } from "react";
import { Link, useParams } from "react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeftIcon,
  BanIcon,
  Building2Icon,
  KeyRoundIcon,
  MailPlusIcon,
  PlusIcon,
  RotateCcwIcon,
  Trash2Icon,
  UserPlusIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { PageHeader } from "@/components/blocks/page-header";
import { RowActions } from "@/components/blocks/row-actions";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TemplateApplyDialog } from "@/components/blocks/template-apply-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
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
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemTitle,
} from "@/components/ui/item";
import { MobileCardList } from "@/components/blocks/mobile-card-list";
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
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useIsMobile } from "@/hooks/use-mobile";
import {
  api,
  type OrgInvitation,
  type OrgMember,
  type OrgRole,
} from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { capabilityBySlug } from "@/lib/capability-catalog";

const ROLE_LABEL: Record<OrgRole, string> = {
  owner: "所有者",
  admin: "管理员",
  member: "成员",
};

const INVITATION_STATUS_LABEL: Record<string, string> = {
  active: "待接受",
  expired: "已过期",
  revoked: "已吊销",
  used: "已使用",
};

const APP_STATE_LABEL: Record<string, string> = {
  internal_only: "内部可用",
  beta: "尝鲜名单",
  public_on: "公开",
  public_off: "停止服务",
};

const GRANT_SOURCE_LABEL: Record<string, string> = {
  manual: "手动授予",
  template: "模板",
  app: "应用",
  invite: "邀请",
  plan: "套餐",
};

type OrgTab = "members" | "grants" | "invites";

function capabilityName(slug: string, fallback?: string): string {
  return capabilityBySlug(slug)?.name ?? fallback ?? slug;
}

export function AdminOrgDetailPage() {
  const { id = "" } = useParams();
  const isMobile = useIsMobile();
  const queryClient = useQueryClient();
  const [tab, setTab] = useState<OrgTab>("members");
  const [seatLimit, setSeatLimit] = useState("");
  const [seatError, setSeatError] = useState<string | null>(null);
  const [suspendOpen, setSuspendOpen] = useState(false);
  const [resumeOpen, setResumeOpen] = useState(false);

  const [roleTarget, setRoleTarget] = useState<OrgMember | null>(null);
  const [roleValue, setRoleValue] = useState<"admin" | "member">("member");
  const [roleError, setRoleError] = useState<string | null>(null);
  const [removeTarget, setRemoveTarget] = useState<OrgMember | null>(null);
  const [addMemberOpen, setAddMemberOpen] = useState(false);
  const [memberUsername, setMemberUsername] = useState("");
  const [memberRole, setMemberRole] = useState<"admin" | "member">("member");
  const [memberError, setMemberError] = useState<string | null>(null);
  const [newMemberSecret, setNewMemberSecret] = useState<{ username: string; password: string } | null>(null);

  const [grantSlug, setGrantSlug] = useState("");
  const [grantError, setGrantError] = useState<string | null>(null);
  const [removeGrantSlug, setRemoveGrantSlug] = useState<string | null>(null);
  const [templateOpen, setTemplateOpen] = useState(false);

  const [appKey, setAppKey] = useState("");
  const [appError, setAppError] = useState<string | null>(null);
  const [revokeAppTarget, setRevokeAppTarget] = useState<{ appKey: string; appName: string } | null>(null);

  const [inviteOpen, setInviteOpen] = useState(false);
  const [inviteTarget, setInviteTarget] = useState("");
  const [inviteRole, setInviteRole] = useState<"admin" | "member">("member");
  const [inviteMaxUses, setInviteMaxUses] = useState("1");
  const [inviteError, setInviteError] = useState<string | null>(null);
  const [inviteSecret, setInviteSecret] = useState<{ code: string; invitation: OrgInvitation } | null>(null);
  const [revokeInviteTarget, setRevokeInviteTarget] = useState<OrgInvitation | null>(null);

  const query = useQuery({
    queryKey: ["admin", "orgs", id],
    queryFn: () => api.adminOrgGet(id),
    enabled: id !== "",
    retry: false,
  });
  const templatesQuery = useQuery({
    queryKey: ["admin", "permission-templates"],
    queryFn: () => api.adminPermissionTemplates(),
    retry: false,
  });

  const invalidateOrg = () => {
    void queryClient.invalidateQueries({ queryKey: ["admin", "orgs"] });
  };

  const updateOrg = useMutation({
    mutationFn: (input: {
      name?: string;
      seatLimit?: number;
      status?: "active" | "suspended";
      reason?: string;
    }) => api.adminOrgUpdate(id, input),
    onSuccess: (_data, input) => {
      toast.success(
        input.status === "suspended"
          ? "组织已停用"
          : input.status === "active"
            ? "组织已恢复"
            : "席位上限已更新",
      );
      setSeatError(null);
      setSuspendOpen(false);
      setResumeOpen(false);
      invalidateOrg();
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs", id] });
    },
    onError: (error) => setSeatError(errorMessage(error)),
  });

  const addMember = useMutation({
    mutationFn: (input: { username: string; role: "admin" | "member" }) =>
      api.adminOrgMemberAdd(id, input),
    onSuccess: (result, input) => {
      toast.success("成员已添加");
      setAddMemberOpen(false);
      setMemberUsername("");
      setMemberError(null);
      if (result.initialPassword) {
        setNewMemberSecret({ username: input.username, password: result.initialPassword });
      }
      invalidateOrg();
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs", id] });
    },
    onError: (error) => setMemberError(errorMessage(error)),
  });

  const changeMemberRole = useMutation({
    mutationFn: (input: { accountId: string; role: OrgRole }) =>
      api.adminOrgMemberRole(id, input.accountId, input.role),
    onSuccess: () => {
      toast.success("成员角色已更新");
      setRoleTarget(null);
      setRoleError(null);
      invalidateOrg();
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs", id] });
    },
    onError: (error) => setRoleError(errorMessage(error)),
  });

  const removeMember = useMutation({
    mutationFn: (accountId: string) => api.adminOrgMemberRemove(id, accountId),
    onSuccess: () => {
      toast.success("成员已移除");
      setRemoveTarget(null);
      invalidateOrg();
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs", id] });
    },
    onError: (error) => toast.error(errorMessage(error)),
  });

  const addGrant = useMutation({
    mutationFn: (slug: string) => api.adminOrgGrantAdd(id, { slug }),
    onSuccess: () => {
      toast.success("组织能力已授予");
      setGrantSlug("");
      setGrantError(null);
      invalidateOrg();
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs", id] });
    },
    onError: (error) => setGrantError(errorMessage(error)),
  });

  const removeGrant = useMutation({
    mutationFn: (slug: string) => api.adminOrgGrantRemove(id, slug),
    onSuccess: () => {
      toast.success("组织能力已回收");
      setRemoveGrantSlug(null);
      invalidateOrg();
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs", id] });
    },
    onError: (error) => toast.error(errorMessage(error)),
  });

  const grantApp = useMutation({
    mutationFn: (key: string) => api.adminOrgAppAuthorizationGrant(key, { orgId: id }),
    onSuccess: () => {
      toast.success("应用已开通");
      setAppKey("");
      setAppError(null);
      invalidateOrg();
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs", id] });
    },
    onError: (error) => setAppError(errorMessage(error)),
  });

  const revokeApp = useMutation({
    mutationFn: (input: { appKey: string }) =>
      api.adminOrgAppAuthorizationRevoke(input.appKey, { orgId: id }),
    onSuccess: () => {
      toast.success("应用已回收");
      setRevokeAppTarget(null);
      invalidateOrg();
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs", id] });
    },
    onError: (error) => toast.error(errorMessage(error)),
  });

  const createInvitation = useMutation({
    mutationFn: () =>
      api.adminOrgInvitationCreate(id, {
        target: inviteTarget.trim() || undefined,
        role: inviteRole,
        maxUses: Math.max(1, Number.parseInt(inviteMaxUses, 10) || 1),
      }),
    onSuccess: (result) => {
      toast.success("邀请已创建");
      setInviteOpen(false);
      setInviteTarget("");
      setInviteError(null);
      if (result.code) {
        setInviteSecret({ code: result.code, invitation: result.invitation });
      }
      invalidateOrg();
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs", id] });
    },
    onError: (error) => setInviteError(errorMessage(error)),
  });

  const revokeInvitation = useMutation({
    mutationFn: (invitationId: string) => api.adminOrgInvitationRevoke(id, invitationId),
    onSuccess: () => {
      toast.success("邀请已吊销");
      setRevokeInviteTarget(null);
      invalidateOrg();
      void queryClient.invalidateQueries({ queryKey: ["admin", "orgs", id] });
    },
    onError: (error) => toast.error(errorMessage(error)),
  });

  /* 可控的能力候选：外部/通用且尚不在组织授权中的能力（静态目录）。 */
  const grantCandidates = useMemo(() => {
    const existing = new Set((query.data?.grants ?? []).map((grant) => grant.slug));
    return ["chat.basic", "tunnels:read", "webrtc:read"]
      .filter((value, index, list) => list.indexOf(value) === index)
      .filter((slug) => capabilityBySlug(slug) && !existing.has(slug));
  }, [query.data?.grants]);

  /* 应用候选：来自当前组织应用授权之外 + 已授权列表中的可回收项。 */
  const appsQuery = useQuery({
    queryKey: ["admin", "apps"],
    queryFn: () => api.adminApps(),
    retry: false,
    enabled: tab === "grants",
  });

  if (query.isPending) {
    return (
      <div className="flex flex-col gap-4">
        <PageHeader
          title="组织详情"
          actions={
            <Button variant="outline" render={<Link to="/orgs" className="max-md:h-11 pointer-coarse:h-11" />} nativeButton={false}>
              <ArrowLeftIcon data-icon="inline-start" />
              返回组织列表
            </Button>
          }
        />
        <Skeleton className="h-32 w-full rounded-xl" />
        <Skeleton className="h-64 w-full rounded-xl" />
      </div>
    );
  }

  if (query.isError) {
    return (
      <div className="flex flex-col gap-4">
        <PageHeader
          title="组织详情"
          actions={
            <Button variant="outline" render={<Link to="/orgs" className="max-md:h-11 pointer-coarse:h-11" />} nativeButton={false}>
              <ArrowLeftIcon data-icon="inline-start" />
              返回组织列表
            </Button>
          }
        />
        <ErrorState
          title="组织详情暂时无法加载"
          message={errorMessage(query.error)}
          onRetry={() => void query.refetch()}
        />
      </div>
    );
  }

  const detail = query.data;
  if (!detail) return null;
  const org = detail.org;
  const suspended = org.status === "suspended";
  const dissolved = org.status === "dissolved";
  const memberActions = (member: OrgMember) => {
    if (member.role === "owner") return null;
    return (
      <RowActions label={`操作成员 ${member.username ?? member.displayName}`} size="icon-lg">
        <DropdownMenuItem
          disabled={suspended}
          onClick={() => {
            setRoleTarget(member);
            setRoleValue(member.role === "admin" ? "admin" : "member");
            setRoleError(null);
          }}
        >
          <KeyRoundIcon />
          更改角色
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem
          variant="destructive"
          disabled={suspended}
          onClick={() => setRemoveTarget(member)}
        >
          <Trash2Icon />
          移除成员
        </DropdownMenuItem>
      </RowActions>
    );
  };

  return (
    <>
      <div className="flex flex-col gap-4">
        <PageHeader
          title={org.name}
          actions={
            <>
              <Button
                variant="outline"
                size="sm"
                className="max-md:h-11 pointer-coarse:h-11"
                render={<Link to="/orgs" />}
                nativeButton={false}
              >
                <ArrowLeftIcon data-icon="inline-start" />
                返回组织列表
              </Button>
              {suspended ? (
                <Button
                  variant="outline"
                  size="sm"
                  className="max-md:h-11 pointer-coarse:h-11"
                  disabled={updateOrg.isPending || dissolved}
                  onClick={() => setResumeOpen(true)}
                >
                  <RotateCcwIcon data-icon="inline-start" />
                  恢复组织
                </Button>
              ) : (
                <Button
                  variant="outline"
                  size="sm"
                  className="max-md:h-11 pointer-coarse:h-11"
                  disabled={updateOrg.isPending || dissolved}
                  onClick={() => setSuspendOpen(true)}
                >
                  <BanIcon data-icon="inline-start" />
                  停用组织
                </Button>
              )}
            </>
          }
        />

        <Card>
          <CardHeader>
            <CardTitle className="flex flex-wrap items-center gap-2">
              <Building2Icon className="size-4" />
              <span className="font-mono text-sm">{org.slug ?? org.id}</span>
              {suspended ? (
                <StatusBadge tone="warning" label="已停用" description="停用期间不可新增成员、授权或邀请。" />
              ) : dissolved ? (
                <StatusBadge tone="neutral" label="已解散" />
              ) : (
                <span className="text-sm font-normal text-muted-foreground">生效中</span>
              )}
            </CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <dl className="grid gap-2 text-sm sm:grid-cols-2">
              <div className="flex gap-2">
                <dt className="text-muted-foreground">所有者</dt>
                <dd>
                  {org.ownerDisplayName || org.ownerUsername || org.ownerAccountId}
                  {org.ownerUsername ? (
                    <span className="ml-1 font-mono text-xs text-muted-foreground">{org.ownerUsername}</span>
                  ) : null}
                </dd>
              </div>
              <div className="flex gap-2">
                <dt className="text-muted-foreground">成员</dt>
                <dd>
                  {detail.members.length} 人 · 席位 {org.seatsUsed} / {org.seatLimit ?? "不限"}
                </dd>
              </div>
              {org.createdAt ? (
                <div className="flex gap-2">
                  <dt className="text-muted-foreground">创建时间</dt>
                  <dd>{formatDateTime(org.createdAt)}</dd>
                </div>
              ) : null}
            </dl>
            <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
              <Field className="w-full sm:max-w-xs">
                <FieldLabel htmlFor="org-detail-seat-limit">席位上限</FieldLabel>
                <Input
                  id="org-detail-seat-limit"
                  type="number"
                  min={1}
                  max={100}
                  value={seatLimit}
                  placeholder={String(org.seatLimit ?? 5)}
                  disabled={dissolved}
                  onChange={(event) => setSeatLimit(event.target.value)}
                />
              </Field>
              <Button
                variant="outline"
                className="max-md:h-11 pointer-coarse:h-11"
                disabled={updateOrg.isPending || dissolved || seatLimit.trim() === ""}
                onClick={() => {
                  const parsed = Number.parseInt(seatLimit, 10);
                  if (!Number.isFinite(parsed) || parsed < 1 || parsed > 100) {
                    setSeatError("席位上限须为 1–100 的整数");
                    return;
                  }
                  updateOrg.mutate({ seatLimit: parsed });
                }}
              >
                保存席位上限
              </Button>
            </div>
            {seatError ? <FieldError>{seatError}</FieldError> : null}
          </CardContent>
        </Card>

        <Tabs value={tab} onValueChange={(value) => setTab(value as OrgTab)}>
          <TabsList
            aria-label="组织页面"
            className="max-md:h-12 max-md:w-full max-md:justify-start"
          >
            <TabsTrigger value="members" className="max-md:h-11 pointer-coarse:h-11">
              成员与席位
            </TabsTrigger>
            <TabsTrigger value="grants" className="max-md:h-11 pointer-coarse:h-11">
              组织授权
            </TabsTrigger>
            <TabsTrigger value="invites" className="max-md:h-11 pointer-coarse:h-11">
              组织邀请
            </TabsTrigger>
          </TabsList>
        </Tabs>

        {tab === "members" ? (
          <Card>
            <CardHeader className="flex flex-row items-start justify-between gap-3">
              <CardTitle className="text-base">成员</CardTitle>
              <Button
                size="sm"
                className="max-md:h-11 pointer-coarse:h-11"
                disabled={suspended || dissolved}
                onClick={() => {
                  setAddMemberOpen(true);
                  setMemberUsername("");
                  setMemberRole("member");
                  setMemberError(null);
                }}
              >
                <UserPlusIcon data-icon="inline-start" />
                添加成员
              </Button>
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              {detail.members.length === 0 ? (
                <EmptyState
                  icon={<Building2Icon />}
                  title="还没有成员"
                  description="添加成员后，他们会出现在这里并占用席位。"
                  action={
                    <Button
                      className="max-md:h-11 pointer-coarse:h-11"
                      disabled={suspended || dissolved}
                      onClick={() => setAddMemberOpen(true)}
                    >
                      <UserPlusIcon data-icon="inline-start" />
                      添加成员
                    </Button>
                  }
                />
              ) : isMobile ? (
                <MobileCardList>
                  {detail.members.map((member) => (
                    <Item key={member.accountId} role="listitem" variant="outline">
                      <ItemContent>
                        <ItemTitle>{member.displayName || member.username || member.accountId}</ItemTitle>
                        <ItemDescription>
                          {ROLE_LABEL[member.role]} · {member.username ?? "—"}
                        </ItemDescription>
                        <ItemDescription>
                          {member.status === "active" ? "生效中" : "已停用"}
                          {member.joinedAt ? ` · 加入于 ${formatDateTime(member.joinedAt)}` : ""}
                        </ItemDescription>
                      </ItemContent>
                      <ItemActions>{memberActions(member)}</ItemActions>
                    </Item>
                  ))}
                </MobileCardList>
              ) : (
                <div className="overflow-hidden rounded-lg border">
                  <Table>
                    <TableCaption className="sr-only">组织成员列表</TableCaption>
                    <TableHeader className="bg-muted">
                      <TableRow>
                        <TableHead scope="col">成员</TableHead>
                        <TableHead scope="col">角色</TableHead>
                        <TableHead scope="col">状态</TableHead>
                        <TableHead scope="col">加入时间</TableHead>
                        <TableHead scope="col" className="text-right">
                          操作
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {detail.members.map((member) => (
                        <TableRow key={member.accountId}>
                          <TableCell>
                            <div className="flex flex-col">
                              <span className="font-medium">
                                {member.displayName || member.username || member.accountId}
                              </span>
                              {member.username ? (
                                <span className="text-xs text-muted-foreground">{member.username}</span>
                              ) : null}
                            </div>
                          </TableCell>
                          <TableCell>
                            <Badge variant="outline">{ROLE_LABEL[member.role]}</Badge>
                          </TableCell>
                          <TableCell>
                            {member.status === "active" ? "生效中" : "已停用"}
                          </TableCell>
                          <TableCell className="text-muted-foreground">
                            {member.joinedAt ? formatDateTime(member.joinedAt) : "—"}
                          </TableCell>
                          <TableCell>
                            <div className="flex justify-end">{memberActions(member)}</div>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )}
            </CardContent>
          </Card>
        ) : null}

        {tab === "grants" ? (
          <div className="flex flex-col gap-4">
            <Card>
              <CardHeader className="flex flex-row items-start justify-between gap-3">
                <CardTitle className="text-base">组织能力授权</CardTitle>
                <Button
                  variant="outline"
                  size="sm"
                  className="max-md:h-11 pointer-coarse:h-11"
                  disabled={suspended || dissolved}
                  onClick={() => setTemplateOpen(true)}
                >
                  套用模板
                </Button>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                {detail.grants.length === 0 ? (
                  <EmptyState
                    icon={<KeyRoundIcon />}
                    title="还没有组织能力"
                    description="授予能力或套用模板后，组织成员会继承对应能力。"
                  />
                ) : (
                  <ul className="flex flex-col divide-y rounded-md border">
                    {detail.grants.map((grant) => (
                      <li key={grant.slug} className="flex items-center gap-3 px-3 py-2">
                        <div className="min-w-0 flex-1">
                          <p className="truncate text-sm font-medium">
                            {capabilityName(grant.slug, grant.name)}
                          </p>
                          <p className="truncate font-mono text-xs text-muted-foreground">
                            {grant.slug} · {GRANT_SOURCE_LABEL[grant.source] ?? grant.source}
                          </p>
                        </div>
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          className="max-md:size-11 pointer-coarse:size-11"
                          aria-label={`回收能力 ${grant.slug}`}
                          disabled={suspended || dissolved}
                          onClick={() => setRemoveGrantSlug(grant.slug)}
                        >
                          <Trash2Icon />
                        </Button>
                      </li>
                    ))}
                  </ul>
                )}
                <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
                  <Field className="w-full sm:max-w-xs">
                    <FieldLabel htmlFor="org-grant-slug">授予能力</FieldLabel>
                    <Select
                      value={grantSlug}
                      onValueChange={(value) => setGrantSlug(value ?? "")}
                      items={grantCandidates.map((slug) => ({
                        value: slug,
                        label: `${capabilityName(slug)}（${slug}）`,
                      }))}
                    >
                      <SelectTrigger
                        id="org-grant-slug"
                        className="w-full max-md:min-h-11 pointer-coarse:min-h-11"
                      >
                        <SelectValue placeholder="选择能力" />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {grantCandidates.map((slug) => (
                            <SelectItem key={slug} value={slug}>
                              {capabilityName(slug)}（{slug}）
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>
                  <Button
                    className="max-md:h-11 pointer-coarse:h-11"
                    disabled={addGrant.isPending || !grantSlug || suspended || dissolved}
                    onClick={() => addGrant.mutate(grantSlug)}
                  >
                    <PlusIcon data-icon="inline-start" />
                    授予
                  </Button>
                </div>
                {grantError ? <FieldError>{grantError}</FieldError> : null}
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle className="text-base">组织应用授权</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                {detail.authorizations.length === 0 ? (
                  <EmptyState
                    icon={<Building2Icon />}
                    title="还没有开通应用"
                    description="为组织开通应用后，成员可使用对应应用。"
                  />
                ) : (
                  <ul className="flex flex-col divide-y rounded-md border">
                    {detail.authorizations.map((auth) => (
                      <li key={auth.id} className="flex items-center gap-3 px-3 py-2">
                        <div className="min-w-0 flex-1">
                          <p className="truncate text-sm font-medium">{auth.appKey}</p>
                          <p className="truncate text-xs text-muted-foreground">
                            {GRANT_SOURCE_LABEL[auth.source] ?? auth.source}
                            {auth.createdAt ? ` · ${formatDateTime(auth.createdAt)}` : ""}
                          </p>
                        </div>
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          className="max-md:size-11 pointer-coarse:size-11"
                          aria-label={`回收应用 ${auth.appKey}`}
                          disabled={suspended || dissolved}
                          onClick={() => setRevokeAppTarget({ appKey: auth.appKey, appName: auth.appKey })}
                        >
                          <Trash2Icon />
                        </Button>
                      </li>
                    ))}
                  </ul>
                )}
                <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
                  <Field className="w-full sm:max-w-xs">
                    <FieldLabel htmlFor="org-app-key">开通应用</FieldLabel>
                    <Select
                      value={appKey}
                      onValueChange={(value) => setAppKey(value ?? "")}
                      items={(appsQuery.data?.items ?? [])
                        .filter(
                          (app) =>
                            app.state !== "public_off" &&
                            !detail.authorizations.some((auth) => auth.appKey === app.key),
                        )
                        .map((app) => ({
                          value: app.key,
                          label: `${app.name}（${APP_STATE_LABEL[app.state] ?? app.state}）`,
                        }))}
                    >
                      <SelectTrigger
                        id="org-app-key"
                        className="w-full max-md:min-h-11 pointer-coarse:min-h-11"
                      >
                        <SelectValue placeholder="选择应用" />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {(appsQuery.data?.items ?? [])
                            .filter(
                              (app) =>
                                app.state !== "public_off" &&
                                !detail.authorizations.some((auth) => auth.appKey === app.key),
                            )
                            .map((app) => (
                              <SelectItem key={app.key} value={app.key}>
                                {app.name}（{APP_STATE_LABEL[app.state] ?? app.state}）
                              </SelectItem>
                            ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>
                  <Button
                    className="max-md:h-11 pointer-coarse:h-11"
                    disabled={grantApp.isPending || !appKey || suspended || dissolved}
                    onClick={() => grantApp.mutate(appKey)}
                  >
                    <PlusIcon data-icon="inline-start" />
                    开通
                  </Button>
                </div>
                {appError ? <FieldError>{appError}</FieldError> : null}
                {appsQuery.isError ? (
                  <FieldDescription>{errorMessage(appsQuery.error)}</FieldDescription>
                ) : null}
              </CardContent>
            </Card>
          </div>
        ) : null}

        {tab === "invites" ? (
          <Card>
            <CardHeader className="flex flex-row items-start justify-between gap-3">
              <CardTitle className="text-base">组织邀请</CardTitle>
              <Button
                size="sm"
                className="max-md:h-11 pointer-coarse:h-11"
                disabled={suspended || dissolved}
                onClick={() => {
                  setInviteOpen(true);
                  setInviteTarget("");
                  setInviteRole("member");
                  setInviteMaxUses("1");
                  setInviteError(null);
                }}
              >
                <MailPlusIcon data-icon="inline-start" />
                新建邀请
              </Button>
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              {detail.invitations.length === 0 ? (
                <EmptyState
                  icon={<MailPlusIcon />}
                  title="还没有邀请"
                  description="创建邀请并分享一次性邀请码，受邀人加入后可占用席位。"
                />
              ) : isMobile ? (
                <MobileCardList>
                  {detail.invitations.map((invitation) => (
                    <Item key={invitation.id} role="listitem" variant="outline">
                      <ItemContent>
                        <ItemTitle>{invitation.target || "通用邀请"}</ItemTitle>
                        <ItemDescription>
                          {ROLE_LABEL[invitation.role]} ·{" "}
                          {INVITATION_STATUS_LABEL[invitation.status] ?? invitation.status}
                        </ItemDescription>
                        {invitation.expiresAt ? (
                          <ItemDescription>到期 {formatDateTime(invitation.expiresAt)}</ItemDescription>
                        ) : null}
                      </ItemContent>
                      <ItemActions>
                        {invitation.status === "active" ? (
                          <RowActions label={`操作邀请 ${invitation.id}`} size="icon-lg">
                            <DropdownMenuItem
                              variant="destructive"
                              disabled={revokeInvitation.isPending}
                              onClick={() => setRevokeInviteTarget(invitation)}
                            >
                              <Trash2Icon />
                              吊销邀请
                            </DropdownMenuItem>
                          </RowActions>
                        ) : null}
                      </ItemActions>
                    </Item>
                  ))}
                </MobileCardList>
              ) : (
                <div className="overflow-hidden rounded-lg border">
                  <Table>
                    <TableCaption className="sr-only">组织邀请列表</TableCaption>
                    <TableHeader className="bg-muted">
                      <TableRow>
                        <TableHead scope="col">目标</TableHead>
                        <TableHead scope="col">角色</TableHead>
                        <TableHead scope="col">状态</TableHead>
                        <TableHead scope="col">到期时间</TableHead>
                        <TableHead scope="col" className="text-right">
                          操作
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {detail.invitations.map((invitation) => (
                        <TableRow key={invitation.id}>
                          <TableCell>{invitation.target || "通用邀请"}</TableCell>
                          <TableCell>{ROLE_LABEL[invitation.role]}</TableCell>
                          <TableCell>
                            {INVITATION_STATUS_LABEL[invitation.status] ?? invitation.status}
                          </TableCell>
                          <TableCell className="text-muted-foreground">
                            {invitation.expiresAt ? formatDateTime(invitation.expiresAt) : "—"}
                          </TableCell>
                          <TableCell>
                            <div className="flex justify-end">
                              {invitation.status === "active" ? (
                                <Button
                                  variant="outline"
                                  size="sm"
                                  disabled={revokeInvitation.isPending}
                                  onClick={() => setRevokeInviteTarget(invitation)} className="max-md:h-11 pointer-coarse:h-11" >
                                  吊销
                                </Button>
                              ) : null}
                            </div>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )}
            </CardContent>
          </Card>
        ) : null}
      </div>

      <ConfirmDestructive
        open={suspendOpen}
        onOpenChange={setSuspendOpen}
        title="停用组织？"
        description={
          <>
            将停用「{org.name}」：停用期间不可新增成员、授权或创建邀请；成员保留。
          </>
        }
        confirmLabel="停用组织"
        pending={updateOrg.isPending}
        onConfirm={() => updateOrg.mutate({ status: "suspended" })}
      />

      <ConfirmDestructive
        open={resumeOpen}
        onOpenChange={setResumeOpen}
        title="恢复组织？"
        description={<>将恢复「{org.name}」，成员可继续使用组织授权的能力与应用。</>}
        confirmLabel="恢复组织"
        pending={updateOrg.isPending}
        onConfirm={() => updateOrg.mutate({ status: "active" })}
      />

      <Dialog
        open={addMemberOpen}
        onOpenChange={(open) => {
          if (!open && addMember.isPending) return;
          setAddMemberOpen(open);
          if (!open) setMemberError(null);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>添加成员</DialogTitle>
            <DialogDescription>
              输入用户名：已有账号直接加入；未注册的账号会自动创建并生成一次性初始密码。
            </DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel htmlFor="org-add-member-username">用户名</FieldLabel>
            <Input
              id="org-add-member-username"
              value={memberUsername}
              placeholder="例如 linxiao"
              autoComplete="off"
              onChange={(event) => setMemberUsername(event.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel>组织角色</FieldLabel>
            <Select
              value={memberRole}
              onValueChange={(value) => setMemberRole(value === "admin" ? "admin" : "member")}
              items={[
                { value: "member", label: ROLE_LABEL.member },
                { value: "admin", label: ROLE_LABEL.admin },
              ]}
            >
              <SelectTrigger aria-label="选择组织角色" className="max-md:min-h-11 pointer-coarse:min-h-11 w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="member">{ROLE_LABEL.member}</SelectItem>
                  <SelectItem value="admin">{ROLE_LABEL.admin}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
          {memberError ? <FieldError>{memberError}</FieldError> : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setAddMemberOpen(false)} className="max-md:h-11 pointer-coarse:h-11" >
              取消
            </Button>
            <Button
              disabled={addMember.isPending || memberUsername.trim() === ""}
              onClick={() => {
                
                if (memberUsername.trim() === "") {
                  setMemberError("请输入用户名");
                  return;
                }
                addMember.mutate({ username: memberUsername.trim(), role: memberRole });
              }} className="max-md:h-11 pointer-coarse:h-11" >
              {addMember.isPending ? "添加中…" : "添加成员"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={roleTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setRoleTarget(null);
            setRoleError(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>
              更改「{roleTarget?.displayName || roleTarget?.username || ""}」的角色
            </DialogTitle>
          </DialogHeader>
          <Field>
            <FieldLabel>新角色</FieldLabel>
            <Select
              value={roleValue}
              onValueChange={(value) => setRoleValue(value === "admin" ? "admin" : "member")}
              items={[
                { value: "member", label: ROLE_LABEL.member },
                { value: "admin", label: ROLE_LABEL.admin },
              ]}
            >
              <SelectTrigger aria-label="选择新角色" className="max-md:min-h-11 pointer-coarse:min-h-11 w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="member">{ROLE_LABEL.member}</SelectItem>
                  <SelectItem value="admin">{ROLE_LABEL.admin}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
          {roleError ? <FieldError>{roleError}</FieldError> : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setRoleTarget(null)} className="max-md:h-11 pointer-coarse:h-11" >
              取消
            </Button>
            <Button
              disabled={changeMemberRole.isPending}
              onClick={() => {
                
                if (!roleTarget) return;
                changeMemberRole.mutate({ accountId: roleTarget.accountId, role: roleValue });
              }} className="max-md:h-11 pointer-coarse:h-11" >
              保存角色
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDestructive
        open={removeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRemoveTarget(null);
        }}
        title="移除成员？"
        description={
          removeTarget
            ? `将「${removeTarget.displayName || removeTarget.username || removeTarget.accountId}」移出组织，并释放 1 个席位。`
            : ""
        }
        confirmLabel="移除成员"
        pending={removeMember.isPending}
        onConfirm={() => {
          if (!removeTarget) return;
          removeMember.mutate(removeTarget.accountId);
        }}
      />

      <ConfirmDestructive
        open={removeGrantSlug !== null}
        onOpenChange={(open) => {
          if (!open) setRemoveGrantSlug(null);
        }}
        title="回收组织能力？"
        description={
          removeGrantSlug ? `将回收组织能力「${capabilityName(removeGrantSlug)}」；成员不再继承该能力。` : ""
        }
        confirmLabel="回收能力"
        pending={removeGrant.isPending}
        onConfirm={() => {
          if (removeGrantSlug) removeGrant.mutate(removeGrantSlug);
        }}
      />

      <ConfirmDestructive
        open={revokeAppTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeAppTarget(null);
        }}
        title="回收组织应用？"
        description={
          revokeAppTarget ? `将回收对「${revokeAppTarget.appName}」的组织授权。` : ""
        }
        confirmLabel="回收应用"
        pending={revokeApp.isPending}
        onConfirm={() => {
          if (revokeAppTarget) revokeApp.mutate({ appKey: revokeAppTarget.appKey });
        }}
      />

      <Dialog
        open={inviteOpen}
        onOpenChange={(open) => {
          if (!open && createInvitation.isPending) return;
          setInviteOpen(open);
          if (!open) setInviteError(null);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>新建组织邀请</DialogTitle>
            <DialogDescription>
              创建后一次性展示邀请码；邀请不预占席位，接受时若满席会提示。
            </DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel htmlFor="org-invite-target">目标（可选）</FieldLabel>
            <Input
              id="org-invite-target"
              value={inviteTarget}
              placeholder="用户名或邮箱，留空为通用邀请"
              autoComplete="off"
              onChange={(event) => setInviteTarget(event.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel>角色</FieldLabel>
            <Select
              value={inviteRole}
              onValueChange={(value) => setInviteRole(value === "admin" ? "admin" : "member")}
              items={[
                { value: "member", label: ROLE_LABEL.member },
                { value: "admin", label: ROLE_LABEL.admin },
              ]}
            >
              <SelectTrigger aria-label="选择邀请角色" className="max-md:min-h-11 pointer-coarse:min-h-11 w-full">
                <SelectValue />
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
            <FieldLabel htmlFor="org-invite-max-uses">最大使用次数</FieldLabel>
            <Input
              id="org-invite-max-uses"
              type="number"
              min={1}
              max={100}
              value={inviteMaxUses}
              onChange={(event) => setInviteMaxUses(event.target.value)}
            />
          </Field>
          {inviteError ? <FieldError>{inviteError}</FieldError> : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setInviteOpen(false)} className="max-md:h-11 pointer-coarse:h-11" >
              取消
            </Button>
            <Button disabled={createInvitation.isPending} onClick={() => createInvitation.mutate()} className="max-md:h-11 pointer-coarse:h-11" >
              {createInvitation.isPending ? "创建中…" : "创建邀请"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDestructive
        open={revokeInviteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeInviteTarget(null);
        }}
        title="吊销邀请？"
        description={
          revokeInviteTarget
            ? `将吊销${revokeInviteTarget.target ? `「${revokeInviteTarget.target}」的` : "该"}邀请，已发出的邀请码不再可用。`
            : ""
        }
        confirmLabel="吊销邀请"
        pending={revokeInvitation.isPending}
        onConfirm={() => {
          if (revokeInviteTarget) revokeInvitation.mutate(revokeInviteTarget.id);
        }}
      />

      <OneTimeSecretDialog
        open={inviteSecret !== null}
        onOpenChange={(open) => {
          if (!open) setInviteSecret(null);
        }}
        title="邀请码已创建"
        description="以下邀请码只显示一次，请通过安全渠道发给受邀人。"
        fields={
          inviteSecret
            ? [{ label: "邀请码", value: inviteSecret.code, copyLabel: "复制邀请码" }]
            : []
        }
      />

      <OneTimeSecretDialog
        open={newMemberSecret !== null}
        onOpenChange={(open) => {
          if (!open) setNewMemberSecret(null);
        }}
        title="成员账号已创建"
        description="以下初始密码只显示一次，请通过安全渠道发给对方；对方首次登录须修改密码。"
        fields={
          newMemberSecret
            ? [
                { label: "用户名", value: newMemberSecret.username },
                { label: "初始密码", value: newMemberSecret.password },
              ]
            : []
        }
      />

      <TemplateApplyDialog
        open={templateOpen}
        onOpenChange={setTemplateOpen}
        targetLabel={`组织「${org.name}」`}
        templates={templatesQuery.data?.items ?? []}
        templatesLoading={templatesQuery.isPending}
        templatesError={templatesQuery.isError ? errorMessage(templatesQuery.error) : null}
        apply={(input) => api.adminOrgGrantApplyTemplate(id, input)}
        onApplied={(response) => {
          toast.success(`已套用模板（${response.applied} 项写入）`);
          setTemplateOpen(false);
          invalidateOrg();
          void queryClient.invalidateQueries({ queryKey: ["admin", "orgs", id] });
        }}
      />
    </>
  );
}
