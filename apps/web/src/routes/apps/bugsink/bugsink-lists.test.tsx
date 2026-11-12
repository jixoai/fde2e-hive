// FDE2E Hive web —— 错误监控四屏单测（列表组：项目列表 / 问题列表 / 容器路由）
//
// 覆盖：成功渲染、五态（加载/空/错误/无权限/成功中的四类可断言）、状态 Tabs、搜索防抖、
// 游标翻页、批量选择上限（50）、批量处置调用、批量静默周期体、只读账号、390 卡片化。
import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { Route, Routes } from "react-router";

import { BugsinkApp } from "@/routes/apps/bugsink-app";
import { BugsinkIssuesPage } from "@/routes/apps/bugsink/issues-page";
import { BugsinkProjectsPage } from "@/routes/apps/bugsink/projects-page";
import type { BugsinkIssue } from "@/lib/bugsink-api";
import {
  json,
  makeMe,
  mountApi,
  mountMobileViewport,
  renderPage,
  resetViewport,
} from "@/test/list-harness";
import {
  capabilitiesOf,
  makeIssue,
  makeProject,
  pageOf,
} from "@/test/bugsink-fixtures";

const READ = "bugtracker:read";
const TRIAGE = "bugtracker:triage";

type Handler = (url: URL, init: RequestInit) => Response;

/** 挂 fetch 桩：`/api/auth/me` 固定给能力集，其余交 handler。 */
function mountBugsink(
  handler: Handler,
  options: { capabilities?: string[]; username?: string } = {},
) {
  const capabilities = options.capabilities ?? [READ];
  const api = mountApi((url, init) => {
    const parsed = new URL(url, "http://localhost");
    if (parsed.pathname === "/api/auth/me") {
      return json({
        ...makeMe({ username: options.username ?? "alice" }),
        capabilities: capabilitiesOf(...capabilities),
      });
    }
    return handler(parsed, init);
  });
  return api;
}

function issueListUrl(calls: string[], predicate: (url: URL) => boolean = () => true): string[] {
  return calls.filter((call) => {
    const parsed = new URL(call, "http://localhost");
    return parsed.pathname === "/api/apps/bugsink/issues" && predicate(parsed);
  });
}

describe("错误监控 · 项目列表", () => {
  it("渲染项目、两种事件计数与进入问题列表的链接", async () => {
    mountBugsink(() =>
      json({
        items: [
          makeProject(),
          makeProject({
            id: 9,
            slug: "hive-api",
            name: "Hive API",
            visibility: "public",
            digestedEventCount: 12,
            storedEventCount: 9,
          }),
        ],
      }),
    );
    renderPage(<BugsinkProjectsPage />, { route: "/apps/bugsink" });

    expect(await screen.findByText("Omni Web")).toBeInTheDocument();
    expect(screen.getByText("omni-web")).toBeInTheDocument();
    expect(screen.getByText("1,234")).toBeInTheDocument();
    expect(screen.getByText("1,200")).toBeInTheDocument();
    expect(screen.getByText("Hive API")).toBeInTheDocument();
    expect(screen.getByText("公开")).toBeInTheDocument();

    expect(screen.getByRole("link", { name: "Omni Web" })).toHaveAttribute(
      "href",
      "/apps/bugsink/issues?project=7",
    );
    // Button + render={<Link/>} 在当前官方底座里是 `a role="button"`（仓库既有模式）
    expect(screen.getByRole("button", { name: /查看全部问题/ })).toHaveAttribute(
      "href",
      "/apps/bugsink/issues",
    );
    expect(screen.getByRole("button", { name: /接入指引/ })).toHaveAttribute(
      "href",
      "/apps/bugsink/setup",
    );
  });

  it("空项目：给出接入指引而不是「暂无数据」", async () => {
    mountBugsink(() => json({ items: [] }));
    renderPage(<BugsinkProjectsPage />, { route: "/apps/bugsink" });

    expect(await screen.findByText("还没有错误监控项目")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /查看接入指引/ })).toHaveAttribute(
      "href",
      "/apps/bugsink/setup",
    );
    // 0 行不渲染页脚计数
    expect(screen.queryByText(/共 0 个项目/)).not.toBeInTheDocument();
  });

  it("应用未配置：人话错误 + 可重试，不吐上游原文", async () => {
    let attempts = 0;
    mountBugsink(() => {
      attempts += 1;
      return json({ code: "E_APP_NOT_CONFIGURED", message: "该应用尚未接入 Hive" }, 503);
    });
    renderPage(<BugsinkProjectsPage />, { route: "/apps/bugsink" });

    expect(await screen.findByText("错误监控暂时无法加载")).toBeInTheDocument();
    expect(
      screen.getByText(/该应用还没有完成 Hive 侧配置/),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /重试/ }));
    await waitFor(() => expect(attempts).toBeGreaterThan(1));
  });

  it("搜索过滤：无匹配时给清空动作", async () => {
    mountBugsink(() => json({ items: [makeProject(), makeProject({ id: 9, name: "Hive API", slug: "hive-api" })] }));
    renderPage(<BugsinkProjectsPage />, { route: "/apps/bugsink" });

    const search = await screen.findByRole("textbox", { name: "搜索项目" });
    fireEvent.change(search, { target: { value: "hive" } });
    expect(screen.queryByText("Omni Web")).not.toBeInTheDocument();
    expect(screen.getByText("Hive API")).toBeInTheDocument();

    fireEvent.change(search, { target: { value: "zzz" } });
    expect(screen.getByText("没有匹配的项目")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "清空搜索" }));
    expect(screen.getByText("Omni Web")).toBeInTheDocument();
  });

  it("无 bugtracker:read：就地权限态且不请求项目接口", async () => {
    const api = mountBugsink(() => json({ items: [] }), { capabilities: [] });
    renderPage(<BugsinkProjectsPage />, { route: "/apps/bugsink" });

    expect(await screen.findByText("当前账号没有错误监控权限")).toBeInTheDocument();
    expect(api.calls.some((call) => call.includes("/api/apps/bugsink/projects"))).toBe(false);
  });
});

describe("错误监控 · 问题列表", () => {
  it("默认按未处理拉取并渲染两种计数与 release", async () => {
    const api = mountBugsink(() => json(pageOf([makeIssue()])));
    renderPage(<BugsinkIssuesPage />, { route: "/apps/bugsink/issues" });

    expect(await screen.findByText("OMNI-WEB-8")).toBeInTheDocument();
    expect(screen.getByText(/Cannot read properties/)).toBeInTheDocument();
    expect(screen.getByText("落库 40")).toBeInTheDocument();
    expect(screen.getByText("v1.5.0")).toBeInTheDocument();

    const urls = issueListUrl(api.calls);
    expect(urls.length).toBe(1);
    const parsed = new URL(urls[0], "http://localhost");
    expect(parsed.searchParams.get("status")).toBe("unresolved");
    expect(parsed.searchParams.get("sort")).toBe("last_seen");
  });

  it("状态 Tabs 切换即改上游状态并写入 URL", async () => {
    const api = mountBugsink((url) => {
      const status = url.searchParams.get("status");
      return json(pageOf(status === "resolved" ? [makeIssue({ friendlyId: "OMNI-WEB-9", isResolved: true })] : [makeIssue()]));
    });
    renderPage(<BugsinkIssuesPage />, { route: "/apps/bugsink/issues" });

    expect(await screen.findByText("OMNI-WEB-8")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "已解决" }));

    expect(await screen.findByText("OMNI-WEB-9")).toBeInTheDocument();
    await waitFor(() =>
      expect(issueListUrl(api.calls, (url) => url.searchParams.get("status") === "resolved").length).toBe(1),
    );

    fireEvent.click(screen.getByRole("tab", { name: "已静默" }));
    await waitFor(() =>
      expect(issueListUrl(api.calls, (url) => url.searchParams.get("status") === "muted").length).toBe(1),
    );
  });

  it("搜索防抖 300ms 后才发请求", async () => {
    const api = mountBugsink(() => json(pageOf([makeIssue()])));
    renderPage(<BugsinkIssuesPage />, { route: "/apps/bugsink/issues" });

    const search = await screen.findByRole("textbox", { name: "搜索问题" });
    fireEvent.change(search, { target: { value: "session" } });

    // 防抖窗口内不应立刻带 q 请求
    await new Promise((resolve) => setTimeout(resolve, 80));
    expect(issueListUrl(api.calls, (url) => url.searchParams.get("q") === "session").length).toBe(0);

    await waitFor(
      () =>
        expect(
          issueListUrl(api.calls, (url) => url.searchParams.get("q") === "session").length,
        ).toBe(1),
      { timeout: 2000 },
    );
  });

  it("游标翻页：加载更多追加下一页并提示已到末尾", async () => {
    const api = mountBugsink((url) => {
      const cursor = url.searchParams.get("cursor");
      if (cursor === "c2") {
        return json(pageOf([makeIssue({ friendlyId: "OMNI-WEB-9", id: "issue-2" })]));
      }
      return json(pageOf([makeIssue()], { nextCursor: "c2", hasMore: true }));
    });
    renderPage(<BugsinkIssuesPage />, { route: "/apps/bugsink/issues" });

    expect(await screen.findByText("OMNI-WEB-8")).toBeInTheDocument();
    expect(screen.getByText(/还有更多/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /加载更多/ }));
    expect(await screen.findByText("OMNI-WEB-9")).toBeInTheDocument();
    expect(screen.getByText(/已到末尾/)).toBeInTheDocument();
    expect(issueListUrl(api.calls, (url) => url.searchParams.get("cursor") === "c2").length).toBe(1);
  });

  it("批量选择上限 50：全选截断且提交 50 条", async () => {
    const many: BugsinkIssue[] = Array.from({ length: 60 }, (_, index) =>
      makeIssue({ id: `issue-${index}`, friendlyId: `OMNI-WEB-${index + 1}` }),
    );
    const api = mountBugsink((url, init) => {
      if (url.pathname === "/api/apps/bugsink/issues/batch") {
        const body = JSON.parse(String(init.body)) as { items: Array<{ issueId: string; action: string }> };
        return json({ items: [], okCount: body.items.length, failedCount: 0 });
      }
      return json(pageOf(many));
    }, { capabilities: [READ, TRIAGE] });
    renderPage(<BugsinkIssuesPage />, { route: "/apps/bugsink/issues" });

    expect(await screen.findByText("OMNI-WEB-1")).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("checkbox", { name: "选择当前列表的全部问题（最多 50 个）" }),
    );

    expect(screen.getByText("已选择 50 个问题")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "标记已解决" }));
    await waitFor(() =>
      expect(api.calls.some((call) => call.endsWith("/api/apps/bugsink/issues/batch"))).toBe(true),
    );
    const batchCall = api.calls.find((call) => call.endsWith("/api/apps/bugsink/issues/batch"));
    const body = JSON.parse(String(api.initOf(batchCall as string).body)) as {
      items: Array<{ issueId: string; action: string }>;
    };
    expect(body.items).toHaveLength(50);
    expect(body.items.every((item) => item.action === "resolve")).toBe(true);
    await waitFor(() => expect(screen.queryByText(/已选择 50 个问题/)).not.toBeInTheDocument());
  });

  it("批量静默：带周期体逐条调用单条动作接口", async () => {
    const api = mountBugsink((url) => {
      if (url.pathname.endsWith("/actions/mute-for")) {
        return json({ ok: true, friendlyId: "OMNI-WEB-8", action: "mute-for" });
      }
      if (url.pathname === "/api/apps/bugsink/issues/batch") {
        return json({ items: [], okCount: 0, failedCount: 0 });
      }
      return json(pageOf([makeIssue()]));
    }, { capabilities: [READ, TRIAGE] });
    renderPage(<BugsinkIssuesPage />, { route: "/apps/bugsink/issues" });

    fireEvent.click(await screen.findByRole("checkbox", { name: "选择 OMNI-WEB-8" }));
    fireEvent.click(screen.getByRole("button", { name: /静默/ }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "静默 1 天" }));

    await waitFor(() =>
      expect(
        api.calls.some((call) => call.endsWith("/api/apps/bugsink/issues/OMNI-WEB-8/actions/mute-for")),
      ).toBe(true),
    );
    const call = api.calls.find((item) => item.endsWith("/actions/mute-for")) as string;
    expect(JSON.parse(String(api.initOf(call).body))).toEqual({
      periodName: "day",
      nrOfPeriods: 1,
    });
  });

  it("只读账号：不渲染选择框与批量动作", async () => {
    mountBugsink(() => json(pageOf([makeIssue()])), { capabilities: [READ] });
    renderPage(<BugsinkIssuesPage />, { route: "/apps/bugsink/issues" });

    expect(await screen.findByText("OMNI-WEB-8")).toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "标记已解决" })).not.toBeInTheDocument();
  });

  it("限流错误：给等待时间而不是裸状态码", async () => {
    mountBugsink(() => json({ code: "E_RATE_LIMITED", message: "应用请求过于频繁，请稍后重试" }, 429));
    renderPage(<BugsinkIssuesPage />, { route: "/apps/bugsink/issues" });

    expect(await screen.findByText("问题列表暂时无法加载")).toBeInTheDocument();
    expect(screen.getByText(/请1 分钟后再试/)).toBeInTheDocument();
  });

  it("390 视口：列表转为卡片，不渲染表格 DOM", async () => {
    mountMobileViewport();
    try {
      mountBugsink(() => json(pageOf([makeIssue()])), { capabilities: [READ, TRIAGE] });
      renderPage(<BugsinkIssuesPage />, { route: "/apps/bugsink/issues" });

      // 能力门先等 /me，再挂列表查询；满载并行时给足两段异步时间
      expect(await screen.findByText("OMNI-WEB-8", undefined, { timeout: 4000 })).toBeInTheDocument();
      expect(screen.queryByRole("table")).not.toBeInTheDocument();
      expect(screen.getByRole("link", { name: /OMNI-WEB-8/ })).toHaveAttribute(
        "href",
        "/apps/bugsink/issues/OMNI-WEB-8",
      );
    } finally {
      resetViewport();
    }
  });
});

describe("错误监控 · 容器路由", () => {
  it("apps/bugsink/* 与子路径各自落到对应屏", async () => {
    mountBugsink((url) => {
      if (url.pathname === "/api/apps/bugsink/projects") {
        return json({ items: [makeProject()] });
      }
      if (url.pathname === "/api/apps/bugsink/setup/7") {
        return json({ slug: "omni-web", dsn: "https://key@errors.example.com/7" });
      }
      if (url.pathname === "/api/apps/bugsink/issues") {
        return json(pageOf([makeIssue()]));
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    }, { capabilities: [READ, TRIAGE, "bugtracker:manage"] });

    const view = renderPage(
      <Routes>
        <Route path="/apps/bugsink/*" element={<BugsinkApp />} />
      </Routes>,
      { route: "/apps/bugsink/setup" },
    );

    expect(await screen.findByRole("heading", { name: "接入向导" })).toBeInTheDocument();

    // 未知子路径回落到项目列表（不落白屏）
    view.unmount();
    renderPage(
      <Routes>
        <Route path="/apps/bugsink/*" element={<BugsinkApp />} />
      </Routes>,
      { route: "/apps/bugsink/unknown" },
    );
    expect(await screen.findByText("Omni Web")).toBeInTheDocument();
  });
});
