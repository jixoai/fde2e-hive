/* Hive 管理端设计原型 —— 对话框（全部以原生 <dialog> + showModal 呈现） */
(function () {
  'use strict';
  const HC = window.HC;
  const D = HC.dialogs = HC.dialogs || {};
  const esc = HC.esc, icon = HC.icon;

  function formOpen(attrs) {
    return '<form class="dialog-form" data-form="' + attrs + '">';
  }
  function foot(cancelLabel, submitLabel, submitIcon, danger, submitAttrs) {
    return '<div class="dialog-foot"><button type="button" class="btn btn-outline" data-action="dialog-cancel">' + esc(cancelLabel || '取消') + '</button>' +
      '<button type="submit" class="btn ' + (danger ? 'btn-danger' : 'btn-primary') + '"' + HC.attrs(submitAttrs || {}) + '>' + (submitIcon ? icon(submitIcon) : '') + esc(submitLabel) + '</button></div>';
  }

  D.unknown = function () { return { title: '未知对话框', body: '<p>无内容。</p>' }; };

  /* ---------- 创建员工（人类 / AI 员工） ---------- */
  D['employee-create'] = function (d) {
    const kind = d.kind === 'agent' ? 'agent' : 'human';
    const title = kind === 'agent' ? '创建 AI 员工' : '创建人类员工';
    const desc = '';
    const body = formOpen('employee-create') +
      '<div class="form-section"><div class="form-section-title">主体类型</div><div class="choice-stack">' +
        '<label class="choice"><input type="radio" name="kind" value="human" data-action="emp-kind"' + (kind === 'human' ? ' checked' : '') + '><span class="choice-text"><span class="choice-title">人类员工（human）</span></span></label>' +
        '<label class="choice"><input type="radio" name="kind" value="agent" data-action="emp-kind"' + (kind === 'agent' ? ' checked' : '') + '><span class="choice-text"><span class="choice-title">AI 员工（agent）</span></span></label>' +
      '</div></div>' +
      '<div class="field"><label class="field-label" for="empName">显示姓名</label><input class="input" id="empName" name="name" type="text" placeholder="' + (kind === 'agent' ? '例如：报告机器人' : '例如：柳岩') + '" autocomplete="off" data-autofocus required></div>' +
      '<div class="field-row">' +
        '<div class="field"><label class="field-label" for="empUsername">用户名</label><input class="input" id="empUsername" name="username" type="text" placeholder="' + (kind === 'agent' ? '例如：report-bot' : '例如：liuyan') + '" autocomplete="off" required></div>' +
        '<div class="field"><label class="field-label" for="empRole">角色</label><span class="select-wrap"><select class="select" id="empRoleNew" name="role"><option value="user">成员（user）</option>' + (kind === 'human' ? '<option value="admin">管理员（admin）</option>' : '') + '</select>' + icon('chevron-down') + '</span>' + (kind === 'agent' ? '' : '') + '</div>' +
      '</div>' +
      (kind === 'human'
        ? '<div class="form-section"><div class="form-section-title">联系方式（可选）</div><div class="field-row">' +
            '<div class="field"><label class="field-label" for="empContactName">社会身份姓名 <span class="meta-line">可选</span></label><input class="input" id="empContactName" name="contactName" type="text" autocomplete="off" placeholder="证件/合同用名，如无则不填"></div>' +
            '<div class="field"><label class="field-label" for="empContactPhone">联系电话 <span class="meta-line">可选</span></label><input class="input" id="empContactPhone" name="contactPhone" type="tel" autocomplete="off" placeholder="仅记录与脱敏展示"></div>' +
          '</div>' +
          '<div class="field"><label class="field-label" for="empContactEmail">联系邮箱 <span class="meta-line">可选</span></label><input class="input" id="empContactEmail" name="contactEmail" type="email" autocomplete="off" placeholder="工作邮箱在创建后由邮箱 reconciler 自动开通"></div></div>'
        : '') +
      '<div class="field"><label class="field-label" for="empTemplate">初始权限模板</label><span class="select-wrap"><select class="select" id="empTemplate" name="template"><option value="tpl_employee_default">内部员工默认（工作邮箱 + Chat + 接入）</option>' + (kind === 'agent' ? '<option value="tpl_member_ai">AI 员工基础（mail.basic + chat.basic）</option><option value="tpl_admin" disabled>管理员（不能套给非 admin）</option>' : '') + '</select>' + icon('chevron-down') + '</span></div>' +
      foot('取消', kind === 'agent' ? '创建 AI 员工' : '创建员工', 'user-plus') + '</form>';
    return { title: title, desc: desc, body: body };
  };

  /* ---------- 更改员工角色 ---------- */
  D['employee-role'] = function (d) {
    const e = HC.empById(d.id) || HC.EMPLOYEES[0];
    const isSelf = e.id === HC.CURRENT_ADMIN.id;
    const nonHuman = e.actorKind !== 'human';
    const body = formOpen('employee-role') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + HC.avatar(e.name, { icon: e.actorKind === 'agent' ? 'bot' : null }) + '<span class="cell-strong">' + esc(e.name) + '</span><span class="cell-muted mono">' + esc(e.username) + '</span></div>' + (e.actorKind === 'agent' ? HC.badge('AI 员工', 'info', 'bot') : HC.badge('人类', '')) + '</div>' +
      (nonHuman ? '<div class="alert alert-warning">' + icon('triangle-inline') + '<div class="alert-body"><div>AI 员工不能设为管理员：role=admin 必须满足 realm=internal 且 actor_kind=human。此处的「管理员」选项不可用。</div></div></div>' : '') +
      '<div class="field"><span class="field-label" id="roleChangeLabel">新角色</span><div class="choice-stack" role="radiogroup" aria-labelledby="roleChangeLabel">' +
        '<label class="choice"><input type="radio" name="role" value="user"' + (e.role === 'user' ? ' checked' : '') + '><span class="choice-text"><span class="choice-title">成员（user）</span></span></label>' +
        '<label class="choice"><input type="radio" name="role" value="admin"' + (e.role === 'admin' ? ' checked' : '') + (nonHuman ? ' disabled' : '') + '><span class="choice-text"><span class="choice-title">管理员（admin）</span></span></label>' +
      '</div></div>' +
      (isSelf ? '<div class="alert alert-warning">' + icon('triangle-alert') + '<div class="alert-body"><div>你正在修改自己的角色。降级后下一次请求将失去管理端访问；请确保还有另一位管理员可用。</div></div></div>' : '') +
      foot('取消', '保存角色', 'check') + '</form>';
    return { title: '更改角色 ' + e.name, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 重置员工凭证 → 一次性初始密码 ---------- */
  D['employee-reset'] = function (d) {
    const e = HC.empById(d.id) || HC.EMPLOYEES[0];
    const body = formOpen('employee-reset') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + HC.avatar(e.name, { icon: e.actorKind === 'agent' ? 'bot' : null }) + '<span class="cell-strong">' + esc(e.name) + '</span><span class="cell-muted mono">' + esc(e.username) + '</span></div>' + HC.statusBadge(e.status) + '</div>' +
      '<div class="alert alert-warning" role="note">' + icon('triangle-alert') + '<div class="alert-body"><div>重置后该员工所有会话立即失效，必须使用新的一次性初始密码登录，并在首次登录时强制改密。' + (e.actorKind === 'agent' ? 'AI 员工同样走这套账号凭证流程。' : '') + '</div></div></div>' +
      '<div class="field"><label class="field-label" for="resetReason">重置原因（写入审计）</label><input class="input" id="resetReason" name="reason" type="text" placeholder="例如：员工忘记密码" value="忘记密码"></div>' +
      foot('取消', '重置凭证', 'key-round') + '</form>';
    return { title: '重置凭证 ' + e.name, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 禁用 / 解禁员工 ---------- */
  D['employee-toggle'] = function (d) {
    const e = HC.empById(d.id) || HC.EMPLOYEES[0];
    const disabling = e.status === 'active';
    const isSelf = e.id === HC.CURRENT_ADMIN.id;
    const body = formOpen('employee-toggle') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + HC.avatar(e.name, { icon: e.actorKind === 'agent' ? 'bot' : null }) + '<span class="cell-strong">' + esc(e.name) + '</span><span class="cell-muted mono">' + esc(e.username) + '</span></div>' + (e.actorKind === 'agent' ? HC.badge('AI 员工', 'info', 'bot') : HC.badge('人类', '')) + '</div>' +
      (disabling
        ? '<div class="alert alert-danger" role="note">' + icon('triangle-alert') + '<div class="alert-body"><div><strong>禁用 ' + esc(e.name) + ' 后：</strong>所有会话立即失效；无法再登录 accounts 或管理端；其工作邮箱停止收发；审计记录操作者与目标。' + (e.actorKind === 'agent' ? ' AI 员工使用同一账号凭证，禁用即停用其调用身份。' : '') + '</div></div></div>'
        : '<div class="alert alert-success" role="note">' + icon('circle-check') + '<div class="alert-body"><div>解禁后该员工可以重新登录，需先完成首次改密（如 still 需改密）；不会自动恢复此前被吊销的会话。</div></div></div>') +
      (isSelf ? '<div class="alert alert-warning">' + icon('triangle-alert') + '<div class="alert-body"><div>你正在禁用自己：提交后本会话立即失效，且管理端将没有当前操作者。</div></div></div>' : '') +
      foot('取消', disabling ? '禁用员工' : '解禁员工', disabling ? 'ban' : 'user-check', disabling) +
      '</form>';
    return { title: (disabling ? '禁用' : '解禁') + '员工 ' + e.name, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 禁用 / 解禁客户 ---------- */
  D['customer-toggle'] = function (d) {
    const c = HC.custById(d.id) || HC.CUSTOMERS[0];
    const banning = c.status === 'active';
    const body = formOpen('customer-toggle') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + HC.avatar(c.name, { icon: 'user-round' }) + '<span class="cell-strong">' + esc(c.name) + '</span><span class="cell-muted mono">' + esc(c.username) + '</span></div>' + HC.badge('外部客户', '') + '</div>' +
      (banning
        ? '<div class="alert alert-danger">' + icon('triangle-alert') + '<div class="alert-body"><div>禁用后该客户立即无法登录 accounts.fde2e.com 与所有已授权应用；其组织成员身份保留但无法使用；跨入口传播（Chat、TokenAPI、Dive 拒绝登录）。</div></div></div>'
        : '<div class="alert alert-success">' + icon('circle-check') + '<div class="alert-body"><div>解禁后该客户可以重新登录并恢复已授权应用访问（需重新建立会话）。</div></div></div>') +
      foot('取消', banning ? '禁用客户' : '解禁客户', banning ? 'ban' : 'user-check', banning) + '</form>';
    return { title: (banning ? '禁用' : '解禁') + '客户 ' + c.name, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 创建组织 ---------- */
  D['org-create'] = function () {
    const body = formOpen('org-create') +
      '<div class="field"><label class="field-label" for="orgNameNew">组织名称</label><input class="input" id="orgNameNew" name="name" type="text" placeholder="例如：南屿民宿" autocomplete="off" data-autofocus required></div>' +
      '<div class="field-row">' +
        '<div class="field"><label class="field-label" for="orgOwnerNew">所有者（外部账号）</label><span class="select-wrap"><select class="select" id="orgOwnerNew" name="owner" required>' + HC.CUSTOMERS.filter(function (c) { return c.status === 'active'; }).slice(0, 12).map(function (c) { return '<option value="' + c.id + '">' + esc(c.name) + '（' + esc(c.username) + '）</option>'; }).join('') + '</select>' + icon('chevron-down') + '</span></div>' +
        '<div class="field"><label class="field-label" for="orgSeatNew">席位上限</label><input class="input" id="orgSeatNew" name="seatLimit" type="number" min="1" max="100" value="5" required></div>' +
      '</div>' +
      '<div class="alert">' + icon('info') + '<div class="alert-body"><div>管理员直接创建视为已审核：写入 org 与 owner 角色成员行，为 owner 占用 1 个席位，默认席位上限 5。</div></div></div>' +
      foot('取消', '创建组织', 'building-2') + '</form>';
    return { title: '创建组织', desc: '', body: body };
  };

  /* ---------- 批准组织创建申请 ---------- */
  D['org-request-approve'] = function (d) {
    const r = HC.orgRequestById(d.id) || HC.ORG_REQUESTS[0];
    const requester = HC.custById(r.requesterId);
    const body = formOpen('org-request-approve') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('building-2') + '<span class="cell-strong">' + esc(r.name) + '</span><span class="cell-muted mono">' + esc(r.id) + '</span></div>' + (r.status === 'pending' ? HC.badge('待审核', 'warning') : '<span class="cell-muted">' + esc(({ approved: '已通过', rejected: '已拒绝', withdrawn: '已撤销' })[r.status] || r.status) + '</span>') + '</div>' +
      '<dl class="def-list">' +
        '<dt>申请人</dt><dd>' + esc(requester ? requester.name : r.requesterId) + ' <span class="mono">' + esc(requester ? requester.username : '') + '</span></dd>' +
        '<dt>提交时间</dt><dd>' + esc(r.createdAt) + '</dd>' +
        (r.note ? '<dt>用途说明</dt><dd>' + esc(r.note) + '</dd>' : '') +
      '</dl>' +
      '<div class="field"><label class="field-label" for="orgReqSeatLimit">成员席位上限</label><input class="input" id="orgReqSeatLimit" name="seatLimit" type="number" min="1" max="100" value="5" required></div>' +
      '<div class="alert">' + icon('info') + '<div class="alert-body"><div>批准后同事务创建 active 组织：申请人为所有者并占 1 个席位，写入审计；申请置为已通过并关联该组织。</div></div></div>' +
      foot('取消', '批准并创建组织', 'circle-check') + '</form>';
    return { title: '批准创建组织申请', desc: '', body: body };
  };

  /* ---------- 拒绝组织创建申请 ---------- */
  D['org-request-reject'] = function (d) {
    const r = HC.orgRequestById(d.id) || HC.ORG_REQUESTS[0];
    const requester = HC.custById(r.requesterId);
    const body = formOpen('org-request-reject') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('building-2') + '<span class="cell-strong">' + esc(r.name) + '</span><span class="cell-muted mono">' + esc(r.id) + '</span></div>' + (r.status === 'pending' ? HC.badge('待审核', 'warning') : '') + '</div>' +
      '<dl class="def-list">' +
        '<dt>申请人</dt><dd>' + esc(requester ? requester.name : r.requesterId) + ' <span class="mono">' + esc(requester ? requester.username : '') + '</span></dd>' +
        (r.note ? '<dt>用途说明</dt><dd>' + esc(r.note) + '</dd>' : '') +
      '</dl>' +
      '<div class="field"><label class="field-label" for="orgReqRejectReason">拒绝原因（申请人可见，写入审计）</label><textarea class="textarea" id="orgReqRejectReason" name="reason" rows="3" placeholder="例如：组织名称与已有组织冲突，请更换名称后重新申请" required></textarea></div>' +
      '<div class="alert alert-danger" role="note">' + icon('triangle-alert') + '<div class="alert-body"><div>拒绝不会创建组织，申请人的账号保持个人客户；申请人会看到该原因并可重新提交申请。</div></div></div>' +
      foot('取消', '拒绝申请', 'x', true) + '</form>';
    return { title: '拒绝创建组织申请', desc: '', body: body };
  };

  /* ---------- 更改组织角色 ---------- */
  D['org-role'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const mem = HC.orgMember(org, d.id);
    const acc = HC.custById(d.id);
    const body = formOpen('org-role') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + HC.avatar(acc ? acc.name : d.id || '', { icon: 'user' }) + '<span class="cell-strong">' + esc(acc ? acc.name : d.id) + '</span><span class="cell-muted mono">' + esc(acc ? acc.username : '') + '</span></div>' + (mem ? HC.orgRoleBadge(mem.role) : '') + '</div>' +
      '<div class="field"><span class="field-label" id="orgRoleChangeLabel">新组织角色</span><div class="choice-stack dialog-radio-stack" role="radiogroup" aria-labelledby="orgRoleChangeLabel">' +
        '<label class="choice"><input type="radio" name="role" value="member"' + (mem && mem.role === 'member' ? ' checked' : '') + '><span class="choice-text"><span class="choice-title">成员（member）</span></span></label>' +
        '<label class="choice"><input type="radio" name="role" value="admin"' + (mem && mem.role === 'admin' ? ' checked' : '') + '><span class="choice-text"><span class="choice-title">管理员（admin）</span></span></label>' +
        '<label class="choice"><input type="radio" name="role" value="owner" disabled><span class="choice-text"><span class="choice-title">所有者（owner）</span></span></label>' +
      '</div></div>' +
      foot('取消', '保存组织角色', 'check') + '</form>';
    return { title: '更改组织角色 ' + (acc ? acc.name : ''), desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 转移所有者 ---------- */
  D['org-owner-transfer'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const mem = HC.orgMember(org, d.id);
    const acc = HC.custById(d.id);
    const body = formOpen('org-owner-transfer') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + HC.avatar(acc ? acc.name : '', { icon: 'user' }) + '<span class="cell-strong">' + esc(acc ? acc.name : '') + '</span><span class="cell-muted mono">' + esc(acc ? acc.username : '') + '</span></div>' + HC.badge('新所有者', 'brand') + '</div>' +
      '<div class="alert alert-warning">' + icon('triangle-alert') + '<div class="alert-body"><div>转移后：<strong>' + esc(acc ? acc.name : '') + '</strong> 成为组织所有者；原所有者 <strong>' + esc(org.createdBy || '') + '</strong> 降为管理员（admin）。两处记录在同一事务更新，并写审计。</div></div></div>' +
      '<label class="check-row"><input type="checkbox" name="confirm" required><span class="check-text"><span class="check-title">我确认转移所有者，并已通知双方</span></span></label>' +
      foot('取消', '转移所有者', 'key-round') + '</form>';
    return { title: '转移所有者 ' + org.name, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 移出组织成员 ---------- */
  D['org-member-remove'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const acc = HC.custById(d.id);
    const body = formOpen('org-member-remove') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + HC.avatar(acc ? acc.name : '', { icon: 'user' }) + '<span class="cell-strong">' + esc(acc ? acc.name : '') + '</span><span class="cell-muted mono">' + esc(acc ? acc.username : '') + '</span></div>' + (HC.orgMember(org, d.id) ? HC.orgRoleBadge(HC.orgMember(org, d.id).role) : '') + '</div>' +
      '<div class="alert alert-danger" role="note">' + icon('triangle-alert') + '<div class="alert-body"><div>移出后：立即释放 1 个席位；该成员失去组织继承的能力与应用访问权；其个人账号仍可登录，但不再属于该组织。若该成员是所有者，请先转移所有者。</div></div></div>' +
      foot('取消', '移出组织', 'user-x', true) + '</form>';
    return { title: '移出组织成员 ' + (acc ? acc.name : ''), desc: '组织 ' + org.name, body: body, size: 'narrow' };
  };

  /* ---------- 创建组织邀请 ---------- */
  D['org-invite-create'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const seats = HC.orgActiveSeats(org);
    const full = seats >= org.seatLimit;
    const body = formOpen('org-invite-create') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('building-2') + '<span class="cell-strong">' + esc(org.name) + '</span></div><span class="cell-muted tnum">席位 ' + seats + ' / ' + org.seatLimit + '</span></div>' +
      (full ? '<div class="alert alert-warning">' + icon('triangle-alert') + '<div class="alert-body"><div>席位已满：邀请仍可创建（不预占席位），但对方兑换时会被拒绝（409）；可改邀请上限或先释放席位。</div></div></div>' : '') +
      '<div class="field"><label class="field-label" for="orgInvTarget">目标邮箱或用户名</label><input class="input" id="orgInvTarget" name="target" type="text" placeholder="name@example.com 或 username" autocomplete="off" required></div>' +
      '<div class="field-row">' +
        '<div class="field"><label class="field-label" for="orgInvRole">组织角色</label><span class="select-wrap"><select class="select" id="orgInvRole" name="role"><option value="member">成员（member）</option><option value="admin">管理员（admin）</option></select>' + icon('chevron-down') + '</span></div>' +
        '<div class="field"><label class="field-label" for="orgInvTpl">携带权限模板</label><span class="select-wrap"><select class="select" id="orgInvTpl" name="template">' + HC.TEMPLATES.filter(function (t) { return t.scope !== 'internal'; }).map(function (t) { return '<option value="' + t.id + '"' + (t.id === 'tpl_enterprise_seat' ? ' selected' : '') + '>' + esc(t.name) + '</option>'; }).join('') + '</select>' + icon('chevron-down') + '</span></div>' +
      '</div>' +
      '<div class="field-row">' +
        '<div class="field"><label class="field-label" for="orgInvExpiry">有效期</label><span class="select-wrap"><select class="select" id="orgInvExpiry" name="expiry"><option value="7">7 天</option><option value="14" selected>14 天</option><option value="30">30 天</option></select>' + icon('chevron-down') + '</span></div>' +
        '<div class="field"><label class="field-label" for="orgInvMax">可用次数</label><input class="input" id="orgInvMax" name="maxUses" type="number" min="1" max="10" value="1" required></div>' +
      '</div>' +
      foot('取消', '创建邀请', 'user-plus') + '</form>';
    return { title: '创建组织邀请 ' + org.name, desc: '', body: body };
  };

  /* ---------- 吊销组织邀请 ---------- */
  D['org-invite-revoke'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const inv = (org.invitations || []).filter(function (i) { return i.id === d.id; })[0];
    const body = formOpen('org-invite-revoke') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('ticket') + '<span class="cell-strong">' + esc(inv ? inv.target : '') + '</span></div>' + (inv ? HC.orgRoleBadge(inv.role) : '') + '</div>' +
      '<div class="alert alert-danger">' + icon('triangle-alert') + '<div class="alert-body"><div>吊销后该邀请立即失效、不可再兑换；已兑换产生的成员不受影响。</div></div></div>' +
      foot('取消', '吊销邀请', 'ban', true) + '</form>';
    return { title: '吊销组织邀请', desc: '组织 ' + org.name, body: body, size: 'narrow' };
  };

  /* ---------- 调整席位上限 ---------- */
  D['org-seat-limit'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const seats = HC.orgActiveSeats(org);
    const body = formOpen('org-seat-limit') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('building-2') + '<span class="cell-strong">' + esc(org.name) + '</span></div><span class="cell-muted tnum">活跃 ' + seats + ' / 当前上限 ' + org.seatLimit + '</span></div>' +
      '<div class="field"><label class="field-label" for="seatLimitInput">席位上限</label><input class="input" id="seatLimitInput" name="seatLimit" type="number" min="' + Math.max(1, seats) + '" max="100" value="' + Math.max(org.seatLimit, seats) + '" required></div>' +
      foot('取消', '保存席位上限', 'check') + '</form>';
    return { title: '调整席位上限 ' + org.name, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 停用组织（含恢复） ---------- */
  D['org-suspend'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const seats = HC.orgActiveSeats(org);
    const body = formOpen('org-suspend') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('building-2') + '<span class="cell-strong">' + esc(org.name) + '</span></div>' + HC.badge('生效中', 'success') + '</div>' +
      '<div class="alert alert-danger" role="note">' + icon('triangle-alert') + '<div class="alert-body"><div><strong>停用组织 ' + esc(org.name) + ' 后：</strong>全部 ' + seats + ' 个活跃成员立即无法使用组织继承的能力与应用；组织授权与组织邀请暂停；成员与席位保留不删除；恢复后需重新登录。</div></div></div>' +
      '<div class="field"><label class="field-label" for="orgSuspendReason">停用原因（写入审计）</label><input class="input" id="orgSuspendReason" name="reason" type="text" placeholder="例如：逾期未续费 / 违规使用" required></div>' +
      foot('取消', '停用组织', 'ban', true) + '</form>';
    return { title: '停用组织 ' + org.name, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 套用模板到组织（差异预览 + 确认） ---------- */
  D['org-apply-template'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const base = (org.orgCaps || []).map(function (g) { return g.slug; });
    const tpl = HC.TEMPLATE_BY_ID['tpl_enterprise_seat'];
    const diff = HC.computeDiff(tpl, 'org', org.id, 'replace');
    const body = formOpen('org-apply-template') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('building-2') + '<span class="cell-strong">' + esc(org.name) + '</span><span class="cell-muted">席位 ' + HC.orgActiveSeats(org) + ' / ' + org.seatLimit + '</span></div>' + HC.badge('组织', 'info') + '</div>' +
      '<div class="field"><label class="field-label" for="orgApplyTpl">权限模板</label><span class="select-wrap"><select class="select" id="orgApplyTpl" name="template" data-action="org-apply-tpl-change">' + HC.TEMPLATES.filter(function (t) { return t.scope !== 'internal'; }).map(function (t) { return '<option value="' + t.id + '"' + (t.id === tpl.id ? ' selected' : '') + '>' + esc(t.name) + '（' + t.scope + '）</option>'; }).join('') + '</select>' + icon('chevron-down') + '</span></div>' +
      '<div class="field"><span class="field-label" id="orgApplyModeLabel">套用方式</span><div class="choice-stack dialog-radio-stack" role="radiogroup" aria-labelledby="orgApplyModeLabel">' +
        '<label class="choice"><input type="radio" name="mode" value="replace" checked data-action="org-apply-mode"><span class="choice-text"><span class="choice-title">整套替换（replace）</span></span></label>' +
        '<label class="choice"><input type="radio" name="mode" value="append" data-action="org-apply-mode"><span class="choice-text"><span class="choice-title">合并追加（append）</span></span></label>' +
      '</div></div>' +
      '<div class="form-section"><div class="form-section-title">差异预览（dry-run 不写库）</div>' +
        '<div class="diff-list" aria-label="组织模板差异">' +
          (diff.error ? '<div class="alert alert-danger">' + icon('circle-alert') + '<div class="alert-body"><div>' + esc(diff.error) + '</div></div></div>' :
            (diff.added.map(function (sl) { return '<div class="diff-item add"><span class="diff-sign">+</span><span class="diff-name">' + esc((HC.CAP_BY_SLUG[sl] || {}).name || sl) + '</span><span class="diff-slug">' + esc(sl) + '</span><span class="diff-extra">新增</span></div>'; }).join('') +
             diff.removed.map(function (sl) { return '<div class="diff-item remove"><span class="diff-sign">−</span><span class="diff-name">' + esc((HC.CAP_BY_SLUG[sl] || {}).name || sl) + '</span><span class="diff-slug">' + esc(sl) + '</span><span class="diff-extra">回收</span></div>'; }).join('') +
             diff.unchanged.map(function (sl) { return '<div class="diff-item keep"><span class="diff-sign">=</span><span class="diff-name">' + esc((HC.CAP_BY_SLUG[sl] || {}).name || sl) + '</span><span class="diff-slug">' + esc(sl) + '</span><span class="diff-extra">不变</span></div>'; }).join(''))) +
        '</div></div>' +
      '<label class="check-row"><input type="checkbox" name="confirm" required><span class="check-text"><span class="check-title">我已核对上方差异，确认写入组织授权</span><span class="check-meta">写入前服务端重算 diff，与预览不一致返回 409 要求重新预览。</span></span></label>' +
      foot('取消', '确认套用到组织', 'check') + '</form>';
    return { title: '套用模板到组织 ' + org.name, desc: '', body: body, size: 'wide' };
  };

  /* ---------- 授予组织能力 ---------- */
  D['org-grant-cap'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const owned = (org.orgCaps || []).map(function (g) { return g.slug; });
    const caps = HC.CAPS.filter(function (c) { return c.scope !== 'internal' && owned.indexOf(c.slug) < 0; });
    const body = formOpen('org-grant-cap') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('building-2') + '<span class="cell-strong">' + esc(org.name) + '</span></div>' + HC.badge('组织', 'info') + '</div>' +
      '<div class="alert">' + icon('info') + '<div class="alert-body"><div>只能授予 external 可授予的能力；internal-only 能力不能进入 org_capability_grants（返回 400/403 并写失败审计）。</div></div></div>' +
      '<div class="field"><label class="field-label" for="orgCapSlug">能力</label><span class="select-wrap"><select class="select" id="orgCapSlug" name="slug" required>' + caps.map(function (c) { return '<option value="' + esc(c.slug) + '">' + esc(c.name) + ' ' + esc(c.slug) + '</option>'; }).join('') + '</select>' + icon('chevron-down') + '</span></div>' +
      foot('取消', '授予组织能力', 'shield-check') + '</form>';
    return { title: '授予组织能力 ' + org.name, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 移除组织授权 ---------- */
  D['org-grant-remove'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const g = (org.orgCaps || []).filter(function (x) { return x.slug === d.id; })[0];
    const body = formOpen('org-grant-remove') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('shield-check') + '<span class="cell-strong">' + esc((HC.CAP_BY_SLUG[d.id] || {}).name || d.id) + '</span><span class="chip">' + esc(d.id || '') + '</span></div>' + (g ? HC.badge(g.source === 'template' ? '模板：' + g.template : '直接授权', 'outline') : '') + '</div>' +
      '<div class="alert alert-danger">' + icon('triangle-alert') + '<div class="alert-body"><div>移除后该组织不再授予此能力；没有自身该能力授权的活跃成员将立即失去它。成员自身 grants 与其它模板/应用不受影响。</div></div></div>' +
      foot('取消', '移除组织授权', 'trash', true) + '</form>';
    return { title: '移除组织授权', desc: '组织 ' + org.name, body: body, size: 'narrow' };
  };

  /* ---------- 开通组织应用 ---------- */
  D['org-grant-app'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const already = (org.apps || []).map(function (a) { return a.key; });
    const apps = HC.APPS.filter(function (a) { return a.state !== 'public_off' && already.indexOf(a.key) < 0; });
    const body = formOpen('org-grant-app') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('building-2') + '<span class="cell-strong">' + esc(org.name) + '</span><span class="cell-muted">席位 ' + HC.orgActiveSeats(org) + ' / ' + org.seatLimit + '</span></div>' + HC.badge('组织', 'info') + '</div>' +
      '<div class="field"><label class="field-label" for="orgAppKey">应用</label><span class="select-wrap"><select class="select" id="orgAppKey" name="app" required>' + apps.map(function (a) { return '<option value="' + a.key + '">' + esc(a.name) + ' ' + HC.PUBLISH_LABEL[a.state] + '</option>'; }).join('') + '</select>' + icon('chevron-down') + '</span></div>' +
      '<div class="alert">' + icon('info') + '<div class="alert-body"><div>应用授权与模板/组织基线分层：回收应用只回收本应用 source=app 的能力，不冲掉模板与组织授权。</div></div></div>' +
      foot('取消', '开通应用', 'plus') + '</form>';
    return { title: '为组织开通应用 ' + org.name, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 回收组织应用授权 ---------- */
  D['org-app-revoke'] = function (d) {
    const org = HC.orgById(d.org) || HC.ORGS[0];
    const a = (org.apps || []).filter(function (x) { return x.key === d.id; })[0];
    const app = HC.APP_BY_KEY[d.id];
    const body = formOpen('org-app-revoke') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + (app ? icon(app.icon) : '') + '<span class="cell-strong">' + esc(app ? app.name : d.id) + '</span></div>' + (a ? HC.badge('已授权', 'success') : '') + '</div>' +
      '<div class="alert alert-danger">' + icon('triangle-alert') + '<div class="alert-body"><div>回收后该组织成员失去此应用访问权，模板与组织基线保留。</div></div></div>' +
      foot('取消', '回收应用授权', 'ban', true) + '</form>';
    return { title: '回收应用授权 ' + (app ? app.name : ''), desc: '组织 ' + org.name, body: body, size: 'narrow' };
  };

  /* ---------- 应用状态切换（internal_only / beta / public_on / public_off） ---------- */
  D['app-state'] = function (d) {
    const app = HC.APP_BY_KEY[d.app] || HC.APPS[0];
    const target = d.target || (app.state === 'beta' ? 'public_on' : (app.state === 'public_on' ? 'public_off' : app.state === 'public_off' ? 'public_on' : 'beta'));
    const stopping = target === 'public_off';
    const beta = target === 'beta';
    const options = [
      { v: 'internal_only', t: '内部可用 internal_only', d: 'internal 可用（需能力）；external 隐藏入口，直访 403。' },
      { v: 'beta', t: '尝鲜名单 beta', d: 'internal 可用；external 仅名单内主体或所属 active 组织可用，名单外 403。' },
      { v: 'public_on', t: '公开 public_on', d: 'internal 可用；external 按应用授权与能力可用；新授权可开通。' },
      { v: 'public_off', t: '停止服务 public_off', d: 'external 隐藏入口、拒绝新授权，按应用契约吊销既有外部凭证；internal 仍可管理与迭代使用，数据与状态保留。' }
    ];
    const orgSubs = (app.subjects || []).filter(function (x) { return x.type === 'org'; });
    const body = formOpen('app-state') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main"><span class="app-icon" aria-hidden="true">' + icon(app.icon) + '</span><span class="cell-strong">' + esc(app.name) + '</span><span class="app-key">' + esc(app.key) + '</span></div>' + HC.publishBadge(app.state) + '</div>' +
      '<div class="field"><span class="field-label" id="appStateLabel">目标发布状态</span><div class="choice-stack dialog-radio-stack" role="radiogroup" aria-labelledby="appStateLabel">' +
        options.map(function (o) {
          const disabled = o.v === 'beta' && app.state !== 'beta' && false;
          return '<label class="choice"><input type="radio" name="target" value="' + o.v + '" data-action="app-state-change"' + (target === o.v ? ' checked' : '') + '><span class="choice-text"><span class="choice-title">' + o.t + (o.v === app.state ? '（当前）' : '') + '</span></span></label>';
        }).join('') +
      '</div></div>' +
      (beta ? '<div class="form-section"><div class="form-section-title">尝鲜名单（主体或组织）</div>' +
        '<div class="dialog-list">' + ((app.subjects || []).length ? app.subjects.map(function (s) { return '<div class="dialog-subject-row"><div class="dialog-subject-main">' + (s.type === 'org' ? icon('building-2') : icon('user')) + '<span>' + esc(s.label) + '</span>' + HC.badge(s.type === 'org' ? '组织' : '主体', 'info') + '</div><button type="button" class="icon-btn icon-btn-sm" data-action="app-subject-remove" data-app="' + app.key + '" data-id="' + s.id + '" aria-label="从名单移除 ' + esc(s.label) + '">' + icon('x') + '</button></div>'; }).join('') : '<p class="meta-line">名单为空：此时仅 internal 可用，external 全部不可见。</p>') + '</div>' +
        '<div class="dialog-inline-add"><span class="select-wrap"><select class="select" id="appSubjectAdd" aria-label="添加名单主体或组织">' + HC.ORGS.filter(function (o) { return !(app.subjects || []).some(function (s) { return s.id === o.id; }); }).map(function (o) { return '<option value="org:' + o.id + '">组织 ' + esc(o.name) + '</option>'; }).join('') + HC.CUSTOMERS.slice(0, 8).filter(function (c) { return !(app.subjects || []).some(function (s) { return s.id === c.id; }); }).map(function (c) { return '<option value="account:' + c.id + '">客户 ' + esc(c.name) + '</option>'; }).join('') + '</select>' + icon('chevron-down') + '</span><button type="button" class="btn btn-outline btn-sm" data-action="app-subject-add" data-app="' + app.key + '">' + icon('plus') + '加入名单</button></div>' +
        '<p class="meta-line">组织命中：账号属于该 active 组织即视为名单内；名单外直接访问接口返回 403。</p></div>' : '') +
      (stopping ? '<div class="stop-preview" role="note"><div class="stop-preview-title">停止服务影响（' + esc(app.name) + '）</div><ul class="stop-preview-list">' + app.stopImpact.map(function (t) { return '<li>' + esc(t) + '</li>'; }).join('') + '</ul><div class="stop-preview-desc">停止服务立即对全部 external 账号生效并写审计；internal 仍可管理/迭代使用，数据与状态保留；恢复为 public_on 后外部客户需重新登录/授权。</div></div>' : '') +
      (target === 'public_on' && app.state === 'public_off' ? '<div class="alert alert-info">' + icon('info') + '<div class="alert-body"><div>从停止服务恢复为公开：外部会话与授权不会自动恢复；既有 external 客户需要重新登录并重新确认授权。</div></div></div>' : '') +
      (stopping ? '<label class="check-row"><input type="checkbox" name="confirm" required><span class="check-text"><span class="check-title">我了解停止服务的影响，确认对全部外部客户立即生效</span><span class="check-meta">写审计（操作者、旧状态、新状态、受影响会话数）</span></span></label>' : '') +
      '<div class="dialog-foot"><button type="button" class="btn btn-outline" data-action="dialog-cancel">取消</button>' +
      '<button type="submit" class="btn ' + (stopping ? 'btn-danger' : 'btn-primary') + '">' + (stopping ? icon('power') : icon('check')) + (stopping ? '停止服务' : '切换状态') + '</button></div></form>';
    return { title: '切换发布状态 ' + app.name, desc: '', body: body, size: 'wide' };
  };

  /* ---------- 线索转客户 ---------- */
  D['lead-convert'] = function (d) {
    const l = HC.LEADS.filter(function (x) { return x.id === d.id; })[0] || HC.LEADS[0];
    const already = l.status === 'converted' && l.customerId;
    const body = formOpen('lead-convert') +
      '<div class="lead-summary"><span class="lead-title">' + esc(l.name) + ' ' + esc(l.subject) + '</span><span class="lead-meta">' + esc(l.contact) + (l.phone ? ' ' + esc(l.phone) : '') + ' ' + esc(l.submittedAt) + '</span><span class="lead-meta">' + esc(l.source) + ' 线索 id <span class="mono">' + esc(l.id) + '</span></span></div>' +
      (already ? '<div class="alert alert-info">' + icon('circle-check') + '<div class="alert-body"><div>该线索已关联客户，不能重复开户。确认后会返回原关联客户。</div></div></div>' : '') +
      '<div class="field-row">' +
        '<div class="field"><label class="field-label" for="leadName">客户姓名</label><input class="input" id="leadName" name="name" type="text" value="' + esc(l.name) + '" required></div>' +
        '<div class="field"><label class="field-label" for="leadUsername">用户名</label><input class="input" id="leadUsername" name="username" type="text" value="' + esc(String(l.contact || '').split('@')[0]) + '" required></div>' +
      '</div>' +
      '<div class="field"><label class="field-label" for="leadEmail">联系邮箱</label><input class="input" id="leadEmail" name="email" type="email" value="' + esc(l.contact) + '" required></div>' +
      '<div class="field"><span class="field-label" id="leadPathLabel">开户路径</span><div class="choice-stack dialog-radio-stack" role="radiogroup" aria-labelledby="leadPathLabel">' +
        '<label class="choice"><input type="radio" name="path" value="invite" checked><span class="choice-text"><span class="choice-title">发送注册邀请</span></span></label>' +
        '<label class="choice"><input type="radio" name="path" value="password"><span class="choice-text"><span class="choice-title">生成一次性初始密码</span></span></label>' +
      '</div></div>' +
      '<div class="field"><label class="field-label" for="leadTpl">初始权限模板</label><span class="select-wrap"><select class="select" id="leadTpl" name="template"><option value="tpl_customer_default" selected>客户默认 chat.basic</option>' + HC.TEMPLATES.filter(function (t) { return t.scope === 'external' && t.id !== 'tpl_customer_default'; }).map(function (t) { return '<option value="' + t.id + '">' + esc(t.name) + '</option>'; }).join('') + '</select>' + icon('chevron-down') + '</span></div>' +
      '<div class="alert">' + icon('info') + '<div class="alert-body"><div>转客户只建立/关联客户账号并保留来源线索 id（created_via=lead），不改联系收件箱与订阅模型；已开户线索再次执行幂等。</div></div></div>' +
      '<label class="check-row"><input type="checkbox" name="confirm" required><span class="check-text"><span class="check-title">我已核对客户姓名、用户名与邮箱</span></span></label>' +
      foot('取消', '转为客户', 'corner-down-right') + '</form>';
    return { title: '线索转客户 ' + l.name, desc: '', body: body, size: 'wide' };
  };

  /* ---------- 删除模板（种子/被引用拦截） ---------- */
  D['template-delete'] = function (d) {
    const t = HC.TEMPLATE_BY_ID[d.id] || HC.TEMPLATES[0];
    const blocked = t.builtin || t.usedBy > 0;
    const body = !blocked
      ? formOpen('template-delete') + '<div class="alert alert-danger">' + icon('triangle-alert') + '<div class="alert-body"><div>删除后模板不可恢复；被邀请或应用引用时删除会返回 409，需要先解除引用。</div></div></div>' + foot('取消', '删除模板', 'trash', true) + '</form>'
      : '<div class="dialog-form"><div class="alert alert-danger">' + icon('ban') + '<div class="alert-body"><div><strong>不能删除「' + esc(t.name) + '」：</strong>' + (t.builtin ? '种子模板不可删除' : '模板正被 ' + t.usedBy + ' 个主体/组织引用') + '，删除会返回 409，模板保留。</div><div>若只想停用，可清空其能力并保留模板；或等引用解除后再删除。</div></div></div><div class="dialog-foot"><button type="button" class="btn btn-primary" data-action="dialog-cancel">知道了</button></div></div>';
    return { title: '删除模板 ' + t.name, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 批量 dry-run 提示（不需要，noop） ---------- */
  D['invite-create'] = function () {
    const body = formOpen('invite-create') +
      '<div class="field"><label class="field-label" for="invCreateTarget">目标邮箱</label><input class="input" id="invCreateTarget" name="target" type="email" placeholder="name@fde2e.com" required></div>' +
      '<div class="field-row">' +
        '<div class="field"><label class="field-label" for="invCreateKind">主体类型</label><span class="select-wrap"><select class="select" id="invCreateKind" name="actorKind"><option value="human">人类员工（human）</option><option value="agent">AI 员工（agent）</option></select>' + icon('chevron-down') + '</span></div>' +
        '<div class="field"><label class="field-label" for="invCreateRole">角色</label><span class="select-wrap"><select class="select" id="invCreateRole" name="role"><option value="user">成员（user）</option><option value="admin">管理员（admin）</option></select>' + icon('chevron-down') + '</span></div>' +
      '</div>' +
      '<div class="field"><label class="field-label" for="invCreateTpl">权限模板</label><span class="select-wrap"><select class="select" id="invCreateTpl" name="template">' + HC.TEMPLATES.filter(function (t) { return t.scope !== 'external'; }).map(function (t) { return '<option value="' + t.id + '">' + esc(t.name) + '</option>'; }).join('') + '</select>' + icon('chevron-down') + '</span></div>' +
      '<div class="field"><label class="field-label" for="invCreateExpiry">有效期</label><span class="select-wrap"><select class="select" id="invCreateExpiry" name="expiry"><option value="7">7 天</option><option value="14" selected>14 天</option><option value="30">30 天</option></select>' + icon('chevron-down') + '</span></div>' +
      foot('取消', '创建邀请', 'ticket') + '</form>';
    return { title: '创建内部邀请', desc: '', body: body };
  };

  D['invite-revoke'] = function (d) {
    const it = HC.INVITES.filter(function (x) { return x.id === d.id; })[0];
    const body = formOpen('invite-revoke') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('ticket') + '<span class="cell-strong">' + esc(it ? it.target : '') + '</span></div>' + (it ? HC.badge(it.actorKind === 'agent' ? 'AI 员工' : '人类员工', 'outline') : '') + '</div>' +
      '<div class="alert alert-danger">' + icon('triangle-alert') + '<div class="alert-body"><div>吊销后该邀请立即失效、不可再兑换；对方将无法凭此邀请注册，需重新创建。</div></div></div>' +
      foot('取消', '吊销邀请', 'ban', true) + '</form>';
    return { title: '吊销内部邀请', desc: '', body: body, size: 'narrow' };
  };

  D['mailbox-reset'] = function (d) {
    const m = HC.MAILBOXES.filter(function (x) { return x.id === d.id; })[0] || HC.MAILBOXES[0];
    const body = formOpen('mailbox-reset') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + icon('mail') + '<span class="cell-strong mono">' + esc(m.address) + '</span></div>' + (m.status === 'active' ? HC.badge('生效中', 'success') : HC.badge(m.status === 'disabled' ? '已禁用' : '待首次登录', m.status === 'disabled' ? 'danger' : 'warning')) + '</div>' +
      '<div class="alert alert-warning">' + icon('triangle-alert') + '<div class="alert-body"><div>重置邮箱密码（random 模式或 manual 模式）：每邮箱独立随机 app password，创建/重置时一次性展示，库内不存明文；改密不再与账号密码同步（password_follows_hive 已取消）。</div></div></div>' +
      '<div class="field"><span class="field-label">密码模式</span><div class="choice-stack dialog-radio-stack" role="radiogroup" aria-label="密码模式"><label class="choice"><input type="radio" name="mode" value="random" checked><span class="choice-text"><span class="choice-title">随机生成（random）</span></span></label><label class="choice"><input type="radio" name="mode" value="manual"><span class="choice-text"><span class="choice-title">手动指定（manual）</span></span></label></div></div>' +
      foot('取消', '重置邮箱密码', 'key-round') + '</form>';
    return { title: '重置邮箱密码 ' + m.address, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 快捷套用模板（客户详情 / 行菜单） ---------- */
  D['quick-apply'] = function (d) {
    const c = HC.empById(d.id) || HC.custById(d.id) || HC.CUSTOMERS[0];
    const ext = HC.CUSTOMERS.indexOf(c) >= 0;
    const tpls = HC.TEMPLATES.filter(function (t) { return ext ? t.scope !== 'internal' : t.scope !== 'external'; });
    const body = formOpen('quick-apply') +
      '<div class="dialog-subject-row"><div class="dialog-subject-main">' + HC.avatar(c.name, { icon: ext ? 'user-round' : null }) + '<span class="cell-strong">' + esc(c.name) + '</span><span class="cell-muted mono">' + esc(c.username) + '</span></div>' + (ext ? HC.badge('外部客户', '') : HC.badge(c.actorKind === 'agent' ? 'AI 员工' : '人类员工', 'info')) + '</div>' +
      '<div class="field"><label class="field-label" for="qaTpl">权限模板</label><span class="select-wrap"><select class="select" id="qaTpl" name="template">' + tpls.map(function (t) { return '<option value="' + t.id + '">' + esc(t.name) + ' ' + esc(t.scope) + ' ' + t.slugs.length + ' 项</option>'; }).join('') + '</select>' + icon('chevron-down') + '</span></div>' +
      '<div class="field"><span class="field-label">套用方式</span><div class="choice-stack dialog-radio-stack" role="radiogroup" aria-label="套用方式"><label class="choice"><input type="radio" name="mode" value="replace" checked><span class="choice-text"><span class="choice-title">整套替换（replace）</span></span></label><label class="choice"><input type="radio" name="mode" value="append"><span class="choice-text"><span class="choice-title">合并追加（append）</span></span></label></div></div>' +
      '<div class="dialog-foot"><button type="button" class="btn btn-outline" data-action="dialog-cancel">取消</button><button type="submit" class="btn btn-primary">' + icon('badge-check') + '去套用并预览差异</button></div></form>';
    return { title: '套用权限模板 ' + c.name, desc: '', body: body, size: 'narrow' };
  };

  /* ---------- 一次性明文展示（初始密码 / 邀请码） ---------- */
  D['one-time-secret'] = function (d) {
    const rows = (d.secrets || []).map(function (s) {
      return '<div class="secret-row"><span class="secret-label">' + esc(s.label) + '</span><div class="secret-box"><code>' + esc(s.value) + '</code><button type="button" class="btn btn-outline btn-sm" data-action="copy-secret" data-value="' + esc(s.value) + '">' + icon('copy') + '复制</button></div></div>';
    }).join('');
    const body = '<div class="dialog-form"><div class="secret-warn">' + icon('triangle-alert') + '<span><strong>仅显示一次。</strong>关闭后无法再次查看；请通过安全渠道送达本人。</span></div>' +
      '<div class="secret-stack">' + rows + '</div>' +
      '<div class="dialog-foot"><button type="button" class="btn btn-primary" data-action="dialog-cancel" data-autofocus>我已保存，关闭</button></div></div>';
    return { title: d.title || '一次性凭据', desc: d.desc || '', body: body };
  };
})();
