// FDE2E Hive web —— 状态语义单源（design §6「StatusBadge」/ spec console-ux）
//
// 一切「后端状态值 → 中文标签 + 色调」只在这里映射；页面禁止自写三元/switch 与
// 颜色类。颜色本体在 glass.css 的语义族（success / warning / danger / info /
// neutral），本文件只决定语气，不决定材质。
//
// 约定：
// - label 一律人话（「已吊销」而不是 revoked）；未知值回退「未知状态」，原始值放
//   description 供 tooltip/技术详情使用，不在一级视图直出英文枚举。
// - 新增后端状态：只补对应 kind 的表项并补一条映射；缺表项会在类型检查期暴露。

export type StatusTone = "success" | "warning" | "danger" | "info" | "neutral";

export type StatusKind =
  | "domain"
  | "tunnel"
  | "token"
  | "account"
  | "invite-registration"
  | "capability"
  | "skill"
  | "mailbox"
  | "email-identity"
  | "points-transaction"
  | "order"
  | "cloud-instance";

export type StatusMeta = {
  tone: StatusTone;
  label: string;
  /** 一句话解释（tooltip / 详情用），不是标签本身。 */
  description?: string;
};

const STATUS: Record<StatusKind, Record<string, StatusMeta>> = {
  domain: {
    active: { tone: "success", label: "生效中", description: "域名正在对外提供服务。" },
    released: { tone: "neutral", label: "已释放", description: "已停止解析；同一域名可能有冷却期。" },
  },
  tunnel: {
    active: { tone: "success", label: "生效中", description: "隧道在线，公网可访问。" },
    revoked: { tone: "danger", label: "已停用", description: "已主动停用；公网路由与隧道令牌立即失效。" },
    expired: { tone: "warning", label: "已过期", description: "已到有效期；如需继续使用请新建隧道。" },
  },
  token: {
    active: { tone: "success", label: "生效中", description: "令牌可用。" },
    expired: { tone: "warning", label: "已过期", description: "已到有效期，调用会返回 401。" },
    revoked: { tone: "danger", label: "已吊销", description: "已主动吊销，立即失效。" },
  },
  account: {
    active: { tone: "success", label: "正常", description: "账号可正常登录与使用。" },
    banned: { tone: "danger", label: "已禁用", description: "账号已被禁用，无法登录。" },
    pending: { tone: "warning", label: "待处理", description: "账号尚未完成开通流程。" },
    "must-change-password": {
      tone: "warning",
      label: "待改初始密码",
      description: "首次登录需先修改初始密码。",
    },
  },
  "invite-registration": {
    active: { tone: "success", label: "有效", description: "仍可用于注册。" },
    exhausted: { tone: "warning", label: "已用尽", description: "可用次数已用完。" },
    expired: { tone: "warning", label: "已过期", description: "已到有效期。" },
    revoked: { tone: "danger", label: "已吊销", description: "已主动吊销，不可再使用。" },
  },
  capability: {
    granted: { tone: "success", label: "已授予", description: "能力当前生效。" },
    active: { tone: "success", label: "生效中", description: "能力当前生效。" },
    expired: { tone: "warning", label: "已过期", description: "已到有效期，不再生效。" },
    inherited: { tone: "info", label: "继承", description: "来自父账号的继承能力。" },
    revoked: { tone: "danger", label: "已回收", description: "已从账号移除。" },
  },
  // 技能包生命周期（上游 state）＋撤回事实：revokedAt 优先于 state（见 skills-api
  // `effectiveSkillState`），因此「已撤回但 state 仍是 published」不会显示为已发布。
  skill: {
    published: { tone: "success", label: "已发布", description: "该版本已发布，可按获取路径取得。" },
    scanned: { tone: "info", label: "待发布", description: "安全扫描已完成，等待治理发布。" },
    draft: { tone: "neutral", label: "草稿", description: "尚未完成扫描，不在目录中展示。" },
    deprecated: { tone: "warning", label: "已废弃", description: "仍可读取，但已标记为不再推荐。" },
    revoked: { tone: "danger", label: "已吊销", description: "已撤回，不再作为可用技能提供。" },
  },
  mailbox: {
    pending: { tone: "warning", label: "开通中", description: "邮件引擎正在创建邮箱，通常几秒内完成。" },
    active: { tone: "success", label: "正常", description: "可正常收发邮件。" },
    suspended: { tone: "danger", label: "已停用", description: "邮箱已停用，IMAP/SMTP 认证会失败。" },
    deleted: { tone: "neutral", label: "已删除", description: "邮箱已删除，地址可能重新分配。" },
  },
  // 登录邮箱身份（account_emails）：停用是软停用，行仍在身份历史里。
  "email-identity": {
    active: { tone: "success", label: "可用于登录", description: "该邮箱可用于登录与找回密码。" },
    disabled: {
      tone: "neutral",
      label: "已停用",
      description: "已停止用于登录与找回；地址保留在身份历史中，可再次启用。",
    },
  },
  // 积分流水类型（points_ledger.reason；/apps/points 流水表）。
  "points-transaction": {
    transfer: { tone: "info", label: "转账", description: "账号间积分转账流水。" },
    payment: { tone: "info", label: "支付", description: "订单支付积分流水。" },
    recharge: { tone: "success", label: "充值", description: "积分充值入账流水。" },
  },
  // 用户端订单（chat_recharge_orders 投影；待支付/排队中/已支付/已取消/已过期）。
  order: {
    queued: { tone: "info", label: "排队中", description: "收银正忙，稍后为你分配。" },
    pending: { tone: "warning", label: "待支付", description: "收银台已就绪，等待扫码付款。" },
    credited: { tone: "success", label: "已支付", description: "已付款并到账。" },
    cancelled: { tone: "neutral", label: "已取消", description: "订单已取消，锁定金额已释放。" },
    expired: { tone: "neutral", label: "已过期", description: "超过有效期，订单不再可支付。" },
  },
  // 云主机状态（云资源 V1；UCloud ULightHost / UHost 归一化状态）。
  "cloud-instance": {
    running: { tone: "success", label: "运行中", description: "实例正在运行并可对外服务。" },
    stopped: { tone: "neutral", label: "已停止", description: "实例已关机，业务不可用。" },
    starting: { tone: "info", label: "启动中", description: "实例正在启动，稍后恢复服务。" },
    stopping: { tone: "warning", label: "停止中", description: "实例正在停止，业务将中断。" },
    unknown: { tone: "neutral", label: "未知状态", description: "尚未识别该实例的状态。" },
  },
};

const UNKNOWN: StatusMeta = {
  tone: "neutral",
  label: "未知状态",
  description: "服务端返回了前端尚未识别的状态值。",
};

/**
 * 后端状态值 → { tone, label }。
 * `value` 允许 null/undefined（列表 DTO 的可选字段），统一回退 neutral。
 */
export function toneFor(kind: StatusKind, value: string | null | undefined): StatusMeta {
  if (!value) return UNKNOWN;
  return STATUS[kind][value] ?? { ...UNKNOWN, description: `原始状态：${value}` };
}

/** 该 kind 的已知状态值（筛选下拉/测试用；不含未知回退）。 */
export function knownStatuses(kind: StatusKind): string[] {
  return Object.keys(STATUS[kind]);
}
