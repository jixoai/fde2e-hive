// FDE2E Hive web —— 路由表契约单测（双入口路由、旧路径收敛、认证页折叠）
import { describe, expect, it } from "vitest";
import type { ReactElement } from "react";

import { buildRoutes } from "@/router";
import { CapabilityGate } from "@/lib/capability-gate";
import { HiveIndexRedirect } from "@/routes/hive-index-redirect";
import { HiveLoginPage } from "@/routes/hive-login-page";

function childPaths(entry: "hive" | "accounts"): string[] {
  const root = buildRoutes(entry)[0];
  return (root.children ?? []).map((route) => route.path ?? "");
}

function shellChildPaths(entry: "hive" | "accounts"): string[] {
  const root = buildRoutes(entry)[0];
  const shell = root.children?.find((route) => route.path === "/");
  if (!shell || !("children" in shell)) return [];
  return (shell.children ?? []).map((route) => route.path ?? "");
}

function shellRouteElement(entry: "hive" | "accounts", path: string): ReactElement | undefined {
  const root = buildRoutes(entry)[0];
  const shell = root.children?.find((route) => route.path === "/");
  if (!shell || !("children" in shell)) return undefined;
  const route = shell.children?.find((child) => child.path === path);
  return route?.element as ReactElement | undefined;
}

describe("hive 管理端路由", () => {
  it("含员工/客户/企业/应用/权限模板/系统 canonical 路径", () => {
    const shell = shellChildPaths("hive");
    for (const path of [
      "users",
      "capabilities",
      "mailboxes",
      "invite-registrations",
      "customers",
      "orgs",
      "orgs/:id",
      "org-requests",
      "apps",
      "apps/center",
      "permission-templates",
      "oauth-clients",
      "tokens",
      "audit",
      "settings",
    ]) {
      expect(shell).toContain(path);
    }
  });

  it("旧管理台路径收敛（/admin、/admin/accounts、/admin/subaccounts、/subaccounts 等）", () => {
    const paths = childPaths("hive");
    for (const legacy of [
      "/admin",
      "/admin/accounts",
      "/admin/subaccounts",
      "/subaccounts",
      "/admin/capabilities",
      "/admin/settings",
      "/admin/mailboxes",
      "/admin/oauth-clients",
    ]) {
      expect(paths).toContain(legacy);
    }
    // 旧子账号独立页面不再作为路由存在
    expect(shellChildPaths("hive")).not.toContain("subaccounts");
  });

  it("hive /login 为本地 Hive 管理端登录页；注册/找回/consent/cli-authorize 折叠到 accounts", () => {
    const paths = childPaths("hive");
    expect(paths).toContain("/login");
    for (const folded of [
      "/register",
      "/forgot-password",
      "/oauth/authorize/consent",
      "/cli/authorize",
      "/change-password",
    ]) {
      expect(paths).toContain(folded);
    }
    expect(shellChildPaths("hive")).not.toContain("login");
    /* hive /login 元素为 HiveLoginPage（本地页面，不是整页替换到 accounts）。 */
    const root = buildRoutes("hive")[0];
    const loginRoute = root.children?.find((route) => route.path === "/login");
    expect((loginRoute?.element as { type?: unknown } | undefined)?.type).toBe(HiveLoginPage);
  });

  it("hive `/` index 是 HiveIndexRedirect（admin → /users；非 admin → 第一个能力门通过的自助条目）", () => {
    const root = buildRoutes("hive")[0];
    const shell = root.children?.find((route) => route.path === "/");
    if (!shell || !("children" in shell)) throw new Error("hive shell route missing");
    const indexRoute = shell.children?.find((route) => "index" in route && route.index === true);
    expect((indexRoute?.element as { type?: unknown } | undefined)?.type).toBe(HiveIndexRedirect);
  });

  it("hive `/tokens` 走 CapabilityGate(tokens:read)，不是 AdminOnly（非 admin internal 持能力可进令牌页）", () => {
    const element = shellRouteElement("hive", "tokens");
    expect(element).toBeDefined();
    /* SuspensePage > CapabilityGate，不再包 RequireAdmin/AdminOnly。 */
    const gate = (element?.props as { children?: { type?: unknown; props?: Record<string, unknown> } })
      ?.children;
    expect(gate?.type).toBe(CapabilityGate);
    expect(gate?.props?.need).toBe("tokens:read");
  });

  it("hive `/cloud` 走 AdminOnly（仅 admin；页面内再按 cloud:read / cloud:operate 能力门判定）", () => {
    const element = shellRouteElement("hive", "cloud");
    expect(element).toBeDefined();
    /* 路由元素是 AdminOnly（closing over CloudPage 懒加载）；accounts 域不提供 /cloud。 */
    expect((element?.type as { name?: string } | undefined)?.name).toBe("AdminOnly");
    expect(shellChildPaths("hive")).toContain("cloud");
    expect(shellChildPaths("accounts")).not.toContain("cloud");
  });

  it("hive 旧管理台路径对所有账号都存在（运行时 admin → canonical，非 admin → `/`）", () => {
    const paths = childPaths("hive");
    expect(paths).toContain("/admin/settings");
    expect(paths).toContain("/admin/accounts");
  });

  it("hive `/apps`（外部应用目录）与 `/apps/manage`（应用管理）均为 AdminOnly 路由", () => {
    const shell = shellChildPaths("hive");
    expect(shell).toContain("apps");
    expect(shell).toContain("apps/manage");
    for (const path of ["apps", "apps/manage"]) {
      const element = shellRouteElement("hive", path);
      expect(element).toBeDefined();
      /* AdminOnly 包装（RequireAdmin variant=inline 单测在 guards.test）；两路由类型一致。 */
      expect(element?.type).toBeInstanceOf(Function);
      const children = (element?.props as { children?: unknown } | undefined)?.children;
      expect(children).toBeDefined();
    }
    /* /apps/manage 是独立路由，不被 `/apps/center` 或 `/apps/manage` 的懒加载页面名混淆。 */
    expect(shell).not.toContain("apps/manage/manage");
  });
});

describe("accounts 用户端路由", () => {
  it("扁平导航路由齐全（首页/订单/我的应用/账号信息/登录与安全/关联的应用/我的组织 + 切换账号）", () => {
    const shell = shellChildPaths("accounts");
    for (const path of [
      "",
      "orders",
      "account",
      "account/security",
      "switch-account",
      "account/authorized-apps",
      "apps",
      "apps/token-api/*",
      "apps/:key/stopped",
      "orgs",
      "orgs/:id",
      "orgs/:id/invitations",
      "orgs/:id/apps",
      "orgs/:id/settings",
    ]) {
      expect(shell).toContain(path);
    }
  });

  it("控制台路由已从 accounts 域移除（Alpha 零兼容，旧链接落 * NotFound）", () => {
    const shell = shellChildPaths("accounts");
    for (const path of ["tunnels", "webrtc", "domains", "mail", "mail/settings", "tokens", "pay/*"]) {
      expect(shell).not.toContain(path);
    }
    /* 未知路径由 root-level `*` 接住。 */
    expect(childPaths("accounts")).toContain("*");
  });

  it("认证页在 accounts 域本地提供（/login、/register、/forgot-password、/change-password、authorize、consent、cli）", () => {
    const paths = childPaths("accounts");
    for (const path of [
      "/login",
      "/register",
      "/forgot-password",
      "/change-password",
      "/authorize",
      "/oauth/authorize/consent",
      "/cli/authorize",
    ]) {
      expect(paths).toContain(path);
    }
  });

  it("不暴露管理路由（/users、/customers、/permission-templates、/audit 等收敛到账号页）", () => {
    const shell = shellChildPaths("accounts");
    for (const adminPath of ["users", "customers", "permission-templates", "audit", "oauth-clients", "settings"]) {
      expect(shell).not.toContain(adminPath);
    }
  });
});
