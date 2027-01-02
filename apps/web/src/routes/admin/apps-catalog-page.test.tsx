// FDE2E Hive web —— 管理端 · 应用目录（外部应用链接）/apps 单测
//
// Owner 2027-01-02：/apps 改为外部应用链接目录 —— 只展示 5 张外部站点卡（chat / tokenapi /
// center / omni / skills），外链 https + target=_blank + rel=noopener noreferrer，无「管理应用」
// 按钮、无 AppManageDialog、无内部 Hive 子应用；管理能力迁至 /apps/manage（apps-manage-page.test）。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { AdminAppsPage } from "@/routes/admin/apps-catalog-page";
import { INTERNAL_HIVE_APP_KEYS } from "@/lib/app-directory";
import { ChromeTitleProbe } from "@/test/list-harness";

const fetchMock = vi.fn<typeof fetch>();

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <PageChromeProvider>
          <ChromeTitleProbe />
          <AdminAppsPage />
        </PageChromeProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

const EXTERNAL_CARDS = [
  { name: "Chat", href: "https://chat.fde2e.com/", key: "chat", category: "产品应用" },
  { name: "TokenAPI", href: "https://token-api.fde2e.com/", key: "tokenapi", category: "产品应用" },
  { name: "FDE2E 中心", href: "https://center.fde2e.com/", key: "center", category: "中心" },
  { name: "FDE2E Omni", href: "https://omni.fde2e.com/", key: "omni", category: "产品应用" },
  { name: "FDE2E Skills", href: "https://skills.fde2e.com/", key: "skills", category: "集成服务" },
] as const;

describe("AdminAppsPage（/apps 外部应用目录）", () => {
  it("只渲染 5 张外部应用卡，页头注册标题「应用目录」，不发任何 admin apps 请求", () => {
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    expect(screen.getByRole("heading", { level: 1, name: "应用目录" })).toBeInTheDocument();
    const cards = document.querySelectorAll('[data-slot="card"]');
    expect(cards.length).toBe(5);
    expect(document.querySelectorAll("[data-app-key]").length).toBe(5);
    for (const card of EXTERNAL_CARDS) {
      expect(screen.getByText(card.name)).toBeInTheDocument();
    }
    /* 本地单源，不依赖后端 admin apps。 */
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("每张卡主按钮为外链 <a>：href=https 绝对地址、target=_blank、rel=noopener noreferrer，无「管理应用」按钮", () => {
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    for (const card of EXTERNAL_CARDS) {
      const link = screen.getByRole("button", { name: `打开 ${card.name}` });
      expect(link.tagName).toBe("A");
      expect(link.getAttribute("href")).toBe(card.href);
      expect(new URL(link.getAttribute("href")!).protocol).toBe("https:");
      expect(link.getAttribute("target")).toBe("_blank");
      expect(link.getAttribute("rel")).toBe("noopener noreferrer");
      expect(link.getAttribute("rel")).toContain("noopener");
    }
    expect(screen.queryByRole("button", { name: /管理应用/ })).toBeNull();
    expect(screen.queryByText("管理应用")).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("不展示任何内部 Hive 子应用（bugsinK/skills-hive/magpie/models/contact/pay/tunnels/domains/webrtc/dive/chat-config/tokens/mail）", () => {
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    const cardKeys = Array.from(document.querySelectorAll("[data-app-key]")).map((el) =>
      el.getAttribute("data-app-key"),
    );
    for (const internal of INTERNAL_HIVE_APP_KEYS) {
      expect(cardKeys).not.toContain(internal);
    }
    for (const hiddenName of [
      "Bugsink",
      "Magpie 服务",
      "模型管理",
      "联系线索",
      "交易",
      "隧道",
      "域名",
      "WebRTC",
      "Dive 远程配置",
      "Token API 管理",
      "工作邮箱",
    ]) {
      expect(screen.queryByText(hiddenName)).toBeNull();
    }
    /* 卡片 key 恰为 5 个外部站点。 */
    expect(cardKeys.sort()).toEqual(["center", "chat", "omni", "skills", "tokenapi"]);
  });

  it("卡片含分类中文标签与描述，不渲染英文分类值", () => {
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    expect(screen.getAllByText("产品应用").length).toBe(3);
    expect(screen.getByText("中心")).toBeInTheDocument();
    expect(screen.getByText("集成服务")).toBeInTheDocument();
    expect(screen.getByText("团队对话与编程助手")).toBeInTheDocument();
    expect(screen.getByText("模型调用接入服务")).toBeInTheDocument();
    expect(screen.queryByText("product")).toBeNull();
    expect(screen.queryByText("integration")).toBeNull();
    expect(screen.queryByText("hub")).toBeNull();
  });

  it("5 张卡每张都渲染 AppIcon（位于标题前、aria-hidden）；图标库在册 5 个 key 全部渲染官方母图", () => {
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    const cards = document.querySelectorAll('[data-slot="card"]');
    const icons = document.querySelectorAll('[data-slot="app-icon"]');
    expect(cards.length).toBe(5);
    expect(icons.length).toBe(5);
    for (const card of cards) {
      const icon = card.querySelector('[data-slot="card-header"] [data-slot="app-icon"]');
      const title = card.querySelector('[data-slot="card-title"]');
      expect(icon).not.toBeNull();
      expect(title).not.toBeNull();
      expect(icon?.getAttribute("aria-hidden")).toBe("true");
      expect(
        icon && title ? icon.compareDocumentPosition(title) & Node.DOCUMENT_POSITION_FOLLOWING : 0,
      ).toBeTruthy();
    }
    const iconOf = (name: string) => {
      const card = screen.getByText(name).closest('[data-slot="card"]');
      return card?.querySelector('[data-slot="app-icon"]') ?? null;
    };
    /* 图标库在册 key：chat / tokenapi / center / omni / skills 均渲染官方母图 img。 */
    for (const card of EXTERNAL_CARDS) {
      const icon = iconOf(card.name);
      const img = icon?.querySelector("img");
      expect(img?.getAttribute("src")).toBe(`https://center.fde2e.com/icons/${card.key}/64.png`);
    }
    expect(document.querySelectorAll('[data-slot="app-icon"] img').length).toBe(5);
  });

  it("自定义 origin env（VITE_TOKENAPI_ORIGIN / VITE_OMNI_ORIGIN / VITE_SKILLS_ORIGIN / VITE_CHAT_ORIGIN / VITE_CENTER_ORIGIN）覆盖外链", () => {
    vi.stubEnv("VITE_CHAT_ORIGIN", "https://alpha-chat.fde2e.com");
    vi.stubEnv("VITE_TOKENAPI_ORIGIN", "https://alpha-token-api.fde2e.com");
    vi.stubEnv("VITE_CENTER_ORIGIN", "https://alpha-center.fde2e.com");
    vi.stubEnv("VITE_OMNI_ORIGIN", "https://alpha-omni.fde2e.com");
    vi.stubEnv("VITE_SKILLS_ORIGIN", "https://alpha-skills.fde2e.com");
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    for (const [name, href] of [
      ["Chat", "https://alpha-chat.fde2e.com/"],
      ["TokenAPI", "https://alpha-token-api.fde2e.com/"],
      ["FDE2E 中心", "https://alpha-center.fde2e.com/"],
      ["FDE2E Omni", "https://alpha-omni.fde2e.com/"],
      ["FDE2E Skills", "https://alpha-skills.fde2e.com/"],
    ] as const) {
      expect(screen.getByRole("button", { name: `打开 ${name}` }).getAttribute("href")).toBe(href);
    }
  });

  it("env 指向内部域/非 https 时该卡不渲染（不产生死链）", () => {
    vi.stubEnv("VITE_TOKENAPI_ORIGIN", "https://hive.fde2e.com");
    vi.stubEnv("VITE_SKILLS_ORIGIN", "http://skills.fde2e.com");
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    expect(screen.queryByText("TokenAPI")).toBeNull();
    expect(screen.queryByText("FDE2E Skills")).toBeNull();
    expect(document.querySelectorAll('[data-slot="card"]').length).toBe(3);
  });

  it("触控面：外链按钮带 max-md:h-11 与 pointer-coarse:h-11；390 不出现管理入口", () => {
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    const link = screen.getByRole("button", { name: "打开 Chat" });
    expect(link.className).toContain("max-md:h-11");
    expect(link.className).toContain("pointer-coarse:h-11");
    const directory = document.querySelector('[data-slot="external-app-directory"]');
    expect(directory).not.toBeNull();
    /* 外链按钮本身为 role=button 的 <a>（Base UI 标准）；这里断言除「打开」外无其它操作按钮（无「管理应用」）。 */
    const buttons = within(directory as HTMLElement)
      .getAllByRole("button")
      .filter((el) => !el.getAttribute("aria-label")?.startsWith("打开 "));
    expect(buttons).toHaveLength(0);
  });
});
