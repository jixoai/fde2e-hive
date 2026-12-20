// FDE2E Hive web —— Token API 授权码设备详情弹窗（设备列表 + 逐设备解绑确认）
import { useState } from "react";
import { MonitorSmartphoneIcon, RefreshCcwIcon } from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Spinner } from "@/components/ui/spinner";
import { ApiError, type TokenAPICode, type TokenAPIDevice } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";

import { useTokenApiCodeDetail, useUnbindTokenApiDevice } from "./token-api-hooks";

export function TokenApiDevicesDialog({
  code,
  onOpenChange,
}: {
  code: TokenAPICode | null;
  onOpenChange: (open: boolean) => void;
}) {
  const detailQuery = useTokenApiCodeDetail(code?.id ?? null);
  const unbind = useUnbindTokenApiDevice();
  const [unbindTarget, setUnbindTarget] = useState<TokenAPIDevice | null>(null);

  const detail = detailQuery.data?.code ?? code;
  const devices = detail?.devices ?? [];
  const pending = unbind.isPending;

  return (
    <>
      <Dialog
        open={code !== null}
        onOpenChange={(next) => {
          if (!next) {
            setUnbindTarget(null);
          }
          onOpenChange(next);
        }}
      >
        <DialogContent className="max-h-[90vh] w-[calc(100vw-2rem)] overflow-y-auto sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>设备详情 · {code?.name ?? ""}</DialogTitle>
            <DialogDescription>{code?.codeMasked ?? ""}</DialogDescription>
          </DialogHeader>

          {detail ? (
            <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
              <span>{`设备席位 ${detail.deviceCount}/${detail.maxDevices}`}</span>
              <span aria-hidden>·</span>
              <span>{`在线 ${detail.onlineCount}`}</span>
              {detailQuery.isFetching ? (
                <Spinner aria-label="刷新设备详情" />
              ) : (
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() => void detailQuery.refetch()}
                >
                  <RefreshCcwIcon data-icon="inline-start" />
                  刷新
                </Button>
              )}
            </div>
          ) : null}

          {detailQuery.isPending && code ? (
            <div
              role="status"
              aria-label="设备详情加载中"
              className="flex items-center gap-2 text-sm text-muted-foreground"
            >
              <Spinner />
              加载设备…
            </div>
          ) : detailQuery.isError ? (
            <ErrorState
              title="设备详情暂时无法加载"
              message={errorMessage(detailQuery.error)}
              code={detailQuery.error instanceof ApiError ? detailQuery.error.code : null}
              onRetry={() => void detailQuery.refetch()}
            />
          ) : devices.length === 0 ? (
            <EmptyState
              icon={<MonitorSmartphoneIcon />}
              title="还没有绑定设备"
              description="Token API 客户端使用授权码登录后会在这里出现，并占用一个设备席位。"
            />
          ) : (
            <div className="flex flex-col gap-2">
              {devices.map((device) => (
                <div
                  key={device.deviceId}
                  className="flex flex-col gap-1.5 rounded-lg border border-border p-2.5"
                >
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="flex flex-wrap items-center gap-1.5">
                        <span className="text-sm font-medium text-foreground">
                          {device.name || device.deviceId}
                        </span>
                        <StatusBadge
                          tone={device.online ? "success" : "neutral"}
                          label={device.online ? "在线" : "离线"}
                        />
                      </span>
                      <span className="font-mono text-xs break-all text-muted-foreground">
                        {device.deviceId}
                      </span>
                    </div>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => setUnbindTarget(device)}
                    >
                      解绑设备
                    </Button>
                  </div>
                  <div className="flex flex-wrap gap-x-3 gap-y-0.5 text-xs text-muted-foreground">
                    <span>{`${device.platform || "未知平台"} · ${device.appVersion || "未知版本"}`}</span>
                    <span>
                      {device.lastSeenAt
                        ? `最近在线：${formatDateTime(device.lastSeenAt)}`
                        : "从未在线"}
                    </span>
                  </div>
                </div>
              ))}
            </div>
          )}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              关闭
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDestructive
        open={unbindTarget !== null}
        onOpenChange={(next) => {
          if (!next) setUnbindTarget(null);
        }}
        title="解绑设备？"
        description={
          <>
            将解绑设备「{unbindTarget?.name || unbindTarget?.deviceId || ""}」与授权码「
            {code?.name ?? ""}」的绑定，该设备将立即断开并释放席位；重新使用授权码登录并绑定即可再次使用。此操作不可撤销。
          </>
        }
        confirmLabel="解绑设备"
        pending={pending}
        onConfirm={() => {
          const target = unbindTarget;
          if (!target || !code) return;
          unbind.mutate(
            { codeId: code.id, deviceId: target.deviceId },
            {
              onSuccess: () => {
                toast.success(`已解绑设备「${target.name || target.deviceId}」`);
                setUnbindTarget(null);
              },
              onError: (error) => toast.error(errorMessage(error)),
            },
          );
        }}
      />
    </>
  );
}
