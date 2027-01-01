// FDE2E Hive web —— Webmail 服务端状态（TanStack Query + SSE）
//
// 与 `lib/hooks.ts` 分离：Webmail 由 BFF 并行开发，避免与账户/能力查询合并冲突。
// 缓存命名空间统一 `["webmail", ...]`，SSE 只失效这个命名空间。
//
// 实时：浏览器订阅 BFF `/api/mail/webmail/events`（BFF 内部用 master-user token 连
// Stalwart EventSource，单 mailbox 单上游连接 + fanout）。前端不轮询；断线由
// EventSource 自动重连 + 本文件的手动退避兜底，重连成功后整体失效一次以补齐 changes。
import { useEffect, useState } from "react";
import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
  type InfiniteData,
  type QueryKey,
} from "@tanstack/react-query";

import {
  webmailApi,
  webmailEventsUrl,
  WebmailApiError,
  type WebmailContact,
  type WebmailContactInput,
  type WebmailDraftInput,
  type WebmailDraftResult,
  type WebmailEmailLabelsInput,
  type WebmailMailboxInput,
  type WebmailMailboxResult,
  type WebmailEmail,
  type WebmailEmailsResponse,
  type WebmailEmailSummary,
  type WebmailIdentity,
  type WebmailKeywordInput,
  type WebmailMailboxResponse,
  type WebmailSendInput,
  type WebmailSendResult,
  type WebmailSession,
} from "@/lib/webmail-api";

export const webmailKeys = {
  all: ["webmail"] as const,
  session: ["webmail", "session"] as const,
  mailboxes: ["webmail", "mailboxes"] as const,
  identities: ["webmail", "identities"] as const,
  recipients: ["webmail", "recipients"] as const,
  contacts: ["webmail", "contacts"] as const,
  emailsRoot: ["webmail", "emails"] as const,
  emailRoot: ["webmail", "email"] as const,
  emails: (params: { mailbox: string | null; search: string; filter: string; limit: number }) =>
    [...webmailKeys.emailsRoot, params] as const,
  email: (id: string, remoteImages: boolean) =>
    [...webmailKeys.emailRoot, id, { remoteImages }] as const,
};

export type WebmailEmailFilter = "all" | "unread" | "starred";

/** 我的邮箱会话（含 address/status/quota/capabilities）。
 * `enabled=false` 时不发请求（如 /mail/settings 在无 mail.basic 或暂无邮箱时不探测会话）。 */
export function useWebmailSession(enabled = true) {
  return useQuery<WebmailSession>({
    queryKey: webmailKeys.session,
    queryFn: () => webmailApi.session(),
    enabled,
    retry: false,
    staleTime: 15_000,
    /* pending 不是主通道：开通是短生命周期事件，5s 轮询只为兜底 SSE/刷新；
       active 后立即停用，列表/未读仍由 SSE 驱动。 */
    refetchInterval: (query) => (query.state.data?.status === "pending" ? 5_000 : false),
  });
}

/** 邮箱（角色文件夹 + 未读数）。 */
export function useWebmailMailboxes(enabled = true) {
  return useQuery<WebmailMailboxResponse>({
    queryKey: webmailKeys.mailboxes,
    queryFn: () => webmailApi.mailboxes(),
    enabled,
    staleTime: 10_000,
  });
}

export function useWebmailIdentities(enabled = true) {
  return useQuery<WebmailIdentity[]>({
    queryKey: webmailKeys.identities,
    queryFn: () => webmailApi.identities(),
    enabled,
    staleTime: 60_000,
  });
}

export type WebmailEmailListParams = {
  /** null＝全部邮箱（搜索/浏览全库） */
  mailbox: string | null;
  search: string;
  filter: WebmailEmailFilter;
  limit: number;
};

/**
 * 邮件列表（无限分页：position/limit，加载更多）。
 *
 * `mailbox=null` 时 BFF 跨邮箱查询（「全部」搜索范围）；过滤器 `unread/starred` 由
 * BFF 映射 JMAP keyword，前端不假设已加载页之外的数据。
 */
export function useWebmailEmails(
  params: WebmailEmailListParams,
  options: { enabled?: boolean } = {},
) {
  const query = useInfiniteQuery<
    WebmailEmailsResponse,
    Error,
    InfiniteData<WebmailEmailsResponse, number>,
    QueryKey,
    number
  >({
    queryKey: webmailKeys.emails(params),
    queryFn: ({ pageParam }) =>
      webmailApi.emails({
        mailbox: params.mailbox,
        position: pageParam,
        limit: params.limit,
        search: params.search || undefined,
        unread: params.filter === "unread" || undefined,
        starred: params.filter === "starred" || undefined,
      }),
    initialPageParam: 0,
    getNextPageParam: (last) => {
      if (last.emails.length === 0) return undefined;
      const next = last.position + last.emails.length;
      if (last.total > 0 && next >= last.total) return undefined;
      if (last.emails.length < params.limit) return undefined;
      return next;
    },
    enabled: options.enabled ?? true,
    retry: false,
    staleTime: 5_000,
    placeholderData: keepPreviousData,
  });

  const emails = query.data?.pages.flatMap((page) => page.emails) ?? [];
  const total = query.data?.pages.at(-1)?.total ?? 0;
  const indexing = query.data?.pages.some((page) => page.indexing) ?? false;
  return { ...query, emails, total, indexing };
}

/** 单封邮件（HTML 已由 BFF sanitize；remoteImages=true 时请求 BFF 代理后的图片）。 */
export function useWebmailEmail(
  id: string | null,
  options: { remoteImages?: boolean; enabled?: boolean } = {},
) {
  const remoteImages = options.remoteImages ?? false;
  return useQuery<WebmailEmail>({
    queryKey: webmailKeys.email(id ?? "", remoteImages),
    queryFn: () => webmailApi.email(id as string, { remoteImages }),
    enabled: Boolean(id) && (options.enabled ?? true),
    retry: false,
    staleTime: 10_000,
    /* 从「远程图片已拦截」切到「加载图片」时，先保留上一版正文，避免读信区闪空。 */
    placeholderData: keepPreviousData,
  });
}

function applyKeywordPatch<T extends WebmailEmailSummary>(
  summary: T,
  input: WebmailKeywordInput,
): T {
  const add = new Set(input.add ?? []);
  const remove = new Set(input.remove ?? []);
  let unread = summary.unread ?? false;
  let starred = summary.starred ?? false;
  if (add.has("$seen")) unread = false;
  if (remove.has("$seen")) unread = true;
  if (add.has("$flagged")) starred = true;
  if (remove.has("$flagged")) starred = false;
  return { ...summary, unread, starred };
}

type KeywordContext = {
  lists: Array<[QueryKey, InfiniteData<WebmailEmailsResponse, number> | undefined]>;
  details: Array<[QueryKey, WebmailEmail | undefined]>;
};

/**
 * 未读/星标切换：乐观更新列表与当前读信缓存；失败回滚并整体失效。
 * keyword 白名单与 BFF 一致：`$seen` / `$flagged`。
 */
export function useSetWebmailKeywords() {
  const queryClient = useQueryClient();
  return useMutation<
    { ok: true },
    Error,
    { id: string; input: WebmailKeywordInput },
    KeywordContext
  >({
    mutationFn: ({ id, input }) => webmailApi.setKeywords(id, input),
    onMutate: async ({ id, input }) => {
      await queryClient.cancelQueries({ queryKey: webmailKeys.all });
      const lists = queryClient.getQueriesData<InfiniteData<WebmailEmailsResponse, number>>({
        queryKey: webmailKeys.emailsRoot,
      });
      const details = queryClient.getQueriesData<WebmailEmail>({
        queryKey: webmailKeys.emailRoot,
      });

      queryClient.setQueriesData<InfiniteData<WebmailEmailsResponse, number>>(
        { queryKey: webmailKeys.emailsRoot },
        (data) =>
          data
            ? {
                ...data,
                pages: data.pages.map((page) => ({
                  ...page,
                  emails: page.emails.map((email) =>
                    email.id === id ? applyKeywordPatch(email, input) : email,
                  ),
                })),
              }
            : data,
      );
      queryClient.setQueriesData<WebmailEmail>({ queryKey: webmailKeys.emailRoot }, (data) =>
        data && data.id === id ? applyKeywordPatch(data, input) : data,
      );

      return { lists, details };
    },
    onError: (_error, _variables, context) => {
      if (!context) return;
      for (const [key, data] of context.lists) queryClient.setQueryData(key, data);
      for (const [key, data] of context.details) queryClient.setQueryData(key, data);
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: webmailKeys.emailsRoot });
      void queryClient.invalidateQueries({ queryKey: webmailKeys.emailRoot });
      void queryClient.invalidateQueries({ queryKey: webmailKeys.mailboxes });
    },
  });
}

/** 移动邮件（归档/删除/切换文件夹）。 */
export function useWebmailRecipients(enabled: boolean, limit = 20) {
  return useQuery({
    queryKey: [...webmailKeys.recipients, limit] as const,
    queryFn: () => webmailApi.recipients(limit),
    enabled,
    staleTime: 60_000,
  });
}

/** 通讯录（默认地址簿，最多 200 张卡片）。 */
export function useWebmailContacts(enabled: boolean) {
  return useQuery<WebmailContact[]>({
    queryKey: webmailKeys.contacts,
    queryFn: () => webmailApi.contacts(),
    enabled,
    staleTime: 60_000,
  });
}

export function useCreateWebmailContact() {
  const queryClient = useQueryClient();
  return useMutation<WebmailContact, Error, WebmailContactInput>({
    mutationFn: (input) => webmailApi.createContact(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: webmailKeys.contacts });
    },
  });
}

export function useDeleteWebmailContact() {
  const queryClient = useQueryClient();
  return useMutation<{ ok: true }, Error, string>({
    mutationFn: (id) => webmailApi.deleteContact(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: webmailKeys.contacts });
    },
  });
}

function invalidateMailboxSurfaces(queryClient: ReturnType<typeof useQueryClient>) {
  void queryClient.invalidateQueries({ queryKey: webmailKeys.emailsRoot });
  void queryClient.invalidateQueries({ queryKey: webmailKeys.emailRoot });
  void queryClient.invalidateQueries({ queryKey: webmailKeys.mailboxes });
}

export function useCreateWebmailMailbox() {
  const queryClient = useQueryClient();
  return useMutation<WebmailMailboxResult, Error, WebmailMailboxInput>({
    mutationFn: (input) => webmailApi.createMailbox(input),
    onSuccess: () => invalidateMailboxSurfaces(queryClient),
  });
}

export function useRenameWebmailMailbox() {
  const queryClient = useQueryClient();
  return useMutation<WebmailMailboxResult, Error, { id: string; name: string }>({
    mutationFn: ({ id, name }) => webmailApi.renameMailbox(id, name),
    onSuccess: () => invalidateMailboxSurfaces(queryClient),
  });
}

export function useDeleteWebmailMailbox() {
  const queryClient = useQueryClient();
  return useMutation<{ ok: true }, Error, string>({
    mutationFn: (id) => webmailApi.deleteMailbox(id),
    onSuccess: () => invalidateMailboxSurfaces(queryClient),
  });
}

export function useUpdateWebmailEmailLabels() {
  const queryClient = useQueryClient();
  return useMutation<
    { ok: true },
    Error,
    { id: string; input: WebmailEmailLabelsInput }
  >({
    mutationFn: ({ id, input }) => webmailApi.updateEmailLabels(id, input),
    onSuccess: () => invalidateMailboxSurfaces(queryClient),
  });
}

export function useUpdateWebmailIdentity() {
  const queryClient = useQueryClient();
  return useMutation<{ ok: true }, Error, { id: string; textSignature: string }>({
    mutationFn: ({ id, textSignature }) => webmailApi.updateIdentitySignature(id, textSignature),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: webmailKeys.identities });
    },
  });
}

export function useMoveWebmailEmail() {
  const queryClient = useQueryClient();
  return useMutation<{ ok: true }, Error, { id: string; mailboxId: string }>({
    mutationFn: ({ id, mailboxId }) => webmailApi.move(id, { mailboxId }),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: webmailKeys.emailsRoot });
      void queryClient.invalidateQueries({ queryKey: webmailKeys.emailRoot });
      void queryClient.invalidateQueries({ queryKey: webmailKeys.mailboxes });
    },
  });
}

/** 发送：成功失效列表/邮箱未读；失败保留草稿（由对话框组件持有）。 */
export function useSendWebmailEmail() {
  const queryClient = useQueryClient();
  return useMutation<
    WebmailSendResult,
    Error,
    { input: WebmailSendInput; idempotencyKey: string }
  >({
    mutationFn: ({ input, idempotencyKey }) => webmailApi.send(input, { idempotencyKey }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: webmailKeys.emailsRoot });
      void queryClient.invalidateQueries({ queryKey: webmailKeys.mailboxes });
    },
  });
}

/**
 * 草稿自动保存：BFF 每次写入新快照并删除旧 id，因此成功后会失效草稿列表
 * 与文件夹计数；写信组件只在关闭/发送时使用返回的 id，不会因重渲染丢内容。
 */
export function useSaveWebmailDraft() {
  const queryClient = useQueryClient();
  return useMutation<WebmailDraftResult, Error, WebmailDraftInput>({
    mutationFn: (input) => webmailApi.saveDraft(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: webmailKeys.emailsRoot });
      void queryClient.invalidateQueries({ queryKey: webmailKeys.mailboxes });
    },
  });
}

/** 放弃空草稿或删除已保存草稿（仅草稿箱邮件可删）。 */
export function useDeleteWebmailDraft() {
  const queryClient = useQueryClient();
  return useMutation<{ ok: true }, Error, string>({
    mutationFn: (id) => webmailApi.deleteDraft(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: webmailKeys.emailsRoot });
      void queryClient.invalidateQueries({ queryKey: webmailKeys.mailboxes });
    },
  });
}

/** 附件上传（BFF 代理到 JMAP blob upload；失败可重试，已上传附件保留）。 */
export function useUploadWebmailAttachment() {
  return useMutation({
    mutationFn: (file: File) => webmailApi.uploadAttachment(file),
  });
}

// —— SSE ——

export type WebmailRealtimeStatus =
  | "connecting"
  | "open"
  | "reconnecting"
  | "unsupported";

type WebmailStateChange = {
  changed?: Record<string, string>;
  type?: string;
  "@type"?: string;
};

/** 解析 BFF/Stalwart 的 StateChange（供测试与调试；无法解析返回 null）。 */
export function parseWebmailStateChange(raw: string): WebmailStateChange | null {
  try {
    const parsed: unknown = JSON.parse(raw);
    if (parsed === null || typeof parsed !== "object") return null;
    return parsed as WebmailStateChange;
  } catch {
    return null;
  }
}

const INVALIDATE_DEBOUNCE_MS = 250;
const MAX_RETRY_DELAY_MS = 15_000;

/**
 * 订阅 Webmail SSE。
 *
 * - `state` / `message` 事件均触发 `["webmail"]` 失效（BFF 已按 changes 游标续传，
 *   前端只需重新拉取当前视图）；
 * - 断线：关闭旧连接，指数退避（1s→2s→…→15s）重连；重连成功再失效一次补齐空窗；
 * - 不使用轮询作为主通道；不支持 EventSource 的环境返回 `unsupported` 并保持静默。
 */
export function useWebmailEvents(enabled: boolean): WebmailRealtimeStatus {
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<WebmailRealtimeStatus>(() =>
    typeof EventSource === "undefined" ? "unsupported" : "connecting",
  );

  useEffect(() => {
    if (!enabled || typeof EventSource === "undefined") {
      if (!enabled) setStatus("connecting");
      return;
    }

    let disposed = false;
    let source: EventSource | null = null;
    let retryTimer: number | null = null;
    let invalidateTimer: number | null = null;
    let attempt = 0;

    const scheduleInvalidate = () => {
      if (invalidateTimer !== null) return;
      invalidateTimer = window.setTimeout(() => {
        invalidateTimer = null;
        if (!disposed) void queryClient.invalidateQueries({ queryKey: webmailKeys.all });
      }, INVALIDATE_DEBOUNCE_MS);
    };

    const handleState: EventListener = () => scheduleInvalidate();

    const scheduleRetry = () => {
      if (disposed || retryTimer !== null) return;
      const delay = Math.min(MAX_RETRY_DELAY_MS, 1000 * 2 ** attempt);
      attempt += 1;
      retryTimer = window.setTimeout(() => {
        retryTimer = null;
        connect();
      }, delay);
    };

    const connect = () => {
      if (disposed) return;
      setStatus(attempt > 0 ? "reconnecting" : "connecting");
      const next = new EventSource(webmailEventsUrl(), { withCredentials: true });
      source = next;
      next.onopen = () => {
        if (disposed) return;
        attempt = 0;
        setStatus("open");
        // 重连/首连都拉一次基线；BFF 侧断线用 changes 续传，前端无需维护游标。
        scheduleInvalidate();
      };
      next.onerror = () => {
        if (disposed) return;
        setStatus("reconnecting");
        next.close();
        if (source === next) source = null;
        scheduleRetry();
      };
      next.addEventListener("state", handleState);
      next.addEventListener("message", handleState);
      // 首连/重连的 catch-up 帧（无游标时 baseline，有游标时 changes）。
      next.addEventListener("baseline", handleState);
      next.addEventListener("changes", handleState);
    };

    connect();

    return () => {
      disposed = true;
      if (retryTimer !== null) window.clearTimeout(retryTimer);
      if (invalidateTimer !== null) window.clearTimeout(invalidateTimer);
      source?.close();
    };
  }, [enabled, queryClient]);

  return status;
}

/** 类型窄化辅助：组件里需要同时处理普通 Error 与 WebmailApiError。 */
export function isWebmailApiError(error: unknown): error is WebmailApiError {
  return error instanceof WebmailApiError;
}
