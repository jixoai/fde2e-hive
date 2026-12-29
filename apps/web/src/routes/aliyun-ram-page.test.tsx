// FDE2E Hive web —— 阿里云 RAM 管理页单测（无权限 / 空态 / 列表成功 / 新建提交体 / 密钥不回显）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import { RequireAdmin } from "@/routes/guards";
import { AliyunRamPage } from "@/routes/aliyun-ram-page";
import type { AliyunRamAccount } from "@/lib/aliyun-ram-api";
import { json, makeMe, mountApi, mountMobileViewport, renderPage, resetViewport } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const ACCOUNT: AliyunRamAccount = {
  id: "ram-1",
  name: "短信主账号",
  description: "运营与通知短信共用",
  accessKeyIdMask: "LTAI••••••••7X2Q",
  secretsConfigured: true,
  region: "cn-hangzhou",
  endpoint: "https://dysmsapi.aliyuncs.com/",
  status: "active",
  channelCount: 2,
  lastCheckedAt: "2026-12-28T08:00:00.000Z",
  lastCheckOk: true,
  createdAt: "2026-12-20T08:00:00.000Z",
  updatedAt: "2026-12-28T08:00:00.000Z",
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

  it("空态：引导式空态 + 新增入口", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts") return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AliyunRamPage />);
    expect(await screen.findByText("还没有登记阿里云 RAM 账户")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /新增账户/ }).length).toBeGreaterThan(0);
  });

  it("列表成功：显示名称/区域/Endpoint/掩码/状态/绑定通道数/最近检测，不含明文密钥", async () => {
    let tested = false;
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts") return json({ items: [ACCOUNT] });
      if (url === "/api/aliyun-ram/accounts/ram-1/test" && init.method === "POST") {
        tested = true;
        return json({ ok: true, provider: "aliyun", latencyMs: 37, checkedAt: "2026-12-28T09:00:00.000Z" });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<AliyunRamPage />);

    expect(await screen.findByText("短信主账号")).toBeInTheDocument();
    expect(screen.getByText("运营与通知短信共用")).toBeInTheDocument();
    expect(screen.getByText("cn-hangzhou")).toBeInTheDocument();
    expect(screen.getByText("https://dysmsapi.aliyuncs.com/")).toBeInTheDocument();
    expect(screen.getByText("LTAI••••••••7X2Q")).toBeInTheDocument();
    expect(screen.getByText("启用")).toBeInTheDocument();
    expect(screen.getByText("成功")).toBeInTheDocument();
    expect(document.body.textContent ?? "").not.toContain("accessKeySecret");

    fireEvent.click(screen.getByRole("button", { name: /测试/ }));
    await waitFor(() => expect(tested).toBe(true));
    const { toast } = await import("sonner");
    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith(expect.stringContaining("37 ms")),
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
    await screen.findByText("还没有登记阿里云 RAM 账户");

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
      region: "cn-hangzhou",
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
    expect(await screen.findByText("短信主账号")).toBeInTheDocument();
  });

  it("删除：确认后 DELETE /api/aliyun-ram/accounts/{id}", async () => {
    let deleted = "";
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/aliyun-ram/accounts") return json({ items: [ACCOUNT] });
      if (url === "/api/aliyun-ram/accounts/ram-1" && init.method === "DELETE") {
        deleted = url;
        return json({ ok: true });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<AliyunRamPage />);
    await screen.findByText("短信主账号");
    fireEvent.click(screen.getByRole("button", { name: /删除/ }));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: /删除账户/ }));
    await waitFor(() => expect(deleted).toBe("/api/aliyun-ram/accounts/ram-1"));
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
      expect(await screen.findByText("短信主账号")).toBeInTheDocument();
      expect(document.querySelector('[role="listitem"]')).toBeTruthy();
    } finally {
      resetViewport();
      vi.unstubAllGlobals();
    }
  });

  it("编辑：留空 AccessKey 保持不变（PATCH 不含密钥字段）；仅填一个则校验失败", async () => {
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
    await screen.findByText("短信主账号");

    fireEvent.click(screen.getByRole("button", { name: /编辑/ }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "改名后" } });
    // 只填 AccessKeyId 不成对 → 提交被禁用
    fireEvent.change(within(dialog).getByLabelText("AccessKeyId"), {
      target: { value: "LTAI-new-only" },
    });
    expect(within(dialog).getByText("AccessKeyId 与 AccessKeySecret 必须同时提供")).toBeInTheDocument();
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
      region: "cn-hangzhou",
      endpoint: "https://dysmsapi.aliyuncs.com/",
      status: "active",
    });
    expect(putBody).not.toHaveProperty("accessKeyId");
    expect(putBody).not.toHaveProperty("accessKeySecret");
  });
});
