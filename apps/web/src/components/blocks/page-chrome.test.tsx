// FDE2E Hive web —— 页面身份注册通道单测（注册 / 更新 / 卸载回落 / 无 Provider 降级）
import { describe, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";
import { useLayoutEffect, useId } from "react";

import {
  PageChromeProvider,
  createPageChromeStore,
  useActiveFooterId,
  useHasPageFooter,
  usePageChrome,
  usePageFooterHost,
  usePageIdentity,
} from "@/components/blocks/page-chrome";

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


describe("page-chrome 页脚通道（feat-hive-mobile-header-autohide）", () => {
  it("store：registerFooter/unregisterFooter 后注册者优先；订阅只在活动 id 变化时通知", () => {
    const store = createPageChromeStore();
    const events: Array<string | null> = [];
    const unsubscribe = store.subscribeFooter(() => events.push(store.getFooterSnapshot()));
    expect(store.getFooterSnapshot()).toBeNull();

    store.registerFooter("a");
    store.registerFooter("b");
    expect(store.getFooterSnapshot()).toBe("b");
    expect(events).toEqual(["a", "b"]);

    store.unregisterFooter("b");
    expect(store.getFooterSnapshot()).toBe("a");
    store.unregisterFooter("a");
    expect(store.getFooterSnapshot()).toBeNull();
    /* 注销未知 id 不触发通知。 */
    store.unregisterFooter("missing");
    unsubscribe();
    expect(events).toEqual(["a", "b", "a", null]);
  });

  it("store：setFooterHost 只在宿主元素变化时通知订阅者", () => {
    const store = createPageChromeStore();
    const listener = vi.fn();
    store.subscribeFooterHost(listener);
    const node = document.createElement("div");
    store.setFooterHost(node);
    store.setFooterHost(node);
    expect(store.getFooterHost()).toBe(node);
    expect(listener).toHaveBeenCalledTimes(1);
    store.setFooterHost(null);
    expect(store.getFooterHost()).toBeNull();
    expect(listener).toHaveBeenCalledTimes(2);
  });

  it("hooks：useHasPageFooter / useActiveFooterId / usePageFooterHost 随 Provider 变化", () => {
    function FooterProbe() {
      const has = useHasPageFooter();
      const active = useActiveFooterId();
      const host = usePageFooterHost();
      return (
        <div data-testid="footer-probe">
          {has ? "yes" : "no"}:{active ?? "none"}:{host ? "host" : "no-host"}
        </div>
      );
    }
    function HostSetter() {
      const chrome = usePageChrome();
      return (
        <div
          ref={(el) => {
            chrome?.setFooterHost(el);
          }}
        />
      );
    }
    function RegisterFooter({ id }: { id: string }) {
      const chrome = usePageChrome();
      useLayoutEffect(() => {
        chrome?.registerFooter(id);
        return () => chrome?.unregisterFooter(id);
      }, [chrome, id]);
      return null;
    }
    const { rerender } = render(
      <PageChromeProvider>
        <HostSetter />
        <FooterProbe />
      </PageChromeProvider>,
    );
    expect(screen.getByTestId("footer-probe")).toHaveTextContent("no:none:host");
    rerender(
      <PageChromeProvider>
        <HostSetter />
        <FooterProbe />
        <RegisterFooter id="f1" />
      </PageChromeProvider>,
    );
    expect(screen.getByTestId("footer-probe")).toHaveTextContent("yes:f1:host");
    rerender(
      <PageChromeProvider>
        <HostSetter />
        <FooterProbe />
      </PageChromeProvider>,
    );
    expect(screen.getByTestId("footer-probe")).toHaveTextContent("no:none:host");
  });
});
