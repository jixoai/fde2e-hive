/**
 * CLI 运行入口（runCli）：全局旗标 → 命令树解析 → 产品派发扩展点 → 参数严格解析 →
 * 补全 → 派发 → 错误渲染/退出码。
 *
 * 退出码（design §6.5）：0 成功；1 运行失败；2 用法错误；127 产品未安装（未命中内建
 * 命令的首词交给 dispatch.ts）；130 被 SIGINT 中断（bin 层安装信号清理）。
 */
import { ApiError, DEFAULT_API_BASE_URL, resolveApiBaseUrl } from "../api.ts";
import { readGlobalConfig, type GlobalConfig } from "../config.ts";
import { readCredentials } from "../credentials.ts";
import { CliError, UsageError } from "../errors.ts";
import { EXIT_CODES } from "../exit-codes.ts";
import type { ProductHelpRow } from "../products.ts";
import { renderApiError, renderFailure } from "../ui/error-block.ts";
import { versionBrandHeader } from "../ui/notices.ts";
import { createAsk } from "../ui/prompt.ts";
import { createTheme } from "../ui/theme.ts";
import { CLI_VERSION } from "../../version.ts";
import type { DispatchSignalState } from "./dispatch.ts";
import { createGeneratedRunner, resolveMissingInputs } from "./exec.ts";
import { isAgentEnvironment, printNodeHelp, printRootHelp, renderNodeHelp } from "./help.ts";
import { parseArgs } from "./parse.ts";
import { printSplash } from "./splash.ts";
import { buildRoots, effectiveArgs, effectiveFlags, findChild, findCommandByPath, materializeNode } from "./tree.ts";
import type {
  Ask,
  CommandContext,
  CommandNode,
  FlagSpec,
  InputStreamLike,
  OutputStreamLike,
} from "./types.ts";

export const GLOBAL_FLAG_SPECS: readonly FlagSpec[] = [
  { name: "help", kind: "boolean", alias: "h", description: "显示帮助" },
  { name: "version", kind: "boolean", alias: "v", description: "显示版本" },
  { name: "quiet", kind: "boolean", alias: "q", description: "隐藏成功行与提示（warning 不受影响）" },
  { name: "debug", kind: "boolean", hidden: true, description: "调试日志（脱敏）" },
];

export type CliIo = {
  argv: readonly string[];
  cwd?: string;
  env?: Record<string, string | undefined>;
  stdin?: InputStreamLike;
  stdout?: OutputStreamLike;
  stderr?: OutputStreamLike;
  version?: string;
  fetchImpl?: typeof fetch;
  /** 覆盖交互判定（测试） */
  interactive?: boolean;
  /** 覆盖交互问答实现（测试） */
  ask?: Ask;
  /** bin 层启用：进程退出前跑清理钩子（SIGINT→130 / SIGTERM→143） */
  installSignalHandlers?: boolean;
  /** 命令树注入（测试） */
  roots?: readonly CommandNode[];
};

const GLOBAL_TOKEN_NAMES = new Set(["help", "h", "version", "v", "quiet", "q", "debug"]);

function globalTokenName(token: string): string | null {
  if (!token.startsWith("-") || token.length < 2) return null;
  const name = token.startsWith("--") ? token.slice(2) : token.slice(1);
  return GLOBAL_TOKEN_NAMES.has(name) ? name : null;
}

type Prescan = { help: boolean; version: boolean; quiet: boolean; debug: boolean };

function prescanGlobals(argv: readonly string[]): Prescan {
  const found: Prescan = { help: false, version: false, quiet: false, debug: false };
  for (const token of argv) {
    if (token === "--") break;
    const name = globalTokenName(token);
    if (name === "help" || name === "h") found.help = true;
    else if (name === "version" || name === "v") found.version = true;
    else if (name === "quiet" || name === "q") found.quiet = true;
    else if (name === "debug") found.debug = true;
  }
  return found;
}

function firstWord(tokens: readonly string[]): string | undefined {
  return tokens.find((token) => token !== "--" && (token.length === 0 || !token.startsWith("-")));
}

type PathResolution = { node: CommandNode; consumed: string[]; rest: string[] };

/**
 * 命令树解析：全局布尔旗标可在任意位置跳过；命令词逐级下钻；遇旗标/非子命令词即停。
 * 产品派发扩展点（波 E）落位：本函数返回 consumed 为空而 rest 有词时，交给
 * resolveProductDispatch（当前实现＝未命中→用法错误 exit 2）。
 */
async function resolvePath(roots: readonly CommandNode[], argv: readonly string[]): Promise<PathResolution> {
  let node: CommandNode = { name: "hive", children: roots };
  const consumed: string[] = [];
  let index = 0;
  while (index < argv.length) {
    const token = argv[index];
    if (token === undefined) break;
    if (token === "--") break;
    if (globalTokenName(token) !== null) {
      index += 1;
      continue;
    }
    if (token.startsWith("-")) break;
    const current = await materializeNode(node);
    const child = findChild(current, token);
    if (child === undefined) break;
    node = child;
    consumed.push(token);
    index += 1;
  }
  node = await materializeNode(node);
  const forwardTo = node.forwardTo;
  if (forwardTo !== undefined) {
    const target = await findCommandByPath(roots, forwardTo);
    if (target !== null) {
      node = target;
      consumed.splice(0, consumed.length, ...forwardTo);
    }
  }
  return { node, consumed, rest: argv.slice(index) };
}

function collectSecrets(env: Record<string, string | undefined>): string[] {
  const secrets: string[] = [];
  const envToken = env.HIVE_API_TOKEN?.trim();
  if (envToken !== undefined && envToken.length > 0) secrets.push(envToken);
  try {
    const credentials = readCredentials(env);
    if (credentials !== null) secrets.push(credentials.token);
  } catch {
    // 凭据文件损坏：留给命令路径渲染（此处只为脱敏词表）
  }
  return secrets;
}

function displayBaseUrl(env: Record<string, string | undefined>): string {
  try {
    const globalConfig = readGlobalConfig(env);
    return resolveApiBaseUrl({ env, globalConfigApiBaseUrl: globalConfig.apiBaseUrl });
  } catch {
    return DEFAULT_API_BASE_URL;
  }
}

/** 帮助页的产品分组：损坏的配置/清单降级为空，不让 `hive --help` 失败 */
async function loadProductHelpRows(
  cwd: string,
  env: Record<string, string | undefined>,
): Promise<ProductHelpRow[]> {
  try {
    // 懒加载：产品目录（含 zod 校验）不进 `--version`/内建命令的启动路径
    const [{ buildProductCatalog, productHelpRows }, { loadProjectConfig, projectProductsSection }] =
      await Promise.all([import("../products.ts"), import("../project-config.ts")]);
    const loaded = await loadProjectConfig(cwd);
    let globalConfig: GlobalConfig = { schemaVersion: 1 };
    try {
      globalConfig = readGlobalConfig(env);
    } catch {
      // 配置损坏不影响帮助展示（产品行降级为注册表/清单视图）
    }
    const catalog = buildProductCatalog({
      env,
      globalConfig,
      projectProducts: projectProductsSection(loaded),
      cwd,
    });
    return productHelpRows(catalog.entries, { env, cwd });
  } catch {
    return [];
  }
}

export async function runCli(io: CliIo): Promise<number> {
  const env = io.env ?? (process.env as Record<string, string | undefined>);
  const argv = [...io.argv];
  const stdin = io.stdin ?? (process.stdin as unknown as InputStreamLike);
  const stdout = io.stdout ?? (process.stdout as unknown as OutputStreamLike);
  const stderr = io.stderr ?? (process.stderr as unknown as OutputStreamLike);
  const version = io.version ?? CLI_VERSION;
  const cwd = io.cwd ?? process.cwd();
  const theme = createTheme(stderr, env);
  const prescan = prescanGlobals(argv);
  const debug = prescan.debug || (env.HIVE_DEBUG ?? "").length > 0;
  const interactive =
    io.interactive ??
    (stdin.isTTY === true && stderr.isTTY === true && (env.CI ?? "").length === 0);
  const secrets = collectSecrets(env);
  const noticeState = { bannerShown: false };
  const cleanup: Array<() => void | Promise<void>> = [];
  const ask = io.ask ?? createAsk({ stdin, stderr });
  const roots = io.roots ?? buildRoots();
  const errorIo = { stderr, theme, apiBaseUrl: displayBaseUrl(env), secrets };
  const signalState: DispatchSignalState = { active: 0 };

  if (io.installSignalHandlers === true) {
    const handle = (code: number): void => {
      // 产品派发期间信号由 dispatch 转发并等待子进程退出（退出码保真 128+signo）
      if (signalState.active > 0) return;
      void (async () => {
        for (const hook of cleanup) {
          try {
            await hook();
          } catch {
            // 清理失败不阻塞退出
          }
        }
        process.exit(code);
      })();
    };
    process.once("SIGINT", () => handle(EXIT_CODES.interrupted));
    process.once("SIGTERM", () => handle(143));
  }

  let commandPath: string[] = [];
  try {
    // 1) 命令路径解析（生成树 + 手写树）
    const resolution = await resolvePath(roots, argv);
    commandPath = resolution.consumed;
    const node = resolution.node;

    // 2) 产品派发扩展点（波 E）：未命中内建命令的首词 → `hive <product> <args…>`
    //    命中即逐字透传（-v/-h 也归产品，不被 hive 全局预设拦截）。
    if (commandPath.length === 0) {
      const word = firstWord(resolution.rest);
      if (word !== undefined) {
        const start = resolution.rest.indexOf(word);
        // 懒加载：产品派发链路（含 zod/清单校验）不拖慢内建命令启动
        const { runProductDispatch } = await import("./dispatch.ts");
        return await runProductDispatch({
          name: word,
          // 丢掉产品名本身：`hive omni status -v` → 子进程收到 `status -v`
          tokens: resolution.rest.slice(start + 1),
          cwd,
          env,
          stdin,
          stdout,
          stderr,
          version,
          signalState,
        });
      }
    }

    // 3) --version（stdout 纯版本串；品牌头走 stderr）
    if (prescan.version && !prescan.help) {
      stdout.write(`${version}\n`);
      versionBrandHeader({ stderr, theme, quiet: prescan.quiet, version, noticeState });
      return EXIT_CODES.success;
    }

    // 4) --help（各层可发现；stdout，退出 0）
    if (prescan.help) {
      const helpIo = {
        stdout,
        theme,
        version,
        isAgent: isAgentEnvironment(env),
        products: commandPath.length === 0 ? await loadProductHelpRows(cwd, env) : [],
      };
      if (commandPath.length === 0) printRootHelp(roots, helpIo);
      else printNodeHelp(node, commandPath, helpIo);
      return EXIT_CODES.success;
    }

    const runnable = node.run !== undefined || node.operation !== undefined;

    // 5) 裸 hive → splash（未知首词已在第 2 步按产品派发处理）
    if (commandPath.length === 0) {
      printSplash({ stdout, theme, version });
      return EXIT_CODES.success;
    }

    // 5) 组命令（无子命令）：有词 → 未知命令；无词 → 缺子命令（stderr + 用法，exit 2）
    if (!runnable) {
      const word = firstWord(resolution.rest);
      if (word !== undefined) {
        throw new UsageError(`未知命令：hive ${commandPath.join(" ")} ${word}`, {
          hint: "运行 `hive --help` 查看可用命令。",
        });
      }
      stderr.write(`${theme.bold(`hive ${commandPath.join(" ")}`)} 缺少子命令\n`);
      stderr.write(
        renderNodeHelp(node, commandPath, { stdout: stderr, theme, version, isAgent: false }),
      );
      return EXIT_CODES.usage;
    }

    // 6) 严格解析 + 必填补全
    const leafFlags = [...GLOBAL_FLAG_SPECS, ...effectiveFlags(node)];
    const parsed = parseArgs({ argv: resolution.rest, flags: leafFlags, args: effectiveArgs(node) });
    const quiet = prescan.quiet || parsed.flags.quiet === true || env.HIVE_QUIET === "1";
    const ctx: CommandContext = {
      argv,
      commandPath,
      args: parsed.args,
      flags: parsed.flags,
      providedWithoutValue: parsed.providedWithoutValue,
      positionals: parsed.positionals,
      cwd,
      env,
      stdin,
      stdout,
      stderr,
      interactive,
      quiet,
      dryRun: parsed.flags["dry-run"] === true,
      debug: debug || parsed.flags.debug === true,
      version,
      theme,
      ask,
      cleanup,
      secrets,
      noticeState,
      fetchImpl: io.fetchImpl,
    };
    await resolveMissingInputs({
      missingFlags: parsed.missingRequiredFlags,
      missingArgs: parsed.missingRequiredArgs,
      ctx,
    });

    // 7) 派发
    if (node.operation !== undefined) {
      const generatedResult = await createGeneratedRunner(node.operation)(ctx);
      return generatedResult ?? EXIT_CODES.success;
    }
    const run = node.run;
    if (run === undefined) {
      throw new CliError(`命令未实现：hive ${commandPath.join(" ")}`);
    }
    const result = await run(ctx);
    return result ?? EXIT_CODES.success;
  } catch (err) {
    if (err instanceof UsageError) {
      renderFailure(errorIo, {
        message: err.message,
        hint: err.hint ?? `运行 \`hive ${commandPath.join(" ")} --help\` 查看用法。`,
      });
      return err.exitCode;
    }
    if (err instanceof ApiError) {
      renderApiError(errorIo, err);
      return EXIT_CODES.failure;
    }
    if (err instanceof CliError) {
      if (!err.alreadyRendered) {
        renderFailure(errorIo, { message: err.message, hint: err.hint ?? null });
      }
      return err.exitCode;
    }
    const message = err instanceof Error ? err.message : String(err);
    renderFailure(errorIo, {
      message: `意外错误：${message}`,
      details: debug && err instanceof Error && typeof err.stack === "string" ? [err.stack] : [],
      hint: "如持续出现，请附 `--debug` 输出反馈。",
    });
    return EXIT_CODES.failure;
  } finally {
    for (const hook of cleanup) {
      try {
        await hook();
      } catch {
        // 清理钩子失败不改变退出码
      }
    }
  }
}
