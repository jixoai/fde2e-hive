// FDE2E Hive web —— 复制共享件单测（CopyButton / CopyableId）
//
// 锁定：统一 toast 文案、图标/状态反馈、读屏名不含完整值、失败兜底、短标识打码策略。
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { toast } from "sonner";

import {
  COPY_FAILURE_MESSAGE,
  COPY_SUCCESS_MESSAGE,
  CopyableId,
  CopyButton,
  maskId,
} from "@/components/blocks/copy-button";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const successToast = vi.mocked(toast.success);
const errorToast = vi.mocked(toast.error);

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
  vi.useRealTimers();
  successToast.mockClear();
  errorToast.mockClear();
});

describe("CopyButton", () => {
  it("默认渲染图标按钮：原生 button + 明确读屏名，不朗读值", () => {
    render(<CopyButton value="hive_secret_value" />);
    const button = screen.getByRole("button", { name: "复制" });
    expect(button.tagName).toBe("BUTTON");
    expect(button).toHaveAttribute("type", "button");
    expect(button).not.toHaveAccessibleName(/hive_secret_value/);
  });

  it("点击复制完整值并给统一成功 toast", async () => {
    render(<CopyButton value="hive_secret_value" />);
    fireEvent.click(screen.getByRole("button", { name: "复制" }));
    expect(writeText).toHaveBeenCalledWith("hive_secret_value");
    await act(async () => {
      await Promise.resolve();
    });
    expect(successToast).toHaveBeenCalledWith(COPY_SUCCESS_MESSAGE);
  });

  it("成功后有勾选状态反馈（data-copied + Check 图标），2 秒后回到复制态", async () => {
    vi.useFakeTimers();
    render(<CopyButton value="abc" />);
    const button = screen.getByRole("button", { name: "复制" });

    fireEvent.click(button);
    await act(async () => {
      await Promise.resolve();
    });
    expect(button).toHaveAttribute("data-copied", "true");
    expect(button.querySelector("svg")).not.toBeNull();

    act(() => {
      vi.advanceTimersByTime(2000);
    });
    expect(button).not.toHaveAttribute("data-copied");
    expect(button.querySelector("svg")).not.toBeNull();
  });

  it("label 作为读屏名/悬停提示；showLabel 渲染文字态", async () => {
    render(<CopyButton value="hive_token" label="复制令牌" showLabel />);
    const button = screen.getByRole("button", { name: "复制令牌" });
    expect(button).toHaveAttribute("title", "复制令牌");
    expect(button).toHaveTextContent("复制");

    fireEvent.click(button);
    await act(async () => {
      await Promise.resolve();
    });
    /* 可见文案保持「复制」（与读屏名一致）；状态由图标 + role=status 承担 */
    expect(button).toHaveTextContent("复制");
    expect(button).toHaveAccessibleName("复制令牌");
    expect(button).toHaveAttribute("data-copied", "true");
    expect(screen.getByRole("status")).toHaveTextContent(COPY_SUCCESS_MESSAGE);
  });

  it("剪贴板拒绝 → 统一失败 toast，不进入已复制态", async () => {
    writeText.mockRejectedValueOnce(new Error("denied"));
    render(<CopyButton value="abc" />);
    const button = screen.getByRole("button", { name: "复制" });
    fireEvent.click(button);
    await act(async () => {
      await Promise.resolve();
    });
    expect(errorToast).toHaveBeenCalledWith(COPY_FAILURE_MESSAGE);
    expect(successToast).not.toHaveBeenCalled();
    expect(button).not.toHaveAttribute("data-copied");
  });

  it("剪贴板不可用（非安全上下文）→ 失败兜底而不是未处理异常", async () => {
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
    render(<CopyButton value="abc" />);
    fireEvent.click(screen.getByRole("button", { name: "复制" }));
    await act(async () => {
      await Promise.resolve();
    });
    expect(errorToast).toHaveBeenCalledWith(COPY_FAILURE_MESSAGE);
  });

  it("键盘可达：可聚焦的原生按钮", () => {
    render(<CopyButton value="abc" />);
    const button = screen.getByRole("button", { name: "复制" });
    button.focus();
    expect(button).toHaveFocus();
  });
});

describe("maskId（长标识前 4 后 4；短标识原样）", () => {
  it("长标识保留前 4 后 4", () => {
    expect(maskId("abcd-1234-wxyz")).toBe("abcd…wxyz");
  });

  it("≤8 位原样显示（打码无遮蔽意义）", () => {
    expect(maskId("ABC123")).toBe("ABC123");
    expect(maskId("12345678")).toBe("12345678");
  });

  it("9 位起开始打码", () => {
    expect(maskId("123456789")).toBe("1234…6789");
  });
});

describe("CopyableId", () => {
  const id = "ch_9f8e7d6c5b4a3210";

  it("默认打码：正文只有前后 4 位，title 给全文，读屏名不含完整值", () => {
    render(<CopyableId value={id} />);
    const button = screen.getByRole("button", { name: "复制标识" });
    expect(button).toHaveTextContent("ch_9…3210");
    expect(button).toHaveAttribute("title", id);
    expect(button.getAttribute("aria-label")).not.toContain(id);
    expect(button).not.toHaveAccessibleName(new RegExp(id));
  });

  it("点击复制全文（不是打码文本）", async () => {
    render(<CopyableId value={id} />);
    fireEvent.click(screen.getByRole("button", { name: "复制标识" }));
    expect(writeText).toHaveBeenCalledWith(id);
    await act(async () => {
      await Promise.resolve();
    });
    expect(successToast).toHaveBeenCalledWith(COPY_SUCCESS_MESSAGE);
  });

  it("masked=false 显示全文", () => {
    render(<CopyableId value={id} masked={false} />);
    expect(screen.getByRole("button", { name: "复制标识" })).toHaveTextContent(id);
  });

  it("自定义读屏名（如「复制域名」）", () => {
    render(<CopyableId value="local-host.fde2e.com" label="复制域名" />);
    expect(screen.getByRole("button", { name: "复制域名" })).toBeInTheDocument();
  });
});
