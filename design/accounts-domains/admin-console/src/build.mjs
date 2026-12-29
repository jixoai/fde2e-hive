#!/usr/bin/env node
/* 组装自包含 console.html：读取 design/accounts-domains/admin-console/src/* 全部内联。
 * 设计物构建脚本（非生产）。产物为单文件，file:// 可直接打开。
 */
import { readFileSync, writeFileSync, existsSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const root = join(here, '..');
const src = (f) => readFileSync(join(root, 'src', f), 'utf8');

const cssOrder = ['tokens.css', 'base.css', 'console.css'];
const jsOrder = ['icons.js', 'data.js', 'core.js', 'pages-staff.js', 'pages-customers.js', 'pages-orgs.js', 'pages-apps.js', 'pages-templates.js', 'pages-system.js', 'dialogs.js', 'actions.js', 'boot.js'];

const css = cssOrder.filter((f) => existsSync(join(root, 'src', f))).map((f) => `/* ---- ${f} ---- */\n` + src(f)).join('\n');
const js = jsOrder.filter((f) => existsSync(join(root, 'src', f))).map((f) => `/* ===== ${f} ===== */\n` + src(f)).join('\n;\n');

const demoBar = `<!-- 设计原型演示栏（演示数据；生产环境没有此条） -->
<details class="demo" id="demoBar" open>
  <summary class="demo-summary">
    <span class="ico" aria-hidden="true">${'<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="m12 3-1.9 5.8a2 2 0 0 1-1.3 1.3L3 12l5.8 1.9a2 2 0 0 1 1.3 1.3L12 21l1.9-5.8a2 2 0 0 1 1.3-1.3L21 12l-5.8-1.9a2 2 0 0 1-1.3-1.3Z"/><path d="M5 3v4"/><path d="M3 5h4"/><path d="M19 17v4"/><path d="M17 19h4"/></svg>'}</span>
    <span class="demo-tag">设计原型（演示数据）</span>
    <span class="demo-current" id="demoCurrent"></span>
    <svg class="demo-caret" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg>
  </summary>
  <div class="demo-panel" role="group" aria-label="演示控件">
    <label class="demo-field"><span>页面</span>
      <span class="select-wrap"><select class="select" id="ctlPage" aria-label="演示页面">
        <optgroup label="员工管理">
          <option value="users">员工列表</option>
          <option value="capabilities">能力分配</option>
          <option value="mailboxes">邮箱管理</option>
          <option value="invite-registrations">邀请注册</option>
        </optgroup>
        <optgroup label="客户管理">
          <option value="customers">客户列表</option>
          <option value="customer-detail">客户详情</option>
        </optgroup>
        <optgroup label="企业管理">
          <option value="orgs">组织列表</option>
          <option value="org-requests">创建申请审核</option>
          <option value="org-detail">组织详情（成员与席位）</option>
        </optgroup>
        <optgroup label="应用">
          <option value="apps">应用目录</option>
        </optgroup>
        <optgroup label="权限模板">
          <option value="permission-templates">权限模板列表</option>
          <option value="template-edit">创建 / 编辑模板</option>
          <option value="template-apply">套用模板（差异预览）</option>
          <option value="template-dry-run">批量 dry-run</option>
        </optgroup>
        <optgroup label="系统">
          <option value="settings">系统设置</option>
          <option value="audit">审计日志</option>
        </optgroup>
        <optgroup label="设计证据">
          <option value="states">五态与状态矩阵</option>
        </optgroup>
      </select><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></span>
    </label>
    <label class="demo-field"><span>五态（页面内状态）</span>
      <span class="select-wrap"><select class="select" id="ctlState" aria-label="演示五态">
        <option value="default">默认（有数据）</option>
        <option value="loading">加载中</option>
        <option value="empty">空</option>
        <option value="error">错误</option>
        <option value="forbidden">权限不足</option>
        <option value="success">成功回执</option>
      </select><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></span>
    </label>
    <label class="demo-field"><span>主题</span>
      <span class="select-wrap"><select class="select" id="ctlTheme" aria-label="演示主题">
        <option value="dark">暗色（原态）</option>
        <option value="light">亮色（日光）</option>
      </select><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></span>
    </label>
    <label class="demo-field"><span>弹层场景（dialog）</span>
      <span class="select-wrap"><select class="select" id="ctlScene" aria-label="演示弹层场景">
        <option value="">无弹层</option>
        <optgroup label="员工管理">
          <option value="employee-create:human">创建人类员工</option>
          <option value="employee-create:agent">创建 AI 员工</option>
          <option value="employee-role">更改角色</option>
          <option value="employee-reset">重置凭证（一次性初始密码）</option>
          <option value="employee-toggle">禁用 / 解禁确认</option>
        </optgroup>
        <optgroup label="客户管理">
          <option value="lead-convert">线索转客户</option>
          <option value="customer-toggle">禁用 / 解禁客户</option>
        </optgroup>
        <optgroup label="企业管理">
          <option value="org-request-approve:oreq_1">批准创建组织申请</option>
          <option value="org-request-reject:oreq_1">拒绝创建组织申请</option>
          <option value="org-role">更改组织角色</option>
          <option value="org-owner-transfer">转移所有者</option>
          <option value="org-member-remove">移出组织成员</option>
          <option value="org-invite-create">创建组织邀请</option>
          <option value="org-suspend">停用组织</option>
          <option value="org-apply-template">组织套用模板（差异预览）</option>
        </optgroup>
        <optgroup label="应用">
          <option value="app-state:apps">切换应用发布状态</option>
          <option value="app-state:apps-beta">切换为尝鲜名单（名单维护）</option>
          <option value="app-state:apps-off">停止服务确认（影响说明）</option>
        </optgroup>
        <optgroup label="权限模板">
          <option value="template-apply">套用模板差异预览</option>
          <option value="template-delete">删除模板（被引用拦截）</option>
        </optgroup>
      </select><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></span>
    </label>
    <p class="demo-note">本页为设计原型：所有员工、客户、组织、应用与操作记录均为演示数据；本栏仅用于评审信息架构、五态、390/1440 与明暗主题，生产环境不存在此栏。生产实现使用 shadcn 官方件 + solid-glass 语义令牌。</p>
  </div>
</details>`;

const html = `<!doctype html>
<html lang="zh-CN" data-zcode-design class="dark">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Hive 管理端 · 账号/组织/应用体系（设计原型）</title>
<meta name="color-scheme" content="dark light">
<style id="hive-admin-tokens">
${css}
</style>
</head>
<body>
${demoBar}
<div id="appRoot"></div>
<div class="toasts" id="toastRegion" role="status" aria-live="polite" aria-atomic="false"></div>
<div id="menuLayer"></div>
<div id="dialogLayer"></div>
<div id="cmdLayer"></div>
<script>
${js}
</script>
</body>
</html>
`;

writeFileSync(join(root, 'console.html'), html);
console.log('built console.html', (html.length / 1024).toFixed(1) + ' KB');
