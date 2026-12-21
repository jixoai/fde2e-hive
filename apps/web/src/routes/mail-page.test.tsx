// FDE2E Hive web —— Webmail 页面单测（feat-hive-webmail-v2 / tasks 2.1–2.5）
//
// 覆盖：成功态（三栏/列表/读信 iframe/远程图片/附件/引用折叠）、空列表、列表错误、
// 能力不足、写信发送失败（草稿保留 + SMTP 回执可读）、SSE state 事件触发列表刷新。
// 所有请求走 fetch 桩；EventSource 用最小 fake，避免测试环境发起真实连接。
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import { MailPage } from "@/routes/mail-page";
import type {
  WebmailEmail,
  WebmailEmailSummary,
  WebmailMailbox,
  WebmailSession,
} from "@/lib/webmail-api";
import { setWebmailMailboxScope } from "@/lib/webmail-api";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";

vi.mock("sonner", () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}));

const SESSION: WebmailSession = {
  address: "chenyu@fde2e.com",
  displayName: "陈屿",
  status: "active",
  followsHive: true,
  quota: { usedBytes: 1_800_000_000, limitBytes: 5_000_000_000 },
  capabilities: { send: true, attachments: true, search: true },
};

const MAILBOXES: WebmailMailbox[] = [
  { id: "inbox", name: "收件箱", role: "inbox", unreadEmails: 2, totalEmails: 2 },
  { id: "drafts", name: "草稿", role: "drafts", unreadEmails: 0, totalEmails: 0 },
  { id: "sent", name: "已发送", role: "sent", unreadEmails: 0, totalEmails: 0 },
  { id: "trash", name: "已删除", role: "trash", unreadEmails: 0, totalEmails: 0 },
  { id: "label-product", name: "产品", role: null, unreadEmails: 0, totalEmails: 1 },
];

const SUMMARY: WebmailEmailSummary = {
  id: "e1",
  threadId: "t1",
  subject: "Q4 客户旅程复盘：三个需要你拍板的点",
  preview: "附件里有走查记录，优先看第 2 页的转化断点。",
  from: [{ name: "林晚", email: "linwan@fde2e.com" }],
  to: [{ name: "陈屿", email: "chenyu@fde2e.com" }],
  receivedAt: "2026-12-02T09:06:00.000Z",
  sentAt: "2026-12-02T09:06:00.000Z",
  size: 18_400,
  hasAttachment: true,
  unread: true,
  starred: false,
  mailboxIds: ["inbox"],
};

const DETAIL: WebmailEmail = {
  ...SUMMARY,
  cc: [{ name: "周启", email: "zhouqi@fde2e.com" }],
  textBody: "陈屿，上午好。附件是走查记录。\n\n> 上一封邮件的内容",
  htmlBody:
    '<p>陈屿，上午好。附件是走查记录，<strong>优先看第 2 页</strong>。</p><p><img src="https://tracker.example/pixel.png" alt=""></p><blockquote>上一封邮件的内容</blockquote>',
  attachments: [
    {
      blobId: "blob-1",
      name: "Q4-客户旅程-走查记录.pdf",
      type: "application/pdf",
      size: 2_400_000,
      disposition: "attachment",
    },
  ],
  remoteImages: { blockedCount: 1, allowed: false },
  messageId: "msg-e1",
  references: [],
};

function meWithMailCapability() {
  const me = makeMe();
  me.capabilities = [{ capability: "mail.basic", source: "manual", expiresAt: null }];
  return me;
}

type Options = {
  emails?: { emails: WebmailEmailSummary[]; total: number; position?: number };
  emailsStatus?: { status: number; body: unknown };
  sendStatus?: { status: number; body: unknown };
  me?: ReturnType<typeof makeMe>;
};

function handler(options: Options = {}) {
  return (raw: string): Response => {
    const url = new URL(raw, "http://localhost");
    if (url.pathname === "/api/auth/me") return json(options.me ?? meWithMailCapability());
    if (url.pathname === "/api/mail/webmail/session") return json(SESSION);
    if (url.pathname === "/api/mail/webmail/mailboxes") return json({ mailboxes: MAILBOXES });
    if (url.pathname === "/api/mail/webmail/recipients") {
      return json({ items: [{ name: "林晚", email: "linwan@fde2e.com" }] });
    }
    if (url.pathname === "/api/mail/webmail/identities") {
      return json({
        identities: [
          {
            id: "identity-1",
            name: "陈屿",
            email: SESSION.address,
            textSignature: "\n-- \n陈屿 · FDE2E",
          },
          {
            id: "identity-2",
            name: "Hive Owner",
            email: "owner@fde2e.com",
            textSignature: "\n-- \nHive Owner",
          },
        ],
      });
    }
    if (url.pathname === "/api/mail/webmail/emails") {
      if (options.emailsStatus) {
        return json(options.emailsStatus.body, options.emailsStatus.status);
      }
      return json(
        options.emails ?? {
          emails: [SUMMARY],
          total: 1,
          position: 0,
          queryState: "q1",
        },
      );
    }
    if (url.pathname === "/api/mail/webmail/emails/e1") {
      return json({ email: DETAIL });
    }
    if (url.pathname === "/api/mail/webmail/emails/e1/move") {
      return json({ ok: true });
    }
    if (url.pathname === "/api/mail/webmail/emails/e1/keywords") {
      return json({ ok: true });
    }
    if (url.pathname === "/api/mail/webmail/send") {
      if (options.sendStatus) {
        return json(options.sendStatus.body, options.sendStatus.status);
      }
      return json({ ok: true, emailId: "e-sent", submissionId: "sub-1" });
    }
    if (url.pathname === "/api/mail/webmail/attachments") {
      return new Response("file", { status: 200 });
    }
    return json({ code: "E_NOT_FOUND", message: `unexpected ${url.pathname}` }, 404);
  };
}

// —— EventSource fake（不发起网络；手动触发 state 事件）——

class FakeEventSource {
  static instances: FakeEventSource[] = [];

  readonly url: string;
  readonly withCredentials: boolean;
  onopen: ((event: Event) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent) => void) | null = null;
  closed = false;
  private listeners = new Map<string, Set<EventListener>>();

  constructor(url: string, init?: EventSourceInit) {
    this.url = url;
    this.withCredentials = init?.withCredentials ?? false;
    FakeEventSource.instances.push(this);
  }

  addEventListener(type: string, listener: EventListener): void {
    const set = this.listeners.get(type) ?? new Set<EventListener>();
    set.add(listener);
    this.listeners.set(type, set);
  }

  removeEventListener(type: string, listener: EventListener): void {
    this.listeners.get(type)?.delete(listener);
  }

  close(): void {
    this.closed = true;
  }

  emit(type: string, data: string): void {
    const event = new MessageEvent(type, { data });
    for (const listener of this.listeners.get(type) ?? []) listener(event);
    if (type === "message") this.onmessage?.(event);
  }
}

function installFakeEventSource(): void {
  FakeEventSource.instances = [];
  vi.stubGlobal("EventSource", FakeEventSource as unknown as typeof EventSource);
}

beforeEach(() => {
  installFakeEventSource();
});

afterEach(() => {
  setWebmailMailboxScope(null);
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("Webmail /mail", () => {
  it("成功态：三栏 + 列表 + 读信 iframe/CSP + 远程图片提示 + 附件 + 引用折叠", async () => {
    mountApi(handler());
    renderPage(<MailPage />, { route: "/mail" });

    // 先等列表行，再显式选中（不依赖桌面端自动选中时序；全量并发下更稳）。
    const row = await screen.findByRole(
      "button",
      { name: /未读邮件：林晚/ },
      { timeout: 5_000 },
    );
    fireEvent.click(row);
    expect(
      await screen.findByRole(
        "heading",
        { name: "Q4 客户旅程复盘：三个需要你拍板的点" },
        { timeout: 3_000 },
      ),
    ).toBeInTheDocument();
    expect(screen.getAllByText("收件箱").length).toBeGreaterThan(0);
    expect(screen.getByText("已发送")).toBeInTheDocument();
    expect(screen.getByText("产品")).toBeInTheDocument();
    expect(screen.getByText("2 未读")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "写邮件" })).toBeInTheDocument();

    // HTML 正文走 sandbox iframe，CSP 禁止脚本与外域图片
    const frame = await screen.findByTitle("邮件正文");
    expect(frame).toHaveAttribute("sandbox", "allow-same-origin");
    expect(frame.getAttribute("srcdoc")).toContain("default-src 'none'");
    expect(frame.getAttribute("srcdoc")).toContain("img-src 'self' data: blob: cid:");
    // The iframe must not inject borders/padding onto email table cells; email
    // authors control their own table layout.
    expect(frame.getAttribute("srcdoc")).not.toMatch(/td,\s*th\s*\{[^}]*border/);

    // 远程图片默认拦截，给用户显式加载入口
    expect(screen.getByText("远程图片已拦截")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "加载远程图片" })).toBeInTheDocument();

    // 附件下载走 BFF 代理
    expect(screen.getByText("Q4-客户旅程-走查记录.pdf")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "下载附件 Q4-客户旅程-走查记录.pdf" })).toHaveAttribute(
      "href",
      "/api/mail/webmail/attachments?blobId=blob-1&name=Q4-%E5%AE%A2%E6%88%B7%E6%97%85%E7%A8%8B-%E8%B5%B0%E6%9F%A5%E8%AE%B0%E5%BD%95.pdf",
    );

    // 引用折叠：blockquote 不直接进正文 iframe，由用户展开
    expect(screen.getByRole("button", { name: /显示引用内容/ })).toBeInTheDocument();
    expect(frame.getAttribute("srcdoc")).not.toContain("上一封邮件的内容");
  });

  it("空态：没有邮件时解释原因与下一步，不渲染阅读窗", async () => {
    mountApi(handler({ emails: { emails: [], total: 0, position: 0 } }));
    renderPage(<MailPage />, { route: "/mail" });

    expect(
      await screen.findByText("这里还没有邮件", {}, { timeout: 5_000 }),
    ).toBeInTheDocument();
    expect(screen.queryByTitle("邮件正文")).not.toBeInTheDocument();
    expect(screen.getByText("选择一封邮件开始阅读")).toBeInTheDocument();
  });

  it("错误态：列表加载失败给人话 + 错误码 + 重试", async () => {
    mountApi(
      handler({
        emailsStatus: {
          status: 502,
          body: { code: "E_WEBMAIL_UPSTREAM", message: "邮件服务暂时不可用，请稍后重试" },
        },
      }),
    );
    renderPage(<MailPage />, { route: "/mail" });

    expect(await screen.findByText("邮件列表加载失败")).toBeInTheDocument();
    expect(screen.getByText("邮件服务暂时不可用，请稍后重试")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("错误态：英文原文不当主文案，错误码只在技术详情", async () => {
    mountApi(
      handler({
        emailsStatus: {
          status: 502,
          body: {
            code: "E_WEBMAIL_UPSTREAM",
            message: "upstream connect error or disconnect/reset before headers",
          },
        },
      }),
    );
    renderPage(<MailPage />, { route: "/mail" });

    expect(await screen.findByText("邮件列表加载失败")).toBeInTheDocument();
    expect(screen.getByText("邮件服务暂时不可用，请稍后重试。")).toBeInTheDocument();
    expect(screen.queryByText(/upstream connect error/)).toBeNull();

    fireEvent.click(screen.getByText("技术详情"));
    expect(screen.getByText(/E_WEBMAIL_UPSTREAM/)).toBeInTheDocument();
  });

  it("权限不足：缺 mail.basic 时不请求 Webmail，说明缺什么与如何获取", async () => {
    const { calls } = mountApi(handler({ me: makeMe() }));
    renderPage(<MailPage />, { route: "/mail" });

    expect(await screen.findByText("邮箱尚未开通")).toBeInTheDocument();
    /* 权限态只讲人话能力名，不把内部 slug 当主文案。 */
    expect(screen.getByText(/还没有「工作邮箱」能力/)).toBeInTheDocument();
    expect(screen.queryByText(/mail\.basic/)).toBeNull();
    expect(calls.some((url) => url.startsWith("/api/mail/webmail/"))).toBe(false);
  });

  it("发送失败：错误可读、SMTP 回执可见、草稿与附件入口保留", async () => {
    const { calls, initOf } = mountApi(
      handler({
        sendStatus: {
          status: 502,
          body: {
            code: "E_WEBMAIL_SEND_FAILED",
            message: "邮件服务暂时无法提交，请稍后重试",
            requestId: "req_send_1",
            deliveryStatus: {
              "linwan@fde2e.com": {
                smtpReply: "Code: 550, Enhanced code: 5.1.1, Message: mailbox unavailable",
              },
            },
          },
        },
      }),
    );
    renderPage(<MailPage />, { route: "/mail" });

    fireEvent.click(await screen.findByRole("button", { name: "写邮件" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("收件人"), {
      target: { value: "linwan@fde2e.com" },
    });
    fireEvent.change(within(dialog).getByLabelText("主题"), {
      target: { value: "Re: Q4 客户旅程复盘" },
    });
    fireEvent.change(within(dialog).getByLabelText("正文"), {
      target: { value: "第 1 点我倾向前置到首屏。" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "发送" }));

    expect(await within(dialog).findByText("发送失败")).toBeInTheDocument();
    expect(within(dialog).getByText("邮件服务暂时无法提交，请稍后重试")).toBeInTheDocument();
    expect(within(dialog).getByText(/E_WEBMAIL_SEND_FAILED/)).toBeInTheDocument();
    expect(within(dialog).getByText(/Code: 550/)).toBeInTheDocument();
    expect(within(dialog).getByText(/草稿与已选附件已保留/)).toBeInTheDocument();
    expect(within(dialog).getByLabelText("正文")).toHaveValue("第 1 点我倾向前置到首屏。");
    expect(within(dialog).getByRole("button", { name: "发送" })).toBeEnabled();

    const sendCall = calls.find((url) => url.startsWith("/api/mail/webmail/send"));
    expect(sendCall).toBeTruthy();
    const headers = new Headers(initOf(sendCall as string).headers);
    expect(headers.get("Idempotency-Key")).toBeTruthy();
  });

  it("身份签名：新邮件默认带当前身份签名，发送携带 identityId", async () => {
    const { calls, initOf } = mountApi(handler());
    renderPage(<MailPage />, { route: "/mail" });

    fireEvent.click(await screen.findByRole("button", { name: "写邮件" }));
    const dialog = await screen.findByRole("dialog");
    expect(
      (within(dialog).getByLabelText("正文") as HTMLTextAreaElement).value,
    ).toContain("陈屿 · FDE2E");
    expect(within(dialog).getByLabelText("发件身份")).toBeInTheDocument();
    await waitFor(() => {
      expect(
        dialog.querySelector('datalist#webmail-recipient-suggestions option[value="linwan@fde2e.com"]'),
      ).not.toBeNull();
    });

    fireEvent.change(within(dialog).getByLabelText("收件人"), {
      target: { value: "linwan@fde2e.com" },
    });
    fireEvent.change(within(dialog).getByLabelText("主题"), {
      target: { value: "签名验证" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "发送" }));

    expect(await within(dialog).findByRole("heading", { name: "邮件已发送" })).toBeInTheDocument();
    const sendCall = calls.find((url) => url.startsWith("/api/mail/webmail/send"));
    const body = JSON.parse(String(initOf(sendCall as string).body));
    expect(body.identityId).toBe("identity-1");
    expect(body.text).toContain("陈屿 · FDE2E");
  });

  it("批量：多选后标为已读并清空选择", async () => {
    const { calls, initOf } = mountApi(handler());
    renderPage(<MailPage />, { route: "/mail" });

    await screen.findByRole("button", { name: /未读邮件：林晚/ }, { timeout: 5_000 });
    fireEvent.click(screen.getByRole("checkbox", { name: /选择邮件：Q4/ }));
    expect(await screen.findByText("1 封已选")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "已读" }));
    await waitFor(() => {
      expect(calls.some((url) => url.includes("/api/mail/webmail/emails/e1/keywords"))).toBe(true);
    });
    const call = calls.find((url) => url.includes("/api/mail/webmail/emails/e1/keywords"));
    const body = JSON.parse(String(initOf(call as string).body));
    expect(body.keywords?.$seen).toBe(true);
    await waitFor(() => expect(screen.queryByText("1 封已选")).not.toBeInTheDocument());
  });

  it("快捷键：r 回复、# 移入垃圾箱、/ 聚焦搜索", async () => {
    const { calls } = mountApi(handler());
    renderPage(<MailPage />, { route: "/mail" });

    const row = await screen.findByRole(
      "button",
      { name: /未读邮件：林晚/ },
      { timeout: 5_000 },
    );
    fireEvent.click(row);
    await screen.findByRole("heading", { name: /Q4 客户旅程复盘/ });

    fireEvent.keyDown(window, { key: "r" });
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByLabelText("收件人")).toHaveValue("linwan@fde2e.com");
    fireEvent.click(within(dialog).getByRole("button", { name: "关闭写信" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());

    fireEvent.keyDown(window, { key: "#" });
    await waitFor(() => {
      expect(calls.some((url) => url.includes("/api/mail/webmail/emails/e1/move"))).toBe(true);
    });

    fireEvent.keyDown(window, { key: "/" });
    expect(screen.getByLabelText("搜索邮件")).toHaveFocus();
  });

  it("SSE：state 事件触发邮件列表与未读数刷新（不依赖轮询）", async () => {
    const { calls } = mountApi(handler());
    renderPage(<MailPage />, { route: "/mail" });
    await screen.findByRole("heading", { name: /Q4 客户旅程复盘/ });

    const source = FakeEventSource.instances.at(-1);
    expect(source).toBeTruthy();
    const before = calls.filter((url) => url.startsWith("/api/mail/webmail/emails?")).length;

    source?.emit("state", JSON.stringify({ "@type": "StateChange", changed: { Email: "s2" } }));

    await waitFor(
      () => {
        const after = calls.filter((url) => url.startsWith("/api/mail/webmail/emails?")).length;
        expect(after).toBeGreaterThan(before);
      },
      { timeout: 2_000 },
    );
  });
});

describe("Webmail 管理员代读", () => {
  const MAILBOX_ID = "11111111-1111-1111-1111-111111111111";

  it("带 mailboxId 打开：不走 mail.basic 能力门，所有请求与 SSE 都带作用域", async () => {
    const base = handler({ me: makeMe() });
    const { calls } = mountApi((raw) => {
      const url = new URL(raw, "http://localhost");
      if (url.pathname === "/api/mail/webmail/session") {
        return json({ ...SESSION, address: "aloe1996@fde2e.com", displayName: "AI 员工" });
      }
      return base(raw);
    });

    renderPage(<MailPage />, { route: `/mail?mailbox=${MAILBOX_ID}` });

    await screen.findByRole("button", { name: /未读邮件：林晚/ }, { timeout: 5_000 });

    await waitFor(() => {
      const webmailCalls = calls.filter((url) => url.startsWith("/api/mail/webmail/"));
      expect(webmailCalls.length).toBeGreaterThan(0);
      for (const url of webmailCalls) {
        expect(url).toContain(`mailboxId=${MAILBOX_ID}`);
      }
    });

    const source = FakeEventSource.instances.at(-1);
    expect(source?.url).toContain(`mailboxId=${MAILBOX_ID}`);

    expect(screen.getByText("管理员代读")).toBeInTheDocument();
    expect(screen.getAllByText("aloe1996@fde2e.com").length).toBeGreaterThan(0);
    expect(screen.getByText("退出代读").closest("a")).toHaveAttribute("href", "/mail");
  });
});
