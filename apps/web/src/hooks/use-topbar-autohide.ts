// FDE2E Hive web —— 窄屏两行顶栏的滚动自动收起（change feat-hive-mobile-header-autohide）
//
// 只描述「是否收起」这一个布尔：仅 <1024px（matchMedia("(max-width: 1023px)") 匹配）启用，
// 滚动方向 + 阈值滞回避免抖动：下滚累计 ≥ 32px 收起为单行工具行，上滚累计 ≥ 16px 或回到顶部
// （scrollY ≤ 8）恢复两行；方向反转即清零反向累计。滚动监听被动 + requestAnimationFrame 节流。
// 收起/展开只改顶栏自身高度（顶栏框占位固定为展开态 --header-height，负 margin 对消），
// 不改变文档流高度，因此滚动事件不会自触发来回切换。
// 路由切换（routeKey 变化）立即回落展开态；≥1024px 恒为展开；reduced-motion 仅禁用过渡。
import { useEffect, useRef, useState } from "react";

export const TOPBAR_NARROW_QUERY = "(max-width: 1023px)";
export const TOPBAR_REDUCED_MOTION_QUERY = "(prefers-reduced-motion: reduce)";
export const TOPBAR_COLLAPSE_DOWN_PX = 32;
export const TOPBAR_EXPAND_UP_PX = 16;
export const TOPBAR_TOP_ZONE_PX = 8;

function readMedia(query: string): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  return window.matchMedia(query).matches;
}

function subscribeMedia(query: string, onChange: (matches: boolean) => void): () => void {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return () => undefined;
  const mql = window.matchMedia(query);
  const listener = () => onChange(mql.matches);
  if (typeof mql.addEventListener === "function") {
    mql.addEventListener("change", listener);
    return () => mql.removeEventListener("change", listener);
  }
  /* 旧版 Safari 的 MediaQueryList 只有 addListener/removeListener。 */
  mql.addListener?.(listener);
  return () => mql.removeListener?.(listener);
}

function readScrollY(): number {
  if (typeof window === "undefined") return 0;
  return window.scrollY;
}

export type TopbarAutoHideOptions = {
  /** 是否启用（全高工作区 /mail 传 false）。 */
  enabled?: boolean;
  /** 路由身份：变化时立即回到展开态（通常传 pathname）。 */
  routeKey: string;
};

export type TopbarAutoHideState = {
  /** 当前是否处于收起态（单行工具行）。 */
  collapsed: boolean;
  /** 系统是否要求 reduced motion（用于禁用高度/透明度过渡）。 */
  reducedMotion: boolean;
};

type StoredState = { routeKey: string; collapsed: boolean };

export function useTopbarAutoHide({ enabled = true, routeKey }: TopbarAutoHideOptions): TopbarAutoHideState {
  const [narrow, setNarrow] = useState<boolean>(() => readMedia(TOPBAR_NARROW_QUERY));
  const [reducedMotion, setReducedMotion] = useState<boolean>(() => readMedia(TOPBAR_REDUCED_MOTION_QUERY));
  /* collapsed 记在 routeKey 名下：路由一旦变化，旧路由的收起状态立即失效（不等 effect）。
     ref 与 state 并行维护：滚动回调读 ref 计算下一状态（纯计算，不在 setState updater 里改
     闭包累计值——StrictMode 会双调 updater，副作用会被吞掉）。 */
  const [state, setState] = useState<StoredState>({ routeKey, collapsed: false });
  const stateRef = useRef<StoredState>(state);
  const commit = (next: StoredState) => {
    const prev = stateRef.current;
    if (prev.routeKey === next.routeKey && prev.collapsed === next.collapsed) return;
    stateRef.current = next;
    setState(next);
  };

  /* 路由/启用身份变化：清掉旧路由的持久收起状态（A → B → A 回来时不会因 routeKey 再次相等
     而立即收起；A → /mail → A 同理）。渲染前拦住旧 state，effect 再落一次，保证 stateRef 同步。 */
  useEffect(() => {
    commit({ routeKey, collapsed: false });
  }, [routeKey]);

  /* 窄屏门控：窗口尺寸变化时更新；离开窄屏立即放弃收起。 */
  useEffect(() => {
    setNarrow(readMedia(TOPBAR_NARROW_QUERY));
    const unsubscribe = subscribeMedia(TOPBAR_NARROW_QUERY, (matches) => {
      setNarrow(matches);
      if (!matches && stateRef.current.collapsed) {
        commit({ ...stateRef.current, collapsed: false });
      }
    });
    return unsubscribe;
  }, []);

  useEffect(() => {
    setReducedMotion(readMedia(TOPBAR_REDUCED_MOTION_QUERY));
    return subscribeMedia(TOPBAR_REDUCED_MOTION_QUERY, setReducedMotion);
  }, []);

  /* 滚动方向 + 阈值滞回；只在 enabled && narrow 时挂监听。 */
  useEffect(() => {
    if (!enabled || !narrow) return;
    let lastY = readScrollY();
    let down = 0;
    let up = 0;
    let frame = 0;

    const evaluate = () => {
      frame = 0;
      const y = readScrollY();
      const delta = y - lastY;
      lastY = y;
      const current = stateRef.current.routeKey === routeKey && stateRef.current.collapsed;
      if (y <= TOPBAR_TOP_ZONE_PX) {
        down = 0;
        up = 0;
        commit({ routeKey, collapsed: false });
        return;
      }
      if (delta > 0) {
        down += delta;
        up = 0;
      } else if (delta < 0) {
        up -= delta;
        down = 0;
      }
      let next = current;
      if (!current && down >= TOPBAR_COLLAPSE_DOWN_PX) next = true;
      else if (current && up >= TOPBAR_EXPAND_UP_PX) next = false;
      if (next !== current) {
        down = 0;
        up = 0;
        commit({ routeKey, collapsed: next });
      }
    };

    const onScroll = () => {
      if (frame !== 0) return;
      frame = requestAnimationFrame(evaluate);
    };

    window.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      if (frame !== 0) cancelAnimationFrame(frame);
      window.removeEventListener("scroll", onScroll);
    };
  }, [enabled, narrow, routeKey]);

  /* 路由切换：状态名不匹配即视为展开（新路由上的首次滚动按新阈值重新累计）。
     enabled 从 false → true（如全高工作区判定的边界/导航）时旧状态一律视为展开。 */
  const collapsed = enabled && narrow && state.routeKey === routeKey && state.collapsed;
  return { collapsed, reducedMotion };
}
