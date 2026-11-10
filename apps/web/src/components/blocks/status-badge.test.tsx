// FDE2E Hive web —— StatusBadge 单测（tone→语义令牌类 / label 可读 / description 提示）
import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { StatusBadge } from "@/components/blocks/status-badge";
import type { StatusTone } from "@/lib/status";

const TONES: Array<{
  tone: StatusTone;
  label: string;
  soft: string;
  foreground: string;
  border: string;
}> = [
  {
    tone: "success",
    label: "生效中",
    soft: "bg-success-soft",
    foreground: "text-success-soft-foreground",
    border: "[--border:var(--color-success-line)]",
  },
  {
    tone: "warning",
    label: "已过期",
    soft: "bg-warning-soft",
    foreground: "text-warning-soft-foreground",
    border: "[--border:var(--color-warning-line)]",
  },
  {
    tone: "danger",
    label: "已吊销",
    soft: "bg-danger-soft",
    foreground: "text-danger-soft-foreground",
    border: "[--border:var(--color-danger-line)]",
  },
  {
    tone: "info",
    label: "继承",
    soft: "bg-info-soft",
    foreground: "text-info-soft-foreground",
    border: "[--border:var(--color-info-line)]",
  },
  {
    tone: "neutral",
    label: "已释放",
    soft: "bg-neutral-soft",
    foreground: "text-neutral-soft-foreground",
    border: "[--border:var(--color-neutral-line)]",
  },
];

describe("StatusBadge", () => {
  it.each(TONES)("$tone → 渲染 $label 与对应语义令牌", ({ tone, label, soft, foreground, border }) => {
    render(<StatusBadge tone={tone} label={label} />);
    const badge = screen.getByText(label);
    expect(badge).toHaveAttribute("data-tone", tone);
    expect(badge).toHaveClass(soft, foreground, border);
  });

  it("description 作为原生 title 提示，不占用一级版面文本", () => {
    render(<StatusBadge tone="success" label="生效中" description="通道在线，公网可访问。" />);
    const badge = screen.getByText("生效中");
    expect(badge).toHaveAttribute("title", "通道在线，公网可访问。");
    expect(screen.queryByText("通道在线，公网可访问。")).not.toBeInTheDocument();
  });

  it("未提供 description 时不生成 title 属性", () => {
    render(<StatusBadge tone="neutral" label="未知状态" />);
    expect(screen.getByText("未知状态")).not.toHaveAttribute("title");
  });

  it("label 是徽章内可读文本（图标不替代文案）", () => {
    render(
      <StatusBadge
        tone="danger"
        label="已吊销"
        icon={<span data-testid="tone-icon">!</span>}
      />,
    );
    const badge = screen.getByText("已吊销");
    expect(badge).toBeVisible();
    expect(screen.getByTestId("tone-icon")).toBeInTheDocument();
  });
});
