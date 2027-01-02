// FDE2E Hive web —— 外部应用目录注册表单测（清单键集 / 外链只 https / 不含内部 key / env 覆盖）
import { afterEach, describe, expect, it, vi } from "vitest";

import {
  APP_DIRECTORY_CATEGORY_LABEL,
  EXTERNAL_APP_DIRECTORY,
  EXTERNAL_APP_DIRECTORY_KEYS,
  INTERNAL_HIVE_APP_KEYS,
  appDirectoryCategoryLabel,
  appDirectoryEntry,
  externalAppLinks,
  externalUrl,
  safeExternalHref,
} from "@/lib/app-directory";

afterEach(() => {
  vi.unstubAllEnvs();
});

const EXPECTED_KEYS = ["chat", "tokenapi", "center", "omni", "skills"] as const;
const EXPECTED_ORIGINS: Record<(typeof EXPECTED_KEYS)[number], string> = {
  chat: "https://chat.fde2e.com/",
  tokenapi: "https://token-api.fde2e.com/",
  center: "https://center.fde2e.com/",
  omni: "https://omni.fde2e.com/",
  skills: "https://skills.fde2e.com/",
};

describe("EXTERNAL_APP_DIRECTORY 注册表", () => {
  it("键集与顺序固定为 5 个外部产品站点", () => {
    expect(EXTERNAL_APP_DIRECTORY_KEYS).toEqual([...EXPECTED_KEYS]);
    expect(EXTERNAL_APP_DIRECTORY.map((entry) => entry.key)).toEqual([...EXPECTED_KEYS]);
  });

  it("每个条目默认外链均为 https 绝对地址（含尾斜杠）", () => {
    for (const entry of EXTERNAL_APP_DIRECTORY) {
      const href = externalUrl(entry);
      expect(href).toBe(EXPECTED_ORIGINS[entry.key as (typeof EXPECTED_KEYS)[number]]);
      expect(href?.startsWith("https://")).toBe(true);
    }
  });

  it("不含任何内部 Hive 子应用 key（bugsinK/skills-hive/magpie/models/contact/pay/tunnels/domains/webrtc/dive/chat-config/tokens/mail）", () => {
    for (const internal of INTERNAL_HIVE_APP_KEYS) {
      expect(EXTERNAL_APP_DIRECTORY_KEYS).not.toContain(internal);
      expect(appDirectoryEntry(internal)).toBeUndefined();
    }
    for (const entry of EXTERNAL_APP_DIRECTORY) {
      expect(INTERNAL_HIVE_APP_KEYS.has(entry.key)).toBe(false);
    }
  });

  it("名称/描述/分类中文口径：不直出英文分类值", () => {
    expect(appDirectoryEntry("chat")?.name).toBe("Chat");
    expect(appDirectoryEntry("tokenapi")?.name).toBe("TokenAPI");
    expect(appDirectoryEntry("center")?.name).toBe("FDE2E 中心");
    expect(appDirectoryEntry("omni")?.name).toBe("FDE2E Omni");
    expect(appDirectoryEntry("skills")?.name).toBe("FDE2E Skills");
    expect(appDirectoryEntry("chat")?.category).toBe("product");
    expect(appDirectoryEntry("skills")?.category).toBe("integration");
    expect(appDirectoryEntry("center")?.category).toBe("hub");
    expect(appDirectoryCategoryLabel("product")).toBe("产品应用");
    expect(appDirectoryCategoryLabel("integration")).toBe("集成服务");
    expect(appDirectoryCategoryLabel("hub")).toBe("中心");
    expect(appDirectoryCategoryLabel("unknown")).toBe("未分类");
    expect(Object.keys(APP_DIRECTORY_CATEGORY_LABEL)).toEqual(["product", "integration", "hub"]);
  });

  it("externalAppLinks 覆盖全部 5 个 key 且无 null", () => {
    const links = externalAppLinks();
    expect(links).toHaveLength(5);
    expect(links.map((link) => link.key)).toEqual([...EXPECTED_KEYS]);
    expect(links.every((link) => link.href !== null && link.href.startsWith("https://"))).toBe(true);
  });
});

describe("env 覆盖（VITE_<KEY>_ORIGIN）", () => {
  it("chat 复用 chatOrigin()、center 复用 centerOrigin()，各自 env 可覆盖去尾斜杠", () => {
    vi.stubEnv("VITE_CHAT_ORIGIN", "https://alpha-chat.fde2e.com/");
    vi.stubEnv("VITE_CENTER_ORIGIN", "https://alpha-center.fde2e.com///");
    expect(externalUrl(appDirectoryEntry("chat")!)).toBe("https://alpha-chat.fde2e.com/");
    expect(externalUrl(appDirectoryEntry("center")!)).toBe("https://alpha-center.fde2e.com/");
  });

  it("tokenapi/omni/skills 读 VITE_TOKENAPI_ORIGIN / VITE_OMNI_ORIGIN / VITE_SKILLS_ORIGIN", () => {
    vi.stubEnv("VITE_TOKENAPI_ORIGIN", "https://alpha-token-api.fde2e.com/");
    vi.stubEnv("VITE_OMNI_ORIGIN", "https://alpha-omni.fde2e.com");
    vi.stubEnv("VITE_SKILLS_ORIGIN", "https://alpha-skills.fde2e.com/");
    expect(externalUrl(appDirectoryEntry("tokenapi")!)).toBe("https://alpha-token-api.fde2e.com/");
    expect(externalUrl(appDirectoryEntry("omni")!)).toBe("https://alpha-omni.fde2e.com/");
    expect(externalUrl(appDirectoryEntry("skills")!)).toBe("https://alpha-skills.fde2e.com/");
  });
});

describe("safeExternalHref / externalUrl 只接受 https 外部绝对地址", () => {
  it("拒绝 http、javascript:、相对路径、内部域（hive/account）与非 URL", () => {
    expect(safeExternalHref("https://chat.fde2e.com")).toBe("https://chat.fde2e.com/");
    expect(safeExternalHref("http://chat.fde2e.com")).toBeNull();
    expect(safeExternalHref("javascript:alert(1)")).toBeNull();
    expect(safeExternalHref("/apps")).toBeNull();
    expect(safeExternalHref("//chat.fde2e.com")).toBeNull();
    expect(safeExternalHref("not a url")).toBeNull();
    expect(safeExternalHref("https://user:pass@chat.fde2e.com")).toBeNull();
    expect(safeExternalHref("https://hive.fde2e.com/")).toBeNull();
    expect(safeExternalHref("https://account.fde2e.com/")).toBeNull();
    expect(safeExternalHref("https://alpha-hive.fde2e.com/")).toBeNull();
    expect(safeExternalHref("https://local-account.fde2e.com/")).toBeNull();
  });

  it("env 被污染成非 https / 相对 / 内部域时 externalUrl 返回 null（不产生死链）", () => {
    for (const bad of [
      "http://chat.fde2e.com",
      "/relative",
      "https://hive.fde2e.com",
      "https://account.fde2e.com",
      "javascript:alert(1)",
    ]) {
      vi.stubEnv("VITE_TOKENAPI_ORIGIN", bad);
      expect(externalUrl(appDirectoryEntry("tokenapi")!)).toBeNull();
    }
  });
});
