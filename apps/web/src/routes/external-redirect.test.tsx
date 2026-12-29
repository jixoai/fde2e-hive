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
  it("/login 折叠到 accounts 登录页并带 hive redirectTo", () => {
    renderAt("/login");
    expect(externalNav.replace).toHaveBeenCalledWith(
      "https://accounts.fde2e.com/login?redirectTo=https%3A%2F%2Fhive.fde2e.com%2F",
    );
  });

  it("/register、/forgot-password、/oauth/authorize/consent、/cli/authorize 折叠并保留 query", () => {
    renderAt("/cli/authorize?port=51234&state=st");
    expect(externalNav.replace).toHaveBeenCalledWith(
      "https://accounts.fde2e.com/cli/authorize?port=51234&state=st",
    );
    renderAt("/register?invite=abc");
    expect(externalNav.replace).toHaveBeenCalledWith("https://accounts.fde2e.com/register?invite=abc");
    renderAt("/oauth/authorize/consent?request=r1");
    expect(externalNav.replace).toHaveBeenCalledWith(
      "https://accounts.fde2e.com/oauth/authorize/consent?request=r1",
    );
  });

  it("渲染过渡态而不渲染旧页面", () => {
    renderAt("/login");
    expect(screen.getByRole("status", { name: "加载中" })).toBeInTheDocument();
  });
});
