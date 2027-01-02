// FDE2E Hive web —— 能力目录单源（change hive-console-ux-v2 W2.7；Owner 需求 2026-11-11「一个选择器，三处共用」）
//
// 原始需求：/capabilities 的整套分配、/tokens 的作用域、/invite-registrations 的预置能力共用同一个
// 能力选择器；目录固定为 43 项 / 16 个资源组，风险分 read|write|danger。
//
// 正交意图（≤5）：
//   1. 后端 `GET /api/capabilities/catalog` 落地前的 UI 单源——切换时只换数据源；
//   2. 资源组顺序与中文组名的唯一定义（导航/摘要/搜索都读这里）；
//   3. 风险分级的唯一映射（徽章文案、风险计数、破坏性门都读这里）；
//   4. 纯数据 + 纯函数，无 React 依赖，可在 node/vitest 直接消费。
//
// 妥协声明：目录接口尚未落地（见 openspec/changes/hive-console-ux-v2 tasks W2.7），
// 本文件先行承担唯一数据源；接口上线后只把 `CAPABILITY_CATALOG` 换成远端数据，
// 不并行维护第二份清单。既有 `lib/capability-labels.ts` 服务的是另一族标识
// （API 令牌 scope 白名单 + 自由功能能力），本文件不改写它。

export type CapabilityRisk = "read" | "write" | "danger";

/** 能力在某个主体上的可用状态；缺省 = `available`。 */
export type CapabilityState = "available" | "inherited" | "expired" | "unavailable";

export type CapabilityGroup = {
  /** 组 id，同时是 `CapabilityCatalogItem.group` 的取值。 */
  id: string;
  /** 一级视图显示的中文组名。 */
  name: string;
};

export type CapabilityCatalogItem = {
  slug: string;
  name: string;
  /** 资源组 id（必须存在于 `CAPABILITY_GROUPS`）。 */
  group: string;
  risk: CapabilityRisk;
  description: string;
};

/** 风险等级的一级文案（徽章/行内）。 */
export const CAPABILITY_RISK_LABEL: Readonly<Record<CapabilityRisk, string>> = {
  read: "安全",
  write: "敏感",
  danger: "危险",
};

/** 风险等级的完整解释（摘要/图例）。 */
export const CAPABILITY_RISK_DESCRIPTION: Readonly<Record<CapabilityRisk, string>> = {
  read: "安全 · 只读",
  write: "敏感 · 可写",
  danger: "危险 · 破坏性",
};

export const CAPABILITY_STATE_LABEL: Readonly<Record<CapabilityState, string>> = {
  available: "可用",
  inherited: "继承",
  expired: "已过期",
  unavailable: "不可用",
};

/**
 * 16 个资源组，顺序即目录展示顺序。
 * 新增能力时先归组；新增组时同时补这里与 `CAPABILITY_GROUP_NAME`。
 */
export const CAPABILITY_GROUPS: readonly CapabilityGroup[] = [
  { id: "domains", name: "域名" },
  { id: "tunnels", name: "隧道" },
  { id: "tokens", name: "令牌" },
  { id: "accounts", name: "账户" },
  { id: "audit", name: "审计" },
  { id: "webrtc", name: "实时音视频" },
  // 组 id 是权限命名空间（已落库的 capability slug 前缀），显示名随产品名更新。
  { id: "invites", name: "邀请注册" },
  { id: "capabilities", name: "能力管理" },
  { id: "settings", name: "设置" },
  // contact-hub：联系线索模块（与后端 migration 0024 的 contact 组同源）。
  { id: "contact", name: "联系线索" },
  // 短信服务（migration 0033）、导航能力（migration 0034）。
  { id: "sms", name: "短信服务" },
  { id: "dive", name: "Dive 远程配置" },
  { id: "models", name: "模型管理" },
  { id: "tokenapi", name: "Token API" },
  // 交易（migration 0047_pay.sql：pay 组，sort_order 17，紧随 chat 组 16）。
  { id: "pay", name: "交易" },
  // 云资源（change feat-cloud-resource-ucloud，migration 0065：cloud 组，sort_order 18）。
  { id: "cloud", name: "云资源" },
];

/** 组 id → 中文组名（供选择器对远端目录做兜底命名）。 */
export const CAPABILITY_GROUP_NAME: Readonly<Record<string, string>> = Object.fromEntries(
  CAPABILITY_GROUPS.map((group) => [group.id, group.name]),
);

/**
 * 43 项能力目录（设计稿 22 项 + contact-hub 3 项 + 短信 4 项 + 导航能力 7 项 + 交易 5 项 + 云资源 2 项）。
 * 修改时保持只读族说明的语义：read 安全、write 敏感、danger 不可逆。
 */
export const CAPABILITY_CATALOG: readonly CapabilityCatalogItem[] = [
  {
    slug: "domains:read",
    name: "查看域名",
    group: "domains",
    risk: "read",
    description: "读取域名列表、DNS 记录与到期时间",
  },
  {
    slug: "domains:write",
    name: "申请与修改",
    group: "domains",
    risk: "write",
    description: "新增域名、修改解析与回源配置",
  },
  {
    slug: "domains:release",
    name: "释放域名",
    group: "domains",
    risk: "danger",
    description: "将域名从组织中彻底移除，解析立即失效",
  },
  {
    slug: "tunnels:read",
    name: "查看隧道",
    group: "tunnels",
    risk: "read",
    description: "读取隧道列表、详情、连接配置与带宽分配",
  },
  {
    slug: "tunnels:write",
    name: "管理隧道",
    group: "tunnels",
    risk: "write",
    description: "创建/修改隧道、轮换令牌与调整带宽分配",
  },
  {
    slug: "tunnels:release",
    name: "释放隧道",
    group: "tunnels",
    risk: "danger",
    description: "停用并释放隧道的公网地址与凭据，操作不可恢复",
  },
  {
    slug: "tokens:read",
    name: "查看令牌",
    group: "tokens",
    risk: "read",
    description: "查看令牌列表、权限范围与最近使用",
  },
  {
    slug: "tokens:write",
    name: "管理令牌",
    group: "tokens",
    risk: "write",
    description: "签发新令牌或撤销现有令牌",
  },
  {
    slug: "accounts:read",
    name: "查看账号",
    group: "accounts",
    risk: "read",
    description: "读取成员资料、角色与登录记录",
  },
  {
    slug: "accounts:write",
    name: "修改账号",
    group: "accounts",
    risk: "write",
    description: "调整角色、资料与所属组织",
  },
  {
    slug: "accounts:ban",
    name: "封禁账号",
    group: "accounts",
    risk: "danger",
    description: "禁止登录并断开全部活动会话",
  },
  {
    slug: "accounts:reset",
    name: "重置凭据",
    group: "accounts",
    risk: "danger",
    description: "强制重置密码与二次验证设备",
  },
  {
    slug: "audit:read",
    name: "查看审计日志",
    group: "audit",
    risk: "read",
    description: "检索操作记录、来源 IP 与设备指纹",
  },
  {
    slug: "webrtc:read",
    name: "查看音视频",
    group: "webrtc",
    risk: "read",
    description: "查看房间、参与者与用量统计",
  },
  {
    slug: "webrtc:issue",
    name: "签发音视频凭证",
    group: "webrtc",
    risk: "write",
    description: "为客户端签发实时音视频访问 Token",
  },
  {
    slug: "invites:read",
    name: "查看邀请注册",
    group: "invites",
    risk: "read",
    description: "查看邀请注册、邀请码与核销状态",
  },
  {
    slug: "invites:write",
    name: "发起邀请注册",
    group: "invites",
    risk: "write",
    description: "生成邀请码并发起邀请注册，可预置成员能力",
  },
  {
    slug: "invites:revoke",
    name: "吊销邀请注册",
    group: "invites",
    risk: "danger",
    description: "使未使用的邀请码立即失效",
  },
  {
    slug: "capabilities:read",
    name: "查看能力分配",
    group: "capabilities",
    risk: "read",
    description: "读取账号的能力清单与继承关系",
  },
  {
    slug: "capabilities:write",
    name: "修改能力分配",
    group: "capabilities",
    risk: "danger",
    description: "调整任意账号的能力，等同权限管理员",
  },
  {
    slug: "settings:read",
    name: "查看设置",
    group: "settings",
    risk: "read",
    description: "读取组织、项目与安全设置",
  },
  {
    slug: "settings:write",
    name: "修改设置",
    group: "settings",
    risk: "write",
    description: "修改组织级配置与安全策略",
  },
  {
    slug: "contact:read",
    name: "查看联系线索",
    group: "contact",
    risk: "read",
    description: "查看/搜索联系表单线索并导出 CSV，可看到订阅邮箱",
  },
  {
    slug: "contact:write",
    name: "跟进联系线索",
    group: "contact",
    risk: "write",
    description: "流转线索状态（未处理/已跟进/已成交/归档）",
  },
  {
    slug: "contact:manage",
    name: "管理联系订阅",
    group: "contact",
    risk: "write",
    description: "新增/停用订阅邮箱，管理 contact@ 收件通知",
  },
  {
    slug: "sms:read",
    name: "查看短信",
    group: "sms",
    risk: "read",
    description: "进入短信服务并查看全部短信分组的通道、签名、模板、发送记录与用量",
  },
  {
    slug: "sms:send",
    name: "发送短信",
    group: "sms",
    risk: "write",
    description: "通过阿里云已审核通过（approved）模板向号码发送短信",
  },
  {
    slug: "sms:write",
    name: "编辑短信模板",
    group: "sms",
    risk: "write",
    description: "配置短信模板与签名、提交阿里云审核、从阿里云同步列表",
  },
  {
    slug: "sms:admin",
    name: "管理短信频道",
    group: "sms",
    risk: "danger",
    description: "管理短信分组（频道）与上游通道、选择绑定的 RAM 账户",
  },
  {
    slug: "dive:read",
    name: "查看 Dive 配置",
    group: "dive",
    risk: "read",
    description: "读取 Dive 配置档、设备与同步快照",
  },
  {
    slug: "dive:write",
    name: "管理 Dive 配置",
    group: "dive",
    risk: "write",
    description: "创建/修改/删除 Dive 配置档、设备选档与保存",
  },
  {
    slug: "models:read",
    name: "查看模型配置",
    group: "models",
    risk: "read",
    description: "读取模型配置档、设备与同步快照",
  },
  {
    slug: "models:write",
    name: "管理模型配置",
    group: "models",
    risk: "write",
    description: "创建/修改/删除模型配置档、设备选档与另存副本",
  },
  {
    slug: "tokenapi:read",
    name: "查看 Token API",
    group: "tokenapi",
    risk: "read",
    description: "读取 Token API 模板、授权码与设备",
  },
  {
    slug: "tokenapi:write",
    name: "管理 Token API",
    group: "tokenapi",
    risk: "write",
    description: "管理 Token API 模板、授权码、成员与设备",
  },
  {
    slug: "tokenapi:reveal",
    name: "查看 Token API 授权码明文",
    group: "tokenapi",
    risk: "write",
    description: "查看 Token API 授权码明文（敏感操作）",
  },
  {
    slug: "pay:read",
    name: "查看交易",
    group: "pay",
    risk: "read",
    description: "进入交易模块并查看应用、渠道、订单、流水与通知",
  },
  {
    slug: "pay:operate",
    name: "操作交易",
    group: "pay",
    risk: "write",
    description: "创建/关闭订单、测试渠道、重试与补发通知",
  },
  {
    slug: "pay:reconcile",
    name: "人工对账",
    group: "pay",
    risk: "write",
    description: "人工认款、撤销确认与争议登记（需与 pay:operate 同持或 pay:admin）",
  },
  {
    slug: "pay:secrets",
    name: "查看交易密钥",
    group: "pay",
    risk: "danger",
    description: "查看与轮换应用 API 密钥、通知签名密钥明文（敏感操作）",
  },
  {
    slug: "pay:admin",
    name: "管理交易",
    group: "pay",
    risk: "danger",
    description: "全局交易视图、系统任务、渠道停用恢复与管理员级操作",
  },
  {
    slug: "cloud:read",
    name: "查看云资源",
    group: "cloud",
    risk: "read",
    description: "只读盘点云主机（UCloud ULightHost / UHost）跨地域列表、规格与 IP",
  },
  {
    slug: "cloud:operate",
    name: "操作云资源",
    group: "cloud",
    risk: "write",
    description: "对云主机执行 start / stop / reboot 生命周期操作（需确认并写审计）",
  },
];

export const CAPABILITY_CATALOG_BY_SLUG: ReadonlyMap<string, CapabilityCatalogItem> = new Map(
  CAPABILITY_CATALOG.map((item) => [item.slug, item]),
);

export function capabilityBySlug(slug: string): CapabilityCatalogItem | undefined {
  return CAPABILITY_CATALOG_BY_SLUG.get(slug);
}

export function isRead(item: Pick<CapabilityCatalogItem, "risk">): boolean {
  return item.risk === "read";
}

export function isWrite(item: Pick<CapabilityCatalogItem, "risk">): boolean {
  return item.risk === "write";
}

export function isDanger(item: Pick<CapabilityCatalogItem, "risk">): boolean {
  return item.risk === "danger";
}

export type CapabilityGroupWithItems<T> = {
  id: string;
  name: string;
  items: T[];
};

/**
 * 按资源组聚合（只返回有成员的组）。
 * 顺序：`CAPABILITY_GROUPS` 的目录顺序优先；远端出现未知组时按首次出现顺序追加。
 * `groupNames` 用于给未知组兜底命名（缺省回退组 id）。
 */
export function groupCapabilities<T extends { group: string }>(
  items: readonly T[],
  groupNames: Readonly<Record<string, string>> = CAPABILITY_GROUP_NAME,
): CapabilityGroupWithItems<T>[] {
  const buckets = new Map<string, T[]>();
  for (const item of items) {
    const bucket = buckets.get(item.group);
    if (bucket) bucket.push(item);
    else buckets.set(item.group, [item]);
  }

  const ordered: CapabilityGroupWithItems<T>[] = [];
  for (const group of CAPABILITY_GROUPS) {
    const bucket = buckets.get(group.id);
    if (bucket && bucket.length > 0) {
      ordered.push({ id: group.id, name: group.name, items: bucket });
      buckets.delete(group.id);
    }
  }
  for (const [id, bucket] of buckets) {
    if (bucket.length > 0) ordered.push({ id, name: groupNames[id] ?? id, items: bucket });
  }
  return ordered;
}
