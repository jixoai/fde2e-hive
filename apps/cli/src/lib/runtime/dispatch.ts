/**
 * 聚合派发执行（change hive-cli design §4；波 E）：`hive <product> <args…>`。
 *
 * 契约（spec「聚合派发」）：
 * - argv **逐字透传**（唯一例外是 hive 级开关 `--with-token` / `--dry-run`，在 `--` 之前消费）；
 * - stdio 继承（真实进程流）；测试注入流时等价 pipe 转发；
 * - 退出码保真；信号终结 → 128+signo；SIGINT/SIGTERM/SIGHUP 转发给子进程；
 * - 环境最小注入：HIVE_CLI/HIVE_CLI_VERSION/HIVE_PRODUCT（+ 防环深度）；默认清空全部
 *   `HIVE_*` 与已知 hive 凭据（子进程不继承父进程的 hive 凭据）；
 * - `--with-token` 才注入 HIVE_API_TOKEN 与 HIVE_BASE_URL（显式 opt-in）；
 * - `HIVE_CLI_DISPATCH_DEPTH` 防环；未命中 → 安装指引 + exit 127。
 */
import { spawn } from "node:child_process";
import os from "node:os";
import { DEFAULT_API_BASE_URL, resolveApiBaseUrl } from "../api.ts";
import { readGlobalConfig } from "../config.ts";
import { readCredentials } from "../credentials.ts";
import { CliError } from "../errors.ts";
import { EXIT_CODES } from "../exit-codes.ts";
import {
  buildProductCatalog,
  findOnPath,
  resolveProduct,
  type ProductCatalogEntry,
  type ProductResolution,
} from "../products.ts";
import { loadProjectConfig, projectApiBaseUrl, projectProductsSection } from "../project-config.ts";
import type { InputStreamLike, OutputStreamLike } from "./types.ts";

export const MAX_DISPATCH_DEPTH = 8;

/** 与 run.ts 共享的信号所有权标记：派发期间由本模块转发信号，bin 层不抢先退出 */
export type DispatchSignalState = { active: number };

export type ProductDispatchOptions = {
  name: string;
  /** 产品名之后的原始 argv（含产品参数与 hive 级开关） */
  tokens: readonly string[];
  cwd: string;
  env: Record<string, string | undefined>;
  stdin: InputStreamLike;
  stdout: OutputStreamLike;
  stderr: OutputStreamLike;
  version: string;
  signalState: DispatchSignalState;
};

type DispatchFlags = {
  passthrough: string[];
  withToken: boolean;
  dryRun: boolean;
  helpRequested: boolean;
};

function parseDispatchFlags(tokens: readonly string[]): DispatchFlags {
  const passthrough: string[] = [];
  let withToken = false;
  let dryRun = false;
  let helpRequested = false;
  for (let index = 0; index < tokens.length; index += 1) {
    const token = tokens[index];
    if (token === undefined) break;
    if (token === "--") {
      passthrough.push(...tokens.slice(index));
      break;
    }
    if (token === "--with-token") {
      withToken = true;
      continue;
    }
    if (token === "--dry-run") {
      dryRun = true;
      continue;
    }
    if (token === "--help" || token === "-h") helpRequested = true;
    passthrough.push(token);
  }
  return { passthrough, withToken, dryRun, helpRequested };
}

function guidanceForMissing(entry: ProductCatalogEntry | undefined, name: string): string {
  if (entry === undefined) {
    return [
      `未注册的产品 CLI：${name}`,
      "  已注册产品：hive products list",
      "  接入新产品：hive products link <bin 路径>（bin 同目录提供 hive.product.json）",
    ].join("\n");
  }
  const lines = [`产品 CLI 未安装：${entry.name}（${entry.display}）`];
  if (entry.installHint !== null) lines.push(`  安装：${entry.installHint}`);
  if (entry.docs !== null) lines.push(`  文档：${entry.docs}`);
  lines.push("  接入：hive products link <bin 路径>（同目录提供 hive.product.json）");
  lines.push(`  详情：hive products info ${entry.name}`);
  return lines.join("\n");
}

function parseDepth(env: Record<string, string | undefined>): number {
  const raw = env.HIVE_CLI_DISPATCH_DEPTH?.trim();
  const value = raw === undefined || raw.length === 0 ? 0 : Number.parseInt(raw, 10);
  return Number.isFinite(value) && value >= 0 ? value : 0;
}

function resolveBaseUrl(
  env: Record<string, string | undefined>,
  globalConfigApiBaseUrl: string | undefined,
  projectApiBaseUrlValue: string | undefined,
): string {
  try {
    return resolveApiBaseUrl({
      env,
      globalConfigApiBaseUrl,
      projectConfigApiBaseUrl: projectApiBaseUrlValue,
    });
  } catch {
    return DEFAULT_API_BASE_URL;
  }
}

function buildChildEnv(
  options: {
    env: Record<string, string | undefined>;
    name: string;
    version: string;
    depth: number;
    withToken: boolean;
    token?: string;
    baseUrl: string;
    secretValues: ReadonlySet<string>;
  },
): Record<string, string | undefined> {
  const childEnv: Record<string, string | undefined> = {};
  for (const [key, value] of Object.entries(options.env)) {
    // 默认不继承任何 hive 上下文/凭据（design §4.2：v1 一律不注入）
    if (key.toUpperCase().startsWith("HIVE_")) continue;
    if (key === "SERVICE_SECRET") continue;
    if (value !== undefined && options.secretValues.has(value)) continue;
    childEnv[key] = value;
  }
  childEnv.HIVE_CLI = "1";
  childEnv.HIVE_CLI_VERSION = options.version;
  childEnv.HIVE_PRODUCT = options.name;
  childEnv.HIVE_CLI_DISPATCH_DEPTH = String(options.depth + 1);
  if (options.withToken) {
    childEnv.HIVE_API_TOKEN = options.token;
    childEnv.HIVE_BASE_URL = options.baseUrl;
  }
  return childEnv;
}

function collectSecretValues(env: Record<string, string | undefined>): Set<string> {
  const values = new Set<string>();
  const envToken = env.HIVE_API_TOKEN?.trim();
  if (envToken !== undefined && envToken.length > 0) values.add(envToken);
  try {
    const stored = readCredentials(env);
    if (stored !== null) values.add(stored.token);
  } catch {
    // 凭据文件损坏：留给命令路径渲染
  }
  return values;
}

function signalNumber(signal: NodeJS.Signals): number {
  return os.constants.signals[signal] ?? 0;
}

function wirePipedStdio(
  child: ReturnType<typeof spawn>,
  options: {
    stdin: InputStreamLike;
    stdout: OutputStreamLike;
    stderr: OutputStreamLike;
  },
): () => void {
  const stdoutStream = child.stdout;
  const stderrStream = child.stderr;
  const stdinStream = child.stdin;
  const forwardOut = (chunk: unknown): void => {
    const text = typeof chunk === "string" ? chunk : Buffer.isBuffer(chunk) ? chunk.toString("utf8") : "";
    if (text.length > 0) options.stdout.write(text);
  };
  const forwardErr = (chunk: unknown): void => {
    const text = typeof chunk === "string" ? chunk : Buffer.isBuffer(chunk) ? chunk.toString("utf8") : "";
    if (text.length > 0) options.stderr.write(text);
  };
  stdoutStream?.on("data", forwardOut);
  stderrStream?.on("data", forwardErr);
  const onStdinData = (chunk?: unknown): void => {
    if (stdinStream === null) return;
    if (typeof chunk === "string") stdinStream.write(chunk);
    else if (Buffer.isBuffer(chunk)) stdinStream.write(chunk);
  };
  const onStdinEnd = (): void => {
    stdinStream?.end();
  };
  stdinStream?.on("error", () => {
    // 子进程提前关闭 stdin（EPIPE）不致命
  });
  // 先挂 end 再挂 data：测试替身（fakeStdin）在注册 data 监听时冲刷排队的 data+end
  options.stdin.on("end", onStdinEnd);
  options.stdin.on("data", onStdinData);
  options.stdin.resume?.();
  return () => {
    stdoutStream?.off("data", forwardOut);
    stderrStream?.off("data", forwardErr);
    options.stdin.removeListener?.("data", onStdinData);
    options.stdin.removeListener?.("end", onStdinEnd);
  };
}

/** 解析产品（未注册但 PATH 有 hive-<name> 也即刻可派发） */
function findEntry(
  catalog: { entries: ProductCatalogEntry[] },
  name: string,
): ProductCatalogEntry | undefined {
  return catalog.entries.find((entry) => entry.name === name);
}

/** 未注册产品的自动发现：仅认 PATH 上的 `hive-<name>` 专名 shim（绝不误跑同名系统命令） */
function shimResolution(
  name: string,
  options: { cwd: string; env: Record<string, string | undefined> },
): ProductResolution | null {
  const shim = findOnPath(`hive-${name}`, options.env);
  return shim === null ? null : { installed: true, path: shim, level: "hive-shim" };
}

export async function runProductDispatch(options: ProductDispatchOptions): Promise<number> {
  const flags = parseDispatchFlags(options.tokens);
  const depth = parseDepth(options.env);
  if (depth >= MAX_DISPATCH_DEPTH) {
    throw new CliError(
      `产品派发递归过深（HIVE_CLI_DISPATCH_DEPTH=${depth}）：疑似 ${options.name} 又回调 hive`,
      {
        exitCode: EXIT_CODES.failure,
        hint: "检查产品 CLI 是否把 `hive` 当作自己的子命令；防环哨兵上限 8 层。",
      },
    );
  }

  const loadedProject = await loadProjectConfig(options.cwd);
  const projectProducts = projectProductsSection(loadedProject);
  const globalConfig = readGlobalConfig(options.env);
  const catalog = buildProductCatalog({
    env: options.env,
    globalConfig,
    projectProducts,
    cwd: options.cwd,
  });

  let entry = findEntry(catalog, options.name);
  let resolution: ProductResolution | null = null;
  if (entry !== undefined) {
    resolution = resolveProduct(entry, { cwd: options.cwd, env: options.env });
  } else {
    resolution = shimResolution(options.name, { cwd: options.cwd, env: options.env });
    if (resolution !== null && resolution.installed) {
      // 自动发现的未注册产品：合成最小目录项（无安装指引/文档）
      entry = {
        name: options.name,
        display: options.name,
        description: "PATH 上自动发现的产品 CLI（hive-<name> shim）",
        bin: options.name,
        version: null,
        source: "builtin",
        installHint: null,
        docs: null,
        commands: [],
        capabilities: { consumesHiveContext: [] },
      };
    }
  }

  if (entry === undefined || resolution === null || !resolution.installed) {
    const reason = resolution !== null && !resolution.installed ? resolution.reason : undefined;
    const guidance = guidanceForMissing(entry, options.name);
    const text = reason === undefined ? guidance : `${guidance}\n  ${reason}`;
    if (flags.helpRequested) options.stdout.write(`${text}\n`);
    else options.stderr.write(`${text}\n`);
    return EXIT_CODES.productMissing;
  }

  const configArgs = entry.config?.args ?? [];
  const argv = [...configArgs, ...flags.passthrough];

  let token: string | undefined;
  let baseUrl = resolveBaseUrl(
    options.env,
    globalConfig.apiBaseUrl,
    projectApiBaseUrl(loadedProject),
  );
  if (flags.withToken) {
    const envToken = options.env.HIVE_API_TOKEN?.trim();
    if (envToken !== undefined && envToken.length > 0) {
      token = envToken;
    } else {
      const stored = readCredentials(options.env);
      if (stored !== null) token = stored.token;
    }
    if (token === undefined) {
      throw new CliError("--with-token 需要 hive 凭据：未找到 HIVE_API_TOKEN 或本地登录凭据", {
        exitCode: EXIT_CODES.failure,
        hint: "先运行 `hive auth login`，或设置 HIVE_API_TOKEN 后重试。",
      });
    }
  }

  if (flags.dryRun) {
    options.stdout.write(
      `${JSON.stringify({
        dryRun: true,
        product: entry.name,
        bin: resolution.path,
        argv,
        resolution: resolution.level,
        withToken: flags.withToken,
      })}\n`,
    );
    return EXIT_CODES.success;
  }

  const inheritStreams =
    options.stdin === (process.stdin as unknown as InputStreamLike) &&
    options.stdout === (process.stdout as unknown as OutputStreamLike) &&
    options.stderr === (process.stderr as unknown as OutputStreamLike);

  const childEnv = buildChildEnv({
    env: options.env,
    name: entry.name,
    version: options.version,
    depth,
    withToken: flags.withToken,
    token,
    baseUrl,
    secretValues: collectSecretValues(options.env),
  });

  options.signalState.active += 1;
  let child: ReturnType<typeof spawn>;
  try {
    child = spawn(resolution.path, argv, {
      cwd: options.cwd,
      env: childEnv,
      stdio: inheritStreams ? "inherit" : "pipe",
    });
  } catch (err) {
    options.signalState.active -= 1;
    const message = err instanceof Error ? err.message : String(err);
    throw new CliError(`无法启动产品 CLI（${resolution.path}）：${message}`, {
      exitCode: EXIT_CODES.failure,
      hint: `运行 \`hive products info ${entry.name}\` 检查注册信息。`,
    });
  }

  const unwire = inheritStreams
    ? () => {}
    : wirePipedStdio(child, {
        stdin: options.stdin,
        stdout: options.stdout,
        stderr: options.stderr,
      });

  const forwarded: Array<[NodeJS.Signals, () => void]> = [];
  for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"] as const) {
    const handler = (): void => {
      try {
        child.kill(signal);
      } catch {
        // 子进程已退出
      }
    };
    process.on(signal, handler);
    forwarded.push([signal, handler]);
  }

  try {
    return await new Promise<number>((resolve) => {
      child.once("error", (err: Error) => {
        options.stderr.write(
          `hive: 产品 CLI 启动失败（${resolution.path}）：${err.message}\n`,
        );
        resolve(EXIT_CODES.failure);
      });
      child.once("close", (code: number | null, signal: NodeJS.Signals | null) => {
        if (signal !== null) {
          resolve(128 + signalNumber(signal));
          return;
        }
        resolve(code ?? EXIT_CODES.failure);
      });
    });
  } finally {
    unwire();
    for (const [signal, handler] of forwarded) process.removeListener(signal, handler);
    options.signalState.active -= 1;
  }
}
