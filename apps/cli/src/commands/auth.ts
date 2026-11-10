/**
 * 手写命令：auth（设计 §5.3/§5.4）。
 *
 * - `hive auth login`：默认回环 PKCE 浏览器授权（127.0.0.1 随机口、state+PKCE、120s 超时、
 *   `--no-browser` 仅打印 URL）；`--token <t>|--token -|--token`（TTY 掩码）为粘贴兜底；
 *   两条路径都在**落盘前**以 whoami 校验，失败不留痕；非 TTY 无 token → 立即 exit 1 指路。
 * - `hive auth logout`：删除本地凭据；含 tokenId 时 best-effort 服务端撤销；env 来源提示。
 * - `hive auth whoami`：JSON 快照（user/capabilities/authSource/token/apiBase）；未认证 exit 1。
 * - `hive auth introspect`（隐藏）：服务级核验（HIVE_SERVICE_SECRET；凭据走 stdin/文件，不入 argv）。
 */
import { spawn } from "node:child_process";
import { createHash, randomBytes, timingSafeEqual } from "node:crypto";
import { readFileSync } from "node:fs";
import http from "node:http";
import path from "node:path";
import { ApiClient } from "../lib/api.ts";
import { openApi, openApiWithToken, resolveAuthContext } from "../lib/api-access.ts";
import { fillPath, operationPath } from "../lib/catalog.ts";
import { clearCredentials, readCredentials, writeCredentials } from "../lib/credentials.ts";
import { CliError } from "../lib/errors.ts";
import { signServiceRequest, SERVICE_SIGN_HEADER, SERVICE_TS_HEADER } from "../lib/service-sign.ts";
import { banner, hint, info, success, warn } from "../lib/ui/notices.ts";
import { writeStdoutPayload } from "../lib/ui/output.ts";
import { readLineFromStdin, readMaskedFromTty } from "../lib/ui/prompt.ts";
import { createSpinner } from "../lib/ui/spinner.ts";
import type { CommandContext, CommandNode } from "../lib/runtime/types.ts";

const LOGIN_TIMEOUT_DEFAULT_SECONDS = 120;
/** whoami 的路由＝操作目录单一信源（authMe）；目录缺项时回落既有路径 */
const WHOAMI_PATH = operationPath("authMe", "/api/auth/me");

/* ------------------------------------------------------------------ login */

async function obtainPastedToken(ctx: CommandContext): Promise<string> {
  const inline = typeof ctx.flags.token === "string" ? ctx.flags.token : undefined;
  let raw: string | null | undefined;
  if (inline !== undefined && inline !== "-") {
    raw = inline;
  } else if (inline === "-" || !ctx.interactive) {
    // `--token -`（或非 TTY 下 `--token` 缺值）：从 stdin 读一行
    raw = await readLineFromStdin(ctx.stdin);
    if (raw === null) {
      throw new CliError("未从 stdin 读到令牌", {
        hint: "用法：printf '%s' \"$TOKEN\" | hive auth login --token -",
      });
    }
  } else {
    raw = await readMaskedFromTty({ stdin: ctx.stdin, stderr: ctx.stderr }, "请输入令牌（掩码输入，不回显）： ");
  }
  const token = (raw ?? "").trim();
  if (token.length === 0) {
    throw new CliError("令牌为空", {
      hint: "请粘贴完整令牌（hive_ 开头），或用 `--token -` 经 stdin 提供。",
    });
  }
  return token;
}

async function fetchWhoami(ctx: CommandContext, token: string): Promise<unknown> {
  const access = await openApiWithToken(ctx, token);
  const spinner = createSpinner({ stderr: ctx.stderr, env: ctx.env, quiet: ctx.quiet }, "Loading");
  spinner.start();
  try {
    const { payload } = await access.client.request({ method: "GET", path: WHOAMI_PATH });
    spinner.stop();
    return payload;
  } catch (err) {
    spinner.stop();
    throw err;
  }
}

async function runLogin(ctx: CommandContext): Promise<number> {
  const hasTokenFlag = typeof ctx.flags.token === "string" || ctx.providedWithoutValue.includes("token");
  const timeout =
    typeof ctx.flags.timeout === "number" && ctx.flags.timeout > 0
      ? ctx.flags.timeout
      : LOGIN_TIMEOUT_DEFAULT_SECONDS;

  if (ctx.dryRun) {
    writeStdoutPayload(ctx, {
      dryRun: true,
      command: "hive auth login",
      mode: hasTokenFlag ? "token" : ctx.interactive ? "browser-loopback" : "unavailable",
      note: hasTokenFlag
        ? "校验 whoami 后落盘（目录 0700、文件 0600）"
        : "回环 127.0.0.1 随机端口 + PKCE（--no-browser 可改手动打开）",
    });
    return 0;
  }

  banner(ctx);
  const envToken = (ctx.env.HIVE_API_TOKEN ?? "").trim();
  if (envToken.length > 0) {
    info(ctx, "检测到 HIVE_API_TOKEN：请求将优先使用该环境令牌（本次落盘的凭据会被其遮蔽）。");
  }

  if (hasTokenFlag) {
    const token = await obtainPastedToken(ctx);
    ctx.secrets.push(token);
    const whoamiPayload = await fetchWhoami(ctx, token);
    const access = await openApiWithToken(ctx, token);
    writeCredentials(ctx.env, { schemaVersion: 1, token, apiBase: access.baseUrl });
    success(ctx, "登录成功（凭据已保存 0600；来源：粘贴令牌）");
    writeStdoutPayload(ctx, whoamiOutput(access.baseUrl, whoamiPayload, "stored-token", null));
    return 0;
  }

  if (!ctx.interactive) {
    throw new CliError("非交互环境无法使用浏览器授权", {
      hint: "两条可用路径：按 `hive auth login --token -` 从 stdin 管道粘贴令牌，或设置 HIVE_API_TOKEN 环境变量（CI 推荐）。",
    });
  }

  const exchanged = await runLoopbackLogin(ctx, timeout);
  ctx.secrets.push(exchanged.token);
  const whoamiPayload = await fetchWhoami(ctx, exchanged.token);
  writeCredentials(ctx.env, {
    schemaVersion: 1,
    token: exchanged.token,
    tokenId: exchanged.tokenId ?? null,
    name: exchanged.name ?? null,
    scopes: exchanged.scopes,
    expiresAt: exchanged.expiresAt ?? null,
    apiBase: exchanged.apiBase,
  });
  success(ctx, "登录成功（凭据已保存 0600；来源：浏览器授权）");
  writeStdoutPayload(
    ctx,
    whoamiOutput(exchanged.apiBase, whoamiPayload, "stored-token", {
      id: exchanged.tokenId ?? null,
      name: exchanged.name ?? null,
      scopes: exchanged.scopes ?? null,
      expiresAt: exchanged.expiresAt ?? null,
    }),
  );
  return 0;
}

/* ------------------------------------------------------- whoami 输出整形 */

type WhoamiTokenMeta = {
  id?: string | null;
  name?: string | null;
  scopes?: string[] | null;
  expiresAt?: string | null;
};

type WhoamiSnapshot = {
  user: Record<string, unknown> | null;
  capabilities: string[];
  authSource: "env-token" | "stored-token" | "none";
  token: Record<string, unknown> | null;
  apiBase: string;
};

/** whoami 输出契约（`hive auth whoami` 与 login 成功面共用同一形状） */
function whoamiOutput(
  apiBase: string,
  payload: unknown,
  authSource: WhoamiSnapshot["authSource"],
  tokenMeta: WhoamiTokenMeta | null,
): WhoamiSnapshot {
  const record = payload !== null && typeof payload === "object" ? (payload as Record<string, unknown>) : {};
  const account =
    record.account !== null && typeof record.account === "object"
      ? (record.account as Record<string, unknown>)
      : null;
  const capabilities = Array.isArray(record.capabilities)
    ? (record.capabilities as Array<Record<string, unknown>>).map((row) => String(row.capability ?? ""))
    : [];
  return {
    user:
      account === null
        ? null
        : {
            id: account.id,
            username: account.username ?? null,
            kind: account.kind ?? null,
            parentAccountId: account.parentAccountId ?? null,
            status: account.banned === true ? "banned" : "active",
          },
    capabilities,
    authSource,
    token:
      tokenMeta === null
        ? null
        : {
            id: tokenMeta.id ?? null,
            name: tokenMeta.name ?? null,
            scopes: tokenMeta.scopes ?? null,
            expiresAt: tokenMeta.expiresAt ?? null,
          },
    apiBase,
  };
}

type ExchangedToken = {
  token: string;
  tokenId?: string;
  name?: string;
  scopes?: string[];
  expiresAt?: string;
  apiBase: string;
};

/** 回环 PKCE 登录：本地监听 127.0.0.1 → 浏览器授权 → state 校验 → code+verifier 兑换 */
async function runLoopbackLogin(ctx: CommandContext, timeoutSeconds: number): Promise<ExchangedToken> {
  const state = randomBytes(16).toString("hex");
  const verifier = randomBytes(32).toString("base64url");
  const challenge = createHash("sha256").update(verifier).digest("base64url");

  const callback = createCallbackServer(state, (text) => warn(ctx, text));
  const requestedPort = typeof ctx.flags["callback-port"] === "number" ? ctx.flags["callback-port"] : 0;
  const port = await callback.listen(requestedPort);
  ctx.cleanup.push(() => callback.close());

  const access = await resolveAuthContext(ctx);
  const authorizeUrl = buildAuthorizeUrl(ctx, access.baseUrl, { port, state, challenge });
  if (ctx.flags.browser !== false) {
    openBrowser(authorizeUrl);
    info(ctx, `已尝试打开浏览器；若未自动跳转，请手动访问：\n  ${authorizeUrl}`);
  } else {
    info(ctx, `请在浏览器打开以下地址完成授权：\n  ${authorizeUrl}`);
  }
  info(ctx, `等待浏览器授权…（超时 ${timeoutSeconds}s）`);

  const { code } = await callback.waitForCode(timeoutSeconds * 1000);
  return exchangeCode(ctx, access.baseUrl, code, verifier);
}

type CallbackServer = {
  listen(port: number): Promise<number>;
  waitForCode(timeoutMs: number): Promise<{ code: string }>;
  close(): Promise<void>;
};

function createCallbackServer(expectedState: string, warnSink: (text: string) => void): CallbackServer {
  let settled = false;
  let settle: { resolve: (value: { code: string }) => void; reject: (err: Error) => void } | null = null;
  const codePromise = new Promise<{ code: string }>((resolve, reject) => {
    settle = { resolve, reject };
  });

  const respond = (res: http.ServerResponse, status: number, html: string): void => {
    res.writeHead(status, { "content-type": "text/html; charset=utf-8" });
    res.end(html);
  };

  const finish = (result: { ok: true; code: string } | { ok: false; error: Error }, res: http.ServerResponse): void => {
    if (!settled) {
      settled = true;
      if (result.ok) settle?.resolve({ code: result.code });
      else settle?.reject(result.error);
    }
    if (result.ok) {
      respond(res, 200, '<!doctype html><meta charset="utf-8"><h1>授权成功</h1><p>请返回终端（本页可关闭）。</p>');
    } else {
      respond(res, 400, `<!doctype html><meta charset="utf-8"><h1>授权失败</h1><p>${result.error.message}</p>`);
    }
  };

  const server = http.createServer((req, res) => {
    const url = new URL(req.url ?? "/", "http://127.0.0.1");
    if (url.pathname !== "/callback") {
      respond(res, 404, "not found");
      return;
    }
    const error = url.searchParams.get("error");
    if (error !== null && error.length > 0) {
      finish({ ok: false, error: new CliError(`授权被拒绝（${error}）`) }, res);
      return;
    }
    const code = url.searchParams.get("code") ?? "";
    const returnedState = url.searchParams.get("state") ?? "";
    const stateOk =
      returnedState.length === expectedState.length &&
      timingSafeEqual(Buffer.from(returnedState), Buffer.from(expectedState));
    if (!stateOk) {
      finish({ ok: false, error: new CliError("state 校验失败：回调请求与本次登录不匹配（拒绝落盘）") }, res);
      return;
    }
    if (code.length === 0) {
      finish({ ok: false, error: new CliError("回调缺少 code 参数") }, res);
      return;
    }
    finish({ ok: true, code }, res);
  });

  const attemptListen = (listenPort: number): Promise<number> =>
    new Promise<number>((resolve, reject) => {
      const onError = (err: NodeJS.ErrnoException): void => {
        server.removeListener("listening", onListening);
        reject(err);
      };
      const onListening = (): void => {
        server.removeListener("error", onError);
        // 监听建立后的错误（罕见）：吞掉避免未处理 error 崩溃；由 timeout/close 路径收尾
        server.on("error", () => {});
        const address = server.address();
        resolve(typeof address === "object" && address !== null ? address.port : listenPort);
      };
      server.once("error", onError);
      server.once("listening", onListening);
      server.listen(listenPort, "127.0.0.1");
    });

  return {
    listen(port) {
      if (port <= 0) return attemptListen(0);
      return attemptListen(port).catch(async (err: NodeJS.ErrnoException) => {
        if (err.code === "EADDRINUSE") {
          warnSink(`回调端口 ${port} 被占用：回退随机端口`);
          return attemptListen(0);
        }
        throw new CliError(`无法监听回环端口 ${port}：${err.message}`);
      });
    },
    async waitForCode(timeoutMs) {
      let timer: ReturnType<typeof setTimeout> | null = null;
      const timeout = new Promise<never>((_resolve, reject) => {
        timer = setTimeout(() => {
          reject(
            new CliError(`等待授权超时（${Math.round(timeoutMs / 1000)}s）`, {
              hint: "重试 `hive auth login`，或改用 `hive auth login --token -`（粘贴令牌）。",
            }),
          );
        }, timeoutMs);
        if (typeof (timer as { unref?: () => void }).unref === "function") {
          (timer as { unref: () => void }).unref();
        }
      });
      try {
        return await Promise.race([codePromise, timeout]);
      } finally {
        if (timer !== null) clearTimeout(timer);
      }
    },
    close() {
      return new Promise<void>((resolve) => {
        if (!server.listening) {
          resolve();
          return;
        }
        server.close(() => resolve());
      });
    },
  };
}

function buildAuthorizeUrl(
  ctx: CommandContext,
  apiBaseUrl: string,
  params: { port: number; state: string; challenge: string },
): string {
  const webBase = (ctx.env.HIVE_WEB_URL ?? apiBaseUrl).replace(/\/+$/, "");
  const url = new URL(`${webBase}/cli/authorize`);
  url.searchParams.set("port", String(params.port));
  url.searchParams.set("state", params.state);
  url.searchParams.set("challenge", params.challenge);
  url.searchParams.set("method", "S256");
  return url.toString();
}

function openBrowser(url: string): void {
  try {
    const [cmd, args] =
      process.platform === "darwin"
        ? ["open", [url]]
        : process.platform === "win32"
          ? ["cmd", ["/c", "start", "", url]]
          : ["xdg-open", [url]];
    const child = spawn(cmd, args, { stdio: "ignore", detached: true });
    child.on("error", () => {
      // 打不开就靠已打印的 URL 指引（SSH/无桌面环境）
    });
    child.unref();
  } catch {
    // 忽略：指引 URL 已打印
  }
}

/** code+verifier → 一次性令牌（服务端契约：POST /api/cli/token {code, codeVerifier} → {token,…}） */
async function exchangeCode(
  ctx: CommandContext,
  apiBaseUrl: string,
  code: string,
  verifier: string,
): Promise<ExchangedToken> {
  const access = await openApiWithToken(ctx, "");
  const { payload } = await access.client.request({
    method: "POST",
    path: "/api/cli/token",
    body: { code, codeVerifier: verifier },
  });
  const record = payload !== null && typeof payload === "object" ? (payload as Record<string, unknown>) : {};
  const token = typeof record.token === "string" ? record.token : "";
  if (token.length === 0) {
    throw new CliError("令牌兑换失败：服务端未返回 token", {
      hint: "确认 Web 侧 /cli/authorize 与 /api/cli/token 已上线（change hive-cli：网页面 + 令牌端点为先决件）。",
    });
  }
  const exchanged: ExchangedToken = { token, apiBase: apiBaseUrl };
  if (typeof record.tokenId === "string") exchanged.tokenId = record.tokenId;
  if (typeof record.name === "string") exchanged.name = record.name;
  if (Array.isArray(record.scopes) && record.scopes.every((item) => typeof item === "string")) {
    exchanged.scopes = record.scopes as string[];
  }
  if (typeof record.expiresAt === "string") exchanged.expiresAt = record.expiresAt;
  return exchanged;
}

/* ------------------------------------------------------------------ logout */

async function runLogout(ctx: CommandContext): Promise<number> {
  if (ctx.dryRun) {
    writeStdoutPayload(ctx, {
      dryRun: true,
      command: "hive auth logout",
      actions: ["删除本地凭据文件", "若凭据含 tokenId：best-effort 服务端撤销"],
    });
    return 0;
  }
  const envToken = (ctx.env.HIVE_API_TOKEN ?? "").trim();
  const credentials = readCredentials(ctx.env);
  if (credentials === null && envToken.length === 0) {
    info(ctx, "本地无凭据（已是登出状态）。");
    return 0;
  }
  if (credentials !== null) {
    ctx.secrets.push(credentials.token);
    if (typeof credentials.tokenId === "string" && credentials.tokenId.length > 0) {
      try {
        const access = await openApi(ctx);
        const template = operationPath("tokensRevoke", "/api/tokens/:id");
        await access.client.request({
          method: "DELETE",
          path: fillPath(template, { id: credentials.tokenId }),
        });
        info(ctx, "服务端令牌已撤销。");
      } catch (err) {
        warn(
          ctx,
          `服务端撤销未完成（仅影响服务端；本地凭据仍将删除）：${err instanceof Error ? err.message : String(err)}`,
        );
      }
    }
    clearCredentials(ctx.env);
    success(ctx, "已退出登录（本地凭据已删除）");
  }
  if (envToken.length > 0) {
    warn(ctx, "凭据来自环境变量 HIVE_API_TOKEN：logout 不影响该来源，请到网页端撤销对应令牌。");
  }
  return 0;
}

/* ------------------------------------------------------------------ whoami */

async function runWhoami(ctx: CommandContext): Promise<number> {
  const access = await openApi(ctx);
  if (access.token === undefined) {
    writeStdoutPayload(ctx, {
      user: null,
      capabilities: [],
      authSource: "none",
      token: null,
      apiBase: access.baseUrl,
    });
    hint(ctx, "未认证：运行 `hive auth login` 登录（或设置 HIVE_API_TOKEN）。");
    return 1;
  }
  ctx.secrets.push(access.token);
  const spinner = createSpinner({ stderr: ctx.stderr, env: ctx.env, quiet: ctx.quiet }, "Loading");
  spinner.start();
  let payload: unknown;
  try {
    ({ payload } = await access.client.request({ method: "GET", path: WHOAMI_PATH }));
    spinner.stop();
  } catch (err) {
    spinner.stop();
    throw err;
  }
  const stored = access.credentials;
  writeStdoutPayload(
    ctx,
    whoamiOutput(
      access.baseUrl,
      payload,
      access.authSource,
      stored === null
        ? null
        : {
            id: stored.tokenId ?? null,
            name: stored.name ?? null,
            scopes: stored.scopes ?? null,
            expiresAt: stored.expiresAt ?? null,
          },
    ),
  );
  return 0;
}

/* -------------------------------------------------------------- introspect */

async function runIntrospect(ctx: CommandContext): Promise<number> {
  // 服务密钥来源：HIVE_SERVICE_SECRET（design 命名）＞ SERVICE_SECRET（auth worker 运行名，便于同机复用）
  const secret = (ctx.env.HIVE_SERVICE_SECRET ?? ctx.env.SERVICE_SECRET ?? "").trim();
  if (secret.length === 0) {
    throw new CliError("未配置服务密钥（HIVE_SERVICE_SECRET 或 SERVICE_SECRET）：introspect 无法运行", {
      hint: "设置服务密钥环境变量（服务级密钥；被核验凭据经 stdin/文件传入，勿入 argv）。",
    });
  }
  if (ctx.dryRun) {
    writeStdoutPayload(ctx, { dryRun: true, command: "hive auth introspect", target: "/v1/introspect" });
    return 0;
  }
  let credential: string | null = null;
  const file = typeof ctx.flags["credential-file"] === "string" ? ctx.flags["credential-file"] : undefined;
  if (file !== undefined && file.length > 0) {
    try {
      credential = readFileSync(path.resolve(ctx.cwd, file), "utf8").trim();
    } catch {
      throw new CliError(`无法读取凭据文件：${path.resolve(ctx.cwd, file)}`);
    }
  } else {
    credential = (await readLineFromStdin(ctx.stdin))?.trim() ?? null;
  }
  if (credential === null || credential.length === 0) {
    throw new CliError("未读到被核验凭据", {
      hint: "应经 stdin 管道传入（printf '%s' \"$COOKIE\" | hive auth introspect），或 `--credential-file <path>`；勿把凭据放入命令行参数。",
    });
  }
  ctx.secrets.push(credential, secret);

  // 签名覆盖实际发送的 body 字节（与 ApiClient 的 JSON.stringify 输出一致）
  const body = { cookie: credential };
  const bodyText = JSON.stringify(body);
  const { timestampMs, signature } = signServiceRequest({
    secret,
    method: "POST",
    path: "/v1/introspect",
    body: bodyText,
  });
  const access = await resolveAuthContext(ctx);
  const serviceBase = (ctx.env.HIVE_AUTH_WORKER_URL ?? access.baseUrl).replace(/\/+$/, "");
  const client = new ApiClient({
    baseUrl: serviceBase,
    fetchImpl: ctx.fetchImpl,
    userAgent: `hive-cli/${ctx.version}`,
    debug: ctx.debug ? (line) => ctx.stderr.write(`${line}\n`) : undefined,
  });
  const { payload } = await client.request({
    method: "POST",
    path: "/v1/introspect",
    headers: {
      [SERVICE_TS_HEADER]: String(timestampMs),
      [SERVICE_SIGN_HEADER]: signature,
    },
    body,
  });
  writeStdoutPayload(ctx, payload);
  return 0;
}

/* --------------------------------------------------------------- 注册入口 */

export function createAuthCommand(): CommandNode {
  return {
    name: "auth",
    children: [
      {
        name: "login",
        summary: "登录（默认回环 PKCE 浏览器授权；--token 粘贴兜底）",
        run: runLogin,
        flags: [
          {
            name: "token",
            kind: "string",
            optionalValue: true,
            secret: true,
            description: "粘贴令牌：直接给值 / `-` 读 stdin / TTY 缺值则掩码输入（推荐 `--token -`，避免 shell 历史）",
          },
          { name: "callback-port", kind: "number", description: "回环回调端口（缺省随机；被占用时回退随机口）" },
          {
            name: "browser",
            kind: "boolean",
            negatable: true,
            default: true,
            description: "自动打开浏览器（--no-browser 仅打印授权 URL）",
          },
          { name: "timeout", kind: "integer", default: LOGIN_TIMEOUT_DEFAULT_SECONDS, description: "等待授权超时秒数" },
        ],
      },
      { name: "logout", summary: "登出（删除本地凭据；含 tokenId 时 best-effort 服务端撤销）", run: runLogout },
      { name: "whoami", summary: "当前身份快照（JSON；未认证 exit 1）", run: runWhoami },
      {
        name: "introspect",
        summary: "服务级会话核验（隐藏；需 HIVE_SERVICE_SECRET）",
        hidden: true,
        run: runIntrospect,
        flags: [
          {
            name: "credential-file",
            kind: "string",
            description: "被核验凭据文件（缺省读 stdin 一行；两者均不入 argv）",
          },
        ],
      },
    ],
  };
}
