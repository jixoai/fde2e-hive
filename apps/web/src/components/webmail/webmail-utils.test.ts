import { describe, expect, it } from "vitest";

import type { WebmailEmail } from "@/lib/webmail-api";

import { buildComposeDraft } from "./webmail-utils";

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
