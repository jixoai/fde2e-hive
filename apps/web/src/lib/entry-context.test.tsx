// FDE2E Hive web —— EntryProvider 的品牌元信息：标题与图标按入口切换
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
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

describe("index.html 首帧图标按入口写入（避免 accounts 先闪 favicon.svg / hive 预取 /account-icon/*）", () => {
  const html = readFileSync(resolve(import.meta.dirname, "../../index.html"), "utf8");

  it("不含静态 link[rel=icon]（由内联脚本按入口写入），且包含账号图标与 hive favicon 两分支", () => {
    /* 静态 link[rel=icon] 会先闪 favicon.svg，因此只由内联脚本注入。 */
    expect(html).not.toMatch(/<link[^>]+rel=["']icon["'][^>]*>/);
    expect(html).toContain("/account-icon/icon-32.png");
    expect(html).toContain("/account-icon/apple-touch-icon.png");
    expect(html).toContain("/favicon.svg");
    expect(html).toContain("VITE_ENTRY");
  });
});
