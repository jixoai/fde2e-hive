// FDE2E Hive web —— 作用域默认值与偏好持久化单测
//
// 规则（Wave 1 P4）：admin **无显式偏好** → 默认 `all`；非 admin 恒 `mine`。
// 「无偏好」与「偏好 mine」必须可区分：默认值不落盘，只有用户手动切换才写 localStorage。
// `me` 异步到达（isAdmin false→true）时不得把期间展示的 mine 固化成偏好。
import { afterEach, describe, expect, it } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { ScopeProvider, canAccessHive, useScope } from "@/lib/scope";

const STORAGE_KEY = "hive.console.scope";

function Probe() {
  const { scope, setScope, isAdmin, canSwitch } = useScope();
  return (
    <div>
      <span data-testid="scope">{scope}</span>
      <span data-testid="is-admin">{String(isAdmin)}</span>
      <span data-testid="can-switch">{String(canSwitch)}</span>
      <button type="button" onClick={() => setScope("mine")}>
        选我的资产
      </button>
      <button type="button" onClick={() => setScope("all")}>
        选全站
      </button>
    </div>
  );
}

function renderProvider(isAdmin: boolean) {
  return render(
    <ScopeProvider isAdmin={isAdmin}>
      <Probe />
    </ScopeProvider>,
  );
}

afterEach(() => {
  window.localStorage.clear();
});

describe("ScopeProvider 默认值", () => {
  it("admin 无显式偏好：默认 all，且默认值不写入 localStorage", () => {
    renderProvider(true);

    expect(screen.getByTestId("scope")).toHaveTextContent("all");
    expect(screen.getByTestId("can-switch")).toHaveTextContent("true");
    expect(window.localStorage.getItem(STORAGE_KEY)).toBeNull();
  });

  it("非 admin 无显式偏好：恒为 mine，即使直接调用 setScope('all')", () => {
    renderProvider(false);

    expect(screen.getByTestId("scope")).toHaveTextContent("mine");
    expect(screen.getByTestId("can-switch")).toHaveTextContent("false");

    fireEvent.click(screen.getByRole("button", { name: "选全站" }));
    expect(screen.getByTestId("scope")).toHaveTextContent("mine");
  });

  it("isAdmin 异步由 false 变 true（me 到达）且从未手动选择：自动切到 all，不固化 mine", () => {
    const view = renderProvider(false);
    expect(screen.getByTestId("scope")).toHaveTextContent("mine");
    expect(window.localStorage.getItem(STORAGE_KEY)).toBeNull();

    view.rerender(
      <ScopeProvider isAdmin>
        <Probe />
      </ScopeProvider>,
    );

    expect(screen.getByTestId("scope")).toHaveTextContent("all");
    expect(window.localStorage.getItem(STORAGE_KEY)).toBeNull();
  });
});

describe("canAccessHive（Hive 管理端入口可见性）", () => {
  it("internal 账号（admin 与普通员工）可进；external / realm 缺省 / 空保守不可进", () => {
    expect(canAccessHive({ realm: "internal" })).toBe(true);
    expect(canAccessHive({ realm: "external" })).toBe(false);
    expect(canAccessHive({})).toBe(false);
    expect(canAccessHive({ realm: undefined })).toBe(false);
    expect(canAccessHive(null)).toBe(false);
    expect(canAccessHive(undefined)).toBe(false);
  });
});

describe("ScopeProvider 显式偏好", () => {
  it("admin 已有偏好 mine：以偏好为准（不被默认 all 覆盖）", () => {
    window.localStorage.setItem(STORAGE_KEY, "mine");
    renderProvider(true);

    expect(screen.getByTestId("scope")).toHaveTextContent("mine");
  });

  it("admin 已有偏好 all：保持 all", () => {
    window.localStorage.setItem(STORAGE_KEY, "all");
    renderProvider(true);

    expect(screen.getByTestId("scope")).toHaveTextContent("all");
  });

  it("手动切换写 localStorage 且跨重渲染保持（admin 选回 mine 也生效）", () => {
    const view = renderProvider(true);
    expect(screen.getByTestId("scope")).toHaveTextContent("all");

    fireEvent.click(screen.getByRole("button", { name: "选我的资产" }));
    expect(screen.getByTestId("scope")).toHaveTextContent("mine");
    expect(window.localStorage.getItem(STORAGE_KEY)).toBe("mine");

    view.rerender(
      <ScopeProvider isAdmin>
        <Probe />
      </ScopeProvider>,
    );
    expect(screen.getByTestId("scope")).toHaveTextContent("mine");

    fireEvent.click(screen.getByRole("button", { name: "选全站" }));
    expect(window.localStorage.getItem(STORAGE_KEY)).toBe("all");
  });
});
