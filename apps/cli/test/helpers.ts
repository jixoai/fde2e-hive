/**
 * 测试基建：内存流 / 假 stdin / 假 API 服务器 / 沙箱环境（XDG_CONFIG_HOME 隔离）。
 * 零第三方依赖（node:http 直连；MSW 不引入——本包同时对「零网络」有断言需求）。
 */
import { createServer, type Server } from "node:http";
import { mkdtempSync, rmSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { runCli } from "../src/lib/runtime/run.ts";
import type { InputStreamLike, OutputStreamLike } from "../src/lib/runtime/types.ts";

/* ------------------------------------------------------------------ 流模拟 */

export type MemoryStream = OutputStreamLike & { text(): string };

export function memoryStream(options: { isTTY?: boolean } = {}): MemoryStream {
  let buffer = "";
  const stream: MemoryStream = {
    isTTY: options.isTTY,
    write(chunk: string): boolean {
      buffer += chunk;
      return true;
    },
    text: () => buffer,
  };
  return stream;
}

export type FakeStdin = InputStreamLike & { push(chunk: string): void; end(): void };

/** 假 stdin：先推的后到（未挂监听时排队，挂上/恢复时冲刷），支持管道语义测试 */
export function fakeStdin(options: { isTTY?: boolean } = {}): FakeStdin {
  type Listener = (chunk?: unknown) => void;
  const listeners = new Map<string, Listener[]>();
  const queue: Array<() => void> = [];
  const emit = (event: string, chunk?: unknown): void => {
    // 先快照：监听器可能在回调里自我移除
    const snapshot = (listeners.get(event) ?? []).slice();
    for (const listener of snapshot) listener(chunk);
  };
  const hasDataListener = (): boolean => (listeners.get("data") ?? []).length > 0;
  const flush = (): void => {
    while (queue.length > 0 && hasDataListener()) {
      const task = queue.shift();
      task?.();
    }
  };
  const stream: FakeStdin = {
    isTTY: options.isTTY,
    on(event: string, listener: Listener) {
      const list = listeners.get(event) ?? [];
      list.push(listener);
      listeners.set(event, list);
      if (event === "data") flush();
      return stream;
    },
    removeListener(event: string, listener: Listener) {
      const list = listeners.get(event) ?? [];
      const index = list.indexOf(listener);
      if (index >= 0) list.splice(index, 1);
      return stream;
    },
    setEncoding() {
      return stream;
    },
    resume() {
      flush();
      return stream;
    },
    pause() {
      return stream;
    },
    push(chunk: string) {
      if (hasDataListener()) emit("data", chunk);
      else queue.push(() => emit("data", chunk));
      return undefined;
    },
    end() {
      if (hasDataListener()) emit("end");
      else queue.push(() => emit("end"));
      return undefined;
    },
  };
  return stream;
}

/* ---------------------------------------------------------------- 假 API 服务 */

export type FakeApiHit = {
  method: string;
  /** URL pathname（无查询串） */
  path: string;
  search: string;
  headers: Record<string, string | string[] | undefined>;
  body: string;
};

export type FakeApiHandler = (hit: FakeApiHit, reply: FakeApiReply) => boolean | void | Promise<boolean | void>;

export type FakeApiReply = {
  /** 回 JSON（status 默认 200；headers 附加） */
  json(status: number, payload: unknown, headers?: Record<string, string>): void;
  /** 回纯文本 */
  text(status: number, body: string): void;
};

export type FakeApi = {
  baseUrl: string;
  hits: FakeApiHit[];
  close(): Promise<void>;
};

/** 假 API：记录全部请求（含头/体）；未处理的请求回 404 E_NOT_FOUND */
export async function startFakeApi(handler?: FakeApiHandler): Promise<FakeApi> {
  const hits: FakeApiHit[] = [];
  const server: Server = createServer((req, res) => {
    void (async () => {
      const chunks: Buffer[] = [];
      for await (const chunk of req) chunks.push(Buffer.from(chunk));
      const hit: FakeApiHit = {
        method: req.method ?? "GET",
        path: new URL(req.url ?? "/", "http://127.0.0.1").pathname,
        search: new URL(req.url ?? "/", "http://127.0.0.1").search,
        headers: req.headers,
        body: Buffer.concat(chunks).toString("utf8"),
      };
      hits.push(hit);
      let settled = false;
      const reply: FakeApiReply = {
        json(status, payload, headers = {}) {
          settled = true;
          res.writeHead(status, { "content-type": "application/json", ...headers });
          res.end(JSON.stringify(payload));
        },
        text(status, body) {
          settled = true;
          res.writeHead(status, { "content-type": "text/plain" });
          res.end(body);
        },
      };
      if (handler !== undefined) await handler(hit, reply);
      if (!settled) {
        // 未处理一律回 404（绝不挂起请求；零网络用例对 hit 计数断言）
        reply.json(404, { code: "E_NOT_FOUND", message: `fake api 未处理：${hit.method} ${hit.path}` });
      }
    })();
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  const port = typeof address === "object" && address !== null ? address.port : 0;
  return {
    baseUrl: `http://127.0.0.1:${port}`,
    hits,
    close: () =>
      new Promise<void>((resolve) => {
        server.closeAllConnections?.();
        server.close(() => resolve());
      }),
  };
}

/* -------------------------------------------------------------------- 沙箱 */

export type Sandbox = {
  dir: string;
  env: Record<string, string | undefined>;
  cleanup(): void;
};

/** 隔离的 XDG_CONFIG_HOME/HOME（避免触碰真实用户配置与凭据） */
export function createSandbox(extraEnv: Record<string, string | undefined> = {}): Sandbox {
  const dir = mkdtempSync(path.join(os.tmpdir(), "hive-cli-test-"));
  const env: Record<string, string | undefined> = {
    ...Object.fromEntries(Object.entries(process.env)),
    XDG_CONFIG_HOME: path.join(dir, "config"),
    HOME: dir,
    CI: "1",
    ...extraEnv,
  };
  return {
    dir,
    env,
    cleanup() {
      rmSync(dir, { recursive: true, force: true });
    },
  };
}

/* ------------------------------------------------------------------- runCli */

export type CapturedRun = {
  exitCode: number;
  stdout: string;
  stderr: string;
  stdin: FakeStdin;
};

export async function runCliCaptured(
  argv: readonly string[],
  options: {
    /** 必填：请传沙箱 env（禁止测试触碰真实 HOME/XDG 配置与凭据） */
    env: Record<string, string | undefined>;
    cwd?: string;
    interactive?: boolean;
    stdin?: FakeStdin | string;
    fetchImpl?: typeof fetch;
    ask?: Parameters<typeof runCli>[0]["ask"];
  },
): Promise<CapturedRun> {
  const stdout = memoryStream({ isTTY: false });
  const stderr = memoryStream({ isTTY: false });
  const stdin = typeof options.stdin === "string" ? fakeStdin() : (options.stdin ?? fakeStdin());
  if (typeof options.stdin === "string") {
    (stdin as FakeStdin).push(options.stdin);
    (stdin as FakeStdin).end();
  }
  const exitCode = await runCli({
    argv,
    cwd: options.cwd,
    env: options.env,
    stdin,
    stdout,
    stderr,
    interactive: options.interactive ?? false,
    ask: options.ask,
    fetchImpl: options.fetchImpl,
  });
  return { exitCode, stdout: stdout.text(), stderr: stderr.text(), stdin };
}

/** 解析 stderr 中打印的授权 URL（回环登录测试用） */
export function parseAuthorizeUrl(stderr: string): URL {
  const match = /https?:\/\/[^\s]+cli\/authorize[^\s]*/.exec(stderr);
  if (match === null) throw new Error(`未在 stderr 找到授权 URL：\n${stderr}`);
  return new URL(match[0]);
}
