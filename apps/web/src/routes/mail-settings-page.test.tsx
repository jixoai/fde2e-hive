import { describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import type { Mailbox } from "@/lib/api";
import { MailSettingsPage } from "@/routes/mail-settings-page";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";
import { toast } from "sonner";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

function makeMailbox(overrides: Partial<Mailbox> = {}): Mailbox {
  return {
    id: "mb-1",
    address: "alice@fde2e.com",
    localPart: "alice",
    domain: "fde2e.com",
    ownerType: "account",
    ownerAccountId: "u-self",
    ownerUsername: "alice",
    ownerDisplayName: "Alice",
    displayName: "Alice",
    status: "active",
    quotaBytes: 512 * 1024 * 1024,
    usedBytes: 12 * 1024 * 1024,
    passwordSetAt: "2026-12-01T08:00:00.000Z",
    createdAt: "2026-12-01T07:00:00.000Z",
    webmailUrl: "https://mail.fde2e.com",
    client: {
      imapHost: "mail.fde2e.com",
      imapPort: 993,
      imapSecure: true,
      smtpHost: "mail.fde2e.com",
      smtpPort: 465,
      smtpSecure: true,
      submissionPort: 587,
      username: "alice@fde2e.com",
    },
    aliases: [{ id: "alias-1", address: "hello@fde2e.com", status: "active", createdAt: "2026-12-01T07:00:00.000Z" }],
    ...overrides,
  };
}

function meWithMailCapability() {
  const me = makeMe();
  me.capabilities = [{ capability: "mail.basic", source: "manual", expiresAt: null }];
  return me;
}

describe("MailPage", () => {
  it("成功态：地址、状态、客户端参数、webmail 与别名", async () => {
    mountApi((url) => {
      if (url === "/api/auth/me") return json(meWithMailCapability());
      if (url === "/api/mail/me") return json(makeMailbox());
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<MailSettingsPage />, { route: "/mail/settings" });

    expect((await screen.findAllByText("alice@fde2e.com")).length).toBeGreaterThan(0);
    expect(screen.getByText("正常")).toBeInTheDocument();
    expect(screen.getByText((_content, element) =>
      element?.textContent === "mail.fde2e.com:993（SSL/TLS）" || false,
    )).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /打开网页邮箱/ })).toHaveAttribute(
      "href",
      "https://mail.fde2e.com",
    );
    expect(screen.getByText("hello@fde2e.com")).toBeInTheDocument();
  });

  it("签名：无改动无 SaveBar；改动后 SaveBar 进 app-footer 并保存到引擎（成功后消失 + toast）", async () => {
    let currentSignature = "-- \nAlice";
    const { calls, initOf } = mountApi((url, init) => {
      if (url === "/api/auth/me") return json(meWithMailCapability());
      if (url === "/api/mail/me") return json(makeMailbox());
      if (url === "/api/mail/webmail/session") {
        return json({
          address: "alice@fde2e.com",
          displayName: "Alice",
          status: "active",
          followsHive: true,
          quota: null,
          capabilities: null,
        });
      }
      if (url === "/api/mail/webmail/identities") {
        return json({
          items: [
            {
              id: "i1",
              name: "Alice",
              email: "alice@fde2e.com",
              textSignature: currentSignature,
            },
          ],
        });
      }
      if (url === "/api/mail/webmail/identities/i1" && init?.method === "PATCH") {
        const body = JSON.parse(String(init.body)) as { textSignature: string };
        currentSignature = body.textSignature;
        return json({ ok: true });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<MailSettingsPage />, { route: "/mail/settings" });

    expect(await screen.findByText("邮件签名")).toBeInTheDocument();
    expect(document.querySelectorAll("h1")).toHaveLength(0);
    expect(screen.getByRole("heading", { level: 1, name: "邮箱设置" })).toBeInTheDocument();
    const textarea = await screen.findByLabelText("签名内容");
    expect((textarea as HTMLTextAreaElement).value).toContain("Alice");
    /* 无改动：SaveBar 按需隐藏（无保存签名按钮、无 app-footer）。 */
    expect(screen.queryByRole("button", { name: "保存签名" })).toBeNull();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();

    fireEvent.change(textarea, { target: { value: "-- \nAlice · FDE2E" } });
    const save = await waitFor(() => {
      const button = screen.getByRole("button", { name: "保存签名" });
      expect(document.querySelector('[data-slot="app-footer"]')).not.toBeNull();
      return button;
    });
    vi.mocked(toast.success).mockClear();
    fireEvent.click(save);

    await waitFor(() => {
      expect(calls.some((url) => url === "/api/mail/webmail/identities/i1")).toBe(true);
    });
    const body = JSON.parse(
      String(initOf("/api/mail/webmail/identities/i1").body),
    );
    expect(body.textSignature).toContain("Alice · FDE2E");
    /* 保存成功 + 列表失效重读后 dirty 归 false → SaveBar 消失 + toast。 */
    await waitFor(() => expect(screen.queryByRole("button", { name: "保存签名" })).toBeNull());
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(toast.success).toHaveBeenCalledWith("签名已保存");
  });

  it("签名：还原按钮恢复到已保存签名（SaveBar 消失）", async () => {
    mountApi((url) => {
      if (url === "/api/auth/me") return json(meWithMailCapability());
      if (url === "/api/mail/me") return json(makeMailbox());
      if (url === "/api/mail/webmail/session") {
        return json({ address: "alice@fde2e.com", displayName: "Alice", status: "active", followsHive: true, quota: null, capabilities: null });
      }
      if (url === "/api/mail/webmail/identities") {
        return json({ items: [{ id: "i1", name: "Alice", email: "alice@fde2e.com", textSignature: "-- \nAlice" }] });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<MailSettingsPage />, { route: "/mail/settings" });
    const textarea = await screen.findByLabelText("签名内容");
    fireEvent.change(textarea, { target: { value: "改动内容" } });
    expect(await screen.findByRole("button", { name: "保存签名" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "还原" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "保存签名" })).toBeNull());
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect((screen.getByLabelText("签名内容") as HTMLTextAreaElement).value).toContain("Alice");
  });

  it("空态：没有邮箱时给出管理员开通指引，且不发 webmail 探测请求", async () => {
    const { calls } = mountApi((url) => {
      if (url === "/api/auth/me") return json(meWithMailCapability());
      if (url === "/api/mail/me") {
        return json({ code: "E_MAIL_NOT_FOUND", message: "当前账号还没有工作邮箱" }, 404);
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<MailSettingsPage />, { route: "/mail/settings" });

    expect(await screen.findByText("还没有工作邮箱")).toBeInTheDocument();
    expect(screen.queryByText("alice@fde2e.com")).not.toBeInTheDocument();
    /* 无邮箱（空态）不探测 /api/mail/webmail/session|identities：能力门外的会话查询
       仅在 `/api/mail/me` 返回 active 邮箱时启用。 */
    await waitFor(() => expect(calls.some((url) => url === "/api/mail/me")).toBe(true));
    expect(calls.some((url) => url.startsWith("/api/mail/webmail/"))).toBe(false);
  });

  it("设置邮箱密码：默认随机模式，不再提供与登录密码同步", async () => {
    const api = mountApi((url, init) => {
      if (url === "/api/auth/me") return json(meWithMailCapability());
      if (url === "/api/mail/me") return json(makeMailbox());
      if (url === "/api/mail/me/password" && init.method === "POST") {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>;
        if (body.mode === "follow_hive") {
          return json({ code: "E_VALIDATION", message: "mode=follow_hive 已移除" }, 400);
        }
        return json({ ok: true, mode: "random", password: "otp-1" });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<MailSettingsPage />, { route: "/mail/settings" });

    expect(await screen.findByText(/独立邮箱密码，最近更新：/)).toBeInTheDocument();
    expect(screen.queryByText(/与登录密码同步/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /设置邮箱密码/ }));
    const dialog = await screen.findByRole("dialog", { name: "设置邮箱密码" });
    expect(within(dialog).queryByText(/与登录密码同步/)).not.toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText("当前 FDE2E 密码"), {
      target: { value: "current-password-1" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存" }));
    await waitFor(() => {
      expect(api.calls.includes("/api/mail/me/password")).toBe(true);
    });
    expect(JSON.parse(String(api.initOf("/api/mail/me/password").body))).toEqual({
      currentPassword: "current-password-1",
      mode: "random",
      newPassword: undefined,
      confirmPassword: undefined,
    });
  });

  it("权限不足：缺 mail.basic 时显示能力门，且不发 webmail 探测请求", async () => {
    const { calls } = mountApi((url) => {
      if (url === "/api/auth/me") return json(makeMe());
      if (url === "/api/mail/me") return json(makeMailbox());
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<MailSettingsPage />, { route: "/mail/settings" });

    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.queryByText(/mail\.basic/)).not.toBeInTheDocument();
    /* 能力门拦截时不挂 MailContent / 不发 /api/mail/webmail/*（尤其 session）。 */
    await waitFor(() => expect(calls.some((url) => url === "/api/auth/me")).toBe(true));
    expect(calls.some((url) => url.startsWith("/api/mail/webmail/"))).toBe(false);
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
  });

  it("URL 令牌身份：可查看邮箱设置但重置密码按钮禁用并给出说明", async () => {
    mountApi((url) => {
      if (url === "/api/auth/me") {
        const me = meWithMailCapability();
        me.tokenLogin = true;
        return json(me);
      }
      if (url === "/api/mail/me") return json(makeMailbox());
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<MailSettingsPage />, { route: "/mail/settings" });
    expect((await screen.findAllByText("alice@fde2e.com")).length).toBeGreaterThan(0);
    expect(screen.getByText("令牌登录")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /设置邮箱密码/ })).toBeDisabled();
  });

  it("hive 受众会话读取 /api/mail/me 正常（不再是 403）", async () => {
    mountApi((url) => {
      if (url === "/api/auth/me") return json(meWithMailCapability());
      if (url === "/api/mail/me") return json(makeMailbox());
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<MailSettingsPage />, { route: "/mail/settings" });
    expect((await screen.findAllByText("alice@fde2e.com")).length).toBeGreaterThan(0);
    expect(screen.queryByText(/该接口只接受 accounts 用户端会话/)).toBeNull();
  });
});
