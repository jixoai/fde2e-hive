// FDE2E Hive web —— PageTabs 标准件单测（桌面 h-8 / 移动 h-12 + 触发 h-full / 单行横向滚动）
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { PageTabs } from "@/components/blocks/page-tabs";

function renderPageTabs() {
  const onValueChange = vi.fn<(v: string) => void>();
  const view = render(
    <MemoryRouter>
      <PageTabs
        ariaLabel="测试视图"
        items={[
          { value: "all", label: "全部" },
          { value: "product", label: "产品应用" },
          { value: "integration", label: "集成服务" },
        ]}
        value="all"
        onValueChange={onValueChange}
      />
    </MemoryRouter>,
  );
  return { ...view, onValueChange };
}

describe("PageTabs", () => {
  it("桌面 h-8 / 移动 h-12 + 外层滚动容器 overflow-x-auto，无 h-auto/flex-wrap（禁止折行压缩）", () => {
    const { container } = renderPageTabs();
    const list = screen.getByRole("tablist", { name: "测试视图" });
    const scroll = container.querySelector('[data-slot="page-tabs-scroll"]');
    expect(list.className).toContain("h-8");
    expect(list.className).toContain("max-md:h-12");
    expect(list.className).toContain("pointer-coarse:h-12");
    expect(list.className).not.toContain("h-auto");
    expect(list.className).not.toContain("flex-wrap");
    expect(list.className).not.toContain("max-md:min-h-");
    expect(list.className).toContain("p-0");
    /* 列表自身不设 overflow（避免裁掉 line variant 的 after:bottom-[-5px] 下划线）；横向滚动在外层容器。 */
    expect(list.className).not.toContain("overflow-x-auto");
    expect(list.className).not.toContain("overflow-hidden");
    expect(scroll?.className).toContain("overflow-x-auto");
    expect(scroll?.className).toContain("max-w-full");
    expect(scroll?.className).not.toContain("pb-2");
  });

  it("触发 h-full（桌面 31 / 移动 47）+ coarse 触屏 h-11（44px），shrink-0 whitespace-nowrap", () => {
    renderPageTabs();
    for (const tab of screen.getAllByRole("tab")) {
      expect(tab.className).toContain("h-full");
      expect(tab.className).toContain("shrink-0");
      expect(tab.className).toContain("whitespace-nowrap");
      expect(tab.className).toContain("flex-none");
      expect(tab.className).toContain("pointer-coarse:h-11");
      expect(tab.className).not.toContain("max-md:min-h-11");
      expect(tab.className).not.toContain("pointer-coarse:min-h-11");
    }
  });

  it("line variant：滚动容器补 pb-2 容纳官方 after:bottom-[-5px] 下划线，列表自身不设 overflow", () => {
    const { container } = render(
      <MemoryRouter>
        <PageTabs
          variant="line"
          ariaLabel="交易模块视图"
          items={[
            { value: "overview", label: "总览", to: "/pay", end: true },
            { value: "apps", label: "应用", to: "/pay/apps" },
          ]}
          value="overview"
        />
      </MemoryRouter>,
    );
    const scroll = container.querySelector('[data-slot="page-tabs-scroll"]');
    const list = screen.getByRole("tablist", { name: "交易模块视图" });
    expect(scroll?.className).toContain("overflow-x-auto");
    expect(scroll?.className).toContain("pb-2");
    expect(list.className).not.toContain("overflow-x-auto");
    expect(list.className).not.toContain("overflow-hidden");
    expect(list.className).toContain("data-[variant=line]:rounded-none");
  });

  it("aria-label 与 tab 语义、切换回调", () => {
    const { onValueChange } = renderPageTabs();
    expect(screen.getByRole("tablist", { name: "测试视图" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "全部" })).toHaveAttribute("aria-selected", "true");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "产品应用" }));
    fireEvent.click(screen.getByRole("tab", { name: "产品应用" }));
    expect(onValueChange).toHaveBeenCalledTimes(1);
    expect(onValueChange.mock.calls[0]?.[0]).toBe("product");
  });

  it("深链页签（to）渲染为带 href 的链接触发器", () => {
    render(
      <MemoryRouter>
        <PageTabs
          ariaLabel="深链视图"
          items={[
            { value: "overview", label: "总览", to: "/pay", end: true },
            { value: "apps", label: "应用", to: "/pay/apps" },
          ]}
          value="overview"
        />
      </MemoryRouter>,
    );
    const overview = screen.getByRole("tab", { name: "总览" });
    expect(overview).toHaveAttribute("href", "/pay");
    expect(screen.getByRole("tab", { name: "应用" })).toHaveAttribute("href", "/pay/apps");
  });
});
