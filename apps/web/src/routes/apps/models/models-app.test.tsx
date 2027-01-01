// FDE2E Hive web —— 模型管理页单测（五态/列表/切换设备配置档/编辑表单往返）
import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import type { ModelsDevice, ModelsProfile } from "@/lib/api";
import { ModelsApp } from "@/routes/apps/models-app";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";
import { splitDialogSummary } from "@/test/dialog-layout";

const NOW = "2026-12-21T10:00:00.000Z";

function makeProfile(overrides: Partial<ModelsProfile> = {}): ModelsProfile {
  return {
    id: "p-1",
    name: "V1 视觉文本模型",
    description: "带视觉的文本模型组合",
    scope: "shared",
    deviceId: null,
    version: 1,
    config: {
      schemaVersion: 2,
      providers: [
        {
          id: "a6api",
          name: "A6API",
          access: { type: "api-key", ref: "secret:API_KEY" },
          wire: {
            text: { type: "openai-chat-completions", baseUrl: "https://api.a6api.com/v1" },
            image: { type: "openai-images", baseUrl: "https://api.a6api.com/v1" },
            video: { type: "openai-videos", baseUrl: "https://api.a6api.com/v1", job: "async" },
          },
        },
      ],
      models: [
        {
          id: "deepseek-v4.1-flash",
          providerId: "a6api",
          kind: "text",
          capabilities: { input: ["text", "image"], contextWindow: 1000000 },
        },
        {
          id: "gpt-image-2",
          providerId: "a6api",
          kind: "image",
          capabilities: { input: ["text"] },
        },
      ],
      routes: {
        text: "a6api/deepseek-v4.1-flash",
        vision: "a6api/deepseek-v4.1-flash",
        image: "a6api/gpt-image-2",
      },
      credentials: { API_KEY: "••••••••" },
    },
    createdAt: "2026-12-10T08:00:00.000Z",
    updatedAt: "2026-12-20T09:30:00.000Z",
    ...overrides,
  };
}

function makeDevice(overrides: Partial<ModelsDevice> = {}): ModelsDevice {
  return {
    deviceId: "dev-12345678",
    name: "MacBook Pro",
    platform: "macOS",
    appVersion: "0.1.0",
    online: true,
    activeProfileId: "p-1",
    lastSeenAt: "2026-12-21T09:59:00.000Z",
    createdAt: "2026-12-01T08:00:00.000Z",
    updatedAt: "2026-12-21T09:59:00.000Z",
    ...overrides,
  };
}

type RecordedRequest = { raw: string; path: string; method: string; body: unknown };

function mountModels(
  options: {
    profiles?: ModelsProfile[];
    devices?: ModelsDevice[];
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
    if (url.pathname === "/api/models/profiles" && method === "GET") {
      if (options.profilesError) {
        return json(
          { code: options.profilesError.code, message: options.profilesError.message },
          options.profilesError.status ?? 500,
        );
      }
      return json({ items: profiles });
    }
    if (url.pathname === "/api/models/devices" && method === "GET") {
      if (options.devicesError) {
        return json(
          { code: options.devicesError.code, message: options.devicesError.message },
          options.devicesError.status ?? 500,
        );
      }
      return json({ items: devices });
    }
    if (url.pathname === "/api/models/profiles" && method === "POST") {
      const payload = (body ?? {}) as Partial<ModelsProfile>;
      const created = makeProfile({
        id: "p-new",
        name: payload.name ?? "新配置",
        description: payload.description ?? "",
        config: payload.config ?? {},
      });
      profiles.unshift(created);
      return json({ profile: created }, 201);
    }
    const copyMatch = /^\/api\/models\/profiles\/([^/]+)\/copy$/.exec(url.pathname);
    if (copyMatch && method === "POST") {
      const sourceId = decodeURIComponent(copyMatch[1] ?? "");
      const source = profiles.find((item) => item.id === sourceId) ?? makeProfile({ id: sourceId });
      const payload = (body ?? {}) as { deviceId?: string; name?: string };
      const deviceId = payload.deviceId ?? "";
      const copied: ModelsProfile = {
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
    const profileMatch = /^\/api\/models\/profiles\/([^/]+)$/.exec(url.pathname);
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
      const patch = (body ?? {}) as Partial<ModelsProfile>;
      const updated: ModelsProfile = {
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
    const activeMatch = /^\/api\/models\/devices\/([^/]+)\/active-profile$/.exec(url.pathname);
    if (activeMatch && method === "POST") {
      const deviceId = decodeURIComponent(activeMatch[1] ?? "");
      const profileId = ((body ?? {}) as { profileId?: string }).profileId ?? null;
      const index = devices.findIndex((item) => item.deviceId === deviceId);
      const current = devices[index] ?? makeDevice({ deviceId });
      const updated: ModelsDevice = { ...current, activeProfileId: profileId, updatedAt: NOW };
      if (index >= 0) devices[index] = updated;
      return json({ device: updated });
    }
    return json({ code: "E_NOT_FOUND", message: "未找到" }, 404);
  });

  renderPage(<ModelsApp />, { route: "/apps/models" });
  return { requests };
}

describe("模型管理 /apps/models", () => {
  it("空态：配置档与设备都给出引导（设备提示 hive models devices register）", async () => {
    mountModels({ profiles: [], devices: [] });

    expect(await screen.findByRole("heading", { name: "模型管理" })).toBeInTheDocument();
    expect(await screen.findByText("还没有模型配置档")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /新建配置档/ }).length).toBeGreaterThan(0);

    fireEvent.click(screen.getByRole("tab", { name: "设备" }));
    expect(await screen.findByText("还没有模型设备")).toBeInTheDocument();
    expect(screen.getByText("hive models devices register")).toBeInTheDocument();
  });

  it("有配置档与设备时渲染关键字段、能力路由、在线状态与当前配置档", async () => {
    const shared = makeProfile({ id: "p-shared", name: "默认组合", version: 3 });
    const dev = makeDevice({ activeProfileId: "p-shared" });
    mountModels({ profiles: [shared], devices: [dev] });

    expect(await screen.findByText("默认组合")).toBeInTheDocument();
    expect(screen.getByText("a6api")).toBeInTheDocument();
    expect(screen.getByText("https://api.a6api.com/v1")).toBeInTheDocument();
    expect(screen.getByText("2 个")).toBeInTheDocument();
    expect(screen.getByText("文本 · a6api/deepseek-v4.1-flash")).toBeInTheDocument();
    expect(screen.getByText("视觉 · a6api/deepseek-v4.1-flash")).toBeInTheDocument();
    expect(screen.getByText("图片 · a6api/gpt-image-2")).toBeInTheDocument();
    expect(screen.getByText("API_KEY · 已配置")).toBeInTheDocument();
    expect(screen.getByText("v3")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "设备" }));
    expect(await screen.findByText("MacBook Pro")).toBeInTheDocument();
    expect(screen.getByText("在线")).toBeInTheDocument();
    expect(screen.getAllByText("默认组合").length).toBeGreaterThan(0);
  });

  it("设备可切换配置档并只展示可见配置档", async () => {
    const shared = makeProfile({ id: "p-shared", name: "默认配置" });
    const privateMac = makeProfile({
      id: "p-private",
      name: "Mac 专用",
      scope: "device",
      deviceId: "dev-12345678",
    });
    const privateOther = makeProfile({
      id: "p-other",
      name: "其他设备私有",
      scope: "device",
      deviceId: "dev-other-999",
    });
    const dev = makeDevice({ activeProfileId: "p-private" });
    const { requests } = mountModels({ profiles: [shared, privateMac, privateOther], devices: [dev] });

    await screen.findByText("默认配置");
    fireEvent.click(screen.getByRole("tab", { name: "设备" }));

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
          request.path === "/api/models/devices/dev-12345678/active-profile",
      );
      expect(post).toBeTruthy();
      expect(post?.body).toEqual({ profileId: "p-shared" });
    });
  });

  it("新建配置档：V1 快速表单提交 Keel 归一模型文档（文本带视觉 + 自动路由）", async () => {
    const { requests } = mountModels({ profiles: [], devices: [] });

    expect(await screen.findByText("还没有模型配置档")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /新建配置档/ })[0]!);
    const dialog = await screen.findByRole("dialog");
    expect(splitDialogSummary(dialog).allOk).toBe(true);

    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "新组合" } });
    fireEvent.change(within(dialog).getByLabelText("供应商 ID"), { target: { value: "a6api" } });
    fireEvent.change(within(dialog).getByLabelText("Base URL"), {
      target: { value: "https://api.a6api.com/v1" },
    });
    fireEvent.change(within(dialog).getByLabelText("API Key"), {
      target: { value: "sk-test-secret" },
    });
    fireEvent.change(within(dialog).getByLabelText("文本模型（每行一个 ID）"), {
      target: { value: "deepseek-v4.1-flash" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建配置档" }));

    await waitFor(() => {
      const post = requests.find(
        (request) => request.method === "POST" && request.path === "/api/models/profiles",
      );
      expect(post).toBeTruthy();
      expect(post?.body).toEqual({
        name: "新组合",
        description: "",
        config: {
          schemaVersion: 2,
          providers: [
            {
              id: "a6api",
              access: { type: "api-key", ref: "secret:API_KEY" },
              wire: {
                text: { type: "openai-chat-completions", baseUrl: "https://api.a6api.com/v1" },
              },
            },
          ],
          models: [
            {
              id: "deepseek-v4.1-flash",
              providerId: "a6api",
              kind: "text",
              capabilities: { input: ["text", "image"] },
            },
          ],
          routes: {
            text: "a6api/deepseek-v4.1-flash",
            vision: "a6api/deepseek-v4.1-flash",
          },
          credentials: { API_KEY: "sk-test-secret" },
        },
      });
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("新组合")).toBeInTheDocument();
  });

  it("编辑配置档：保留掩码凭据与原有能力字段，新增图片模型后生成 image wire 与路由", async () => {
    const existing = makeProfile({
      id: "p-edit",
      name: "旧名称",
      description: "旧描述",
      version: 2,
      config: {
        schemaVersion: 2,
        providers: [
          {
            id: "a6api",
            name: "A6API",
            access: { type: "api-key", ref: "secret:API_KEY" },
            wire: {
              text: { type: "openai-chat-completions", baseUrl: "https://api.a6api.com/v1" },
              realtime: { type: "openai-realtime", baseUrl: "wss://rt.example/v1" },
            },
          },
        ],
        models: [
          {
            id: "deepseek-v4.1-flash",
            providerId: "a6api",
            kind: "text",
            capabilities: { input: ["text", "image"], contextWindow: 1000000 },
          },
        ],
        routes: { text: "a6api/deepseek-v4.1-flash", vision: "a6api/deepseek-v4.1-flash" },
        credentials: { API_KEY: "••••••••" },
        custom_field: "keep-me",
      },
    });
    const { requests } = mountModels({ profiles: [existing], devices: [] });

    expect(await screen.findByText("旧名称")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    const dialog = await screen.findByRole("dialog");

    expect(within(dialog).getByLabelText("名称")).toHaveValue("旧名称");
    expect(within(dialog).getByLabelText("API Key")).toHaveValue("••••••••");
    expect(within(dialog).getByLabelText("文本模型（每行一个 ID）")).toHaveValue(
      "deepseek-v4.1-flash",
    );
    expect(within(dialog).getByLabelText("能力路由 · 视觉")).toHaveValue(
      "a6api/deepseek-v4.1-flash",
    );

    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "新名称" } });
    fireEvent.change(within(dialog).getByLabelText("图片模型（可选，每行一个）"), {
      target: { value: "gpt-image-2" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存配置档" }));

    await waitFor(() => {
      const put = requests.find(
        (request) => request.method === "PUT" && request.path === "/api/models/profiles/p-edit",
      );
      expect(put).toBeTruthy();
      expect(put?.body).toEqual({
        name: "新名称",
        description: "旧描述",
        config: {
          schemaVersion: 2,
          providers: [
            {
              id: "a6api",
              name: "A6API",
              access: { type: "api-key", ref: "secret:API_KEY" },
              wire: {
                text: { type: "openai-chat-completions", baseUrl: "https://api.a6api.com/v1" },
                realtime: { type: "openai-realtime", baseUrl: "wss://rt.example/v1" },
                image: { type: "openai-images", baseUrl: "https://api.a6api.com/v1" },
              },
            },
          ],
          models: [
            {
              id: "deepseek-v4.1-flash",
              providerId: "a6api",
              kind: "text",
              capabilities: { input: ["text", "image"], contextWindow: 1000000 },
            },
            {
              id: "gpt-image-2",
              providerId: "a6api",
              kind: "image",
              capabilities: { input: ["text"] },
            },
          ],
          routes: {
            text: "a6api/deepseek-v4.1-flash",
            vision: "a6api/deepseek-v4.1-flash",
            image: "a6api/gpt-image-2",
          },
          credentials: { API_KEY: "••••••••" },
          custom_field: "keep-me",
        },
      });
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("新建校验：缺少供应商/模型或 Base URL 非法时不提交", async () => {
    const { requests } = mountModels({ profiles: [], devices: [] });

    expect(await screen.findByText("还没有模型配置档")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /新建配置档/ })[0]!);
    const dialog = await screen.findByRole("dialog");

    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "残缺配置" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建配置档" }));

    expect(await within(dialog).findByText(/请输入供应商 id/)).toBeInTheDocument();
    expect(within(dialog).getByText(/至少填写一个文本模型 ID/)).toBeInTheDocument();
    expect(requests.some((request) => request.method === "POST")).toBe(false);
  });

  it("另存副本：选择目标设备后 POST copy 并刷新配置档与设备列表", async () => {
    const shared = makeProfile({ id: "p-shared", name: "默认组合" });
    const dev = makeDevice({ activeProfileId: null });
    const { requests } = mountModels({ profiles: [shared], devices: [dev] });

    expect(await screen.findByText("默认组合")).toBeInTheDocument();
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
          request.method === "POST" && request.path === "/api/models/profiles/p-shared/copy",
      );
      expect(post).toBeTruthy();
      expect(post?.body).toEqual({ deviceId: "dev-12345678" });
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("默认组合 副本")).toBeInTheDocument();
  });

  it("加载错误：显示错误态并可重试", async () => {
    mountModels({
      profilesError: { code: "E_INTERNAL", message: "服务端异常", status: 500 },
    });
    expect(await screen.findByText("模型配置档暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("权限不足（403）：显示权限态而不白屏", async () => {
    mountModels({
      profilesError: { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限", status: 403 },
    });
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "模型管理" })).toBeInTheDocument();
  });
});
