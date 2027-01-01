// FDE2E Hive web —— 技能库 BFF 数据层（hive-app-integrations S4）
//
// 契约源：`server/internal/httpapi/apps_skills.go` 的 DTO（camelCase 外层键，
// `tags`/`lineage`/`exec` 是上游 manifest 的透传 map，内部键仍是 snake_case）。
// 页面只消费本文件的类型与助手；不在此文件重复页面外的第二份接口定义。
//
// 事实纪律（产品报告 §0.3）：
// - Skill 是资产，不是商品：没有版本历史、评分、下载量排行、安装命令；
// - 获取路径只有三条：订阅同步（t1-push）、tar.gz 下载、按需注入（t2-contextual）；
// - 账本没有 actor（上游恒为 system），页面显示「系统」；
// - 已撤回（revokedAt）不得显示为「已发布」——展示态以 `revokedAt` 优先。
import { ApiError, apiFetch } from "@/lib/api";
import { errorInfo, type ErrorInfo } from "@/lib/errors";
import { withUrlTokenQuery } from "@/lib/url-token";

export type SkillsTags = Record<string, string[]>;

export type SkillLineageChainEntry = {
  peer?: string;
  content_hash?: string;
  note?: string;
};

export type SkillLineage = {
  origin_peer?: string;
  distilled_from?: string;
  chain?: SkillLineageChainEntry[];
};

export type SkillScanned = {
  status?: string;
  critical_secrets?: boolean;
  ts?: string;
};

export type SkillExec = {
  has_scripts?: boolean;
  deps?: string[];
  scanned?: SkillScanned;
};

export type SkillCard = {
  name: string;
  version: string;
  description: string;
  deliveryClass: string;
  tags: SkillsTags;
  license: string;
  lineage: SkillLineage;
  contentHash: string;
  exec: SkillExec;
  state: string;
  updatedAt: string;
  /** 治理面字段（公开目录不返回）。 */
  createdAt?: string;
  revokedAt?: string | null;
  revokeReason?: string | null;
  scanFindings?: unknown[];
  files?: string[];
  metadata?: Record<string, unknown>;
};

export type SkillCatalogResponse = {
  items: SkillCard[];
  total: number;
  page: number;
  pageSize: number;
};

export type SkillContentResponse = {
  name: string;
  version: string;
  content: string;
  contentHash: string;
};

export type SkillFileEntry = {
  path: string;
  type: string;
  size: number;
};

export type SkillFilesResponse = { entries: SkillFileEntry[] };

export type SkillFeedback = {
  id: number;
  status: string;
  kind?: string | null;
  message: string;
  contact?: string | null;
  skillName?: string | null;
  createdAt: string;
};

export type SkillMiss = {
  domain: string;
  count: number;
  lastAt: string;
};

export type SkillInboxResponse = {
  pendingPublish: SkillCard[];
  feedback: SkillFeedback[];
  miss: SkillMiss[];
  /** 读取失败的聚合块：pendingPublish | feedback | miss */
  degraded: string[];
};

export type SkillActivityEvent = {
  id: number;
  ts: string;
  type: string;
  skillId?: string | null;
  domain?: string | null;
  contentHash?: string | null;
  source?: string | null;
  count?: number | null;
  detail: Record<string, unknown>;
  actor: string;
};

export type SkillActivityResponse = {
  items: SkillActivityEvent[];
  total: number;
  page: number;
  pageSize: number;
  /** 是否在 BFF 侧按技能过滤（上游账本无该过滤参数）。 */
  filtered: boolean;
};

export type SkillNodeInfo = {
  ok: boolean;
  service: string;
  originPeer: string;
  publicKey: string;
  keyFingerprint: string;
  algorithm: string;
  ts: string;
};

export type SkillPeer = {
  peerKey: string;
  policyConfigured: boolean;
  lastSeenAt?: string | null;
};

export type SkillNetworkResponse = {
  node: SkillNodeInfo;
  peers: SkillPeer[];
  nodeDegraded: boolean;
  peersDegraded: boolean;
};

export type SkillCatalogQuery = {
  q?: string;
  tag?: string;
  page: number;
  pageSize: number;
};

export type SkillActivityQuery = {
  type?: string;
  skill?: string;
  page: number;
  pageSize: number;
};

function withQuery(path: string, params: Record<string, string | number | undefined>): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === "") continue;
    search.set(key, String(value));
  }
  const query = search.toString();
  return query ? `${path}?${query}` : path;
}

/**
 * 技能名是类别树（`a/b/c`），路径段整体百分号编码后再拼到单段路径参数上；
 * BFF 的 canonicalizeAppSkillPaths 会把原始的 `/` 形式折叠成同一个 `%2F` 单段。
 */
function skillPath(name: string, suffix = ""): string {
  return `/api/apps/skills/skills/${encodeURIComponent(name)}${suffix}`;
}

export const skillsApi = {
  catalog: (query: SkillCatalogQuery) =>
    apiFetch<SkillCatalogResponse>(
      withQuery("/api/apps/skills/catalog", {
        q: query.q,
        tag: query.tag,
        page: query.page,
        page_size: query.pageSize,
      }),
    ),
  detail: (name: string) => apiFetch<SkillCard>(skillPath(name)),
  content: (name: string) => apiFetch<SkillContentResponse>(skillPath(name, "/content")),
  files: (name: string) => apiFetch<SkillFilesResponse>(skillPath(name, "/files")),
  inbox: () => apiFetch<SkillInboxResponse>("/api/apps/skills/inbox"),
  activity: (query: SkillActivityQuery) =>
    apiFetch<SkillActivityResponse>(
      withQuery("/api/apps/skills/activity", {
        type: query.type,
        skill: query.skill,
        page: query.page,
        page_size: query.pageSize,
      }),
    ),
  network: () => apiFetch<SkillNetworkResponse>("/api/apps/skills/network"),
  /**
   * 下载是浏览器原生导航（BFF 流式转发、带 Content-Disposition），
   * 不能用 apiFetch（会把二进制读成 JSON）。锚点可直接用这个 URL；
   * URL 令牌模式下原生锚点无法设 X-Hive-Token 头，追加 token 查询参数。
   */
  downloadUrl: (name: string) => withUrlTokenQuery(skillPath(name, "/download")),
};

// ---------------------------------------------------------------------------
// 错误分型（应用类错误码 → 人话；其余交给 lib/errors.ts 的通用分型）
// ---------------------------------------------------------------------------

const APP_ERRORS: Record<string, ErrorInfo> = {
  E_APP_NOT_CONFIGURED: {
    title: "技能库尚未接入",
    hint: "管理员还没有为 Hive 配置技能库服务地址或凭据；配置完成后本页会自动可用。",
    action: "contact",
    code: "E_APP_NOT_CONFIGURED",
    message: "该应用尚未接入 Hive",
  },
  E_APP_UNAVAILABLE: {
    title: "技能库暂时不可用",
    hint: "上游技能服务未响应或正在维护；请稍后重试，持续出现请联系管理员。",
    action: "retry",
    code: "E_APP_UNAVAILABLE",
    message: "应用暂时不可用，请稍后重试",
  },
  E_APP_UPSTREAM_DENIED: {
    title: "技能库拒绝了本次访问",
    hint: "Hive 持有的技能库凭据缺少所需能力（或已被吊销）；请联系管理员重新配置。",
    action: "contact",
    code: "E_APP_UPSTREAM_DENIED",
    message: "应用拒绝了本次访问",
  },
};

/**
 * 技能库错误 → 分型。应用类错误码优先（`E_APP_*`），其余回退通用分型。
 * 上游错误原文不上一级视图：通用分型的 `message` 只用服务端人话句。
 */
export function skillsErrorInfo(error: unknown): ErrorInfo {
  if (error instanceof ApiError) {
    const mapped = APP_ERRORS[error.code];
    if (mapped) {
      return {
        ...mapped,
        message: mapped.message,
        retryAfterSec: error.retryAfterSec ?? mapped.retryAfterSec,
      };
    }
  }
  return errorInfo(error);
}

/** 是否为「凭据不足/未配置」类错误（文件树/下载给专门的申请提示）。 */
export function isSkillsCredentialError(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    (error.code === "E_APP_UPSTREAM_DENIED" || error.code === "E_APP_NOT_CONFIGURED")
  );
}

// ---------------------------------------------------------------------------
// 展示助手（页面不自写状态三元/英文枚举）
// ---------------------------------------------------------------------------

/** 有效状态：已撤回优先于上游 state（防止 revoked 被显示成「已发布」）。 */
export function effectiveSkillState(card: Pick<SkillCard, "state" | "revokedAt">): string {
  if (card.revokedAt) return "revoked";
  return card.state || "unknown";
}

export function deliveryClassLabel(value: string | null | undefined): string {
  if (value === "t1-push") return "订阅同步（T1）";
  if (value === "t2-contextual") return "按需注入（T2）";
  return value ? value : "未标注投递方式";
}

export type ScanMeta = { tone: "success" | "warning" | "danger" | "neutral"; label: string };

/** 扫描门结论（exec.scanned.status）；缺失按「未扫描」呈现，不默认放行。 */
export function scanMeta(scanned: SkillScanned | null | undefined): ScanMeta {
  switch (scanned?.status) {
    case "pass":
      return { tone: "success", label: "已扫描" };
    case "fail":
      return { tone: "danger", label: "扫描未通过" };
    case "unavailable":
      return { tone: "warning", label: "扫描不可用" };
    case "not_scanned":
    default:
      return { tone: "neutral", label: "未扫描" };
  }
}

/** 技能分类＝技能名第一段（类别树命名空间）。 */
export function skillCategory(name: string): string {
  return name.split("/")[0] ?? name;
}

/** 标签展平（保持 domains/app_ids/intents 分组顺序，去重）。 */
export function skillTagValues(tags: SkillsTags | null | undefined): string[] {
  if (!tags) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const group of ["domains", "app_ids", "intents"]) {
    for (const value of tags[group] ?? []) {
      if (!value || seen.has(value)) continue;
      seen.add(value);
      out.push(value);
    }
  }
  for (const [group, values] of Object.entries(tags)) {
    if (group === "domains" || group === "app_ids" || group === "intents") continue;
    for (const value of values) {
      if (!value || seen.has(value)) continue;
      seen.add(value);
      out.push(value);
    }
  }
  return out;
}

/** 出身履历 → 可读行（无记录时返回空数组，由页面给「未记录」）。 */
export function lineageLines(lineage: SkillLineage | null | undefined): string[] {
  if (!lineage) return [];
  const out: string[] = [];
  if (lineage.origin_peer) out.push(`出身节点：${lineage.origin_peer}`);
  if (lineage.distilled_from) out.push(`蒸馏自：${lineage.distilled_from}`);
  for (const entry of lineage.chain ?? []) {
    const parts = [entry.peer].filter(Boolean);
    // 流转链里的历史指纹只做摘要展示（完整内容指纹在「内容指纹」行，可复制）。
    if (entry.content_hash) parts.push(`${entry.content_hash.slice(0, 18)}…`);
    if (entry.note) parts.push(entry.note);
    if (parts.length > 0) out.push(`流转：${parts.join(" · ")}`);
  }
  return out;
}

export function formatBytes(size: number): string {
  if (!Number.isFinite(size) || size <= 0) return "—";
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
  return `${(size / (1024 * 1024)).toFixed(1)} MB`;
}

export type FileTreeRow = SkillFileEntry & { depth: number; name: string };

/**
 * 文件树行：按路径深度缩进；目录先于文件、同级按名称排序。
 * BFF 直接给平面 entries（含目录项），不做第二次树结构重建。
 */
export function fileTreeRows(entries: SkillFileEntry[]): FileTreeRow[] {
  return entries
    .map((entry) => {
      const segments = entry.path.split("/").filter(Boolean);
      return {
        ...entry,
        depth: Math.max(0, segments.length - 1),
        name: segments.at(-1) ?? entry.path,
      };
    })
    .sort((left, right) => {
      if (left.depth !== right.depth) return left.depth - right.depth;
      if (left.type !== right.type) return left.type === "directory" ? -1 : 1;
      return left.path.localeCompare(right.path);
    });
}

// ---------------------------------------------------------------------------
// 账本事件（8 类；口径＝上游 ledger-event schema）
// ---------------------------------------------------------------------------

export const SKILL_ACTIVITY_TYPES = [
  { value: "", label: "全部类型" },
  { value: "query", label: "查询" },
  { value: "download", label: "下载" },
  { value: "sync_pull", label: "同步拉取" },
  { value: "miss_signal", label: "缺口信号" },
  { value: "revoke", label: "吊销" },
  { value: "feedback", label: "反馈" },
  { value: "grant_change", label: "授权变更" },
  { value: "scan", label: "扫描" },
] as const;

export function activityTypeLabel(type: string): string {
  return SKILL_ACTIVITY_TYPES.find((entry) => entry.value === type)?.label ?? type;
}

export function activitySourceLabel(source: string | null | undefined): string {
  switch (source) {
    case "webui":
      return "网页";
    case "mcp":
      return "MCP";
    case "sync":
      return "同步";
    case undefined:
    case null:
    case "":
      return "—";
    default:
      return source;
  }
}

/** 账本事件语气（语义色族单源；吊销/缺口是警示，授权变更/扫描是信息）。 */
export function activityTypeTone(
  type: string,
): "success" | "warning" | "danger" | "info" | "neutral" {
  switch (type) {
    case "revoke":
      return "danger";
    case "miss_signal":
      return "warning";
    case "grant_change":
    case "scan":
      return "info";
    case "download":
    case "sync_pull":
      return "success";
    default:
      return "neutral";
  }
}

/** 账本没有 actor（上游只记 peer/凭据 hash）；空值显示「系统」，不编造人名。 */
export function activityActorLabel(actor: string | null | undefined): string {
  const value = actor?.trim();
  return value ? value : "系统";
}

/** 反馈状态（治理面）：new | done。 */
export function feedbackStatusLabel(status: string): string {
  if (status === "new") return "待处理";
  if (status === "done") return "已处理";
  return status;
}
