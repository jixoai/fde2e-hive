/* Hive 管理端设计原型 —— 页面：员工管理（员工列表 / 能力分配 / 邮箱管理 / 邀请注册） */
(function () {
  'use strict';
  const HC = window.HC;
  HC.pages = HC.pages || {};

  HC.pager = function (total, page, pageSize, action) {
    const pages = Math.max(1, Math.ceil(total / pageSize));
    const p = Math.min(Math.max(1, page), pages);
    const from = total === 0 ? 0 : (p - 1) * pageSize + 1;
    const to = Math.min(total, p * pageSize);
    let btns = '<button type="button" class="page-btn" data-action="' + action + '" data-page="' + (p - 1) + '"' + (p <= 1 ? ' disabled aria-disabled="true"' : '') + ' aria-label="上一页">' + HC.icon('chevron-left') + '</button>';
    for (let i = 1; i <= pages; i++) btns += '<button type="button" class="page-btn" data-action="' + action + '" data-page="' + i + '"' + (i === p ? ' aria-current="page"' : '') + '>' + i + '</button>';
    btns += '<button type="button" class="page-btn" data-action="' + action + '" data-page="' + (p + 1) + '"' + (p >= pages ? ' disabled aria-disabled="true"' : '') + ' aria-label="下一页">' + HC.icon('chevron-right') + '</button>';
    return '<div class="pager"><span class="pager-count">第 ' + from + '–' + to + ' 条，共 ' + total + ' 条</span><div class="pager-btns">' + btns + '</div></div>';
  };

  HC.filteredEmployees = function () {
    const f = HC.state.filters.emp;
    let list = HC.EMPLOYEES.slice();
    if (f.q) {
      const q = f.q.toLowerCase();
      list = list.filter(function (e) {
        return (e.name + ' ' + e.username + ' ' + (e.contactEmail || '')).toLowerCase().indexOf(q) >= 0;
      });
    }
    if (f.kind) list = list.filter(function (e) { return e.actorKind === f.kind; });
    if (f.role) list = list.filter(function (e) { return e.role === f.role; });
    if (f.status) list = list.filter(function (e) { return e.status === f.status; });
    return list;
  };

  HC.empStatus = function (e) {
    return e.status === 'active' ? '<span class="cell-muted">生效中</span>' : HC.badge('已禁用', 'danger');
  };
  HC.roleText = function (role) { return role === 'admin' ? '管理员' : '成员'; };
  HC.kindText = function (kind) { return kind === 'agent' ? 'AI 员工' : '人类'; };

  /* =========================================================
     员工列表 /users
     ========================================================= */
  HC.pages.users = function () {
    const s = HC.state;
    const f = s.filters.emp;
    const all = HC.EMPLOYEES;
    const isFiltering = !!(f.q || f.kind || f.role || f.status);
    const head = HC.pageHead('员工列表', null,
      HC.primaryBtn('创建员工', { 'data-action': 'open-dialog', 'data-dialog': 'employee-create', 'data-kind': 'human' }, 'user-plus'));
    const crumbs = HC.crumbs([{ label: '员工管理' }, { label: '员工列表' }]);
    const tabsHTML = HC.tabs([
      { key: 'all', label: '全部', count: all.length },
      { key: 'human', label: '人类员工', count: all.filter(function (e) { return e.actorKind === 'human'; }).length },
      { key: 'agent', label: 'AI 员工', count: all.filter(function (e) { return e.actorKind === 'agent'; }).length }
    ], (f.kind || 'all') === 'all' ? 'all' : f.kind, 'tab-kind', '员工类型');

    if (s.uiState === 'loading') return crumbs + head + HC.skMetrics(3) + HC.skTable(6, 5);
    if (s.uiState === 'error') return crumbs + head + HC.errorBlock({
      title: '员工列表加载失败', desc: '数据没有被修改，可以重试。',
      details: 'E_UPSTREAM_TIMEOUT · req_a91c02 · GET /api/admin/accounts?realm=internal'
    });
    if (s.uiState === 'empty') {
      return crumbs + head + tabsHTML + '<div class="card">' + HC.stateBlock({
        icon: 'users', tone: 'brand', title: '还没有员工',
        desc: '创建第一位员工，或发送内部邀请。',
        actions: HC.primaryBtn('创建员工', { 'data-action': 'open-dialog', 'data-dialog': 'employee-create', 'data-kind': 'human' }, 'user-plus') + HC.outlineBtn('邀请注册', { 'data-action': 'go', 'data-page': 'invite-registrations' }, 'ticket')
      }) + '</div>';
    }

    const activeCount = all.filter(function (e) { return e.status === 'active'; }).length;
    const agentCount = all.filter(function (e) { return e.actorKind === 'agent' && e.status === 'active'; }).length;
    const bannedCount = all.filter(function (e) { return e.status === 'banned'; }).length;
    const metrics = '<div class="metrics metrics-3">' +
      '<div class="card metric"><span class="metric-label">生效中人类员工</span><span class="metric-num tnum">' + (activeCount - agentCount) + '</span><span class="metric-sub">含管理员 ' + all.filter(function (e) { return e.role === 'admin' && e.status === 'active'; }).length + ' 名</span></div>' +
      '<div class="card metric"><span class="metric-label">生效中 AI 员工</span><span class="metric-num tnum">' + agentCount + '</span><span class="metric-sub">标准账号</span></div>' +
      '<div class="card metric"><span class="metric-label">已禁用</span><span class="metric-num tnum">' + bannedCount + '</span><span class="metric-sub">禁用后会话吊销</span></div>' +
      '</div>';

    const filtered = HC.filteredEmployees();
    const pageSize = 10;
    const totalPages = Math.max(1, Math.ceil(filtered.length / pageSize));
    if (f.page > totalPages) f.page = totalPages;
    if (f.page < 1) f.page = 1;
    const start = (f.page - 1) * pageSize;
    const rowsData = filtered.slice(start, start + pageSize);

    const toolbar = '<div class="toolbar">' +
      '<div class="search-box">' + HC.icon('search') + '<input id="empSearch" type="search" placeholder="搜索姓名或用户名" aria-label="搜索员工" value="' + HC.esc(f.q) + '"></div>' +
      '<span class="select-wrap"><select class="select" id="empRole" aria-label="角色"><option value="">全部角色</option><option value="admin"' + (f.role === 'admin' ? ' selected' : '') + '>管理员</option><option value="user"' + (f.role === 'user' ? ' selected' : '') + '>成员</option></select>' + HC.icon('chevron-down') + '</span>' +
      '<span class="select-wrap"><select class="select" id="empStatus" aria-label="状态"><option value="">全部状态</option><option value="active"' + (f.status === 'active' ? ' selected' : '') + '>生效中</option><option value="banned"' + (f.status === 'banned' ? ' selected' : '') + '>已禁用</option></select>' + HC.icon('chevron-down') + '</span>' +
      '<span class="toolbar-spacer"></span>' + HC.iconBtn('refresh', '刷新列表', { 'data-action': 'reload' }) + '</div>';

    if (filtered.length === 0 && isFiltering) {
      return crumbs + head + tabsHTML + metrics + toolbar + '<div class="card">' + HC.stateBlock({
        icon: 'search', tone: 'brand', title: '没有匹配的员工',
        actions: HC.outlineBtn('清空筛选', { 'data-action': 'clear-emp-filters' }, 'list-filter')
      }) + '</div>';
    }

    const rows = rowsData.map(function (e) {
      return '<tr>' +
        '<td>' + HC.who(e.name, e.username, { icon: e.actorKind === 'agent' ? 'bot' : null }) + '</td>' +
        '<td><span class="cell-muted">' + HC.kindText(e.actorKind) + '</span></td>' +
        '<td><span class="cell-muted">' + HC.roleText(e.role) + '</span></td>' +
        '<td>' + HC.empStatus(e) + '</td>' +
        '<td class="hide-secondary"><span class="cell-muted">' + HC.esc(e.lastLogin) + '</span></td>' +
        '<td class="col-actions"><button type="button" class="icon-btn icon-btn-sm" data-action="open-menu" data-menu="row-employee" data-id="' + e.id + '" aria-haspopup="menu" aria-label="' + HC.esc(e.name) + ' 的更多操作" title="更多操作">' + HC.icon('more') + '</button></td>' +
      '</tr>';
    }).join('');

    const mobiles = rowsData.map(function (e) {
      return '<div class="m-card"><div class="m-head">' + HC.who(e.name, e.username, { icon: e.actorKind === 'agent' ? 'bot' : null }) +
        '<button type="button" class="icon-btn icon-btn-sm" data-action="open-menu" data-menu="row-employee" data-id="' + e.id + '" aria-haspopup="menu" aria-label="' + HC.esc(e.name) + ' 的更多操作" title="更多操作">' + HC.icon('more') + '</button></div>' +
        '<div class="m-meta"><span class="m-meta-item">' + HC.kindText(e.actorKind) + '</span><span class="m-meta-item">' + HC.roleText(e.role) + '</span><span class="m-meta-item">' + HC.empStatus(e) + '</span></div>' +
        '<div class="m-meta"><span class="m-meta-item">' + HC.icon('clock') + HC.esc(e.lastLogin) + '</span></div></div>';
    }).join('');

    const table = '<div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col">员工</th><th scope="col">主体类型</th><th scope="col">角色</th><th scope="col">状态</th><th scope="col" class="hide-secondary">最近登录</th><th scope="col" class="col-actions"><span class="sr-only">操作</span></th></tr></thead><tbody>' + rows + '</tbody></table></div>';
    const mobileList = '<div class="mobile-list" aria-label="员工列表">' + mobiles + '</div>';

    return crumbs + head + tabsHTML + metrics + toolbar + table + mobileList + HC.pager(filtered.length, f.page, pageSize, 'emp-page');
  };

  /* =========================================================
     能力分配 /capabilities
     ========================================================= */
  HC.capsSnapshot = function (subjectId) {
    const e = HC.empById(subjectId) || HC.CUSTOMERS.filter(function (c) { return c.id === subjectId; })[0];
    return { subject: e, base: (e && e.direct ? e.direct.slice() : []) };
  };
  HC.ensureCapsDraft = function () {
    const s = HC.state;
    const id = s.capsSubject;
    if (!s.capsDraft || s.capsDraftFor !== id) {
      const snap = HC.capsSnapshot(id);
      s.capsBase = snap.base;
      s.capsDraft = snap.base.slice();
      s.capsDraftFor = id;
    }
    return s.capsDraft;
  };
  HC.pages.capabilities = function () {
    const s = HC.state;
    const subjects = HC.EMPLOYEES.concat(HC.CUSTOMERS);
    const subj = HC.empById(s.capsSubject) || HC.CUSTOMERS.filter(function (c) { return c.id === s.capsSubject; })[0];
    const head = HC.pageHead('能力分配', null,
      HC.outlineBtn('用模板套用', { 'data-action': 'go', 'data-page': 'template-apply', 'data-template': 'tpl_customer_default' }, 'badge-check'));
    const crumbs = HC.crumbs([{ label: '员工管理', page: 'users' }, { label: '能力分配' }]);
    if (s.uiState === 'loading') {
      return crumbs + head + '<div class="caps-layout" aria-busy="true" aria-label="正在加载"><div class="card card-pad caps-subjects"><div class="skeleton-stack"><span class="sk sk-line" style="width:60%"></span><span class="sk sk-line" style="width:80%"></span><span class="sk sk-line" style="width:72%"></span><span class="sk sk-line" style="width:66%"></span></div></div><div class="card card-pad"><div class="skeleton-stack"><span class="sk sk-line" style="width:40%"></span><span class="sk sk-line" style="width:92%"></span><span class="sk sk-line" style="width:88%"></span><span class="sk sk-line" style="width:90%"></span></div></div><div class="card card-pad summary-card"><div class="skeleton-stack"><span class="sk sk-line" style="width:50%"></span><span class="sk sk-line" style="width:90%"></span></div></div></div>';
    }
    if (s.uiState === 'error') {
      return crumbs + head + HC.errorBlock({ title: '能力目录加载失败', desc: '没有修改任何授权，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_7bc219 · GET /api/admin/capabilities' });
    }
    if (s.uiState === 'empty' || subjects.length === 0) {
      return crumbs + head + '<div class="card">' + HC.stateBlock({
        icon: 'sparkles', tone: 'brand', title: '还没有可分配能力的主体',
        actions: HC.primaryBtn('创建员工', { 'data-action': 'open-dialog', 'data-dialog': 'employee-create', 'data-kind': 'human' }, 'user-plus') + HC.outlineBtn('去权限模板', { 'data-action': 'go', 'data-page': 'permission-templates' }, 'badge-check')
      }) + '</div>';
    }
    if (!subj) { s.capsSubject = HC.EMPLOYEES[0].id; s.capsDraft = null; return HC.pages.capabilities(); }
    const draft = HC.ensureCapsDraft();
    const isExternal = HC.CUSTOMERS.indexOf(subj) >= 0;
    const subjectList = '<div class="caps-subjects"><div class="subject-list" role="listbox" aria-label="选择主体">' +
      HC.EMPLOYEES.slice(0, 14).map(function (e) {
        return '<button type="button" class="subject-item glass-held"' + (e.id === subj.id ? ' aria-current="true"' : '') + ' data-action="caps-select" data-id="' + e.id + '" role="option" aria-selected="' + (e.id === subj.id) + '">' +
          HC.avatar(e.name, { icon: e.actorKind === 'agent' ? 'bot' : null }) + '<span class="subject-text"><span class="subject-name">' + HC.esc(e.name) + '</span><span class="subject-id">' + HC.esc(e.username) + '</span></span></button>';
      }).join('') + '</div></div>';

    const groups = HC.CAP_GROUPS.map(function (g) {
      const caps = HC.CAPS.filter(function (c) { return c.group === g; });
      return '<div class="check-group-title">' + HC.esc(g) + '</div>' + caps.map(function (c) {
        const blocked = isExternal && c.scope === 'internal';
        const checked = draft.indexOf(c.slug) >= 0;
        return '<label class="check-row' + (blocked ? ' is-disabled' : '') + '"><input type="checkbox" data-action="caps-toggle" data-slug="' + HC.esc(c.slug) + '"' + (checked ? ' checked' : '') + (blocked ? ' disabled' : '') + ' aria-label="' + HC.esc(c.name) + ' ' + HC.esc(c.slug) + (blocked ? '，外部不可授予' : '') + '"><span class="check-text"><span class="check-title">' + HC.esc(c.name) + '</span><span class="check-meta"><span class="check-slug">' + HC.esc(c.slug) + '</span></span></span></label>';
      }).join('');
    }).join('');

    const base = s.capsBase || [];
    const added = draft.filter(function (x) { return base.indexOf(x) < 0; });
    const removed = base.filter(function (x) { return draft.indexOf(x) < 0; });
    const unchanged = draft.filter(function (x) { return base.indexOf(x) >= 0; });
    const diffHTML = added.map(function (x) { return '<div class="diff-item add"><span class="diff-sign">+</span><span class="diff-name">' + HC.esc((HC.CAP_BY_SLUG[x] && HC.CAP_BY_SLUG[x].name) || x) + '</span><span class="diff-slug">' + HC.esc(x) + '</span></div>'; }).join('') +
      removed.map(function (x) { return '<div class="diff-item remove"><span class="diff-sign">−</span><span class="diff-name">' + HC.esc((HC.CAP_BY_SLUG[x] && HC.CAP_BY_SLUG[x].name) || x) + '</span><span class="diff-slug">' + HC.esc(x) + '</span></div>'; }).join('');

    const dirty = added.length > 0 || removed.length > 0;
    const summary = '<section class="card card-pad summary-card" aria-label="变更摘要"><div class="card-head"><div class="card-head-text"><h2 class="card-title">变更摘要</h2><p class="card-desc">' + HC.esc(subj.name) + ' <span class="mono">' + HC.esc(subj.username) + '</span></p></div></div>' +
      '<div class="summary-diff"><div class="summary-stat"><span class="n">' + added.length + '</span><span class="l">新增</span></div><div class="summary-stat"><span class="n">' + removed.length + '</span><span class="l">回收</span></div><div class="summary-stat"><span class="n">' + unchanged.length + '</span><span class="l">保留</span></div></div>' +
      '<div class="diff-list" aria-live="polite">' + (dirty ? diffHTML : '<p class="diff-empty">还没有改动。</p>') + '</div>' +
      '<div class="dialog-foot" style="justify-content:flex-start">' + HC.primaryBtn('保存改动', { 'data-action': 'caps-save' }, 'save') + HC.outlineBtn('放弃改动', { 'data-action': 'caps-reset' }, 'undo') + '</div>' +
    '</section>';

    return crumbs + head + '<div class="caps-layout">' + subjectList +
      '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">能力目录</h2></div><div class="card-head-actions"><span class="badge badge-outline">' + draft.length + ' / ' + HC.CAPS.length + '</span></div></div>' +
      '<div class="card-body"><div class="check-list">' + groups + '</div></div></section>' +
      summary + '</div>';
  };

  /* =========================================================
     邮箱管理 /mailboxes
     ========================================================= */
  HC.pages.mailboxes = function () {
    const s = HC.state;
    const head = HC.pageHead('邮箱管理', null, HC.outlineBtn('回邮箱策略', { 'data-action': 'go', 'data-page': 'settings' }, 'settings'));
    const crumbs = HC.crumbs([{ label: '员工管理' }, { label: '邮箱管理' }]);
    if (s.uiState === 'loading') return crumbs + head + HC.skMetrics(3) + HC.skTable(6, 5);
    if (s.uiState === 'error') return crumbs + head + HC.errorBlock({ title: '邮箱列表加载失败', desc: '数据没有被修改，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_c11e04 · GET /api/admin/mailboxes' });
    if (s.uiState === 'empty') return crumbs + head + '<div class="card">' + HC.stateBlock({ icon: 'mail', tone: 'brand', title: '还没有工作邮箱', actions: HC.primaryBtn('创建员工', { 'data-action': 'open-dialog', 'data-dialog': 'employee-create', 'data-kind': 'human' }, 'user-plus') }) + '</div>';
    const list = HC.MAILBOXES;
    const activeCount = list.filter(function (m) { return m.status === 'active'; }).length;
    const metrics = '<div class="metrics metrics-3">' +
      '<div class="card metric"><span class="metric-label">工作邮箱</span><span class="metric-num tnum">' + list.length + '</span><span class="metric-sub">仅内部员工与 AI 员工</span></div>' +
      '<div class="card metric"><span class="metric-label">生效中</span><span class="metric-num tnum">' + activeCount + '</span></div>' +
      '<div class="card metric"><span class="metric-label">待首次登录</span><span class="metric-num tnum">' + list.filter(function (m) { return m.status === 'pending'; }).length + '</span></div>' +
      '</div>';
    const statusOf = function (m) {
      if (m.status === 'active') return '<span class="cell-muted">生效中</span>';
      if (m.status === 'disabled') return HC.badge('已禁用', 'danger');
      return HC.badge('待首次登录', 'warning');
    };
    const rows = list.map(function (m) {
      const owner = HC.empById(m.ownerId);
      return '<tr><td>' + HC.who(m.address, owner ? owner.name : '-', { icon: owner && owner.actorKind === 'agent' ? 'bot' : 'mail' }) + '</td>' +
        '<td>' + statusOf(m) + '</td><td class="hide-secondary"><span class="cell-muted tnum">' + HC.esc(m.quota) + '</span></td><td class="hide-secondary"><span class="cell-muted">' + HC.esc(m.lastSync) + '</span></td>' +
        '<td class="col-actions"><button type="button" class="icon-btn icon-btn-sm" data-action="open-dialog" data-dialog="mailbox-reset" data-id="' + HC.esc(m.id) + '" aria-label="重置 ' + HC.esc(m.address) + ' 的密码" title="重置邮箱密码">' + HC.icon('key-round') + '</button></td></tr>';
    }).join('');
    const table = '<div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col">工作邮箱</th><th scope="col">状态</th><th scope="col" class="hide-secondary">配额</th><th scope="col" class="hide-secondary">最近同步</th><th scope="col" class="col-actions"><span class="sr-only">操作</span></th></tr></thead><tbody>' + rows + '</tbody></table></div>';
    const mobiles = list.map(function (m) {
      const owner = HC.empById(m.ownerId);
      return '<div class="m-card"><div class="m-head"><span class="m-title mono">' + HC.esc(m.address) + '</span>' + statusOf(m) + '</div><div class="m-meta"><span class="m-meta-item">' + HC.esc(owner ? owner.name : '-') + '</span><span class="m-meta-item">配额 ' + HC.esc(m.quota) + '</span></div><div class="m-actions">' + HC.outlineBtn('重置密码', { 'data-action': 'open-dialog', 'data-dialog': 'mailbox-reset', 'data-id': HC.esc(m.id) }, 'key-round') + '</div></div>';
    }).join('');
    return crumbs + head + metrics + table + '<div class="mobile-list" aria-label="工作邮箱列表">' + mobiles + '</div>';
  };

  /* =========================================================
     邀请注册 /invite-registrations
     ========================================================= */
  HC.pages['invite-registrations'] = function () {
    const s = HC.state;
    const head = HC.pageHead('邀请注册', null, HC.primaryBtn('创建邀请', { 'data-action': 'open-dialog', 'data-dialog': 'invite-create' }, 'ticket'));
    const crumbs = HC.crumbs([{ label: '员工管理' }, { label: '邀请注册' }]);
    if (s.uiState === 'loading') return crumbs + head + HC.skTable(5, 5);
    if (s.uiState === 'error') return crumbs + head + HC.errorBlock({ title: '邀请列表加载失败', desc: '没有修改任何邀请，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_d3a61f · GET /api/admin/invites' });
    if (s.uiState === 'empty' || HC.INVITES.length === 0) return crumbs + head + '<div class="card">' + HC.stateBlock({ icon: 'ticket', tone: 'brand', title: '还没有内部邀请', actions: HC.primaryBtn('创建邀请', { 'data-action': 'open-dialog', 'data-dialog': 'invite-create' }, 'ticket') }) + '</div>';
    const inv = HC.INVITES;
    const statusOf = function (st) {
      if (st === 'active') return HC.badge('待接受', 'warning');
      if (st === 'used') return '<span class="cell-muted">已兑换</span>';
      if (st === 'expired') return HC.badge('已过期', 'warning');
      return HC.badge('已吊销', 'danger');
    };
    const rows = inv.map(function (it) {
      const canRevoke = it.status === 'active';
      return '<tr><td>' + HC.who(it.target, it.username, { icon: it.actorKind === 'agent' ? 'bot' : 'mail' }) + '</td>' +
        '<td><span class="cell-muted">' + HC.esc(HC.ROLE_LABEL[it.role]) + '</span></td>' +
        '<td class="hide-secondary"><span class="cell-muted">' + HC.esc(it.template) + '</span></td>' +
        '<td>' + statusOf(it.status) + '</td>' +
        '<td class="hide-secondary"><span class="cell-muted">' + HC.esc(it.expiresAt) + '</span></td>' +
        '<td class="col-actions">' + (canRevoke ? '<button type="button" class="icon-btn icon-btn-sm" data-action="open-dialog" data-dialog="invite-revoke" data-id="' + it.id + '" aria-label="吊销 ' + HC.esc(it.username) + ' 的邀请" title="吊销邀请">' + HC.icon('ban') + '</button>' : '<button type="button" class="icon-btn icon-btn-sm" disabled aria-label="无可用操作" title="无可用操作" aria-disabled="true">' + HC.icon('more') + '</button>') + '</td></tr>';
    }).join('');
    const mobileRows = inv.map(function (it) {
      return '<div class="m-card"><div class="m-head"><span class="m-title">' + HC.esc(it.target) + '</span>' + statusOf(it.status) + '</div><div class="m-meta"><span class="m-meta-item mono">' + HC.esc(it.username) + '</span><span class="m-meta-item">' + HC.esc(it.actorKind === 'agent' ? 'AI 员工' : '人类员工') + '</span><span class="m-meta-item">' + HC.esc(it.template) + '</span></div><div class="m-meta"><span class="m-meta-item">' + HC.icon('clock') + '有效期至 ' + HC.esc(it.expiresAt) + '</span></div>' + (it.status === 'active' ? '<div class="m-actions">' + HC.outlineBtn('吊销邀请', { 'data-action': 'open-dialog', 'data-dialog': 'invite-revoke', 'data-id': it.id }, 'ban') + '</div>' : '') + '</div>';
    }).join('');
    return crumbs + head +
      '<div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col">目标邮箱</th><th scope="col">角色</th><th scope="col" class="hide-secondary">权限模板</th><th scope="col">状态</th><th scope="col" class="hide-secondary">有效期至</th><th scope="col" class="col-actions"><span class="sr-only">操作</span></th></tr></thead><tbody>' + rows + '</tbody></table></div>' +
      '<div class="mobile-list" aria-label="邀请列表">' + mobileRows + '</div>';
  };

  HC.tabs = function (items, active, action, ariaLabel) {
    return '<div class="tabs" role="tablist" aria-label="' + HC.esc(ariaLabel || '分组') + '">' + items.map(function (it) {
      return '<button type="button" class="tab" role="tab" aria-selected="' + (it.key === active) + '" data-action="' + action + '" data-key="' + it.key + '">' + HC.esc(it.label) + (it.count != null ? '<span class="tab-count">' + it.count + '</span>' : '') + '</button>';
    }).join('') + '</div>';
  };
})();
