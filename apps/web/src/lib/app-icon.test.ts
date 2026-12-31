// FDE2E Hive web —— 应用图标解析单测（名称路由 / env 覆盖 / 字形映射 / 未知 key 回退）
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  APP_GLYPHS,
  DEFAULT_APP_GLYPH,
  ICON_LIBRARY_KEYS,
  appGlyphFor,
  appIconUrl,
} from "@/lib/app-icon";
import { centerOrigin } from "@/lib/entry";

afterEach(() => {
  vi.unstubAllEnvs();
});

describe("appIconUrl", () => {
  it("默认走官方 center origin 的名称路由（默认 64 档）", () => {
    expect(centerOrigin()).toBe("https://center.fde2e.com");
    expect(appIconUrl("chat")).toBe("https://center.fde2e.com/icons/chat/64.png");
    expect(appIconUrl("dive", 128)).toBe("https://center.fde2e.com/icons/dive/128.png");
    expect(appIconUrl("tokenapi", 32)).toBe("https://center.fde2e.com/icons/tokenapi/32.png");
  });

  it("appKey 做 URL 编码，避免路径注入", () => {
    expect(appIconUrl("a/b")).toBe("https://center.fde2e.com/icons/a%2Fb/64.png");
  });

  it("VITE_CENTER_ORIGIN 可覆盖并去除尾部斜杠", () => {
    vi.stubEnv("VITE_CENTER_ORIGIN", "https://alpha-center.fde2e.com/");
    expect(appIconUrl("chat")).toBe("https://alpha-center.fde2e.com/icons/chat/64.png");
    vi.stubEnv("VITE_CENTER_ORIGIN", "https://alpha-center.fde2e.com///");
    expect(appIconUrl("chat")).toBe("https://alpha-center.fde2e.com/icons/chat/64.png");
  });
});

describe("ICON_LIBRARY_KEYS", () => {
  it("收录已建母图的 key（chat/dive/tokenapi 等在册，bugsink 不在册走字形）", () => {
    expect(ICON_LIBRARY_KEYS.has("chat")).toBe(true);
    expect(ICON_LIBRARY_KEYS.has("dive")).toBe(true);
    expect(ICON_LIBRARY_KEYS.has("tokenapi")).toBe(true);
    expect(ICON_LIBRARY_KEYS.has("skills")).toBe(true);
    expect(ICON_LIBRARY_KEYS.has("bugsink")).toBe(false);
    expect(ICON_LIBRARY_KEYS.has("magpie")).toBe(false);
    /* 聚合 Hive 入口无母图：走 lucide 字形兜底，不发图片请求。 */
    expect(ICON_LIBRARY_KEYS.has("hive")).toBe(false);
  });
});

describe("appGlyphFor", () => {
  it("映射表覆盖各内部模块 key，未知 key 回退默认字形", () => {
    for (const key of [
      "hive",
      "chat",
      "dive",
      "tokenapi",
      "bugsink",
      "skills",
      "magpie",
      "models",
      "contact",
      "tunnels",
      "domains",
      "webrtc",
      "pay",
      "tokens",
      "mail",
      "mail-settings",
    ]) {
      expect(APP_GLYPHS[key]).toBeDefined();
      expect(appGlyphFor(key)).toBe(APP_GLYPHS[key]);
    }
    expect(APP_GLYPHS.hive).toBeDefined();
    expect(appGlyphFor("hive")).toBe(APP_GLYPHS.hive);
    expect(appGlyphFor("mystery")).toBe(DEFAULT_APP_GLYPH);
    expect(appGlyphFor("constructor")).toBe(DEFAULT_APP_GLYPH);
  });
});
