# skills-source-subscription — R4 / R5 研究报告

- 日期：2026-11-14（任务：`fde2e-hive-v0/openspec/changes/skills-source-subscription/tasks.md` R4/R5）
- 性质：**只读研究**；未修改任何仓库/工作区。
- 方法：源码阅读（Hermes 运行态内核、插件仓、Skills 服务端、omni 装配器）＋ GitHub 官方文档原文核对＋本地线程 RSS 微测。
- 结论只回写本报告；建议落点已在文中标注任务号（S1c/S2/C2 等）。

## 路径根（下文以此缩写引用）

| 缩写 | 绝对根 |
|---|---|
| `M` | `/Users/kzf/Development/GitHub/jixoai/fde2e`（主仓） |
| `P` | `M/hermes-agent-plugins`（插件仓，submodule） |
| `K` | `/Users/kzf/Dev/fde2e-omni-deps/hermes-agent`（运行态 Hermes 内核；主仓 `M/hermes-agent` 同源） |
| `S` | `M/fde2e-skills-v0`（Skills 服务端） |
| `O` | `M/fde2e-omni-v1`（omni 产品/装配器） |
| `C` | `M/fde2e-hive-v0/openspec/changes/skills-source-subscription`（本 change） |

---

## 结论先行（TL;DR）

**R4**
1. 全仓唯一「skills 后台实时同步」实现是插件 `P/plugins/fde2e_skills/sync_loop.py`；Hermes 内核没有 skills 实时订阅面（`K/tools/skills_sync.py` 是一次性 CLI 播种；`K/tools/skills_hub*.py` 是前台搜索/安装）。
2. 现有单源版本已有**进程级单飞注册表**（挂在 `threading` 模块属性上，`P/plugins/fde2e_skills/sync_loop.py:76-105`），但只按「一个源」设计——注册表是一个扁平 dict，没有 source 维度。
3. 多源化若沿用「每 profile 模块内各自维护 source 状态」，在 M=26、N=8 时会回到 **416 线程（208 对环）**，按事故实测单对 2.8% 核外推约 **5.8 个核**——比 2026-11-04 事故（52 线程、0.44~0.73 核）严重 8 倍。必须把注册表**按 source.id 分槽**且仍挂 `threading` 模块属性。
4. 最小扩展＝`registry = {lock, sources: {source_id: SourceState}}`；上限 **2N+2 线程/进程**（建议 N≤8 默认、硬上限 16）；稳态请求 ≤ 2.4 req/min/源（服务端 hold 25s）＋变更时 manifest/bundle；内存按本地实测 ~20 KB RSS/空闲线程，N=8 约 0.3 MB、预算 ≤2 MB。
5. 不复发关键：单飞状态**永远不放模块全局**；`start_sync_sources()` 在注册表锁内查 `worker/notifier` 存活即复用；保留 `TestMultiProfileSingleton` 并扩展成「N 源 × reload 副本」回归锁。

**R5**
1. `fde2e-skills-v0` **当前对 GitHub 零调用**：`apps/server/src` 没有任何出站 HTTP 客户端（无 `fetch`/`axios`/`undici`/`node:https` 客户端），只有本地目录 seed 导入（`S/apps/server/src/lib/import-core.ts:1-30`），`github` 仅作为 tag→域名映射（`:59`）；env/compose 也没有任何 `GITHUB_*` 凭据。R5 是**全新出站能力**，不是改造存量。
2. 推荐摄取算法＝**Tree API 一次拉全树（`?recursive=1`）＋ 逐文件 `raw.githubusercontent.com`（按 tree SHA 钉住）**；稳态无变化 2 REST/源/轮（`GET /repos` + `GET /git/trees`，或 1 次 tree），变更时才下载文件。最坏 REST 数：`2 + F`（raw 不可用回退 Contents）或 `2 + min(D,100)`（tree 截断改非递归走树）；3 层纯 Contents 探测最坏 `4 + C + S + F`。
3. 官方限额（原文核对）：匿名 60 req/h/IP；PAT 5,000 req/h/用户；GitHub App installation 5,000/h 起、非 GHEC 按仓库/用户规模 +50/h 递增、上限 12,500/h（GHEC 15,000/h）；secondary＝100 并发、REST 900 points/min、content-generating 80/min＋500/h；tree 递归上限 100,000 条目 / 7 MB，截断后只能非递归逐子树取。
4. 决策：**本期不引入 GitHub App**。用「服务级 fine-grained PAT（只读公开仓）＋ per-source `auth_ref`（私有源自带令牌）＋ 匿名仅作无凭据兜底」；令牌桶（容量 200、1 token/s、剩余量以响应头为准）＋每源预算（≤120 REST/轮、≤6 轮/h、≤200 文件/技能、≤2000 文件/轮）＋REST 并发≤2、raw 并发≤4、≤10 req/s。升级 App 的触发条件：私有源规模化订阅、多租户配额/审计、持续 >3,000 REST/h、要求机器身份与自动轮换。
5. 降级：429/403-limit 按 `retry-after`／`x-ratelimit-reset` 等待（封顶 5~15 min）；401 **不静默转匿名**，标 `credential_invalid`；404 不重试（官方明确 404 轮询会触发 secondary）；5 连败 → `degraded` + 1m/2m/4m… 退避；配额耗尽 = 全局暂停 auto，恢复后从 `next_sync_at` 续跑，绝不碰 published（draft-only 已在设计中）。

---

# R4 · 多源同步资源模型

## 4.1 现有线程/进程模型（path:line 证据）

### 4.1.1 插件侧（唯一后台同步面）

| 事实 | 证据 |
|---|---|
| 唯一后台同步实现：`register()` 时启动 `start_sync_loop()`（异常隔离，绝不阻塞注册） | `P/plugins/fde2e_skills/__init__.py:308-317` |
| 三种模式：`realtime`＝notify 长轮询＋60s 兜底；正时长＝纯轮询；`0/off`＝关闭 | `P/plugins/fde2e_skills/sync_loop.py:1-34`、`P/plugins/fde2e_skills/duration.py`（`duration.parse` 单源） |
| 关键常量：首轮 60s、兜底 60s、notify 意愿 hold 60s、请求超时 70s、通知最小间隔 1s、退避 2→60s | `P/plugins/fde2e_skills/sync_loop.py:56-65` |
| **进程级单飞注册表**：状态（lock/stop_event/wakeup/worker/notifier/计数器）挂在 `threading` 模块属性 `_fde2e_skills_sync_registry` | `P/plugins/fde2e_skills/sync_loop.py:67-105` |
| 模块级 `_worker/_notifier` 只是「本副本观测别名」，真值在注册表 | `P/plugins/fde2e_skills/sync_loop.py:103-105`、`:386-398` |
| notify 长轮询：版本前进才 `set()` 唤醒；404 降级自杀；其他错误 2→60s 退避；成功路径强制 1s 最小间隔 | `P/plugins/fde2e_skills/sync_loop.py:263-315`、`:318-322` |
| 主环：清 wakeup → `sync_once` → 失败静默累计 → `_sleep_until_wake(interval)`（等 stop/wakeup/超时） | `P/plugins/fde2e_skills/sync_loop.py:346-365` |
| `start_sync_loop`：解析模式/凭据/安装根（主线程冻结一次）→ 锁内查 worker/notifier 存活即复用，否则起一对线程 | `P/plugins/fde2e_skills/sync_loop.py:368-418` |
| `stop_sync_loop`：任何 profile 副本调用都能停掉全进程唯一那一对；stop 同时 set wakeup（TOCTOU） | `P/plugins/fde2e_skills/sync_loop.py:421-443` |
| 线程载体：内核 `spawn_context_thread`（copy_context 携带 profile 作用域），standalone 回退 `threading.Thread` | `P/plugins/fde2e_skills/sync_loop.py:45-50`、`K/agent/memory_provider.py:21-33` |
| 凭据/base_url/安装根冻结进线程参数（D15；线程内不读环境） | `P/plugins/fde2e_skills/sync_loop.py:368-384`、`P/docs/DECISIONS.md:177-187` |
| 安装核原子切换 `os.replace(tmp, final)`（26 profile 共写同一 external 根时的正确性基础） | `P/plugins/fde2e_skills/install.py:19`、`:276-283` |
| 共享 external 根：容器 `/opt/hermes-data/skills-ext`，所有 profile `skills.external_dirs` 同指 | `O/scripts/agents/setup_profiles.py:141-150`、`:309-320`、`:772-808` |

### 4.1.2 内核侧（为什么会出现 26 份模块副本）

| 事实 | 证据 |
|---|---|
| gateway 多 profile 单进程：每个 profile 在自己的 runtime scope 内 `discover_plugins()` | `K/gateway/run_adapters.py:1083-1089` |
| `get_plugin_manager()` **按 resolved home 缓存**——「a profile switch gets its own manager and plugin submodules」 | `K/hermes_cli/plugins.py:1663-1684` |
| 目录插件模块名按 scope 隔离：首个 scope 用 `hermes_plugins.<slug>`，其它 scope 加 `__home_<digest>` 后缀 | `K/hermes_cli/plugins_loader.py:700-710` |
| `sys.modules` 是进程全局：同 slug 的另一 profile 加载会 evict/替换缓存子模块 | `K/hermes_cli/plugins_loader.py:156-170`、`:719-760` |
| omni 每个 profile 装一份插件副本（`shutil.copytree` 整树重装） | `O/scripts/agents/setup_profiles.py:670-680` |
| **内核没有 skills 实时后台同步**：`tools/skills_sync.py` 是一次性 manifest 播种/更新 CLI（`main()` 驱动，不起常驻线程） | `K/tools/skills_sync.py:1-10`、`:60-80`（模块级 `HERMES_HOME` 快照与 live accessor） |
| 内核 skills hub 是前台搜索/安装（可并行但受 deadline 与池上限约束：`DaemonThreadPoolExecutor(max_workers=min(len(active), 8))`） | `K/tools/skills_hub_search.py:176-192` |
| 内核 GitHub 适配器已有「auth 链＋tree 缓存＋rate-limit 识别＋raw 回退」可直接对照（R5） | `K/tools/skills_hub_github.py:66-172`、`:430-522`、`:556-587` |

**结论**：现有同步模型的「进程级单飞」只在**单源**维度成立；多源化必须扩展注册表维度，而不是新增模块级状态。

### 4.1.3 服务端侧的对应成本（notify 长轮询）

| 事实 | 证据 |
|---|---|
| `GET /sync/notify?since=N` hold 默认 25s，hold 期间每 1s 查一次 `sync_state.manifest_version`，版本前进立即返回 | `S/apps/server/src/modules/sync/index.ts:86-111`、`S/apps/server/src/lib/context.ts:54-55` |
| notify 只回 `{version, changed}`，不携带内容；信号有损、不入账本 | `S/apps/server/src/modules/sync/index.ts:86-92` |
| manifest 是 Ed25519 签名清单（仅 t1-push published＋revoked 列表） | `S/apps/server/src/modules/sync/index.ts:4-12`、`:37-66` |

即：**每个持有 notify 连接 = 服务端每秒 1 次 SQLite 读 + 1 个常驻连接**。单飞注册表把「26 profile → 26 连接」压成「1 连接/源/进程」，这是服务端侧同样受益的部分。

## 4.2 26-profile 空转事故根因（引用）

**事故记录（两处权威）**：

1. 插件仓决策记录 D17（`P/docs/DECISIONS.md:207-225`）：
   - omni 容器内 `hermes gateway run` 服务 26 个 profile；`fde2e_skills` 在**每个 profile 各装一份副本、各有一份模块全局**，模块级单飞守卫完全失效——起了 26 对同步线程，空转实测吃掉 **0.44~0.73 个核**。
   - 2 核整机被拖到 load 30；`hermes serve` 抢不到 CPU，RPC ping 连续超时被看门狗反复 SIGKILL，用户侧「omni 下线」。
   - 裁决：单飞状态（lock/stop_event/wakeup/worker/notifier/计数器）一律放**进程级注册表**（挂 `threading` 模块属性）；模块级句柄仅观测别名。
   - 推论：26 个 profile 的 `skills.external_dirs` 指向同一 `/opt/hermes-data/skills-ext` 时，多份环既是浪费又是并发写同一安装根的竞态源——**单飞是正确性要求，不是性能优化**。
   - 回归锁：`test_sync_loop.TestMultiProfileSingleton`、`TestNotifyPacing`。
2. 主仓归档 change `hermes-idle-cpu-and-gateway-watchdog`（`M/openspec/changes/archive/2026-11-04-hermes-idle-cpu-and-gateway-watchdog/proposal.md:9-32`）：
   - 2h12m 持续 116% CPU、600MB RSS、105 线程、管 27 个 profile；
   - 线程聚合实测（75s）：`fde2e-skills-notify` 26 个 = 43.5% 核；`fde2e-skills-sync-loop` 26 个 = 21.3% 核；其余 40 线程 ~5%；合计 54.7 CPU 秒/75 秒 ≈ **73% 核**；
   - 放大链路：空转 + 浏览器会话负载 → load 30 → serve 被饿死 → 看门狗 SIGKILL → 重启再判死（5 分钟死循环）。

**根因链（精确表述）**：`gateway 每 profile discover_plugins()` → `plugin_loader 按 scope 起独立模块命名空间` → `register() 每副本执行 start_sync_loop()` → `模块级守卫每副本一份，互相不可见` → `26×2 线程`。

**修复后的现状**：`P/plugins/fde2e_skills/sync_loop.py:76-105` 的 `threading` 属性注册表让 26 个副本共享同一状态；`start_sync_loop` 在锁内检查存活（`:386-398`）；`TestMultiProfileSingleton` 用 `importlib.reload` 模拟「另一个 profile 加载副本」，断言线程数不叠加（`P/plugins/fde2e_skills/test_sync_loop.py:475-498`）；`TestNotifyPacing` 断言服务端不 hold 时 2s 内请求 ≤4 次（`:501-520`）；`test_notify_storm_no_thread_stacking` 断言风暴下 worker/notifier 身份不变（`:425-440`）。

## 4.3 N 源 × M profile 放大分析

### 4.3.1 放大公式

设 `M` = 单进程内加载本插件的 profile 副本数（omni 生产 26），`N` = 配置的源数，`K` = 每源线程数（realtime＝2，duration＝1）。

- **天真多源实现**（每副本模块内建 `sources` 字典，注册表不跨副本）：
  - 线程数 `= M × N × K`
  - notify 请求率 `= M × N × (1/hold)`（hold 失效时退化为 `M × N × 1/s` 级别）
  - 连接数 `= M × N`（长轮询 hold）
- **进程级按源单飞（本报告方案）**：
  - 线程数 `= N × K`（与 M 无关）
  - notify 请求率 `= N / hold`
  - 连接数 `= N`

### 4.3.2 数值对照（用事故实测标定）

事故实测单对环 ≈ 0.73 核 / 26 对 ≈ **2.8% 核/对**（notify 1.67% + sync-loop 0.82% + 其它）。按此保守外推：

| 场景 | 线程数 | 连接数 | 空转 CPU（事故标定外推） | 相对事故 |
|---|---|---|---|---|
| 现状单源、26 profile（已修复） | 2 | 1 | ~0.03 核 | 1× |
| 天真多源 N=4 | 208 | 104 | ~2.9 核 | 4× |
| **天真多源 N=8** | **416** | **208** | **~5.8 核** | **8×** |
| 进程级单飞 N=4 | 8 | 4 | ~0.11 核 | 0.15× |
| **进程级单飞 N=8** | **16** | **8** | **~0.22 核** | **0.3×** |
| 进程级单飞 N=16（硬上限） | 32 | 16 | ~0.45 核 | 0.6× |

> 注：CPU 数字是「事故形态（hold 未生效/高频轮询）」的保守外推；当前版本已有 1s 最小间隔与「版本真正前进才唤醒」两道闸，稳态 CPU 应远低于该值。关键是**线程/连接数**的量级差（26×），它决定事故是否复发。

### 4.3.3 请求率放大（每源、每进程）

| 路径 | 频率 | 说明 |
|---|---|---|
| notify（正常 hold） | 服务端 hold 25s（`S/.../context.ts:54-55`）→ ≈2.4 req/min ≈ **144 req/h/源** | 客户端请求 hold 60s，服务端按自身配置封顶 |
| notify（服务端立即返回） | 客户端 `NOTIFY_MIN_INTERVAL_S=1.0` → 60 req/min = **3,600 req/h/源**（需降级闸，见 4.5.3） | 26 副本时这是「打爆对端」的形态 |
| 兜底轮询（notify 404/降级） | 60s → **60 req/h/源** | `FALLBACK_INTERVAL_S=60` |
| duration 纯轮询 | `interval` 决定；最小建议 ≥60s | 无 notify 线程 |
| manifest | 仅唤醒/轮询命中时 1 次 | 稳态 0~60/h/源 |
| bundle | 仅 `install/update` 条目，每条 1 次 | 稳态 0；变更轮 = 变更技能数 |
| 工具面（search/preview/install/hook） | 用户触发；hook 索引 TTL 600s、check_fn 探针 30s 缓存 | 不计入同步预算（`P/plugins/fde2e_skills/hook_inject.py:42-57`、`__init__.py:19-21`） |

**N=8 汇总（正常态）**：notify ≈1,152 req/h + manifest/bundle 少量；服务端 8 个 held 连接 × 1 读/s = 8 reads/s（SQLite WAL 可忽略）。
**N=8 最坏（hold 失效且未降级）**：28,800 req/h —— 因此必须加「hold 不生效 → 降级 60s」判定（4.5.3）。

### 4.3.4 内存量级（本地实测）

本地微测（macOS arm64、Python 3、线程只等 `Event`；脚本见附录 C）：

| 线程数 | RSS | 增量 |
|---|---|---|
| 基线 | 20,000 KB | — |
| 8 | 20,320 KB | +320 KB |
| 16 | 20,592 KB | +592 KB |
| 32 | 21,216 KB | +1,216 KB |

≈ **19~38 KB RSS/空闲线程**（线程栈 8 MB 是虚拟地址，未触碰不驻留）。预算：

- N=8：16 线程 ≈ **0.3 MB** 常驻；加每线程 HTTP/SSL 瞬时对象，峰值预算 **≤2 MB**。
- 硬上限 N=16：32 线程 ≈ 0.6 MB 常驻；峰值 **≤4 MB**。
- 每源状态 dict（游标/计数/引用）≈ 1 KB 量级，可忽略。
- **不要**按 8 MB×线程数估算（会把预算虚增 200 倍）；按 RSS 实测口径。

## 4.4 进程级单飞注册表最小扩展（伪代码级）

### 4.4.1 数据结构（替换现有扁平 dict）

```python
# 仍挂 threading 模块属性（全进程唯一）——这是 D17 裁决的核心，不允许改回模块全局。
_REGISTRY_ATTR = "_fde2e_skills_sync_registry"

def _registry() -> dict:
    holder = getattr(threading, _REGISTRY_ATTR, None)
    if holder is None:
        holder = {
            "lock": threading.Lock(),
            "sources": {},            # source_id -> SourceState（按源单飞）
            "sync_sem": threading.BoundedSemaphore(MAX_PARALLEL_SYNC_SOURCES),  # 全局并发闸
        }
        setattr(threading, _REGISTRY_ATTR, holder)
    return holder

def _state(source_id: str) -> dict:      # 必须在 holder["lock"] 内调用
    return _registry()["sources"].setdefault(source_id, {
        "worker": None, "notifier": None,
        "stop_event": threading.Event(), "wakeup": threading.Event(),
        "cfg": None,                # 首启时冻结：base_url/cred/host_header/timeout/root
        "cached_version": 0, "fail_streak": 0, "rounds_done": 0,
        "notify_degraded": False, "notify_streak": 0, "last_started": 0.0,
    })
```

### 4.4.2 启动：按源单飞 + 跨 profile 去重

```python
def start_sync_sources(sources: list[SourceCfg]) -> dict:
    """任何 profile 副本都可调用；同一 source.id 全进程至多一对线程。"""
    rt = _registry()
    started, reused, skipped = [], [], []
    with rt["lock"]:
        for cfg in sources[:MAX_SOURCES]:
            st = _state(cfg.id)
            if _alive(st["worker"]) or _alive(st["notifier"]):
                reused.append(cfg.id)          # 另一 profile 已起 → 复用，绝不再起
                continue
            if cfg.mode == OFF:
                skipped.append(cfg.id); continue
            st["cfg"] = freeze_config(cfg)      # 凭据解析一次；线程内零环境读取（D15）
            st["stop_event"].clear(); st["wakeup"].clear()
            st["cached_version"] = 0
            st["notify_degraded"] = False; st["notify_streak"] = 0
            if cfg.mode == REALTIME:
                st["notifier"] = spawn(_run_notify, (cfg.id,), name=f"fde2e-skills-notify[{cfg.id}]")
            st["worker"] = spawn(_run_loop, (cfg.id,), name=f"fde2e-skills-sync-loop[{cfg.id}]")
            started.append(cfg.id)
    return {"started": started, "reused": reused, "skipped": skipped}
```

要点：

- **去重键 = `source.id`**（配置 schema 已定 id 必填）；同一 `base_url` 出现多个 id 时启动期 warn 建议合并（防止对同一节点开多条长连接）。
- **配置语义 = 进程级/节点级**：与现有 `config.py` 的「settings reader 模块级、per-process 最后注册者生效」一致（`P/plugins/fde2e_skills/config.py:16-18`）。建议实现为「首个 profile 的 sources 列表生效」；后来副本只能补新 id（不能改已有源的 cfg），避免 profile 加载顺序造成抖动。
- **冻结**：`cfg` 在首启时冻结（含每源 `base_url/cred/host_header/timeout/root`）；运行中改面板值需重启（与 D15 同语义）。
- **每源线程名带 id**：排障与回归测试可直接按线程名聚合（沿用事故取证方式）。

### 4.4.3 主环/notify：状态改为显式传入

```python
def _run_loop(source_id: str):
    st = _registry()["sources"][source_id]
    cfg = st["cfg"]
    if FIRST_DELAY_S:
        _sleep_until_wake(st, jitter(FIRST_DELAY_S, source_id))  # 0~30s 抖动，防全班同醒
    while not st["stop_event"].is_set():
        st["wakeup"].clear()
        with _registry()["sync_sem"]:          # 全局并发闸：至多 K 个源同时同步
            try:
                report = sync_once_source(cfg)  # manifest → diff → bundle → 原子安装
                st["fail_streak"] = 0
            except Exception as exc:
                st["fail_streak"] += 1
                if st["fail_streak"] >= 2: log.warning(...)
        st["rounds_done"] += 1
        _sleep_until_wake(st, effective_interval(st, cfg))

def _run_notify(source_id: str):
    st = _registry()["sources"][source_id]; cfg = st["cfg"]
    backoff = NOTIFY_BACKOFF_START_S
    fast_returns = 0
    while not st["stop_event"].is_set():
        started = time.monotonic()
        data = client.sync_notify(since=st["cached_version"], hold=NOTIFY_HOLD_S, cfg=cfg)
        # 404/协议外 → degraded=True; return（落兜底轮询）
        if version > st["cached_version"]:
            st["cached_version"] = version; st["wakeup"].set()
        # 新增：hold 不生效检测——连续 3 次 <2s 返回 → 本源降级 60s 轮询
        fast_returns = fast_returns + 1 if (time.monotonic() - started) < 2.0 else 0
        if fast_returns >= 3:
            st["notify_degraded"] = True; return
        _pace_notify(st, started)              # 现有 1s 最小间隔
```

### 4.4.4 停止/观测

- `stop_sync_sources(ids=None)`：置 stop+wakeup，join 每源一对；任何 profile 副本调用都停全进程（与现有语义一致，`:421-443`）。
- `status()` 返回 `{sources: {id: {running, rounds, fail_streak, notify_active, notify_version, notify_degraded}}}`；保留顶层聚合字段兼容既有测试/排障面（`sync_loop.status()` 现契约 `:461-472`）。
- `is_running(source_id=None)`。

### 4.4.5 两个必须加的守卫（否则新方案有洞）

1. **isolation=host 守卫**：内核 `plugins.isolation: host` 时非 bundled 插件跑在**每 profile 一个宿主进程**（`K/hermes_cli/plugins_loader.py:583-586` `_runs_in_plugin_host`、`:588-596`「one process per profile home」；`isolation_mode` 默认 `in_process`，见 `K/hermes_cli/plugin_isolation.py:94-104`）。跨进程时 `threading` 注册表失效 → 26 宿主 × 1 对 = 26 对复发。**方案**：插件启动时检测 `HERMES_PLUGIN_HOST_PROCESS=1` 或 `plugins.isolation=host`，**在宿主进程内不启动同步环**（工具照常；同步只由 in-process 的 gateway 跑），并 log 一次说明。这是「单飞正确性」的前置条件。
2. **跨进程写同一安装根（可选硬化）**：若同一宿主确有第二个长驻进程（如 `hermes serve`）也加载本插件，进程级注册表无法互斥。安装核已是原子 `os.replace`（`P/plugins/fde2e_skills/install.py:276-283`），最坏是重复拉取+幂等覆盖，不会写坏；若要彻底消除，给 external 根加 `flock`（拿到锁才同步，拿不到跳过本轮），成本 ~10 行。**建议本期只做 isolation 守卫 + 文档声明「同步环为单进程语义」**，flock 列入 C2 可选。

## 4.5 预算（线程 / 请求 / 内存 / CPU）

### 4.5.1 线程数上限

| 参数 | 建议值 | 依据 |
|---|---|---|
| `MAX_SOURCES`（配置硬上限） | **16** | 2N+2 ≤ 34 线程；16 源时内存仍 <4 MB |
| 默认软上限 | **8** | 覆盖「自家节点 + 少量第三方」典型规模；超限 warn 并只启前 8 个（按 group/priority 排序） |
| 线程数/进程 | `N × (realtime?2:1)`，硬门 `≤ 2×MAX_SOURCES + 2`（含启动转储/诊断余量） | 现有 1 源 = 2 线程（`:404-413`） |
| 全局并发同步源数 `MAX_PARALLEL_SYNC_SOURCES` | **2** | 避免 N 个源同轮齐发；配合首轮抖动 |
| 每源 bundle 下载并发 | 1（现有 `sync_once` 顺序循环，`:220-236`） | 保持顺序，天然有界 |

### 4.5.2 请求率上限

| 参数 | 建议值 | 依据 |
|---|---|---|
| notify 请求间隔 | 服务端 hold（25s 缺省）＋客户端 1s 地板 | `S/.../context.ts:54-55`、`P/.../sync_loop.py:65` |
| notify 降级判定 | 连续 3 次响应 <2s → 本源 60s 轮询 | 防「服务端不 hold」退化为 3,600 req/h/源 |
| 兜底轮询 | 60s | `FALLBACK_INTERVAL_S` |
| manifest | 唤醒即拉，最多 60/h/源（兜底轮询时） | 现有 |
| 全局 notify 令牌桶（可选） | 容量 20、0.2 token/s（12/min），N 源共享 | 对端自我保护 |
| 首轮抖动 | `FIRST_DELAY_S + hash(id)%30` | 防同进程 N 源同秒醒 |
| 工具面 fan-out（若 C1 做多源 search） | 池上限 `min(N, 8)`、总 deadline | 内核先例 `K/tools/skills_hub_search.py:176-192` |

### 4.5.3 内存/CPU 预算

| 项 | 预算 |
|---|---|
| 常驻 RSS（N=8，16 线程） | ≈0.3 MB（实测 ~20 KB/线程）；峰值 ≤2 MB |
| 常驻 RSS（N=16，≤34 线程） | ≈0.7 MB；峰值 ≤4 MB |
| 稳态 CPU（N=8，hold 生效） | **<2% 单核**（目标 <5%；告警阈 10%） |
| 事故形态 CPU（若 hold 失效且无降级） | 按 2.8% 核/对外推 N=8 可达 ~22%——**这正是必须保留 pacing+hold 检测的原因** |
| 服务端每节点成本 | 每消费进程 1 个 held 连接/源；hold 期 1 SQLite 读/s |

### 4.5.4 观测与告警建议

- `status()` 每源输出 `notify_active/notify_degraded/fail_streak/rounds/last_error`。
- 进程级指标：源数、线程数、notify 请求速率、manifest/bundle 计数。
- 告警：`线程数 > 2N+2` / `notify 请求 > 5 req/min/源` / `超过 10 分钟无轮次且无 stop`。

## 4.6 新方案如何保证 26-profile 事故不复发

| 事故根因 | 新方案对应 |
|---|---|
| 单飞状态在模块全局 → 每 profile 副本各一份 | 状态仍在 `threading` 模块属性注册表（**不是模块全局**），并**新增 source 维度**；任何副本看到同一份 |
| `start_sync_loop` 只查本副本变量 | `start_sync_sources` 在注册表锁内查**每源** `worker/notifier` 存活；存活即复用（与 M 无关） |
| 26 副本 × 1 源 = 26 对环 | N 源 × M profile → **N 对环/进程**；M 不再出现在线程数公式里 |
| external 根并发写 | 单飞是正确性要求：每源至多一个环；跨源同根仍由原子安装+hash 幂等兜底；可选 flock 消除跨进程重复 |
| 空转无人发现 | `notify_degraded`/`fail_streak`/`rounds` 状态面 + 线程数/请求率告警；`TestNotifyPacing` 保留 |
| 事故回归测试只覆盖单源 | 扩展 `TestMultiProfileSingleton`：`reload` 副本 × N=3 源 → 断言每源线程各 1、总线程 = 3×K；新增「重复 start 不同源顺序」测试 |
| 插件隔离模式变化（host） | 显式守卫：host 进程不启同步环（4.4.5） |

**验收断言（建议写进 C2）**：

1. 单进程内 `importlib.reload` 三份插件副本 × 配置 3 源（realtime）→ `fde2e-skills-sync-loop[s1..s3]` 各 1 个、notify 各 1 个，总计 6 线程；重复调用不增。
2. `stop_sync_sources()` 后全部归零（含 join）。
3. 服务端不 hold 模式下，2s 窗口每源 ≤4 次 notify（现测试口径），且 3 次快返回后转 60s 轮询。
4. 模拟 hold=0 的节点 + N=8：进程 RSS 增量 <2 MB、CPU <10%（CI 可跳过 CPU，只断言线程/请求）。

## 4.7 R4 未决问题（交 Owner/实现方）

1. **默认源上限**：8（建议）还是 16？取决于近期真实订阅规模。
2. **同 `base_url` 多 source.id**：启动期 warn 即可，还是强制合并（一个节点一个连接）？建议 warn + 文档。
3. **`sources[]` 配置落在哪里**：env JSON（omni 装配器透传）vs `plugin.yaml` settings（Desktop 面板）？多源结构不适合现有扁平 `config_schema`；建议 env `FDE2E_SKILLS_SOURCES_JSON`（面板只留单源兼容）。
4. **host isolation 未来若启用**：同步环是否迁到「gateway 宿主进程」专用调度器（Rust/Node）？本期按 4.4.5 跳过即可。

---

# R5 · GitHub 源摄取限额

## 5.1 摄取侧现状：fde2e-skills-v0 对 GitHub **零调用**

证据（全部为「没有」的反证）：

| 检查 | 结果 |
|---|---|
| `S/apps/server/src` 出站 HTTP 客户端 | **无**：`grep -rn "fetch\b|node:https|node:http|axios|undici"` 仅命中 `node:http` 的 **类型导入**（`S/apps/server/src/index.ts:5`、`S/apps/server/src/modules/agent/index.ts:102`）与 `serve({fetch: app.fetch})`（`S/apps/server/src/index.ts:23`，入站） |
| GitHub API/raw 调用 | **无**：全仓 `api.github.com|raw.githubusercontent` 零命中（排除 node_modules/dist） |
| GitHub 令牌/App 凭据 | **无**：`.env.example` 只有 `SKILLS_NODE_KEY` 等（`S/.env.example:20`）；`S/deploy/docker-compose.yml:33` 只注入节点私钥；无 `GITHUB_*` |
| 现有导入方式 | 本地目录只读 seed：两个源目录 + 合并规则（`S/apps/server/src/lib/import-core.ts:1-30`）；`github` 只是 tag→域名映射（`:59`，用于 tags.domains） |
| 供给面 | `/.well-known/skills/index.json` **不存在**（`S/apps/server/src/app.ts:148-155` 只有 OAuth 占位；`S/apps/server/test/auth-and-ledger.test.ts:196` 只测 mcp 的 well-known），与 proposal「实测 404」一致 |
| 同步面 | 只有对等 pull 供方：`/sync/manifest`、`/sync/bundle/:hash`、`/sync/notify`（`S/apps/server/src/app.ts:139-146`） |
| 锚/草稿基础 | v2 manifest 锚已实现（`S/apps/server/src/lib/tarball.ts:56-72`）；`createSkill` 落库/扫描/发布链路（`S/apps/server/src/lib/skills-repo.ts:189`） |

**结论**：R5 不是给存量调用「加 token」，而是**从零建一个出站 GitHub 客户端**；下述算法与预算即该客户端的设计输入。这也意味着「匿名 or token」没有历史包袱，可以一次定对。

## 5.2 摄取算法与最坏请求数

### 5.2.1 推荐的 repo 型摄取算法（对齐内核先例）

内核已有一个成熟的 GitHub 拉取实现，可直接对照移植（`K/tools/skills_hub_github.py`）：

1. **解析仓库 + 默认分支**：`GET /repos/{owner}/{repo}` → `default_branch`（`:439-442`）。
2. **一次拉全树**：`GET /repos/{owner}/{repo}/git/trees/{ref}?recursive=1`，取 `sha`（钉住 revision）与 `tree[]`（`:443-453`）。
   - `truncated=true` → 放弃该树（内核直接返回 None，`:448-450`）；改为非递归逐子树或 tarball 模式。
3. **技能发现（社区 3 层规则）**：在 tree 上过滤 `**/SKILL.md`，只接受以下前缀之一：
   - 源配置 `path`（显式指定，最高优先）；
   - `skills/`；
   - `.agents/skills/`；
   - `.claude/skills/`。
   內核同款标准基路径：`K/tools/skills_hub_skillssh.py:56`（`_STANDARD_BASE_PATHS`），候选顺序见 `:373-381`；GitHub tap 的「只要一层目录」语义见 `K/tools/skills_hub_github.py:400-428`。
   **tree 模式下该步 0 请求**（这是选 tree API 的核心收益）。
4. **逐文件取内容**：优先 `https://raw.githubusercontent.com/{repo}/{tree_sha}/{path}`（同一 commit 的字节、不消耗 REST 配额），失败回退 `GET /repos/{repo}/contents/{path}?ref={sha}` + `Accept: application/vnd.github.v3.raw`（内核 `:564-587`）。
5. **TOCTOU 防护**：所有文件都钉在 tree `sha` 上（内核 `:288-293` 的注释即此教训）。
6. **本地算 v2 锚**（`path\0content` 排序 + 文件 sha256，`S/apps/server/src/lib/tarball.ts:56-72`）→ `name+hash` diff → draft。

### 5.2.2 最坏请求数（单次 repo 摄取）

定义：`S` = 技能数，`F` = 需下载的文本文件总数（含 SKILL.md 与支持文件），`C` = 类别目录数，`D` = 树中被访问的目录数。所有数字单位为 **REST 请求数**（raw 不计 REST，但仍是出站请求）。

| 路径 | REST 请求数 | raw 请求数 | 说明 |
|---|---|---|---|
| **正常路径**（ref 已知、tree 未截断、raw 可用） | **1**（tree）或 **2**（repo+tree） | **F** | 推荐主路径 |
| 正常路径 + 条件请求未变 | **0**（304 不计配额，需带 Authorization） | 0 | 官方 best practices 明确 |
| raw 不可用（防火墙/DNS/429） | 2 + **F** | 0 | Contents API 逐文件回退（内核 `:583-587`） |
| tree 截断 → 非递归走树 | 2 + **min(D,100)** | F | 每层子树 1 次；设 D 上限（建议 100），超限转 tarball |
| tree 截断 → tarball 模式 | **1**（`GET /repos/{o}/{r}/tarball/{ref}` 重定向） | 1 个归档（codeload） | 大仓首选；归档缓存/限额非 REST 配额（见 5.3 注） |
| 无 tree 的纯 Contents 3 层探测（兜底/老实现） | **4 + C + S + F**（raw 可用时 `4 + C + S`） | F（若用 download_url） | 4 = repo + 3 个标准基路径；C/S 为逐层列目录 |
| 稳态无变化（推荐） | **1~2**/轮/源 | 0 | tree sha 不变即跳过全部文件 |

**示例**（把公式落到规模感）：

- 小源：`S=20, F=120`（20 技能 × 6 文件）→ 正常 **2 REST + 120 raw**；raw 回退 **122 REST**（匿名 60/h 已不可行；PAT 5,000/h 占 2.4%）。
- 中源：`S=100, F=800` → 正常 **2 + 800 raw**；raw 回退 **802 REST**（PAT 16%；匿名 13× 超额）。
- 大源：`S=500, F=5000` → 正常 **2 + 5000 raw**；raw 回退 5002 REST（PAT 100% 一轮打满）→ **必须走 tarball 模式**。
- tree 截断的中大型仓：`D=60` → **62 REST + F raw**；超过 100 目录 → tarball。

**结论**：只要 raw 可用，REST 成本几乎与仓库规模无关（2 次/轮）；真正的风险在「raw 不可用回退」与「tree 截断」。预算与降级必须围绕这两点设计（见 5.4/5.5）。

## 5.3 GitHub 官方限额（原文核对）

> 本轮逐页核对 docs.github.com（2026-11-14 抓取），数字为官方原文。

### 5.3.1 主配额（primary rate limits）

| 身份 | 限额 | 作用域 | 备注 |
|---|---|---|---|
| 匿名 | **60 req/h** | 来源 IP | 同一服务器 IP 上所有匿名调用共享 |
| 已认证用户（含 classic / fine-grained PAT） | **5,000 req/h** | 每用户（跨 PAT/OAuth/App user token 合并） | 与「用户」绑定 |
| GitHub App installation token | **5,000 req/h** 起 | 每 installation | 非 GHEC：超过 20 仓库后 +50/h/仓库、超过 20 org 用户后 +50/h/用户，**上限 12,500/h** |
| GitHub App installation（GHEC） | **15,000 req/h** | 每 installation | Enterprise Cloud |
| OAuth app（client id/secret，公开数据） | **5,000 req/h** | 每 OAuth app | GHEC 15,000/h |
| Actions 内 `GITHUB_TOKEN` | **1,000 req/h** | 每仓库 | GHEC 15,000/h |

### 5.3.2 次级限额（secondary rate limits）

| 规则 | 数值 |
|---|---|
| 并发请求 | **100 concurrent**（REST + GraphQL 共享） |
| REST 端点计点 | **900 points/min**（GET/HEAD/OPTIONS=1 点；POST/PATCH/PUT/DELETE=5 点） |
| GraphQL 计点 | **2,000 points/min** |
| CPU 时间 | **90 s CPU / 60 s 实际时间**（GraphQL 60 s） |
| 内容创建 | **80 次/min** 且 **500 次/h**（部分端点更低；含 Web UI/REST/GraphQL） |
| OAuth token 请求 | **2,000 次/h**（GitHub Apps / OAuth apps） |
| 响应头 | `x-ratelimit-limit/remaining/used/reset`、`retry-after`；**响应头是权威**，`GET /rate_limit` 本身不计主配额但计次级 |
| 重试纪律 | 403/429：有 `retry-after` 按其等待；`x-ratelimit-remaining: 0` 等到 `x-ratelimit-reset`；否则**至少等 1 分钟**并指数退避；**持续请求可能封禁 integration** |

### 5.3.3 Tree API 截断规则

- 递归树（`?recursive=1`）上限：**100,000 entries**，响应最大 **7 MB**。
- 超限时响应 `truncated: true`，且**没有分页**；官方给的替代是「改用非递归方法，一次取一棵子树」（`docs.github.com/en/rest/git/trees`）。
- 内核同款处理：`truncated` 即视为不可用并返回 None（`K/tools/skills_hub_github.py:448-450`），上层改用 Contents/其他路径。

### 5.3.4 条件请求与 raw/archive 的边界

- **条件请求**：带 `Authorization` 的请求返回 **304 不计入主配额**（官方 best practices 原文：「does not count against your primary rate limit」）。→ tree/contents 都用 `If-None-Match` 省配额。
- **raw.githubusercontent.com**：2025-05-08 GitHub changelog 明确把「downloading files from raw.githubusercontent.com」列入**未认证请求限额调整**范围；官方**没有公布**具体数字。第三方实测与 issue 显示其有**独立于 api.github.com 的 per-IP 桶**（历史上约 5,000/h，且会返回 429）。
  → 设计口径：**不要假设 raw 无限**；把 raw 当独立预算，429 视为一等退避信号。
- **tarball/codeload**：同样是独立服务（缓存于 codeload），**不消耗 REST 主配额**；但官方未承诺配额数值，且归档按需生成/缓存（`downloading-source-code-archives` 文档只承诺「generated on request, cached for a while」）。
- **404 纪律**：官方 best practices 明确「反复轮询不存在的资源会浪费配额并可能触发次级限额」→ 摄取侧必须缓存「无 SKILL.md/源空」结论，不得每轮盲探。

## 5.4 预算模型（令牌桶 + 每源预算 + 并发/节流）

### 5.4.1 参数表（建议直接落 S1c/S2）

| 参数 | 建议值 | 依据/说明 |
|---|---|---|
| `GITHUB_TOKEN`（服务级 fine-grained PAT，只读公开仓） | 必配 | 5,000/h；与项目既有 `FDE2E_RELEASES_TOKEN` 运维形态一致 |
| 匿名降级 | 仅当无 `auth_ref` 且当前桶 ≥ 单轮预估 | 60/h 极低；匿名只用于「小仓/排障」，不作为生产主路径 |
| 全局令牌桶 | 容量 **200**、补充 **1 token/s**（3,600/h） | 留 28% 头部给手动/管理操作；低于官方 5,000/h |
| 服务端头校准 | 每次响应更新 `remaining/reset`；`remaining<200` → 暂停到 reset | 以 GitHub 响应头为权威（官方明文） |
| 每源每轮 REST 上限 | **120** | 覆盖正常 2 + 回退 F 的中型仓；超限转 tarball 或标 `too_large` |
| 每源每小时轮次 | **6**（auto）；manual force 也计入桶 | 防手动风暴 |
| 每源文件上限 | 每技能 **200** 文件、单轮 **2,000** 文件、单技能 **10 MB** | 防大仓/归档炸弹；超出标 `too_large` 并进收件箱 |
| 每源目录上限（截断回退） | **100** | D 上限；超出转 tarball |
| REST 并发 | **2**（建议串行） | 官方建议 serial；100 并发是硬上限不是目标 |
| raw 并发 | **4** | 独立桶，保守 |
| 请求节流 | REST 间隔 ≥50 ms（≤20/s，低于 900 points/min）；raw ≤10/s | 次级限额安全区 |
| 条件请求 | tree/contents 全部带 `If-None-Match`，304 免费 | 官方明文 |
| User-Agent | 固定 `fde2e-skills-ingest/<version>` | GitHub 要求有效 UA；缺失会 403 |
| API 版本头 | `X-GitHub-Api-Version: 2022-11-28` + `Accept: application/vnd.github+json` | 官方推荐 |
| 超时 | 连接 10s / 读 30s（tree 30s，raw 15s） | 对齐内核（`:443-444`、`:576-577`） |

### 5.4.2 令牌桶伪代码

```ts
class GitHubBudget {
  private tokens = 200;
  private last = Date.now();
  private remaining: number | null = null; // 来自 x-ratelimit-remaining
  private resetAt: number | null = null;   // 来自 x-ratelimit-reset

  async acquire(cost = 1, perSource: SourceBudget): Promise<void> {
    // 1) 服务端权威校准：remaining 见底 → 等到 reset
    if (this.remaining !== null && this.remaining < 200 && this.resetAt)
      await sleepUntil(this.resetAt);
    // 2) 本地桶：容量 200，1 token/s
    while (true) {
      this.refill();
      if (this.tokens >= cost && perSource.canSpend(cost)) {
        this.tokens -= cost; perSource.spend(cost); return;
      }
      await sleep(50);
    }
  }

  onResponse(headers) { // 每次 GitHub 响应后
    this.remaining = Number(headers['x-ratelimit-remaining'] ?? this.remaining);
    const reset = Number(headers['x-ratelimit-reset'] ?? 0);
    if (reset) this.resetAt = reset * 1000;
  }
}
```

每源预算 `SourceBudget`：`restSpentThisRun ≤ 120`、`runsThisHour ≤ 6`、`filesThisRun ≤ 2000`。

### 5.4.3 预期消耗（稳态 vs 冷启）

| 场景 | 计算 | 结果 |
|---|---|---|
| 稳态，100 源，6h 间隔 | 100/6 ≈ 16.7 轮/h × 2 REST | **~33 REST/h**（PAT 0.7%） |
| 冷启，100 源（正常路径） | 100 × 2 | **200 REST**（PAT 4%）+ 文件 raw |
| 冷启，100 源（raw 全回退，平均 F=300） | 100 × (2+300) = 30,200 | **打满 6 轮 PAT 配额** → 必须分波（桶自动排队） |
| tree 截断，20 源 × D=60 | 20 × 62 = 1,240 | 一轮 25% PAT → 串行排队约 25 分钟（1 token/s） |

**容量结论**：正常路径下 PAT 5,000/h 是**约 25 倍余量**；只有「raw 全回退」或「大量截断仓」才会逼近上限，而这正是「每源 120 上限 + tarball 回退 + 桶排队」要挡住的。

## 5.5 节流/退避/降级矩阵

| 信号 | 判定 | 动作（单源） | 全局动作 |
|---|---|---|---|
| 200 | 成功 | 更新 `onResponse` 头；重置退避 | — |
| 304 | 未变更 | 跳过文件；0 配额 | — |
| 403 + `x-ratelimit-remaining:0` 或 429（主限额） | 配额耗尽 | 标 `rate_limited`，`next_sync_at = reset`（若 reset > now+15m 则标 degraded） | **暂停所有 auto 同步**到 reset；manual force 返回明确错误 |
| 403/429（次级限额，无 remaining=0） | 过快 | 按 `retry-after`（封顶 300s）或 ≥60s + 指数 1→2→4→8s，最多 4 次 | 全局降速（桶补充减半）直到成功 |
| 401 | 凭据失效 | **不静默转匿名**；标 `credential_invalid`，暂停该源并告警 | 若为服务级 PAT → 全局暂停（全部源都会 401） |
| 404 | 资源不存在 | **不重试**；记录「无 SKILL.md/空源」，缓存 TTL ≥1 个 interval | — |
| 422/451（DMCA/私有） | 不可摄取 | 标 `source_unavailable`；不重试 | — |
| 5xx / 网络错误 | 瞬态 | 指数 1→2→4→8→16→30s，最多 4 次 | — |
| tree `truncated:true` | 树不可用 | 若 `D≤100` 非递归走树；否则 tarball 模式；再失败标 `too_large` | — |
| raw 429/不可达 | raw 不可用 | 本轮置 `_raw_unusable`；若预算 ≥ 2F 走 Contents 回退，否则转 tarball | 冷却 raw 10 分钟 |
| 连续 5 轮失败 | 源病态 | `source.degraded=true`（收件箱可见）；退避 1m→2m→4m…上限 interval（对齐 design.md §3） | 不影响其它源 |
| 单轮超预算（>120 REST / >2000 文件） | 源过大 | 中止本轮，保留已算锚的 draft；标 `too_large` 提示改 tarball/收窄 path | — |

失败语义底线：**摄取失败永不碰 published**（draft-only 已在 design.md §4）；失败只影响 `last_error/next_sync_at`，下轮从 DB 状态恢复（对齐 spec「调度状态可恢复」）。

## 5.6 一页决策：GitHub App 要不要？

### 建议

**本期（skills-source-subscription）不引入 GitHub App。** 采用三层凭据：

1. **服务级 fine-grained PAT**（`GITHUB_TOKEN`，仅公开仓只读）—— 默认出口，5,000 req/h；
2. **per-source `auth_ref`**（源自己的令牌引用，仅存 secret 引用）—— 私有/合作源；
3. **匿名** —— 仅「无 auth_ref 且当轮预估 ≤ 桶余量」时，用于排障/小仓；不作为生产主路径。

### 理由

1. **配额不是瓶颈**：正常路径 2 REST/源/轮；100 源 6h 间隔 ≈33 req/h，冷启 200 req——5,000/h 有 25 倍余量。App 的价值（12,500/h）在本期规模用不上。
2. **本期 Non-Goals 不含私有源规模化**：`auth_ref` 已覆盖少量私有源；引入 App 需要 org 管理员注册、私钥托管、installation id、JWT 签发与 1h 轮换，运维面明显大于收益。
3. **与既有运维形态一致**：发布的跨仓出口已是 fine-grained PAT（`FDE2E_RELEASES_TOKEN`），复用同一套 secret 管理心智，不新增第二套机器身份体系。
4. **失败面更简单**：PAT 401 → 明确 `credential_invalid` 告警；App 失败面多一层（JWT 时钟偏移/私钥轮换/installation 撤销），排障成本高。
5. **内核先例可平移**：若未来转 App，Hermes 内核已有完整实现（`GITHUB_APP_ID` / `GITHUB_APP_PRIVATE_KEY_PATH` / `GITHUB_APP_INSTALLATION_ID` + JWT→installation token，token 缓存 ~58 分钟；`K/tools/skills_hub_github.py:144-172`），迁移路径明确。

### 升级为 App 的触发条件（任一满足）

- 私有仓库成为**产品化订阅能力**（多租户、每租户自己的私有源）；
- 需要**每租户配额/审计隔离**，或不允许服务访问与个人账号绑定的凭据；
- 持续 REST 消耗 > **3,000/h**（PAT 60%），或单波冷启 > **30 源**且频繁 raw 回退；
- 合规要求机器身份自动轮换、无人工 PAT 续期。

### 若升级 App（预留参数）

| 项 | 值 |
|---|---|
| 环境变量 | `GITHUB_APP_ID`、`GITHUB_APP_PRIVATE_KEY_PATH`（PEM 文件，600）、`GITHUB_APP_INSTALLATION_ID` |
| Token 生命周期 | JWT（iat-60s，exp+10m）→ `POST /app/installations/{id}/access_tokens` → 缓存 **55 分钟** |
| 配额 | 5,000/h 起，按仓库/org 用户规模递增，非 GHEC 上限 12,500/h |
| 桶参数 | 同 5.4.1（容量 200、1 token/s），仅把校准头/401 处理换到 installation token |
| 降级 | App 签名失败/token 获取失败 → **不转匿名**，标 `credential_invalid`，暂停该节点全部源并告警 |

### 失败降级行为（两方案共用）

- 配额耗尽：全局暂停 auto；`next_sync_at` 落到 `x-ratelimit-reset`；恢复后按 interval 续跑；不产生 draft 洪峰（同内容 hash 幂等）。
- 凭据失效：**不静默匿名**（静默匿名会以 60/h 的共享 IP 桶把「凭据坏了」伪装成「源很慢」，且拖累其它源）；标 degraded 并在收件箱可见。
- 单源失败：只写该源 `last_error`，其它源照常（spec「单源故障隔离」）。
- 树过大/文件过多：转 tarball 或标 `too_large`，提示 admin 收窄 `path`；已有 draft 保留。
- 任何失败都不改变 published（draft-only），符合 change 的 Non-Goals。

## 5.7 R5 未决问题

1. **`GITHUB_TOKEN` 的归属**：服务专用 fine-grained PAT（建议，仅公开仓 read）还是复用发布 PAT？复用会扩大爆炸半径，建议单独发一个、权限最小化。
2. **raw 桶的真实数值**：官方未公布；上线后以 429 实测为准，把 `raw` 冷却时间做成可配（默认 10 分钟）。
3. **tarball 模式的解压安全**：需与 V3（zip/tar 炸弹）同一套守卫（文件数/总大小/路径穿越）；建议复用 `S/apps/server/src/lib/tarball.ts` 的校验思路。
4. **是否把 `skills.sh` 作为第四类源**：其索引/详情页抓取不经过 GitHub API（`K/tools/skills_hub_skillssh.py` 有 sitemap/详情页路径），预算模型不同；本期 proposal 的 kind 已列 `skills-sh`，建议 S3 再补专项。
5. **多源判重与 GitHub 配额的关系**：同一 repository 被多个源引用时，应按 `(repo, ref)` 复用 tree 缓存（内核 `_tree_cache` 先例 `K/tools/skills_hub_github.py:430-454`），避免重复扣配额——建议写进 S2。

---

# 附录 A · 证据索引（关键 path:line）

## R4

- `P/plugins/fde2e_skills/sync_loop.py:56-65` 常量（首轮 60s、兜底 60s、notify hold 60s、最小间隔 1s）
- `P/plugins/fde2e_skills/sync_loop.py:67-105` 进程级注册表（`threading` 属性）＋模块级别名
- `P/plugins/fde2e_skills/sync_loop.py:263-322` notify 环与 pacing
- `P/plugins/fde2e_skills/sync_loop.py:346-365` 主环；`:368-418` 单飞启动；`:421-443` 停止
- `P/plugins/fde2e_skills/__init__.py:308-317` register 内启动同步（异常隔离）
- `P/plugins/fde2e_skills/install.py:19,276-283` 原子安装
- `P/plugins/fde2e_skills/test_sync_loop.py:425-440,475-498,501-520` 风暴/多副本/节流回归
- `P/docs/DECISIONS.md:207-225` D17 事故与裁决
- `M/openspec/changes/archive/2026-11-04-hermes-idle-cpu-and-gateway-watchdog/proposal.md:9-32` 事故实测表
- `K/gateway/run_adapters.py:1083-1089` 每 profile `discover_plugins()`
- `K/hermes_cli/plugins.py:1663-1684` 按 home 缓存的 plugin manager
- `K/hermes_cli/plugins_loader.py:156-170,700-710,719-760` 模块命名空间/隔离
- `K/hermes_cli/plugin_isolation.py:94-104` isolation 默认 in_process；`HOST_PROCESS_ENV` 见 `:89-92`
- `K/agent/memory_provider.py:21-33` `spawn_context_thread`
- `K/tools/skills_sync.py:1-10` 一次性 CLI（无后台线程）
- `K/tools/skills_hub_search.py:176-192` 有界 fan-out（`min(N,8)`）
- `O/scripts/agents/setup_profiles.py:141-150,309-320,670-680,772-808` 每 profile 插件副本/共享 external 根
- `S/apps/server/src/modules/sync/index.ts:86-111` notify hold/轮询
- `S/apps/server/src/lib/context.ts:54-55` hold 25s、poll 1s

## R5

- `S/apps/server/src/lib/import-core.ts:1-30` 本地 seed 导入；`:59` github 仅 tag 映射
- `S/apps/server/src/index.ts:5,23` 仅入站 `serve()`
- `S/apps/server/src/app.ts:139-155` 只有 sync/mcp 挂载与 OAuth well-known（无 skills well-known）
- `S/apps/server/src/lib/tarball.ts:56-72` v2 锚算法
- `S/apps/server/src/lib/skills-repo.ts:189` `createSkill`；`:716` `manifestEntries`
- `S/.env.example:20` 无 GitHub 变量；`S/deploy/docker-compose.yml:33` 仅节点私钥
- `K/tools/skills_hub_github.py:66-172` auth 链（PAT→gh→App→匿名）；`:194-202` tree 成员/符号链接；`:400-428` tap 列目录；`:430-454` tree 缓存/截断；`:456-522` 重试/退避/401；`:556-587` raw 优先+Contents 回退
- `K/tools/skills_hub_skillssh.py:56,373-381` 标准基路径（3 层规则）
- `K/tools/skills_hub_search.py:176-192` 有界并发先例

# 附录 B · 原始资料链接（官方）

- GitHub REST 主/次级限额与重试头：https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api
- REST best practices（304 免配额、serial 建议、404 纪律）：https://docs.github.com/en/rest/using-the-rest-api/best-practices-for-using-the-rest-api
- Git trees API（100,000 条目/7 MB、`truncated` 无语义分页）：https://docs.github.com/en/rest/git/trees
- 源码归档下载（按需生成/缓存；不承诺配额）：https://docs.github.com/en/repositories/working-with-files/using-files/downloading-source-code-archives
- 2025-05-08 未认证限额调整（含 raw 下载；未公布数字）：https://github.blog/changelog/2025-05-08-updated-rate-limits-for-unauthenticated-requests/
- 间接佐证（raw 独立桶、会 429）：https://github.com/actions/toolkit/issues/1801 、https://github.com/web-infra-dev/rspack/pull/14730

# 附录 C · 本地线程 RSS 测量（原始输出）

```
$ python3 - <<'PY'   # macOS arm64, Python 3 (stdlib only), threads wait on Event
threads=8  rss_kb=20320 delta_kb=320
threads=16 rss_kb=20592 delta_kb=592
threads=32 rss_kb=21216 delta_kb=1216
baseline_kb 20000
```

测量口径：`ps -o rss= -p <pid>`；线程目标函数仅 `Event.wait(5)`；每档创建后 300ms 读数。结论：空闲线程 ≈19~38 KB RSS；8 MB/线程是虚拟栈上限，不应作为预算口径。

---

## 附：与 change 任务的落点对照

| 任务 | 本报告给出的实现输入 |
|---|---|
| R4 | 注册表按 `source.id` 分槽；2N+2 线程上限；N≤8/硬 16；并发闸 2；hold 失效降级；isolation=host 守卫；`TestMultiProfileSingleton` 扩成 N 源 |
| R5 | tree API + raw（钉 SHA）主路径；总量/文件/目录上限；令牌桶参数；退避矩阵；PAT 决策与 App 升级触发条件；tarball 回退 |
| C2（消费端多源） | 4.4 伪代码 + 4.5 预算 + 4.6 验收断言可直接落 `sync_loop.py` |
| S1c（调度器）/S2（GitHub 摄取核） | 5.4 参数 + 5.5 矩阵 + 5.2 请求预算可直接落 `fde2e-skills-v0` |
