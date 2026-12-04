import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";

import type { Mailbox } from "@/lib/api";
import { MailSettingsPage } from "@/routes/mail-settings-page";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";

function makeMailbox(overrides: Partial<Mailbox> = {}): Mailbox {
  return {
    id: "mb-1",
    address: "alice@fde2e.com",
    localPart: "alice",
    domain: "fde2e.com",
    ownerType: "account",
    ownerAccountId: "u-self",
    ownerRef: null,
    ownerUsername: "alice",
    ownerDisplayName: "Alice",
    displayName: "Alice",
    status: "active",
    quotaBytes: 512 * 1024 * 1024,
    usedBytes: 12 * 1024 * 1024,
    passwordSetAt: "2026-12-01T08:00:00.000Z",
    passwordFollowsHive: true,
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

  it("签名：加载当前身份签名并保存到引擎", async () => {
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
              textSignature: "-- \nAlice",
            },
          ],
        });
      }
      if (url === "/api/mail/webmail/identities/i1" && init?.method === "PATCH") {
        return json({ ok: true });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<MailSettingsPage />, { route: "/mail/settings" });

    expect(await screen.findByText("邮件签名")).toBeInTheDocument();
    const textarea = await screen.findByLabelText("签名内容");
    expect((textarea as HTMLTextAreaElement).value).toContain("Alice");
    fireEvent.change(textarea, { target: { value: "-- \nAlice · FDE2E" } });
    fireEvent.click(screen.getByRole("button", { name: "保存签名" }));

    await waitFor(() => {
      expect(calls.some((url) => url === "/api/mail/webmail/identities/i1")).toBe(true);
    });
    const body = JSON.parse(
      String(initOf("/api/mail/webmail/identities/i1").body),
    );
    expect(body.textSignature).toContain("Alice · FDE2E");
  });

  it("空态：没有邮箱时给出管理员开通指引", async () => {
    mountApi((url) => {
      if (url === "/api/auth/me") return json(meWithMailCapability());
      if (url === "/api/mail/me") {
        return json({ code: "E_MAIL_NOT_FOUND", message: "当前账号还没有工作邮箱" }, 404);
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<MailSettingsPage />, { route: "/mail/settings" });

    expect(await screen.findByText("还没有工作邮箱")).toBeInTheDocument();
    expect(screen.queryByText("alice@fde2e.com")).not.toBeInTheDocument();
  });

  it("权限不足：缺 mail.basic 时显示能力门", async () => {
    mountApi((url) => {
      if (url === "/api/auth/me") return json(makeMe());
      if (url === "/api/mail/me") return json(makeMailbox());
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<MailSettingsPage />, { route: "/mail/settings" });

    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.queryByText(/mail\.basic/)).not.toBeInTheDocument();
  });
});
