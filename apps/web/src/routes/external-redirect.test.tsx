// FDE2E Hive web —— hive 域旧认证/授权路径折叠单测
import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";

const externalNav = vi.hoisted(() => ({ replace: vi.fn(), assign: vi.fn() }));
vi.mock("@/lib/external-nav", () => ({
  replaceExternal: externalNav.replace,
  assignExternal: externalNav.assign,
}));

import { HiveLegacyRedirect } from "@/routes/external-redirect";

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <HiveLegacyRedirect />
    </MemoryRouter>,
  );
}

afterEach(() => externalNav.replace.mockReset());

describe("HiveLegacyRedirect", () => {
  it("/login 不再折叠到 accounts（hive 本地独立登录页承接）", () => {
    renderAt("/login");
    expect(externalNav.replace).not.toHaveBeenCalledWith(
      expect.stringContaining("account.fde2e.com/login"),
    );
  });

  it("/register、/forgot-password、/oauth/authorize/consent、/cli/authorize 折叠并保留 query", () => {
    renderAt("/cli/authorize?port=51234&state=st");
    expect(externalNav.replace).toHaveBeenCalledWith(
      "https://account.fde2e.com/cli/authorize?port=51234&state=st",
    );
    externalNav.replace.mockReset();
    renderAt("/register?invite=abc");
    expect(externalNav.replace).toHaveBeenCalledWith("https://account.fde2e.com/register?invite=abc");
    externalNav.replace.mockReset();
    renderAt("/oauth/authorize/consent?request=r1");
    expect(externalNav.replace).toHaveBeenCalledWith(
      "https://account.fde2e.com/oauth/authorize/consent?request=r1",
    );
  });

  it("渲染过渡态而不渲染旧页面", () => {
    renderAt("/register");
    expect(screen.getByRole("status", { name: "加载中" })).toBeInTheDocument();
  });
});
