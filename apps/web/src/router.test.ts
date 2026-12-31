// FDE2E Hive web —— 路由表契约单测（双入口路由、旧路径收敛、认证页折叠）
import { describe, expect, it } from "vitest";

import { buildRoutes } from "@/router";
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
});

describe("accounts 用户端路由", () => {
  it("扁平导航路由齐全（首页/订单/我的应用/账号信息/登录与安全/关联的应用/我的组织）", () => {
    const shell = shellChildPaths("accounts");
    for (const path of [
      "",
      "orders",
      "account",
      "account/security",
      "account/authorized-apps",
      "apps",
      "apps/token-api/*",
      "apps/:key/stopped",
      "orgs",
      "orgs/:id",
      "orgs/:id/invitations",
      "orgs/:id/apps",
      "orgs/:id/settings",
      "tunnels",
      "webrtc",
      "mail",
      "tokens",
      "switch-account",
    ]) {
      expect(shell).toContain(path);
    }
  });

  it("控制台路由仍在 accounts 域可达（我的应用/登录与安全卡片与 /pay 双入口）", () => {
    const shell = shellChildPaths("accounts");
    for (const path of ["tunnels", "webrtc", "domains", "mail", "mail/settings", "tokens", "pay/*"]) {
      expect(shell).toContain(path);
    }
  });

  it("认证页在 accounts 域本地提供（/login、/register、/forgot-password、/change-password、consent、cli）", () => {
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
