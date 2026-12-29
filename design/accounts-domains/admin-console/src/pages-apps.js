/* Hive 管理端设计原型 —— 页面：应用目录 */
(function () {
  'use strict';
  const HC = window.HC;

  HC.pages.apps = function () {
    const s = HC.state;
    const head = HC.pageHead('应用目录', null, HC.outlineBtn('状态矩阵', { 'data-action': 'go', 'data-page': 'states' }, 'git-branch'));
    const crumbs = HC.crumbs([{ label: '应用' }, { label: '应用目录' }]);
    const tabItems = [{ key: 'all', label: '全部', count: HC.APPS.length }].concat(HC.APP_CATEGORIES.map(function (c) {
      return { key: c, label: c, count: HC.APPS.filter(function (a) { return a.category === c; }).length };
    }));
    const tabsHTML = HC.tabs(tabItems, s.filters.app || 'all', 'app-cat', '应用分类');
    const cat = s.filters.app || 'all';

    if (s.uiState === 'loading') return crumbs + head + tabsHTML + HC.skCards(6, 'app-grid');
    if (s.uiState === 'error') return crumbs + head + tabsHTML + HC.errorBlock({ title: '应用目录加载失败', desc: '应用状态、名单与授权没有被修改，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_a17e0d · GET /api/admin/apps' });
    if (s.uiState === 'empty') {
      return crumbs + head + tabsHTML + '<div class="card">' + HC.stateBlock({
        icon: 'layers', tone: 'brand', title: '目录中还没有应用',
        actions: HC.outlineBtn('查看状态矩阵', { 'data-action': 'go', 'data-page': 'states' }, 'git-branch')
      }) + '</div>';
    }
    const apps = cat === 'all' ? HC.APPS : HC.APPS.filter(function (a) { return a.category === cat; });

    const counts = { internal_only: 0, beta: 0, public_on: 0, public_off: 0 };
    HC.APPS.forEach(function (a) { counts[a.state] = (counts[a.state] || 0) + 1; });
    const metrics = '<div class="metrics">' +
      '<div class="card metric"><span class="metric-label">公开</span><span class="metric-num tnum">' + counts.public_on + '</span></div>' +
      '<div class="card metric"><span class="metric-label">尝鲜名单</span><span class="metric-num tnum">' + counts.beta + '</span></div>' +
      '<div class="card metric"><span class="metric-label">内部可用</span><span class="metric-num tnum">' + counts.internal_only + '</span></div>' +
      '<div class="card metric"><span class="metric-label">停止服务</span><span class="metric-num tnum">' + counts.public_off + '</span></div>' +
      '</div>';

    const sections = cat === 'all' ? HC.APP_CATEGORIES : [cat];
    const groupsHTML = sections.map(function (c) {
      const list = apps.filter(function (a) { return a.category === c; });
      if (!list.length) return '';
      const cards = list.map(function (a) {
        const subjects = (a.subjects || []).map(function (x) { return x.label; });
        return '<article class="card app-card">' +
          '<div class="app-head"><span class="app-icon" aria-hidden="true">' + HC.icon(a.icon) + '</span><div class="app-title-wrap"><h3 class="app-title">' + HC.esc(a.name) + '</h3><span class="app-key">' + HC.esc(a.key) + '</span></div>' + (a.state !== 'public_on' ? HC.publishBadge(a.state) : '') + '</div>' +
          '<p class="app-desc">' + HC.esc(a.desc) + '</p>' +
          '<div class="app-meta">' +
            '<div class="app-meta-row"><span class="app-meta-label">默认模板</span><span class="app-meta-val">' + HC.esc(a.defaultTemplate) + '</span></div>' +
            '<div class="app-meta-row"><span class="app-meta-label">可授予能力</span><span class="app-meta-val"><span class="cell-chips">' + a.whitelist.slice(0, 2).map(function (w) { return HC.chip(w); }).join('') + (a.whitelist.length > 2 ? HC.chip('+' + (a.whitelist.length - 2)) : '') + '</span></span></div>' +
            '<div class="app-meta-row"><span class="app-meta-label">可见范围</span><span class="app-meta-val">' + (a.realmScope === 'both' ? '内部与外部' : '仅内部') + '</span></div>' +
            (a.state === 'beta' ? '<div class="app-meta-row"><span class="app-meta-label">尝鲜名单</span><span class="app-meta-val">' + HC.esc(subjects.length ? subjects.join('、') : '空') + '</span></div>' : '') +
          '</div>' +
          '<div class="app-foot"><span class="app-route">' + HC.esc(a.route) + '</span>' +
            '<div class="actions-inline"><button type="button" class="btn btn-outline btn-sm" data-action="open-dialog" data-dialog="app-state" data-app="' + a.key + '">' + HC.icon('power') + '切换发布状态</button></div>' +
          '</div></article>';
      }).join('');
      return '<section class="category-section" aria-label="' + HC.esc(c) + '"><div class="category-head"><h2 class="category-title">' + HC.esc(c) + '</h2><span class="category-desc">' + HC.esc(HC.APP_CATEGORY_DESC[c]) + '</span></div><div class="app-grid" data-glass="flat">' + cards + '</div></section>';
    }).join('');

    return crumbs + head + tabsHTML + metrics + groupsHTML;
  };
})();
