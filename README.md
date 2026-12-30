# fde2e-hive — FDE2E Hive（企业 SaaS 中枢）

> FDE2E Hive＝产品宇宙「公司」层：企业 SaaS 平台设施，将所有产品、智能体、人类串联起来的
> 中枢平台；内置智能体，负责沉淀企业知识、对 AI 员工持续升级。**商业化主战场。**
> 名册唯一信源：主仓 `jixoai/fde2e` → `.agents/docs/PRODUCT-UNIVERSE.md`。
> 状态：**骨架仓**（Owner 2026-11-04 指令 bootstrap；功能开发等正式立项 change）。
> 一切任务走 openspec change；工作流 = COMPACT-WORKFLOW + RemixCode（详见本仓 AGENTS.md）。

## 产品定位（Owner 口述 2026-11-04）

- **串联中枢**：把六个职能 Agent（Omni/Echo/Lens/Meta/Void/Moon）、四件手（CU/BU/AU/VU）、
  工位（Browser）与人类组织成一家能运转的企业。
- **知识沉淀与持续升级**：内置智能体负责沉淀企业知识，对 AI 员工持续升级。
- **B 端采购与转发枢纽**：帮企业做各种云服务的购买，服务请求经 Hive 转发、针对性配置——
  **计量点必须内建于转发路径**（每次转发即一条计量事件）。
- **终局底座**：AI 员工评估定级、信用平台、有组织的群体员工服务的组织与数据底座（远期）。

## 与 fde2e-mgmt 的关系（Owner 裁决 2026-11-04）

mgmt 从未经过正式验收 → **重起本仓新骨架**，重做组织架构；新骨架立住后再从 mgmt 迁移。
mgmt 是**迁移来源与参考实现**（其工单/提案/知识/台账/审批语义、双部署理念、ADR-001~004
值得研读），**不是本仓代码基座**——禁止直接继承 mgmt 代码。

## 域名

未分配。立项时按主仓 `.agents/docs/PORT.md` 认领（HTTP 服务域名免登记，走
`pnpm tunnel:expose`；对外候选 `hive.fde2e.com`，未定稿前不上）。

## 开发（dev）

> 控制台产品化（以 Cloudflare 为标杆；统一壳层 + 作用域切换器 + solid-glass 材质收编 +
> 审计/令牌新面）：`openspec/changes/hive-console-redesign/`（design.md 为准，含
> `console-ux` / `audit-log` / `api-tokens` 三份 spec delta）。
> 变更规格：`openspec/changes/archive/2026-11-10-accounts-registration/`（design.md 为准）。
> WebRTC 二期（公共 TURN + 凭证控制面）：`openspec/changes/archive/2026-11-10-webrtc-worker-service/`
> ——`apps/webrtc-worker` ＋ `deploy/webrtc-worker/`（TURN 3479 / relay 49310-49350
> 待主仓 PORT.md 登记；与一期 STUN 3478、omni 内部 TURN 3480 隔离）。
> 认证引擎 = better-auth（锁精确版本 1.7.18，无 `^`）＋ Hive 自建域表；核心表 SQL
> 由引擎生成后**人工审读固化**进编号迁移（`db/migrations/0001_ba_core.sql`）。

### 环境要求

- Node ≥ 24（当前基线 Node 24 LTS；本机验证于 v26；原生 type stripping，无 tsx/构建步骤）
- pnpm（缺失时 `corepack enable`；npm 源不稳可加 `--registry=https://registry.npmmirror.com`）
- Docker（PG 开发档）或本机 PostgreSQL 14+

### Quickstart（环境文件初始化）

`pnpm install` 后二选一初始化 env：

**路径 a（推荐，一把梭）**——向导生成 0600 env，密钥现场随机、跨文件一致、绝不回显：

```bash
pnpm init:env --local --yes            # 只生成 apps/api/.env（0600）
pnpm init:env --local --workers --yes  # 需要本地跑 site / webrtc / tunnel worker 时一并生成
```

**路径 b（手工）**——复制各 `.env.example` 为 `.env` 逐项填写（字段说明见模板注释；
务必保证 `SERVICE_SECRET` 在 api / site-worker / webrtc-worker 同值、
`TUNNEL_SERVICE_SECRET` 在 api / tunnel-worker 同值、`TURN_SECRET` 与 coturn 侧一致）：

```bash
cp apps/api/.env.example apps/api/.env
cp apps/site-worker/.env.example apps/site-worker/.env
cp apps/webrtc-worker/.env.example apps/webrtc-worker/.env
cp apps/tunnel-worker/.env.example apps/tunnel-worker/.env
```

向导其余用法：直接 `pnpm init:env` 为交互式（逐项询问，密码隐藏输入）；`pnpm init:env --help`
列全部选项；生产初版 env 用 `pnpm init:env --server`（产出 `deploy/hive/.env.generated` ＋
`deploy/hive/secrets/admin-initial`，人工复核后再部署，见 `deploy/hive/README.md`）。
初始化完成后按下方「起法」起库 / 迁移 / 管理员 / 开发服务（手工配好 env 的路径完全相同）。

### 端口约定（避开主仓隧道段 13600-13799 与 13689/13690/13691/13696/13697）

| 服务 | 端口 | 说明 |
|---|---|---|
| PostgreSQL（本机原生） | 127.0.0.1:15432 | 库 `hive`；测试库 `hive_test`/`hive_test_site`/`hive_test_tunnel`/`hive_test_webrtc`（测试自动建库）。用户 `hive`/密码 `hive`（scram）。本机 PG 优先，不要为数据库跑容器（省内存） |
| apps/api | 127.0.0.1:15433 | 配置经 `apps/api/.env`（复制 `.env.example`） |
| apps/web（Vite） | 15434 | `/api` 代理到 15433 |
| apps/site-worker | 127.0.0.1:15440 | 站点网关；配置经 `apps/site-worker/.env`（复制 `.env.example`） |
| apps/tunnel-worker | 127.0.0.1:15470 | 官方通道控制面 + frps plugin；配置经 `apps/tunnel-worker/.env`（复制 `.env.example`） |
| apps/webrtc-worker | 127.0.0.1:15450 | WebRTC 凭证控制面（`/v1/ice`、`/v1/turn-credentials`、`/healthz`） |
| 公共 TURN（生产/本地验证） | 3479/udp+tcp，relay 49310-49350/udp（本地宿主 34790） | 段外媒体面例外，PORT.md 待登记 |

### 起法

```bash
pnpm install
# PG：本机原生 PostgreSQL 18（Homebrew），不要为数据库起 Docker 容器
brew install postgresql@18            # 一次性；初始化数据目录 /opt/homebrew/var/postgresql@18
pg_ctl -D /opt/homebrew/var/postgresql@18 -o "-p 15432 -c listen_addresses=127.0.0.1" -l /opt/homebrew/var/postgresql@18/server.log start
# 首次：psql -h 127.0.0.1 -p 15432 -d postgres -c "CREATE ROLE hive WITH LOGIN SUPERUSER PASSWORD 'hive';"
# 环境文件：见上方 Quickstart（未用向导时手动复制，逐项填）
cp apps/api/.env.example apps/api/.env               # 填 DATABASE_URL 与 BETTER_AUTH_SECRET
cp apps/site-worker/.env.example apps/site-worker/.env   # SERVICE_SECRET 与 api 保持一致
cp apps/tunnel-worker/.env.example apps/tunnel-worker/.env # TUNNEL_SERVICE_SECRET 与 api 一致
pnpm db:migrate                                      # hive 编号 SQL 迁移（幂等，可重跑）
pnpm db:migrate:site                                 # site-worker 路由表迁移（独立记录表）
pnpm db:migrate:tunnel                               # tunnel-worker 通道表迁移（独立记录表）
pnpm bootstrap:admin                                 # 首个 admin（环境变量或 TTY 交互；幂等）
pnpm dev:api                                         # http://127.0.0.1:15433
pnpm dev:web                                         # http://localhost:15434
pnpm dev:site-worker                                 # http://127.0.0.1:15440
cp apps/webrtc-worker/.env.example apps/webrtc-worker/.env   # 填 DATABASE_URL/SERVICE_SECRET/TURN_SECRET
pnpm dev:worker                                      # http://127.0.0.1:15450
pnpm dev:tunnel-worker                               # http://127.0.0.1:15470
```

### 租户域名与 site-worker（change tenant-domains-and-site-worker）

- 域名形态：`https://<service>-<username>.site.fde2e.com`；service 白名单与 username 规则
  单源在 `packages/shared`（hive 与 site-worker 共用）。
- hive API：`GET /api/domains/options`、`POST/GET /api/domains`、
  `POST /api/domains/:id/release`；子账号 `POST/GET /api/accounts/sub`；
  能力整套分配 `GET/PUT /api/admin/accounts/:id/capabilities`。
- 服务互联：`SERVICE_SECRET` HMAC（`x-hive-ts`/`x-hive-sign`；method+path+body hash+时间窗）。
  未配置时域名申请/释放返回 503（fail-closed）。
- site-worker：Host 解析 → `site_routes`（active）→ 反向代理；路由缓存默认 1s TTL
  （多实例最迟 1s 生效，本实例写后立即失效）；未注册域名品牌化 404。
- 生产部署（PG + api + web + site-worker + webrtc-worker + 公共 TURN，DNS-01/vhost/防火墙/回滚）
  见 `deploy/hive/README.md`（S6 统一执行）；站点子域模板另见 `deploy/site/README.md`。

### 官方通道（change tunnel-worker-service）

- 链路：`https://<slug>-<username>.site.fde2e.com` → OpenResty → site.worker（Host 路由）
  → frps vhost（Host 透传）→ 用户 frpc → 本地服务。生产 frps 栈见 `deploy/tunnel/`。
- hive API：`GET /api/tunnels/options`、`POST/GET /api/tunnels`、`DELETE /api/tunnels/:id`；
  普通账号只看/管理自己的通道，admin `all=true` 看全库。
- tunnel.worker：`POST/GET/DELETE /api/channels`（服务令牌 `TUNNEL_SERVICE_SECRET`）、
  `POST /frps/plugin/<secret>`（frps Login/NewProxy 每通道令牌鉴权）、
  `GET /healthz`；通道令牌只存 SHA-256，明文只在创建响应出现一次。
- 每通道令牌只存哈希：用户 frpc 只持有自己的通道令牌（放在 `metadatas.channelToken`）；
  frps 不设全局 token（frp 的 auth.token 同时是控制连接加密密钥），认证完全由 frps
  server plugin 校验通道令牌完成；TLS 承担传输加密。
- 本地全链路实证：`pnpm e2e:tunnel`（docker compose 起 frps+frpc+echo；断言 200→吊销 404
  →配额 409→审计行；自动清理，保留本机 PostgreSQL 15432 的 dev/test 库）。

### Dive 远程配置同步（change `dive-remote-config`）

- 面向 FDE2E Dive 设备（`/api/dive/*`）：配置档 `dive_profiles`（shared 账号共享 / device
  设备私有副本 + AES-256-GCM 加密的 `secrets_sealed`）、设备 `dive_devices`（账号×设备绑定、
  `active_profile_id`、`last_seen_at`）、账号 revision `dive_account_states`（迁移 `0023_dive.sql`）。
- 登录复用 Hive CLI 浏览器授权（`/cli/authorize` + `POST /api/cli/token`）；PAT scope 新增
  `dive:read` / `dive:write`。设备路径：`POST /api/dive/devices/register` →
  `GET /api/dive/devices/{deviceId}/sync?revision=&wait=25`（长轮询 ≤25s，`online` 60s 窗口）→
  `POST /api/dive/devices/{deviceId}/save-profile`（`mode=shared|copy`）。
- 密钥：`config` 存非敏感字段，`api_keys` 加密落库；列表/详情掩码，设备 `sync` 的
  `activeProfile` 明文下发。控制台 `/apps/dive` 管配置档与设备在线/选档。
- 契约与消费摘要：`server/api/openapi.json`、Dive 仓 `docs/hive-api.md`；测试：`dive_test.go`
  （`TEST_DATABASE_URL` 真 PG）。

### 独立模型管理（change `hive-model-manager`）

- 面向 Void / Dive 等应用的 app 无关模型控制面（`/api/models/*`）：配置档
  `model_profiles`（shared / device 私有副本 + AES-256-GCM 加密 `credentials`）、
  设备 `model_devices`（账号×设备、`secret_hash`、当前档、`last_seen_at`）、账号 revision
  `model_account_states`（迁移 `0030_model_manager.sql`）。
- 模型文档对齐 Keel v2：`schemaVersion=2`、`providers[]`（access/wire）、`models[]`
  （kind 闭集九类 + 能力校验）、`routes`（text/vision/image/video/tts/asr/... 能力路由，
  值可解析为 `providerId/modelId` 或外部 `vendor:model`）；V1 只需配置带视觉的文本模型。
- 同步：`GET /api/models/ws?deviceId=` WS 订阅 revision 通知 → `GET /api/models/devices/{deviceId}/sync`
  拉快照（`activeProfile` 含明文 `credentials`，`profiles[]` 掩码）；25s 长轮询保留兜底。
- 权限与设备隔离：PAT scope 新增 `models:read` / `models:write`；设备请求带
  `X-Model-Device-Secret`（服务端仅存 sha256），同账号伪造 deviceId 一律 404。
- 控制台 `/apps/models`；CLI `hive models ...`；Void 契约文档 `docs/models/hive-model-api.md`；
  测试 `server/internal/httpapi/models_test.go` + `server/internal/modeldoc/modeldoc_test.go`。

### 短信标准服务（change `feat-hive-sms-service`）

- 标准领域层（迁移 `0034_sms_service.sql`，`fix-hive-sms-provider-first-review` 迁移
  `0053_sms_drop_group_members.sql` 删除分组角色表）：分组（频道）`sms_groups`（权限只按独立能力
  `sms:read|send|write|admin` 全局授予，无分组成员/角色阶梯）→ 上游通道 `sms_channels`
  （provider 适配器实例，自带 region/endpoint 并绑定 `ram_account_id` 指向通用阿里云 RAM 账户）→ 签名
  `sms_signatures` → 模板 `sms_templates`（`{{var}}` 标准方言 + `provider_refs`）→
  消息 `sms_messages` / 尝试 `sms_message_attempts` / 计量 `sms_usage_events`（append-only，不含价格）。
- 阿里云 RAM 管理（迁移 `0036_aliyun_ram.sql`，change `feat-hive-aliyun-ram`；去耦合返工
  `refactor-hive-aliyun-ram-generic`，迁移 `0038_aliyun_ram_generic.sql`）：`aliyun_ram_accounts`
  是**通用云凭据实体**——只保存 name/description/AccessKeyId/AccessKeySecret（AES-256-GCM 密文落库、
  AAD 绑定 `aliyun-ram/<id>/access-key-id|secret`，只写不读、只回掩码）、status 与
  `last_checked_at`/`last_check_ok`，不携带任何服务参数（region/endpoint 移除，Alpha 零兼容）。
  连通性测试用阿里云通用 STS `GetCallerIdentity`（`https://sts.aliyuncs.com/`，Version `2015-04-01`，
  无 RegionId），返回 `provider:"aliyun-sts"`，失败 502 `E_ALIYUN_PROVIDER` 固定文案（本地联调可用
  `ALIYUN_STS_ENDPOINT` 指向伪 STS，仅 `HIVE_ENV=development` 允许，生产启动拒绝）。管理面
  `/api/aliyun-ram/accounts`（admin-only，list/get/create/update/delete/test）响应含
  `usedBy:[{service,resource,count}]` 与 `usageCount`，聚合短信/域名等服务绑定；仍被任一服务绑定即
  409 删除保护；放行停用但绑定通道调用 409。短信侧选项 `GET /api/sms/ram-accounts` 仅
  `sms:admin` 或 admin 可读，建通道时选择绑定账户。
- 通用 RPC：`server/internal/aliyunrpc`（PercentEncode/Sign/Call/GetCallerIdentity；固定错误文案、
  10s 超时、不跟随重定向），供短信、RAM 测试与域名共用；首个适配器 `server/internal/sms` 的 Aliyun
  （SendSms、QuerySendDetails 状态同步、QuerySmsSignList 通道自检与列表拉取、QuerySmsTemplateList
  列表拉取、CreateSmsSign/GetSmsSign/CreateSmsTemplate/GetSmsTemplate 签名/模板申请与审核查询，
  保留 `AliyunSign` 薄包装），
  零额外依赖；号码/正文/参数密文落库，读接口只回掩码，审计/日志不含明文。状态同步单调
  （delivered/failed 终态，sent 不回退、不重复计量，用量按消息最新事件去重）；同分组 requestId
  幂等重放在所有前置校验之前解析；号码去重键为部署密钥派生 HMAC-SHA256；上游错误文本只映射固定
  文案不原样回显/落库（`NoPermission`/`isp.RAM_PERMISSION_DENY` →「AccessKey 权限不足」）。
- 签名/模板上游申请与审核同步（change `feat-hive-sms-provider-application`，迁移
  `0051_sms_provider_application.sql` 把 `sms_templates.status` 扩展为
  `draft|submitted|approved|rejected|disabled`）：`POST /api/sms/signatures/{id}/submit`（draft 走阿里云
  CreateSmsSign，rejected 重提走 UpdateSmsSign，body `qualificationId`/`signSource`/可选 `signType`/`remark`；
  签名名须 2–18 字且不含【】()[]/空格，否则 400）、`/sync`（GetSmsSign）、
  `POST /api/sms/templates/{id}/submit`（draft 走 CreateSmsTemplate，rejected 重提走 UpdateSmsTemplate 并带已存
  `providerRefs.aliyun.templateCode`，被拒绝模板缺 code 409 需新建；内容 `{{var}}`→`${var}` 并剥离匹配关联签名的开头
  `【签名】`前缀，残留【】或字面 `${`/`${}`/孤立 `}` 返回 400；按 category 映射 TemplateType
  otp=0/notification=1/marketing=2，推广短信仅企业认证账号可申请且响应带 note 提示；自动生成或接受
  `templateRule`；模板名 ≤30 字、关联签名须为该分组 approved 签名（解析顺序 body.signName →
  providerRefs→通道默认→分组最早 approved），否则 400/409；`signName` ≤25）、`/sync`（GetSmsTemplate，draft 返回
  409「模板未提交审核」，缺 `providerRefs.aliyun.templateCode` 409）。内容/分类/变量编辑清除旧
  `templateCode`（保留 signName）并重置 draft，须重新 submit。审核状态映射
  0→submitted/1→approved/2→rejected/10→disabled；sync 以上游为准可覆盖本地 approved（含降级，降级后发送门拒绝
  直到重新 approved；上游仍 approved 时保持）；提交成功置 submitted（模板保存
  `providerRefs.aliyun.templateCode` 与 `signName`），写审计 `sms.signature.submit|sync`、
  `sms.template.submit|sync`；上游已接受后的本地落库/审计脱离客户端请求取消并重试一次；上游
  RejectInfo/Message 原文不落库、不回显、不进审计，错误统一 502 `E_SMS_PROVIDER` 固定文案（hint 只出现已知白名单
  Code，含 `InvalidSignName.Duplicate`/`SignNameExist`→签名名称已存在、`TemplateNameExist`/`TemplateName.Duplicate`→
  模板名称已存在、`SmsContent.Illegal`/`TemplateContent.Illegal`→模板内容不符合阿里云规范、
  `InvalidSignName`/`SignName.Illegal`→签名名称不符合阿里云规范、`NoPermission`）；权限同 signatures/templates 写操作
  （`sms:write`/`sms:admin`/admin + `sms:write` scope），分组停用/无 active 通道 409、绑定账户停用 409、缺凭据
  503。审核归阿里云：本地没有「审核通过」动作（`POST /api/sms/templates/{id}/approve` 与
  `Store.ApproveTemplate` 已删除；`PUT /api/sms/signatures/{id}` 只接受 name/notes，不再接受 `status`），只有
  approved 且带 `providerRefs.aliyun.templateCode` 的模板可发送。
- 从阿里云同步列表（`fix-hive-sms-provider-first-review`）：`POST /api/sms/groups/{groupId}/templates/sync-remote`
  与 `/signatures/sync-remote`（`sms:write`/`sms:admin` 或 admin）用分组 active 通道绑定的 RAM 凭据翻页拉取
  QuerySmsTemplateList / QuerySmsSignList（PageSize≤50，上限保护），事务内按 `providerRefs.aliyun.templateCode`
  / `SignName` 对账：本地已存在按阿里云 `AuditStatus` 更新共享状态（`AUDIT_STATE_INIT`→submitted、
  `AUDIT_STATE_PASS`→approved、`AUDIT_STATE_NOT_PASS`→rejected、`AUDIT_SATE_CANCEL/AUDIT_STATE_CANCEL`→disabled，
  未识别跳过；模板同 code 时补齐缺失 signName），本地不存在则自动导入（模板带 templateCode/signName、
  `OuterTemplateType`→category 0=otp/1=notification/2=marketing（TemplateType 回退）、`${var}` 转回 `{{var}}`
  并推导 variables；签名带 SignName/状态）；本地 `draft` 草稿不被批量覆盖、本地有而阿里云无的不自动删除；
  内容不合本地方言/分类规则或名称与已绑定其它 code 的本地模板冲突的行计入 skipped；响应
  `{imported,updated,unchanged,skipped,items[{key,name,status,action}]}`（不含上游拒绝原文），写审计
  `sms.template.sync_remote` / `sms.signature.sync_remote`；CLI `hive sms templates sync-remote <groupId>`、
  `hive sms signatures sync-remote <groupId>`（破坏性确认 `--yes`）。
- 短信通道自有 `region`/`endpoint`（默认 `cn-hangzhou` / `https://dysmsapi.aliyuncs.com/`，update 空串
  保持原值）；endpoint 走 SSRF 守卫（生产仅 https 短信服务阿里云官方域名 `dysmsapi.*.aliyuncs.com`，回环/内网/保留 IP
  与其他公网域名（含阿里云其它服务域名）写入即拒，避免绑定 RAM 凭据与签名请求发往任意主机；拨号层 netguard 二次校验，
  `HIVE_ENV=development` 才允许回环联调），出站禁用环境代理、不跟随重定向。
- API：`/api/sms/groups|ram-accounts|channels|signatures|templates|send|messages|usage` 与
  `/api/aliyun-ram/accounts`；权限＝纯能力 `sms:read`（查看）/ `sms:send`（发送、消息状态同步）/
  `sms:write`（模板/签名配置、提交阿里云审核、单条与列表同步）/ `sms:admin`（分组/通道管理、RAM 选项）
  （admin 直通）+ 令牌 scope `sms:read|send|write`（RAM 管理面仅管理员会话）；`/api/auth/me` 只为显式
  grant 发布蕴含（`sms:admin`⇒write/send/read；`sms:write`/`sms:send`⇒read；`sms:write` 不蕴含发送）。
- 控制台 `/sms` 与 `/aliyun-ram`（导航「应用」组，AdminOnly）；CLI
  `hive sms groups|ram-accounts|channels|signatures|templates|send|messages|usage`、
  `hive aliyun-ram accounts list|get|create|update|delete|test`（RAM 账户无 `--region/--endpoint`，
  list 列 ID/NAME/STATUS/ACCESSKEY/USAGE/CONFIGURED/LASTCHECK；短信通道 create/update 用
  `--region/--endpoint/--ram-account-id`，list/get 输出 REGION/ENDPOINT）；签名/模板申请
  `hive sms signatures submit|sync`、`hive sms templates submit|sync`（submit 破坏性确认 `--yes`、
  sync 非破坏；状态枚举含 submitted/rejected，`templates list --status` 同）；列表拉取
  `hive sms signatures sync-remote <groupId>`、`hive sms templates sync-remote <groupId>`；
  `hive sms members` 与 `hive sms templates approve` 已删除（未知子命令退出 2 并提示替代路径）。
- 导航与页面能力门同步（`fix-hive-nav-capability-gating`：tunnels/webrtc/dive/models/tokenapi 补能力定义
  `0035_nav_capabilities.sql` 与 `CapabilityGate`，新建账号默认授予 plan 能力）。

### 域名管理（change `feat-hive-domain-dns`）

- 迁移 `0039_domain_dns.sql` 新增 `domain_channels`（name、`provider='aliyun'`、必填
  `ram_account_id` REFERENCES `aliyun_ram_accounts` ON DELETE RESTRICT、endpoint、status active|disabled、
  priority、`last_checked_at`/`last_check_ok`）；通道绑定存在且 `active` 的通用 RAM 账户，endpoint
  缺省 `https://alidns.aliyuncs.com/` 并走 SSRF 守卫（生产仅 https 域名服务阿里云官方域名 `alidns.*.aliyuncs.com`，
  回环/内网/其他公网域名（含阿里云其它服务域名）写入即拒）。
- 域名与解析记录**实时**经阿里云 AliDNS 读写（`server/internal/dns`：DescribeDomains /
  DescribeDomainRecords / DescribeDomainRecordInfo / AddDomainRecord / UpdateDomainRecord /
  DeleteDomainRecord，Version `2015-01-09`），不落 Hive 数据库；记录 TTL 600–86400、缺省 600（显式越界 400
  `E_VALIDATION`）、line `default`、priority 0，更新省略 ttl/priority/line 保持原值；上游错误映射固定文案，
  不回显上游原文（`QuotaExceeded.TTL`/`InvalidTTL` → 「TTL 取值不合法（600–86400 秒）」）；
  成功响应须含服务形状（DescribeDomains/DescribeDomainRecords 的 TotalCount，空结果允许省略集合；
  DescribeDomainRecordInfo 的 RecordId+DomainName、更新/删除的 RequestId），`{}` 视为 invalid_response；
  非 JSON/302 不跟随。
- 权限：能力 `domains:read`/`domains:write`（write 蕴含 read，`domains:release` 蕴含两者；admin 直通）
  与令牌 scope `domains:read|domains:write`（白名单 21→23）；全部 `/api/domains*` 操作 `Cache-Control:
  no-store` 并校验会话 + scope + realm + 模块能力。**域名管理 internal-only**：迁移 0049 把 `domains:*`
  的 `realm_scope` 回填为 `internal` 并清理 external 存量授权；外部账号在能力校验前即 403 + failed 审计
  （`reason=realm_external`，即使持有能力或应用状态为 `public_on/beta` 也不放行）。域名范围授权（`**.`
  子树，`server/internal/domainscope` + 迁移 `0049_domain_scope_grants.sql` 的
  `capability_grant_domain_scopes` 关联表，仅直接授权、无组织继承）数据模型与入口强制已支持（无范围行
  的授权＝全量；有范围行则列表按范围过滤并受单通道 1000 域名扫描上限约束，范围外记录读写 403 +
  `reason=domain_scope_denied`，审计带 `domainScopes`/`domainScopeCount` 范围摘要；通道/RAM 端点要求
  无范围限制，`reason=domain_scope_channel_denied`）；`/api/auth/me` 与 admin 能力载荷带只读
  `domainScopes`，分配 API/UI 暂未开放。审计记
  `domain.channel.create|update|delete|test` 与 `domain.record.create|update|delete`（meta 不含密钥/上游原文）。
- API：`/api/domains/ram-accounts`、`/api/domains/channels`（list/get/create/update/delete/test，test
  用 DescribeDomains 探针返回 `provider:"aliyun-dns"`，失败 502 `E_ALIYUN_PROVIDER`）、`/api/domains`
  （域名列表，`channelId` 缺省取最高优先级 active 通道）、`/api/domains/{domainName}/records`、
  `/api/domains/records/{recordId}`；无可用通道 409、通道/账户停用 409、凭据缺失 503。
- 控制台 `/domains`（导航「接入」组，`domains:read` 能力门，`domains:write` 可建改删/测试与解析记录
  增改删，五态 + 移动端卡片化）；CLI `hive domains channels list|get|create|update|delete|test`、
  `hive domains ram-accounts list`、`hive domains list`、
  `hive domains records list|create|update|delete`（create/update/delete 需 `--yes`）。

### 试用 PR 的 Go CLI（不替换正式版）

仓库管理员先为此仓库启用 [pkg.pr.new GitHub App](https://github.com/apps/pkg-pr-new)。
有写权限的维护者确认 PR 代码可信后，在打开的 PR 下单独评论 `/pkg-pr-new`，
或在 Actions → `pkg-pr-new preview` → Run workflow 选择默认分支并填写 PR 号：

```bash
gh workflow run pkg-pr-new.yml --ref main -f pull_request=12
```

机器人会更新一条评论，附上运行日志和锁定**该次提交**的命令。复制评论中的命令，先核对
`hive version` 的完整 commit，再将 `version` 换成要测的子命令。推送新提交后需重新触发。

```bash
# 将 URL 换成机器人给出的完整地址；不必 npm install -g
npx --yes --package='https://pkg.pr.new/jixoai/fde2e-hive/fde2e-hive@<完整提交号>' hive version
```

预览包内含 macOS、Linux、Windows 的 x64 和 arm64 六个二进制，不使用正式版下载缓存或
`HIVE_CLI_BINARY`。只在信任该提交时执行，建议使用测试账号和独立的 `HIVE_PROFILE`。
工作流只发布 CLI 预览，不更新 npm 正式版或 GitHub Release，也不部署服务端；涉及新 API 时，
请将 `HIVE_ORIGIN` 指向已部署相应代码和迁移的测试环境。

### Hive CLI（规格：change `hive-cli`）

- 聚合型 CLI：管理 hive 自身资源（命令树由 API 操作目录**生成**）＋ `hive <product> …`
  派发各产品 CLI（`hive-<product>` / 注册表 / 项目 node_modules；透传 stdio 与退出码）；
  体验与接口契约对齐 Cloudflare `cf`（JSON 默认输出、`hive cli search`、`hive schema`）。
- 规格在 `openspec/changes/hive-cli/`（proposal / design / tasks / specs）；实现另立实施记录。
- 先决件 ① API 令牌（better-auth `apiKey` 插件 + `/api/tokens` 包装路由）**已落地**；
  ② 机器可读 **操作目录已落地**：`apps/api/src/spec/operations.ts` → committed
  `openapi/hive.openapi.json`（OpenAPI 3.1，**44 操作**）——契约与更新流程见 `openapi/README.md`，
  双门＝`pnpm spec:check`（emit 漂移门 + 目录↔实际注册路由完整性门）。
- **`hive auth login` 全链已可用**：网页面 `/cli/authorize`（会话批准，回环回跳白名单）
  ＋ `POST /api/cli/token`（issue/exchange 双模式，PKCE S256、一次性 code、30 天 scoped 令牌）；
  `0006_cli_auth_codes.sql` 承载一次性授权码。
- **`apps/cli`（包 `@fde2e-hive/cli`，bin=`hive`）已落地**（波 C+D+G）：生成式命令树
  （`openapi/hive.openapi.json` → `src/commands/_generated/`，禁手改＋`generate --check` 漂移门）、
  手写命令（auth/settings/cli search/schema/complete）、输出与 UX 契约（JSON 默认、stdout/stderr
  纪律、错误块、退出码 0/1/2/130）、102 例测试。安装/link/首用/契约细节见 `apps/cli/README.md`；
  产品派发（`hive <product>`、exit 127）＝波 E。

### 测试

```bash
pnpm typecheck        # apps/cli + apps/api + apps/web + apps/site-worker + apps/tunnel-worker + apps/webrtc-worker + packages/shared 均 0 错
pnpm test             # cli（零外部依赖）+ api + site-worker + tunnel-worker + webrtc-worker + web 全量（后四者对真 PG；自动建库 + 迁移）
pnpm spec:check       # 操作目录 → OpenAPI 漂移门 + 目录↔实际注册路由完整性门（零外部依赖）
pnpm --filter @fde2e-hive/cli generate --check   # CLI 生成物漂移门（含 untracked）
pnpm spec:test        # 操作目录/OpenAPI 套件的 node --test（幂等/负例/完整性门）
# 隔离库（多会话并行时用独立库名，不与他人共享 hive_test）：
# TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive_test_site pnpm --filter @fde2e-hive/site-worker test
# TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive_test_tunnel pnpm --filter @fde2e-hive/tunnel-worker test
# TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive_test_webrtc2 pnpm test:worker
# worker 真 coturn E2E（需先起 deploy/webrtc-worker 栈）：
# E2E_TURN_HOST=127.0.0.1 E2E_TURN_PORT=34790 E2E_TURN_SECRET=... \
# E2E_TURN_RELAY_MIN=49310 E2E_TURN_RELAY_MAX=49350 pnpm test:worker
```

worker 测试覆盖：服务令牌签名冻结向量（窗口/重放/篡改）＋凭证数学（对照独立 HMAC）＋
配额（并发/日额度/过期/封禁）＋审计 fail-closed ＋`/v1/ice` 两态 ＋healthz 探针注入 ＋
管理 API；`E2E_TURN_*` 启用时跑真 coturn（凭证 → Allocate → relay 端口段断言 → 释放）。

集成测试覆盖：三模式注册（开放/邀请注册/内部）＋ 邀请注册四态拒用与并发双击 ＋ 强改密门全放行路径
＋ 改密吊销他端会话 ＋ 初始密码过期/重置 ＋ 登录限流（IP/用户名两档）＋ 策略切换
（open/invite/closed）＋ 引擎原生端点不暴露负例 ＋ 越权/未登录负例；
安全回归批（2026-11-09 对抗式复核修复）：IP 信任边界（畸形 XFF 不再炸核销/丢审计、轮换
XFF 不可绕限流）＋ 建号收尾失败 fail-closed（撤号 + 5xx，不变量「2xx 注册必有核销与审计行」）
＋ ban 会话层兜底与原子性 ＋ 改密拒同密码 ＋ 20 路并发突发（无 500/无挂起）；
二轮复核收口批（2026-11-09）：池等待超时→503 E_UNAVAILABLE＋Retry-After（**含过引擎的路径**：
`/me` 12 连发——引擎把 pg-pool 错误包进 `APIError.cause`，判定须遍历 cause 链；附共享池
`statement_timeout` 兜底断言）＋ 核销 begin 基础设施故障（行锁超时/核销池耗尽）→ 503
（不得伪装成 400「邀请码无效」）＋ 登录 username 控制字符（含 U+0000）→ 400 且失败审计必
落行（NUL 剔除 + 「仅事实行」降级）＋ 补偿回滚邀请注册预占与孤儿行清理（all-or-nothing）＋
补偿失败自动封禁（幽灵账号不可登录）＋ `invite.reject` 四态审计（`meta.reason`，限流下不刷屏）。

### 客户端 IP 信任边界（部署必读）

- 默认 `TRUST_PROXY=false`：只采信 socket 地址，X-Forwarded-For / X-Real-IP 一律忽略。
- **生产边缘部署（OpenResty 反代）必须显式 `TRUST_PROXY=true`**，且反代需以
  `$proxy_add_x_forwarded_for` 追加客户端地址（本服务取 XFF **最后一段**，前缀段永不采信）；
  直连暴露时误开会放开 IP 伪造面（限流/审计随之失真）。
- 非法/畸形 IP 一律落 NULL（不写 inet 列、不外流），审计与限流对畸形值不敏感。

### 连接预算（部署必读）

单笔建号在引擎事务内同时占「事务连接 + 事务外预检读连接」（约 2 条共享池），故：

- 共享池 `DB_POOL_MAX`（默认 20）；邀请注册核销专用池 `DB_INVITE_POOL_MAX`（默认 4，行锁串行化独立池）；
- 建号并发闸 `REGISTRATION_CONCURRENCY`（默认 6，自动被限制 ≤ `(DB_POOL_MAX-4)/2`）——
  超出并发在闸门排队推进；**不要**把闸值调到池上限附近，否则并发建号会自锁死。
- 共享池带 **30s `statement_timeout` 兜底**（应用连接参数；CLI/迁移路径不设限）：DB 侧长锁
  不再让请求无限挂起，超时统一映射 `503 E_UNAVAILABLE + Retry-After`；
- **过载/瞬态 DB 故障语义**：池等待超时、行锁/语句超时、连接故障一律 `503 E_UNAVAILABLE`
  ＋`Retry-After: 5`（判定遍历 cause 链，过引擎路径同样成立）——部署方监控 503 率即可观测
  连接预算是否吃紧；
- **启动告警（自查）**：启动时对「池/闸请求值 ≠ 生效值（夹逼/回退）」与
  「`TRUST_PROXY=true` 且 `HOST` 非回环」逐一 `console.warn`——见启动日志 `[api] 配置告警`。

### 运维注意（注册补偿自动封禁账号）

- `banReason = registration compensation failed (auto-ban)` 的账号**只对账、不 unban**：自动封禁
  发生在补偿删除连续失败之后，账号可能残留「邀请注册已烧/孤儿行」（`invite_registration_redemptions`、
  `account_capabilities`）。如需解封，必须先按 `userId` 完成残留对账与清理再操作——直接 unban
  会复活为可凭注册密码登录的幽灵账号。

### 前端 UI 纪律（shadcn 官方一手件）

- `apps/web` 已就位 shadcn **base-nova** 官方底座：`components.json`（style=base-nova）+
  主题变量（一手取自官方 registry：`/init?base=base&style=nova` 与 `/r/styles/base-nova/index.json`）
  + 自托管字体 `@fontsource-variable/geist`（非 CDN）。页面/组件由 Wave 2 收编官方 blocks。
- 新增件一律 `pnpm dlx shadcn@latest add <block|component>`；**若 CLI 取数通道报
  `other side closed`**（本机 2026-11-09 实录），按项目纪律以
  `curl https://ui.shadcn.com/r/styles/base-nova/<item>.json` 取回 registry JSON 落位（同为一手源）。
- 语义色令牌（`bg-background`/`text-muted-foreground` 等），禁硬编码色与非语义色底；图标用 lucide 单色。

### 目录

```
apps/api/src/auth/   引擎实例（插件/钩子）+ 薄封装路由 + 强改密门 + 限流 + 审计 + 用户名规则
apps/api/src/db/     连接池与迁移 runner（schema_migrations，逐文件单事务）
apps/api/src/domain/ Hive 域表访问（invite_registrations/redemptions/capabilities/auth_events/settings）
apps/api/src/http/   路由装配与中间件（Origin → 限流 → 会话 → 强改密门）
apps/api/src/spec/   操作目录单一信源（operations.ts；spec:emit/spec:check 的输入）
scripts/             spec:emit（OpenAPI 产出）/ spec:check（漂移+完整性门）及其 node --test 套件
openapi/             committed OpenAPI 3.1 产物（hive.openapi.json；禁手改，见其 README）
db/migrations/       编号 SQL：0001 引擎核心表（生成固化）＋ 0002 Hive 域表＋
                     0003 租户域名（S2）＋ 0004 WebRTC 二期控制面（凭证/配额/审计）
```

### 依赖升级与安全巡检纪律（常设）

- **better-auth 锁精确补丁版本**（`"better-auth": "1.7.18"`，无 `^`），且 `@better-auth/core`
  必须与其同版本；升级 = 显式动作：读官方 upgrade 指南 → 重跑
  `pnpm dlx @better-auth/cli generate --config scripts/auth-cli.config.ts` → 逐行审读产出 →
  新增编号迁移（禁止运行时自动 migrate / 禁止直接改 0001）→ 回归 `pnpm test`。
- **月度巡检 better-auth 安全公告**（GitHub security advisories）：一期已禁用 OAuth/SSO
  插件面（advisory 集中区）；`session.cookieCache` 永久关闭（缓存会使吊销延迟）。
- 其余依赖同样锁版本；批量升级后必须过 `pnpm typecheck` + `pnpm test` 全绿再提交。

