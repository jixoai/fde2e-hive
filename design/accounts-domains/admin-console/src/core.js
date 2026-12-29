/* Hive 管理端设计原型 —— 运行时核心（设计物，非生产代码）
 * 状态、图标/徽章辅助、Toast、浮动菜单与原生 <dialog> 基础设施、壳层渲染。
 * 页面渲染器在 pages-*.js，弹层在 dialogs.js，事件在 actions.js。
 */
(function () {
  'use strict';
  const HC = window.HC = window.HC || {};
  const esc = HC.esc = function (v) {
    return String(v == null ? '' : v).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  };
  const icon = HC.icon = function (name, cls) {
    return window.__icon ? window.__icon(name, cls || 'ico') : '';
  };

  /* ---------- 全局状态（演示数据的内存态；刷新即重置） ---------- */
  HC.state = {
    page: 'users',
    tab: null,
    uiState: 'default',           // default | loading | empty | error | forbidden | success
    theme: 'dark',
    navOpen: false,
    navCollapsed: {},
    dialog: null,                 // { type, ... }
    menu: null,                   // { type, x, y, anchor, id, ... }
    cmd: { open: false, q: '', index: 0 },
    orgId: 'org-ys',
    customerId: 'acc_2001',
    capsSubject: 'acc_1003',
    capsDraft: null,              // Set of slugs for current subject
    capsBase: null,               // array snapshot
    filters: {
      emp: { q: '', kind: '', role: '', status: '', page: 1 },
      cust: { q: '', status: '', page: 1 },
      custTab: 'personal',
      orgReq: { q: '', status: 'pending' },
      tpl: { q: '', scope: '' },
      app: 'all'
    },
    apply: {
      templateId: 'tpl_customer_default',
      targetType: 'subject',      // subject | org
      targets: [],
      query: '',
      showAll: false,
      orgId: '',
      mode: 'replace',            // replace | append
      preview: null,              // { hash, items: [...], at }
      stale: false,
      result: null
    },
    dryRun: { templateId: 'tpl_customer_default', mode: 'replace' },
    editDraft: null,              // { id, name, description, scope, slugs: [] }
    settingsDraft: { registerPolicy: 'open' },
    settingsBase: { registerPolicy: 'open' },
    successMsg: null
  };

  HC.ROUTE_META = {
    users: { group: '员工管理', title: '员工列表', active: 'users' },
    capabilities: { group: '员工管理', title: '能力分配', active: 'capabilities' },
    mailboxes: { group: '员工管理', title: '邮箱管理', active: 'mailboxes' },
    'invite-registrations': { group: '员工管理', title: '邀请注册', active: 'invite-registrations' },
    customers: { group: '客户管理', title: '客户列表', active: 'customers' },
    'customer-detail': { group: '客户管理', title: '客户详情', active: 'customers' },
    orgs: { group: '企业管理', title: '组织列表', active: 'orgs' },
    'org-requests': { group: '企业管理', title: '创建申请审核', active: 'org-requests' },
    'org-detail': { group: '企业管理', title: '组织详情', active: 'orgs' },
    apps: { group: '应用', title: '应用目录', active: 'apps' },
    'permission-templates': { group: '权限模板', title: '权限模板', active: 'permission-templates' },
    'template-edit': { group: '权限模板', title: '编辑模板', active: 'permission-templates' },
    'template-apply': { group: '权限模板', title: '套用模板', active: 'permission-templates' },
    'template-dry-run': { group: '权限模板', title: '批量预览（dry-run）', active: 'permission-templates' },
    settings: { group: '系统', title: '系统设置', active: 'settings' },
    audit: { group: '系统', title: '审计日志', active: 'audit' },
    states: { group: '设计原型', title: '五态与状态矩阵', active: '' }
  };
  HC.PAGE_LABELS = {
    users: '员工列表', capabilities: '能力分配', mailboxes: '邮箱管理', 'invite-registrations': '邀请注册',
    customers: '客户列表', 'customer-detail': '客户详情', orgs: '组织列表', 'org-requests': '创建申请审核', 'org-detail': '组织详情',
    apps: '应用目录', 'permission-templates': '权限模板', 'template-edit': '编辑模板',
    'template-apply': '套用模板', 'template-dry-run': '批量 dry-run', settings: '系统设置', audit: '审计日志', states: '五态与状态矩阵'
  };

  /* ---------- 导航（6 分组；语义对齐 console-ux spec） ---------- */
  HC.NAV = [
    { id: 'staff', label: '员工管理', icon: 'users', items: [
      { page: 'users', label: '员工列表', icon: 'users' },
      { page: 'capabilities', label: '能力分配', icon: 'key-round' },
      { page: 'mailboxes', label: '邮箱管理', icon: 'mail' },
      { page: 'invite-registrations', label: '邀请注册', icon: 'ticket' }
    ] },
    { id: 'customers', label: '客户管理', icon: 'user-round', items: [
      { page: 'customers', label: '客户列表', icon: 'user' }
    ] },
    { id: 'orgs', label: '企业管理', icon: 'building-2', items: [
      { page: 'orgs', label: '组织列表', icon: 'building' },
      { page: 'org-requests', label: '创建申请审核', icon: 'inbox' }
    ] },
    { id: 'apps', label: '应用', icon: 'layers', items: [
      { page: 'apps', label: '应用目录', icon: 'layout-grid' }
    ] },
    { id: 'templates', label: '权限模板', icon: 'badge-check', items: [
      { page: 'permission-templates', label: '全部模板', icon: 'scroll-text' }
    ] },
    { id: 'system', label: '系统', icon: 'settings', items: [
      { page: 'settings', label: '系统设置', icon: 'sliders-horizontal' },
      { page: 'audit', label: '审计日志', icon: 'history' }
    ] }
  ];
  HC.CURRENT_ADMIN = { name: '陈屿', username: 'chenyu', role: 'admin', realm: 'internal', actorKind: 'human' };

  /* ---------- 数据辅助 ---------- */
  HC.empById = function (id) { return HC.EMPLOYEES.filter(function (e) { return e.id === id; })[0]; };
  HC.custById = function (id) { return HC.CUSTOMERS.filter(function (c) { return c.id === id; })[0]; };
  HC.orgById = function (id) { return HC.ORGS.filter(function (o) { return o.id === id; })[0]; };
  HC.orgRequestById = function (id) { return (HC.ORG_REQUESTS || []).filter(function (r) { return r.id === id; })[0]; };
  HC.orgMember = function (org, accountId) { return org.members.filter(function (m) { return m.accountId === accountId; })[0]; };
  HC.orgActiveSeats = function (org) {
    return org.members.filter(function (m) { return m.status === 'active'; }).length;
  };
  HC.addAudit = function (action, target, detail) {
    HC.AUDIT.unshift({ id: 'ev_' + (9100 + HC.AUDIT.length), at: '2026-12-29 09:42', actor: HC.CURRENT_ADMIN.name, action: action, target: target, detail: detail });
  };

  /* ---------- 小部件 ---------- */
  HC.badge = function (text, tone, iconName) {
    return '<span class="badge' + (tone ? ' badge-' + tone : '') + '">' + (iconName ? icon(iconName) : '') + esc(text) + '</span>';
  };
  HC.initials = function (name) { return esc(String(name || '?').trim().slice(0, 1) || '?'); };
  HC.avatar = function (name, opts) {
    opts = opts || {};
    const cls = 'avatar' + (opts.brand ? ' avatar-brand' : '') + (opts.square ? ' avatar-square' : '') + (opts.sm ? ' avatar-sm' : '');
    if (opts.icon) return '<span class="' + cls + '" aria-hidden="true">' + icon(opts.icon) + '</span>';
    return '<span class="' + cls + '" aria-hidden="true">' + HC.initials(name) + '</span>';
  };
  HC.who = function (name, sub, opts) {
    opts = opts || {};
    return '<div class="who">' + HC.avatar(name, opts) + '<div class="who-text"><span class="who-name">' + esc(name) + '</span>' + (sub ? '<span class="who-sub">' + sub + '</span>' : '') + '</div></div>';
  };
  HC.mono = function (text) { return '<span class="mono">' + esc(text) + '</span>'; };
  HC.chip = function (text, iconName) { return '<span class="chip">' + (iconName ? icon(iconName) : '') + esc(text) + '</span>'; };
  HC.roleBadge = function (role) {
    if (role === 'admin') return HC.badge('管理员', 'brand', 'shield-check');
    return HC.badge('成员', '', '');
  };
  HC.orgRoleBadge = function (role) {
    if (role === 'owner') return HC.badge('所有者', 'brand');
    if (role === 'admin') return HC.badge('管理员', 'info');
    return HC.badge('成员', '');
  };
  HC.statusBadge = function (status) {
    return status === 'active' ? HC.badge('生效中', 'success') : HC.badge('已禁用', 'danger');
  };
  HC.publishBadge = function (state) {
    return HC.badge(HC.PUBLISH_LABEL[state] || state, HC.PUBLISH_TONE[state] || '');
  };
  HC.crumbs = function (items) {
    // items: [{label, page?}, ..., {label}] ; last item is current
    return '<nav class="crumbs" aria-label="面包屑">' + items.map(function (it, i) {
      if (i === items.length - 1) return '<span class="crumb-current" aria-current="page">' + esc(it.label) + '</span>';
      return (it.page ? '<button type="button" class="crumb-link" data-action="go" data-page="' + esc(it.page) + '">' + esc(it.label) + '</button>' : '<span class="crumb-link">' + esc(it.label) + '</span>') + '<span class="crumb-sep" aria-hidden="true">/</span>';
    }).join('') + '</nav>';
  };
  HC.pageHead = function (title, desc, actions) {
    return '<div class="page-head"><div class="page-head-text"><h1>' + esc(title) + '</h1></div>' +
      (actions ? '<div class="page-actions">' + actions + '</div>' : '') + '</div>';
  };
  HC.primaryBtn = function (label, attrs, iconName) {
    return '<button type="button" class="btn btn-primary"' + HC.attrs(attrs) + '>' + (iconName ? icon(iconName) : '') + esc(label) + '</button>';
  };
  HC.outlineBtn = function (label, attrs, iconName) {
    return '<button type="button" class="btn btn-outline"' + HC.attrs(attrs) + '>' + (iconName ? icon(iconName) : '') + esc(label) + '</button>';
  };
  HC.ghostBtn = function (label, attrs, iconName) {
    return '<button type="button" class="btn btn-ghost"' + HC.attrs(attrs) + '>' + (iconName ? icon(iconName) : '') + esc(label) + '</button>';
  };
  HC.iconBtn = function (iconName, label, attrs, extraCls) {
    return '<button type="button" class="icon-btn' + (extraCls ? ' ' + extraCls : '') + '" aria-label="' + esc(label) + '" title="' + esc(label) + '"' + HC.attrs(attrs) + '>' + icon(iconName) + '</button>';
  };
  HC.attrs = function (obj) {
    let out = '';
    Object.keys(obj || {}).forEach(function (k) {
      const v = obj[k];
      if (v === undefined || v === null || v === false) return;
      const attr = k === 'ariaCurrent' ? 'aria-current' : k === 'ariaExpanded' ? 'aria-expanded' : k === 'ariaHaspopup' ? 'aria-haspopup' : k === 'ariaSelected' ? 'aria-selected' : k;
      out += ' ' + attr + '="' + esc(v === true ? 'true' : v) + '"';
    });
    return out;
  };

  /* ---------- 状态块 / 错误块 / 骨架 ---------- */
  HC.stateBlock = function (o) {
    return '<div class="state" role="' + (o.role || 'status') + '">' +
      '<span class="state-icon' + (o.tone ? ' is-' + o.tone : '') + '">' + icon(o.icon || 'info') + '</span>' +
      '<h2 class="state-title">' + esc(o.title) + '</h2>' +
      (o.desc ? '<p class="state-desc">' + o.desc + '</p>' : '') +
      (o.actions ? '<div class="state-actions">' + o.actions + '</div>' : '') +
      (o.details ? '<details class="tech"><summary>技术详情</summary><code>' + esc(o.details) + '</code></details>' : '') +
    '</div>';
  };
  HC.errorBlock = function (o) {
    return '<div class="error-block" role="alert">' +
      '<div class="error-block-head">' + icon('alert-circle') + '<div><div class="error-title">' + esc(o.title) + '</div><div class="error-text">' + o.desc + '</div></div></div>' +
      '<div class="error-actions">' + HC.primaryBtn('重试', { 'data-action': 'retry' }, 'refresh') + '</div>' +
      (o.details ? '<details class="tech"><summary>技术详情</summary><code>' + esc(o.details) + '</code></details>' : '') +
    '</div>';
  };
  HC.skTable = function (rows, cols, opts) {
    opts = opts || {};
    let out = '<div class="table-wrap desktop-table" aria-busy="true" aria-label="正在加载"><table><tbody>';
    for (let i = 0; i < rows; i++) {
      let tds = '';
      for (let c = 0; c < cols; c++) {
        if (c === 0) {
          tds += '<td><div class="cell-main"><span class="sk sk-avatar"></span><div class="skeleton-stack"><span class="sk sk-line" style="width:' + (110 + ((i * 13 + c * 7) % 40)) + 'px"></span><span class="sk sk-line" style="width:64px;height:10px"></span></div></div></td>';
        } else if (c === cols - 1) {
          tds += '<td class="col-actions"><span class="sk sk-line" style="width:24px;height:24px;margin-left:auto;border-radius:6px"></span></td>';
        } else {
          tds += '<td><span class="sk sk-line" style="width:' + (48 + ((i * 11 + c * 9) % 36)) + 'px"></span></td>';
        }
      }
      out += '<tr class="sk-table-row">' + tds + '</tr>';
    }
    out += '</tbody></table></div>';
    // mobile skeleton cards
    out += '<div class="mobile-list" aria-hidden="true">';
    for (let j = 0; j < Math.min(rows, 4); j++) out += '<div class="m-card"><div class="skeleton-stack"><span class="sk sk-line" style="width:45%"></span><span class="sk sk-line" style="width:70%"></span><span class="sk sk-line" style="width:58%"></span></div></div>';
    out += '</div>';
    return out;
  };
  HC.skMetrics = function (n) {
    let out = '<div class="metrics metrics-3" aria-busy="true" aria-label="正在加载">';
    for (let i = 0; i < n; i++) out += '<div class="card sk-metric-card"><span class="sk sk-line" style="width:60px"></span><span class="sk sk-line" style="width:84px;height:24px"></span><span class="sk sk-line" style="width:80%"></span></div>';
    return out + '</div>';
  };
  HC.skCards = function (n, cls) {
    let out = '<div class="' + (cls || 'app-grid') + '" aria-busy="true" aria-label="正在加载">';
    for (let i = 0; i < n; i++) out += '<div class="card card-pad"><div class="app-head"><span class="sk sk-avatar" style="border-radius:8px"></span><div class="skeleton-stack" style="flex:1"><span class="sk sk-line" style="width:42%"></span><span class="sk sk-line" style="width:28%"></span></div></div><span class="sk sk-line" style="width:92%"></span><span class="sk sk-line" style="width:70%"></span><span class="sk sk-line" style="width:56%"></span></div>';
    return out + '</div>';
  };

  /* ---------- Toast ---------- */
  let toastTimer = null;
  HC.toast = function (kind, msg) {
    const region = document.getElementById('toastRegion');
    if (!region) return;
    region.innerHTML = '<div class="toast' + (kind === 'error' ? ' is-error' : '') + '" role="status"><svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' + (kind === 'error' ? '<circle cx="12" cy="12" r="10"/><path d="m15 9-6 6"/><path d="m9 9 6 6"/>' : '<circle cx="12" cy="12" r="10"/><path d="m9 12 2 2 4-4"/>') + '</svg><span class="toast-text">' + esc(msg) + '</span></div>';
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { if (region) region.innerHTML = ''; }, 5000);
  };

  /* ---------- 对话框基础设施（原生 <dialog>，支持 Esc、焦点陷阱、backdrop） ---------- */
  HC.lastFocus = null;
  HC.openDialog = function (d) {
    if (!HC.state.dialog) HC.lastFocus = document.activeElement;
    HC.state.dialog = d;
    HC.renderDialog();
  };
  HC.closeDialog = function () {
    HC.state.dialog = null;
    HC.renderDialog();
    const lf = HC.lastFocus;
    HC.lastFocus = null;
    if (lf && document.contains(lf) && lf.focus) { try { lf.focus(); } catch (e) {} }
  };
  HC.renderDialog = function () {
    const layer = document.getElementById('dialogLayer');
    if (!layer) return;
    Array.prototype.forEach.call(layer.querySelectorAll('dialog'), function (el) { try { el.close(); } catch (e) {} });
    const appRoot = document.getElementById('appRoot');
    const demoBar = document.getElementById('demoBar');
    if (appRoot) { if (HC.state.dialog) appRoot.setAttribute('aria-hidden', 'true'); else appRoot.removeAttribute('aria-hidden'); }
    if (demoBar) { if (HC.state.dialog) demoBar.setAttribute('aria-hidden', 'true'); else demoBar.removeAttribute('aria-hidden'); }
    if (!HC.state.dialog) { layer.innerHTML = ''; document.body.style.overflow = ''; return; }
    const d = HC.state.dialog;
    const def = HC.dialogs[d.type] ? HC.dialogs[d.type](d) : HC.dialogs.unknown(d);
    const sizeCls = def.size === 'wide' ? ' dialog-wide' : def.size === 'narrow' ? ' dialog-narrow' : '';
    layer.innerHTML = '<dialog class="dialog' + sizeCls + (def.cls ? ' ' + def.cls : '') + '" aria-labelledby="dlgTitle">' +
      '<div class="dialog-head"><div class="dialog-head-text"><h2 class="dialog-title" id="dlgTitle">' + esc(def.title) + '</h2>' +
      (def.desc ? '<p class="dialog-desc">' + def.desc + '</p>' : '') + '</div>' +
      '<button type="button" class="icon-btn icon-btn-sm" data-action="dialog-cancel" aria-label="关闭对话框">' + icon('x') + '</button></div>' +
      def.body + '</dialog>';
    const dlg = layer.querySelector('dialog');
    if (dlg.showModal) { try { dlg.showModal(); } catch (e) { dlg.setAttribute('open', ''); } } else dlg.setAttribute('open', '');
    dlg.addEventListener('cancel', function (ev) { ev.preventDefault(); HC.closeDialog(); });
    document.body.style.overflow = 'hidden';
    const auto = dlg.querySelector('[data-autofocus]');
    if (auto && auto.focus) auto.focus();
    else {
      const first = dlg.querySelector('.dialog-body input:not([type="checkbox"]):not([type="radio"]), .dialog-body select, .dialog-body textarea');
      if (first) { try { first.focus(); } catch (e) {} }
    }
  };

  /* ---------- 浮动菜单 ---------- */
  HC.openMenu = function (m) {
    HC.state.menu = m;
    HC.renderMenu();
  };
  HC.closeMenu = function (restoreFocus) {
    if (!HC.state.menu) return;
    const m = HC.state.menu;
    HC.state.menu = null;
    HC.renderMenu();
    if (restoreFocus && m.anchorEl && document.contains(m.anchorEl)) { try { m.anchorEl.focus(); } catch (e) {} }
    const button = document.querySelector('.glass-held[aria-expanded="true"]');
    if (!restoreFocus && button) button.setAttribute('aria-expanded', 'false');
  };
  HC.renderMenu = function () {
    const layer = document.getElementById('menuLayer');
    if (!layer) return;
    if (!HC.state.menu) { layer.innerHTML = ''; return; }
    const m = HC.state.menu;
    const items = HC.menuItems(m);
    layer.innerHTML = '<div class="menu" role="menu" aria-label="' + esc(m.label || '菜单') + '">' + items + '</div>';
    const el = layer.querySelector('.menu');
    const r = el.getBoundingClientRect();
    const a = m.anchor || { left: innerWidth - 260, right: innerWidth - 8, top: 56, bottom: 96 };
    let left = m.align === 'left' ? a.left : a.right - r.width;
    left = Math.max(8, Math.min(left, innerWidth - r.width - 8));
    let top = a.bottom + 6;
    if (top + r.height > innerHeight - 8) top = Math.max(8, a.top - r.height - 6);
    el.style.left = Math.round(left) + 'px';
    el.style.top = Math.round(top) + 'px';
    el.style.animation = 'pop-in 0.12s ease-out';
    const first = el.querySelector('.menu-item:not(:disabled)');
    if (first) { try { first.focus(); } catch (e) {} }
  };
  HC.menuItem = function (label, attrs, opts) {
    opts = opts || {};
    return '<button type="button" class="menu-item' + (opts.danger ? ' is-danger' : '') + '" role="menuitem"' + HC.attrs(attrs) + (opts.disabled ? ' disabled aria-disabled="true"' : '') + '>' +
      (opts.icon ? icon(opts.icon) : '') + '<span class="menu-item-text"><span>' + esc(label) + '</span>' + (opts.hint ? '<span class="menu-item-hint">' + esc(opts.hint) + '</span>' : '') + '</span></button>';
  };
  HC.menuItems = function (m) {
    const mi = HC.menuItem;
    if (m.type === 'account') {
      return '<div class="menu-label">陈屿</div>' +
        mi('我的 FDE2E 账号', { 'data-action': 'goto-portal' }, { icon: 'external-link' }) +
        '<div class="menu-sep"></div>' +
        mi('退出登录', { 'data-action': 'logout' }, { icon: 'log-out', danger: true });
    }
    if (m.type === 'scope') {
      return '<div class="menu-label">视图作用域</div>' +
        mi('全站', { 'data-action': 'menu-noop' }, { icon: 'check' }) +
        mi('我的资产', { 'data-action': 'goto-portal' }, { icon: 'user' });
    }
    if (m.type === 'notif') {
      return '<div class="menu-label">通知</div>' +
        mi('2 条组织创建申请待审核', { 'data-action': 'notif-open', 'data-page': 'org-requests' }, { icon: 'inbox' }) +
        mi('青禾餐饮加入 Dive 尝鲜名单', { 'data-action': 'notif-open', 'data-page': 'apps' }, { icon: 'layers' }) +
        mi('3 条线索待转客户', { 'data-action': 'notif-open', 'data-page': 'customers', 'data-tab': 'leads' }, { icon: 'inbox' }) +
        mi('1 条内部邀请待接受', { 'data-action': 'notif-open', 'data-page': 'invite-registrations' }, { icon: 'ticket' });
    }
    if (m.type === 'row-employee') {
      const e = HC.empById(m.id);
      return mi('查看与分配能力', { 'data-action': 'go-caps', 'data-id': m.id }, { icon: 'key-round' }) +
        mi('更改角色', { 'data-action': 'open-dialog', 'data-dialog': 'employee-role', 'data-id': m.id }, { icon: 'shield-check' }) +
        mi('重置凭证', { 'data-action': 'open-dialog', 'data-dialog': 'employee-reset', 'data-id': m.id }, { icon: 'key-round' }) +
        '<div class="menu-sep"></div>' +
        (e.status === 'active'
          ? mi('禁用员工', { 'data-action': 'open-dialog', 'data-dialog': 'employee-toggle', 'data-id': m.id }, { icon: 'ban', danger: true })
          : mi('解禁员工', { 'data-action': 'open-dialog', 'data-dialog': 'employee-toggle', 'data-id': m.id }, { icon: 'user-check' }));
    }
    if (m.type === 'row-customer') {
      const c = HC.custById(m.id);
      return mi('查看客户详情', { 'data-action': 'go-customer', 'data-id': m.id }, { icon: 'user' }) +
        mi('套用权限模板', { 'data-action': 'open-dialog', 'data-dialog': 'quick-apply', 'data-id': m.id }, { icon: 'badge-check' }) +
        '<div class="menu-sep"></div>' +
        (c.status === 'active'
          ? mi('禁用客户', { 'data-action': 'open-dialog', 'data-dialog': 'customer-toggle', 'data-id': m.id }, { icon: 'ban', danger: true })
          : mi('解禁客户', { 'data-action': 'open-dialog', 'data-dialog': 'customer-toggle', 'data-id': m.id }, { icon: 'user-check' }));
    }
    if (m.type === 'row-lead') {
      const l = HC.LEADS.filter(function (x) { return x.id === m.id; })[0];
      if (!l) return '';
      if (l.status === 'converted') {
        return mi('查看已转客户', { 'data-action': 'go-customer', 'data-id': l.customerId }, { icon: 'user' }) +
          mi('已关联客户，不可重复开户', { disabled: true }, { icon: 'circle-check', disabled: true });
      }
      return mi('转为客户', { 'data-action': 'open-dialog', 'data-dialog': 'lead-convert', 'data-id': m.id }, { icon: 'corner-down-right' });
    }
    if (m.type === 'row-template') {
      const t = HC.TEMPLATE_BY_ID[m.id];
      return mi('编辑模板', { 'data-action': 'go-template-edit', 'data-id': m.id }, { icon: 'square-pen' }) +
        mi('套用模板', { 'data-action': 'go-template-apply', 'data-id': m.id }, { icon: 'badge-check' }) +
        '<div class="menu-sep"></div>' +
        mi(t.builtin ? '删除模板（种子模板不可删除）' : '删除模板', { 'data-action': 'open-dialog', 'data-dialog': 'template-delete', 'data-id': m.id }, { icon: 'trash', danger: true });
    }
    if (m.type === 'row-org-member') {
      const org = HC.orgById(m.org); const mem = HC.orgMember(org, m.id);
      if (!mem) return '';
      if (mem.role === 'owner') {
        return mi('所有者不可降级或移出', { disabled: true }, { icon: 'lock', disabled: true, hint: '需先转移所有者' });
      }
      return mi('更改组织角色', { 'data-action': 'open-dialog', 'data-dialog': 'org-role', 'data-org': m.org, 'data-id': m.id }, { icon: 'shield-check' }) +
        mi('转移所有者', { 'data-action': 'open-dialog', 'data-dialog': 'org-owner-transfer', 'data-org': m.org, 'data-id': m.id }, { icon: 'key-round', hint: '原 owner 降为管理员' }) +
        '<div class="menu-sep"></div>' +
        mi('移出组织', { 'data-action': 'open-dialog', 'data-dialog': 'org-member-remove', 'data-org': m.org, 'data-id': m.id }, { icon: 'user-x', danger: true, hint: '释放 1 个席位' });
    }
    if (m.type === 'row-org-invite') {
      const inv = (HC.orgById(m.org).invitations || []).filter(function (x) { return x.id === m.id; })[0];
      if (!inv || inv.status !== 'active') return mi('邀请已失效', { disabled: true }, { icon: 'circle-slash', disabled: true });
      return mi('吊销邀请', { 'data-action': 'open-dialog', 'data-dialog': 'org-invite-revoke', 'data-org': m.org, 'data-id': m.id }, { icon: 'ban', danger: true });
    }
    if (m.type === 'row-org-cap') {
      return mi('移除组织授权', { 'data-action': 'open-dialog', 'data-dialog': 'org-grant-remove', 'data-org': m.org, 'data-id': m.id }, { icon: 'trash', danger: true, hint: '成员继承随之下线' });
    }
    if (m.type === 'row-org-app') {
      return mi('回收应用授权', { 'data-action': 'open-dialog', 'data-dialog': 'org-app-revoke', 'data-org': m.org, 'data-id': m.id }, { icon: 'ban', danger: true, hint: '只回收本应用 source=app 能力' });
    }
    return '';
  };

  /* ---------- 壳层 ---------- */
  HC.topbar = function () {
    const s = HC.state;
    const meta = HC.ROUTE_META[s.page] || { title: '' };
    const themeIcon = s.theme === 'dark' ? 'sun' : 'moon';
    const themeLabel = s.theme === 'dark' ? '切换到亮色主题' : '切换到暗色主题';
    return '<header class="topbar glass-panel">' +
      '<div class="topbar-inner">' +
        '<button type="button" class="icon-btn mobile-menu-btn" data-action="open-nav" aria-label="打开导航菜单">' + icon('menu') + '</button>' +
        '<span class="topbar-brand"><span class="brand-mark" aria-hidden="true">' + icon('shapes') + '</span><span class="topbar-brand-name">Hive 管理端</span></span>' +
        '<span class="topbar-spacer"></span>' +
        '<button type="button" class="top-search" data-action="cmd-open" aria-label="打开命令面板搜索页面、员工、组织、应用">' + icon('search') + '<span class="top-search-text">搜索</span><span class="kbd">⌘K</span></button>' +
        '<button type="button" class="scope-btn glass-held" data-action="open-menu" data-menu="scope" aria-haspopup="menu" aria-expanded="false">' + icon('globe') + '<span class="scope-label">作用域</span><span class="nowrap">全站</span>' + icon('chevron-down', 'ico ico-sm') + '</button>' +
        '<button type="button" class="icon-btn has-dot" data-action="open-menu" data-menu="notif" aria-haspopup="menu" aria-expanded="false" aria-label="通知（3 条未读）" title="通知">' + icon('bell') + '<span class="dot" aria-hidden="true"></span></button>' +
        '<button type="button" class="icon-btn" data-action="toggle-theme" aria-label="' + themeLabel + '" title="' + themeLabel + '">' + icon(themeIcon) + '</button>' +
        '<button type="button" class="account-btn glass-held" data-action="open-menu" data-menu="account" aria-haspopup="menu" aria-expanded="false" aria-label="账户菜单：陈屿（内部管理员）">' + HC.avatar('陈屿', { brand: true }) + '<span class="account-name">陈屿</span>' + icon('chevron-down', 'ico ico-sm') + '</button>' +
      '</div></header>';
  };
  HC.sidebar = function () {
    const s = HC.state;
    const activePage = (HC.ROUTE_META[s.page] || {}).active || s.page;
    const nav = HC.NAV.map(function (g) {
      const collapsed = !!s.navCollapsed[g.id];
      return '<div class="nav-section">' +
        '<button type="button" class="nav-group-toggle glass-held" data-action="toggle-group" data-group="' + g.id + '" aria-expanded="' + (!collapsed) + '">' + icon(g.icon) + '<span class="glass-chosen-label">' + esc(g.label) + '</span>' + icon('chevron-right', 'nav-chevron') + '</button>' +
        '<div class="nav-sub"' + (collapsed ? ' hidden' : '') + '>' + g.items.map(function (it) {
          const cur = activePage === it.page;
          return '<button type="button" class="nav-link' + (cur ? ' glass-chosen' : '') + '" data-action="go" data-page="' + it.page + '"' + (cur ? ' aria-current="page"' : '') + '>' + icon(it.icon) + '<span class="glass-chosen-label">' + esc(it.label) + '</span></button>';
        }).join('') + '</div></div>';
    }).join('');
    return '<aside class="sidebar glass-panel" aria-label="管理端导航">' +
      '<div class="brand"><span class="brand-mark" aria-hidden="true">' + icon('shapes') + '</span><div class="brand-text"><span class="brand-name">Hive 管理端</span><span class="brand-sub">hive.fde2e.com</span></div>' +
      '<button type="button" class="icon-btn icon-btn-sm mobile-menu-btn" data-action="close-nav" aria-label="关闭导航菜单">' + icon('x') + '</button></div>' +
      '<nav class="nav" aria-label="管理端主导航">' + nav + '</nav>' +
      '<div class="sidebar-foot">' +
        '<button type="button" class="sidebar-link" data-action="goto-portal">' + icon('external-link') + '<span>我的 FDE2E 账号</span></button>' +
      '</div></aside>';
  };
  HC.shellHTML = function (inner) {
    const s = HC.state;
    const tabWrap = inner && inner.__tabbable;
    return '<a class="skip-link" href="#main">跳到主要内容</a>' +
      '<div class="shell' + (s.navOpen ? ' nav-open' : '') + '">' +
        '<button type="button" class="nav-scrim" data-action="close-nav" aria-label="关闭导航菜单" tabindex="-1"></button>' +
        HC.sidebar() +
        '<div class="main">' + HC.topbar() + '<main class="content" id="main" tabindex="-1"><div class="page-stack">' + (inner || '') + '</div></main></div>' +
      '</div>';
  };

  /* ---------- 统一状态外壳：loading/empty/error/forbidden/success 的页面内呈现 ---------- */
  HC.forbiddenHTML = function () {
    return '<div class="auth-shell-page">' +
      '<header class="topbar glass-panel"><div class="topbar-inner"><span class="topbar-brand" style="display:flex"><span class="brand-mark" aria-hidden="true">' + icon('shapes') + '</span><span class="topbar-brand-name">Hive 管理端</span></span><span class="topbar-spacer"></span>' +
      '<button type="button" class="icon-btn" data-action="toggle-theme" aria-label="切换主题">' + icon(HC.state.theme === 'dark' ? 'sun' : 'moon') + '</button></div></header>' +
      '<main class="content" id="main"><div class="card">' + HC.stateBlock({
        icon: 'lock', tone: 'warning', title: '需要内部管理员权限',
        desc: '管理端仅对内 FDE2E 管理员开放。普通员工与客户请回到 FDE2E 账号。',
        actions: '<button type="button" class="btn btn-primary" data-action="goto-portal">' + icon('arrow-left') + '返回我的 FDE2E 账号</button><button type="button" class="btn btn-outline" data-action="forbidden-demo-default">' + icon('undo') + '以管理员身份继续查看（演示）</button>'
      }) + '</div></main></div>';
  };
  HC.successBanner = function (msg) {
    return '<div class="alert alert-success" role="status">' + icon('circle-check') + '<div class="alert-body"><div class="alert-title">操作成功</div><div>' + esc(msg) + '</div></div></div>';
  };

  /* ---------- 顶层渲染 ---------- */
  HC.render = function () {
    const s = HC.state;
    document.documentElement.classList.toggle('dark', s.theme === 'dark');
    document.documentElement.classList.toggle('light', s.theme !== 'dark');
    const meta = document.querySelector('meta[name="color-scheme"]');
    if (meta) meta.setAttribute('content', s.theme === 'dark' ? 'dark light' : 'light dark');
    const root = document.getElementById('appRoot');
    if (!root) return;
    if (s.uiState === 'forbidden' && s.page !== 'states') {
      root.innerHTML = HC.forbiddenHTML();
    } else {
      const fn = HC.pages[s.page] || HC.pages.users;
      let inner = fn();
      if (s.uiState === 'success' && s.successMsg) inner = HC.successBanner(s.successMsg) + inner;
      root.innerHTML = HC.shellHTML(inner);
    }
    HC.syncDemo();
  };
  HC.syncDemo = function () {
    const s = HC.state;
    const cur = document.getElementById('demoCurrent');
    if (cur) cur.textContent = '· ' + (HC.PAGE_LABELS[s.page] || s.page) + (s.uiState !== 'default' ? ' ' + s.uiState : '');
    const set = function (id, v) { const el = document.getElementById(id); if (el && String(el.value) !== String(v)) el.value = v; };
    set('ctlPage', s.page);
    set('ctlState', s.uiState);
    set('ctlTheme', s.theme);
    set('ctlScene', s.dialog ? s.dialog.type + ':' + (s.dialog.kind || s.dialog.app || s.dialog.id || '') : '');
    const bar = document.getElementById('demoBar');
    if (bar && bar.hasAttribute('open')) document.body.style.setProperty('--demo-height', bar.offsetHeight + 'px');
  };

  /* ---------- 导航（切页） ---------- */
  HC.go = function (page, params) {
    const s = HC.state;
    s.page = page;
    s.uiState = 'default';
    s.successMsg = null;
    s.tab = null;
    s.dialog = null;
    s.menu = null;
    s.navOpen = false;
    s.apply.preview = null; s.apply.stale = false; s.apply.result = null;
    params = params || {};
    if (params.tab) s.tab = params.tab;
    if (params.id) {
      if (page === 'org-detail') s.orgId = params.id;
      if (page === 'customer-detail') s.customerId = params.id;
    }
    if (page === 'trusted') {}
    if (page === 'template-edit') { HC.state.editDraft = HC.buildEditDraft(params.id || null); }
    if (page === 'template-apply') {
      HC.state.apply.templateId = params.template || HC.state.apply.templateId || 'tpl_customer_default';
      HC.state.apply.targetType = params.kind === 'org' ? 'org' : 'subject';
      HC.state.apply.targets = params.id ? [params.id] : [];
      HC.state.apply.orgId = params.kind === 'org' && params.id ? params.id : '';
      HC.state.apply.mode = params.mode || 'replace';
      HC.state.apply.preview = null; HC.state.apply.stale = false; HC.state.apply.result = null;
    }
    if (page === 'capabilities' && params.id) { HC.state.capsSubject = params.id; HC.state.capsDraft = null; }
    if (page === 'apps' && params.tab) s.filters.app = params.tab;
    if (page === 'customers' && params.tab) s.filters.custTab = params.tab;
    if (window.scrollTo) window.scrollTo(0, 0);
    HC.render();
  };
})();
