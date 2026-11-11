// FDE2E Hive web —— 接入点页单测（列表/空态/错误/无权限/创建向导双分支/一次性凭据）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import { EndpointsPage } from "@/routes/endpoints-page";
import type { Endpoint, EndpointsOptions } from "@/lib/api";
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

const OPTIONS: EndpointsOptions = {
  siteDomain: "site.fde2e.com",
  labelPattern: "^[a-z0-9][a-z0-9-]{1,30}$",
  maxLabelLength: 31,
  reservedLabels: ["www", "api"],
  modes: ["proxy", "tunnel"],
  protocols: ["http", "https", "tcp"],
  pathModes: ["prefix", "strip"],
  defaultBandwidthKbps: 4000,
  minBandwidthKbps: 1000,
  maxBandwidthKbps: 100000,
  accountBandwidthKbps: 20000,
  turnBandwidthKbps: 4000,
  allocatedKbps: 8000,
  availableKbps: 8000,
  maxHeaders: 20,
  maxHeaderValueBytes: 4096,
  defaultTarget: { host: "127.0.0.1", port: 8788 },
  frps: { serverAddr: "tunnel.fde2e.com", serverPort: 13600, tls: true },
  username: "alice",
  example: "my-app.site.fde2e.com",
};

const BANDWIDTH = {
  limitKbps: 20000,
  allocatedKbps: 8000,
  turnKbps: 4000,
  availableKbps: 8000,
};

function endpoint(overrides: Partial<Endpoint> = {}): Endpoint {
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
    bandwidthKbps: 4000,
    expiresAt: null,
    createdAt: "2026-11-01T10:00:00.000Z",
    revokedAt: null,
    lastSeenAt: null,
    ...overrides,
  };
}

const PROXY = endpoint();
const TUNNEL = endpoint({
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

function handler(
  overrides: {
    list?: () => Response;
    options?: EndpointsOptions;
    create?: (body: Record<string, unknown>) => Response;
    meRole?: string;
  } = {},
): ApiHandler {
  return (url, init) => {
    if (url.startsWith("/api/auth/me")) return json(makeMe({ role: overrides.meRole ?? "user" }));
    if (url.startsWith("/api/admin/accounts")) {
      return json({ total: 0, page: 1, pageSize: 50, items: [] });
    }
    if (url.startsWith("/api/endpoints/options")) return json(overrides.options ?? OPTIONS);
    if (url.startsWith("/api/endpoints/bandwidth")) {
      if (init.method === "PUT") return json(BANDWIDTH);
      return json(BANDWIDTH);
    }
    if (url === "/api/endpoints" && init.method === "POST") {
      const body = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
      if (overrides.create) return overrides.create(body);
      if (body.mode === "tunnel") {
        return json({
          endpoint: TUNNEL,
          token: "tok_once_123",
          frpcToml:
            'serverAddr = "tunnel.fde2e.com"\nserverPort = 13600\nsubdomain = "omni"\n',
        });
      }
      return json({ endpoint: PROXY });
    }
    if (url.startsWith("/api/endpoints")) {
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

describe("EndpointsPage", () => {
  it("列表：配额带 + 两种模式 + 目标/头数量 + 永不过期", async () => {
    mountApi(handler());
    renderPage(<EndpointsPage />, { route: "/endpoints" });

    expect(await screen.findByText("shop")).toBeInTheDocument();
    expect(screen.getByText("omni")).toBeInTheDocument();
    expect(screen.getAllByText("代理").length).toBeGreaterThan(0);
    expect(screen.getAllByText("隧道").length).toBeGreaterThan(0);
    expect(screen.getByText("api.example.com/base")).toBeInTheDocument();
    expect(screen.getByText("127.0.0.1:8788")).toBeInTheDocument();
    expect(screen.getByText("自定义头 1 个")).toBeInTheDocument();
    expect(screen.getAllByText("永不过期").length).toBeGreaterThan(0);

    /* 配额带：额度/已分配/剩余/TURN 预留 全部来自带宽接口 */
    expect(screen.getAllByText("20 Mbps").length).toBeGreaterThan(0);
    expect(screen.getAllByText("8 Mbps").length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: /调整 TURN 预留/ })).toBeInTheDocument();

    /* 非 admin：没有「全部账号」开关与账号筛选 */
    expect(screen.queryByRole("switch", { name: "查看全部账号的接入点" })).toBeNull();
    expect(screen.queryByRole("combobox", { name: "按账号筛选接入点" })).toBeNull();
  });

  it("空态：人话 + 创建主操作", async () => {
    mountApi(handler({ list: () => json({ total: 0, page: 1, pageSize: 20, items: [] }) }));
    renderPage(<EndpointsPage />, { route: "/endpoints" });

    expect(await screen.findByText("还没有接入点")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /创建接入点/ }).length).toBeGreaterThan(0);
  });

  it("错误：整块错误态 + 重试", async () => {
    mountApi(
      handler({
        list: () =>
          json({ code: "E_UNAVAILABLE", message: "服务暂时不可用" }, 503),
      }),
    );
    renderPage(<EndpointsPage />, { route: "/endpoints" });

    expect(await screen.findByText("接入点暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("无权限：403 就地权限说明，不显示创建主操作", async () => {
    mountApi(
      handler({
        list: () => json({ code: "E_FORBIDDEN", message: "缺少 endpoints:read" }, 403),
      }),
    );
    renderPage(<EndpointsPage />, { route: "/endpoints" });

    expect(await screen.findByText("当前账号没有接入点权限")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /创建接入点/ })).toBeNull();
  });

  it("创建（代理）：三步前进 → 提交 → 成功展示公网 URL", async () => {
    const calls: string[] = [];
    mountApi((url, init) => {
      calls.push(`${init.method ?? "GET"} ${url}`);
      return handler()(url, init);
    });
    renderPage(<EndpointsPage />, { route: "/endpoints" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建接入点/ })[0]);
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("选择接入模式")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.change(await within(dialog).findByLabelText("上游服务地址"), {
      target: { value: "https://api.example.com/app" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));

    const label = await within(dialog).findByLabelText("公网地址前缀（label）");
    fireEvent.change(label, { target: { value: "my-app" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /创建接入点/ }));

    expect(await screen.findByText("接入点已创建")).toBeInTheDocument();
    expect(screen.getAllByText("https://shop.site.fde2e.com").length).toBeGreaterThan(0);
    expect(calls.some((call) => call.startsWith("POST /api/endpoints"))).toBe(true);
  });

  it("创建（隧道）：一次性令牌与 frpc 配置只展示一次", async () => {
    mountApi(handler());
    renderPage(<EndpointsPage />, { route: "/endpoints" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建接入点/ })[0]);
    const dialog = await screen.findByRole("dialog");

    fireEvent.click(within(dialog).getByRole("radio", { name: /隧道/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.change(await within(dialog).findByLabelText("公网地址前缀（label）"), {
      target: { value: "omni-tunnel" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /创建接入点/ }));

    expect(await screen.findByText("隧道接入点已创建")).toBeInTheDocument();
    expect(screen.getByText("令牌与配置只显示这一次")).toBeInTheDocument();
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
    renderPage(<EndpointsPage />, { route: "/endpoints" });

    await screen.findByText("shop");
    fireEvent.click(screen.getAllByRole("button", { name: /创建接入点/ })[0]);
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.change(await within(dialog).findByLabelText("上游服务地址"), {
      target: { value: "https://api.example.com/app" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));

    expect(await within(dialog).findByText("账号带宽剩余不足")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: /创建接入点/ })).toBeDisabled();
  });

  it("390：渲染卡片列表且不渲染表格", async () => {
    mountMobileViewport();
    mountApi(handler());
    renderPage(<EndpointsPage />, { route: "/endpoints" });

    expect(await screen.findByText("shop")).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    expect(document.querySelector('[data-slot="mobile-card-list"]')).not.toBeNull();
  });
});
