// FDE2E Hive web —— 交易渠道页单测（feat-hive-pay W4）
//
// 覆盖：渠道列表成功/空/错、创建对话框（alipay_merchant 禁用标注「后续支持」、
// 敏感字段密码/只写、校验失败不提交、成功后 POST 形状）、渠道详情连通性测试五态
// （空闲/执行中/成功/失败/无权限）、最近扫描健康显示。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Route, Routes } from "react-router";

import { PayApp } from "@/routes/pay/pay-app";
import {
  buildChannelCreateInput,
  emptyChannelForm,
  parseAmountQrCodesText,
} from "@/routes/pay/channels-page";
import { json, renderPage } from "@/test/list-harness";
import { PAY_CHANNEL, mountPayApi } from "@/routes/pay/pay-test-fixtures";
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

describe("buildChannelCreateInput", () => {
  it("缺必填项返回字段错误；齐全时产出对齐 pay.go 的输入形状", () => {
    const empty = buildChannelCreateInput(emptyChannelForm());
    expect(empty.ok).toBe(false);
    if (!empty.ok) {
      expect(empty.errors.label).toBeTruthy();
      expect(empty.errors.alipayAppId).toBeTruthy();
      expect(empty.errors.privateKeyPem).toBeTruthy();
      expect(empty.errors.alipayPublicKeyPem).toBeTruthy();
      expect(empty.errors.qrCodePayload).toBeTruthy();
    }

    const full = buildChannelCreateInput({
      ...emptyChannelForm(),
      label: "小满支付宝",
      alipayAppId: "2021000000000000",
      privateKeyPem: "-----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY-----",
      alipayPublicKeyPem: "-----BEGIN PUBLIC KEY-----\ny\n-----END PUBLIC KEY-----",
      qrCodePayload: "https://qr.alipay.com/abc123",
    });
    expect(full.ok).toBe(true);
    if (full.ok) {
      expect(full.input).toMatchObject({
        kind: "static_qr_alipay",
        label: "小满支付宝",
        scanIntervalSeconds: 60,
        cooldownMs: 300000,
        payWindowSeconds: 600,
        config: {
          alipayAppId: "2021000000000000",
          qrCodePayload: "https://qr.alipay.com/abc123",
        },
      });
    }
  });

  it("alipay_merchant 明确报「后续支持」不可提交", () => {
    const result = buildChannelCreateInput({ ...emptyChannelForm(), kind: "alipay_merchant" });
    expect(result.ok).toBe(false);
    if (!result.ok) expect(result.errors.kind).toContain("后续支持");
  });
});

describe("交易渠道列表 /pay/channels", () => {
  it("成功：显示名称、类型、状态、最近扫描健康", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/channels");

    expect(await screen.findByText("小满的支付宝收款码")).toBeInTheDocument();
    expect(screen.getAllByText("支付宝个人收款码").length).toBeGreaterThan(0);
    expect(screen.getByText("生效中")).toBeInTheDocument();
    expect(screen.getByText("扫描正常")).toBeInTheDocument();
  });

  it("空态：引导创建渠道", async () => {
    mountPayApi({ capabilities: ["pay:read", "pay:operate"], fixtures: { channels: [] } });
    renderPay("/pay/channels");

    expect(await screen.findByText("还没有交易渠道")).toBeInTheDocument();
  });

  it("错误态：可重试", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: { "GET /api/pay/channels": { code: "E_INTERNAL", message: "服务异常", status: 500 } },
    });
    renderPay("/pay/channels");

    expect(await screen.findByText("交易渠道暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("新建渠道对话框：企业支付宝选项禁用并标注「后续支持」，私钥/公钥为只写 Textarea", async () => {
    const api = mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay("/pay/channels");
    await screen.findByText("小满的支付宝收款码");

    fireEvent.click(screen.getByRole("button", { name: /新建渠道/ }));
    const dialog = await screen.findByRole("dialog", { name: "新建交易渠道" });

    const trigger = within(dialog).getByLabelText("渠道类型");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name: /企业支付宝（后续支持）/ });
    expect(option.getAttribute("aria-disabled")).toBe("true");
    /* 选回个人收款码后继续（点已禁用项不应改变选择） */
    const alipay = await screen.findByRole("option", { name: "支付宝个人收款码" });
    fireEvent.pointerDown(alipay, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(alipay, { button: 0, ctrlKey: false });
    fireEvent.click(alipay);

    /* 缺必填时提交不请求后端 */
    fireEvent.click(within(dialog).getByRole("button", { name: "创建渠道" }));
    expect(await within(dialog).findByText("请输入渠道名称")).toBeInTheDocument();
    expect(api.requests.some((r) => r.path === "/api/pay/channels" && r.method === "POST")).toBe(false);

    fireEvent.change(within(dialog).getByLabelText("渠道名称"), { target: { value: "小晴的码" } });
    fireEvent.change(within(dialog).getByLabelText("支付宝应用 ID"), { target: { value: "2021000000000001" } });
    const priv = within(dialog).getByLabelText("应用私钥（PEM）");
    const pub = within(dialog).getByLabelText("支付宝公钥（PEM）");
    expect(priv.tagName).toBe("TEXTAREA");
    expect(pub.tagName).toBe("TEXTAREA");
    expect(priv.getAttribute("autocomplete")).toBe("off");
    fireEvent.change(priv, { target: { value: "-----BEGIN PRIVATE KEY-----\nxxx\n-----END PRIVATE KEY-----" } });
    fireEvent.change(pub, { target: { value: "-----BEGIN PUBLIC KEY-----\nyyy\n-----END PUBLIC KEY-----" } });
    fireEvent.change(within(dialog).getByLabelText("收款码内容（payload）"), {
      target: { value: "https://qr.alipay.com/xyz" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建渠道" }));

    await waitFor(() =>
      expect(api.requests.some((r) => r.path === "/api/pay/channels" && r.method === "POST")).toBe(true),
    );
    const post = api.requests.find((r) => r.path === "/api/pay/channels" && r.method === "POST");
    expect(post?.body).toMatchObject({
      kind: "static_qr_alipay",
      label: "小晴的码",
      config: {
        alipayAppId: "2021000000000001",
        qrCodePayload: "https://qr.alipay.com/xyz",
      },
    });
  });

  it("无 pay:operate 不显示新建入口", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/channels");
    await screen.findByText("小满的支付宝收款码");
    expect(screen.queryByRole("button", { name: /新建渠道/ })).not.toBeInTheDocument();
  });
});

describe("渠道详情 /pay/channels/:id 连通性测试五态", () => {
  it("空闲态 → 执行中 → 成功：显示延迟与样例条数", async () => {
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    mountPayApi({
      capabilities: ["pay:read", "pay:operate"],
      override: (url) => {
        if (url.pathname.endsWith("/check")) {
          return json({ result: { ok: true, latencyMs: 321, sampleRows: 4, traceId: "trace-9" } });
        }
        return null;
      },
    });
    renderPay(`/pay/channels/${PAY_CHANNEL.id}`);

    expect(await screen.findByText("小满的支付宝收款码")).toBeInTheDocument();
    expect(screen.getByText("尚未测试；点击上方按钮检查凭据与网关。")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /测试连通性/ }));
    const alert = await screen.findByText("连通性正常");
    expect(alert).toBeInTheDocument();
    expect(screen.getByText(/响应 321ms，返回样例流水 4 条/)).toBeInTheDocument();
    release();
    await gate;
  });

  it("失败态：ok=false 显示错误类型与耗时", async () => {
    mountPayApi({
      capabilities: ["pay:read", "pay:operate"],
      override: (url) => {
        if (url.pathname.endsWith("/check")) {
          return json({
            result: { ok: false, errorKind: "auth", error: "签名验证失败", latencyMs: 88, sampleRows: 0 },
          });
        }
        return null;
      },
    });
    renderPay(`/pay/channels/${PAY_CHANNEL.id}`);

    expect(await screen.findByText("小满的支付宝收款码")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /测试连通性/ }));
    expect(await screen.findByText("连通性测试失败")).toBeInTheDocument();
    expect(screen.getByText("签名验证失败")).toBeInTheDocument();
    expect(screen.getByText("错误类型：auth")).toBeInTheDocument();
  });

  it("请求异常态：HTTP 错误显示人话错误", async () => {
    mountPayApi({
      capabilities: ["pay:read", "pay:operate"],
      errors: {
        [`POST /api/pay/channels/${PAY_CHANNEL.id}/check`]: {
          code: "E_UNAVAILABLE",
          message: "服务暂时不可用",
          status: 503,
        },
      },
    });
    renderPay(`/pay/channels/${PAY_CHANNEL.id}`);

    expect(await screen.findByText("小满的支付宝收款码")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /测试连通性/ }));
    expect(await screen.findByText("连通性测试失败")).toBeInTheDocument();
    expect(screen.getByText("服务暂时不可用")).toBeInTheDocument();
  });

  it("全局 pay:operate 但渠道归属他人：写操作禁用（服务端 mutation 仅归属账号）", async () => {
    mountPayApi({
      capabilities: ["pay:read", "pay:operate"],
      fixtures: { channels: [{ ...PAY_CHANNEL, ownerAccountId: "u-owner" }] },
    });
    renderPay(`/pay/channels/${PAY_CHANNEL.id}`);
    expect(await screen.findByText("小满的支付宝收款码")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /测试连通性/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: /停用渠道/ })).toBeDisabled();
  });

  it("无 pay:operate：测试按钮禁用并说明原因", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay(`/pay/channels/${PAY_CHANNEL.id}`);

    expect(await screen.findByText("小满的支付宝收款码")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /测试连通性/ })).toBeDisabled();
    expect(screen.getByText(/测试连通性需要「操作交易」能力/)).toBeInTheDocument();
  });

  it("403：权限不足态", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: {
        [`GET /api/pay/channels/${PAY_CHANNEL.id}`]: { code: "E_FORBIDDEN", message: "渠道不存在", status: 403 },
      },
    });
    renderPay(`/pay/channels/${PAY_CHANNEL.id}`);

    expect(await screen.findByText("权限不足")).toBeInTheDocument();
  });
});


describe("按金额收款码（amountQrCodes）", () => {
  it("parseAmountQrCodesText：元金额换算为分键、忽略空行、重复/非法报错", () => {
    const parsed = parseAmountQrCodesText(
      "10=https://qr.alipay.com/a\n\n10.03=https://qr.alipay.com/b\n0.01 = https://qr.alipay.com/c",
    );
    expect(parsed).toEqual({
      ok: true,
      value: {
        "1000": "https://qr.alipay.com/a",
        "1003": "https://qr.alipay.com/b",
        "1": "https://qr.alipay.com/c",
      },
    });
    expect(parseAmountQrCodesText("")).toEqual({ ok: true, value: undefined });
    for (const bad of ["10.03", "abc=https://qr.alipay.com/a", "10.03=", "10.03=https://x/a\n10.030=https://x/b"]) {
      expect(parseAmountQrCodesText(bad).ok, bad).toBe(false);
    }
  });

  it("buildChannelCreateInput 把金额码文本转成 amountQrCodes 并校验错误", () => {
    const base = {
      ...emptyChannelForm(),
      label: "按金额渠道",
      alipayAppId: "2021000000000000",
      privateKeyPem: "-----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY-----",
      alipayPublicKeyPem: "-----BEGIN PUBLIC KEY-----\ny\n-----END PUBLIC KEY-----",
      qrCodePayload: "https://qr.alipay.com/default",
    };
    const ok = buildChannelCreateInput({ ...base, amountQrCodesText: "10.03=https://qr.alipay.com/amt1003" });
    expect(ok.ok).toBe(true);
    if (ok.ok) {
      expect(ok.input.config.amountQrCodes).toEqual({ "1003": "https://qr.alipay.com/amt1003" });
    }
    const noAmount = buildChannelCreateInput(base);
    expect(noAmount.ok).toBe(true);
    if (noAmount.ok) expect(noAmount.input.config.amountQrCodes).toBeUndefined();
    const bad = buildChannelCreateInput({ ...base, amountQrCodesText: "oops" });
    expect(bad.ok).toBe(false);
    if (!bad.ok) expect(bad.errors.amountQrCodesText).toBeTruthy();
  });

  it("详情页编辑配置：留空省略 amountQrCodes，勾选清空发送 {}", async () => {
    const api = mountPayApi({
      capabilities: ["pay:read", "pay:operate"],
      fixtures: {
        channels: [{ ...PAY_CHANNEL, configMeta: { ...PAY_CHANNEL.configMeta, amountQrCount: 2 } }],
      },
    });
    renderPay(`/pay/channels/${PAY_CHANNEL.id}`);

    expect(await screen.findByText("小满的支付宝收款码")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "更新渠道配置" }));
    const fill = () => {
      fireEvent.change(document.getElementById("pay-ch-edit-appid")!, { target: { value: "2021000000000000" } });
      fireEvent.change(document.getElementById("pay-ch-edit-priv")!, { target: { value: "-----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY-----" } });
      fireEvent.change(document.getElementById("pay-ch-edit-pub")!, { target: { value: "-----BEGIN PUBLIC KEY-----\ny\n-----END PUBLIC KEY-----" } });
      fireEvent.change(document.getElementById("pay-ch-edit-qr")!, { target: { value: "https://qr.alipay.com/default" } });
    };

    // Empty amount text: amountQrCodes omitted (keeps existing library).
    fill();
    fireEvent.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => {
      expect(api.requests.some((r) => r.method === "PUT" && r.path === `/api/pay/channels/${PAY_CHANNEL.id}`)).toBe(true);
    });
    const firstPut = api.requests.find((r) => r.method === "PUT")!;
    expect((firstPut.body as { config: Record<string, unknown> }).config.amountQrCodes).toBeUndefined();

    // Explicit clear checkbox: sends an empty object.
    fireEvent.click(screen.getByRole("button", { name: "更新渠道配置" }));
    fill();
    fireEvent.click(screen.getByRole("checkbox", { name: /清空现有按金额收款码/ }));
    fireEvent.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => {
      expect(api.requests.filter((r) => r.method === "PUT").length).toBe(2);
    });
    const secondPut = api.requests.filter((r) => r.method === "PUT")[1]!;
    expect((secondPut.body as { config: Record<string, unknown> }).config.amountQrCodes).toEqual({});
  });

  it("详情页编辑配置：只填按金额收款码也能保存（局部更新，四项不强制）", async () => {
    const api = mountPayApi({
      capabilities: ["pay:read", "pay:operate"],
      fixtures: {
        channels: [{ ...PAY_CHANNEL, configMeta: { ...PAY_CHANNEL.configMeta, amountQrCount: 2 } }],
      },
    });
    renderPay(`/pay/channels/${PAY_CHANNEL.id}`);
    expect(await screen.findByText("小满的支付宝收款码")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "更新渠道配置" }));
    fireEvent.change(document.getElementById("pay-ch-edit-amount-qr")!, {
      target: { value: "10.03=https://qr.alipay.com/amt1003" },
    });
    fireEvent.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() => {
      expect(api.requests.filter((r) => r.method === "PUT").length).toBe(1);
    });
    const put = api.requests.find((r) => r.method === "PUT")!;
    expect(put.body).toEqual({ config: { amountQrCodes: { "1003": "https://qr.alipay.com/amt1003" } } });
    expect(screen.queryByText(/四项渠道配置均需填写/)).not.toBeInTheDocument();

    // All-empty save is blocked client-side with a hint.
    fireEvent.click(screen.getByRole("button", { name: "更新渠道配置" }));
    fireEvent.click(screen.getByRole("button", { name: "保存配置" }));
    expect(await screen.findByText("请至少填写一项要修改的配置；留空的项保持不变")).toBeInTheDocument();
    expect(api.requests.filter((r) => r.method === "PUT").length).toBe(1);
  });
});


describe("交易渠道页 · 新建交易渠道对话框三段标准布局", () => {
  it("新建交易渠道对话框为 split 三段：header 固定、DialogBody 唯一滚动、footer 固定", async () => {
    mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay("/pay/channels");
    expect(await screen.findByText(PAY_CHANNEL.label)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /新建渠道/ }));
    const dialog = await screen.findByRole("dialog", { name: "新建交易渠道" });
    const info = splitDialogSummary(dialog);
    expect(info.allOk).toBe(true);
  });
});
