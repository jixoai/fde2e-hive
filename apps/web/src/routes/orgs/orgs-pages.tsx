// FDE2E Hive web —— accounts 用户端「我的组织」（扁平导航：首页/我的应用/账号信息/登录与安全/关联的应用/我的组织）
//
// 扁平路由：
//   /orgs             我的组织列表（创建组织：个人→企业＝创建组织，账号类型不变）
//   /orgs/:id         成员与席位
//   /orgs/:id/invitations  邀请
//   /orgs/:id/apps    应用
//   /orgs/:id/settings 设置（改名、owner 转让、退出、解散）
// 数据来自 /api/me/orgs*；后端未就绪时呈现错误/空态，不造假数据。
import { useState } from "react";
import { Link, NavLink, useNavigate, useParams } from "react-router";
import { Building2Icon, PlusIcon } from "lucide-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { PageHeader } from "@/components/blocks/page-header";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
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
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemActions, ItemContent, ItemDescription, ItemTitle, ItemGroup } from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api, type OrgMember, type OrgSummary } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

const ROLE_LABEL: Record<OrgSummary["role"], string> = {
  owner: "所有者",
  admin: "管理员",
  member: "成员",
};

export function MyOrgsPage() {
  const query = useQuery({
    queryKey: ["me", "orgs"],
    queryFn: () => api.myOrgs(),
    retry: false,
  });
  const queryClient = useQueryClient();
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const create = useMutation({
    mutationFn: (value: string) => api.createOrg({ name: value }),
    onSuccess: () => {
      toast.success("已创建组织");
      setCreateOpen(false);
      setName("");
      void queryClient.invalidateQueries({ queryKey: ["me", "orgs"] });
    },
  });
  const items = query.data?.items ?? [];

  return (
    <ListPageLayout
      header={
        <PageHeader
          title="我的组织"
          actions={
            <Button onClick={() => setCreateOpen(true)}>
              <PlusIcon data-icon="inline-start" />
              创建组织
            </Button>
          }
        />
      }
      isEmpty={items.length === 0}
    >
      {query.isPending ? (
        <div className="flex flex-col gap-2" aria-busy="true">
          <Skeleton className="h-20 w-full rounded-xl" />
          <Skeleton className="h-20 w-full rounded-xl" />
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
          description="创建组织，邀请成员并分配席位。"
          action={<Button onClick={() => setCreateOpen(true)}>创建组织</Button>}
        />
      ) : (
        <ItemGroup>
          {items.map((org) => (
            <Item key={org.id} variant="outline" role="listitem">
              <ItemContent className="min-w-0">
                <ItemTitle>{org.name}</ItemTitle>
                <ItemDescription className="flex flex-wrap gap-x-3">
                  <span>{ROLE_LABEL[org.role]}</span>
                  <span>
                    席位 {org.seatsUsed}/{org.seatLimit ?? "不限"}
                  </span>
                </ItemDescription>
              </ItemContent>
              <ItemActions>
                <Button
                  variant="outline"
                  size="sm"
                  render={<Link to={`/orgs/${encodeURIComponent(org.id)}`} />}
                  nativeButton={false}
                >
                  管理
                </Button>
              </ItemActions>
            </Item>
          ))}
        </ItemGroup>
      )}

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>创建组织</DialogTitle>
            <DialogDescription>创建后你成为该组织的所有者。</DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="org-name">组织名称</FieldLabel>
              <Input
                id="org-name"
                value={name}
                placeholder="例如 远山设计"
                onChange={(event) => setName(event.target.value)}
              />
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)}>
              取消
            </Button>
            <Button
              onClick={() => create.mutate(name.trim())}
              disabled={name.trim().length === 0 || create.isPending}
            >
              创建组织
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </ListPageLayout>
  );
}

/** 组织详情壳：页头 + 四页签（成员与席位 / 邀请 / 应用 / 设置）。 */
function OrgDetailShell({
  tab,
  children,
}: {
  tab: "members" | "invitations" | "apps" | "settings";
  children: React.ReactNode;
}) {
  const { id = "" } = useParams();
  const org = useQuery({
    queryKey: ["me", "orgs"],
    queryFn: () => api.myOrgs(),
    retry: false,
  });
  const current = org.data?.items.find((entry) => entry.id === id);
  const isOwner = current?.role === "owner";
  const canManage = isOwner || current?.role === "admin";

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
          <TabsTrigger value="members" render={<NavLink to={`/orgs/${encodeURIComponent(id)}`} />}>
            成员与席位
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
        <>
          {!canManage ? (
            <EmptyState
              icon={<Building2Icon />}
              title="没有管理权限"
              description="只有所有者或管理员可以管理这个组织。"
            />
          ) : (
            children
          )}
        </>
      )}
    </div>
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
    },
  });
  const [target, setTarget] = useState<OrgMember | null>(null);

  return (
    <OrgDetailShell tab="members">
      <Card>
        <CardHeader>
          <CardTitle className="text-base">成员与席位</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {members.isPending ? (
            <Skeleton className="h-32 w-full" />
          ) : members.isError ? (
            <ErrorState
              title="成员暂时无法加载"
              message={errorMessage(members.error)}
              onRetry={() => void members.refetch()}
            />
          ) : items.length === 0 ? (
            <EmptyState icon={<Building2Icon />} title="还没有成员" description="邀请成员加入组织。" />
          ) : (
            <ItemGroup>
              {items.map((member) => (
                <Item key={member.accountId} variant="outline" size="sm" role="listitem">
                  <ItemContent>
                    <ItemTitle>{member.displayName || member.username || member.accountId}</ItemTitle>
                    <ItemDescription className="flex flex-wrap gap-x-3">
                      <span>{ROLE_LABEL[member.role]}</span>
                      <span>{member.status === "active" ? "生效中" : "已停用"}</span>
                    </ItemDescription>
                  </ItemContent>
                  {member.role !== "owner" ? (
                    <ItemActions>
                      <Button variant="outline" size="sm" onClick={() => setTarget(member)}>
                        移除成员
                      </Button>
                    </ItemActions>
                  ) : null}
                </Item>
              ))}
            </ItemGroup>
          )}
        </CardContent>
      </Card>
      <ConfirmDestructive
        open={target !== null}
        onOpenChange={(open) => !open && setTarget(null)}
        title="移除成员"
        description={target ? `将「${target.displayName}」移出组织。` : ""}
        confirmLabel="移除成员"
        pending={removeMember.isPending}
        onConfirm={() => {
          if (!target) return;
          removeMember.mutate(target.accountId, { onSuccess: () => setTarget(null) });
        }}
      />
    </OrgDetailShell>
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
    <OrgDetailShell tab="invitations">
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
            <ItemGroup>
              {items.map((invitation) => (
                <Item key={invitation.id} variant="outline" size="sm" role="listitem">
                  <ItemContent>
                    <ItemTitle>{invitation.target || "邀请链接"}</ItemTitle>
                    <ItemDescription className="flex flex-wrap gap-x-3">
                      <span>{ROLE_LABEL[invitation.role]}</span>
                      <span>{invitation.status === "active" ? "待接受" : invitation.status === "expired" ? "已过期" : invitation.status === "revoked" ? "已吊销" : "已使用"}</span>
                    </ItemDescription>
                  </ItemContent>
                </Item>
              ))}
            </ItemGroup>
          )}
        </CardContent>
      </Card>
    </OrgDetailShell>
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
    <OrgDetailShell tab="apps">
      <Card>
        <CardHeader>
          <CardTitle className="text-base">应用</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {apps.isPending ? (
            <Skeleton className="h-32 w-full" />
          ) : apps.isError ? (
            <ErrorState
              title="组织应用暂时无法加载"
              message={errorMessage(apps.error)}
              onRetry={() => void apps.refetch()}
            />
          ) : items.length === 0 ? (
            <EmptyState icon={<Building2Icon />} title="还没有应用" description="组织开通的应用会出现在这里。" />
          ) : (
            <ItemGroup>
              {items.map((app) => (
                <Item key={app.key} variant="outline" size="sm" role="listitem">
                  <ItemContent>
                    <ItemTitle>{app.name}</ItemTitle>
                    <ItemDescription>{app.state === "public_off" ? "停止服务" : "可用"}</ItemDescription>
                  </ItemContent>
                </Item>
              ))}
            </ItemGroup>
          )}
        </CardContent>
      </Card>
    </OrgDetailShell>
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
    <OrgDetailShell tab="settings">
      <div className="flex flex-col gap-4">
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

      <AlertDialog open={dissolveOpen} onOpenChange={setDissolveOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>解散组织？</AlertDialogTitle>
            <AlertDialogDescription>
              解散后成员与邀请全部失效，组织授权停止生效，此操作不可撤销。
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
            <AlertDialogDescription>退出后将释放你的席位，且不再继承组织授权。</AlertDialogDescription>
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
    </OrgDetailShell>
  );
}
