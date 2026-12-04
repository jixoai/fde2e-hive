import { describe, expect, it } from "vitest";

import { ApiError } from "@/lib/api";
import type { WebmailEmail } from "@/lib/webmail-api";

import { buildComposeDraft, webmailErrorMessage } from "./webmail-utils";

function draftEmail(overrides: Partial<WebmailEmail> = {}): WebmailEmail {
  return {
    id: "d1",
    subject: "草稿主题",
    textBody: "正文\n\n-- \n签名",
    to: [{ name: "收件人", email: "bob@example.com" }],
    cc: [{ name: "", email: "carol@example.com" }],
    bcc: [],
    attachments: [
      {
        blobId: "b1",
        name: "a.txt",
        type: "text/plain",
        size: 5,
        disposition: "attachment",
      },
      {
        blobId: "b2",
        name: "inline.png",
        type: "image/png",
        size: 10,
        disposition: "inline",
      },
    ],
    receivedAt: "2026-12-04T03:00:00Z",
    ...overrides,
  };
}

describe("buildComposeDraft（草稿）", () => {
  it("逐字段还原已保存草稿，不重复加签名/Re: 前缀", () => {
    const draft = buildComposeDraft({
      mode: "draft",
      email: draftEmail(),
      selfAddress: "me@fde2e.com",
    });
    expect(draft.to).toBe("bob@example.com");
    expect(draft.cc).toBe("carol@example.com");
    expect(draft.bcc).toBe("");
    expect(draft.subject).toBe("草稿主题");
    expect(draft.text).toBe("正文\n\n-- \n签名");
    // 内联图片由正文引用，不进入附件列表。
    expect(draft.attachments.map((attachment) => attachment.blobId)).toEqual(["b1"]);
  });

  it("无纯文本时回退到 HTML 文本", () => {
    const draft = buildComposeDraft({
      mode: "draft",
      email: draftEmail({ textBody: null, htmlBody: "<p>HTML 正文</p>" }),
      selfAddress: "me@fde2e.com",
    });
    expect(draft.text).toBe("HTML 正文");
  });

  it("普通回复仍按原逻辑加 Re: 前缀", () => {
    const draft = buildComposeDraft({
      mode: "reply",
      email: draftEmail({ messageId: "<m1@example.com>" }),
      selfAddress: "me@fde2e.com",
    });
    expect(draft.subject).toBe("Re: 草稿主题");
  });
});

describe("webmailErrorMessage（错误码 → 一级视图人话）", () => {
  const CASES: Array<{ code: string; phrase: string }> = [
    { code: "E_WEBMAIL_MAILBOX_MISSING", phrase: "还没有工作邮箱" },
    { code: "E_WEBMAIL_MAILBOX_PENDING", phrase: "正在开通" },
    { code: "E_WEBMAIL_TOO_LARGE", phrase: "附件超过大小上限" },
    { code: "E_WEBMAIL_RATE_LIMITED", phrase: "请求过于频繁" },
    { code: "E_WEBMAIL_SEND_LIMIT", phrase: "今日发送额度已用完" },
    { code: "E_WEBMAIL_UPSTREAM", phrase: "邮件服务暂时不可用" },
    { code: "E_WEBMAIL_FORBIDDEN", phrase: "没有访问工作邮箱的权限" },
  ];

  it.each(CASES)("$code → $phrase", ({ code, phrase }) => {
    const error = new ApiError(502, code, "upstream raw english");
    expect(webmailErrorMessage(error, "兜底")).toContain(phrase);
  });

  it("服务端中文原句优先保留", () => {
    const error = new ApiError(502, "E_WEBMAIL_UPSTREAM", "邮件服务暂时不可用，请稍后重试");
    expect(webmailErrorMessage(error, "兜底")).toBe("邮件服务暂时不可用，请稍后重试");
  });

  it("未知码 + 英文原文不上一级视图，改用调用方兜底", () => {
    const error = new ApiError(502, "E_SOMETHING_NEW", "upstream unavailable");
    expect(webmailErrorMessage(error, "请稍后重试。")).toBe("请稍后重试。");
  });
});
