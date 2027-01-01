import { afterEach, describe, expect, it, vi } from "vitest";

import {
  normalizeEmail,
  normalizeEmails,
  normalizeSession,
  webmailApi,
  webmailAttachmentUrl,
  webmailEventsUrl,
} from "./webmail-api";
import { resetUrlTokenForTests, setActiveUrlToken } from "@/lib/url-token";

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
  resetUrlTokenForTests();
});

describe("webmailApi 与 BFF 契约", () => {
  it("发送：收件人转成 {email} 对象，inReplyTo 转成数组，保留幂等键", async () => {
    const fetchMock = vi.fn().mockResolvedValue(
      jsonResponse({ emailId: "e-sent", submissionId: "sub-1", sent: true }),
    );
    vi.stubGlobal("fetch", fetchMock);

    const result = await webmailApi.send(
      {
        to: ["alice@example.com"],
        cc: ["bob@example.com"],
        subject: "hi",
        text: "hello",
        inReplyTo: "<m1@example.com>",
      },
      { idempotencyKey: "idem-1" },
    );

    const [path, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(path).toBe("/api/mail/webmail/send");
    expect((init.headers as Headers).get("Idempotency-Key")).toBe("idem-1");
    expect(JSON.parse(String(init.body))).toMatchObject({
      to: [{ email: "alice@example.com" }],
      cc: [{ email: "bob@example.com" }],
      inReplyTo: ["<m1@example.com>"],
    });
    expect(result).toMatchObject({ ok: true, sent: true, emailId: "e-sent" });
  });

  it("附件上传：裸流 + query 文件名，不走 multipart", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValue(jsonResponse({ blobId: "b1", name: "a.txt", type: "text/plain", size: 5 }));
    vi.stubGlobal("fetch", fetchMock);

    const file = new File(["hello"], "a.txt", { type: "text/plain" });
    const attachment = await webmailApi.uploadAttachment(file);

    const [path, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(path).toBe("/api/mail/webmail/attachments?name=a.txt&type=text%2Fplain");
    expect(init.body).toBe(file);
    expect((init.headers as Headers).get("Content-Type")).toBe("text/plain");
    expect(attachment).toMatchObject({ blobId: "b1", name: "a.txt" });
  });

  it("附件下载 URL 使用 BFF 的 blobId query 形式", () => {
    expect(webmailAttachmentUrl("blob-1", "报告.pdf")).toBe(
      "/api/mail/webmail/attachments?blobId=blob-1&name=%E6%8A%A5%E5%91%8A.pdf",
    );
  });

  it("URL 令牌模式：附件 URL 与 SSE URL 追加 token 查询（EventSource/<a href> 无法设头）", () => {
    setActiveUrlToken("tok-tab");
    expect(webmailAttachmentUrl("blob-1", "a.pdf")).toBe(
      "/api/mail/webmail/attachments?blobId=blob-1&name=a.pdf&token=tok-tab",
    );
    expect(webmailEventsUrl()).toBe("/api/mail/webmail/events?token=tok-tab");
  });

  it("URL 令牌模式：webmailFetch 注入 X-Hive-Token 且请求 URL 不带 token", async () => {
    setActiveUrlToken("tok-tab");
    const fetchMock = vi.fn().mockResolvedValue(jsonResponse({ items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    await webmailApi.emails({ mailbox: "inbox" });
    const [path, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(path).not.toContain("tok-tab");
    expect((init.headers as Headers).get("X-Hive-Token")).toBe("tok-tab");
  });

  it("列表：没有 $seen 即未读；详情映射数组 messageId/inReplyTo 与 remoteImages 对象", () => {
    const list = normalizeEmails({
      items: [
        { id: "e1", keywords: {}, receivedAt: "2026-12-02T00:00:00Z" },
        { id: "e2", keywords: { $seen: true }, receivedAt: "2026-12-02T00:00:00Z" },
      ],
    });
    expect(list.emails[0].unread).toBe(true);
    expect(list.emails[1].unread).toBe(false);

    const detail = normalizeEmail({
      id: "e1",
      keywords: {},
      messageId: ["<m1@example.com>"],
      inReplyTo: ["<m0@example.com>"],
      remoteImages: { blockedCount: 2, allowed: false },
    });
    expect(detail.messageId).toBe("<m1@example.com>");
    expect(detail.inReplyTo).toBe("<m0@example.com>");
    expect(detail.remoteImages).toEqual({ blockedCount: 2, allowed: false });
  });

  it("草稿列表按 $draft 标记；保存草稿走 /drafts 并返回新 id", async () => {
    const list = normalizeEmails({
      items: [
        { id: "d1", keywords: { $draft: true }, receivedAt: "2026-12-04T00:00:00Z" },
        { id: "e1", keywords: {}, receivedAt: "2026-12-04T00:00:00Z" },
      ],
    });
    expect(list.emails[0].draft).toBe(true);
    expect(list.emails[1].draft).toBe(false);

    const fetchMock = vi
      .fn()
      .mockResolvedValue(jsonResponse({ id: "d2", savedAt: "2026-12-04T03:00:00Z" }));
    vi.stubGlobal("fetch", fetchMock);
    const result = await webmailApi.saveDraft({
      draftId: "d1",
      to: ["alice@example.com"],
      cc: ["bob@example.com"],
      subject: "草稿",
      text: "还在写",
    });

    const [path, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(path).toBe("/api/mail/webmail/drafts");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toMatchObject({
      draftId: "d1",
      to: [{ email: "alice@example.com" }],
      cc: [{ email: "bob@example.com" }],
      subject: "草稿",
      text: "还在写",
    });
    expect(result).toEqual({ id: "d2", savedAt: "2026-12-04T03:00:00Z" });
  });

  it("通讯录：读取时过滤空卡/无邮箱卡；创建走 POST 并回传 id", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(
        jsonResponse({
          items: [
            { id: "c1", name: "Alice", emails: ["alice@example.com", "a2@example.com"] },
            { id: "c2", name: "No Mail", emails: [] },
            { id: "", name: "Bad", emails: ["bad@example.com"] },
          ],
        }),
      )
      .mockResolvedValueOnce(
        jsonResponse({ id: "c3", name: "Bob", emails: ["bob@example.com"] }),
      );
    vi.stubGlobal("fetch", fetchMock);

    const contacts = await webmailApi.contacts();
    expect(contacts).toEqual([
      { id: "c1", name: "Alice", emails: ["alice@example.com", "a2@example.com"] },
    ]);

    const created = await webmailApi.createContact({ name: "Bob", email: "bob@example.com" });
    const [path, init] = fetchMock.mock.calls[1] as [string, RequestInit];
    expect(path).toBe("/api/mail/webmail/contacts");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({ name: "Bob", email: "bob@example.com" });
    expect(created).toEqual({ id: "c3", name: "Bob", emails: ["bob@example.com"] });
  });

  it("标签：创建/重命名/删除走 mailbox 接口；邮件标签走 mailboxes 成员接口", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ id: "lb1", name: "客户" }))
      .mockResolvedValueOnce(jsonResponse({ id: "lb1", name: "客户 A" }))
      .mockResolvedValueOnce(jsonResponse({ ok: true }))
      .mockResolvedValueOnce(jsonResponse({ ok: true }));
    vi.stubGlobal("fetch", fetchMock);

    const created = await webmailApi.createMailbox({ name: "客户" });
    expect(fetchMock.mock.calls[0][0]).toBe("/api/mail/webmail/mailboxes");
    expect((fetchMock.mock.calls[0][1] as RequestInit).method).toBe("POST");
    expect(created).toMatchObject({ id: "lb1", name: "客户" });

    const renamed = await webmailApi.renameMailbox("lb1", "客户 A");
    expect(fetchMock.mock.calls[1][0]).toBe("/api/mail/webmail/mailboxes/lb1");
    expect((fetchMock.mock.calls[1][1] as RequestInit).method).toBe("PATCH");
    expect(renamed.name).toBe("客户 A");

    await webmailApi.deleteMailbox("lb1");
    expect((fetchMock.mock.calls[2][1] as RequestInit).method).toBe("DELETE");

    await webmailApi.updateEmailLabels("e1", { add: ["lb1"] });
    expect(fetchMock.mock.calls[3][0]).toBe("/api/mail/webmail/emails/e1/mailboxes");
    expect(JSON.parse(String((fetchMock.mock.calls[3][1] as RequestInit).body))).toEqual({
      add: ["lb1"],
    });
  });

  it("会话：归一化每日发送额度；limit<=0 视为未启用", () => {
    const session = normalizeSession({
      address: "me@fde2e.com",
      status: "active",
      sendQuota: { limit: 200, used: 3, remaining: 197, resetsAt: "2026-12-05T00:00:00Z" },
    });
    expect(session.sendQuota).toEqual({
      limit: 200,
      used: 3,
      remaining: 197,
      resetsAt: "2026-12-05T00:00:00Z",
    });
    expect(normalizeSession({ address: "me@fde2e.com", sendQuota: { limit: 0 } }).sendQuota).toBeNull();
  });
});
