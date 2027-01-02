// FDE2E Hive web —— 错误监控详情/接入向导单测（B4/B5 的写路径与能力门）
//
// 覆盖：详情页原文堆栈、关键信息、处置动作、事件抽屉、历史时间线 + 评论刷新、
// 只读账号（无 triage）、404 错误态、无读权限不发请求；接入向导 Steps 三步语义（project→dsn→sdk）、
// 前进/后退/回跳保留项目与语言、项目/DSN 约束拦截与重试恢复、DSN/manage 门、四语言片段、
// 不编造安装命令、?project= 同步与直接打开、390 窄屏 44px 触控类与无横向撑宽。
import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Route, Routes, useLocation } from "react-router";

import { BugsinkIssueDetailPage } from "@/routes/apps/bugsink/issue-detail-page";
import { BugsinkSetupPage } from "@/routes/apps/bugsink/setup-page";
import type { BugsinkIssueDetail } from "@/lib/bugsink-api";
import { json, makeMe, mountApi, renderPage, resetViewport, mountMobileViewport } from "@/test/list-harness";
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
  function setupHandler(overrides: { setup7?: () => Response; setup9?: () => Response; projects?: () => Response } = {}) {
    return (url: URL) => {
      if (url.pathname === "/api/apps/bugsink/projects") {
        if (overrides.projects) return overrides.projects();
        return json({ items: [makeProject(), makeProject({ id: 9, slug: "hive-api", name: "Hive API" })] });
      }
      if (url.pathname === "/api/apps/bugsink/setup/7") {
        if (overrides.setup7) return overrides.setup7();
        return json({ slug: "omni-web", dsn: "https://key@errors.example.com/7" });
      }
      if (url.pathname === "/api/apps/bugsink/setup/9") {
        if (overrides.setup9) return overrides.setup9();
        return json({ slug: "hive-api", dsn: "https://key@errors.example.com/9" });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    };
  }

  function LocationProbe() {
    const location = useLocation();
    return (
      <div data-testid="location-probe">
        {location.pathname}
        {location.search}
      </div>
    );
  }

  function renderSetup(route = "/apps/bugsink/setup") {
    return renderPage(
      <>
        <LocationProbe />
        <BugsinkSetupPage />
      </>,
      { route },
    );
  }

  function stepEl(id: string): HTMLElement {
    const el = document.querySelector(`[data-slot="step"][data-step="${id}"]`);
    if (!el) throw new Error(`step ${id} not found`);
    return el as HTMLElement;
  }

  function currentStepId(): string | undefined {
    return document.querySelector('[data-slot="step"][aria-current="step"]')?.getAttribute("data-step") ?? undefined;
  }

  async function chooseProject(name: string) {
    const trigger = screen.getByRole("combobox", { name: "选择要接入的项目" });
    // Base UI Select：pointerDown + click 打开，选项 pointerDown/up + click 选定。
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);
  }

  function clickNext() {
    fireEvent.click(screen.getByRole("button", { name: "下一步" }));
  }

  function deferred<T>() {
    let resolve!: (value: T) => void;
    const promise = new Promise<T>((res) => {
      resolve = res;
    });
    return { promise, resolve };
  }

  it("具备 manage：展示 DSN 与四语言初始化片段（无编造安装命令）", async () => {
    mountBugsink(setupHandler(), [READ, MANAGE]);
    renderSetup("/apps/bugsink/setup?project=7");

    expect(await screen.findByRole("heading", { name: "接入向导" })).toBeInTheDocument();
    expect(document.querySelectorAll("h1")).toHaveLength(0);

    // 第 1 步选择项目 → 第 2 步复制 DSN
    await screen.findByRole("combobox", { name: "选择要接入的项目" });
    clickNext();
    expect(await screen.findByText("https://key@errors.example.com/7")).toBeInTheDocument();

    // 第 3 步 SDK 配置：四语言片段默认为浏览器
    clickNext();
    expect(await screen.findByRole("tab", { name: "浏览器" })).toHaveAttribute("aria-selected", "true");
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
    renderSetup("/apps/bugsink/setup?project=7");

    expect(await screen.findByText("接入信息仅管理员可见")).toBeInTheDocument();
    expect(api.calls.some((call) => call.includes("/api/apps/bugsink/setup/"))).toBe(false);
  });

  it("上游不可用：DSN 步给可重试错误，不吐上游原文", async () => {
    mountBugsink((url) => {
      if (url.pathname === "/api/apps/bugsink/projects") return json({ items: [makeProject()] });
      if (url.pathname === "/api/apps/bugsink/setup/7") {
        return json({ code: "E_APP_UNAVAILABLE", message: "应用暂时不可用，请稍后重试" }, 503);
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    }, [READ, MANAGE]);

    renderSetup("/apps/bugsink/setup?project=7");
    await screen.findByRole("combobox", { name: "选择要接入的项目" });
    clickNext();

    expect(await screen.findByText("DSN 暂时读不到")).toBeInTheDocument();
    expect(screen.getByText(/应用服务暂时无法响应/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /重试/ })).toBeInTheDocument();
    // DSN 未成功加载：不允许进入 SDK 步。
    expect(screen.getByRole("button", { name: "下一步" })).toBeDisabled();
  });

  it("Steps 语义：三步导航 / ol-li / aria-current / 无手写编号圆圈与平铺卡片", async () => {
    mountBugsink(setupHandler(), [READ, MANAGE]);
    renderSetup("/apps/bugsink/setup?project=7");
    await screen.findByRole("combobox", { name: "选择要接入的项目" });

    const nav = screen.getByRole("navigation", { name: "接入向导步骤" });
    expect(within(nav).getAllByRole("listitem")).toHaveLength(3);
    expect(document.querySelectorAll('[data-slot="step"]')).toHaveLength(3);
    expect(Array.from(document.querySelectorAll('[data-slot="step"]')).map((el) => el.getAttribute("data-step"))).toEqual([
      "project",
      "dsn",
      "sdk",
    ]);
    expect(stepEl("project")).toHaveAttribute("aria-current", "step");
    expect(stepEl("dsn")).not.toHaveAttribute("aria-current");
    expect(stepEl("sdk")).not.toHaveAttribute("aria-current");
    // 当前步内容区由当前步标题命名（Steps 自身渲染）。
    expect(screen.getByRole("region", { name: "选择项目" })).toBeInTheDocument();

    // 不存在旧版手写编号圆圈（size-6 rounded-full 里的 1/2/3）；编号只由 Steps 的 Badge 承担。
    const handwrittenCircles = Array.from(document.querySelectorAll(".rounded-full")).filter((el) =>
      /^[123]$/.test((el.textContent ?? "").trim()),
    );
    expect(handwrittenCircles).toHaveLength(0);
    // 平铺的 3 张 Card 结构不存在。
    expect(document.querySelectorAll('[data-slot="card"]')).toHaveLength(0);
    expect(document.querySelectorAll('[data-slot="steps"]')).toHaveLength(1);

    // 进入第 3 步后仍无 Card 与手写编号圆圈。
    clickNext();
    await screen.findByText("https://key@errors.example.com/7");
    clickNext();
    await screen.findByRole("tab", { name: "浏览器" });
    expect(document.querySelectorAll('[data-slot="card"]')).toHaveLength(0);
    expect(stepEl("sdk")).toHaveAttribute("aria-current", "step");
    expect(screen.getByRole("region", { name: "写进 SDK 初始化配置" })).toBeInTheDocument();
  });

  it("前进/后退/回跳：选择项目 → 下一步 → 下一步；回跳保留项目与语言；上一步返回", async () => {
    mountBugsink(setupHandler(), [READ, MANAGE]);
    renderSetup("/apps/bugsink/setup");
    await screen.findByRole("combobox", { name: "选择要接入的项目" });

    await chooseProject("Hive API");
    await waitFor(() =>
      expect(screen.getByTestId("location-probe")).toHaveTextContent("/apps/bugsink/setup?project=9"),
    );
    expect(screen.getByRole("combobox", { name: "选择要接入的项目" })).toHaveTextContent("Hive API");

    clickNext();
    expect(currentStepId()).toBe("dsn");
    expect(await screen.findByText("https://key@errors.example.com/9")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "复制 DSN" })).toBeInTheDocument();

    clickNext();
    expect(currentStepId()).toBe("sdk");
    const goTab = await screen.findByRole("tab", { name: "Go" });
    fireEvent.click(goTab);
    await waitFor(() => expect(goTab).toHaveAttribute("aria-selected", "true"));
    expect(screen.getByText(/github.com\/getsentry\/sentry-go/)).toBeInTheDocument();

    // 点击已完成步「选择项目」回跳：已选项目（9）保留。
    fireEvent.click(within(stepEl("project")).getByRole("button"));
    expect(currentStepId()).toBe("project");
    expect(screen.getByRole("combobox", { name: "选择要接入的项目" })).toHaveTextContent("Hive API");
    expect(screen.getByTestId("location-probe")).toHaveTextContent("project=9");

    // 再次前进到 SDK：已选语言（Go）保留。
    clickNext();
    await screen.findByText("https://key@errors.example.com/9");
    clickNext();
    expect(currentStepId()).toBe("sdk");
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: "Go" })).toHaveAttribute("aria-selected", "true"),
    );
    expect(screen.getByText(/Dsn:\s+"https:\/\/key@errors.example.com\/9"/)).toBeInTheDocument();

    // 「上一步」返回 DSN 步。
    fireEvent.click(screen.getByRole("button", { name: "上一步" }));
    expect(currentStepId()).toBe("dsn");
    expect(await screen.findByText("https://key@errors.example.com/9")).toBeInTheDocument();
  });

  it("约束拦截：项目空态不能进入 DSN 步", async () => {
    mountBugsink(setupHandler({ projects: () => json({ items: [] }) }), [READ, MANAGE]);
    renderSetup("/apps/bugsink/setup");

    expect(await screen.findByText("还没有可接入的项目")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "下一步" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "下一步" }));
    expect(currentStepId()).toBe("project");
  });

  it("约束拦截：项目加载失败重试后恢复并可前进", async () => {
    let attempts = 0;
    mountBugsink(
      setupHandler({
        projects: () => {
          attempts += 1;
          if (attempts === 1) {
            return json({ code: "E_APP_UNAVAILABLE", message: "应用暂时不可用，请稍后重试" }, 503);
          }
          return json({ items: [makeProject()] });
        },
      }),
      [READ, MANAGE],
    );
    renderSetup("/apps/bugsink/setup");

    expect(await screen.findByText("项目列表暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "下一步" })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: /重试/ }));
    await screen.findByRole("combobox", { name: "选择要接入的项目" });
    await waitFor(() => expect(screen.getByRole("button", { name: "下一步" })).toBeEnabled());
    clickNext();
    expect(currentStepId()).toBe("dsn");
  });

  it("约束拦截：DSN 加载中不能进入 SDK 步，加载成功后放行", async () => {
    const pending = deferred<Response>();
    mountBugsink(setupHandler({ setup7: () => pending.promise as unknown as Response }), [READ, MANAGE]);
    renderSetup("/apps/bugsink/setup?project=7");
    await screen.findByRole("combobox", { name: "选择要接入的项目" });
    clickNext();

    expect(currentStepId()).toBe("dsn");
    expect(screen.getByRole("status", { name: "DSN 加载中" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "下一步" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "下一步" }));
    expect(currentStepId()).toBe("dsn");

    pending.resolve(json({ slug: "omni-web", dsn: "https://key@errors.example.com/7" }));
    expect(await screen.findByText("https://key@errors.example.com/7")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "下一步" })).toBeEnabled());
    clickNext();
    expect(currentStepId()).toBe("sdk");
  });

  it("约束拦截：DSN 失败重试后恢复并可进入 SDK 步", async () => {
    let attempts = 0;
    mountBugsink(
      setupHandler({
        setup7: () => {
          attempts += 1;
          if (attempts === 1) {
            return json({ code: "E_APP_UNAVAILABLE", message: "应用暂时不可用，请稍后重试" }, 503);
          }
          return json({ slug: "omni-web", dsn: "https://key@errors.example.com/7" });
        },
      }),
      [READ, MANAGE],
    );
    renderSetup("/apps/bugsink/setup?project=7");
    await screen.findByRole("combobox", { name: "选择要接入的项目" });
    clickNext();

    expect(await screen.findByText("DSN 暂时读不到")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "下一步" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: /重试/ }));
    expect(await screen.findByText("https://key@errors.example.com/7")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "下一步" })).toBeEnabled());
    clickNext();
    expect(currentStepId()).toBe("sdk");
  });

  it("SDK 步：语言切换保留片段与复制按钮；「去问题列表看看」透传 ?project=", async () => {
    mountBugsink(setupHandler(), [READ, MANAGE]);
    renderSetup("/apps/bugsink/setup?project=7");
    await screen.findByRole("combobox", { name: "选择要接入的项目" });
    clickNext();
    await screen.findByText("https://key@errors.example.com/7");
    clickNext();
    await screen.findByRole("tab", { name: "浏览器" });

    // 默认浏览器片段 + 复制按钮 + 如何确认接入成功。
    expect(screen.getByText(/@sentry\/browser/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制初始化片段" })).toBeInTheDocument();
    expect(screen.getByText("如何确认接入成功")).toBeInTheDocument();
    expect(screen.getByRole("tablist", { name: "SDK 语言" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "Node.js" }));
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: "Node.js" })).toHaveAttribute("aria-selected", "true"),
    );
    expect(screen.getByText(/@sentry\/node/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制初始化片段" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "Python" }));
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: "Python" })).toHaveAttribute("aria-selected", "true"),
    );
    expect(screen.getByText(/import sentry_sdk/)).toBeInTheDocument();

    // 页脚链接带 ?project= 透传（官方 Button + Link：a[role=button]）。
    expect(screen.getByRole("button", { name: /去问题列表看看/ })).toHaveAttribute(
      "href",
      "/apps/bugsink/issues?project=7",
    );

    // 回跳改选项目到 9 后，链接透传随之更新。
    fireEvent.click(within(stepEl("project")).getByRole("button"));
    await chooseProject("Hive API");
    clickNext();
    await screen.findByText("https://key@errors.example.com/9");
    clickNext();
    await screen.findByRole("tab", { name: "浏览器" });
    expect(screen.getByRole("button", { name: /去问题列表看看/ })).toHaveAttribute(
      "href",
      "/apps/bugsink/issues?project=9",
    );
  });

  it("URL 同步：默认选第一项并写 URL；?project 直接打开落 project 步且不崩溃", async () => {
    mountBugsink(setupHandler(), [READ, MANAGE]);
    const first = renderSetup("/apps/bugsink/setup");

    await screen.findByRole("combobox", { name: "选择要接入的项目" });
    await waitFor(() =>
      expect(screen.getByTestId("location-probe")).toHaveTextContent("/apps/bugsink/setup?project=7"),
    );
    expect(screen.getByRole("combobox", { name: "选择要接入的项目" })).toHaveTextContent("Omni Web");
    expect(currentStepId()).toBe("project");
    first.unmount();

    // 直接带 ?project=9 打开：落在可达的 project 步（纯本地步骤，不读 ?step=）。
    renderSetup("/apps/bugsink/setup?project=9");
    await screen.findByRole("combobox", { name: "选择要接入的项目" });
    expect(currentStepId()).toBe("project");
    expect(screen.getByRole("combobox", { name: "选择要接入的项目" })).toHaveTextContent("Hive API");
    expect(screen.getByTestId("location-probe")).toHaveTextContent("project=9");
    // 默认选择不覆盖已有 ?project=。
    expect(screen.getByRole("combobox", { name: "选择要接入的项目" })).not.toHaveTextContent("Omni Web");
  });

  it("URL 同步：?project 指向不存在的项目时不崩溃且不能前进", async () => {
    mountBugsink(setupHandler(), [READ, MANAGE]);
    renderSetup("/apps/bugsink/setup?project=999");
    await screen.findByRole("combobox", { name: "选择要接入的项目" });

    expect(currentStepId()).toBe("project");
    expect(screen.getByRole("button", { name: "下一步" })).toBeDisabled();
  });

  it("390 窄屏：步骤列表纵向、页脚与步骤触发器带 44px 触控类、关键容器不撑宽", async () => {
    mountMobileViewport();
    try {
      mountBugsink(setupHandler(), [READ, MANAGE]);
      renderSetup("/apps/bugsink/setup?project=7");
      await screen.findByRole("combobox", { name: "选择要接入的项目" });

      // jsdom 无布局几何，触控尺寸与横向溢出以类名断言（真浏览器几何由 manifest overflowOk/触摸采样覆盖）。
      const stepsRoot = document.querySelector('[data-slot="steps"]') as HTMLElement;
      expect(stepsRoot).toHaveAttribute("data-variant", "default");
      const list = screen.getByRole("list");
      expect(list.className).toContain("flex-col");
      expect(list.className).toContain("sm:flex-row");
      // 页头操作条「返回项目列表」必须带 44px 触控类（规格：无 Toolbar 页面的操作条移动端触控 ≥44px）。
      const backButton = screen.getByRole("button", { name: /返回项目列表/ });
      expect(backButton.className).toContain("max-md:h-11");
      expect(backButton.className).toContain("pointer-coarse:h-11");
      // 项目下拉满宽（窄屏不撑破 390）。
      const trigger = screen.getByRole("combobox", { name: "选择要接入的项目" });
      expect(trigger.className).toContain("w-full");
      expect(trigger.className).toContain("max-md:min-h-11");

      const projectNext = screen.getByRole("button", { name: "下一步" });
      expect(projectNext.className).toContain("max-md:h-11");
      expect(projectNext.className).toContain("pointer-coarse:h-11");

      clickNext();
      await screen.findByText("https://key@errors.example.com/7");
      const footerButtons = Array.from(
        document.querySelectorAll('[data-slot="steps-footer"] button'),
      ) as HTMLButtonElement[];
      expect(footerButtons.length).toBe(2);
      for (const button of footerButtons) {
        expect(button.className).toContain("max-md:h-11");
        expect(button.className).toContain("pointer-coarse:h-11");
      }
      // 已完成步触发器（Steps 内建 44px 触控类）。
      const doneTrigger = within(stepEl("project")).getByRole("button");
      expect(doneTrigger.className).toContain("max-md:min-h-11");
      expect(doneTrigger.className).toContain("pointer-coarse:min-h-11");
      // DSN 复制按钮 44px 触控类。
      const copyDsn = screen.getByRole("button", { name: "复制 DSN" });
      expect(copyDsn.className).toContain("max-md:h-11");
      expect(copyDsn.className).toContain("pointer-coarse:h-11");
      // DSN 长串可换行，不横向撑开。
      const dsnCode = screen.getByText("https://key@errors.example.com/7");
      expect(dsnCode.className).toContain("break-all");
      expect(dsnCode.className).toContain("min-w-0");

      // 第 3 步：Tabs 触发器与「复制初始化片段」按钮 44px 触控类。
      clickNext();
      await screen.findByRole("tab", { name: "浏览器" });
      /* SDK 语言页签走 PageTabs：列表 h-8 + max-md:h-12，触发 h-full（47px ≥44）。 */
      const sdkTabs = screen.getByRole("tablist", { name: "SDK 语言" });
      expect(sdkTabs.className).toContain("h-8");
      expect(sdkTabs.className).toContain("max-md:h-12");
      expect(sdkTabs.closest('[data-slot="page-tabs-scroll"]')?.className).toContain("overflow-x-auto");
      for (const tab of screen.getAllByRole("tab")) {
        expect(tab.className).toContain("h-full");
        expect(tab.className).toContain("shrink-0");
      }
      const copySnippet = screen.getByRole("button", { name: "复制初始化片段" });
      expect(copySnippet.className).toContain("max-md:h-11");
      expect(copySnippet.className).toContain("pointer-coarse:h-11");
      const problemLink = screen.getByRole("button", { name: /去问题列表看看/ });
      expect(problemLink.className).toContain("max-md:h-11");
      expect(problemLink.className).toContain("pointer-coarse:h-11");
    } finally {
      resetViewport();
    }
  });

  it("390 窄屏：空态 / 错误态 / 无 manage 权限态的可见按钮均带 44px 触控类", async () => {
    mountMobileViewport();
    try {
      // 空态：刷新项目 / 查看项目列表 + 页头返回。
      mountBugsink(setupHandler({ projects: () => json({ items: [] }) }), [READ, MANAGE]);
      const emptyView = renderSetup("/apps/bugsink/setup");
      await screen.findByText("还没有可接入的项目");
      for (const name of [/返回项目列表/, /刷新项目/, /查看项目列表/]) {
        const button = screen.getByRole("button", { name });
        expect(button.className).toContain("max-md:h-11");
        expect(button.className).toContain("pointer-coarse:h-11");
      }
      emptyView.unmount();

      // 项目错误态：页面业务按钮「重试」44px；ErrorBlock 的「技术详情」是共享件内联披露，不纳入 44px 口径。
      mountBugsink(
        setupHandler({
          projects: () => json({ code: "E_APP_UNAVAILABLE", message: "应用暂时不可用，请稍后重试" }, 503),
        }),
        [READ, MANAGE],
      );
      const errorView = renderSetup("/apps/bugsink/setup");
      await screen.findByText("项目列表暂时无法加载");
      const retry = screen.getByRole("button", { name: /重试/ });
      expect(retry.className).toContain("max-md:h-11");
      expect(retry.className).toContain("pointer-coarse:h-11");
      errorView.unmount();

      // 无 manage 权限态：权限门 fallback 的「返回项目列表」。
      mountBugsink(setupHandler(), [READ]);
      renderSetup("/apps/bugsink/setup?project=7");
      await screen.findByText("接入信息仅管理员可见");
      const deniedBack = screen.getByRole("button", { name: /返回项目列表/ });
      expect(deniedBack.className).toContain("max-md:h-11");
      expect(deniedBack.className).toContain("pointer-coarse:h-11");
    } finally {
      resetViewport();
    }
  });
});
