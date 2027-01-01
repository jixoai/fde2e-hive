// FDE2E Hive web —— Dive 远程配置页单测（五态/列表/切换设备配置档/编辑表单往返）
import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import type { DiveDevice, DiveProfile } from "@/lib/api";
import { DiveApp } from "@/routes/apps/dive-app";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";
import { splitDialogSummary } from "@/test/dialog-layout";

const NOW = "2026-12-17T10:00:00.000Z";

function makeProfile(overrides: Partial<DiveProfile> = {}): DiveProfile {
  return {
    id: "p-1",
    name: "默认模型",
    description: "团队默认模型配置",
    scope: "shared",
    deviceId: null,
    version: 1,
    config: {
      provider: "openai",
      decider: "gpt-5",
      live_provider: "openai",
      stt: "whisper",
      grounder: "openai",
      base_urls: { openai: "https://api.openai.com/v1" },
      api_keys: { openai: "••••••••" },
    },
    createdAt: "2026-12-10T08:00:00.000Z",
    updatedAt: "2026-12-15T09:30:00.000Z",
    ...overrides,
  };
}

function makeDevice(overrides: Partial<DiveDevice> = {}): DiveDevice {
  return {
    deviceId: "dev-12345678",
    name: "MacBook Pro",
    platform: "macOS",
    appVersion: "0.4.2",
    online: true,
    activeProfileId: "p-1",
    lastSeenAt: "2026-12-17T09:59:00.000Z",
    createdAt: "2026-12-01T08:00:00.000Z",
    updatedAt: "2026-12-17T09:59:00.000Z",
    ...overrides,
  };
}

type RecordedRequest = { raw: string; path: string; method: string; body: unknown };

function mountDive(
  options: {
    profiles?: DiveProfile[];
    devices?: DiveDevice[];
    profilesError?: { code: string; message: string; status?: number };
    devicesError?: { code: string; message: string; status?: number };
  } = {},
): { requests: RecordedRequest[] } {
  const profiles = [...(options.profiles ?? [])];
  const devices = [...(options.devices ?? [])];
  const requests: RecordedRequest[] = [];

  mountApi((raw, init) => {
    const url = new URL(raw, "http://localhost");
    const method = init.method ?? "GET";
    let body: unknown;
    if (typeof init.body === "string" && init.body.length > 0) {
      try {
        body = JSON.parse(init.body);
      } catch {
        body = init.body;
      }
    }
    requests.push({ raw, path: url.pathname, method, body });

    if (url.pathname === "/api/auth/me") return json(makeMe());

    if (url.pathname === "/api/dive/profiles" && method === "GET") {
      if (options.profilesError) {
        return json(
          { code: options.profilesError.code, message: options.profilesError.message },
          options.profilesError.status ?? 500,
        );
      }
      return json({ items: profiles });
    }

    if (url.pathname === "/api/dive/devices" && method === "GET") {
      if (options.devicesError) {
        return json(
          { code: options.devicesError.code, message: options.devicesError.message },
          options.devicesError.status ?? 500,
        );
      }
      return json({ items: devices });
    }

    if (url.pathname === "/api/dive/profiles" && method === "POST") {
      const payload = (body ?? {}) as Partial<DiveProfile>;
      const created = makeProfile({
        id: "p-new",
        name: payload.name ?? "新配置",
        description: payload.description ?? "",
        config: payload.config ?? {},
      });
      profiles.unshift(created);
      return json({ profile: created }, 201);
    }

    const copyMatch = /^\/api\/dive\/profiles\/([^/]+)\/copy$/.exec(url.pathname);
    if (copyMatch && method === "POST") {
      const sourceId = decodeURIComponent(copyMatch[1] ?? "");
      const source = profiles.find((item) => item.id === sourceId) ?? makeProfile({ id: sourceId });
      const payload = (body ?? {}) as { deviceId?: string; name?: string };
      const deviceId = payload.deviceId ?? "";
      const copied: DiveProfile = {
        ...source,
        id: "p-copy",
        name: payload.name ?? `${source.name} 副本`,
        scope: "device",
        deviceId,
        version: 1,
        createdAt: NOW,
        updatedAt: NOW,
      };
      profiles.unshift(copied);
      const deviceIndex = devices.findIndex((item) => item.deviceId === deviceId);
      if (deviceIndex >= 0) {
        const target = devices[deviceIndex];
        if (target) {
          devices[deviceIndex] = { ...target, activeProfileId: copied.id, updatedAt: NOW };
        }
      }
      return json({ profile: copied }, 201);
    }

    const profileMatch = /^\/api\/dive\/profiles\/([^/]+)$/.exec(url.pathname);
    if (profileMatch && method === "DELETE") {
      const id = decodeURIComponent(profileMatch[1] ?? "");
      const index = profiles.findIndex((item) => item.id === id);
      if (index >= 0) profiles.splice(index, 1);
      return json({ ok: true });
    }

    if (profileMatch && method === "PUT") {
      const id = decodeURIComponent(profileMatch[1] ?? "");
      const index = profiles.findIndex((item) => item.id === id);
      const current = profiles[index] ?? makeProfile({ id });
      const patch = (body ?? {}) as Partial<DiveProfile>;
      const updated: DiveProfile = {
        ...current,
        name: patch.name ?? current.name,
        description: patch.description ?? current.description,
        config: patch.config ?? current.config,
        version: current.version + 1,
        updatedAt: NOW,
      };
      if (index >= 0) profiles[index] = updated;
      return json({ profile: updated });
    }

    const activeMatch = /^\/api\/dive\/devices\/([^/]+)\/active-profile$/.exec(url.pathname);
    if (activeMatch && method === "POST") {
      const deviceId = decodeURIComponent(activeMatch[1] ?? "");
      const profileId = ((body ?? {}) as { profileId?: string }).profileId ?? null;
      const index = devices.findIndex((item) => item.deviceId === deviceId);
      const current = devices[index] ?? makeDevice({ deviceId });
      const updated: DiveDevice = { ...current, activeProfileId: profileId, updatedAt: NOW };
      if (index >= 0) devices[index] = updated;
      return json({ device: updated });
    }

    return json({ code: "E_NOT_FOUND", message: "未找到" }, 404);
  });

  renderPage(<DiveApp />, { route: "/apps/dive" });
  return { requests };
}

describe("Dive 远程配置 /apps/dive", () => {
  it("空态：配置档与设备都给出引导（设备提示 freefall dive sync）", async () => {
    mountDive({ profiles: [], devices: [] });

    expect(await screen.findByRole("heading", { name: "Dive 远程配置" })).toBeInTheDocument();
    expect(await screen.findByText("还没有 Dive 配置档")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /新建配置档/ }).length).toBeGreaterThan(0);

    fireEvent.click(screen.getByRole("tab", { name: "设备" }));
    expect(await screen.findByText("还没有 Dive 设备")).toBeInTheDocument();
    expect(screen.getByText("freefall dive sync")).toBeInTheDocument();
  });

  it("有配置档与设备时渲染关键字段、在线状态与当前配置档", async () => {
    const shared = makeProfile({
      id: "p-shared",
      name: "默认配置",
      version: 3,
      config: {
        provider: "openai",
        decider: "gpt-5",
        stt: "whisper",
        base_urls: {
          openai: "https://api.openai.com/v1",
          deepseek: "https://api.deepseek.com/v1",
        },
        api_keys: { openai: "••••••••" },
      },
    });
    const privateProfile = makeProfile({
      id: "p-private",
      name: "Mac 专用",
      scope: "device",
      deviceId: "dev-12345678",
      config: { provider: "deepseek" },
    });
    const otherPrivate = makeProfile({
      id: "p-other",
      name: "其他设备私有",
      scope: "device",
      deviceId: "other-device-0001",
      config: { provider: "openai" },
    });
    const onlineDevice = makeDevice({ activeProfileId: "p-private" });
    const offlineDevice = makeDevice({
      deviceId: "dev-87654321",
      name: "Office Linux",
      platform: "Linux",
      appVersion: "0.4.0",
      online: false,
      activeProfileId: null,
      lastSeenAt: null,
    });

    mountDive({
      profiles: [shared, privateProfile, otherPrivate],
      devices: [onlineDevice, offlineDevice],
    });

    expect(await screen.findByText("默认配置")).toBeInTheDocument();
    expect(screen.getByText("共享配置")).toBeInTheDocument();
    expect(screen.getByText("v3")).toBeInTheDocument();
    expect(screen.getByText("已配置 2 个（openai、deepseek）")).toBeInTheDocument();
    expect(screen.getByText("openai · 已配置")).toBeInTheDocument();
    expect(screen.getByText("Mac 专用")).toBeInTheDocument();
    expect(screen.getAllByText("设备私有").length).toBeGreaterThan(0);
    expect(screen.getAllByText("dev-12345678").length).toBeGreaterThan(0);

    fireEvent.click(screen.getByRole("tab", { name: "设备" }));

    expect(await screen.findByText("MacBook Pro")).toBeInTheDocument();
    expect(screen.getByText("Office Linux")).toBeInTheDocument();
    expect(screen.getByText("在线")).toBeInTheDocument();
    expect(screen.getByText("离线")).toBeInTheDocument();
    expect(screen.getByText("macOS")).toBeInTheDocument();
    expect(screen.getByText("0.4.2")).toBeInTheDocument();
    expect(screen.getAllByText("Mac 专用").length).toBeGreaterThan(0);
    expect(screen.getByText("未选择配置档")).toBeInTheDocument();
    expect(screen.getByText("从未上线")).toBeInTheDocument();
  });

  it("切换设备配置档：只列共享或本设备档，并提交 active-profile 请求", async () => {
    const shared = makeProfile({ id: "p-shared", name: "默认配置" });
    const privateProfile = makeProfile({
      id: "p-private",
      name: "Mac 专用",
      scope: "device",
      deviceId: "dev-12345678",
    });
    const otherPrivate = makeProfile({
      id: "p-other",
      name: "其他设备私有",
      scope: "device",
      deviceId: "other-device-0001",
      config: { provider: "openai" },
    });
    const dev = makeDevice({ activeProfileId: "p-private" });
    const { requests } = mountDive({
      profiles: [shared, privateProfile, otherPrivate],
      devices: [dev],
    });

    fireEvent.click(await screen.findByRole("tab", { name: "设备" }));
    const trigger = await screen.findByLabelText(/MacBook Pro 切换配置档/);
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);

    expect(await screen.findByRole("option", { name: "默认配置" })).toBeInTheDocument();
    expect(screen.getByRole("option", { name: "Mac 专用（设备私有）" })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: /其他设备私有/ })).not.toBeInTheDocument();

    const option = screen.getByRole("option", { name: "默认配置" });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);

    await waitFor(() => {
      const post = requests.find(
        (request) =>
          request.method === "POST" &&
          request.path === "/api/dive/devices/dev-12345678/active-profile",
      );
      expect(post).toBeTruthy();
      expect(post?.body).toEqual({ profileId: "p-shared" });
    });
  });

  it("新建配置档：提交 POST /api/dive/profiles 并刷新列表", async () => {
    const { requests } = mountDive({ profiles: [], devices: [] });

    expect(await screen.findByText("还没有 Dive 配置档")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /新建配置档/ })[0]!);
    const dialog = await screen.findByRole("dialog");
    expect(splitDialogSummary(dialog).allOk).toBe(true);

    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "新配置" } });
    fireEvent.change(within(dialog).getByLabelText("provider"), { target: { value: "openai" } });
    fireEvent.change(within(dialog).getByLabelText("base_urls（供应商=URL，每行一项）"), {
      target: { value: "openai=https://api.openai.com/v1" },
    });
    fireEvent.change(within(dialog).getByLabelText("api_keys（供应商=API Key，每行一项）"), {
      target: { value: "openai=sk-test" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建配置档" }));

    await waitFor(() => {
      const post = requests.find(
        (request) => request.method === "POST" && request.path === "/api/dive/profiles",
      );
      expect(post).toBeTruthy();
      expect(post?.body).toEqual({
        name: "新配置",
        description: "",
        config: {
          provider: "openai",
          base_urls: { openai: "https://api.openai.com/v1" },
          api_keys: { openai: "sk-test" },
        },
      });
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("新配置")).toBeInTheDocument();
  });

  it("配置档模型字段接受 vendor:model 完整规格（如 deepseek:deepseek-v4.1-flash）", async () => {
    const { requests } = mountDive({ profiles: [], devices: [] });

    expect(await screen.findByText("还没有 Dive 配置档")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /新建配置档/ })[0]!);
    const dialog = await screen.findByRole("dialog");

    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "DeepSeek" } });
    fireEvent.change(within(dialog).getByLabelText("provider"), {
      target: { value: "deepseek:deepseek-v4.1-flash" },
    });
    fireEvent.change(within(dialog).getByLabelText("decider"), { target: { value: "local" } });
    fireEvent.change(within(dialog).getByLabelText("grounder"), {
      target: { value: "gemini-computer-use:gemini-3.5-flash-lite" },
    });
    fireEvent.change(within(dialog).getByLabelText("base_urls（供应商=URL，每行一项）"), {
      target: { value: "deepseek=https://api.deepseek.com/v1" },
    });
    fireEvent.change(within(dialog).getByLabelText("api_keys（供应商=API Key，每行一项）"), {
      target: { value: "deepseek=sk-test" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建配置档" }));

    await waitFor(() => {
      const post = requests.find(
        (request) => request.method === "POST" && request.path === "/api/dive/profiles",
      );
      expect(post).toBeTruthy();
      expect(post?.body).toEqual({
        name: "DeepSeek",
        description: "",
        config: {
          provider: "deepseek:deepseek-v4.1-flash",
          decider: "local",
          grounder: "gemini-computer-use:gemini-3.5-flash-lite",
          base_urls: { deepseek: "https://api.deepseek.com/v1" },
          api_keys: { deepseek: "sk-test" },
        },
      });
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("另存副本：选择目标设备后 POST copy 并刷新配置档与设备列表", async () => {
    const shared = makeProfile({
      id: "p-shared",
      name: "默认配置",
      config: { provider: "openai" },
    });
    const dev = makeDevice({ activeProfileId: null });
    const { requests } = mountDive({ profiles: [shared], devices: [dev] });

    expect(await screen.findByText("默认配置")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "另存副本" }));
    const dialog = await screen.findByRole("dialog");

    const trigger = within(dialog).getByLabelText("目标设备");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name: "MacBook Pro" });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);
    fireEvent.click(within(dialog).getByRole("button", { name: "另存副本" }));

    await waitFor(() => {
      const post = requests.find(
        (request) =>
          request.method === "POST" && request.path === "/api/dive/profiles/p-shared/copy",
      );
      expect(post).toBeTruthy();
      expect(post?.body).toEqual({ deviceId: "dev-12345678" });
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("默认配置 副本")).toBeInTheDocument();
  });

  it("编辑配置档：掩码保持不变，新 key/base_url 覆盖，保留未知字段与 settings", async () => {
    const existing = makeProfile({
      id: "p-edit",
      name: "旧名称",
      description: "旧描述",
      version: 2,
      config: {
        provider: "openai",
        decider: "gpt-5",
        base_urls: { openai: "https://api.openai.com/v1" },
        api_keys: { openai: "••••••••" },
        settings: { temperature: 0.2 },
        custom_field: "keep-me",
      },
    });
    const { requests } = mountDive({ profiles: [existing], devices: [] });

    expect(await screen.findByText("旧名称")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "编辑" }));

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByLabelText("名称")).toHaveValue("旧名称");
    expect(within(dialog).getByLabelText("base_urls（供应商=URL，每行一项）")).toHaveValue(
      "openai=https://api.openai.com/v1",
    );
    expect(within(dialog).getByLabelText("api_keys（供应商=API Key，每行一项）")).toHaveValue(
      "openai=••••••••",
    );
    expect(within(dialog).getByLabelText("settings（JSON 对象，可选）")).toHaveValue(
      JSON.stringify({ temperature: 0.2 }, null, 2),
    );

    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "新名称" } });
    fireEvent.change(within(dialog).getByLabelText("base_urls（供应商=URL，每行一项）"), {
      target: {
        value:
          "openai=https://api.openai.com/v1\ndeepseek=https://api.deepseek.com/v1",
      },
    });
    fireEvent.change(within(dialog).getByLabelText("api_keys（供应商=API Key，每行一项）"), {
      target: { value: "openai=••••••••\ndeepseek=sk-new-secret" },
    });

    fireEvent.click(within(dialog).getByRole("button", { name: "保存配置档" }));

    await waitFor(() => {
      const put = requests.find(
        (request) => request.method === "PUT" && request.path === "/api/dive/profiles/p-edit",
      );
      expect(put).toBeTruthy();
      expect(put?.body).toEqual({
        name: "新名称",
        description: "旧描述",
        config: {
          provider: "openai",
          decider: "gpt-5",
          base_urls: {
            openai: "https://api.openai.com/v1",
            deepseek: "https://api.deepseek.com/v1",
          },
          api_keys: {
            openai: "••••••••",
            deepseek: "sk-new-secret",
          },
          settings: { temperature: 0.2 },
          custom_field: "keep-me",
        },
      });
    });

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("编辑弹窗校验：settings 非法 JSON 给可读错误且不提交", async () => {
    const existing = makeProfile({ id: "p-invalid", name: "可编辑配置" });
    const { requests } = mountDive({ profiles: [existing], devices: [] });

    expect(await screen.findByText("可编辑配置")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("settings（JSON 对象，可选）"), {
      target: { value: "{not-json" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存配置档" }));

    expect(await within(dialog).findByText(/settings 不是合法 JSON/)).toBeInTheDocument();
    expect(requests.some((request) => request.method === "PUT")).toBe(false);
  });

  it("加载错误：显示错误态并可重试", async () => {
    mountDive({
      profilesError: { code: "E_INTERNAL", message: "服务端异常", status: 500 },
    });
    expect(await screen.findByText("Dive 配置档暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("权限不足（403）：显示权限态而不白屏", async () => {
    mountDive({
      profilesError: { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限", status: 403 },
    });
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Dive 远程配置" })).toBeInTheDocument();
  });
});
