# private-device-services Specification

## Purpose

在同账号、同分组的已绑定设备之间提供授权的本地服务注册、异步执行、签名公证和制品传输。命令、密钥与凭据留在提供端，Hive 负责授权、任务状态、审计和传输计量。

## Requirements

### Requirement: 绑定与撤销设备

Hive MUST 使用账号身份、作用域与设备持有的独立凭据校验设备请求。服务的可见范围 MUST 受所属账号、分组与授权约束；撤销设备后 MUST 停止新的调度、执行授权和结果访问。

#### Scenario: 另一台授权设备调用

- **GIVEN** 提供方设备已绑定且已注册 default 组服务
- **WHEN** 具有调用权限的已绑定设备查询目录
- **THEN** 能取得服务名、预设和可用状态，得不到本地命令、密钥或设备凭据

#### Scenario: 拒绝无权限调用

- **WHEN** 已撤销设备、其它租户或无授权设备请求调用或领取结果
- **THEN** 请求被拒绝且不投递任务

### Requirement: 内部服务的本地执行契约

CLI MUST 支持 `hive service add xxxx --group=default "node my-server.js"`、服务列表、停用与恢复在线。提供方只执行本地明确登记的程序。调用端 MUST 能将 `hive service use xxxx --some --params` 的参数按原始 argv 顺序传递，禁止拼接为 shell 命令。Hive MUST 对持久化的参数密文加密，且不得将参数写入审计摘要。

#### Scenario: 设备重新上线

- **WHEN** 提供端重启并加载已登记服务
- **THEN** 客户端可再次调用，取消注册的服务不可被旧配置复活

#### Scenario: 参数保持为独立 argv

- **WHEN** 调用方传入包含空格、分号或 `$()` 字样的单个参数
- **THEN** 提供端执行时它仍是一个原样 argv 元素，不经过 shell 展开，数据库中只存加密参数

### Requirement: 可追踪的异步受理和结果

服务 MUST 在校验输入且提供方持久受理后返回任务 ID，允许调用方离线。CLI MUST 等待提供方确认已持久保存上传输入后再以成功状态返回任务 ID；超时 MUST 返回可查询的任务 ID 与尚未受理状态。任务状态、结果摘要 MUST 可查询。Hive MUST 在传输开始前事务性记录调用和领取计量，包含传输方式及字节计数，不包含价格。WebSocket 中继字节数由 Hive 直接观察；P2P 字节数由双方设备对同一长度和 SHA-256 的完成报告共同确认，因为 Hive 不接收直连制品内容。

#### Scenario: 长时间公证

- **WHEN** 提供方已接收制品且调用方选择异步
- **THEN** 命令在公证得出结论前退出，提供方独立继续并公布终态，获授权的后续进程可取回结果

#### Scenario: 本机命令完成开发者自有操作

- **WHEN** 开发者把本机 `gh` CLI 登记为服务并调用 `service use` 传入仓库操作参数
- **THEN** 只有提供方设备执行本地 `gh` 命令，Hive 仅负责授权调用、异步状态和结果传输；GitHub workflow/callback 由本地服务命令自行完成

#### Scenario: 不需要制品的命令调用

- **WHEN** 调用方以参数调用一个无输入制品的自定义命令服务
- **THEN** 提供方以配置 argv 加调用 argv 原样执行，不追加虚构文件路径参数，并将 stdout 作为可领取结果；Hive 只记录 0 bytes 与空内容摘要

#### Scenario: 使用服务默认参数调用

- **WHEN** 调用方对无输入自定义服务不传额外 argv
- **THEN** 提供方只执行本机登记的 argv，不拒绝调用或追加输入文件路径，并将 stdout 作为可领取结果

#### Scenario: 自定义命令结果可恢复且不会被不明重放

- **WHEN** 提供方完成本地自定义命令并在报告成功前断开
- **THEN** 提供方以权限受限的本地结果文件恢复任务，不再次运行命令；若断开时没有可验证的完成结果，任务以可查询失败终结，调用方可明确选择创建新任务

#### Scenario: 授权设备接续领取异步结果

- **GIVEN** 设备 A 创建服务任务，设备 B 属于同账号与同服务组且在该服务授权列表内
- **WHEN** 设备 B 使用任务 ID 查询状态并领取结果
- **THEN** Hive 返回该任务状态并允许 B 建立单独授权的下载传输，提供端只发送已经完成的结果，不重新执行任务

#### Scenario: 非授权设备不能接续领取

- **GIVEN** 设备 C 不在服务授权范围内
- **WHEN** C 查询任务状态、申请下载或建立下载传输
- **THEN** Hive 拒绝请求且不泄露任务状态或产物

#### Scenario: 提供端结果持久化后报告连接断开

- **WHEN** 提供端已将命令结果和对应任务、服务、输入及输出摘要持久化，但 Hive 尚未确认成功报告
- **THEN** 提供端重连后校验本地结果与任务事件完全匹配，再报告已有结果且不重新运行命令；结果或摘要不匹配时拒绝发布

#### Scenario: 命令后代进程不能继续修改已完成结果

- **WHEN** 登记命令退出、超时、被撤销或超过输出上限
- **THEN** 提供端使用该平台支持的进程隔离机制终止命令进程树，确认输出稳定后才允许持久化和报告成功

#### Scenario: 传输失败

- **WHEN** 输入截断、长度或 SHA-256 不符，或者协商超时且中继不可用
- **THEN** 提供端不执行程序，调用端得到可读失败，未完成任务有过期边界

### Requirement: 设备优先直传和自动回退

上传和领取文件 MUST 先尝试基于 Hive 信令的 WebRTC 有序可靠数据通道，无法连接时自动改用同一授权会话、同一 transfer ID 的 WebSocket 中继。P2P 失败状态只能在允许的回退窗口内被 WS 重连消费，普通完整性失败、过期或权限失败不得被重置为可重试传输。

WebSocket 中继 MUST 在空闲超时或达到总时长上限时关闭连接并将传输标记为失败。中继 MUST 限制同时连接数和非末尾小数据帧，且不得对每个数据帧各执行一次数据库授权查询。授权变更仍须在有界时间内被发现。

#### Scenario: P2P 失败后回退到同一传输的 WebSocket

- **GIVEN** 未完成 transfer 的 P2P 协商以受控 P2P fallback reason 结束
- **WHEN** 同一授权设备以同一 transfer ID 请求 WebSocket 传输
- **THEN** Hive 允许建立中继、清除回退状态并继续校验长度和 SHA-256

#### Scenario: 两条路径一致

- **WHEN** 先在可直连网络，后在无法建立数据通道的网络传输相同制品
- **THEN** 首次仅走直连，第二次自动中继，两次都验证字节数和摘要，传输重试不重复运行任务

#### Scenario: 直连失败自动回退

- **WHEN** 两端 ICE / DataChannel 未能在协商时限内建立，或直连期间连接中断
- **THEN** Hive 只转发 offer/answer/ICE 信令，不收到直连制品内容；客户端收到回退信号后用同一传输 ID 经 WebSocket 分块重试，只有完整校验成功才允许提供端受理

#### Scenario: 普通失败不能伪装成回退

- **WHEN** transfer 因完整性错误、未知权限、过期或已完成而结束
- **THEN** 同一 transfer ID 的 WebSocket 请求仍被拒绝，不得重新打开传输

#### Scenario: WebSocket 中继空闲超时

- **GIVEN** 两端已建立 WS 中继
- **WHEN** 一端在空闲期限内没有发送数据
- **THEN** Hive 关闭该传输并释放连接资源，客户端可按普通失败处理

#### Scenario: WebSocket 中继达到总时长上限

- **GIVEN** WS 中继持续运行
- **WHEN** 传输达到配置的最大运行时长
- **THEN** Hive 关闭中继并释放连接资源

#### Scenario: 中继连接额度已满

- **GIVEN** 同一账号已达到并发传输连接上限
- **WHEN** 该账号再建立 WS 或 P2P 传输连接
- **THEN** Hive 在升级 WebSocket 前拒绝请求并返回可重试的限流错误

#### Scenario: 非末尾小帧被拒绝

- **WHEN** WS 中继收到小于最小帧大小、且不是文件剩余字节的二进制帧
- **THEN** Hive 结束该传输并记录无效帧

### Requirement: 设备托管密钥与标准签名预设

提供端 MUST 支持引用 Apple 钥匙串签名身份与公证凭据、生成与托管 Android 签名库、按本地选定身份执行签名验证。公证 MUST 持久记录提交标识并可继续查询。密钥材料与口令 MUST NOT 进入 Hive API、审计、调用参数或结果。

#### Scenario: Android 发布包

- **WHEN** 调用方将 APK 交给 Android 签名预设
- **THEN** 提供端使用登记的签名库签名、验证并输出可领取的 APK，验签失败时不得发布产物

#### Scenario: Apple 公证

- **WHEN** Apple 返回待处理、通过或拒绝
- **THEN** 提供端按本机持久化的提交标识跟进，待处理期间超时或提供端断开不会丢失提交状态；只有通过并验证后才能发布成功，拒绝或工具失败会返回明确失败

### Requirement: 提供端签名密钥公开元数据清单

Hive 必须（MUST）提供按账号与分组隔离的提供端签名身份清单。清单包含公开元数据及托管模式，包括密钥类型、证书指纹、提供设备、有效期和生命周期状态。密钥材料不得进入普通元数据接口、审计记录或日志。启用 `hive_encrypted` 时，受口令保护的 PKCS#12 密钥库与解锁口令可通过专用托管接口进入 Hive，并必须以 AES-256-GCM 和绑定账号、分组、key ID、类型及指纹的 AAD 加密持久化，仅同账号同组持 `services:manage` 的设备可审计拉取。

#### Scenario: 列出提供端签名密钥

- **GIVEN** 提供端已登记 Android 和 Apple 签名身份
- **WHEN** 同账号、同分组且已授权的管理员查看密钥清单
- **THEN** Hive 返回身份元数据、托管模式和状态，普通清单不返回密钥材料、口令、公证凭据或本地路径

#### Scenario: 隔离不同账号与分组的密钥清单

- **WHEN** 另一账号或无权访问该分组的设备请求密钥记录
- **THEN** Hive 拒绝请求且不泄露 key ID 是否存在

### Requirement: 提供端本地密钥材料和服务绑定

签名密钥材料必须（MUST）保存在提供端的受保护目录，或以 `hive_encrypted` 模式加密托管在 Hive。Apple 身份必须解析到提供端 macOS 钥匙串，或从托管 PKCS#12 导入该钥匙串；Android 密钥库必须保存在提供端受保护目录。签名服务必须引用活动 key ID，并在签名前验证本地身份与 Hive 登记指纹一致。托管密钥可由同账号同组的新提供端拉取并绑定到签名服务，服务提供端与密钥最初登记设备可不同。

#### Scenario: 新提供端使用托管密钥

- **GIVEN** 同组密钥已在 Hive 加密托管
- **WHEN** 新提供端执行 `hive service key pull <key-id>` 并使用该 key ID 注册签名服务
- **THEN** Hive 验证账号与分组关联，允许服务提供端与密钥登记设备不同；CLI 在本地复核原始 PKCS#12 摘要、证书指纹与有效期后才安装材料

#### Scenario: 登记本地 Apple 身份

- **WHEN** 提供端登记已安装的 Apple 签名身份和本地公证 profile
- **THEN** Hive 只保存公开证书指纹和 profile 已配置状态，身份和公证凭据留在提供端钥匙串

#### Scenario: 生成或导入 Android 密钥库

- **WHEN** 提供端生成新密钥或导入已有密钥库
- **THEN** 密钥库和解锁口令保存在权限受限的本地目录，并默认使用 `hive_encrypted` 托管，或由 `--local-only` 选择仅本地模式；签名服务绑定返回的 key ID

#### Scenario: 拒绝不匹配或不可用的密钥

- **WHEN** 本地密钥缺失、指纹与登记记录不一致、密钥已撤销或证书已过期
- **THEN** 提供端拒绝签名，报告终态签名失败，且不发布签名产物

### Requirement: 签名密钥轮换与撤销

轮换必须（MUST）创建新的密钥版本，并显式更新签名服务引用。被替换的密钥版本必须保留并可检查，直到管理员撤销。撤销必须阻止该密钥被新任务使用，并产生不记录密钥材料的审计事件。Android 密钥轮换不得静默破坏现有应用的签名 lineage。

#### Scenario: 轮换 Android 发布密钥

- **WHEN** 管理员轮换已有 Android 应用的签名密钥
- **THEN** Hive 要求明确提供兼容 signing lineage，或明确声明新应用包身份后才允许新密钥用于该服务

#### Scenario: 首次建立 Android signing lineage

- **GIVEN** 服务尚无已登记的 Android lineage 历史
- **WHEN** 管理员以 lineage 方式将当前密钥轮换到新密钥
- **THEN** lineage 必须从当前已绑定密钥开始，历史 key ID 列表只包含该当前密钥，并且新密钥作为 lineage 的下一版本

#### Scenario: 延续 Android signing lineage

- **GIVEN** 服务已有 Android lineage 根密钥和完整历史 key ID 列表
- **WHEN** 管理员继续轮换密钥
- **THEN** 新请求必须保留此前全部历史 key ID，按原顺序追加当前密钥；历史密钥须保持有效且属于同一提供端，或已启用 `hive_encrypted` 托管

#### Scenario: 有未完成任务时拒绝轮换

- **GIVEN** 签名服务存在尚未完成的任务
- **WHEN** 管理员尝试轮换服务密钥
- **THEN** Hive 拒绝轮换并指出需要先完成或取消任务，保留原有服务密钥绑定

#### Scenario: 撤销签名密钥

- **WHEN** 管理员撤销密钥
- **THEN** Hive 拒绝新任务使用该密钥，审计只记录 key ID 和公开元数据，本地密钥材料留给管理员按组织流程清理；撤销时同步清除托管密文

#### Scenario: 拒绝撤销活动服务引用的密钥

- **GIVEN** 密钥仍被活动签名服务或其 Android lineage 历史引用
- **WHEN** 管理员尝试撤销该密钥
- **THEN** Hive 拒绝撤销并保持密钥状态不变

### Requirement: 服务授权必须显式列出调用设备

服务注册 MUST 显式提供至少一个允许调用设备。空的 `allowedDevices` 不得代表同组所有设备可调用。提供端设备自身仍可管理和执行服务，但其他设备只有出现在 allow-list 中才可发现、创建任务、查询任务或领取结果。

#### Scenario: command 服务缺少 allow-list

- **WHEN** 注册 command 服务时没有提供允许调用设备
- **THEN** Hive 拒绝注册并要求明确的设备授权列表

#### Scenario: 同组但未授权设备调用 command 服务

- **GIVEN** command 服务只允许设备 A
- **WHEN** 同组设备 B 尝试发现、创建任务或领取结果
- **THEN** Hive 拒绝请求且不泄露任务或服务状态

### Requirement: Android 签名服务绑定包身份，轮换时必须更换包名

注册 Android 签名服务时 MUST 显式指定应用包名，Hive MUST 将其保存在服务元数据中。Android `new-package` 轮换 MUST 提交目标新包名。Hive MUST 与服务端保存的当前包名比较并拒绝相同值，避免清空 signing lineage 却继续签同一应用。

#### Scenario: Android 签名服务注册必须有包名

- **WHEN** 注册 android-sign 服务时未指定 `--package-id`
- **THEN** CLI 或 Hive 拒绝注册，并提示必须绑定 APK 应用身份

#### Scenario: 相同包名的新包轮换

- **GIVEN** Android 服务在 Hive 中已绑定应用包名 `org.example.app`
- **WHEN** 管理员以 `new-package` 方式再次指定 `org.example.app`
- **THEN** Hive 以服务端保存的包名为准拒绝轮换，并保留原 signing lineage 和服务密钥绑定

#### Scenario: 不同包名的新包轮换

- **GIVEN** Android 服务已有旧包名
- **WHEN** 管理员指定不同的新包名
- **THEN** Hive 接受新包身份，清除旧 lineage 引用，提供端只允许新包名 APK 使用新密钥

### Requirement: 签名轮换的服务端与提供端状态必须一致

签名轮换 MUST 在 Hive 已提交但 CLI 未收到响应时保持本地服务停用，直到 CLI 查询并确认 Hive 当前 key ID、Android 包身份和 lineage 与本地定义一致。回滚请求 MUST 提交服务端要求的完整前置条件，失败时 MUST 保留可恢复的 pending 状态并给出人工恢复指引。

#### Scenario: 轮换 API 超时但 Hive 已提交

- **GIVEN** Hive 已将服务切换至新 key ID，CLI 未收到成功响应
- **WHEN** CLI 恢复连接并读取服务端状态
- **THEN** CLI 对账服务端 key ID、包名与 lineage，匹配后才解除本地 pending

#### Scenario: 本地保存新定义失败

- **WHEN** Hive 已提交轮换，但 CLI 写入本地定义失败且服务端回滚失败
- **THEN** 本地定义保留 pending 并阻止签名任务执行，不得恢复成未经核实的旧状态

### Requirement: Android 输出必须对应活动服务签名身份

Android 签名任务完成后，提供端 MUST 检查输出 APK 的实际签名证书指纹等于 Hive 中服务绑定的活动 key 指纹。lineage 历史密钥的有效期 MUST 与当前用于签名的活动密钥分开判断；历史证书可用于验证 lineage 连续性，但不得用于新的签名。

#### Scenario: 非 lineage 输出签名身份一致

- **GIVEN** Android 服务绑定了有效 key ID 和 SHA-256 指纹
- **WHEN** 提供端签名并验证输出 APK
- **THEN** 输出 signer 指纹须与该 key ID 的 Hive 指纹一致后才允许发布

#### Scenario: 输出由错误证书签名

- **WHEN** apksigner 成功退出但输出 APK 的 signer 指纹与服务绑定 key 不同
- **THEN** 提供端报告终态签名失败并删除或隔离产物

#### Scenario: 已过期历史证书仍出现在有效 lineage

- **GIVEN** 当前签名密钥有效，lineage 历史只用于证明升级链
- **WHEN** 历史证书的 notAfter 已过去但证书指纹和 lineage 验证仍通过
- **THEN** Hive 允许使用当前有效密钥签名，且仍拒绝任何已撤销或身份不匹配的历史密钥

### Requirement: 设备凭据、任务与传输必须有生命周期边界

设备凭据 MUST 支持有时限的轮换，且服务端 MUST 安全验证活动凭据与过渡凭据。任务过期后 MUST 不得创建或领取新的 transfer。过期任务和关联 transfer MUST 在有界批处理中清理，提供端 MUST 清理超过保留期的临时任务输入、输出、manifest 和恢复状态。

#### Scenario: 轮换设备凭据

- **GIVEN** 设备使用未过期的当前凭据
- **WHEN** 管理员轮换凭据
- **THEN** 新凭据立即可用，旧凭据仅在短暂过渡期可用并随后失效

#### Scenario: 设备凭据轮换响应丢失后安全重试

- **GIVEN** CLI 已把同一随机幂等键安全写入本机设备文件，Hive 已提交轮换但响应未到达
- **WHEN** CLI 使用相同幂等键重试
- **THEN** Hive 返回同一新凭据并避免重复审计；不同幂等键不能在旧凭据过渡期内覆盖正在恢复的轮换

#### Scenario: 已过期任务不得创建下载

- **GIVEN** job 的 expiresAt 已过去但尚未清理
- **WHEN** 调用设备申请结果或建立 transfer
- **THEN** Hive 拒绝新 transfer 且不泄露制品内容

#### Scenario: 服务端和提供端清理过期数据

- **GIVEN** job/transfer 或提供端任务文件超过保留期限
- **WHEN** 周期或下一次服务维护触发清理
- **THEN** 服务端按有界批次清理 job 并级联删除 transfer，提供端只处理受保护目录中名称符合任务 ID 规则的文件；过期普通文件被删除，同名符号链接仅 unlink 且绝不跟随

### Requirement: 服务任务输入格式与本地文件路径必须受约束

每个服务预设 MUST 声明一致的输入格式契约。CLI 接收、持久化和提供端执行的格式必须相同。所有由 API job ID 构造的文件路径 MUST 使用统一严格 ID 校验，拒绝路径分隔符、符号链接和非普通文件。相对本地命令 MUST 在注册服务时记录的工作目录下运行。

#### Scenario: tar 输入契约一致

- **WHEN** command 服务以 tar 格式提交输入
- **THEN** API、传输、提供端输入校验和本地命令都将其作为 tar 输入处理，签名预设拒绝不适用格式

#### Scenario: 非法任务 ID 不得拼接为路径

- **WHEN** 服务事件携带包含路径分隔符或不符合 UUID 规则的 job ID
- **THEN** 提供端拒绝事件，不访问或创建服务任务目录之外的路径

#### Scenario: 相对命令在登记目录运行

- **GIVEN** 服务定义中包含相对可执行文件或相对脚本路径
- **WHEN** 提供端从不同 shell 工作目录启动 `service serve`
- **THEN** 命令仍在注册时记录的服务工作目录中执行

### Requirement: 服务处理容量与跨实例投递必须有界且可靠

提供端 MUST 使用有界 worker 处理 job 与下载事件，下载事件不得在唯一事件读取循环中同步等待文件传输。提供端恢复连接及服务端定期扫描 MUST 能补投尚未完成的授权下载事件。provider、transfer、lease token 和任务 controller 状态 MUST 在对应生命周期结束后移除并有总量上限。设备撤销 MUST 与 listen/transfer 注册串行，撤销完成后不得留下新的活跃授权连接。

#### Scenario: 下载传输不阻塞任务事件

- **WHEN** 提供端正在传输较大的下载结果，同时收到新 job 事件
- **THEN** 新 job 会被有界 worker 及时处理，不等待当前下载循环完成

#### Scenario: 不同 API 实例间补投下载

- **GIVEN** fetch 请求命中实例 A，提供端 listen 连接位于实例 B
- **WHEN** 实时事件不能跨实例到达
- **THEN** 实例 B 的有限间隔 pending-download 扫描会将授权下载投递给提供端

#### Scenario: 设备撤销与连接建立并发

- **WHEN** 设备撤销与 provider listen 或 transfer pair 建立同时发生
- **THEN** 撤销完成后连接不可保持活动，之后的请求被拒绝

#### Scenario: TURN 中继创建与撤销并发

- **WHEN** TURN 分配正在登记受跟踪的中继 socket，账号撤销同时尝试关闭该中继
- **THEN** 撤销关闭操作会等待登记完成，再关闭并移除资源，不产生数据竞争或遗留分配

#### Scenario: 长时间运行不会累积过期 hub 状态

- **WHEN** provider 断连、transfer 结束、lease 到期或 job 终态
- **THEN** 对应 hub/controller/lease 索引在有界时间内移除且有总量上限

### Requirement: 服务调用和领取支持速率限制与幂等请求

job create 与 fetch MUST 使用账户和设备维度的有界速率限制。调用端可提交幂等键；相同调用方与幂等键的重试 MUST 返回已有 job 或 transfer，不得重复执行命令或生成重复收费计量事件。服务授权和 requester/account/group 的关联 MUST 由数据库约束或等效事务验证维护。

#### Scenario: 创建任务超出速率

- **WHEN** 设备在账户限额窗口内创建过多 job
- **THEN** Hive 返回 429 和 retry-after 提示，不创建额外 job

#### Scenario: 创建任务请求安全重试

- **GIVEN** 同一调用设备和幂等键已创建一个 job
- **WHEN** 客户端因超时使用同一幂等键重试
- **THEN** Hive 返回已存在 job，不重复执行或计量

#### Scenario: 数据库拒绝跨账号 requester

- **WHEN** 写入引用其他账号、分组或 provider 的 requester/service/key 关联
- **THEN** 事务被数据库完整性约束拒绝

### Requirement: 提供端单任务失败不得中断同机并发任务

提供端 `hive service serve` 在并发执行多个任务时，单个任务的执行失败、校验失败或签名拒绝 MUST 仅影响该任务本身，不得取消提供端监听连接或中止同机其他正在运行的任务和下载。

#### Scenario: 并发任务中一个任务失败不影响另一个任务完成

- **GIVEN** 提供端同时运行两个自定义命令任务 A 与 B
- **WHEN** 任务 A 以非零状态退出并上报失败
- **THEN** 提供端保持监听连接不中断，任务 B 继续执行并正常上报成功结果

### Requirement: 传输配对必须隔离协议模式并原子发布执行租约

Hive 服务端传输配对 MUST 将 `p2p` 与 `ws` 按独立通道隔离，不得在回退窗口期内把不同传输模式的双端误配到同一会话。上传传输在解除调用端配对等待前 MUST 已原子发布提供端执行租约哈希，确保整个中继或信令提交阶段都受执行租约约束。下载方向的 P2P 可恢复失败竞态 MUST 与上传方向一致地免于被误判为终态失败，且 P2P 信令协程在会话结束时 MUST 及时退出。

#### Scenario: 调用端先连入上传传输仍强制校验执行租约

- **GIVEN** 调用端先建立上传传输连接并等待提供端，提供端随后携带有效执行租约连入
- **WHEN** 传输完成提交或传输中途租约失效
- **THEN** 服务端在配对唤醒前已记录提供端租约哈希，租约失效时拒绝提交而非跳过租约检查

#### Scenario: 回退切换窗口不会将 P2P 与 WS 误配

- **GIVEN** 某未完成 transfer 刚进入可恢复 P2P 回退状态
- **WHEN** 一端已以 `transport=ws` 重连，另一端仍有迟到的 `transport=p2p` 请求到达
- **THEN** 服务端不会把两端配对到同一传输对，也不会在双端同模式配对前提前放行失效的 `p2p` 连接

#### Scenario: 下载方向可恢复 P2P 失败不被误杀

- **GIVEN** 已完成任务的下载 transfer 处于可恢复 P2P 失败回退窗口
- **WHEN** 服务端在信令循环中检查到该可恢复状态
- **THEN** 服务端直接退出信令循环以便双端回退 WS，不把该下载传输标记为 `unavailable` 终态错误

### Requirement: 签名轮换 pending 状态必须可通过重试命令自愈核销

当本地服务定义因网络中断或落盘失败停留在 `signingKeyRotationPending=true` 时，提供端执行器 MUST 继续拒绝签名任务，但重新执行 `hive service key rotate` MUST 能够读取该本地定义并与 Hive 远端服务绑定状态对账，在确认远端与本地目标一致后解除 pending 状态。

#### Scenario: 轮换中断后重跑 rotate 自动核销 pending

- **GIVEN** Hive 已将服务绑定到新密钥，本地服务定义因中断保留 `signingKeyRotationPending=true`
- **WHEN** 操作者重新执行 `hive service key rotate <service-id> <new-key-id> --yes`
- **THEN** CLI 读取本地 pending 定义、核实 Hive 远端绑定匹配并清除 `signingKeyRotationPending`，服务恢复可用

### Requirement: 异步服务任务必须支持 Webhook 与 Hive Tunnel 两种回调通知

调用端创建服务任务时 MUST 支持注册异步完成回调，涵盖公网 HTTPS Webhook（含 GitHub `repository_dispatch`）与同账号有效 HTTP/HTTPS Hive Tunnel 两种形态。回调自定义头与签名密钥 MUST 绑定任务与账号 AAD 加密存储且不回传明文，出站投递 MUST 经 `netguard.DialControl` 阻断私网地址并禁用重定向。任务进入终态时 MUST 按有限次退避投递签名 JSON 载荷并记录脱敏状态与审计事件。

#### Scenario: 任务完成后向 GitHub repository_dispatch 投递签名回调

- **GIVEN** 调用端创建任务时指定了公网 HTTPS 回调地址、`callbackEventType`、`callbackHeaders` 与 `callbackSecret`
- **WHEN** 提供端报告任务 `succeeded`
- **THEN** Hive 异步向目标地址发送包含 `event_type` 与 `client_payload` 的 JSON 请求，携带用户自定义头与正确的 `X-Hive-Signature-256` 签名，并将任务回调状态更新为 `delivered`

#### Scenario: 使用本账号活跃 Hive Tunnel 作为回调目标

- **GIVEN** 账号名下存在一条活跃 HTTP/HTTPS 隧道 `cb-alice.example.com`
- **WHEN** 调用端使用 `--callback-tunnel <tunnel-id>` 或该隧道的 HTTPS 地址创建任务
- **THEN** Hive 校验归属有效并登记 `callbackKind=hive_tunnel`，拒绝其他账号或已撤销/TCP 隧道的登记请求

#### Scenario: 回调目标指向私网或回环地址被拦截

- **GIVEN** 服务端处于标准生产网络防护模式
- **WHEN** 调用端提交指向内网 IP、localhost 或解析到私网地址的 `callbackUrl`
- **THEN** Hive 拒绝登记或在拨号阶段通过 `netguard.DialControl` 阻断请求，不向私网发出 HTTP 请求

### Requirement: 签名密钥必须支持 Hive 服务端加密托管与授权拉取

Hive MUST 在保留 `local_only` 元数据模式的基础上支持 `hive_encrypted` 服务端加密托管。Android 密钥库与 Apple PKCS#12 证书材料及解锁信息 MUST 使用绑定账号、分组、密钥 ID、类型与指纹 AAD 的 AES-256-GCM 密文存储；仅同账号同组持有效 `services:manage` 凭据的提供端可受审计拉取，CLI 落盘前 MUST 复核指纹与有效期，密钥或设备撤销时 MUST 在同一事务清除托管密文。

#### Scenario: Android 密钥生成并加密托管后可被同组设备安全拉取

- **GIVEN** 提供端执行 `hive service key generate android release-key --alias release` 并完成托管上传
- **WHEN** 数据库中检查密文字段不包含明文口令或证书材料，随后同组授权提供端执行 `hive service key pull <key-id>`
- **THEN** 拉取成功并落盘到 `0600` 受限目录，指纹校验通过且 `hive service key verify <key-id>` 验证成功

#### Scenario: 新提供端使用拉取的密钥注册签名服务

- **GIVEN** 密钥已在 Hive 使用 `hive_encrypted` 托管，另一台同账号同组提供端持有 `services:manage` 凭据
- **WHEN** 该提供端执行 `hive service key pull <key-id>` 并用该密钥注册签名服务
- **THEN** 服务可绑定原密钥 ID，数据库继续校验账号与分组归属，且只有密钥保持有效加密托管时才允许跨提供端使用

#### Scenario: Apple PKCS#12 证书支持加密托管与指纹核验

- **GIVEN** 提供端拥有受口令保护的 Apple 代码签名 `.p12` 证书文件
- **WHEN** 提供端执行 `hive service key import apple dev-id --p12 ./dev.p12 --p12-password-file ./dev.pass`
- **THEN** CLI 校验 `.p12` 私钥与证书指纹，向 Hive 登记元数据并上传加密托管载荷，随后可通过 `hive service key pull <key-id>` 恢复并核验指纹

#### Scenario: 撤销密钥立即清除托管密文并阻止后续拉取

- **GIVEN** 某签名密钥已在 Hive 启用 `hive_encrypted` 托管
- **WHEN** 操作者撤销该密钥
- **THEN** Hive 在同一事务中清空 `custody_blob_enc` 与 `custody_meta_enc`，后续任何 `GET /api/service-keys/{id}/custody` 请求均返回拒绝错误
