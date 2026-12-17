// FDE2E Hive web —— Dive 配置档面板（列表/新建/编辑/另存副本/删除）
import { useState, type ReactNode } from "react";

import { CopyIcon, PencilIcon, PlusIcon, RefreshCcwIcon, SlidersHorizontalIcon, Trash2Icon } from "lucide-react";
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
import type { DiveProfile } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";

import { DiveCopyDialog } from "./dive-copy-dialog";
import { useDeleteDiveProfile, useDiveDevices, useDiveProfiles } from "./dive-hooks";
import { DiveProfileDialog } from "./dive-profile-dialog";
import {
  DiveCardsSkeleton,
  DivePanelError,
  DivePermissionDenied,
  isForbiddenError,
} from "./dive-states";

function ProfileCard({
  profile,
  onEdit,
  onCopy,
  onDelete,
}: {
  profile: DiveProfile;
  onEdit: () => void;
  onCopy: () => void;
  onDelete: () => void;
}) {
  const config = profile.config ?? {};
  const baseUrlVendors = Object.keys(config.base_urls ?? {});
  const apiKeyVendors = Object.keys(config.api_keys ?? {});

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
          <dt className="text-muted-foreground">provider</dt>
          <dd className="min-w-0 break-words">{config.provider || "—"}</dd>
          <dt className="text-muted-foreground">decider</dt>
          <dd className="min-w-0 break-words">{config.decider || "—"}</dd>
          <dt className="text-muted-foreground">stt</dt>
          <dd className="min-w-0 break-words">{config.stt || "—"}</dd>
        </dl>

        <div className="flex flex-col gap-1">
          <span className="text-xs text-muted-foreground">base_urls</span>
          <p className="text-sm break-words">
            {baseUrlVendors.length > 0
              ? `已配置 ${baseUrlVendors.length} 个（${baseUrlVendors.join("、")}）`
              : "未配置"}
          </p>
        </div>

        <div className="flex flex-col gap-1">
          <span className="text-xs text-muted-foreground">api_keys</span>
          {apiKeyVendors.length > 0 ? (
            <div className="flex flex-wrap items-center gap-1.5">
              {apiKeyVendors.map((vendor) => (
                <Badge key={vendor} variant="outline" className="font-normal">
                  {vendor} · 已配置
                </Badge>
              ))}
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">未配置</p>
          )}
        </div>

        <p className="text-xs text-muted-foreground">
          更新于 {formatDateTime(profile.updatedAt)}
        </p>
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

export function DiveProfilesPanel({
  createOpen,
  onCreateOpenChange,
}: {
  createOpen: boolean;
  onCreateOpenChange: (open: boolean) => void;
}) {
  const profilesQuery = useDiveProfiles();
  const devicesQuery = useDiveDevices();
  const remove = useDeleteDiveProfile();
  const [editing, setEditing] = useState<DiveProfile | null>(null);
  const [copyTarget, setCopyTarget] = useState<DiveProfile | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<DiveProfile | null>(null);

  const items = profilesQuery.data?.items ?? [];
  const devices = devicesQuery.data?.items ?? [];
  const forbidden = isForbiddenError(profilesQuery.error);

  let content: ReactNode;
  if (profilesQuery.isPending && items.length === 0) {
    content = <DiveCardsSkeleton label="Dive 配置档加载中" />;
  } else if (forbidden) {
    content = <DivePermissionDenied onRetry={() => void profilesQuery.refetch()} />;
  } else if (profilesQuery.isError) {
    content = (
      <DivePanelError
        title="Dive 配置档暂时无法加载"
        error={profilesQuery.error}
        onRetry={() => void profilesQuery.refetch()}
      />
    );
  } else if (items.length === 0) {
    content = (
      <EmptyState
        icon={<SlidersHorizontalIcon />}
        title="还没有 Dive 配置档"
        description="新建共享配置档，把模型供应商、base_urls 与 API Key 统一下发给所有 Dive 设备；也可以为单台设备另存私有副本。"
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

      <DiveProfileDialog
        open={createOpen || editing !== null}
        profile={editing}
        onOpenChange={(next) => {
          if (!next) {
            onCreateOpenChange(false);
            setEditing(null);
          }
        }}
      />

      <DiveCopyDialog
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
            配置档「{deleteTarget?.name ?? ""}」将被永久删除，正在使用它的设备会失去当前配置档。
            此操作不可撤销。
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
