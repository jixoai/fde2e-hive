// FDE2E Hive web —— 收款实时通道与分配渠道选择单测（N1/N2/R5 回归）
//
// - PayApp 挂载 `usePayEventStream`：打开 `/api/pay/events/stream` EventSource，
//   收到 change 后失效收款查询；卸载时关闭。
// - 被分配 manage 角色时，应用详情渠道绑定行显示归属者渠道名称并可添加。
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { Route, Routes } from "react-router";

import { PayApp } from "@/routes/pay/pay-app";
import { PAY_EVENTS_STREAM_URL } from "@/lib/pay-api";
import { renderPage } from "@/test/list-harness";
import { PAY_APP, PAY_CHANNEL, mountPayApi } from "@/routes/pay/pay-test-fixtures";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

class FakeEventSource {
  static instances: FakeEventSource[] = [];
  readonly url: string;
  readonly withCredentials: boolean;
  onopen: ((event: Event) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent) => void) | null = null;
  closed = false;
  private listeners = new Map<string, Set<EventListener>>();

  constructor(url: string, init?: EventSourceInit) {
    this.url = url;
    this.withCredentials = init?.withCredentials ?? false;
    FakeEventSource.instances.push(this);
  }
  addEventListener(type: string, listener: EventListener): void {
    const set = this.listeners.get(type) ?? new Set<EventListener>();
    set.add(listener);
    this.listeners.set(type, set);
  }
  removeEventListener(type: string, listener: EventListener): void {
    this.listeners.get(type)?.delete(listener);
  }
  close(): void {
    this.closed = true;
  }
  open(): void {
    this.onopen?.(new Event("open"));
  }
  emit(type: string, data = "{}"): void {
    const event = new MessageEvent(type, { data });
    for (const listener of this.listeners.get(type) ?? []) listener(event);
    if (type === "message") this.onmessage?.(event);
  }
}

function installFakeEventSource(): void {
  FakeEventSource.instances = [];
  vi.stubGlobal("EventSource", FakeEventSource as unknown as typeof EventSource);
}

function renderPay(route: string) {
  return renderPage(
    <Routes>
      <Route path="/pay/*" element={<PayApp />} />
    </Routes>,
    { route },
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("收款实时通道（SSE）", () => {
  it("挂载打开 /api/pay/events/stream，收到 change 后失效查询，卸载关闭", async () => {
    installFakeEventSource();
    const api = mountPayApi({ capabilities: ["pay:read"] });
    const { unmount } = renderPay("/pay/apps");

    expect(await screen.findByText("小满的空间")).toBeInTheDocument();
    const sources = FakeEventSource.instances.filter((s) => s.url === PAY_EVENTS_STREAM_URL);
    expect(sources.length).toBe(1);
    expect(sources[0].withCredentials).toBe(true);

    const before = api.requests.filter((r) => r.path === "/api/pay/apps").length;
    await act(async () => {
      sources[0].open();
      sources[0].emit("change");
    });
    await waitFor(() => {
      const after = api.requests.filter((r) => r.path === "/api/pay/apps").length;
      expect(after).toBeGreaterThan(before);
    });

    unmount();
    expect(sources[0].closed).toBe(true);
  });
});

describe("应用详情绑定渠道选择（N2）", () => {
  it("被分配 manage 角色：渠道绑定行显示渠道名称并支持添加渠道", async () => {
    installFakeEventSource();
    mountPayApi({
      capabilities: ["pay.app:app_AbCdEfGhIjKlMnOpQrStUv:manage"],
      fixtures: {
        apps: [{ ...PAY_APP, myRole: "manage" }],
        channels: [PAY_CHANNEL],
        bindings: [{ appId: PAY_APP.id, channelId: PAY_CHANNEL.id, mode: "fixed", weight: 1, enabled: true, createdAt: "2026-12-21T10:00:00.000Z" }],
      },
    });
    renderPay(`/pay/apps/${PAY_APP.id}`);

    expect(await screen.findByText("小满的空间")).toBeInTheDocument();
    // 绑定行使用渠道下拉展示渠道名称（不是裸 uuid）。
    expect(await screen.findAllByText(PAY_CHANNEL.label)).not.toHaveLength(0);
    const picker = screen.getByLabelText("绑定渠道");
    fireEvent.pointerDown(picker, { button: 0, ctrlKey: false });
    fireEvent.click(picker);
    expect(await screen.findByRole("option", { name: PAY_CHANNEL.label })).toBeInTheDocument();
  });
});
