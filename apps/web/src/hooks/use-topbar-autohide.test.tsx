// FDE2E Hive web —— 移动端顶栏滚动收起 hook 单测（change feat-hive-mobile-header-autohide）
//
// 覆盖：向下滚动累计 ≥32px 收起 / 向上滚动累计 ≥16px 恢复 / 阈值内抖动不切换 /
// 回到顶部（scrollY ≤ 8）强制恢复 / 路由切换恢复 / ≥1024 不启用 / 启用开关（webmail）/
// reduced-motion 标记透传。
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, renderHook } from "@testing-library/react";

import {
  TOPBAR_COLLAPSE_DOWN_PX,
  TOPBAR_EXPAND_UP_PX,
  useTopbarAutoHide,
} from "@/hooks/use-topbar-autohide";

type MediaState = { narrow: boolean; reducedMotion: boolean };

function stubMedia(state: MediaState) {
  const listeners = new Map<string, Set<() => void>>();
  vi.stubGlobal("matchMedia", (query: string) => {
    const isNarrow = query.includes("1023px");
    const isReduced = query.includes("prefers-reduced-motion");
    return {
      get matches() {
        return isNarrow ? state.narrow : isReduced ? state.reducedMotion : false;
      },
      media: query,
      onchange: null,
      addEventListener: (event: string, listener: () => void) => {
        if (event !== "change") return;
        if (!listeners.has(query)) listeners.set(query, new Set());
        listeners.get(query)!.add(listener);
      },
      removeEventListener: (event: string, listener: () => void) => {
        if (event !== "change") return;
        listeners.get(query)?.delete(listener);
      },
      addListener: () => undefined,
      removeListener: () => undefined,
      dispatchEvent: () => false,
    };
  });
  return {
    set(partial: Partial<MediaState>) {
      Object.assign(state, partial);
      for (const [query, set] of listeners) {
        if (query.includes("1023px") && partial.narrow !== undefined) {
          for (const listener of set) listener();
        }
        if (query.includes("prefers-reduced-motion") && partial.reducedMotion !== undefined) {
          for (const listener of set) listener();
        }
      }
    },
  };
}

function setScrollY(value: number) {
  Object.defineProperty(window, "scrollY", { configurable: true, writable: true, value });
}

function scrollTo(y: number) {
  setScrollY(y);
  act(() => {
    window.dispatchEvent(new Event("scroll"));
  });
  /* 等 rAF 节流回调执行（jsdom rAF 走真实定时器；fake timers 下推进 20ms 足以触发）。 */
  act(() => {
    vi.advanceTimersByTime(20);
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("useTopbarAutoHide（<1024 两行顶栏滚动收起）", () => {
  it("向下滚动累计 ≥32px 收起；上滚 <16px 不恢复；上滚 ≥16px 恢复", () => {
    vi.useFakeTimers();
    setScrollY(0);
    stubMedia({ narrow: true, reducedMotion: false });
    const { result } = renderHook(() => useTopbarAutoHide({ routeKey: "/users" }));
    expect(result.current.collapsed).toBe(false);

    /* 分两段下滚累计到阈值（10 + 22 = 32）。 */
    scrollTo(10);
    expect(result.current.collapsed).toBe(false);
    scrollTo(TOPBAR_COLLAPSE_DOWN_PX);
    expect(result.current.collapsed).toBe(true);

    /* 上滚 15px（低于阈值 16）不恢复。 */
    scrollTo(TOPBAR_COLLAPSE_DOWN_PX - 15);
    expect(result.current.collapsed).toBe(true);

    /* 再上滚 1px：累计达到 16 → 恢复。 */
    scrollTo(TOPBAR_COLLAPSE_DOWN_PX - 15 - 1);
    expect(result.current.collapsed).toBe(false);
  });

  it("阈值内抖动不切换状态", () => {
    vi.useFakeTimers();
    setScrollY(0);
    stubMedia({ narrow: true, reducedMotion: false });
    const { result } = renderHook(() => useTopbarAutoHide({ routeKey: "/users" }));

    /* 展开态：下滚 10 再上滚 8（均低于阈值）→ 仍展开。 */
    scrollTo(10);
    scrollTo(2);
    expect(result.current.collapsed).toBe(false);
    /* 下滚 20 再上滚 10（下滚累计重置）→ 仍展开。 */
    scrollTo(22);
    scrollTo(12);
    expect(result.current.collapsed).toBe(false);

    /* 进入收起态。 */
    scrollTo(12 + TOPBAR_COLLAPSE_DOWN_PX);
    expect(result.current.collapsed).toBe(true);

    /* 收起态：上滚 8 再下滚 5（均低于上滚阈值 16）→ 仍收起。 */
    const base = 12 + TOPBAR_COLLAPSE_DOWN_PX;
    scrollTo(base - 8);
    scrollTo(base - 3);
    expect(result.current.collapsed).toBe(true);
    expect(TOPBAR_EXPAND_UP_PX).toBeGreaterThan(8);
  });

  it("回到顶部（scrollY ≤ 8）强制恢复展开", () => {
    vi.useFakeTimers();
    setScrollY(0);
    stubMedia({ narrow: true, reducedMotion: false });
    const { result } = renderHook(() => useTopbarAutoHide({ routeKey: "/users" }));

    scrollTo(200);
    expect(result.current.collapsed).toBe(true);
    scrollTo(8);
    expect(result.current.collapsed).toBe(false);
  });

  it("路由切换恢复展开态", () => {
    vi.useFakeTimers();
    setScrollY(0);
    stubMedia({ narrow: true, reducedMotion: false });
    const { result, rerender } = renderHook(
      ({ routeKey }: { routeKey: string }) => useTopbarAutoHide({ routeKey }),
      { initialProps: { routeKey: "/users" } },
    );
    scrollTo(200);
    expect(result.current.collapsed).toBe(true);
    rerender({ routeKey: "/tunnels" });
    expect(result.current.collapsed).toBe(false);
  });

  it("路由切换 A→B→A：回到原路由不残留收起（scrollY=0 仍展开）", () => {
    vi.useFakeTimers();
    setScrollY(0);
    stubMedia({ narrow: true, reducedMotion: false });
    const { result, rerender } = renderHook(
      ({ routeKey }: { routeKey: string }) => useTopbarAutoHide({ routeKey }),
      { initialProps: { routeKey: "/users" } },
    );
    scrollTo(200);
    expect(result.current.collapsed).toBe(true);
    rerender({ routeKey: "/tunnels" });
    expect(result.current.collapsed).toBe(false);
    /* 回到 /users（scrollY=0）：旧 routeKey 的收起状态不得复活。 */
    setScrollY(0);
    rerender({ routeKey: "/users" });
    expect(result.current.collapsed).toBe(false);
    /* 即使滚动位置不为 0 也不应继承旧收起态；需重新累计下滚阈值才收起。 */
    setScrollY(200);
    rerender({ routeKey: "/users" });
    expect(result.current.collapsed).toBe(false);
  });

  it("A→/mail（enabled=false）→A（enabled=true）：回来仍是展开态", () => {
    vi.useFakeTimers();
    setScrollY(0);
    stubMedia({ narrow: true, reducedMotion: false });
    const { result, rerender } = renderHook(
      ({ routeKey, enabled }: { routeKey: string; enabled: boolean }) =>
        useTopbarAutoHide({ routeKey, enabled }),
      { initialProps: { routeKey: "/users", enabled: true } },
    );
    scrollTo(200);
    expect(result.current.collapsed).toBe(true);
    rerender({ routeKey: "/mail", enabled: false });
    expect(result.current.collapsed).toBe(false);
    setScrollY(0);
    rerender({ routeKey: "/users", enabled: true });
    expect(result.current.collapsed).toBe(false);
    setScrollY(200);
    rerender({ routeKey: "/users", enabled: true });
    expect(result.current.collapsed).toBe(false);
  });

  it("≥1024 视口不启用收起（滚动 500px 仍展开）", () => {
    vi.useFakeTimers();
    setScrollY(0);
    stubMedia({ narrow: false, reducedMotion: false });
    const { result } = renderHook(() => useTopbarAutoHide({ routeKey: "/users" }));
    scrollTo(500);
    expect(result.current.collapsed).toBe(false);
  });

  it("enabled=false（全高工作区 /mail）不启用", () => {
    vi.useFakeTimers();
    setScrollY(0);
    stubMedia({ narrow: true, reducedMotion: false });
    const { result } = renderHook(() =>
      useTopbarAutoHide({ enabled: false, routeKey: "/mail" }),
    );
    scrollTo(500);
    expect(result.current.collapsed).toBe(false);
  });

  it("reduced-motion 偏好透传（供壳层禁用过渡）", () => {
    setScrollY(0);
    stubMedia({ narrow: true, reducedMotion: true });
    const { result } = renderHook(() => useTopbarAutoHide({ routeKey: "/users" }));
    expect(result.current.reducedMotion).toBe(true);
    expect(result.current.collapsed).toBe(false);
  });

  it("窄屏宽度变化：切到 ≥1024 时放弃收起", () => {
    vi.useFakeTimers();
    setScrollY(0);
    const media = stubMedia({ narrow: true, reducedMotion: false });
    const { result } = renderHook(() => useTopbarAutoHide({ routeKey: "/users" }));
    scrollTo(200);
    expect(result.current.collapsed).toBe(true);
    act(() => {
      media.set({ narrow: false });
    });
    expect(result.current.collapsed).toBe(false);
  });
});
