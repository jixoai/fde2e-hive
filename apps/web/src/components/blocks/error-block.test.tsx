// FDE2E Hive web —— 整块错误态单测（ErrorBlock）
//
// 锁定：分型标题/人话原因、技术详情默认收起、覆盖文案与操作、onRetry 默认按钮。
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { ErrorBlock } from "@/components/blocks/error-block";
import { ApiError } from "@/lib/api";

describe("ErrorBlock", () => {
  it("按 errorInfo 分型渲染标题/原因/建议，容器带 alert 语义", () => {
    render(<ErrorBlock error={new ApiError(503, "E_UNAVAILABLE", "上游连接超时")} />);
    const alert = screen.getByRole("alert");
    expect(alert).toBeInTheDocument();
    expect(screen.getByText("服务暂时不可用")).toBeInTheDocument();
    expect(screen.getByText("上游连接超时")).toBeInTheDocument();
    expect(screen.getByText("服务端暂时无法响应，请稍后重试；持续出现请联系管理员。")).toBeInTheDocument();
  });

  it("技术详情默认收起：错误码/原始信息不在一级视图", () => {
    render(<ErrorBlock error={new ApiError(503, "E_UNAVAILABLE", "上游连接超时")} />);
    expect(screen.getByText("技术详情")).toBeInTheDocument();
    expect(screen.queryByText(/E_UNAVAILABLE/)).not.toBeInTheDocument();
    expect(screen.queryByText(/原始信息/)).not.toBeInTheDocument();
  });

  it("展开技术详情后可见错误码、原始信息与附加 details", async () => {
    render(
      <ErrorBlock
        error={new ApiError(503, "E_UNAVAILABLE", "上游连接超时")}
        details={<span>GET /api/tunnels → 503</span>}
      />,
    );
    fireEvent.click(screen.getByText("技术详情"));
    await waitFor(() => expect(screen.getByText(/E_UNAVAILABLE/)).toBeInTheDocument());
    expect(screen.getByText("原始信息：上游连接超时")).toBeInTheDocument();
    expect(screen.getByText("GET /api/tunnels → 503")).toBeInTheDocument();
  });

  it("页面可覆盖标题/影响面/操作（如审计 403 的「切回我的资产」）", () => {
    render(
      <ErrorBlock
        error={new ApiError(403, "E_FORBIDDEN", "当前账号没有执行此操作的权限")}
        title="需要管理员权限"
        message="全站审计仅管理员可读；可切回「我的资产」，查看你本人发起的操作。"
        hint={null}
        actions={<button type="button">查看我的资产</button>}
      />,
    );
    expect(screen.getByText("需要管理员权限")).toBeInTheDocument();
    expect(
      screen.getByText("全站审计仅管理员可读；可切回「我的资产」，查看你本人发起的操作。"),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "查看我的资产" })).toBeInTheDocument();
    /* hint=null 明确关闭分型建议（不重复铺两层说明） */
    expect(screen.queryByText("当前账号没有执行此操作的权限；请联系管理员确认能力分配。")).toBeNull();
  });

  it("未给 actions 时 onRetry 渲染默认重试按钮", () => {
    const onRetry = vi.fn();
    render(<ErrorBlock error={new Error("boom")} onRetry={onRetry} retryLabel="重新加载" />);
    fireEvent.click(screen.getByRole("button", { name: "重新加载" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("无 error 时给中性兜底标题，不渲染技术详情", () => {
    render(<ErrorBlock />);
    expect(screen.getByText("加载失败")).toBeInTheDocument();
    expect(screen.getByText("请求失败，请稍后重试。")).toBeInTheDocument();
    expect(screen.queryByText("技术详情")).not.toBeInTheDocument();
  });
});
