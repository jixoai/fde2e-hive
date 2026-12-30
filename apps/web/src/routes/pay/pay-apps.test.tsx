// FDE2E Hive web —— 交易应用与密钥区单测（feat-hive-pay W4）
//
// 覆盖：应用列表空/错/成功三态、创建应用密钥展示对话框、密钥按需查看 + 60 秒/标签页
// 隐藏/关闭即清除、无 pay:secrets 时不能查看或轮换。
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Route, Routes } from "react-router";

import { PayApp } from "@/routes/pay/pay-app";
import { formatDateTime } from "@/lib/format";
import { json, renderPage } from "@/test/list-harness";
import { PAY_APP, PAY_CHANNEL, mountPayApi } from "@/routes/pay/pay-test-fixtures";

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
  vi.useRealTimers();
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("交易应用列表 /pay/apps", () => {
  it("成功：显示名称、appid、归属、角色、状态、创建时间", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/apps");

    expect(await screen.findByText("小满的空间")).toBeInTheDocument();
    expect(screen.getAllByText("app_AbCdEfGhIjKlMnOpQrStUv").length).toBeGreaterThan(0);
    expect(screen.getAllByText("管理").length).toBeGreaterThan(0);
    expect(screen.getByText("生效中")).toBeInTheDocument();
    expect(screen.getByText(formatDateTime(PAY_APP.createdAt))).toBeInTheDocument();
  });

  it("空态：引导创建应用，给出主操作", async () => {
    mountPayApi({ capabilities: ["pay:read", "pay:operate"], fixtures: { apps: [] } });
    renderPay("/pay/apps");

    expect(await screen.findByText("还没有交易应用")).toBeInTheDocument();
    const buttons = screen.getAllByRole("button", { name: /新建应用/ });
    expect(buttons.length).toBeGreaterThan(0);
  });

  it("无 pay:operate 时不给新建入口", async () => {
    mountPayApi({ capabilities: ["pay:read"], fixtures: { apps: [] } });
    renderPay("/pay/apps");

    expect(await screen.findByText("还没有交易应用")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /新建应用/ })).not.toBeInTheDocument();
  });

  it("错误态：显示可重试错误块", async () => {
    let failed = false;
    mountPayApi({
      capabilities: ["pay:read"],
      override: (url) => {
        if (url.pathname === "/api/pay/apps" && !failed) {
          failed = true;
          return json({ code: "E_INTERNAL", message: "服务异常" }, 500);
        }
        return null;
      },
    });
    renderPay("/pay/apps");

    expect(await screen.findByText("交易应用暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("403：显示权限不足态", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: { "GET /api/pay/apps": { code: "E_FORBIDDEN", message: "没有交易服务的访问权限", status: 403 } },
    });
    renderPay("/pay/apps");

    expect(await screen.findByText("权限不足")).toBeInTheDocument();
  });

  it("创建应用：提交后展示 appid 与密钥（api/webhook），文案说明可稍后按需查看", async () => {
    const api = mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay("/pay/apps");
    await screen.findByText("小满的空间");

    fireEvent.click(screen.getByRole("button", { name: /新建应用/ }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("应用名称"), { target: { value: "新空间" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建应用" }));

    const secrets = await screen.findByRole("dialog", { name: "交易应用已创建" });
    expect(within(secrets).getByDisplayValue("app_AbCdEfGhIjKlMnOpQrStUv")).toBeInTheDocument();
    expect(within(secrets).getByDisplayValue("pp_api_new_secret_value")).toBeInTheDocument();
    expect(within(secrets).getByDisplayValue("pp_wh_new_secret_value")).toBeInTheDocument();
    expect(within(secrets).getByText("请妥善保存")).toBeInTheDocument();
    expect(within(secrets).getByText(/应用详情页「密钥」区按需查看/)).toBeInTheDocument();
    expect(within(secrets).queryByText("仅显示一次")).not.toBeInTheDocument();

    const post = api.requests.find((r) => r.path === "/api/pay/apps" && r.method === "POST");
    expect(post?.body).toEqual({ name: "新空间" });

    fireEvent.click(within(secrets).getByRole("button", { name: "完成" }));
    await waitFor(() => {
      expect(screen.queryByText("pp_api_new_secret_value")).not.toBeInTheDocument();
    });
  });
});

describe("应用详情密钥区 /pay/apps/:id", () => {
  it("查看 API 密钥：POST view，明文显示，60 秒后自动清除", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const api = mountPayApi({ capabilities: ["pay:read", "pay:operate", "pay:secrets"] });
    renderPay(`/pay/apps/${PAY_APP.id}`);

    expect(await screen.findByText("小满的空间")).toBeInTheDocument();
    const viewButtons = screen.getAllByRole("button", { name: /^查看/ });
    fireEvent.click(viewButtons[0]);

    const dialog = await screen.findByRole("dialog", { name: "API 密钥 明文" });
    expect(within(dialog).getByDisplayValue("pp_api_secret_view_value")).toBeInTheDocument();
    expect(
      api.requests.some(
        (r) => r.path === `/api/pay/apps/${PAY_APP.id}/secrets/api/view` && r.method === "POST",
      ),
    ).toBe(true);
    expect(within(dialog).getByText(/60 秒后自动隐藏/)).toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(61_000);
    });
    await waitFor(() => {
      expect(screen.queryByText("pp_api_secret_view_value")).not.toBeInTheDocument();
    });
  });

  it("标签页隐藏：明文立即清除", async () => {
    mountPayApi({ capabilities: ["pay:read", "pay:operate", "pay:secrets"] });
    renderPay(`/pay/apps/${PAY_APP.id}`);

    expect(await screen.findByText("小满的空间")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /^查看/ })[0]);
    expect(await screen.findByDisplayValue("pp_api_secret_view_value")).toBeInTheDocument();

    await act(async () => {
      Object.defineProperty(document, "visibilityState", { configurable: true, value: "hidden" });
      document.dispatchEvent(new Event("visibilitychange"));
    });
    await waitFor(() => {
      expect(screen.queryByText("pp_api_secret_view_value")).not.toBeInTheDocument();
    });
    Object.defineProperty(document, "visibilityState", { configurable: true, value: "visible" });
  });

  it("无 pay:secrets：查看按钮禁用 + 提示，不发 view 请求", async () => {
    const api = mountPayApi({ capabilities: ["pay:read"] });
    renderPay(`/pay/apps/${PAY_APP.id}`);

    expect(await screen.findByText("小满的空间")).toBeInTheDocument();
    expect(screen.getByText(/当前账号只能查看掩码与指纹/)).toBeInTheDocument();
    for (const button of screen.getAllByRole("button", { name: /^查看/ })) {
      expect(button).toBeDisabled();
    }
    expect(api.requests.some((r) => r.path.includes("/secrets/"))).toBe(false);
  });

  it("轮换密钥：确认对话框后 POST rotate，并展示新明文", async () => {
    const api = mountPayApi({ capabilities: ["pay:read", "pay:operate", "pay:secrets"] });
    renderPay(`/pay/apps/${PAY_APP.id}`);

    expect(await screen.findByText("小满的空间")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /^轮换/ })[0]);
    const confirm = await screen.findByRole("alertdialog");
    expect(within(confirm).getByText("轮换 API 密钥？")).toBeInTheDocument();
    fireEvent.click(within(confirm).getByRole("button", { name: "轮换 API 密钥" }));

    expect(
      await screen.findByRole("dialog", { name: "密钥已轮换" }),
    ).toBeInTheDocument();
    expect(
      api.requests.some(
        (r) => r.path === `/api/pay/apps/${PAY_APP.id}/secrets/api/rotate` && r.method === "POST",
      ),
    ).toBe(true);
  });
});

describe("应用分配角色门（P0 回归）", () => {
  it("被分配 manage 角色且无全局 pay:operate：可编辑配置、绑定渠道、管理分配", async () => {
    const api = mountPayApi({ capabilities: ["pay.app:app_AbCdEfGhIjKlMnOpQrStUv:manage"] });
    renderPay(`/pay/apps/${PAY_APP.id}`);

    expect(await screen.findByText("小满的空间")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /编辑配置/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /添加渠道/ })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: /保存分配/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /停用应用/ })).toBeEnabled();
    expect(api.requests.some((r) => r.path === `/api/pay/apps/${PAY_APP.id}` && r.method === "GET")).toBe(true);
  });

  it("被分配 manage 角色且无全局 pay:operate：保存配置发 PUT", async () => {
    const api = mountPayApi({ capabilities: ["pay.app:app_AbCdEfGhIjKlMnOpQrStUv:manage"] });
    renderPay(`/pay/apps/${PAY_APP.id}`);
    expect(await screen.findByText("小满的空间")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /编辑配置/ }));
    const nameInput = await screen.findByLabelText("应用名称");
    fireEvent.change(nameInput, { target: { value: "小满的空间 2" } });
    fireEvent.click(screen.getByRole("button", { name: "保存配置" }));
    await waitFor(() =>
      expect(api.requests.some((r) => r.path === `/api/pay/apps/${PAY_APP.id}` && r.method === "PUT")).toBe(true),
    );
  });

  it("绑定渠道下拉只列应用归属账号名下渠道（他人渠道后端会 422）", async () => {
    mountPayApi({
      capabilities: ["pay.app:app_AbCdEfGhIjKlMnOpQrStUv:manage"],
      fixtures: {
        apps: [{ ...PAY_APP, myRole: "manage", ownerAccountId: "u-owner" }],
        channels: [
          { ...PAY_CHANNEL, id: "99999999-9999-9999-9999-999999999999", ownerAccountId: "u-self", label: "自己的收款码" },
          { ...PAY_CHANNEL, id: PAY_CHANNEL.id, ownerAccountId: "u-owner", label: "归属者收款码" },
        ],
        bindings: [{ appId: PAY_APP.id, channelId: PAY_CHANNEL.id, mode: "fixed", weight: 1, enabled: true, createdAt: "2026-12-21T10:00:00.000Z" }],
      },
    });
    renderPay(`/pay/apps/${PAY_APP.id}`);
    expect(await screen.findByText("小满的空间")).toBeInTheDocument();
    const picker = await screen.findByLabelText("绑定渠道");
    fireEvent.pointerDown(picker, { button: 0, ctrlKey: false });
    fireEvent.click(picker);
    expect(await screen.findByRole("option", { name: "归属者收款码" })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "自己的收款码" })).not.toBeInTheDocument();
  });

  it("被分配 read 角色：不显示编辑与分配管理入口", async () => {
    mountPayApi({
      capabilities: ["pay.app:app_AbCdEfGhIjKlMnOpQrStUv:read"],
      fixtures: { apps: [{ ...PAY_APP, myRole: "read" }] },
    });
    renderPay(`/pay/apps/${PAY_APP.id}`);
    expect(await screen.findByText("小满的空间")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /编辑配置/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /保存分配/ })).not.toBeInTheDocument();
  });
});
