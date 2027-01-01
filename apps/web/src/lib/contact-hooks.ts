// FDE2E Hive web —— 联系线索服务端状态（change 2026-12-17-contact-hub）
//
// 列表/统计/订阅全部走 TanStack Query；写动作成功后统一失效 `["contact"]`。
// 实时主通道：`GET /api/admin/contact/events`（SSE，事件名 change）；EventSource
// 不可用时由页面把 queries 的 refetchInterval 切到 15s 兜底，刷新按钮只是辅助。
import { withUrlTokenQuery } from "@/lib/url-token";
import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import {
  contactApi,
  CONTACT_STATUS_VALUES,
  type ContactListParams,
  type ContactStatus,
  type ContactSubmissionsPage,
  type ContactSubscription,
  type ContactSubscriptionsResponse,
} from "@/lib/contact-api";

export const contactQueryKeys = {
  all: ["contact"] as const,
  submissions: (params: ContactListParams) => ["contact", "submissions", params] as const,
  stats: ["contact", "stats"] as const,
  subscriptions: ["contact", "subscriptions"] as const,
};

export type ContactRealtimeStatus = "connecting" | "open" | "reconnecting" | "unsupported";

export type ContactStats = {
  total: number;
  personal: number;
  company: number;
  byStatus: Record<ContactStatus, number>;
};

const INVALIDATE_DEBOUNCE_MS = 250;
const MAX_RETRY_DELAY_MS = 15_000;

/** 列表（筛选/分页走服务端；切页时保留上一页数据，避免整块骨架闪动）。 */
export function useContactSubmissions(
  params: ContactListParams,
  enabled = true,
  refetchInterval: number | false = false,
) {
  return useQuery<ContactSubmissionsPage>({
    queryKey: contactQueryKeys.submissions(params),
    queryFn: () => contactApi.listSubmissions(params),
    enabled,
    placeholderData: (previous) => previous,
    refetchInterval,
  });
}

/**
 * 左侧「线索箱」计数：列表端点没有聚合字段，用 7 个 `pageSize=1` 的查询并行取
 * total（全部 / 个人 / 企业 / 四个状态）。失败时计数显示「—」但不阻塞列表。
 */
export function useContactStats(
  enabled = true,
  refetchInterval: number | false = false,
) {
  return useQuery<ContactStats>({
    queryKey: contactQueryKeys.stats,
    queryFn: async () => {
      const [all, personal, company, ...statusTotals] = await Promise.all([
        contactApi.listSubmissions({ page: 1, pageSize: 1 }),
        contactApi.listSubmissions({ page: 1, pageSize: 1, kind: "personal" }),
        contactApi.listSubmissions({ page: 1, pageSize: 1, kind: "company" }),
        ...CONTACT_STATUS_VALUES.map((status) =>
          contactApi.listSubmissions({ page: 1, pageSize: 1, status }),
        ),
      ]);
      const byStatus = Object.fromEntries(
        CONTACT_STATUS_VALUES.map((status, index) => [
          status,
          statusTotals[index]?.total ?? 0,
        ]),
      ) as Record<ContactStatus, number>;
      return {
        total: all.total,
        personal: personal.total,
        company: company.total,
        byStatus,
      };
    },
    enabled,
    staleTime: 30_000,
    refetchInterval,
  });
}

export function useUpdateContactStatus() {
  const queryClient = useQueryClient();
  return useMutation<{ ok: true }, Error, { id: string; status: ContactStatus }>({
    mutationFn: ({ id, status }) => contactApi.updateSubmissionStatus(id, status),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: contactQueryKeys.all });
    },
  });
}

/** 订阅列表只在抽屉打开时请求（关闭不占网络/缓存）。 */
export function useContactSubscriptions(
  enabled = true,
  refetchInterval: number | false = false,
) {
  return useQuery<ContactSubscriptionsResponse>({
    queryKey: contactQueryKeys.subscriptions,
    queryFn: () => contactApi.listSubscriptions(),
    enabled,
    refetchInterval,
  });
}

export function useAddContactSubscription() {
  const queryClient = useQueryClient();
  return useMutation<ContactSubscription, Error, string>({
    mutationFn: (email) => contactApi.addSubscription(email),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: contactQueryKeys.subscriptions });
    },
  });
}

export function useDeleteContactSubscription() {
  const queryClient = useQueryClient();
  return useMutation<{ ok: true }, Error, string>({
    mutationFn: (id) => contactApi.deleteSubscription(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: contactQueryKeys.subscriptions });
    },
  });
}

/**
 * 联系线索实时事件（SSE）。事件名 `change`；`onmessage` 也接同一处理器，兼容
 * 服务端不带 event 名的写法。断线指数退避（1s → 2s → … → 15s 封顶）。
 * 返回连接状态供界面显示；`unsupported` 时页面改用 15s 轮询兜底。
 */
export function useContactEvents(enabled = true): ContactRealtimeStatus {
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<ContactRealtimeStatus>(() =>
    typeof EventSource === "undefined" ? "unsupported" : "connecting",
  );

  useEffect(() => {
    if (typeof EventSource === "undefined") {
      setStatus("unsupported");
      return;
    }
    if (!enabled) {
      setStatus("connecting");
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
        if (!disposed) void queryClient.invalidateQueries({ queryKey: contactQueryKeys.all });
      }, INVALIDATE_DEBOUNCE_MS);
    };

    const handleChange = () => scheduleInvalidate();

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
      const next = new EventSource(withUrlTokenQuery("/api/admin/contact/events"), {
        withCredentials: true,
      });
      source = next;
      next.onopen = () => {
        if (disposed) return;
        attempt = 0;
        setStatus("open");
        // 首次连接/重连都拉一次基线，避免断线期间漏事件。
        scheduleInvalidate();
      };
      next.onmessage = handleChange;
      next.addEventListener("change", handleChange);
      next.onerror = () => {
        if (disposed) return;
        setStatus("reconnecting");
        next.close();
        if (source === next) source = null;
        scheduleRetry();
      };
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
