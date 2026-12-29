// FDE2E Hive web —— PageHeader 单测（h1 层级 / 去眉标无描述 / 动作区）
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

  it("actions 渲染（不传眉标与描述）", () => {
    render(<PageHeader title="通道" actions={<button type="button">创建通道</button>} />);
    expect(screen.getByRole("button", { name: "创建通道" })).toBeInTheDocument();
    expect(document.querySelectorAll("p")).toHaveLength(0);
  });

  it("可选部分缺省时不渲染空容器", () => {
    const { container } = render(<PageHeader title="总览" />);
    expect(container.querySelector("h1")).toBeInTheDocument();
    expect(container.querySelectorAll("p")).toHaveLength(0);
    expect(container.querySelector("h1")?.nextElementSibling).toBeNull();
  });

  it("className 追加在页头容器上（业务布局钩子）", () => {
    const { container } = render(<PageHeader title="首页" className="mb-6" />);
    expect(container.querySelector('[data-slot="page-header"]')).toHaveClass("mb-6");
  });
});
