// FDE2E Hive web —— 错误监控（Bugsink BFF）客户端
//
// 契约单源：`server/internal/httpapi/apps_bugsink.go`（DTO 与路由），design §4.1
// （`/api/apps/bugsink/*` 薄 BFF：归一化 issue、cursor 分页、写动作审计）。
//
// 纪律：
// - 一律复用 `lib/api.ts::apiFetch`（cookie 会话 + `{code,message}` 错误信封 + Retry-After），
//   不在这里另造 fetch 封装。
// - **BFF 没有的能力不伪造**：上游没有 sparkline / 按时间桶的事件计数 / total，
//   所以前端不画事件密度曲线、不显示「共 N 条」假总数（见交付报告 API gap）。
// - cursor 是上游不透明串，只作内存态翻页，不回写 URL（分享链接不需要它）。
import { apiFetch } from "@/lib/api";

/* ------------------------------------------------------------------------- */
/* 类型（逐字对齐 apps_bugsink.go 的 DTO）                                      */
/* ------------------------------------------------------------------------- */

export type BugsinkProject = {
  id: number;
  slug: string;
  name: string;
  visibility: string;
  /** 归并后事件数（同一指纹累计） */
  digestedEventCount: number;
  /** 实际落库事件数（可能存在驱逐，通常 ≤ digested） */
  storedEventCount: number;
};

export type BugsinkIssue = {
  /** 上游 UUID（写动作可用；路由主键用 friendlyId） */
  id: string;
  /** 人类可读标识（OMNI-WEB-8），路由主键 */
  friendlyId: string;
  projectId: number;
  digestOrder: number;
  type: string;
  value: string;
  /** 事务 / culprit（异常发生位置） */
  transaction: string;
  digestedEventCount: number;
  storedEventCount: number;
  firstSeen: string;
  lastSeen: string;
  isResolved: boolean;
  isResolvedUnconditionally: boolean;
  isResolvedByNextRelease: boolean;
  isMuted: boolean;
  unmuteAfter?: string | null;
  fixedAt: string[];
  eventsAt: string[];
};

export type BugsinkTag = { key: string; value: string; count: number };

export type BugsinkIssueDetail = {
  issue: BugsinkIssue;
  /** 上游服务端渲染的堆栈文本（Markdown 原文；前端只做等宽原文展示，不做高亮） */
  stacktraceMd: string;
  tags: BugsinkTag[];
  /** 标签读取降级（上游失败时按块降级，不整页报错） */
  tagsDegraded: boolean;
  stacktraceDegraded: boolean;
};

export type BugsinkEventSummary = {
  id: string;
  eventId: string;
  issueId: string;
  projectId: number;
  grouping: number;
  timestamp: string;
  ingestedAt: string;
  digestedAt: string;
  digestOrder: number;
};

export type BugsinkEventDetail = BugsinkEventSummary & {
  stacktraceMd: string;
  /** Sentry 事件数据（BFF 已脱敏：remote_addr/授权头/cookie/URL 查询串） */
  data: Record<string, unknown>;
};

export type BugsinkHistoryItem = {
  id: number;
  kind: string;
  timestamp: string;
  /** 评论正文（仅 manual_annotation 有值） */
  comment: string;
  /** 上游操作者；service token 写入时为 null（Hive 侧以审计为准） */
  userDisplayName?: string | null;
  triggeringEvent?: string | null;
  metadata: Record<string, unknown>;
};

export type BugsinkPage<T> = {
  items: T[];
  /** 下一页游标（空串表示没有更多） */
  nextCursor: string;
  /** 上游没有 total，只能表达「还有更多」 */
  hasMore: boolean;
};

export type BugsinkSetup = { slug: string; dsn: string };

export type BugsinkAction =
  | "resolve"
  | "resolve-next"
  | "resolve-latest"
  | "mute"
  | "mute-for"
  | "mute-until"
  | "unmute";

export type BugsinkActionResponse = { ok: boolean; friendlyId: string; action: string };

export type BugsinkCommentResponse = { ok: boolean; friendlyId: string };

export type BugsinkBatchItemResult = {
  index: number;
  issueId: string;
  friendlyId?: string;
  action: string;
  ok: boolean;
  errorCode?: string;
  message?: string;
};

export type BugsinkBatchResponse = {
  items: BugsinkBatchItemResult[];
  okCount: number;
  failedCount: number;
};

/** 列表状态：上游 state 语义（BFF 直传 unresolved/resolved/muted） */
export type BugsinkIssueStatus = "unresolved" | "resolved" | "muted";

/** 排序：BFF 允许 last_seen | most_events | digest_order */
export type BugsinkIssueSort = "last_seen" | "most_events" | "digest_order";

export type BugsinkIssueQuery = {
  project?: string;
  status?: BugsinkIssueStatus;
  q?: string;
  sort?: BugsinkIssueSort;
  order?: "asc" | "desc";
  cursor?: string;
  pageSize?: number;
};

export type BugsinkBatchInput = { issueId: string; action: BugsinkAction };

/** `mute-for` 的周期体（BFF 接受 periodName/nrOfPeriods 或 snake_case 别名） */
export type BugsinkMutePeriod = {
  periodName: "day" | "week" | "month";
  nrOfPeriods: number;
};

/* ------------------------------------------------------------------------- */
/* 请求                                                                        */
/* ------------------------------------------------------------------------- */

function toQuery(params: Record<string, string | number | undefined | null>): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === "") continue;
    search.set(key, String(value));
  }
  const query = search.toString();
  return query ? `?${query}` : "";
}

function issuePath(issueId: string): string {
  return `/api/apps/bugsink/issues/${encodeURIComponent(issueId)}`;
}

export const bugsinkApi = {
  projects(): Promise<{ items: BugsinkProject[] }> {
    return apiFetch<{ items: BugsinkProject[] }>("/api/apps/bugsink/projects");
  },

  issues(query: BugsinkIssueQuery): Promise<BugsinkPage<BugsinkIssue>> {
    return apiFetch<BugsinkPage<BugsinkIssue>>(
      `/api/apps/bugsink/issues${toQuery({
        project: query.project,
        status: query.status,
        q: query.q,
        sort: query.sort,
        order: query.order,
        cursor: query.cursor,
        pageSize: query.pageSize,
      })}`,
    );
  },

  issue(issueId: string): Promise<BugsinkIssueDetail> {
    return apiFetch<BugsinkIssueDetail>(issuePath(issueId));
  },

  events(issueId: string, cursor = "", pageSize = 20): Promise<BugsinkPage<BugsinkEventSummary>> {
    return apiFetch<BugsinkPage<BugsinkEventSummary>>(
      `${issuePath(issueId)}/events${toQuery({ cursor, pageSize })}`,
    );
  },

  event(eventId: string): Promise<BugsinkEventDetail> {
    return apiFetch<BugsinkEventDetail>(`/api/apps/bugsink/events/${encodeURIComponent(eventId)}`);
  },

  history(issueId: string, cursor = "", pageSize = 20): Promise<BugsinkPage<BugsinkHistoryItem>> {
    return apiFetch<BugsinkPage<BugsinkHistoryItem>>(
      `${issuePath(issueId)}/history${toQuery({ cursor, pageSize })}`,
    );
  },

  setup(project: string): Promise<BugsinkSetup> {
    return apiFetch<BugsinkSetup>(`/api/apps/bugsink/setup/${encodeURIComponent(project)}`);
  },

  comment(issueId: string, comment: string): Promise<BugsinkCommentResponse> {
    return apiFetch<BugsinkCommentResponse>(`${issuePath(issueId)}/comments`, {
      method: "POST",
      body: JSON.stringify({ comment }),
    });
  },

  action(
    issueId: string,
    action: BugsinkAction,
    period?: BugsinkMutePeriod,
  ): Promise<BugsinkActionResponse> {
    return apiFetch<BugsinkActionResponse>(`${issuePath(issueId)}/actions/${action}`, {
      method: "POST",
      body: JSON.stringify(
        action === "mute-for" && period
          ? { periodName: period.periodName, nrOfPeriods: period.nrOfPeriods }
          : {},
      ),
    });
  },

  batch(items: BugsinkBatchInput[]): Promise<BugsinkBatchResponse> {
    return apiFetch<BugsinkBatchResponse>("/api/apps/bugsink/issues/batch", {
      method: "POST",
      body: JSON.stringify({ items }),
    });
  },
};
