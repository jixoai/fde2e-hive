// FDE2E Hive web —— 账号带宽池（总额度 / 固定预留 / 弹性池 / TURN / 空闲 + 调整 TURN）
//
// 池子模型（与后端 internal/bandwidth 同口径）：
//   共享池 = 总额度 − TURN 预留 − Σ固定预留；弹性接入点不占额度，按权重分共享池。
// 数值单一信源：`GET /api/endpoints/bandwidth`（新鲜）与 `GET /api/endpoints/options`（基线）；
// 两者都是服务端真实数据，不硬编码任何数字。
//
// 「无数据 = 0」与「取数失败」视觉可分：失败给就地重试，不用破折号含混。
// 空闲＝共享池里当前没有弹性份额认领的部分；列表分页无法汇总时明确显示「随弹性接入点变化」。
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
  poolFromBandwidth,
  poolFromOptions,
  poolIdleKbps,
  type BandwidthPool,
} from "@/lib/endpoints";
import { useUpdateEndpointBandwidth } from "@/lib/hooks";
import { BandwidthPoolBar } from "@/routes/endpoints/endpoint-bandwidth";

function PoolCard({
  title,
  value,
  caption,
  emphasis,
}: {
  title: string;
  value: string;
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
          {value}
        </span>
        <span className="text-xs text-muted-foreground">{caption}</span>
      </CardContent>
    </Card>
  );
}

function PoolSkeleton() {
  return (
    <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-5" role="status" aria-label="带宽池加载中">
      {Array.from({ length: 5 }, (_, index) => (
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
  claimedElasticKbps = null,
}: {
  options: EndpointsOptions | undefined;
  bandwidth: EndpointBandwidth | undefined;
  pending: boolean;
  error: unknown;
  onRetry: () => void;
  /** 全部生效弹性接入点的份额之和；列表分页无法汇总时传 null。 */
  claimedElasticKbps?: number | null;
}) {
  const [turnOpen, setTurnOpen] = useState(false);
  const pool: BandwidthPool | null = bandwidth
    ? poolFromBandwidth(bandwidth)
    : options
      ? poolFromOptions(options)
      : null;

  if (error && !pool) {
    return (
      <ErrorState
        title="账号带宽池暂时无法加载"
        message="池子是创建与调整带宽的硬约束；读数失败时不要盲目提交。"
        hint="重试只重新读取额度，不会修改现有接入点。"
        code={error instanceof ApiError ? error.code : null}
        onRetry={onRetry}
      />
    );
  }
  if (pending && !pool) return <PoolSkeleton />;
  if (!pool) return null;

  const idle = poolIdleKbps(pool, claimedElasticKbps);
  const plannedPercent =
    pool.limitKbps > 0
      ? Math.min(100, Math.round((pool.committedKbps / pool.limitKbps) * 100))
      : 0;

  return (
    <section aria-label="账号带宽池" className="flex flex-col gap-3">
      <div className="grid gap-3 max-sm:hidden sm:grid-cols-2 xl:grid-cols-5">
        <PoolCard
          title="总额度"
          value={formatBandwidth(pool.limitKbps)}
          caption="账号带宽池上限，接入点与 TURN 共用"
        />
        <PoolCard
          title="固定预留"
          value={formatBandwidth(pool.fixedKbps)}
          caption="固定带宽接入点独占；弹性接入点不占额度"
        />
        <PoolCard
          title="弹性池"
          value={formatBandwidth(pool.elasticPoolKbps)}
          caption={
            pool.elasticWeightTotal > 0
              ? `权重和 ${pool.elasticWeightTotal} 共享；份额随接入点变化`
              : "暂无弹性接入点，整池可共享"
          }
        />
        <PoolCard
          title="TURN 预留"
          value={formatBandwidth(pool.turnKbps)}
          caption="预留给 WebRTC 通话，可在本页调整"
        />
        <PoolCard
          title="空闲"
          value={idle === null ? "—" : formatBandwidth(idle)}
          emphasis={idle === 0}
          caption={
            idle === null
              ? "列表分页时不汇总弹性份额"
              : idle === 0
                ? "共享池已被弹性份额占满"
                : "池内暂未被弹性份额认领的部分"
          }
        />
      </div>

      <div className="flex flex-col gap-2">
        {/* 390：卡片带会占满首屏，改成一行关键读数（数值仍来自同一快照）。 */}
        <dl className="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-sm sm:hidden">
          <div className="flex items-baseline gap-1">
            <dt className="text-muted-foreground">额度</dt>
            <dd className="font-semibold tabular-nums">{formatBandwidth(pool.limitKbps)}</dd>
          </div>
          <div className="flex items-baseline gap-1">
            <dt className="text-muted-foreground">固定</dt>
            <dd className="font-semibold tabular-nums">{formatBandwidth(pool.fixedKbps)}</dd>
          </div>
          <div className="flex items-baseline gap-1">
            <dt className="text-muted-foreground">弹性池</dt>
            <dd className="font-semibold tabular-nums">
              {formatBandwidth(pool.elasticPoolKbps)}
            </dd>
          </div>
          <div className="flex items-baseline gap-1">
            <dt className="text-muted-foreground">TURN</dt>
            <dd className="font-semibold tabular-nums">{formatBandwidth(pool.turnKbps)}</dd>
          </div>
          <div className="flex items-baseline gap-1">
            <dt className="text-muted-foreground">空闲</dt>
            <dd className="font-semibold tabular-nums">
              {idle === null ? "—" : formatBandwidth(idle)}
            </dd>
          </div>
        </dl>

        <BandwidthPoolBar pool={pool} claimedElasticKbps={claimedElasticKbps} />

        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-sm text-muted-foreground">
            已规划 {formatBandwidth(pool.committedKbps)} / {formatBandwidth(pool.limitKbps)}（
            {plannedPercent}%）
          </span>
          <Button variant="outline" size="sm" onClick={() => setTurnOpen(true)}>
            <SlidersHorizontalIcon data-icon="inline-start" />
            调整 TURN 预留
          </Button>
        </div>
        <Progress
          value={plannedPercent}
          aria-label="固定预留与 TURN 预留占用比例"
          aria-valuetext={`${plannedPercent}%`}
        />
        {pool.overCommitted ? (
          <Alert variant="destructive">
            <AlertTitle>固定预留与 TURN 已超过账号额度</AlertTitle>
            <AlertDescription>
              固定 {formatBandwidth(pool.fixedKbps)} + TURN {formatBandwidth(pool.turnKbps)} 超过总额度{" "}
              {formatBandwidth(pool.limitKbps)}。请先降低固定带宽或调小 TURN 预留，否则新建与提高带宽都会失败。
            </AlertDescription>
          </Alert>
        ) : null}
        {error ? (
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <RefreshCcwIcon aria-hidden="true" />
            最新池子读数读取失败，显示的是最近一次成功读数。
            <Button variant="ghost" size="xs" onClick={onRetry}>
              重试
            </Button>
          </div>
        ) : null}
      </div>

      <TurnReservationDialog
        open={turnOpen}
        onOpenChange={setTurnOpen}
        pool={pool}
        onSaved={() => onRetry()}
      />
    </section>
  );
}

function TurnReservationDialog({
  open,
  onOpenChange,
  pool,
  onSaved,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  pool: BandwidthPool;
  onSaved: () => void;
}) {
  const update = useUpdateEndpointBandwidth();
  const maxKbps = maxTurnKbps(pool);
  const [valueKbps, setValueKbps] = useState(pool.turnKbps);
  const [mbpsInput, setMbpsInput] = useState(String(kbpsToMbps(pool.turnKbps)));
  const [serverError, setServerError] = useState<unknown>(null);

  useEffect(() => {
    if (!open) return;
    setValueKbps(Math.min(pool.turnKbps, maxKbps));
    setMbpsInput(String(kbpsToMbps(Math.min(pool.turnKbps, maxKbps))));
    setServerError(null);
  }, [open, pool.turnKbps, maxKbps]);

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

  const poolAfter = useMemo(
    () => Math.max(0, pool.limitKbps - pool.fixedKbps - valueKbps),
    [pool.limitKbps, pool.fixedKbps, valueKbps],
  );

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>调整 TURN 预留</DialogTitle>
          <DialogDescription>
            TURN 预留从账号带宽池中划走，供 WebRTC 视频通话使用。预留越小，弹性池越大；固定预留不受影响。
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
              上限 {formatBandwidth(maxKbps)}（总额度 − 固定预留）；当前预留{" "}
              {formatBandwidth(pool.turnKbps)}。保存后弹性池 {formatBandwidth(pool.elasticPoolKbps)} →{" "}
              {formatBandwidth(poolAfter)}。
            </FieldDescription>
            {over ? (
              <FieldError>
                超出可设置上限：先降低固定带宽，或把预留调小到 {formatBandwidth(maxKbps)} 以内。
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
