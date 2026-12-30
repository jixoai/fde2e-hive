// FDE2E Hive web —— 通行密钥管理卡单测
// 覆盖五态：加载 / 不支持 / 出错 / 空 / 成功；添加、内联重命名、AlertDialog 删除。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useState } from "react";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { toast } from "sonner";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const hooks = vi.hoisted(() => ({
  useWebAuthnCredentials: vi.fn(),
  useWebAuthnRegisterBegin: vi.fn(),
  useWebAuthnRegisterFinish: vi.fn(),
  useWebAuthnCredentialRename: vi.fn(),
  useWebAuthnCredentialRemove: vi.fn(),
}));

const browser = vi.hoisted(() => ({
  detectPasskeySupport: vi.fn(),
  createAttestationCredential: vi.fn(),
}));

vi.mock("@/lib/hooks", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/hooks")>();
  return {
    ...actual,
    useWebAuthnCredentials: hooks.useWebAuthnCredentials,
    useWebAuthnRegisterBegin: hooks.useWebAuthnRegisterBegin,
    useWebAuthnRegisterFinish: hooks.useWebAuthnRegisterFinish,
    useWebAuthnCredentialRename: hooks.useWebAuthnCredentialRename,
    useWebAuthnCredentialRemove: hooks.useWebAuthnCredentialRemove,
  };
});

vi.mock("@/lib/webauthn-browser", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/webauthn-browser")>();
  return {
    ...actual,
    detectPasskeySupport: browser.detectPasskeySupport,
    createAttestationCredential: browser.createAttestationCredential,
  };
});

import { PasskeyManager } from "@/components/blocks/passkey-manager";
import { ApiError } from "@/lib/api";
import { PasskeyUserCancelledError } from "@/lib/webauthn-browser";
import { renderPage } from "@/test/list-harness";

const credential = {
  id: "00000000-0000-0000-0000-000000000001",
  name: "我的 MacBook",
  createdAt: "2026-12-01T03:04:00.000Z",
  transports: ["internal", "hybrid"],
  backupEligible: true,
  backupState: true,
  credentialIdPrefix: "AbCdEfGhIjKl",
};

let registerBegin: ReturnType<typeof vi.fn>;
let registerFinish: ReturnType<typeof vi.fn>;
let rename: ReturnType<typeof vi.fn>;
let remove: ReturnType<typeof vi.fn>;

function mockCredentialsState(overrides: Record<string, unknown> = {}) {
  hooks.useWebAuthnCredentials.mockReturnValue({
    isPending: false,
    isError: false,
    data: { items: [] },
    refetch: vi.fn(),
    error: null,
    ...overrides,
  });
}

beforeEach(() => {
  hooks.useWebAuthnCredentials.mockReset();
  hooks.useWebAuthnRegisterBegin.mockReset();
  hooks.useWebAuthnRegisterFinish.mockReset();
  hooks.useWebAuthnCredentialRename.mockReset();
  hooks.useWebAuthnCredentialRemove.mockReset();
  browser.detectPasskeySupport.mockReset();
  browser.createAttestationCredential.mockReset();
  vi.mocked(toast.success).mockReset();

  registerBegin = vi.fn().mockResolvedValue({ ceremonyId: "c-1", options: { challenge: "AQID" } });
  registerFinish = vi.fn().mockResolvedValue(credential);
  rename = vi.fn().mockResolvedValue(credential);
  remove = vi.fn().mockResolvedValue({ ok: true });
  hooks.useWebAuthnRegisterBegin.mockReturnValue({ mutateAsync: registerBegin, isPending: false });
  hooks.useWebAuthnRegisterFinish.mockReturnValue({ mutateAsync: registerFinish, isPending: false });
  hooks.useWebAuthnCredentialRename.mockReturnValue({ mutateAsync: rename, isPending: false });
  hooks.useWebAuthnCredentialRemove.mockReturnValue({ mutateAsync: remove, isPending: false });
  browser.detectPasskeySupport.mockReturnValue({ supported: true });
  mockCredentialsState();
});

describe("PasskeyManager 五态", () => {
  it("加载态显示骨架", () => {
    mockCredentialsState({ isPending: true, data: undefined });
    renderPage(<PasskeyManager />, { route: "/account" });
    const busy = document.querySelector('[aria-busy="true"]');
    expect(busy).not.toBeNull();
  });

  it("不支持时禁用添加并说明原因", () => {
    browser.detectPasskeySupport.mockReturnValue({
      supported: false,
      reason: "当前浏览器不支持通行密钥（WebAuthn）",
    });
    renderPage(<PasskeyManager />, { route: "/account" });
    expect(screen.getByText("当前环境不支持通行密钥")).toBeInTheDocument();
    expect(screen.getByText("当前浏览器不支持通行密钥（WebAuthn）")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /添加通行密钥/ })).not.toBeInTheDocument();
  });

  it("出错态展示错误与重试", () => {
    const refetch = vi.fn();
    mockCredentialsState({
      isError: true,
      data: undefined,
      error: new ApiError(500, "E_INTERNAL", "加载通行密钥失败"),
      refetch,
    });
    renderPage(<PasskeyManager />, { route: "/account" });
    expect(screen.getByText("通行密钥列表加载失败")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(refetch).toHaveBeenCalledTimes(1);
  });

  it("空态给出引导", () => {
    renderPage(<PasskeyManager />, { route: "/account" });
    expect(screen.getByText("还没有通行密钥")).toBeInTheDocument();
  });

  it("成功态展示列表：名称/创建/最近使用/备份徽标/前缀", () => {
    mockCredentialsState({ data: { items: [credential] } });
    renderPage(<PasskeyManager />, { route: "/account" });
    expect(screen.getByText("我的 MacBook")).toBeInTheDocument();
    expect(screen.getByText("已备份")).toBeInTheDocument();
    expect(screen.getByText("从未使用")).toBeInTheDocument();
    expect(screen.getByText(/前缀 AbCdEfGhIjKl/)).toBeInTheDocument();
    expect(screen.getByText(/传输方式 设备内置 \/ 跨设备（手机）/)).toBeInTheDocument();
  });

  it("从未使用与最近使用区分渲染", () => {
    mockCredentialsState({
      data: { items: [{ ...credential, lastUsedAt: new Date().toISOString() }] },
    });
    renderPage(<PasskeyManager />, { route: "/account" });
    expect(screen.queryByText("从未使用")).not.toBeInTheDocument();
    expect(screen.getByText(/最近使用/)).toBeInTheDocument();
  });
});

describe("PasskeyManager 动作", () => {
  it("空态：「添加通行密钥」按钮展开名称输入表单", () => {
    renderPage(<PasskeyManager />, { route: "/account" });
    expect(screen.queryByLabelText("新通行密钥名称（可选）")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /添加通行密钥/ }));
    expect(screen.getByLabelText("新通行密钥名称（可选）")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "开始添加" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "取消" })).toBeInTheDocument();
    expect(registerBegin).not.toHaveBeenCalled();
  });

  it("添加通行密钥：点添加展开 → 填名 → 开始添加（begin → create → finish）", async () => {
    browser.createAttestationCredential.mockResolvedValue({ id: "new-cred" });
    renderPage(<PasskeyManager />, { route: "/account" });

    expect(screen.queryByLabelText("新通行密钥名称（可选）")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /添加通行密钥/ }));
    fireEvent.change(screen.getByLabelText("新通行密钥名称（可选）"), {
      target: { value: "  办公室 YubiKey  " },
    });
    fireEvent.click(screen.getByRole("button", { name: "开始添加" }));

    await waitFor(() => expect(registerFinish).toHaveBeenCalledTimes(1));
    expect(registerBegin).toHaveBeenCalledWith();
    expect(browser.createAttestationCredential).toHaveBeenCalledWith({ challenge: "AQID" });
    expect(registerFinish).toHaveBeenCalledWith({
      ceremonyId: "c-1",
      credential: { id: "new-cred" },
      name: "办公室 YubiKey",
    });
    expect(toast.success).toHaveBeenCalledWith("已添加通行密钥");
    await waitFor(() =>
      expect(screen.queryByLabelText("新通行密钥名称（可选）")).not.toBeInTheDocument(),
    );
  });

  it("取消收起表单不发请求", () => {
    renderPage(<PasskeyManager />, { route: "/account" });
    fireEvent.click(screen.getByRole("button", { name: /添加通行密钥/ }));
    const input = screen.getByLabelText("新通行密钥名称（可选）");
    fireEvent.change(input, { target: { value: "办公室 YubiKey" } });
    fireEvent.click(screen.getByRole("button", { name: "取消" }));

    expect(screen.queryByLabelText("新通行密钥名称（可选）")).not.toBeInTheDocument();
    expect(registerBegin).not.toHaveBeenCalled();
    expect(registerFinish).not.toHaveBeenCalled();
    /* 收起后空态添加按钮回到原位 */
    expect(screen.getByRole("button", { name: /添加通行密钥/ })).toBeInTheDocument();
  });

  it("添加取消时给可读提示", async () => {
    browser.createAttestationCredential.mockRejectedValue(new PasskeyUserCancelledError());
    renderPage(<PasskeyManager />, { route: "/account" });

    fireEvent.click(screen.getByRole("button", { name: /添加通行密钥/ }));
    fireEvent.click(screen.getByRole("button", { name: "开始添加" }));

    await waitFor(() => expect(screen.getByText("已取消添加通行密钥")).toBeInTheDocument());
    expect(registerFinish).not.toHaveBeenCalled();
  });

  it("展开中：按 Escape 若注册未在进行则收起", () => {
    renderPage(<PasskeyManager />, { route: "/account" });
    fireEvent.click(screen.getByRole("button", { name: /添加通行密钥/ }));
    const input = screen.getByLabelText("新通行密钥名称（可选）");
    fireEvent.keyDown(input, { key: "Escape" });
    expect(screen.queryByLabelText("新通行密钥名称（可选）")).not.toBeInTheDocument();
  });

  it("注册进行中：按 Escape 不收起添加表单（与禁用的取消按钮一致，防竞态）", async () => {
    const pending = { resolve: undefined as ((value: { ceremonyId: string; options: Record<string, unknown> }) => void) | undefined };
    const beginCalls: unknown[][] = [];
    /* 模拟 react-query 的 isPending：mutateAsync 开始后组件重渲染为 pending。 */
    hooks.useWebAuthnRegisterBegin.mockImplementation(() => {
      const [isPending, setPending] = useState(false);
      return {
        isPending,
        mutateAsync: (...args: unknown[]) => {
          beginCalls.push(args);
          setPending(true);
          return new Promise((resolve) => {
            pending.resolve = resolve;
          });
        },
      };
    });
    browser.createAttestationCredential.mockResolvedValue({ id: "new-cred" });
    renderPage(<PasskeyManager />, { route: "/account" });

    fireEvent.click(screen.getByRole("button", { name: /添加通行密钥/ }));
    const input = screen.getByLabelText("新通行密钥名称（可选）");
    fireEvent.change(input, { target: { value: "办公室 YubiKey" } });
    fireEvent.click(screen.getByRole("button", { name: "开始添加" }));

    /* 注册请求挂起：取消按钮禁用、Escape 也不收起表单 */
    await waitFor(() => expect(screen.getByRole("button", { name: "取消" })).toBeDisabled());
    fireEvent.keyDown(input, { key: "Escape" });
    expect(screen.getByLabelText("新通行密钥名称（可选）")).toBeInTheDocument();
    expect(beginCalls).toHaveLength(1);
    expect(screen.getByRole("button", { name: /开始添加/ })).toBeDisabled();

    pending.resolve?.({ ceremonyId: "c-1", options: { challenge: "AQID" } });
    await waitFor(() => expect(registerFinish).toHaveBeenCalledTimes(1));
  });

  it("已有凭据时头部提供「添加通行密钥」入口，展开后仅表单可见", async () => {
    mockCredentialsState({ data: { items: [credential] } });
    renderPage(<PasskeyManager />, { route: "/account" });

    const addButton = screen.getByRole("button", { name: /添加通行密钥/ });
    expect(addButton).toBeInTheDocument();
    expect(screen.queryByLabelText("新通行密钥名称（可选）")).not.toBeInTheDocument();
    fireEvent.click(addButton);
    expect(screen.getByLabelText("新通行密钥名称（可选）")).toBeInTheDocument();
    /* 展开中只剩表单，不对同名的添加按钮形成双入口 */
    expect(screen.queryByRole("button", { name: "添加通行密钥" })).not.toBeInTheDocument();
  });

  it("内联重命名：保存调用 rename；空名拦截", async () => {
    mockCredentialsState({ data: { items: [credential] } });
    renderPage(<PasskeyManager />, { route: "/account" });

    fireEvent.click(screen.getByRole("button", { name: "重命名 我的 MacBook" }));
    const input = screen.getByLabelText("重命名 我的 MacBook");

    // 空名：提示且不请求
    fireEvent.change(input, { target: { value: "   " } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    expect(rename).not.toHaveBeenCalled();
    expect(screen.getByText("名称不能为空")).toBeInTheDocument();

    // 正常保存
    fireEvent.change(input, { target: { value: "家里的 MacBook" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() =>
      expect(rename).toHaveBeenCalledWith({ id: credential.id, name: "家里的 MacBook" }),
    );
    expect(toast.success).toHaveBeenCalledWith("已重命名通行密钥");
  });

  it("删除需 AlertDialog 确认，取消不调用", async () => {
    mockCredentialsState({ data: { items: [credential] } });
    renderPage(<PasskeyManager />, { route: "/account" });

    fireEvent.click(screen.getByRole("button", { name: "删除 我的 MacBook" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("删除通行密钥？")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(remove).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "删除 我的 MacBook" }));
    const confirmDialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "删除" }));
    await waitFor(() => expect(remove).toHaveBeenCalledWith(credential.id));
    expect(toast.success).toHaveBeenCalledWith("已删除「我的 MacBook」");
  });
});
