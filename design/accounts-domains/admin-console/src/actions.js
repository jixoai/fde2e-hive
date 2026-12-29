/* Hive 管理端设计原型 —— 事件与动作（点击、输入、提交、键盘、命令面板、深链） */
(function () {
  'use strict';
  const HC = window.HC;
  const s = HC.state;

  /* ---------- 命令面板 ---------- */
  HC.cmdItems = function (q) {
    const raw = (q || '').trim().toLowerCase();
    const items = [];
    const add = function (group, label, sub, attrs, iconName) { items.push({ group: group, label: label, sub: sub, attrs: attrs, icon: iconName }); };
    Object.keys(HC.PAGE_LABELS).forEach(function (p) {
      const meta = HC.ROUTE_META[p] || {};
      add('页面', HC.PAGE_LABELS[p], meta.group || '', { 'data-action': 'cmd-go', 'data-page': p }, 'arrow-right');
    });
    HC.EMPLOYEES.forEach(function (e) { add('员工', e.name, e.username + '，' + (e.actorKind === 'agent' ? 'AI 员工' : '人类员工'), { 'data-action': 'cmd-go-caps', 'data-id': e.id }, 'user'); });
    HC.CUSTOMERS.forEach(function (c) { add('客户', c.name, c.username, { 'data-action': 'cmd-go-customer', 'data-id': c.id }, 'user-round'); });
    HC.ORGS.forEach(function (o) { add('组织', o.name, o.slug, { 'data-action': 'cmd-go-org', 'data-id': o.id }, 'building-2'); });
    HC.APPS.forEach(function (a) { add('应用', a.name, HC.PUBLISH_LABEL[a.state], { 'data-action': 'cmd-go-apps', 'data-key': a.category }, 'layers'); });
    HC.TEMPLATES.forEach(function (t) { add('模板', t.name, t.scope + '，' + t.slugs.length + ' 项', { 'data-action': 'cmd-go-template', 'data-id': t.id }, 'badge-check'); });
    if (!raw) return items.slice(0, 14);
    return items.filter(function (it) { return (it.label + ' ' + it.sub + ' ' + it.group).toLowerCase().indexOf(raw) >= 0; }).slice(0, 20);
  };
  HC.openCmd = function () {
    s.cmd.open = true; s.cmd.q = ''; s.cmd.index = 0;
    HC.renderCmd();
  };
  HC.closeCmd = function () {
    s.cmd.open = false;
    const layer = document.getElementById('cmdLayer');
    if (layer) layer.innerHTML = '';
  };
  HC.renderCmd = function () {
    const layer = document.getElementById('cmdLayer');
    if (!layer) return;
    if (!s.cmd.open) { layer.innerHTML = ''; return; }
    const items = HC.cmdItems(s.cmd.q);
    if (s.cmd.index >= items.length) s.cmd.index = Math.max(0, items.length - 1);
    const list = items.length
      ? items.map(function (it, i) {
          return '<button type="button" class="cmd-item" id="cmdItem' + i + '" data-action="cmd-run" data-index="' + i + '" role="option" aria-selected="' + (i === s.cmd.index) + '"' + HC.attrs(it.attrs) + '>' + HC.icon(it.icon) + '<span class="cmd-item-text">' + HC.esc(it.label) + '</span><span class="cmd-item-group">' + HC.esc(it.group) + (it.sub ? ' ' + HC.esc(it.sub) : '') + '</span></button>';
        }).join('')
      : '<div class="cmd-empty">没有匹配「' + HC.esc(s.cmd.q) + '」的页面、员工、组织、应用或模板</div>';
    layer.innerHTML = '<div class="cmd-backdrop" data-action="cmd-close"></div><div class="cmd-wrap"><dialog class="dialog cmd-dialog" aria-labelledby="cmdTitle" aria-modal="true" open>' +
      '<h2 class="sr-only" id="cmdTitle">命令面板</h2>' +
      '<div class="cmd-input-row">' + HC.icon('search') + '<input id="cmdInput" type="text" role="combobox" aria-expanded="true" aria-controls="cmdList" aria-activedescendant="' + (items.length ? 'cmdItem' + s.cmd.index : '') + '" aria-label="命令面板搜索" placeholder="搜索页面、员工、客户、组织、应用、模板…" value="' + HC.esc(s.cmd.q) + '"><span class="kbd">Esc</span></div>' +
      '<div class="cmd-list" id="cmdList" role="listbox" aria-label="搜索结果">' + list + '</div>' +
      '<div class="cmd-foot"><span class="cmd-hint"><span class="kbd">↑</span><span class="kbd">↓</span> 移动</span><span class="cmd-hint"><span class="kbd">Enter</span> 打开</span><span class="cmd-hint"><span class="kbd">Esc</span> 关闭</span></div>' +
      '</dialog></div>';
    const input = layer.querySelector('#cmdInput');
    if (input) { input.focus(); try { input.setSelectionRange(input.value.length, input.value.length); } catch (e) {} }
    const sel = layer.querySelector('.cmd-item[aria-selected="true"]');
    if (sel && sel.scrollIntoView) sel.scrollIntoView({ block: 'nearest' });
  };
  HC.cmdRun = function (it) {
    if (!it) return;
    HC.closeCmd();
    const a = it.attrs['data-action'];
    if (a === 'cmd-go') HC.go(it.attrs['data-page']);
    else if (a === 'cmd-go-caps') HC.go('capabilities', { id: it.attrs['data-id'] });
    else if (a === 'cmd-go-customer') HC.go('customer-detail', { id: it.attrs['data-id'] });
    else if (a === 'cmd-go-org') HC.go('org-detail', { id: it.attrs['data-id'] });
    else if (a === 'cmd-go-apps') HC.go('apps', { tab: it.attrs['data-key'] });
    else if (a === 'cmd-go-template') HC.go('template-apply', { template: it.attrs['data-id'] });
  };

  function anchorOf(el) {
    const r = el.getBoundingClientRect();
    return { left: r.left, right: r.right, top: r.top, bottom: r.bottom };
  }

  /* ---------- 打开菜单 / 对话框 ---------- */
  function openMenuFrom(el) {
    const type = el.getAttribute('data-menu');
    if (HC.state.menu && HC.state.menu.type === type) { HC.closeMenu(true); return; }
    if (HC.state.menu && HC.state.menu.anchorEl) HC.state.menu.anchorEl.setAttribute('aria-expanded', 'false');
    HC.openMenu({ type: type, anchor: anchorOf(el), anchorEl: el, id: el.getAttribute('data-id'), org: el.getAttribute('data-org') });
    el.setAttribute('aria-expanded', 'true');
  }

  /* ---------- 点击委派（唯一） ---------- */
  document.addEventListener('click', function (ev) {
    const cmdItem = ev.target.closest('.cmd-item');
    if (cmdItem) {
      const idx = parseInt(cmdItem.getAttribute('data-index'), 10);
      HC.cmdRun(HC.cmdItems(HC.state.cmd.q)[idx]);
      return;
    }
    const el = ev.target.closest('[data-action]');
    if (!el) return;
    const action = el.getAttribute('data-action');
    const id = el.getAttribute('data-id');
    const st = HC.state;

    const closeMenu = function () { if (st.menu) HC.closeMenu(); };
    const closeDlg = function () { if (st.dialog) HC.closeDialog(); };

    switch (action) {
      case 'dialog-cancel': closeDlg(); return;
      case 'cmd-close': HC.closeCmd(); return;
      case 'cmd-open': HC.openCmd(); return;
      case 'cmd-run': { const i = parseInt(el.getAttribute('data-index'), 10); HC.cmdRun(HC.cmdItems(st.cmd.q)[i]); return; }

      case 'go': HC.go(el.getAttribute('data-page') || 'users'); return;
      case 'goto-portal': HC.toast('success', '已打开 accounts.fde2e.com 用户端（设计原型不离开本页）'); return;
      case 'forbidden-demo-default': st.uiState = 'default'; HC.render(); return;
      case 'undo-forbidden': st.uiState = 'default'; HC.render(); return;
      case 'reload': HC.toast('success', '已刷新当前页面（演示数据）'); return;
      case 'logout': closeMenu(); HC.toast('success', '已退出登录（设计原型不跳转登录页）'); return;
      case 'menu-noop': HC.closeMenu(true); return;
      case 'notif-open': closeMenu(); HC.go(el.getAttribute('data-page'), { tab: el.getAttribute('data-tab') || null }); return;

      /* 壳层 */
      case 'open-nav': st.navOpen = true; HC.render(); return;
      case 'close-nav': st.navOpen = false; HC.render(); return;
      case 'toggle-group': {
        const g = el.getAttribute('data-group');
        st.navCollapsed[g] = !st.navCollapsed[g];
        HC.render();
        return;
      }
      case 'toggle-theme': st.theme = st.theme === 'dark' ? 'light' : 'dark'; HC.render(); return;
      case 'open-menu': openMenuFrom(el); return;

      /* 筛选 / 页签 / 分页 */
      case 'tab-kind': st.filters.emp.kind = el.getAttribute('data-key') === 'all' ? '' : el.getAttribute('data-key'); st.filters.emp.page = 1; HC.render(); return;
      case 'emp-page': st.filters.emp.page = parseInt(el.getAttribute('data-page'), 10) || 1; HC.render(); return;
      case 'clear-emp-filters': st.filters.emp = { q: '', kind: '', role: '', status: '', page: 1 }; HC.render(); return;
      case 'cust-tab': st.filters.custTab = el.getAttribute('data-key'); st.filters.cust.page = 1; HC.render(); return;
      case 'orgreq-tab': st.filters.orgReq.status = el.getAttribute('data-key') || 'pending'; HC.render(); return;
      case 'clear-orgreq-filters': st.filters.orgReq = { q: '', status: 'all' }; HC.render(); return;
      case 'cust-page': st.filters.cust.page = parseInt(el.getAttribute('data-page'), 10) || 1; HC.render(); return;
      case 'clear-cust-filters': st.filters.cust = { q: '', status: '', page: 1 }; HC.render(); return;
      case 'org-tab': st.tab = el.getAttribute('data-key'); HC.render(); return;
      case 'go-customer': HC.go('customer-detail', { id: id }); return;
      case 'go-org': HC.go('org-detail', { id: id }); return;
      case 'go-caps': HC.go('capabilities', { id: id }); return;
      case 'go-template-edit': HC.go('template-edit', { id: id }); return;
      case 'go-template-apply': {
        const kind = el.getAttribute('data-kind');
        const target = el.getAttribute('data-target');
        HC.go('template-apply', { template: id, kind: kind || (target ? 'subject' : undefined), id: target || undefined });
        return;
      }
      case 'app-cat': st.filters.app = el.getAttribute('data-key'); HC.render(); return;
      case 'clear-tpl-filters': st.filters.tpl = { q: '', scope: '' }; HC.render(); return;

      /* 能力分配 */
      case 'caps-select': st.capsSubject = id; st.capsDraft = null; HC.render(); return;
      case 'caps-save': {
        const subj = HC.empById(st.capsSubject) || HC.custById(st.capsSubject);
        const draft = HC.ensureCapsDraft();
        if (subj) {
          const added = draft.filter(function (x) { return (st.capsBase || []).indexOf(x) < 0; });
          const removed = (st.capsBase || []).filter(function (x) { return draft.indexOf(x) < 0; });
          subj.direct = draft.slice();
          HC.addAudit('capability.assign', (subj.actorKind ? '员工 ' : '客户 ') + subj.name + '（' + subj.username + '）', '直接 grants 新增 ' + added.length + ' 项、回收 ' + removed.length + ' 项');
        }
        st.successMsg = '已保存 ' + (subj ? subj.name : '') + ' 的直接能力，并写入审计。';
        st.uiState = 'success';
        st.capsDraft = null;
        HC.render();
        HC.toast('success', '已保存直接能力');
        return;
      }
      case 'caps-reset': st.capsDraft = null; HC.render(); return;

      /* 设置确认 */
      case 'settings-save': HC.openDialog({ type: 'settings-confirm' }); return;
      case 'settings-reset': st.settingsDraft.registerPolicy = st.settingsBase.registerPolicy; HC.render(); return;

      /* 五态总览 */
      case 'state-and-go': {
        const key = el.getAttribute('data-state');
        HC.go(el.getAttribute('data-page'));
        st.uiState = key;
        if (key === 'success') st.successMsg = '示例回执：操作已保存并写入审计。';
        HC.render();
        return;
      }

      /* 套用模板 */
      case 'apply-target-type': st.apply.targetType = el.getAttribute('data-key'); st.apply.targets = []; st.apply.preview = null; st.apply.stale = false; st.apply.result = null; HC.render(); return;
      case 'apply-clear-targets': st.apply.targets = []; st.apply.preview = null; st.apply.stale = false; st.apply.result = null; HC.render(); return;
      case 'apply-preview': HC.runApplyPreview(); return;
      case 'apply-toggle-showall': st.apply.showAll = !st.apply.showAll; HC.render(); return;
      case 'apply-confirm': HC.runApplyConfirm(); return;

      /* 打开对话框 */
      case 'open-dialog': closeMenu(); HC.openDialog(HC.makeDialog(el)); return;

      /* 组织恢复 */
      case 'org-resume': {
        const org = HC.orgById(el.getAttribute('data-org')); if (!org) return;
        org.status = 'active';
        HC.addAudit('org.resume', '组织 ' + org.name, 'suspended → active');
        st.successMsg = '已恢复组织「' + org.name + '」。成员重新登录后恢复组织继承能力。';
        st.uiState = 'success';
        HC.render(); HC.toast('success', '已恢复组织');
        return;
      }
      case 'copy-secret': {
        const value = el.getAttribute('data-value') || '';
        const done = function () { HC.toast('success', '已复制到剪贴板'); };
        if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(value).then(done, function () { HC.toast('error', '复制失败，请手动选择文本'); });
        else HC.toast('success', '已复制（演示环境）');
        return;
      }
      case 'app-subject-add': {
        const app = HC.APP_BY_KEY[el.getAttribute('data-app')]; if (!app) return;
        const sel = el.closest('.dialog-form').querySelector('#appSubjectAdd');
        if (!sel || !sel.value) return;
        const parts = sel.value.split(':');
        const kind = parts[0]; const sid = parts.slice(1).join(':');
        let label = sid;
        if (kind === 'org') { const o = HC.orgById(sid); label = o ? o.name + '（组织）' : sid; }
        else { const c = HC.custById(sid); label = c ? c.name + '（客户）' : sid; }
        app.subjects = app.subjects || [];
        if (!app.subjects.some(function (x) { return x.type === kind && x.id === sid; })) app.subjects.push({ type: kind, id: sid, label: label });
        HC.renderDialog();
        return;
      }
      case 'app-subject-remove': {
        const app = HC.APP_BY_KEY[el.getAttribute('data-app')]; if (!app) return;
        app.subjects = (app.subjects || []).filter(function (x) { return x.id !== id; });
        HC.renderDialog();
        return;
      }
      default: return;
    }
  });

  /* ---------- 输入框（搜索保持焦点） ---------- */
  function softRenderKeepFocus(input) {
    const id = input.id;
    const pos = input.selectionStart;
    HC.render();
    const next = document.getElementById(id);
    if (next) { next.focus(); try { next.setSelectionRange(pos, pos); } catch (e) {} }
  }
  document.addEventListener('input', function (ev) {
    const t = ev.target;
    if (!t || !t.id) return;
    if (t.id === 'empSearch') { HC.state.filters.emp.q = t.value; HC.state.filters.emp.page = 1; softRenderKeepFocus(t); return; }
    if (t.id === 'custSearch') { HC.state.filters.cust.q = t.value; HC.state.filters.cust.page = 1; softRenderKeepFocus(t); return; }
    if (t.id === 'orgReqSearch') { HC.state.filters.orgReq.q = t.value; softRenderKeepFocus(t); return; }
    if (t.id === 'tplSearch') { HC.state.filters.tpl.q = t.value; softRenderKeepFocus(t); return; }
    if (t.id === 'applySearch') { HC.state.apply.query = t.value; HC.state.apply.showAll = false; softRenderKeepFocus(t); return; }
    if (t.id === 'cmdInput') { HC.state.cmd.q = t.value; HC.state.cmd.index = 0; HC.renderCmd(); return; }
    if (t.id === 'editName' && HC.state.editDraft) { HC.state.editDraft.name = t.value; const sum = document.querySelector('[aria-label="模板摘要"] .card-title'); if (sum) sum.textContent = '模板摘要 ' + t.value; return; }
    if (t.id === 'editDesc' && HC.state.editDraft) { HC.state.editDraft.description = t.value; return; }
  });

  /* ---------- 变更（单选、复选、下拉） ---------- */
  document.addEventListener('change', function (ev) {
    const t = ev.target;
    if (!t || !t.getAttribute) return;
    const id = t.id;
    if (id === 'empRole') { HC.state.filters.emp.role = t.value; HC.state.filters.emp.page = 1; HC.render(); return; }
    if (id === 'empStatus') { HC.state.filters.emp.status = t.value; HC.state.filters.emp.page = 1; HC.render(); return; }
    if (id === 'custStatus') { HC.state.filters.cust.status = t.value; HC.state.filters.cust.page = 1; HC.render(); return; }
    if (id === 'tplScope') { HC.state.filters.tpl.scope = t.value; HC.render(); return; }
    if (id === 'orgSelect') { HC.state.orgId = t.value; HC.render(); return; }
    if (id === 'ctlPage') { HC.go(t.value); return; }
    if (id === 'ctlState') { HC.state.uiState = t.value; if (t.value === 'success') HC.state.successMsg = '示例回执：操作已保存并写入审计。'; HC.render(); return; }
    if (id === 'ctlTheme') { HC.state.theme = t.value; HC.render(); return; }
    if (id === 'drTemplate') { HC.state.dryRun.templateId = t.value; HC.render(); return; }
    if (id === 'drMode') { HC.state.dryRun.mode = t.value; HC.render(); return; }
    if (id === 'ctlScene') {
      if (!t.value) { HC.state.dialog = null; HC.renderDialog(); return; }
      const parts = t.value.split(':');
      const type = parts[0];
      const d = { type: type };
      if (type === 'employee-create') d.kind = parts[1] || 'human';
      if (type === 'employee-role' || type === 'employee-reset' || type === 'employee-toggle') d.id = 'acc_1003';
      if (type === 'lead-convert') d.id = 'lead_3001';
      if (type === 'customer-toggle') d.id = 'acc_2006';
      if (type.indexOf('org-') === 0) d.org = 'org-ys';
      if (type === 'org-role' || type === 'org-owner-transfer' || type === 'org-member-remove') d.id = 'acc_2002';
      if (type === 'org-invite-revoke') d.id = 'inv_ys_1';
      if (type === 'org-request-approve' || type === 'org-request-reject') d.id = parts[1] || 'oreq_1';
      if (type === 'app-state') {
        d.app = 'dive'; d.target = 'beta';
        if (parts[1] === 'apps-off') { d.app = 'chat'; d.target = 'public_off'; }
        else if (parts[1] === 'apps-beta') { d.app = 'dive'; d.target = 'beta'; }
        else { d.app = 'dive'; d.target = 'beta'; }
      }
      if (type === 'template-delete') d.id = 'tpl_customer_default';
      HC.state.dialog = d;
      HC.renderDialog();
      return;
    }

    const action = t.getAttribute('data-action');
    if (action === 'emp-kind') { const d = HC.state.dialog; if (d) d.kind = t.value; HC.renderDialog(); return; }
    if (action === 'edit-scope') {
      const d = HC.state.editDraft; if (!d) return;
      d.scope = t.value;
      if (d.scope === 'external') d.slugs = d.slugs.filter(function (sl) { const c = HC.CAP_BY_SLUG[sl]; return c && c.scope !== 'internal'; });
      HC.render();
      return;
    }
    if (action === 'edit-toggle-slug') {
      const d = HC.state.editDraft; if (!d) return;
      const slug = t.getAttribute('data-slug');
      if (t.checked) { if (d.slugs.indexOf(slug) < 0) d.slugs.push(slug); }
      else d.slugs = d.slugs.filter(function (x) { return x !== slug; });
      HC.render();
      return;
    }
    if (action === 'caps-toggle') {
      const draft = HC.ensureCapsDraft();
      const slug = t.getAttribute('data-slug');
      if (t.checked) { if (draft.indexOf(slug) < 0) draft.push(slug); }
      else { const i = draft.indexOf(slug); if (i >= 0) draft.splice(i, 1); }
      HC.render();
      return;
    }
    if (action === 'apply-toggle-target') {
      const ap = HC.state.apply;
      const tid = t.getAttribute('data-id');
      if (t.checked) { if (ap.targets.indexOf(tid) < 0) ap.targets.push(tid); }
      else ap.targets = ap.targets.filter(function (x) { return x !== tid; });
      ap.preview = null; ap.stale = false; ap.result = null;
      HC.render();
      return;
    }
    if (action === 'apply-mode') { HC.state.apply.mode = t.value; HC.state.apply.preview = null; HC.state.apply.stale = false; HC.render(); return; }
    if (action === 'org-apply-tpl-change') { const d = HC.state.dialog; if (d) { d.tpl = t.value; HC.renderDialog(); } return; }
    if (action === 'org-apply-mode') { const d = HC.state.dialog; if (d) { d.mode = t.value; HC.renderDialog(); } return; }
    if (action === 'app-state-change') { const d = HC.state.dialog; if (d) { d.target = t.value; HC.renderDialog(); } return; }
    if (action === 'settings-policy') { HC.state.settingsDraft.registerPolicy = t.value; HC.render(); return; }
  });

  /* ---------- 表单提交 ---------- */
  document.addEventListener('submit', function (ev) {
    const form = ev.target.closest('form[data-form]');
    if (!form) return;
    ev.preventDefault();
    const kind = form.getAttribute('data-form');
    const fd = new FormData(form);
    const get = function (k) { return String(fd.get(k) || '').trim(); };
    const d = HC.state.dialog || {};

    if (kind === 'employee-create') {
      const kindV = get('kind') || d.kind || 'human';
      const name = get('name'); const username = get('username');
      if (!name || !username) return;
      const tplId = get('template') || 'tpl_employee_default';
      const tpl = HC.TEMPLATE_BY_ID[tplId];
      const id = 'acc_' + (1100 + HC.EMPLOYEES.length);
      const rec = {
        id: id, name: name, username: username, realm: 'internal', actorKind: kindV, role: kindV === 'agent' ? 'user' : (get('role') || 'user'), status: 'active',
        contactName: kindV === 'human' ? get('contactName') : '', contactEmail: kindV === 'human' ? get('contactEmail') : '', contactPhone: kindV === 'human' ? get('contactPhone') : '',
        joinedAt: '2026-12-29', lastLogin: '从未登录', mustChangePassword: true, template: tpl ? tpl.name : '内部员工默认', direct: tpl ? tpl.slugs.slice() : ['chat.basic']
      };
      HC.EMPLOYEES.unshift(rec);
      HC.addAudit('employee.create', '员工 ' + name + '（' + username + '）', 'actorKind=' + kindV + '，template=' + (tpl ? tpl.name : '') + '，mustChangePassword=true');
      HC.state.dialog = null;
      HC.state.successMsg = (kindV === 'agent' ? 'AI 员工' : '人类员工') + '「' + name + '」已创建，初始密码仅显示一次。';
      HC.state.uiState = 'success';
      HC.state.filters.emp.page = 1;
      HC.render();
      HC.openDialog({ type: 'one-time-secret', title: '员工已创建 ' + name, desc: '初始凭证仅显示一次；首次登录强制改密。', secrets: [
        { label: '用户名', value: username },
        { label: '一次性初始密码（仅显示一次）', value: 'Hv-' + Math.random().toString(36).slice(2, 6).toUpperCase() + '-' + Math.random().toString(36).slice(2, 6).toUpperCase() + '-' + Math.random().toString(36).slice(2, 6).toUpperCase() }
      ] });
      return;
    }
    if (kind === 'employee-role') {
      const e = HC.empById(d.id); if (!e) { HC.closeDialog(); return; }
      const role = get('role');
      if (role === 'admin' && e.actorKind !== 'human') { HC.closeDialog(); HC.toast('error', 'AI 员工不能设为管理员'); return; }
      e.role = role;
      HC.addAudit('employee.role.change', '员工 ' + e.name + '（' + e.username + '）', role === 'admin' ? 'user → admin' : 'admin → user');
      HC.closeDialog(); HC.state.successMsg = '已更改 ' + e.name + ' 的角色并写入审计。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '角色已更新');
      return;
    }
    if (kind === 'employee-reset') {
      const e = HC.empById(d.id); if (!e) { HC.closeDialog(); return; }
      e.mustChangePassword = true;
      HC.addAudit('employee.reset-password', '员工 ' + e.name + '（' + e.username + '）', '一次性初始密码已展示，mustChangePassword=true；' + (get('reason') || ''));
      HC.state.dialog = null;
      HC.openDialog({ type: 'one-time-secret', title: '凭证已重置 ' + e.name, desc: '所有会话已失效；初始密码仅显示一次，首次登录强制改密。', secrets: [
        { label: '用户名', value: e.username },
        { label: '一次性初始密码（仅显示一次）', value: 'Hv-' + Math.random().toString(36).slice(2, 6).toUpperCase() + '-' + Math.random().toString(36).slice(2, 6).toUpperCase() + '-' + Math.random().toString(36).slice(2, 6).toUpperCase() }
      ] });
      return;
    }
    if (kind === 'employee-toggle') {
      const e = HC.empById(d.id); if (!e) { HC.closeDialog(); return; }
      const wasActive = e.status === 'active';
      e.status = wasActive ? 'banned' : 'active';
      HC.addAudit(wasActive ? 'employee.ban' : 'employee.unban', '员工 ' + e.name + '（' + e.username + '）', wasActive ? 'active → banned，会话吊销' : 'banned → active');
      HC.closeDialog();
      HC.state.successMsg = (wasActive ? '已禁用' : '已解禁') + '员工「' + e.name + '」；审计已记录。';
      HC.state.uiState = 'success';
      HC.render(); HC.toast('success', wasActive ? '员工已禁用' : '员工已解禁');
      return;
    }
    if (kind === 'customer-toggle') {
      const c = HC.custById(d.id); if (!c) { HC.closeDialog(); return; }
      const wasActive = c.status === 'active';
      c.status = wasActive ? 'banned' : 'active';
      HC.addAudit(wasActive ? 'customer.ban' : 'customer.unban', '客户 ' + c.name + '（' + c.username + '）', wasActive ? 'active → banned' : 'banned → active');
      HC.closeDialog();
      HC.state.successMsg = (wasActive ? '已禁用' : '已解禁') + '客户「' + c.name + '」并写入审计。';
      HC.state.uiState = 'success';
      HC.render(); HC.toast('success', wasActive ? '客户已禁用' : '客户已解禁');
      return;
    }
    if (kind === 'org-create') {
      const name = get('name'); const ownerId = get('owner'); const seatLimit = Math.max(1, Math.min(100, parseInt(get('seatLimit'), 10) || 5));
      if (!name) return;
      const owner = HC.custById(ownerId);
      const id = 'org_' + (HC.ORGS.length + 1);
      const org = { id: id, name: name, slug: name.toLowerCase().replace(/[^a-z0-9]+/g, '-'), status: 'active', ownerId: ownerId, seatLimit: seatLimit, createdBy: owner ? owner.name : '管理员', createdAt: '2026-12-29', members: [{ accountId: ownerId, role: 'owner', status: 'active', joinedAt: '2026-12-29', expiresAt: null }], invitations: [], orgCaps: [], apps: [] };
      HC.ORGS.unshift(org); HC.ORG_BY_ID[id] = org;
      if (owner && owner.orgs.indexOf(id) < 0) owner.orgs.push(id);
      HC.addAudit('org.create', '组织 ' + name + '（' + id + '）', 'owner=' + (owner ? owner.name : ownerId) + '，seatLimit=' + seatLimit);
      HC.closeDialog();
      HC.state.successMsg = '已创建组织「' + name + '」，owner 已占 1 个席位。';
      HC.state.uiState = 'success'; HC.state.orgId = id;
      HC.render(); HC.toast('success', '组织已创建');
      return;
    }
    if (kind === 'org-request-approve') {
      const r = HC.orgRequestById(d.id); if (!r) { HC.closeDialog(); return; }
      if (r.status !== 'pending') { HC.closeDialog(); HC.toast('error', '该申请已处理，不能重复批准'); return; }
      const seatLimit = Math.max(1, Math.min(100, parseInt(get('seatLimit'), 10) || 5));
      const owner = HC.custById(r.requesterId);
      const id = 'org_' + (HC.ORGS.length + 1);
      const slugBase = r.name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '') || 'org';
      const org = {
        id: id, name: r.name, slug: slugBase, status: 'active', ownerId: r.requesterId, seatLimit: seatLimit,
        createdBy: HC.CURRENT_ADMIN.name, createdAt: '2026-12-29',
        members: [{ accountId: r.requesterId, role: 'owner', status: 'active', joinedAt: '2026-12-29', expiresAt: null }],
        invitations: [], orgCaps: [], apps: []
      };
      HC.ORGS.unshift(org); HC.ORG_BY_ID[id] = org;
      if (owner && (owner.orgs || []).indexOf(id) < 0) (owner.orgs = owner.orgs || []).push(id);
      r.status = 'approved'; r.orgId = id; r.reviewedBy = HC.CURRENT_ADMIN.name; r.reviewedAt = '2026-12-29 09:42';
      HC.addAudit('org.creation_request.approve', '组织创建申请 ' + r.id + '（' + r.name + '）', '同事务创建组织 ' + id + '：owner=' + (owner ? owner.name : r.requesterId) + '，seatLimit=' + seatLimit + '，request → approved');
      HC.closeDialog();
      HC.state.successMsg = '已批准「' + r.name + '」：组织已创建，申请人为所有者并占用 1 个席位；审计已记录。';
      HC.state.uiState = 'success';
      HC.state.orgId = id;
      HC.render(); HC.toast('success', '已批准并创建组织');
      return;
    }
    if (kind === 'org-request-reject') {
      const r = HC.orgRequestById(d.id); if (!r) { HC.closeDialog(); return; }
      const reason = get('reason');
      if (!reason) { HC.toast('error', '请填写拒绝原因'); return; }
      if (r.status !== 'pending') { HC.closeDialog(); HC.toast('error', '该申请已处理'); return; }
      r.status = 'rejected'; r.rejectReason = reason; r.reviewedBy = HC.CURRENT_ADMIN.name; r.reviewedAt = '2026-12-29 09:42';
      const who = HC.custById(r.requesterId);
      HC.addAudit('org.creation_request.reject', '组织创建申请 ' + r.id + '（' + r.name + '）', '拒绝原因：' + reason + '；请求人 ' + (who ? who.name : r.requesterId) + ' 可重新申请');
      HC.closeDialog();
      HC.state.successMsg = '已拒绝「' + r.name + '」的创建申请并记录原因；申请人可重新申请。';
      HC.state.uiState = 'success';
      HC.render(); HC.toast('success', '申请已拒绝');
      return;
    }
    if (kind === 'org-role') {
      const org = HC.orgById(d.org); const mem = org && HC.orgMember(org, d.id); if (!mem) { HC.closeDialog(); return; }
      const role = get('role') || 'member';
      if (role === 'owner') { HC.toast('error', '所有者只能通过转移变更'); return; }
      mem.role = role;
      const acc = HC.custById(d.id);
      HC.addAudit('org.member.role.change', '组织 ' + org.name + '，' + (acc ? acc.name : d.id), 'role → ' + role);
      HC.closeDialog(); HC.state.successMsg = '已更改组织角色并写入审计（不授予 Hive 管理端）。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '组织角色已更新');
      return;
    }
    if (kind === 'org-owner-transfer') {
      const org = HC.orgById(d.org); if (!org) { HC.closeDialog(); return; }
      const oldOwner = HC.orgMember(org, org.ownerId);
      const newOwner = HC.orgMember(org, d.id);
      if (!newOwner) { HC.closeDialog(); return; }
      if (oldOwner) oldOwner.role = 'admin';
      newOwner.role = 'owner';
      org.ownerId = d.id;
      const acc = HC.custById(d.id);
      HC.addAudit('org.owner.transfer', '组织 ' + org.name, 'owner → ' + (acc ? acc.name : d.id) + '；原 owner 降为管理员');
      HC.closeDialog(); HC.state.successMsg = '已转移所有者：' + (acc ? acc.name : '') + ' 成为所有者，原所有者降为管理员（两处同事务更新）。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '所有者已转移');
      return;
    }
    if (kind === 'org-member-remove') {
      const org = HC.orgById(d.org); if (!org) { HC.closeDialog(); return; }
      const mem = HC.orgMember(org, d.id);
      if (!mem || mem.role === 'owner') { HC.closeDialog(); HC.toast('error', '不能移出所有者，请先转移所有者'); return; }
      org.members = org.members.filter(function (m) { return m.accountId !== d.id; });
      const acc = HC.custById(d.id); if (acc) acc.orgs = (acc.orgs || []).filter(function (x) { return x !== org.id; });
      HC.addAudit('org.member.remove', '组织 ' + org.name + '，' + (acc ? acc.name : d.id), '移出释放 1 个席位');
      HC.closeDialog(); HC.state.successMsg = '已移出成员并释放 1 个席位；审计已记录。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '成员已移出');
      return;
    }
    if (kind === 'org-invite-create') {
      const org = HC.orgById(d.org); if (!org) { HC.closeDialog(); return; }
      const target = get('target') || '通用邀请链接';
      const role = get('role') || 'member';
      const tplId = get('template'); const tpl = HC.TEMPLATE_BY_ID[tplId];
      const days = parseInt(get('expiry'), 10) || 14;
      const maxUses = Math.max(1, Math.min(10, parseInt(get('maxUses'), 10) || 1));
      const exp = new Date(Date.UTC(2026, 11, 29 + days)); const expiresAt = exp.toISOString().slice(0, 10);
      const id = 'inv_' + org.id + '_' + (org.invitations.length + 1);
      const code = 'ORG-' + Math.random().toString(36).slice(2, 6).toUpperCase() + '-' + Math.random().toString(36).slice(2, 6).toUpperCase();
      org.invitations.unshift({ id: id, target: target, role: role, template: tpl ? tpl.name : '企业席位', expiresAt: expiresAt, status: 'active', usedCount: 0, maxUses: maxUses, hint: target.slice(0, 4) + '…' });
      HC.addAudit('org.invitation.create', '组织 ' + org.name + '，邀请 ' + target, 'role=' + role + '，expiresAt=' + expiresAt + '，邀请不预占席位');
      HC.state.dialog = null;
      HC.state.uiState = 'success';
      HC.state.tab = 'invites';
      HC.state.successMsg = '组织邀请已创建；邀请码仅显示一次，待接受不预占席位。';
      HC.render();
      HC.openDialog({ type: 'one-time-secret', title: '组织邀请已创建 ' + org.name, desc: '邀请码仅显示一次，库内只存 sha256；兑换时若席位已满返回 409。', secrets: [
        { label: '邀请目标', value: target },
        { label: '组织邀请码（仅显示一次）', value: code }
      ] });
      return;
    }
    if (kind === 'org-invite-revoke') {
      const org = HC.orgById(d.org); if (!org) { HC.closeDialog(); return; }
      const inv = (org.invitations || []).filter(function (i) { return i.id === d.id; })[0];
      if (inv) inv.status = 'revoked';
      HC.addAudit('org.invitation.revoke', '组织 ' + org.name + '，邀请 ' + (inv ? inv.target : ''), 'active → revoked');
      HC.closeDialog(); HC.state.successMsg = '已吊销组织邀请；对方无法再兑换。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '组织邀请已吊销');
      return;
    }
    if (kind === 'org-seat-limit') {
      const org = HC.orgById(d.org); if (!org) { HC.closeDialog(); return; }
      const v = parseInt(get('seatLimit'), 10);
      if (!v || v < 1 || v > 100 || v < HC.orgActiveSeats(org)) return;
      const old = org.seatLimit; org.seatLimit = v;
      HC.addAudit('org.seat-limit.change', '组织 ' + org.name, old + ' → ' + v);
      HC.closeDialog(); HC.state.successMsg = '席位上限已调整为 ' + v + ' 席并写入审计。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '席位上限已更新');
      return;
    }
    if (kind === 'org-suspend') {
      const org = HC.orgById(d.org); if (!org) { HC.closeDialog(); return; }
      org.status = 'suspended';
      HC.addAudit('org.suspend', '组织 ' + org.name, 'active → suspended；' + (get('reason') || ''));
      HC.closeDialog(); HC.state.successMsg = '已停用组织「' + org.name + '」；成员无法使用组织继承能力，数据与席位保留。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '组织已停用');
      return;
    }
    if (kind === 'org-apply-template') {
      const org = HC.orgById(d.org); if (!org) { HC.closeDialog(); return; }
      const tplId = get('template') || d.tpl || 'tpl_enterprise_seat';
      const tpl = HC.TEMPLATE_BY_ID[tplId];
      const mode = get('mode') || d.mode || 'replace';
      const diff = HC.computeDiff(tpl, 'org', org.id, mode);
      if (diff.error) { HC.toast('error', diff.error); return; }
      const cur = (org.orgCaps || []).map(function (g) { return g.slug; });
      const next = mode === 'append' ? cur.concat(diff.added) : diff.unchanged.concat(diff.added);
      org.orgCaps = next.map(function (slug) { return { slug: slug, source: 'template', template: tpl.name, expiresAt: null }; });
      HC.addAudit('permission-template.apply', '组织 ' + org.name + '，模板 ' + tpl.name, 'mode=' + mode + '，added ' + diff.added.length + ' / removed ' + diff.removed.length + ' / skipped ' + diff.skipped.length + '；写 org_capability_grants');
      HC.closeDialog(); HC.state.successMsg = '已将「' + tpl.name + '」套用到组织「' + org.name + '」（' + mode + '）：新增 ' + diff.added.length + '、回收 ' + diff.removed.length + '、跳过 ' + diff.skipped.length + '；成员自身 grants 未改动。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '组织模板已套用');
      return;
    }
    if (kind === 'org-grant-cap') {
      const org = HC.orgById(d.org); if (!org) { HC.closeDialog(); return; }
      const slug = get('slug'); const c = HC.CAP_BY_SLUG[slug];
      if (!c || c.scope === 'internal') { HC.closeDialog(); HC.toast('error', 'internal-only 能力不能进入组织授权'); return; }
      org.orgCaps.push({ slug: slug, source: 'direct', template: null, expiresAt: null });
      HC.addAudit('org.grant.capability', '组织 ' + org.name + '，' + slug, '授予组织能力（external 可授予）');
      HC.closeDialog(); HC.state.successMsg = '已向组织授予 ' + slug + '；活跃成员随组织继承。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '组织能力已授予');
      return;
    }
    if (kind === 'org-grant-remove') {
      const org = HC.orgById(d.org); if (!org) { HC.closeDialog(); return; }
      org.orgCaps = (org.orgCaps || []).filter(function (g) { return g.slug !== d.id; });
      HC.addAudit('org.grant.remove', '组织 ' + org.name + '，' + d.id, '移除组织授权；成员自身 grants 不变');
      HC.closeDialog(); HC.state.successMsg = '已移除组织授权 ' + d.id + '；成员自身 grants 不受影响。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '组织授权已移除');
      return;
    }
    if (kind === 'org-grant-app') {
      const org = HC.orgById(d.org); if (!org) { HC.closeDialog(); return; }
      const key = get('app'); const app = HC.APP_BY_KEY[key];
      if (!app || app.state === 'public_off') { HC.closeDialog(); HC.toast('error', '停止服务的应用不能新开通'); return; }
      org.apps.push({ key: key, status: 'active', source: 'admin', template: app.defaultTemplate, grantedAt: '2026-12-29' });
      HC.addAudit('org.app.grant', '组织 ' + org.name + '，应用 ' + app.name, '建立 active app_authorizations；只授予白名单内 external 可授予能力');
      HC.closeDialog(); HC.state.successMsg = '已为组织开通 ' + app.name + '，只追加白名单内 external 可授予能力。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '应用已开通');
      return;
    }
    if (kind === 'org-app-revoke') {
      const org = HC.orgById(d.org); if (!org) { HC.closeDialog(); return; }
      const a = (org.apps || []).filter(function (x) { return x.key === d.id; })[0]; if (a) a.status = 'revoked';
      HC.addAudit('org.app.revoke', '组织 ' + org.name + '，应用 ' + d.id, 'app_authorizations → revoked；只回收本应用 source=app 能力');
      HC.closeDialog(); HC.state.successMsg = '已回收应用授权；模板与组织基线（chat.basic）保留。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '应用授权已回收');
      return;
    }
    if (kind === 'app-state') {
      const app = HC.APP_BY_KEY[d.app]; if (!app) { HC.closeDialog(); return; }
      const target = get('target') || d.target || app.state;
      const old = app.state;
      if (target === old) { HC.closeDialog(); return; }
      app.state = target;
      const extra = target === 'public_off' ? '；按契约吊销既有外部凭证并拒绝新授权' : target === 'beta' ? '；名单内主体/组织可用，名单外 403' : target === 'public_on' ? '；external 按授权可用' : '；external 隐藏且直访 403';
      HC.addAudit('app.state.change', '应用 ' + app.name + '，状态' + HC.PUBLISH_LABEL[target], old + ' → ' + target + extra);
      HC.closeDialog();
      HC.state.successMsg = '已将「' + app.name + '」切换为「' + HC.PUBLISH_LABEL[target] + '」（' + old + ' → ' + target + '）' + extra + '；审计已记录。';
      HC.state.uiState = 'success';
      HC.render(); HC.toast('success', '应用状态已切换为' + HC.PUBLISH_LABEL[target]);
      return;
    }
    if (kind === 'lead-convert') {
      const l = HC.LEADS.filter(function (x) { return x.id === d.id; })[0]; if (!l) { HC.closeDialog(); return; }
      if (l.customerId) {
        const cid = l.customerId;
        HC.closeDialog();
        HC.go('customer-detail', { id: cid });
        HC.state.successMsg = '该线索已关联客户「' + (HC.custById(cid) ? HC.custById(cid).name : '') + '」，幂等返回原客户，不重复创建账号。';
        HC.state.uiState = 'success';
        HC.render();
        return;
      }
      const name = get('name'); const username = get('username'); const path = get('path') || 'invite';
      const tplId = get('template') || 'tpl_customer_default'; const tpl = HC.TEMPLATE_BY_ID[tplId];
      const id = 'acc_' + (2100 + HC.CUSTOMERS.length);
      const rec = { id: id, name: name || l.name, username: username || 'customer', realm: 'external', status: 'active', orgs: [], type: 'personal', apps: [], template: tpl ? tpl.name : '客户默认', createdVia: 'lead', joinedAt: '2026-12-29', lastLogin: '从未登录', direct: tpl ? tpl.slugs.slice() : ['chat.basic'] };
      HC.CUSTOMERS.unshift(rec);
      l.status = 'converted'; l.customerId = id;
      HC.addAudit('lead.convert', '线索 ' + l.name + '（' + l.id + '） → 客户 ' + id, 'createdVia=lead，开户路径：' + (path === 'invite' ? '发送注册邀请' : '生成初始密码') + '，来源线索保留');
      HC.state.dialog = null;
      HC.state.filters.custTab = 'customers';
      HC.state.successMsg = '线索已转为客户「' + rec.name + '」：保留来源线索 ' + l.id + '；已开户线索再次转为幂等。';
      HC.state.uiState = 'success';
      HC.render();
      if (path === 'password') {
        HC.openDialog({ type: 'one-time-secret', title: '客户已创建 ' + rec.name, desc: '初始密码仅显示一次；首次登录强制改密。', secrets: [
          { label: '用户名', value: rec.username },
          { label: '一次性初始密码（仅显示一次）', value: 'Hv-' + Math.random().toString(36).slice(2, 6).toUpperCase() + '-' + Math.random().toString(36).slice(2, 6).toUpperCase() }
        ] });
      } else HC.toast('success', '已发送注册邀请');
      return;
    }
    if (kind === 'template-delete') {
      const t = HC.TEMPLATE_BY_ID[d.id]; if (!t) { HC.closeDialog(); return; }
      if (t.builtin || t.usedBy > 0) {
        HC.addAudit('permission-template.delete.failed', '模板 ' + t.name, '409 拒绝：' + (t.builtin ? '种子模板不可删除' : '被引用中'));
        HC.closeDialog(); HC.toast('error', '模板被引用或为种子模板，删除被拒绝（409），模板保留'); return;
      }
      HC.TEMPLATES = HC.TEMPLATES.filter(function (x) { return x.id !== t.id; });
      HC.addAudit('permission-template.delete', '模板 ' + t.name, '已删除（无引用）');
      HC.closeDialog(); HC.state.successMsg = '已删除模板「' + t.name + '」。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '模板已删除');
      return;
    }
    if (kind === 'invite-create') {
      const target = get('target'); if (!target) return;
      HC.INVITES.unshift({ id: 'reginv_' + (HC.INVITES.length + 1), target: target, username: target.split('@')[0], actorKind: get('actorKind') || 'human', role: get('role') || 'user', template: (HC.TEMPLATE_BY_ID[get('template')] || {}).name || '内部员工默认', status: 'active', expiresAt: '2027-01-12', createdBy: '陈屿', used: false, hint: 'in_…' + Math.random().toString(36).slice(2, 6) });
      HC.addAudit('invite.create', '内部邀请 ' + target, '仅 internal 员工邀请；模板 ' + (get('template') || ''));
      HC.state.dialog = null;
      HC.state.successMsg = '内部邀请已创建；邀请码仅显示一次。'; HC.state.uiState = 'success'; HC.render();
      HC.openDialog({ type: 'one-time-secret', title: '内部邀请已创建', desc: '邀请码仅显示一次，库内只存 sha256；仅 internal 员工可兑换。', secrets: [{ label: '目标邮箱', value: target }, { label: '邀请码（仅显示一次）', value: 'INV-' + Math.random().toString(36).slice(2, 6).toUpperCase() + '-' + Math.random().toString(36).slice(2, 6).toUpperCase() }] });
      return;
    }
    if (kind === 'invite-revoke') {
      const it = HC.INVITES.filter(function (x) { return x.id === d.id; })[0];
      if (it) it.status = 'revoked';
      HC.addAudit('invite.revoke', '内部邀请 ' + (it ? it.target : ''), 'active → revoked');
      HC.closeDialog(); HC.state.successMsg = '已吊销内部邀请。'; HC.state.uiState = 'success'; HC.render(); HC.toast('success', '邀请已吊销');
      return;
    }
    if (kind === 'mailbox-reset') {
      const m = HC.MAILBOXES.filter(function (x) { return x.id === d.id; })[0] || HC.MAILBOXES[0];
      const isRandom = get('mode') !== 'manual';
      HC.addAudit('mailbox.password.reset', '邮箱 ' + m.address, '密码模式 ' + (isRandom ? 'random' : 'manual') + '；一次性展示，库内不存明文');
      HC.state.dialog = null;
      HC.openDialog({ type: 'one-time-secret', title: '邮箱密码已重置 ' + m.address, desc: isRandom ? '随机 app password 仅显示一次；库内不存明文，不与账号密码同步。' : '手动指定的 app password 仅显示一次；写入 Stalwart 后不保留明文。', secrets: [{ label: '邮箱地址', value: m.address }, { label: '邮箱密码（仅显示一次）', value: isRandom ? 'mb-' + Math.random().toString(36).slice(2, 10) + '-' + Math.random().toString(36).slice(2, 6) : get('manual') || '(管理员手输)' }] });
      return;
    }
    if (kind === 'quick-apply') {
      const c = HC.empById(d.id) || HC.custById(d.id) || HC.CUSTOMERS[0];
      HC.closeDialog();
      HC.go('template-apply', { template: get('template') || 'tpl_customer_default', kind: 'subject', id: c.id });
      HC.state.apply.mode = get('mode') || 'replace';
      HC.render();
      return;
    }
    if (kind === 'settings-confirm') {
      const next = HC.state.settingsDraft.registerPolicy; const old = HC.state.settingsBase.registerPolicy;
      HC.state.settingsBase.registerPolicy = next;
      HC.addAudit('settings.register-policy.change', '外部注册策略', old + ' → ' + next + '；仅影响新访客');
      HC.closeDialog();
      HC.state.successMsg = '外部客户注册策略已更新（' + old + ' → ' + next + '），写审计；已注册客户不受影响。';
      HC.state.uiState = 'success';
      HC.render(); HC.toast('success', '注册策略已保存');
      return;
    }
  });

  /* ---------- 套用预览 / 确认 ---------- */
  HC.runApplyPreview = function () {
    const ap = HC.state.apply;
    const tpl = HC.TEMPLATE_BY_ID[ap.templateId] || HC.TEMPLATES[0];
    if (!ap.targets.length) {
      HC.toast('error', '请先选择至少一个套用目标');
      return;
    }
    const items = ap.targets.map(function (id) { return HC.computeDiff(tpl, ap.targetType, id, ap.mode); });
    ap.preview = { hash: 'pv_' + (tpl.id.replace(/^tpl_/, '').slice(0, 6)) + '_' + items.length + '_' + items.reduce(function (n, it) { return n + (it.added ? it.added.length : 0) + (it.removed ? it.removed.length : 0); }, 0), items: items, at: Date.now() };
    ap.stale = false; ap.result = null;
    HC.render();
  };
  HC.runApplyConfirm = function () {
    const ap = HC.state.apply;
    if (!ap.preview || ap.stale) return;
    const tpl = HC.TEMPLATE_BY_ID[ap.templateId] || HC.TEMPLATES[0];
    const applied = [];
    const skippedItems = [];
    ap.preview.items.forEach(function (it) {
      if (it.error) { skippedItems.push(it.label + '（不可套用）'); return; }
      const target = ap.targetType === 'org' ? HC.orgById(it.targetId) : (HC.empById(it.targetId) || HC.custById(it.targetId));
      if (!target) return;
      const fresh = HC.computeDiff(tpl, ap.targetType, it.targetId, it.mode);
      if (fresh.error || fresh.added.join() !== it.added.join() || fresh.removed.join() !== it.removed.join()) { skippedItems.push(it.label + '（diff 已变化）'); return; }
      if (ap.targetType === 'org') {
        const cur = (target.orgCaps || []).map(function (g) { return g.slug; });
        const next = ap.mode === 'append' ? cur.concat(it.added) : it.unchanged.concat(it.added);
        target.orgCaps = next.map(function (slug) { return { slug: slug, source: 'template', template: tpl.name, expiresAt: null }; });
      } else {
        const cur = (target.direct || []).slice();
        const next = ap.mode === 'append' ? cur.concat(it.added) : it.unchanged.concat(it.added);
        target.direct = next;
      }
      applied.push(it.label);
      HC.addAudit('permission-template.apply', (ap.targetType === 'org' ? '组织 ' : '主体 ') + it.label + '，模板 ' + tpl.name, 'mode=' + ap.mode + '，added ' + it.added.length + ' / removed ' + it.removed.length + ' / skipped ' + it.skipped.length + '；逐目标独立事务');
    });
    ap.result = '已写入 ' + applied.length + ' 个目标；' + (skippedItems.length ? '跳过 ' + skippedItems.length + ' 个（' + skippedItems.join('、') + '）；' : '') + '写 permission-template.apply 审计。';
    ap.preview = null;
    HC.state.successMsg = ap.result;
    HC.state.uiState = 'success';
    HC.render();
    HC.toast('success', '模板套用完成（' + applied.length + ' 个目标）');
  };

  /* ---------- 键盘 ---------- */
  document.addEventListener('keydown', function (ev) {
    const st = HC.state;
    if ((ev.metaKey || ev.ctrlKey) && ev.key.toLowerCase() === 'k') {
      ev.preventDefault();
      if (st.cmd.open) HC.closeCmd(); else HC.openCmd();
      return;
    }
    if (st.cmd.open) {
      const items = HC.cmdItems(st.cmd.q);
      if (ev.key === 'Escape') { ev.preventDefault(); HC.closeCmd(); return; }
      if (ev.key === 'ArrowDown') { ev.preventDefault(); st.cmd.index = Math.min(items.length - 1, st.cmd.index + 1); HC.renderCmd(); return; }
      if (ev.key === 'ArrowUp') { ev.preventDefault(); st.cmd.index = Math.max(0, st.cmd.index - 1); HC.renderCmd(); return; }
      if (ev.key === 'Enter') { ev.preventDefault(); HC.cmdRun(items[st.cmd.index]); return; }
      return;
    }
    if (ev.key === 'Escape') {
      if (st.menu) { HC.closeMenu(true); return; }
      if (st.navOpen) { st.navOpen = false; HC.render(); return; }
    }
    if (ev.key === 'Tab' && st.dialog) {
      const dlg = document.querySelector('#dialogLayer dialog');
      if (!dlg) return;
      const f = Array.prototype.filter.call(dlg.querySelectorAll('button, input, select, textarea, a[href]'), function (x) { return !x.disabled && x.offsetParent !== null; });
      if (!f.length) return;
      const first = f[0], last = f[f.length - 1];
      if (ev.shiftKey && document.activeElement === first) { ev.preventDefault(); last.focus(); }
      else if (!ev.shiftKey && document.activeElement === last) { ev.preventDefault(); first.focus(); }
    }
  });

  /* 点击外部关闭菜单 */
  document.addEventListener('mousedown', function (ev) {
    if (!HC.state.menu) return;
    if (ev.target.closest('.menu') || ev.target.closest('[data-action="open-menu"]')) return;
    HC.closeMenu();
  });
})();
