// FDE2E Hive web —— 阿里云 RAM 凭据池页单测
// 覆盖：无权限 RequireAdmin / 空态 / 列表成功与使用情况回链 / 删除保护 / 新建提交体 /
// 编辑留空不变密钥与仅填一个校验失败 / 加载与错误重试 / 删除 / 移动端卡片。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import { RamAdminDenied } from "@/routes/guards";
import { RequireAdmin } from "@/routes/guards";
import { AliyunRamPage } from "@/routes/aliyun-ram-page";
import type { AliyunRamAccount } from "@/lib/aliyun-ram-api";
import { json, makeMe, mountApi, mountMobileViewport, renderPage, resetViewport } from "@/test/list-harness";
import { splitDialogSummary } from "@/test/dialog-layout";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const ACCOUNT: AliyunRamAccount = {
  id: "ram-1",
  name: "短信主账号",
  description: "运营与通知短信共用",
  accessKeyIdMask: "LTAI••••••••7X2Q",
  secretsConfigured: true,
  status: "active",
  usedBy: [
    { service: "sms", resource: "channel", count: 2 },
    { service: "domain", resource: "channel", count: 1 },
  ],
  usageCount: 3,
  lastCheckedAt: "2026-12-28T08:00:00.000Z",
  lastCheckOk: true,
  createdAt: "2026-12-20T08:00:00.000Z",
  updatedAt: "2026-12-28T08:00:00.000Z",
};

const UNBOUND: AliyunRamAccount = {
  ...ACCOUNT,
  id: "ram-2",
  name: "备用账号",
  description: "灰度与灾备",
  accessKeyIdMask: "LTAI••••••••3K9P",
  usedBy: [],
  usageCount: 0,
  status: "disabled",
  lastCheckedAt: "2026-12-27T03:00:00.000Z",
  lastCheckOk: false,
};

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("AliyunRamPage", () => {
  it("非 admin 经 RequireAdmin 拦截：提示需要管理员权限且不请求管理接口", async () => {
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe());
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(
      <RequireAdmin>
        <AliyunRamPage />
      </RequireAdmin>,
    );
    expect(await screen.findByText("需要管理员权限")).toBeInTheDocument();
    expect(calls.calls.some((url) => url.startsWith("/api/aliyun-ram/"))).toBe(false);
  });

  it("RAM 专用权限态：仅管理员可查看 RAM 账户 + 前往短信服务，且不请求管理接口", async () => {
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe());
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(
      <RequireAdmin variant="inline" denied={<RamAdminDenied />}>
        <AliyunRamPage />
      </RequireAdmin>,
    );
    expect(await screen.findByText("仅管理员可查看 RAM 账户")).toBeInTheDocument();
    expect(
      screen.getByText("此页面需要管理员权限；请联系管理员配置，或前往仍可访问的短信服务。"),
    ).toBeInTheDocument();
    const action = screen.getByRole("button", { name: "前往短信服务" });
    expect(action).toHaveAttribute("href", "/sms");
    expect(calls.calls.some((url) => url.startsWith("/api/aliyun-ram/"))).toBe(false);
  });

  it("空态：引导式空态 + 新增入口 + 前往短信服务", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts") return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AliyunRamPage />);
    expect(await screen.findByText("还没有 RAM 账户")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /新增账户/ }).length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "前往短信服务" })).toHaveAttribute("href", "/sms");
  });

  it("列表成功：显示名称/描述/掩码/状态/使用情况/最近检测/服务绑定与最近测试，不含明文密钥", async () => {
    let tested = false;
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts") return json({ items: [ACCOUNT] });
      if (url === "/api/aliyun-ram/accounts/ram-1/test" && init.method === "POST") {
        tested = true;
        return json({ ok: true, provider: "aliyun-sts", latencyMs: 37, checkedAt: "2026-12-28T09:00:00.000Z" });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<AliyunRamPage />);

    await screen.findByText("运营与通知短信共用");
    const table = screen.getByRole("table");
    expect(within(table).getByText("短信主账号")).toBeInTheDocument();
    expect(within(table).getByText("运营与通知短信共用")).toBeInTheDocument();
    expect(within(table).getByText("LTAI••••••••7X2Q")).toBeInTheDocument();
    expect(within(table).getByText("启用")).toBeInTheDocument();
    expect(within(table).getByText("凭据有效")).toBeInTheDocument();
    expect(document.body.textContent ?? "").not.toContain("accessKeySecret");

    // 使用情况聚合回链：短信通道 → /sms，域名通道 → /domains
    const smsLink = within(table).getByRole("link", { name: /短信通道 2/ });
    expect(smsLink).toHaveAttribute("href", "/sms");
    const domainLink = within(table).getByRole("link", { name: /域名通道 1/ });
    expect(domainLink).toHaveAttribute("href", "/domains");

    // 页头元信息
    expect(screen.getByText("1 个账户 · 启用 1 · 已停用 0 · 已绑定 1")).toBeInTheDocument();

    // 右侧聚合卡：服务绑定（各一句话通道数 + 查看 →）与最近凭据测试
    expect(screen.getByText("服务绑定")).toBeInTheDocument();
    expect(screen.getAllByText("短信主账号").length).toBeGreaterThanOrEqual(2);
    expect(screen.getAllByText("2 个通道").length).toBeGreaterThan(0);
    expect(screen.getByText("最近凭据测试")).toBeInTheDocument();
    expect(screen.getByText("STS GetCallerIdentity")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "查看短信服务" })).toHaveAttribute("href", "/sms");
    expect(screen.getByRole("button", { name: "查看域名管理" })).toHaveAttribute("href", "/domains");

    expect(within(table).getByRole("button", { name: "测试 短信主账号" })).toBeInTheDocument();
    expect(within(table).getByRole("button", { name: "编辑 短信主账号" })).toBeInTheDocument();
    expect(within(table).getByRole("button", { name: "删除 短信主账号" })).toBeInTheDocument();
    fireEvent.click(within(table).getByRole("button", { name: "测试 短信主账号" }));
    await waitFor(() => expect(tested).toBe(true));
    const { toast } = await import("sonner");
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith("凭据有效（aliyun-sts，37 ms）"),
    );
  });

  it("新建提交体：POST /api/aliyun-ram/accounts 含字段齐全，关闭后不回显明文密钥", async () => {
    let posted: Record<string, unknown> | null = null;
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts" && (init.method ?? "GET") === "GET") {
        return json({ items: [] });
      }
      if (url === "/api/aliyun-ram/accounts" && init.method === "POST") {
        posted = JSON.parse(String(init.body ?? "{}"));
        return json({ account: ACCOUNT }, 201);
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<AliyunRamPage />);
    await screen.findByText("还没有 RAM 账户");

    fireEvent.click(screen.getAllByRole("button", { name: /新增账户/ })[0]!);
    const dialog = await screen.findByRole("dialog");

    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "生产短信" } });
    fireEvent.change(within(dialog).getByLabelText("描述（可选）"), {
      target: { value: "主账号" },
    });
    fireEvent.change(within(dialog).getByLabelText("AccessKeyId"), {
      target: { value: "LTAI5tPlainAccessKeyId" },
    });
    fireEvent.change(within(dialog).getByLabelText("AccessKeySecret"), {
      target: { value: "super-secret-value-0001" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建账户" }));

    await waitFor(() => expect(posted).not.toBeNull());
    expect(posted).toEqual({
      name: "生产短信",
      description: "主账号",
      accessKeyId: "LTAI5tPlainAccessKeyId",
      accessKeySecret: "super-secret-value-0001",
      status: "active",
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.body.textContent ?? "").not.toContain("super-secret-value-0001");
    expect(document.body.textContent ?? "").not.toContain("LTAI5tPlainAccessKeyId");
  });

  it("加载态显示骨架、错误态可重试", async () => {
    let calls = 0;
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts") {
        calls += 1;
        if (calls === 1) return json({ code: "E_INTERNAL", message: "服务暂时不可用" }, 500);
        return json({ items: [ACCOUNT] });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AliyunRamPage />);
    expect(await screen.findByText("阿里云 RAM 账户列表暂时无法加载")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /重试/ }));
    expect((await screen.findAllByText("短信主账号")).length).toBeGreaterThan(0);
  });

  it("删除：未绑定账户确认后 DELETE /api/aliyun-ram/accounts/{id}", async () => {
    let deleted = "";
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts") return json({ items: [UNBOUND] });
      if (url === "/api/aliyun-ram/accounts/ram-2" && init.method === "DELETE") {
        deleted = url;
        return json({ ok: true });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<AliyunRamPage />);
    await screen.findAllByText("备用账号");
    fireEvent.click(screen.getByRole("button", { name: /删除/ }));
    const confirm = await screen.findByRole("alertdialog");
    const confirmButton = within(confirm).getByRole("button", { name: /删除账户/ });
    expect(confirmButton).toBeEnabled();
    fireEvent.click(confirmButton);
    await waitFor(() => expect(deleted).toBe("/api/aliyun-ram/accounts/ram-2"));
  });

  it("删除保护：仍被绑定的账户展示绑定原因并禁用删除按钮", async () => {
    let deleted = false;
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts") return json({ items: [ACCOUNT] });
      if (url === "/api/aliyun-ram/accounts/ram-1" && init.method === "DELETE") {
        deleted = true;
        return json({ ok: true });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<AliyunRamPage />);
    await screen.findAllByText("短信主账号");
    fireEvent.click(screen.getByRole("button", { name: /删除/ }));
    const confirm = await screen.findByRole("alertdialog");
    expect(within(confirm).getByText(/仍有服务绑定该阿里云 RAM 账户（短信通道 2 · 域名通道 1）/)).toBeInTheDocument();
    const confirmButton = within(confirm).getByRole("button", { name: /删除账户/ });
    expect(confirmButton).toBeDisabled();
    fireEvent.click(confirmButton);
    expect(deleted).toBe(false);
  });

  it("移动端（<1024）：渲染卡片列表与新增入口", async () => {
    mountMobileViewport();
    try {
      mountApi((url) => {
        if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
        if (url === "/api/aliyun-ram/accounts") return json({ items: [ACCOUNT] });
        throw new Error(`unexpected request: ${url}`);
      });
      renderPage(<AliyunRamPage />);
      expect((await screen.findAllByText("短信主账号")).length).toBeGreaterThan(0);
      expect(document.querySelector('[role="listitem"]')).toBeTruthy();
      expect(screen.getByRole("link", { name: /短信通道 2/ })).toHaveAttribute("href", "/sms");
    } finally {
      resetViewport();
      vi.unstubAllGlobals();
    }
  });

  it("编辑：更换 AccessKey 折叠；留空保持不变（PATCH 不含密钥字段）；仅填一个则校验失败", async () => {
    let putBody: Record<string, unknown> | null = null;
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts" && (init.method ?? "GET") === "GET") {
        return json({ items: [ACCOUNT] });
      }
      if (url === "/api/aliyun-ram/accounts/ram-1" && init.method === "PUT") {
        putBody = JSON.parse(String(init.body ?? "{}"));
        return json({ account: { ...ACCOUNT, name: "改名后" } });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<AliyunRamPage />);
    await screen.findAllByText("短信主账号");

    fireEvent.click(screen.getByRole("button", { name: /编辑/ }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "改名后" } });

    // 编辑时 AccessKey 区域默认折叠；展开后才渲染字段
    expect(within(dialog).queryByLabelText("AccessKeyId")).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: /更换 AccessKey/ }));
    expect(within(dialog).getByRole("button", { name: /更换 AccessKey/ })).toHaveAttribute(
      "aria-expanded",
      "true",
    );

    // 只填 AccessKeyId 不成对 → 提交被禁用
    fireEvent.change(within(dialog).getByLabelText("AccessKeyId"), {
      target: { value: "LTAI-new-only" },
    });
    expect(
      within(dialog).getByText("AccessKeyId 与 AccessKeySecret 必须同时提供"),
    ).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "保存修改" })).toBeDisabled();

    fireEvent.change(within(dialog).getByLabelText("AccessKeyId"), { target: { value: "" } });
    await waitFor(() =>
      expect(within(dialog).getByRole("button", { name: "保存修改" })).toBeEnabled(),
    );
    fireEvent.click(within(dialog).getByRole("button", { name: "保存修改" }));

    await waitFor(() => expect(putBody).not.toBeNull());
    expect(putBody).toEqual({
      name: "改名后",
      description: "运营与通知短信共用",
      status: "active",
    });
    expect(putBody).not.toHaveProperty("accessKeyId");
    expect(putBody).not.toHaveProperty("accessKeySecret");
  });

  it("加载态骨架带 status/aria-busy 语义", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts") return new Promise<Response>(() => undefined) as unknown as Response;
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AliyunRamPage />);
    await screen.findByText("凭据池");
    const status = screen.getByText("凭据池").closest('[role="status"]') as HTMLElement;
    expect(status).toHaveAttribute("aria-busy", "true");
  });
});

describe("AliyunRamPage · 新增 RAM 账户对话框三段标准布局", () => {
  it("新增账户对话框为 split 三段：header 固定、DialogBody 唯一滚动、footer 固定无负 margin", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts") return json({ items: [ACCOUNT] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AliyunRamPage />);
    expect(await screen.findByText("运营与通知短信共用")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /新增账户/ })[0]!);
    const dialog = await screen.findByRole("dialog", { name: /新增 RAM 账户/ });
    const info = splitDialogSummary(dialog);
    expect(info.allOk).toBe(true);
    /* 390 触控：页脚按钮与关闭钮 44px 类。 */
    const cancel = within(dialog).getByRole("button", { name: "取消" });
    expect(cancel.className).toContain("max-md:h-11");
    const create = within(dialog).getByRole("button", { name: "创建账户" });
    expect(create.className).toContain("pointer-coarse:h-11");
  });
});
