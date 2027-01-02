// FDE2E Hive web —— 列表页查询态（page / pageSize / status / search）＝URL 单一真相
//
// design §3.2：状态筛选与搜索回写 URL（可分享 / 可回退）；搜索防抖 400ms。
// 页面只消费本 hook 给出的值——刷新、浏览器回退、分享链接都能还原同一列表视图。
import { useCallback, useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router";

import { useDebouncedValue } from "@/lib/hooks";

/** 每页条数档位（后端 pageSize 直传）。 */
export const PAGE_SIZE_OPTIONS = [10, 20, 50] as const;
export const DEFAULT_PAGE_SIZE = 20;

export function parsePage(raw: string | null): number {
  const value = Number(raw);
  return Number.isInteger(value) && value > 0 ? value : 1;
}

export function parsePageSize(raw: string | null): number {
  const value = Number(raw);
  return (PAGE_SIZE_OPTIONS as readonly number[]).includes(value) ? value : DEFAULT_PAGE_SIZE;
}

export type ListQueryState<Status extends string> = {
  page: number;
  pageSize: number;
  status: Status | "all";
  /** 已回写 URL 的搜索词（用于请求） */
  search: string;
  /** 搜索框即时值（防抖前，用于输入） */
  searchInput: string;
  setPage: (page: number) => void;
  setPageSize: (pageSize: number) => void;
  setStatus: (status: Status | "all") => void;
  setSearchInput: (value: string) => void;
  /** 分页链接的真实 URL（可中键新开 / 复制） */
  hrefFor: (page: number, pageSize: number) => string;
};

/**
 * 列表查询态与 URL 双向同步。默认值不入 URL（`status=all` / `page=1` / 默认每页数均省略），
 * 保持链接干净可分享。
 */
export function useListQueryState<Status extends string>(options: {
  basePath: string;
  statusValues: readonly Status[];
  /** 启用搜索（输入框 + URL 回写）。默认关闭。 */
  searchable?: boolean;
}): ListQueryState<Status> {
  const { basePath, statusValues, searchable = false } = options;
  const [params, setParams] = useSearchParams();

  const commit = useCallback(
    (patch: Record<string, string | null>, opts?: { replace?: boolean; resetPage?: boolean }) => {
      const next = new URLSearchParams(params);
      if (opts?.resetPage) next.delete("page");
      for (const [key, value] of Object.entries(patch)) {
        if (value === null || value === "") next.delete(key);
        else next.set(key, value);
      }
      setParams(next, { replace: opts?.replace ?? false });
    },
    [params, setParams],
  );

  const rawStatus = params.get("status");
  const status: Status | "all" =
    rawStatus !== null && (statusValues as readonly string[]).includes(rawStatus)
      ? (rawStatus as Status)
      : "all";
  const search = params.get("search") ?? "";

  const setPage = useCallback(
    (next: number) => commit({ page: next <= 1 ? null : String(next) }),
    [commit],
  );
  const setPageSize = useCallback(
    (next: number) =>
      commit({ pageSize: next === DEFAULT_PAGE_SIZE ? null : String(next) }, { resetPage: true }),
    [commit],
  );
  const setStatus = useCallback(
    (next: Status | "all") => commit({ status: next === "all" ? null : next }, { resetPage: true }),
    [commit],
  );

  const [searchInput, setSearchInput] = useState(() => params.get("search") ?? "");
  const debouncedSearch = useDebouncedValue(searchInput.trim(), 400);

  /* URL → 输入框：外部导航（回退 / 分享链接）令两者重新对齐。 */
  useEffect(() => {
    if (!searchable) return;
    const urlSearch = params.get("search") ?? "";
    setSearchInput((current) => (current.trim() === urlSearch ? current : urlSearch));
  }, [params, searchable]);

  /* 输入框 → URL：防抖值变化时回写（replace，不污染历史）。 */
  useEffect(() => {
    if (!searchable) return;
    if (debouncedSearch === (params.get("search") ?? "")) return;
    commit({ search: debouncedSearch }, { replace: true, resetPage: true });
  }, [debouncedSearch, params, searchable, commit]);

  const hrefFor = useCallback(
    (nextPage: number, nextPageSize: number) => {
      const next = new URLSearchParams(params);
      if (nextPage <= 1) next.delete("page");
      else next.set("page", String(nextPage));
      if (nextPageSize === DEFAULT_PAGE_SIZE) next.delete("pageSize");
      else next.set("pageSize", String(nextPageSize));
      const query = next.toString();
      return query ? `${basePath}?${query}` : basePath;
    },
    [params, basePath],
  );

  return {
    page: parsePage(params.get("page")),
    pageSize: parsePageSize(params.get("pageSize")),
    status,
    search,
    searchInput,
    setPage,
    setPageSize,
    setStatus,
    setSearchInput,
    hrefFor,
  };
}

/** 依赖变化时把分页重置到第 1 页（如作用域切换）——避免落在越界页。 */
export function useResetPageOnChange(key: unknown, setPage: (page: number) => void): void {
  const previous = useRef(key);
  useEffect(() => {
    if (previous.current === key) return;
    previous.current = key;
    setPage(1);
  }, [key, setPage]);
}


/**
 * 通用 URL 分页（PaginationFooter 的真实链接契约）：`page` / `pageSize` 以 URL 为单一真相，
 * 默认值（page=1 / pageSize=20）不写进 URL；翻页与改每页大小写回 URL（replace），
 * `hrefFor` 生成与当前 URL 同语义的绝对路径（中键/复制/直开落到同一页）。
 * `basePath` 可传函数以按当前路由生成（如域名工作台同一路由两张列表）。
 * 注意：调用方若同时有本地筛选 state，筛选变化时应调用 `resetPage()` 并在同一 patch 清 page。
 * 当前接入：`audit`、`/users`、`oauth-clients`、`apps/points`（两面板）、`domains`（域名列表与解析记录）共 5 处页面 / 6 个实例。
 */
export function useUrlPagination({
  basePath,
  extraParams,
  pageKey = "page",
  pageSizeKey = "pageSize",
  clearKeys,
}: {
  basePath: string | (() => string);
  /** 需要保留/并入链接的其它查询参数（如 status/search/q/type/skill/channelId）。 */
  extraParams?: () => Record<string, string | undefined | null>;
  /** 同一路由有多张独立列表时用独立键（如域名工作台：域名列表 page / 记录 recordsPage）。 */
  pageKey?: string;
  pageSizeKey?: string;
  /** 翻页/改每页大小时一并清掉的关联查询键（如域名列表翻页清 recordsPage 与 domain）。 */
  clearKeys?: string[];
}): {
  page: number;
  pageSize: number;
  setPage: (page: number) => void;
  setPageSize: (pageSize: number) => void;
  resetPage: () => void;
  hrefFor: (page: number, pageSize: number) => string;
} {
  const [params, setParams] = useSearchParams();
  const page = parsePage(params.get(pageKey));
  const pageSize = parsePageSize(params.get(pageSizeKey));

  /* 用函数式 setSearchParams，回调身份稳定（不随 params 变化），避免 effect 依赖 resetPage 时
     在翻页后被再次触发把刚写入的 page 清掉。 */
  const clearKeySignature = (clearKeys ?? []).join("|");
  const write = useCallback(
    (nextPage: number, nextPageSize: number) => {
      setParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (nextPage <= 1) next.delete(pageKey);
          else next.set(pageKey, String(nextPage));
          if (nextPageSize === DEFAULT_PAGE_SIZE) next.delete(pageSizeKey);
          else next.set(pageSizeKey, String(nextPageSize));
          for (const key of clearKeySignature ? clearKeySignature.split("|") : []) next.delete(key);
          /* 独立键与主 page 互不影响；其它键保留。 */
          return next;
        },
        { replace: true },
      );
    },
    [setParams, pageKey, pageSizeKey, clearKeySignature],
  );

  const hrefFor = useCallback(
    (nextPage: number, nextPageSize: number) => {
      const next = new URLSearchParams(params);
      if (nextPage <= 1) next.delete(pageKey);
      else next.set(pageKey, String(nextPage));
      if (nextPageSize === DEFAULT_PAGE_SIZE) next.delete(pageSizeKey);
      else next.set(pageSizeKey, String(nextPageSize));
      for (const key of clearKeySignature ? clearKeySignature.split("|") : []) next.delete(key);
      const extras = extraParams?.() ?? {};
      for (const [key, value] of Object.entries(extras)) {
        if (value === undefined || value === null || value === "") next.delete(key);
        else next.set(key, value);
      }
      const path = typeof basePath === "function" ? basePath() : basePath;
      const query = next.toString();
      return query ? `${path}?${query}` : path;
    },
    [params, basePath, extraParams, pageKey, pageSizeKey, clearKeySignature],
  );

  const resetPage = useCallback(() => {
    setParams(
      (prev) => {
        if (!prev.has(pageKey)) return prev;
        const next = new URLSearchParams(prev);
        next.delete(pageKey);
        return next;
      },
      { replace: true },
    );
  }, [setParams, pageKey]);

  return {
    page,
    pageSize,
    setPage: (next: number) => write(next, parsePageSize(params.get(pageSizeKey))),
    setPageSize: (next: number) => write(1, next),
    resetPage,
    hrefFor,
  };
}
