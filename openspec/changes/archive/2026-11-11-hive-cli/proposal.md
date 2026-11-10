# Proposal: hive-cli

## Why

Owner 指令（2026-11-10）：提供 **hive CLI** —— 聚合型 CLI：背后每一个产品都有自己的 CLI，
聚合到 hive 上提供使用。标杆＝Cloudflare 官方 CLI `cf`（`cloudflare/cf`，"the agentic CLI
for the entire Cloudflare API"，README 自述；本项目已逐条实测其仓库文档与源码，出处见
design.md §1）。wrangler 作为其前身仅在对照处以事实引用。

今天要在 hive 上做事的用户与 agent 面临三个断点：

1. **没有机器凭据**：hive 认证只有网页会话 cookie（better-auth 1.7.18 + 自建域表），
   CLI/CI/agent 无法登录；账号改密还会吊销全部会话——机器凭据必须是一条独立、可撤销、
   可审计的正规通道。
2. **没有机器可读的命令面**：hive API（accounts/domains/tunnels/webrtc/admin）只有网页
   消费；agent 需要「自己发现该跑哪条命令」的可执行面（搜索、schema、JSON 默认输出）。
3. **产品 CLI 各自为政**：omni 等产品已有自己的 CLI（`bin/omni`：start/status/config/…），
   但没有统一发现与派发；用户与 agent 要在 hive 之上记 N 套 CLI 的心智模型。

本 change 把这条链路规格化：`hive` CLI ＝ hive 自身资源管理（命令树**由机器可读的 API
操作目录生成**）＋ 各产品 CLI 的统一派发（`hive <product> …` 透传）＋ agent 优先的接口
契约（JSON 默认、命令搜索、schema 直出、`--help` 可发现），全部以 cf 为体验标杆。

## What Changes

- **后端先决件（apps/api）**
  - ① **API 令牌**：better-auth `apiKey` 插件接线（核心表 SQL 生成后人工审读固化为编号
    迁移 `0005_ba_apikey.sql`，延续 README「依赖升级纪律」既有流程）＋ 薄包装路由
    `/api/tokens`（create/list/revoke；作用域白名单、过期上限、审计、fail-closed；
    改密吊销该账号全部令牌、封禁账号立即失效）。
  - ② **机器可读操作目录**：单源操作目录（operation catalogue）→ 构建期产出 OpenAPI
    文档与 CLI 生成输入；CI 校验「目录 ↔ 路由 ↔ 生成物」一致（漂移即红）。
- **新仓内包 `apps/cli`（`@fde2e-hive/cli`，bin=`hive`）**
  - yargs 命令树 = **生成命令**（操作目录 → `src/commands/_generated/`，随目录再生成、
    禁手改、CI 漂移门）＋ **手写注册表**（`hand-written.ts`：auth/cli/schema/complete/
    settings/products，及生成树 splice/覆盖/子组，语义对表 cf 注册表五种 kind）。
- **聚合派发**：`hive <product> <args…>` 的发现与透传（`hive-<product>` on PATH / 注册表
  bin 名 / 项目 `node_modules/.bin`；stdio 继承、退出码保真、信号转发；未装产品给安装
  指引与 127 退出码）；产品接入协议 = `hive.product.json` 自注册清单 ＋
  `hive products list|info|link|unlink`。
- **输出与交互契约（cf voice）**：结构化输出 JSON 默认直出 stdout（TTY 美化高亮、非 TTY
  压缩单行）；stdout 只承载命令输出，一切提示/进度/成功行走 stderr；每条生成命令带
  `--dry-run`；破坏性操作仅 `--force/-f` 跳过确认（永不提供 `--yes/-y`）；缺参交互补全
  （非 TTY 明文报错）；退出码表；`--help` 每层可发现（agent 环境附命令发现指引块）。
- **配置**：全局 `~/.config/hive/config.json`（0600）＋项目级 `hive.config.ts`
  （TypeScript、`defineConfig`、按节懒校验）；凭据优先级 `HIVE_API_TOKEN`（env）＞
  存储凭据；`hive auth login` 两路径（浏览器授权回环 127.0.0.1 随机口 / 粘贴 token）。
- **文档**：README 指针段＋`apps/cli/README.md`（安装/接入协议/voice 约定）。

## Impact

- 新增：`apps/cli/`（生成器、`_generated/`、手写命令、测试、usecases）；`apps/api` 令牌
  路由＋操作目录/OpenAPI 产出脚本；`db/migrations/0005_ba_apikey.sql`；`scripts/` 生成
  与校验脚本；README 指针段。
- 不改既有产品面语义；价格永不入 schema；机器凭据永不明文入日志/审计（与通道令牌/会话
  同纪律）；CLI 不驻留、无 daemon、无新端口。
- 后续拆分：各产品 CLI 的「hive 接入改造」（omni 等）在各自仓立 change；本 change 只定
  接入协议与 hive 侧实现。本 change 交付物为**规格**，实现另立实施记录（tasks.md 为
  分解与验收口径）。
