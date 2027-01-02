// FDE2E Hive web —— 技能库五屏单测（hive-app-integrations S4）
//
// 覆盖：目录筛选/分页/五态、详情（正文/文件树/下载/元数据）、文件树凭据不足、
// 治理面能力门、按块降级、账本口径（系统 actor / 基于账本聚合）、无 Agent/MCP/安装命令。
import { afterEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";

import type { Capability } from "@/lib/api";
import type {
  SkillActivityResponse,
  SkillCard,
  SkillCatalogResponse,
  SkillInboxResponse,
  SkillNetworkResponse,
} from "@/lib/skills-api";
import { SkillsApp } from "@/routes/apps/skills-app";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";
import { resetUrlTokenForTests, setActiveUrlToken } from "@/lib/url-token";

afterEach(() => {
  resetUrlTokenForTests();
});

const SELF = "xiaohongshu/xhs-task-cards";
const SECOND = "fde2e/social/x-writer";

function card(overrides: Partial<SkillCard> = {}): SkillCard {
  return {
    name: SELF,
    version: "2.14.0",
    description: "把一段发布说明拆成小红书任务卡。",
    deliveryClass: "t1-push",
    tags: { domains: ["xiaohongshu.com"], app_ids: [], intents: ["content"] },
    license: "MIT",
    lineage: { origin_peer: "skills.fde2e.com", distilled_from: "xhs@2.13.4", chain: [] },
    contentHash: `v2:${"a".repeat(64)}`,
    exec: { has_scripts: true, deps: [], scanned: { status: "pass", ts: "2026-11-11T10:00:00Z" } },
    state: "published",
    updatedAt: "2026-11-12T09:15:00Z",
    ...overrides,
  };
}

const CARD_SELF = card();
const CARD_SECOND = card({
  name: SECOND,
  version: "1.2.0",
  description: "按语气改写社交文案。",
  deliveryClass: "t2-contextual",
  tags: { domains: ["x.com"], app_ids: ["x"], intents: ["rewrite"] },
  license: "internal",
  lineage: { origin_peer: "skills.fde2e.com", chain: [] },
  exec: { has_scripts: false, deps: [], scanned: { status: "not_scanned" } },
  updatedAt: "2026-11-10T08:00:00Z",
});

function capabilities(...names: string[]): Capability[] {
  return names.map((name) => ({ capability: name, source: "manual", expiresAt: null }));
}

type Handler = (url: URL) => Response;

function catalogHandler(total = 2): Handler {
  const body: SkillCatalogResponse = {
    items: [CARD_SELF, CARD_SECOND],
    total,
    page: 1,
    pageSize: 20,
  };
  return () => json(body);
}

function mountSkills(options: {
  caps?: string[];
  route?: string;
  handler?: Handler;
}): { calls: string[] } {
  const handler = options.handler ?? catalogHandler();
  const calls: string[] = [];
  mountApi((raw) => {
    const url = new URL(raw, "http://localhost");
    calls.push(raw);
    if (url.pathname === "/api/auth/me") {
      return json({ ...makeMe(), capabilities: capabilities(...(options.caps ?? ["skills:read"])) });
    }
    return handler(url);
  });
  renderPage(<SkillsApp />, { route: options.route ?? "/apps/skills" });
  return { calls };
}

describe("目录 /apps/skills", () => {
  it("卡片展示 name/description/version/deliveryClass/tags/license/state/updatedAt", async () => {
    mountSkills({});
    expect(await screen.findByText(SELF)).toBeInTheDocument();
    expect(screen.getByText("把一段发布说明拆成小红书任务卡。")).toBeInTheDocument();
    expect(screen.getByText("v2.14.0")).toBeInTheDocument();
    expect(screen.getByText("订阅同步（T1）")).toBeInTheDocument();
    expect(screen.getAllByText("xiaohongshu.com").length).toBeGreaterThan(0);
    expect(screen.getByText("MIT")).toBeInTheDocument();
    expect(screen.getAllByText("已发布").length).toBeGreaterThan(0);
    expect(screen.getByText(SECOND)).toBeInTheDocument();
    expect(screen.getByText("按需注入（T2）")).toBeInTheDocument();
  });

  it("服务端筛选：标签与搜索写进 catalog 请求（q 防抖后回写）", async () => {
    const { calls } = mountSkills({ route: "/apps/skills?tag=xiaohongshu.com" });
    await screen.findByText(SELF);
    await waitFor(() => {
      expect(calls.some((url) => url.includes("tag=xiaohongshu.com"))).toBe(true);
    });

    const input = screen.getByLabelText("搜索技能");
    const { fireEvent } = await import("@testing-library/react");
    fireEvent.change(input, { target: { value: "card" } });
    await waitFor(
      () => {
        expect(calls.some((url) => url.includes("q=card") && url.includes("tag="))).toBe(true);
      },
      { timeout: 2500 },
    );
  });

  it("分类/排序是页内筛选：URL 预置时只显示当页匹配项并标注口径", async () => {
    mountSkills({ route: "/apps/skills?category=xiaohongshu" });
    expect(await screen.findByText(SELF)).toBeInTheDocument();
    expect(screen.queryByText(SECOND)).not.toBeInTheDocument();
    expect(screen.getByText(/分类、投递方式与排序作用于当前页/)).toBeInTheDocument();
    expect(screen.getByText(/本页符合 1 个/)).toBeInTheDocument();
  });

  it("分页：page/pageSize 直达服务端，页脚给出范围与总数", async () => {
    const calls: string[] = [];
    mountApi((raw) => {
      const url = new URL(raw, "http://localhost");
      calls.push(raw);
      if (url.pathname === "/api/auth/me") {
        return json({ ...makeMe(), capabilities: capabilities("skills:read") });
      }
      return json({
        items: [CARD_SELF],
        total: 45,
        page: Number(url.searchParams.get("page") ?? "1"),
        pageSize: Number(url.searchParams.get("page_size") ?? "20"),
      } satisfies SkillCatalogResponse);
    });
    renderPage(<SkillsApp />, { route: "/apps/skills?page=2&pageSize=10" });

    expect(await screen.findByText("第 11–20 条，共 45 条")).toBeInTheDocument();
    expect(calls.some((url) => url.includes("page=2") && url.includes("page_size=10"))).toBe(true);
    /* 失败条件：若仍把 DataPagination 内联在目录列表底部（list-page-footer）或漏挂壳层页脚 → 断言失败。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(within(pagination!).getByLabelText("第 3 页")).toHaveAttribute(
      "href",
      "/apps/skills?page=3&pageSize=10",
    );
  });

  it("空目录：引导式空态（不是「暂无数据」）", async () => {
    mountSkills({ handler: () => json({ items: [], total: 0, page: 1, pageSize: 20 }) });
    expect(await screen.findByText("技能库还没有已发布的技能")).toBeInTheDocument();
  });

  it("上游不可用：应用错误码映射成人话（E_APP_UNAVAILABLE）", async () => {
    mountSkills({
      handler: () =>
        json({ code: "E_APP_UNAVAILABLE", message: "应用暂时不可用，请稍后重试" }, 503),
    });
    expect(await screen.findByText("技能库暂时不可用")).toBeInTheDocument();
    expect(screen.queryByText(/E_APP_UNAVAILABLE/)).not.toBeInTheDocument();
  });

  it("未接入：E_APP_NOT_CONFIGURED 给出管理员配置路径", async () => {
    mountSkills({
      handler: () =>
        json({ code: "E_APP_NOT_CONFIGURED", message: "该应用尚未接入 Hive" }, 503),
    });
    expect(await screen.findByText("技能库尚未接入")).toBeInTheDocument();
    expect(screen.getByText(/管理员还没有为 Hive 配置技能库服务/)).toBeInTheDocument();
  });

  it("无 skills:read：就地权限态，不白屏", async () => {
    mountSkills({ caps: [] });
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.getByText(/浏览技能库/)).toBeInTheDocument();
  });
});

describe("详情 /apps/skills/:name", () => {
  function detailHandler(options: { filesStatus?: number } = {}): Handler {
    return (url) => {
      const name = decodeURIComponent(url.pathname.split("/api/apps/skills/skills/")[1] ?? "");
      if (name === `${SELF}/content`) {
        return json({
          name: SELF,
          version: CARD_SELF.version,
          content: "# 小红书任务卡\n\n把发布说明拆成卡。",
          contentHash: CARD_SELF.contentHash,
        });
      }
      if (name === `${SELF}/files`) {
        if (options.filesStatus === 403) {
          return json({ code: "E_APP_UPSTREAM_DENIED", message: "应用拒绝了本次访问" }, 403);
        }
        return json({
          entries: [
            { path: "SKILL.md", type: "file", size: 3600 },
            { path: "references", type: "directory", size: 0 },
            { path: "references/notes.md", type: "file", size: 2100 },
          ],
        });
      }
      if (name === SELF) return json(CARD_SELF);
      return json({ code: "E_NOT_FOUND", message: "未找到" }, 404);
    };
  }

  it("渲染 SKILL.md 原文、文件树、元数据与三条获取路径；无 Agent/MCP/安装命令", async () => {
    mountSkills({ route: `/apps/skills/${encodeURIComponent(SELF)}`, handler: detailHandler() });

    expect(await screen.findByRole("heading", { name: SELF })).toBeInTheDocument();
    expect(document.querySelectorAll("h1")).toHaveLength(0);
    expect(screen.getByRole("heading", { level: 1, name: SELF })).toBeInTheDocument();
    expect(await screen.findByTitle("v2.14.0 · 订阅同步（T1）")).toBeInTheDocument();
    expect(await screen.findByText(/# 小红书任务卡/)).toBeInTheDocument();
    expect(await screen.findByText("notes.md")).toBeInTheDocument();
    expect(screen.getByText("出身节点：skills.fde2e.com")).toBeInTheDocument();
    expect(screen.getByText("蒸馏自：xhs@2.13.4")).toBeInTheDocument();

    // 三条获取路径（没有安装命令）
    expect(screen.getByText("订阅同步")).toBeInTheDocument();
    expect(screen.getByText("按需注入")).toBeInTheDocument();
    expect(screen.getByText(/没有安装命令/)).toBeInTheDocument();
    expect(screen.queryByText(/npm install|hermes skill install/)).not.toBeInTheDocument();

    // 下载＝真实锚点（BFF 流式 URL，name 编码为单段）
    const download = screen.getByRole("link", { name: /tar\.gz/ });
    expect(download).toHaveAttribute("href", `/api/apps/skills/skills/${encodeURIComponent(SELF)}/download`);
    expect(download).toHaveAttribute("download");

    // 不显示版本历史/评分/下载量排行；无 Agent/MCP/对话入口
    expect(screen.queryByText(/版本历史|评分|下载量排行/)).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /MCP|Agent|对话/ })).not.toBeInTheDocument();
    expect(screen.queryByText("Agent")).not.toBeInTheDocument();
  });


  it("URL 令牌模式：下载锚点带 token 查询（原生 <a download> 无法设 X-Hive-Token 头）", async () => {
    setActiveUrlToken("tok-tab");
    mountSkills({ route: `/apps/skills/${encodeURIComponent(SELF)}`, handler: detailHandler() });
    expect(await screen.findByRole("heading", { name: SELF })).toBeInTheDocument();
    const download = await screen.findByRole("link", { name: /tar\.gz/ });
    expect(download).toHaveAttribute(
      "href",
      `/api/apps/skills/skills/${encodeURIComponent(SELF)}/download?token=tok-tab`,
    );
    expect(download).toHaveAttribute("download");
  });
  it("文件树凭据不足（403）：显示「需申请文件浏览能力」，正文仍可用", async () => {
    mountSkills({
      route: `/apps/skills/${encodeURIComponent(SELF)}`,
      handler: detailHandler({ filesStatus: 403 }),
    });

    expect(await screen.findByText("需申请文件浏览能力")).toBeInTheDocument();
    expect(screen.getByText(/Hive 持有的技能库凭据缺少文件读取能力/)).toBeInTheDocument();
    // 正文与元数据不受影响
    expect(await screen.findByText(/# 小红书任务卡/)).toBeInTheDocument();
    expect(screen.getByText("2.14.0")).toBeInTheDocument();
    // 下载与文件读取共用凭据：禁用并解释，而不是给假成功
    expect(screen.getByRole("button", { name: /下载 tar.gz/ })).toBeDisabled();
    expect(screen.getByText(/需申请文件浏览能力后才能下载/)).toBeInTheDocument();
  });

  it("已撤回（revokedAt）不得显示为「已发布」", async () => {
    const revoked = { ...CARD_SELF, state: "published", revokedAt: "2026-11-12T10:00:00Z", revokeReason: "发现凭据泄露" };
    mountSkills({
      route: `/apps/skills/${encodeURIComponent(SELF)}`,
      handler: (url) => {
        const name = decodeURIComponent(url.pathname.split("/api/apps/skills/skills/")[1] ?? "");
        if (name.endsWith("/content")) return json({ name: SELF, version: "2.14.0", content: "x", contentHash: "v2:" + "b".repeat(64) });
        if (name.endsWith("/files")) return json({ entries: [] });
        return json(revoked);
      },
    });

    expect((await screen.findAllByText("已吊销")).length).toBeGreaterThan(0);
    expect(screen.queryByText("已发布")).not.toBeInTheDocument();
    expect(screen.getByText("发现凭据泄露")).toBeInTheDocument();
  });
});

describe("治理收件箱 /apps/skills?view=inbox", () => {
  const inbox: SkillInboxResponse = {
    pendingPublish: [
      card({
        name: "e2e/aa/pending-skill",
        state: "scanned",
        exec: { has_scripts: true, deps: [], scanned: { status: "pass", ts: "2026-11-11T10:00:00Z" } },
        scanFindings: [{ rule: "secret" }],
      }),
    ],
    feedback: [
      {
        id: 7,
        status: "new",
        kind: "content",
        message: "示例缺少输入输出约束。",
        skillName: SELF,
        createdAt: "2026-11-12T08:00:00Z",
      },
    ],
    miss: [{ domain: "youtube.com", count: 9, lastAt: "2026-11-12T07:00:00Z" }],
    degraded: [],
  };

  function inboxHandler(body: SkillInboxResponse): Handler {
    return (url) => (url.pathname === "/api/apps/skills/inbox" ? json(body) : json({}, 404));
  }

  it("无 skills:manage：治理收件箱给权限态，不请求 inbox", async () => {
    const { calls } = mountSkills({ route: "/apps/skills?view=inbox", handler: inboxHandler(inbox) });
    expect(await screen.findByText("治理收件箱需要治理能力")).toBeInTheDocument();
    expect(calls.every((url) => !url.includes("/api/apps/skills/inbox"))).toBe(true);
  });

  it("有 skills:manage：三块计数 + 待发布扫描发现项 + 写操作禁用说明", async () => {
    mountSkills({
      caps: ["skills:read", "skills:manage"],
      route: "/apps/skills?view=inbox",
      handler: inboxHandler(inbox),
    });

    expect((await screen.findAllByText("待发布")).length).toBeGreaterThan(0);
    expect(screen.getAllByText("e2e/aa/pending-skill").length).toBeGreaterThan(0);
    expect(screen.getByText("1 项")).toBeInTheDocument();
    expect(screen.getByText(/发布 \/ 下架 \/ 吊销是设计目标/)).toBeInTheDocument();
    expect(screen.getByText(/治理写操作待接入/)).toBeInTheDocument();
    // 快照计数是事实行（<dl>），不是大字 KPI 卡；窗口口径更正为近 7 天
    expect(screen.getByText("近 7 天缺口")).toBeInTheDocument();
    expect(screen.queryByText("30 天缺口")).toBeNull();
    const inboxFacts = screen.getByText("待处理反馈").closest("dl") as HTMLElement;
    expect(inboxFacts).not.toBeNull();
    expect(inboxFacts.querySelectorAll(".text-2xl")).toHaveLength(0);
  });

  it("按块降级：feedback 块失败只影响自己，头部提示部分未读取", async () => {
    mountSkills({
      caps: ["skills:read", "skills:manage"],
      route: "/apps/skills?view=inbox",
      handler: inboxHandler({ ...inbox, feedback: [], degraded: ["feedback"] }),
    });

    expect(await screen.findByText("部分数据未读取")).toBeInTheDocument();
    // 待发布块仍正常渲染
    expect(screen.getAllByText("e2e/aa/pending-skill").length).toBeGreaterThan(0);
  });
});

describe("使用记录 /apps/skills?view=activity", () => {
  const activity: SkillActivityResponse = {
    items: [
      {
        id: 1,
        ts: "2026-11-12T09:00:00Z",
        type: "download",
        skillId: SELF,
        source: "webui",
        count: 3,
        detail: {},
        actor: "",
      },
      {
        id: 2,
        ts: "2026-11-12T08:30:00Z",
        type: "miss_signal",
        domain: "youtube.com",
        count: 2,
        detail: {},
        actor: "",
      },
    ],
    total: 2,
    page: 1,
    pageSize: 20,
    filtered: false,
  };

  it("actor 为空显示「系统」，下载量标注「基于账本聚合」", async () => {
    mountSkills({
      caps: ["skills:read", "skills:manage"],
      route: "/apps/skills?view=activity",
      handler: () => json(activity),
    });

    expect((await screen.findAllByText("下载")).length).toBeGreaterThan(0);
    expect(screen.getAllByText("系统").length).toBeGreaterThan(0);
    expect(screen.getByText(/下载量基于账本聚合/)).toBeInTheDocument();
    expect(screen.getAllByText("3").length).toBeGreaterThan(0);
    expect(screen.getAllByText("youtube.com").length).toBeGreaterThan(0);
    /* 失败条件：若使用记录仍内联分页（DataPagination）或漏挂壳层页脚 → 断言失败。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(within(pagination!).getByText("第 1–2 条，共 2 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("每页条数")).toBeInTheDocument();
  });

  it("按技能过滤：filtered 标记与 Hive 侧过滤说明", async () => {
    mountSkills({
      caps: ["skills:read", "skills:manage"],
      route: `/apps/skills?view=activity&skill=${encodeURIComponent(SELF)}`,
      handler: () => json({ ...activity, filtered: true }),
    });

    expect(await screen.findByText(/已按技能/)).toBeInTheDocument();
    expect(screen.getByText(/该过滤在 Hive 侧执行/)).toBeInTheDocument();
  });

  it("活动分页 URL 直达：view=activity&page=2&pageSize=10 请求第 2 页，页脚链接保留 view", async () => {
    const calls: string[] = [];
    mountApi((raw) => {
      const url = new URL(raw, "http://localhost");
      calls.push(raw);
      if (url.pathname === "/api/auth/me") {
        return json({ ...makeMe(), capabilities: capabilities("skills:read", "skills:manage") });
      }
      return json({
        ...activity,
        total: 45,
        page: Number(url.searchParams.get("page") ?? "1"),
        pageSize: Number(url.searchParams.get("page_size") ?? "20"),
      });
    });
    renderPage(<SkillsApp />, { route: "/apps/skills?view=activity&page=2&pageSize=10" });
    expect((await screen.findAllByText("下载")).length).toBeGreaterThan(0);
    await waitFor(() =>
      expect(
        calls.some((url) => {
          const params = new URL(url, "http://localhost").searchParams;
          return url.includes("/api/apps/skills/activity") && params.get("page") === "2" && params.get("page_size") === "10";
        }),
      ).toBe(true),
    );
    const pagination = document.querySelector<HTMLElement>(
      '[data-slot="app-footer"] [data-slot="pagination-footer"]',
    );
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 11–20 条，共 45 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("第 3 页")).toHaveAttribute(
      "href",
      "/apps/skills?view=activity&page=3&pageSize=10",
    );
  });
});

describe("网络与同步 /apps/skills?view=network", () => {
  const network: SkillNetworkResponse = {
    node: {
      ok: true,
      service: "fde2e-skills",
      originPeer: "skills.fde2e.com",
      publicKey: "MCowBQYDK2VwAyEA",
      keyFingerprint: "SHA256:abcdef0123456789",
      algorithm: "Ed25519",
      ts: "2026-11-12T09:00:00Z",
    },
    peers: [
      { peerKey: "peer-abc123", policyConfigured: true, lastSeenAt: "2026-11-12T08:00:00Z" },
      { peerKey: "peer-def456", policyConfigured: false, lastSeenAt: null },
    ],
    nodeDegraded: false,
    peersDegraded: false,
  };

  it("节点身份与 peers 只读展示（配置/未配置）", async () => {
    mountSkills({
      caps: ["skills:read", "skills:manage"],
      route: "/apps/skills?view=network",
      handler: () => json(network),
    });

    expect(await screen.findByText("fde2e-skills")).toBeInTheDocument();
    expect(screen.getByText("Ed25519")).toBeInTheDocument();
    expect(screen.getAllByText("peer-abc123").length).toBeGreaterThan(0);
    expect(screen.getAllByText("已配置").length).toBeGreaterThan(0);
    expect(screen.getAllByText("未配置").length).toBeGreaterThan(0);
    expect(screen.getByText(/此页面只读/)).toBeInTheDocument();
  });

  it("node 降级如实显示，不填充假值", async () => {
    mountSkills({
      caps: ["skills:read", "skills:manage"],
      route: "/apps/skills?view=network",
      handler: () =>
        json({ ...network, nodeDegraded: true, node: { ...network.node, service: "", keyFingerprint: "" } }),
    });

    expect(await screen.findByText("节点身份未读取")).toBeInTheDocument();
  });
});
