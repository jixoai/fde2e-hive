# feat-init-env-wizard — 提案

## 背景

Hive 仓（apps/api、三个 worker、deploy/hive 生产栈）的配置管理目前只有各目录的
`.env.example` 模板：新部署/新开发者必须**手工复制模板逐项填写**，其中
`BETTER_AUTH_SECRET`/`SERVICE_SECRET`/`TUNNEL_SERVICE_SECRET`/`TURN_SECRET` 等密钥要
自行生成、且必须保证**跨文件同值**（api ↔ site-worker ↔ webrtc-worker 的 SERVICE_SECRET、
api ↔ tunnel-worker 的 TUNNEL_SERVICE_SECRET）——漏配/错配的姿势每一条都到运行时才炸
（503 或启动报错），没有任何初始化引导。`deploy/hive/deploy.sh` 首建会在服务器随机生成
一份 .env（600），但它只在「服务器首建」场景兜底：本地开发、offline 预生成、人工复核
全部缺位。

## 变更内容

1. **`scripts/init-env.mjs`（仓根向导，`pnpm init:env` 入口）**：两档位——
   - `--local`（开发档）：必生成 `apps/api/.env`；`--workers` 时顺带生成
     `apps/site-worker/.env`、`apps/webrtc-worker/.env`、`apps/tunnel-worker/.env`
     （端口用各自默认值 15440/15450/15470）；跨文件共享密钥（SERVICE_SECRET /
     TUNNEL_SERVICE_SECRET / SITE_WORKER_SERVICE_SECRET）一致。
   - `--server`（生产档）：生成部署 env（字段集＝`deploy/hive/env.example` 全量，默认输出
     `deploy/hive/.env.generated`，`--out <path>` 可改）＋ `secrets/admin-initial`
     （ADMIN_USERNAME/ADMIN_PASSWORD/ADMIN_DISPLAY_NAME）。**不直接写 /opt**。
2. **交互与安全**：默认可交互逐项询问（档位、DB URL、端口、公网基址、管理员用户名/密码
   〔回车自动生成、输入隐藏〕、是否 npmmirror）；`--yes` 全默认非交互（CI 可用）；
   `--force` 覆盖既有；`--dry-run` 只打印将写入的文件与字段名（值脱敏、不落盘）。
   全部密钥新生成（≥32 / ≥16 字符两档），写盘 0600，**绝不回显任何密钥**，幂等
   （默认不覆盖，打印「已存在，--force 覆盖」）。
3. **启动期衔接**：`apps/api/src/config.ts` 的 `DATABASE_URL`/`BETTER_AUTH_SECRET`
   缺失报错文案指向 `pnpm init:env`（保留原有手工路径提示）。
4. **部署衔接**：`deploy/hive/README.md` 增「先用 init-env 生成初版 env 再人工复核」路径；
   注明与 deploy.sh 的关系：先 init-env（并上传）则 deploy.sh 检测到既有文件不覆盖。
5. **文档**：仓根 `README.md` 增 Quickstart（a 一把梭 `pnpm init:env --local --yes`；
   b 手工复制 examples 逐项填）。
6. **测试**：`scripts/init-env.test.mjs`（node:test，全部在临时目录跑）：local 干跑/实跑
   （生成、0600、字段齐全、跨文件一致、stdout 无密钥哨兵）、幂等与 --force、server 档
   字段集与 `deploy/hive/env.example` 键集合对齐、--dry-run 不落盘。

## 非目标

- 不改 `deploy.sh` 行为（首建随机生成照旧；本 change 只做文档级衔接说明）；
- 不改任何 app 的 `dev/start` 脚本（继续 `--env-file-if-exists=.env`，手工配好 env
  直接启动的路径不受影响）；
- 不引入 dotenv 类依赖（纯 Node 内置模块）；
- 不做 secrets manager / KMS 集成（密钥仍在 env 文件，0600 本机/服务器持有）；
- 不打生产服务器、不触碰 13600-13799 段。

## 影响

- 新增 `scripts/`（仓根，lint ignorePatterns 已含 `**/scripts/**`）；
- 兼容性：全部为**加法**——既有手工 env 路径不变；向导默认不覆盖任何已存在文件；
- 部署：无迁移、无端口、无容器变更。
