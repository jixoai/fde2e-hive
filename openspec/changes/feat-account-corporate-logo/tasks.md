# Tasks: feat-account-corporate-logo

## 1. 资产与 provenance

- [x] 1.1 读取 `design/pages/brand.html` `#lg2-mark` 与企业色（墨 `#040D19`、品牌青 `#2FE8D9`），逐字复用路径生成内容 SVG（白标 + 青角）
- [x] 1.2 `node appicon/cli.mjs generate <svg> --container macos-squircle --background '#040D19'` 产出 1024 母图与档位
- [x] 1.3 写 `apps/web/public/account-icon/{icon-256,icon-64,icon-32}.png`（透明角超椭圆）与 `apple-touch-icon.png`（180×180 全出血墨底方形）
- [x] 1.4 `apps/web/public/account-icon/README.md` 记录源路径/命令/sha256/不使用 `FDE2E__agent_512.png` 的理由

## 2. 渲染去二次裁剪

- [x] 2.1 `AccountBrandMark`：img 去 `rounded-*`/`object-cover`，`object-contain` + 显式宽高
- [x] 2.2 `AppIcon`：有图路径不套 `overflow-hidden`/`rounded-*`；字形回退保留 tile 圆角与底
- [x] 2.3 授权页去掉 `<AppIcon … className="size-12 rounded-xl" />` 的圆角类
- [x] 2.4 审计 `apps/web/src` 其它 `<img>` 图标渲染点，去除对预成型图标的二次圆角裁剪（应用中心两处）

## 3. 规格 delta

- [x] 3.1 `console-ux` MODIFIED：品牌元信息 / 账号站点图标（AccountBrandMark）/ 第三方授权同意页企业级版式
- [x] 3.2 `app-catalog` MODIFIED：应用图标展示与回退 / account 登录页与用户端首页使用 account 图标
- [x] 3.3 `openspec validate feat-account-corporate-logo --strict` 0 issue

## 4. 测试

- [x] 4.1 `account-brand-mark.test.tsx`：img 无 `rounded-*`、有 `object-contain` 与显式宽高
- [x] 4.2 `app-icon` 单测新增：有图路径外层无 `overflow-hidden`、img 无 `rounded-*`；回退字形保留 tile
- [x] 4.3 授权页单测：有图路径无圆角裁剪；`app-shell.test.tsx`/`guards.test.tsx` 既有断言通过
- [x] 4.4 负向证明：基线 `5aa6d068`（rebase 后新 main）跑同一批测试会红 —— 6 文件 9 条失败
      （app-icon 3：有母图/无母图/加载失败；account-brand-mark 1；app-sidebar 收起态 1；
      oauth-consent 2：有图不裁剪 + 未知 client 回退 data-image；app-shell 1；guards 1）

## 5. 门禁与证据

- [x] 5.1 `pnpm --filter @fde2e-hive/web test`、`pnpm -r typecheck`、`git diff --check`
- [x] 5.2 1280/390 × light/dark：accounts 首页、`/login`、OAuth 授权页 before/after 截图 + DOM 实测值
- [x] 5.3 明确文件提交（资产 + 代码 + 测试 + change），不加 push/PR

## 6. 交付

- [x] 6.1 交付报告（资产 provenance / 文件清单 / 门禁输出 / 截图与 DOM 断言 / 未覆盖项）

## 7. 独立复核修复（NO-MERGE 11a61983 → 修复轮）

- [x] 7.1 P1 侧栏收起态二次裁剪：`app-sidebar.tsx` 仅在 accounts 入口品牌按钮调用点 overlay `overflow-visible`（不改 `ui/sidebar.tsx` 原语）；accounts 收起态品牌文字 `group-data-[collapsible=icon]:hidden` 防溢出；`app-sidebar.test.tsx` 新增收起态断言（基线红）
- [x] 7.2 P1 证据完整性：全量页面 before/after 截图（accounts 入口 9 场景含侧栏展开/收起、hive 入口 `/apps/center` 两 tab 与 `/apps`）× 1280/390 × light/dark；脚本生成 `report.html`（含 DOM 实测、UNCOVERED=0、head、资产 sha256、命令）
- [x] 7.3 P2 去裁剪边界：保持「有图不裁剪」全局口径；`app-catalog` 增「全出血方形上传母图按原图呈现」场景；report 含 tokenapi 真实方形母图实图（accounts 首页/我的应用）
- [x] 7.4 P2 spec 措辞对齐真实 DOM：scenario 改为「img 到直接图标壳层/品牌位之间无 overflow-hidden（Card 等布局容器不计）」，测试断言同一语义
- [x] 7.5 P2 mock 边界：`/oauth/authorize/consent?request=req-1` 为 Playwright mock（真实 OAuth 后端流未跑），report/tasks 显式标注
- [x] 7.6 P3 反向证明真实数字：基线 `5aa6d068` 6 文件 9 条失败（app-shell/guards/oauth-consent/account-brand-mark/app-icon×3/app-sidebar）；README/proposal 校正主仓路径仍为旧五节点
- [x] 7.7 图文报告：`tools/account-corporate-logo-report.mjs` 脚本生成 `/private/tmp/hive-account-logo/shots/report.html`（head/资产 sha256 绑定；13 状态 × 1280/390 × light/dark 共 100 格，before/after 成对，DOM 实测表，UNCOVERED=0）
