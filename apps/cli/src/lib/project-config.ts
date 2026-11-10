/**
 * 项目配置 `hive.config.ts`（design §7.2）：自 cwd 向上找最近一个；类型经
 * `@fde2e-hive/cli/config` 的 defineConfig 导出（LSP 服务人 + agent）。
 *
 * 懒校验纪律（spec「全局与项目配置」）：常驻启动与 API 命令只读 api 节；
 * 某节非法 MUST NOT 使不使用该节的命令失败——读取方按节调用本模块的取值器，
 * 校验在取值器内做（报错含文件路径与字段）。
 */
import path from "node:path";
import { pathToFileURL } from "node:url";
import { PRODUCT_NAME_PATTERN, type ProductConfig } from "./config.ts";
import { ConfigError } from "./errors.ts";
import { readFileOptional } from "./store.ts";

export type ProjectConfigShape = {
  api?: { baseUrl?: string };
  account?: { id?: string; sub?: string };
  products?: Record<string, { bin?: string; args?: string[] }>;
};

export type LoadedProjectConfig = { path: string; config: ProjectConfigShape };

const CONFIG_FILE_NAME = "hive.config.ts";
const MAX_WALK_UP = 12;

/** 自 cwd 向上查找最近的 hive.config.ts（返回绝对路径或 null） */
export function findProjectConfigFile(cwd: string): string | null {
  let dir = path.resolve(cwd);
  for (let depth = 0; depth < MAX_WALK_UP; depth += 1) {
    const candidate = path.join(dir, CONFIG_FILE_NAME);
    if (readFileOptional(candidate) !== null) return candidate;
    const parent = path.dirname(dir);
    if (parent === dir) break;
    dir = parent;
  }
  return null;
}

const cache = new Map<string, Promise<LoadedProjectConfig | null>>();

/** 加载并缓存项目配置（Node ≥24 原生 TS 加载）；语法/加载错误 → ConfigError */
export function loadProjectConfig(cwd: string): Promise<LoadedProjectConfig | null> {
  const file = findProjectConfigFile(cwd);
  if (file === null) return Promise.resolve(null);
  const cached = cache.get(file);
  if (cached !== undefined) return cached;
  const loading = (async (): Promise<LoadedProjectConfig | null> => {
    let module: { default?: unknown };
    try {
      module = (await import(pathToFileURL(file).href)) as { default?: unknown };
    } catch (err) {
      const detail = err instanceof Error ? err.message : String(err);
      throw new ConfigError(`无法加载项目配置 ${file}：${detail}`, {
        hint: "修复该文件（或删除）后重试。",
      });
    }
    const config = module.default;
    if (config === null || typeof config !== "object" || Array.isArray(config)) {
      throw new ConfigError(`项目配置 ${file} 的默认导出非法（须为 defineConfig({...})）`);
    }
    return { path: file, config: config as ProjectConfigShape };
  })();
  cache.set(file, loading);
  return loading;
}

/** 测试用：清空加载缓存 */
export function clearProjectConfigCache(): void {
  cache.clear();
}

/** 读 api 节（仅当该节被使用时校验；非法 → ConfigError 含路径/字段） */
export function projectApiBaseUrl(loaded: LoadedProjectConfig | null): string | undefined {
  if (loaded === null || loaded.config.api === undefined) return undefined;
  const api = loaded.config.api;
  if (api === null || typeof api !== "object" || Array.isArray(api)) {
    throw new ConfigError(`项目配置 ${loaded.path} 的 api 节非法（须为对象）`);
  }
  const baseUrl = (api as { baseUrl?: unknown }).baseUrl;
  if (baseUrl === undefined) return undefined;
  if (typeof baseUrl !== "string" || baseUrl.length === 0) {
    throw new ConfigError(`项目配置 ${loaded.path} 的 api.baseUrl 非法（须为非空字符串）`);
  }
  return baseUrl;
}

export type ProjectProducts = {
  /** 相对 bin 的解析基准（配置文件所在目录） */
  dir: string;
  products: Record<string, ProductConfig>;
};

/**
 * 读 products 节（懒校验：只有产品派发/products 命令/产品 help 才调用）。
 * 非法 → ConfigError 含配置文件路径与字段；不影响无关命令。
 */
export function projectProductsSection(loaded: LoadedProjectConfig | null): ProjectProducts | undefined {
  if (loaded === null || loaded.config.products === undefined) return undefined;
  const raw = loaded.config.products;
  if (raw === null || typeof raw !== "object" || Array.isArray(raw)) {
    throw new ConfigError(`项目配置 ${loaded.path} 的 products 节非法（须为对象）`);
  }
  const products: Record<string, ProductConfig> = {};
  for (const [name, rawEntry] of Object.entries(raw)) {
    if (!PRODUCT_NAME_PATTERN.test(name)) {
      throw new ConfigError(
        `项目配置 ${loaded.path} 的产品名非法：${name}（须为 kebab-case）`,
      );
    }
    if (rawEntry === null || typeof rawEntry !== "object" || Array.isArray(rawEntry)) {
      throw new ConfigError(`项目配置 ${loaded.path} 的 products.${name} 非法（须为对象）`);
    }
    const entry = rawEntry as { bin?: unknown; args?: unknown };
    const product: ProductConfig = {};
    if (entry.bin !== undefined) {
      if (typeof entry.bin !== "string" || entry.bin.length === 0) {
        throw new ConfigError(`项目配置 ${loaded.path} 的 products.${name}.bin 非法（须为非空字符串）`);
      }
      product.bin = entry.bin;
    }
    if (entry.args !== undefined) {
      if (!Array.isArray(entry.args) || entry.args.some((item) => typeof item !== "string")) {
        throw new ConfigError(`项目配置 ${loaded.path} 的 products.${name}.args 非法（须为字符串数组）`);
      }
      product.args = entry.args as string[];
    }
    products[name] = product;
  }
  return { dir: path.dirname(loaded.path), products };
}
