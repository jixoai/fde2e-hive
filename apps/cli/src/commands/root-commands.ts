/**
 * 手写根命令的懒加载表：注册表 loader 键 → 实现模块工厂（动态 import，启动零加载）。
 * 新增/改动键必须与 hand-written.ts 的 loader 键一一对应（生成器 lint 把守）。
 */
import type { CommandNode } from "../lib/runtime/types.ts";

export type RootLoader = () => Promise<CommandNode>;

export const ROOT_LOADERS: Record<string, RootLoader> = {
  auth: async () => (await import("./auth.ts")).createAuthCommand(),
  settings: async () => (await import("./settings.ts")).createSettingsCommand(),
  cli: async () => (await import("./search.ts")).createCliCommand(),
  products: async () => (await import("./products.ts")).createProductsCommand(),
  schema: async () => (await import("./schema.ts")).createSchemaCommand(),
  complete: async () => (await import("./complete.ts")).createCompleteCommand(),
};
