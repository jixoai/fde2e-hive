/**
 * 命令树与运行时类型（生成物、手写命令、运行时共享的接口脊柱）。
 *
 * 生成侧契约：`GeneratedOperation` 的形状＝scripts/generate.ts 写入 `_operations/*.ts` 的对象，
 * 逐字段对应 openapi/hive.openapi.json 的 x-hive-* 扩展（改形状＝生成物重产，勿手改）。
 */
import type { ApiError } from "../api.ts";
import type { Theme } from "../ui/theme.ts";

export type ApiMethod = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

/** 旗标取值形态（生成侧由 JSON 类型映射；运行时按此解析与补全） */
export type FlagKind = "string" | "number" | "integer" | "boolean" | "array" | "object";

export type FlagSpec = {
  /** kebab-case 旗标名（无 -- 前缀） */
  name: string;
  kind: FlagKind;
  description?: string;
  required?: boolean;
  /** 枚举合法值（help 展示 + 解析校验 + 交互补全的选择列表） */
  choices?: readonly string[];
  /** 隐藏（不出现在 help；仍可解析） */
  hidden?: boolean;
  /** 单字母别名（如 force → f） */
  alias?: string;
  /** 取值可缺省（--token：TTY 掩码输入 / 非 TTY 读 stdin） */
  optionalValue?: boolean;
  /** 敏感值（脱敏；schema 标注 secret） */
  secret?: boolean;
  /** 可重复（收集为数组；缺省 last-wins） */
  multiple?: boolean;
  /** 布尔否定形态 --no-<name> */
  negatable?: boolean;
  /** 缺省值（仅 help 展示） */
  default?: string | number | boolean;
  /** 生成期注入标记（--dry-run/--body/--force） */
  injected?: boolean;
  /* ---- 生成命令的字段映射（path/query/body ⇄ flag） ---- */
  field?: string;
  in?: "path" | "query" | "body";
};

export type CommandArgument = {
  name: string;
  required: boolean;
  description?: string;
  /** 变参（如 search <query..> / schema <command..>）：收集剩余位置参数 */
  variadic?: boolean;
};

export type OperationErrorEntry = { status: number; codes: string[] };

export type GeneratedOperation = {
  operationId: string;
  method: ApiMethod;
  /** Hono 风格路径（:param） */
  path: string;
  /** 命令组路径（首段＝根命令） */
  group: string[];
  /** 命令叶名 */
  name: string;
  summary: string;
  audience: "public" | "user" | "admin" | "internal";
  scopes: string[];
  destructive: boolean;
  responseStatus: number;
  /** 位置参数（path 末段参数 → 位置参数） */
  args: CommandArgument[];
  /** 旗标（其余 path 参数/query/body 字段 + 生成期注入） */
  flags: FlagSpec[];
  errors: OperationErrorEntry[];
};

export type OutputStreamLike = { write(text: string): unknown; isTTY?: boolean };

export type InputStreamLike = {
  isTTY?: boolean;
  setEncoding?(encoding: string): unknown;
  on(event: string, listener: (chunk?: unknown) => void): unknown;
  removeListener?(event: string, listener: (chunk?: unknown) => void): unknown;
  resume?(): unknown;
  pause?(): unknown;
  setRawMode?(on: boolean): unknown;
};

/** 交互问答（TTY 补全/确认）；测试可注入替身 */
export type Ask = {
  text(options: { message: string }): Promise<string>;
  masked(options: { message: string }): Promise<string>;
  select(options: { message: string; choices: readonly string[] }): Promise<string>;
  confirm(options: { message: string; default?: boolean }): Promise<boolean>;
};

export type CommandContext = {
  argv: readonly string[];
  commandPath: readonly string[];
  args: Record<string, string>;
  flags: Record<string, unknown>;
  /** optionalValue 旗标已给出但未带值（如 `--token` 单独出现；由命令自决补全来源） */
  providedWithoutValue: readonly string[];
  positionals: readonly string[];
  cwd: string;
  env: Record<string, string | undefined>;
  stdin: InputStreamLike;
  stdout: OutputStreamLike;
  stderr: OutputStreamLike;
  /** stdin+stderr 均为 TTY 且非 CI（交互补全/确认的前提） */
  interactive: boolean;
  quiet: boolean;
  dryRun: boolean;
  debug: boolean;
  version: string;
  theme: Theme;
  ask: Ask;
  /** 进程级清理钩子（自起进程/监听端回收；失败不阻塞退出） */
  cleanup: Array<() => void | Promise<void>>;
  /** 脱敏过滤器词表（令牌明文等；错误块/日志输出前统一替换） */
  secrets: string[];
  /** banner 每调用至多一次 */
  noticeState: { bannerShown: boolean };
  /** fetch 注入（测试）；缺省全局 fetch */
  fetchImpl?: typeof fetch;
};

export type CommandRun = (ctx: CommandContext) => Promise<number | undefined>;

export type CommandNode = {
  name: string;
  summary?: string;
  description?: string;
  hidden?: boolean;
  aliases?: readonly string[];
  /** 命令搜索关键词（手写命令补充中文命中面） */
  keywords?: readonly string[];
  children?: readonly CommandNode[];
  /** 手写根懒加载：启动不加载实现模块；解引用/帮助时经 loader 物化（对表 cf lazyCommand） */
  lazy?: () => Promise<CommandNode>;
  /** 顶层隐藏别名（hive login → auth login） */
  forwardTo?: readonly string[];
  args?: readonly CommandArgument[];
  flags?: readonly FlagSpec[];
  operation?: GeneratedOperation;
  run?: CommandRun;
};

/** 手写命令注册表的 leaf 元数据（供生成器写入 _meta/commands.json 与 lint） */
export type HandWrittenLeafMeta = {
  name: string;
  summary: string;
  hidden?: boolean;
  keywords?: string[];
};

/** 手写命令注册表条目（五 kind 对齐 cf；纯数据，见 src/commands/hand-written.ts） */
export type HandWrittenEntryMeta = {
  kind: "root" | "leafOverride" | "leaf" | "subgroup" | "parentOverride";
  name: string;
  summary: string;
  hidden?: boolean;
  keywords?: string[];
  loader?: string;
  aliases?: { name: string; hidden?: boolean; target: string[] }[];
  leaves?: HandWrittenLeafMeta[];
  /** leaf/subgroup/parentOverride 的挂载锚点（生成树路径） */
  anchor?: string[];
};

export type { ApiError };
