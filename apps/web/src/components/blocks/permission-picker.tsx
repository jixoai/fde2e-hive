// FDE2E Hive web —— 能力/权限选择器共享组件（change hive-console-ux-v2 W2.7；Owner 需求 2026-11-11）
//
// 原始需求：/capabilities 的整套分配、/tokens 的作用域、/invite-registrations 的预置能力共享同一个
// 选择器：组头三态、搜索三合一、角色预设、风险聚合、继承/过期/不可用拦截、破坏性二次确认。
//
// 正交意图（≤5）：
//   1. 两形态布局：page（左 header slot / 中目录 / 右变更摘要）与 dialog（搜索固定顶 /
//      目录内滚 / 摘要压底，flex 不遮挡）；
//   2. 选择状态机：value（**仅可调整项**）+ 继承/过期/不可用的真实拦截与三态联动；
//   3. 搜索：名称/slug/说明即时过滤 + <mark> 高亮 + 自动展开 + 无结果清空 CTA；
//   4. 提交面：diff 驱动的保存提示（评审必修 2）、破坏性二次确认门、风险计数与 chips；
//   5. a11y：官方 Checkbox 的 aria-checked="mixed"、Collapsible 的 aria-expanded/hidden、
//      行可操作性门控（禁用项 tabindex=-1）、读屏 meta 补「不可逆」。
//
// 约定：`value` 是**可调整**选择（不含继承项）；继承项由 `items[*].state` 表达并在
// 摘要/chips 中恒显。`onChange(next)` 只回传可调整 slug，调用方直接作为 grants 提交。
// 切换主体（账号/令牌/邀请注册）时用 `key` 重新挂载，保证 savedCount 快照不串主体。

import * as React from "react";
import {
  ChevronDownIcon,
  InfoIcon,
  LockIcon,
  RotateCcwIcon,
  SaveIcon,
  SearchIcon,
  SearchXIcon,
  ShieldCheckIcon,
  SparklesIcon,
  TriangleAlertIcon,
  XIcon,
} from "lucide-react";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Label } from "@/components/ui/label";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import {
  CAPABILITY_GROUP_NAME,
  CAPABILITY_RISK_DESCRIPTION,
  CAPABILITY_RISK_LABEL,
  type CapabilityRisk,
  type CapabilityState,
} from "@/lib/capability-catalog";
import {
  PERMISSION_PRESETS,
  presetDelta,
  presetSummary,
  type PermissionPreset,
} from "@/lib/permission-presets";
import {
  appendSlugs,
  buildPermissionGroups,
  diffSlugs,
  effectiveSelection,
  filterPermissionGroups,
  groupCountLabel,
  groupSelectionStats,
  highlightSegments,
  isBlocked,
  isInherited,
  isSelectable,
  pendingDangerAdditions,
  removeSlugs,
  selectionTotals,
  toggleSlug,
  type PermissionItem,
  type PermissionGroup,
  type SelectionTotals,
} from "@/lib/permission-picker-model";
import { cn } from "@/lib/utils";

export type { PermissionItem } from "@/lib/permission-picker-model";

/** 脏态净变化；`addedSlugs/removedSlugs` 可选，给了就能在摘要里逐项列出。 */
export type PermissionDirty = {
  added: number;
  removed: number;
  addedSlugs?: readonly string[];
  removedSlugs?: readonly string[];
};

export type PermissionPickerProps = {
  items: readonly PermissionItem[];
  /** 当前可调整选择（不含继承项）。 */
  value: readonly string[];
  onChange(next: string[]): void;
  variant: "page" | "dialog";
  /** 受控的预设高亮 id；手动改动后组件内部会清除（调用方可只作初值）。 */
  preset?: string;
  readOnly?: boolean;
  /** 最近一次持久化的能力数（「已保存 · 共 N 项」的种子）。 */
  savedCount?: number;
  /** 与已保存版本的净差异；`null` = 明确干净，`undefined` = 由 `baseline` 推导。 */
  dirty?: PermissionDirty | null;
  /** 保存前额外确认钩子；每次可保存的提交都会询问，返回 `false` 可阻止保存
   *  （调用方用它升级为更强确认，例如「移除危险项」）。 */
  onConfirmDestructive?: () => boolean | void;

  /** 已保存选择（可调整项）。提供后组件自行推导 diff/reset，不传则依赖 `dirty`/`onReset`。 */
  baseline?: readonly string[];
  /** 未知组 id 的中文名兜底（远端目录扩展时用）。 */
  groupNames?: Readonly<Record<string, string>>;
  /** 覆盖预设清单（默认四档：只读 / CI 部署 / 运维 / 全权）。 */
  presets?: readonly PermissionPreset[];
  title?: string;
  description?: string;
  /** page 形态左栏（主体信息面板），由调用方提供。 */
  header?: React.ReactNode;
  /** page 形态摘要区附加行（如有效期）。 */
  summaryMeta?: React.ReactNode;
  /** page 形态右栏（变更摘要）宽度类；默认 `xl:w-73`（292px），调用方可加宽（如 320px）。 */
  summaryClassName?: string;
  onSave?: (next: string[]) => void | Promise<void>;
  onReset?: () => void;
  /** dialog 形态右下「取消」；给了才渲染。 */
  onCancel?: () => void;
  saving?: boolean;
  saveLabel?: string;
  cancelLabel?: string;
  className?: string;
  /** 测试/嵌入时固定 id 前缀（默认 useId 派生）。 */
  idPrefix?: string;
  /** 隐藏内置保存动作，交给外层步骤页脚承接（如 Steps 确认步；/tokens 创建对话框）：
   *  page 形态隐藏「保存变更」按钮，保留「重置」与「待确认」摘要；dialog 形态隐藏底部
   *  取消/保存动作行与危险授予门，保留统计、chips 与未保存提示。破坏性能力授予的告警与
   *  确认勾选随保存一起交给外层确认步。 */
  hideSave?: boolean;
};

const RISK_BADGE_CLASS: Readonly<Record<CapabilityRisk, string>> = {
  read: "border-success-line bg-success-soft text-success-soft-foreground",
  write: "border-warning-line bg-warning-soft text-warning-soft-foreground",
  danger: "border-danger-line bg-danger-soft text-danger-soft-foreground",
};

const RISK_DOT_CLASS: Readonly<Record<CapabilityRisk, string>> = {
  read: "bg-success",
  write: "bg-warning",
  danger: "bg-danger",
};

const STATE_BADGE_CLASS: Readonly<Record<CapabilityState, string>> = {
  available: "border-border bg-muted text-muted-foreground",
  inherited: "border-info-line bg-info-soft text-info-soft-foreground",
  expired: "border-danger-line bg-danger-soft text-danger-soft-foreground",
  unavailable: "border-border bg-muted text-muted-foreground",
};

const TIME_FORMATTER = new Intl.DateTimeFormat("zh-CN", {
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
});

function formatTime(date: Date): string {
  return TIME_FORMATTER.format(date);
}

function stateLabel(state: CapabilityState): string {
  if (state === "inherited") return "继承";
  if (state === "expired") return "已过期";
  if (state === "unavailable") return "不可用";
  return "可用";
}

/** 读屏 meta：风险等级 + 不可逆 + 状态原因（评审必修 5：危险项必须读出「不可逆」）。 */
function rowMeta(item: PermissionItem): string {
  const parts = [`权限等级${CAPABILITY_RISK_LABEL[item.risk]}`];
  if (item.risk === "danger") parts.push("不可逆");
  if (isInherited(item)) parts.push("继承项，不可移除");
  else if (item.state === "expired") parts.push("已过期，不可选");
  else if (item.state === "unavailable") {
    parts.push(item.reason ? `不可用，${item.reason}` : "不可用");
  }
  return parts.join("，");
}

function Highlight({ text, query }: { text: string; query: string }) {
  const segments = highlightSegments(text, query);
  return (
    <>
      {segments.map((segment, index) =>
        segment.matched ? (
          <mark
            key={`${segment.text}-${index}`}
            className="rounded-sm bg-primary/15 px-0.5 font-semibold text-primary"
          >
            {segment.text}
          </mark>
        ) : (
          segment.text
        ),
      )}
    </>
  );
}

function StateBadge({ item }: { item: PermissionItem }) {
  if (!item.state || item.state === "available") return null;
  return (
    <Badge
      variant="outline"
      className={cn("gap-0.5 font-medium", STATE_BADGE_CLASS[item.state])}
    >
      {item.state === "inherited" ? <LockIcon aria-hidden /> : null}
      {stateLabel(item.state)}
    </Badge>
  );
}

type PermissionRowProps = {
  item: PermissionItem;
  checked: boolean;
  readOnly: boolean;
  query: string;
  baseId: string;
  onToggle: (item: PermissionItem) => void;
};

function PermissionRow({ item, checked, readOnly, query, baseId, onToggle }: PermissionRowProps) {
  const blocked = isBlocked(item);
  const inherited = isInherited(item);
  const selectable = !blocked && !inherited && !readOnly;
  const rowId = `${baseId}-row-${item.slug.replace(/[^a-z0-9]+/gi, "-")}`;
  const nameId = `${rowId}-name`;
  const descId = `${rowId}-desc`;
  const metaId = `${rowId}-meta`;
  const reasonId = `${rowId}-reason`;
  const describedBy = [item.description ? descId : null, metaId, item.reason ? reasonId : null]
    .filter(Boolean)
    .join(" ");

  return (
    <Label
      data-slot="permission-row"
      data-state={item.state ?? "available"}
      data-checked={checked ? "true" : "false"}
      className={cn(
        "flex cursor-pointer items-start gap-2.5 rounded-md border border-transparent px-2 py-1.5 font-normal transition-colors",
        "hover:bg-muted/50",
        checked && !inherited && "border-primary/30 bg-primary/5 hover:bg-primary/10",
        inherited && "border-info-line/40 bg-info-soft/40",
        blocked && "cursor-not-allowed bg-muted/30 hover:bg-muted/30",
        readOnly && !blocked && "cursor-default",
      )}
    >
      <Checkbox
        checked={checked}
        disabled={!selectable}
        onCheckedChange={() => onToggle(item)}
        aria-labelledby={nameId}
        aria-describedby={describedBy}
        className="mt-0.5 data-disabled:opacity-70"
      />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 flex-wrap items-center gap-1.5">
          <span
            id={nameId}
            className={cn(
              "cn-font-heading text-sm leading-snug font-medium text-foreground",
              (blocked || inherited) && "text-muted-foreground",
            )}
          >
            <Highlight text={item.name} query={query} />
          </span>
          <code className="max-w-40 truncate rounded-sm border border-border-soft bg-muted px-1 py-px font-mono text-xs text-muted-foreground">
            <Highlight text={item.slug} query={query} />
          </code>
          <Badge
            variant="outline"
            className={cn("font-semibold", RISK_BADGE_CLASS[item.risk])}
            title={CAPABILITY_RISK_DESCRIPTION[item.risk]}
          >
            {CAPABILITY_RISK_LABEL[item.risk]}
          </Badge>
          {item.risk === "danger" ? (
            <span className="text-xs text-danger underline underline-offset-2">不可逆</span>
          ) : null}
          <StateBadge item={item} />
        </span>
        {item.description ? (
          <span
            id={descId}
            className={cn(
              "line-clamp-2 text-xs leading-snug text-muted-foreground",
              blocked && "text-muted-foreground/80",
            )}
          >
            <Highlight text={item.description} query={query} />
          </span>
        ) : null}
        {item.reason ? (
          <span
            id={reasonId}
            className={cn(
              "flex items-start gap-1 text-xs leading-snug",
              item.state === "expired" ? "text-danger" : "text-warning",
            )}
          >
            <InfoIcon className="mt-px shrink-0" aria-hidden />
            {item.reason}
          </span>
        ) : null}
        <span id={metaId} className="sr-only">
          {rowMeta(item)}
        </span>
      </span>
    </Label>
  );
}

type ChipsProps = {
  items: readonly PermissionItem[];
  onRemove: (item: PermissionItem) => void;
  readOnly: boolean;
  className?: string;
  /** 窄屏：单行 chip（文本不换行、超长截断），整行横向滚动，避免 chip 撑高底部条。 */
  singleLine?: boolean;
};

function SelectionChips({ items, onRemove, readOnly, className, singleLine = false }: ChipsProps) {
  if (items.length === 0) {
    return <p className="py-0.5 text-xs text-muted-foreground">尚未选择任何能力</p>;
  }
  return (
    <div className={cn("flex flex-wrap gap-1", singleLine && "max-md:flex-nowrap", className)}>
      {items.map((item) => {
        const inherited = isInherited(item);
        return (
          <span
            key={item.slug}
            className={cn(
              "inline-flex max-w-full items-center gap-1 rounded-sm border border-border bg-muted px-1.5 py-0.5 text-xs leading-snug text-foreground",
              inherited && "border-info-line bg-info-soft",
              singleLine && "max-md:shrink-0",
            )}
          >
            <span
              className={cn("size-1.5 shrink-0 rounded-full", RISK_DOT_CLASS[item.risk])}
              aria-hidden
            />
            {inherited ? <LockIcon className="shrink-0 text-info" aria-hidden /> : null}
            <span className={cn("min-w-0", singleLine ? "max-md:max-w-36 max-md:truncate" : "break-words")}>
              {item.name}
            </span>
            {inherited ? (
              <span className="sr-only">继承项，不可移除</span>
            ) : readOnly ? null : (
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                className="shrink-0 text-muted-foreground hover:bg-danger-soft hover:text-danger"
                onClick={() => onRemove(item)}
                aria-label={`移除 ${item.name}`}
              >
                <XIcon aria-hidden />
              </Button>
            )}
          </span>
        );
      })}
    </div>
  );
}

function RiskBreakdown({ totals }: { totals: SelectionTotals }) {
  return (
    <div className="grid gap-1">
      {(["read", "write", "danger"] as const).map((risk) => (
        <div
          key={risk}
          className="grid grid-cols-[10px_1fr_auto] items-center gap-1.5 text-xs text-muted-foreground"
        >
          <span className={cn("size-1.5 rounded-full", RISK_DOT_CLASS[risk])} aria-hidden />
          <span>{CAPABILITY_RISK_DESCRIPTION[risk]}</span>
          <span className="font-mono tabular-nums text-foreground">{totals[risk]}</span>
        </div>
      ))}
    </div>
  );
}

function RiskMeter({ totals }: { totals: SelectionTotals }) {
  if (totals.total === 0) return null;
  const read = Math.round((totals.read / totals.total) * 100);
  const write = Math.round((totals.write / totals.total) * 100);
  const danger = Math.max(0, 100 - read - write);
  return (
    <div className="flex h-1 overflow-hidden rounded-full bg-muted" aria-hidden>
      <span className="bg-success" style={{ width: `${read}%` }} />
      <span className="bg-warning" style={{ width: `${write}%` }} />
      <span className="bg-danger" style={{ width: `${danger}%` }} />
    </div>
  );
}

function riskSentence(totals: SelectionTotals): React.ReactNode {
  if (totals.total === 0) return "尚未选择能力";
  const risky = totals.write + totals.danger;
  if (risky === 0) return `已选 ${totals.total} 项，均为安全（只读）能力`;
  return (
    <>
      已选 {totals.total} 项，其中 <b className={totals.danger > 0 ? "text-danger" : "text-warning"}>{risky}</b>{" "}
      项可修改或删除资源
    </>
  );
}

type PresetNotice = {
  presetId: string;
  added: readonly string[];
  removed: readonly string[];
};

function PermissionPresetNotice({
  notice,
  presets,
  itemBySlug,
  collapsible = false,
}: {
  notice: PresetNotice;
  presets: readonly PermissionPreset[];
  itemBySlug: ReadonlyMap<string, PermissionItem>;
  /** dialog + hideSave（外层 Steps 承接保存）时默认折叠：预设差异已进入底部 chips/统计与
      确认步摘要，展开的差异清单会在有限高度内挤占列表视口（1440×900 选「部署」时曾把列表
      压到 170px < 260px）；其它形态保持展开，/invite-registrations 不回归。 */
  collapsible?: boolean;
}) {
  const preset = presets.find((candidate) => candidate.id === notice.presetId);
  const nameOf = (slug: string) => itemBySlug.get(slug)?.name ?? slug;
  return (
    <details
      data-slot="permission-preset-notice"
      open={collapsible ? undefined : true}
      className="rounded-lg border border-primary/30 bg-primary/5 px-2 py-1"
    >
      <summary className="flex cursor-pointer items-center justify-between gap-2 py-0.5 text-xs font-medium text-foreground">
        <span>已应用「{preset?.name ?? notice.presetId}」</span>
        <ChevronDownIcon className="size-3.5 text-muted-foreground" aria-hidden />
      </summary>
      <div className="grid grid-cols-2 gap-2 py-1 text-xs">
        <div className="min-w-0">
          <span className="mb-0.5 block text-xs tracking-wide text-muted-foreground uppercase">
            新增
          </span>
          {notice.added.length > 0 ? (
            <ul className="grid max-h-20 gap-px overflow-y-auto">
              {notice.added.map((slug) => (
                <li key={slug} className="truncate text-muted-foreground">
                  <span className="font-mono text-primary">+</span> {nameOf(slug)}
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-muted-foreground">无</p>
          )}
        </div>
        <div className="min-w-0">
          <span className="mb-0.5 block text-xs tracking-wide text-muted-foreground uppercase">
            移除
          </span>
          {notice.removed.length > 0 ? (
            <ul className="grid max-h-20 gap-px overflow-y-auto">
              {notice.removed.map((slug) => (
                <li key={slug} className="truncate text-muted-foreground">
                  <span className="font-mono text-warning">−</span> {nameOf(slug)}
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-muted-foreground">无</p>
          )}
        </div>
      </div>
    </details>
  );
}

/**
 * 能力/权限选择器。两种形态共用同一套状态机与提交面。
 *
 * ```tsx
 * <PermissionPicker
 *   items={items} value={selected} onChange={setSelected}
 *   variant="page" header={<SubjectPanel />} baseline={saved}
 *   onSave={(next) => saveMutation.mutate(next)} saving={saveMutation.isPending}
 * />
 * ```
 */
export function PermissionPicker({
  items,
  value,
  onChange,
  variant,
  preset: presetProp,
  readOnly = false,
  savedCount,
  dirty,
  onConfirmDestructive,
  baseline,
  groupNames,
  presets = PERMISSION_PRESETS,
  title,
  description,
  header,
  summaryMeta,
  summaryClassName,
  onSave,
  onReset,
  onCancel,
  saving = false,
  saveLabel,
  cancelLabel = "取消",
  className,
  idPrefix,
  hideSave = false,
}: PermissionPickerProps) {
  const reactId = React.useId();
  const baseId = idPrefix ?? `permission-picker-${reactId.replace(/[^a-zA-Z0-9_-]/g, "")}`;

  const [query, setQuery] = React.useState("");
  const [collapsed, setCollapsed] = React.useState<ReadonlySet<string>>(() => new Set());
  const [notice, setNotice] = React.useState<PresetNotice | null>(null);
  const [activePreset, setActivePreset] = React.useState<string | null>(presetProp ?? null);
  const [confirmDanger, setConfirmDanger] = React.useState(false);
  const [gateWarning, setGateWarning] = React.useState(false);
  const [announcement, setAnnouncement] = React.useState("");
  const [savedSnapshot, setSavedSnapshot] = React.useState<number | null>(savedCount ?? null);
  const [savedAt, setSavedAt] = React.useState<Date | null>(null);
  const localSaveRef = React.useRef(false);

  const savedNoteRef = React.useRef<HTMLParagraphElement>(null);
  const gateHintId = `${baseId}-danger-gate`;
  const confirmCheckboxId = `${baseId}-danger-confirm`;

  const groupNamesResolved = groupNames ?? CAPABILITY_GROUP_NAME;
  const itemBySlug = React.useMemo(
    () => new Map(items.map((item) => [item.slug, item])),
    [items],
  );
  const groups = React.useMemo(
    () => buildPermissionGroups(items, groupNamesResolved),
    [items, groupNamesResolved],
  );
  const filtered = React.useMemo(() => filterPermissionGroups(groups, query), [groups, query]);
  const totals = React.useMemo(() => selectionTotals(items, value), [items, value]);
  const valueSet = React.useMemo(() => new Set(value), [value]);
  /* 破坏性门只针对**本次新授予**的 danger 项：已保存（baseline）或父账号继承的
   * danger 不是本次操作引入的风险，不该在每次无关保存时重复要求确认。
   * 规则与「确认并保存」步骤共用 `pendingDangerAdditions` 纯函数，避免两处口径漂移。 */
  const pendingDangerItems = React.useMemo(
    () => pendingDangerAdditions(items, baseline ?? [], value),
    [baseline, items, value],
  );
  const searching = query.trim().length > 0;

  /** `dirty` 优先（`null` = 明确干净）；否则由 baseline 推导；都没有则视为干净。 */
  const internalDiff = React.useMemo(
    () => (baseline ? diffSlugs(baseline, value) : null),
    [baseline, value],
  );
  const dirtyCounts =
    dirty !== undefined
      ? dirty
      : internalDiff
        ? { added: internalDiff.added.length, removed: internalDiff.removed.length }
        : null;
  const isDirty = Boolean(
    dirtyCounts && (dirtyCounts.added > 0 || dirtyCounts.removed > 0),
  );
  const diffAdded =
    dirty === null ? [] : (dirty?.addedSlugs ?? internalDiff?.added ?? []);
  const diffRemoved =
    dirty === null ? [] : (dirty?.removedSlugs ?? internalDiff?.removed ?? []);

  // savedCount 只在「本实例尚未本地保存」且 prop 变化时同步；一旦点过保存就冻结，
  // 避免脏态/保存后继续编辑时把「已保存 · 共 N」改成实时选中数（评审必修 2）。
  React.useEffect(() => {
    if (localSaveRef.current || savedCount === undefined) return;
    setSavedSnapshot(savedCount);
  }, [savedCount]);

  React.useEffect(() => {
    setActivePreset(presetProp ?? null);
  }, [presetProp]);

  const announce = React.useCallback((message: string) => {
    setAnnouncement("");
    window.setTimeout(() => setAnnouncement(message), 20);
  }, []);

  const clearTransient = React.useCallback(() => {
    setNotice(null);
    setActivePreset(null);
    setConfirmDanger(false);
    setGateWarning(false);
  }, []);

  const handleToggleItem = React.useCallback(
    (item: PermissionItem) => {
      if (readOnly) return;
      if (isInherited(item)) {
        announce(`${item.name} 为继承能力，无法移除`);
        return;
      }
      if (isBlocked(item)) {
        announce(`${item.name} 当前不可选${item.reason ? `：${item.reason}` : ""}`);
        return;
      }
      const checked = valueSet.has(item.slug);
      onChange(toggleSlug(value, item.slug));
      clearTransient();
      announce(`${item.name} ${checked ? "已取消" : "已勾选"}`);
    },
    [announce, clearTransient, onChange, readOnly, value, valueSet],
  );

  const handleToggleGroup = React.useCallback(
    (group: PermissionGroup) => {
      if (readOnly) return;
      const eligible = group.items.filter(isSelectable);
      if (eligible.length === 0) {
        announce(`${group.name} 组内没有可调整的能力`);
        return;
      }
      const stats = groupSelectionStats(group.items, value);
      const eligibleSlugs = eligible.map((item) => item.slug);
      const next =
        stats.triState === "true"
          ? removeSlugs(value, eligibleSlugs)
          : appendSlugs(value, eligibleSlugs);
      onChange(next);
      clearTransient();
      announce(
        `${group.name} 组已${stats.triState === "true" ? "取消全选" : "全选"}，共 ${eligible.length} 项`,
      );
    },
    [announce, clearTransient, onChange, readOnly, value],
  );

  const handleApplyPreset = React.useCallback(
    (preset: PermissionPreset) => {
      if (readOnly) return;
      const delta = presetDelta(preset, items, value);
      onChange(delta.target);
      setActivePreset(preset.id);
      setNotice({ presetId: preset.id, added: delta.added, removed: delta.removed });
      setConfirmDanger(false);
      setGateWarning(false);
      announce(`已应用预设「${preset.name}」`);
    },
    [announce, items, onChange, readOnly, value],
  );

  const handleSelectFiltered = React.useCallback(() => {
    if (readOnly) return;
    const pool = filtered.groups.flatMap((group) => group.items.filter(isSelectable));
    onChange(appendSlugs(value, pool.map((item) => item.slug)));
    clearTransient();
    announce(`已选择 ${pool.length} 项筛选结果`);
  }, [announce, clearTransient, filtered.groups, onChange, readOnly, value]);

  const handleClearAll = React.useCallback(() => {
    if (readOnly || value.length === 0) return;
    onChange([]);
    clearTransient();
    announce("已清空可移除的能力，继承项保留");
  }, [announce, clearTransient, onChange, readOnly, value.length]);

  const handleRemoveChip = React.useCallback(
    (item: PermissionItem) => {
      if (readOnly) return;
      onChange(removeSlugs(value, [item.slug]));
      clearTransient();
      announce(`${item.name} 已移除`);
    },
    [announce, clearTransient, onChange, readOnly, value],
  );

  const handleQueryChange = React.useCallback(
    (next: string) => {
      if (!searching && next.trim()) setCollapsed(new Set());
      setQuery(next);
    },
    [searching],
  );

  const gateSatisfied = pendingDangerItems.length === 0 || confirmDanger;
  const canSubmit = !readOnly && !saving && gateSatisfied;
  const canSave =
    variant === "page" ? canSubmit && isDirty : canSubmit && (totals.total > 0 || isDirty);
  /** 继承项不重复授予，但按钮文案要说明它们一并生效（评审必修 4）。 */
  const grantLabel =
    totals.inherited > 0
      ? `授予 ${totals.total} 项能力（含 ${totals.inherited} 项继承）`
      : `授予 ${totals.total} 项能力`;
  const submitLabel = saveLabel ?? (variant === "page" ? "保存变更" : grantLabel);

  const handleSave = React.useCallback(() => {
    if (!canSave) {
      if (pendingDangerItems.length > 0 && !confirmDanger) {
        setGateWarning(true);
        document.getElementById(confirmCheckboxId)?.focus();
        announce("请先勾选确认破坏性能力");
      }
      return;
    }
    /* 额外确认钩子每次保存都会询问：调用方可能因「移除危险项」而需要拦截（移除后
     * 选中面里已没有 danger，不能靠 pendingDanger 触发）。返回 false 即阻止本次保存。 */
    const verdict = onConfirmDestructive?.();
    if (verdict === false) {
      announce("已取消保存");
      return;
    }
    localSaveRef.current = true;
    setSavedSnapshot(value.length);
    setSavedAt(new Date());
    setGateWarning(false);
    setNotice(null);
    setActivePreset(null);
    setConfirmDanger(false);
    try {
      const result = onSave?.([...value]);
      if (result instanceof Promise) void result.catch(() => undefined);
    } catch {
      /* 保存失败由调用方呈现；本地快照仍以提交时的数量为准。 */
    }
    announce(`已保存 ${value.length} 项能力`);
    window.setTimeout(() => savedNoteRef.current?.focus(), 0);
  }, [
    announce,
    canSave,
    confirmCheckboxId,
    confirmDanger,
    onConfirmDestructive,
    onSave,
    pendingDangerItems,
    value,
  ]);

  const handleReset = React.useCallback(() => {
    if (readOnly) return;
    if (baseline) {
      const assignableBaseline = baseline.filter((slug) => {
        const item = itemBySlug.get(slug);
        return !item || isSelectable(item);
      });
      onChange(assignableBaseline);
    } else {
      onReset?.();
    }
    clearTransient();
    announce("已恢复到上次保存的选择");
  }, [announce, baseline, clearTransient, itemBySlug, onChange, onReset, readOnly]);

  // 保存提示完全由 diff 驱动：脏态只报「新增 X · 回收 Y」，绝不显示「已保存 · 共 N」。
  const noteText = gateWarning
    ? "保存前请勾选下方的破坏性能力确认。"
    : isDirty && dirtyCounts
      ? `有未保存的变更（新增 ${dirtyCounts.added} · 回收 ${dirtyCounts.removed}）`
      : savedSnapshot !== null
        ? `已保存 · 共 ${savedSnapshot} 项${savedAt ? ` · ${formatTime(savedAt)}` : ""}`
        : "与上次保存相比没有变化";

  const presetOptions = presets.map((preset) => ({
    preset,
    summary: presetSummary(preset, items),
  }));

  const summaryBody = (
    <>
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0">
          <div className="font-mono text-xs tracking-widest text-muted-foreground uppercase">
            {variant === "page" && hideSave ? "待确认" : "保存后生效"}
          </div>
          <h3 className="cn-font-heading text-sm leading-snug font-semibold">变更摘要</h3>
        </div>
        <Badge
          variant="outline"
          className={cn(
            "px-1.5 font-medium",
            isDirty
              ? "border-warning-line bg-warning-soft text-warning-soft-foreground"
              : "border-border bg-muted text-muted-foreground",
          )}
        >
          {isDirty ? "未保存" : "已同步"}
        </Badge>
      </div>

      <div className="grid grid-cols-2 gap-1.5">
        <div className="flex flex-col gap-px rounded-md border border-border bg-muted/40 px-2 py-1.5">
          <span className="text-xs text-muted-foreground">新增</span>
          <strong className="font-mono text-lg leading-none tabular-nums text-primary">
            {dirtyCounts?.added ?? 0}
          </strong>
        </div>
        <div className="flex flex-col gap-px rounded-md border border-border bg-muted/40 px-2 py-1.5">
          <span className="text-xs text-muted-foreground">回收</span>
          <strong className="font-mono text-lg leading-none tabular-nums text-warning">
            {dirtyCounts?.removed ?? 0}
          </strong>
        </div>
      </div>

      {/* page 形态右栏是页面级详情栏：随页面滚动、不设内部滚动（独立滚动会与中栏
          滚动条打架）；dialog 形态空间受限，保留 max-h-24 内滚。 */}
      <div
        className={cn(
          "grid grid-cols-1 gap-px",
          variant === "dialog" && "max-h-24 overflow-y-auto",
        )}
        data-slot="permission-diff-list"
      >
        {diffAdded.length > 0 || diffRemoved.length > 0 ? (
          <>
            {diffAdded.map((slug) => (
              <div key={`add-${slug}`} className="flex items-baseline gap-1 text-xs">
                <span className="w-2 shrink-0 font-mono text-primary">+</span>
                <span className="min-w-0 flex-1 truncate text-muted-foreground">
                  {itemBySlug.get(slug)?.name ?? slug}
                </span>
                <span className="max-w-28 shrink-0 truncate font-mono text-xs text-muted-foreground">
                  {slug}
                </span>
              </div>
            ))}
            {diffRemoved.map((slug) => (
              <div key={`remove-${slug}`} className="flex items-baseline gap-1 text-xs">
                <span className="w-2 shrink-0 font-mono text-warning">−</span>
                <span className="min-w-0 flex-1 truncate text-muted-foreground">
                  {itemBySlug.get(slug)?.name ?? slug}
                </span>
                <span className="max-w-28 shrink-0 truncate font-mono text-xs text-muted-foreground">
                  {slug}
                </span>
              </div>
            ))}
          </>
        ) : isDirty && dirtyCounts ? (
          <p className="text-xs text-muted-foreground">
            新增 {dirtyCounts.added} 项、回收 {dirtyCounts.removed} 项；传入 baseline 或
            addedSlugs/removedSlugs 可逐项列出。
          </p>
        ) : (
          <p className="text-xs text-muted-foreground">与已保存版本一致</p>
        )}
      </div>

      <Separator />

      <div className="flex flex-col gap-1.5">
        <div className="flex items-center justify-between text-xs tracking-wide text-muted-foreground uppercase">
          <span>已选能力</span>
          <span className="font-mono text-xs tracking-normal whitespace-nowrap tabular-nums text-muted-foreground">
            {totals.total} / {items.length}
          </span>
        </div>
        <RiskMeter totals={totals} />
        <RiskBreakdown totals={totals} />
      </div>

      <div className="flex flex-col gap-1">
        <div className="flex items-center justify-between text-xs tracking-wide text-muted-foreground uppercase">
          <span>逐项</span>
          <span className="font-mono text-xs tracking-normal whitespace-nowrap tabular-nums text-muted-foreground">
            {totals.inherited} 项继承
          </span>
        </div>
        <SelectionChips
          items={effectiveSelection(items, value)}
          onRemove={handleRemoveChip}
          readOnly={readOnly}
        />
      </div>

      {hideSave || pendingDangerItems.length === 0 ? null : (
        <>
          <Alert variant="destructive" className="px-2 py-1.5">
            <TriangleAlertIcon aria-hidden />
            <AlertTitle className="text-xs">
              {pendingDangerItems.length} 项破坏性能力待授予
            </AlertTitle>
            <AlertDescription className="text-xs leading-snug">
              {pendingDangerItems.map((item) => item.name).join("、")}
              ；保存后立即生效且不可撤销。
            </AlertDescription>
          </Alert>
          <Label className="flex items-start gap-2 text-xs leading-snug font-normal text-muted-foreground">
            <Checkbox
              id={confirmCheckboxId}
              checked={confirmDanger}
              disabled={readOnly || saving}
              onCheckedChange={(checked) => {
                setConfirmDanger(checked === true);
                setGateWarning(false);
              }}
              aria-describedby={gateHintId}
              className="mt-0.5"
            />
            <span>我确认这些能力可释放或吊销资源</span>
          </Label>
        </>
      )}

      {summaryMeta ? <div className="text-xs text-muted-foreground">{summaryMeta}</div> : null}

      <div className="flex gap-1.5">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={handleReset}
          disabled={readOnly || saving || (!isDirty && !notice)}
        >
          <RotateCcwIcon data-icon="inline-start" aria-hidden />
          重置
        </Button>
        {hideSave ? null : (
          <Button
            type="button"
            size="sm"
            className="flex-1"
            onClick={handleSave}
            disabled={!canSave}
            aria-describedby={pendingDangerItems.length > 0 ? gateHintId : undefined}
          >
            {saving ? (
              <Spinner data-icon="inline-start" aria-hidden />
            ) : (
              <SaveIcon data-icon="inline-start" aria-hidden />
            )}
            {submitLabel}
          </Button>
        )}
      </div>
      <span id={gateHintId} className="sr-only">
        包含破坏性能力时，必须先勾选「我确认这些能力可释放或吊销资源」才能保存。
      </span>
      <p
        ref={savedNoteRef}
        tabIndex={-1}
        aria-live="polite"
        className={cn(
          "min-h-3.5 text-xs leading-snug text-muted-foreground outline-none",
          gateWarning && "text-danger",
        )}
      >
        {noteText}
      </p>
    </>
  );

  const catalogPanel = (
    <Card
      size="sm"
      data-permission-picker="true"
      data-variant={variant}
      className={cn(
        "min-w-0 gap-0 overflow-hidden py-0",
        variant === "page"
          ? "flex flex-col"
          /* dialog：md+ 是整高一栏（内部列表滚动）；<md 卡片不再固定高度，随内容自然增高，
             由外层 DialogContent 承担唯一滚动（避免列表视口被压成 0 或双层滚动）。 */
          : "flex flex-col md:h-full md:min-h-0 ring-0",
      )}
    >
      <div className="flex flex-col gap-2.5 p-3">
        <div
          className={cn(
            "flex items-start justify-between gap-2",
            /* dialog 容器自带的关闭 X 在右上角；留出 32px 避免与计数重叠。 */
            variant === "dialog" && "pr-8",
          )}
        >
          <div className="min-w-0">
            <div className="font-mono text-xs tracking-widest text-muted-foreground uppercase">
              {variant === "page" ? "账号能力" : "能力授予"}
            </div>
            <h3 className="cn-font-heading text-sm leading-snug font-semibold">
              {title ?? (variant === "page" ? "能力目录" : "选择能力")}
            </h3>
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            {readOnly ? (
              <Badge variant="outline" className="font-medium">
                只读
              </Badge>
            ) : null}
            <span className="text-xs whitespace-nowrap tabular-nums text-muted-foreground">
              已选{" "}
              <b className="font-mono text-xs font-medium tabular-nums text-foreground">
                {totals.total}
              </b>
              <span className="text-muted-foreground"> / {items.length}</span>
            </span>
          </div>
        </div>

        <p className="text-xs leading-snug text-muted-foreground">
          {description ??
            (variant === "page"
              ? "按资源组浏览，或直接粘贴 slug。继承项不可移除。"
              : "搜索并勾选要授予的能力。继承项由组织策略决定。")}
        </p>

        <InputGroup className="h-8">
          <InputGroupAddon>
            <SearchIcon aria-hidden />
          </InputGroupAddon>
          <InputGroupInput
            type="search"
            value={query}
            onChange={(event) => handleQueryChange(event.target.value)}
            placeholder="搜索中文名、slug 或说明"
            aria-label="搜索能力"
            className="[&::-webkit-search-cancel-button]:hidden [&::-webkit-search-decoration]:hidden"
            autoComplete="off"
            spellCheck={false}
          />
          {query ? (
            <InputGroupAddon align="inline-end">
              <InputGroupButton
                type="button"
                size="icon-xs"
                onClick={() => handleQueryChange("")}
                aria-label="清空搜索"
              >
                <XIcon aria-hidden />
              </InputGroupButton>
            </InputGroupAddon>
          ) : null}
        </InputGroup>

        <div className="flex flex-col gap-1">
          <span className="flex items-center gap-1 text-xs tracking-wide text-muted-foreground uppercase">
            <SparklesIcon aria-hidden />
            角色预设
          </span>
          {/* dialog 形态：桌面单行三档（头部不挤占目录视口）；窄屏同样单行横向可滚，
              且正文隐藏说明——390 宽下两列三行预设曾占 164px，把目录视口吃成 0。 */}
          <div
            role="group"
            aria-label="能力预设"
            className={cn(
              "grid gap-1.5",
              variant === "dialog" ? "grid-cols-3" : "grid-cols-2",
              variant === "dialog" && "max-md:flex max-md:flex-nowrap max-md:gap-1 max-md:overflow-x-auto max-md:pb-0.5",
            )}
          >
            {presetOptions.map(({ preset, summary }) => {
              const active = activePreset === preset.id;
              return (
                <Button
                  key={preset.id}
                  type="button"
                  variant="outline"
                  size="sm"
                  className={cn(
                    "h-auto min-w-0 flex-col items-stretch gap-0.5 px-2 py-1.5 text-left whitespace-normal",
                    variant === "dialog" && "max-md:shrink-0 max-md:gap-0 max-md:py-1",
                    active && "border-primary/40 bg-primary/10 hover:bg-primary/15",
                  )}
                  onClick={() => handleApplyPreset(preset)}
                  disabled={readOnly}
                  aria-pressed={active}
                  title={`套用后生效 ${summary.effectiveCount} 项${
                    summary.inheritedCount > 0 ? `，其中 ${summary.inheritedCount} 项继承` : ""
                  }`}
                >
                  <span className="flex w-full items-baseline justify-between gap-1">
                    <span className="text-xs font-semibold">{preset.name}</span>
                    <span className="font-mono text-xs font-normal text-muted-foreground">
                      {summary.effectiveCount} 项
                    </span>
                  </span>
                  <span
                    className={cn(
                      "text-xs leading-snug font-normal text-muted-foreground",
                      variant === "dialog" && "max-md:hidden",
                    )}
                  >
                    {preset.description}
                  </span>
                  {summary.inheritedCount > 0 ? (
                    <span
                      className={cn(
                        "text-xs font-normal text-info",
                        variant === "dialog" && "max-md:hidden",
                      )}
                    >
                      含 {summary.inheritedCount} 项继承
                    </span>
                  ) : null}
                </Button>
              );
            })}
          </div>
        </div>

        <div className="flex items-center justify-between gap-2">
          <p className="min-w-0 text-xs leading-snug text-muted-foreground">
            {searching ? (
              <>
                命中 <b className="font-mono text-foreground">{filtered.hitCount}</b> 项 ·{" "}
              </>
            ) : null}
            {riskSentence(totals)}
          </p>
          <div className="flex shrink-0 items-center gap-0.5">
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={handleSelectFiltered}
              disabled={readOnly || filtered.hitCount === 0}
            >
              全选筛选结果
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              onClick={handleClearAll}
              disabled={readOnly || value.length === 0}
            >
              清空
            </Button>
          </div>
        </div>

        {notice ? (
          <PermissionPresetNotice
            notice={notice}
            presets={presets}
            itemBySlug={itemBySlug}
            collapsible={variant === "dialog" && hideSave}
          />
        ) : null}
      </div>

      <Separator />

      {filtered.groups.length === 0 ? (
        <div className={cn(variant === "page" ? "h-110" : "min-h-0 flex-1")}>
          <Empty className="h-full border-0 p-6">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <SearchXIcon />
              </EmptyMedia>
              <EmptyTitle>没有匹配的能力</EmptyTitle>
              <EmptyDescription>
                没有找到与「{query.trim()}」匹配的中文名、slug 或说明。
              </EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button type="button" variant="outline" size="sm" onClick={() => handleQueryChange("")}>
                清空搜索
              </Button>
            </EmptyContent>
          </Empty>
        </div>
      ) : (
        <ScrollArea
          className={cn(
            "min-h-0",
            /* page：固定 440px 目录窗；dialog md+：吃满剩余高度（不设 min-h 下限，否则矮视口
               ——如 1024×600——会让目录把卡片撑破、主按钮被裁出可视区）；<md 交给外层对话框
               滚动，故去掉高度约束让内容自然展开。 */
            variant === "page" ? "h-110" : "flex-1 max-md:flex-none",
          )}
        >
          <div className="flex flex-col px-2 pb-2">
            {filtered.groups.map((group) => {
              const stats = groupSelectionStats(group.items, value);
              const countLabel = groupCountLabel(stats);
              const expanded = searching || !collapsed.has(group.id);
              const nameId = `${baseId}-group-${group.id}-label`;
              const bodyId = `${baseId}-group-${group.id}-body`;

              return (
                <section
                  key={group.id}
                  role="group"
                  aria-labelledby={nameId}
                  data-slot="permission-group"
                  data-group={group.id}
                  className="border-t border-border-soft first:border-t-0"
                >
                  <Collapsible
                    open={expanded}
                    onOpenChange={(open) => {
                      if (searching) return;
                      setCollapsed((previous) => {
                        const next = new Set(previous);
                        if (open) next.delete(group.id);
                        else next.add(group.id);
                        return next;
                      });
                    }}
                  >
                    {/* 分组吸顶条 z-0：页内条不得盖住全站玻璃顶栏（z-10），但仍高于同容器静态行。 */}
                    <div className="sticky top-0 z-0 flex items-center gap-2 border border-transparent bg-surface-card px-2 py-1.5">
                      <Checkbox
                        checked={stats.triState === "true"}
                        indeterminate={stats.triState === "mixed"}
                        disabled={readOnly || stats.eligible === 0}
                        onCheckedChange={() => handleToggleGroup(group)}
                        aria-label={`${group.name}：${countLabel}，切换整组`}
                      />
                      <CollapsibleTrigger
                        id={`${baseId}-group-${group.id}-trigger`}
                        className="flex min-w-0 flex-1 items-center gap-2 rounded-md px-1 py-0.5 text-left hover:bg-muted/60"
                      >
                        <span id={nameId} className="truncate text-sm font-semibold">
                          {group.name}
                        </span>
                        <span className="shrink-0 font-mono text-xs text-muted-foreground">
                          {countLabel}
                        </span>
                        {stats.locked > 0 ? (
                          <Badge
                            variant="outline"
                            className="shrink-0 font-normal text-muted-foreground"
                          >
                            {stats.locked} 项锁定
                          </Badge>
                        ) : null}
                        <ChevronDownIcon
                          data-icon="inline-end"
                          className={cn(
                            "ml-auto size-3.5 shrink-0 text-muted-foreground transition-transform",
                            !expanded && "-rotate-90",
                          )}
                          aria-hidden
                        />
                      </CollapsibleTrigger>
                    </div>
                    <CollapsibleContent id={bodyId}>
                      <div role="list" className="flex flex-col gap-px pb-1">
                        {group.items.map((item) => (
                          <div key={item.slug} role="listitem">
                            <PermissionRow
                              item={item}
                              checked={
                                isInherited(item) || (isSelectable(item) && valueSet.has(item.slug))
                              }
                              readOnly={readOnly}
                              query={query}
                              baseId={baseId}
                              onToggle={handleToggleItem}
                            />
                          </div>
                        ))}
                      </div>
                    </CollapsibleContent>
                  </Collapsible>
                </section>
              );
            })}
          </div>
        </ScrollArea>
      )}

      {variant === "dialog" ? (
        /* 底部摘要条：窄屏压缩内边距/间距，chips 转单行横向滚动（不换行、不撑高），
           把高度让给目录视口；md+ 保持原多行 chips + 内滚。 */
        <div className="flex flex-none flex-col gap-2 border-t border-border bg-muted/30 p-3 max-md:gap-1.5 max-md:p-2">
          <div className="flex items-baseline justify-between gap-2">
            <span className="text-xs whitespace-nowrap text-muted-foreground">
              已选{" "}
              <b className="font-mono text-base leading-none font-semibold text-foreground">
                {totals.total}
              </b>{" "}
              项
            </span>
            <span className="flex gap-2 text-xs text-muted-foreground">
              <span className="inline-flex items-center gap-1">
                <span className="size-1.5 rounded-full bg-success" aria-hidden />
                安全 {totals.read}
              </span>
              <span className="inline-flex items-center gap-1">
                <span className="size-1.5 rounded-full bg-warning" aria-hidden />
                敏感 {totals.write}
              </span>
              <span className="inline-flex items-center gap-1">
                <span className="size-1.5 rounded-full bg-danger" aria-hidden />
                危险 {totals.danger}
              </span>
            </span>
          </div>
          <SelectionChips
            items={effectiveSelection(items, value)}
            onRemove={handleRemoveChip}
            readOnly={readOnly}
            className="max-h-16 overflow-y-auto max-md:max-h-none max-md:overflow-x-auto max-md:overflow-y-visible"
            singleLine
          />
          {!hideSave && pendingDangerItems.length > 0 ? (
            <>
              <Alert variant="destructive" className="px-2 py-1.5">
                <TriangleAlertIcon aria-hidden />
                <AlertDescription className="text-xs leading-snug">
                  包含 {pendingDangerItems.length} 项破坏性能力：
                  {pendingDangerItems.map((item) => item.name).join("、")}；授予后不可撤销。
                </AlertDescription>
              </Alert>
              <Label className="flex items-start gap-2 text-xs leading-snug font-normal text-muted-foreground">
                <Checkbox
                  id={confirmCheckboxId}
                  checked={confirmDanger}
                  disabled={readOnly || saving}
                  onCheckedChange={(checked) => {
                    setConfirmDanger(checked === true);
                    setGateWarning(false);
                  }}
                  aria-describedby={gateHintId}
                  className="mt-0.5"
                />
                <span>我确认这些能力可释放或吊销资源</span>
              </Label>
            </>
          ) : null}
          {hideSave ? null : (
            <div className="flex gap-1.5">
              {onCancel ? (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={onCancel}
                  disabled={saving}
                >
                  {cancelLabel}
                </Button>
              ) : null}
              <Button
                type="button"
                size="sm"
                className="flex-1 max-md:h-11 pointer-coarse:h-11"
                onClick={handleSave}
                disabled={!canSave}
                aria-describedby={pendingDangerItems.length > 0 ? gateHintId : undefined}
              >
                {saving ? (
                  <Spinner data-icon="inline-start" aria-hidden />
                ) : (
                  <ShieldCheckIcon data-icon="inline-start" aria-hidden />
                )}
                {submitLabel}
              </Button>
            </div>
          )}
          <span id={gateHintId} className="sr-only">
            包含破坏性能力时，必须先勾选「我确认这些能力可释放或吊销资源」才能授予。
          </span>
          <p
            ref={savedNoteRef}
            tabIndex={-1}
            aria-live="polite"
            className={cn(
              "min-h-3 text-xs leading-snug text-muted-foreground outline-none",
              gateWarning && "text-danger",
            )}
          >
            {noteText}
          </p>
        </div>
      ) : null}
    </Card>
  );

  if (variant === "dialog") {
    return (
      <div data-slot="permission-picker-shell" className={cn("flex min-h-0 flex-col", className)}>
        {catalogPanel}
        <span className="sr-only" role="status" aria-live="polite" aria-atomic="true">
          {announcement}
        </span>
      </div>
    );
  }

  return (
    <div
      data-slot="permission-picker-layout"
      className={cn("flex flex-col gap-3 xl:flex-row xl:items-start", className)}
    >
      {header ? (
        <aside data-slot="permission-picker-subject" className="min-w-0 xl:w-58 xl:shrink-0">
          {header}
        </aside>
      ) : null}
      <div className="min-w-0 flex-1">{catalogPanel}</div>
      <aside
        data-slot="permission-picker-summary"
        aria-label="变更摘要"
        className={cn("min-w-0 xl:w-73 xl:shrink-0", summaryClassName)}
      >
        <Card size="sm" className="gap-2.5 px-3 py-3">
          {summaryBody}
        </Card>
      </aside>
      <span className="sr-only" role="status" aria-live="polite" aria-atomic="true">
        {announcement}
      </span>
    </div>
  );
}
