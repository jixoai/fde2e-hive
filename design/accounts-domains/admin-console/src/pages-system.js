/* Hive 管理端设计原型 —— 页面：系统（系统设置 / 审计日志）+ 设计证据页（五态与状态矩阵） */
(function () {
  'use strict';
  const HC = window.HC;

  HC.pages.settings = function () {
    const s = HC.state;
    const d = s.settingsDraft, base = s.settingsBase;
    const dirty = d.registerPolicy !== base.registerPolicy;
    const head = HC.pageHead('系统设置', null, null);
    const crumbs = HC.crumbs([{ label: '系统' }, { label: '系统设置' }]);
    if (s.uiState === 'loading') return crumbs + head + '<div class="edit-grid"><div class="card card-pad"><div class="skeleton-stack"><span class="sk sk-line" style="width:36%"></span><span class="sk sk-line" style="width:88%"></span><span class="sk sk-line" style="width:76%"></span></div></div><div class="card card-pad summary-card"><div class="skeleton-stack"><span class="sk sk-line" style="width:50%"></span><span class="sk sk-line" style="width:80%"></span></div></div></div>';
    if (s.uiState === 'error') return crumbs + head + HC.errorBlock({ title: '设置加载失败', desc: '设置没有被修改，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_set104 · GET /api/admin/settings' });
    if (s.uiState === 'empty') return crumbs + head + '<div class="card">' + HC.stateBlock({ icon: 'settings', tone: 'brand', title: '还没有可配置项', actions: HC.outlineBtn('返回员工列表', { 'data-action': 'go', 'data-page': 'users' }, 'users') }) + '</div>';

    const policyNames = { open: '开放注册', invite: '仅邀请', closed: '关闭' };
    const left = '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">外部客户注册策略</h2></div></div>' +
      '<div class="card-body">' +
        '<div class="choice-stack" role="radiogroup" aria-label="外部客户注册策略">' +
          [['open', '开放注册', '访客可在 accounts.fde2e.com 自行注册，默认套用客户默认模板。'],
           ['invite', '仅邀请', '只有持有效外部邀请的访客可注册。'],
           ['closed', '关闭', '不开放外部注册，只能由管理员代开或线索转客户。']].map(function (it) {
            return '<label class="choice"><input type="radio" name="regPolicy" value="' + it[0] + '" data-action="settings-policy"' + (d.registerPolicy === it[0] ? ' checked' : '') + '><span class="choice-text"><span class="choice-title">' + it[1] + '</span><span class="choice-desc">' + it[2] + '</span></span></label>';
          }).join('') +
        '</div>' +
        '<dl class="def-list"><dt>客户默认模板</dt><dd>客户默认，含 chat.basic</dd>' +
        '<dt>内部员工注册</dt><dd>仅管理员代开与内部邀请</dd>' +
        '<dt>工作邮箱</dt><dd>仅内部员工与 AI 员工</dd></dl>' +
      '</div></section>';

    const right = '<aside class="card card-pad summary-card" aria-label="变更摘要"><div class="card-head"><div class="card-head-text"><h2 class="card-title">变更摘要</h2></div></div>' +
      '<div class="summary-row"><span class="k">当前策略</span><span class="v">' + policyNames[base.registerPolicy] + '</span></div>' +
      '<div class="summary-row"><span class="k">保存后</span><span class="v">' + policyNames[d.registerPolicy] + '</span></div>' +
      (dirty ? '<div class="alert alert-warning">' + HC.icon('triangle-alert') + '<div class="alert-body"><div>只影响新访客，已注册客户不受影响。</div></div></div>' : '<p class="meta-line">未做改动。</p>') +
      '<div class="dialog-foot" style="justify-content:flex-start">' + HC.primaryBtn('保存策略', { 'data-action': 'settings-save' }, 'save') + HC.outlineBtn('放弃改动', { 'data-action': 'settings-reset' }, 'undo') + '</div>' +
    '</aside>';

    return crumbs + head + '<div class="edit-grid">' + left + right + '</div>';
  };

  HC.pages.audit = function () {
    const s = HC.state;
    const head = HC.pageHead('审计日志', null, HC.outlineBtn('刷新', { 'data-action': 'reload' }, 'refresh'));
    const crumbs = HC.crumbs([{ label: '系统' }, { label: '审计日志' }]);
    if (s.uiState === 'loading') return crumbs + head + HC.skTable(8, 4);
    if (s.uiState === 'error') return crumbs + head + HC.errorBlock({ title: '审计日志加载失败', desc: '记录只读，可以重试。', details: 'E_UPSTREAM_TIMEOUT · req_aud991 · GET /api/admin/audit' });
    if (s.uiState === 'empty') return crumbs + head + '<div class="card">' + HC.stateBlock({ icon: 'history', tone: 'brand', title: '还没有审计记录', actions: HC.outlineBtn('返回员工列表', { 'data-action': 'go', 'data-page': 'users' }, 'users') }) + '</div>';
    const rows = HC.AUDIT.map(function (e) {
      return '<tr><td class="hide-secondary"><span class="cell-muted mono">' + HC.esc(e.at) + '</span></td><td>' + HC.who(e.actor, e.actor === '系统' ? '自动化任务' : '管理员', { icon: e.actor === '系统' ? 'bot' : 'user' }) + '</td><td><span class="cell-strong mono">' + HC.esc(e.action) + '</span><div class="cell-muted">' + HC.esc(e.target) + '</div></td><td class="hide-secondary"><span class="cell-muted">' + HC.esc(e.detail) + '</span></td></tr>';
    }).join('');
    return crumbs + head +
      '<div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col" class="hide-secondary">时间</th><th scope="col">操作者</th><th scope="col">动作与对象</th><th scope="col" class="hide-secondary">变更细节</th></tr></thead><tbody>' + rows + '</tbody></table></div>' +
      '<div class="mobile-list" aria-label="审计日志">' + HC.AUDIT.map(function (e) { return '<div class="m-card"><div class="m-head"><span class="m-title mono">' + HC.esc(e.action) + '</span><span class="cell-muted">' + HC.esc(e.at) + '</span></div><div class="m-meta"><span class="m-meta-item">' + HC.esc(e.actor) + '</span><span class="m-meta-item">' + HC.esc(e.target) + '</span></div><p class="m-meta">' + HC.esc(e.detail) + '</p></div>'; }).join('') + '</div>';
  };

  HC.pages.states = function () {
    const head = HC.pageHead('五态与状态矩阵', null, HC.outlineBtn('打开应用目录', { 'data-action': 'go', 'data-page': 'apps' }, 'layers'));
    const crumbs = HC.crumbs([{ label: '设计原型' }, { label: '五态与状态矩阵' }]);

    const matrixRows = HC.MATRIX.map(function (m) {
      return '<tr><td>' + HC.publishBadge(m.state) + '</td><td class="matrix-status">' + m.label + '</td><td>' + HC.esc(m.internal) + '</td><td>' + HC.esc(m.external) + '</td></tr>';
    }).join('');

    const stateCards = [
      { key: 'loading', icon: 'refresh', title: '加载', desc: '与内容同形的骨架，高度稳定不跳动。', page: 'users' },
      { key: 'empty', icon: 'users', title: '空', desc: '图标、标题与一个主操作。', page: 'users' },
      { key: 'error', icon: 'alert-circle', title: '错误', desc: '人话原因与重试，原始错误码进技术详情。', page: 'users' },
      { key: 'forbidden', icon: 'lock', title: '权限不足', desc: '就地说明与归位动作。', page: 'org-detail' },
      { key: 'success', icon: 'circle-check', title: '成功', desc: '行内回执与 Toast，一次性凭据只展示一次。', page: 'users' }
    ];
    const stateBtns = stateCards.map(function (c) {
      return '<button type="button" class="btn btn-outline" data-action="state-and-go" data-state="' + c.key + '" data-page="' + c.page + '">' + HC.icon(c.icon) + c.title + '</button>';
    }).join('');

    return crumbs + head +
      '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">应用发布状态与 realm</h2></div></div><div class="card-body"><div class="table-wrap" data-glass="flat"><table class="matrix-table"><thead><tr><th scope="col">发布状态</th><th scope="col">中文名</th><th scope="col">internal 员工</th><th scope="col">external 客户</th></tr></thead><tbody>' + matrixRows + '</tbody></table></div></div></section>' +
      '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">五态入口</h2></div></div>' +
        '<div class="card-body"><div class="actions-inline">' + stateBtns + '</div>' +
        '<div class="table-wrap desktop-table" data-glass="flat"><table><thead><tr><th scope="col">状态</th><th scope="col">形态</th><th scope="col">示例页面</th></tr></thead><tbody>' +
        stateCards.map(function (c) { return '<tr><td>' + HC.icon(c.icon) + ' <strong>' + c.title + '</strong></td><td>' + HC.esc(c.desc) + '</td><td><button type="button" class="link-btn" data-action="state-and-go" data-state="' + c.key + '" data-page="' + c.page + '">' + HC.esc(HC.PAGE_LABELS[c.page]) + '</button></td></tr>'; }).join('') +
        '</tbody></table></div></div></section>' +
      '<section class="card card-tabbed"><div class="card-head"><div class="card-head-text"><h2 class="card-title">口径</h2></div></div>' +
        '<div class="card-body"><dl class="def-list">' +
          '<dt>组织所有者</dt><dd>owner 唯一真源为 orgs.owner_account_id，转移时同事务更新成员行并写审计。</dd>' +
          '<dt>席位</dt><dd>active 且未过期的成员占 1 席；停用、离开、到期释放；上限 1–100。</dd>' +
          '<dt>组织邀请</dt><dd>待接受不建立成员、不预占席位；兑换时席位已满返回 409。</dd>' +
          '<dt>权限模板</dt><dd>套用默认整套替换；合并追加不回收；组织套用写组织授权不覆盖成员自身。</dd>' +
          '<dt>停止服务</dt><dd>external 隐藏入口、拒绝新授权，按应用契约吊销既有外部凭证；internal 仍可管理。</dd>' +
        '</dl></div></section>';
  };
})();
