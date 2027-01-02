// FDE2E Hive web —— 短信服务 `/sms` 页单测（能力门 / 空态 / 分组与发送 / 掩码与权限态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { toast } from "sonner";

import { EntryProvider } from "@/lib/entry-context";
import { hiveOrigin } from "@/lib/entry";
import type { SmsGroup, SmsTemplate } from "@/lib/sms-api";
import { SmsPage } from "@/routes/sms-page";
import { json, makeMe, mountApi, mountMobileViewport, renderPage, resetViewport } from "@/test/list-harness";
import { splitDialogSummary } from "@/test/dialog-layout";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const GROUP: SmsGroup = {
  id: "g-1",
  slug: "ops",
  name: "运营短信",
  description: "运营组",
  status: "active",
  channelCount: 1,
  signatureCount: 1,
  templateCount: 1,
  createdAt: "2026-12-28T00:00:00.000Z",
  updatedAt: "2026-12-28T00:00:00.000Z",
};

const TEMPLATE = {
  id: "t-1",
  groupId: "g-1",
  name: "登录验证码",
  description: "",
  category: "otp" as const,
  content: "【Hive】您的验证码是{{code}}，5分钟内有效。",
  variables: [{ key: "code", required: true, maxLength: 6 }],
  status: "approved" as const,
  providerRefs: { aliyun: { templateCode: "SMS_1" } },
  version: 1,
  createdAt: "2026-12-28T00:00:00.000Z",
  updatedAt: "2026-12-28T00:00:00.000Z",
};

const RAM_ACCOUNTS = [
  {
    id: "ram-1",
    name: "短信主账号",
    description: "运营共用",
    accessKeyIdMask: "AKID••••7890",
    status: "active" as const,
  },
  {
    id: "ram-2",
    name: "备用账号",
    description: "灰度",
    accessKeyIdMask: "AKID••••4455",
    status: "disabled" as const,
  },
];

const CHANNEL = {
  id: "c-1",
  groupId: "g-1",
  name: "阿里云",
  provider: "aliyun",
  region: "cn-hangzhou",
  endpoint: "https://dysmsapi.aliyuncs.com/",
  ramAccountId: "ram-1",
  ramAccountName: "短信主账号",
  ramAccountStatus: "active" as const,
  config: { defaultSignName: "Hive" },
  secretsConfigured: true,
  accessKeyIdMask: "AKID••••7890",
  status: "active" as const,
  priority: 100,
  createdAt: "2026-12-28T00:00:00.000Z",
  updatedAt: "2026-12-28T00:00:00.000Z",
};

function makeMeWithSms() {
  const me = makeMe();
  me.capabilities = [
    { capability: "sms:read", source: "manual", expiresAt: null },
    { capability: "sms:send", source: "manual", expiresAt: null },
    { capability: "sms:write", source: "manual", expiresAt: null },
    { capability: "sms:admin", source: "manual", expiresAt: null },
  ];
  return me;
}

/** 自定义能力集（能力门用 isAdminAccount || can(...) 判定，不再是 group.can*）。 */
function makeMeWithCaps(capabilities: string[], role = "user") {
  const me = makeMe({ role });
  me.capabilities = capabilities.map((capability) => ({
    capability,
    source: "manual",
    expiresAt: null,
  }));
  return me;
}

const SIGNATURE = {
  id: "s-1",
  groupId: "g-1",
  name: "Hive",
  provider: "aliyun",
  status: "submitted" as const,
  notes: "",
  createdAt: "2026-12-28T00:00:00.000Z",
  updatedAt: "2026-12-28T00:00:00.000Z",
};

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("SmsPage", () => {
  it("无 sms:read：显示权限不足态，不请求短信接口", async () => {
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe());
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    expect(await screen.findByText("无法查看短信服务")).toBeInTheDocument();
    expect(calls.calls.some((url) => url.startsWith("/api/sms/"))).toBe(false);
  });

  it("有能力但无分组：引导式空态 + 新建入口", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url.startsWith("/api/sms/groups")) return json({ items: [], total: 0 });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    expect(await screen.findByText("还没有短信分组")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /新建分组/ })).toBeInTheDocument();
  });

  it("分组视图：模板列表与发送入口；发送使用掩码结果", async () => {
    const api = mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups" && (init.method ?? "GET") === "GET") {
        return json({ items: [GROUP], total: 1 });
      }
      if (url.startsWith("/api/sms/groups/g-1/templates")) {
        return json({ items: [TEMPLATE] });
      }
      if (url.startsWith("/api/sms/groups/g-1/channels")) {
        return json({ items: [CHANNEL] });
      }
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      if (url === "/api/sms/send" && init.method === "POST") {
        return json({
          message: {
            id: "m-1",
            groupId: "g-1",
            channelId: "c-1",
            signatureId: null,
            templateId: "t-1",
            provider: "aliyun",
            providerMessageId: "biz-1",
            providerRequestId: "req-1",
            toMasked: "138****8000",
            bodyMasked: "【Hive】您的验证码是••••••，5分钟内有效。",
            status: "sent",
            errorCode: null,
            errorMessage: null,
            requestId: "req-1",
            sentAt: null,
            deliveredAt: null,
            createdAt: "2026-12-28T00:00:00.000Z",
            updatedAt: "2026-12-28T00:00:00.000Z",
          },
          duplicate: false,
        });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<SmsPage />);

    expect(await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /发送短信/ }));

    await screen.findByRole("dialog");
    fireEvent.change(screen.getByLabelText("接收号码"), { target: { value: "13800138000" } });
    fireEvent.change(screen.getByLabelText("code"), { target: { value: "123456" } });
    fireEvent.click(screen.getByRole("button", { name: /^发送短信$/ }));

    await waitFor(() => {
      expect(api.calls).toContain("/api/sms/send");
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.queryByText("13800138000")).not.toBeInTheDocument();
  });

  it("用量 tab 无数据时展示引导式空态", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url.startsWith("/api/sms/groups/g-1/templates")) return json({ items: [TEMPLATE] });
      if (url.startsWith("/api/sms/groups/g-1/channels")) return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "用量" }));
    fireEvent.click(screen.getByRole("tab", { name: "用量" }));
    expect(await screen.findByText("还没有用量记录")).toBeInTheDocument();
  });

  it("发送对话框切换分组后重置旧模板与参数", async () => {
    const GROUP2: SmsGroup = { ...GROUP, id: "g-2", slug: "mkt", name: "营销短信" };
    const TEMPLATE2 = { ...TEMPLATE, id: "t-2", groupId: "g-2", name: "营销通知", category: "marketing" as const };
    const api = mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP, GROUP2], total: 2 });
      if (url.startsWith("/api/sms/groups/g-1/templates")) return json({ items: [TEMPLATE] });
      if (url.startsWith("/api/sms/groups/g-2/templates")) return json({ items: [TEMPLATE2] });
      if (url.includes("/channels")) return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/groups/g-2/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      if (url === "/api/sms/send" && init.method === "POST") {
        return json({ message: { id: "m-2", status: "sent", toMasked: "138****8000" }, duplicate: false });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.click(screen.getByRole("button", { name: /发送短信/ }));
    await screen.findByRole("dialog");
    fireEvent.change(screen.getByLabelText("接收号码"), { target: { value: "13800138000" } });
    fireEvent.change(screen.getByLabelText("code"), { target: { value: "123456" } });
    fireEvent.click(screen.getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    // Switch to the second group via the channel switcher and open the send dialog again:
    // the old template/params/phone must be reset (and the template must belong to g-2).
    fireEvent.mouseDown(screen.getByRole("tab", { name: /营销短信/ }));
    fireEvent.click(screen.getByRole("tab", { name: /营销短信/ }));
    await screen.findByText("营销通知");
    fireEvent.click(screen.getByRole("button", { name: /发送短信/ }));
    await screen.findByRole("dialog");
    expect(screen.getByLabelText("接收号码")).toHaveValue("");
    await screen.findByText("营销通知");
    fireEvent.change(screen.getByLabelText("接收号码"), { target: { value: "13900139000" } });
    fireEvent.click(screen.getByRole("button", { name: /^发送短信$/ }));
    await waitFor(() => expect(api.calls).toContain("/api/sms/send"));
    // The submitted payload uses t-2 (g-2's template), never g-1's t-1.
    const body = JSON.stringify(api.initOf("/api/sms/send").body ?? "");
    expect(body).toContain("t-2");
    expect(body).not.toContain("t-1");
    expect(body).not.toContain("123456");
  });

  it("通道页展示绑定 RAM 账户（名称 + 掩码），新建通道必须选择 RAM 账户", async () => {
    let postedChannelBody: Record<string, unknown> | null = null;
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") {
        if (init.method === "POST") {
          postedChannelBody = JSON.parse(String(init.body ?? "{}"));
          return json({ channel: CHANNEL }, 201);
        }
        return json({ items: [CHANNEL] });
      }
      if (url === "/api/sms/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(screen.getByRole("tab", { name: "通道" }));

    // 表格显示账单账户名与掩码
    expect(await screen.findByText("短信主账号")).toBeInTheDocument();
    expect(screen.getByText("AKID••••7890")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /新建通道/ }));
    const dialog = await screen.findByRole("dialog");

    fireEvent.change(within(dialog).getByLabelText("通道名称"), { target: { value: "备用通道" } });
    // 未选择 RAM 账户时提交按钮禁用
    expect(within(dialog).getByRole("button", { name: "创建通道" })).toBeDisabled();

    const trigger = within(dialog).getByLabelText("RAM 账户");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name: /短信主账号/ });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);

    await waitFor(() =>
      expect(within(dialog).getByRole("button", { name: "创建通道" })).toBeEnabled(),
    );
    fireEvent.click(within(dialog).getByRole("button", { name: "创建通道" }));

    await waitFor(() => expect(postedChannelBody).not.toBeNull());
    expect(postedChannelBody).toMatchObject({
      name: "备用通道",
      provider: "aliyun",
      region: "cn-hangzhou",
      endpoint: "",
      ramAccountId: "ram-1",
      status: "draft",
      priority: 100,
    });
    expect(postedChannelBody).not.toHaveProperty("accessKeyId");
    expect(postedChannelBody).not.toHaveProperty("accessKeySecret");
  });

  it("编辑通道：未改绑定时不提交 ramAccountId（绑定账户停用后仍可改名/停用），改绑才带新账户", async () => {
    const disabledBoundChannel = {
      ...CHANNEL,
      ramAccountStatus: "disabled" as const,
    };
    const updates: Array<Record<string, unknown>> = [];
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [disabledBoundChannel] });
      if (url === "/api/sms/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/sms/channels/c-1" && init.method === "PUT") {
        updates.push(JSON.parse(String(init.body ?? "{}")));
        return json({ channel: disabledBoundChannel });
      }
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(screen.getByRole("tab", { name: "通道" }));
    // 通道卡片/表格展示绑定账户已停用徽章
    expect(await screen.findByText("账户已停用")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /编辑/ }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("通道名称"), { target: { value: "改名通道" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存修改" }));
    await waitFor(() => expect(updates.length).toBe(1));
    expect(updates[0]).toMatchObject({ name: "改名通道", status: "active", priority: 100 });
    expect(updates[0]).not.toHaveProperty("ramAccountId");
    expect(updates[0]).toMatchObject({
      region: "cn-hangzhou",
      endpoint: "https://dysmsapi.aliyuncs.com/",
    });
  });

  it("accounts 入口：新建通道的 RAM 链接指向 hive 域（不是账号域 /aliyun-ram 死链）", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        const me = makeMeWithSms();
        return json({ ...me, account: { ...me.account, role: "admin" } });
      }
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [] });
      if (url === "/api/sms/ram-accounts") return json({ items: [] });
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(
      <EntryProvider entry="accounts">
        <SmsPage />
      </EntryProvider>,
    );
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(await screen.findByRole("button", { name: /新建通道/ }));
    const dialog = await screen.findByRole("dialog");
    const link = await within(dialog).findByRole("link", { name: /阿里云 RAM 管理/ });
    expect(link).toHaveAttribute("href", `${hiveOrigin()}/aliyun-ram`);
  });

  it("无可用 RAM 账户时新建通道提示前往阿里云 RAM 管理（仅 admin 显示链接）", async () => {
    function handler(admin: boolean) {
      return (url: string, init: RequestInit) => {
        if (url.startsWith("/api/auth/me")) {
          const me = makeMeWithSms();
          return json(admin ? { ...me, account: { ...me.account, role: "admin" } } : me);
        }
        if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
        if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
        if (url === "/api/sms/groups/g-1/channels") return json({ items: [] });
        if (url === "/api/sms/ram-accounts") return json({ items: [] });
        if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
          return json({ items: [], total: 0, page: 1, pageSize: 20 });
        }
        if (url.startsWith("/api/sms/usage")) {
          return json({
            summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
            items: [],
          });
        }
        throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
      };
    }

    mountApi(handler(false));
    const nonAdminView = renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(await screen.findByRole("button", { name: /新建通道/ }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText(/请先在 阿里云 RAM 管理 登记账户/)).toBeInTheDocument();
    expect(within(dialog).queryByRole("link", { name: /阿里云 RAM 管理/ })).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    nonAdminView.unmount();

    // admin 分支：显示「前往阿里云 RAM 管理」链接（/aliyun-ram）
    vi.unstubAllGlobals();
    window.localStorage.clear();
    mountApi(handler(true));
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(await screen.findByRole("button", { name: /新建通道/ }));
    const adminDialog = await screen.findByRole("dialog");
    const adminLink = await within(adminDialog).findByRole("link", { name: /阿里云 RAM 管理/ });
    expect(adminLink).toHaveAttribute("href", "/aliyun-ram");
    fireEvent.click(within(adminDialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("频道运营台：快照事实行（启用通道/待审核）非卡片 + 可溯源统计卡（迷你图 + 点击展开明细）", async () => {
    const today = new Date();
    const todayKey = `${today.getUTCFullYear()}-${String(today.getUTCMonth() + 1).padStart(2, "0")}-${String(today.getUTCDate()).padStart(2, "0")}`;
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url.startsWith("/api/sms/groups/g-1/templates")) return json({ items: [TEMPLATE] });
      if (url.startsWith("/api/sms/groups/g-1/channels")) return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) {
        return json({
          items: [
            {
              id: "s-1",
              groupId: "g-1",
              name: "Hive",
              provider: "aliyun",
              status: "submitted",
              notes: "",
              createdAt: "2026-12-28T00:00:00.000Z",
              updatedAt: "2026-12-28T00:00:00.000Z",
            },
          ],
        });
      }
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 46, sent: 0, delivered: 44, failed: 1, deliveryFailed: 1, segments: 48 },
          items: [],
          series: [
            { day: todayKey, total: 46, sent: 0, delivered: 44, failed: 1, deliveryFailed: 1, segments: 48 },
          ],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");

    expect(screen.getByText("1 个频道 · ops")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /运营短信/ })).not.toHaveTextContent("管理员");
    expect(screen.queryByRole("tab", { name: /成员/ })).toBeNull();

    // 快照计数（启用通道/待审核）不再是统计卡片：作为普通事实行呈现。
    expect(screen.getByText("启用通道")).toBeInTheDocument();
    expect(screen.getByText("全部可用")).toBeInTheDocument();
    expect(screen.getAllByText("待审核").length).toBeGreaterThan(0);
    expect(await screen.findByText("模板 0 · 签名 1")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /启用通道：点击查看统计明细/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /待审核：点击查看统计明细/ })).toBeNull();
    // 快照事实行不是卡片（无 Card 包裹）：它在频道切换器同一行内，不含 data-slot=card。
    expect(screen.getByText("启用通道").closest('[data-slot="card"]')).toBeNull();

    // 统计卡：请求带 bucket=day，卡内嵌迷你柱状图（角色 img），点击展开只读明细与按天表。
    const trigger = await screen.findByRole("button", { name: /近 7 天发送：点击查看统计明细/ });
    expect(calls.calls.some((u) => u.includes("/api/sms/usage") && u.includes("bucket=day"))).toBe(true);
    // 两个 usage 请求（统计卡 7 日窗口 + 用量 tab 366 日窗口）都必须带 from 与 to，
    // 且 from/to 与图表窗口同挂载时刻派生：跨午夜 refetch 汇总与按天表不脱节。
    const usageCalls = calls.calls.filter((u) => u.includes("/api/sms/usage") && u.includes("bucket=day"));
    const usageUrls = usageCalls.map((u) => new URL(u, "http://localhost"));
    // 7 日窗口（统计卡）
    const kpiUrl = usageUrls.find((url) => {
      const from = url.searchParams.get("from");
      const to = url.searchParams.get("to");
      if (!from || !to) return false;
      const span = Date.parse(to) - Date.parse(from);
      return span >= 6 * 24 * 60 * 60 * 1000 && span < 7 * 24 * 60 * 60 * 1000;
    });
    expect(kpiUrl).toBeDefined();
    expect(kpiUrl!.searchParams.get("to")).toBeTruthy();
    const fromMs = Date.parse(kpiUrl!.searchParams.get("from")!);
    const toMs = Date.parse(kpiUrl!.searchParams.get("to")!);
    expect(toMs - fromMs).toBeGreaterThanOrEqual(6 * 24 * 60 * 60 * 1000);
    expect(toMs - fromMs).toBeLessThan(7 * 24 * 60 * 60 * 1000);
    // 366 日窗口（用量 tab）：同样带 to，跨度 365~366 日，to 与 kpi 同一挂载时刻。
    const usageTabUrl = usageUrls.find((url) => {
      const from = url.searchParams.get("from");
      const to = url.searchParams.get("to");
      if (!from || !to) return false;
      const span = Date.parse(to) - Date.parse(from);
      return span >= 365 * 24 * 60 * 60 * 1000 && span <= 366 * 24 * 60 * 60 * 1000;
    });
    expect(usageTabUrl).toBeDefined();
    expect(usageTabUrl!.searchParams.get("to")).toBe(kpiUrl!.searchParams.get("to"));
    expect(screen.getByRole("img", { name: "近 7 天发送迷你柱状图" })).toBeInTheDocument();
    expect(screen.getAllByText("46").length).toBeGreaterThan(0);
    expect(screen.getAllByText("95.7%").length).toBeGreaterThan(0);
    fireEvent.click(trigger);
    const dialog = await screen.findByRole("dialog");
    expect(splitDialogSummary(dialog).allOk).toBe(true);
    /* showCloseButton=false：唯一关闭入口是页脚「关闭」按钮，390 触控高度 ≥44px。 */
    expect(within(dialog).getByRole("button", { name: "关闭" }).className).toContain("max-md:h-11");
    expect(within(dialog).getByRole("button", { name: "关闭" }).className).toContain("pointer-coarse:h-11");
    expect(within(dialog).getByText("近 7 天发送")).toBeInTheDocument();
    expect(within(dialog).getByRole("img", { name: "近 7 天发送详细图表" })).toBeInTheDocument();
    const dayTable = within(dialog).getByRole("table", { name: "按天明细" });
    expect(dayTable).toBeInTheDocument();
    // 当日行：发送 46 / 已送达 44 / 失败 2（failed 1 + deliveryFailed 1 合并）/ 分段 48
    const todayRow = within(dayTable).getAllByRole("row").find((row) =>
      within(row).queryByText(todayKey),
    )!;
    expect(within(todayRow).getByText(todayKey)).toBeInTheDocument();
    const cells = within(todayRow).getAllByRole("cell").map((cell) => cell.textContent);
    expect(cells).toEqual([todayKey, "46", "44", "2", "48"]);
    // 7 天窗口铺满 7 行数据（空日补 0，不跳过日期）
    expect(within(dayTable).getAllByRole("row")).toHaveLength(8);
    fireEvent.click(within(dialog).getByRole("button", { name: "关闭" }));
  });

  it("统计接口失败：不渲染统计卡（非卡片提示），其它内容仍可用", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({ code: "E_INTERNAL", message: "服务暂时不可用" }, 500);
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    expect(await screen.findByText("近 7 天发送暂时无法加载")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /近 7 天发送：点击查看统计明细/ })).toBeNull();
    expect(screen.queryByRole("img", { name: "近 7 天发送迷你柱状图" })).toBeNull();
    // 非卡片：失败提示不包在 data-slot=card 内
    expect(screen.getByText("近 7 天发送暂时无法加载").closest('[data-slot="card"]')).toBeNull();
  });

  it("待审核查询加载中：事实行显示「加载中…」而不是「加载失败」", async () => {
    const deferred: { release: (() => void) | null } = { release: null };
    const api = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) {
        return new Promise<Response>((resolve) => {
          deferred.release = () =>
            resolve(
              json({
                items: [
                  {
                    id: "s-1",
                    groupId: "g-1",
                    name: "Hive",
                    provider: "aliyun",
                    status: "submitted",
                    notes: "",
                    createdAt: "2026-12-28T00:00:00.000Z",
                    updatedAt: "2026-12-28T00:00:00.000Z",
                  },
                ],
              }),
            );
        }) as unknown as Response;
      }
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    expect(screen.getAllByText("待审核").length).toBeGreaterThan(0);
    expect(screen.getAllByText("加载中…").length).toBeGreaterThan(0);
    expect(screen.queryByText("加载失败")).toBeNull();
    deferred.release?.();
    await waitFor(() => expect(api.calls.length).toBeGreaterThan(0));
  });

  it("后端无 series（旧接口）→ 不渲染统计卡；用量 tab 也不显示按天图", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url.startsWith("/api/sms/groups/g-1/templates")) return json({ items: [TEMPLATE] });
      if (url.startsWith("/api/sms/groups/g-1/channels")) return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 46, sent: 0, delivered: 44, failed: 1, deliveryFailed: 1, segments: 48 },
          items: [{ provider: "aliyun", groupId: "g-1", outcome: "delivered", count: 44, segments: 46 }],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    expect(screen.queryByRole("button", { name: /近 7 天发送：点击查看统计明细/ })).toBeNull();
    expect(screen.queryByText("近 7 天发送")).toBeNull();
    expect(screen.queryByRole("img", { name: "近 7 天发送迷你柱状图" })).toBeNull();
    fireEvent.mouseDown(screen.getByRole("tab", { name: "用量" }));
    fireEvent.click(screen.getByRole("tab", { name: "用量" }));
    expect(await screen.findByText("送达构成")).toBeInTheDocument();
    expect(screen.queryByRole("img", { name: "按天用量图表" })).toBeNull();
  });

  it("通道卡片：admin 显示「查看 RAM 账户」链接指向 /aliyun-ram，非 admin 不显示", async () => {
    function handler(admin: boolean) {
      return (url: string, init: RequestInit) => {
        if (url.startsWith("/api/auth/me")) {
          const me = makeMeWithSms();
          return json(admin ? { ...me, account: { ...me.account, role: "admin" } } : me);
        }
        if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
        if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
        if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
        if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
        if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
          return json({ items: [], total: 0, page: 1, pageSize: 20 });
        }
        if (url.startsWith("/api/sms/usage")) {
          return json({
            summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
            items: [],
          });
        }
        throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
      };
    }

    mountApi(handler(true));
    const adminView = renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(screen.getByRole("tab", { name: "通道" }));
    const link = await screen.findByRole("link", { name: /查看 RAM 账户/ });
    expect(link).toHaveAttribute("href", "/aliyun-ram");
    adminView.unmount();

    vi.unstubAllGlobals();
    window.localStorage.clear();
    mountApi(handler(false));
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(screen.getByRole("tab", { name: "通道" }));
    expect(await screen.findByText("短信主账号")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /查看 RAM 账户/ })).toBeNull();
  });

  it("模板列表显示 v{version} · {templateCode}；submitted/rejected 状态徽章", async () => {
    const submitted: SmsTemplate = { ...TEMPLATE, id: "t-sub", name: "审核中模板", status: "submitted", version: 2 };
    const rejected: SmsTemplate = { ...TEMPLATE, id: "t-rej", name: "被拒模板", status: "rejected" };
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE, submitted, rejected] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("审核中模板");
    expect(screen.getAllByText("v1 · SMS_1").length).toBeGreaterThan(0);
    expect(screen.getByText("审核中")).toBeInTheDocument();
    expect(screen.getByText("已拒绝")).toBeInTheDocument();
    // 待审核 KPI 计入 draft + submitted → 仅 submitted 1 个（approved/rejected 不计）
    expect(await screen.findByText("模板 1 · 签名 0")).toBeInTheDocument();
  });

  it("移动端（<1024）：模板与通道以卡片列表渲染", async () => {
    mountMobileViewport();
    try {
      mountApi((url) => {
        if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
        if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
        if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
        if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
        if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
        if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
          return json({ items: [], total: 0, page: 1, pageSize: 20 });
        }
        if (url.startsWith("/api/sms/usage")) {
          return json({
            summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
            items: [],
          });
        }
        throw new Error(`unexpected request: ${url}`);
      });
      renderPage(<SmsPage />);
      await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
      expect(screen.getByRole("listitem")).toBeInTheDocument();
      fireEvent.mouseDown(screen.getByRole("tab", { name: "通道" }));
      fireEvent.click(screen.getByRole("tab", { name: "通道" }));
      expect(await screen.findByText("短信主账号")).toBeInTheDocument();
    } finally {
      resetViewport();
      vi.unstubAllGlobals();
    }
  });

  it("P1-2：权限门按能力（admin 直通）：仅 sms:read 只读，sms:write 才显示新建/同步与行内写操作", async () => {
    function handler(capabilities: string[], role = "user") {
      return (url: string, init: RequestInit) => {
        if (url.startsWith("/api/auth/me")) return json(makeMeWithCaps(capabilities, role));
        if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
        if (url === "/api/sms/groups/g-1/templates") {
          return json({ items: [{ ...TEMPLATE, status: "draft" as const, providerRefs: {} }] });
        }
        if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
        if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [SIGNATURE] });
        if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
          return json({ items: [], total: 0, page: 1, pageSize: 20 });
        }
        if (url.startsWith("/api/sms/usage")) {
          return json({
            summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
            items: [],
          });
        }
        throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
      };
    }

    // 仅 sms:read：可查看，不显示写/同步/发送入口
    mountApi(handler(["sms:read"]));
    const readOnly = renderPage(<SmsPage />);
    expect(await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。")).toBeInTheDocument();
    expect(screen.getByText("1 个频道 · ops")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /新建模板/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /从阿里云同步模板/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /提交审核 登录验证码/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /发送短信/ })).toBeNull();
    expect(screen.getByRole("tab", { name: /模板/ })).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: /成员/ })).toBeNull();
    readOnly.unmount();

    vi.unstubAllGlobals();
    window.localStorage.clear();
    mountApi(handler(["sms:read", "sms:write"]));
    const writeView = renderPage(<SmsPage />);
    expect(await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /新建模板/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /从阿里云同步模板/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /提交审核 登录验证码/ })).toBeInTheDocument();
    // sms:write 不蕴含发送
    expect(screen.queryByRole("button", { name: /发送短信/ })).toBeNull();
    writeView.unmount();

    // admin 直通：即使 /me capabilities 为空也能看到全部入口
    vi.unstubAllGlobals();
    window.localStorage.clear();
    mountApi(handler([], "admin"));
    renderPage(<SmsPage />);
    expect(await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /新建模板/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /发送短信/ })).toBeInTheDocument();
  });

  it("P1-3：用量 tab 失败 = failed + deliveryFailed，并展示送达构成", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
      if (url.startsWith("/api/sms/groups/g-1/messages") || url.startsWith("/api/sms/messages")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 12, sent: 0, delivered: 9, failed: 1, deliveryFailed: 1, segments: 14 },
          items: [
            { provider: "aliyun", groupId: "g-1", outcome: "delivered", count: 9, segments: 11 },
            { provider: "aliyun", groupId: "g-1", outcome: "failed", count: 1, segments: 1 },
            { provider: "aliyun", groupId: "g-1", outcome: "delivery_failed", count: 1, segments: 1 },
          ],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "用量" }));
    fireEvent.click(screen.getByRole("tab", { name: "用量" }));

    expect(await screen.findByText("送达构成")).toBeInTheDocument();
    expect(screen.getAllByText("失败 2").length).toBeGreaterThan(0);
    expect(screen.getByText("已送达 9")).toBeInTheDocument();
    expect(screen.getAllByText("分段 14").length).toBeGreaterThan(0);
  });

  it("P2-1：403 时页头显示无权限（非加载失败），并提供前往阿里云 RAM 动作", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ code: "E_FORBIDDEN", message: "无权限" }, 403);
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    expect(await screen.findByText("无法查看短信服务")).toBeInTheDocument();
    expect(screen.getByText("无权限")).toBeInTheDocument();
    expect(screen.queryByText("加载失败")).toBeNull();
    expect(screen.getByRole("button", { name: "前往阿里云 RAM" })).toHaveAttribute("href", "/aliyun-ram");
  });

  it("P2-1：无 sms:read 权限不足态提供前往阿里云 RAM 动作且不请求业务接口", async () => {
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe());
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    expect(await screen.findByText("无法查看短信服务")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "前往阿里云 RAM" })).toHaveAttribute("href", "/aliyun-ram");
    expect(calls.calls.some((url) => url.startsWith("/api/sms/"))).toBe(false);
  });

  it("P2-5：记录 tab 支持状态筛选与翻页，并按筛选参数请求", async () => {
    const message = {
      id: "m-1",
      groupId: "g-1",
      channelId: "c-1",
      signatureId: null,
      templateId: "t-1",
      provider: "aliyun",
      providerMessageId: "biz-1",
      providerRequestId: "req-1",
      toMasked: "138****8000",
      bodyMasked: "【Hive】您的验证码是••••••，5分钟内有效。",
      status: "delivered" as const,
      errorCode: null,
      errorMessage: null,
      requestId: "req-1",
      sentAt: null,
      deliveredAt: null,
      createdAt: "2026-12-28T00:00:00.000Z",
      updatedAt: "2026-12-28T00:00:00.000Z",
    };
    const api = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
      if (url.includes("/api/sms/messages")) {
        // 服务端语义：status=failed 同时含 failed 与 delivery_failed（与 KPI/用量「失败」同口径）。
        if (url.includes("status=failed")) {
          const failedRow = { ...message, id: "m-failed", status: "failed" as const };
          const deliveryFailedRow = { ...message, id: "m-df", status: "delivery_failed" as const };
          return json({
            items: [failedRow, deliveryFailedRow],
            total: 2,
            page: 1,
            pageSize: 20,
          });
        }
        return json({ items: [message], total: 45, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "记录" }));
    fireEvent.click(screen.getByRole("tab", { name: "记录" }));

    expect(await screen.findByText("138****8000")).toBeInTheDocument();
    expect(screen.getByText("第 1–20 条，共 45 条")).toBeInTheDocument();
    /* 失败条件：若仍把 DataPagination 内联在记录卡片内（list-page-footer）或漏挂壳层页脚 → 断言失败。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(within(pagination!).getByLabelText("第 2 页")).toHaveAttribute(
      "href",
      expect.stringContaining("tab=messages"),
    );

    // 翻页：发出 page=2 请求
    fireEvent.click(screen.getByRole("button", { name: "下一页" }));
    await waitFor(() =>
      expect(api.calls.some((url) => url.includes("/api/sms/messages") && url.includes("page=2"))).toBe(true),
    );

    // 状态筛选：失败 → status=failed 并回到第 1 页；结果同时包含 failed 与 delivery_failed，不含 delivered
    fireEvent.click(screen.getByRole("button", { name: "失败" }));
    await waitFor(() =>
      expect(
        api.calls.some(
          (url) =>
            url.includes("/api/sms/messages") &&
            url.includes("status=failed") &&
            url.includes("page=1"),
        ),
      ).toBe(true),
    );
    // 表格行断言（区分筛选按钮「已送达」）：仅 failed + delivery_failed 两行，无已送达徽章
    /* URL 状态更新后查询在途：等表格出现（而非同步 get）。 */
    const messagesTable = await screen.findByRole("table");
    expect(await within(messagesTable).findByText("送达失败")).toBeInTheDocument();
    expect(within(messagesTable).getByText("发送失败")).toBeInTheDocument();
    expect(within(messagesTable).queryByText("已送达")).toBeNull();
    expect(within(messagesTable).getAllByRole("row")).toHaveLength(3); // header + 2 rows

    // 搜索接收号码（本地过滤）：不匹配时给出清除入口
    fireEvent.change(screen.getByLabelText("搜索发送记录"), { target: { value: "9999" } });
    expect(await screen.findByText("没有匹配的发送记录")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "清除搜索" }));
    expect((await screen.findAllByText("138****8000")).length).toBeGreaterThan(0);
  });

  it("记录 tab：状态筛选无结果时给出清除筛选入口（不再是空记录文案）", async () => {
    const api = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
      if (url.includes("/api/sms/messages")) {
        if (url.includes("status=failed")) return json({ items: [], total: 0, page: 1, pageSize: 20 });
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "记录" }));
    fireEvent.click(screen.getByRole("tab", { name: "记录" }));
    expect(await screen.findByText("还没有发送记录")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "失败" }));
    expect(await screen.findByText("没有符合条件的发送记录")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "清除筛选" }));
    expect(await screen.findByText("还没有发送记录")).toBeInTheDocument();
    const last = api.calls.filter((u) => u.includes("/api/sms/messages")).at(-1)!;
    expect(last).not.toContain("status=failed");
  });

  it("P2-6：发送对话框切换模板时清空旧模板参数", async () => {
    const TEMPLATE_B = {
      ...TEMPLATE,
      id: "t-b",
      name: "订单通知",
      category: "notification" as const,
      content: "【Hive】您的订单{{order}}已发货。",
      variables: [{ key: "order", required: true, maxLength: 20 }],
    };
    const TEMPLATE_C = {
      ...TEMPLATE,
      id: "t-c",
      name: "无变量通知",
      category: "notification" as const,
      content: "【Hive】系统维护通知。",
      variables: [],
    };
    const api = mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE_B, TEMPLATE_C] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
      if (url.includes("/api/sms/messages")) return json({ items: [], total: 0, page: 1, pageSize: 20 });
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      if (url === "/api/sms/send" && init.method === "POST") {
        return json({ message: { id: "m-3", status: "sent", toMasked: "138****8000" }, duplicate: false });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的订单{{order}}已发货。");
    fireEvent.click(screen.getByRole("button", { name: /发送短信/ }));
    const dialog = await screen.findByRole("dialog");
    // 模板 A（无变量）→ 切到 B（order）→ 填 order → 切回 C（无变量）
    const trigger = within(dialog).getByLabelText("模板");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const optionB = await screen.findByRole("option", { name: /订单通知/ });
    fireEvent.pointerDown(optionB, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(optionB, { button: 0, ctrlKey: false });
    fireEvent.click(optionB);
    const orderInput = await within(dialog).findByLabelText("order");
    fireEvent.change(orderInput, { target: { value: "ORD-1" } });

    const trigger2 = within(dialog).getByLabelText("模板");
    fireEvent.pointerDown(trigger2, { button: 0, ctrlKey: false });
    fireEvent.click(trigger2);
    const optionC = await screen.findByRole("option", { name: /无变量通知/ });
    fireEvent.pointerDown(optionC, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(optionC, { button: 0, ctrlKey: false });
    fireEvent.click(optionC);
    await waitFor(() => expect(within(dialog).queryByLabelText("order")).toBeNull());

    fireEvent.change(within(dialog).getByLabelText("接收号码"), { target: { value: "13800138000" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /^发送短信$/ }));
    await waitFor(() => expect(api.calls).toContain("/api/sms/send"));
    const body = JSON.stringify(api.initOf("/api/sms/send").body ?? "");
    expect(body).toContain("t-c");
    expect(body).not.toContain("ORD-1");
    expect(body).not.toContain("t-b");
  });

  it("模板 tab：有 sms:write 显示「从阿里云同步」并调用 sync-remote，toast 显示计数；仅 sms:read 不显示", async () => {
    const sync = vi.mocked(toast.success);
    sync.mockClear();
    const api = mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/templates/sync-remote" && init.method === "POST") {
        return json({
          imported: 1,
          updated: 2,
          unchanged: 3,
          skipped: 0,
          items: [{ key: "SMS_1", name: "登录验证码", status: "approved", action: "updated" }],
        });
      }
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
      if (url.includes("/api/sms/messages")) return json({ items: [], total: 0, page: 1, pageSize: 20 });
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    const button = screen.getByRole("button", { name: "从阿里云同步模板" });
    fireEvent.click(button);
    await waitFor(() =>
      expect(api.calls).toContain("/api/sms/groups/g-1/templates/sync-remote"),
    );
    expect(api.initOf("/api/sms/groups/g-1/templates/sync-remote").method).toBe("POST");
    await waitFor(() =>
      expect(sync).toHaveBeenCalledWith("已从阿里云同步：新增 1 · 更新 2 · 未变 3 · 跳过 0"),
    );
  });

  it("模板行：draft/rejected → 提交审核（POST submit）；submitted/approved → 同步状态（POST sync）；无本地审核通过", async () => {
    const apis = {
      draft: { ...TEMPLATE, id: "t-draft", name: "草稿模板", status: "draft" as const, providerRefs: {} },
      rejected: { ...TEMPLATE, id: "t-rej", name: "被拒模板", status: "rejected" as const },
      submitted: { ...TEMPLATE, id: "t-sub", name: "审核中模板", status: "submitted" as const },
    };
    const api = mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") {
        return json({ items: [apis.draft, apis.rejected, apis.submitted, TEMPLATE] });
      }
      if (url === "/api/sms/templates/t-draft/submit" && init.method === "POST") {
        return json({ template: { ...apis.draft, status: "submitted" }, note: "推广短信仅企业认证账号可申请" });
      }
      if (url === "/api/sms/templates/t-rej/submit" && init.method === "POST") {
        return json({ template: { ...apis.rejected, status: "submitted" } });
      }
      if (url === "/api/sms/templates/t-sub/sync" && init.method === "POST") {
        return json({ template: { ...apis.submitted, status: "approved" }, changed: true });
      }
      if (url === "/api/sms/templates/t-1/sync" && init.method === "POST") {
        return json({ template: TEMPLATE, changed: false });
      }
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
      if (url.includes("/api/sms/messages")) return json({ items: [], total: 0, page: 1, pageSize: 20 });
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("审核中模板");
    // draft/rejected 有提交审核，无同步状态；submitted/approved 有同步状态，无提交审核
    expect(screen.getByRole("button", { name: "提交审核 草稿模板" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "提交审核 被拒模板" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "同步状态 草稿模板" })).toBeNull();
    expect(screen.getByRole("button", { name: "同步状态 审核中模板" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "同步状态 登录验证码" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "提交审核 审核中模板" })).toBeNull();
    expect(screen.queryByRole("button", { name: /审核通过/ })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "提交审核 草稿模板" }));
    await waitFor(() => expect(api.calls).toContain("/api/sms/templates/t-draft/submit"));
    expect(api.initOf("/api/sms/templates/t-draft/submit").method).toBe("POST");

    fireEvent.click(screen.getByRole("button", { name: "同步状态 审核中模板" }));
    await waitFor(() => expect(api.calls).toContain("/api/sms/templates/t-sub/sync"));
    expect(api.initOf("/api/sms/templates/t-sub/sync").method).toBe("POST");
  });

  it("签名 tab：从阿里云同步调用 signatures/sync-remote；draft 提交对话框校验并调用 submit；submitted 行可同步状态", async () => {
    const draftSig = { ...SIGNATURE, id: "s-draft", name: "FDE2E", status: "draft" as const };
    const api = mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url === "/api/sms/groups/g-1/signatures") return json({ items: [SIGNATURE, draftSig] });
      if (url === "/api/sms/groups/g-1/signatures/sync-remote" && init.method === "POST") {
        return json({
          imported: 0,
          updated: 1,
          unchanged: 1,
          skipped: 0,
          items: [{ key: "Hive", name: "Hive", status: "approved", action: "updated" }],
        });
      }
      if (url === "/api/sms/signatures/s-draft/submit" && init.method === "POST") {
        return json({ signature: { ...draftSig, status: "submitted" } });
      }
      if (url === "/api/sms/signatures/s-1/sync" && init.method === "POST") {
        return json({ signature: { ...SIGNATURE, status: "approved" }, changed: true });
      }
      if (url.includes("/api/sms/messages")) return json({ items: [], total: 0, page: 1, pageSize: 20 });
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "签名" }));
    fireEvent.click(screen.getByRole("tab", { name: "签名" }));
    await screen.findByText("FDE2E");

    // 从阿里云同步签名
    fireEvent.click(screen.getByRole("button", { name: "从阿里云同步签名" }));
    await waitFor(() => expect(api.calls).toContain("/api/sms/groups/g-1/signatures/sync-remote"));

    // draft 行「提交审核」打开对话框，校验必填
    fireEvent.click(screen.getByRole("button", { name: "提交审核 FDE2E" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("提交签名审核")).toBeInTheDocument();
    // 空表单提交不调用接口
    fireEvent.click(within(dialog).getByRole("button", { name: "提交审核" }));
    await waitFor(() => expect(within(dialog).getByText("填写阿里云资质 id（正整数）")).toBeInTheDocument());
    expect(api.calls).not.toContain("/api/sms/signatures/s-draft/submit");

    fireEvent.change(within(dialog).getByLabelText("资质 id"), { target: { value: "12345" } });
    fireEvent.change(within(dialog).getByLabelText("签名来源（0–5）"), { target: { value: "1" } });
    fireEvent.change(within(dialog).getByLabelText("备注（可选，≤200 字）"), {
      target: { value: "官网签名" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "提交审核" }));
    await waitFor(() => expect(api.calls).toContain("/api/sms/signatures/s-draft/submit"));
    const body = JSON.parse(String(api.initOf("/api/sms/signatures/s-draft/submit").body ?? "{}"));
    expect(body).toEqual({ qualificationId: 12345, signSource: 1, remark: "官网签名" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    // submitted 行「同步状态」调用 sync
    expect(screen.getByRole("button", { name: "同步状态 Hive" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "同步状态 FDE2E" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "同步状态 Hive" }));
    await waitFor(() => expect(api.calls).toContain("/api/sms/signatures/s-1/sync"));
  });

  it("无 sms:write（仅 sms:read）：模板/签名 tab 不显示从阿里云同步、新建、提交审核、同步状态/删除", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithCaps(["sms:read"]));
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") {
        return json({ items: [{ ...TEMPLATE, status: "draft" as const }] });
      }
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url === "/api/sms/groups/g-1/signatures") return json({ items: [{ ...SIGNATURE, status: "draft" as const }] });
      if (url.includes("/api/sms/messages")) return json({ items: [], total: 0, page: 1, pageSize: 20 });
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    expect(screen.queryByRole("button", { name: /从阿里云同步/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /新建模板/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /提交审核/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /同步状态/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /删除 登录验证码/ })).toBeNull();
    fireEvent.mouseDown(screen.getByRole("tab", { name: "签名" }));
    fireEvent.click(screen.getByRole("tab", { name: "签名" }));
    await screen.findByText("Hive");
    expect(screen.queryByRole("button", { name: /从阿里云同步/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /登记签名/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /提交审核/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /同步状态/ })).toBeNull();
  });

  it("成员系统已删除：无成员 tab / 我的角色 / 审核通过 dialog 文案", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url === "/api/sms/groups/g-1/signatures") return json({ items: [SIGNATURE] });
      if (url.includes("/api/sms/messages")) return json({ items: [], total: 0, page: 1, pageSize: 20 });
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    expect(screen.queryByRole("tab", { name: /成员/ })).toBeNull();
    expect(screen.queryByText(/我的角色/)).toBeNull();
    expect(screen.queryByText(/审核通过模板/)).toBeNull();
  });

  it("P2-13：行操作带实体名 aria-label（通道/模板/签名）", async () => {
    const DRAFT_TEMPLATE = { ...TEMPLATE, id: "t-draft", name: "草稿模板", status: "draft" as const };
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE, DRAFT_TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) {
        return json({
          items: [
            {
              id: "s-1",
              groupId: "g-1",
              name: "Hive",
              provider: "aliyun",
              status: "draft",
              notes: "",
              createdAt: "2026-12-28T00:00:00.000Z",
              updatedAt: "2026-12-28T00:00:00.000Z",
            },
          ],
        });
      }
      if (url.includes("/api/sms/messages")) return json({ items: [], total: 0, page: 1, pageSize: 20 });
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("草稿模板");
    // 审核归阿里云：不再存在「审核通过」/「标记通过」；draft 行有「提交审核」，approved 行有「同步状态」
    expect(screen.queryByRole("button", { name: /审核通过/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /标记通过/ })).toBeNull();
    expect(await screen.findByRole("button", { name: "提交审核 草稿模板" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "同步状态 登录验证码" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "删除 登录验证码" })).toBeInTheDocument();

    fireEvent.mouseDown(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(screen.getByRole("tab", { name: "通道" }));
    expect(await screen.findByRole("button", { name: "测试 阿里云" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "编辑 阿里云" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "删除 阿里云" })).toBeInTheDocument();

    fireEvent.mouseDown(screen.getByRole("tab", { name: "签名" }));
    fireEvent.click(screen.getByRole("tab", { name: "签名" }));
    expect(await screen.findByRole("button", { name: "提交审核 Hive" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /标记通过/ })).toBeNull();
    expect(screen.getByRole("button", { name: "删除 Hive" })).toBeInTheDocument();
  });

describe("SmsPage · 对话框三段标准布局", () => {
  it("新建短信分组对话框为 split 三段：header 固定、DialogBody 唯一滚动、footer 固定", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url.startsWith("/api/sms/groups")) return json({ items: [], total: 0 });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />);
    await screen.findByText("还没有短信分组");
    fireEvent.click(screen.getByRole("button", { name: /新建分组/ }));
    const dialog = await screen.findByRole("dialog");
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

describe("SmsPage 记录页签 URL 直达（feat-hive-pagination-footer）", () => {
  it("?groupId=g-1&tab=messages&page=2 直开请求第 2 页、页脚范围与链接保留频道/页签", async () => {
    const message = {
      id: "m-url-1",
      groupId: "g-1",
      channelId: "c-1",
      signatureId: null,
      templateId: "t-1",
      provider: "aliyun",
      providerMessageId: "biz-9",
      providerRequestId: "req-9",
      toMasked: "139****9000",
      bodyMasked: "【Hive】验证码••••••",
      status: "delivered" as const,
      errorCode: null,
      errorMessage: null,
      requestId: "req-9",
      sentAt: null,
      deliveredAt: null,
      createdAt: "2026-12-28T00:00:00.000Z",
      updatedAt: "2026-12-28T00:00:00.000Z",
    };
    const api = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
      if (url.includes("/api/sms/messages")) {
        const parsed = new URL(url, "http://localhost");
        const page = Number(parsed.searchParams.get("page") ?? "1");
        return json({ items: [message], total: 45, page, pageSize: 20 });
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />, { route: "/sms?groupId=g-1&tab=messages&page=2" });
    expect(await screen.findByText("139****9000")).toBeInTheDocument();
    await waitFor(() =>
      expect(
        api.calls.some(
          (url) =>
            url.includes("/api/sms/messages") &&
            new URL(url, "http://localhost").searchParams.get("page") === "2",
        ),
      ).toBe(true),
    );
    const pagination = document.querySelector<HTMLElement>(
      '[data-slot="app-footer"] [data-slot="pagination-footer"]',
    );
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 21–40 条，共 45 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("第 1 页")).toHaveAttribute(
      "href",
      expect.stringContaining("tab=messages"),
    );
    expect(within(pagination!).getByLabelText("第 3 页")).toHaveAttribute(
      "href",
      expect.stringContaining("page=3"),
    );
  });

  it("记录页签错误态：列表失败时卸载页脚（无 app-footer / pagination-footer）", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithSms());
      if (url === "/api/sms/groups") return json({ items: [GROUP], total: 1 });
      if (url === "/api/sms/groups/g-1/templates") return json({ items: [TEMPLATE] });
      if (url === "/api/sms/groups/g-1/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/sms/groups/g-1/signatures")) return json({ items: [] });
      if (url.includes("/api/sms/messages")) {
        return json({ code: "E_INTERNAL", message: "发送记录服务异常" }, 500);
      }
      if (url.startsWith("/api/sms/usage")) {
        return json({
          summary: { total: 0, sent: 0, delivered: 0, failed: 0, deliveryFailed: 0, segments: 0 },
          items: [],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<SmsPage />, { route: "/sms?tab=messages" });
    expect(await screen.findByText("发送记录暂时无法加载")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });
});
