// FDE2E Hive web —— 错误监控详情/接入向导单测（B4/B5 的写路径与能力门）
//
// 覆盖：详情页原文堆栈、关键信息、处置动作、事件抽屉、历史时间线 + 评论刷新、
// 只读账号（无 triage）、404 错误态、无读权限不发请求；接入向导的 DSN/manage 门、
// 四语言片段与「不编造安装命令」。
import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { Route, Routes } from "react-router";

import { BugsinkIssueDetailPage } from "@/routes/apps/bugsink/issue-detail-page";
import { BugsinkSetupPage } from "@/routes/apps/bugsink/setup-page";
import type { BugsinkIssueDetail } from "@/lib/bugsink-api";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";
import {
  capabilitiesOf,
  makeEvent,
  makeHistory,
  makeIssue,
  makeProject,
  pageOf,
} from "@/test/bugsink-fixtures";

const READ = "bugtracker:read";
const TRIAGE = "bugtracker:triage";
const MANAGE = "bugtracker:manage";

type Handler = (url: URL, init: RequestInit) => Response;

function mountBugsink(handler: Handler, capabilities: string[] = [READ, TRIAGE]) {
  return mountApi((url, init) => {
    const parsed = new URL(url, "http://localhost");
    if (parsed.pathname === "/api/auth/me") {
      return json({
        ...makeMe({ username: "alice" }),
        capabilities: capabilitiesOf(...capabilities),
      });
    }
    return handler(parsed, init);
  });
}

function makeDetail(overrides: Partial<BugsinkIssueDetail> = {}): BugsinkIssueDetail {
  return {
    issue: makeIssue(),
    stacktraceMd:
      "TypeError: Cannot read properties of undefined (reading 'session')\n" +
      "    at getSession (/app/src/session.ts:42:11)\n" +
      "    at handler (/app/src/routes/agent.ts:88:5)",
    tags: [
      { key: "environment", value: "production", count: 42 },
      { key: "url", value: "https://omni.example.com/agent", count: 40 },
    ],
    tagsDegraded: false,
    stacktraceDegraded: false,
    ...overrides,
  };
}

function detailRoutes(handler: Handler) {
  return mountBugsink((url, init) => {
    const path = url.pathname;
    if (path === "/api/apps/bugsink/projects") return json({ items: [makeProject()] });
    if (path === "/api/apps/bugsink/issues/OMNI-WEB-8") {
      return handler(url, init);
    }
    if (path.endsWith("/events") && path.includes("/issues/")) {
      return json(pageOf([makeEvent()]));
    }
    if (path === "/api/apps/bugsink/events/evt-1") {
      return json({
        ...makeEvent(),
        stacktraceMd: "Error: event-frame\n    at main (/app/src/main.ts:1:1)",
        data: { environment: "production", user: { id: "u1" } },
      });
    }
    if (path.endsWith("/history")) return json(pageOf([makeHistory()]));
    if (path.endsWith("/actions/resolve")) {
      return json({ ok: true, friendlyId: "OMNI-WEB-8", action: "resolve" });
    }
    if (path.endsWith("/comments")) {
      return json({ ok: true, friendlyId: "OMNI-WEB-8" });
    }
    return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
  });
}

function renderDetail(route = "/apps/bugsink/issues/OMNI-WEB-8") {
  return renderPage(
    <Routes>
      <Route path="/apps/bugsink/issues/:friendlyId" element={<BugsinkIssueDetailPage />} />
    </Routes>,
    { route },
  );
}

describe("错误监控 · issue 详情", () => {
  it("渲染异常、关键信息与等宽原文堆栈（不做假 Markdown）", async () => {
    detailRoutes(() => json(makeDetail()));
    renderDetail();

    // 标题与堆栈原文各出现一次（原文是逐字文本，不做高亮替换）
    await waitFor(() =>
      expect(screen.getAllByText(/Cannot read properties/).length).toBeGreaterThanOrEqual(2),
    );
    expect(screen.getByText(/GET \/api\/agent\/session/)).toBeInTheDocument();
    expect(screen.getByText("关键信息")).toBeInTheDocument();
    expect(screen.getByText("归并次数")).toBeInTheDocument();
    expect(screen.getByText("Omni Web")).toBeInTheDocument();

    const frame = screen.getByText(/at getSession/);
    expect(frame.tagName).toBe("PRE");
    // 原文包含换行与缩进（不是 Markdown 渲染后的标题/列表）
    expect(frame.textContent).toContain("\n    at handler");
  });

  it("处置：标记已解决调用单条动作接口", async () => {
    const api = detailRoutes(() => json(makeDetail()));
    renderDetail();

    fireEvent.click(await screen.findByRole("button", { name: /标记已解决/ }));
    await waitFor(() =>
      expect(
        api.calls.some((call) =>
          call.endsWith("/api/apps/bugsink/issues/OMNI-WEB-8/actions/resolve"),
        ),
      ).toBe(true),
    );
  });

  it("事件：切到事件 tab 拉取列表，点行打开详情", async () => {
    const api = detailRoutes(() => json(makeDetail()));
    renderDetail();

    expect(await screen.findByText("关键信息")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "事件" }));

    expect(await screen.findByText("9f2c41a8d07b")).toBeInTheDocument();
    expect(
      api.calls.some((call) => call.includes("/api/apps/bugsink/issues/OMNI-WEB-8/events")),
    ).toBe(true);

    fireEvent.click(screen.getByText("9f2c41a8d07b"));
    expect(await screen.findByText("事件详情")).toBeInTheDocument();
    const frame = await screen.findByText(/at main/);
    expect(frame.tagName).toBe("PRE");
    expect(
      api.calls.some((call) => call.endsWith("/api/apps/bugsink/events/evt-1")),
    ).toBe(true);
  });

  it("历史：评论提交后刷新时间线并展示前缀说明", async () => {
    let historyCalls = 0;
    const api = mountBugsink((url) => {
      const path = url.pathname;
      if (path === "/api/apps/bugsink/projects") return json({ items: [makeProject()] });
      if (path === "/api/apps/bugsink/issues/OMNI-WEB-8") return json(makeDetail());
      if (path.endsWith("/history")) {
        historyCalls += 1;
        return json(
          pageOf([
            makeHistory({ kind: "created" }),
            makeHistory({
              id: 2,
              kind: "manual_annotation",
              comment: "[Hive/alice] 已定位到 session 读取顺序",
              userDisplayName: null,
            }),
          ]),
        );
      }
      if (path.endsWith("/comments")) {
        return json({ ok: true, friendlyId: "OMNI-WEB-8" });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });

    renderDetail();
    expect(await screen.findByText("关键信息")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "历史" }));

    expect(await screen.findByText("问题创建")).toBeInTheDocument();
    expect(screen.getByText(/Hive\/alice\] 已定位/)).toBeInTheDocument();
    expect(screen.getByText(/评论以「\[Hive\/alice\]」前缀写入上游/)).toBeInTheDocument();

    const box = screen.getByRole("textbox", { name: "添加评论" });
    fireEvent.change(box, { target: { value: "已补复现路径" } });
    fireEvent.click(screen.getByRole("button", { name: /添加评论/ }));

    await waitFor(() => expect(historyCalls).toBeGreaterThanOrEqual(2));
    const post = api.calls.find((call) => call.endsWith("/comments"));
    expect(JSON.parse(String(api.initOf(post as string).body))).toEqual({
      comment: "已补复现路径",
    });
    await waitFor(() => expect(box).toHaveValue(""));
  });

  it("只读账号：无处置按钮、评论不可用", async () => {
    mountBugsink((url) => {
      if (url.pathname === "/api/apps/bugsink/projects") return json({ items: [makeProject()] });
      if (url.pathname === "/api/apps/bugsink/issues/OMNI-WEB-8") return json(makeDetail());
      if (url.pathname.endsWith("/history")) return json(pageOf([makeHistory()]));
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    }, [READ]);
    renderDetail();

    expect(await screen.findByText("关键信息")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /标记已解决/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /更多处置/ })).not.toBeInTheDocument();
    expect(screen.getByText(/只读：处置需要/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "历史" }));
    const box = await screen.findByRole("textbox", { name: "添加评论" });
    expect(box).toBeDisabled();
  });

  it("404：人话错误 + 返回列表动作", async () => {
    mountBugsink(
      () => json({ code: "E_NOT_FOUND", message: "资源不存在或已不可见" }, 404),
    );
    renderDetail();

    expect(await screen.findByText("这条问题暂时无法加载")).toBeInTheDocument();
    expect(screen.getByText(/返回列表确认对象是否仍然存在/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /返回问题列表/ })).toBeInTheDocument();
  });

  it("无读权限：就地权限态且不请求 issue", async () => {
    const api = mountBugsink(() => json(makeDetail()), []);
    renderDetail();

    expect(await screen.findByText("当前账号没有错误监控权限")).toBeInTheDocument();
    expect(
      api.calls.some((call) => call.includes("/api/apps/bugsink/issues/OMNI-WEB-8")),
    ).toBe(false);
  });
});

describe("错误监控 · 接入向导", () => {
  function setupHandler() {
    return (url: URL) => {
      if (url.pathname === "/api/apps/bugsink/projects") {
        return json({ items: [makeProject(), makeProject({ id: 9, slug: "hive-api", name: "Hive API" })] });
      }
      if (url.pathname === "/api/apps/bugsink/setup/7") {
        return json({ slug: "omni-web", dsn: "https://key@errors.example.com/7" });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    };
  }

  it("具备 manage：展示 DSN 与四语言初始化片段（无编造安装命令）", async () => {
    mountBugsink(setupHandler(), [READ, MANAGE]);
    renderPage(<BugsinkSetupPage />, { route: "/apps/bugsink/setup?project=7" });

    expect(await screen.findByRole("heading", { name: "接入向导" })).toBeInTheDocument();
    expect(document.querySelectorAll("h1")).toHaveLength(0);
    expect(await screen.findByText("https://key@errors.example.com/7")).toBeInTheDocument();

    // 四语言片段：默认浏览器
    expect(screen.getByText(/dsn: "https:\/\/key@errors/)).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Node.js" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Python" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Go" })).toBeInTheDocument();

    // 不编造安装命令
    expect(screen.queryByText(/npm install|pip install|go get/)).not.toBeInTheDocument();
    expect(screen.getByText(/安装方式见各 SDK 官方文档/)).toBeInTheDocument();
  });

  it("无 manage：接入信息仅管理员可见，且不请求 setup 接口", async () => {
    const api = mountBugsink(setupHandler(), [READ]);
    renderPage(<BugsinkSetupPage />, { route: "/apps/bugsink/setup?project=7" });

    expect(await screen.findByText("接入信息仅管理员可见")).toBeInTheDocument();
    expect(api.calls.some((call) => call.includes("/api/apps/bugsink/setup/"))).toBe(false);
  });

  it("上游不可用：DSN 卡给可重试错误，不吐上游原文", async () => {
    mountBugsink((url) => {
      if (url.pathname === "/api/apps/bugsink/projects") return json({ items: [makeProject()] });
      if (url.pathname === "/api/apps/bugsink/setup/7") {
        return json({ code: "E_APP_UNAVAILABLE", message: "应用暂时不可用，请稍后重试" }, 503);
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    }, [READ, MANAGE]);

    renderPage(<BugsinkSetupPage />, { route: "/apps/bugsink/setup?project=7" });

    expect(await screen.findByText("DSN 暂时读不到")).toBeInTheDocument();
    expect(screen.getByText(/应用服务暂时无法响应/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /重试/ })).toBeInTheDocument();
  });
});
