// FDE2E Hive web —— 页面身份与壳层页脚注册（页面 → 顶栏/底栏通道）
//
// 设计（change feat-hive-topbar-page-header；页脚与沉浸式扩展见 feat-hive-mobile-header-autohide）：
// - 顶栏是全站唯一页面身份载体（分组面包屑 + h1 页面标题 + 可选动态事实 meta）；
// - 页面通过 `PageHeader` 注册自己的标题（如组织名/应用名/交易单号/技能名），卸载即回落到
//   `ROUTE_META` 的路由默认标题；
// - 壳层页脚按需启用：页面挂 `PageFooter` 时注册「有位页脚」，壳层才渲染 `<footer>` 并让内容区
//   预留底部安全区；不启用时页脚不渲染、不占位。页脚内容本身经 portal 渲染进壳层宿主，避免
//   每帧新建 ReactNode 触发壳层重渲染（只订阅「是否存在页脚」这个稳定布尔与宿主元素）；
// - 外部 store + `useSyncExternalStore`：`AppShell` 只订阅身份/页脚存在性快照，页面本地状态变化
//   不会重渲染壳层；
// - 无 Provider 时（独立挂载 / 单测）安全降级为 no-op。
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
  /** 页脚按需启用：注册/注销一个 PageFooter 实例；活动页脚取后注册者。 */
  registerFooter: (id: string) => void;
  unregisterFooter: (id: string) => void;
  subscribeFooter: (listener: () => void) => () => void;
  /** 当前活动页脚 id；无页脚时 null。 */
  getFooterSnapshot: () => string | null;
  /** 壳层页脚宿主元素（portal 目标）：壳层挂载 footer 时设置，卸载时清空。 */
  setFooterHost: (host: HTMLElement | null) => void;
  getFooterHost: () => HTMLElement | null;
  subscribeFooterHost: (listener: () => void) => () => void;
};

export function createPageChromeStore(): PageChromeStore {
  const entries = new Map<string, Entry>();
  const listeners = new Set<() => void>();
  let sequence = 0;
  let snapshot: PageIdentity | null = null;

  const footerEntries = new Map<string, number>();
  const footerListeners = new Set<() => void>();
  let footerSequence = 0;
  let footerSnapshot: string | null = null;

  const hostListeners = new Set<() => void>();
  let footerHost: HTMLElement | null = null;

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

  const recomputeFooter = () => {
    let activeId: string | null = null;
    let activeOrder = Number.NEGATIVE_INFINITY;
    for (const [id, order] of footerEntries) {
      if (order > activeOrder) {
        activeOrder = order;
        activeId = id;
      }
    }
    if (activeId === footerSnapshot) return;
    footerSnapshot = activeId;
    for (const listener of footerListeners) listener();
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
    registerFooter(id) {
      if (footerEntries.has(id)) return;
      footerEntries.set(id, footerSequence++);
      recomputeFooter();
    },
    unregisterFooter(id) {
      if (!footerEntries.delete(id)) return;
      recomputeFooter();
    },
    subscribeFooter(listener) {
      footerListeners.add(listener);
      return () => footerListeners.delete(listener);
    },
    getFooterSnapshot() {
      return footerSnapshot;
    },
    setFooterHost(host) {
      if (host === footerHost) return;
      footerHost = host;
      for (const listener of hostListeners) listener();
    },
    getFooterHost() {
      return footerHost;
    },
    subscribeFooterHost(listener) {
      hostListeners.add(listener);
      return () => hostListeners.delete(listener);
    },
  };
}

const PageChromeContext = createContext<PageChromeStore | null>(null);

export function PageChromeProvider({ children }: { children: ReactNode }) {
  const storeRef = useRef<PageChromeStore | null>(null);
  if (storeRef.current === null) storeRef.current = createPageChromeStore();
  return <PageChromeContext.Provider value={storeRef.current}>{children}</PageChromeContext.Provider>;
}

/** 供 `PageHeader` / `PageFooter` 注册使用；无 Provider 时返回 null（页面独立挂载降级）。 */
export function usePageChrome(): PageChromeStore | null {
  return useContext(PageChromeContext);
}

const noopSubscribe = () => () => undefined;
const emptyIdentity = () => null;
const emptyFooter = () => null;
const emptyHost = () => null;

/** 壳层订阅当前页面注册身份；无 Provider 返回 null（走 ROUTE_META 兜底）。 */
export function usePageIdentity(): PageIdentity | null {
  const store = useContext(PageChromeContext);
  return useSyncExternalStore(
    store?.subscribe ?? noopSubscribe,
    store?.getSnapshot ?? emptyIdentity,
    store?.getSnapshot ?? emptyIdentity,
  );
}

/** 壳层订阅「当前是否有活动页脚」：内部订阅 store 的 active footer id，返回值折叠为布尔
 *  （null → false，非 null → true）；只有页脚启用/停用切换才触发壳层重渲染。 */
export function useHasPageFooter(): boolean {
  const store = useContext(PageChromeContext);
  const activeId = useSyncExternalStore(
    store?.subscribeFooter ?? noopSubscribe,
    store?.getFooterSnapshot ?? emptyFooter,
    store?.getFooterSnapshot ?? emptyFooter,
  );
  return activeId !== null;
}

/** 壳层页脚宿主：`AppShell` 用它把 footer 内的 slot 元素交给 `PageFooter` 做 portal 目标。 */
export function usePageFooterHost(): HTMLElement | null {
  const store = useContext(PageChromeContext);
  return useSyncExternalStore(
    store?.subscribeFooterHost ?? noopSubscribe,
    store?.getFooterHost ?? emptyHost,
    store?.getFooterHost ?? emptyHost,
  );
}

/** 供 `PageFooter` 判断自己是否为当前活动页脚（多个实例时只让后注册者渲染）。 */
export function useActiveFooterId(): string | null {
  const store = useContext(PageChromeContext);
  return useSyncExternalStore(
    store?.subscribeFooter ?? noopSubscribe,
    store?.getFooterSnapshot ?? emptyFooter,
    store?.getFooterSnapshot ?? emptyFooter,
  );
}
