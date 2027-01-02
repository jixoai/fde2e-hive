// FDE2E Hive web —— 隧道页单测（列表/空态/错误/无权限/创建向导 Steps 步骤流/一次性凭据）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import { TunnelsPage } from "@/routes/tunnels-page";
import type { Tunnel, TunnelsOptions } from "@/lib/api";
import {
  json,
  makeMe,
  mountApi,
  mountMobileViewport,
  renderPage,
  resetViewport,
  type ApiHandler,
} from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const OPTIONS: TunnelsOptions = {
  siteDomain: "site.fde2e.com",
  labelPattern: "^[a-z0-9][a-z0-9-]{1,30}$",
  maxLabelLength: 31,
  reservedLabels: ["www", "api"],
  modes: ["proxy", "tunnel"],
  protocols: ["http", "https", "tcp"],
  pathModes: ["prefix", "strip"],
  bandwidthModes: ["fixed", "elastic"],
  defaultBandwidthKbps: 4000,
  minBandwidthKbps: 1000,
  maxBandwidthKbps: 100000,
  defaultBandwidthWeight: 1,
  maxBandwidthWeight: 100,
  accountBandwidthKbps: 20000,
  turnBandwidthKbps: 4000,
  allocatedKbps: 8000,
  fixedAllocatedKbps: 8000,
  elasticPoolKbps: 8000,
  elasticWeightTotal: 2,
  availableKbps: 8000,
  maxHeaders: 20,
  maxHeaderValueBytes: 4096,
  defaultTarget: { host: "127.0.0.1", port: 8788 },
  frps: { serverAddr: "tunnel.fde2e.com", serverPort: 13600, tls: true },
  username: "alice",
  labelSuffix: "-alice",
  example: "my-app-alice.site.fde2e.com",
};

const BANDWIDTH = {
  limitKbps: 20000,
  allocatedKbps: 8000,
  fixedKbps: 8000,
  elasticPoolKbps: 8000,
  elasticWeightTotal: 2,
  turnKbps: 4000,
  availableKbps: 8000,
};

function tunnelFixture(overrides: Partial<Tunnel> = {}): Tunnel {
  return {
    id: "e1",
    userId: "u-self",
    username: "alice",
    label: "shop",
    fqdn: "shop.site.fde2e.com",
    url: "https://shop.site.fde2e.com",
    mode: "proxy",
    protocol: "https",
    status: "active",
    targetUrl: "https://api.example.com/base",
    upstreamPathMode: "prefix",
    targetHost: null,
    targetPort: null,
    headerNames: ["x-api-key"],
    client: "",
    bandwidthMode: "fixed",
    bandwidthWeight: 1,
    bandwidthKbps: 4000,
    effectiveBandwidthKbps: 4000,
    expiresAt: null,
    createdAt: "2026-11-01T10:00:00.000Z",
    revokedAt: null,
    lastSeenAt: null,
    ...overrides,
  };
}

const PROXY = tunnelFixture();
const TUNNEL = tunnelFixture({
  id: "e2",
  label: "omni",
  fqdn: "omni.site.fde2e.com",
  url: "https://omni.site.fde2e.com",
  mode: "tunnel",
  protocol: "http",
  targetUrl: null,
  targetHost: "127.0.0.1",
  targetPort: 8788,
  headerNames: [],
  client: "frpc",
  frpc: {
    serverAddr: "tunnel.fde2e.com",
    serverPort: 13600,
    tls: true,
    fqdn: "omni.site.fde2e.com",
    subdomain: "omni",
    subdomainHost: "site.fde2e.com",
    proxyName: "ep_omni",
    targetHost: "127.0.0.1",
    targetPort: 8788,
  },
});

const ELASTIC = tunnelFixture({
  id: "e3",
  label: "edge",
  fqdn: "edge-alice.site.fde2e.com",
  url: "https://edge-alice.site.fde2e.com",
  client: "frpc",
  mode: "tunnel",
  protocol: "http",
  targetUrl: null,
  targetHost: "127.0.0.1",
  targetPort: 3000,
  headerNames: [],
  bandwidthMode: "elastic",
  bandwidthWeight: 2,
  bandwidthKbps: 0,
  effectiveBandwidthKbps: 8000,
});

function handler(
  overrides: {
    list?: () => Response;
    options?: TunnelsOptions;
    create?: (body: Record<string, unknown>) => Response;
    credentials?: () => Response;
    meRole?: string;
  } = {},
): ApiHandler {
  return (url, init) => {
    if (url.startsWith("/api/auth/me")) return json(makeMe({ role: overrides.meRole ?? "user" }));
    if (url.startsWith("/api/admin/accounts")) {
      return json({ total: 0, page: 1, pageSize: 50, items: [] });
    }
    if (url.startsWith("/api/tunnels/options")) return json(overrides.options ?? OPTIONS);
    if (url.startsWith("/api/tunnels/bandwidth")) {
      if (init.method === "PUT") return json(BANDWIDTH);
      return json(BANDWIDTH);
    }
    if (url === "/api/tunnels" && init.method === "POST") {
      const body = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
      if (overrides.create) return overrides.create(body);
      if (body.mode === "tunnel") {
        return json({
          tunnel: TUNNEL,
          token: "tok_once_123",
          frpcToml:
            'serverAddr = "tunnel.fde2e.com"\nserverPort = 13600\nsubdomain = "omni"\n',
        });
      }
      return json({ tunnel: PROXY });
    }
    if (url === "/api/tunnels/e2/credentials") {
      if (overrides.credentials) return overrides.credentials();
      return json({ token: "tok_reveal_123", frpcToml: 'serverAddr = "tunnel.fde2e.com"\nsubdomain = "omni"\n' });
    }
    if (url === "/api/tunnels/e2") return json({ tunnel: TUNNEL });
    if (url.startsWith("/api/tunnels")) {
      if (overrides.list) return overrides.list();
      return json({ total: 2, page: 1, pageSize: 20, items: [PROXY, TUNNEL] });
    }
    throw new Error(`unexpected request: ${url}`);
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
  resetViewport();
});

describe("TunnelsPage", () => {
  it("列表：配额带 + 两种模式 + 目标/头数量 + 永不过期", async () => {
    mountApi(handler());
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    expect(await screen.findByText("shop")).toBeInTheDocument();
    expect(document.querySelectorAll("h1")).toHaveLength(0);
    expect(screen.getByRole("heading", { level: 1, name: "隧道" })).toBeInTheDocument();
    expect(screen.getByText("omni")).toBeInTheDocument();
    expect(screen.getAllByText("HTTP 隧道").length).toBeGreaterThan(0);
    expect(screen.getAllByText("隧道").length).toBeGreaterThan(0);
    expect(screen.getByText("api.example.com/base")).toBeInTheDocument();
    expect(screen.getByText("127.0.0.1:8788")).toBeInTheDocument();
    expect(screen.getByText("自定义头 1 个")).toBeInTheDocument();
    expect(screen.getAllByText("永不过期").length).toBeGreaterThan(0);

    /* 配额带：额度/已分配/剩余/TURN 预留 全部来自带宽接口；事实行而非大字卡 */
    expect(screen.getAllByText("20 Mbps").length).toBeGreaterThan(0);
    expect(screen.getAllByText("8 Mbps").length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: /调整 TURN 预留/ })).toBeInTheDocument();
    const quotaBand = screen.getByRole("region", { name: "账号带宽池" });
    expect(quotaBand.querySelectorAll(".text-2xl")).toHaveLength(0);

    /* 非 admin：没有「全部账号」开关与账号筛选 */
    expect(screen.queryByRole("switch", { name: "查看全部账号的隧道" })).toBeNull();
    expect(screen.queryByRole("combobox", { name: "按账号筛选隧道" })).toBeNull();
  });

  it("空态：人话 + 创建主操作", async () => {
    mountApi(handler({ list: () => json({ total: 0, page: 1, pageSize: 20, items: [] }) }));
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    expect(await screen.findByText("还没有隧道")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /创建隧道/ }).length).toBeGreaterThan(0);
  });

  it("错误：整块错误态 + 重试", async () => {
    mountApi(
      handler({
        list: () =>
          json({ code: "E_UNAVAILABLE", message: "服务暂时不可用" }, 503),
      }),
    );
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    expect(await screen.findByText("隧道暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("无权限：403 就地权限说明，不显示创建主操作", async () => {
    mountApi(
      handler({
        list: () => json({ code: "E_FORBIDDEN", message: "缺少 tunnels:read" }, 403),
      }),
    );
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    expect(await screen.findByText("当前账号没有隧道权限")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /创建隧道/ })).toBeNull();
  });

  it("创建（代理）：三步前进 → 提交 → 成功展示公网 URL", async () => {
    const calls: string[] = [];
    mountApi((url, init) => {
      calls.push(`${init.method ?? "GET"} ${url}`);
      return handler()(url, init);
    });
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建隧道/ })[0]);
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("选择接入模式")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.change(await within(dialog).findByLabelText("上游服务地址"), {
      target: { value: "https://api.example.com/app" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));

    const label = await within(dialog).findByLabelText("地址前缀（label）");
    fireEvent.change(label, { target: { value: "my-app" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /创建隧道/ }));

    expect(await screen.findByText("隧道已创建")).toBeInTheDocument();
    expect(screen.getAllByText("https://shop.site.fde2e.com").length).toBeGreaterThan(0);
    expect(calls.some((call) => call.startsWith("POST /api/tunnels"))).toBe(true);
  });

  it("创建（隧道）：令牌与 frpc 配置立即展示，且不再承诺「只显示一次」", async () => {
    mountApi(handler());
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建隧道/ })[0]);
    const dialog = await screen.findByRole("dialog");

    fireEvent.click(within(dialog).getByRole("radio", { name: /客户端隧道/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.change(await within(dialog).findByLabelText("地址前缀（label）"), {
      target: { value: "omni-tunnel" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /创建隧道/ }));

    expect(await screen.findByText("隧道已创建")).toBeInTheDocument();
    expect(screen.getByText("令牌与配置之后仍可再次查看")).toBeInTheDocument();
    expect(screen.getByDisplayValue("tok_once_123")).toBeInTheDocument();
    expect(screen.getByDisplayValue(/serverAddr = "tunnel.fde2e.com"/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /下载 frpc.toml/ })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "完成" }));
    await waitFor(() => {
      expect(screen.queryByDisplayValue("tok_once_123")).toBeNull();
    });
  });

  it("额度不足：创建按钮禁用并给就地说明", async () => {
    mountApi(
      handler({
        options: { ...OPTIONS, availableKbps: 500 },
      }),
    );
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建隧道/ })[0]);
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.change(await within(dialog).findByLabelText("上游服务地址"), {
      target: { value: "https://api.example.com/app" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));

    expect(await within(dialog).findByText("固定带宽已无余量")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: /创建隧道/ })).toBeDisabled();
  });

  it("390：渲染卡片列表且不渲染表格", async () => {
    mountMobileViewport();
    mountApi(handler());
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    expect(await screen.findByText("shop")).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    expect(document.querySelector('[data-slot="mobile-card-list"]')).not.toBeNull();
  });


  it("列表：客户端列 FRPC / HTTPS，带宽徽标区分固定与弹性，且不出现协议误标", async () => {
    mountApi(
      handler({ list: () => json({ total: 3, page: 1, pageSize: 20, items: [PROXY, TUNNEL, ELASTIC] }) }),
    );
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    const table = screen.getByRole("table");
    /* 隧道显示 FRPC（不是 HTTP）；代理显示协议形态 HTTPS */
    expect(within(table).getAllByText("FRPC").length).toBe(2);
    expect(within(table).getByText("HTTPS")).toBeInTheDocument();
    /* 带宽徽标：固定值与弹性权重+当前份额 */
    /* 两行固定隧道各两枚（响应式：compact + 完整徽标，jsdom 同时挂载） */
    expect(within(table).getAllByText("固定 4 Mbps")).toHaveLength(4);
    expect(within(table).getByText("弹性 ×2 · 当前约 8 Mbps")).toBeInTheDocument();
  });

  it("创建（弹性）：提交 bandwidthMode=elastic 与权重，不送固定带宽", async () => {
    const bodies: Record<string, unknown>[] = [];
    mountApi((url, init) => {
      if (url === "/api/tunnels" && init.method === "POST") {
        bodies.push(JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>);
      }
      return handler()(url, init);
    });
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建隧道/ })[0]);
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.change(await within(dialog).findByLabelText("上游服务地址"), {
      target: { value: "https://api.example.com/app" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));

    fireEvent.click(await within(dialog).findByRole("radio", { name: /弹性带宽/ }));
    fireEvent.change(within(dialog).getByLabelText("地址前缀（label）"), {
      target: { value: "bing" },
    });
    /* FQDN 预览必须带账号后缀（步骤 3 同时有预览行与创建前回顾两处展示） */
    expect(within(dialog).getAllByText("bing-alice.site.fde2e.com").length).toBeGreaterThan(0);

    fireEvent.click(within(dialog).getByRole("button", { name: /创建隧道/ }));

    await waitFor(() => expect(bodies).toHaveLength(1));
    expect(bodies[0]).toMatchObject({ label: "bing", bandwidthMode: "elastic" });
    expect(bodies[0].bandwidthWeight).toBe(1);
    expect(bodies[0].bandwidthKbps).toBeUndefined();
  });

  it("创建向导 · Steps 语义：3 步 ol/li、aria-current=step、无 Progress 与手写「第 N 步 / 共 3 步」", async () => {
    mountApi(handler());
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建隧道/ })[0]);
    const dialog = await screen.findByRole("dialog");

    const nav = within(dialog).getByRole("navigation", { name: "创建隧道步骤" });
    const list = within(nav).getByRole("list");
    expect(list.tagName).toBe("OL");
    expect(within(list).getAllByRole("listitem")).toHaveLength(3);
    const steps = Array.from(dialog.querySelectorAll<HTMLElement>('[data-slot="step"]'));
    expect(steps.map((step) => step.getAttribute("data-step"))).toEqual(["mode", "target", "name"]);
    expect(steps.map((step) => step.getAttribute("data-status"))).toEqual(["current", "upcoming", "upcoming"]);
    expect(steps[0]).toHaveAttribute("aria-current", "step");
    expect(within(steps[0]).getByText("选择模式")).toBeInTheDocument();
    expect(within(steps[1]).getByText("填写目标")).toBeInTheDocument();
    expect(within(steps[2]).getByText("命名与额度")).toBeInTheDocument();

    /* 手写 Progress 条与手写「第 N 步 / 共 3 步」文案已移除。 */
    expect(dialog.querySelector('[data-slot="progress"]')).toBeNull();
    expect(within(dialog).queryByText(/第\s*\d+\s*步\s*\/\s*共\s*3\s*步/)).toBeNull();
    /* 当前步内容区由当前步标题命名（role=region + aria-labelledby）。 */
    expect(within(dialog).getByRole("region", { name: "选择模式" })).toHaveTextContent("选择接入模式");
    /* 模式徽章在 Sheet 头部（不随步骤条滚动）。 */
    expect(within(dialog).getAllByText("HTTP 隧道").length).toBeGreaterThan(0);
  });

  it("创建向导 · 前进/后退与已完成步回跳：草稿保留、步骤状态随动、焦点落到当前步标签", async () => {
    mountApi(handler());
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建隧道/ })[0]);
    const dialog = await screen.findByRole("dialog");
    const stepOf = (id: string) =>
      dialog.querySelector(`[data-slot="step"][data-step="${id}"]`) as HTMLElement;

    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    expect(stepOf("mode")).toHaveAttribute("data-status", "done");
    expect(stepOf("target")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByRole("region", { name: "填写目标" })).toBeInTheDocument();

    fireEvent.change(within(dialog).getByLabelText("上游服务地址"), {
      target: { value: "https://api.example.com/app" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    expect(stepOf("name")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByRole("region", { name: "命名与额度" })).toBeInTheDocument();

    /* 上一步回退：目标步内容保留。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /上一步/ }));
    expect(stepOf("target")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByLabelText("上游服务地址")).toHaveValue("https://api.example.com/app");

    /* 已完成步（选择模式）是回跳按钮：点击直接回到步骤 1，且草稿不丢。 */
    const modeTrigger = within(stepOf("mode")).getByRole("button");
    expect(modeTrigger).toHaveAttribute("data-slot", "button");
    fireEvent.click(modeTrigger);
    expect(stepOf("mode")).toHaveAttribute("aria-current", "step");
    expect(stepOf("target")).toHaveAttribute("data-status", "upcoming");
    expect(within(stepOf("target")).queryByRole("button")).toBeNull();
    /* 回跳后焦点交给当前步标签（不掉回 body；不锁焦点）。 */
    const currentLabel = stepOf("mode").querySelector('[data-slot="step-label"]');
    expect(currentLabel).toHaveAttribute("tabindex", "-1");
    expect(document.activeElement).toBe(currentLabel);

    /* 前进回目标步仍保留已填地址。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    expect(within(dialog).getByLabelText("上游服务地址")).toHaveValue("https://api.example.com/app");
  });

  it("创建向导 · 校验拦截：缺上游地址与空 label 均不前进/不提交，就地列出问题", async () => {
    const bodies: Record<string, unknown>[] = [];
    mountApi((url, init) => {
      if (url === "/api/tunnels" && init.method === "POST") {
        bodies.push(JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>);
      }
      return handler()(url, init);
    });
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建隧道/ })[0]);
    const dialog = await screen.findByRole("dialog");
    const stepOf = (id: string) =>
      dialog.querySelector(`[data-slot="step"][data-step="${id}"]`) as HTMLElement;

    /* 进入步骤 2 后未填地址直接点下一步 → 驻留步骤 2 + 就地问题。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    expect(stepOf("target")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByText("还有 1 项需要处理")).toBeInTheDocument();
    expect(within(dialog).getByText("请输入上游地址")).toBeInTheDocument();
    expect(within(dialog).queryByLabelText("地址前缀（label）")).toBeNull();

    /* 填好地址前进 → 问题列表随前进清空。 */
    fireEvent.change(within(dialog).getByLabelText("上游服务地址"), {
      target: { value: "https://api.example.com/app" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    expect(stepOf("name")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).queryByText("还有 1 项需要处理")).toBeNull();

    /* 步骤 3 label 为空点创建 → 不发 POST、驻留步骤 3 + 就地问题。 */
    fireEvent.click(within(dialog).getByRole("button", { name: "创建隧道" }));
    expect(bodies).toHaveLength(0);
    expect(stepOf("name")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByText("还有 1 项需要处理")).toBeInTheDocument();
    expect(within(dialog).getByText(/请输入公网地址前缀/)).toBeInTheDocument();
  });

  it("创建向导 · 提交 payload：代理固定带宽只送代理字段与 bandwidthKbps（隧道 payload 由 tunnels.test.ts 的 buildCreateInput 覆盖）", async () => {
    const bodies: Record<string, unknown>[] = [];
    mountApi((url, init) => {
      if (url === "/api/tunnels" && init.method === "POST") {
        bodies.push(JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>);
      }
      return handler()(url, init);
    });
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建隧道/ })[0]);
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.change(within(dialog).getByLabelText("上游服务地址"), {
      target: { value: "https://api.example.com/app" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.change(within(dialog).getByLabelText("地址前缀（label）"), {
      target: { value: "My-App" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建隧道" }));

    await waitFor(() => expect(bodies).toHaveLength(1));
    expect(bodies[0]).toMatchObject({
      mode: "proxy",
      label: "my-app",
      protocol: "https",
      targetUrl: "https://api.example.com/app",
      upstreamPathMode: "prefix",
      bandwidthMode: "fixed",
      bandwidthKbps: 4000,
      expiresAt: null,
    });
    expect(bodies[0].bandwidthWeight).toBeUndefined();
    expect(bodies[0].targetHost).toBeUndefined();
    expect(bodies[0].headers).toBeUndefined();
    expect(screen.getByRole("dialog", { name: "隧道已创建" })).toBeInTheDocument();
  });

  it("创建向导 · 提交在途：步骤条不可回跳（完成步降级为标签）、上一步与创建按钮禁用", async () => {
    let resolveCreate: (response: Response) => void = () => undefined;
    const deferredHandler: ApiHandler = (url, init) => {
      if (url === "/api/tunnels" && init.method === "POST") {
        /* harness 的 ApiHandler 返回 Response，这里挂起直至测试显式放行。 */
        return new Promise<Response>((resolve) => {
          resolveCreate = resolve;
        }) as unknown as Response;
      }
      return handler()(url, init);
    };
    mountApi(deferredHandler);
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建隧道/ })[0]);
    const dialog = await screen.findByRole("dialog");
    const stepOf = (id: string) =>
      dialog.querySelector(`[data-slot="step"][data-step="${id}"]`) as HTMLElement;

    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    expect(within(stepOf("mode")).getByRole("button")).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText("上游服务地址"), {
      target: { value: "https://api.example.com/app" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.change(within(dialog).getByLabelText("地址前缀（label）"), {
      target: { value: "my-app" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建隧道" }));

    await waitFor(() => {
      /* 在途时按钮内含 Spinner（role=status aria-label=Loading），用正则匹配文案。 */
      expect(within(dialog).getByRole("button", { name: /创建隧道/ })).toBeDisabled();
    });
    /* 在途：已完成步的触发器降级为标签（onStepChange 移除），点已完成为空不切步。 */
    expect(within(stepOf("mode")).queryByRole("button")).toBeNull();
    expect(stepOf("mode").querySelector('[data-slot="step-label"]')).not.toBeNull();
    expect(within(dialog).getByRole("button", { name: /上一步/ })).toBeDisabled();
    expect(stepOf("name")).toHaveAttribute("aria-current", "step");

    resolveCreate(
      json({
        tunnel: tunnelFixture({ label: "my-app", fqdn: "my-app.site.fde2e.com", url: "https://my-app.site.fde2e.com" }),
      }),
    );
    expect(await screen.findByRole("dialog", { name: "隧道已创建" })).toBeInTheDocument();
  });

  it("创建向导 · 390 窄屏：步骤触发器与页脚按钮 44px 触控类齐备，内容区独立滚动", async () => {
    mountMobileViewport();
    mountApi(handler());
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建隧道/ })[0]);
    const dialog = await screen.findByRole("dialog");

    const stepsRoot = dialog.querySelector('[data-slot="steps"]') as HTMLElement;
    expect(stepsRoot).toHaveAttribute("data-variant", "sheet");
    expect(stepsRoot.className).toContain("min-h-0");
    const content = dialog.querySelector('[data-slot="steps-content"]') as HTMLElement;
    expect(content.className).toContain("overflow-y-auto");
    expect(content.className).toContain("min-h-0");
    expect(content.className).toContain("flex-1");

    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    const stepTrigger = within(
      dialog.querySelector('[data-slot="step"][data-step="mode"]') as HTMLElement,
    ).getByRole("button");
    expect(stepTrigger.className).toContain("max-md:min-h-11");
    expect(stepTrigger.className).toContain("pointer-coarse:min-h-11");
    const footerButtons = Array.from(
      dialog.querySelectorAll('[data-slot="steps-footer"] button'),
    ) as HTMLButtonElement[];
    expect(footerButtons.length).toBe(2);
    for (const button of footerButtons) {
      expect(button.className).toContain("max-md:h-11");
      expect(button.className).toContain("pointer-coarse:h-11");
    }
  });

  it("详情 · 连接配置：令牌默认打码，点「显示」才展开，并提示可再次查看", async () => {
    mountApi(handler());
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getByRole("button", { name: "隧道 omni 的更多操作" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "查看详情" }));
    fireEvent.click(await screen.findByRole("tab", { name: "连接配置" }));

    expect(screen.queryByDisplayValue("tok_reveal_123")).toBeNull();
    fireEvent.click(await screen.findByRole("button", { name: /查看令牌与配置/ }));

    /* 默认打码 */
    expect(await screen.findByDisplayValue("••••••••••••••••")).toBeInTheDocument();
    expect(screen.queryByDisplayValue("tok_reveal_123")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /显示/ }));
    expect(await screen.findByDisplayValue("tok_reveal_123")).toBeInTheDocument();
    expect(screen.getByText(/令牌等同隧道凭据/)).toBeInTheDocument();
  });

  it("详情 · 连接配置：提供不含令牌的复制连接命令（hive tunnels connect <id>）", async () => {
    mountApi(handler());
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getByRole("button", { name: "隧道 omni 的更多操作" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "查看详情" }));
    fireEvent.click(await screen.findByRole("tab", { name: "连接配置" }));

    /* 一等方式＝一条命令，命令只含 id：不触发任何凭据读取（不写审计、不暴露令牌）。 */
    const command = await screen.findByDisplayValue("hive tunnels connect e2");
    expect(command).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制连接命令" })).toBeInTheDocument();
    expect(screen.getByText(/令牌只在内存里/)).toBeInTheDocument();
    /* 未点「查看令牌与配置」前不出现明文令牌 */
    expect(screen.queryByDisplayValue("tok_reveal_123")).toBeNull();
  });

  it("详情 · 连接配置：旧隧道 409 给出「轮换令牌」人话", async () => {
    mountApi(
      handler({
        credentials: () =>
          json({ code: "E_CREDENTIAL_NOT_REVEALABLE", message: "该隧道没有保存可回显的凭据" }, 409),
      }),
    );
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("shop");
    fireEvent.click(screen.getByRole("button", { name: "隧道 omni 的更多操作" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "查看详情" }));
    fireEvent.click(await screen.findByRole("tab", { name: "连接配置" }));
    fireEvent.click(await screen.findByRole("button", { name: /查看令牌与配置/ }));

    expect(await screen.findByText("该隧道没有可回显的凭据")).toBeInTheDocument();
    expect(screen.getByText(/轮换一次令牌即可恢复回显能力/)).toBeInTheDocument();
  });
});

describe("TunnelsPage 标准分页页脚（feat-hive-pagination-footer）", () => {
  it("有数据：分页进壳层 app-footer（范围 + 每页 Select + 真实页码链接），翻页请求 page=2；无 list-page-footer", async () => {
    const calls: string[] = [];
    mountApi((url) => {
      calls.push(url);
      if (url.startsWith("/api/tunnels/options")) return json(OPTIONS);
      if (url.startsWith("/api/tunnels/bandwidth")) return json(BANDWIDTH);
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "user" }));
      if (url.startsWith("/api/admin/accounts")) return json({ total: 0, page: 1, pageSize: 50, items: [] });
      if (url.startsWith("/api/tunnels")) {
        const parsed = new URL(url, "http://localhost");
        const page = Number(parsed.searchParams.get("page") ?? "1");
        return json({ total: 45, page, pageSize: 20, items: page === 1 ? [PROXY, TUNNEL] : [ELASTIC] });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<TunnelsPage />, { route: "/tunnels" });
    expect(await screen.findByText("shop")).toBeInTheDocument();
    /* 失败条件：若仍把 DataPagination 放 ListPageLayout footer（list-page-footer）或漏挂壳层页脚 → 断言失败。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(within(pagination!).getByText("第 1–20 条，共 45 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("每页条数")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("第 2 页")).toHaveAttribute("href", "/tunnels?page=2");
    fireEvent.click(within(pagination!).getByRole("button", { name: "下一页" }));
    await waitFor(() => expect(calls.some((url) => url.startsWith("/api/tunnels?") && url.includes("page=2"))).toBe(true));
    expect(screen.getAllByRole("button", { name: "下一页" })).toHaveLength(1);
  });

  it("URL 直达：?page=2 首屏请求 page=2；错误态卸载页脚、空态无页脚", async () => {
    const calls: string[] = [];
    mountApi((url, init) => {
      calls.push(url);
      return handler({ list: () => json({ total: 45, page: 2, pageSize: 20, items: [ELASTIC] }) })(url, init);
    });
    const first = renderPage(<TunnelsPage />, { route: "/tunnels?page=2" });
    expect(await screen.findByText("edge")).toBeInTheDocument();
    await waitFor(() => expect(calls.some((url) => url.startsWith("/api/tunnels?") && url.includes("page=2"))).toBe(true));
    expect(document.querySelector('[data-slot="app-footer"] [data-slot="pagination-footer"]')).not.toBeNull();
    first.unmount();

    mountApi(handler({ list: () => json({ code: "E_UNAVAILABLE", message: "服务暂时不可用" }, 503) }));
    renderPage(<TunnelsPage />, { route: "/tunnels" });
    expect(await screen.findByText("隧道暂时无法加载")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });
});
