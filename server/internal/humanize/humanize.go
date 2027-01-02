// Package humanize owns the server-side "machine enum -> human sentence"
// mapping. The BFF principle is that lists and feeds return renderable fields;
// the frontend must never guess what `internal`, `login.ok` or `manual` means.
package humanize

import (
	"fmt"
	"time"
)

// RoleLabel maps accounts.role to the Chinese label used in the console.
func RoleLabel(role string) string {
	switch role {
	case "admin":
		return "管理员"
	case "user":
		return "成员"
	default:
		return "未知角色"
	}
}

// RealmLabel maps accounts.realm to the Chinese label used in the console.
func RealmLabel(realm string) string {
	switch realm {
	case "internal":
		return "内部"
	case "external":
		return "外部"
	default:
		return "未知范围"
	}
}

// ActorKindLabel maps accounts.actor_kind to the Chinese label.
func ActorKindLabel(kind string) string {
	switch kind {
	case "human":
		return "人类"
	case "agent":
		return "AI 员工"
	default:
		return "未知主体"
	}
}

// AccountStatusLabel maps accounts.status to the Chinese label.
func AccountStatusLabel(status string) string {
	switch status {
	case "active":
		return "正常"
	case "banned":
		return "已封禁"
	default:
		return "未知状态"
	}
}

// CreatedViaLabel maps accounts.created_via to the Chinese label.
func CreatedViaLabel(via string) string {
	switch via {
	case "open":
		return "开放注册"
	case "invite":
		return "邀请注册"
	case "internal":
		return "管理员代开"
	default:
		return "其他方式"
	}
}

// CapabilitySourceLabel maps capability_grants.source to the Chinese label.
// "admin" is a synthetic source: the catalog entry is held by role, not by a
// stored grant (see /api/auth/me).
func CapabilitySourceLabel(source string) string {
	switch source {
	case "manual":
		return "手动授予"
	case "invite":
		return "邀请注册预置"
	case "plan":
		return "套餐预置"
	case "template":
		return "权限模板"
	case "app":
		return "应用授权"
	case "admin":
		return "管理员直通"
	case "group":
		return "历史分组成员授权（已废弃）"
	case "pay_assignment":
		return "交易应用分配"
	default:
		return "其他来源"
	}
}

// SeverityLabel maps audit_events.severity to the Chinese label.
func SeverityLabel(severity string) string {
	switch severity {
	case "info":
		return "常规"
	case "warning":
		return "提醒"
	case "error":
		return "异常"
	case "critical":
		return "严重"
	default:
		return "常规"
	}
}

// EventTypeLabel maps an audit event type to a short Chinese label. Unknown
// types stay generic; the raw type is always available in technical details.
func EventTypeLabel(eventType string) string {
	if label, ok := eventTypeLabels[eventType]; ok {
		return label
	}
	return "其他事件"
}

var eventTypeLabels = map[string]string{
	"register.open":                     "开放注册",
	"register.invite":                   "邀请注册",
	"register.internal":                 "管理员开号",
	"login.ok":                          "登录成功",
	"login.webauthn.ok":                 "通行密钥登录成功",
	"webauthn.credential.add":           "添加通行密钥",
	"webauthn.credential.rename":        "重命名通行密钥",
	"webauthn.credential.remove":        "删除通行密钥",
	"login.fail":                        "登录失败",
	"login.rate_limited":                "登录限流",
	"logout":                            "退出登录",
	"password.change":                   "修改密码",
	"password.reset":                    "重置密码",
	"invite.create":                     "创建邀请注册",
	"invite.revoke":                     "吊销邀请注册",
	"invite.redeem":                     "核销邀请注册",
	"invite.reject":                     "邀请注册被拒",
	"account.ban":                       "封禁账户",
	"account.unban":                     "解禁账户",
	"account.create":                    "创建账户",
	"account_attribute.set":             "设置账号属性",
	"account_attribute.delete":          "删除账号属性",
	"account.sub.create":                "开通子账号",
	"account.bootstrap_admin":           "创建首个管理员",
	"account.bootstrap_promote":         "提升为管理员",
	"account.admin_sync":                "同步管理员资料",
	"capability.grant":                  "授予能力",
	"capability.revoke":                 "回收能力",
	"settings.update":                   "更新注册策略",
	"authz.denied":                      "越权拒绝",
	"domain.apply":                      "申请域名",
	"domain.release":                    "释放域名",
	"domain.reject":                     "域名申请被拒",
	"tunnel.create":                     "创建隧道",
	"tunnel.update":                     "修改隧道",
	"tunnel.revoke":                     "停用隧道",
	"tunnel.release":                    "释放隧道",
	"tunnel.token.rotate":               "轮换隧道令牌",
	"tunnel.credentials.reveal":         "查看隧道凭据",
	"tunnel.fqdn.migrate_skipped":       "隧道地址迁移跳过",
	"tunnel.bandwidth.update":           "调整账号带宽",
	"tunnel.channel.create":             "创建通道（历史）",
	"tunnel.channel.revoke":             "吊销通道（历史）",
	"tunnel.login.ok":                   "隧道登录成功",
	"tunnel.login.fail":                 "隧道登录被拒",
	"tunnel.proxy.open":                 "隧道代理建立",
	"tunnel.proxy.reject":               "隧道代理被拒",
	"tunnel.plugin.reject":              "隧道插件拒绝",
	"webrtc.credential.issue":           "领取 TURN 凭证",
	"webrtc.credential.rate_limited":    "TURN 领用限流",
	"token.create":                      "创建令牌",
	"token.revoke":                      "吊销令牌",
	"token.login":                       "使用 URL 令牌登录",
	"token.login.fail":                  "URL 令牌登录失败",
	"agent.attachment.create":           "创建 AI 员工挂靠",
	"agent.attachment.revoke":           "撤销 AI 员工挂靠",
	"agent.attachment.revoke.fail":      "撤销 AI 员工挂靠失败",
	"agent.attachment.token.issue":      "签发挂靠访问令牌",
	"agent.attachment.token.rotate":     "轮换挂靠访问令牌",
	"agent.attachment.token.revoke":     "吊销挂靠访问令牌",
	"test_fixture.run.create":           "创建测试夹具运行",
	"test_fixture.run.create.fail":      "创建测试夹具运行失败",
	"test_fixture.run.cleanup":          "清理测试夹具运行",
	"test_fixture.run.cleanup.fail":     "清理测试夹具运行失败",
	"cli.authorize":                     "CLI 授权",
	"cli.token.exchange":                "CLI 换取令牌",
	"dive.profile.create":               "创建 Dive 配置档",
	"dive.profile.update":               "更新 Dive 配置档",
	"dive.profile.copy":                 "另存 Dive 配置档副本",
	"dive.profile.delete":               "删除 Dive 配置档",
	"dive.device.register":              "注册 Dive 设备",
	"dive.device.select_profile":        "Dive 设备选择配置档",
	"model.profile.create":              "创建模型配置档",
	"model.profile.update":              "更新模型配置档",
	"model.profile.copy":                "另存模型配置档副本",
	"model.profile.delete":              "删除模型配置档",
	"model.device.register":             "注册模型设备",
	"model.device.select_profile":       "模型设备选择配置档",
	"app.chat.config.update":            "更新 Chat 应用配置",
	"chat.recharge.order.created":       "创建 Chat 积分充值订单",
	"chat.recharge.order.cancelled":     "取消 Chat 充值订单",
	"me.order.cancelled":                "取消订单",
	"chat.recharge.order.expired":       "Chat 充值订单过期",
	"chat.recharge.order.recycled":      "回收 Chat 充值订单（队列重分配）",
	"chat.recharge.queue.assigned":      "排队充值订单分配支付金额",
	"chat.recharge.credited":            "Chat 积分充值到账",
	"chat.recharge.failed":              "Chat 积分充值失败",
	"chat.recharge.disputed":            "Chat 积分充值收款争议",
	"chat.recharge.config.update":       "更新 Chat 积分充值配置",
	"chat.login.ok":                     "Chat 站点登录成功",
	"chat.login.fail":                   "Chat 站点登录失败",
	"points.transfer.create":            "发起积分转账",
	"points.transfer.confirm":           "确认积分转账并结算",
	"points.transfer.cancel":            "取消积分转账",
	"magpie.service.create":             "新增 Magpie 服务",
	"magpie.service.update":             "修改 Magpie 服务",
	"magpie.service.delete":             "删除 Magpie 服务",
	"magpie.group.update":               "修改 Magpie 分组",
	"magpie.binding.create":             "绑定用户 Magpie Key",
	"magpie.binding.update":             "调整用户 Magpie Key",
	"magpie.binding.rebind":             "迁移用户 Magpie Key 绑定服务",
	"magpie.balance.grant":              "批量分发 Magpie 余额",
	"token-api.template.create":         "创建 Token API 配置模板",
	"token-api.template.update":         "更新 Token API 配置模板",
	"token-api.template.delete":         "删除 Token API 配置模板",
	"token-api.template.apply":          "批量应用 Token API 配置模板",
	"token-api.code.create":             "生成 Token API 授权码",
	"token-api.code.update":             "修改 Token API 授权码",
	"token-api.code.revoke":             "注销 Token API 授权码",
	"token-api.code.restore":            "恢复 Token API 授权码",
	"token-api.code.delete":             "删除 Token API 授权码",
	"token-api.code.reveal":             "查看 Token API 授权码明文",
	"token-api.code.detach_template":    "解除 Token API 授权码模板绑定",
	"token-api.device.unbind":           "解绑 Token API 设备",
	"token-api.member.create":           "启用 Token API 成员账号",
	"token-api.member.update":           "修改 Token API 成员账号",
	"token-api.member.revoke":           "注销 Token API 成员访问",
	"token-api.member.restore":          "恢复 Token API 成员访问",
	"token-api.member.delete":           "删除 Token API 成员访问",
	"token-api.member.unbind":           "解绑 Token API 成员设备",
	"token-api.member.login":            "成员账号登录 Token API",
	"mail.mailbox.create":               "开通工作邮箱",
	"org.create":                        "创建组织",
	"org.rename":                        "修改组织名称",
	"org.update":                        "更新组织",
	"org.dissolve":                      "解散组织",
	"org.owner.transfer":                "转让组织 owner",
	"org.member.add":                    "添加组织成员",
	"org.member.remove":                 "移除组织成员",
	"org.member.role":                   "变更组织成员角色",
	"org.member.leave":                  "退出组织",
	"org.grants.set":                    "设置组织能力",
	"org.grant.add":                     "授予组织能力",
	"org.grant.remove":                  "回收组织能力",
	"org.invitation.create":             "创建组织邀请",
	"org.invitation.revoke":             "吊销组织邀请",
	"org.invitation.redeem":             "核销组织邀请",
	"org.creation.request.create":       "提交组织创建申请",
	"org.creation.request.withdraw":     "撤回组织创建申请",
	"org.creation.request.approve":      "批准组织创建申请",
	"org.creation.request.reject":       "拒绝组织创建申请",
	"permission-template.create":        "创建权限模板",
	"permission-template.update":        "更新权限模板",
	"permission-template.delete":        "删除权限模板",
	"permission-template.apply":         "套用权限模板",
	"app.state.set":                     "切换应用发布状态",
	"app.authorize":                     "授权应用",
	"app.revoke":                        "回收应用授权",
	"app.beta.subject.add":              "添加应用尝鲜名单",
	"app.beta.subject.remove":           "移除应用尝鲜名单",
	"app.access.denied":                 "应用访问被拒",
	"app.stop.oidc":                     "停止服务撤销 OIDC 令牌",
	"center.app.update":                 "登记应用中心公开信息",
	"center.app.publish":                "发布应用中心公开信息",
	"center.icon.update":                "上传应用中心图标",
	"center.icon.publish":               "发布应用中心图标",
	"customer.lead.convert":             "线索转客户",
	"account.role.set":                  "变更账号角色",
	"sso.issue":                         "签发 SSO 授权码",
	"sso.issue.fail":                    "签发 SSO 授权码失败",
	"sso.consent.approve":               "授权登录 Hive 管理端",
	"sso.consent.deny":                  "拒绝授权登录 Hive 管理端",
	"session.switch":                    "切换账号",
	"sso.exchange":                      "换取 hive 管理会话",
	"sso.exchange.fail":                 "换取 hive 管理会话失败",
	"capability.denied":                 "能力访问被拒",
	"contact.device":                    "联系线索访问被拒",
	"oauth.authorize.realm_denied":      "OIDC 授权 realm 不匹配被拒",
	"mail.mailbox.update":               "更新工作邮箱",
	"mail.mailbox.suspend":              "停用工作邮箱",
	"mail.mailbox.resume":               "恢复工作邮箱",
	"mail.mailbox.delete":               "删除工作邮箱",
	"mail.mailbox.password.reset":       "重置邮箱密码",
	"mail.alias.create":                 "新增邮箱别名",
	"mail.alias.delete":                 "删除邮箱别名",
	"mail.reconcile.run":                "手动同步邮件",
	"mail.jobs.retry":                   "重试邮件任务",
	"login.email.ok":                    "邮箱验证码登录成功",
	"login.email.fail":                  "邮箱验证码登录失败",
	"email.code.send":                   "发送邮箱验证码",
	"email.code.rate_limited":           "邮箱验证码限流",
	"password.reset.email":              "邮箱验证码重置密码",
	"password.reset.email.fail":         "邮箱验证码重置密码失败",
	"mail.mailbox.password.follow_hive": "邮箱密码跟随 Hive 密码",
	"mail.password.sync":                "同步 Hive 密码到邮箱",
	"mail.password.sync.fail":           "同步 Hive 密码到邮箱失败",
	"mail.webmail.send":                 "发送邮件",
	"mail.webmail.send.fail":            "发送邮件失败",
	"mail.webmail.open":                 "管理员代读邮箱",
	"mail.webmail.token.write":          "令牌写邮箱",
	"account.email.add":                 "新增账号登录邮箱",
	"account.email.primary":             "切换主邮箱",
	"account.email.disable":             "停用账号登录邮箱",
	"account.email.enable":              "启用账号登录邮箱",
	"sms.group.create":                  "创建短信分组",
	"sms.group.update":                  "更新短信分组",
	"sms.group.delete":                  "删除短信分组",
	"sms.channel.create":                "创建短信通道",
	"sms.channel.update":                "更新短信通道",
	"sms.channel.delete":                "删除短信通道",
	"sms.signature.create":              "创建短信签名",
	"sms.signature.update":              "更新短信签名",
	"sms.signature.delete":              "删除短信签名",
	"sms.template.create":               "创建短信模板",
	"sms.template.update":               "更新短信模板",
	"sms.template.delete":               "删除短信模板",
	"sms.template.submit":               "提交短信模板到阿里云审核",
	"sms.template.sync":                 "同步短信模板审核状态",
	"sms.template.sync_remote":          "从阿里云同步短信模板列表",
	"sms.signature.submit":              "提交短信签名到阿里云审核",
	"sms.signature.sync":                "同步短信签名审核状态",
	"sms.signature.sync_remote":         "从阿里云同步短信签名列表",
	"sms.message.send":                  "发送短信",
	"sms.message.sync":                  "同步短信送达状态",
	"pay.channel.created":               "创建交易渠道",
	"pay.channel.updated":               "更新交易渠道",
	"pay.channel.deleted":               "删除交易渠道",
	"pay.channel.checked":               "测试交易渠道",
	"pay.app.created":                   "创建交易应用",
	"pay.app.updated":                   "更新交易应用",
	"pay.app.deleted":                   "删除交易应用",
	"pay.app.secret.rotated":            "轮换交易应用密钥",
	"pay.app.secret.viewed":             "查看交易应用密钥",
	"pay.app.assignment.granted":        "授予交易应用角色",
	"pay.app.assignment.revoked":        "撤销交易应用角色",
	"pay.product.created":               "创建商品",
	"pay.product.updated":               "更新商品",
	"pay.product.deleted":               "删除商品",
	"pay.order.created":                 "创建交易订单",
	"pay.order.closed":                  "关闭交易订单",
	"pay.order.expired":                 "交易订单过期",
	"pay.order.reconciled":              "确认收款",
	"pay.order.reversed":                "撤销收款确认",
	"pay.notification.retried":          "重试交易通知",
	"pay.notification.resent":           "补发交易通知",
	"pay.job.requested":                 "请求手动查账",
	"pay.job.completed":                 "手动查账完成",
	"pay.job.failed":                    "手动查账失败",
	"avatar.update":                     "更新头像",
	"avatar.remove":                     "移除头像",
	"cloud.instance.start":              "启动云主机",
	"cloud.instance.stop":               "停止云主机",
	"cloud.instance.reboot":             "重启云主机",
}

// reasonLabels maps login/other audit reasons to Chinese.
var reasonLabels = map[string]string{
	"malformed":                "凭据格式不合法",
	"invalid_credentials":      "用户名或密码错误",
	"banned":                   "账号已被禁用",
	"rate_limited":             "请求过于频繁",
	"no_code":                  "验证码不存在或已过期",
	"no_identity":              "邮箱未绑定账号",
	"identity_inactive":        "账号或邮箱已停用",
	"email_mismatch":           "邮箱与验证码不匹配",
	"attempts_exceeded":        "尝试次数过多",
	"invalid_code":             "验证码错误",
	"replayed":                 "验证码已使用",
	"initial_password_expired": "初始密码已过期",
	"password_change":          "密码已修改",
	"not_found":                "不存在",
	"revoked":                  "已吊销",
	"expired":                  "已过期",
	"exhausted":                "已用尽",
	"token_banned":             "令牌所属账号被禁用",
	"token_not_allowed":        "该操作不支持 API 令牌",
	"ceremony_invalid":         "通行密钥会话已失效",
	"assertion_invalid":        "通行密钥验证失败",
	"unknown_credential":       "未识别的通行密钥",
	"credential_mismatch":      "通行密钥与账号不匹配",
	"identifier_mismatch":      "登录标识与通行密钥不匹配",
	"sign_count_rollback":      "通行密钥计数器回退（疑似克隆）",
	// OIDC chat exchange + client-state reasons
	"invalid_token":            "登录凭证无效或已过期",
	"client_mismatch":          "令牌客户端不匹配",
	"client_disabled":          "OIDC 客户端已停用",
	"invalid_scope":            "令牌缺少必要权限范围",
	"account_inactive":         "账号不可用",
	"password_change_required": "需要先修改初始密码",
	"not_internal_human":       "仅 FDE2E 内部账号可以进入 Hive 管理端",
	"user_denied":              "用户取消授权",
	// URL 令牌登录失败原因（对外统一文案，审计可读）
	"token_not_found":      "令牌不存在或已吊销",
	"token_expired":        "令牌已过期",
	"token_owner_invalid":  "令牌所属账号不可用于登录链接",
	"token_attachment_off": "挂靠关系已撤销或过期",
}

// PayErrorCodeLabel returns the Chinese label for a PAY error code. Unknown
// codes are not invented (callers fall back to the server message).
func PayErrorCodeLabel(code string) (string, bool) {
	label, ok := payErrorCodeLabels[code]
	return label, ok
}

var payErrorCodeLabels = map[string]string{
	"pay_not_configured":             "交易服务尚未配置",
	"pay_invalid":                    "交易参数无效",
	"pay_not_found":                  "交易资源不存在",
	"pay_conflict":                   "交易操作冲突",
	"pay_idempotency_conflict":       "幂等键已用于不同请求",
	"pay_merchant_order_no_conflict": "商户订单号已存在",
	"pay_channel_unavailable":        "交易渠道不可用",
	"pay_channel_kind_unimplemented": "交易渠道类型尚未实现",
	"pay_slots_exhausted":            "应付金额槽位已耗尽",
	"pay_site_paused":                "交易应用已暂停接单",
	"pay_webhook_disabled":           "通知回调已禁用",
	"pay_webhook_target_invalid":     "通知回调地址无效",
	"pay_reconcile_conflict":         "对账状态冲突",
	"pay_secret_forbidden":           "无权查看交易密钥",
	"pay_event_revoked":              "事件已撤销",
	"pay_delivery_already_succeeded": "通知已送达",
	"pay_rate_limited":               "交易请求过于频繁",
	"pay_internal":                   "交易服务内部错误",
}

// ReasonLabel returns the Chinese label for a known audit reason. Unknown
// reasons are not invented; callers omit them from first-level copy.
func ReasonLabel(reason string) (string, bool) {
	label, ok := reasonLabels[reason]
	return label, ok
}

// RelativeTime renders a compact Chinese relative time for activity feeds.
func RelativeTime(t, now time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := now.Sub(t)
	switch {
	case d < 0:
		return "刚刚"
	case d < time.Minute:
		return "刚刚"
	case d < time.Hour:
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%d 天前", int(d.Hours()/24))
	default:
		return t.Local().Format("2006-01-02")
	}
}
