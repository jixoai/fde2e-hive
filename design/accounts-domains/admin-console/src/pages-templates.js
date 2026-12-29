/* Hive 管理端设计原型 —— 页面：权限模板（列表 / 创建编辑 / 套用差异预览 / 批量 dry-run） */
(function () {
  'use strict';
  const HC = window.HC;

  HC.templateSlugEligibility = function (tpl, realm) {
    if (tpl.scope === 'internal' && realm === 'external') return { error: '仅内部模板不能套用到外部客户（400）' };
    if (tpl.scope === 'external' && realm === 'internal') return { error: '仅外部模板不能套用到内部员工（400）' };
    const out = { slugs: [], skipped: [] };
    tpl.slugs.forEach(function (slug) {
      const c = HC.CAP_BY_SLUG[slug];
      if (!c) { out.skipped.push({ slug: slug, reason: '能力已不在目录' }); return; }
      if (realm === 'external' && c.scope === 'internal') { out.skipped.push({ slug: slug, reason: '仅内部可授予' }); return; }
      out.slugs.push(slug);
    });
    return out;
  };
  HC.targetRealm = function (targetType, target) {
    if (targetType === 'org') return 'external';
    return target && (target.realm || (HC.CUSTOMERS.indexOf(target) >= 0 ? 'external' : 'internal'));
  };
  HC.targetBase = function (targetType, target) {
    if (targetType === 'org') return (target.orgCaps || []).map(function (g) { return g.slug; });
    return (target.direct || []).slice();
  };
  HC.computeDiff = function (tpl, targetType, targetId, mode) {
    const target = targetType === 'org' ? HC.orgById(targetId) : (HC.empById(targetId) || HC.custById(targetId));
    if (!target) return { error: '对象不存在（404）' };
    const realm = HC.targetRealm(targetType, target);
    if (tpl.id === 'tpl_admin' && targetType === 'subject' && target.role !== 'admin') return { error: '管理员模板只能套给内部管理员（403）' };
    const elig = HC.templateSlugEligibility(tpl, realm);
    if (elig.error) return { error: elig.error };
    const base = HC.targetBase(targetType, target);
    const next = mode === 'append' ? base.concat(elig.slugs.filter(function (s) { return base.indexOf(s) < 0; })) : elig.slugs.slice();
    const added = next.filter(function (s) { return base.indexOf(s) < 0; });
    const removed = mode === 'append' ? [] : base.filter(function (s) { return next.indexOf(s) < 0; });
    const unchanged = next.filter(function (s) { return base.indexOf(s) >= 0; });
    return {
      targetId: targetId, targetType: targetType, label: target.name, sub: target.username || target.slug || '',
      realm: realm, mode: mode,
      added: added, removed: removed, unchanged: unchanged,
      skipped: elig.skipped, baseCount: base.length, nextCount: next.length,
      hash: 'pv_' + (tpl.id.replace(/^tpl_/, '').slice(0, 6)) + '_' + targetId.slice(-4) + '_' + mode
    };
  };
  HC.applyCandidateList = function (type) {
    return type === 'org' ? HC.ORGS : HC.EMPLOYEES.concat(HC.CUSTOMERS);
  };
  HC.scopeText = function (scope) { return scope === 'internal' ? '仅内部' : scope === 'external' ? '仅外部' : '双端'; };

  /* =========================================================
     模板列表 /permission-templates
     ========================================================= */
  HC.pages['permission-templates'] = function () {
    const s = HC.state;
    const f = s.filters.tpl;
    const head = HC.pageHead('权限模板', null, HC.primaryBtn('创建模板', { 'data-action': 'go', 'data-page': 'template-edit' }, 'plus'));
    const crumbs = HC.crumbs([{ label: '权限模板' }, { label: '全部模板' }]);
    if (s.uiState === 'loading') return crumbs + head + HC.skTable(6, 5);
    if (s.uiState === 'error') return crumbs + head + HC.errorBlock({ title: '模板列表加载失败', desc: '模板没有被修改，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_t09c31 · GET /api/admin/permission-templates' });
    if (s.uiState === 'empty') {
      return crumbs + head + '<div class="card">' + HC.stateBlock({
        icon: 'badge-check', tone: 'brand', title: '还没有权限模板',
        actions: HC.primaryBtn('创建模板', { 'data-action': 'go', 'data-page': 'template-edit' }, 'plus')
      }) + '</div>';
    }
    const all = HC.TEMPLATES;
    const metrics = '<div class="metrics metrics-3">' +
      '<div class="card metric"><span class="metric-label">模板</span><span class="metric-num tnum">' + all.length + '</span><span class="metric-sub">种子 ' + all.filter(function (t) { return t.builtin; }).length + '，自定义 ' + all.filter(function (t) { return !t.builtin; }).length + '</span></div>' +
      '<div class="card metric"><span class="metric-label">仅内部</span><span class="metric-num tnum">' + all.filter(function (t) { return t.scope === 'internal'; }).length + '</span></div>' +
      '<div class="card metric"><span class="metric-label">双端</span><span class="metric-num tnum">' + all.filter(function (t) { return t.scope === 'both'; }).length + '</span></div>' +
      '</div>';
    let list = all.slice();
    if (f.q) { const q = f.q.toLowerCase(); list = list.filter(function (t) { return (t.name + ' ' + t.description).toLowerCase().indexOf(q) >= 0; }); }
    if (f.scope) list = list.filter(function (t) { return t.scope === f.scope; });
    const toolbar = '<div class="toolbar">' +
      '<div class="search-box">' + HC.icon('search') + '<input id="tplSearch" type="search" placeholder="搜索模板名称" aria-label="搜索模板" value="' + HC.esc(f.q) + '"></div>' +
      '<span class="select-wrap"><select class="select" id="tplScope" aria-label="范围"><option value="">全部范围</option><option value="internal"' + (f.scope === 'internal' ? ' selected' : '') + '>仅内部</option><option value="external"' + (f.scope === 'external' ? ' selected' : '') + '>仅外部</option><option value="both"' + (f.scope === 'both' ? ' selected' : '') + '>双端</option></select>' + HC.icon('chevron-down') + '</span>' +
      '<span class="toolbar-spacer"></span>' + HC.outlineBtn('批量 dry-run', { 'data-action': 'go', 'data-page': 'template-dry-run', 'data-template': 'tpl_customer_default' }, 'list-filter') + '</div>';
    if (!list.length) {
      return crumbs + head + metrics + toolbar + '<div class="card">' + HC.stateBlock({ icon: 'search', tone: 'brand', title: '没有匹配的模板', actions: HC.outlineBtn('清空筛选', { 'data-action': 'clear-tpl-filters' }, 'list-filter') }) + '</div>';
    }
    const rows = list.map(function (t) {
      return '<tr><td><div class="cell-main"><span class="icon-tile" aria-hidden="true" style="width:32px;height:32px;border-radius:8px">' + HC.icon('badge-check') + '</span><div class="cell-stack-col"><span class="cell-name">' + HC.esc(t.name) + '</span>' + (t.description ? '<span class="cell-muted">' + HC.esc(t.description) + '</span>' : '') + '</div></div></td>' +
        '<td><span class="cell-muted">' + HC.scopeText(t.scope) + '</span>' + (t.builtin ? ' <span class="cell-muted">种子</span>' : '') + '</td>' +
        '<td><span class="cell-num tnum">' + t.slugs.length + '</span></td>' +
        '<td class="hide-secondary"><span class="cell-muted tnum">' + t.usedBy + '</span></td>' +
        '<td class="col-actions"><button type="button" class="icon-btn icon-btn-sm" data-action="open-menu" data-menu="row-template" data-id="' + t.id + '" aria-haspopup="menu" aria-label="' + HC.esc(t.name) + ' 的更多操作" title="更多操作">' + HC.icon('more') + '</button></td></tr>';
    }).join('');
    const mobiles = list.map(function (t) {
      return '<div class="m-card"><div class="m-head"><span class="m-title">' + HC.esc(t.name) + '</span><span class="cell-muted">' + HC.scopeText(t.scope) + '</span></div>' +
        (t.description ? '<p class="m-meta">' + HC.esc(t.description) + '</p>' : '') +
        '<div class="m-meta"><span class="m-meta-item">' + t.slugs.length + ' 项能力</span><span class="m-meta-item">' + t.usedBy + ' 个主体或组织</span>' + (t.builtin ? '<span class="m-meta-item">种子</span>' : '') + '</div>' +
        '<div class="m-actions">' + HC.outlineBtn('套用', { 'data-action': 'go-template-apply', 'data-id': t.id }, 'badge-check') + HC.outlineBtn('编辑', { 'data-action': 'go-template-edit', 'data-id': t.id }, 'square-pen') + '</div></div>';
    }).join('');
    return crumbs + head + metrics + toolbar +
      '<div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col">模板</th><th scope="col">范围</th><th scope="col">能力</th><th scope="col" class="hide-secondary">使用</th><th scope="col" class="col-actions"><span class="sr-only">操作</span></th></tr></thead><tbody>' + rows + '</tbody></table></div>' +
      '<div class="mobile-list" aria-label="模板列表">' + mobiles + '</div>';
  };

  /* =========================================================
     创建 / 编辑模板
     ========================================================= */
  HC.buildEditDraft = function (id) {
    const t = id ? HC.TEMPLATE_BY_ID[id] : null;
    if (t) return { id: t.id, name: t.name, description: t.description, scope: t.scope, slugs: t.slugs.slice(), builtin: t.builtin };
    return { id: null, name: '', description: '', scope: 'external', slugs: [], builtin: false };
  };
  HC.pages['template-edit'] = function () {
    const s = HC.state;
    const d = s.editDraft || (s.editDraft = HC.buildEditDraft(null));
    const editing = !!d.id;
    const head = HC.pageHead(editing ? '编辑模板 ' + d.name : '创建模板', null,
      HC.outlineBtn('返回模板列表', { 'data-action': 'go', 'data-page': 'permission-templates' }, 'arrow-left'));
    const crumbs = HC.crumbs([{ label: '权限模板', page: 'permission-templates' }, { label: editing ? '编辑模板' : '创建模板' }]);
    if (s.uiState === 'loading') return crumbs + head + '<div class="edit-grid"><div class="card card-pad"><div class="skeleton-stack"><span class="sk sk-field" style="width:100%"></span><span class="sk sk-field" style="width:100%"></span><div class="skeleton-stack"><span class="sk sk-line" style="width:80%"></span><span class="sk sk-line" style="width:70%"></span><span class="sk sk-line" style="width:76%"></span></div></div></div><div class="card card-pad"><div class="skeleton-stack"><span class="sk sk-line" style="width:60%"></span><span class="sk sk-line" style="width:90%"></span><span class="sk sk-line" style="width:70%"></span></div></div></div>';
    if (s.uiState === 'error') return crumbs + head + HC.errorBlock({ title: '模板加载失败', desc: '模板没有被修改，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_4f9b21 · GET /api/admin/permission-templates/' + (d.id || '') });
    if (s.uiState === 'forbidden') {
      return crumbs + head + '<div class="card">' + HC.stateBlock({ icon: 'lock', tone: 'warning', title: '不能包含你没有的能力', actions: '<button type="button" class="btn btn-primary" data-action="undo-forbidden">' + HC.icon('undo') + '以管理员身份继续查看（演示）</button>' }) + '</div>';
    }
    if (s.uiState === 'empty') {
      return crumbs + head + '<div class="card">' + HC.stateBlock({ icon: 'badge-check', tone: 'brand', title: '还没有选择能力', actions: '<button type="button" class="btn btn-primary" data-action="edit-scope" data-scope="internal">' + HC.icon('shield') + '改为内部范围</button>' }) + '</div>';
    }

    const canPick = function (c) { return d.scope !== 'external' || c.scope !== 'internal'; };
    const groups = HC.CAP_GROUPS.map(function (g) {
      const caps = HC.CAPS.filter(function (c) { return c.group === g; });
      return '<div class="check-group-title">' + HC.esc(g) + '</div>' + caps.map(function (c) {
        const ok = canPick(c);
        const checked = d.slugs.indexOf(c.slug) >= 0;
        return '<label class="check-row' + (ok ? '' : ' is-disabled') + '"><input type="checkbox" data-action="edit-toggle-slug" data-slug="' + HC.esc(c.slug) + '"' + (checked ? ' checked' : '') + (ok ? '' : ' disabled') + ' aria-label="' + HC.esc(c.name) + ' ' + HC.esc(c.slug) + (ok ? '' : '，当前范围不可选') + '"><span class="check-text"><span class="check-title">' + HC.esc(c.name) + '</span><span class="check-meta"><span class="check-slug">' + HC.esc(c.slug) + '</span></span></span></label>';
      }).join('');
    }).join('');

    const skipped = d.slugs.filter(function (sl) { const c = HC.CAP_BY_SLUG[sl]; return c && d.scope === 'external' && c.scope === 'internal'; });
    const left = '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">模板内容</h2></div><div class="card-head-actions">' + (d.builtin ? HC.badge('种子', 'outline') : '') + '</div></div>' +
      '<div class="card-body">' +
        '<div class="form-stack">' +
          '<label class="field"><span class="field-label">模板名称</span><input class="input" id="editName" type="text" value="' + HC.esc(d.name) + '" placeholder="模板名称" data-autofocus></label>' +
          '<label class="field"><span class="field-label">说明</span><textarea class="textarea" id="editDesc" placeholder="说明（可选）">' + HC.esc(d.description) + '</textarea></label>' +
          '<div class="field"><span class="field-label" id="editScopeLabel">可授予范围</span><div class="choice-stack" role="radiogroup" aria-labelledby="editScopeLabel">' +
            [['internal', '仅内部'], ['external', '仅外部'], ['both', '双端']].map(function (it) {
              return '<label class="choice"><input type="radio" name="editScope" data-action="edit-scope" value="' + it[0] + '"' + (d.scope === it[0] ? ' checked' : '') + '><span class="choice-text"><span class="choice-title">' + it[1] + '</span></span></label>';
            }).join('') +
          '</div></div>' +
        '</div>' +
        '<div class="form-section"><div class="form-section-title">能力</div><div class="check-list">' + groups + '</div></div>' +
      '</div></section>';

    const selectedList = d.slugs.length
      ? '<div class="diff-list diff-scroll">' + d.slugs.map(function (sl) {
          const c = HC.CAP_BY_SLUG[sl];
          const bad = d.scope === 'external' && c && c.scope === 'internal';
          return '<div class="diff-item' + (bad ? ' remove' : '') + '"><span class="diff-sign">' + (bad ? '!' : '+') + '</span><span class="diff-name">' + HC.esc(c ? c.name : sl) + '</span><span class="diff-slug">' + HC.esc(sl) + '</span></div>';
        }).join('') + '</div>'
      : '<p class="diff-empty">还没有选择能力。</p>';

    const right = '<aside class="card card-pad summary-card" aria-label="模板摘要"><div class="card-head"><div class="card-head-text"><h2 class="card-title">模板摘要</h2></div></div>' +
      '<div class="summary-row"><span class="k">范围</span><span class="v">' + HC.scopeText(d.scope) + '</span></div>' +
      '<div class="summary-row"><span class="k">能力数</span><span class="v tnum">' + d.slugs.length + ' / ' + HC.CAPS.length + '</span></div>' +
      '<div class="summary-row"><span class="k">超范围项</span><span class="v tnum">' + skipped.length + '</span></div>' +
      selectedList +
      (skipped.length ? '<div class="alert alert-warning" role="note">' + HC.icon('triangle-alert') + '<div class="alert-body"><div>范围是仅外部，但包含仅内部可授予项：' + HC.esc(skipped.join('、')) + '。保存会被拒绝，请取消勾选或改为双端。</div></div></div>' : '') +
      '<div class="dialog-foot" style="justify-content:flex-start">' + HC.primaryBtn('保存模板', { 'data-action': 'template-save' }, 'save') + HC.outlineBtn('取消', { 'data-action': 'go', 'data-page': 'permission-templates' }) + '</div>' +
    '</aside>';

    return crumbs + head + '<div class="edit-grid">' + left + right + '</div>';
  };

  /* =========================================================
     套用模板
     ========================================================= */
  HC.pages['template-apply'] = function () {
    const s = HC.state;
    const ap = s.apply;
    const tpl = HC.TEMPLATE_BY_ID[ap.templateId] || HC.TEMPLATES[0];
    const head = HC.pageHead('套用模板 ' + tpl.name, null,
      HC.outlineBtn('返回模板列表', { 'data-action': 'go', 'data-page': 'permission-templates' }, 'arrow-left'));
    const crumbs = HC.crumbs([{ label: '权限模板', page: 'permission-templates' }, { label: '套用模板' }]);
    if (s.uiState === 'loading') return crumbs + head + '<div class="edit-grid"><div class="card card-pad"><div class="skeleton-stack"><span class="sk sk-line" style="width:40%"></span><span class="sk sk-line" style="width:90%"></span><span class="sk sk-line" style="width:76%"></span></div></div><div class="card card-pad summary-card"><div class="skeleton-stack"><span class="sk sk-line" style="width:50%"></span><span class="sk sk-line" style="width:90%"></span></div></div></div>';
    if (s.uiState === 'error') return crumbs + head + HC.errorBlock({ title: '差异预览失败', desc: '没有写入任何授权，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_pv7710 · POST /api/admin/permission-templates/' + tpl.id + '/apply' });
    if (s.uiState === 'empty') {
      return crumbs + head + '<div class="card">' + HC.stateBlock({ icon: 'list-filter', tone: 'brand', title: '还没有选择套用目标', actions: '<button type="button" class="btn btn-primary" data-action="apply-toggle-target" data-id="' + HC.EMPLOYEES[2].id + '">' + HC.icon('user-plus') + '选择周启</button>' }) + '</div>';
    }

    const candidates = HC.applyCandidateList(ap.targetType);
    const allCands = candidates.filter(function (c) { return c.id !== HC.CURRENT_ADMIN.id; });
    const q = (ap.query || '').trim().toLowerCase();
    const matched = q ? allCands.filter(function (c) { return (c.name + ' ' + (c.username || c.slug || '')).toLowerCase().indexOf(q) >= 0; }) : allCands;
    const filteredCands = ap.showAll ? matched : matched.slice(0, 6);
    const moreNote = matched.length > filteredCands.length
      ? '<p class="meta-line">显示 ' + filteredCands.length + ' / ' + matched.length + ' 个目标，用搜索筛选。</p>'
      : '';
    const targetList = '<div class="subject-list" role="group" aria-label="选择套用目标">' + filteredCands.map(function (c) {
      const checked = ap.targets.indexOf(c.id) >= 0;
      const isOrg = ap.targetType === 'org';
      const meta = isOrg ? (HC.orgActiveSeats(c) + ' / ' + c.seatLimit + ' 席') : (c.realm === 'internal' ? (c.actorKind === 'agent' ? 'AI 员工' : '人类员工') : '外部客户') + ' ' + c.username;
      return '<label class="check-row"><input type="checkbox" data-action="apply-toggle-target" data-id="' + c.id + '"' + (checked ? ' checked' : '') + ' aria-label="选择 ' + HC.esc(c.name) + '"><span class="check-text"><span class="check-title">' + HC.esc(c.name) + '</span><span class="check-meta">' + HC.esc(meta) + '</span></span></label>';
    }).join('') + '</div>';
    const targetSearch = '<div class="toolbar">' +
      '<div class="search-box">' + HC.icon('search') + '<input id="applySearch" type="search" placeholder="搜索姓名、用户名或组织" aria-label="搜索套用目标" value="' + HC.esc(ap.query || '') + '"></div>' +
      (matched.length > 6 ? '<button type="button" class="btn btn-outline btn-sm" data-action="apply-toggle-showall">' + HC.icon('chevron-down') + (ap.showAll ? '收起' : '显示全部 ' + matched.length + ' 个') + '</button>' : '') +
      '</div>';

    const modeBlock = '<div class="field"><span class="field-label" id="applyModeLabel">套用方式</span><div class="choice-stack" role="radiogroup" aria-labelledby="applyModeLabel">' +
      '<label class="choice"><input type="radio" name="applyMode" value="replace" data-action="apply-mode"' + (ap.mode === 'replace' ? ' checked' : '') + '><span class="choice-text"><span class="choice-title">整套替换</span></span></label>' +
      '<label class="choice"><input type="radio" name="applyMode" value="append" data-action="apply-mode"' + (ap.mode === 'append' ? ' checked' : '') + '><span class="choice-text"><span class="choice-title">合并追加</span></span></label>' +
      '</div></div>';

    const tplSummary = '<div class="card-head"><div class="card-head-text"><h2 class="card-title">' + HC.esc(tpl.name) + '</h2></div></div>' +
      (tpl.description ? '<p class="card-desc">' + HC.esc(tpl.description) + '</p>' : '') +
      '<dl class="kv-list"><div class="kv"><dt>范围</dt><dd>' + HC.scopeText(tpl.scope) + '</dd></div><div class="kv"><dt>能力</dt><dd>' + tpl.slugs.length + ' 项</dd></div><div class="kv"><dt>编辑</dt><dd>不追溯</dd></div><div class="kv"><dt>删除</dt><dd>被引用时 409</dd></div></dl>';

    const left = '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">套用目标与方式</h2></div></div>' +
      '<div class="card-body">' +
        '<div class="toolbar"><div class="tabs" role="tablist" aria-label="套用目标类型">' +
          '<button type="button" class="tab" role="tab" aria-selected="' + (ap.targetType === 'subject') + '" data-action="apply-target-type" data-key="subject">主体<span class="tab-count">' + HC.EMPLOYEES.length + HC.CUSTOMERS.length + '</span></button>' +
          '<button type="button" class="tab" role="tab" aria-selected="' + (ap.targetType === 'org') + '" data-action="apply-target-type" data-key="org">组织<span class="tab-count">' + HC.ORGS.length + '</span></button>' +
        '</div></div>' +
        targetSearch + '<div class="apply-targets">' + targetList + '</div>' + moreNote + modeBlock +
        '<div class="actions-inline">' + HC.outlineBtn('预览差异', { 'data-action': 'apply-preview' }, 'list-filter') + HC.outlineBtn('清空选择', { 'data-action': 'apply-clear-targets' }, 'x') +
        (ap.preview ? '<span class="badge badge-outline" title="previewHash">' + HC.esc(ap.preview.hash) + '</span>' : '') + '</div>' +
        (ap.stale ? '<div class="alert alert-warning" role="alert">' + HC.icon('triangle-alert') + '<div class="alert-body"><div class="alert-title">授权已变化，需要重新预览</div><div>确认时服务端重算的差异与预览不一致（409）。请重新预览后再写入。</div></div></div>' : '') +
      '</div></section>';

    let previewHTML;
    if (!ap.preview) {
      previewHTML = '<div class="card"><div class="state">' +
        '<span class="state-icon">' + HC.icon('list-filter') + '</span><h2 class="state-title">还没有差异预览</h2>' +
        '<p class="state-desc">选择目标与套用方式，点「预览差异」查看将新增和回收的能力。</p>' +
        '</div></div>';
    } else {
      const cards = ap.preview.items.map(function (it) {
        const row = function (kind, list) {
          if (!list.length) return '';
          return list.map(function (sl) {
            const c = HC.CAP_BY_SLUG[sl];
            const name = c ? c.name : sl;
            if (kind === 'added') return '<div class="diff-item add"><span class="diff-sign">+</span><span class="diff-name">' + HC.esc(name) + '</span><span class="diff-slug">' + HC.esc(sl) + '</span><span class="diff-extra">新增</span></div>';
            if (kind === 'removed') return '<div class="diff-item remove"><span class="diff-sign">−</span><span class="diff-name">' + HC.esc(name) + '</span><span class="diff-slug">' + HC.esc(sl) + '</span><span class="diff-extra">回收</span></div>';
            if (kind === 'skipped') return '<div class="diff-item skip"><span class="diff-sign">⊘</span><span class="diff-name">' + HC.esc(name) + '</span><span class="diff-slug">' + HC.esc(sl) + '</span><span class="diff-extra">跳过</span></div>';
            return '<div class="diff-item keep"><span class="diff-sign">=</span><span class="diff-name">' + HC.esc(name) + '</span><span class="diff-slug">' + HC.esc(sl) + '</span><span class="diff-extra">不变</span></div>';
          }).join('');
        };
        if (it.error) {
          return '<div class="card card-pad" style="gap:8px"><div class="card-head"><div class="card-head-text"><h2 class="card-title">' + HC.esc(it.label) + '</h2><p class="card-desc">' + HC.esc(it.sub || '') + '</p></div>' + HC.badge('不可套用', 'danger') + '</div><div class="alert alert-danger" role="alert">' + HC.icon('circle-alert') + '<div class="alert-body"><div>' + HC.esc(it.error) + '</div></div></div></div>';
        }
        const diffBody = row('added', it.added) + row('removed', it.removed) + row('skipped', it.skipped.map(function (x) { return x.slug; })) + row('unchanged', it.unchanged);
        return '<div class="card card-pad" style="gap:8px"><div class="card-head"><div class="card-head-text"><h2 class="card-title">' + HC.esc(it.label) + ' <span class="cell-muted mono" style="font-weight:400">' + HC.esc(it.sub) + '</span></h2><p class="card-desc">' + (it.targetType === 'org' ? '组织，写入组织授权' : (it.realm === 'internal' ? '内部主体' : '外部主体')) + '，' + (it.mode === 'replace' ? '整套替换' : '合并追加') + '</p></div>' +
          '<div class="actions-inline">' + '<span class="diff-stat add">+' + it.added.length + ' 新增</span><span class="diff-stat' + (it.removed.length ? ' remove' : '') + '">−' + it.removed.length + ' 回收</span><span class="diff-stat">' + it.unchanged.length + ' 不变</span>' + (it.skipped.length ? '<span class="diff-stat warn">' + it.skipped.length + ' 跳过</span>' : '') + '</div></div>' +
          '<div class="diff-list diff-scroll" aria-label="' + HC.esc(it.label) + ' 的差异">' + diffBody + '</div></div>';
      }).join('');
      const totalAdded = ap.preview.items.reduce(function (n, it) { return n + (it.added ? it.added.length : 0); }, 0);
      const totalRemoved = ap.preview.items.reduce(function (n, it) { return n + (it.removed ? it.removed.length : 0); }, 0);
      const totalSkipped = ap.preview.items.reduce(function (n, it) { return n + (it.skipped ? it.skipped.length : 0); }, 0);
      const errored = ap.preview.items.filter(function (it) { return it.error; });
      const confirmable = ap.preview.items.filter(function (it) { return !it.error; });
      previewHTML = '<div class="section-gap">' +
        '<div class="metrics metrics-3">' +
          '<div class="card metric"><span class="metric-label">新增能力</span><span class="metric-num tnum">' + totalAdded + '</span><span class="metric-sub">' + ap.preview.items.length + ' 个目标</span></div>' +
          '<div class="card metric"><span class="metric-label">回收能力</span><span class="metric-num tnum">' + totalRemoved + '</span></div>' +
          '<div class="card metric"><span class="metric-label">跳过项</span><span class="metric-num tnum">' + totalSkipped + '</span></div>' +
        '</div>' +
        cards +
        '<div class="card card-pad"><div class="card-head"><div class="card-head-text"><h2 class="card-title">确认写入</h2></div></div>' +
          (errored.length ? '<div class="alert alert-warning">' + HC.icon('triangle-alert') + '<div class="alert-body"><div>' + errored.length + ' 个目标不可套用，确认时会跳过。</div></div></div>' : '') +
          '<div class="actions-inline">' +
            '<button type="button" class="btn btn-primary"' + (ap.preview.stale || confirmable.length === 0 ? ' disabled aria-disabled="true"' : '') + ' data-action="apply-confirm">' + HC.icon('check') + '确认写入' + (confirmable.length ? '（' + confirmable.length + '）' : '') + '</button>' +
            HC.outlineBtn('重新预览', { 'data-action': 'apply-preview' }, 'refresh') +
          '</div>' +
          (ap.result ? '<div class="alert alert-success" role="status">' + HC.icon('circle-check') + '<div class="alert-body"><div>' + HC.esc(ap.result) + '</div></div></div>' : '') +
        '</div>' +
      '</div>';
    }

    return crumbs + head + '<div class="edit-grid"><div class="section-gap">' + left + previewHTML + '</div><aside class="card card-pad summary-card" aria-label="模板摘要">' + tplSummary + '</aside></div>';
  };

  /* =========================================================
     批量 dry-run
     ========================================================= */
  HC.pages['template-dry-run'] = function () {
    const s = HC.state;
    const dr = s.dryRun;
    const tpl = HC.TEMPLATE_BY_ID[dr.templateId] || HC.TEMPLATES[0];
    const head = HC.pageHead('批量 dry-run ' + tpl.name, null,
      HC.outlineBtn('返回模板列表', { 'data-action': 'go', 'data-page': 'permission-templates' }, 'arrow-left'));
    const crumbs = HC.crumbs([{ label: '权限模板', page: 'permission-templates' }, { label: '批量 dry-run' }]);
    if (s.uiState === 'loading') return crumbs + head + HC.skTable(8, 6);
    if (s.uiState === 'error') return crumbs + head + HC.errorBlock({ title: '批量预览失败', desc: '没有写入任何授权，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_dr9910 · POST /api/admin/permission-templates/' + tpl.id + '/apply' });
    if (s.uiState === 'empty') return crumbs + head + '<div class="card">' + HC.stateBlock({ icon: 'list-filter', tone: 'brand', title: '没有可预览的目标', actions: HC.primaryBtn('创建员工', { 'data-action': 'open-dialog', 'data-dialog': 'employee-create', 'data-kind': 'human' }, 'user-plus') }) + '</div>';

    const rows = HC.EMPLOYEES.concat(HC.CUSTOMERS).map(function (subj) {
      return { type: 'subject', target: subj };
    }).concat(HC.ORGS.map(function (o) { return { type: 'org', target: o }; }));
    const results = rows.map(function (r) {
      return { r: r, d: HC.computeDiff(tpl, r.type, r.target.id, dr.mode) };
    });
    const okCount = results.filter(function (x) { return !x.d.error; }).length;
    const skipCount = results.filter(function (x) { return x.d.skipped && x.d.skipped.length; }).reduce(function (n, x) { return n + x.d.skipped.length; }, 0);
    const errCount = results.length - okCount;

    const toolbar = '<div class="toolbar">' +
      '<span class="select-wrap select-wrap-inline"><select class="select" id="drTemplate" aria-label="模板">' + HC.TEMPLATES.map(function (t) { return '<option value="' + t.id + '"' + (t.id === tpl.id ? ' selected' : '') + '>' + HC.esc(t.name) + '</option>'; }).join('') + '</select>' + HC.icon('chevron-down') + '</span>' +
      '<span class="select-wrap select-wrap-inline"><select class="select" id="drMode" aria-label="套用方式"><option value="replace"' + (dr.mode === 'replace' ? ' selected' : '') + '>整套替换</option><option value="append"' + (dr.mode === 'append' ? ' selected' : '') + '>合并追加</option></select>' + HC.icon('chevron-down') + '</span>' +
      '<span class="toolbar-spacer"></span>' + HC.outlineBtn('单目标套用', { 'data-action': 'go-template-apply', 'data-id': tpl.id }, 'badge-check') + '</div>';

    const trs = results.map(function (x) {
      const t = x.r.target; const d = x.d;
      const typeLabel = x.r.type === 'org' ? '组织' : (t.realm === 'internal' ? (t.actorKind === 'agent' ? 'AI 员工' : '人类员工') : '外部客户');
      if (d.error) {
        return '<tr><td>' + HC.who(t.name, t.username || t.slug) + '</td><td><span class="cell-muted">' + typeLabel + '</span></td><td class="hide-secondary"><span class="cell-muted">' + (x.r.type === 'org' ? '外部' : t.realm === 'internal' ? '内部' : '外部') + '</span></td><td colspan="3"><span class="badge badge-danger">不可套用</span> <span class="cell-muted">' + HC.esc(d.error) + '</span></td><td class="col-actions"><button type="button" class="icon-btn icon-btn-sm" disabled aria-label="不可套用" aria-disabled="true">' + HC.icon('circle-slash') + '</button></td></tr>';
      }
      return '<tr><td>' + HC.who(t.name, t.username || t.slug) + '</td><td><span class="cell-muted">' + typeLabel + '</span></td><td class="hide-secondary"><span class="cell-muted">' + (d.realm === 'internal' ? '内部' : '外部') + '</span></td>' +
        '<td><span class="cell-num tnum">+' + d.added.length + '</span></td>' +
        '<td><span class="cell-num tnum">−' + d.removed.length + '</span></td>' +
        '<td><span class="cell-num tnum">' + d.unchanged.length + '</span>' + (d.skipped.length ? ' <span class="cell-muted">（' + d.skipped.length + ' 跳过）</span>' : '') + '</td>' +
        '<td class="col-actions"><button type="button" class="icon-btn icon-btn-sm" data-action="go-template-apply" data-id="' + tpl.id + '" data-kind="' + x.r.type + '" data-target="' + t.id + '" aria-label="单独套用给 ' + HC.esc(t.name) + '" title="单独套用">' + HC.icon('arrow-right') + '</button></td></tr>';
    }).join('');

    return crumbs + head + toolbar +
      '<div class="metrics metrics-3">' +
        '<div class="card metric"><span class="metric-label">可写入</span><span class="metric-num tnum">' + okCount + '</span></div>' +
        '<div class="card metric"><span class="metric-label">不可套用</span><span class="metric-num tnum">' + errCount + '</span></div>' +
        '<div class="card metric"><span class="metric-label">跳过项</span><span class="metric-num tnum">' + skipCount + '</span></div>' +
      '</div>' +
      '<div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col">目标</th><th scope="col">类型</th><th scope="col" class="hide-secondary">Realm</th><th scope="col">新增</th><th scope="col">回收</th><th scope="col">不变与跳过</th><th scope="col" class="col-actions"><span class="sr-only">单独套用</span></th></tr></thead><tbody>' + trs + '</tbody></table></div>' +
      '<div class="mobile-list" aria-label="批量预览结果">' + results.map(function (x) {
        const t = x.r.target; const d = x.d;
        if (d.error) return '<div class="m-card"><div class="m-head"><span class="m-title">' + HC.esc(t.name) + '</span>' + HC.badge('不可套用', 'danger') + '</div><p class="m-meta">' + HC.esc(d.error) + '</p></div>';
        return '<div class="m-card"><div class="m-head"><span class="m-title">' + HC.esc(t.name) + '</span><span class="cell-muted">' + HC.esc(x.r.type === 'org' ? '组织' : '主体') + '</span></div><div class="m-meta"><span class="m-meta-item">+' + d.added.length + ' 新增</span><span class="m-meta-item">−' + d.removed.length + ' 回收</span><span class="m-meta-item">' + d.unchanged.length + ' 不变</span>' + (d.skipped.length ? '<span class="m-meta-item">' + d.skipped.length + ' 跳过</span>' : '') + '</div><div class="m-actions">' + HC.outlineBtn('单独套用', { 'data-action': 'go-template-apply', 'data-id': tpl.id, 'data-kind': x.r.type, 'data-target': t.id }, 'arrow-right') + '</div></div>';
      }).join('') + '</div>';
  };
})();
