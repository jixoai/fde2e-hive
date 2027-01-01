// FDE2E Hive web —— 一次性凭据对话框单测（OneTimeSecretDialog）
//
// 锁定：只读字段、每字段独立复制、「仅显示一次」警示、附加内容 slot、完成关闭。
import type * as React from "react";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { toast } from "sonner";

import {
  ONE_TIME_SECRET_DEFAULT_NOTE,
  OneTimeSecretDialog,
} from "@/components/blocks/one-time-secret-dialog";
import { splitDialogSummary } from "@/test/dialog-layout";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const writeText = vi.fn<(text: string) => Promise<void>>();

beforeEach(() => {
  writeText.mockReset();
  writeText.mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText },
  });
});

afterEach(() => {
  vi.mocked(toast.success).mockClear();
  vi.mocked(toast.error).mockClear();
});

function renderDialog(props: Partial<React.ComponentProps<typeof OneTimeSecretDialog>> = {}) {
  const onOpenChange = vi.fn();
  render(
    <OneTimeSecretDialog
      open
      onOpenChange={onOpenChange}
      title="新的初始密码"
      description="仅显示一次；关闭后无法再次查看，请复制并通过安全渠道送达。"
      fields={[{ label: "初始密码", value: "hive-pw-123456" }]}
      {...props}
    />,
  );
  return { onOpenChange };
}

describe("OneTimeSecretDialog", () => {
  it("渲染标题/说明/「仅显示一次」警示与只读字段", () => {
    renderDialog();
    const dialog = screen.getByRole("dialog", { name: "新的初始密码" });
    expect(
      within(dialog).getByText("仅显示一次；关闭后无法再次查看，请复制并通过安全渠道送达。"),
    ).toBeInTheDocument();
    expect(within(dialog).getByText("仅显示一次")).toBeInTheDocument();
    expect(within(dialog).getByText(ONE_TIME_SECRET_DEFAULT_NOTE)).toBeInTheDocument();

    const input = within(dialog).getByDisplayValue("hive-pw-123456");
    expect(input).toHaveAttribute("readonly");
    expect(input).toHaveAttribute("aria-label", "初始密码");
  });

  it("每个字段独立复制自己的完整值", async () => {
    renderDialog({
      fields: [
        { label: "用户名", value: "alice" },
        { label: "初始密码", value: "hive-pw-123456" },
      ],
    });
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByRole("button", { name: "复制用户名" })).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "复制初始密码" }));
    expect(writeText).toHaveBeenCalledWith("hive-pw-123456");
    expect(writeText).not.toHaveBeenCalledWith("alice");
    await act(async () => {
      await Promise.resolve();
    });
    expect(toast.success).toHaveBeenCalled();
  });

  it("multiline 字段用 Textarea 展示并复制全文", async () => {
    const toml = '[proxies]\nname = "hive"';
    renderDialog({
      title: "通道已创建 · frpc 配置",
      description: "保存为 frpc.toml 并启动。",
      fields: [
        { label: "通道域名", value: "local-x-hive.fde2e.com" },
        { label: "frpc 配置", value: toml, multiline: true },
      ],
    });
    const dialog = screen.getByRole("dialog", { name: "通道已创建 · frpc 配置" });
    const textarea = within(dialog).getByRole("textbox", { name: "frpc 配置" });
    expect(textarea.tagName).toBe("TEXTAREA");
    expect(textarea).toHaveAttribute("readonly");
    expect(textarea).toHaveValue(toml);

    fireEvent.click(within(dialog).getByRole("button", { name: "复制frpc 配置" }));
    expect(writeText).toHaveBeenCalledWith(toml);
  });

  it("note 覆盖默认警示；children 渲染附加内容；confirmLabel 可定制", () => {
    renderDialog({
      note: "关闭本窗口后将无法再次查看该密码。",
      confirmLabel: "我已保存",
      children: <p>附加操作区</p>,
    });
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByText("关闭本窗口后将无法再次查看该密码。")).toBeInTheDocument();
    expect(within(dialog).getByText("附加操作区")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "我已保存" })).toBeInTheDocument();
  });

  it("邀请注册形态：alertTitle / note / copyLabel 可覆盖（「请安全送达」而非一次性）", () => {
    renderDialog({
      title: "邀请注册已创建",
      description: "复制后通过安全渠道发给他人在注册页使用。",
      alertTitle: "请安全送达",
      note: "该邀请码可在「邀请注册」列表随时查看与复制。",
      fields: [{ label: "邀请码", value: "ABC123", copyLabel: "复制邀请码" }],
    });
    const dialog = screen.getByRole("dialog", { name: "邀请注册已创建" });
    expect(within(dialog).getByText("请安全送达")).toBeInTheDocument();
    expect(
      within(dialog).getByText("该邀请码可在「邀请注册」列表随时查看与复制。"),
    ).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "复制邀请码" })).toBeInTheDocument();
  });

  it("「完成」触发 onOpenChange(false)（由调用方清空明文）", () => {
    const { onOpenChange } = renderDialog();
    fireEvent.click(screen.getByRole("button", { name: "完成" }));
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("open=false 时不渲染对话框内容", () => {
    renderDialog({ open: false });
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

describe("OneTimeSecretDialog · 三段标准布局", () => {
  it("为 split 三段：header 固定、DialogBody 唯一滚动、footer 固定无负 margin", () => {
    renderDialog();
    const dialog = screen.getByRole("dialog");
    const info = splitDialogSummary(dialog);
    expect(info.isSplit).toBe(true);
    expect(info.headerHasPadding).toBe(true);
    expect(info.bodyIsScrollContainer).toBe(true);
    expect(info.footerFixed).toBe(true);
    expect(info.footerNoNegativeMargin).toBe(true);
    expect(info.allOk).toBe(true);
  });
});

});
