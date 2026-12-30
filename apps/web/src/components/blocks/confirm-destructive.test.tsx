// FDE2E Hive web —— ConfirmDestructive 单测（分级危险操作确认，design §3.1 / spec console-ux）
//
// 覆盖两条确认路径：
//   - 键入式（confirmWord）：不匹配不可确认，匹配后才启用并回调；
//   - 可逆式（无 confirmWord）：确认即回调；取消只请求关闭、不回调。
import type { ComponentProps } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";

type ConfirmProps = ComponentProps<typeof ConfirmDestructive>;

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
  writeText.mockReset();
});

function renderConfirm(props: Partial<ConfirmProps> = {}) {
  const onOpenChange = vi.fn();
  const onConfirm = vi.fn();
  render(
    <ConfirmDestructive
      open
      onOpenChange={onOpenChange}
      title="吊销令牌？"
      description="令牌将立即失效，使用该令牌的脚本会收到 401。"
      confirmLabel="吊销令牌"
      onConfirm={onConfirm}
      {...props}
    />,
  );
  return { onOpenChange, onConfirm };
}

describe("ConfirmDestructive", () => {
  it("键入式：不匹配不可确认，匹配后才启用并回调", async () => {
    const { onConfirm } = renderConfirm({ confirmWord: "CI 部署" });

    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "吊销令牌" });
    expect(confirm).toBeDisabled();

    const input = within(dialog).getByRole("textbox");
    fireEvent.change(input, { target: { value: "CI" } });
    expect(confirm).toBeDisabled();

    /* 前后空白不改变「已键入」判定：trim 后与目标标识完全一致才放行。 */
    fireEvent.change(input, { target: { value: "  CI 部署  " } });
    expect(confirm).toBeEnabled();

    fireEvent.click(confirm);
    expect(onConfirm).toHaveBeenCalledTimes(1);
    /* 非 requireReason 场景不向调用方传原因。 */
    expect(onConfirm).toHaveBeenCalledWith(undefined);
  });

  it("键入目标旁提供复制：点击写入完整目标标识（共享复制件）", async () => {
    renderConfirm({ confirmWord: "CI 部署" });

    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "复制 CI 部署" }));

    await waitFor(() => expect(writeText).toHaveBeenCalledWith("CI 部署"));
  });

  it("可逆式：无需键入，确认即回调", async () => {    const { onConfirm } = renderConfirm();

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).queryByRole("textbox")).toBeNull();
    const confirm = within(dialog).getByRole("button", { name: "吊销令牌" });
    expect(confirm).toBeEnabled();

    fireEvent.click(confirm);
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it("可逆式：取消只请求关闭，不回调", async () => {
    const { onConfirm, onOpenChange } = renderConfirm();

    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));

    expect(onConfirm).not.toHaveBeenCalled();
    /* Base UI 的 onOpenChange 第二参是事件详情；只断言关闭意图本身。 */
    expect(onOpenChange).toHaveBeenCalledTimes(1);
    expect(onOpenChange.mock.calls[0]?.[0]).toBe(false);
  });

  it("confirmDisabled：业务前置条件不满足时禁用确认键且不回调", async () => {
    const { onConfirm } = renderConfirm({ confirmDisabled: true });

    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "吊销令牌" });
    expect(confirm).toBeDisabled();
    fireEvent.click(confirm);
    expect(onConfirm).not.toHaveBeenCalled();
  });

  it("confirmDisabled=false 时可正常确认", async () => {
    const { onConfirm } = renderConfirm({ confirmDisabled: false });
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "吊销令牌" });
    expect(confirm).toBeEnabled();
    fireEvent.click(confirm);
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });
});
