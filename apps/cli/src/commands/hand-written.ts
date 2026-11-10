/**
 * 手写命令注册表（change hive-cli design §1 C2/§3.2；对表 cf hand-written.ts）。
 *
 * **唯一注册表、纯数据、零 import**——生成器直接 import 本文件把元数据并入
 * `_meta/commands.json`（搜索/补全的合并目录）；实现模块经 root-commands.ts 的
 * loader 懒加载。五种 kind 语义照搬 cf：
 * - root           整棵手写根命令（如 hive auth；v1 全部条目均为 root）
 * - leafOverride   覆盖生成叶（须带漂移守卫测试；anchor＝生成命令路径）
 * - leaf           附加到生成树的本地叶（anchor＝父组路径）
 * - subgroup       整棵子树拼进生成树（anchor＝挂载点）
 * - parentOverride 只改展示（anchor＝节点路径）
 * v1 仅启用 root；其余 kind 的锚点存在性由生成器 lint（lintRegistries）把守，供后续波次落地。
 *
 * 纪律：本文件新增条目必须同步 root-commands.ts 的 loader 键（lint 校验一一对应）。
 */

export type HandWrittenKind = "root" | "leafOverride" | "leaf" | "subgroup" | "parentOverride";

export type HandWrittenLeaf = {
  name: string;
  summary: string;
  hidden?: boolean;
  keywords?: string[];
};

export type HandWrittenAlias = {
  /** 顶层别名名（如 login） */
  name: string;
  hidden?: boolean;
  /** 指向的真实命令路径（如 ["auth","login"]） */
  target: string[];
};

export type HandWrittenCommand = {
  kind: HandWrittenKind;
  /** root 名；leaf/leafOverride/subgroup/parentOverride 时为目标节点的末段名 */
  name: string;
  summary: string;
  hidden?: boolean;
  keywords?: string[];
  /** root 的 loader 键（root-commands.ts 的 ROOT_LOADERS 键） */
  loader?: string;
  /** 顶层隐藏/显示别名 */
  aliases?: HandWrittenAlias[];
  /** 子命令元数据（help/搜索索引）；空数组＝根自身即命令（如 schema/complete），由生成器规则判定 */
  leaves?: HandWrittenLeaf[];
  /** leaf/leafOverride/subgroup/parentOverride 的挂载锚点（生成树路径） */
  anchor?: string[];
};

export const HAND_WRITTEN_COMMANDS: readonly HandWrittenCommand[] = [
  {
    kind: "root",
    name: "auth",
    summary: "登录与身份（浏览器授权 / 粘贴令牌 / best-effort 登出 / 身份快照）",
    loader: "auth",
    keywords: ["登录", "登出", "身份", "授权", "令牌", "login", "logout", "whoami", "token"],
    aliases: [{ name: "login", hidden: true, target: ["auth", "login"] }],
    leaves: [
      {
        name: "login",
        summary: "登录（默认回环 PKCE 浏览器授权；--token 粘贴兜底；HIVE_API_TOKEN 优先）",
        keywords: ["登录", "授权", "浏览器", "token", "pkce", "login"],
      },
      {
        name: "logout",
        summary: "登出（删除本地凭据；含 tokenId 时 best-effort 服务端撤销）",
        keywords: ["登出", "退出", "logout"],
      },
      {
        name: "whoami",
        summary: "当前身份快照（JSON；user/capabilities/authSource/token/apiBase）",
        keywords: ["身份", "我是谁", "账号", "whoami", "account"],
      },
      {
        name: "introspect",
        summary: "服务级会话核验（内部命令；需 HIVE_SERVICE_SECRET）",
        hidden: true,
        keywords: ["introspect", "核验", "服务级"],
      },
    ],
  },
  {
    kind: "root",
    name: "settings",
    summary: "全局配置读写（~/.config/hive/config.json；0600、原子写、schema 校验）",
    loader: "settings",
    keywords: ["配置", "设置", "config", "settings"],
    leaves: [
      { name: "get", summary: "读取配置（可给点路径键名）", keywords: ["读配置", "get", "查看配置"] },
      { name: "set", summary: "写入配置（schema 校验、原子写）", keywords: ["写配置", "set", "修改配置"] },
      { name: "unset", summary: "删除配置键", keywords: ["删配置", "unset"] },
      { name: "path", summary: "打印配置文件绝对路径", keywords: ["配置文件路径", "path"] },
    ],
  },
  {
    kind: "root",
    name: "cli",
    summary: "命令发现（search 全量命令目录）",
    loader: "cli",
    keywords: ["发现", "搜索", "帮助", "search", "discover", "find"],
    leaves: [
      {
        name: "search",
        summary: "在完整命令目录上搜索（top5 紧凑 JSON {command, summary}）",
        keywords: ["搜索命令", "找命令", "search", "怎么用"],
      },
    ],
  },
  {
    kind: "root",
    name: "products",
    summary: "产品发现与注册（聚合派发：hive <产品> <命令> …）",
    loader: "products",
    keywords: ["产品", "聚合", "派发", "products", "omni", "product", "link", "unlink"],
    leaves: [
      {
        name: "list",
        summary: "列出可聚合产品（内建注册表 ∪ 本地清单 ∪ 配置；JSON）",
        keywords: ["产品列表", "已安装", "list", "products"],
      },
      {
        name: "info",
        summary: "产品详情（能力/用法/安装指引；未安装 exit 127）",
        keywords: ["产品详情", "安装", "info"],
      },
      {
        name: "link",
        summary: "注册产品清单（读 bin 同目录 hive.product.json，原子写 products.d 0600）",
        keywords: ["接入产品", "注册", "link"],
      },
      {
        name: "unlink",
        summary: "摘除本地产品清单（幂等）",
        keywords: ["移除产品", "注销", "unlink"],
      },
    ],
  },
  {
    kind: "root",
    name: "schema",
    summary: "操作 JSON schema 直出（含 flag ↔ path/query/body 字段映射）",
    loader: "schema",
    keywords: ["schema", "请求结构", "参数", "字段"],
    leaves: [],
  },
  {
    kind: "root",
    name: "complete",
    summary: "shell 补全脚本（bash/zsh，运行时读命令目录）",
    loader: "complete",
    keywords: ["补全", "complete", "completion", "bash", "zsh"],
    leaves: [],
  },
];
