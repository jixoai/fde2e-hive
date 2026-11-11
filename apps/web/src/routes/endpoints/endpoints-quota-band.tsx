// FDE2E Hive web —— 接入点配额带（额度 / 已分配 / 剩余 / TURN 预留 + 调整入口）
//
// 数值单一信源：`GET /api/endpoints/bandwidth`（新鲜）与 `GET /api/endpoints/options`
// （基线/上限规则）；两者都是服务端真实数据，不硬编码任何数字。
// 「无数据 = 0」与「取数失败」视觉可分：失败给就地重试，不用破折号含混。
import { useEffect, useMemo, useState } from "react";
import { RefreshCcwIcon, SlidersHorizontalIcon } from "lucide-react";

import { ErrorState } from "@/components/blocks/error-state";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { Slider } from "@/components/ui/slider";
import { Spinner } from "@/components/ui/spinner";
import type { EndpointBandwidth, EndpointsOptions } from "@/lib/api";
import { ApiError } from "@/lib/api";
import {
  endpointErrorInfo,
  formatBandwidth,
  kbpsToMbps,
  maxTurnKbps,
  mbpsToKbps,
  quotaFromBandwidth,
  quotaFromOptions,
  type BandwidthQuota,
} from "@/lib/endpoints";
import { useUpdateEndpointBandwidth } from "@/lib/hooks";

function QuotaCard({
  title,
  valueKbps,
  caption,
  emphasis,
}: {
  title: string;
  valueKbps: number;
  caption: string;
  emphasis?: boolean;
}) {
  return (
    <Card size="sm">
      <CardHeader>
        <CardDescription>{title}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-1">
        <span
          className={
            emphasis
              ? "text-2xl font-semibold tabular-nums text-warning"
              : "text-2xl font-semibold tabular-nums"
          }
        >
          {formatBandwidth(valueKbps)}
        </span>
        <span className="text-xs text-muted-foreground">{caption}</span>
      </CardContent>
    </Card>
  );
}

function QuotaSkeleton() {
  return (
    <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4" role="status" aria-label="配额加载中">
      {Array.from({ length: 4 }, (_, index) => (
        <Card size="sm" key={index}>
          <CardHeader>
            <Skeleton className="h-3 w-20" />
          </CardHeader>
          <CardContent className="flex flex-col gap-2">
            <Skeleton className="h-8 w-24" />
            <Skeleton className="h-3 w-36" />
          </CardContent>
        </Card>
      ))}
    </div>
  );
}

export function EndpointsQuotaBand({
  options,
  bandwidth,
  pending,
  error,
  onRetry,
}: {
  options: EndpointsOptions | undefined;
  bandwidth: EndpointBandwidth | undefined;
  pending: boolean;
  error: unknown;
  onRetry: () => void;
}) {
  const [turnOpen, setTurnOpen] = useState(false);
  const quota: BandwidthQuota | null = bandwidth
    ? quotaFromBandwidth(bandwidth)
    : options
      ? quotaFromOptions(options)
      : null;

  if (error && !quota) {
    return (
      <ErrorState
        title="账号带宽额度暂时无法加载"
        message="配额是创建与调整带宽的硬约束；读数失败时不要盲目提交。"
        hint="重试只重新读取额度，不会修改现有接入点。"
        code={error instanceof ApiError ? error.code : null}
        onRetry={onRetry}
      />
    );
  }
  if (pending && !quota) return <QuotaSkeleton />;
  if (!quota) return null;

  const usedPercent =
    quota.limitKbps > 0 ? Math.min(100, Math.round((quota.usedKbps / quota.limitKbps) * 100)) : 0;

  return (
    <section aria-label="账号带宽额度" className="flex flex-col gap-3">
      <div className="grid gap-3 max-sm:hidden sm:grid-cols-2 xl:grid-cols-4">
        <QuotaCard
          title="账号总额度"
          valueKbps={quota.limitKbps}
          caption="账号带宽池上限，所有接入点与 TURN 共用"
        />
        <QuotaCard
          title="已分配给接入点"
          valueKbps={quota.allocatedKbps}
          caption="仅统计生效中的接入点"
        />
        <QuotaCard
          title="剩余可分配"
          valueKbps={quota.availableKbps}
          emphasis={quota.availableKbps === 0}
          caption={
            quota.availableKbps === 0
              ? "已无余量：创建前先降低其它接入点或 TURN 预留"
              : "新建或提高带宽时可用的余量"
          }
        />
        <QuotaCard
          title="TURN 预留"
          valueKbps={quota.turnKbps}
          caption="预留给 WebRTC TURN 的部分，可在本页调整"
        />
      </div>

      <div className="flex flex-col gap-2">
        {/* 390：卡片带会占满首屏，改成一行关键读数（数值仍来自同一快照）。 */}
        <dl className="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-sm sm:hidden">
          <div className="flex items-baseline gap-1">
            <dt className="text-muted-foreground">额度</dt>
            <dd className="font-semibold tabular-nums">{formatBandwidth(quota.limitKbps)}</dd>
          </div>
          <div className="flex items-baseline gap-1">
            <dt className="text-muted-foreground">已分配</dt>
            <dd className="font-semibold tabular-nums">{formatBandwidth(quota.allocatedKbps)}</dd>
          </div>
          <div className="flex items-baseline gap-1">
            <dt className="text-muted-foreground">剩余</dt>
            <dd className="font-semibold tabular-nums">{formatBandwidth(quota.availableKbps)}</dd>
          </div>
          <div className="flex items-baseline gap-1">
            <dt className="text-muted-foreground">TURN</dt>
            <dd className="font-semibold tabular-nums">{formatBandwidth(quota.turnKbps)}</dd>
          </div>
        </dl>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-sm text-muted-foreground">
            占用 {formatBandwidth(quota.usedKbps)} / {formatBandwidth(quota.limitKbps)}（
            {usedPercent}%）
          </span>
          <Button variant="outline" size="sm" onClick={() => setTurnOpen(true)}>
            <SlidersHorizontalIcon data-icon="inline-start" />
            调整 TURN 预留
          </Button>
        </div>
        <Progress
          value={usedPercent}
          aria-label="账号带宽占用比例"
          aria-valuetext={`${usedPercent}%`}
        />
        {quota.overCommitted ? (
          <Alert variant="destructive">
            <AlertTitle>占用已超过账号额度</AlertTitle>
            <AlertDescription>
              已分配 {formatBandwidth(quota.allocatedKbps)} + TURN 预留{" "}
              {formatBandwidth(quota.turnKbps)} 超过总额度 {formatBandwidth(quota.limitKbps)}。
              请先降低接入点带宽或调小 TURN 预留，否则新建会失败。
            </AlertDescription>
          </Alert>
        ) : null}
        {error ? (
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <RefreshCcwIcon aria-hidden="true" />
            最新配额读取失败，显示的是最近一次成功读数。
            <Button variant="ghost" size="xs" onClick={onRetry}>
              重试
            </Button>
          </div>
        ) : null}
      </div>

      <TurnReservationDialog
        open={turnOpen}
        onOpenChange={setTurnOpen}
        quota={quota}
        onSaved={() => onRetry()}
      />
    </section>
  );
}

function TurnReservationDialog({
  open,
  onOpenChange,
  quota,
  onSaved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  quota: BandwidthQuota;
  onSaved: () => void;
}) {
  const update = useUpdateEndpointBandwidth();
  const maxKbps = maxTurnKbps(quota);
  const [valueKbps, setValueKbps] = useState(quota.turnKbps);
  const [mbpsInput, setMbpsInput] = useState(String(kbpsToMbps(quota.turnKbps)));
  const [serverError, setServerError] = useState<unknown>(null);

  useEffect(() => {
    if (!open) return;
    setValueKbps(Math.min(quota.turnKbps, maxKbps));
    setMbpsInput(String(kbpsToMbps(Math.min(quota.turnKbps, maxKbps))));
    setServerError(null);
  }, [open, quota.turnKbps, maxKbps]);

  const over = valueKbps > maxKbps;
  const errorView = serverError ? endpointErrorInfo(serverError) : null;
  const sliderMax = Math.max(maxKbps, 1);

  const applyKbps = (next: number) => {
    const clamped = Math.min(Math.max(0, Math.round(next)), sliderMax);
    setValueKbps(clamped);
    setMbpsInput(String(kbpsToMbps(clamped)));
  };

  const applyMbps = (raw: string) => {
    setMbpsInput(raw);
    const parsed = Number.parseFloat(raw);
    if (!Number.isFinite(parsed) || parsed < 0) return;
    const kbps = mbpsToKbps(parsed);
    setValueKbps(Math.min(Math.max(0, kbps), sliderMax));
  };

  const submit = () => {
    setServerError(null);
    update.mutate(
      { turnBandwidthKbps: valueKbps },
      {
        onSuccess: () => {
          onOpenChange(false);
          onSaved();
        },
        onError: (error) => setServerError(error),
      },
    );
  };

  const availableForTuning = useMemo(
    () => Math.max(0, quota.limitKbps - quota.allocatedKbps),
    [quota.limitKbps, quota.allocatedKbps],
  );

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>调整 TURN 预留</DialogTitle>
          <DialogDescription>
            TURN 预留从账号带宽池中划走，供 WebRTC 视频通话使用。预留越小，可分配给接入点越多。
          </DialogDescription>
        </DialogHeader>

        <FieldGroup>
          {errorView ? (
            <Alert variant="destructive">
              <AlertTitle>{errorView.title}</AlertTitle>
              <AlertDescription>
                <p>{errorView.message}</p>
                {errorView.action ? <p className="mt-1">{errorView.action}</p> : null}
              </AlertDescription>
            </Alert>
          ) : null}

          <Field data-invalid={over ? true : undefined}>
            <FieldLabel htmlFor="turn-reservation">预留带宽（Mbps）</FieldLabel>
            <div className="flex flex-col gap-3">
              <Slider
                value={[valueKbps]}
                min={0}
                max={sliderMax}
                step={100}
                aria-label="TURN 预留带宽滑块"
                onValueChange={(next) => applyKbps(Array.isArray(next) ? Number(next[0]) : Number(next))}
              />
              <div className="flex flex-wrap items-center gap-2">
                <Input
                  id="turn-reservation"
                  inputMode="decimal"
                  className="w-28 font-mono"
                  value={mbpsInput}
                  aria-invalid={over ? true : undefined}
                  onChange={(event) => applyMbps(event.target.value)}
                />
                <span className="text-sm text-muted-foreground">Mbps</span>
                <span className="text-sm text-muted-foreground">
                  ＝ {formatBandwidth(valueKbps)}
                </span>
              </div>
            </div>
            <FieldDescription>
              上限 {formatBandwidth(availableForTuning)}（总额度 − 已分配接入点）；当前预留{" "}
              {formatBandwidth(quota.turnKbps)}。
            </FieldDescription>
            {over ? (
              <FieldError>
                超出可设置上限：先降低接入点带宽，或把预留调小到{" "}
                {formatBandwidth(maxKbps)} 以内。
              </FieldError>
            ) : null}
          </Field>
        </FieldGroup>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button onClick={submit} disabled={over || update.isPending}>
            {update.isPending ? <Spinner data-icon="inline-start" /> : null}
            保存预留
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
