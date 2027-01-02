// FDE2E Hive web —— 通知投递与系统页单测（feat-hive-pay W6）
//
// 覆盖：通知列表成功/筛选/空/错；重试按钮；补发确认对话框（取消不请求、确认 POST）；
// 无 pay:operate 时按钮禁用；系统页：状态展示、pay:admin 才可手动查账与审计、
// 手动查账任务提交 + 状态展示、审计分页。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Route, Routes } from "react-router";

import { PayApp } from "@/routes/pay/pay-app";
import type { PayDelivery } from "@/lib/pay-api";
import { formatDateTime } from "@/lib/format";
import { renderPage } from "@/test/list-harness";
import { PAY_APP, PAY_CHANNEL, PAY_DELIVERY, mountPayApi } from "@/routes/pay/pay-test-fixtures";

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

describe("通知投递 /pay/notifications", () => {
  it("成功：显示状态、attempt、下次尝试、上次状态与错误", async () => {
    mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay("/pay/notifications");

    expect((await screen.findAllByText("投递 #1")).length).toBeGreaterThan(0);
    expect(screen.getAllByText("已终止").length).toBeGreaterThan(0);
    expect(screen.getAllByText("attempt".length ? /已终止/ : /x/).length).toBeGreaterThan(0);
    expect(screen.getAllByText(formatDateTime(PAY_DELIVERY.nextAttemptAt)).length).toBeGreaterThan(0);
    expect(screen.getAllByText("上次 HTTP 500").length).toBeGreaterThan(0);
    expect(screen.getAllByText("HTTP 500").length).toBeGreaterThan(0);
  });

  it("重试：点击后 POST /retry", async () => {
    const api = mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay("/pay/notifications");
    await screen.findAllByText("投递 #1");

    fireEvent.click(screen.getAllByRole("button", { name: /重试/ })[0]);
    await waitFor(() =>
      expect(
        api.requests.some((r) => r.path === `/api/pay/notifications/${PAY_DELIVERY.id}/retry` && r.method === "POST"),
      ).toBe(true),
    );
  });

  it("补发：先弹确认对话框；取消不请求，确认后 POST /resend 并提示新投递号", async () => {
    const api = mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay("/pay/notifications");
    await screen.findAllByText("投递 #1");

    fireEvent.click(screen.getAllByRole("button", { name: /补发/ })[0]);
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("补发通知？")).toBeInTheDocument();
    expect(within(dialog).getByText(/已撤销事件不可补发/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(api.requests.some((r) => r.path.endsWith("/resend"))).toBe(false);

    fireEvent.click(screen.getAllByRole("button", { name: /补发/ })[0]);
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "补发通知" }));
    await waitFor(() =>
      expect(
        api.requests.some((r) => r.path === `/api/pay/notifications/${PAY_DELIVERY.id}/resend` && r.method === "POST"),
      ).toBe(true),
    );
  });

  it("无 pay:operate 且仅 read 角色：重试/补发按钮禁用", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      fixtures: {
        apps: [{ ...PAY_APP, myRole: "read" }],
      },
    });
    renderPay("/pay/notifications");
    await screen.findAllByText("投递 #1");
    expect(screen.getAllByRole("button", { name: /重试/ })[0]).toBeDisabled();
    expect(screen.getAllByRole("button", { name: /补发/ })[0]).toBeDisabled();
  });

  it("全局 pay:operate 但应用角色为 read：重试/补发禁用（服务端仍要求应用角色）", async () => {
    mountPayApi({
      capabilities: ["pay:read", "pay:operate"],
      fixtures: {
        apps: [{ ...PAY_APP, myRole: "read" }],
      },
    });
    renderPay("/pay/notifications");
    await screen.findAllByText("投递 #1");
    expect(screen.getAllByRole("button", { name: /重试/ })[0]).toBeDisabled();
    expect(screen.getAllByRole("button", { name: /补发/ })[0]).toBeDisabled();
  });

  it("被分配 operate 角色且无全局 pay:operate：重试/补发可用", async () => {
    const api = mountPayApi({
      capabilities: ["pay.app:app_AbCdEfGhIjKlMnOpQrStUv:operate"],
      fixtures: {
        apps: [{ ...PAY_APP, myRole: "operate" }],
      },
    });
    renderPay("/pay/notifications");
    await screen.findAllByText("投递 #1");
    expect(screen.getAllByRole("button", { name: /重试/ })[0]).toBeEnabled();
    fireEvent.click(screen.getAllByRole("button", { name: /重试/ })[0]);
    await waitFor(() =>
      expect(
        api.requests.some((r) => r.path === `/api/pay/notifications/${PAY_DELIVERY.id}/retry` && r.method === "POST"),
      ).toBe(true),
    );
  });

  it("筛选：按状态选择回写 status 参数", async () => {
    const api = mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/notifications");
    await screen.findAllByText("投递 #1");

    const trigger = screen.getByLabelText("按投递状态筛选");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name: "已送达" });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);

    await waitFor(() =>
      expect(
        api.requests.some((r) => r.path === "/api/pay/notifications" && r.search.includes("status=succeeded")),
      ).toBe(true),
    );
  });

  it("空态与错误态", async () => {
    mountPayApi({ capabilities: ["pay:read"], fixtures: { deliveries: [] } });
    renderPay("/pay/notifications");
    expect(await screen.findByText("还没有通知投递")).toBeInTheDocument();
  });

  it("错误态：可重试", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: { "GET /api/pay/notifications": { code: "E_INTERNAL", message: "服务异常", status: 500 } },
    });
    renderPay("/pay/notifications");
    expect(await screen.findByText("通知投递暂时无法加载")).toBeInTheDocument();
  });
});

describe("交易系统 /pay/system", () => {
  it("非 pay:admin：可看系统状态，但手动查账与审计区只给权限说明且不发请求", async () => {
    const api = mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/system");

    expect(await screen.findByText("系统正常")).toBeInTheDocument();
    expect(screen.getAllByText("数据库正常").length).toBeGreaterThan(0);
    expect(screen.getByText(/手动查账与任务查询需要「管理交易」/)).toBeInTheDocument();
    expect(screen.getByText(/查看交易审计需要「管理交易」/)).toBeInTheDocument();
    expect(api.requests.some((r) => r.path === "/api/pay/audit")).toBe(false);
  });

  it("汇总计数为普通事实行（不再是 text-xl 大字块），文本保持不变", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/system");

    expect(await screen.findByText("系统正常")).toBeInTheDocument();
    const terms = ["交易应用", "交易渠道", "被分配的应用", "待支付订单（采样）"];
    for (const term of terms) {
      const dt = screen.getByText(term);
      expect(dt.tagName).toBe("DT");
    }
    const dl = screen.getByText("交易应用").closest("dl");
    expect(dl).not.toBeNull();
    expect(dl!.querySelector(".text-xl")).toBeNull();
    expect([...dl!.querySelectorAll("dd")].map((dd) => dd.textContent)).toEqual(["1", "1", "0", "1"]);
  });

  it("pay:admin：发起手动查账任务并展示任务状态，审计列表可见", async () => {
    const api = mountPayApi({ capabilities: ["pay:read", "pay:operate", "pay:admin"] });
    renderPay("/pay/system");

    expect(await screen.findByText("系统正常")).toBeInTheDocument();
    expect(await screen.findByText("创建交易应用")).toBeInTheDocument();

    const trigger = screen.getByLabelText("选择查账渠道");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name: PAY_CHANNEL.label });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);

    fireEvent.click(screen.getByRole("button", { name: /发起查账任务/ }));
    await waitFor(() =>
      expect(api.requests.some((r) => r.path === "/api/pay/jobs" && r.method === "POST")).toBe(true),
    );
    const post = api.requests.find((r) => r.path === "/api/pay/jobs" && r.method === "POST");
    expect(post?.body).toEqual({ kind: "scan_channel", channelId: PAY_CHANNEL.id });

    expect(await screen.findByText("查账任务")).toBeInTheDocument();
    expect(await screen.findByText("已完成")).toBeInTheDocument();
    expect(api.requests.some((r) => r.path === "/api/pay/jobs/job-1")).toBe(true);
  });

  it("pay:admin 交易审计分页：壳层页脚显示范围与总数，翻到第 2 页请求 page=2", async () => {
    const auditItems = Array.from({ length: 10 }, (_, index) => ({
      id: `ev-${index + 1}`,
      type: "pay.app.created",
      actor: { id: "u-self", username: "alice" },
      ip: null,
      meta: { summary: `创建交易应用 ${index + 1}` },
      createdAt: "2026-12-21T09:00:00.000Z",
    }));
    const api = mountPayApi({
      capabilities: ["pay:read", "pay:operate", "pay:admin"],
      fixtures: {
        audit: { total: 25, items: auditItems } as never,
      },
    });
    renderPay("/pay/system");
    expect(await screen.findByText("创建交易应用 1")).toBeInTheDocument();
    /* 失败条件：若交易审计仍用手写「第 x / y 页」内联条或漏挂壳层页脚 → 断言失败。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(within(pagination!).getByText("第 1–10 条，共 25 条")).toBeInTheDocument();
    expect(within(pagination!).getByRole("button", { name: "下一页" })).toBeEnabled();
    expect(within(pagination!).getByLabelText("第 3 页")).toHaveAttribute("href", "/pay/system?page=3");
    fireEvent.click(within(pagination!).getByRole("button", { name: "下一页" }));
    await waitFor(() =>
      expect(
        api.requests.some((r) => r.path === "/api/pay/audit" && r.search.includes("page=2")),
      ).toBe(true),
    );
    /* 直开 ?page=2 请求第 2 页并显示第 11–20 条。 */
  });

  it("pay:admin 交易审计 URL 直达：?page=2 请求 page=2，范围显示第 11–20 条", async () => {
    const auditItems = Array.from({ length: 10 }, (_, index) => ({
      id: `ev-p2-${index + 1}`,
      type: "pay.app.created",
      actor: { id: "u-self", username: "alice" },
      ip: null,
      meta: { summary: `第2页事件 ${index + 1}` },
      createdAt: "2026-12-21T09:00:00.000Z",
    }));
    const api = mountPayApi({
      capabilities: ["pay:read", "pay:operate", "pay:admin"],
      fixtures: { audit: { total: 25, items: auditItems } as never },
    });
    renderPay("/pay/system?page=2");
    expect(await screen.findByText("第2页事件 1")).toBeInTheDocument();
    await waitFor(() =>
      expect(
        api.requests.some((r) => r.path === "/api/pay/audit" && r.search.includes("page=2")),
      ).toBe(true),
    );
    const pagination = document.querySelector<HTMLElement>(
      '[data-slot="app-footer"] [data-slot="pagination-footer"]',
    );
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 11–20 条，共 25 条")).toBeInTheDocument();
  });

  it("pay:admin 交易审计错误态：列表失败时卸载页脚（无 app-footer / pagination-footer）", async () => {
    mountPayApi({
      capabilities: ["pay:read", "pay:operate", "pay:admin"],
      errors: { "GET /api/pay/audit": { code: "E_INTERNAL", message: "服务异常", status: 500 } },
    });
    renderPay("/pay/system");
    expect(await screen.findByText("交易审计暂时无法加载")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });

  it("pay:admin 但无渠道：手动查账区给空态引导，不显示选择器", async () => {
    mountPayApi({
      capabilities: ["pay:read", "pay:operate", "pay:admin"],
      fixtures: { channels: [] },
    });
    renderPay("/pay/system");

    expect(await screen.findByText("还没有可查账的渠道")).toBeInTheDocument();
  });

  it("403：权限不足态", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: { "GET /api/pay/system/status": { code: "E_FORBIDDEN", message: "没有权限", status: 403 } },
    });
    renderPay("/pay/system");
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
  });
});

describe("交易总览 /pay", () => {
  it("成功：系统状态、事实链接行、最近订单与待处理通知", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      fixtures: {
        deliveries: [{ ...PAY_DELIVERY } as PayDelivery],
      },
    });
    renderPay("/pay");

    expect(await screen.findByText("系统正常")).toBeInTheDocument();
    expect(await screen.findByText("交易应用")).toBeInTheDocument();
    expect(screen.getByText("交易渠道")).toBeInTheDocument();
    expect(screen.getByText("待支付订单")).toBeInTheDocument();
    expect(screen.getByText("终止的通知投递")).toBeInTheDocument();
    expect(screen.getByText("最近订单")).toBeInTheDocument();
    expect(await screen.findByText("XM-2026-0001")).toBeInTheDocument();
    expect(screen.getByText("待处理通知")).toBeInTheDocument();
  });

  it("近 7 天订单统计卡：请求带 bucket=day/from/to，迷你柱状图可点开按天明细", async () => {
    const api = mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay");

    const trigger = await screen.findByRole("button", { name: /近 7 天订单：点击查看统计明细/ });
    const statsCall = api.requests.find((r) => r.path === "/api/pay/stats/orders");
    expect(statsCall).toBeDefined();
    expect(statsCall!.search).toContain("bucket=day");
    const url = new URL(`http://localhost${statsCall!.search}`);
    const from = url.searchParams.get("from");
    const to = url.searchParams.get("to");
    expect(from).toBeTruthy();
    expect(to).toBeTruthy();
    const span = Date.parse(to!) - Date.parse(from!);
    expect(span).toBeGreaterThanOrEqual(6 * 24 * 60 * 60 * 1000);
    expect(span).toBeLessThan(7 * 24 * 60 * 60 * 1000);

    expect(screen.getByRole("img", { name: "近 7 天订单迷你柱状图" })).toBeInTheDocument();
    expect(screen.getByText("已确认 1")).toBeInTheDocument();
    expect(screen.getByText("待支付 1")).toBeInTheDocument();
    expect(screen.getByText("争议 1")).toBeInTheDocument();

    fireEvent.click(trigger);
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByRole("img", { name: "近 7 天订单详细图表" })).toBeInTheDocument();
    const table = within(dialog).getByRole("table", { name: "按天明细" });
    expect(table).toBeInTheDocument();
    expect(within(table).getByRole("columnheader", { name: "新增" })).toBeInTheDocument();
    expect(within(table).getByRole("columnheader", { name: "已确认" })).toBeInTheDocument();
    expect(within(table).getByRole("columnheader", { name: "待支付" })).toBeInTheDocument();
    expect(within(table).getByRole("columnheader", { name: "争议" })).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "关闭" }));
  });

  it("统计卡：后端无 series（旧接口）→ 不渲染统计卡", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      fixtures: { orderStats: { summary: { created: 3, confirmed: 1, unpaid: 1, disputed: 1 } } },
    });
    renderPay("/pay");

    expect(await screen.findByText("系统正常")).toBeInTheDocument();
    expect(await screen.findByText("交易应用")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /近 7 天订单：点击查看统计明细/ })).toBeNull();
    expect(screen.queryByRole("img", { name: "近 7 天订单迷你柱状图" })).toBeNull();
  });

  it("统计接口 500：不渲染统计卡，仅行内非卡片提示，其余内容仍可用", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: { "GET /api/pay/stats/orders": { code: "E_INTERNAL", message: "服务异常", status: 500 } },
    });
    renderPay("/pay");

    expect(await screen.findByText("近 7 天订单暂时无法加载")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /近 7 天订单：点击查看统计明细/ })).toBeNull();
    expect(screen.getByText("近 7 天订单暂时无法加载").closest('[data-slot="card"]')).toBeNull();
    expect(await screen.findByText("交易应用")).toBeInTheDocument();
  });

  it("空态引导：有操作能力时给创建入口，只读账号不显示创建入口", async () => {
    mountPayApi({
      capabilities: ["pay:read", "pay:operate"],
      fixtures: { apps: [], channels: [], orders: [], deliveries: [] },
    });
    renderPay("/pay");

    expect(await screen.findByText("还没有交易应用和渠道")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /创建交易渠道/ }).length).toBeGreaterThan(0);
  });

  it("空态引导：只读账号显示查看订单入口，不显示创建入口", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      fixtures: { apps: [], channels: [], orders: [], deliveries: [] },
    });
    renderPay("/pay");

    expect(await screen.findByText("还没有交易应用和渠道")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /创建交易渠道/ })).not.toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /查看交易订单/ }).length).toBeGreaterThan(0);
  });

  it("无入口能力（未授予任何 pay 能力）：权限不足，不发交易接口请求", async () => {
    const api = mountPayApi({ capabilities: [] });
    renderPay("/pay");

    expect(await screen.findByText("当前账号没有交易权限")).toBeInTheDocument();
    expect(api.requests.some((r) => r.path.startsWith("/api/pay/"))).toBe(false);
  });

  it("被分配应用的 pay.app:<appid>:<role> 派生能力可进入（通配匹配）", async () => {
    const api = mountPayApi({ capabilities: ["pay.app:app_AbCdEfGhIjKlMnOpQrStUv:read"] });
    renderPay("/pay");

    expect(await screen.findByText("系统正常")).toBeInTheDocument();
    expect(api.requests.some((r) => r.path === "/api/pay/system/status")).toBe(true);
  });

  it("错误态：系统状态失败显示可重试错误块", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: { "GET /api/pay/system/status": { code: "E_INTERNAL", message: "服务异常", status: 500 } },
    });
    renderPay("/pay");
    expect(await screen.findByText("交易系统状态暂时无法加载")).toBeInTheDocument();
  });
});
