// FDE2E Hive web —— 交易展示层工具（金额 / 状态 / 角色 / 来源 人话映射）
//
// 单一实现：页面只消费这里的映射，不在各页各写三元与英文枚举。
// 金额一律整数分（后端 DTO 以 *Cents 传），展示统一两位小数 `¥0.00`（不加千分位以外符号）。
import type {
  PayAppStatus,
  PayBasis,
  PayBindingMode,
  PayChannelKind,
  PayCheckoutStatus,
  PayDeliveryStatus,
  PayEntryState,
  PayEventType,
  PayJobStatus,
  PayPaymentStatus,
  PayProductStatus,
  PayRole,
} from "@/lib/pay-api";
import type { StatusTone } from "@/lib/status";

export type PayStatusMeta = { tone: StatusTone; label: string; description?: string };

/** 整数分 → `¥12.34`（负数带 `-`；非有限数回退 `—`）。 */
export function formatCents(cents: number | null | undefined): string {
  if (cents === null || cents === undefined || !Number.isFinite(cents)) return "—";
  const negative = cents < 0;
  const value = Math.abs(Math.trunc(cents));
  const whole = Math.floor(value / 100);
  const frac = String(value % 100).padStart(2, "0");
  return `${negative ? "-" : ""}¥${whole}.${frac}`;
}

/** 整数分 → 输入框用元字符串（`12.34`），无效回退空串。 */
export function centsToYuanInput(cents: number | null | undefined): string {
  if (cents === null || cents === undefined || !Number.isFinite(cents)) return "";
  const value = Math.abs(Math.trunc(cents));
  return `${Math.floor(value / 100)}.${String(value % 100).padStart(2, "0")}`;
}

/** 元字符串 → 整数分（非法/负值返回 null）。 */
export function yuanToCents(raw: string): number | null {
  const trimmed = raw.trim();
  if (!/^\d+(\.\d{1,2})?$/.test(trimmed)) return null;
  const [whole, frac = ""] = trimmed.split(".");
  return Number(whole) * 100 + Number(frac.padEnd(2, "0"));
}

export const PAY_APP_STATUS: Record<PayAppStatus, PayStatusMeta> = {
  active: { tone: "success", label: "生效中", description: "可正常接单。" },
  paused: { tone: "warning", label: "已暂停", description: "暂停接单，已有订单不受影响。" },
  disabled: { tone: "neutral", label: "已停用", description: "已停用。" },
};

export const PAY_CHANNEL_STATUS = PAY_APP_STATUS;

export const PAY_PRODUCT_STATUS: Record<PayProductStatus, PayStatusMeta> = {
  listed: { tone: "success", label: "已上架", description: "用户可在支持的应用内购买。" },
  unlisted: { tone: "neutral", label: "已下架", description: "不在用户端展示。" },
};

export const PAY_PAYMENT_STATUS: Record<PayPaymentStatus, PayStatusMeta> = {
  UNPAID: { tone: "warning", label: "待支付", description: "尚未确认收款。" },
  CONFIRMED: { tone: "success", label: "已确认", description: "收款已确认（自动匹配或人工认款）。" },
  DISPUTED: { tone: "danger", label: "已撤销/争议", description: "原确认已撤销，等待重新对账。" },
};

export const PAY_CHECKOUT_STATUS: Record<PayCheckoutStatus, PayStatusMeta> = {
  OPEN: { tone: "info", label: "待结算", description: "收银台仍可支付。" },
  EXPIRED: { tone: "neutral", label: "已过期", description: "超过有效期，槽位已释放。" },
  CLOSED: { tone: "neutral", label: "已关闭", description: "已关闭，不再接受支付。" },
};

export const PAY_BASIS: Record<PayBasis, PayStatusMeta> = {
  NONE: { tone: "neutral", label: "无来源", description: "尚未确认收款。" },
  INFERRED: { tone: "info", label: "自动匹配", description: "按渠道流水金额（原价 ±0.10 元）与时间自动推断确认。" },
  MANUAL: { tone: "warning", label: "人工确认", description: "由管理员人工认款。" },
};

export const PAY_BINDING_MODE: Record<PayBindingMode, { label: string; description: string }> = {
  fixed: { label: "固定", description: "固定使用该渠道，不参与随机分配。" },
  random: { label: "随机", description: "在启用渠道间等概率随机。" },
  weighted: { label: "加权", description: "按权重比例分配。" },
};

export const PAY_CHANNEL_KIND: Record<PayChannelKind, { label: string; description: string }> = {
  static_qr_alipay: {
    label: "支付宝个人收款码",
    description: "经支付宝账务 API 查账，按应付金额（原价 ±0.10 元的幸运红包/手续费）匹配。",
  },
  alipay_merchant: {
    label: "企业支付宝",
    description: "后续支持；首期未实现。",
  },
};

export const PAY_ENTRY_STATE: Record<PayEntryState, PayStatusMeta> = {
  unassigned: { tone: "neutral", label: "未匹配", description: "尚未关联订单。" },
  candidate: { tone: "info", label: "候选", description: "金额/时间疑似可匹配，待确认。" },
  allocated: { tone: "success", label: "已分配", description: "已确认关联到订单。" },
  conflict: { tone: "danger", label: "冲突", description: "重复或金额/时间不一致，需人工处理。" },
  ignored: { tone: "neutral", label: "忽略", description: "支出流水或已忽略。" },
};

export const PAY_DELIVERY_STATUS: Record<PayDeliveryStatus, PayStatusMeta> = {
  queued: { tone: "info", label: "排队中", description: "等待下一次投递。" },
  leased: { tone: "info", label: "投递中", description: "正由调度器发送。" },
  succeeded: { tone: "success", label: "已送达", description: "接收端已返回合法 ACK。" },
  dead: { tone: "danger", label: "已终止", description: "重试耗尽或接收端拒绝。" },
};

export const PAY_JOB_STATUS: Record<PayJobStatus, PayStatusMeta> = {
  queued: { tone: "info", label: "排队中" },
  running: { tone: "info", label: "执行中" },
  done: { tone: "success", label: "已完成" },
  failed: { tone: "danger", label: "执行失败" },
};

export const PAY_ROLE: Record<PayRole, { label: string; description: string }> = {
  read: { label: "只读", description: "查看应用、订单与通知，不含密钥与对账写。" },
  operate: { label: "操作", description: "关闭订单、重试/补发通知等操作。" },
  manage: { label: "管理", description: "修改应用配置、渠道绑定与分配、轮换密钥。" },
};

export const PAY_EVENT_TYPE: Record<PayEventType, string> = {
  PAYMENT_CONFIRMED: "支付确认",
  PAYMENT_DISPUTED: "支付撤销/争议",
  REFUND_UPDATED: "退款更新",
};

export const PAY_ENTRY_STATE_VALUES: readonly PayEntryState[] = [
  "unassigned",
  "candidate",
  "allocated",
  "conflict",
  "ignored",
];

export const PAY_DELIVERY_STATUS_VALUES: readonly PayDeliveryStatus[] = [
  "queued",
  "leased",
  "succeeded",
  "dead",
];

export const PAY_PAYMENT_STATUS_VALUES: readonly PayPaymentStatus[] = [
  "UNPAID",
  "CONFIRMED",
  "DISPUTED",
];

export const PAY_CHECKOUT_STATUS_VALUES: readonly PayCheckoutStatus[] = ["OPEN", "EXPIRED", "CLOSED"];

export function safeMetaText(value: unknown, fallback = "—"): string {
  if (typeof value === "string" && value.trim()) return value;
  if (typeof value === "number" || typeof value === "boolean") return String(value);
  return fallback;
}

/** 任意未知枚举 → 人话（未知回退原文，不假装识别）。 */
export function labelOfMap<T extends string>(
  map: Record<T, PayStatusMeta>,
  value: string | null | undefined,
): PayStatusMeta {
  if (value && value in map) return map[value as T];
  return { tone: "neutral", label: value || "未知状态" };
}
