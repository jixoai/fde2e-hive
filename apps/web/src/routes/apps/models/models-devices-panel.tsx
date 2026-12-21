// FDE2E Hive web —— 模型设备面板（在线状态 + 当前配置档 + 切换配置档）
import type { ReactNode } from "react";
import { MonitorSmartphoneIcon, RefreshCcwIcon } from "lucide-react";
import { toast } from "sonner";

import { EmptyState } from "@/components/blocks/empty-state";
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
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import type { ModelsDevice, ModelsProfile } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime, formatRelative } from "@/lib/format";
import { cn } from "@/lib/utils";

import { useModelsDevices, useModelsProfiles, useSetModelsActiveProfile } from "./models-hooks";
import {
  ModelsCardsSkeleton,
  ModelsPanelError,
  ModelsPermissionDenied,
  isModelsForbiddenError,
} from "./models-states";

function DeviceCard({
  device,
  profiles,
  switching,
  onSelectProfile,
}: {
  device: ModelsDevice;
  profiles: ModelsProfile[];
  switching: boolean;
  onSelectProfile: (device: ModelsDevice, profileId: string | null) => void;
}) {
  const activeProfile =
    device.activeProfileId !== null
      ? profiles.find((profile) => profile.id === device.activeProfileId)
      : undefined;
  const currentProfileLabel = activeProfile
    ? activeProfile.name
    : device.activeProfileId
      ? "配置档不存在"
      : "未选择配置档";

  /* 只列共享配置与该设备自己的私有配置档。 */
  const scopedProfiles = profiles.filter(
    (profile) =>
      profile.scope === "shared" ||
      (profile.scope === "device" && profile.deviceId === device.deviceId),
  );
  const selectId = `models-device-active-${device.deviceId}`;
  const lastSeen = device.lastSeenAt;
  const lastSeenText = lastSeen ? formatRelative(lastSeen) : "从未上线";

  return (
    <Card className="min-w-0">
      <CardHeader className="gap-2">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <CardTitle className="break-words">{device.name || device.deviceId}</CardTitle>
            <CardDescription className="font-mono break-all">{device.deviceId}</CardDescription>
          </div>
          <Badge
            variant="outline"
            className={cn(
              "shrink-0 gap-1.5 font-normal",
              device.online
                ? "[--border:var(--color-success-line)] bg-success-soft text-success-soft-foreground"
                : "bg-muted text-muted-foreground",
            )}
          >
            <span
              aria-hidden="true"
              className={cn(
                "size-2 rounded-full",
                device.online ? "bg-success" : "bg-muted-foreground/50",
              )}
            />
            {device.online ? "在线" : "离线"}
          </Badge>
        </div>
      </CardHeader>

      <CardContent className="flex flex-col gap-3">
        <dl className="grid grid-cols-[4.5rem_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-sm">
          <dt className="text-muted-foreground">平台</dt>
          <dd className="min-w-0 break-words">{device.platform || "—"}</dd>
          <dt className="text-muted-foreground">版本</dt>
          <dd className="min-w-0 break-words">{device.appVersion || "—"}</dd>
          <dt className="text-muted-foreground">最近在线</dt>
          <dd className="min-w-0 break-words" title={lastSeen ? formatDateTime(lastSeen) : undefined}>
            {lastSeenText}
          </dd>
          <dt className="text-muted-foreground">当前配置档</dt>
          <dd className="min-w-0 break-words">{currentProfileLabel}</dd>
        </dl>
      </CardContent>

      <CardFooter className="flex flex-col items-stretch gap-2 sm:flex-row sm:items-center">
        <Label htmlFor={selectId} className="shrink-0">
          切换配置档
        </Label>
        <Select
          value={device.activeProfileId}
          onValueChange={(value) =>
            onSelectProfile(device, typeof value === "string" ? value : null)
          }
          items={scopedProfiles.map((profile) => ({
            label: profile.scope === "device" ? `${profile.name}（设备私有）` : profile.name,
            value: profile.id,
          }))}
          disabled={scopedProfiles.length === 0 || switching}
        >
          <SelectTrigger
            id={selectId}
            className="w-full min-w-0 sm:flex-1"
            aria-label={`${device.name || device.deviceId} 切换配置档`}
          >
            <SelectValue placeholder={scopedProfiles.length === 0 ? "暂无可选配置档" : "选择配置档"} />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {scopedProfiles.map((profile) => (
                <SelectItem key={profile.id} value={profile.id}>
                  {profile.scope === "device" ? `${profile.name}（设备私有）` : profile.name}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </CardFooter>
    </Card>
  );
}

export function ModelsDevicesPanel() {
  const profilesQuery = useModelsProfiles();
  const devicesQuery = useModelsDevices();
  const selectProfile = useSetModelsActiveProfile();

  const profiles = profilesQuery.data?.items ?? [];
  const devices = devicesQuery.data?.items ?? [];
  const forbidden =
    isModelsForbiddenError(profilesQuery.error) || isModelsForbiddenError(devicesQuery.error);
  const firstError = devicesQuery.error ?? profilesQuery.error;

  const handleSelect = (device: ModelsDevice, profileId: string | null) => {
    if (!profileId || profileId === device.activeProfileId) return;
    selectProfile.mutate(
      { deviceId: device.deviceId, profileId },
      {
        onSuccess: () => {
          toast.success(`已为「${device.name || device.deviceId}」切换配置档`);
        },
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  let content: ReactNode;
  if ((devicesQuery.isPending && devices.length === 0) || (profilesQuery.isPending && profiles.length === 0)) {
    content = <ModelsCardsSkeleton label="模型设备加载中" />;
  } else if (forbidden) {
    content = (
      <ModelsPermissionDenied
        onRetry={() => {
          void profilesQuery.refetch();
          void devicesQuery.refetch();
        }}
      />
    );
  } else if (devicesQuery.isError || profilesQuery.isError) {
    content = (
      <ModelsPanelError
        title="模型设备暂时无法加载"
        error={firstError}
        onRetry={() => {
          void profilesQuery.refetch();
          void devicesQuery.refetch();
        }}
      />
    );
  } else if (devices.length === 0) {
    content = (
      <EmptyState
        icon={<MonitorSmartphoneIcon />}
        title="还没有模型设备"
        description={
          <>
            在设备端运行 <code className="font-mono">hive models devices register</code>{" "}
            注册设备；设备上线后会出现在这里，并可在这里为它选择模型配置档。
          </>
        }
      />
    );
  } else {
    content = (
      <>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-sm text-muted-foreground" aria-live="polite">
            共 {devices.length} 台设备 ·{" "}
            {devices.filter((device) => device.online).length} 台在线
          </p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void profilesQuery.refetch();
              void devicesQuery.refetch();
            }}
            disabled={devicesQuery.isFetching || profilesQuery.isFetching}
          >
            {devicesQuery.isFetching || profilesQuery.isFetching ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCcwIcon data-icon="inline-start" />
            )}
            刷新
          </Button>
        </div>
        <div className="grid gap-3 lg:grid-cols-2">
          {devices.map((device) => (
            <DeviceCard
              key={device.deviceId}
              device={device}
              profiles={profiles}
              switching={selectProfile.isPending}
              onSelectProfile={handleSelect}
            />
          ))}
        </div>
      </>
    );
  }

  return <>{content}</>;
}
