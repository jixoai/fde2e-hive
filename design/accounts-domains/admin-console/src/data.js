/* Hive 管理端设计原型 —— 演示数据（全部为演示数据，不取自生产）
 * 实体与口径对齐 openspec/changes/hive-account-domains：
 *   realm internal/external × actor_kind human/agent × role admin/user × status active/banned
 *   组织 owner 唯一真源、席位 active 未过期占席、邀请不预占
 *   应用状态 internal_only | beta | public_on | public_off
 */
(function () {
  'use strict';
  const HC = window.HC = window.HC || {};

  /* ---------- 能力目录（演示子集，realm_scope 按 design §9 回填口径） ---------- */
  HC.CAPS = [
    { slug: 'accounts:read', name: '查看员工与客户', scope: 'internal', group: '账户与治理' },
    { slug: 'accounts:write', name: '管理员工与客户', scope: 'internal', group: '账户与治理' },
    { slug: 'audit:read', name: '查看审计日志', scope: 'internal', group: '账户与治理' },
    { slug: 'capabilities:read', name: '查看能力目录', scope: 'internal', group: '账户与治理' },
    { slug: 'capabilities:write', name: '分配与回收能力', scope: 'internal', group: '账户与治理' },
    { slug: 'invites:read', name: '查看邀请注册', scope: 'internal', group: '账户与治理' },
    { slug: 'invites:write', name: '创建与吊销邀请', scope: 'internal', group: '账户与治理' },
    { slug: 'settings:read', name: '查看系统设置', scope: 'internal', group: '账户与治理' },
    { slug: 'settings:write', name: '修改系统设置', scope: 'internal', group: '账户与治理' },
    { slug: 'mail.basic', name: '使用工作邮箱', scope: 'internal', group: '邮件' },
    { slug: 'mail:admin', name: '管理邮箱', scope: 'internal', group: '邮件' },
    { slug: 'mail:read', name: '读取任意邮箱', scope: 'internal', group: '邮件' },
    { slug: 'mail:write', name: '写入任意邮箱', scope: 'internal', group: '邮件' },
    { slug: 'mail:send', name: '代发邮件', scope: 'internal', group: '邮件' },
    { slug: 'tunnels:read', name: '查看隧道', scope: 'both', group: '接入' },
    { slug: 'tunnels:write', name: '创建与管理隧道', scope: 'both', group: '接入' },
    { slug: 'webrtc:read', name: '查看 WebRTC', scope: 'both', group: '接入' },
    { slug: 'webrtc:issue', name: '签发 TURN 凭证', scope: 'both', group: '接入' },
    { slug: 'domains:read', name: '查看域名', scope: 'both', group: '接入' },
    { slug: 'domains:write', name: '申请与管理域名', scope: 'both', group: '接入' },
    { slug: 'chat.basic', name: '使用 Chat', scope: 'both', group: '应用' },
    { slug: 'dive:read', name: '读取 Dive 配置', scope: 'both', group: '应用' },
    { slug: 'dive:write', name: '写入 Dive 配置', scope: 'both', group: '应用' },
    { slug: 'tokenapi:read', name: '读取 TokenAPI 配置', scope: 'both', group: '应用' },
    { slug: 'tokenapi:write', name: '写入 TokenAPI 配置', scope: 'both', group: '应用' },
    { slug: 'tokenapi:reveal', name: '查看 TokenAPI 令牌明文', scope: 'both', group: '应用' },
    { slug: 'api.member', name: 'TokenAPI 成员设备', scope: 'both', group: '应用' },
    { slug: 'bugtracker:read', name: '查看错误监控', scope: 'internal', group: '集成' },
    { slug: 'bugtracker:write', name: '处理错误事件', scope: 'internal', group: '集成' },
    { slug: 'skills:read', name: '查看技能库', scope: 'internal', group: '集成' },
    { slug: 'skills:write', name: '管理技能库', scope: 'internal', group: '集成' },
    { slug: 'models:read', name: '查看模型管理', scope: 'internal', group: '集成' },
    { slug: 'models:write', name: '管理模型路由', scope: 'internal', group: '集成' },
    { slug: 'contact:read', name: '查看联系线索', scope: 'internal', group: '业务' },
    { slug: 'contact:write', name: '处理联系线索', scope: 'internal', group: '业务' }
  ];
  HC.CAP_BY_SLUG = {};
  HC.CAPS.forEach(function (c) { HC.CAP_BY_SLUG[c.slug] = c; });
  HC.CAP_GROUPS = ['账户与治理', '邮件', '接入', '应用', '集成', '业务'];
  HC.ALL_SLUGS = HC.CAPS.map(function (c) { return c.slug; });

  HC.REALM_LABEL = { internal: '内部', external: '外部' };
  HC.ACTOR_LABEL = { human: '人类', agent: 'AI 员工' };
  HC.ROLE_LABEL = { admin: '管理员', user: '成员' };
  HC.STATUS_LABEL = { active: '生效中', banned: '已禁用' };
  HC.ORG_ROLE_LABEL = { owner: '所有者', admin: '管理员', member: '成员' };
  HC.ORG_STATUS_LABEL = { active: '生效中', suspended: '已停用' };
  HC.PUBLISH_LABEL = { internal_only: '内部可用', beta: '尝鲜名单', public_on: '公开', public_off: '停止服务' };
  HC.PUBLISH_TONE = { internal_only: 'outline', beta: 'info', public_on: 'success', public_off: 'danger' };

  /* ---------- 员工（internal realm：人类 + AI 员工） ---------- */
  HC.EMPLOYEES = [
    { id: 'acc_1001', name: '陈屿', username: 'chenyu', realm: 'internal', actorKind: 'human', role: 'admin', status: 'active', contactName: '陈屿', contactEmail: 'chenyu@fde2e.com', contactPhone: '139 **** 0102', joinedAt: '2026-03-12', lastLogin: '2026-12-29 08:40', template: '管理员', direct: ['accounts:read', 'accounts:write', 'audit:read', 'capabilities:read', 'capabilities:write', 'invites:read', 'invites:write', 'settings:read', 'settings:write', 'mail.basic', 'mail:admin', 'mail:read', 'mail:write', 'mail:send', 'chat.basic', 'tunnels:read', 'tunnels:write', 'webrtc:read', 'webrtc:issue', 'domains:read', 'domains:write', 'bugtracker:read', 'bugtracker:write', 'skills:read', 'skills:write', 'models:read', 'models:write', 'contact:read', 'contact:write', 'dive:read', 'dive:write', 'tokenapi:read', 'tokenapi:write', 'tokenapi:reveal', 'api.member'] },
    { id: 'acc_1002', name: '沈知微', username: 'shenzhiwei', realm: 'internal', actorKind: 'human', role: 'admin', status: 'active', contactName: '沈知微', contactEmail: 'shenzhiwei@fde2e.com', contactPhone: '', joinedAt: '2026-04-02', lastLogin: '2026-12-29 09:05', template: '管理员', direct: ['accounts:read', 'accounts:write', 'audit:read', 'mail.basic', 'chat.basic', 'contact:read', 'contact:write'] },
    { id: 'acc_1003', name: '周启', username: 'zhouqi', realm: 'internal', actorKind: 'human', role: 'user', status: 'active', contactName: '周启', contactEmail: 'zhouqi@fde2e.com', contactPhone: '137 **** 8843', joinedAt: '2026-05-19', lastLogin: '2026-12-28 17:22', template: '内部员工默认', direct: ['mail.basic', 'chat.basic', 'tunnels:read', 'tunnels:write', 'webrtc:read', 'webrtc:issue'] },
    { id: 'acc_1004', name: '陆远', username: 'luyuan', realm: 'internal', actorKind: 'human', role: 'user', status: 'active', contactName: '陆远', contactEmail: 'luyuan@fde2e.com', contactPhone: '138 **** 1104', joinedAt: '2026-06-01', lastLogin: '2026-12-28 11:03', template: '内部员工默认', direct: ['mail.basic', 'chat.basic', 'tunnels:read', 'tunnels:write', 'webrtc:read', 'webrtc:issue', 'bugtracker:read'] },
    { id: 'acc_1005', name: '顾青', username: 'guqing', realm: 'internal', actorKind: 'human', role: 'user', status: 'banned', contactName: '顾青', contactEmail: 'guqing@fde2e.com', contactPhone: '', joinedAt: '2026-06-14', lastLogin: '2026-11-20 10:12', template: '内部员工默认', direct: ['mail.basic', 'chat.basic'] },
    { id: 'acc_1006', name: '苏黎', username: 'suli', realm: 'internal', actorKind: 'human', role: 'user', status: 'active', contactName: '苏黎', contactEmail: 'suli@fde2e.com', contactPhone: '', joinedAt: '2026-07-08', lastLogin: '2026-12-27 15:40', template: '内部员工默认', direct: ['mail.basic', 'chat.basic', 'tunnels:read', 'tunnels:write', 'webrtc:read', 'webrtc:issue'] },
    { id: 'acc_1007', name: '江澈', username: 'jiangche', realm: 'internal', actorKind: 'human', role: 'user', status: 'active', contactName: '江澈', contactEmail: 'jiangche@fde2e.com', contactPhone: '136 **** 2210', joinedAt: '2026-08-21', lastLogin: '2026-12-28 09:31', template: '内部员工默认', direct: ['mail.basic', 'chat.basic'] },
    { id: 'acc_1008', name: '闻溪', username: 'wenxi', realm: 'internal', actorKind: 'human', role: 'user', status: 'active', contactName: '闻溪', contactEmail: 'wenxi@fde2e.com', contactPhone: '', joinedAt: '2026-09-03', lastLogin: '2026-12-29 08:12', template: '内部员工默认', direct: ['mail.basic', 'chat.basic', 'tunnels:read', 'tunnels:write', 'webrtc:read', 'webrtc:issue'] },
    { id: 'acc_1009', name: '许知', username: 'xuzhi', realm: 'internal', actorKind: 'human', role: 'user', status: 'active', contactName: '许知', contactEmail: 'xuzhi@fde2e.com', contactPhone: '', joinedAt: '2026-09-17', lastLogin: '2026-12-26 14:05', template: '内部员工默认', direct: ['mail.basic', 'chat.basic'] },
    { id: 'acc_1010', name: '叶岚', username: 'yelan', realm: 'internal', actorKind: 'human', role: 'admin', status: 'active', contactName: '叶岚', contactEmail: 'yelan@fde2e.com', contactPhone: '135 **** 7781', joinedAt: '2026-10-01', lastLogin: '2026-12-29 07:58', template: '管理员', direct: ['accounts:read', 'accounts:write', 'audit:read', 'mail.basic', 'chat.basic'] },
    { id: 'acc_1011', name: '程野', username: 'chengye', realm: 'internal', actorKind: 'human', role: 'user', status: 'active', contactName: '程野', contactEmail: 'chengye@fde2e.com', contactPhone: '', joinedAt: '2026-10-12', lastLogin: '2026-12-27 18:44', template: '内部员工默认', direct: ['mail.basic', 'chat.basic'] },
    { id: 'acc_1012', name: '温言', username: 'wenyan', realm: 'internal', actorKind: 'human', role: 'user', status: 'banned', contactName: '温言', contactEmail: 'wenyan@fde2e.com', contactPhone: '', joinedAt: '2026-10-20', lastLogin: '2026-11-09 09:00', template: '内部员工默认', direct: ['mail.basic', 'chat.basic'] },
    { id: 'acc_1013', name: '祁安', username: 'qian', realm: 'internal', actorKind: 'human', role: 'user', status: 'active', contactName: '祁安', contactEmail: 'qian@fde2e.com', contactPhone: '', joinedAt: '2026-11-05', lastLogin: '2026-12-28 16:21', template: '内部员工默认', direct: ['mail.basic', 'chat.basic'] },
    { id: 'acc_1014', name: '阮清', username: 'ruanqing', realm: 'internal', actorKind: 'human', role: 'user', status: 'active', contactName: '阮清', contactEmail: 'ruanqing@fde2e.com', contactPhone: '', joinedAt: '2026-11-18', lastLogin: '2026-12-28 10:09', template: '内部员工默认', direct: ['mail.basic', 'chat.basic'] },
    { id: 'acc_1015', name: '小蜂', username: 'xiaofeng-agent', realm: 'internal', actorKind: 'agent', role: 'user', status: 'active', joinedAt: '2026-04-08', lastLogin: '2026-12-29 09:20', template: 'AI 员工基础', direct: ['mail.basic', 'chat.basic', 'tokenapi:read'] },
    { id: 'acc_1016', name: '蜂巢助理', username: 'hive-assistant', realm: 'internal', actorKind: 'agent', role: 'user', status: 'active', joinedAt: '2026-05-11', lastLogin: '2026-12-29 09:21', template: 'AI 员工基础', direct: ['mail.basic', 'chat.basic'] },
    { id: 'acc_1017', name: '报告机器人', username: 'report-bot', realm: 'internal', actorKind: 'agent', role: 'user', status: 'active', joinedAt: '2026-06-02', lastLogin: '2026-12-29 06:00', template: 'AI 员工基础', direct: ['mail.basic', 'chat.basic', 'bugtracker:read'] },
    { id: 'acc_1018', name: '工单助手', username: 'ticket-assistant', realm: 'internal', actorKind: 'agent', role: 'user', status: 'active', joinedAt: '2026-07-15', lastLogin: '2026-12-29 08:30', template: 'AI 员工基础', direct: ['mail.basic', 'chat.basic', 'contact:read'] },
    { id: 'acc_1019', name: '告警值班', username: 'oncall-agent', realm: 'internal', actorKind: 'agent', role: 'user', status: 'banned', joinedAt: '2026-08-04', lastLogin: '2026-12-01 03:12', template: 'AI 员工基础', direct: ['mail.basic', 'chat.basic'] },
    { id: 'acc_1020', name: '模型网关助手', username: 'model-gateway', realm: 'internal', actorKind: 'agent', role: 'user', status: 'active', joinedAt: '2026-09-10', lastLogin: '2026-12-29 07:30', template: 'AI 员工基础', direct: ['mail.basic', 'models:read'] },
    { id: 'acc_1021', name: '技能检索', username: 'skill-indexer', realm: 'internal', actorKind: 'agent', role: 'user', status: 'active', joinedAt: '2026-10-15', lastLogin: '2026-12-29 05:15', template: 'AI 员工基础', direct: ['skills:read'] },
    { id: 'acc_1022', name: '数据看板', username: 'dashboard-agent', realm: 'internal', actorKind: 'agent', role: 'user', status: 'active', joinedAt: '2026-11-01', lastLogin: '2026-12-29 08:00', template: 'AI 员工基础', direct: ['mail.basic', 'chat.basic'] },
    { id: 'acc_1023', name: '新员工待激活', username: 'liuyan', realm: 'internal', actorKind: 'human', role: 'user', status: 'active', contactName: '柳岩', contactEmail: 'liuyan@fde2e.com', contactPhone: '', joinedAt: '2026-12-28', lastLogin: '从未登录', mustChangePassword: true, template: '内部员工默认', direct: ['chat.basic'] }
  ];

  /* ---------- 客户（external realm human） ---------- */
  HC.CUSTOMERS = [
    { id: 'acc_2001', name: '林晓', username: 'linxiao', realm: 'external', status: 'active', orgs: ['org-ys', 'org-ba'], type: 'personal', apps: ['chat'], template: '客户默认', createdVia: 'open', joinedAt: '2026-10-12', lastLogin: '2026-12-28 09:12', direct: ['chat.basic', 'api.member'] },
    { id: 'acc_2002', name: '苏禾', username: 'suhe', realm: 'external', status: 'active', orgs: ['org-ys'], type: 'personal', apps: ['chat'], template: '客户默认', createdVia: 'invite', joinedAt: '2026-10-18', lastLogin: '2026-12-27 14:30', direct: ['chat.basic'] },
    { id: 'acc_2003', name: '顾言', username: 'guyan', realm: 'external', status: 'active', orgs: ['org-ys'], type: 'personal', apps: ['chat'], template: '客户默认', createdVia: 'invite', joinedAt: '2026-11-04', lastLogin: '2026-12-26 10:02', direct: ['chat.basic'] },
    { id: 'acc_2004', name: '周明', username: 'zhouming', realm: 'external', status: 'active', orgs: ['org-ba'], type: 'personal', apps: ['chat'], template: '客户默认', createdVia: 'open', joinedAt: '2026-09-01', lastLogin: '2026-12-28 18:10', direct: ['chat.basic'] },
    { id: 'acc_2005', name: '唐棠', username: 'tangtang', realm: 'external', status: 'active', orgs: ['org-qh'], type: 'personal', apps: ['chat', 'tokenapi'], template: '企业席位', createdVia: 'admin', joinedAt: '2026-08-20', lastLogin: '2026-12-29 08:55', direct: ['chat.basic', 'api.member'] },
    { id: 'acc_2006', name: '沈墨', username: 'shenmo', realm: 'external', status: 'active', orgs: [], type: 'personal', apps: ['chat'], template: '客户默认', createdVia: 'open', joinedAt: '2026-11-22', lastLogin: '2026-12-28 21:17', direct: ['chat.basic'] },
    { id: 'acc_2007', name: '何放', username: 'hefang', realm: 'external', status: 'active', orgs: [], type: 'personal', apps: [], template: '客户默认', createdVia: 'lead', joinedAt: '2026-12-26', lastLogin: '从未登录', direct: [] },
    { id: 'acc_2008', name: '高屿', username: 'gaoyu', realm: 'external', status: 'banned', orgs: [], type: 'personal', apps: [], template: '客户默认', createdVia: 'open', joinedAt: '2026-09-12', lastLogin: '2026-11-01 12:00', direct: ['chat.basic'] },
    { id: 'acc_2009', name: '许砚', username: 'xuyan', realm: 'external', status: 'active', orgs: ['org-yq'], type: 'personal', apps: ['chat'], template: '客户默认', createdVia: 'admin', joinedAt: '2026-07-07', lastLogin: '2026-12-20 10:40', direct: ['chat.basic'] },
    { id: 'acc_2010', name: '白露', username: 'bailu', realm: 'external', status: 'active', orgs: ['org-qh'], type: 'personal', apps: ['chat'], template: '企业席位', createdVia: 'invite', joinedAt: '2026-09-25', lastLogin: '2026-12-27 09:48', direct: ['chat.basic'] },
    { id: 'acc_2011', name: '方舟', username: 'fangzhou', realm: 'external', status: 'active', orgs: ['org-qh'], type: 'personal', apps: ['chat', 'tokenapi'], template: '企业席位', createdVia: 'invite', joinedAt: '2026-10-08', lastLogin: '2026-12-28 13:22', direct: ['chat.basic', 'api.member'] },
    { id: 'acc_2012', name: '陈默', username: 'chenmo', realm: 'external', status: 'active', orgs: ['org-qh'], type: 'personal', apps: ['chat'], template: '客户默认', createdVia: 'open', joinedAt: '2026-11-30', lastLogin: '2026-12-29 08:03', direct: ['chat.basic'] },
    { id: 'acc_2013', name: '林知夏', username: 'linzhixia', realm: 'external', status: 'active', orgs: ['org-qh'], type: 'personal', apps: ['chat'], template: '客户默认', createdVia: 'invite', joinedAt: '2026-12-02', lastLogin: '2026-12-25 19:10', direct: ['chat.basic'] },
    { id: 'acc_2014', name: '赵宁', username: 'zhaoning', realm: 'external', status: 'active', orgs: ['org-qh'], type: 'personal', apps: ['chat'], template: '客户默认', createdVia: 'invite', joinedAt: '2026-12-12', lastLogin: '2026-12-28 22:31', direct: ['chat.basic'] },
    { id: 'acc_2015', name: '孙野', username: 'sunye', realm: 'external', status: 'active', orgs: [], type: 'personal', apps: ['chat'], template: '客户默认', createdVia: 'open', joinedAt: '2026-12-18', lastLogin: '2026-12-29 07:05', direct: ['chat.basic'] },
    { id: 'acc_2016', name: '方圆', username: 'fangyuan', realm: 'external', status: 'banned', orgs: [], type: 'personal', apps: [], template: '客户默认', createdVia: 'open', joinedAt: '2026-10-02', lastLogin: '2026-11-28 08:00', direct: ['chat.basic'] }
  ];
  HC.CUSTOMER_BY_ID = {};
  HC.CUSTOMERS.forEach(function (c) { HC.CUSTOMER_BY_ID[c.id] = c; });

  /* ---------- 组织（external 企业客户） ---------- */
  HC.ORGS = [
    {
      id: 'org-ys', name: '远山设计', slug: 'yuanshan-design', status: 'active', ownerId: 'acc_2001', seatLimit: 5, createdBy: '林晓', createdAt: '2026-10-12',
      members: [
        { accountId: 'acc_2001', role: 'owner', status: 'active', joinedAt: '2026-10-12', expiresAt: null },
        { accountId: 'acc_2002', role: 'admin', status: 'active', joinedAt: '2026-10-18', expiresAt: null },
        { accountId: 'acc_2003', role: 'member', status: 'active', joinedAt: '2026-11-04', expiresAt: '2027-11-04' },
        { accountId: 'acc_2007', role: 'member', status: 'suspended', joinedAt: '2026-12-26', expiresAt: null }
      ],
      invitations: [
        { id: 'inv_ys_1', target: 'zhaoning@example.com', role: 'member', template: '客户默认', expiresAt: '2027-01-10', status: 'active', usedCount: 0, maxUses: 1, hint: 'zhao…' },
        { id: 'inv_ys_2', target: 'shenmo@example.com', role: 'admin', template: '客户默认', expiresAt: '2026-12-01', status: 'expired', usedCount: 0, maxUses: 1, hint: 'shen…' }
      ],
      orgCaps: [
        { slug: 'chat.basic', source: 'template', template: '企业席位', expiresAt: null },
        { slug: 'api.member', source: 'template', template: '企业席位', expiresAt: null }
      ],
      apps: [
        { key: 'chat', status: 'active', source: 'admin', template: '客户默认', grantedAt: '2026-10-12' },
        { key: 'tokenapi', status: 'active', source: 'admin', template: '企业席位', grantedAt: '2026-11-20' }
      ]
    },
    {
      id: 'org-ba', name: '北岸酒店', slug: 'beian-hotel', status: 'active', ownerId: 'acc_2004', seatLimit: 3, createdBy: '周明', createdAt: '2026-09-01',
      members: [
        { accountId: 'acc_2004', role: 'owner', status: 'active', joinedAt: '2026-09-01', expiresAt: null },
        { accountId: 'acc_2001', role: 'member', status: 'active', joinedAt: '2026-09-06', expiresAt: null }
      ],
      invitations: [],
      orgCaps: [{ slug: 'chat.basic', source: 'template', template: '企业席位', expiresAt: null }],
      apps: [{ key: 'chat', status: 'active', source: 'admin', template: '客户默认', grantedAt: '2026-09-01' }]
    },
    {
      id: 'org-qh', name: '青禾餐饮', slug: 'qinghe-canyin', status: 'active', ownerId: 'acc_2005', seatLimit: 8, createdBy: '唐棠', createdAt: '2026-08-20',
      members: [
        { accountId: 'acc_2005', role: 'owner', status: 'active', joinedAt: '2026-08-20', expiresAt: null },
        { accountId: 'acc_2010', role: 'admin', status: 'active', joinedAt: '2026-09-25', expiresAt: null },
        { accountId: 'acc_2011', role: 'member', status: 'active', joinedAt: '2026-10-08', expiresAt: '2027-10-08' },
        { accountId: 'acc_2012', role: 'member', status: 'active', joinedAt: '2026-11-30', expiresAt: null },
        { accountId: 'acc_2013', role: 'member', status: 'active', joinedAt: '2026-12-02', expiresAt: null },
        { accountId: 'acc_2014', role: 'member', status: 'active', joinedAt: '2026-12-12', expiresAt: null }
      ],
      invitations: [
        { id: 'inv_qh_1', target: 'linzhixia@example.com', role: 'member', template: '企业席位', expiresAt: '2027-01-15', status: 'active', usedCount: 0, maxUses: 3, hint: 'linz…' }
      ],
      orgCaps: [
        { slug: 'chat.basic', source: 'template', template: '企业席位', expiresAt: null },
        { slug: 'api.member', source: 'template', template: '企业席位', expiresAt: null }
      ],
      apps: [
        { key: 'chat', status: 'active', source: 'admin', template: '企业席位', grantedAt: '2026-08-20' },
        { key: 'tokenapi', status: 'active', source: 'admin', template: '企业席位', grantedAt: '2026-09-10' }
      ]
    },
    {
      id: 'org-yq', name: '云栖民宿', slug: 'yunqi-minsu', status: 'suspended', ownerId: 'acc_2009', seatLimit: 2, createdBy: '许砚', createdAt: '2026-07-07',
      members: [
        { accountId: 'acc_2009', role: 'owner', status: 'suspended', joinedAt: '2026-07-07', expiresAt: null }
      ],
      invitations: [],
      orgCaps: [],
      apps: [{ key: 'chat', status: 'revoked', source: 'admin', template: '客户默认', grantedAt: '2026-07-07' }]
    }
  ];
  HC.ORG_BY_ID = {};
  HC.ORGS.forEach(function (o) { HC.ORG_BY_ID[o.id] = o; });

  /* ---------- 组织创建申请（external 用户提交 → Hive 管理员审核） ---------- */
  HC.ORG_REQUESTS = [
    { id: 'oreq_1', requesterId: 'acc_2006', name: '沈墨工作室', note: '个人设计业务，需要团队协作使用 Chat 与 TokenAPI', status: 'pending', createdAt: '2026-12-28 21:40' },
    { id: 'oreq_2', requesterId: 'acc_2015', name: '野行摄影', note: '3 人摄影工作室', status: 'pending', createdAt: '2026-12-29 08:15' },
    { id: 'oreq_3', requesterId: 'acc_2007', name: '何放工作室', note: '承接外部咨询项目', status: 'rejected', rejectReason: '名称与已有客户业务冲突，请补充用途后重新申请', reviewedBy: '陈屿', reviewedAt: '2026-12-26 10:20', createdAt: '2026-12-25 16:02' },
    { id: 'oreq_4', requesterId: 'acc_2001', name: '远山设计', note: '设计团队协作', status: 'approved', orgId: 'org-ys', reviewedBy: '陈屿', reviewedAt: '2026-10-12 10:05', createdAt: '2026-10-12 09:30' },
    { id: 'oreq_5', requesterId: 'acc_2004', name: '北岸酒店', note: '酒店内部协作', status: 'approved', orgId: 'org-ba', reviewedBy: '陈屿', reviewedAt: '2026-09-01 11:20', createdAt: '2026-09-01 09:10' },
    { id: 'oreq_6', requesterId: 'acc_2002', name: '苏禾工作室', note: '暂不需要', status: 'withdrawn', createdAt: '2026-12-18 14:05' }
  ];
  HC.ORG_REQUEST_BY_ID = {};
  HC.ORG_REQUESTS.forEach(function (r) { HC.ORG_REQUEST_BY_ID[r.id] = r; });

  /* ---------- 应用目录（分类、状态、默认模板、白名单、beta 名单） ---------- */
  HC.APPS = [
    { key: 'chat', name: 'Chat', category: '产品应用', icon: 'message-square', state: 'public_on', realmScope: 'both', route: '/apps/chat', defaultTemplate: '客户默认', whitelist: ['chat.basic'], desc: '团队对话与编程助手，支持 Accounts 统一登录。', subjects: [], stopRule: 'chat', stopImpact: ['立即吊销全部外部客户的 Chat 会话，正在进行的对话中断。', '拒绝新的外部登录换取会话；内部员工仍可管理与迭代使用。', '恢复公开后，外部客户需要重新登录并重新确认授权。'] },
    { key: 'tokenapi', name: 'TokenAPI', category: '产品应用', icon: 'terminal', state: 'public_on', realmScope: 'both', route: '/apps/token-api', defaultTemplate: '企业席位', whitelist: ['tokenapi:read', 'tokenapi:write', 'tokenapi:reveal', 'api.member'], desc: '模型调用接入服务，为组织成员签发设备令牌。', subjects: [], stopRule: 'tokenapi', stopImpact: ['吊销全部外部成员的设备令牌，在线成员连接断开（关闭码 4001）。', '拒绝访客授权码、配置模板、REST 调用与成员登录。', '内部管理面与配置数据保留，恢复后外部成员需重新登录。'] },
    { key: 'dive', name: 'Dive 远程配置', category: '产品应用', icon: 'radio', state: 'beta', realmScope: 'both', route: '/apps/dive', defaultTemplate: '企业席位', whitelist: ['dive:read', 'dive:write'], desc: '远程配置设备注册与同步；尝鲜名单内的主体或组织可用。', subjects: [{ type: 'org', id: 'org-ys', label: '远山设计（组织）' }, { type: 'org', id: 'org-qh', label: '青禾餐饮（组织）' }], stopRule: 'dive', stopImpact: ['拒绝外部设备注册与同步，配置读写返回 403（可读）。', '不删除任何设备与配置数据。'] },
    { key: 'bugsink', name: 'Bugsink', category: '集成服务', icon: 'bug', state: 'internal_only', realmScope: 'internal', route: '/apps/bugsink', defaultTemplate: '内部员工默认', whitelist: ['bugtracker:read', 'bugtracker:write'], desc: '错误追踪与事件归集，仅内部员工可用。', subjects: [], stopRule: 'generic', stopImpact: ['外部客户不可见（internal_only 已隐藏入口）。', '内部排障入口保留。'] },
    { key: 'skills', name: 'Skills 技能库', category: '集成服务', icon: 'wrench', state: 'internal_only', realmScope: 'internal', route: '/apps/skills', defaultTemplate: '内部员工默认', whitelist: ['skills:read', 'skills:write'], desc: '技能库管理，仅内部员工可用。', subjects: [], stopRule: 'generic', stopImpact: ['外部客户不可见。', '内部技能检索与安装保留。'] },
    { key: 'magpie', name: 'Magpie 服务', category: '集成服务', icon: 'database', state: 'internal_only', realmScope: 'internal', route: '/apps/magpie', defaultTemplate: '内部员工默认', whitelist: ['models:read'], desc: 'AI 服务绑定与转发，仅内部员工可用。', subjects: [], stopRule: 'generic', stopImpact: ['外部客户不可见。', '内部转发配置保留。'] },
    { key: 'models', name: '模型管理', category: '集成服务', icon: 'waypoints', state: 'internal_only', realmScope: 'internal', route: '/apps/models', defaultTemplate: '内部员工默认', whitelist: ['models:read', 'models:write'], desc: '模型供应商与路由管理。', subjects: [], stopRule: 'generic', stopImpact: ['外部客户不可见。', '内部模型路由保留。'] },
    { key: 'contact', name: '联系线索', category: '业务模块', icon: 'inbox', state: 'internal_only', realmScope: 'internal', route: '/contact', defaultTemplate: '内部员工默认', whitelist: ['contact:read', 'contact:write'], desc: '官网联系表单与线索收件箱。', subjects: [], stopRule: 'generic', stopImpact: ['外部客户不可见。', '内部线索收件箱保留。'] },
    { key: 'tunnels', name: '隧道与域名自助', category: '接入应用', icon: 'globe', state: 'public_off', realmScope: 'both', route: '/tunnels', defaultTemplate: '客户默认', whitelist: ['tunnels:read', 'tunnels:write', 'domains:read', 'domains:write', 'webrtc:read', 'webrtc:issue'], desc: '隧道、域名自助与 WebRTC 接入；已停止对客户开放。', subjects: [], stopRule: 'tunnels', stopImpact: ['外部客户入口隐藏，拒绝新授权与既有授权续用。', '既有外部隧道与域名停止转发；内部工程隧道保留。', '恢复公开后，外部客户需重新授权。'] },
    { key: 'webrtc', name: 'WebRTC 接入', category: '接入应用', icon: 'radio', state: 'internal_only', realmScope: 'both', route: '/webrtc', defaultTemplate: '内部员工默认', whitelist: ['webrtc:read', 'webrtc:issue'], desc: 'TURN 凭证与信令接入，默认对客户关闭。', subjects: [], stopRule: 'generic', stopImpact: ['外部客户不可见。', '内部 WebRTC 接入保留。'] }
  ];
  HC.APP_BY_KEY = {};
  HC.APPS.forEach(function (a) { HC.APP_BY_KEY[a.key] = a; });
  HC.APP_CATEGORIES = ['产品应用', '集成服务', '业务模块', '接入应用'];
  HC.APP_CATEGORY_DESC = {
    '产品应用': '面向最终用户的成套应用，统一经 Accounts 登录。',
    '集成服务': '内部与业务集成服务，默认仅内部可用。',
    '业务模块': '可委派给团队的业务模块。',
    '接入应用': '隧道、域名与 WebRTC 等自助接入，默认对客户关闭。'
  };

  /* ---------- 权限模板 ---------- */
  HC.TEMPLATES = [
    { id: 'tpl_customer_default', name: '客户默认', description: '外部客户注册后的默认识别能力；不包含任何内部能力。', scope: 'external', slugs: ['chat.basic'], builtin: true, createdBy: '系统种子', updatedAt: '2026-10-01', usedBy: 68 },
    { id: 'tpl_enterprise_seat', name: '企业席位', description: '企业组织成员的席位基线；套到组织时不覆盖成员自身授权。', scope: 'external', slugs: ['chat.basic'], builtin: true, createdBy: '系统种子', updatedAt: '2026-10-01', usedBy: 23 },
    { id: 'tpl_employee_default', name: '内部员工默认', description: '内部员工入职基线：工作邮箱、Chat 与基础接入能力。', scope: 'internal', slugs: ['mail.basic', 'chat.basic', 'tunnels:read', 'tunnels:write', 'webrtc:read', 'webrtc:issue'], builtin: true, createdBy: '系统种子', updatedAt: '2026-10-01', usedBy: 14 },
    { id: 'tpl_admin', name: '管理员', description: '全部 slug；只能套给 internal admin，不能套给非 admin。', scope: 'internal', slugs: HC.ALL_SLUGS.slice(), builtin: true, createdBy: '系统种子', updatedAt: '2026-10-01', usedBy: 4 },
    { id: 'tpl_member_ai', name: 'AI 员工基础', description: 'AI 员工账号（actor_kind=agent）的标准能力包。', scope: 'internal', slugs: ['mail.basic', 'chat.basic'], builtin: false, createdBy: '陈屿', updatedAt: '2026-11-12', usedBy: 8 },
    { id: 'tpl_support', name: '客服协作', description: '客服团队共享 Chat 与只读 TokenAPI 配置。', scope: 'external', slugs: ['chat.basic', 'tokenapi:read'], builtin: false, createdBy: '沈知微', updatedAt: '2026-12-05', usedBy: 6 },
    { id: 'tpl_collab', name: '协作基础', description: '跨内部与外部客户的通用协作包；套到外部时自动跳过内部能力。', scope: 'both', slugs: ['mail.basic', 'chat.basic', 'api.member', 'bugtracker:read'], builtin: false, createdBy: '陈屿', updatedAt: '2026-12-18', usedBy: 3 },
    { id: 'tpl_trial', name: '尝鲜试用', description: 'Dive 尝鲜名单外客户的只读试用包（演示模板）。', scope: 'external', slugs: ['dive:read'], builtin: false, createdBy: '沈知微', updatedAt: '2026-12-22', usedBy: 1 }
  ];
  HC.TEMPLATE_BY_ID = {};
  HC.TEMPLATES.forEach(function (t) { HC.TEMPLATE_BY_ID[t.id] = t; });

  /* ---------- 联系线索（线索转客户） ---------- */
  HC.LEADS = [
    { id: 'lead_3001', name: '顾南', contact: 'gunan@example.com', phone: '138 **** 5520', subject: '企业版试用咨询', message: '我们在做民宿集群，想了解 Chat 与企业席位怎么开通。', submittedAt: '2026-12-27 10:22', status: 'new', customerId: null, source: '官网联系表单' },
    { id: 'lead_3002', name: '宋予', contact: 'songyu@example.com', phone: '', subject: 'TokenAPI 接入', message: '需要给团队 6 个成员签发设备令牌，已有组织。', submittedAt: '2026-12-26 16:05', status: 'new', customerId: null, source: '官网联系表单' },
    { id: 'lead_3003', name: '何放', contact: 'hefang@example.com', phone: '139 **** 0177', subject: '联系方式', message: '想先注册个人账号试用 Chat。', submittedAt: '2026-12-26 09:40', status: 'converted', customerId: 'acc_2007', source: '官网联系表单' },
    { id: 'lead_3004', name: '梁知', contact: 'liangzhi@example.com', phone: '', subject: '合作咨询', message: '酒店前台需要统一登录与工作邮箱建议。', submittedAt: '2026-12-25 14:18', status: 'new', customerId: null, source: '官网联系表单' },
    { id: 'lead_3005', name: '闻笙', contact: 'wensheng@example.com', phone: '137 **** 6602', subject: 'Dive 尝鲜', message: '希望加入 Dive 尝鲜名单。', submittedAt: '2026-12-24 11:03', status: 'new', customerId: null, source: '官网联系表单' },
    { id: 'lead_3006', name: '贺霖', contact: 'helin@example.com', phone: '', subject: '企业版试用咨询', message: '10 人团队，希望了解席位上限。', submittedAt: '2026-12-23 19:31', status: 'closed', customerId: null, source: '官网联系表单' },
    { id: 'lead_3007', name: '方舟', contact: 'fangzhou@example.com', phone: '', subject: '已开户老客户', message: '咨询发票问题。', submittedAt: '2026-12-22 08:12', status: 'converted', customerId: 'acc_2011', source: '官网联系表单' }
  ];

  /* ---------- 员工邀请注册 ---------- */
  HC.INVITES = [
    { id: 'reginv_1', target: 'liuyan@fde2e.com', username: 'liuyan', actorKind: 'human', role: 'user', template: '内部员工默认', status: 'active', expiresAt: '2027-01-05', createdBy: '陈屿', used: false, hint: 'in_…9f2a' },
    { id: 'reginv_2', target: 'ruanqing@fde2e.com', username: 'ruanqing', actorKind: 'human', role: 'user', template: '内部员工默认', status: 'used', expiresAt: '2026-11-20', createdBy: '陈屿', used: true, hint: 'in_…3ac1' },
    { id: 'reginv_3', target: 'new-agent@fde2e.com', username: 'doc-assistant', actorKind: 'agent', role: 'user', template: 'AI 员工基础', status: 'active', expiresAt: '2027-01-12', createdBy: '沈知微', used: false, hint: 'in_…e07b' },
    { id: 'reginv_4', target: 'xuzhi@fde2e.com', username: 'xuzhi', actorKind: 'human', role: 'user', template: '内部员工默认', status: 'expired', expiresAt: '2026-09-16', createdBy: '陈屿', used: false, hint: 'in_…b511' }
  ];

  /* ---------- 邮箱（员工工作邮箱） ---------- */
  HC.MAILBOXES = [
    { id: 'mb_1', address: 'chenyu@fde2e.com', ownerId: 'acc_1001', status: 'active', quota: '2.1 / 10 GB', createdAt: '2026-03-12', lastSync: '2026-12-29 09:05' },
    { id: 'mb_2', address: 'shenzhiwei@fde2e.com', ownerId: 'acc_1002', status: 'active', quota: '1.4 / 10 GB', createdAt: '2026-04-02', lastSync: '2026-12-29 09:04' },
    { id: 'mb_3', address: 'zhouqi@fde2e.com', ownerId: 'acc_1003', status: 'active', quota: '0.6 / 10 GB', createdAt: '2026-05-19', lastSync: '2026-12-29 09:01' },
    { id: 'mb_4', address: 'guqing@fde2e.com', ownerId: 'acc_1005', status: 'disabled', quota: '0.2 / 10 GB', createdAt: '2026-06-14', lastSync: '2026-11-20 10:11' },
    { id: 'mb_5', address: 'xiaofeng-agent@fde2e.com', ownerId: 'acc_1015', status: 'active', quota: '3.8 / 20 GB', createdAt: '2026-04-08', lastSync: '2026-12-29 08:55' },
    { id: 'mb_6', address: 'report-bot@fde2e.com', ownerId: 'acc_1017', status: 'active', quota: '0.9 / 10 GB', createdAt: '2026-06-02', lastSync: '2026-12-29 06:00' },
    { id: 'mb_7', address: 'hive-assistant@fde2e.com', ownerId: 'acc_1016', status: 'active', quota: '1.2 / 10 GB', createdAt: '2026-05-11', lastSync: '2026-12-29 09:02' },
    { id: 'mb_8', address: 'liuyan@fde2e.com', ownerId: 'acc_1023', status: 'pending', quota: '0 / 10 GB', createdAt: '2026-12-28', lastSync: '待首次登录' }
  ];

  /* ---------- 审计日志（演示） ---------- */
  HC.AUDIT = [
    { id: 'ev_9001', at: '2026-12-29 09:21', actor: '陈屿', action: 'app.state.change', target: '应用 Dive 远程配置，状态尝鲜名单', detail: 'internal_only → beta，名单追加组织：青禾餐饮' },
    { id: 'ev_9002', at: '2026-12-29 09:12', actor: '系统', action: 'permission-template.apply', target: '组织 青禾餐饮，模板 企业席位', detail: 'mode=append，added 0 / skipped 0 / unchanged 2' },
    { id: 'ev_9003', at: '2026-12-29 08:40', actor: '陈屿', action: 'employee.create', target: '员工 柳岩（liuyan）', detail: 'actorKind=human，template=内部员工默认，mustChangePassword=true' },
    { id: 'ev_9004', at: '2026-12-28 17:22', actor: '沈知微', action: 'employee.role.change', target: '员工 叶岚（yelan）', detail: 'user → admin' },
    { id: 'ev_9005', at: '2026-12-28 15:10', actor: '陈屿', action: 'org.member.role.change', target: '组织 远山设计，苏禾', detail: 'member → admin' },
    { id: 'ev_9006', at: '2026-12-28 11:02', actor: '陈屿', action: 'lead.convert', target: '线索 何放 → 客户 acc_2007', detail: 'createdVia=lead，开户路径：生成初始密码' },
    { id: 'ev_9007', at: '2026-12-27 16:45', actor: '沈知微', action: 'customer.status.change', target: '客户 高屿', detail: 'active → banned' },
    { id: 'ev_9008', at: '2026-12-27 10:20', actor: '陈屿', action: 'app.state.change', target: '应用 隧道与域名自助，状态停止服务', detail: 'public_on → public_off，吊销外部会话 12 个' },
    { id: 'ev_9009', at: '2026-12-26 09:50', actor: '系统', action: 'org.invitation.create', target: '组织 远山设计，邀请 zhao…', detail: 'role=member，expiresAt=2027-01-10，workshops 不预占席位' },
    { id: 'ev_9010', at: '2026-12-25 18:30', actor: '陈屿', action: 'employee.reset-password', target: '员工 江澈（jiangche）', detail: '一次性初始密码已展示，mustChangePassword=true' },
    { id: 'ev_9011', at: '2026-12-24 14:12', actor: '陈屿', action: 'permission-template.update', target: '模板 客服协作', detail: 'slugs 追加 tokenapi:read；不追溯已套用主体' },
    { id: 'ev_9012', at: '2026-12-23 10:05', actor: '沈知微', action: 'org.suspend', target: '组织 云栖民宿', detail: 'active → suspended，释放席位 1 / 2，暂停组织能力 0 项' }
  ];

  /* ---------- 各状态 × realm 矩阵（状态页展示，取自 app-catalog spec） ---------- */
  HC.MATRIX = [
    { state: 'internal_only', label: '内部可用', internal: '可用（需能力）', external: '隐藏入口，直访 403', beta: '—' },
    { state: 'beta', label: '尝鲜名单', internal: '可用（需能力）', external: '仅名单内主体或所属 active 组织可用，名单外 403', beta: '名单可含主体 / 组织' },
    { state: 'public_on', label: '公开', internal: '可用（需能力）', external: '按应用授权与能力可用', beta: '—' },
    { state: 'public_off', label: '停止服务', internal: '仍可管理与迭代使用', external: '隐藏入口、拒绝新授权，按各应用契约吊销凭证', beta: '—' }
  ];
})();
