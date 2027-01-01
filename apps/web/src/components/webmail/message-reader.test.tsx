// FDE2E Hive web —— Webmail 阅读窗「邮件标签」对话框三段标准布局单测
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";

import type { WebmailMailbox } from "@/lib/webmail-api";
import { splitDialogSummary } from "@/test/dialog-layout";

import { MessageReader } from "./message-reader";

const MAILBOXES: WebmailMailbox[] = [
  { id: "inbox", name: "收件箱", role: "inbox" },
  { id: "label-a", name: "客户跟进", role: null },
];

const fetchMock = vi.fn<typeof fetch>();

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

function mountReader() {
  fetchMock.mockResolvedValue(
    new Response(
      JSON.stringify({
        id: "mail-1",
        subject: "季度对账",
        from: [{ name: "林晓", email: "lin@example.com" }],
        to: [{ name: "运营", email: "ops@example.com" }],
        receivedAt: "2026-12-30T08:00:00.000Z",
        textBody: "请查收本季度对账明细。",
        unread: false,
        mailboxIds: ["inbox"],
      }),
      { status: 200, headers: { "Content-Type": "application/json" } },
    ),
  );
  vi.stubGlobal("fetch", fetchMock);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <MessageReader emailId="mail-1" mailboxes={MAILBOXES} mailboxName="收件箱" />
    </QueryClientProvider>,
  );
}

describe("邮件阅读窗 · 邮件标签对话框三段标准布局", () => {
  it("邮件标签对话框为 split 三段：header 固定、DialogBody 唯一滚动、footer 固定", async () => {
    mountReader();
    expect(await screen.findByText("季度对账")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "移动到其它邮箱" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: /标签…/ }));
    const dialog = await screen.findByRole("dialog", { name: "邮件标签" });

    const info = splitDialogSummary(dialog);
    expect(info.allOk).toBe(true);
    expect(screen.getByRole("checkbox", { name: "标签 客户跟进" })).toBeInTheDocument();
  });
});
