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
  it("桌面 h-8 / 移动 h-12 + overflow-x-auto，无 h-auto/flex-wrap（禁止折行压缩）", () => {
    renderPageTabs();
    const list = screen.getByRole("tablist", { name: "测试视图" });
    expect(list.className).toContain("h-8");
    expect(list.className).toContain("max-md:h-12");
    expect(list.className).toContain("overflow-x-auto");
    expect(list.className).not.toContain("h-auto");
    expect(list.className).not.toContain("flex-wrap");
    expect(list.className).not.toContain("max-md:min-h-");
    expect(list.className).toContain("p-0");
  });

  it("触发 h-full（桌面 31 / 移动 47）且 shrink-0 whitespace-nowrap", () => {
    renderPageTabs();
    for (const tab of screen.getAllByRole("tab")) {
      expect(tab.className).toContain("h-full");
      expect(tab.className).toContain("shrink-0");
      expect(tab.className).toContain("whitespace-nowrap");
      expect(tab.className).toContain("flex-none");
      expect(tab.className).not.toContain("max-md:min-h-11");
      expect(tab.className).not.toContain("pointer-coarse:min-h-11");
    }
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
