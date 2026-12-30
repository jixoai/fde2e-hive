// FDE2E Hive web —— 密码状态卡单测（真实 hooks：/me 生命周期 + 改密成功后的时间刷新 / 失败提示 / 提交中禁用）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";

import { PasswordStatusCard } from "@/components/blocks/password-status-card";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";

function fillAndSubmit() {
  fireEvent.change(screen.getByLabelText("当前密码"), { target: { value: "current-pass-123" } });
  fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "rotated-pass-456" } });
  fireEvent.change(screen.getByLabelText("确认新密码"), { target: { value: "rotated-pass-456" } });
  fireEvent.click(screen.getByRole("button", { name: "更新密码" }));
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("PasswordStatusCard（真实 useMe/useChangePassword）", () => {
  it("改密成功：显示「密码已更新」，并随重新拉取的 /me 更新「上次更新于」（不闪「—」）", async () => {
    let meCalls = 0;
    let passwordChanged = false;
    mountApi((url, init) => {
      if (url === "/api/auth/me") {
        meCalls += 1;
        const updatedAt = passwordChanged ? "2026-12-31T04:00:00.000Z" : "2026-11-02T00:00:00.000Z";
        const body = makeMe({ passwordUpdatedAt: updatedAt });
        return json(body);
      }
      if (url === "/api/auth/password" && init.method === "POST") {
        passwordChanged = true;
        return json({ ok: true, mustChangePassword: false });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });

    renderPage(<PasswordStatusCard />, { route: "/account/security" });
    expect(await screen.findByText(/上次更新于 2026-11-02/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /修改密码/ }));
    fillAndSubmit();

    expect(await screen.findByText("密码已更新")).toBeInTheDocument();
    expect(await screen.findByText(/上次更新于 2026-12-31/)).toBeInTheDocument();
    expect(screen.queryByText("上次更新于 —")).toBeNull();
    expect(meCalls).toBeGreaterThanOrEqual(2);

    /* 表单已收起，状态行保留新日期 */
    expect(screen.queryByLabelText("当前密码")).toBeNull();
  });

  it("已显示过时间戳后新 /me 返回 null：如实清空为「上次更新于 —」", async () => {
    let passwordChanged = false;
    mountApi((url, init) => {
      if (url === "/api/auth/me") {
        return json(makeMe({ passwordUpdatedAt: passwordChanged ? null : "2026-11-02T00:00:00.000Z" }));
      }
      if (url === "/api/auth/password" && init.method === "POST") {
        passwordChanged = true;
        return json({ ok: true, mustChangePassword: false });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });

    renderPage(<PasswordStatusCard />, { route: "/account/security" });
    expect(await screen.findByText(/上次更新于 2026-11-02/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /修改密码/ }));
    fillAndSubmit();

    expect(await screen.findByText("密码已更新")).toBeInTheDocument();
    expect(await screen.findByText("上次更新于 —")).toBeInTheDocument();
    expect(screen.queryByText(/上次更新于 2026-11-02/)).toBeNull();
  });

  it("POST /api/auth/password 返回 500 时展示「修改失败」警示且表单仍在", async () => {
    mountApi((url, init) => {
      if (url === "/api/auth/me") return json(makeMe({ passwordUpdatedAt: "2026-11-02T00:00:00.000Z" }));
      if (url === "/api/auth/password" && init.method === "POST") {
        return json({ code: "E_INTERNAL", message: "服务异常，请稍后重试" }, 500);
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });

    renderPage(<PasswordStatusCard />, { route: "/account/security" });
    await screen.findByText(/上次更新于 2026-11-02/);

    fireEvent.click(screen.getByRole("button", { name: /修改密码/ }));
    fillAndSubmit();

    expect(await screen.findByText("修改失败")).toBeInTheDocument();
    expect(screen.queryByText("密码已更新")).toBeNull();
    expect(screen.getByLabelText("当前密码")).toBeInTheDocument();
  });

  it("提交中「更新密码」「取消」按钮禁用（防重复提交）", async () => {
    const pending = { resolve: undefined as ((response: Response) => void) | undefined };
    mountApi((url, init) => {
      if (url === "/api/auth/me") return json(makeMe({ passwordUpdatedAt: "2026-11-02T00:00:00.000Z" }));
      if (url === "/api/auth/password" && init.method === "POST") {
        return new Promise<Response>((resolve) => {
          pending.resolve = resolve;
        }) as unknown as Response;
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });

    renderPage(<PasswordStatusCard />, { route: "/account/security" });
    await screen.findByText(/上次更新于 2026-11-02/);

    fireEvent.click(screen.getByRole("button", { name: /修改密码/ }));
    fillAndSubmit();

    await waitFor(() => expect(screen.getByRole("button", { name: /更新密码/ })).toBeDisabled());
    expect(screen.getByRole("button", { name: "取消" })).toBeDisabled();

    pending.resolve?.(json({ ok: true, mustChangePassword: false }));
    await waitFor(() => expect(screen.getByText("密码已更新")).toBeInTheDocument());
  });
});
