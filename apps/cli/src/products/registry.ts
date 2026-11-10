/**
 * 内置产品注册表（change hive-cli design §4.3「内置注册表」；波 E）。
 *
 * 纯数据、零 import（生成器直接引用做命名冲突 lint）；首批对表主仓
 * `.agents/docs/PRODUCT-UNIVERSE.md` 的 Omni 命名，不凭记忆起名。
 * 产品自注册清单 `hive.product.json` 在运行时覆盖同名内置项（见 lib/products.ts）。
 */

export type BuiltinProduct = {
  /** 派发名（`hive <name> …`；小写 kebab-case） */
  name: string;
  /** 默认可执行文件名（PATH / node_modules/.bin 探测；可被 config 或清单覆盖） */
  bin: string;
  /** 展示名 */
  display: string;
  /** 一句话说明（help/搜索/列表） */
  description: string;
  /** 文档链接（安装/接入指引） */
  docs: string;
  /** 可执行的安装指引（stdout/stderr 逐字展示） */
  installHint: string;
  /** 常用子命令摘要（搜索索引/help；真值以产品 CLI 的 --help 为准） */
  commands: readonly string[];
};

export const BUILTIN_PRODUCTS: readonly BuiltinProduct[] = [
  {
    name: "omni",
    bin: "omni",
    display: "Omni",
    description: "Omni 本机运行时（Agent 工位：start/status/config 等）",
    docs: "https://omni.fde2e.com",
    installHint: "npm i -g fde2e-omni",
    commands: ["start", "status", "config"],
  },
];

export type ProductRegistryLintOptions = {
  /** CLI 内建命令名（生成命令根 ∪ 手写 root ∪ 别名）——产品名不得占用 */
  commandNames: ReadonlySet<string>;
};

/** 内置产品命名冲突 lint（生成期与 products link 共用） */
export function lintBuiltinProducts(
  products: readonly Pick<BuiltinProduct, "name">[],
  options: ProductRegistryLintOptions,
): string[] {
  const problems: string[] = [];
  const seen = new Set<string>();
  for (const product of products) {
    if (seen.has(product.name)) problems.push(`内置产品名重复：「${product.name}」`);
    seen.add(product.name);
    if (options.commandNames.has(product.name)) {
      problems.push(`内置产品名「${product.name}」与 CLI 内建命令名冲突`);
    }
  }
  return problems;
}
