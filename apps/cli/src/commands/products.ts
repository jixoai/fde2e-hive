/**
 * 手写命令：products（产品发现与注册；change hive-cli design §4.3；波 E）。
 *
 * - `list`   合并视图（内建注册表 ∪ products.d 清单 ∪ 配置），stdout JSON；
 * - `info`   单品详情；未安装时给安装指引并以 127 退出（对齐 cf delegate 失败语义）；
 * - `link`   读取 bin 同目录 hive.product.json，校验后原子写 products.d/<name>.json（0600）；
 * - `unlink` 摘除本地清单（幂等）。
 */
import { readGlobalConfig } from "../lib/config.ts";
import { CliError, UsageError } from "../lib/errors.ts";
import { EXIT_CODES } from "../lib/exit-codes.ts";
import {
  buildProductCatalog,
  linkProduct,
  resolveProduct,
  toListRow,
  unlinkProduct,
  type ProductCatalogEntry,
} from "../lib/products.ts";
import { loadProjectConfig, projectProductsSection } from "../lib/project-config.ts";
import { hint, info, success, warn } from "../lib/ui/notices.ts";
import { writeStdoutPayload } from "../lib/ui/output.ts";
import { productsDir } from "../lib/paths.ts";
import type { CommandContext, CommandNode } from "../lib/runtime/types.ts";

type LoadedCatalog = {
  entries: ProductCatalogEntry[];
  invalid: { file: string; message: string }[];
};

async function loadCatalog(ctx: CommandContext): Promise<LoadedCatalog> {
  const loaded = await loadProjectConfig(ctx.cwd);
  const projectProducts = projectProductsSection(loaded);
  const globalConfig = readGlobalConfig(ctx.env);
  const catalog = buildProductCatalog({
    env: ctx.env,
    globalConfig,
    projectProducts,
    cwd: ctx.cwd,
  });
  for (const bad of catalog.invalid) {
    warn(ctx, `产品清单已跳过（${bad.file}）：${bad.message}`);
  }
  return catalog;
}

function findEntry(catalog: LoadedCatalog, name: string): ProductCatalogEntry {
  const entry = catalog.entries.find((candidate) => candidate.name === name);
  if (entry === undefined) {
    throw new CliError(`未注册的产品：${name}`, {
      hint: "运行 `hive products list` 查看已注册产品；用 `hive products link <bin 路径>` 接入新产物。",
    });
  }
  return entry;
}

function infoPayload(
  entry: ProductCatalogEntry,
  resolution: ReturnType<typeof resolveProduct>,
): Record<string, unknown> {
  return {
    name: entry.name,
    display: entry.display,
    description: entry.description,
    installed: resolution.installed,
    resolution: resolution.installed ? resolution.path : null,
    resolutionLevel: resolution.installed ? resolution.level : null,
    version: entry.version,
    source: entry.source,
    bin: entry.bin,
    installHint: entry.installHint,
    docs: entry.docs,
    commands: entry.commands,
    capabilities: entry.capabilities,
    minHiveCli: entry.minHiveCli ?? null,
    manifestPath: entry.manifestPath ?? null,
    usage: `hive ${entry.name} <命令> …`,
  };
}

async function runList(ctx: CommandContext): Promise<number> {
  const catalog = await loadCatalog(ctx);
  const rows = catalog.entries.map((entry) =>
    toListRow(entry, resolveProduct(entry, { cwd: ctx.cwd, env: ctx.env })),
  );
  if (ctx.dryRun) {
    writeStdoutPayload(ctx, { dryRun: true, command: "hive products list", count: rows.length });
    return EXIT_CODES.success;
  }
  writeStdoutPayload(ctx, rows);
  return EXIT_CODES.success;
}

async function runInfo(ctx: CommandContext): Promise<number> {
  const name = ctx.args.name ?? "";
  if (name.length === 0) throw new UsageError("缺少参数：<name>");
  const catalog = await loadCatalog(ctx);
  const entry = findEntry(catalog, name);
  if (ctx.dryRun) {
    writeStdoutPayload(ctx, { dryRun: true, command: "hive products info", name });
    return EXIT_CODES.success;
  }
  const resolution = resolveProduct(entry, { cwd: ctx.cwd, env: ctx.env });
  writeStdoutPayload(ctx, infoPayload(entry, resolution));
  if (!resolution.installed) {
    if (resolution.reason !== undefined) hint(ctx, resolution.reason);
    if (entry.installHint !== null) hint(ctx, `安装：${entry.installHint}`);
    if (entry.docs !== null) hint(ctx, `文档：${entry.docs}`);
    hint(ctx, `接入：hive products link <bin 路径>（同目录提供 hive.product.json）`);
    return EXIT_CODES.productMissing;
  }
  return EXIT_CODES.success;
}

async function runLink(ctx: CommandContext): Promise<number> {
  const binFlag = typeof ctx.flags.bin === "string" ? ctx.flags.bin : undefined;
  const positional = ctx.args.bin;
  let name: string | undefined;
  let bin: string | undefined;
  if (binFlag !== undefined) {
    bin = binFlag;
    name = positional;
  } else {
    bin = positional;
  }
  if (bin === undefined || bin.length === 0) {
    throw new UsageError("缺少产品 bin：用法 `hive products link <bin|路径>` 或 `hive products link <name> --bin <path>`");
  }
  if (ctx.dryRun) {
    writeStdoutPayload(ctx, { dryRun: true, command: "hive products link", bin, name: name ?? null });
    return EXIT_CODES.success;
  }
  const result = linkProduct({ env: ctx.env, cwd: ctx.cwd, name, bin });
  writeStdoutPayload(ctx, {
    name: result.manifest.name,
    bin: result.manifest.bin,
    registryFile: result.registryFile,
  });
  success(ctx, `已注册产品 ${result.manifest.name}`);
  return EXIT_CODES.success;
}

async function runUnlink(ctx: CommandContext): Promise<number> {
  const name = ctx.args.name ?? "";
  if (name.length === 0) throw new UsageError("缺少参数：<name>");
  if (ctx.dryRun) {
    writeStdoutPayload(ctx, { dryRun: true, command: "hive products unlink", name });
    return EXIT_CODES.success;
  }
  const removed = unlinkProduct(ctx.env, name);
  writeStdoutPayload(ctx, { name, removed });
  if (removed) {
    success(ctx, `已摘除产品清单 ${name}`);
    const configured = readGlobalConfig(ctx.env).products?.[name];
    if (configured !== undefined) {
      warn(
        ctx,
        `全局配置仍显式指向该产品：删除配置用 hive settings unset products.${name}.bin（及 .args）`,
      );
    }
  } else {
    info(ctx, `未注册的产品清单：${name}（${productsDir(ctx.env)}）`);
  }
  return EXIT_CODES.success;
}

export function createProductsCommand(): CommandNode {
  return {
    name: "products",
    children: [
      {
        name: "list",
        summary: "列出可聚合产品（内建注册表 ∪ 本地清单 ∪ 配置；JSON）",
        run: runList,
      },
      {
        name: "info",
        summary: "产品详情（能力/用法/安装指引；未安装 exit 127）",
        run: runInfo,
        args: [{ name: "name", required: true, description: "产品名（如 omni）" }],
      },
      {
        name: "link",
        summary: "注册产品清单（读 bin 同目录 hive.product.json，原子写 products.d 0600）",
        run: runLink,
        args: [
          {
            name: "bin",
            required: false,
            description: "bin 路径/名字（给 --bin 时此处为产品名）",
          },
        ],
        flags: [
          {
            name: "bin",
            kind: "string",
            description: "产品 bin 路径（与位置参数二选一；可显式搭配产品名）",
          },
        ],
      },
      {
        name: "unlink",
        summary: "摘除本地产品清单（幂等）",
        run: runUnlink,
        args: [{ name: "name", required: true, description: "产品名" }],
      },
    ],
  };
}
