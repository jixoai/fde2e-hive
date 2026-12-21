import { describe, expect, it } from "vitest";

import type { ModelsProfile } from "@/lib/api";
import { buildModelsProfilePayload, modelsFormValuesFromProfile } from "./models-config";

function makeProfile(config: ModelsProfile["config"], overrides: Partial<ModelsProfile> = {}): ModelsProfile {
  return {
    id: "p-1",
    name: "配置档",
    description: "",
    scope: "shared",
    deviceId: null,
    version: 1,
    config,
    createdAt: "2026-12-10T08:00:00.000Z",
    updatedAt: "2026-12-20T09:30:00.000Z",
    ...overrides,
  };
}

const baseConfig = {
  schemaVersion: 2,
  providers: [
    {
      id: "a6api",
      access: { type: "api-key", ref: "secret:API_KEY" },
      wire: { text: { type: "openai-chat-completions", baseUrl: "https://api.a6api.com/v1" } },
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
} as ModelsProfile["config"];

describe("models-config 表单往返", () => {
  it("文本专有配置档：视觉复选框不因存在文本模型被迫勾选，保存后去掉 image 输入与 vision 路由", () => {
    const profile = makeProfile({
      schemaVersion: 2,
      providers: [
        {
          id: "a6api",
          access: { type: "api-key", ref: "secret:API_KEY" },
          wire: { text: { type: "openai-chat-completions", baseUrl: "https://api.a6api.com/v1" } },
        },
      ],
      models: [
        {
          id: "deepseek-chat",
          providerId: "a6api",
          kind: "text",
          capabilities: { input: ["text"] },
        },
      ],
      routes: { text: "a6api/deepseek-chat" },
      credentials: { API_KEY: "••••••••" },
    });
    const values = modelsFormValuesFromProfile(profile);
    expect(values.vision).toBe(false);

    const saved = buildModelsProfilePayload(values, profile);
    expect(saved.ok).toBe(true);
    if (!saved.ok) return;
    expect(saved.config.models).toEqual([
      {
        id: "deepseek-chat",
        providerId: "a6api",
        kind: "text",
        capabilities: { input: ["text"] },
      },
    ]);
    expect(saved.config.routes).toEqual({ text: "a6api/deepseek-chat" });
    expect((saved.config.routes ?? {}).vision).toBeUndefined();
  });

  it("取消勾选视觉：原有 image 输入与 vision 路由一并清除", () => {
    const profile = makeProfile(baseConfig);
    const values = modelsFormValuesFromProfile(profile);
    expect(values.vision).toBe(true);

    values.vision = false;
    const saved = buildModelsProfilePayload(values, profile);
    expect(saved.ok).toBe(true);
    if (!saved.ok) return;
    expect(saved.config.models).toEqual([
      {
        id: "deepseek-v4.1-flash",
        providerId: "a6api",
        kind: "text",
        capabilities: { input: ["text"], contextWindow: 1000000 },
      },
    ]);
    expect(saved.config.routes).toEqual({ text: "a6api/deepseek-v4.1-flash" });
  });

  it("多 provider 配置档：保留其它 provider 及其模型，不把模型重绑到首个 provider", () => {
    const profile = makeProfile({
      schemaVersion: 2,
      providers: [
        {
          id: "a6api",
          access: { type: "api-key", ref: "secret:API_KEY" },
          wire: { text: { type: "openai-chat-completions", baseUrl: "https://api.a6api.com/v1" } },
        },
        {
          id: "openrouter",
          access: { type: "api-key", ref: "secret:OPENROUTER_KEY" },
          wire: { text: { type: "anthropic-messages", baseUrl: "https://openrouter.ai/api/v1" } },
        },
      ],
      models: [
        {
          id: "deepseek-v4.1-flash",
          providerId: "a6api",
          kind: "text",
          capabilities: { input: ["text", "image"] },
        },
        {
          id: "anthropic/claude-sonnet-5",
          providerId: "openrouter",
          kind: "text",
          capabilities: { input: ["text"] },
        },
      ],
      routes: {
        text: "a6api/deepseek-v4.1-flash",
        decision: "openrouter/anthropic/claude-sonnet-5",
      },
      credentials: { API_KEY: "••••••••", OPENROUTER_KEY: "••••••••" },
    });

    const values = modelsFormValuesFromProfile(profile);
    expect(values.textModels).toBe("deepseek-v4.1-flash");
    expect(values.providerId).toBe("a6api");

    const saved = buildModelsProfilePayload(values, profile);
    expect(saved.ok).toBe(true);
    if (!saved.ok) return;
    const providers = saved.config.providers ?? [];
    expect(providers.map((p) => p.id)).toEqual(["a6api", "openrouter"]);
    expect(providers[1]).toEqual(profile.config.providers?.[1]);
    const models = saved.config.models ?? [];
    expect(models).toHaveLength(2);
    expect(models.find((m) => m.id === "anthropic/claude-sonnet-5")).toEqual(
      profile.config.models?.[1],
    );
    expect(models.find((m) => m.id === "deepseek-v4.1-flash")?.providerId).toBe("a6api");
    expect(saved.config.routes).toEqual({
      text: "a6api/deepseek-v4.1-flash",
      vision: "a6api/deepseek-v4.1-flash",
      decision: "openrouter/anthropic/claude-sonnet-5",
    });
  });

  it("未托管 kind（embedding/realtime/decision）的模型与路由保留", () => {
    const profile = makeProfile({
      schemaVersion: 2,
      providers: [
        {
          id: "a6api",
          access: { type: "api-key", ref: "secret:API_KEY" },
          wire: {
            text: { type: "openai-chat-completions", baseUrl: "https://api.a6api.com/v1" },
            embedding: { type: "openai-embeddings", baseUrl: "https://api.a6api.com/v1" },
            realtime: { type: "openai-realtime", baseUrl: "wss://rt.example/v1" },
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
        {
          id: "text-embedding-4",
          providerId: "a6api",
          kind: "embedding",
          capabilities: { input: ["text"], dimensions: 1536 },
        },
        {
          id: "live-voice",
          providerId: "a6api",
          kind: "realtime",
          capabilities: { input: ["audio"], output: ["audio"] },
        },
      ],
      routes: {
        text: "a6api/deepseek-v4.1-flash",
        vision: "a6api/deepseek-v4.1-flash",
        embedding: "a6api/text-embedding-4",
      },
    });

    const values = modelsFormValuesFromProfile(profile);
    const saved = buildModelsProfilePayload(values, profile);
    expect(saved.ok).toBe(true);
    if (!saved.ok) return;
    const models = saved.config.models ?? [];
    expect(models).toHaveLength(3);
    expect(models.find((m) => m.id === "text-embedding-4")).toEqual(
      profile.config.models?.[1],
    );
    expect(models.find((m) => m.id === "live-voice")).toEqual(profile.config.models?.[2]);
    expect(saved.config.routes?.embedding).toBe("a6api/text-embedding-4");
    const wire = saved.config.providers?.[0]?.wire ?? {};
    expect(wire.embedding).toEqual(profile.config.providers?.[0]?.wire.embedding);
    expect(wire.realtime).toEqual(profile.config.providers?.[0]?.wire.realtime);
  });
});
