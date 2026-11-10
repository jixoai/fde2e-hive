/**
 * 生成物目录（_meta/commands.json / _meta/schemas.json）的运行时读取面。
 *
 * 这两个文件由 scripts/generate.ts 产出（committed、禁手改）；运行时（search/schema/complete/
 * auth whoami 等）只读它们的 JSON 导入（vite/vitest/Node ≥24 原生 JSON import）。
 */
import commandsMeta from "../commands/_generated/_meta/commands.json" with { type: "json" };
import schemasMeta from "../commands/_generated/_meta/schemas.json" with { type: "json" };
import type { CommandArgument, FlagSpec } from "./runtime/types.ts";

export type CatalogueCommandEntry = {
  kind: "generated" | "handwritten";
  /** 命令路径段（不含 hive 前缀），如 ["tunnels","create"] */
  command: string[];
  /** 展示用全名，如 "hive tunnels create" */
  usage: string;
  summary: string;
  hidden: boolean;
  keywords?: string[];
  /** 生成命令：操作标识与路由（whoami/logout 等按 operationId 取路径） */
  operationId?: string;
  method?: string;
  path?: string;
  audience?: string;
  scopes?: string[];
  destructive?: boolean;
  source?: "registry" | "self";
};

export type CatalogueMeta = {
  schemaVersion: 1;
  generator: string;
  catalogue: {
    openapi: string;
    apiVersion: string;
    audiences: string[];
    operationCount: number;
    commandCount: number;
  };
  commands: CatalogueCommandEntry[];
};

export type OperationSchemaEntry = {
  operationId: string;
  command: string[];
  usage: string;
  method: string;
  path: string;
  summary: string;
  audience: string;
  scopes: string[];
  destructive: boolean;
  args: CommandArgument[];
  flags: FlagSpec[];
  responseStatus: number;
  errors: { status: number; codes: string[] }[];
};

export type SchemasMeta = {
  schemaVersion: 1;
  generator: string;
  operations: Record<string, OperationSchemaEntry>;
};

export const CATALOGUE: CatalogueMeta = commandsMeta as unknown as CatalogueMeta;
export const SCHEMAS: SchemasMeta = schemasMeta as unknown as SchemasMeta;

export function catalogueCommands(): readonly CatalogueCommandEntry[] {
  return CATALOGUE.commands;
}

export function findCommandEntry(commandPath: readonly string[]): CatalogueCommandEntry | undefined {
  return CATALOGUE.commands.find(
    (entry) =>
      entry.command.length === commandPath.length &&
      entry.command.every((segment, index) => segment === commandPath[index]),
  );
}

export function findOperationEntry(operationId: string): OperationSchemaEntry | undefined {
  return SCHEMAS.operations[operationId];
}

/** 由 operationId 取路由模板（Hono `:param`）；用于 whoami/logout 等按目录取路 */
export function operationPath(operationId: string, fallback: string): string {
  return findOperationEntry(operationId)?.path ?? fallback;
}

/** 路径模板参数替换（兼容 Hono `:param` 与 OpenAPI `{param}` 两种形态） */
export function substitutePathParams(template: string, resolve: (name: string) => string): string {
  return template
    .replace(/:([A-Za-z][A-Za-z0-9_]*)/g, (_match: string, name: string) => resolve(name))
    .replace(/\{([A-Za-z][A-Za-z0-9_]*)\}/g, (_match: string, name: string) => resolve(name));
}

/** 从路径模板提取参数名（两种形态；顺序＝出现顺序） */
export function pathParamNames(template: string): string[] {
  const names: string[] = [];
  for (const match of template.matchAll(/:([A-Za-z][A-Za-z0-9_]*)/g)) {
    if (match[1] !== undefined) names.push(match[1]);
  }
  for (const match of template.matchAll(/\{([A-Za-z][A-Za-z0-9_]*)\}/g)) {
    if (match[1] !== undefined) names.push(match[1]);
  }
  return names;
}

/** 把 `:param`/`{param}` 模板实值化（缺值抛由调用方处理） */
export function fillPath(template: string, params: Record<string, string>): string {
  return substitutePathParams(template, (name) => {
    const value = params[name];
    if (value === undefined) throw new Error(`路径参数缺失：${name}（${template}）`);
    return encodeURIComponent(value);
  });
}
