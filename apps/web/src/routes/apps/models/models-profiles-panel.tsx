// FDE2E Hive web —— 模型配置档面板（列表/新建/编辑/另存副本/删除）
import { useState, type ReactNode } from "react";

import { CopyIcon, PencilIcon, PlusIcon, RefreshCcwIcon, Trash2Icon, WaypointsIcon } from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import type { ModelsProfile } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";

import { ModelsCopyDialog } from "./models-copy-dialog";
import { modelsProfileSummary, ROUTE_ROLES } from "./models-config";
import { useDeleteModelsProfile, useModelsDevices, useModelsProfiles } from "./models-hooks";
import { ModelsProfileDialog } from "./models-profile-dialog";
import {
  ModelsCardsSkeleton,
  ModelsPanelError,
  ModelsPermissionDenied,
  isModelsForbiddenError,
} from "./models-states";

const ROLE_LABELS: Record<string, string> = Object.fromEntries(
  ROUTE_ROLES.map(({ key, label }) => [key, label]),
);

function ProfileCard({
  profile,
  onEdit,
  onCopy,
  onDelete,
}: {
  profile: ModelsProfile;
  onEdit: () => void;
  onCopy: () => void;
  onDelete: () => void;
}) {
  const summary = modelsProfileSummary(profile);

  return (
    <Card className="min-w-0">
      <CardHeader className="gap-2">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <CardTitle className="break-words">{profile.name}</CardTitle>
            <CardDescription className="break-words">
              {profile.description || "未填写描述"}
            </CardDescription>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-1.5">
            <StatusBadge
              tone={profile.scope === "shared" ? "info" : "neutral"}
              label={profile.scope === "shared" ? "共享配置" : "设备私有"}
            />
            <Badge variant="outline" className="font-mono font-normal tabular-nums">
              v{profile.version}
            </Badge>
          </div>
        </div>
        {profile.scope === "device" ? (
          <p className="text-xs text-muted-foreground">
            绑定设备：
            <span className="font-mono break-all text-foreground">
              {profile.deviceId ?? "—"}
            </span>
          </p>
        ) : null}
      </CardHeader>

      <CardContent className="flex flex-col gap-3">
        <dl className="grid grid-cols-[4.5rem_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-sm">
          <dt className="text-muted-foreground">供应商</dt>
          <dd className="min-w-0 break-words">{summary.providerId || "—"}</dd>
          <dt className="text-muted-foreground">Base URL</dt>
          <dd className="min-w-0 break-all">{summary.baseUrl || "—"}</dd>
          <dt className="text-muted-foreground">模型</dt>
          <dd className="min-w-0">{summary.modelCount} 个</dd>
        </dl>

        <div className="flex flex-col gap-1">
          <span className="text-xs text-muted-foreground">能力路由</span>
          {summary.routes.length > 0 ? (
            <div className="flex flex-wrap items-center gap-1.5">
              {summary.routes.map(({ role, value }) => (
                <Badge key={role} variant="outline" className="font-normal">
                  {ROLE_LABELS[role] ?? role} · {value}
                </Badge>
              ))}
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">未配置路由</p>
          )}
        </div>

        <div className="flex flex-col gap-1">
          <span className="text-xs text-muted-foreground">凭据</span>
          {summary.credentialNames.length > 0 ? (
            <div className="flex flex-wrap items-center gap-1.5">
              {summary.credentialNames.map((name) => (
                <Badge key={name} variant="outline" className="font-normal">
                  {name} · 已配置
                </Badge>
              ))}
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">未配置</p>
          )}
        </div>

        <p className="text-xs text-muted-foreground">更新于 {formatDateTime(profile.updatedAt)}</p>
      </CardContent>

      <CardFooter className="flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" onClick={onEdit}>
          <PencilIcon data-icon="inline-start" />
          编辑
        </Button>
        <Button variant="outline" size="sm" onClick={onCopy}>
          <CopyIcon data-icon="inline-start" />
          另存副本
        </Button>
        <Button variant="destructive" size="sm" onClick={onDelete}>
          <Trash2Icon data-icon="inline-start" />
          删除
        </Button>
      </CardFooter>
    </Card>
  );
}

export function ModelsProfilesPanel({
  createOpen,
  onCreateOpenChange,
}: {
  createOpen: boolean;
  onCreateOpenChange: (open: boolean) => void;
}) {
  const profilesQuery = useModelsProfiles();
  const devicesQuery = useModelsDevices();
  const remove = useDeleteModelsProfile();
  const [editing, setEditing] = useState<ModelsProfile | null>(null);
  const [copyTarget, setCopyTarget] = useState<ModelsProfile | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<ModelsProfile | null>(null);

  const items = profilesQuery.data?.items ?? [];
  const devices = devicesQuery.data?.items ?? [];
  const forbidden = isModelsForbiddenError(profilesQuery.error);

  let content: ReactNode;
  if (profilesQuery.isPending && items.length === 0) {
    content = <ModelsCardsSkeleton label="模型配置档加载中" />;
  } else if (forbidden) {
    content = <ModelsPermissionDenied onRetry={() => void profilesQuery.refetch()} />;
  } else if (profilesQuery.isError) {
    content = (
      <ModelsPanelError
        title="模型配置档暂时无法加载"
        error={profilesQuery.error}
        onRetry={() => void profilesQuery.refetch()}
      />
    );
  } else if (items.length === 0) {
    content = (
      <EmptyState
        icon={<WaypointsIcon />}
        title="还没有模型配置档"
        description="新建模型组合：先配置一个带视觉的文本模型（V1 用它模拟图片/视频生成），按需补充图片、视频、语音模型，统一下发给设备。"
        action={
          <Button onClick={() => onCreateOpenChange(true)}>
            <PlusIcon data-icon="inline-start" />
            新建配置档
          </Button>
        }
      />
    );
  } else {
    content = (
      <>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-sm text-muted-foreground" aria-live="polite">
            共 {items.length} 个配置档 · 共享配置对所有设备生效，设备私有仅影响绑定设备
          </p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => void profilesQuery.refetch()}
            disabled={profilesQuery.isFetching}
          >
            {profilesQuery.isFetching ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCcwIcon data-icon="inline-start" />
            )}
            刷新
          </Button>
        </div>
        <div className="grid gap-3 lg:grid-cols-2">
          {items.map((profile) => (
            <ProfileCard
              key={profile.id}
              profile={profile}
              onEdit={() => setEditing(profile)}
              onCopy={() => setCopyTarget(profile)}
              onDelete={() => setDeleteTarget(profile)}
            />
          ))}
        </div>
      </>
    );
  }

  return (
    <>
      {content}

      <ModelsProfileDialog
        open={createOpen || editing !== null}
        profile={editing}
        onOpenChange={(next) => {
          if (!next) {
            onCreateOpenChange(false);
            setEditing(null);
          }
        }}
      />

      <ModelsCopyDialog
        open={copyTarget !== null}
        profile={copyTarget}
        devices={devices}
        onOpenChange={(next) => {
          if (!next) setCopyTarget(null);
        }}
      />

      <ConfirmDestructive
        open={deleteTarget !== null}
        onOpenChange={(next) => {
          if (!next) setDeleteTarget(null);
        }}
        title="删除配置档？"
        description={
          <>
            配置档「{deleteTarget?.name ?? ""}」将被永久删除，正在使用它的设备会失去当前模型配置。此操作不可撤销。
          </>
        }
        confirmLabel="删除配置档"
        pending={remove.isPending}
        onConfirm={() => {
          const target = deleteTarget;
          if (!target) return;
          remove.mutate(target.id, {
            onSuccess: () => {
              toast.success(`已删除配置档「${target.name}」`);
              setDeleteTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </>
  );
}
