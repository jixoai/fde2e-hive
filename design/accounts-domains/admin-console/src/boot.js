/* Hive 管理端设计原型 —— 启动：深链、演示栏、主题、初始化渲染 */
(function () {
  'use strict';
  const HC = window.HC;
  const s = HC.state;

  /* ---------- 对话框参数工厂（由 data-dialog 属性构造 state.dialog） ---------- */
  HC.makeDialog = function (el) {
    const type = el.getAttribute('data-dialog');
    const d = { type: type };
    const org = el.getAttribute('data-org');
    const id = el.getAttribute('data-id');
    if (org) d.org = org;
    if (id) d.id = id;
    if (type === 'employee-create') d.kind = el.getAttribute('data-kind') || 'human';
    if (type === 'app-state') {
      d.app = el.getAttribute('data-app');
      if (el.getAttribute('data-target')) d.target = el.getAttribute('data-target');
    }
    if (type === 'org-apply-template') { d.tpl = 'tpl_enterprise_seat'; d.mode = 'replace'; }
    return d;
  };

  /* ---------- 深链参数：?page=&state=&theme=&tab=&id=&org=&dialog=&app= ---------- */
  (function initFromURL() {
    let q = {};
    try {
      const sp = new URLSearchParams(window.location.search);
      sp.forEach(function (v, k) { q[k] = v; });
      if (window.location.hash && window.location.hash.length > 1) {
        new URLSearchParams(window.location.hash.slice(1)).forEach(function (v, k) { q[k] = v; });
      }
    } catch (e) { q = {}; }
    if (q.page && HC.PAGE_LABELS[q.page]) s.page = q.page;
    if (q.state && ['default', 'loading', 'empty', 'error', 'forbidden', 'success'].indexOf(q.state) >= 0) s.uiState = q.state;
    if (q.theme === 'dark' || q.theme === 'light') s.theme = q.theme;
    if (q.tab) { s.tab = q.tab; if (s.page === 'customers') s.filters.custTab = q.tab; }
    if (q.org && HC.orgById(q.org)) s.orgId = q.org;
    if (q.id) {
      if (s.page === 'org-detail') s.orgId = q.id;
      if (s.page === 'customer-detail') s.customerId = q.id;
      if (s.page === 'template-edit') s.editDraft = HC.buildEditDraft(q.id);
    }
    if (q.capsSubject) s.capsSubject = q.capsSubject;
    if (q.tpl && HC.TEMPLATE_BY_ID[q.tpl]) s.apply.templateId = q.tpl;
    if (q.dryRun === '1') { s.page = 'template-dry-run'; if (q.tpl) s.dryRun.templateId = q.tpl; }
    if (q.targetType === 'org') s.apply.targetType = 'org';
    if (q.targets) s.apply.targets = q.targets.split(',').filter(function (t) { return t; });
    if (q.mode === 'append') s.apply.mode = 'append';
    if (q.ui === 'success') { s.uiState = 'success'; s.successMsg = q.msg || '操作已保存并写入审计。'; }
    if (q.dialog) {
      const parts = q.dialog.split(':');
      const type = parts[0];
      const d = { type: type };
      if (type === 'employee-create') d.kind = parts[1] || 'human';
      if (type === 'employee-role' || type === 'employee-reset' || type === 'employee-toggle') d.id = parts[1] || 'acc_1003';
      if (type === 'lead-convert') d.id = parts[1] || 'lead_3001';
      if (type === 'customer-toggle') d.id = parts[1] || 'acc_2006';
      if (type.indexOf('org-') === 0) d.org = parts[1] || 'org-ys';
      if (type === 'org-role' || type === 'org-owner-transfer' || type === 'org-member-remove') d.id = parts[2] || 'acc_2002';
      if (type === 'org-invite-revoke') d.id = parts[2] || 'inv_ys_1';
      if (type === 'org-request-approve' || type === 'org-request-reject') d.id = parts[1] || 'oreq_1';
      if (type === 'org-apply-template') { d.tpl = 'tpl_enterprise_seat'; d.mode = 'replace'; }
      if (type === 'app-state') { d.app = parts[1] || 'dive'; d.target = parts[2] || 'beta'; }
      if (type === 'template-delete') d.id = parts[1] || 'tpl_customer_default';
      if (type === 'one-time-secret') {
        d.title = '员工已创建 柳岩';
        d.desc = '初始凭证仅显示一次；首次登录强制改密。';
        d.secrets = [{ label: '用户名', value: 'liuyan' }, { label: '一次性初始密码（仅显示一次）', value: 'Hv-7K2M-9Q4X-A3DP' }];
      }
      s.dialog = d;
    }
    if (s.page === 'apps' && q.app) s.filters.app = q.app;
  })();

  if (s.theme !== 'dark' && s.theme !== 'light') {
    s.theme = (window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches) ? 'light' : 'dark';
  }
  if (s.page === 'template-apply' && !s.apply.preview && s.apply.targets.length) {
    HC.runApplyPreview();
    if (s.uiState === 'success') { s.uiState = 'default'; }
  }

  const demoBarEl = document.getElementById('demoBar');
  if (demoBarEl && window.innerWidth < 768) demoBarEl.removeAttribute('open');
  function syncDemoHeight() {
    if (!demoBarEl) return;
    document.body.classList.toggle('demo-open', demoBarEl.hasAttribute('open'));
    if (demoBarEl.hasAttribute('open')) document.body.style.setProperty('--demo-height', demoBarEl.offsetHeight + 'px');
    else document.body.style.removeProperty('--demo-height');
  }
  if (demoBarEl) {
    demoBarEl.addEventListener('toggle', syncDemoHeight);
    syncDemoHeight();
  }

  HC.render();
  if (s.dialog) HC.renderDialog();
})();
