// FDE2E Hive web —— 短信服务 `/sms` 页单测（能力门 / 空态 / 分组与发送 / 掩码与权限态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import type { SmsGroup } from "@/lib/sms-api";
import { SmsPage } from "@/routes/sms-page";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const GROUP: SmsGroup = {
  id: "g-1",
  slug: "ops",
  name: "运营短信",
  description: "运营组",
  status: "active",
  memberCount: 1,
  channelCount: 1,
  signatureCount: 1,
  templateCount: 1,
  myRole: "manager",
  canSend: true,
  canWrite: true,
  canManage: true,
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
    region: "cn-hangzhou",
    accessKeyIdMask: "AKID••••7890",
    status: "active" as const,
  },
  {
    id: "ram-2",
    name: "备用账号",
    description: "灰度",
    region: "cn-shanghai",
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
    { capability: "sms:read", source: "group", expiresAt: null },
    { capability: "sms:send", source: "group", expiresAt: null },
    { capability: "sms:write", source: "group", expiresAt: null },
    { capability: "sms:admin", source: "admin", expiresAt: null },
  ];
  return me;
}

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
    expect(await screen.findByText("还没有短信分组（频道）")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /新建短信分组/ })).toBeInTheDocument();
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

    // Switch to the second group and open the send dialog again: the old
    // template/params/phone must be reset (and the template must belong to g-2).
    fireEvent.click(screen.getByRole("button", { name: /营销短信/ }));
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
    renderPage(<SmsPage />);
    await screen.findByText("【Hive】您的验证码是{{code}}，5分钟内有效。");
    fireEvent.mouseDown(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(screen.getByRole("tab", { name: "通道" }));
    fireEvent.click(await screen.findByRole("button", { name: /新建通道/ }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText(/请先在 阿里云 RAM 管理 登记账户/)).toBeInTheDocument();
    expect(within(dialog).queryByRole("link", { name: /阿里云 RAM 管理/ })).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});