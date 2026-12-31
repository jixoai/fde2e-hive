// FDE2E Hive web —— EntryProvider 的品牌元信息：标题与图标按入口切换
import { afterEach, describe, expect, it } from "vitest";
import { render, waitFor } from "@testing-library/react";

import { EntryProvider } from "@/lib/entry-context";

afterEach(() => {
  document.head.innerHTML = "";
});

describe("EntryProvider 品牌元信息", () => {
  it("accounts 入口：标题 FDE2E 账号，icon/apple-touch-icon 指向 /account-icon/ 资产", async () => {
    render(<EntryProvider entry="accounts">x</EntryProvider>);
    await waitFor(() => expect(document.title).toBe("FDE2E 账号"));
    const icon = document.head.querySelector<HTMLLinkElement>('link[rel="icon"]');
    const touch = document.head.querySelector<HTMLLinkElement>('link[rel="apple-touch-icon"]');
    expect(icon?.getAttribute("href")).toBe("/account-icon/icon-32.png");
    expect(icon?.getAttribute("type")).toBe("image/png");
    expect(touch?.getAttribute("href")).toBe("/account-icon/apple-touch-icon.png");
  });

  it("hive 入口：标题 Hive 管理端，icon 回 /favicon.svg 且不挂 apple-touch-icon", async () => {
    document.head.innerHTML = '<link rel="icon" type="image/svg+xml" href="/favicon.svg" />';
    render(<EntryProvider entry="hive">x</EntryProvider>);
    await waitFor(() => expect(document.title).toBe("Hive 管理端"));
    const icon = document.head.querySelector<HTMLLinkElement>('link[rel="icon"]');
    expect(icon?.getAttribute("href")).toBe("/favicon.svg");
    expect(icon?.getAttribute("type")).toBe("image/svg+xml");
    expect(document.head.querySelector('link[rel="apple-touch-icon"]')).toBeNull();
  });
});
