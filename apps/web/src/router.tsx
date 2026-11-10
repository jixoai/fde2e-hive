// FDE2E Hive web —— 路由表（react-router 8 createBrowserRouter）
//
// /register、/login 公共；/、/change-password 需登录（强改密门内重定向）；/admin/* 仅 admin。
// 管理台四页走 React.lazy 分包（公开页首屏不含管理台代码）。
import { Suspense, lazy } from "react";
import { Navigate, createBrowserRouter } from "react-router";

import { AccountPage } from "@/routes/account-page";
import { AdminLayout } from "@/routes/admin/admin-layout";
import { AuthedShell } from "@/routes/authed-shell";
import { ChangePasswordPage } from "@/routes/change-password-page";
import { CliAuthorizePage } from "@/routes/cli-authorize-page";
import { FullPageLoading, NotFoundPage, RedirectIfAuthenticated, RequireAdmin, RequireAuth } from "@/routes/guards";
import { LoginPage } from "@/routes/login-page";
import { RegisterPage } from "@/routes/register-page";

const AdminAccountsPage = lazy(() =>
  import("@/routes/admin/accounts-page").then((module) => ({ default: module.AdminAccountsPage })),
);
const AdminInvitesPage = lazy(() =>
  import("@/routes/admin/invites-page").then((module) => ({ default: module.AdminInvitesPage })),
);
const AdminCapabilitiesPage = lazy(() =>
  import("@/routes/admin/capabilities-page").then((module) => ({
    default: module.AdminCapabilitiesPage,
  })),
);
const AdminSettingsPage = lazy(() =>
  import("@/routes/admin/settings-page").then((module) => ({ default: module.AdminSettingsPage })),
);
const DomainsPage = lazy(() =>
  import("@/routes/admin/domains-page").then((module) => ({ default: module.DomainsPage })),
);
const SubAccountsPage = lazy(() =>
  import("@/routes/admin/subaccounts-page").then((module) => ({
    default: module.SubAccountsPage,
  })),
);
const TunnelsPage = lazy(() =>
  import("@/routes/tunnels-page").then((module) => ({ default: module.TunnelsPage })),
);
const WebrtcPage = lazy(() =>
  import("@/routes/webrtc-page").then((module) => ({ default: module.WebrtcPage })),
);
const AuditPage = lazy(() =>
  import("@/routes/audit-page").then((module) => ({ default: module.AuditPage })),
);

function SuspensePage({ children }: { children: React.ReactNode }) {
  return <Suspense fallback={<FullPageLoading chrome={false} />}>{children}</Suspense>;
}

export const router = createBrowserRouter([
  {
    path: "/",
    element: (
      <RequireAuth>
        <AuthedShell />
      </RequireAuth>
    ),
    children: [
      { index: true, element: <AccountPage /> },
      {
        path: "domains",
        element: (
          <SuspensePage>
            <DomainsPage />
          </SuspensePage>
        ),
      },
      {
        path: "subaccounts",
        element: (
          <SuspensePage>
            <SubAccountsPage />
          </SuspensePage>
        ),
      },
      {
        path: "tunnels",
        element: (
          <SuspensePage>
            <TunnelsPage />
          </SuspensePage>
        ),
      },
      {
        path: "webrtc",
        element: (
          <SuspensePage>
            <WebrtcPage />
          </SuspensePage>
        ),
      },
      {
        path: "audit",
        element: (
          <SuspensePage>
            <AuditPage />
          </SuspensePage>
        ),
      },
    ],
  },
  {
    /* 改密页自带独立品牌壳（与登录/注册同构）——不挂 AuthedShell，避免双品牌头。 */
    path: "/change-password",
    element: (
      <RequireAuth>
        <ChangePasswordPage />
      </RequireAuth>
    ),
  },
  {
    /* 命令行授权页（change hive-cli §5.3）：CLI 打开的独立页，需登录会话；不挂 AuthedShell。 */
    path: "/cli/authorize",
    element: (
      <RequireAuth>
        <CliAuthorizePage />
      </RequireAuth>
    ),
  },
  {
    path: "/admin",
    element: (
      <RequireAuth>
        <RequireAdmin>
          <AdminLayout />
        </RequireAdmin>
      </RequireAuth>
    ),
    children: [
      { index: true, element: <Navigate to="/admin/accounts" replace /> },
      {
        path: "accounts",
        element: (
          <SuspensePage>
            <AdminAccountsPage />
          </SuspensePage>
        ),
      },
      {
        path: "invites",
        element: (
          <SuspensePage>
            <AdminInvitesPage />
          </SuspensePage>
        ),
      },
      {
        path: "capabilities",
        element: (
          <SuspensePage>
            <AdminCapabilitiesPage />
          </SuspensePage>
        ),
      },
      {
        path: "settings",
        element: (
          <SuspensePage>
            <AdminSettingsPage />
          </SuspensePage>
        ),
      },
      {
        path: "domains",
        element: (
          <SuspensePage>
            <DomainsPage />
          </SuspensePage>
        ),
      },
      {
        path: "subaccounts",
        element: (
          <SuspensePage>
            <SubAccountsPage />
          </SuspensePage>
        ),
      },
    ],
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
  { path: "*", element: <NotFoundPage /> },
]);
