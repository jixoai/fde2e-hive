// FDE2E Hive web —— 时间展示单源（design §6 `lib/format`，tasks B1）
//
// 控制台所有「时间 → 人话」只走这里，页面不再各自 `format(new Date(...), "yyyy-MM-dd HH:mm")`
// （Wave 1 有 5 份 `formatTime` + 多处内联格式，Wave 2 由 A2 统一接入）。
//
// 口径约定：
// - 一律**本地时区**（用户看到的墙上时间）；不输出 UTC 偏移，跨时区访问以浏览器本地时间为准。
// - 空值/非法值统一回退「—」（一级视图不铺 Invalid Date / null）。
// - 精确到分钟（`formatDateTime(v, { seconds: true })` 才到秒）；「到秒」只用于事件流等
//   需要逐秒对齐的场景。
// - 相对时间与 `lib/audit-format.ts::formatAuditRelative` 同源：同一 date-fns 配置
//   （`formatDistance` + `addSuffix` + `zhCN`），因此两处会得到一致的「大约 3 小时前」措辞。
//   差异仅在职责：audit-format 还带审计类型/IP/摘要映射，本文件只做通用时间格式化。
//   （后续可让 audit-format 委托这里；本批只新增共享件，不改现有页面与 lib。）
import { format, formatDistance, formatDuration as formatDurationFns } from "date-fns";
import { zhCN } from "date-fns/locale";

/** 可被解析的时间值：ISO 字符串 / 毫秒时间戳 / Date；null/undefined 表示「无值」。 */
export type DateTimeInput = Date | string | number | null | undefined;

const INVALID = "—";

/** 统一解析：空值/非法值返回 null（调用方据此回退）。 */
function toDate(value: DateTimeInput): Date | null {
  if (value === null || value === undefined) return null;
  if (value instanceof Date) return Number.isNaN(value.getTime()) ? null : value;
  if (typeof value === "number") {
    if (!Number.isFinite(value)) return null;
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? null : date;
  }
  const trimmed = value.trim();
  if (trimmed === "") return null;
  const date = new Date(trimmed);
  return Number.isNaN(date.getTime()) ? null : date;
}

/**
 * 绝对时间（本地时区，默认分钟精度）。
 * `seconds: true` 输出到秒（事件流/凭证到期等需要逐秒对齐的场合）。
 */
export function formatDateTime(
  value: DateTimeInput,
  options: { seconds?: boolean } = {},
): string {
  const date = toDate(value);
  if (!date) return INVALID;
  return format(date, options.seconds ? "yyyy-MM-dd HH:mm:ss" : "yyyy-MM-dd HH:mm");
}

/**
 * 相对时间（「3 小时前」/「3 小时内」）。
 * `now` 可注入：长停留页面按固定节拍重算一次，避免显示过期相对时间（与 audit 页同法）。
 * 未来时间由 date-fns 输出「…内」措辞，不做「即将」之类二次改写。
 */
export function formatRelative(value: DateTimeInput, now: DateTimeInput = Date.now()): string {
  const date = toDate(value);
  if (!date) return INVALID;
  const base = toDate(now) ?? new Date();
  return formatDistance(date, base, { addSuffix: true, locale: zhCN });
}

type DurationUnit = "days" | "hours" | "minutes" | "seconds";

const DURATION_UNITS: ReadonlyArray<{ unit: DurationUnit; ms: number }> = [
  { unit: "days", ms: 24 * 60 * 60 * 1000 },
  { unit: "hours", ms: 60 * 60 * 1000 },
  { unit: "minutes", ms: 60 * 1000 },
  { unit: "seconds", ms: 1000 },
];

/**
 * 时长（毫秒 → 「1 小时 30 分钟」）。
 *
 * - 只取**最多两个最大非零单位**（凭证 TTL / 倒计时扫读足够，不铺「1 天 2 小时 3 分钟 4 秒」）。
 * - 毫秒先四舍五入到秒：59_600ms → 「1 分钟」而不是「59 秒」。
 * - 0 → 「0 秒」；负数/NaN/Infinity → 「—」（时长没有负语义，不猜）。
 */
export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return INVALID;
  const totalSeconds = Math.round(ms / 1000);
  if (totalSeconds === 0) return "0 秒";

  let remainder = totalSeconds * 1000;
  const parts: Partial<Record<DurationUnit, number>> = {};
  let picked = 0;
  for (const { unit, ms: size } of DURATION_UNITS) {
    if (picked === 2) break;
    const amount = Math.floor(remainder / size);
    if (amount === 0) continue;
    parts[unit] = amount;
    remainder -= amount * size;
    picked += 1;
  }

  return formatDurationFns(parts, { locale: zhCN });
}

/** 有效期三态（+ 非法值兜底的「有效期未知」）。 */
export type ExpiryLabel = {
  /** 一级视图可直接渲染的文案。 */
  label: string;
  /** 是否已到期（`ts <= now` 即过期；调用方可据此染 warning 色）。 */
  expired: boolean;
};

/**
 * 有效期文案（永久 / 有效期至 X / 已过期）。
 *
 * 与 `routes/account-page.tsx` 内的 capabilityExpiryLabel 逐字对齐（Wave 2 由 A2 替换）：
 * - null/undefined/空串 → 「永久有效」
 * - 非法值 → 「有效期未知」（不直出 Invalid Date）
 * - `ts <= now` → 「已过期（yyyy-MM-dd HH:mm）」
 * - 未来 → 「有效期至 yyyy-MM-dd HH:mm」
 */
export function formatExpiry(value: DateTimeInput, now: DateTimeInput = Date.now()): ExpiryLabel {
  if (value === null || value === undefined || (typeof value === "string" && value.trim() === "")) {
    return { label: "永久有效", expired: false };
  }
  const date = toDate(value);
  if (!date) return { label: "有效期未知", expired: false };
  const base = toDate(now) ?? new Date();
  if (date.getTime() <= base.getTime()) {
    return { label: `已过期（${formatDateTime(date)}）`, expired: true };
  }
  return { label: `有效期至 ${formatDateTime(date)}`, expired: false };
}

/** 字节数 → 人话（1024 进制；0/非法值回退 "0 B"）。 */
export function formatBytes(value: number): string {
  if (!Number.isFinite(value) || value <= 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"] as const;
  const index = Math.min(units.length - 1, Math.floor(Math.log(value) / Math.log(1024)));
  const size = value / 1024 ** index;
  return `${size >= 10 || index === 0 ? size.toFixed(0) : size.toFixed(1)} ${units[index]}`;
}
