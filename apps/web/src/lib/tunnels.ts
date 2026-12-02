// FDE2E Hive web —— 隧道纯逻辑（格式化 / 校验 / 向导状态机 / 配额计算）
//
// 「隧道」＝域名与通道合并后的单一资源（change hive-tunnel-unify）：
// - proxy：公网 URL 经 Hive 转发到上游 http(s) 服务（可带 path 与自定义请求头）；
// - tunnel：本机服务经 hive 内置 frp client（frpc 备用）穿透到公网（令牌在创建/轮换响应出现，也可经凭据接口受控回显）。
//
// 纪律：
// - 规则数值**全部**来自 `GET /api/tunnels/options`（label 正则/保留字、带宽上下限、
//   额度/预留/剩余、最大头数量与值长度、隧道默认目标、frps 信息）；本文件不硬编码。
// - 前端校验只做「提前说人话」，服务端仍是唯一裁决方（错误映射见 `tunnelErrorInfo`）。
// - 不造数据：TCP 隧道字段（tunnelProtocols / tcpPortRange / publicUrl / remotePort）
//   属 Wave 1b 契约，字段缺失时只提供 HTTP 且在 UI 明确说明，不拼假地址。
import type {
  CreateTunnelInput,
  Tunnel,
  TunnelBandwidth,
  TunnelBandwidthMode,
  TunnelMode,
  TunnelPathMode,
  TunnelProtocol,
  TunnelStatus,
  TunnelsOptions,
} from "@/lib/api";
import { ApiError } from "@/lib/api";
import { formatDateTime } from "@/lib/format";

export const TUNNEL_MODE_LABEL: Record<TunnelMode, string> = {
  proxy: "HTTP 隧道",
  tunnel: "客户端隧道",
};

export const TUNNEL_MODE_PURPOSE: Record<TunnelMode, string> = {
  proxy: "HTTP 隧道（代理）：把已有的线上服务转发到你的专属地址，可附加路径与请求头，无客户端。",
  tunnel: "客户端隧道：用一条 `hive tunnels connect` 把本机服务接到公网，无需安装 frpc。",
};

export const TUNNEL_STATUS_LABEL: Record<TunnelStatus, string> = {
  active: "生效中",
  revoked: "已停用",
  expired: "已过期",
};

export const TUNNEL_PROTOCOL_LABEL: Record<TunnelProtocol, string> = {
  http: "HTTP",
  https: "HTTPS",
  tcp: "TCP",
};

export const TUNNEL_BANDWIDTH_MODE_LABEL: Record<TunnelBandwidthMode, string> = {
  fixed: "固定",
  elastic: "弹性",
};

/**
 * 产品口径的「客户端」：客户端隧道由 hive 内置 frp client（frpc 备用）驱动，HTTP 隧道（代理）没有客户端。
 * 隧道绝不能按 protocol 显示成 HTTP——protocol 只是 frp 代理类型（详情技术信息里说）。
 */
export function tunnelClientText(tunnel: Tunnel): string {
  if (tunnel.client === "frpc" || (tunnel.client === undefined && tunnel.mode === "tunnel")) {
    return "FRPC";
  }
  return TUNNEL_PROTOCOL_LABEL[tunnel.protocol] ?? "—";
}

/** 客户端一句话说明（详情/列表 tooltip 用）。 */
export function tunnelClientDescription(tunnel: Tunnel): string {
  if (tunnel.mode === "tunnel") {
    return "客户端＝hive 内置 frp client（frpc 为备用）：一条 `hive tunnels connect` 主动连接 Hive；protocol 只是 frp 代理类型。";
  }
  return "HTTP 隧道（代理）没有客户端：Hive 直接转发到你填写的上游地址。";
}

export type PathModeOption = {
  value: TunnelPathMode;
  label: string;
  description: string;
};

/** 路径拼接的两种语义（选项文案与创建向导/详情共用）。 */
export const PATH_MODE_OPTIONS: readonly PathModeOption[] = [
  {
    value: "prefix",
    label: "保留请求路径",
    description:
      "上游 path 作为前缀拼在请求前：上游 https://host/base + 访问 /api/users → https://host/base/api/users。",
  },
  {
    value: "strip",
    label: "剥离上游前缀",
    description:
      "访问路径以上游 path 开头时先去掉这段前缀：上游 https://host/base + 访问 /base/api → https://host/api；不在前缀下的路径原样透传。",
  },
];

/** kbps → 人话带宽（1 Mbps = 1000 kbps；整数位省小数）。 */
export function formatBandwidth(kbps: number | null | undefined): string {
  if (kbps === null || kbps === undefined || !Number.isFinite(kbps)) return "—";
  if (kbps >= 1000) {
    const mbps = kbps / 1000;
    return `${Number.isInteger(mbps) ? mbps : mbps.toFixed(1)} Mbps`;
  }
  return `${Math.max(0, Math.round(kbps))} kbps`;
}

/** kbps → Mbps 数值（滑块读数用；保留一位小数）。 */
export function kbpsToMbps(kbps: number): number {
  return Math.round((kbps / 1000) * 10) / 10;
}

/** Mbps → kbps（表单输入用；四舍五入到 kbps）。 */
export function mbpsToKbps(mbps: number): number {
  return Math.round(mbps * 1000);
}

export type BandwidthPool = {
  /** 账号总额度 */
  limitKbps: number;
  turnKbps: number;
  /** 固定预留合计（fixed 隧道独占，弹性隧道不占额度） */
  fixedKbps: number;
  /** 弹性共享池＝总额度 − TURN − 固定预留（最小 0） */
  elasticPoolKbps: number;
  /** 当前生效弹性隧道的权重之和 */
  elasticWeightTotal: number;
  /** 剩余可固定预留（＝elasticPoolKbps） */
  availableKbps: number;
  /** 已规划占用＝固定预留 + TURN 预留 */
  committedKbps: number;
  /** 固定 + TURN 超过额度（存量数据可能因额度下调出现） */
  overCommitted: boolean;
  /** 总额度里既没固定、也没进共享池的部分（正常为 0，仅超额/契约不一致时 > 0） */
  unplannedKbps: number;
};

function buildPool(
  limitKbps: number,
  turnKbps: number,
  fixedKbps: number,
  elasticPoolKbps: number,
  elasticWeightTotal: number,
  availableKbps?: number,
): BandwidthPool {
  const committedKbps = fixedKbps + turnKbps;
  return {
    limitKbps,
    turnKbps,
    fixedKbps,
    elasticPoolKbps: Math.max(0, elasticPoolKbps),
    elasticWeightTotal: Math.max(0, elasticWeightTotal),
    availableKbps: Math.max(0, availableKbps ?? elasticPoolKbps),
    committedKbps,
    overCommitted: committedKbps > limitKbps,
    unplannedKbps: Math.max(0, limitKbps - committedKbps - Math.max(0, elasticPoolKbps)),
  };
}

export function poolFromOptions(options: TunnelsOptions): BandwidthPool {
  return buildPool(
    options.accountBandwidthKbps,
    options.turnBandwidthKbps,
    options.fixedAllocatedKbps,
    options.elasticPoolKbps,
    options.elasticWeightTotal,
    options.availableKbps,
  );
}

export function poolFromBandwidth(bandwidth: TunnelBandwidth): BandwidthPool {
  return buildPool(
    bandwidth.limitKbps,
    bandwidth.turnKbps,
    bandwidth.fixedKbps,
    bandwidth.elasticPoolKbps,
    bandwidth.elasticWeightTotal,
    bandwidth.availableKbps,
  );
}

/**
 * 池子「空闲」＝共享池里当前没有被任何弹性隧道份额认领的部分。
 * `claimedKbps` 为全部生效弹性隧道份额之和；无法汇总（列表分页）时传 null → 未知。
 */
export function poolIdleKbps(
  pool: BandwidthPool,
  claimedKbps: number | null | undefined,
): number | null {
  if (claimedKbps === null || claimedKbps === undefined) return null;
  return Math.max(0, pool.elasticPoolKbps - Math.max(0, claimedKbps));
}

/** TURN 预留可设置的上限＝额度 − 固定预留（可能为负数，钳到 0）。 */
export function maxTurnKbps(pool: BandwidthPool): number {
  return Math.max(0, pool.limitKbps - pool.fixedKbps);
}

/** 固定模式新建隧道时滑块上限：min(单点最大, 剩余可固定预留)；不足下限时返回 0。 */
export function createBandwidthMax(options: TunnelsOptions): number {
  const available = Math.max(0, options.availableKbps);
  if (available < options.minBandwidthKbps) return 0;
  return Math.min(options.maxBandwidthKbps, available);
}

/** 固定模式默认值：默认档落在可用区间内，否则退回剩余量。 */
export function createBandwidthDefault(options: TunnelsOptions): number {
  const cap = createBandwidthMax(options);
  if (cap === 0) return 0;
  return Math.min(Math.max(options.defaultBandwidthKbps, options.minBandwidthKbps), cap);
}

export function bandwidthIssue(kbps: number, options: TunnelsOptions): string | null {
  if (!Number.isFinite(kbps) || !Number.isInteger(kbps)) return "带宽须为整数 kbps";
  if (kbps < options.minBandwidthKbps) {
    return `不能低于单隧道下限 ${formatBandwidth(options.minBandwidthKbps)}`;
  }
  if (kbps > options.maxBandwidthKbps) {
    return `不能高于单隧道上限 ${formatBandwidth(options.maxBandwidthKbps)}`;
  }
  if (kbps > options.availableKbps) {
    return `超过账号剩余可固定预留（剩余 ${formatBandwidth(options.availableKbps)}，弹性池不减少该余量）`;
  }
  return null;
}

/** 弹性权重校验：1–maxBandwidthWeight 的整数。 */
export function weightIssue(weight: number, options: TunnelsOptions): string | null {
  if (!Number.isFinite(weight) || !Number.isInteger(weight)) return "权重须为整数";
  if (weight < 1 || weight > options.maxBandwidthWeight) {
    return `权重须在 1–${options.maxBandwidthWeight} 之间`;
  }
  return null;
}

/**
 * 弹性份额预估（与后端同口径：整数除法向零截断）。
 *
 * - 新建：pool × weight / (当前权重和 + weight)
 * - 调整已有隧道：pool × weight / (当前权重和 − 原权重 + weight)
 *
 * 池与权重和都随其它隧道变化，所以读数一律按「当前约」表达。
 */
export function projectedElasticShare(
  pool: BandwidthPool,
  weight: number,
  options?: { replacingWeight?: number | null },
): number {
  const replacing = options?.replacingWeight ?? 0;
  const total = Math.max(0, pool.elasticWeightTotal - replacing) + Math.max(0, weight);
  if (total <= 0) return 0;
  return Math.floor((pool.elasticPoolKbps * Math.max(0, weight)) / total);
}

/** 当前生效带宽：fixed＝固定值；elastic＝服务器下发的 effectiveBandwidthKbps。 */
export function tunnelEffectiveKbps(tunnel: Tunnel): number {
  if (tunnel.bandwidthMode === "elastic") return tunnel.effectiveBandwidthKbps;
  return tunnel.bandwidthKbps;
}

/**
 * 列表/详情带宽读数：
 * - 固定：`固定 4 Mbps`
 * - 弹性：`弹性 ×2 · 当前约 5.3 Mbps`
 */
export function tunnelBandwidthText(tunnel: Tunnel): string {
  if (tunnel.bandwidthMode === "elastic") {
    const share = tunnelEffectiveKbps(tunnel);
    const shareText = share > 0 ? `当前约 ${formatBandwidth(share)}` : "当前无份额";
    return `弹性 ×${tunnel.bandwidthWeight} · ${shareText}`;
  }
  return `固定 ${formatBandwidth(tunnel.bandwidthKbps)}`;
}

/** 一份「分配方案」（创建草稿的带宽部分，或详情里正在编辑的分配）。 */
export type BandwidthDraft = {
  mode: TunnelBandwidthMode;
  /** fixed 专用 */
  fixedKbps: number;
  /** elastic 专用 */
  weight: number;
};

export type BandwidthImpact = {
  /** 固定预留的变化量（正＝多占，负＝释放） */
  fixedDeltaKbps: number;
  /** 保存后的共享池 */
  poolAfterKbps: number;
  /** 保存后的权重和（不含本隧道的新权重） */
  weightTotalAfter: number;
  /** 保存后本隧道的生效带宽（fixed＝固定值；elastic＝份额预估） */
  effectiveKbps: number;
  /** 保存前本隧道的生效带宽（新建时为 null） */
  effectiveBeforeKbps: number | null;
};

/**
 * 保存前的「影响预览」：把本次方案投影回池子，算出固定预留变化、共享池与本人份额。
 * `current` 用于编辑场景（先把自己当前占用的部分从池里撤出，再看新方案的影响）。
 */
export function bandwidthImpact(
  pool: BandwidthPool,
  next: BandwidthDraft,
  current?: BandwidthDraft | null,
): BandwidthImpact {
  const currentFixed = current?.mode === "fixed" ? current.fixedKbps : 0;
  const currentWeight = current?.mode === "elastic" ? current.weight : 0;
  const nextFixed = next.mode === "fixed" ? next.fixedKbps : 0;

  const fixedDeltaKbps = nextFixed - currentFixed;
  const fixedAfter = Math.max(0, pool.fixedKbps + fixedDeltaKbps);
  const poolAfterKbps = Math.max(0, pool.limitKbps - pool.turnKbps - fixedAfter);
  const weightTotalAfter = Math.max(0, pool.elasticWeightTotal - currentWeight);

  const effectiveKbps =
    next.mode === "fixed"
      ? next.fixedKbps
      : projectedElasticShare(
          { ...pool, elasticPoolKbps: poolAfterKbps, elasticWeightTotal: weightTotalAfter },
          next.weight,
        );

  const fixedBefore = Math.max(0, pool.fixedKbps - currentFixed);
  const effectiveBeforeKbps = current
    ? current.mode === "fixed"
      ? current.fixedKbps
      : projectedElasticShare(
          {
            ...pool,
            elasticPoolKbps: Math.max(0, pool.limitKbps - pool.turnKbps - fixedBefore),
            elasticWeightTotal: weightTotalAfter,
          },
          current.weight,
        )
    : null;

  return { fixedDeltaKbps, poolAfterKbps, weightTotalAfter, effectiveKbps, effectiveBeforeKbps };
}

/** 过期展示：null＝永不过期（与后端语义一致，不显示破折号）。 */
export function expiresLabel(value: string | null | undefined): string {
  if (!value) return "永不过期";
  return formatDateTime(value);
}

export function isNeverExpires(value: string | null | undefined): boolean {
  return !value;
}

// ---------------------------------------------------------------------------
// label
// ---------------------------------------------------------------------------

export function normalizeLabel(raw: string): string {
  return raw.trim().toLowerCase();
}

function safeLabelPattern(pattern: string): RegExp {
  try {
    return new RegExp(pattern);
  } catch {
    return /^[a-z0-9][a-z0-9-]{1,30}$/;
  }
}

export function labelIssue(raw: string, options: TunnelsOptions): string | null {
  const label = normalizeLabel(raw);
  if (!label) return "请输入公网地址前缀（label）";
  if (label.length > options.maxLabelLength) {
    return `最多 ${options.maxLabelLength} 个字符`;
  }
  if (!safeLabelPattern(options.labelPattern).test(label)) {
    return "只能使用小写字母、数字和连字符，且不能以连字符结尾";
  }
  if (options.reservedLabels.some((reserved) => reserved.toLowerCase() === label)) {
    return "该名称被系统保留，请换一个";
  }
  return null;
}

/**
 * 公网地址预览：`<label><labelSuffix>.<siteDomain>`。
 *
 * 2026-11-13 产品口径：地址带账号用户名（label=bing、账号=hiveowner →
 * bing-hiveowner.site.fde2e.com），后缀由服务端下发（options.labelSuffix），前端不拼假后缀。
 */
export function previewFqdn(label: string, options: TunnelsOptions): string {
  const normalized = normalizeLabel(label);
  if (!normalized) return options.example;
  const suffix = options.labelSuffix ?? "";
  return `${normalized}${suffix}.${options.siteDomain}`;
}

/** 拼接后的第一级域名（label + 后缀），用于说明地址长度约束。 */
export function previewSubdomain(label: string, options: TunnelsOptions): string {
  return `${normalizeLabel(label)}${options.labelSuffix ?? ""}`;
}

// ---------------------------------------------------------------------------
// proxy 目标与请求头
// ---------------------------------------------------------------------------

/** 代理目标：http(s)、禁 query/fragment、禁账号密码、path 不含 .. 或反斜杠。 */
export function proxyTargetIssue(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return "请输入上游地址";
  if (!/^https?:\/\//i.test(trimmed)) return "以 http:// 或 https:// 开头";
  if (/\s/.test(trimmed)) return "地址不能包含空格";
  let url: URL;
  try {
    url = new URL(trimmed);
  } catch {
    return "地址格式不合法";
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return "只支持 http 或 https";
  if (!url.hostname) return "缺少主机名";
  if (url.search) return "不能带 ? 查询参数（如需固定参数请用自定义请求头）";
  if (url.hash) return "不能带 # 片段";
  if (url.username || url.password) return "地址里不能包含用户名或密码";
  if (trimmed.includes("\\")) return "路径不能包含反斜杠";
  /* URL 构造会把 ../ 规范化掉，必须在原始串上判路径穿越。 */
  if (/(^\/|\/)\.\.?(\/|$)/.test(trimmed.slice(trimmed.indexOf("://") + 3).replace(/^[^/]*/, ""))) {
    return "路径不能包含 .. 或 . 段";
  }
  return null;
}

/** 从合法代理目标推导协议（创建体不重复传协议以外的值）。 */
export function protocolFromTarget(raw: string): TunnelProtocol {
  return /^http:\/\//i.test(raw.trim()) ? "http" : "https";
}

export const FORBIDDEN_HEADER_NAMES: ReadonlySet<string> = new Set([
  "host",
  "authorization",
  "proxy-authorization",
  "cookie",
  "set-cookie",
  "forwarded",
  "x-real-ip",
  "x-request-id",
  "connection",
  "upgrade",
  "te",
  "trailer",
  "transfer-encoding",
  "content-length",
  "content-encoding",
  "accept-encoding",
]);

export const FORBIDDEN_HEADER_PREFIXES: readonly string[] = ["x-forwarded-", "proxy-", "sec-"];

/** 与后端 `site.ValidateHeaderName` 同口径：小写字母/数字/连字符，≤64，且不在禁止名单。 */
export function headerNameIssue(raw: string): string | null {
  const name = raw.trim().toLowerCase();
  if (!name) return "请输入请求头名称";
  if (!/^[a-z0-9][a-z0-9-]{0,63}$/.test(name)) {
    return "名称只能包含小写字母、数字和连字符，且以字母或数字开头";
  }
  if (FORBIDDEN_HEADER_NAMES.has(name)) return "该请求头禁止由隧道注入";
  if (FORBIDDEN_HEADER_PREFIXES.some((prefix) => name.startsWith(prefix))) {
    return "该请求头族禁止由隧道注入（x-forwarded- / proxy- / sec-）";
  }
  return null;
}

/** 值校验：非空、≤ 服务端字节上限、不含 CR/LF/NUL。 */
export function headerValueIssue(raw: string, maxBytes: number): string | null {
  if (raw === "") return "值不能为空";
  if (/[\r\n\0]/.test(raw)) return "值不能包含换行或控制字符";
  const bytes = new TextEncoder().encode(raw).length;
  if (bytes > maxBytes) return `值过长（最多 ${maxBytes} 字节）`;
  return null;
}

export type HeaderRow = {
  /** 稳定行 id（React key；不参与提交）。 */
  id: string;
  name: string;
  value: string;
};

let headerRowSeq = 0;
export function newHeaderRow(name = "", value = ""): HeaderRow {
  headerRowSeq += 1;
  return { id: `h${headerRowSeq}`, name, value };
}

export type HeaderSetResult =
  | { ok: true; headers: Record<string, string> }
  | { ok: false; message: string };

/** 行编辑 → 提交 map；校验数量/重名/名称/值长度。 */
export function headersFromRows(
  rows: readonly HeaderRow[],
  options: Pick<TunnelsOptions, "maxHeaders" | "maxHeaderValueBytes">,
): HeaderSetResult {
  if (rows.length > options.maxHeaders) {
    return { ok: false, message: `最多 ${options.maxHeaders} 个自定义请求头` };
  }
  const headers: Record<string, string> = {};
  const seen = new Set<string>();
  for (const [index, row] of rows.entries()) {
    const nameIssueText = headerNameIssue(row.name);
    if (nameIssueText) return { ok: false, message: `第 ${index + 1} 行：${nameIssueText}` };
    const name = row.name.trim().toLowerCase();
    if (seen.has(name)) {
      return { ok: false, message: `请求头重复：${name}（名称不区分大小写）` };
    }
    seen.add(name);
    const valueIssueText = headerValueIssue(row.value, options.maxHeaderValueBytes);
    if (valueIssueText) return { ok: false, message: `请求头 ${name}：${valueIssueText}` };
    headers[name] = row.value;
  }
  return { ok: true, headers };
}

// ---------------------------------------------------------------------------
// tunnel 目标
// ---------------------------------------------------------------------------

/** 隧道目标 host：主机名或 IP，不含协议/端口/路径。 */
export function tunnelTargetHostIssue(raw: string): string | null {
  const host = raw.trim();
  if (!host) return "请输入本机服务地址";
  if (/^https?:\/\//i.test(host)) return "只填主机名或 IP，不要带 http://";
  if (host.includes("/")) return "只填主机名或 IP，不要带路径";
  if (host.includes(":")) return "端口请填在右侧输入框";
  if (host.includes("..")) return "主机名不能包含 ..";
  if (!/^[a-zA-Z0-9.-]+$/.test(host)) return "主机名只能包含字母、数字、点和连字符";
  return null;
}

export function tunnelTargetPortIssue(raw: string): string | null {
  const value = raw.trim();
  if (!value) return "请输入端口";
  if (!/^\d+$/.test(value)) return "端口须为 1–65535 的整数";
  const port = Number.parseInt(value, 10);
  if (port < 1 || port > 65_535) return "端口须为 1–65535 的整数";
  return null;
}

/** 隧道可用协议：由 options.tunnelProtocols 驱动；字段缺失时仅 HTTP（Wave 1b 未就绪）。 */
export function tunnelProtocols(options: Pick<TunnelsOptions, "tunnelProtocols">): TunnelProtocol[] {
  const declared = (options.tunnelProtocols ?? []).filter(
    (protocol): protocol is Extract<TunnelProtocol, "http" | "tcp"> =>
      protocol === "http" || protocol === "tcp",
  );
  return declared.length > 0 ? declared : ["http"];
}

// ---------------------------------------------------------------------------
// 创建向导状态机
// ---------------------------------------------------------------------------

export type TunnelExpiryMode = "never" | "at";

export type TunnelWizardDraft = {
  mode: TunnelMode;
  /** tunnel 可选（options.tunnelProtocols 驱动）；proxy 由 targetUrl 推导 */
  protocol: TunnelProtocol;
  targetUrl: string;
  pathMode: TunnelPathMode;
  headerRows: HeaderRow[];
  targetHost: string;
  targetPort: string;
  label: string;
  bandwidthMode: TunnelBandwidthMode;
  /** fixed 专用（elastic 时忽略） */
  bandwidthKbps: number;
  /** elastic 专用（fixed 时恒为 1） */
  bandwidthWeight: number;
  expiryMode: TunnelExpiryMode;
  /** datetime-local 值（本地墙上时间；提交前转 ISO） */
  expiresAtLocal: string;
};

/** 带宽分配模式的两种人话说明（向导/详情共用，禁各写一份）。 */
export const BANDWIDTH_MODE_OPTIONS: readonly {
  value: TunnelBandwidthMode;
  label: string;
  summary: string;
  detail: string;
}[] = [
  {
    value: "fixed",
    label: "固定带宽",
    summary: "从账号池里划走一块，只给这个隧道用。",
    detail:
      "预留后一直算作已占用（即使当前没流量）；其它隧道和弹性池都拿不走。适合对外服务、需要稳定上下限的场景。",
  },
  {
    value: "elastic",
    label: "弹性带宽",
    summary: "不占固定额度，按权重共享剩余池。",
    detail:
      "共享池＝总额度 − TURN 预留 − 所有固定预留；本隧道的份额随权重与其它弹性隧道变化，不需要预留。",
  },
];

export function initialWizardDraft(options: TunnelsOptions): TunnelWizardDraft {
  const modes = options.bandwidthModes ?? ["fixed", "elastic"];
  return {
    mode: "proxy",
    protocol: tunnelProtocols(options)[0] ?? "http",
    targetUrl: "",
    pathMode: "prefix",
    headerRows: [],
    targetHost: options.defaultTarget.host,
    targetPort: String(options.defaultTarget.port),
    label: "",
    bandwidthMode: modes.includes("fixed") ? "fixed" : "elastic",
    bandwidthKbps: createBandwidthDefault(options),
    bandwidthWeight: options.defaultBandwidthWeight ?? 1,
    expiryMode: "never",
    expiresAtLocal: "",
  };
}

/** 三步：模式 → 目标 → 名称/带宽/过期（最后一步含回顾摘要）。 */
export const WIZARD_STEP_COUNT = 3;

export type WizardStep = 0 | 1 | 2;

export const WIZARD_STEP_TITLES = ["选择模式", "填写目标", "命名与额度"] as const;

export type WizardStepIssues = {
  ok: boolean;
  /** 字段级问题（逐条人话；一次给全，避免挤牙膏式报错） */
  issues: string[];
};

/** 某一步是否可前进；返回全部问题供就地提示。 */
export function wizardStepIssues(
  step: number,
  draft: TunnelWizardDraft,
  options: TunnelsOptions,
): WizardStepIssues {
  const issues: string[] = [];
  if (step === 0) {
    if (!options.modes.includes(draft.mode)) issues.push("当前部署不支持该接入模式");
    return { ok: issues.length === 0, issues };
  }
  if (step === 1) {
    if (draft.mode === "proxy") {
      const targetIssue = proxyTargetIssue(draft.targetUrl);
      if (targetIssue) issues.push(targetIssue);
      if (!options.pathModes.includes(draft.pathMode)) issues.push("路径拼接方式不受支持");
      const headers = headersFromRows(draft.headerRows, options);
      if (!headers.ok) issues.push(headers.message);
    } else {
      const protocols = tunnelProtocols(options);
      if (!protocols.includes(draft.protocol)) issues.push("当前部署不支持该隧道协议");
      const hostIssue = tunnelTargetHostIssue(draft.targetHost);
      if (hostIssue) issues.push(hostIssue);
      const portIssue = tunnelTargetPortIssue(draft.targetPort);
      if (portIssue) issues.push(portIssue);
    }
    return { ok: issues.length === 0, issues };
  }
  const labelIssueText = labelIssue(draft.label, options);
  if (labelIssueText) issues.push(labelIssueText);
  const modes = options.bandwidthModes ?? ["fixed", "elastic"];
  if (!modes.includes(draft.bandwidthMode)) {
    issues.push("当前部署不支持该带宽分配模式");
  } else if (draft.bandwidthMode === "fixed") {
    /* 弹性模式不占额度：只有固定模式才校验可预留带宽。 */
    const quotaIssue = bandwidthIssue(draft.bandwidthKbps, options);
    if (quotaIssue) issues.push(quotaIssue);
  } else {
    const weightText = weightIssue(draft.bandwidthWeight, options);
    if (weightText) issues.push(weightText);
  }
  if (draft.expiryMode === "at") {
    const expiry = parseExpiryLocal(draft.expiresAtLocal);
    if (expiry.issue) issues.push(expiry.issue);
  }
  return { ok: issues.length === 0, issues };
}

/** datetime-local（本地墙上时间）→ ISO；过去时间拒绝（服务端同样拒绝）。 */
export function parseExpiryLocal(value: string, now: Date = new Date()): {
  iso: string | null;
  issue: string | null;
} {
  if (!value.trim()) return { iso: null, issue: "请选择到期时间，或改为「永不过期」" };
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return { iso: null, issue: "到期时间格式不合法" };
  if (date.getTime() <= now.getTime()) return { iso: null, issue: "到期时间必须晚于当前时间" };
  return { iso: date.toISOString(), issue: null };
}

/**
 * 提交体：只带当前模式需要的字段。
 *
 * 带宽按分配模式二选一：fixed 送 `bandwidthKbps`，elastic 送 `bandwidthWeight`（且不送固定值，
 * 服务端对「弹性 + 固定值」直接 400）。代理不传 targetHost，隧道不传 targetUrl/headers。
 */
export function buildCreateInput(
  draft: TunnelWizardDraft,
  options: TunnelsOptions,
): CreateTunnelInput {
  const expiry =
    draft.expiryMode === "at" ? parseExpiryLocal(draft.expiresAtLocal).iso : null;
  const base: CreateTunnelInput = {
    mode: draft.mode,
    label: normalizeLabel(draft.label),
    bandwidthMode: draft.bandwidthMode,
    ...(draft.bandwidthMode === "fixed"
      ? { bandwidthKbps: draft.bandwidthKbps }
      : { bandwidthWeight: draft.bandwidthWeight }),
    expiresAt: expiry,
  };
  if (draft.mode === "proxy") {
    const headers = headersFromRows(draft.headerRows, options);
    return {
      ...base,
      protocol: protocolFromTarget(draft.targetUrl),
      targetUrl: draft.targetUrl.trim(),
      upstreamPathMode: draft.pathMode,
      ...(headers.ok && Object.keys(headers.headers).length > 0
        ? { headers: headers.headers }
        : {}),
    };
  }
  return {
    ...base,
    protocol: tunnelProtocols(options).includes(draft.protocol) ? draft.protocol : "http",
    targetHost: draft.targetHost.trim(),
    targetPort: Number.parseInt(draft.targetPort.trim(), 10),
  };
}

// ---------------------------------------------------------------------------
// 列表展示
// ---------------------------------------------------------------------------

/** 目标列：proxy＝host + path（并列出自定义头数量）；tunnel＝host:port。 */
export function tunnelTargetText(tunnel: Tunnel): string {
  if (tunnel.mode === "proxy") {
    if (!tunnel.targetUrl) return "—";
    try {
      const url = new URL(tunnel.targetUrl);
      const path = url.pathname === "/" ? "" : url.pathname;
      return `${url.host}${path}`;
    } catch {
      return tunnel.targetUrl;
    }
  }
  if (!tunnel.targetHost) return "—";
  return `${tunnel.targetHost}:${tunnel.targetPort ?? "—"}`;
}

export function tunnelHeaderCountText(tunnel: Tunnel): string | null {
  if (tunnel.mode !== "proxy" || tunnel.headerNames.length === 0) return null;
  return `自定义头 ${tunnel.headerNames.length} 个`;
}

/**
 * 公网地址：
 * - proxy / http(s) tunnel：`https://<fqdn>`（服务端已给 `url`）；
 * - tcp tunnel：优先 `tunnel.publicUrl`；缺失但 `remotePort` 存在时用 frps 地址派生
 *   （地址本身是真实的，不猜端口）；两者都缺＝Wave 1b 未就绪，返回 null（不拼假地址）。
 */
export function tunnelPublicAddress(
  tunnel: Tunnel,
  frps?: { serverAddr: string } | null,
): string | null {
  if (tunnel.mode === "tunnel" && tunnel.protocol === "tcp") {
    if (tunnel.publicUrl) return tunnel.publicUrl;
    if (tunnel.remotePort && frps?.serverAddr) {
      return `tcp://${frps.serverAddr}:${tunnel.remotePort}`;
    }
    return null;
  }
  return tunnel.url || null;
}

/** 地址能否用浏览器直接打开（TCP 只能复制，不交给浏览器）。 */
export function isOpenableAddress(address: string | null | undefined): boolean {
  return Boolean(address && /^https?:\/\//i.test(address));
}

export function frpcFileName(label: string): string {
  const safe = normalizeLabel(label).replace(/[^a-z0-9-]/g, "") || "tunnel";
  return `frpc-${safe}.toml`;
}

/**
 * 「复制连接命令」的值：`hive tunnels connect <id>`。
 *
 * 只含隧道 id——令牌由 CLI 在运行时经凭据接口取回，绝不进剪贴板/截图/工单。
 */
export function tunnelConnectCommand(id: string): string {
  return `hive tunnels connect ${id}`;
}

/**
 * 创建/轮换响应是否带回了凭据载荷。
 *
 * 凭据此后仍可从 `GET /api/tunnels/{id}/credentials` 受控回显（每次查看写审计），
 * 所以这里的判断只决定「要不要立刻展示」，不代表「过期即不可再取」。
 */
export function hasTunnelCredentialPayload(result: {
  token?: string;
  frpcToml?: string;
}): boolean {
  return Boolean(result.token || result.frpcToml);
}

// ---------------------------------------------------------------------------
// 错误人话映射（409/400/403/503 的「下一步动作」）
// ---------------------------------------------------------------------------

export type TunnelErrorView = {
  title: string;
  message: string;
  action: string | null;
  /** 错误码只进「技术详情」 */
  code: string | null;
};

export function tunnelErrorInfo(error: unknown): TunnelErrorView {
  if (error instanceof ApiError) {
    switch (error.code) {
      case "E_BANDWIDTH_EXHAUSTED":
        return {
          title: "账号带宽额度不足",
          message:
            "剩余额度已被固定预留与 TURN 预留占满（弹性隧道不占额度）。先降低固定带宽或调小 TURN 预留，再重试本次操作。",
          action:
            "到页面顶部「调整 TURN 预留」释放预留，或把隧道改成弹性带宽（不占固定额度）。",
          code: error.code,
        };
      case "E_CREDENTIAL_NOT_REVEALABLE":
        return {
          title: "该隧道没有可回显的凭据",
          message:
            "这是早期创建的隧道，服务端没有保存可回显的密文；配置本身仍然可用，只是无法再次查看。",
          action: "轮换一次令牌即可恢复回显能力（旧令牌立即失效，需用新配置重启 frpc）。",
          code: error.code,
        };
      case "E_CONFLICT":
        return {
          title: "名称或地址已被占用",
          message: "该公网地址或同名隧道已存在。换一个名称，或先停用旧隧道再试。",
          action: "修改名称后重试；若确认是同名旧隧道，先停用它。",
          code: error.code,
        };
      case "E_VALIDATION":
      case "E_INVALID_INPUT":
        return {
          title: "提交内容未通过校验",
          message: error.message || "请检查表单中的地址、名称与带宽后重试。",
          action: "按字段提示修改后重试。",
          code: error.code,
        };
      case "E_FORBIDDEN":
        return {
          title: "当前账号没有隧道权限",
          message: error.message || "该操作需要隧道读写权限。",
          action: "联系管理员分配权限，或改用有权限的账号。",
          code: error.code,
        };
      case "E_NOT_FOUND":
        return {
          title: "隧道不存在或已被停用",
          message: "对象可能已被删除或停用，列表已过期。",
          action: "刷新列表后重试。",
          code: error.code,
        };
      case "E_UNAVAILABLE":
        return {
          title: "接入服务暂时不可用",
          message: "控制面暂时无法完成该操作；已有隧道与隧道连接不受影响。",
          action: "稍后重试；持续失败请联系管理员。",
          code: error.code,
        };
      default:
        break;
    }
    if (error.status === 409) {
      return {
        title: "操作发生冲突",
        message: error.message || "资源已存在或额度不足。",
        action: "刷新后检查额度与同名隧道，再重试。",
        code: error.code,
      };
    }
    if (error.status === 403) {
      return {
        title: "权限不足",
        message: error.message || "当前账号没有执行此操作的权限。",
        action: "联系管理员确认能力分配。",
        code: error.code,
      };
    }
    if (error.status === 503) {
      return {
        title: "接入服务暂时不可用",
        message: "数据面或加密依赖未就绪，请稍后再试。",
        action: "稍后重试；持续失败请联系管理员。",
        code: error.code,
      };
    }
    return {
      title: "操作失败",
      message: error.message || "请求失败，请稍后重试。",
      action: "稍后重试；持续失败请联系管理员。",
      code: error.code,
    };
  }
  return {
    title: "网络异常",
    message: "无法连接到服务器，请检查网络后重试。",
    action: "检查网络后重试。",
    code: null,
  };
}
