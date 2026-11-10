// FDE2E Hive web —— Vitest 全局装配
import "@testing-library/jest-dom/vitest";
import { afterEach } from "vitest";
import { cleanup } from "@testing-library/react";

// globals=false 下 RTL 不会自动注册 cleanup，这里显式挂载（避免跨用例残留组件与定时器）
afterEach(() => {
  cleanup();
});

// jsdom 不实现 matchMedia（next-themes / 主题组件需要）
if (typeof window !== "undefined" && !window.matchMedia) {
  window.matchMedia = ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => undefined,
    removeListener: () => undefined,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
}

// jsdom 不实现 ResizeObserver（cmdk 命令面板测量结果区高度时需要）
if (typeof globalThis.ResizeObserver === "undefined") {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}

// jsdom 不实现 scrollIntoView（cmdk 选中项滚动到可视区时需要）
if (typeof Element !== "undefined" && !Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = () => undefined;
}
