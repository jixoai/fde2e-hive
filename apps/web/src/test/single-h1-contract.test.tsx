// FDE2E Hive web —— 单 h1 契约（change feat-hive-topbar-page-header）
//
// 壳内页面的唯一 `<h1>` 必须来自 AppShell 顶栏（由 PageHeader 注册标题）；页面文件自身 MUST NOT
// 手写 `<h1>`（否则与顶栏 h1 重复，读屏/SEO 语义破坏）。壳外独立页（登录/授权/改密/令牌换取）
// 不受此契约约束，显式列白名单。
// 同时锁定单测探针 `ChromeTitleProbe` 不渲染真实 `<h1>` 元素（避免掩蔽页面残留 h1）。
import { readdirSync, readFileSync, statSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { PageHeader } from "@/components/blocks/page-header";
import { ChromeTitleProbe } from "@/test/list-harness";

const SRC = path.resolve(import.meta.dirname, "..");

/** 壳外独立页（不挂 AppShell）：自带唯一 h1 合法。 */
const SHELL_EXTERNAL_H1_ALLOWLIST = new Set([
  "routes/hive-login-page.tsx",
  "routes/token-login-gate.tsx",
  "routes/oauth-consent-page.tsx",
  "routes/authorize-page.tsx",
  "routes/change-password-page.tsx",
  "routes/login-page.tsx",
  "routes/register-page.tsx",
  "routes/forgot-password-page.tsx",
  "routes/switch-account-page.tsx",
  "routes/cli-authorize-page.tsx",
  "routes/guards.tsx",
]);

function collectTsx(dir: string, out: string[] = []): string[] {
  for (const entry of readdirSync(dir)) {
    const full = path.join(dir, entry);
    if (statSync(full).isDirectory()) {
      if (entry === "ui") continue; // 官方 ui 件不属页面层
      collectTsx(full, out);
    } else if (full.endsWith(".tsx") && !full.includes(".test.")) {
      out.push(full);
    }
  }
  return out;
}

describe("单 h1 契约（feat-hive-topbar-page-header）", () => {
  it("壳内页面/组件源码不手写 <h1>（唯一 h1 由顶栏 PageHeader 注册渲染）", () => {
    const offenders: string[] = [];
    for (const file of collectTsx(path.join(SRC, "routes")).concat(
      collectTsx(path.join(SRC, "components")),
    )) {
      const rel = path.relative(SRC, file);
      if (SHELL_EXTERNAL_H1_ALLOWLIST.has(rel)) continue;
      if (rel === "components/ui/sidebar.tsx") continue;
      /* 顶栏壳层是全站唯一允许渲染 <h1> 的位置（页面身份注册的标题）。 */
      if (rel === "routes/app-shell.tsx") continue;
      const source = readFileSync(file, "utf8");
      // 去掉注释行后再匹配 <h1
      const code = source
        .split("\n")
        .filter((line) => !/^\s*(\/\/|\*|\/\*)/.test(line))
        .join("\n");
      if (/<h1[\s>]/.test(code)) offenders.push(rel);
    }
    expect(offenders).toEqual([]);
  });

  it("PageHeader 壳内只渲染操作条：不产出真实 <h1>；探针亦不渲染真实 <h1>", () => {
    const { container } = render(
      <PageChromeProvider>
        <ChromeTitleProbe />
        <PageHeader title="组织列表" meta="3 个组织" actions={<button type="button">操作</button>} />
      </PageChromeProvider>,
    );
    expect(container.querySelectorAll("h1")).toHaveLength(0);
    expect(screen.getByRole("heading", { level: 1, name: "组织列表" })).toBeInTheDocument();
    expect(container.querySelector('[data-slot="page-header"]')?.querySelector("h1")).toBeNull();
  });
});
