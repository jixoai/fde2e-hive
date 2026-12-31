// FDE2E Hive web —— 头像 mutation 的缓存刷新行为（真实 QueryClient，不 mock hooks）
//
// 回归：上传/移除成功后 `useMe()` 已挂载的观察者必须立即拿到新 `/me`（header/sidebar/
// 菜单/首页即时刷新）；此前误用 `invalidateAuth`（removeQueries）会删除缓存且不通知
// 已挂载观察者，界面残留旧头像。
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

import { queryKeys, useMe, useRemoveAvatar, useUploadAvatar } from "@/lib/hooks";
import { makeMe } from "@/test/list-harness";

type AvatarState = { avatarUrl: string | null; avatarUpdatedAt: string | null };

class ProbeBridge {
  upload: (() => Promise<unknown>) | null = null;
  remove: (() => Promise<unknown>) | null = null;
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function renderProbe(bridge: ProbeBridge) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  function Probe() {
    const me = useMe();
    const upload = useUploadAvatar();
    const remove = useRemoveAvatar();
    bridge.upload = () => upload.mutateAsync(new Blob([new Uint8Array(4)], { type: "image/webp" }));
    bridge.remove = () => remove.mutateAsync();
    const account = me.data?.account;
    return (
      <div data-testid="probe">
        {account
          ? `${account.avatarUrl ?? "none"}|${account.avatarUpdatedAt ?? "none"}`
          : "loading"}
      </div>
    );
  }
  render(
    <QueryClientProvider client={queryClient}>
      <Probe />
    </QueryClientProvider>,
  );
  return { queryClient };
}

const fetchMock = vi.fn<typeof fetch>();

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("useUploadAvatar / useRemoveAvatar（真实 QueryClient）", () => {
  it("上传成功后已挂载的 useMe 观察者立刻拿到新 avatarUrl/avatarUpdatedAt，且 query 未被移除", async () => {
    let state: AvatarState = { avatarUrl: null, avatarUpdatedAt: null };
    let meCalls = 0;
    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url === "/api/auth/me") {
        meCalls += 1;
        return json(makeMe(state));
      }
      if (url === "/api/me/avatar" && init?.method === "PUT") {
        state = {
          avatarUrl: "/api/avatars/u-self",
          avatarUpdatedAt: "2026-12-31T10:00:00.000Z",
        };
        return json({ ok: true, ...state });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    const bridge = new ProbeBridge();
    const { queryClient } = renderProbe(bridge);
    expect(await screen.findByText("none|none")).toBeInTheDocument();
    expect(meCalls).toBe(1);

    await act(async () => {
      await bridge.upload?.();
    });

    await waitFor(() =>
      expect(screen.getByTestId("probe").textContent).toBe(
        "/api/avatars/u-self|2026-12-31T10:00:00.000Z",
      ),
    );
    expect(meCalls).toBeGreaterThanOrEqual(2);
    // 关键：query 仍在缓存中（不是 removeQueries 的直接删除）。
    expect(queryClient.getQueryCache().find({ queryKey: queryKeys.me })).toBeDefined();
  });

  it("移除成功后已挂载的 useMe 观察者回退为 null/null", async () => {
    let state: AvatarState = {
      avatarUrl: "/api/avatars/u-self",
      avatarUpdatedAt: "2026-12-31T10:00:00.000Z",
    };
    fetchMock.mockImplementation(async (input, init) => {
      const url = typeof input === "string" ? input : input.toString();
      if (url === "/api/auth/me") return json(makeMe(state));
      if (url === "/api/me/avatar" && init?.method === "DELETE") {
        state = { avatarUrl: null, avatarUpdatedAt: null };
        return json({ ok: true, avatarUrl: null, avatarUpdatedAt: null });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);

    const bridge = new ProbeBridge();
    renderProbe(bridge);
    expect(await screen.findByText("/api/avatars/u-self|2026-12-31T10:00:00.000Z")).toBeInTheDocument();

    await act(async () => {
      await bridge.remove?.();
    });

    await waitFor(() => expect(screen.getByTestId("probe").textContent).toBe("none|none"));
  });
});
