// FDE2E Hive web —— 路由表（react-router 8 createBrowserRouter）
//
// **扁平 canonical 表**（spec console-ux「作用域切换器与真源唯一」/ design §2.2）：
// 每个对象概念只有一个 canonical 路径，数据随顶栏作用域切换器变化；**不再**为同一
// 概念维护「用户页 + 管理页」两套注册（旧 `/admin/*` 一律收敛）。
//
// 公共页（/login、/register）与强改密页（/change-password）走各自独立品牌壳；
// 其余全部登录页共用 `AppShell` 一套壳。管理组页面用 `RequireAdmin` 逐路由包裹。
//
// 懒加载：非首屏页 `React.lazy` 分包（首屏不含管理台/列表页代码）。
import { Suspense, lazy } from "react";
import { Navigate, createBrowserRouter } from "react-router";

import { AccountPage } from "@/routes/account-page";
import { AppShell } from "@/routes/app-shell";
import { ChangePasswordPage } from "@/routes/change-password-page";
import { CliAuthorizePage } from "@/routes/cli-authorize-page";
import { DashboardPage } from "@/routes/dashboard-page";
import {
  FullPageLoading,
  NotFoundPage,
  RedirectIfAuthenticated,
  RequireAdmin,
  RequireAuth,
} from "@/routes/guards";
import { ForgotPasswordPage } from "@/routes/forgot-password-page";
import { LoginPage } from "@/routes/login-page";
import { OAuthConsentPage } from "@/routes/oauth-consent-page";
import { RegisterPage } from "@/routes/register-page";
import { CapabilityDenied, CapabilityGate } from "@/lib/capability-gate";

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
const AuthorizedAppsPage = lazy(() =>
  import("@/routes/authorized-apps-page").then((module) => ({
    default: module.AuthorizedAppsPage,
  })),
);
const TunnelsPage = lazy(() =>
  import("@/routes/tunnels-page").then((module) => ({ default: module.TunnelsPage })),
);
const SubAccountsPage = lazy(() =>
  import("@/routes/admin/subaccounts-page").then((module) => ({
    default: module.SubAccountsPage,
  })),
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
/* 联系线索（contact-hub）：非 admin 也可经能力分配进入，故用 CapabilityGate 而非 RequireAdmin。 */
const ContactPage = lazy(() =>
  import("@/routes/contact-page").then((module) => ({ default: module.ContactPage })),
);
/* 应用组（hive-app-integrations）：容器只做壳与能力门，子路由由容器内部承接（`apps/*` 通配）。 */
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
const AliyunRamPage = lazy(() =>
  import("@/routes/aliyun-ram-page").then((module) => ({ default: module.AliyunRamPage })),
);
const PointsManagePage = lazy(() =>
  import("@/routes/apps/points-manage-page").then((module) => ({
    default: module.PointsManagePage,
  })),
);
const DomainsPage = lazy(() =>
  import("@/routes/domains-page").then((module) => ({ default: module.DomainsPage })),
);
);

function SuspensePage({ children }: { children: React.ReactNode }) {
  return <Suspense fallback={<FullPageLoading chrome={false} />}>{children}</Suspense>;
}

/** 管理组页面（仅 admin；非 admin 落「权限不足」就地态）。
 *  就地嵌在 AppShell 内容区 → RequireAdmin 传 inline（不重复品牌头）。 */
function AdminOnly({ children }: { children: React.ReactNode }) {
  return (
    <RequireAdmin variant="inline">
      <SuspensePage>{children}</SuspensePage>
    </RequireAdmin>
  );
}

export const router = createBrowserRouter([
  {
    path: "/",
    element: (
      <RequireAuth>
        <AppShell />
      </RequireAuth>
    ),
    children: [
      { index: true, element: <DashboardPage /> },
      { path: "tunnels", element: (<SuspensePage><CapabilityGate need="tunnels:read" pendingFallback={<FullPageLoading chrome={false} />} fallback={<CapabilityDenied need="tunnels:read" title="无法查看隧道" description="查看隧道需要「查看隧道」能力；请联系管理员为你的账号开通。" />}><TunnelsPage /></CapabilityGate></SuspensePage>) },
      { path: "webrtc", element: (<SuspensePage><CapabilityGate need="webrtc:read" pendingFallback={<FullPageLoading chrome={false} />} fallback={<CapabilityDenied need="webrtc:read" title="无法查看 WebRTC" description="查看 WebRTC 需要「查看音视频」能力；请联系管理员为你的账号开通。" />}><WebrtcPage /></CapabilityGate></SuspensePage>) },
      /* 应用组：能力可见性在导航层（admin 直通 / can(capability)），页面内另有 CapabilityGate
         兜底直接 URL 访问；`*` 通配交容器内部分工子路由，router 路径不再细分。 */
      { path: "apps/bugsink/*", element: <SuspensePage><BugsinkApp /></SuspensePage> },
      { path: "apps/skills/*", element: <SuspensePage><SkillsApp /></SuspensePage> },
      { path: "apps/dive/*", element: (<SuspensePage><CapabilityGate need="dive:read" pendingFallback={<FullPageLoading chrome={false} />} fallback={<CapabilityDenied need="dive:read" title="无法查看 Dive 远程配置" description="查看 Dive 远程配置需要「查看 Dive 配置」能力；请联系管理员为你的账号开通。" />}><DiveApp /></CapabilityGate></SuspensePage>) },
      { path: "apps/models/*", element: (<SuspensePage><CapabilityGate need="models:read" pendingFallback={<FullPageLoading chrome={false} />} fallback={<CapabilityDenied need="models:read" title="无法查看模型管理" description="查看模型管理需要「查看模型配置」能力；请联系管理员为你的账号开通。" />}><ModelsApp /></CapabilityGate></SuspensePage>) },
      { path: "apps/token-api/*", element: (<SuspensePage><CapabilityGate need="tokenapi:read" pendingFallback={<FullPageLoading chrome={false} />} fallback={<CapabilityDenied need="tokenapi:read" title="无法查看 Token API" description="查看 Token API 需要「查看 Token API」能力；请联系管理员为你的账号开通。" />}><TokenApiApp /></CapabilityGate></SuspensePage>) },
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
          <AdminOnly>
            <SuspensePage>
              <AliyunRamPage />
            </SuspensePage>
          </AdminOnly>
        ),
      },
      { path: "apps/chat/*", element: <AdminOnly><SuspensePage><ChatApp /></SuspensePage></AdminOnly> },
      {
        path: "apps/magpie/*",
        element: (
          <AdminOnly>
            <SuspensePage>
              <MagpieManagePage />
            </SuspensePage>
          </AdminOnly>
        ),
      },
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
      { path: "subaccounts", element: <SuspensePage><SubAccountsPage /></SuspensePage> },
      { path: "mail", element: <SuspensePage><MailPage /></SuspensePage> },
      {
        path: "mail/settings",
        element: (
          <SuspensePage>
            <MailSettingsPage />
          </SuspensePage>
        ),
      },
      // API 令牌可签发覆盖全部能力的机器凭据，属管理面（spec app-integrations）。
      { path: "tokens", element: <AdminOnly><SuspensePage><TokensPage /></SuspensePage></AdminOnly> },
      // 审计是跨应用治理事实，属管理面（spec app-integrations）。
      { path: "audit", element: <AdminOnly><SuspensePage><AuditPage /></SuspensePage></AdminOnly> },
      { path: "account", element: <AccountPage /> },
      {
        path: "account/authorized-apps",
        element: (
          <SuspensePage>
            <AuthorizedAppsPage />
          </SuspensePage>
        ),
      },
      { path: "users", element: <AdminOnly><AdminAccountsPage /></AdminOnly> },
      { path: "mailboxes", element: <AdminOnly><AdminMailboxesPage /></AdminOnly> },
      {
        path: "invite-registrations",
        element: <AdminOnly><AdminInviteRegistrationsPage /></AdminOnly>,
      },
      { path: "capabilities", element: <AdminOnly><AdminCapabilitiesPage /></AdminOnly> },
      { path: "oauth-clients", element: <AdminOnly><AdminOIDCClientsPage /></AdminOnly> },
      { path: "settings", element: <AdminOnly><AdminSettingsPage /></AdminOnly> },
    ],
  },
  /* 旧管理台路径收敛（服务端 308 见 deploy/hive/nginx/hive.fde2e.com.conf；
     这里是 SPA 内直访的兜底重定向，保持旧链接可达）。 */
  { path: "/admin", element: <Navigate to="/users" replace /> },
  { path: "/admin/accounts", element: <Navigate to="/users" replace /> },
  /* 域名管理独立成页（feat-hive-domain-dns）；旧管理台路径收敛到 /domains。 */
  { path: "/admin/domains", element: <Navigate to="/domains" replace /> },
  { path: "/admin/tunnels", element: <Navigate to="/tunnels?mode=tunnel" replace /> },
  { path: "/admin/subaccounts", element: <Navigate to="/subaccounts" replace /> },
  { path: "/admin/mailboxes", element: <Navigate to="/mailboxes" replace /> },
  { path: "/admin/capabilities", element: <Navigate to="/capabilities" replace /> },
  { path: "/admin/oauth-clients", element: <Navigate to="/oauth-clients" replace /> },
  { path: "/admin/settings", element: <Navigate to="/settings" replace /> },
  {
    /* 改密页自带独立品牌壳（与登录/注册同构）——不挂 AppShell，避免双品牌头。 */
    path: "/change-password",
    element: (
      <RequireAuth>
        <ChangePasswordPage />
      </RequireAuth>
    ),
  },
  {
    /* OIDC 第三方授权同意页（change feat-hive-oidc-provider）：需登录会话；
       未登录由 RequireAuth 带 from 跳 /login?next=，登录后回到本页。 */
    path: "/oauth/authorize/consent",
    element: (
      <RequireAuth>
        <OAuthConsentPage />
      </RequireAuth>
    ),
  },
  {
    /* 命令行授权页（change hive-cli §5.3）：CLI 打开的独立页，需登录会话；不挂 AppShell。 */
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
  { path: "*", element: <NotFoundPage /> },
]);
