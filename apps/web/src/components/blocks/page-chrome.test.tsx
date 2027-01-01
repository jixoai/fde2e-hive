// FDE2E Hive web —— 页面身份注册通道单测（注册 / 更新 / 卸载回落 / 无 Provider 降级）
import { describe, expect, it } from "vitest";
import { act, render, screen } from "@testing-library/react";
import { useLayoutEffect, useId } from "react";

import { PageChromeProvider, usePageChrome, usePageIdentity } from "@/components/blocks/page-chrome";

function Probe() {
  const identity = usePageIdentity();
  return (
    <div data-testid="probe">
      <h1>{identity ? identity.title : "fallback"}</h1>
      {identity?.meta ? <span data-testid="meta">{identity.meta}</span> : null}
    </div>
  );
}

function Register({ title, meta }: { title: string; meta?: string }) {
  const chrome = usePageChrome();
  const id = useId();
  useLayoutEffect(() => {
    chrome?.register(id, { title, meta });
  }, [chrome, id, title, meta]);
  useLayoutEffect(() => () => chrome?.unregister(id), [chrome, id]);
  return null;
}

describe("page-chrome 注册通道", () => {
  it("注册后顶栏拿到标题与 meta；更新后跟着替换；卸载后回落 fallback", () => {
    const { rerender } = render(
      <PageChromeProvider>
        <Probe />
        <Register title="组织列表" meta="共 3 个" />
      </PageChromeProvider>,
    );
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("组织列表");
    expect(screen.getByTestId("meta")).toHaveTextContent("共 3 个");

    rerender(
      <PageChromeProvider>
        <Probe />
        <Register title="远山设计" meta="5 个成员" />
      </PageChromeProvider>,
    );
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("远山设计");
    expect(screen.getByTestId("meta")).toHaveTextContent("5 个成员");

    rerender(
      <PageChromeProvider>
        <Probe />
      </PageChromeProvider>,
    );
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("fallback");
    expect(screen.queryByTestId("meta")).toBeNull();
  });

  it("同一 Provider 内两个注册以后注册者为准（列表页 + 弹层并存时弹层标题优先）", () => {
    const { rerender } = render(
      <PageChromeProvider>
        <Probe />
        <Register title="列表标题" />
        <Register title="弹层标题" />
      </PageChromeProvider>,
    );
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("弹层标题");

    /* 后注册者卸载 → 回落先注册者，不落空。 */
    rerender(
      <PageChromeProvider>
        <Probe />
        <Register title="列表标题" />
      </PageChromeProvider>,
    );
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("列表标题");
  });

  it("无 Provider 时 usePageIdentity 返回 null、usePageChrome 返回 null（安全降级）", () => {
    render(
      <>
        <Probe />
        <Register title="不会进入任何地方" />
      </>,
    );
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("fallback");
    act(() => undefined);
  });
});
