// FDE2E Hive web —— EmptyState 单测（引导式空态：标题/价值说明/主次动作）
import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { EmptyState } from "@/components/blocks/empty-state";

describe("EmptyState", () => {
  it("渲染人话标题、价值说明与图标", () => {
    const { container } = render(
      <EmptyState
        icon={<span data-testid="empty-icon">◎</span>}
        title="还没有创建通道"
        description="创建后即可把本机服务映射到公网。"
      />,
    );
    expect(container.querySelector('[data-slot="empty-state"]')).toBeInTheDocument();
    expect(screen.getByText("还没有创建通道")).toBeInTheDocument();
    expect(screen.getByText("创建后即可把本机服务映射到公网。")).toBeInTheDocument();
    expect(screen.getByTestId("empty-icon")).toBeInTheDocument();
  });

  it("主 CTA 与次动作同时渲染", () => {
    render(
      <EmptyState
        title="没有匹配的域名"
        description="调整筛选条件再试。"
        action={<button type="button">申请域名</button>}
        secondaryAction={<button type="button">清除筛选</button>}
      />,
    );
    expect(screen.getByRole("button", { name: "申请域名" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "清除筛选" })).toBeInTheDocument();
  });

  it("仅主 CTA 时不渲染次动作", () => {
    render(
      <EmptyState
        title="还没有创建令牌"
        description="令牌用于 CLI 与自动化调用。"
        action={<button type="button">创建令牌</button>}
      />,
    );
    expect(screen.getByRole("button", { name: "创建令牌" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "清除筛选" })).not.toBeInTheDocument();
  });

  it("无任何动作时不渲染动作区", () => {
    const { container } = render(<EmptyState title="暂无内容" />);
    expect(container.querySelector('[data-slot="empty-content"]')).toBeNull();
  });

  it("标题与说明都可省略描述（不铺占位文案）", () => {
    render(<EmptyState title="还没有审计记录" />);
    expect(screen.getByText("还没有审计记录")).toBeInTheDocument();
    expect(screen.queryByText("暂无数据")).not.toBeInTheDocument();
  });
});
