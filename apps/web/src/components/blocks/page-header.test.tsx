// FDE2E Hive web —— PageHeader 单测（eyebrow / h1 层级 / 描述 / 动作区）
import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { PageHeader } from "@/components/blocks/page-header";

describe("PageHeader", () => {
  it("title 渲染为唯一 h1（页面主标题层级）", () => {
    render(<PageHeader title="通道" />);
    const heading = screen.getByRole("heading", { level: 1 });
    expect(heading).toHaveTextContent("通道");
    expect(screen.getAllByRole("heading")).toHaveLength(1);
  });

  it("eyebrow / description / actions 全部渲染", () => {
    render(
      <PageHeader
        eyebrow="平台 · 通道"
        title="通道"
        description="把本机服务映射到公网，吊销后立即断开。"
        actions={<button type="button">创建通道</button>}
      />,
    );
    expect(screen.getByText("平台 · 通道")).toBeInTheDocument();
    expect(screen.getByText("把本机服务映射到公网，吊销后立即断开。")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "创建通道" })).toBeInTheDocument();
  });

  it("可选部分缺省时不渲染空容器", () => {
    const { container } = render(<PageHeader title="总览" />);
    expect(container.querySelector("h1")).toBeInTheDocument();
    // 只有 h1；eyebrow / description 段落与动作区都不存在。
    expect(container.querySelectorAll("p")).toHaveLength(0);
    expect(container.querySelector("h1")?.nextElementSibling).toBeNull();
  });

  it("className 追加在页头容器上（业务布局钩子）", () => {
    const { container } = render(<PageHeader title="账户" className="mb-6" />);
    expect(container.querySelector('[data-slot="page-header"]')).toHaveClass("mb-6");
  });
});
