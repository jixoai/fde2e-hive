// FDE2E Hive web —— 接入点纯逻辑（格式化 / 校验 / 向导状态机 / 配额计算）
//
// 「接入点」＝域名与通道合并后的单一资源（change hive-endpoint-unify）：
// - proxy：公网 URL 经 Hive 转发到上游 http(s) 服务（可带 path 与自定义请求头）；
// - tunnel：本机服务经 frpc 穿透到公网（一次性令牌只在创建/轮换响应出现）。
//
// 纪律：
// - 规则数值**全部**来自 `GET /api/endpoints/options`（label 正则/保留字、带宽上下限、
//   额度/预留/剩余、最大头数量与值长度、隧道默认目标、frps 信息）；本文件不硬编码。
// - 前端校验只做「提前说人话」，服务端仍是唯一裁决方（错误映射见 `endpointErrorInfo`）。
// - 不造数据：TCP 隧道字段（tunnelProtocols / tcpPortRange / publicUrl / remotePort）
//   属 Wave 1b 契约，字段缺失时只提供 HTTP 且在 UI 明确说明，不拼假地址。
import type {
  CreateEndpointInput,
  Endpoint,
  EndpointBandwidth,
  EndpointMode,
  EndpointPathMode,
  EndpointProtocol,
  EndpointStatus,
  EndpointsOptions,
} from "@/lib/api";
import { ApiError } from "@/lib/api";
import { formatDateTime } from "@/lib/format";

export const ENDPOINT_MODE_LABEL: Record<EndpointMode, string> = {
  proxy: "代理",
  tunnel: "隧道",
};

export const ENDPOINT_MODE_PURPOSE: Record<EndpointMode, string> = {
  proxy: "把一个已有的公网服务转发到你的专属地址，可附加路径与请求头。",
  tunnel: "把本机正在运行的服务（如 Omni）穿透到公网，客户端用 frpc 连接。",
};

export const ENDPOINT_STATUS_LABEL: Record<EndpointStatus, string> = {
  active: "生效中",
  revoked: "已停用",
  expired: "已过期",
};

export const ENDPOINT_PROTOCOL_LABEL: Record<EndpointProtocol, string> = {
  http: "HTTP",
  https: "HTTPS",
  tcp: "TCP",
};

export type PathModeOption = {
  value: EndpointPathMode;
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

export type BandwidthQuota = {
  limitKbps: number;
  allocatedKbps: number;
  turnKbps: number;
  availableKbps: number;
  /** 已分配 + TURN 预留（占用量） */
  usedKbps: number;
  /** 占用已超过额度（存量数据可能因额度下调出现） */
  overCommitted: boolean;
};

function buildQuota(
  limitKbps: number,
  allocatedKbps: number,
  turnKbps: number,
  availableKbps?: number,
): BandwidthQuota {
  const usedKbps = allocatedKbps + turnKbps;
  const remaining = availableKbps ?? limitKbps - usedKbps;
  return {
    limitKbps,
    allocatedKbps,
    turnKbps,
    availableKbps: Math.max(0, remaining),
    usedKbps,
    overCommitted: usedKbps > limitKbps,
  };
}

export function quotaFromOptions(options: EndpointsOptions): BandwidthQuota {
  return buildQuota(
    options.accountBandwidthKbps,
    options.allocatedKbps,
    options.turnBandwidthKbps,
    options.availableKbps,
  );
}

export function quotaFromBandwidth(bandwidth: EndpointBandwidth): BandwidthQuota {
  return buildQuota(
    bandwidth.limitKbps,
    bandwidth.allocatedKbps,
    bandwidth.turnKbps,
    bandwidth.availableKbps,
  );
}

/** TURN 预留可设置的上限＝额度 − 已分配（可能为负数，钳到 0）。 */
export function maxTurnKbps(quota: BandwidthQuota): number {
  return Math.max(0, quota.limitKbps - quota.allocatedKbps);
}

/** 新建接入点时滑块上限：min(单点最大, 剩余可分配)；不足最小带宽时返回 0。 */
export function createBandwidthMax(options: EndpointsOptions): number {
  const available = Math.max(0, options.availableKbps);
  if (available < options.minBandwidthKbps) return 0;
  return Math.min(options.maxBandwidthKbps, available);
}

/** 创建带宽的默认值：默认档落在可用区间内，否则退回剩余量。 */
export function createBandwidthDefault(options: EndpointsOptions): number {
  const cap = createBandwidthMax(options);
  if (cap === 0) return 0;
  return Math.min(Math.max(options.defaultBandwidthKbps, options.minBandwidthKbps), cap);
}

export function bandwidthIssue(kbps: number, options: EndpointsOptions): string | null {
  if (!Number.isFinite(kbps) || !Number.isInteger(kbps)) return "带宽须为整数 kbps";
  if (kbps < options.minBandwidthKbps) {
    return `不能低于单接入点下限 ${formatBandwidth(options.minBandwidthKbps)}`;
  }
  if (kbps > options.maxBandwidthKbps) {
    return `不能高于单接入点上限 ${formatBandwidth(options.maxBandwidthKbps)}`;
  }
  if (kbps > options.availableKbps) {
    return `超过账号剩余可分配带宽（剩余 ${formatBandwidth(options.availableKbps)}）`;
  }
  return null;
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

export function labelIssue(raw: string, options: EndpointsOptions): string | null {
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

export function previewFqdn(label: string, options: EndpointsOptions): string {
  const normalized = normalizeLabel(label);
  return normalized ? `${normalized}.${options.siteDomain}` : options.example;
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
export function protocolFromTarget(raw: string): EndpointProtocol {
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
  if (FORBIDDEN_HEADER_NAMES.has(name)) return "该请求头禁止由接入点注入";
  if (FORBIDDEN_HEADER_PREFIXES.some((prefix) => name.startsWith(prefix))) {
    return "该请求头族禁止由接入点注入（x-forwarded- / proxy- / sec-）";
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
  options: Pick<EndpointsOptions, "maxHeaders" | "maxHeaderValueBytes">,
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
export function tunnelProtocols(options: Pick<EndpointsOptions, "tunnelProtocols">): EndpointProtocol[] {
  const declared = (options.tunnelProtocols ?? []).filter(
    (protocol): protocol is Extract<EndpointProtocol, "http" | "tcp"> =>
      protocol === "http" || protocol === "tcp",
  );
  return declared.length > 0 ? declared : ["http"];
}

// ---------------------------------------------------------------------------
// 创建向导状态机
// ---------------------------------------------------------------------------

export type EndpointExpiryMode = "never" | "at";

export type EndpointWizardDraft = {
  mode: EndpointMode;
  /** tunnel 可选（options.tunnelProtocols 驱动）；proxy 由 targetUrl 推导 */
  protocol: EndpointProtocol;
  targetUrl: string;
  pathMode: EndpointPathMode;
  headerRows: HeaderRow[];
  targetHost: string;
  targetPort: string;
  label: string;
  bandwidthKbps: number;
  expiryMode: EndpointExpiryMode;
  /** datetime-local 值（本地墙上时间；提交前转 ISO） */
  expiresAtLocal: string;
};

export function initialWizardDraft(options: EndpointsOptions): EndpointWizardDraft {
  return {
    mode: "proxy",
    protocol: tunnelProtocols(options)[0] ?? "http",
    targetUrl: "",
    pathMode: "prefix",
    headerRows: [],
    targetHost: options.defaultTarget.host,
    targetPort: String(options.defaultTarget.port),
    label: "",
    bandwidthKbps: createBandwidthDefault(options),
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
  draft: EndpointWizardDraft,
  options: EndpointsOptions,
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
  const quotaIssue = bandwidthIssue(draft.bandwidthKbps, options);
  if (quotaIssue) issues.push(quotaIssue);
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

/** 提交体：只带当前模式需要的字段（代理不传 targetHost，隧道不传 targetUrl/headers）。 */
export function buildCreateInput(
  draft: EndpointWizardDraft,
  options: EndpointsOptions,
): CreateEndpointInput {
  const expiry =
    draft.expiryMode === "at" ? parseExpiryLocal(draft.expiresAtLocal).iso : null;
  const base: CreateEndpointInput = {
    mode: draft.mode,
    label: normalizeLabel(draft.label),
    bandwidthKbps: draft.bandwidthKbps,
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
export function endpointTargetText(endpoint: Endpoint): string {
  if (endpoint.mode === "proxy") {
    if (!endpoint.targetUrl) return "—";
    try {
      const url = new URL(endpoint.targetUrl);
      const path = url.pathname === "/" ? "" : url.pathname;
      return `${url.host}${path}`;
    } catch {
      return endpoint.targetUrl;
    }
  }
  if (!endpoint.targetHost) return "—";
  return `${endpoint.targetHost}:${endpoint.targetPort ?? "—"}`;
}

export function endpointHeaderCountText(endpoint: Endpoint): string | null {
  if (endpoint.mode !== "proxy" || endpoint.headerNames.length === 0) return null;
  return `自定义头 ${endpoint.headerNames.length} 个`;
}

/**
 * 公网地址：
 * - proxy / http(s) tunnel：`https://<fqdn>`（服务端已给 `url`）；
 * - tcp tunnel：优先 `endpoint.publicUrl`；缺失但 `remotePort` 存在时用 frps 地址派生
 *   （地址本身是真实的，不猜端口）；两者都缺＝Wave 1b 未就绪，返回 null（不拼假地址）。
 */
export function endpointPublicAddress(
  endpoint: Endpoint,
  frps?: { serverAddr: string } | null,
): string | null {
  if (endpoint.mode === "tunnel" && endpoint.protocol === "tcp") {
    if (endpoint.publicUrl) return endpoint.publicUrl;
    if (endpoint.remotePort && frps?.serverAddr) {
      return `tcp://${frps.serverAddr}:${endpoint.remotePort}`;
    }
    return null;
  }
  return endpoint.url || null;
}

/** 地址能否用浏览器直接打开（TCP 只能复制，不交给浏览器）。 */
export function isOpenableAddress(address: string | null | undefined): boolean {
  return Boolean(address && /^https?:\/\//i.test(address));
}

export function frpcFileName(label: string): string {
  const safe = normalizeLabel(label).replace(/[^a-z0-9-]/g, "") || "endpoint";
  return `frpc-${safe}.toml`;
}

/** 一次性凭据在关闭后不可再取：调用方必须在关闭时清空结果。 */
export function hasOneTimeCredentials(result: {
  token?: string;
  frpcToml?: string;
}): boolean {
  return Boolean(result.token || result.frpcToml);
}

// ---------------------------------------------------------------------------
// 错误人话映射（409/400/403/503 的「下一步动作」）
// ---------------------------------------------------------------------------

export type EndpointErrorView = {
  title: string;
  message: string;
  action: string | null;
  /** 错误码只进「技术详情」 */
  code: string | null;
};

export function endpointErrorInfo(error: unknown): EndpointErrorView {
  if (error instanceof ApiError) {
    switch (error.code) {
      case "E_BANDWIDTH_EXHAUSTED":
        return {
          title: "账号带宽额度不足",
          message:
            "余额已被生效接入点与 TURN 预留占满。先降低其它接入点的带宽或调小 TURN 预留，再重试本次操作。",
          action: "到页面顶部「调整 TURN 预留」释放预留，或在接入点详情里降低带宽。",
          code: error.code,
        };
      case "E_CONFLICT":
        return {
          title: "名称或地址已被占用",
          message: "该公网地址或同名接入点已存在。换一个名称，或先停用旧接入点再试。",
          action: "修改名称后重试；若确认是同名旧接入点，先停用它。",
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
          title: "当前账号没有接入点权限",
          message: error.message || "该操作需要接入点读写权限。",
          action: "联系管理员分配权限，或改用有权限的账号。",
          code: error.code,
        };
      case "E_NOT_FOUND":
        return {
          title: "接入点不存在或已被停用",
          message: "对象可能已被删除或停用，列表已过期。",
          action: "刷新列表后重试。",
          code: error.code,
        };
      case "E_UNAVAILABLE":
        return {
          title: "接入服务暂时不可用",
          message: "控制面暂时无法完成该操作；已有接入点与隧道连接不受影响。",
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
        action: "刷新后检查额度与同名接入点，再重试。",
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
