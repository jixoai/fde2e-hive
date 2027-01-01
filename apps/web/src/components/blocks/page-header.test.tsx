// FDE2E Hive web —— PageHeader 单测（顶栏身份注册 / 内容区操作条 / 无 provider 降级）
import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { PageChromeProvider, usePageIdentity } from "@/components/blocks/page-chrome";
import { PageHeader } from "@/components/blocks/page-header";

function IdentityProbe() {
  const identity = usePageIdentity();
  return (
    <header data-testid="probe-header">
      <h1 id="page-title">{identity ? identity.title : "fallback"}</h1>
      {identity?.meta ? <span data-slot="page-meta">{identity.meta}</span> : null}
    </header>
  );
}

describe("PageHeader", () => {
  it("无 Provider（独立挂载）：不渲染标题、不渲染空容器，只保留可选 actions", () => {
    const { container } = render(<PageHeader title="通道" />);
    expect(container.firstChild).toBeNull();
    expect(screen.queryByRole("heading")).toBeNull();
  });

  it("带 Provider：标题注册进顶栏，内容区只剩 actions 操作条（无标题/说明/段落）", () => {
    const { container } = render(
      <PageChromeProvider>
        <IdentityProbe />
        <PageHeader title="通道" meta="2 个通道" actions={<button type="button">创建通道</button>} />
      </PageChromeProvider>,
    );
    expect(screen.getByRole("heading", { level: 1, name: "通道" })).toBeInTheDocument();
    expect(screen.getByText("2 个通道")).toBeInTheDocument();
    const actionBar = container.querySelector('[data-slot="page-header"]');
    expect(actionBar).not.toBeNull();
    expect(actionBar?.querySelector("h1, h2, h3, p")).toBeNull();
    expect(screen.getByRole("button", { name: "创建通道" })).toBeInTheDocument();
  });

  it("只有 title 无 actions：内容区不渲染任何节点", () => {
    const { container } = render(
      <PageChromeProvider>
        <IdentityProbe />
        <PageHeader title="总览" />
      </PageChromeProvider>,
    );
    expect(screen.getByRole("heading", { level: 1, name: "总览" })).toBeInTheDocument();
    expect(container.querySelector('[data-slot="page-header"]')).toBeNull();
  });

  it("className 追加在操作条上（业务布局钩子）", () => {
    const { container } = render(
      <PageChromeProvider>
        <PageHeader title="首页" actions={<button type="button">动作</button>} className="mb-6" />
      </PageChromeProvider>,
    );
    expect(container.querySelector('[data-slot="page-header"]')).toHaveClass("mb-6");
  });

  it("标题注册随 props 更新：同一页面切换状态时顶栏标题与 meta 跟着变", () => {
    const { rerender } = render(
      <PageChromeProvider>
        <IdentityProbe />
        <PageHeader title="加载中标题" meta="加载中" />
      </PageChromeProvider>,
    );
    expect(screen.getByRole("heading", { level: 1, name: "加载中标题" })).toBeInTheDocument();
    rerender(
      <PageChromeProvider>
        <IdentityProbe />
        <PageHeader title="组织名" meta="3 个成员" />
      </PageChromeProvider>,
    );
    expect(screen.getByRole("heading", { level: 1, name: "组织名" })).toBeInTheDocument();
    expect(screen.getByText("3 个成员")).toBeInTheDocument();
  });
});
