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
- [x] 4.4 负向证明：旧实现（`05f83680`）跑同一断言会红（临时旧文件/旧 worktree 跑同测试，不 stash）

## 5. 门禁与证据

- [x] 5.1 `pnpm --filter @fde2e-hive/web test`、`pnpm -r typecheck`、`git diff --check`
- [x] 5.2 1280/390 × light/dark：accounts 首页、`/login`、OAuth 授权页 before/after 截图 + DOM 实测值
- [x] 5.3 明确文件提交（资产 + 代码 + 测试 + change），不加 push/PR

## 6. 交付

- [x] 6.1 交付报告（资产 provenance / 文件清单 / 门禁输出 / 截图与 DOM 断言 / 未覆盖项）
