// FDE2E Hive web —— 页面身份注册（页面 → 顶栏的标题/动态事实通道）
//
// 设计（change feat-hive-topbar-page-header）：
// - 顶栏是全站唯一页面身份载体（分组面包屑 + h1 页面标题 + 可选动态事实 meta）；
// - 页面通过 `PageHeader` 注册自己的标题（如组织名/应用名/交易单号/技能名），卸载即回落到
//   `ROUTE_META` 的路由默认标题；
// - 只有页面身份进壳层；页面 actions 仍留在内容区（`PageHeader` 自渲染操作条），不污染顶栏；
// - 外部 store + `useSyncExternalStore`：`AppShell` 只订阅身份快照，页面本地状态变化不会重渲染壳层；
// - 外置 `PageChromeProvider` 时（独立挂载 / 单测）安全降级为 no-op。
import {
  createContext,
  isValidElement,
  useContext,
  useRef,
  useSyncExternalStore,
  type ReactNode,
} from "react";

export type PageIdentity = {
  /** 顶栏主标题（h1）。 */
  title: ReactNode;
  /** 标题的纯文本（ReactNode 标题也产出；用于 `title` 提示/分组去重/读屏全名）。 */
  titleText?: string;
  /** 动态事实（数量统计、作用域、appid/角色、事故位置等）；禁止静态功能说明句。 */
  meta?: ReactNode;
  /** meta 的纯文本（用于 `title` 提示与窄屏截断后的可读全文）。 */
  metaText?: string;
};

/** 从 ReactNode 提取纯文本（字符串/数字/数组/元素子节点）；无法提取返回 undefined。 */
export function flattenText(node: ReactNode): string | undefined {
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) {
    const parts = node.map((item) => flattenText(item)).filter((item): item is string => item !== undefined);
    return parts.length > 0 ? parts.join("") : undefined;
  }
  if (isValidElement(node)) {
    const children = (node.props as { children?: ReactNode }).children;
    return children === undefined ? undefined : flattenText(children);
  }
  return undefined;
}

type Entry = PageIdentity & { order: number };

export type PageChromeStore = {
  register: (id: string, identity: PageIdentity) => void;
  unregister: (id: string) => void;
  subscribe: (listener: () => void) => () => void;
  getSnapshot: () => PageIdentity | null;
};

export function createPageChromeStore(): PageChromeStore {
  const entries = new Map<string, Entry>();
  const listeners = new Set<() => void>();
  let sequence = 0;
  let snapshot: PageIdentity | null = null;

  const recompute = () => {
    let active: Entry | null = null;
    for (const entry of entries.values()) {
      if (!active || entry.order > active.order) active = entry;
    }
    const next = active
      ? { title: active.title, titleText: active.titleText, meta: active.meta, metaText: active.metaText }
      : null;
    const unchanged =
      snapshot === next ||
      (snapshot !== null &&
        next !== null &&
        Object.is(snapshot.title, next.title) &&
        Object.is(snapshot.titleText, next.titleText) &&
        Object.is(snapshot.meta, next.meta) &&
        Object.is(snapshot.metaText, next.metaText));
    if (unchanged) return;
    snapshot = next;
    for (const listener of listeners) listener();
  };

  return {
    register(id, identity) {
      const previous = entries.get(id);
      entries.set(id, {
        order: previous?.order ?? sequence++,
        title: identity.title,
        titleText: identity.titleText,
        meta: identity.meta,
        metaText: identity.metaText,
      });
      recompute();
    },
    unregister(id) {
      if (!entries.delete(id)) return;
      recompute();
    },
    subscribe(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    getSnapshot() {
      return snapshot;
    },
  };
}

const PageChromeContext = createContext<PageChromeStore | null>(null);

export function PageChromeProvider({ children }: { children: ReactNode }) {
  const storeRef = useRef<PageChromeStore | null>(null);
  if (storeRef.current === null) storeRef.current = createPageChromeStore();
  return <PageChromeContext.Provider value={storeRef.current}>{children}</PageChromeContext.Provider>;
}

/** 供 `PageHeader` 注册使用；无 Provider 时返回 null（页面独立挂载降级）。 */
export function usePageChrome(): PageChromeStore | null {
  return useContext(PageChromeContext);
}

const noopSubscribe = () => () => undefined;
const emptySnapshot = () => null;

/** 壳层订阅当前页面注册身份；无 Provider 返回 null（走 ROUTE_META 兜底）。 */
export function usePageIdentity(): PageIdentity | null {
  const store = useContext(PageChromeContext);
  return useSyncExternalStore(
    store?.subscribe ?? noopSubscribe,
    store?.getSnapshot ?? emptySnapshot,
    store?.getSnapshot ?? emptySnapshot,
  );
}
