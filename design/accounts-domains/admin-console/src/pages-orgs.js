/* Hive 管理端设计原型 —— 页面：企业管理（组织列表 / 组织详情：成员角色、席位、组织授权、组织邀请、停用） */
(function () {
  'use strict';
  const HC = window.HC;

  /* =========================================================
     组织列表 /orgs
     ========================================================= */
  HC.pages.orgs = function () {
    const s = HC.state;
    const pendingReqs = HC.ORG_REQUESTS.filter(function (r) { return r.status === 'pending'; }).length;
    const head = HC.pageHead('组织列表', null,
      HC.outlineBtn('创建申请审核（' + pendingReqs + '）', { 'data-action': 'go', 'data-page': 'org-requests' }, 'inbox') +
      ' ' + HC.primaryBtn('创建组织', { 'data-action': 'open-dialog', 'data-dialog': 'org-create' }, 'building-2'));
    const crumbs = HC.crumbs([{ label: '企业管理' }, { label: '组织列表' }]);
    if (s.uiState === 'loading') return crumbs + head + HC.skMetrics(3) + HC.skCards(3, 'org-grid');
    if (s.uiState === 'error') return crumbs + head + HC.errorBlock({ title: '组织列表加载失败', desc: '数据没有被修改，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_e02d77 · GET /api/admin/orgs' });
    if (s.uiState === 'empty') {
      return crumbs + head + '<div class="card">' + HC.stateBlock({
        icon: 'building-2', tone: 'brand', title: '还没有组织',
        actions: HC.primaryBtn('创建组织', { 'data-action': 'open-dialog', 'data-dialog': 'org-create' }, 'building-2')
      }) + '</div>';
    }
    const orgs = HC.ORGS;
    const activeOrgs = orgs.filter(function (o) { return o.status === 'active'; });
    const seatsUsed = orgs.reduce(function (n, o) { return n + HC.orgActiveSeats(o); }, 0);
    const seatsCap = orgs.reduce(function (n, o) { return n + o.seatLimit; }, 0);
    const pendingInvites = orgs.reduce(function (n, o) { return n + (o.invitations || []).filter(function (i) { return i.status === 'active'; }).length; }, 0);
    const metrics = '<div class="metrics metrics-3">' +
      '<div class="card metric"><span class="metric-label">组织</span><span class="metric-num tnum">' + orgs.length + '</span><span class="metric-sub">生效中 ' + activeOrgs.length + '，已停用 ' + (orgs.length - activeOrgs.length) + '</span></div>' +
      '<div class="card metric"><span class="metric-label">活跃席位</span><span class="metric-num tnum">' + seatsUsed + ' / ' + seatsCap + '</span><span class="metric-sub">活跃未过期成员占席</span></div>' +
      '<div class="card metric"><span class="metric-label">待接受邀请</span><span class="metric-num tnum">' + pendingInvites + '</span><span class="metric-sub">不预占席位</span></div>' +
      '</div>';

    const cards = orgs.map(function (o) {
      const seats = HC.orgActiveSeats(o);
      const pct = Math.min(100, Math.round(seats / o.seatLimit * 100));
      const owner = HC.custById(o.ownerId);
      const pending = (o.invitations || []).filter(function (i) { return i.status === 'active'; }).length;
      return '<article class="card org-card">' +
        '<div class="org-card-head"><span class="icon-tile" aria-hidden="true">' + HC.icon('building-2') + '</span><div class="org-card-main"><h2 class="org-card-title">' + HC.esc(o.name) + '</h2><span class="org-card-slug">' + HC.esc(o.slug) + '</span></div>' +
          '<div class="actions-inline">' + (o.status === 'active' ? '' : HC.badge('已停用', 'warning')) + '</div></div>' +
        '<div class="org-card-meta"><span>席位 <strong class="tnum">' + seats + ' / ' + o.seatLimit + '</strong></span><span class="tnum">' + pct + '%</span></div>' +
        '<div class="progress" role="progressbar" aria-valuenow="' + seats + '" aria-valuemin="0" aria-valuemax="' + o.seatLimit + '" aria-label="' + HC.esc(o.name) + ' 席位用量"><span style="width:' + pct + '%"></span></div>' +
        '<div class="org-card-meta"><span>所有者 ' + HC.esc(owner ? owner.name : '-') + '</span><span>成员 ' + o.members.length + '，邀请 ' + pending + '</span></div>' +
        '<div class="org-card-foot"><button type="button" class="btn btn-outline btn-sm" data-action="go-org" data-id="' + o.id + '">' + HC.icon('arrow-right') + '管理组织</button><span class="cell-muted">' + HC.esc(o.createdAt) + '</span></div>' +
      '</article>';
    }).join('');
    return crumbs + head + metrics + '<div class="org-grid" data-glass="flat">' + cards + '</div>';
  };

  /* =========================================================
     创建申请审核 /org-requests
     ========================================================= */
  HC.filteredOrgRequests = function () {
    const f = HC.state.filters.orgReq;
    let list = HC.ORG_REQUESTS.slice();
    if (f.status && f.status !== 'all') list = list.filter(function (r) { return r.status === f.status; });
    if (f.q) {
      const q = f.q.toLowerCase();
      list = list.filter(function (r) {
        const who = HC.custById(r.requesterId);
        return (r.name + ' ' + (r.note || '') + ' ' + (who ? who.name + ' ' + who.username : '')).toLowerCase().indexOf(q) >= 0;
      });
    }
    return list;
  };

  HC.orgRequestStatus = function (st) {
    if (st === 'pending') return HC.badge('待审核', 'warning');
    if (st === 'rejected') return HC.badge('已拒绝', 'danger');
    if (st === 'approved') return '<span class="cell-muted">已通过</span>';
    return '<span class="cell-muted">已撤销</span>';
  };

  HC.pages['org-requests'] = function () {
    const s = HC.state;
    const f = s.filters.orgReq;
    const crumbs = HC.crumbs([{ label: '企业管理', page: 'orgs' }, { label: '创建申请审核' }]);
    const head = HC.pageHead('创建申请审核', null, null);
    const all = HC.ORG_REQUESTS;
    const counts = { pending: 0, approved: 0, rejected: 0, withdrawn: 0 };
    all.forEach(function (r) { counts[r.status] = (counts[r.status] || 0) + 1; });
    const tabsHTML = HC.tabs([
      { key: 'pending', label: '待审核', count: counts.pending },
      { key: 'approved', label: '已通过', count: counts.approved },
      { key: 'rejected', label: '已拒绝', count: counts.rejected },
      { key: 'all', label: '全部', count: all.length }
    ], f.status || 'pending', 'orgreq-tab', '申请状态');
    if (s.uiState === 'loading') return crumbs + head + tabsHTML + HC.skMetrics(3) + HC.skTable(5, 5);
    if (s.uiState === 'error') return crumbs + head + tabsHTML + HC.errorBlock({ title: '创建申请加载失败', desc: '申请与组织数据没有被修改，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_c31f09 · GET /api/admin/org-creation-requests' });

    const metrics = '<div class="metrics metrics-3">' +
      '<div class="card metric"><span class="metric-label">待审核</span><span class="metric-num tnum">' + counts.pending + '</span><span class="metric-sub">同一账号至多一条待审核</span></div>' +
      '<div class="card metric"><span class="metric-label">已通过</span><span class="metric-num tnum">' + counts.approved + '</span><span class="metric-sub">批准后申请人成为所有者</span></div>' +
      '<div class="card metric"><span class="metric-label">已拒绝</span><span class="metric-num tnum">' + counts.rejected + '</span><span class="metric-sub">记录原因，可重新申请</span></div>' +
      '</div>';

    const filtered = HC.filteredOrgRequests();
    const toolbar = '<div class="toolbar">' +
      '<div class="search-box">' + HC.icon('search') + '<input id="orgReqSearch" type="search" placeholder="搜索组织名称、申请人或说明" aria-label="搜索创建申请" value="' + HC.esc(f.q) + '"></div>' +
      '<span class="toolbar-spacer"></span>' + HC.iconBtn('refresh', '刷新列表', { 'data-action': 'reload' }) + '</div>';

    if (s.uiState === 'empty' || all.length === 0) {
      return crumbs + head + tabsHTML + '<div class="card">' + HC.stateBlock({
        icon: 'inbox', tone: 'brand', title: '还没有组织创建申请',
        actions: HC.outlineBtn('前往组织列表', { 'data-action': 'go', 'data-page': 'orgs' }, 'building-2')
      }) + '</div>';
    }
    if (filtered.length === 0) {
      return crumbs + head + tabsHTML + metrics + toolbar + '<div class="card">' + HC.stateBlock({
        icon: 'search', tone: 'brand', title: '没有匹配的创建申请',
        actions: HC.outlineBtn('清空筛选', { 'data-action': 'clear-orgreq-filters' }, 'list-filter')
      }) + '</div>';
    }

    const rows = filtered.map(function (r) {
      const who = HC.custById(r.requesterId);
      const actions = r.status === 'pending'
        ? '<div class="org-request-actions"><button type="button" class="btn btn-outline btn-sm" data-action="open-dialog" data-dialog="org-request-approve" data-id="' + r.id + '">' + HC.icon('check') + '批准</button><button type="button" class="btn btn-outline btn-sm" data-action="open-dialog" data-dialog="org-request-reject" data-id="' + r.id + '">' + HC.icon('x') + '拒绝</button></div>'
        : (r.status === 'approved' && r.orgId ? '<button type="button" class="btn btn-outline btn-sm" data-action="go-org" data-id="' + r.orgId + '">' + HC.icon('arrow-right') + '查看组织</button>' : '<span class="cell-muted">' + HC.esc(r.reviewedBy || '—') + (r.reviewedAt ? ' ' + HC.esc(r.reviewedAt) : '') + '</span>');
      return '<tr>' +
        '<td>' + HC.who(who ? who.name : r.requesterId, who ? who.username : '', { icon: 'user-round' }) + '</td>' +
        '<td><span class="cell-strong">' + HC.esc(r.name) + '</span>' + (r.note ? '<div class="cell-muted">' + HC.esc(r.note) + '</div>' : '') + (r.rejectReason ? '<div class="cell-muted">拒绝原因：' + HC.esc(r.rejectReason) + '</div>' : '') + '</td>' +
        '<td>' + HC.orgRequestStatus(r.status) + '</td>' +
        '<td class="hide-secondary"><span class="cell-muted">' + HC.esc(r.createdAt) + '</span></td>' +
        '<td class="col-actions org-request-cell">' + actions + '</td></tr>';
    }).join('');

    const mobiles = filtered.map(function (r) {
      const who = HC.custById(r.requesterId);
      const actions = r.status === 'pending'
        ? '<div class="m-actions">' + HC.outlineBtn('批准', { 'data-action': 'open-dialog', 'data-dialog': 'org-request-approve', 'data-id': r.id }, 'check') + HC.outlineBtn('拒绝', { 'data-action': 'open-dialog', 'data-dialog': 'org-request-reject', 'data-id': r.id }, 'x') + '</div>'
        : (r.status === 'approved' && r.orgId ? '<div class="m-actions">' + HC.outlineBtn('查看组织', { 'data-action': 'go-org', 'data-id': r.orgId }, 'arrow-right') + '</div>' : '');
      return '<div class="m-card"><div class="m-head"><span class="m-title">' + HC.esc(r.name) + '</span>' + HC.orgRequestStatus(r.status) + '</div>' +
        '<div class="m-meta"><span class="m-meta-item">' + HC.esc(who ? who.name : r.requesterId) + (who ? '（' + HC.esc(who.username) + '）' : '') + '</span><span class="m-meta-item">' + HC.esc(r.createdAt) + '</span></div>' +
        (r.note ? '<div class="m-meta"><span class="m-meta-item">' + HC.esc(r.note) + '</span></div>' : '') +
        (r.rejectReason ? '<div class="m-meta"><span class="m-meta-item">拒绝原因：' + HC.esc(r.rejectReason) + '</span></div>' : '') +
        actions + '</div>';
    }).join('');

    const table = '<div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col">申请人</th><th scope="col">申请组织</th><th scope="col">状态</th><th scope="col" class="hide-secondary">提交时间</th><th scope="col" class="col-actions"><span class="sr-only">操作</span></th></tr></thead><tbody>' + rows + '</tbody></table></div>';
    return crumbs + head + tabsHTML + metrics + toolbar + table + '<div class="mobile-list" aria-label="创建申请列表">' + mobiles + '</div>';
  };

  /* =========================================================
     组织详情 /orgs/:id
     ========================================================= */
  HC.pages['org-detail'] = function () {
    const s = HC.state;
    const org = HC.orgById(s.orgId) || HC.ORGS[0];
    const owner = HC.custById(org.ownerId);
    const head = HC.pageHead(org.name + ' 成员与席位', null,
      HC.primaryBtn('新建组织邀请', { 'data-action': 'open-dialog', 'data-dialog': 'org-invite-create', 'data-org': org.id }, 'user-plus'));
    const crumbs = HC.crumbs([{ label: '企业管理', page: 'orgs' }, { label: org.name }]);
    const selector = '<span class="select-wrap select-wrap-inline"><select class="select" id="orgSelect" aria-label="切换组织">' + HC.ORGS.map(function (o) {
      return '<option value="' + o.id + '"' + (o.id === org.id ? ' selected' : '') + '>' + HC.esc(o.name) + '（' + HC.ORG_STATUS_LABEL[o.status] + '）</option>';
    }).join('') + '</select>' + HC.icon('chevron-down') + '</span>';
    const top = '<div class="actions-inline" style="justify-content:space-between"><div class="actions-inline">' + HC.ghostBtn('返回组织列表', { 'data-action': 'go', 'data-page': 'orgs' }, 'arrow-left') + '</div>' + selector + '</div>';
    const tabsHTML = HC.tabs([
      { key: 'members', label: '成员与席位', count: org.members.length },
      { key: 'grants', label: '组织授权', count: org.orgCaps.length + org.apps.filter(function (a) { return a.status === 'active'; }).length },
      { key: 'invites', label: '组织邀请', count: (org.invitations || []).length }
    ], s.tab || 'members', 'org-tab', '组织详情页签');

    if (s.uiState === 'loading') return crumbs + head + top + tabsHTML + HC.skMetrics(3) + HC.skTable(4, 5);
    if (s.uiState === 'error') return crumbs + head + top + tabsHTML + HC.errorBlock({ title: '组织成员加载失败', desc: '成员、席位与授权没有被修改，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_91ac33 · GET /api/admin/orgs/' + org.id + '/members' });
    if (s.uiState === 'empty') {
      return crumbs + head + top + tabsHTML + '<div class="card">' + HC.stateBlock({
        icon: 'users', tone: 'brand', title: '这个组织还没有成员',
        actions: HC.primaryBtn('新建组织邀请', { 'data-action': 'open-dialog', 'data-dialog': 'org-invite-create', 'data-org': org.id }, 'user-plus')
      }) + '</div>';
    }
    if (s.uiState === 'forbidden') {
      return crumbs + head + top + '<div class="card">' + HC.stateBlock({ icon: 'lock', tone: 'warning', title: '需要组织所有者或管理员权限', desc: '只有组织所有者与管理员可以更改角色、移出成员和调整组织授权。', actions: '<button type="button" class="btn btn-primary" data-action="undo-forbidden">' + HC.icon('undo') + '以管理员身份继续查看（演示）</button>' }) + '</div>';
    }

    const activeCount = org.members.filter(function (m) { return m.status === 'active'; }).length;
    const pct = Math.min(100, Math.round(activeCount / org.seatLimit * 100));
    const metrics = '<div class="metrics metrics-3">' +
      '<div class="card metric"><span class="metric-label">席位用量</span><span class="metric-num tnum">' + activeCount + ' / ' + org.seatLimit + '</span><span class="metric-sub">活跃成员占席</span><div class="progress" role="progressbar" aria-valuenow="' + activeCount + '" aria-valuemin="0" aria-valuemax="' + org.seatLimit + '" aria-label="席位用量"><span style="width:' + pct + '%"></span></div></div>' +
      '<div class="card metric"><span class="metric-label">成员</span><span class="metric-num tnum">' + org.members.length + '</span><span class="metric-sub">活跃 ' + activeCount + '，停用 ' + (org.members.length - activeCount) + '</span></div>' +
      '<div class="card metric"><span class="metric-label">组织授权</span><span class="metric-num tnum">' + org.orgCaps.length + '</span><span class="metric-sub">组织能力项</span></div>' +
      '</div>';

    const seatFull = activeCount >= org.seatLimit;
    const gate = seatFull
      ? '<div class="alert alert-warning" role="note">' + HC.icon('triangle-alert') + '<div class="alert-body"><div class="alert-title">席位已满 ' + activeCount + ' / ' + org.seatLimit + '</div><div>新邀请仍可创建，兑换时会被拒绝（409）。请先移出成员或提高席位上限。</div></div></div>'
      : '';

    if ((s.tab || 'members') === 'grants') return crumbs + head + top + tabsHTML + HC.orgGrantsTab(org);
    if (s.tab === 'invites') return crumbs + head + top + tabsHTML + HC.orgInvitesTab(org);

    const rows = org.members.map(function (m) {
      const acc = HC.custById(m.accountId);
      const isOwner = m.role === 'owner';
      return '<tr><td>' + HC.who(acc ? acc.name : m.accountId, acc ? acc.username : '', { icon: 'user' }) + '</td>' +
        '<td><span class="cell-muted">' + HC.ORG_ROLE_LABEL[m.role] + '</span></td>' +
        '<td>' + (m.status === 'active' ? '<span class="cell-muted">生效中</span>' : HC.badge('已停用', 'warning')) + '</td>' +
        '<td class="hide-secondary"><span class="cell-muted">' + HC.esc(m.joinedAt) + '</span></td>' +
        '<td class="col-actions">' + (isOwner
          ? '<button type="button" class="icon-btn icon-btn-sm" disabled aria-label="所有者不可直接操作" title="所有者不可降级或移出" aria-disabled="true">' + HC.icon('lock') + '</button>'
          : '<button type="button" class="icon-btn icon-btn-sm" data-action="open-menu" data-menu="row-org-member" data-org="' + org.id + '" data-id="' + m.accountId + '" aria-haspopup="menu" aria-label="' + HC.esc(acc ? acc.name : m.accountId) + ' 的成员操作" title="更多操作">' + HC.icon('more') + '</button>') + '</td></tr>';
    }).join('');
    const mobiles = org.members.map(function (m) {
      const acc = HC.custById(m.accountId);
      const isOwner = m.role === 'owner';
      return '<div class="m-card"><div class="m-head">' + HC.who(acc ? acc.name : m.accountId, acc ? acc.username : '', { icon: 'user' }) +
        (isOwner ? '<span class="badge badge-outline"><span class="sr-only">所有者不可直接操作</span>' + HC.icon('lock') + '</span>' : '<button type="button" class="icon-btn icon-btn-sm" data-action="open-menu" data-menu="row-org-member" data-org="' + org.id + '" data-id="' + m.accountId + '" aria-haspopup="menu" aria-label="' + HC.esc(acc ? acc.name : m.accountId) + ' 的成员操作" title="更多操作">' + HC.icon('more') + '</button>') + '</div>' +
        '<div class="m-meta"><span class="m-meta-item">' + HC.ORG_ROLE_LABEL[m.role] + '</span><span class="m-meta-item">' + (m.status === 'active' ? '生效中' : '已停用') + '</span></div>' +
        '<div class="m-meta"><span class="m-meta-item">' + HC.icon('calendar') + HC.esc(m.joinedAt) + '</span>' + (m.expiresAt ? '<span class="m-meta-item">到期 ' + HC.esc(m.expiresAt) + '</span>' : '') + '</div></div>';
    }).join('');

    const memberCard = '<section class="card card-tabbed" aria-labelledby="membersTitle"><div class="card-head"><div class="card-head-text"><h2 class="card-title" id="membersTitle">成员与角色</h2></div><div class="card-head-actions"><button type="button" class="btn btn-outline btn-sm" data-action="open-dialog" data-dialog="org-invite-create" data-org="' + org.id + '">' + HC.icon('user-plus') + '邀请成员</button></div></div>' +
      (gate ? '<div class="card-body" style="padding-bottom:0">' + gate + '</div>' : '') +
      '<div class="card-body"><div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col">成员</th><th scope="col">组织角色</th><th scope="col">状态</th><th scope="col" class="hide-secondary">加入日期</th><th scope="col" class="col-actions"><span class="sr-only">操作</span></th></tr></thead><tbody>' + rows + '</tbody></table></div>' +
      '<div class="mobile-list" aria-label="组织成员列表">' + mobiles + '</div></div></section>';

    const orgInfo = '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">组织信息</h2></div></div>' +
      '<div class="card-body"><dl class="def-list">' +
        '<dt>组织名称</dt><dd>' + HC.esc(org.name) + ' <span class="mono">' + HC.esc(org.slug) + '</span></dd>' +
        '<dt>所有者</dt><dd>' + HC.esc(owner ? owner.name : '-') + ' <span class="mono">' + HC.esc(owner ? owner.username : '') + '</span></dd>' +
        '<dt>状态</dt><dd>' + HC.ORG_STATUS_LABEL[org.status] + '</dd>' +
        '<dt>席位上限</dt><dd>' + org.seatLimit + ' 席</dd>' +
        '<dt>创建者</dt><dd>' + HC.esc(org.createdBy || '-') + ' <span class="mono">' + HC.esc(org.createdAt) + '</span></dd>' +
      '</dl>' +
      '<div class="actions-inline"><button type="button" class="btn btn-outline" data-action="open-dialog" data-dialog="org-seat-limit" data-org="' + org.id + '">' + HC.icon('sliders-horizontal') + '调整席位上限</button>' +
      (org.status === 'active'
        ? '<button type="button" class="btn btn-danger" data-action="open-dialog" data-dialog="org-suspend" data-org="' + org.id + '">' + HC.icon('ban') + '停用组织</button>'
        : '<button type="button" class="btn btn-outline" data-action="org-resume" data-org="' + org.id + '">' + HC.icon('rotate-ccw') + '恢复组织</button>') +
      '</div></div></section>';

    return crumbs + head + top + tabsHTML + metrics + memberCard + orgInfo;
  };

  /* ---------- 组织授权页签 ---------- */
  HC.orgGrantsTab = function (org) {
    const s = HC.state;
    if (s.uiState === 'loading') return HC.skMetrics(1) + HC.skTable(4, 4);
    const capRows = org.orgCaps.map(function (g) {
      const c = HC.CAP_BY_SLUG[g.slug];
      return '<div class="grant-row"><div class="grant-main">' + HC.icon('shield-check') + '<span class="cell-strong">' + HC.esc(c ? c.name : g.slug) + '</span><span class="chip">' + HC.esc(g.slug) + '</span>' + HC.badge(g.source === 'template' ? '来自模板' : '直接授权', 'outline') + '</div>' +
        '<button type="button" class="icon-btn icon-btn-sm" data-action="open-menu" data-menu="row-org-cap" data-org="' + org.id + '" data-id="' + HC.esc(g.slug) + '" aria-haspopup="menu" aria-label="移除组织授权 ' + HC.esc(g.slug) + '" title="移除组织授权">' + HC.icon('more') + '</button></div>';
    }).join('') || '<p class="meta-line">还没有组织级能力。</p>';
    const appRows = org.apps.map(function (a) {
      const app = HC.APP_BY_KEY[a.key]; if (!app) return '';
      const active = a.status === 'active';
      return '<div class="grant-row"><div class="grant-main">' + HC.icon(app.icon) + '<span class="cell-strong">' + HC.esc(app.name) + '</span>' + HC.publishBadge(app.state) + (active ? '' : '<span class="cell-muted">已回收</span>') + '</div>' +
        '<div class="actions-inline"><span class="cell-muted">' + HC.esc(a.template) + ' ' + HC.esc(a.grantedAt) + '</span>' + (active ? '<button type="button" class="icon-btn icon-btn-sm" data-action="open-menu" data-menu="row-org-app" data-org="' + org.id + '" data-id="' + HC.esc(a.key) + '" aria-haspopup="menu" aria-label="回收 ' + HC.esc(app.name) + ' 授权" title="回收应用授权">' + HC.icon('more') + '</button>' : '') + '</div></div>';
    }).join('') || '<p class="meta-line">还没有开通应用。</p>';

    return '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">组织能力</h2></div>' +
      '<div class="card-head-actions"><button type="button" class="btn btn-outline btn-sm" data-action="open-dialog" data-dialog="org-apply-template" data-org="' + org.id + '">' + HC.icon('badge-check') + '套用模板到组织</button><button type="button" class="btn btn-outline btn-sm" data-action="open-dialog" data-dialog="org-grant-cap" data-org="' + org.id + '">' + HC.icon('plus') + '授予组织能力</button></div></div>' +
      '<div class="card-body">' + capRows + '</div></section>' +
      '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">组织应用授权</h2></div>' +
      '<div class="card-head-actions"><button type="button" class="btn btn-outline btn-sm" data-action="open-dialog" data-dialog="org-grant-app" data-org="' + org.id + '">' + HC.icon('plus') + '开通应用</button></div></div>' +
      '<div class="card-body">' + appRows + '</div></section>';
  };

  /* ---------- 组织邀请页签 ---------- */
  HC.orgInvitesTab = function (org) {
    const s = HC.state;
    const inv = org.invitations || [];
    if (s.uiState === 'loading') return HC.skTable(3, 5);
    if (s.uiState === 'empty' || inv.length === 0) return '<div class="card">' + HC.stateBlock({
      icon: 'ticket', tone: 'brand', title: '这个组织还没有组织邀请',
      actions: HC.primaryBtn('新建组织邀请', { 'data-action': 'open-dialog', 'data-dialog': 'org-invite-create', 'data-org': org.id }, 'user-plus')
    }) + '</div>';
    const statusBadge = function (st) {
      if (st === 'active') return HC.badge('待接受', 'warning');
      if (st === 'expired') return HC.badge('已过期', 'warning');
      if (st === 'used') return '<span class="cell-muted">已用完</span>';
      return HC.badge('已吊销', 'danger');
    };
    const rows = inv.map(function (it) {
      const active = it.status === 'active';
      return '<tr><td><span class="cell-strong">' + HC.esc(it.target) + '</span><div class="cell-muted mono">' + HC.esc(it.hint) + '</div></td>' +
        '<td><span class="cell-muted">' + HC.ORG_ROLE_LABEL[it.role] + '</span></td>' +
        '<td class="hide-secondary"><span class="cell-muted">' + HC.esc(it.template) + '</span></td>' +
        '<td>' + statusBadge(it.status) + '</td>' +
        '<td class="hide-secondary"><span class="cell-muted">' + HC.esc(it.expiresAt) + '，已用 ' + it.usedCount + ' / ' + it.maxUses + '</span></td>' +
        '<td class="col-actions">' + (active ? '<button type="button" class="icon-btn icon-btn-sm" data-action="open-menu" data-menu="row-org-invite" data-org="' + org.id + '" data-id="' + it.id + '" aria-haspopup="menu" aria-label="吊销 ' + HC.esc(it.target) + ' 的邀请" title="更多操作">' + HC.icon('more') + '</button>' : '<button type="button" class="icon-btn icon-btn-sm" disabled aria-label="邀请已失效" title="邀请已失效" aria-disabled="true">' + HC.icon('more') + '</button>') + '</td></tr>';
    }).join('');
    const mobiles = inv.map(function (it) {
      const active = it.status === 'active';
      return '<div class="m-card"><div class="m-head"><span class="m-title">' + HC.esc(it.target) + '</span>' + statusBadge(it.status) + '</div><div class="m-meta"><span class="m-meta-item">' + HC.esc(HC.ORG_ROLE_LABEL[it.role]) + '</span><span class="m-meta-item">' + HC.esc(it.template) + '</span></div><div class="m-meta"><span class="m-meta-item">' + HC.icon('clock') + '有效期至 ' + HC.esc(it.expiresAt) + '</span><span class="m-meta-item">已用 ' + it.usedCount + ' / ' + it.maxUses + '</span></div>' + (active ? '<div class="m-actions">' + HC.outlineBtn('吊销邀请', { 'data-action': 'open-dialog', 'data-dialog': 'org-invite-revoke', 'data-org': org.id, 'data-id': it.id }, 'ban') + '</div>' : '') + '</div>';
    }).join('');
    return '<div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col">目标</th><th scope="col">组织角色</th><th scope="col" class="hide-secondary">模板</th><th scope="col">状态</th><th scope="col" class="hide-secondary">有效期与用量</th><th scope="col" class="col-actions"><span class="sr-only">操作</span></th></tr></thead><tbody>' + rows + '</tbody></table></div>' +
      '<div class="mobile-list" aria-label="组织邀请列表">' + mobiles + '</div>';
  };
})();
