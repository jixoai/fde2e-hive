/**
 * 全局配置 `~/.config/hive/config.json`（design §7.1；0600、原子写、schema 校验）。
 *
 * 键面（schema 校验的单一信源）：
 *   apiBaseUrl                     http(s) URL
 *   defaultAccount.id / .sub       字符串（子账号视角预留；服务端仍校验会话/令牌属主）
 *   products.<name>.bin / .args    产品派发（波 E 消费）；name=kebab-case
 * 未知键与非法值一律拒绝（set 与读取校验共用同一实现）。
 */
import { ConfigError } from "./errors.ts";
import { globalConfigPath } from "./paths.ts";
import { readFileOptional, writeFilePrivateAtomic } from "./store.ts";

export type ProductConfig = { bin?: string; args?: string[] };

export type GlobalConfig = {
  schemaVersion: 1;
  apiBaseUrl?: string;
  defaultAccount?: { id?: string; sub?: string };
  products?: Record<string, ProductConfig>;
};

export const ALLOWED_CONFIG_KEYS = [
  "apiBaseUrl",
  "defaultAccount.id",
  "defaultAccount.sub",
  "products.<name>.bin",
  "products.<name>.args",
] as const;

export const PRODUCT_NAME_PATTERN = /^[a-z][a-z0-9-]*$/;

function isHttpUrl(value: string): boolean {
  try {
    const url = new URL(value);
    return url.protocol === "http:" || url.protocol === "https:";
  } catch {
    return false;
  }
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return value !== null && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

/** 形状校验（读取与写入共用）；非法 → ConfigError（含来源说明） */
export function validateGlobalConfigShape(candidate: unknown, source: string): GlobalConfig {
  const record = asRecord(candidate);
  if (record === null) throw new ConfigError(`${source} 必须是 JSON 对象`);
  if (record.schemaVersion !== 1) {
    throw new ConfigError(`${source} 的 schemaVersion 非法（期望 1，实际 ${String(record.schemaVersion)}）`);
  }
  const out: GlobalConfig = { schemaVersion: 1 };
  if (record.apiBaseUrl !== undefined) {
    if (typeof record.apiBaseUrl !== "string" || !isHttpUrl(record.apiBaseUrl)) {
      throw new ConfigError(`${source} 的 apiBaseUrl 非法（须为 http(s) URL）`);
    }
    out.apiBaseUrl = record.apiBaseUrl;
  }
  if (record.defaultAccount !== undefined) {
    const account = asRecord(record.defaultAccount);
    if (account === null) throw new ConfigError(`${source} 的 defaultAccount 非法（须为对象）`);
    out.defaultAccount = {};
    for (const key of ["id", "sub"] as const) {
      const value = account[key];
      if (value !== undefined) {
        if (typeof value !== "string") throw new ConfigError(`${source} 的 defaultAccount.${key} 非法（须为字符串）`);
        out.defaultAccount[key] = value;
      }
    }
  }
  if (record.products !== undefined) {
    const products = asRecord(record.products);
    if (products === null) throw new ConfigError(`${source} 的 products 非法（须为对象）`);
    out.products = {};
    for (const [name, rawEntry] of Object.entries(products)) {
      if (!PRODUCT_NAME_PATTERN.test(name)) {
        throw new ConfigError(`${source} 的产品名非法：${name}（须为 kebab-case）`);
      }
      const entry = asRecord(rawEntry);
      if (entry === null) throw new ConfigError(`${source} 的 products.${name} 非法（须为对象）`);
      const product: ProductConfig = {};
      if (entry.bin !== undefined) {
        if (typeof entry.bin !== "string" || entry.bin.length === 0) {
          throw new ConfigError(`${source} 的 products.${name}.bin 非法（须为非空字符串）`);
        }
        product.bin = entry.bin;
      }
      if (entry.args !== undefined) {
        if (!Array.isArray(entry.args) || entry.args.some((item) => typeof item !== "string")) {
          throw new ConfigError(`${source} 的 products.${name}.args 非法（须为字符串数组）`);
        }
        product.args = entry.args as string[];
      }
      out.products[name] = product;
    }
  }
  return out;
}

/** 读取全局配置；文件缺失 → 缺省对象；损坏 → ConfigError（不静默降级） */
export function readGlobalConfig(env: Record<string, string | undefined>): GlobalConfig {
  const path = globalConfigPath(env);
  const text = readFileOptional(path);
  if (text === null) return { schemaVersion: 1 };
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    throw new ConfigError(`全局配置不是合法 JSON：${path}`, {
      hint: "修复或删除该文件后重试（settings path 可查看路径）。",
    });
  }
  return validateGlobalConfigShape(parsed, `全局配置（${path}）`);
}

export function writeGlobalConfig(env: Record<string, string | undefined>, config: GlobalConfig): void {
  writeFilePrivateAtomic(globalConfigPath(env), `${JSON.stringify(config, null, 2)}\n`);
}

/** 遍历键获取点路径值；found=false 表示未设置 */
export function getConfigValue(config: GlobalConfig, key: string): { found: boolean; value?: unknown } {
  const segments = key.split(".");
  const first = segments[0];

  if (first === "apiBaseUrl" && segments.length === 1) {
    return config.apiBaseUrl === undefined ? { found: false } : { found: true, value: config.apiBaseUrl };
  }
  if (first === "defaultAccount" && segments.length === 2 && (segments[1] === "id" || segments[1] === "sub")) {
    const value = config.defaultAccount?.[segments[1]];
    return value === undefined ? { found: false } : { found: true, value };
  }
  if (first === "products" && segments.length === 3) {
    const name = segments[1] ?? "";
    const field = segments[2] ?? "";
    if (!PRODUCT_NAME_PATTERN.test(name) || (field !== "bin" && field !== "args")) {
      throw unknownKeyError(key);
    }
    const value = config.products?.[name]?.[field];
    return value === undefined ? { found: false } : { found: true, value };
  }
  throw unknownKeyError(key);
}

function unknownKeyError(key: string): ConfigError {
  return new ConfigError(`未知配置键：${key}`, {
    hint: `可用键：${ALLOWED_CONFIG_KEYS.join(" | ")}（products 的 <name> 为 kebab-case 产品名）。`,
  });
}

function parseRawValue(raw: string): unknown {
  try {
    return JSON.parse(raw);
  } catch {
    return raw;
  }
}

/** set：写前经 schema 校验（非法值拒绝，不落盘） */
export function setConfigValue(config: GlobalConfig, key: string, rawValue: string): GlobalConfig {
  const value = parseRawValue(rawValue);
  const next: GlobalConfig = structuredClone(config);
  const segments = key.split(".");
  const first = segments[0];

  if (first === "apiBaseUrl" && segments.length === 1) {
    if (typeof value !== "string" || !isHttpUrl(value)) {
      throw new ConfigError(`apiBaseUrl 非法：${rawValue}（须为 http(s) URL）`);
    }
    next.apiBaseUrl = value;
    return validateGlobalConfigShape(next, "全局配置");
  }
  if (first === "defaultAccount" && segments.length === 2 && (segments[1] === "id" || segments[1] === "sub")) {
    if (typeof value !== "string" || value.length === 0) {
      throw new ConfigError(`${key} 非法：须为非空字符串`);
    }
    next.defaultAccount = next.defaultAccount ?? {};
    next.defaultAccount[segments[1]] = value;
    return validateGlobalConfigShape(next, "全局配置");
  }
  if (first === "products" && segments.length === 3) {
    const name = segments[1] ?? "";
    const field = segments[2] ?? "";
    if (!PRODUCT_NAME_PATTERN.test(name) || (field !== "bin" && field !== "args")) {
      throw unknownKeyError(key);
    }
    // args 必须显式 JSON 数组（逗号串易歧义）；bin 为字符串
    if (field === "args") {
      if (!Array.isArray(value) || value.some((item) => typeof item !== "string")) {
        throw new ConfigError(`${key} 非法：须为 JSON 字符串数组（如 '["--flag","v"]'）`);
      }
    } else if (typeof value !== "string" || value.length === 0) {
      throw new ConfigError(`${key} 非法：须为非空字符串`);
    }
    next.products = next.products ?? {};
    const entry = next.products[name] ?? {};
    if (field === "bin") entry.bin = value as string;
    else entry.args = value as string[];
    next.products[name] = entry;
    return validateGlobalConfigShape(next, "全局配置");
  }
  throw unknownKeyError(key);
}

/** unset：删除键（已缺省则幂等空操作） */
export function unsetConfigValue(config: GlobalConfig, key: string): GlobalConfig {
  const next: GlobalConfig = structuredClone(config);
  const segments = key.split(".");
  const first = segments[0];

  if (first === "apiBaseUrl" && segments.length === 1) {
    delete next.apiBaseUrl;
    return next;
  }
  if (first === "defaultAccount" && segments.length === 2 && (segments[1] === "id" || segments[1] === "sub")) {
    if (next.defaultAccount !== undefined) {
      delete next.defaultAccount[segments[1]];
      if (Object.keys(next.defaultAccount).length === 0) delete next.defaultAccount;
    }
    return next;
  }
  if (first === "products" && segments.length === 3) {
    const name = segments[1] ?? "";
    const field = segments[2] ?? "";
    if (!PRODUCT_NAME_PATTERN.test(name) || (field !== "bin" && field !== "args")) {
      throw unknownKeyError(key);
    }
    const entry = next.products?.[name];
    if (entry !== undefined) {
      delete entry[field];
      if (Object.keys(entry).length === 0) delete next.products?.[name];
      if (next.products !== undefined && Object.keys(next.products).length === 0) delete next.products;
    }
    return next;
  }
  throw unknownKeyError(key);
}
