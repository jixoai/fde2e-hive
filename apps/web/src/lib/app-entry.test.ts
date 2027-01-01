// FDE2E Hive web —— 应用入口解析单测（internal 聚合 Hive / external / 停止服务 / 未知 key）
import { afterEach, describe, expect, it } from "vitest";

import { resolveAppEntry, safeExternalHref } from "@/lib/app-entry";
import { resetUrlTokenForTests, setActiveUrlToken } from "@/lib/url-token";
import { chatOrigin, entryDocumentTitle, hiveOrigin } from "@/lib/entry";

describe("resolveAppEntry（accounts 入口）", () => {
  it("聚合 Hive 卡：internal 账号始终跳 hive 管理端首页（忽略 entryUrl）", () => {
    expect(
      resolveAppEntry(
        { key: "hive", state: "public_on", entryUrl: "/apps/chat" },
        { entry: "accounts", isInternal: true },
      ),
    ).toEqual({ kind: "hive", href: `${hiveOrigin()}/` });
    expect(resolveAppEntry({ key: "hive", state: "public_on" }, { isInternal: true })).toEqual({
      kind: "hive",
      href: "https://hive.fde2e.com/",
    });
  });

  it("聚合 Hive 卡：external 或未知 realm 不暴露（unavailable）", () => {
    expect(resolveAppEntry({ key: "hive", state: "public_on" }, { isInternal: false })).toEqual({
      kind: "unavailable",
    });
    expect(resolveAppEntry({ key: "hive", state: "public_on" })).toEqual({
      kind: "unavailable",
    });
  });

  it("chat → chat origin（VITE_CHAT_ORIGIN 默认 https://chat.fde2e.com），internal/external 一致", () => {
    const entry = resolveAppEntry({ key: "chat", state: "public_on" });
    expect(entry).toEqual({ kind: "external", href: chatOrigin() });
    expect(chatOrigin()).toBe("https://chat.fde2e.com");
    expect(resolveAppEntry({ key: "chat", state: "public_on" }, { isInternal: true })).toEqual({
      kind: "external",
      href: "https://chat.fde2e.com",
    });
  });

  it("accounts 域既有路由仅保留 external 的 tokenapi（→ /apps/token-api）", () => {
    expect(resolveAppEntry({ key: "tokenapi", state: "public_on" })).toEqual({
      kind: "route",
      to: "/apps/token-api",
    });
    expect(
      resolveAppEntry({ key: "tokenapi", state: "public_on" }, { isInternal: true }),
    ).toEqual({ kind: "hive", href: `${hiveOrigin()}/apps/token-api` });
  });

  it("internal 的 hive 托管应用（pay/tunnels/domains/webrtc/mail/tokens…）兜底指向 hive 管理端", () => {
    for (const [key, path] of [
      ["pay", "/pay"],
      ["tunnels", "/tunnels"],
      ["domains", "/domains"],
      ["webrtc", "/webrtc"],
      ["mail", "/mail"],
      ["mail-settings", "/mail/settings"],
      ["tokens", "/tokens"],
      ["bugsink", "/apps/bugsink"],
      ["skills", "/apps/skills"],
      ["magpie", "/apps/magpie"],
      ["models", "/apps/models"],
      ["dive", "/apps/dive"],
      ["contact", "/contact"],
    ] as const) {
      expect(resolveAppEntry({ key, state: "internal_only" }, { isInternal: true })).toEqual({
        kind: "hive",
        href: `${hiveOrigin()}${path}`,
      });
    }
  });

  it("internal 的自定义 entryUrl 在 hive origin 下复用", () => {
    const result = resolveAppEntry(
      { key: "bugsink", state: "internal_only", entryUrl: "/apps/bugsink?tab=1" },
      { isInternal: true },
    );
    expect(result).toEqual({ kind: "hive", href: `${hiveOrigin()}/apps/bugsink?tab=1` });
  });

  it("external 的 hive 控制台应用（pay/tunnels/domains/webrtc/mail/tokens）返回 unavailable，不产生 accounts 死链", () => {
    for (const key of ["pay", "tunnels", "domains", "webrtc", "mail", "mail-settings", "tokens"]) {
      expect(resolveAppEntry({ key, state: "public_on" }, { isInternal: false })).toEqual({
        kind: "unavailable",
      });
    }
  });

  it("停止服务应用优先返回状态页路由，不产生外链", () => {
    expect(resolveAppEntry({ key: "chat", state: "public_off" })).toEqual({
      kind: "stopped",
      to: "/apps/chat/stopped",
    });
    expect(resolveAppEntry({ key: "tunnels", state: "public_off" }, { isInternal: true })).toEqual({
      kind: "stopped",
      to: "/apps/tunnels/stopped",
    });
    expect(resolveAppEntry({ key: "hive", state: "public_off" }, { isInternal: true })).toEqual({
      kind: "stopped",
      to: "/apps/hive/stopped",
    });
  });

  it("未知 key 返回 unknown（UI 不渲染死链）", () => {
    expect(resolveAppEntry({ key: "mystery", state: "public_on" })).toEqual({
      kind: "unknown",
    });
    expect(resolveAppEntry({ key: "", state: "public_on" })).toEqual({ kind: "unknown" });
  });

  it("safeExternalHref 只接受 http/https", () => {
    expect(safeExternalHref("https://chat.fde2e.com")).toBe("https://chat.fde2e.com/");
    expect(safeExternalHref("http://localhost:15434/x")).toBe("http://localhost:15434/x");
    expect(safeExternalHref("javascript:alert(1)")).toBeNull();
    expect(safeExternalHref("not a url")).toBeNull();
  });
});

describe("URL 令牌模式下的 hive 入口", () => {
  afterEach(() => resetUrlTokenForTests());
  it("无活动令牌：hive 入口 href 不含 token", () => {
    expect(resolveAppEntry({ key: "hive", state: "public_on" }, { isInternal: true })).toEqual({
      kind: "hive",
      href: `${hiveOrigin()}/`,
    });
  });
  it("有活动令牌：hive 入口与托管应用 href 带 token 查询；external 产品入口不附加", () => {
    setActiveUrlToken("tok-tab");
    expect(resolveAppEntry({ key: "hive", state: "public_on" }, { isInternal: true })).toEqual({
      kind: "hive",
      href: `${hiveOrigin()}/?token=tok-tab`,
    });
    expect(resolveAppEntry({ key: "pay", state: "public_on" }, { isInternal: true })).toEqual({
      kind: "hive",
      href: `${hiveOrigin()}/pay?token=tok-tab`,
    });
    expect(resolveAppEntry({ key: "chat", state: "public_on" }, { isInternal: true })).toEqual({
      kind: "external",
      href: chatOrigin(),
    });
  });
});

describe("入口文档标题", () => {
  it("accounts＝FDE2E 账号；hive＝Hive 管理端", () => {
    expect(entryDocumentTitle("accounts")).toBe("FDE2E 账号");
    expect(entryDocumentTitle("hive")).toBe("Hive 管理端");
  });
});
