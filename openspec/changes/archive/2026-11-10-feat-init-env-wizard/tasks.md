# 任务

> 目标：初始化引导向导（`pnpm init:env`）——两档位生成 env（0600、密钥零回显、幂等），
> 衔接启动报错与生产部署文档；分支 `feat/init-env`。

## 1. 向导实现

- [x] 1.1 `scripts/init-env.mjs`：参数解析（`--local/--server/--workers/--yes/--force/--dry-run/--root/--out/-h`），
      组合校验（互斥/错档位 → 用法错 exit 2）。
- [x] 1.2 local 档文件清单与字段集（api 必生成；--workers 生成三 worker；键 ⊆ 各自 .env.example 已知键）。
- [x] 1.3 server 档文件清单与字段集（键集合 = `deploy/hive/env.example` 全量 34 键；admin-initial 三键）。
- [x] 1.4 密钥生成与跨文件一致（≥32/≥16 两档；共享键一次生成；既有 api/.env 时读取复用其共享键）。
- [x] 1.5 写盘安全（0600/目录 0700、显式 chmod、文件头注明生成物）、幂等（默认跳过 + --force）、
      零回显（stdout 摘要只列路径/字段名/字段数）。
- [x] 1.6 交互模式（readline 逐项问；密码隐藏输入 raw-mode；无 TTY 且未 --yes → 明确报错）；
      `--yes` 全默认；`--dry-run` 不询问不落盘只列字段名。
- [x] 1.7 收尾指引（local：compose up -d db → db:migrate → bootstrap:admin → dev:api/dev:web〔+workers〕；
      server：人工复核 → 上传 /opt/fde2e/hive/.env 与 secrets/admin-initial → deploy.sh）。

## 2. 衔接

- [x] 2.1 `apps/api/src/config.ts`：DATABASE_URL / BETTER_AUTH_SECRET 报错文案指向 `pnpm init:env`（保留手工路径）。
- [x] 2.2 `package.json` 增加 `init:env` 脚本入口。
- [x] 2.3 `.gitignore` 增补 `.env.generated` 与 `deploy/hive/secrets/`（防误提交生成物）。
- [x] 2.4 `deploy/hive/README.md`：init-env 生成初版 env → 人工复核 → 上传路径；注明与 deploy.sh
      「不覆盖既有 .env / secrets/admin-initial」的关系（不改 deploy.sh 行为）。
- [x] 2.5 `deploy/hive/env.example` 头注一句指向 `pnpm init:env --server`（不改键集合）。
- [x] 2.6 仓根 `README.md`：Quickstart 两路径（a 一把梭 `pnpm init:env --local --yes`；b 手工复制 examples 逐项填）。

## 3. 测试

- [x] 3.1 `scripts/init-env.test.mjs`：local dry-run 不落盘 + 实跑（`--local --workers --yes`，临时根）
      —— 四文件、0600、字段齐全、跨文件密钥一致、stdout 无密钥哨兵。
- [x] 3.2 同文件：幂等（二次跑跳过、内容不变）与 `--force`（重生成、仍 0600）。
- [x] 3.3 同文件：server 档（env.generated 与 secrets/admin-initial、0600/0700、admin 三键、
      **键集合与 `deploy/hive/env.example` 全等**、stdout 无密钥）；`--server --workers` exit 2。
- [x] 3.4 同文件：local 键 ⊆ 对应 `.env.example` 已知键（含注释键）；既有 api/.env 时 worker 复用共享键。
- [x] 3.5 绿门：`node --test scripts/init-env.test.mjs`；`pnpm lint`（0 告警）；
      `pnpm -r typecheck`；api 测试（`TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive_test_envwiz`）。

## 4. 规格与收口

- [x] 4.1 `openspec validate feat-init-env-wizard --strict` 通过；归档
      `openspec/changes/archive/2026-11-10-feat-init-env-wizard/`（spec 并入 `specs/env-bootstrap/`）。
- [x] 4.2 提交推送 `feat/init-env`，ff 合入 main（线性历史，无 merge commit）。
- [x] 4.3 纪律核对：未触碰生产服务器、未占用 13600-13799、未读写仓内 `apps/api/.env`（测试全在临时目录）。
