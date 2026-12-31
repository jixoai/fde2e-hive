// FDE2E Hive web —— 管理端「应用中心」页单测（总览合并 / 编辑公开信息 / 上传图标 / 发布 / 五态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AdminCenterPage } from "@/routes/admin/center-page";
import type { CenterApp, CenterIcon } from "@/lib/api";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const APP: CenterApp = {
  key: "account",
  name: "FDE2E 账号",
  summary: "统一登录中心与用户端",
  description: "账号站是 FDE2E 的统一登录中心与用户端。",
  category: "hub",
  kind: "app",
  publisherId: "fde2e",
  keywords: ["账号", "登录"],
  inCenter: false,
  inIconLibrary: false,
  latestVersion: "",
  availability: "",
  iconSha256: "",
  iconMasterSha256: "",
  iconSizes: [],
  hasLocal: true,
  localUpdatedBy: "admin",
  publishState: "unpublished",
  local: {
    key: "account",
    name: "FDE2E 账号",
    summary: "统一登录中心与用户端",
    description: "账号站是 FDE2E 的统一登录中心与用户端。",
    category: "hub",
    kind: "app",
    publisherId: "fde2e",
    keywords: ["账号", "登录"],
    updatedBy: "admin",
    updatedAt: "2026-12-31T00:00:00.000Z",
  },
};

const CENTER_APP: CenterApp = {
  ...APP,
  key: "center",
  name: "FDE2E Center",
  summary: "安装、升级与管理 FDE2E 全家应用",
  category: "hub",
  inCenter: true,
  inIconLibrary: true,
  latestVersion: "0.1.17",
  iconSha256: "1".repeat(64),
  hasLocal: false,
  publishState: "none",
  local: undefined,
};

const ICON: CenterIcon = {
  key: "account",
  name: "FDE2E 账号",
  sha256: "",
  masterSha256: "",
  sizes: [16, 32, 64, 128, 256, 512, 1024],
  inCenter: false,
  hasLocal: true,
  localSha256: "a".repeat(64),
  localMasterSha256: "b".repeat(64),
  width: 1024,
  height: 1024,
  localUpdatedBy: "admin",
  publishState: "unpublished",
  previewUrl: "/api/admin/center/icons/account/preview",
};

const CENTER_ICON: CenterIcon = {
  key: "chat",
  name: "Chat",
  sha256: "c".repeat(64),
  masterSha256: "d".repeat(64),
  sizes: [16, 32, 64, 128, 256, 512, 1024],
  inCenter: true,
  hasLocal: false,
  localSha256: "",
  localMasterSha256: "",
  width: 0,
  height: 0,
  localUpdatedBy: "",
  publishState: "none",
  previewUrl: "",
};

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const fetchMock = vi.fn<typeof fetch>();

function mockApi(overrides: {
  apps?: () => Response;
  icons?: () => Response;
  putApp?: () => Response;
  publishApp?: () => Response;
  uploadIcon?: () => Response;
  publishIcon?: () => Response;
} = {}) {
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    if (url === "/api/admin/center/apps" && method === "GET") {
      return Promise.resolve(
        overrides.apps?.() ??
          json({
            items: [CENTER_APP, APP],
            degraded: [],
            centerOrigin: "https://center.fde2e.com",
            publishConfigured: true,
            revision: "rev-1",
            generatedAt: "2026-12-20T06:39:44Z",
          }),
      );
    }
    if (url === "/api/admin/center/icons" && method === "GET") {
      return Promise.resolve(
        overrides.icons?.() ??
          json({
            items: [ICON, CENTER_ICON],
            degraded: [],
            centerOrigin: "https://center.fde2e.com",
            publishConfigured: true,
          }),
      );
    }
    if (url === "/api/admin/center/apps/account" && method === "PUT") {
      return Promise.resolve(
        overrides.putApp?.() ?? json({ ok: true, app: { ...APP.local } }),
      );
    }
    if (url === "/api/admin/center/apps/account/publish" && method === "POST") {
      return Promise.resolve(
        overrides.publishApp?.() ??
          json({
            ok: true,
            key: "account",
            publishPath: "/api/v1/app-public/account.json",
            bytes: 512,
            publishedAt: "2026-12-31T00:00:00.000Z",
          }),
      );
    }
    if (url.startsWith("/api/admin/center/icons/account") && method === "POST") {
      return Promise.resolve(
        overrides.uploadIcon?.() ??
          json({ ok: true, key: "account", icon: ICON }),
      );
    }
    if (url === "/api/admin/center/icons/account/publish" && method === "POST") {
      return Promise.resolve(
        overrides.publishIcon?.() ??
          json({
            ok: true,
            key: "account",
            publishPath: "/icons/account/{16..1024}.png",
            bytes: 1000,
            publishedAt: "2026-12-31T00:00:00.000Z",
          }),
      );
    }
    return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
  });
  vi.stubGlobal("fetch", fetchMock);
}

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <AdminCenterPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function bodyOf(url: string, method: string) {
  const call = fetchMock.mock.calls.find(
    ([input, init]) =>
      String(input) === url && ((init as RequestInit | undefined)?.method ?? "GET") === method,
  );
  return call ? JSON.parse(String((call[1] as RequestInit).body ?? "null")) : null;
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AdminCenterPage", () => {
  it("加载骨架 → 合并展示中心应用与本地登记，不渲染英文枚举", async () => {
    mockApi();
    renderPage();
    expect(await screen.findByText("FDE2E Center")).toBeInTheDocument();
    expect(await screen.findByText("FDE2E 账号")).toBeInTheDocument();
    expect(screen.getAllByText("应用中心").length).toBeGreaterThan(0);
    // 中文映射：分类/状态/kind 都不出现英文原值
    expect(screen.getAllByText("中心").length).toBeGreaterThan(0);
    expect(screen.getAllByText("待发布").length).toBeGreaterThan(0);
    expect(screen.queryByText("unpublished")).toBeNull();
    expect(screen.queryByText("hub")).toBeNull();
    expect(screen.queryByText("none")).toBeNull();
    expect(screen.getByText(/最新版本 0\.1\.17/)).toBeInTheDocument();
  });

  it("空态：应用目录为空提示登记；图标库为空可跳回应用目录", async () => {
    mockApi({
      apps: () =>
        json({
          items: [],
          degraded: [],
          centerOrigin: "https://center.fde2e.com",
          publishConfigured: true,
          revision: "",
          generatedAt: "",
        }),
      icons: () =>
        json({
          items: [],
          degraded: [],
          centerOrigin: "https://center.fde2e.com",
          publishConfigured: true,
        }),
    });
    renderPage();
    expect(await screen.findByText("应用中心还没有应用")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "图标库" }));
    expect(await screen.findByText("图标库还没有条目")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "去应用目录" }));
    expect(await screen.findByText("应用中心还没有应用")).toBeInTheDocument();
  });

  it("可重试错误态：展示 ErrorState 并可重试恢复", async () => {
    let failOnce = true;
    mockApi({
      apps: () => {
        if (failOnce) {
          failOnce = false;
          return json({ code: "E_APP_UNAVAILABLE", message: "应用中心暂时不可用" }, 503);
        }
        return json({
          items: [APP],
          degraded: [],
          centerOrigin: "https://center.fde2e.com",
          publishConfigured: true,
          revision: "rev-1",
          generatedAt: "",
        });
      },
    });
    renderPage();
    expect(await screen.findByText("应用中心暂时无法加载")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByText("FDE2E 账号")).toBeInTheDocument();
  });

  it("降级提示：中心读取失败时提示部分数据缺失但仍显示本地登记", async () => {
    mockApi({
      apps: () =>
        json({
          items: [APP],
          degraded: ["manifest", "icons"],
          centerOrigin: "https://center.fde2e.com",
          publishConfigured: true,
          revision: "",
          generatedAt: "",
        }),
    });
    renderPage();
    expect(await screen.findByText("部分中心数据读取失败")).toBeInTheDocument();
    expect(screen.getByText("FDE2E 账号")).toBeInTheDocument();
  });

  it("未配置发布目录：展示只读提示，发布按钮对未登记应用禁用", async () => {
    mockApi({
      apps: () =>
        json({
          items: [APP, CENTER_APP],
          degraded: [],
          centerOrigin: "https://center.fde2e.com",
          publishConfigured: false,
          revision: "rev-1",
          generatedAt: "",
        }),
    });
    renderPage();
    expect(await screen.findByText("当前部署只读：未挂载应用中心发布目录")).toBeInTheDocument();
    // center 应用没有本地登记 → 发布信息/发布图标按钮禁用
    const publishInfoButtons = screen.getAllByRole("button", { name: /发布信息/ });
    expect(publishInfoButtons.some((button) => (button as HTMLButtonElement).disabled)).toBe(true);
  });

  it("编辑公开信息：保存 PUT body 字段并刷新", async () => {
    mockApi();
    renderPage();
    expect(await screen.findByText("FDE2E 账号")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /编辑信息/ })[1]);
    const dialog = await screen.findByRole("dialog", { name: /编辑「FDE2E 账号」公开信息/ });
    const nameInput = withinDialog(dialog).getByLabelText("应用名称");
    fireEvent.change(nameInput, { target: { value: "FDE2E 账号中心" } });
    fireEvent.change(withinDialog(dialog).getByLabelText("一句话简介"), {
      target: { value: "统一登录中心与用户端" },
    });
    fireEvent.change(withinDialog(dialog).getByLabelText("关键词"), {
      target: { value: "账号，登录, 中心" },
    });
    fireEvent.click(withinDialog(dialog).getByRole("button", { name: "保存登记" }));
    await waitFor(() => expect(bodyOf("/api/admin/center/apps/account", "PUT")).not.toBeNull());
    const body = bodyOf("/api/admin/center/apps/account", "PUT");
    expect(body).toEqual({
      name: "FDE2E 账号中心",
      summary: "统一登录中心与用户端",
      description: "账号站是 FDE2E 的统一登录中心与用户端。",
      category: "hub",
      kind: "app",
      publisherId: "fde2e",
      keywords: ["账号", "登录", "中心"],
    });
  });

  it("编辑公开信息：必填项为空时给出字段错误，不发请求", async () => {
    mockApi();
    renderPage();
    expect(await screen.findByText("FDE2E 账号")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /编辑信息/ })[1]);
    const dialog = await screen.findByRole("dialog", { name: /编辑「FDE2E 账号」公开信息/ });
    fireEvent.change(withinDialog(dialog).getByLabelText("应用名称"), {
      target: { value: "" },
    });
    fireEvent.click(withinDialog(dialog).getByRole("button", { name: "保存登记" }));
    expect(await withinDialog(dialog).findByText("请填写应用名称")).toBeInTheDocument();
    expect(bodyOf("/api/admin/center/apps/account", "PUT")).toBeNull();
  });

  it("发布公开信息：POST /publish 并刷新列表", async () => {
    mockApi();
    renderPage();
    expect(await screen.findByText("FDE2E 账号")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /发布信息/ })[1]);
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([input, init]) =>
            String(input) === "/api/admin/center/apps/account/publish" &&
            (init as RequestInit | undefined)?.method === "POST",
        ),
      ).toBe(true),
    );
  });

  it("上传图标：选择 PNG 发送原始字节到 /icons/{key}，超过 8 MiB 本地拦截", async () => {
    mockApi();
    renderPage();
    expect(await screen.findByText("FDE2E 账号")).toBeInTheDocument();
    const input = screen.getByLabelText('上传「FDE2E 账号」图标') as HTMLInputElement;
    const file = new File([new Uint8Array([0x89, 0x50, 0x4e, 0x47])], "account.png", {
      type: "image/png",
    });
    fireEvent.change(input, { target: { files: [file] } });
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url).startsWith("/api/admin/center/icons/account") &&
            (init as RequestInit | undefined)?.method === "POST",
        ),
      ).toBe(true),
    );
    const call = fetchMock.mock.calls.find(
      ([url, init]) =>
        String(url).startsWith("/api/admin/center/icons/account") &&
        (init as RequestInit | undefined)?.method === "POST",
    );
    expect(call).toBeTruthy();
    const headers = ((call as [string, RequestInit])[1].headers as Headers);
    expect(headers.get("Content-Type")).toBe("image/png");

    // Oversize file rejected before any request.
    fetchMock.mockClear();
    const huge = new File([new Uint8Array(8 * 1024 * 1024 + 1)], "huge.png", {
      type: "image/png",
    });
    fireEvent.change(input, { target: { files: [huge] } });
    expect(await screen.findByText("图标母图超过 8 MiB，请压缩或缩小后重试")).toBeInTheDocument();
    expect(
      fetchMock.mock.calls.some(
        ([url, init]) =>
          String(url).startsWith("/api/admin/center/icons/") &&
          (init as RequestInit | undefined)?.method === "POST",
      ),
    ).toBe(false);
  });

  it("发布图标：POST /icons/{key}/publish；图标库 tab 展示条目与尺寸档", async () => {
    mockApi();
    renderPage();
    expect(await screen.findByText("FDE2E 账号")).toBeInTheDocument();
    const publishIconButton = screen
      .getAllByRole("button", { name: /发布图标/ })
      .find((button) => !(button as HTMLButtonElement).disabled);
    expect(publishIconButton).toBeTruthy();
    fireEvent.click(publishIconButton!);
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === "/api/admin/center/icons/account/publish" &&
            (init as RequestInit | undefined)?.method === "POST",
        ),
      ).toBe(true),
    );
    fireEvent.click(screen.getByRole("tab", { name: "图标库" }));
    expect(await screen.findByText("Chat")).toBeInTheDocument();
    expect(screen.getAllByText(/尺寸档：16 \/ 32 \/ 64/).length).toBeGreaterThan(0);
    expect(screen.getByText("中心已收录")).toBeInTheDocument();
  });
});

function withinDialog(dialog: HTMLElement) {
  return {
    getByLabelText: (label: string) => within(dialog).getByLabelText(label),
    getByRole: (role: string, options?: { name?: RegExp | string }) =>
      within(dialog).getByRole(role as never, options),
    findByText: (text: string) => within(dialog).findByText(text),
  };
}
