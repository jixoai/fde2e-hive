// FDE2E Hive web —— 带宽分配组件族（固定 / 弹性共享池）
//
// 单一模型（与后端 internal/bandwidth 同口径）：
//   pool   = 账号总额度
//   shared = max(0, pool − TURN 预留 − Σ固定预留)
//   share  = shared × weight ÷ Σ(生效弹性权重)      // 整数截断
//
// 组件分工：
// - `BandwidthPoolBar`   池子分段视图（固定预留 / 弹性已共享 / 空闲 / TURN）+ 图例；
// - `BandwidthModePicker` 固定/弹性的人话二选一（含各自当前数值）；
// - `FixedBandwidthField` 固定带宽滑块 + 数字输入 + 可预留校验；
// - `ElasticWeightField`  弹性权重 1–max + 实时份额预估；
// - `BandwidthBadge`      列表/详情读数（固定 4 Mbps / 弹性 ×2 · 当前约 5.3 Mbps）；
// - `BandwidthImpactPreview` 保存前影响预览（池子变化 + 本人带宽 before → after）。
//
// 纪律：全部官方件（Field/RadioGroup/Slider/Input/Badge/Alert）组合；数值来自
// `lib/endpoints.ts` 纯函数；颜色只用语义令牌，无 hex / 渐变 / 彩色阴影。
import { useEffect, useState } from "react";
import { InfoIcon } from "lucide-react";

import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Field, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Slider } from "@/components/ui/slider";
import type { Endpoint, EndpointBandwidthMode, EndpointsOptions } from "@/lib/api";
import {
  BANDWIDTH_MODE_OPTIONS,
  bandwidthImpact,
  endpointBandwidthText,
  formatBandwidth,
  kbpsToMbps,
  mbpsToKbps,
  poolIdleKbps,
  projectedElasticShare,
  weightIssue,
  type BandwidthPool,
} from "@/lib/endpoints";
import { cn } from "@/lib/utils";

/** 米/千进制换算的输入框（允许用户中途键入 `0.`，失焦前不强行规范化）。 */
function useMbpsInput(valueKbps: number, onCommit: (kbps: number) => void) {
  const [text, setText] = useState(String(kbpsToMbps(valueKbps)));

  useEffect(() => {
    setText(String(kbpsToMbps(valueKbps)));
  }, [valueKbps]);

  const change = (raw: string) => {
    setText(raw);
    const parsed = Number.parseFloat(raw);
    if (!Number.isFinite(parsed) || parsed < 0) return;
    onCommit(mbpsToKbps(parsed));
  };

  /* 越界/非法输入被父层 clamp 后，生效值可能没变化（effect 不触发）；失焦时把文本
     拉回真实生效值，避免「界面显示 0.5、实际提交 1 Mbps」的静默不一致。 */
  const normalize = () => setText(String(kbpsToMbps(valueKbps)));

  return { text, change, normalize };
}

// ---------------------------------------------------------------------------
// 池子分段视图
// ---------------------------------------------------------------------------

type PoolSegment = {
  key: "fixed" | "elastic" | "idle" | "turn";
  label: string;
  kbps: number;
  /** 语义令牌色块（颜色本体在 glass.css 的语义族） */
  swatch: string;
};

export function BandwidthPoolBar({
  pool,
  claimedElasticKbps,
  className,
}: {
  pool: BandwidthPool;
  /** 全部生效弹性接入点份额之和；unknown（列表分页）传 null。 */
  claimedElasticKbps: number | null;
  className?: string;
}) {
  const idle = poolIdleKbps(pool, claimedElasticKbps);
  const claimed =
    claimedElasticKbps === null
      ? null
      : Math.min(pool.elasticPoolKbps, Math.max(0, claimedElasticKbps));

  const segments: PoolSegment[] = [
    { key: "fixed", label: "固定预留", kbps: pool.fixedKbps, swatch: "bg-primary" },
    {
      key: "elastic",
      label: claimed === null ? "弹性池" : "弹性已共享",
      kbps: claimed ?? pool.elasticPoolKbps,
      swatch: "bg-info",
    },
  ];
  if (idle !== null) {
    segments.push({ key: "idle", label: "空闲", kbps: idle, swatch: "bg-muted-foreground/30" });
  }
  segments.push({ key: "turn", label: "TURN 预留", kbps: pool.turnKbps, swatch: "bg-warning" });

  const total = segments.reduce((sum, segment) => sum + Math.max(0, segment.kbps), 0);
  const scale = Math.max(total, pool.limitKbps, 1);

  return (
    <div className={cn("flex flex-col gap-2", className)}>
      <div aria-hidden="true" className="flex h-2 w-full overflow-hidden rounded-full bg-muted">
        {segments.map((segment) =>
          segment.kbps > 0 ? (
            <span
              key={segment.key}
              data-segment={segment.key}
              className={cn("h-full", segment.swatch)}
              style={{ width: `${(segment.kbps / scale) * 100}%` }}
            />
          ) : null,
        )}
      </div>
      <ul className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
        {segments.map((segment) => (
          <li key={segment.key} className="flex items-center gap-1.5">
            <span aria-hidden="true" className={cn("size-2 rounded-full", segment.swatch)} />
            <span>{segment.label}</span>
            <span className="font-medium tabular-nums text-foreground">
              {formatBandwidth(segment.kbps)}
            </span>
          </li>
        ))}
        {idle === null ? (
          <li className="flex items-center gap-1.5">
            <span aria-hidden="true" className="size-2 rounded-full bg-muted-foreground/30" />
            <span>空闲</span>
            <span className="text-foreground">随弹性接入点变化</span>
          </li>
        ) : null}
      </ul>
    </div>
  );
}

// ---------------------------------------------------------------------------
// 读数徽章
// ---------------------------------------------------------------------------

export function BandwidthBadge({
  endpoint,
  compact = false,
}: {
  endpoint: Endpoint;
  /** 窄列（表格 1024）只用「固定 4 Mbps / 弹性 ×2」，完整读数放 title。 */
  compact?: boolean;
}) {
  const elastic = endpoint.bandwidthMode === "elastic";
  const label = compact
    ? elastic
      ? `弹性 ×${endpoint.bandwidthWeight}`
      : `固定 ${formatBandwidth(endpoint.bandwidthKbps)}`
    : endpointBandwidthText(endpoint);
  return (
    <StatusBadge
      tone={elastic ? "info" : "neutral"}
      label={label}
      description={
        elastic
          ? "弹性带宽：不占固定额度，按权重共享剩余池；份额随其它弹性接入点变化，frpc 重连后按新份额限速。"
          : "固定带宽：从账号额度里预留，不随其它接入点变化。"
      }
    />
  );
}

// ---------------------------------------------------------------------------
// 模式选择
// ---------------------------------------------------------------------------

export function BandwidthModePicker({
  value,
  onChange,
  options,
  pool,
  fixedKbps,
  weight,
  replacingWeight,
  availableModes,
  idPrefix = "endpoint-bandwidth-mode",
}: {
  value: EndpointBandwidthMode;
  onChange: (mode: EndpointBandwidthMode) => void;
  options: EndpointsOptions;
  pool: BandwidthPool;
  /** 当前草稿的固定值（渲染固定模式的人话说明） */
  fixedKbps: number;
  /** 当前草稿的权重（渲染弹性模式的份额预估） */
  weight: number;
  replacingWeight?: number | null;
  availableModes?: EndpointBandwidthMode[];
  idPrefix?: string;
}) {
  const modes = availableModes ?? options.bandwidthModes ?? ["fixed", "elastic"];
  const share = projectedElasticShare(pool, weight, { replacingWeight });

  const hint: Record<EndpointBandwidthMode, string> = {
    fixed: `当前可固定预留 ${formatBandwidth(pool.availableKbps)}；固定后从池里划走 ${formatBandwidth(
      fixedKbps,
    )}。`,
    elastic: `当前共享池 ${formatBandwidth(pool.elasticPoolKbps)}、权重和 ${
      pool.elasticWeightTotal
    }；按权重 ×${weight} 预计约 ${formatBandwidth(share)}。`,
  };

  return (
    <FieldSet>
      <FieldLegend variant="label">带宽分配</FieldLegend>
      <FieldDescription>
        两种写法共享同一个账号池：固定预留先划走，剩下的进弹性池按权重分配。
      </FieldDescription>
      <RadioGroup
        value={value}
        onValueChange={(next) => onChange(next as EndpointBandwidthMode)}
        className="gap-2"
      >
        {BANDWIDTH_MODE_OPTIONS.filter((option) => modes.includes(option.value)).map((option) => (
          <Field
            key={option.value}
            orientation="horizontal"
            className="items-start gap-3 rounded-lg border bg-muted/30 p-3 transition-colors has-data-[state=checked]:bg-muted/60"
          >
            <RadioGroupItem
              id={`${idPrefix}-${option.value}`}
              value={option.value}
              className="mt-0.5"
            />
            <FieldLabel
              htmlFor={`${idPrefix}-${option.value}`}
              className="flex min-w-0 flex-1 flex-col items-start gap-0.5 font-normal"
            >
              <span className="font-medium">{option.label}</span>
              <span className="text-sm text-muted-foreground">{option.summary}</span>
              <span className="text-xs text-muted-foreground">{option.detail}</span>
              <span className="text-xs text-foreground">{hint[option.value]}</span>
            </FieldLabel>
          </Field>
        ))}
      </RadioGroup>
    </FieldSet>
  );
}

// ---------------------------------------------------------------------------
// 固定带宽
// ---------------------------------------------------------------------------

export function FixedBandwidthField({
  id = "endpoint-fixed-bandwidth",
  valueKbps,
  onChange,
  options,
  pool,
  maxKbps,
  invalid = true,
}: {
  id?: string;
  valueKbps: number;
  onChange: (kbps: number) => void;
  options: EndpointsOptions;
  pool: BandwidthPool;
  /** 本场景允许的上限（编辑时可含本接入点已占用的部分）。 */
  maxKbps: number;
  invalid?: boolean;
}) {
  const sliderMax = Math.max(maxKbps, options.minBandwidthKbps, 1);
  const clamped = Math.min(Math.max(valueKbps, options.minBandwidthKbps), sliderMax);
  const input = useMbpsInput(valueKbps, (kbps) => {
    onChange(Math.min(Math.max(kbps, options.minBandwidthKbps), sliderMax));
  });
  const issue = valueKbps > maxKbps ? "超过本场景可预留的带宽" : bandwidthPreparation(valueKbps, options);

  return (
    <Field data-invalid={issue && invalid ? true : undefined}>
      <FieldLabel htmlFor={id}>固定预留带宽</FieldLabel>
      <div className="flex flex-col gap-3">
        <Slider
          value={[clamped]}
          min={options.minBandwidthKbps}
          max={sliderMax}
          step={100}
          aria-label="固定预留带宽滑块"
          onValueChange={(next) => {
            const kbps = Array.isArray(next) ? Number(next[0]) : Number(next);
            onChange(Math.min(Math.max(kbps, options.minBandwidthKbps), sliderMax));
          }}
        />
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-lg font-semibold tabular-nums">{formatBandwidth(valueKbps)}</span>
          <Input
            id={id}
            inputMode="decimal"
            className="w-28 font-mono"
            aria-label="固定预留带宽（Mbps）"
            aria-invalid={issue && invalid ? true : undefined}
            value={input.text}
            onChange={(event) => input.change(event.target.value)}
            onBlur={input.normalize}
          />
          <span className="text-sm text-muted-foreground">Mbps</span>
        </div>
        <FieldDescription>
          单接入点 {formatBandwidth(options.minBandwidthKbps)}–{formatBandwidth(options.maxBandwidthKbps)}
          ；本次可固定预留 {formatBandwidth(maxKbps)}。固定预留直接从额度划走，弹性池（当前{" "}
          {formatBandwidth(pool.elasticPoolKbps)}）相应变小。
        </FieldDescription>
      </div>
      {issue && invalid ? <FieldError>{issue}</FieldError> : null}
    </Field>
  );
}

/** 固定带宽的字段级校验：只在本上限内判上下限（可预留余量由 maxKbps 承担）。 */
function bandwidthPreparation(kbps: number, options: EndpointsOptions): string | null {
  if (!Number.isInteger(kbps)) return "带宽须为整数 kbps";
  if (kbps < options.minBandwidthKbps) {
    return `不能低于单接入点下限 ${formatBandwidth(options.minBandwidthKbps)}`;
  }
  if (kbps > options.maxBandwidthKbps) {
    return `不能高于单接入点上限 ${formatBandwidth(options.maxBandwidthKbps)}`;
  }
  return null;
}

// ---------------------------------------------------------------------------
// 弹性权重
// ---------------------------------------------------------------------------

export function ElasticWeightField({
  id = "endpoint-elastic-weight",
  weight,
  onChange,
  options,
  pool,
  replacingWeight,
}: {
  id?: string;
  weight: number;
  onChange: (weight: number) => void;
  options: EndpointsOptions;
  pool: BandwidthPool;
  /** 编辑已有弹性接入点时传它的原权重（池与权重和里先把自己撤出）。 */
  replacingWeight?: number | null;
}) {
  const maxWeight = options.maxBandwidthWeight ?? 100;
  const clamped = Math.min(Math.max(weight, 1), maxWeight);
  const share = projectedElasticShare(pool, clamped, { replacingWeight });
  const baseWeightTotal = Math.max(0, pool.elasticWeightTotal - (replacingWeight ?? 0));
  const issue = weightIssue(weight, options);

  return (
    <Field data-invalid={issue ? true : undefined}>
      <FieldLabel htmlFor={id}>弹性权重</FieldLabel>
      <div className="flex flex-col gap-3">
        <Slider
          value={[clamped]}
          min={1}
          max={Math.max(maxWeight, 1)}
          step={1}
          aria-label="弹性权重滑块"
          onValueChange={(next) => {
            const value = Array.isArray(next) ? Number(next[0]) : Number(next);
            onChange(Math.min(Math.max(Math.round(value), 1), maxWeight));
          }}
        />
        <div className="flex flex-wrap items-center gap-2">
          <Input
            id={id}
            inputMode="numeric"
            className="w-20 font-mono"
            aria-label="弹性权重"
            aria-invalid={issue ? true : undefined}
            value={String(clamped)}
            onChange={(event) => {
              const parsed = Number.parseInt(event.target.value, 10);
              if (!Number.isFinite(parsed)) return;
              onChange(Math.min(Math.max(parsed, 1), maxWeight));
            }}
          />
          <span className="text-sm text-muted-foreground">
            ×（1–{maxWeight}）
          </span>
          <span className="ml-auto text-sm">
            预计份额{" "}
            <span className="font-semibold tabular-nums">{formatBandwidth(share)}</span>
          </span>
        </div>
        <FieldDescription>
          共享池 {formatBandwidth(pool.elasticPoolKbps)}，其它弹性接入点权重和 {baseWeightTotal}；
          份额 = 池 × {clamped} ÷（{baseWeightTotal} + {clamped}）。权重越大分得越多，不保证最低带宽。
        </FieldDescription>
      </div>
      {issue ? <FieldError>{issue}</FieldError> : null}
    </Field>
  );
}

// ---------------------------------------------------------------------------
// 保存前影响预览
// ---------------------------------------------------------------------------

export function BandwidthImpactPreview({
  pool,
  next,
  current,
}: {
  pool: BandwidthPool;
  next: { mode: EndpointBandwidthMode; fixedKbps: number; weight: number };
  /** 编辑时传当前分配（先把自己撤出池子再看新方案）。 */
  current?: { mode: EndpointBandwidthMode; fixedKbps: number; weight: number } | null;
}) {
  const impact = bandwidthImpact(pool, next, current);
  const fixedDelta =
    impact.fixedDeltaKbps === 0
      ? "不变"
      : impact.fixedDeltaKbps > 0
        ? `+${formatBandwidth(impact.fixedDeltaKbps)}`
        : `−${formatBandwidth(Math.abs(impact.fixedDeltaKbps))}`;

  return (
    <div className="flex flex-col gap-2 rounded-lg bg-muted/40 p-3">
      <span className="text-sm font-medium">保存后影响</span>
      <dl className="grid gap-x-4 gap-y-1 text-sm sm:grid-cols-[7rem_minmax(0,1fr)]">
        <dt className="text-muted-foreground">固定预留</dt>
        <dd className="tabular-nums">
          {fixedDelta}；共享池 {formatBandwidth(pool.elasticPoolKbps)} →{" "}
          {formatBandwidth(impact.poolAfterKbps)}
        </dd>
        <dt className="text-muted-foreground">本接入点带宽</dt>
        <dd className="tabular-nums">
          {impact.effectiveBeforeKbps !== null
            ? `${formatBandwidth(impact.effectiveBeforeKbps)} → `
            : ""}
          {formatBandwidth(impact.effectiveKbps)}
          {next.mode === "elastic" ? "（按当前权重和估算）" : ""}
        </dd>
      </dl>
      {next.mode === "elastic" ? (
        <p className="flex items-start gap-2 text-xs text-muted-foreground">
          <InfoIcon className="mt-0.5" aria-hidden="true" />
          弹性份额随其它接入点变化；frpc 重连后按新份额限速。
        </p>
      ) : null}
    </div>
  );
}

/** 详情里的「池子告警」：额度被调小后固定 + TURN 超额时的就地说明。 */
export function BandwidthOverCommittedAlert({ pool }: { pool: BandwidthPool }) {
  if (!pool.overCommitted) return null;
  return (
    <Alert variant="destructive">
      <AlertTitle>固定预留与 TURN 已超过账号额度</AlertTitle>
      <AlertDescription>
        固定 {formatBandwidth(pool.fixedKbps)} + TURN {formatBandwidth(pool.turnKbps)} 超过总额度{" "}
        {formatBandwidth(pool.limitKbps)}。降低固定带宽或调小 TURN 预留后，弹性池才会恢复。
      </AlertDescription>
    </Alert>
  );
}
