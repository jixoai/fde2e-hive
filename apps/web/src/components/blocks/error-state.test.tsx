// FDE2E Hive web —— ErrorState 单测（技术详情默认收起 / 展开见原始码 / 重试回调）
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { ErrorState } from "@/components/blocks/error-state";

describe("ErrorState", () => {
  it("渲染人话标题 / 原因 / 建议动作，容器带 alert 语义", () => {
    render(
      <ErrorState
        title="通道服务暂时不可用"
        message="服务端暂时无法响应。"
        hint="请稍后重试；持续出现请联系管理员。"
      />,
    );
    const alert = screen.getByRole("alert");
    expect(alert).toBeInTheDocument();
    expect(screen.getByText("通道服务暂时不可用")).toBeInTheDocument();
    expect(screen.getByText("服务端暂时无法响应。")).toBeInTheDocument();
    expect(screen.getByText("请稍后重试；持续出现请联系管理员。")).toBeInTheDocument();
  });

  it("技术详情默认收起：原始错误码不在一级视图", () => {
    render(<ErrorState message="请求失败" code="E_TUNNEL_QUOTA" />);
    expect(screen.getByText("技术详情")).toBeInTheDocument();
    expect(screen.queryByText(/E_TUNNEL_QUOTA/)).not.toBeInTheDocument();
  });

  it("展开技术详情后可见原始错误码与附加 details", async () => {
    render(
      <ErrorState
        message="请求失败"
        code="E_TUNNEL_QUOTA"
        details={<span>GET /api/tunnels → 500</span>}
      />,
    );
    fireEvent.click(screen.getByText("技术详情"));
    await waitFor(() => expect(screen.getByText(/E_TUNNEL_QUOTA/)).toBeInTheDocument());
    expect(screen.getByText("GET /api/tunnels → 500")).toBeInTheDocument();
  });

  it("无 code/details 时不渲染「技术详情」入口", () => {
    render(<ErrorState message="请求失败" />);
    expect(screen.queryByText("技术详情")).not.toBeInTheDocument();
  });

  it("重试按钮触发回调", () => {
    const onRetry = vi.fn();
    render(<ErrorState message="请求失败" onRetry={onRetry} />);
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("自定义 retryLabel 生效；未提供 onRetry 时不渲染按钮", () => {
    const { rerender } = render(
      <ErrorState message="请求失败" onRetry={() => undefined} retryLabel="重新加载" />,
    );
    expect(screen.getByRole("button", { name: "重新加载" })).toBeInTheDocument();
    rerender(<ErrorState message="请求失败" />);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
});
