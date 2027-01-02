// FDE2E Hive web —— 云资源 `/cloud` 页单测
// 覆盖：能力门 / 加载骨架 / 未配置指引 / 空态 / 错误重试 / 成功分组与规格 IP /
// 过滤（地域/状态/类型）/ 动作确认与取消 / start 轻确认 / stop 与 reboot 中断服务确认 /
// pending 禁用 / 失败 toast 与详情 / 乐观更新 / 权限门隐藏操作 / 移动端卡片与 44px 热区。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import type { CloudInstance, CloudInventory, CloudProvider } from "@/lib/cloud-api";
import { CloudPage } from "@/routes/cloud-page";
import { json, makeMe, mountApi, mountMobileViewport, renderPage, resetViewport } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const UCLOUD_PROVIDER: CloudProvider = {
  id: "ucloud",
  name: "UCloud",
  configured: true,
  regions: ["hk", "cn-bj2"],
};

const UCLOUD_UNCONFIGURED: CloudProvider = {
  ...UCLOUD_PROVIDER,
  configured: false,
};

const LIGHTHOST_RUNNING: CloudInstance = {
  id: "ulh-001",
  name: "轻量应用主机 A",
  provider: "ucloud",
  kind: "ulighthost",
  region: "hk",
  zone: "hk-02",
  state: "running",
  privateIps: ["10.0.0.11"],
  publicIps: ["203.0.113.11"],
  specs: { cpu: 2, memoryGb: 2, diskGb: 40, diskType: "CLOUD_SSD" },
  createdAt: "2026-12-20T08:00:00.000Z",
};

const LIGHTHOST_STOPPED: CloudInstance = {
  ...LIGHTHOST_RUNNING,
  id: "ulh-002",
  name: "轻量应用主机 B",
  state: "stopped",
  privateIps: ["10.0.0.12"],
  publicIps: [],
  specs: { cpu: 2, memoryGb: 4, diskGb: 80, diskType: "CLOUD_RSSD" },
};

const UHOST_RUNNING: CloudInstance = {
  ...LIGHTHOST_RUNNING,
  id: "uh-001",
  name: "标准云主机 C",
  kind: "uhost",
  specs: { cpu: 4, memoryGb: 8, diskGb: 120, diskType: "CLOUD_SSD" },
};

const INVENTORY: CloudInventory = {
  items: [LIGHTHOST_RUNNING, LIGHTHOST_STOPPED],
  scannedRegions: 27,
  errors: [],
};

function makeMeWithCaps(capabilities: string[], role = "user") {
  const me = makeMe({ role });
  me.capabilities = capabilities.map((capability) => ({
    capability,
    source: "manual",
    expiresAt: null,
  }));
  return me;
}

type ApiOptions = {
  me?: ReturnType<typeof makeMe>;
  provider?: CloudProvider;
  inventory?: CloudInventory;
  onAction?: (body: Record<string, unknown>, url: string) => Response | Promise<Response>;
  onInstances?: (url: URL) => Response | Promise<Response>;
};

function mountCloudApi(options: ApiOptions = {}) {
  const provider = options.provider ?? UCLOUD_PROVIDER;
  const inventory = options.inventory ?? INVENTORY;
  return mountApi((url, init) => {
    if (url.startsWith("/api/auth/me")) {
      return json(options.me ?? makeMeWithCaps(["cloud:read", "cloud:operate"], "admin"));
    }
    if (url === "/api/cloud/providers") {
      return json({ providers: [provider] });
    }
    if (url.startsWith("/api/cloud/instances?") && (init.method ?? "GET") === "GET") {
      if (options.onInstances) return options.onInstances(new URL(url, "http://localhost")) as Response;
      return json(inventory);
    }
    if (/^\/api\/cloud\/instances\/[^/]+\/[^/]+\/actions$/.test(url) && init.method === "POST") {
      const body = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
      if (options.onAction) return options.onAction(body, url) as Response;
      return json({ ok: true, action: body.action });
    }
    throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
  resetViewport();
});

describe("CloudPage · 五态", () => {
  it("无 cloud:read：显示权限不足态，不请求云资源接口", async () => {
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe());
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<CloudPage />);
    expect(await screen.findByText("无法查看云资源")).toBeInTheDocument();
    expect(screen.getByText(/cloud:read/)).toBeInTheDocument();
    expect(calls.calls.some((url) => url.startsWith("/api/cloud/"))).toBe(false);
  });

  it("加载态：providers 未返回时显示加载骨架", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        return json(makeMeWithCaps(["cloud:read", "cloud:operate"], "admin"));
      }
      if (url === "/api/cloud/providers") {
        return new Promise<Response>(() => undefined) as unknown as Response;
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<CloudPage />);
    expect(await screen.findByRole("status", { name: "加载中" })).toBeInTheDocument();
  });

  it("错误态：providers 失败显示错误与重试；点击重试重新请求", async () => {
    let count = 0;
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        return json(makeMeWithCaps(["cloud:read", "cloud:operate"], "admin"));
      }
      if (url === "/api/cloud/providers") {
        count += 1;
        if (count === 1) {
          return json({ code: "E_UNAVAILABLE", message: "服务暂时不可用，请稍后重试" }, 503);
        }
        return json({ providers: [UCLOUD_PROVIDER] });
      }
      if (url.startsWith("/api/cloud/instances?")) return json(INVENTORY);
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<CloudPage />);
    expect(await screen.findByText("云资源服务暂时无法加载")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(count).toBe(2));
    expect(await screen.findByText("轻量应用主机 A")).toBeInTheDocument();
  });

  it("未配置 UCloud：显示配置指引（仅 env 键名，不请求实例列表）", async () => {
    const api = mountCloudApi({ provider: UCLOUD_UNCONFIGURED });
    renderPage(<CloudPage />);
    expect(await screen.findByText("尚未配置 UCloud")).toBeInTheDocument();
    expect(screen.getByText("UCLOUD_ACCESS_KEY_ID")).toBeInTheDocument();
    expect(screen.getByText("UCLOUD_ACCESS_KEY_SECRET")).toBeInTheDocument();
    expect(api.calls.some((url) => url.startsWith("/api/cloud/instances"))).toBe(false);
  });

  it("空态：账号已连通，暂无云主机", async () => {
    mountCloudApi({ inventory: { items: [], scannedRegions: 27, errors: [] } });
    renderPage(<CloudPage />);
    expect(await screen.findByText("账号已连通，暂无云主机")).toBeInTheDocument();
  });

  it("成功态：两套分组、状态徽标、规格与公私网 IP；UHost 0 时不显示空组", async () => {
    mountCloudApi();
    renderPage(<CloudPage />);

    const ulhSection = await screen.findByRole("region", { name: "轻量云主机" });
    expect(within(ulhSection).getByText("轻量应用主机 A")).toBeInTheDocument();
    expect(within(ulhSection).getByText("轻量应用主机 B")).toBeInTheDocument();
    expect(within(ulhSection).getByText("运行中")).toBeInTheDocument();
    expect(within(ulhSection).getByText("已停止")).toBeInTheDocument();
    expect(within(ulhSection).getAllByText("hk / hk-02").length).toBe(2);
    expect(within(ulhSection).getByText("2 核 · 2 GB 内存 · 40 GB 磁盘")).toBeInTheDocument();
    expect(within(ulhSection).getByText("203.0.113.11")).toBeInTheDocument();
    expect(within(ulhSection).getAllByText("10.0.0.11").length).toBeGreaterThan(0);
    expect(screen.queryByRole("region", { name: "云主机" })).toBeNull();
    expect(screen.getByRole("heading", { level: 1, name: "云资源" })).toBeInTheDocument();
    expect(screen.getByText(/2 台 · 27 个地域/)).toBeInTheDocument();
    expect(screen.getByText(/60 秒内复用缓存/)).toBeInTheDocument();
  });

  it("实例接口错误：显示可重试错误态，Retry 带 refresh=1 重新请求", async () => {
    let instanceCalls = 0;
    const api = mountCloudApi({
      onInstances: () => {
        instanceCalls += 1;
        if (instanceCalls === 1) {
          return json({ code: "E_INTERNAL", message: "服务暂时不可用，请稍后重试" }, 500);
        }
        return json({ ...INVENTORY, items: [LIHGHT_FOR_RETRY()] });
      },
    });
    function LIHGHT_FOR_RETRY(): CloudInstance {
      return { ...LIGHTHOST_RUNNING, id: "ulh-after-retry" };
    }
    renderPage(<CloudPage />);
    expect(await screen.findByText("云资源暂时无法加载")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(instanceCalls).toBe(2));
    expect(await screen.findByText("轻量应用主机 A")).toBeInTheDocument();
    expect(api.calls.filter((url) => url.startsWith("/api/cloud/instances?")).at(-1)).toContain(
      "refresh=1",
    );
  });

  it("部分地域扫描失败：显示地域+稳定码人话（不出现上游原文），不阻断列表", async () => {
    mountCloudApi({
      inventory: {
        ...INVENTORY,
        errors: [
          { region: "cn-bj2", code: "timeout" },
          { region: "us-ca", code: "retcode_240" },
          { region: "ge-fra", code: "invalid_response" },
          { region: "sg", code: "http_429" },
        ],
      },
    });
    renderPage(<CloudPage />);
    expect(await screen.findByText("部分地域扫描失败")).toBeInTheDocument();
    expect(screen.getByText(/cn-bj2（timeout）：UCloud 请求超时/)).toBeInTheDocument();
    expect(screen.getByText(/us-ca（retcode_240）：UCloud 账号权限不足/)).toBeInTheDocument();
    expect(screen.getByText(/ge-fra（invalid_response）：UCloud 服务响应异常/)).toBeInTheDocument();
    expect(screen.getByText(/sg（http_429）：UCloud 请求过于频繁/)).toBeInTheDocument();
    expect(screen.getByText("轻量应用主机 A")).toBeInTheDocument();
  });
});

describe("CloudPage · 过滤", () => {
  function chooseOption(triggerName: string, optionName: string | RegExp) {
    const trigger = screen.getByRole("combobox", { name: triggerName });
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    return screen.findByRole("option", { name: optionName }).then((option) => {
      fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
      fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
      fireEvent.click(option);
    });
  }

  it("按类型过滤：只显示云主机分组", async () => {
    mountCloudApi({ inventory: { ...INVENTORY, items: [LIGHTHOST_RUNNING, UHOST_RUNNING] } });
    renderPage(<CloudPage />);
    await screen.findByRole("region", { name: "轻量云主机" });
    await chooseOption("筛选类型", "云主机");
    await waitFor(() => expect(screen.queryByRole("region", { name: "轻量云主机" })).toBeNull());
    const uhSection = screen.getByRole("region", { name: "云主机" });
    expect(within(uhSection).getByText("标准云主机 C")).toBeInTheDocument();
  });

  it("按状态过滤：只显示运行中实例；无结果时给清除筛选", async () => {
    mountCloudApi();
    renderPage(<CloudPage />);
    await screen.findByRole("region", { name: "轻量云主机" });
    await chooseOption("筛选状态", "已停止");
    await waitFor(() => expect(screen.queryByText("轻量应用主机 A")).toBeNull());
    expect(screen.getByText("轻量应用主机 B")).toBeInTheDocument();
    await chooseOption("筛选状态", "启动中");
    expect(await screen.findByText("没有符合条件的云主机")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "清除筛选" })[0]!);
    expect(await screen.findByText("轻量应用主机 A")).toBeInTheDocument();
    expect(screen.getByText("轻量应用主机 B")).toBeInTheDocument();
  });

  it("按地域过滤：只保留所选地域实例", async () => {
    mountCloudApi({
      inventory: {
        ...INVENTORY,
        items: [LIGHTHOST_RUNNING, { ...LIGHTHOST_STOPPED, region: "cn-bj2", zone: "cn-bj2-02" }],
      },
    });
    renderPage(<CloudPage />);
    await screen.findByText("轻量应用主机 A");
    await chooseOption("筛选地域", "cn-bj2");
    await waitFor(() => expect(screen.queryByText("轻量应用主机 A")).toBeNull());
    expect(screen.getByText("轻量应用主机 B")).toBeInTheDocument();
    expect(screen.getByText("cn-bj2 / cn-bj2-02")).toBeInTheDocument();
  });
});

describe("CloudPage · 动作与能力门", () => {
  it("无 cloud:operate：不显示操作按钮，但有可见「仅查看权限」说明与每行「仅可查看」提示", async () => {
    mountCloudApi({ me: makeMeWithCaps(["cloud:read"], "admin") });
    renderPage(<CloudPage />);
    await screen.findByText("轻量应用主机 A");
    expect(screen.queryByRole("button", { name: /停止 / })).toBeNull();
    expect(screen.queryByRole("button", { name: /重启 / })).toBeNull();
    expect(screen.queryByRole("button", { name: /启动 / })).toBeNull();
    expect(screen.getByText("仅查看权限")).toBeInTheDocument();
    expect(screen.getByText(/需要「操作云资源」（cloud:operate）能力/)).toBeInTheDocument();
    expect(screen.getAllByText("仅可查看").length).toBe(2);
  });

  it("仅授予 cloud:operate，/me 附带后端派生的 cloud:read：操作与查看同时可用", async () => {
    // 存储授予只有 cloud:operate；后端 /me 通过 appendImpliedCloudCapabilities 附带 cloud:read，
    // 前端 can("cloud:read") 精确匹配依赖这份派生项，不自行从 operate 推导。
    const me = makeMeWithCaps(["cloud:operate"], "admin");
    me.capabilities.push({ capability: "cloud:read", source: "manual", expiresAt: null });
    mountCloudApi({ me });
    renderPage(<CloudPage />);
    await screen.findByText("轻量应用主机 A");
    expect(screen.queryByText("仅查看权限")).toBeNull();
    expect(screen.getByRole("button", { name: "停止 轻量应用主机 A" })).toBeInTheDocument();
  });

  it("start 轻确认：对话框无「中断服务」；确认后 POST 携带 provider/region/action/confirm", async () => {
    let actionBody: Record<string, unknown> | null = null;
    let actionUrl = "";
    mountCloudApi({
      onAction: (body, url) => {
        actionBody = body;
        actionUrl = url;
        return json({ ok: true, action: body.action });
      },
    });
    renderPage(<CloudPage />);
    await screen.findByText("轻量应用主机 B");
    fireEvent.click(screen.getByRole("button", { name: "启动 轻量应用主机 B" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("启动云主机")).toBeInTheDocument();
    expect(within(dialog).queryByText(/中断服务/)).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "启动实例" }));
    await waitFor(() => expect(actionBody).not.toBeNull());
    expect(actionUrl).toBe("/api/cloud/instances/ulighthost/ulh-002/actions");
    expect(actionBody).toEqual({
      provider: "ucloud",
      region: "hk",
      action: "start",
      confirm: true,
    });
    const { toast } = await import("sonner");
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith("已启动 轻量应用主机 B"));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });

  it("stop 二次确认：写明会中断服务；取消不发请求", async () => {
    const api = mountCloudApi();
    renderPage(<CloudPage />);
    await screen.findByText("轻量应用主机 A");
    fireEvent.click(screen.getByRole("button", { name: "停止 轻量应用主机 A" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("停止云主机")).toBeInTheDocument();
    expect(within(dialog).getByText(/轻量应用主机 A.*hk \/ hk-02.*会中断服务/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(api.calls.some((url) => url.includes("/actions"))).toBe(false);
  });

  it("reboot 二次确认：写明会中断服务；确认后 POST 并局部刷新", async () => {
    let actionBody: Record<string, unknown> | null = null;
    const api = mountCloudApi({
      onAction: (body) => {
        actionBody = body;
        return json({ ok: true, action: body.action });
      },
    });
    renderPage(<CloudPage />);
    await screen.findByText("轻量应用主机 A");
    fireEvent.click(screen.getByRole("button", { name: "重启 轻量应用主机 A" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/会中断服务/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "重启实例" }));
    await waitFor(() => expect(actionBody).not.toBeNull());
    expect(actionBody).toMatchObject({ action: "reboot", confirm: true });
    expect(api.calls.filter((url) => url.startsWith("/api/cloud/instances?")).length).toBeGreaterThan(1);
  });

  it("pending：确认后按钮禁用并显示处理中", async () => {
    const pending: { resolve: ((response: Response) => void) | null } = { resolve: null };
    mountCloudApi({
      onAction: () =>
        new Promise<Response>((resolve) => {
          pending.resolve = resolve;
        }),
    });
    renderPage(<CloudPage />);
    await screen.findByText("轻量应用主机 A");
    fireEvent.click(screen.getByRole("button", { name: "停止 轻量应用主机 A" }));
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "停止实例" }));
    await waitFor(() =>
      expect(within(dialog).getByRole("button", { name: /处理中/ })).toBeDisabled(),
    );
    expect(within(dialog).getByRole("button", { name: "取消" })).toBeDisabled();
    pending.resolve?.(json({ ok: true, action: "stop" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  });

  it("失败：502 E_CLOUD_PROVIDER 展示固定可读文案 + toast.error，不显示上游原文", async () => {
    mountCloudApi({
      onAction: () =>
        json(
          {
            code: "E_CLOUD_PROVIDER",
            message: "upstream raw: UCloud 500 InternalError trace=abc",
          },
          502,
        ),
    });
    renderPage(<CloudPage />);
    await screen.findByText("轻量应用主机 A");
    fireEvent.click(screen.getByRole("button", { name: "停止 轻量应用主机 A" }));
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "停止实例" }));
    expect(await within(dialog).findByText("操作失败")).toBeInTheDocument();
    expect(
      within(dialog).getByText("云服务暂时不可用，请稍后重试。"),
    ).toBeInTheDocument();
    expect(document.body.textContent ?? "").not.toContain("upstream raw");
    expect(document.body.textContent ?? "").not.toContain("InternalError");
    const { toast } = await import("sonner");
    await waitFor(() => expect(toast.error).toHaveBeenCalled());
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
  });

  it("成功后乐观更新：动作受理后状态先变为「停止中」，随后的强制刷新用服务端结果覆盖", async () => {
    let instanceCalls = 0;
    const refreshHolder: { release: ((response: Response) => void) | null } = { release: null };
    mountCloudApi({
      onAction: (body) => json({ ok: true, action: body.action }),
      onInstances: () => {
        instanceCalls += 1;
        if (instanceCalls === 1) return json(INVENTORY);
        // 动作后的强制刷新挂起，便于断言乐观中间态。
        return new Promise<Response>((resolve) => {
          refreshHolder.release = resolve;
        });
      },
    });
    renderPage(<CloudPage />);
    await screen.findByText("轻量应用主机 A");
    fireEvent.click(screen.getByRole("button", { name: "停止 轻量应用主机 A" }));
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "停止实例" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    const section = screen.getByRole("region", { name: "轻量云主机" });
    expect(await within(section).findByText("停止中")).toBeInTheDocument();
    expect(within(section).queryByText("运行中")).toBeNull();
    refreshHolder.release?.(json(INVENTORY));
    expect(await within(section).findByText("运行中")).toBeInTheDocument();
    expect(await screen.findByText(/上次刷新/)).toBeInTheDocument();
  });
});

describe("CloudPage · 移动端 390", () => {
  it("卡片单列且不渲染表格 DOM；操作按钮含 44px 热区类", async () => {
    mountMobileViewport();
    mountCloudApi();
    renderPage(<CloudPage />);
    await screen.findByText("轻量应用主机 A");
    expect(document.querySelector("table")).toBeNull();
    expect(document.querySelectorAll('[role="listitem"]').length).toBe(2);
    const button = screen.getByRole("button", { name: "停止 轻量应用主机 A" });
    expect(button.className).toContain("max-md:h-11");
    expect(button.className).toContain("pointer-coarse:h-11");
  });
});

describe("CloudPage · 稳定码与能力门补充", () => {
  it("cloud:operate 但缺 cloud:read 的 /me（不应发生）：仍显示权限不足且不请求接口", async () => {
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithCaps(["cloud:operate"], "admin"));
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<CloudPage />);
    expect(await screen.findByText("无法查看云资源")).toBeInTheDocument();
    expect(calls.calls.some((url) => url.startsWith("/api/cloud/"))).toBe(false);
  });

  it("cloudRegionErrorText 映射稳定码；未知码回退通用人话，不回显上游原文", async () => {
    const { cloudRegionErrorText, formatRegionErrors } = await import("@/routes/cloud-page");
    expect(cloudRegionErrorText("retcode_240")).toBe("UCloud 账号权限不足");
    expect(cloudRegionErrorText("retcode_170")).toBe("UCloud 凭证校验失败");
    expect(cloudRegionErrorText("invalid_response")).toBe("UCloud 服务响应异常");
    expect(cloudRegionErrorText("timeout")).toBe("UCloud 请求超时");
    expect(cloudRegionErrorText("network")).toBe("无法连接 UCloud 服务");
    expect(cloudRegionErrorText("http_429")).toBe("UCloud 请求过于频繁");
    expect(cloudRegionErrorText("provider_error")).toBe("云服务拒绝请求");
    expect(cloudRegionErrorText("weird_upstream")).toBe("云服务拒绝请求");
    expect(formatRegionErrors([{ region: "hk", code: "timeout" }, { region: "hk", code: "timeout" }])).toBe(
      "hk（timeout）：UCloud 请求超时",
    );
  });
});
