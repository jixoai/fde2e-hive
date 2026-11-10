/**
 * 产品目录与聚合派发解析（change hive-cli design §4「聚合派发协议」；波 E）。
 *
 * 三层来源合并（内建注册表 ∪ `~/.config/hive/products.d/*.json` 清单 ∪ 配置
 * `products.<name>`），解析顺序（高→低）：
 *   配置覆盖 bin（项目 hive.config.ts ＞ 全局 config.json）
 *   → 项目 node_modules/.bin/<bin>（自 cwd 向上）
 *   → PATH `hive-<name>`（专名 shim）
 *   → PATH 注册表 bin 名
 * 全部未命中 → 安装指引 + exit 127（dispatch 层渲染）。
 *
 * 清单 schema v1（zod）：schemaVersion/name/bin/version/description 必填；
 * display/docs/installHint/minHiveCli/commands/capabilities 可选。清单非法一律
 * 明确报错且不落盘（link 路径），products.d 中损坏的清单在 list 时降级为 warning。
 */
import { accessSync, constants as fsConstants, readdirSync, realpathSync, rmSync, statSync } from "node:fs";
import path from "node:path";
import { z } from "zod";
import { GENERATED_OPERATIONS } from "../commands/_generated/index.ts";
import { HAND_WRITTEN_COMMANDS } from "../commands/hand-written.ts";
import { BUILTIN_PRODUCTS, type BuiltinProduct } from "../products/registry.ts";
import { PRODUCT_NAME_PATTERN, type GlobalConfig } from "./config.ts";
import { ConfigError } from "./errors.ts";
import { productsDir } from "./paths.ts";
import type { ProjectProducts } from "./project-config.ts";
import { readFileOptional, writeFilePrivateAtomic } from "./store.ts";

export const PRODUCT_MANIFEST_FILE = "hive.product.json";
export const PRODUCT_MANIFEST_SCHEMA_VERSION = 1;

/** 产品自注册清单 schema v1（单一校验实现；link 与运行时读取共用） */
export const productManifestSchema = z.object({
  schemaVersion: z.literal(PRODUCT_MANIFEST_SCHEMA_VERSION),
  name: z.string().regex(PRODUCT_NAME_PATTERN, "须为小写 kebab-case（如 omni、skills-agent）"),
  display: z.string().min(1).optional(),
  bin: z.string().min(1, "须为非空可执行文件名或路径"),
  version: z.string().min(1, "须为非空版本号"),
  description: z.string().min(1, "须为非空说明"),
  docs: z.string().url("须为 http(s) URL").optional(),
  installHint: z.string().min(1).optional(),
  minHiveCli: z.string().min(1).optional(),
  commands: z.array(z.string().min(1)).optional(),
  capabilities: z
    .object({ consumesHiveContext: z.array(z.string().min(1)).default([]) })
    .optional(),
});

export type ProductManifest = z.infer<typeof productManifestSchema>;

export type ProductSource = "builtin" | "manifest" | "config";

export type ProductConfigRef = {
  bin?: string;
  args?: string[];
  /** 相对 bin 的解析基准目录（项目配置＝配置文件目录；全局配置＝cwd） */
  dir: string;
  source: "project" | "global";
};

export type ProductCatalogEntry = {
  name: string;
  display: string;
  description: string;
  /** 注册表/清单声明的 bin（名字或路径）；配置可覆盖 */
  bin: string;
  version: string | null;
  source: ProductSource;
  installHint: string | null;
  docs: string | null;
  commands: readonly string[];
  capabilities: { consumesHiveContext: readonly string[] };
  minHiveCli?: string;
  manifestPath?: string;
  config?: ProductConfigRef;
};

export type InvalidProductManifest = { file: string; message: string };

export type ProductCatalog = {
  entries: ProductCatalogEntry[];
  invalid: InvalidProductManifest[];
};

export type ResolutionLevel =
  | "config-project"
  | "config-global"
  | "node_modules"
  | "hive-shim"
  | "path-bin";

export type ProductResolution =
  | { installed: true; path: string; level: ResolutionLevel }
  | { installed: false; reason?: string };

/* ------------------------------------------------------------------ 清单读取 */

function formatZodIssues(error: z.ZodError): string {
  return error.issues
    .map((issue) => `${issue.path.length > 0 ? issue.path.join(".") : "<root>"}: ${issue.message}`)
    .join("；");
}

export function parseProductManifest(value: unknown, source: string): ProductManifest {
  const parsed = productManifestSchema.safeParse(value);
  if (!parsed.success) {
    throw new ConfigError(`${source} 的产品清单非法：${formatZodIssues(parsed.error)}`, {
      hint: `清单须符合 ${PRODUCT_MANIFEST_FILE} schemaVersion=${PRODUCT_MANIFEST_SCHEMA_VERSION}。`,
    });
  }
  return parsed.data;
}

/** 读取单个清单文件（不存在 → null；JSON/schema 非法 → ConfigError） */
export function readProductManifestFile(file: string): ProductManifest | null {
  const text = readFileOptional(file);
  if (text === null) return null;
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    throw new ConfigError(`产品清单不是合法 JSON：${file}`);
  }
  return parseProductManifest(parsed, file);
}

export type ManifestRecord = { manifest: ProductManifest; file: string };

/** 读取 products.d 下全部清单；损坏/非法项进 invalid（不阻断其它产品） */
export function readRegisteredManifests(env: Record<string, string | undefined>): {
  records: ManifestRecord[];
  invalid: InvalidProductManifest[];
} {
  const dir = productsDir(env);
  let names: string[];
  try {
    names = readdirSync(dir);
  } catch {
    return { records: [], invalid: [] };
  }
  const records: ManifestRecord[] = [];
  const invalid: InvalidProductManifest[] = [];
  for (const name of names.filter((entry) => entry.endsWith(".json")).sort()) {
    const file = path.join(dir, name);
    try {
      const manifest = readProductManifestFile(file);
      if (manifest === null) continue;
      records.push({ manifest, file });
    } catch (err) {
      invalid.push({ file, message: err instanceof Error ? err.message : String(err) });
    }
  }
  return { records, invalid };
}

/* ---------------------------------------------------------------- 目录合并 */

function fromBuiltin(builtin: BuiltinProduct): ProductCatalogEntry {
  return {
    name: builtin.name,
    display: builtin.display,
    description: builtin.description,
    bin: builtin.bin,
    version: null,
    source: "builtin",
    installHint: builtin.installHint,
    docs: builtin.docs,
    commands: builtin.commands,
    capabilities: { consumesHiveContext: [] },
  };
}

function fromManifest(manifest: ProductManifest, file: string, base?: ProductCatalogEntry): ProductCatalogEntry {
  return {
    name: manifest.name,
    display: manifest.display ?? base?.display ?? manifest.name,
    description: manifest.description,
    bin: manifest.bin,
    version: manifest.version,
    source: "manifest",
    installHint: manifest.installHint ?? base?.installHint ?? null,
    docs: manifest.docs ?? base?.docs ?? null,
    commands: manifest.commands ?? base?.commands ?? [],
    capabilities: { consumesHiveContext: manifest.capabilities?.consumesHiveContext ?? [] },
    ...(manifest.minHiveCli !== undefined ? { minHiveCli: manifest.minHiveCli } : {}),
    manifestPath: file,
  };
}

function fromConfig(
  name: string,
  config: ProductConfigRef,
  base?: ProductCatalogEntry,
): ProductCatalogEntry {
  return {
    name,
    display: base?.display ?? name,
    description: base?.description ?? "配置显式指定的产品 CLI",
    bin: config.bin ?? base?.bin ?? name,
    version: base?.version ?? null,
    source: "config",
    installHint: base?.installHint ?? null,
    docs: base?.docs ?? null,
    commands: base?.commands ?? [],
    capabilities: base?.capabilities ?? { consumesHiveContext: [] },
    ...(base?.minHiveCli !== undefined ? { minHiveCli: base.minHiveCli } : {}),
    ...(base?.manifestPath !== undefined ? { manifestPath: base.manifestPath } : {}),
    config,
  };
}

/**
 * 合并产品目录（确定性排序）。项目配置优先于全局配置（同名产品的 bin/args 采用项目值），
 * 清单覆盖内建同名项，配置再覆盖清单的 bin。
 */
export function buildProductCatalog(input: {
  env: Record<string, string | undefined>;
  globalConfig?: GlobalConfig;
  projectProducts?: ProjectProducts;
  cwd: string;
}): ProductCatalog {
  const merged = new Map<string, ProductCatalogEntry>();
  for (const builtin of BUILTIN_PRODUCTS) merged.set(builtin.name, fromBuiltin(builtin));

  const { records, invalid } = readRegisteredManifests(input.env);
  for (const record of records) {
    const base = merged.get(record.manifest.name);
    merged.set(record.manifest.name, fromManifest(record.manifest, record.file, base));
  }

  const globalProducts = input.globalConfig?.products ?? {};
  for (const [name, config] of Object.entries(globalProducts)) {
    if (input.projectProducts?.products[name] !== undefined) continue;
    merged.set(
      name,
      fromConfig(
        name,
        { ...config, dir: input.cwd, source: "global" },
        merged.get(name),
      ),
    );
  }
  for (const [name, config] of Object.entries(input.projectProducts?.products ?? {})) {
    merged.set(
      name,
      fromConfig(
        name,
        { ...config, dir: input.projectProducts?.dir ?? input.cwd, source: "project" },
        merged.get(name),
      ),
    );
  }

  return {
    entries: [...merged.values()].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0)),
    invalid,
  };
}

/* ---------------------------------------------------------------- bin 解析 */

function ancestors(start: string, max = 12): string[] {
  const out: string[] = [];
  let dir = path.resolve(start);
  for (let depth = 0; depth < max; depth += 1) {
    out.push(dir);
    const parent = path.dirname(dir);
    if (parent === dir) break;
    dir = parent;
  }
  return out;
}

export function isPathLike(bin: string): boolean {
  return bin.startsWith(".") || bin.includes("/") || bin.includes("\\") || path.isAbsolute(bin);
}

function executableCandidates(file: string): string[] {
  if (process.platform !== "win32") return [file];
  const ext = path.extname(file).toLowerCase();
  if (ext.length > 0) return [file];
  const pathext = (process.env.PATHEXT ?? ".EXE;.CMD;.BAT;.COM").split(";").filter((part) => part.length > 0);
  return [file, ...pathext.map((suffix) => `${file}${suffix.toLowerCase()}`)];
}

function isExecutableFile(file: string): boolean {
  for (const candidate of executableCandidates(file)) {
    try {
      if (!statSync(candidate).isFile()) continue;
      accessSync(candidate, fsConstants.X_OK);
      return true;
    } catch {
      // 继续尝试下一个扩展名
    }
  }
  return false;
}

function pathDirs(env: Record<string, string | undefined>): string[] {
  const raw = env.PATH ?? env.Path ?? "";
  return raw.split(path.delimiter).filter((dir) => dir.length > 0);
}

/** 在 PATH 上查找可执行文件（返回绝对路径或 null） */
export function findOnPath(name: string, env: Record<string, string | undefined>): string | null {
  for (const dir of pathDirs(env)) {
    const candidate = path.join(dir, name);
    if (isExecutableFile(candidate)) {
      try {
        return realpathSync(candidate);
      } catch {
        return candidate;
      }
    }
  }
  return null;
}

function normalizeExecutable(file: string): string {
  try {
    return realpathSync(file);
  } catch {
    return path.resolve(file);
  }
}

/**
 * 五级解析（design §4.1）。显式配置为**路径**但不存在时不下钻（避免静默改道）；
 * 配置为裸名字时按 PATH 探测，未命中继续走 node_modules/hive-<name>/注册表 bin。
 */
export function resolveProduct(
  entry: ProductCatalogEntry,
  options: { cwd: string; env: Record<string, string | undefined> },
): ProductResolution {
  const { cwd, env } = options;
  const config = entry.config;

  if (config?.bin !== undefined) {
    if (isPathLike(config.bin)) {
      const candidate = path.resolve(config.dir, config.bin);
      if (isExecutableFile(candidate)) {
        return {
          installed: true,
          path: normalizeExecutable(candidate),
          level: config.source === "project" ? "config-project" : "config-global",
        };
      }
      return {
        installed: false,
        reason: `配置的 bin 不存在或不可执行：${candidate}（来源：${
          config.source === "project" ? "项目 hive.config.ts" : "全局 config.json"
        } products.${entry.name}.bin）`,
      };
    }
    const onPath = findOnPath(config.bin, env);
    if (onPath !== null) {
      return {
        installed: true,
        path: onPath,
        level: config.source === "project" ? "config-project" : "config-global",
      };
    }
  }

  const binName = (config?.bin !== undefined && !isPathLike(config.bin) ? config.bin : entry.bin) || entry.name;
  if (isPathLike(binName)) {
    const baseDir =
      entry.manifestPath !== undefined
        ? path.dirname(entry.manifestPath)
        : (config?.dir ?? cwd);
    const candidate = path.resolve(baseDir, binName);
    if (isExecutableFile(candidate)) {
      return { installed: true, path: normalizeExecutable(candidate), level: "path-bin" };
    }
    return { installed: false, reason: `产品清单登记的 bin 不存在或不可执行：${candidate}` };
  }

  const searchRoots = ancestors(cwd);
  if (config?.dir !== undefined && !searchRoots.includes(path.resolve(config.dir))) {
    searchRoots.push(path.resolve(config.dir));
  }
  for (const root of searchRoots) {
    const candidate = path.join(root, "node_modules", ".bin", binName);
    if (isExecutableFile(candidate)) {
      return { installed: true, path: normalizeExecutable(candidate), level: "node_modules" };
    }
  }

  const shim = findOnPath(`hive-${entry.name}`, env);
  if (shim !== null) return { installed: true, path: shim, level: "hive-shim" };

  const onPath = findOnPath(binName, env);
  if (onPath !== null) return { installed: true, path: onPath, level: "path-bin" };

  return { installed: false };
}

/* -------------------------------------------------------------- 命名冲突 */

/** CLI 内建命令名（生成根 ∪ 手写 root ∪ 别名）——产品名/清单名不得占用 */
export function commandRootNames(): Set<string> {
  const names = new Set<string>();
  for (const operation of GENERATED_OPERATIONS) {
    const root = operation.group[0];
    if (root !== undefined) names.add(root);
  }
  for (const entry of HAND_WRITTEN_COMMANDS) {
    if (entry.kind !== "root") continue;
    names.add(entry.name);
    for (const alias of entry.aliases ?? []) names.add(alias.name);
  }
  return names;
}

/** 产品名冲突检查（link 与生成期 lint 共用；返回 null 表示可用） */
export function checkProductNameConflict(name: string): string | null {
  if (!PRODUCT_NAME_PATTERN.test(name)) {
    return `产品名非法：${name}（须为小写 kebab-case，如 omni）`;
  }
  if (commandRootNames().has(name)) return `产品名「${name}」与 CLI 内建命令名冲突`;
  return null;
}

/* -------------------------------------------------------------- link/unlink */

export type LinkProductOptions = {
  env: Record<string, string | undefined>;
  /** 显式产品名（`hive products link <name> --bin <path>`）；缺省取清单 name */
  name?: string;
  /** bin 名或路径（`--bin` 或位置参数） */
  bin: string;
  cwd: string;
};

export type LinkProductResult = {
  manifest: ProductManifest;
  manifestPath: string;
  registryFile: string;
};

/**
 * 注册产品：读取 bin 同目录的 `hive.product.json`，校验后原子写
 * `~/.config/hive/products.d/<name>.json`（0600）。清单 `bin` 固化为
 * 探测到的绝对路径——保证后续 `hive <name> …` 在任意 cwd 都可派发。
 */
export function linkProduct(options: LinkProductOptions): LinkProductResult {
  const { env, cwd } = options;
  const requested = options.bin;
  const explicitPath = path.resolve(cwd, requested);
  let manifestDir: string;
  let binPath: string;

  let stat: ReturnType<typeof statSync> | null = null;
  try {
    stat = statSync(explicitPath);
  } catch {
    stat = null;
  }

  if (stat?.isDirectory() === true) {
    manifestDir = normalizeExecutable(explicitPath);
    const fromDir = readProductManifestFile(path.join(manifestDir, PRODUCT_MANIFEST_FILE));
    if (fromDir === null) {
      throw new ConfigError(`目录内没有 ${PRODUCT_MANIFEST_FILE}：${manifestDir}`, {
        hint: "产品仓需在 bin 同目录提供 hive.product.json（schemaVersion=1）。",
      });
    }
    binPath = isPathLike(fromDir.bin)
      ? normalizeExecutable(path.resolve(manifestDir, fromDir.bin))
      : (findOnPath(fromDir.bin, env) ?? fromDir.bin);
    if (isPathLike(binPath) && !isExecutableFile(path.resolve(manifestDir, binPath))) {
      throw new ConfigError(`清单 bin 不存在或不可执行：${path.resolve(manifestDir, binPath)}`, {
        hint: "核对 hive.product.json 的 bin 字段。",
      });
    }
  } else if (stat?.isFile() === true) {
    binPath = normalizeExecutable(explicitPath);
    manifestDir = path.dirname(binPath);
  } else if (!isPathLike(requested)) {
    const onPath = findOnPath(requested, env);
    if (onPath === null) {
      throw new ConfigError(`找不到可执行文件：${requested}`, {
        hint: "传 bin 的绝对/相对路径，或确保它已在 PATH 上。",
      });
    }
    binPath = onPath;
    manifestDir = path.dirname(onPath);
  } else {
    throw new ConfigError(`产品 bin 不存在：${explicitPath}`, {
      hint: "核对路径；产品仓需同时提供 hive.product.json。",
    });
  }

  const manifestFile = path.join(manifestDir, PRODUCT_MANIFEST_FILE);
  const manifest = readProductManifestFile(manifestFile);
  if (manifest === null) {
    throw new ConfigError(`产品清单不存在：${manifestFile}`, {
      hint: `产品仓需在 bin 同目录提供 ${PRODUCT_MANIFEST_FILE}。`,
    });
  }
  if (options.name !== undefined && options.name !== manifest.name) {
    throw new ConfigError(`清单 name「${manifest.name}」与指定名字「${options.name}」不一致`, {
      hint: "改用清单里的 name，或修正 hive.product.json。",
    });
  }
  const conflict = checkProductNameConflict(manifest.name);
  if (conflict !== null) throw new ConfigError(conflict, { hint: "产品名不得占用 CLI 内建命令/别名。" });

  const normalized: ProductManifest = {
    ...manifest,
    bin: binPath,
    capabilities: { consumesHiveContext: manifest.capabilities?.consumesHiveContext ?? [] },
  };
  const registryFile = path.join(productsDir(env), `${normalized.name}.json`);
  writeFilePrivateAtomic(registryFile, `${JSON.stringify(normalized, null, 2)}\n`);
  return { manifest: normalized, manifestPath: manifestFile, registryFile };
}

/** 摘除本地清单；不存在返回 false（幂等） */
export function unlinkProduct(env: Record<string, string | undefined>, name: string): boolean {
  const file = path.join(productsDir(env), `${name}.json`);
  if (readFileOptional(file) === null) return false;
  rmSync(file, { force: true });
  return true;
}

/* -------------------------------------------------------- 展示/搜索辅助面 */

export type ProductListRow = {
  name: string;
  installed: boolean;
  resolution: string | null;
  version: string | null;
  source: ProductSource;
  installHint: string | null;
  docs: string | null;
};

export function toListRow(
  entry: ProductCatalogEntry,
  resolution: ProductResolution,
): ProductListRow {
  return {
    name: entry.name,
    installed: resolution.installed,
    resolution: resolution.installed ? resolution.path : null,
    version: entry.version,
    source: entry.source,
    installHint: entry.installHint,
    docs: entry.docs,
  };
}

export type ProductSearchEntry = {
  kind: "product";
  command: string[];
  usage: string;
  summary: string;
  hidden: boolean;
  keywords: readonly string[];
};

/** 产品命令条目（`hive cli search` 合并进目录；来源＝内建注册表 ∪ 本地清单） */
export function productSearchEntries(env: Record<string, string | undefined>): ProductSearchEntry[] {
  const catalog = buildProductCatalog({ env, cwd: process.cwd() });
  const out: ProductSearchEntry[] = [];
  for (const entry of catalog.entries) {
    out.push({
      kind: "product",
      command: [entry.name],
      usage: `hive ${entry.name}`,
      summary: `${entry.display}：${entry.description}`,
      hidden: false,
      keywords: [entry.name, entry.display, "产品", "product", ...entry.commands],
    });
    for (const command of entry.commands) {
      out.push({
        kind: "product",
        command: [entry.name, command],
        usage: `hive ${entry.name} ${command}`,
        summary: `${entry.display} 子命令（逐字透传到产品 CLI）`,
        hidden: false,
        keywords: [entry.name, command, entry.display],
      });
    }
  }
  return out;
}

/** 帮助页的「产品命令组」行（未安装标注） */
export type ProductHelpRow = { name: string; display: string; summary: string; installed: boolean };

export function productHelpRows(
  entries: readonly ProductCatalogEntry[],
  options: { env: Record<string, string | undefined>; cwd: string },
): ProductHelpRow[] {
  return entries.map((entry) => {
    const resolution = resolveProduct(entry, options);
    return {
      name: entry.name,
      display: entry.display,
      summary: entry.description,
      installed: resolution.installed,
    };
  });
}
