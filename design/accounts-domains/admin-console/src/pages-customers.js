/* Hive 管理端设计原型 —— 页面：客户管理（客户列表 / 客户详情 / 线索转客户入口） */
(function () {
  'use strict';
  const HC = window.HC;

  HC.filteredCustomers = function () {
    const f = HC.state.filters.cust;
    let list = HC.CUSTOMERS.slice();
    if (f.q) {
      const q = f.q.toLowerCase();
      list = list.filter(function (c) {
        const orgNames = (c.orgs || []).map(function (id) { const o = HC.orgById(id); return o ? o.name : ''; }).join(' ');
        return (c.name + ' ' + c.username + ' ' + orgNames).toLowerCase().indexOf(q) >= 0;
      });
    }
    if (f.status) list = list.filter(function (c) { return c.status === f.status; });
    return list;
  };

  HC.custStatus = function (c) {
    return c.status === 'active' ? '<span class="cell-muted">生效中</span>' : HC.badge('已禁用', 'danger');
  };

  /* =========================================================
     客户列表 /customers —— tab: customers | leads
     ========================================================= */
  HC.pages.customers = function () {
    const s = HC.state;
    const f = s.filters.cust;
    const head = HC.pageHead('客户列表', null,
      HC.outlineBtn('转到联系线索', { 'data-action': 'cust-tab', 'data-key': 'leads' }, 'inbox'));
    const crumbs = HC.crumbs([{ label: '客户管理' }, { label: s.filters.custTab === 'leads' ? '线索转客户' : '客户列表' }]);
    const tabItems = [
      { key: 'customers', label: '客户', count: HC.CUSTOMERS.length },
      { key: 'leads', label: '联系线索', count: HC.LEADS.length }
    ];
    const tabsHTML = HC.tabs(tabItems, s.filters.custTab || 'customers', 'cust-tab', '客户管理分组');
    if (s.uiState === 'loading') return crumbs + head + tabsHTML + (s.filters.custTab === 'leads' ? HC.skTable(5, 5) : HC.skMetrics(3) + HC.skTable(6, 5));
    if (s.uiState === 'error') return crumbs + head + tabsHTML + HC.errorBlock({ title: s.filters.custTab === 'leads' ? '联系线索加载失败' : '客户列表加载失败', desc: '数据没有被修改，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_b47d20 · GET /api/admin/accounts?realm=external' });
    if (s.filters.custTab === 'leads') return HC.pages.customers_Leads(crumbs, head, tabsHTML);

    const all = HC.CUSTOMERS;
    const activeCount = all.filter(function (c) { return c.status === 'active'; }).length;
    const orgCount = all.filter(function (c) { return (c.orgs || []).length > 0; }).length;
    const personalOnly = all.filter(function (c) { return (c.orgs || []).length === 0; }).length;
    if (s.uiState === 'empty') {
      return crumbs + head + tabsHTML + '<div class="card">' + HC.stateBlock({ icon: 'users', tone: 'brand', title: '还没有客户', actions: HC.primaryBtn('查看联系线索', { 'data-action': 'cust-tab', 'data-key': 'leads' }, 'inbox') }) + '</div>';
    }
    const metrics = '<div class="metrics metrics-3">' +
      '<div class="card metric"><span class="metric-label">外部客户</span><span class="metric-num tnum">' + all.length + '</span><span class="metric-sub">生效中 ' + activeCount + '，已禁用 ' + (all.length - activeCount) + '</span></div>' +
      '<div class="card metric"><span class="metric-label">企业客户</span><span class="metric-num tnum">' + orgCount + '</span><span class="metric-sub">属于至少一个组织</span></div>' +
      '<div class="card metric"><span class="metric-label">个人客户</span><span class="metric-num tnum">' + personalOnly + '</span><span class="metric-sub">未加入组织，不计席位</span></div>' +
      '</div>';

    const filtered = HC.filteredCustomers();
    const pageSize = 10;
    const totalPages = Math.max(1, Math.ceil(filtered.length / pageSize));
    if (f.page > totalPages) f.page = totalPages;
    if (f.page < 1) f.page = 1;
    const start = (f.page - 1) * pageSize;
    const rowsData = filtered.slice(start, start + pageSize);
    const toolbar = '<div class="toolbar">' +
      '<div class="search-box">' + HC.icon('search') + '<input id="custSearch" type="search" placeholder="搜索姓名、用户名或组织" aria-label="搜索客户" value="' + HC.esc(f.q) + '"></div>' +
      '<span class="select-wrap"><select class="select" id="custStatus" aria-label="状态"><option value="">全部状态</option><option value="active"' + (f.status === 'active' ? ' selected' : '') + '>生效中</option><option value="banned"' + (f.status === 'banned' ? ' selected' : '') + '>已禁用</option></select>' + HC.icon('chevron-down') + '</span>' +
      '<span class="toolbar-spacer"></span>' + HC.iconBtn('refresh', '刷新列表', { 'data-action': 'reload' }) + '</div>';

    if (filtered.length === 0) {
      return crumbs + head + tabsHTML + metrics + toolbar + '<div class="card">' + HC.stateBlock({ icon: 'search', tone: 'brand', title: '没有匹配的客户', actions: HC.outlineBtn('清空筛选', { 'data-action': 'clear-cust-filters' }, 'list-filter') }) + '</div>';
    }

    const rows = rowsData.map(function (c) {
      const orgs = (c.orgs || []).map(function (id) { const o = HC.orgById(id); return o ? o.name : id; });
      const orgCell = orgs.length ? '<span class="cell-muted">' + HC.esc(orgs.join('、')) + '</span>' : '<span class="cell-muted">个人客户</span>';
      const appNames = (c.apps || []).map(function (k) { const a = HC.APP_BY_KEY[k]; return a ? a.name : k; });
      const appsCell = appNames.length ? '<span class="cell-muted">' + HC.esc(appNames.join('、')) + '</span>' : '<span class="cell-muted">未开通</span>';
      return '<tr>' +
        '<td><button type="button" class="link-btn" data-action="go-customer" data-id="' + c.id + '">' + HC.esc(c.name) + '</button><div class="cell-muted mono">' + HC.esc(c.username) + '</div></td>' +
        '<td>' + orgCell + '</td>' +
        '<td>' + appsCell + '</td>' +
        '<td>' + HC.custStatus(c) + '</td>' +
        '<td class="hide-secondary"><span class="cell-muted">' + HC.esc(c.lastLogin) + '</span></td>' +
        '<td class="col-actions"><button type="button" class="icon-btn icon-btn-sm" data-action="open-menu" data-menu="row-customer" data-id="' + c.id + '" aria-haspopup="menu" aria-label="' + HC.esc(c.name) + ' 的更多操作" title="更多操作">' + HC.icon('more') + '</button></td>' +
      '</tr>';
    }).join('');

    const mobiles = rowsData.map(function (c) {
      const orgs = (c.orgs || []).map(function (id) { const o = HC.orgById(id); return o ? o.name : id; });
      return '<div class="m-card"><div class="m-head">' + HC.who(c.name, c.username, { icon: 'user-round' }) +
        '<button type="button" class="icon-btn icon-btn-sm" data-action="open-menu" data-menu="row-customer" data-id="' + c.id + '" aria-haspopup="menu" aria-label="' + HC.esc(c.name) + ' 的更多操作" title="更多操作">' + HC.icon('more') + '</button></div>' +
        '<div class="m-meta"><span class="m-meta-item">' + HC.custStatus(c) + '</span><span class="m-meta-item">' + HC.esc(orgs.length ? orgs.join('、') : '个人客户') + '</span></div>' +
        '<div class="m-actions">' + HC.outlineBtn('查看详情', { 'data-action': 'go-customer', 'data-id': c.id }, 'arrow-right') + '</div></div>';
    }).join('');

    const table = '<div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col">客户</th><th scope="col">所属组织</th><th scope="col">应用授权</th><th scope="col">状态</th><th scope="col" class="hide-secondary">最近登录</th><th scope="col" class="col-actions"><span class="sr-only">操作</span></th></tr></thead><tbody>' + rows + '</tbody></table></div>';
    return crumbs + head + tabsHTML + metrics + toolbar + table + '<div class="mobile-list" aria-label="客户列表">' + mobiles + '</div>' + HC.pager(filtered.length, f.page, pageSize, 'cust-page');
  };

  /* ---------- 线索转客户页签 ---------- */
  HC.pages.customers_Leads = function (crumbs, head, tabsHTML) {
    const s = HC.state;
    const list = HC.LEADS;
    if (s.uiState === 'empty') {
      return crumbs + head + tabsHTML + '<div class="card">' + HC.stateBlock({ icon: 'inbox', tone: 'brand', title: '还没有联系线索', actions: HC.outlineBtn('去客户列表', { 'data-action': 'cust-tab', 'data-key': 'customers' }, 'users') }) + '</div>';
    }
    const statusBadge = function (st) {
      if (st === 'new') return HC.badge('待处理', 'warning');
      if (st === 'converted') return '<span class="cell-muted">已转客户</span>';
      return '<span class="cell-muted">已关闭</span>';
    };
    const rows = list.map(function (l) {
      const linked = l.customerId ? HC.custById(l.customerId) : null;
      const actions = l.status === 'converted'
        ? '<button type="button" class="btn btn-outline btn-sm" data-action="go-customer" data-id="' + l.customerId + '">' + HC.icon('user') + '查看客户</button>'
        : (l.status === 'closed' ? '' : '<button type="button" class="btn btn-outline btn-sm" data-action="open-dialog" data-dialog="lead-convert" data-id="' + l.id + '">' + HC.icon('corner-down-right') + '转为客户</button>');
      return '<tr><td>' + HC.who(l.name, l.contact, { icon: 'user-round' }) + '</td>' +
        '<td><span class="cell-strong">' + HC.esc(l.subject) + '</span><div class="cell-muted">' + HC.esc(l.message) + '</div></td>' +
        '<td>' + statusBadge(l.status) + (linked ? '<div class="cell-muted">' + HC.esc(linked.name) + '</div>' : '') + '</td>' +
        '<td class="hide-secondary"><span class="cell-muted">' + HC.esc(l.submittedAt) + '</span></td>' +
        '<td class="col-actions">' + (actions || '<button type="button" class="icon-btn icon-btn-sm" disabled aria-label="无可用操作" aria-disabled="true">' + HC.icon('more') + '</button>') + '</td></tr>';
    }).join('');
    const mobiles = list.map(function (l) {
      const actions = l.status === 'converted'
        ? HC.outlineBtn('查看客户', { 'data-action': 'go-customer', 'data-id': l.customerId }, 'user')
        : (l.status === 'closed' ? '' : HC.outlineBtn('转为客户', { 'data-action': 'open-dialog', 'data-dialog': 'lead-convert', 'data-id': l.id }, 'corner-down-right'));
      return '<div class="m-card"><div class="m-head"><span class="m-title">' + HC.esc(l.name) + '</span>' + statusBadge(l.status) + '</div><div class="m-meta"><span class="m-meta-item mono">' + HC.esc(l.contact) + '</span><span class="m-meta-item">' + HC.esc(l.submittedAt) + '</span></div><div class="m-meta"><span class="m-meta-item"><strong>' + HC.esc(l.subject) + '</strong></span></div><p class="m-meta">' + HC.esc(l.message) + '</p>' + (actions ? '<div class="m-actions">' + actions + '</div>' : '') + '</div>';
    }).join('');
    return crumbs + head + tabsHTML +
      '<div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col">线索</th><th scope="col">留言</th><th scope="col">状态</th><th scope="col" class="hide-secondary">提交时间</th><th scope="col" class="col-actions"><span class="sr-only">操作</span></th></tr></thead><tbody>' + rows + '</tbody></table></div>' +
      '<div class="mobile-list" aria-label="联系线索列表">' + mobiles + '</div>';
  };

  /* =========================================================
     客户详情 /customers/:id
     ========================================================= */
  HC.pages['customer-detail'] = function () {
    const s = HC.state;
    const c = HC.custById(s.customerId) || HC.CUSTOMERS[0];
    const head = HC.pageHead(c.name + ' 客户详情', null,
      HC.primaryBtn('套用权限模板', { 'data-action': 'open-dialog', 'data-dialog': 'quick-apply', 'data-id': c.id }, 'badge-check'));
    const crumbs = HC.crumbs([{ label: '客户管理', page: 'customers' }, { label: c.name }]);
    const back = '<div class="actions-inline">' + HC.ghostBtn('返回客户列表', { 'data-action': 'go', 'data-page': 'customers' }, 'arrow-left') + '</div>';
    if (s.uiState === 'loading') return crumbs + head + back + '<div class="card card-pad"><div class="skeleton-stack"><span class="sk sk-line" style="width:40%"></span><span class="sk sk-line" style="width:80%"></span><span class="sk sk-line" style="width:60%"></span><span class="sk sk-line" style="width:70%"></span></div></div>';
    if (s.uiState === 'error') return crumbs + head + back + HC.errorBlock({ title: '客户详情加载失败', desc: '数据没有被修改，可以重试。', details: 'E_NOT_FOUND · req_9e12aa · GET /api/admin/accounts/' + c.id });
    if (s.uiState === 'empty') return crumbs + head + back + '<div class="card">' + HC.stateBlock({ icon: 'user', tone: 'brand', title: '这个客户还没有任何记录', actions: HC.outlineBtn('返回客户列表', { 'data-action': 'go', 'data-page': 'customers' }, 'arrow-left') }) + '</div>';

    const orgRows = (c.orgs || []).map(function (oid) {
      const o = HC.orgById(oid); if (!o) return '';
      const mem = HC.orgMember(o, c.id);
      return '<div class="grant-row"><div class="grant-main">' + HC.icon('building-2') + '<span class="cell-strong">' + HC.esc(o.name) + '</span><span class="cell-muted">' + HC.ORG_ROLE_LABEL[mem ? mem.role : 'member'] + '</span>' + (o.status === 'suspended' ? HC.badge('已停用', 'warning') : '') + '</div>' +
        '<div class="actions-inline"><span class="cell-muted tnum">席位 ' + HC.orgActiveSeats(o) + ' / ' + o.seatLimit + '</span><button type="button" class="btn btn-outline btn-sm" data-action="go-org" data-id="' + o.id + '">管理组织</button></div></div>';
    }).join('') || '<p class="meta-line">个人客户，未加入组织。</p>';

    const appRows = (c.apps || []).map(function (key) {
      const a = HC.APP_BY_KEY[key]; if (!a) return '';
      return '<div class="grant-row"><div class="grant-main">' + HC.icon(a.icon) + '<span class="cell-strong">' + HC.esc(a.name) + '</span>' + (a.state !== 'public_on' ? HC.publishBadge(a.state) : '') + '</div></div>';
    }).join('') || '<p class="meta-line">未开通应用。</p>';

    const capChips = (c.direct || []).length
      ? '<div class="scope-chips">' + c.direct.map(function (x) { return HC.chip(x); }).join('') + '</div>'
      : '<p class="meta-line">没有直接能力。</p>';

    const lead = HC.LEADS.filter(function (l) { return l.customerId === c.id; })[0];
    const metaCard = '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">账号信息</h2></div><div class="card-head-actions">' + (c.status !== 'active' ? HC.badge('已禁用', 'danger') : '') + '</div></div>' +
      '<div class="card-body"><dl class="def-list">' +
        '<dt>姓名</dt><dd>' + HC.esc(c.name) + ' <span class="mono">' + HC.esc(c.username) + '</span></dd>' +
        '<dt>客户类型</dt><dd>' + ((c.orgs || []).length ? '企业客户（' + c.orgs.length + ' 个组织）' : '个人客户') + '</dd>' +
        '<dt>创建方式</dt><dd>' + ({ open: '公开注册', invite: '邀请注册', admin: '管理员代开', lead: '联系线索转入' }[c.createdVia] || c.createdVia) + '</dd>' +
        '<dt>权限模板</dt><dd>' + HC.esc(c.template) + '</dd>' +
        '<dt>加入日期</dt><dd>' + HC.esc(c.joinedAt) + '</dd>' +
        '<dt>最近登录</dt><dd>' + HC.esc(c.lastLogin) + '</dd>' +
        (lead ? '<dt>来源线索</dt><dd>' + HC.esc(lead.subject) + ' <span class="mono">' + HC.esc(lead.id) + '</span></dd>' : '') +
      '</dl></div></section>';

    const actionsCard = '<section class="card card-pad"><h2 class="card-title">客户操作</h2><div class="section-gap">' +
      (c.status === 'active'
        ? '<button type="button" class="btn btn-danger" data-action="open-dialog" data-dialog="customer-toggle" data-id="' + c.id + '">' + HC.icon('ban') + '禁用客户</button>'
        : '<button type="button" class="btn btn-outline" data-action="open-dialog" data-dialog="customer-toggle" data-id="' + c.id + '">' + HC.icon('user-check') + '解禁客户</button>') +
      '<button type="button" class="btn btn-outline" data-action="open-dialog" data-dialog="quick-apply" data-id="' + c.id + '">' + HC.icon('badge-check') + '套用权限模板</button>' +
      '<button type="button" class="btn btn-outline" data-action="go-caps" data-id="' + c.id + '">' + HC.icon('sparkles') + '分配直接能力</button>' +
      '</div></section>';

    return crumbs + head + back + metaCard +
      '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">所属组织与席位</h2></div></div><div class="card-body">' + orgRows + '</div></section>' +
      '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">应用授权</h2></div><div class="card-head-actions"><button type="button" class="btn btn-outline btn-sm" data-action="go" data-page="apps">' + HC.icon('layers') + '去应用目录</button></div></div><div class="card-body">' + appRows + '</div></section>' +
      '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">有效能力</h2></div><div class="card-head-actions"><button type="button" class="btn btn-outline btn-sm" data-action="go-caps" data-id="' + c.id + '">' + HC.icon('pencil') + '编辑直接能力</button></div></div><div class="card-body">' + capChips + '</div></section>' +
      actionsCard;
  };
})();
