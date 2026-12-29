// FDE2E Hive web —— 服务端分页页脚单测（0 行不渲染 / 上一页下一页禁用 / 链接与回调）
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { DataPagination } from "@/components/blocks/data-pagination";

function setup(overrides: {
  page?: number;
  pageSize?: number;
  total?: number;
  onPageChange?: (page: number) => void;
  onPageSizeChange?: (pageSize: number) => void;
} = {}) {
  const props = {
    page: overrides.page ?? 1,
    pageSize: overrides.pageSize ?? 20,
    total: overrides.total ?? 100,
    hrefFor: (page: number, pageSize: number) =>
      `/tunnels?page=${page}&pageSize=${pageSize}`,
    onPageChange: overrides.onPageChange ?? vi.fn(),
    onPageSizeChange: overrides.onPageSizeChange ?? vi.fn(),
  };
  return { props, ...render(<DataPagination {...props} />) };
}

describe("DataPagination", () => {
  it("total <= 0 时不渲染任何分页控件", () => {
    const { container } = render(
      <DataPagination
        page={1}
        pageSize={20}
        total={0}
        hrefFor={() => "/tunnels"}
        onPageChange={() => undefined}
        onPageSizeChange={() => undefined}
      />,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it("移动端触控：上一页/下一页/页码/每页 Select 带 44px 触控类", () => {
    setup({ page: 2 });
    const prev = screen.getByRole("button", { name: "上一页" });
    const next = screen.getByRole("button", { name: "下一页" });
    const pageLink = screen.getByLabelText("第 1 页");
    const pageSize = screen.getByLabelText("每页条数");
    expect(prev.className).toContain("max-md:size-11");
    expect(prev.className).toContain("pointer-coarse:size-11");
    expect(next.className).toContain("max-md:size-11");
    expect(pageLink.className).toContain("max-md:size-11");
    expect(pageSize.className).toContain("max-md:min-h-11");
    expect(pageSize.className).toContain("pointer-coarse:min-h-11");
  });

  it("正常渲染范围计数与每页大小控件", () => {
    setup();
    expect(screen.getByText("第 1–20 条，共 100 条")).toBeInTheDocument();
    expect(screen.getByLabelText("每页条数")).toBeInTheDocument();
    expect(screen.getByLabelText("每页")).toBeInTheDocument();
  });

  it("第一页：上一页禁用、下一页可用", () => {
    const onPageChange = vi.fn();
    setup({ page: 1, onPageChange });
    expect(screen.getByRole("button", { name: "上一页" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "下一页" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "下一页" }));
    expect(onPageChange).toHaveBeenCalledWith(2);
  });

  it("末页：下一页禁用、上一页可用", () => {
    const onPageChange = vi.fn();
    setup({ page: 5, onPageChange });
    expect(screen.getByRole("button", { name: "下一页" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "上一页" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "上一页" }));
    expect(onPageChange).toHaveBeenCalledWith(4);
  });

  it("越界页码被夹到末页（范围与按钮状态一致）", () => {
    setup({ page: 99 });
    expect(screen.getByText("第 81–100 条，共 100 条")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "下一页" })).toBeDisabled();
  });

  it("页码是真实链接（href 可分享），左键点击拦截为客户端切换", () => {
    const onPageChange = vi.fn();
    setup({ page: 1, onPageChange });
    const page2 = screen.getByLabelText("第 2 页");
    // 官方 PaginationLink 以 Button 渲染出 <a href>（可中键新开 / 复制）。
    expect(page2.tagName).toBe("A");
    expect(page2).toHaveAttribute("href", "/tunnels?page=2&pageSize=20");
    fireEvent.click(page2);
    expect(onPageChange).toHaveBeenCalledWith(2);
  });

  it("单页数据时只有第 1 页链接，前后按钮均禁用", () => {
    setup({ page: 1, total: 5 });
    expect(screen.getByRole("button", { name: "上一页" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "下一页" })).toBeDisabled();
    expect(screen.getByLabelText("第 1 页")).toBeInTheDocument();
    expect(screen.queryByLabelText("第 2 页")).not.toBeInTheDocument();
  });
});
