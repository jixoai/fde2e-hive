// FDE2E Hive web —— 列表页骨架单测（ListPageLayout）
//
// 锁定：header/toolbar/content/footer 结构与顺序；isEmpty 隐藏分页；不内建表格逻辑。
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { ListPageLayout } from "@/components/blocks/list-page-layout";

describe("ListPageLayout", () => {
  it("按 header → toolbar → content → footer 顺序渲染", () => {
    const { container } = render(
      <ListPageLayout
        header={<h1>通道</h1>}
        toolbar={<div>筛选</div>}
        footer={<div>分页</div>}
      >
        <div>内容</div>
      </ListPageLayout>,
    );

    const root = container.querySelector('[data-slot="list-page-layout"]');
    expect(root).not.toBeNull();
    const slots = Array.from(root?.querySelectorAll("[data-slot]") ?? []).map((node) =>
      node.getAttribute("data-slot"),
    );
    expect(slots).toEqual([
      "list-page-header",
      "list-page-toolbar",
      "list-page-content",
      "list-page-footer",
    ]);
    expect(screen.getByText("通道")).toBeInTheDocument();
    expect(screen.getByText("筛选")).toBeInTheDocument();
    expect(screen.getByText("内容")).toBeInTheDocument();
    expect(screen.getByText("分页")).toBeInTheDocument();
  });

  it("isEmpty 时不渲染 footer（0 行时页码是噪声）", () => {
    render(
      <ListPageLayout isEmpty footer={<div>分页</div>}>
        <div>空态</div>
      </ListPageLayout>,
    );
    expect(screen.queryByText("分页")).not.toBeInTheDocument();
    expect(screen.getByText("空态")).toBeInTheDocument();
  });

  it("无 footer / 无 header / 无 toolbar 时只渲染存在部分", () => {
    const { container } = render(
      <ListPageLayout>
        <div>只有内容</div>
      </ListPageLayout>,
    );
    expect(container.querySelector('[data-slot="list-page-header"]')).toBeNull();
    expect(container.querySelector('[data-slot="list-page-toolbar"]')).toBeNull();
    expect(container.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(screen.getByText("只有内容")).toBeInTheDocument();
  });

  it("data-empty 标记空态（审计/样式钩子），非空不设标记", () => {
    const { container, rerender } = render(
      <ListPageLayout isEmpty>
        <div>空态</div>
      </ListPageLayout>,
    );
    const root = container.querySelector('[data-slot="list-page-layout"]');
    expect(root).toHaveAttribute("data-empty", "true");

    rerender(
      <ListPageLayout>
        <div>内容</div>
      </ListPageLayout>,
    );
    expect(container.querySelector('[data-slot="list-page-layout"]')).not.toHaveAttribute(
      "data-empty",
    );
  });
});
