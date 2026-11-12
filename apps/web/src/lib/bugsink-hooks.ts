// FDE2E Hive web —— 错误监控服务端状态（TanStack Query 5）
//
// 与 `lib/hooks.ts` 分文件而不是追加：本组只服务 Bugsink 应用页（项目/issue/事件/历史/DSN），
// `lib/hooks.ts` 是控制台主资源（账户/令牌/接入点/审计）的单源，两边失效边界不同。
//
// 失效策略：写动作（处置 / 评论 / 批量）成功后统一失效 `["apps","bugsink"]` 前缀——
// issue 列表、详情、历史互相影响，逐键失效容易漏（列表状态变了详情没变＝页面说谎）。
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";

import {
  bugsinkApi,
  type BugsinkAction,
  type BugsinkBatchInput,
  type BugsinkIssueQuery,
  type BugsinkIssueSort,
  type BugsinkIssueStatus,
  type BugsinkMutePeriod,
} from "@/lib/bugsink-api";

export const bugsinkKeys = {
  all: ["apps", "bugsink"] as const,
  projects: ["apps", "bugsink", "projects"] as const,
  issues: (params: UseBugsinkIssuesParams) => ["apps", "bugsink", "issues", params] as const,
  issue: (issueId: string) => ["apps", "bugsink", "issue", issueId] as const,
  events: (issueId: string) => ["apps", "bugsink", "events", issueId] as const,
  event: (eventId: string) => ["apps", "bugsink", "event", eventId] as const,
  history: (issueId: string) => ["apps", "bugsink", "history", issueId] as const,
  setup: (project: string) => ["apps", "bugsink", "setup", project] as const,
};

function invalidateBugsink(queryClient: QueryClient): void {
  void queryClient.invalidateQueries({ queryKey: bugsinkKeys.all });
}

export type UseBugsinkIssuesParams = {
  /** 项目 id 或 slug；空串＝全部项目 */
  project: string;
  status: BugsinkIssueStatus;
  q: string;
  sort: BugsinkIssueSort;
  order: "asc" | "desc";
};

/** 项目列表（一次取全量；筛选在客户端做，BFF 没有 projects 搜索参数）。 */
export function useBugsinkProjects() {
  return useQuery({
    queryKey: bugsinkKeys.projects,
    queryFn: () => bugsinkApi.projects(),
    staleTime: 15_000,
  });
}

/**
 * issue 列表（cursor 翻页）。上游没有 total，页面只能表达「还有更多」，
 * 不显示假总数；游标只存内存态，不进 URL。
 */
export function useBugsinkIssues(params: UseBugsinkIssuesParams) {
  return useInfiniteQuery({
    queryKey: bugsinkKeys.issues(params),
    queryFn: ({ pageParam }) =>
      bugsinkApi.issues({ ...params, cursor: pageParam } satisfies BugsinkIssueQuery),
    initialPageParam: "",
    getNextPageParam: (lastPage) =>
      lastPage.hasMore && lastPage.nextCursor ? lastPage.nextCursor : undefined,
  });
}

export function useBugsinkIssue(issueId: string | undefined) {
  return useQuery({
    queryKey: bugsinkKeys.issue(issueId ?? ""),
    queryFn: () => bugsinkApi.issue(issueId as string),
    enabled: Boolean(issueId),
    staleTime: 0,
  });
}

export function useBugsinkIssueEvents(issueId: string | undefined, enabled = true) {
  return useInfiniteQuery({
    queryKey: bugsinkKeys.events(issueId ?? ""),
    queryFn: ({ pageParam }) => bugsinkApi.events(issueId as string, pageParam, 20),
    initialPageParam: "",
    getNextPageParam: (lastPage) =>
      lastPage.hasMore && lastPage.nextCursor ? lastPage.nextCursor : undefined,
    enabled: Boolean(issueId) && enabled,
  });
}

export function useBugsinkEvent(eventId: string | null) {
  return useQuery({
    queryKey: bugsinkKeys.event(eventId ?? ""),
    queryFn: () => bugsinkApi.event(eventId as string),
    enabled: Boolean(eventId),
    staleTime: 60_000,
  });
}

export function useBugsinkIssueHistory(issueId: string | undefined, enabled = true) {
  return useInfiniteQuery({
    queryKey: bugsinkKeys.history(issueId ?? ""),
    queryFn: ({ pageParam }) => bugsinkApi.history(issueId as string, pageParam, 50),
    initialPageParam: "",
    getNextPageParam: (lastPage) =>
      lastPage.hasMore && lastPage.nextCursor ? lastPage.nextCursor : undefined,
    enabled: Boolean(issueId) && enabled,
  });
}

/** 项目 DSN（仅 `bugtracker:manage`；未具备能力时调用方不应挂载查询）。 */
export function useBugsinkSetup(project: string | null, enabled = true) {
  return useQuery({
    queryKey: bugsinkKeys.setup(project ?? ""),
    queryFn: () => bugsinkApi.setup(project as string),
    enabled: Boolean(project) && enabled,
    staleTime: 60_000,
    retry: false,
  });
}

export function useBugsinkIssueAction() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (variables: {
      issueId: string;
      action: BugsinkAction;
      period?: BugsinkMutePeriod;
    }) => bugsinkApi.action(variables.issueId, variables.action, variables.period),
    onSuccess: () => invalidateBugsink(queryClient),
  });
}

export function useBugsinkComment() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (variables: { issueId: string; comment: string }) =>
      bugsinkApi.comment(variables.issueId, variables.comment),
    onSuccess: () => invalidateBugsink(queryClient),
  });
}

export function useBugsinkBatch() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (items: BugsinkBatchInput[]) => bugsinkApi.batch(items),
    onSuccess: () => invalidateBugsink(queryClient),
  });
}
