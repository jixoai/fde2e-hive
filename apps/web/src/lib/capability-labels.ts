// FDE2E Hive web —— 标识 → 人话单一映射（API 令牌作用域 + 功能能力）
//
// 两族标识来源不同：
// - API 令牌作用域：固定白名单（后端 auth/tokenScopes.ts），形如 `tunnels:read`；
// - 功能能力：管理面自由分配（`chat.basic` / `files.read` …），没有固定全集。
// 一级视图只显示人话；原始标识由调用方放进 `title` 或「技术标识」折叠。
// 未知标识**不假装认识**：回退原文并标记 `known: false`，调用方据此标注「未知能力」。
export type CapabilityLabelInfo = {
  /** 一级视图显示的人话；未知标识回退为原始 slug。 */
  label: string;
  /** 字典是否收录；false 时调用方必须保留原文并标注「未知能力」。 */
  known: boolean;
};

const CAPABILITY_LABELS: Record<string, string> = {
  // API 令牌作用域（与令牌创建向导的白名单一一对应）
  "account:read": "读取账户信息",
  "dive:read": "读取 Dive 配置",
  "dive:write": "管理 Dive 配置",
  "models:read": "读取模型配置",
  "models:write": "管理模型配置",
  "tokenapi:read": "读取 Token API",
  "tokenapi:write": "管理 Token API",
  "tokenapi:reveal": "查看 Token API 授权码明文",
  "audit:read": "读取审计日志",
  "mail:read": "读取邮箱与邮件",
  "mail:write": "管理邮箱数据（草稿/标签/通讯录/附件）",
  "mail:send": "发送邮件",
  "mail:admin": "管理邮箱控制面",
  "tunnels:read": "读取隧道",
  "tunnels:write": "管理隧道",
  "tunnels:release": "释放隧道",
  "turn:read": "领取 TURN 凭证",
  "tokens:read": "读取 API 令牌",
  "tokens:write": "管理 API 令牌",
  // 能力目录（服务端 0003 迁移仍保留的旧能力 slug；只做展示映射，不产生新授予）
  "domains:read": "读取域名",
  "domains:write": "管理域名",
  // 应用能力（0006 迁移：Bugsink / Skills BFF）
  "bugtracker:read": "读取错误监控",
  "bugtracker:triage": "处置错误问题",
  "bugtracker:manage": "管理错误监控",
  "skills:read": "浏览技能库",
  "skills:manage": "治理技能库",
  // 联系线索（contact-hub：官网表单 / 订阅邮箱管理）
  "contact:read": "查看联系线索",
  "contact:write": "跟进联系线索",
  "contact:manage": "管理联系订阅",
  // 短信服务（migration 0033）
  "sms:read": "查看短信",
  "sms:send": "发送短信",
  "sms:write": "编辑短信模板",
  "sms:admin": "管理短信频道",
  // 导航能力（migration 0034：Dive / 模型管理 / Token API）
  // 交易（migration 0047_pay.sql：pay 组 5 项）
  "pay:read": "查看交易",
  "pay:operate": "操作交易",
  "pay:reconcile": "人工对账",
  "pay:secrets": "查看交易密钥",
  "pay:admin": "管理交易",
  // 云资源（change feat-cloud-resource-ucloud，migration 0065）
  "cloud:read": "查看云资源",
  "cloud:operate": "操作云资源",
  // 功能能力（当前控制台与演示数据在用的 slug）
  "chat.basic": "基础对话",
  "files.read": "读取文件",
  "mail.basic": "工作邮箱",
};

export function capabilityLabelInfo(value: string): CapabilityLabelInfo {
  const label = CAPABILITY_LABELS[value];
  return label ? { label, known: true } : { label: value, known: false };
}

/** 只取人话的简写；未知标识回退原文（需要标注未知时用 `capabilityLabelInfo`）。 */
export function capabilityLabel(value: string): string {
  return CAPABILITY_LABELS[value] ?? value;
}
