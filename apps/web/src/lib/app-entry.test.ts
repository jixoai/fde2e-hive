// FDE2E Hive web —— accounts 应用入口解析单测（external/internal/停止服务/未知 key）
import { describe, expect, it } from "vitest";

import { resolveAppEntry, safeExternalHref } from "@/lib/app-entry";
import { chatOrigin, entryDocumentTitle, hiveOrigin } from "@/lib/entry";

describe("resolveAppEntry（accounts 入口）", () => {
  it("chat → chat origin（VITE_CHAT_ORIGIN 默认 https://chat.fde2e.com）", () => {
    const entry = resolveAppEntry({ key: "chat", state: "public_on" });
    expect(entry).toEqual({ kind: "external", href: chatOrigin() });
    expect(chatOrigin()).toBe("https://chat.fde2e.com");
  });

  it("accounts 域既有路由：tokens/tunnels/domains/webrtc/mail/tokenapi", () => {
    expect(resolveAppEntry({ key: "tokens", state: "public_on" })).toEqual({
      kind: "route",
      to: "/tokens",
    });
    expect(resolveAppEntry({ key: "tunnels", state: "public_on" })).toEqual({
      kind: "route",
      to: "/tunnels",
    });
    expect(resolveAppEntry({ key: "domains", state: "public_on" })).toEqual({
      kind: "route",
      to: "/domains",
    });
    expect(resolveAppEntry({ key: "webrtc", state: "public_on" })).toEqual({
      kind: "route",
      to: "/webrtc",
    });
    expect(resolveAppEntry({ key: "mail", state: "public_on" })).toEqual({
      kind: "route",
      to: "/mail/settings",
    });
    expect(resolveAppEntry({ key: "tokenapi", state: "public_on" })).toEqual({
      kind: "route",
      to: "/apps/token-api",
    });
    expect(resolveAppEntry({ key: "pay", state: "public_on" })).toEqual({
      kind: "route",
      to: "/pay",
    });
  });

  it("内部管理端页面：internal admin 指向 HIVE 入口，非 admin 返回 unavailable", () => {
    for (const key of ["bugsink", "skills", "magpie", "models", "dive", "contact"]) {
      const adminResult = resolveAppEntry(
        { key, state: "internal_only" },
        { isInternalAdmin: true },
      );
      expect(adminResult.kind).toBe("hive");
      if (adminResult.kind === "hive") {
        expect(adminResult.href.startsWith(hiveOrigin())).toBe(true);
      }
      expect(
        resolveAppEntry({ key, state: "internal_only" }, { isInternalAdmin: false }),
      ).toEqual({ kind: "unavailable" });
    }
  });

  it("internal admin 的自定义 entryUrl 也在 hive origin 下复用", () => {
    const result = resolveAppEntry(
      { key: "bugsink", state: "internal_only", entryUrl: "/apps/bugsink?tab=1" },
      { isInternalAdmin: true },
    );
    expect(result).toEqual({ kind: "hive", href: `${hiveOrigin()}/apps/bugsink?tab=1` });
  });

  it("停止服务应用优先返回状态页路由，不产生外链", () => {
    expect(resolveAppEntry({ key: "chat", state: "public_off" })).toEqual({
      kind: "stopped",
      to: "/apps/chat/stopped",
    });
    expect(resolveAppEntry({ key: "tunnels", state: "public_off" })).toEqual({
      kind: "stopped",
      to: "/apps/tunnels/stopped",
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

describe("入口文档标题", () => {
  it("accounts＝FDE2E 账号；hive＝Hive 管理端", () => {
    expect(entryDocumentTitle("accounts")).toBe("FDE2E 账号");
    expect(entryDocumentTitle("hive")).toBe("Hive 管理端");
  });
});
