// FDE2E Hive web —— 路由表（react-router 8 createBrowserRouter；按 Host 分流两套入口）
//
// hive.fde2e.com（内部管理端）：员工管理 / 客户管理 / 企业管理 / 应用 / 权限模板 / 系统，
// 管理组路由 RequireAdmin（internal admin）；「应用」组自助页（交易/隧道/WebRTC/域名/工作邮箱）
// 页面内按能力门兜底，供任意 internal 账号按能力使用；未登录跳本地 /login（Hive 管理端品牌页，
// redirectTo=当前 hive URL）。`/` 按能力落到第一个可见导航条目（admin → /users）。
// account.fde2e.com（统一登录中心与用户端）：登录/注册/找回/改密/切换账号 + 扁平用户端导航
// （首页/订单/我的应用/账号信息/登录与安全/关联的应用/我的组织）；带 redirectTo 一律先走
// /authorize 授权确认页（只认用户点「允许」才签发 sso_code 回跳 hive），不再自动跳转；
// 不再保留 /pay、/tunnels、/webrtc、/domains、/mail、/tokens 等控制台路由（Alpha 零兼容：
// 未知路径落 NotFound；控制台页面统一在 hive 管理端）。
//
// 懒加载：非首屏页 React.lazy 分包。
import { Suspense, lazy } from "react";
import { Navigate, Outlet, createBrowserRouter } from "react-router";

import { AccountSecurityPage } from "@/routes/account-security-page";
import { AccountPage } from "@/routes/account-page";
import { AuthorizePage } from "@/routes/authorize-page";
import { AccountsHomePage } from "@/routes/accounts/accounts-home-page";
import { AppStoppedPage, MyAppsPage } from "@/routes/accounts/my-apps-page";
import { AccountOrdersPage } from "@/routes/accounts/orders-page";
import { AppShell } from "@/routes/app-shell";
import { ChangePasswordPage } from "@/routes/change-password-page";
import { CliAuthorizePage } from "@/routes/cli-authorize-page";
import { DashboardPage } from "@/routes/dashboard-page";
import { ExternalRedirect, HiveChangePasswordRedirect, HiveLegacyRedirect } from "@/routes/external-redirect";
import { HiveLoginPage } from "@/routes/hive-login-page";
import { HiveIndexRedirect } from "@/routes/hive-index-redirect";
import {
  FullPageLoading,
  NotFoundPage,
  RamAdminDenied,
  RedirectIfAuthenticated,
  RequireAdmin,
  RequireAuth,
} from "@/routes/guards";
import { ForgotPasswordPage } from "@/routes/forgot-password-page";
import { LoginPage } from "@/routes/login-page";
import { MyOrgsPage, OrgAppsPage, OrgInvitationsPage, OrgMembersPage, OrgSettingsPage } from "@/routes/orgs/orgs-pages";
import { OAuthConsentPage } from "@/routes/oauth-consent-page";
import { RegisterPage } from "@/routes/register-page";
import { SsoExchangeGate } from "@/routes/sso-exchange-gate";
import { TokenLoginGate } from "@/routes/token-login-gate";
import { SwitchAccountPage } from "@/routes/switch-account-page";
import { CapabilityDenied, CapabilityGate } from "@/lib/capability-gate";
import { accountsOrigin, currentEntry, resolveEntry, type Entry } from "@/lib/entry";
import { EntryProvider } from "@/lib/entry-context";
import { useMe } from "@/lib/hooks";
import { isAdminAccount } from "@/lib/scope";

const AdminAgentAttachmentsPage = lazy(() =>
  import("@/routes/admin/agent-attachments-page").then((module) => ({
    default: module.AdminAgentAttachmentsPage,
  })),
);
const AgentAttachmentsPage = lazy(() =>
  import("@/routes/agent-attachments-page").then((module) => ({
    default: module.AgentAttachmentsPage,
  })),
);
const AgentQuickAccessPage = lazy(() =>
  import("@/routes/agent-quick-access-page").then((module) => ({
    default: module.AgentQuickAccessPage,
  })),
);
const AdminAccountsPage = lazy(() =>
  import("@/routes/admin/accounts-page").then((module) => ({ default: module.AdminAccountsPage })),
);
const AdminMailboxesPage = lazy(() =>
  import("@/routes/admin/mailboxes-page").then((module) => ({
    default: module.AdminMailboxesPage,
  })),
);
const AdminInviteRegistrationsPage = lazy(() =>
  import("@/routes/admin/invite-registrations-page").then((module) => ({
    default: module.AdminInviteRegistrationsPage,
  })),
);
const AdminCapabilitiesPage = lazy(() =>
  import("@/routes/admin/capabilities-page").then((module) => ({
    default: module.AdminCapabilitiesPage,
  })),
);
const AdminSettingsPage = lazy(() =>
  import("@/routes/admin/settings-page").then((module) => ({ default: module.AdminSettingsPage })),
);
const AdminOIDCClientsPage = lazy(() =>
  import("@/routes/admin/oidc-clients-page").then((module) => ({
    default: module.OIDCClientsPage,
  })),
);
const AdminCustomersPage = lazy(() =>
  import("@/routes/admin/customers-page").then((module) => ({ default: module.AdminCustomersPage })),
);
const AdminOrgsPage = lazy(() =>
  import("@/routes/admin/orgs-page").then((module) => ({ default: module.AdminOrgsPage })),
);
const AdminOrgCreationRequestsPage = lazy(() =>
  import("@/routes/admin/org-creation-requests-page").then((module) => ({
    default: module.AdminOrgCreationRequestsPage,
  })),
);
const AdminOrgDetailPage = lazy(() =>
  import("@/routes/admin/org-detail-page").then((module) => ({
    default: module.AdminOrgDetailPage,
  })),
);
const AdminAppsPage = lazy(() =>
  import("@/routes/admin/apps-catalog-page").then((module) => ({ default: module.AdminAppsPage })),
);
const AdminAppsManagePage = lazy(() =>
  import("@/routes/admin/apps-manage-page").then((module) => ({
    default: module.AdminAppsManagePage,
  })),
);
const AdminCenterPage = lazy(() =>
  import("@/routes/admin/center-page").then((module) => ({ default: module.AdminCenterPage })),
);
const AdminPermissionTemplatesPage = lazy(() =>
  import("@/routes/admin/permission-templates-page").then((module) => ({
    default: module.AdminPermissionTemplatesPage,
  })),
);
const AuthorizedAppsPage = lazy(() =>
  import("@/routes/authorized-apps-page").then((module) => ({
    default: module.AuthorizedAppsPage,
  })),
);
const TunnelsPage = lazy(() =>
  import("@/routes/tunnels-page").then((module) => ({ default: module.TunnelsPage })),
);
const WebrtcPage = lazy(() =>
  import("@/routes/webrtc-page").then((module) => ({ default: module.WebrtcPage })),
);
const TokensPage = lazy(() =>
  import("@/routes/tokens-page").then((module) => ({ default: module.TokensPage })),
);
const AuditPage = lazy(() =>
  import("@/routes/audit-page").then((module) => ({ default: module.AuditPage })),
);
const MailPage = lazy(() =>
  import("@/routes/mail-page").then((module) => ({ default: module.MailPage })),
);
const MailSettingsPage = lazy(() =>
  import("@/routes/mail-settings-page").then((module) => ({
    default: module.MailSettingsPage,
  })),
);
const ContactPage = lazy(() =>
  import("@/routes/contact-page").then((module) => ({ default: module.ContactPage })),
);
const BugsinkApp = lazy(() =>
  import("@/routes/apps/bugsink-app").then((module) => ({ default: module.BugsinkApp })),
);
const SkillsApp = lazy(() =>
  import("@/routes/apps/skills-app").then((module) => ({ default: module.SkillsApp })),
);
const DiveApp = lazy(() =>
  import("@/routes/apps/dive-app").then((module) => ({ default: module.DiveApp })),
);
const ModelsApp = lazy(() =>
  import("@/routes/apps/models-app").then((module) => ({ default: module.ModelsApp })),
);
const TokenApiApp = lazy(() =>
  import("@/routes/apps/token-api-app").then((module) => ({ default: module.TokenApiApp })),
);
const ChatApp = lazy(() =>
  import("@/routes/apps/chat-app").then((module) => ({ default: module.ChatApp })),
);
const MagpieManagePage = lazy(() =>
  import("@/routes/apps/magpie-manage-page").then((module) => ({
    default: module.MagpieManagePage,
  })),
);
const SmsPage = lazy(() =>
  import("@/routes/sms-page").then((module) => ({ default: module.SmsPage })),
);
const DomainsPage = lazy(() =>
  import("@/routes/domains-page").then((module) => ({ default: module.DomainsPage })),
);
/* 交易模块（feat-hive-pay W2）：容器承接 `/pay/*`，入口能力门在容器内（pay:read 或 pay.app:*）。 */
const PayApp = lazy(() =>
  import("@/routes/pay/pay-app").then((module) => ({ default: module.PayApp })),
);
const AliyunRamPage = lazy(() =>
  import("@/routes/aliyun-ram-page").then((module) => ({ default: module.AliyunRamPage })),
);
const CloudPage = lazy(() =>
  import("@/routes/cloud-page").then((module) => ({ default: module.CloudPage })),
);
const PointsManagePage = lazy(() =>
  import("@/routes/apps/points-manage-page").then((module) => ({
    default: module.PointsManagePage,
  })),
);

function SuspensePage({ children }: { children: React.ReactNode }) {
  return <Suspense fallback={<FullPageLoading chrome={false} />}>{children}</Suspense>;
}

/** 管理组页面（仅 admin；非 admin 落「权限不足」就地态，归位到 FDE2E 账号）。 */
function AdminOnly({ children }: { children: React.ReactNode }) {
  return (
    <RequireAdmin variant="inline">
      <SuspensePage>{children}</SuspensePage>
    </RequireAdmin>
  );
}

/** 阿里云 RAM 专用仅管理员门（设计文案 + 前往短信服务）。 */
function RamAdminOnly({ children }: { children: React.ReactNode }) {
  return (
    <RequireAdmin variant="inline" denied={<RamAdminDenied />}>
      <SuspensePage>{children}</SuspensePage>
    </RequireAdmin>
  );
}

/** /agent-attachments：admin → 管理面；其他 internal → 受托人自助面。 */
function AgentAttachmentsRoute() {
  const me = useMe();
  const isAdmin = isAdminAccount(me.data?.account.role);
  return isAdmin ? <AdminAgentAttachmentsPage /> : <AgentAttachmentsPage />;
}

function LegacyRedirect({ to }: { to: string }) {
  return <Navigate to={to} replace />;
}

/** 旧管理台路径：admin 去 canonical 页；非 admin 一律回 `/`（由 HiveIndexRedirect 按能力落地，
    避免落进 AdminOnly 管理页得到权限不足态）。 */
function HiveLegacyAdminRedirect({ to }: { to: string }) {
  const me = useMe();
  const isAdmin = isAdminAccount(me.data?.account.role);
  return <Navigate to={isAdmin ? to : "/"} replace />;
}

const HIVE_ADMIN_LEGACY: Array<{ path: string; to?: string }> = [
  { path: "/admin", to: "/users" },
  { path: "/admin/accounts", to: "/users" },
  { path: "/admin/subaccounts", to: "/orgs" },
  { path: "/subaccounts", to: "/orgs" },
  { path: "/admin/mailboxes", to: "/mailboxes" },
  { path: "/admin/capabilities", to: "/capabilities" },
  { path: "/admin/oauth-clients", to: "/oauth-clients" },
  { path: "/admin/settings", to: "/settings" },
  { path: "/admin/domains", to: "/domains" },
  { path: "/admin/tunnels", to: "/tunnels?mode=tunnel" },
];

/** hive 入口：注册/找回/授权页折叠到 accounts 域（整页替换）；/login 为本地品牌登录页。 */
function hiveAuthRoutes() {
  return [
    { path: "/register", element: <HiveLegacyRedirect /> },
    { path: "/forgot-password", element: <HiveLegacyRedirect /> },
    { path: "/oauth/authorize/consent", element: <HiveLegacyRedirect /> },
    { path: "/cli/authorize", element: <HiveLegacyRedirect /> },
  ];
}

function hiveRoutes() {
  return [
    {
      path: "/",
      element: (
        <SsoExchangeGate>
          <RequireAuth>
            <AppShell />
          </RequireAuth>
        </SsoExchangeGate>
      ),
      children: [
        /* admin → /users；非 admin internal 员工 → 第一个能力门通过的自助条目；无条目给权限态。 */
        { index: true, element: <HiveIndexRedirect /> },
        { path: "users", element: <AdminOnly><AdminAccountsPage /></AdminOnly> },
        { path: "capabilities", element: <AdminOnly><AdminCapabilitiesPage /></AdminOnly> },
        { path: "mailboxes", element: <AdminOnly><AdminMailboxesPage /></AdminOnly> },
        {
          path: "invite-registrations",
          element: <AdminOnly><AdminInviteRegistrationsPage /></AdminOnly>,
        },
        /* AI 员工挂靠：共用一个路由；内部管理员看到管理面，其他 internal 账号看到受托人自助面。 */
        {
          path: "agent-attachments",
          element: (
            <SuspensePage>
              <AgentAttachmentsRoute />
            </SuspensePage>
          ),
        },
        /* AI 员工直达：挂靠关系门（非 AdminOnly；侧栏按 hasAgentAttachments 显隐，页面自管 403）。 */
        {
          path: "agent-quick-access",
          element: (
            <SuspensePage>
              <AgentQuickAccessPage />
            </SuspensePage>
          ),
        },
        { path: "customers", element: <AdminOnly><AdminCustomersPage /></AdminOnly> },
        { path: "orgs", element: <AdminOnly><AdminOrgsPage /></AdminOnly> },
        { path: "orgs/:id", element: <AdminOnly><AdminOrgDetailPage /></AdminOnly> },
        {
          path: "org-requests",
          element: <AdminOnly><AdminOrgCreationRequestsPage /></AdminOnly>,
        },
        { path: "apps", element: <AdminOnly><AdminAppsPage /></AdminOnly> },
        { path: "apps/manage", element: <AdminOnly><AdminAppsManagePage /></AdminOnly> },
        { path: "apps/center", element: <AdminOnly><AdminCenterPage /></AdminOnly> },
        {
          path: "permission-templates",
          element: <AdminOnly><AdminPermissionTemplatesPage /></AdminOnly>,
        },
        /* 应用组：能力可见性在导航层，页面内另有 CapabilityGate 兜底直接 URL 访问。 */
        { path: "apps/bugsink/*", element: <SuspensePage><BugsinkApp /></SuspensePage> },
        { path: "apps/skills/*", element: <SuspensePage><SkillsApp /></SuspensePage> },
        {
          path: "apps/dive/*",
          element: (
            <SuspensePage>
              <CapabilityGate
                need="dive:read"
                pendingFallback={<FullPageLoading chrome={false} />}
                fallback={
                  <CapabilityDenied
                    need="dive:read"
                    title="无法查看 Dive 远程配置"
                    description="查看 Dive 远程配置需要「查看 Dive 配置」能力；请联系管理员为你的账号开通。"
                  />
                }
              >
                <DiveApp />
              </CapabilityGate>
            </SuspensePage>
          ),
        },
        {
          path: "apps/models/*",
          element: (
            <SuspensePage>
              <CapabilityGate
                need="models:read"
                pendingFallback={<FullPageLoading chrome={false} />}
                fallback={
                  <CapabilityDenied
                    need="models:read"
                    title="无法查看模型管理"
                    description="查看模型管理需要「查看模型配置」能力；请联系管理员为你的账号开通。"
                  />
                }
              >
                <ModelsApp />
              </CapabilityGate>
            </SuspensePage>
          ),
        },
        {
          path: "apps/token-api/*",
          element: (
            <SuspensePage>
              <CapabilityGate
                need="tokenapi:read"
                pendingFallback={<FullPageLoading chrome={false} />}
                fallback={
                  <CapabilityDenied
                    need="tokenapi:read"
                    title="无法查看 Token API"
                    description="查看 Token API 需要「查看 Token API」能力；请联系管理员为你的账号开通。"
                  />
                }
              >
                <TokenApiApp />
              </CapabilityGate>
            </SuspensePage>
          ),
        },
        {
          path: "sms",
          // SmsPage owns its capability gate (page header + denied state), keeping
          // the forbidden screenshot consistent with loading/empty/error/success.
          element: (
            <SuspensePage>
              <SmsPage />
            </SuspensePage>
          ),
        },
        {
          path: "domains",
          // DomainsPage owns its capability gate (page header + denied state), matching /sms.
          element: (
            <SuspensePage>
              <DomainsPage />
            </SuspensePage>
          ),
        },
        {
          path: "aliyun-ram",
          element: (
            <RamAdminOnly>
              <AliyunRamPage />
            </RamAdminOnly>
          ),
        },
        {
          /* 云资源（UCloud V1）：仅 admin；页面内再按 cloud:read / cloud:operate 能力门判定。 */
          path: "cloud",
          element: (
            <AdminOnly>
              <CloudPage />
            </AdminOnly>
          ),
        },
        { path: "apps/chat/*", element: <AdminOnly><ChatApp /></AdminOnly> },
        { path: "apps/magpie/*", element: <AdminOnly><MagpieManagePage /></AdminOnly> },
        {
          path: "apps/points/*",
          element: (
            <AdminOnly>
              <SuspensePage>
                <PointsManagePage />
              </SuspensePage>
            </AdminOnly>
          ),
        },
        /* 交易：入口能力门（pay:read 或分配派生的 pay.app:*）与全部子路由由 PayApp 容器承接，
           页面内动作再按 pay:operate/secrets/reconcile/admin 与分配角色控制。 */
        { path: "pay/*", element: <SuspensePage><PayApp /></SuspensePage> },
        {
          path: "contact",
          element: (
            <SuspensePage>
              <CapabilityGate
                need="contact:read"
                pendingFallback={<FullPageLoading chrome={false} />}
                fallback={
                  <CapabilityDenied
                    need="contact:read"
                    title="无法查看联系线索"
                    description="查看联系线索需要「查看联系线索」能力；请联系管理员为你的账号开通。"
                  />
                }
              >
                <ContactPage />
              </CapabilityGate>
            </SuspensePage>
          ),
        },
        { path: "mail", element: <SuspensePage><MailPage /></SuspensePage> },
        { path: "mail/settings", element: <SuspensePage><MailSettingsPage /></SuspensePage> },
        { path: "tunnels", element: <SuspensePage><CapabilityGate need="tunnels:read" pendingFallback={<FullPageLoading chrome={false} />} fallback={<CapabilityDenied need="tunnels:read" title="无法查看隧道" description="查看隧道需要「查看隧道」能力；请联系管理员为你的账号开通。" />}><TunnelsPage /></CapabilityGate></SuspensePage> },
        { path: "webrtc", element: <SuspensePage><CapabilityGate need="webrtc:read" pendingFallback={<FullPageLoading chrome={false} />} fallback={<CapabilityDenied need="webrtc:read" title="无法查看 WebRTC" description="查看 WebRTC 需要「查看音视频」能力；请联系管理员为你的账号开通。" />}><WebrtcPage /></CapabilityGate></SuspensePage> },
        { path: "tokens", element: <SuspensePage><CapabilityGate need="tokens:read" pendingFallback={<FullPageLoading chrome={false} />} fallback={<CapabilityDenied need="tokens:read" title="无法查看访问令牌" description="查看访问令牌需要「读取 API 令牌」能力；请联系管理员为你的账号开通。" />}><TokensPage /></CapabilityGate></SuspensePage> },
        { path: "audit", element: <AdminOnly><AuditPage /></AdminOnly> },
        { path: "oauth-clients", element: <AdminOnly><AdminOIDCClientsPage /></AdminOnly> },
        { path: "settings", element: <AdminOnly><AdminSettingsPage /></AdminOnly> },
        {
          /* 用户端账户页不在 hive 域：整页替换到 accounts 域。 */
          path: "account/*",
          element: <ExternalRedirect target={`${accountsOrigin()}/account`} />,
        },
      ],
    },
    ...HIVE_ADMIN_LEGACY.map((rule) => ({
      path: rule.path,
      element: <HiveLegacyAdminRedirect to={rule.to ?? "/users"} />,
    })),
    { path: "/login", element: <HiveLoginPage /> },
    ...hiveAuthRoutes(),
    {
      path: "/change-password",
      element: <HiveChangePasswordRedirect />,
    },
    { path: "*", element: <NotFoundPage /> },
  ];
}

function accountsRoutes() {
  /* 用户端（accounts）只保留消费级自助面：首页 / 我的应用 / 账号信息 / 登录与安全 /
     关联的应用 / 我的组织 + external 的 Token API（`/apps/token-api/*`）与停止服务状态页。
     原控制台页面（/pay、/tunnels、/webrtc、/domains、/mail、/mail/settings、/tokens）统一移到
     hive 管理端按能力承载；Alpha 零兼容，旧链接落 `*` NotFound（不保留兼容重定向）。 */
  const shell = (
    <RequireAuth>
      <AppShell />
    </RequireAuth>
  );
  return [
    {
      path: "/",
      element: shell,
      children: [
        { index: true, element: <AccountsHomePage /> },
        { path: "orders", element: <AccountOrdersPage /> },
        { path: "account", element: <AccountPage /> },
        { path: "account/security", element: <AccountSecurityPage /> },
        { path: "switch-account", element: <SwitchAccountPage /> },
        {
          path: "account/authorized-apps",
          element: <SuspensePage><AuthorizedAppsPage /></SuspensePage>,
        },
        { path: "apps", element: <MyAppsPage /> },
        {
          path: "apps/token-api/*",
          element: (
            <SuspensePage>
              <CapabilityGate
                need="tokenapi:read"
                pendingFallback={<FullPageLoading chrome={false} />}
                fallback={
                  <CapabilityDenied
                    need="tokenapi:read"
                    title="无法查看 Token API"
                    description="查看 Token API 需要「查看 Token API」能力；请联系管理员为你的账号开通。"
                  />
                }
              >
                <TokenApiApp />
              </CapabilityGate>
            </SuspensePage>
          ),
        },
        { path: "apps/:key/stopped", element: <AppStoppedPage /> },
        { path: "orgs", element: <MyOrgsPage /> },
        { path: "orgs/:id", element: <OrgMembersPage /> },
        { path: "orgs/:id/invitations", element: <OrgInvitationsPage /> },
        { path: "orgs/:id/apps", element: <OrgAppsPage /> },
        { path: "orgs/:id/settings", element: <OrgSettingsPage /> },
      ],
    },
    {
      /* 改密页自带独立品牌壳（不挂 AppShell）。 */
      path: "/change-password",
      element: (
        <RequireAuth>
          <ChangePasswordPage />
        </RequireAuth>
      ),
    },
    {
      /* 授权确认页（FDE2E 应用＝hive 的刚性授权）：独立居中布局，不挂 AppShell。 */
      path: "/authorize",
      element: (
        <RequireAuth>
          <AuthorizePage />
        </RequireAuth>
      ),
    },
    {
      path: "/oauth/authorize/consent",
      element: (
        <RequireAuth>
          <OAuthConsentPage />
        </RequireAuth>
      ),
    },
    {
      path: "/cli/authorize",
      element: (
        <RequireAuth>
          <CliAuthorizePage />
        </RequireAuth>
      ),
    },
    {
      path: "/register",
      element: (
        <RedirectIfAuthenticated>
          <RegisterPage />
        </RedirectIfAuthenticated>
      ),
    },
    {
      path: "/login",
      element: (
        <RedirectIfAuthenticated>
          <LoginPage />
        </RedirectIfAuthenticated>
      ),
    },
    {
      path: "/forgot-password",
      element: (
        <RedirectIfAuthenticated>
          <ForgotPasswordPage />
        </RedirectIfAuthenticated>
      ),
    },
    { path: "/admin", element: <LegacyRedirect to="/account" /> },
    { path: "/admin/*", element: <LegacyRedirect to="/account" /> },
    { path: "/subaccounts", element: <LegacyRedirect to="/orgs" /> },
    { path: "/users", element: <LegacyRedirect to="/account" /> },
    { path: "*", element: <NotFoundPage /> },
  ];
}

/** 按入口构建路由表（`EntryProvider` 包裹，守卫/壳层读取同一入口）。 */
export function buildRoutes(entry: Entry) {
  const routes = entry === "accounts" ? accountsRoutes() : hiveRoutes();
  return [
    {
      path: "/",
      element: (
        <EntryProvider entry={entry}>
          <TokenLoginGate>
            <EntryOutlet />
          </TokenLoginGate>
        </EntryProvider>
      ),
      children: routes,
    },
  ];
}

/** EntryProvider 下的路由出口。 */
function EntryOutlet() {
  return <Outlet />;
}

/** 不入壳、供测试与覆盖检查引用的页面导出。 */
export const ROUTE_PAGES = { DashboardPage };

/** 创建一个入口的 router（测试可用 buildAppRouter）。 */
export function createAppRouter(entry: Entry = currentEntry()) {
  return createBrowserRouter(buildRoutes(entry));
}

export const router = createAppRouter();

export { resolveEntry, currentEntry, DashboardPage };
