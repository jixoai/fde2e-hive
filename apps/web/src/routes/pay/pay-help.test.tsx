// FDE2E Hive web —— PAY 帮助 Modal 单测（feat-pay-help-dialog）
//
// 覆盖：PayNav「使用帮助」入口、帮助 Modal 两个页签（绑定渠道 / 创建应用后如何使用）、
// 提示词优先（可复制整段提示词）与文档其次展示、关闭交互。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router";

import { PayApp } from "@/routes/pay/pay-app";
import { BIND_CHANNEL_PROMPT, INTEGRATE_APP_PROMPT } from "@/routes/pay/pay-help-dialog";
import { renderPage } from "@/test/list-harness";
import { mountPayApi } from "@/routes/pay/pay-test-fixtures";
import { splitDialogSummary } from "@/test/dialog-layout";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

function renderPay(route: string) {
  return renderPage(
    <Routes>
      <Route path="/pay/*" element={<PayApp />} />
    </Routes>,
    { route },
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("PAY 帮助 Modal", () => {
  it("子导航显示「使用帮助」入口，点击打开帮助 Modal 并默认展示绑定渠道提示词", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay");
    const openButton = await screen.findByTestId("pay-help-open");
    fireEvent.click(openButton);
    const dialog = await screen.findByTestId("pay-help-dialog");
    expect(within(dialog).getByRole("heading", { name: "PAY 使用帮助" })).toBeInTheDocument();
    const prompt = within(dialog).getByTestId("pay-help-channel-prompt");
    expect(prompt.textContent).toBe(BIND_CHANNEL_PROMPT);
    expect(within(dialog).getByTestId("pay-help-tab-channel")).toHaveAttribute("data-active");
    // 人工步骤置于提示词之后（文档其次）
    expect(within(dialog).getByText("人工步骤（也能照着做）")).toBeInTheDocument();
    const copyButtons = within(dialog).getAllByRole("button", { name: /^复制/ });
    expect(copyButtons.length).toBe(1);
    expect(copyButtons[0]).toHaveAttribute("aria-label", "复制绑定渠道提示词（AI 浏览器助手）");
  });

  it("切换到「创建应用后如何使用」页签：展示对接提示词与对接文档", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay");
    fireEvent.click(await screen.findByTestId("pay-help-open"));
    const dialog = await screen.findByTestId("pay-help-dialog");
    fireEvent.click(within(dialog).getByTestId("pay-help-tab-app"));
    expect(await within(dialog).findByTestId("pay-help-app-prompt")).toHaveProperty("textContent", INTEGRATE_APP_PROMPT);
    expect(within(dialog).getByText("对接文档")).toBeInTheDocument();
    expect(within(dialog).getByText("1. 拿凭据（应用详情页）")).toBeInTheDocument();
    expect(within(dialog).getByText("4. 支付回调与 ACK")).toBeInTheDocument();
  });

  it("幸运红包口径与含义图标：不出现旧尾数口径、0.01..0.99 与 Sparkles 图标", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay");
    fireEvent.click(await screen.findByTestId("pay-help-open"));
    const dialog = await screen.findByTestId("pay-help-dialog");
    expect(within(dialog).queryByText(/Sparkles/i)).toBeNull();
    expect(BIND_CHANNEL_PROMPT).toContain("幸运红包");
    expect(BIND_CHANNEL_PROMPT).toContain("手续费");
    expect(BIND_CHANNEL_PROMPT).not.toContain("0.01..0.99");
    expect(INTEGRATE_APP_PROMPT).toContain("幸运红包");
    expect(INTEGRATE_APP_PROMPT).not.toContain("0.01–0.99");
    fireEvent.click(within(dialog).getByTestId("pay-help-tab-app"));
    expect(within(dialog).getByText("5. 备选：易支付 V1 / V2")).toBeInTheDocument();
  });

  it("提示词覆盖关键信息：绑定渠道页含新建渠道/渠道绑定，应用对接页含签名头与 ACK 契约", () => {
    for (const keyword of ["新建渠道", "按金额收款码", "渠道绑定", "保存绑定", "测试连通性"]) {
      expect(BIND_CHANNEL_PROMPT).toContain(keyword);
    }
    for (const keyword of [
      "PERPAY-HMAC-SHA256",
      "X-PerPay-Signature",
      "/api/v1/orders",
      "perpay:webhook:v1",
      "perpay:webhook-ack:v1",
      "PAYMENT_CONFIRMED",
      "pp_api_",
      "pp_wh_",
    ]) {
      expect(INTEGRATE_APP_PROMPT).toContain(keyword);
    }
  });

describe("PAY 帮助 Modal · 三段标准布局", () => {
  it("帮助对话框为 split 三段：header 固定、DialogBody 唯一滚动、footer 固定", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay");
    fireEvent.click(await screen.findByTestId("pay-help-open"));
    const dialog = await screen.findByTestId("pay-help-dialog");
    const info = splitDialogSummary(dialog);
    expect(info.isSplit).toBe(true);
    expect(info.headerHasPadding).toBe(true);
    expect(info.bodyIsScrollContainer).toBe(true);
    expect(info.footerFixed).toBe(true);
    expect(info.footerNoNegativeMargin).toBe(true);
    expect(within(info.footer as HTMLElement).getByRole("button", { name: "关闭" })).toBeInTheDocument();
  });
});

});
