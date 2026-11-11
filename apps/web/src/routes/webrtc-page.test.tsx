// FDE2E Hive web —— 「我的 WebRTC」页单测（G2.3）
//
// 覆盖状态矩阵：待领取（空，不自动签发）/ 加载（同形骨架）/ 成功 / 已过期 / 错误分型
// （403 封禁、429 日额度＋并发＋Retry-After 倒计时按钮禁用、503 可重试、网络）；复制动作。
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { WebrtcPage } from "@/routes/webrtc-page";

const fetchMock = vi.fn<typeof fetch>();
const writeText = vi.fn<(text: string) => Promise<void>>();

function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <WebrtcPage />
    </QueryClientProvider>,
  );
}

function successBody(
  expiresAt = "2100-01-01T00:00:00.000Z",
  mode: "long" | "ttl" = "long",
) {
  return {
    iceServers: [
      { urls: ["stun:webrtc.fde2e.com:3479"] },
      {
        urls: [
          "turn:webrtc.fde2e.com:3479?transport=udp",
          "turn:webrtc.fde2e.com:3479?transport=tcp",
        ],
        username: "1760003600:hive-demo",
        credential: "demo-credential",
      },
    ],
    ttl: mode === "long" ? 2_308_009_468 : 3600,
    expiresAt,
    mode,
    quota: {
      used: 3,
      limit: 200,
      concurrentUsed: 1,
      concurrentLimit: 8,
      bandwidthKbps: 2000,
      accountBandwidthKbps: 20000,
      allocatedKbps: 0,
      availableKbps: 18000,
      activeCredentials: 1,
    },
  };
}

/** 点击「获取凭证」→ 在确认框点击「获取凭证」，等待请求派发。 */
function claim() {
  fireEvent.click(screen.getByRole("button", { name: "获取凭证" }));
  fireEvent.click(screen.getByRole("button", { name: "获取凭证" }));
}

beforeEach(() => {
  writeText.mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", {
    value: { writeText },
    configurable: true,
  });
});

afterEach(() => {
  fetchMock.mockReset();
  writeText.mockReset();
  vi.unstubAllGlobals();
});

describe("WebrtcPage", () => {
  it("领取需确认：点击只打开确认框（说明配额与有效期），确认后才请求", async () => {
    fetchMock.mockResolvedValue(jsonResponse(successBody()));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    fireEvent.click(screen.getByRole("button", { name: "获取凭证" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("获取 TURN 凭证？")).toBeInTheDocument();
    expect(within(dialog).getByText(/消耗 1 次/)).toBeInTheDocument();
    expect(within(dialog).getByText(/长期有效/)).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();

    /* 取消不消耗配额。 */
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(fetchMock).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "获取凭证" }));
    const again = await screen.findByRole("alertdialog");
    fireEvent.click(within(again).getByRole("button", { name: "获取凭证" }));

    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalled();
    });
    const called = fetchMock.mock.calls.map((call) => String(call[0]));
    expect(called).toContain("/api/webrtc/ice");
  });

  it("待领取空态：不自动请求，点击后 GET /api/webrtc/ice", async () => {
    fetchMock.mockResolvedValue(jsonResponse(successBody()));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(screen.getByRole("button", { name: "获取凭证" })).toBeInTheDocument();
    expect(screen.getByText("还没有 TURN 凭证")).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();

    claim();

    await waitFor(() => {
      expect(screen.getByLabelText("iceServers JSON")).toBeInTheDocument();
    });
    const called = fetchMock.mock.calls.map((call) => String(call[0]));
    expect(called).toContain("/api/webrtc/ice");
    const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
    expect(init.credentials).toBe("include");
  });

  it("加载态：请求进行中显示同形骨架（role=status）", async () => {
    let resolve!: (response: Response) => void;
    fetchMock.mockReturnValue(
      new Promise<Response>((res) => {
        resolve = res;
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    claim();

    await waitFor(() => {
      expect(screen.getByRole("status")).toBeInTheDocument();
    });

    resolve(jsonResponse(successBody()));
  });

  it("成功态：渲染 JSON / 长期有效 / 配额与并发 / 带宽预留 / 用法片段", async () => {
    fetchMock.mockResolvedValue(jsonResponse(successBody()));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    claim();

    await waitFor(() => {
      expect(screen.getByText("长期有效")).toBeInTheDocument();
    });
    const json = screen.getByLabelText("iceServers JSON") as HTMLTextAreaElement;
    expect(json.value).toContain("turn:webrtc.fde2e.com:3479?transport=udp");
    expect(json.value).toContain("stun:webrtc.fde2e.com:3479");
    expect(json.value).toContain("demo-credential");
    expect(screen.getByText(/3 \/ 200/)).toBeInTheDocument();
    expect(screen.getByText(/当前活跃凭证 1 个/)).toBeInTheDocument();
    expect(screen.getByText(/2\.0 Mbps/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制 iceServers JSON" })).toBeEnabled();

    // 用法片段就位，且为占位说明（不含真实凭据）
    expect(screen.getByText("omni：设置 → 网络")).toBeInTheDocument();
    const generic = screen.getByLabelText("通用 WebRTC 客户端") as HTMLTextAreaElement;
    expect(generic.value).toContain("RTCPeerConnection");
    expect(generic.value).not.toContain("demo-credential");
  });

  it("复制 JSON：把 iceServers JSON 写入剪贴板", async () => {
    fetchMock.mockResolvedValue(jsonResponse(successBody()));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    claim();

    await waitFor(() => {
      expect(screen.getByLabelText("iceServers JSON")).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole("button", { name: "复制 iceServers JSON" }));

    await waitFor(() => {
      expect(writeText).toHaveBeenCalledTimes(1);
    });
    expect(String(writeText.mock.calls[0]?.[0])).toContain("demo-credential");
  });

  it("已过期（兼容短 TTL）：标记过期并提示重新获取，复制禁用", async () => {
    fetchMock.mockResolvedValue(
      jsonResponse(successBody(new Date(Date.now() - 60_000).toISOString(), "ttl")),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    claim();

    await waitFor(() => {
      expect(screen.getAllByText("已过期").length).toBeGreaterThan(0);
    });
    expect(screen.getByText(/凭证已过期，请重新获取/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制 iceServers JSON" })).toBeDisabled();
  });

  it("429 日额度：配额文案 + 退避倒计时且重试按钮禁用", async () => {
    fetchMock.mockResolvedValue(
      jsonResponse({ code: "E_TURN_DAILY_QUOTA", message: "24 小时 TURN 凭证签发额度已用尽" }, 429, {
        "Retry-After": "90",
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    claim();

    await waitFor(() => {
      expect(screen.getByText("今日 TURN 凭证配额已用尽")).toBeInTheDocument();
    });
    expect(screen.getByText(/24 小时 TURN 凭证签发额度已用尽/)).toBeInTheDocument();
    expect(screen.getByText(/约 2 分钟后可重试/)).toBeInTheDocument();
    const retry = screen.getByRole("button", { name: /重试/ });
    expect(retry).toBeDisabled();
    expect(retry).toHaveTextContent(/重试（\d+ 秒）/);
  });

  it("429 并发上限：独立文案与重试入口", async () => {
    fetchMock.mockResolvedValue(
      jsonResponse({ code: "E_TURN_CONCURRENT_QUOTA", message: "并发 TURN 凭证数已达上限" }, 429, {
        "Retry-After": "30",
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    claim();

    await waitFor(() => {
      expect(screen.getByText("并发 TURN 凭证数已达上限")).toBeInTheDocument();
    });
    expect(screen.getByRole("button", { name: /重试/ })).toBeDisabled();
  });

  it("403 封禁：管理员提示且不提供重试", async () => {
    fetchMock.mockResolvedValue(
      jsonResponse({ code: "E_TURN_BANNED", message: "该账号已被封禁，无法签发 TURN 凭证" }, 403),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    claim();

    await waitFor(() => {
      expect(screen.getByText("该账号已被禁用 WebRTC 凭证")).toBeInTheDocument();
    });
    expect(screen.getByText(/请联系管理员/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /重试/ })).toBeNull();
  });

  it("503 服务不可用：显示可重试错误", async () => {
    fetchMock.mockResolvedValue(
      jsonResponse({ code: "E_UNAVAILABLE", message: "WebRTC 服务暂时不可用，请稍后重试" }, 503),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    claim();

    await waitFor(() => {
      expect(screen.getByText("WebRTC 服务暂时不可用")).toBeInTheDocument();
    });
    expect(screen.getByText(/若持续失败请联系管理员/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /重试/ })).toBeEnabled();
  });

  it("网络错误：给出人话原因与重试", async () => {
    fetchMock.mockRejectedValue(new TypeError("Failed to fetch"));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    claim();

    await waitFor(() => {
      expect(screen.getByText("凭证获取失败")).toBeInTheDocument();
    });
    expect(screen.getByText("网络异常，请稍后重试")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /重试/ })).toBeEnabled();
  });
});
