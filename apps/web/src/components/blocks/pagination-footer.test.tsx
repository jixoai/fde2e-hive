// FDE2E Hive web —— 标准分页页脚 PaginationFooter 单测（change feat-hive-pagination-footer）
//
// 覆盖：① total=0 不渲染、不注册页脚；② 桌面完整（范围计数 aria-live、每页 Select、页码窗口、
// 上下页真实 disabled、真实 href 链接 + 左键拦截）；③ 窄屏隐藏 Select/数字页码、44px 触控类；
// ④ 无全局总数契约（pageCount/hasNext/rangeLabel、无 Select）；⑤ provider 下 portal 进壳层
// app-footer；⑥ --footer-height 安全区单源（glass.css）；⑦ reduced-motion 门控。
import { readFileSync } from "node:fs";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";

import { PaginationFooter } from "@/components/blocks/data-pagination";
import { PageChromeProvider, useHasPageFooter, usePageChrome } from "@/components/blocks/page-chrome";

function ShellFooterProbe() {
  const chrome = usePageChrome();
  const hasFooter = useHasPageFooter();
  return (
    <div data-testid="probe">
      {hasFooter ? (
        <footer data-slot="app-footer" className="glass-panel sticky bottom-0 h-(--footer-panel-height)">
          <div
            data-slot="page-footer-slot"
            ref={(el) => {
              chrome?.setFooterHost(el);
            }}
          />
        </footer>
      ) : null}
    </div>
  );
}

function renderFooter(
  overrides: Partial<Parameters<typeof PaginationFooter>[0]> = {},
  options: { withProvider?: boolean; reducedMotion?: boolean } = {},
) {
  const props: Parameters<typeof PaginationFooter>[0] = {
    page: 1,
    pageSize: 20,
    total: 100,
    hrefFor: (page, pageSize) => `/tunnels?page=${page}&pageSize=${pageSize}`,
    onPageChange: vi.fn(),
    onPageSizeChange: vi.fn(),
    ...overrides,
  };
  if (options.reducedMotion) {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: query.includes("prefers-reduced-motion"),
      media: query,
      onchange: null,
      addListener: () => undefined,
      removeListener: () => undefined,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      dispatchEvent: () => false,
    }));
  }
  const element = options.withProvider === false ? (
    <PaginationFooter {...props} />
  ) : (
    <PageChromeProvider>
      <ShellFooterProbe />
      <PaginationFooter {...props} />
    </PageChromeProvider>
  );
  return { props, ...render(element) };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("PaginationFooter", () => {
  it("total=0：不渲染任何分页内容，也不注册壳层页脚（无 app-footer、无 page-footer）", () => {
    renderFooter({ total: 0 });
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="page-footer"]')).toBeNull();
    expect(screen.queryByRole("navigation", { name: "分页" })).toBeNull();
    expect(screen.queryByText(/共 0 条/)).toBeNull();
    expect(screen.queryByRole("button", { name: "上一页" })).toBeNull();
  });

  it("桌面完整：范围计数 aria-live + 每页 Select + 页码窗口 + 上下页，且经 portal 进壳层 app-footer", () => {
    renderFooter();
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const inner = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(inner).not.toBeNull();
    const range = screen.getByText("第 1–20 条，共 100 条");
    expect(range).toHaveAttribute("aria-live", "polite");
    expect(inner?.contains(range)).toBe(true);
    const select = screen.getByLabelText("每页条数");
    expect(inner?.contains(select)).toBe(true);
    expect(screen.getByRole("navigation", { name: "分页" })).toBeInTheDocument();
    const prev = screen.getByRole("button", { name: "上一页" });
    const next = screen.getByRole("button", { name: "下一页" });
    expect(prev).toBeDisabled();
    expect(next).toBeEnabled();
    // 页码窗口：1 / 2 / ellipsis / 5（100 条 20/页 = 5 页）
    expect(screen.getByLabelText("第 2 页")).toBeInTheDocument();
    expect(screen.queryByLabelText("第 3 页")).toBeNull();
  });

  it("窄屏紧凑：Select 包装层与数字页码窗口带 hidden md:flex/hidden md:block，上下页带 44px 触控类", () => {
    renderFooter({ page: 2 });
    const press = document.querySelector<HTMLElement>('[data-slot="pagination-page-size"]');
    expect(press).not.toBeNull();
    expect(press?.className).toContain("hidden");
    expect(press?.className).toContain("md:flex");
    // 数字页码项窄屏隐藏（hidden md:block）
    const pageItem = screen.getByLabelText("第 2 页").closest("li");
    expect(pageItem?.className).toContain("hidden");
    expect(pageItem?.className).toContain("md:block");
    const prev = screen.getByRole("button", { name: "上一页" });
    const next = screen.getByRole("button", { name: "下一页" });
    for (const button of [prev, next]) {
      expect(button.className).toContain("max-md:size-11");
      expect(button.className).toContain("pointer-coarse:size-11");
    }
    // 窄屏仍有页数/范围指示（compactLabel）
    expect(document.querySelector('[data-slot="pagination-compact"]')?.textContent).toContain("第 2 / 5 页");
  });

  it("页码是真实链接（hrefFor 返回值），左键点击拦截为客户端切换", () => {
    const { props } = renderFooter({ page: 1 });
    const page2 = screen.getByLabelText("第 2 页");
    expect(page2.tagName).toBe("A");
    expect(page2).toHaveAttribute("href", "/tunnels?page=2&pageSize=20");
    fireEvent.click(page2);
    expect(props.onPageChange).toHaveBeenCalledWith(2);
  });

  it("越界页码夹到末页（page=99 落在最后一页）", () => {
    renderFooter({ page: 99 });
    expect(screen.getByText("第 81–100 条，共 100 条")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "下一页" })).toBeDisabled();
  });

  it("切换每页条数：官方 Select 选择 50 调用 onPageSizeChange(50)", () => {
    const onPageSizeChange = vi.fn();
    renderFooter({ page: 1, onPageSizeChange });
    const trigger = screen.getByLabelText("每页条数");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = screen.getByRole("option", { name: "50" });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);
    expect(onPageSizeChange).toHaveBeenCalledWith(50);
  });

  it("无总数契约且 total 小于起始序号：范围不倒挂（from ≤ total）", () => {
    renderFooter({
      page: 2,
      pageSize: 20,
      total: 5,
      pageCount: 2,
      rangeLabel: undefined,
    });
    expect(screen.getByText("第 5–5 条，共 5 条")).toBeInTheDocument();
    expect(screen.queryByText(/第 21–/)).toBeNull();
  });

  it("无全局总数契约：pageCount/hasNext/rangeLabel 覆盖语义，缺 onPageSizeChange 不渲染 Select", () => {
    const onPageChange = vi.fn();
    renderFooter({
      page: 2,
      pageSize: 20,
      total: 20,
      pageCount: 3,
      hasNext: true,
      rangeLabel: "第 21–40 条（本页）",
      onPageSizeChange: undefined,
      onPageChange,
    });
    expect(screen.getByText("第 21–40 条（本页）")).toBeInTheDocument();
    expect(screen.queryByLabelText("每页条数")).toBeNull();
    expect(screen.getByRole("button", { name: "下一页" })).toBeEnabled();
    expect(screen.getByLabelText("第 1 页")).toHaveAttribute("href", "/tunnels?page=1&pageSize=20");
    fireEvent.click(screen.getByRole("button", { name: "下一页" }));
    expect(onPageChange).toHaveBeenCalledWith(3);
    // 末页 hasNext=false 时下一页禁用
    cleanupAndRender({
      page: 3,
      pageSize: 20,
      total: 20,
      pageCount: 3,
      hasNext: false,
      rangeLabel: "第 41–60 条（本页）",
      onPageSizeChange: undefined,
    });
    expect(screen.getByRole("button", { name: "下一页" })).toBeDisabled();
  });

  it("busy 时上下页禁用，数字页码也降级为禁用按钮且无 href", () => {
    renderFooter({ page: 2, busy: true });
    expect(screen.getByRole("button", { name: "上一页" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "下一页" })).toBeDisabled();
    for (const label of ["第 1 页", "第 2 页", "第 5 页"]) {
      const pageButton = screen.getByRole("button", { name: label });
      expect(pageButton.tagName).toBe("BUTTON");
      expect(pageButton).toBeDisabled();
      expect(pageButton).not.toHaveAttribute("href");
      expect(pageButton).toHaveAttribute("aria-disabled", "true");
    }
    expect(screen.queryByRole("link", { name: "第 2 页" })).toBeNull();
  });

  it("未提供 hrefFor 时页码为按钮形态（无 href），点击调用 onPageChange", () => {
    const onPageChange = vi.fn();
    renderFooter({ page: 1, hrefFor: undefined, onPageChange });
    const page2 = screen.getByRole("button", { name: "第 2 页" });
    expect(page2.tagName).toBe("BUTTON");
    expect(page2).not.toHaveAttribute("href");
    fireEvent.click(page2);
    expect(onPageChange).toHaveBeenCalledWith(2);
  });

  it("非 reduced-motion：进场沿用 PageFooter slide-in 类", () => {
    renderFooter();
    const bar = document.querySelector<HTMLElement>('[data-slot="page-footer"]');
    expect(bar?.className).toContain("animate-in");
    expect(bar?.className).toContain("slide-in-from-bottom-2");
    expect(bar).not.toHaveAttribute("data-motion", "reduced");
  });

  it("prefers-reduced-motion: reduce → data-motion=reduced 且无 animate-in/slide 类", () => {
    renderFooter({}, { reducedMotion: true });
    const bar = document.querySelector<HTMLElement>('[data-slot="page-footer"]');
    expect(bar).toHaveAttribute("data-motion", "reduced");
    expect(bar?.className).not.toContain("animate-in");
    expect(bar?.className).not.toContain("slide-in-from-bottom-2");
  });

  it("无 Provider 时原位降级（不报错、控件可用）", () => {
    const onPageChange = vi.fn();
    renderFooter({ page: 1, onPageChange }, { withProvider: false });
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    const bar = document.querySelector('[data-slot="page-footer"]');
    expect(bar).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "下一页" }));
    expect(onPageChange).toHaveBeenCalledWith(2);
  });

  it("--footer-height 安全区单源：glass.css 定义默认 0px 与 data-has-footer=true → footer-panel-height，app-content-safe 使用它", () => {
    const css = readFileSync(
      path.resolve(import.meta.dirname, "../../glass.css"),
      "utf8",
    );
    expect(css).toMatch(/--footer-height:\s*0px/);
    expect(css).toContain('[data-slot="sidebar-inset"][data-has-footer="true"]');
    expect(css).toContain("--footer-height: var(--footer-panel-height)");
    expect(css).toMatch(/padding-bottom:\s*calc\(var\(--footer-height\)\s*\+\s*var\(--content-inset\)\)/);
  });
});

function cleanupAndRender(overrides: Partial<Parameters<typeof PaginationFooter>[0]>) {
  cleanup();
  render(
    <PaginationFooter
      page={overrides.page ?? 1}
      pageSize={overrides.pageSize ?? 20}
      total={overrides.total ?? 0}
      hrefFor={overrides.hrefFor ?? ((page, pageSize) => `/tunnels?page=${page}&pageSize=${pageSize}`)}
      onPageChange={overrides.onPageChange ?? vi.fn()}
      onPageSizeChange={overrides.onPageSizeChange}
      pageCount={overrides.pageCount}
      hasNext={overrides.hasNext}
      rangeLabel={overrides.rangeLabel}
    />,
  );
}
