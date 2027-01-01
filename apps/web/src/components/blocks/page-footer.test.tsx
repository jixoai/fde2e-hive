// FDE2E Hive web —— 页脚注册通道与 PageFooter 单测（change feat-hive-mobile-header-autohide）
//
// 覆盖：① 有 Provider 时 PageFooter 经 portal 渲染进壳层宿主；② 无 Provider 原位降级；
// ③ 卸载清空宿主；④ 多实例以后注册者为准；⑤ 页脚内容随页面状态更新不重渲染壳层。
import { describe, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";
import { useState } from "react";

import { PageChromeProvider, usePageChrome } from "@/components/blocks/page-chrome";
import { PageFooter } from "@/components/blocks/page-footer";

/** 模拟 AppShell 页脚宿主（只挂一个 slot 元素，由 PageFooter portal 填充）。 */
function ShellFooterHost() {
  const chrome = usePageChrome();
  return (
    <div
      data-slot="app-footer-probe"
      ref={(el) => {
        chrome?.setFooterHost(el);
      }}
    />
  );
}

describe("PageFooter 注册通道", () => {
  it("有 Provider：内容 portal 进壳层宿主，原位不渲染", () => {
    const { container } = render(
      <PageChromeProvider>
        <ShellFooterHost />
        <PageFooter>
          <button type="button">保存修改</button>
        </PageFooter>
      </PageChromeProvider>,
    );
    const host = container.querySelector('[data-slot="app-footer-probe"]');
    expect(host).not.toBeNull();
    const button = screen.getByRole("button", { name: "保存修改" });
    expect(host?.contains(button)).toBe(true);
    /* 页脚内容整块在宿主内（[data-slot="page-footer"] 的父级是宿主）。 */
    expect(host?.querySelector('[data-slot="page-footer"]')?.contains(button)).toBe(true);
  });

  it("无 Provider：原位降级渲染，不报错、按钮仍可点", () => {
    const onClick = vi.fn();
    render(
      <PageFooter>
        <button type="button" onClick={onClick}>
          下一步
        </button>
      </PageFooter>,
    );
    const footer = document.querySelector('[data-slot="page-footer"]');
    expect(footer).not.toBeNull();
    screen.getByRole("button", { name: "下一步" }).click();
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("卸载 PageFooter 后宿主清空；多实例以后注册者为准", () => {
    function Harness({ showA, showB }: { showA: boolean; showB: boolean }) {
      return (
        <PageChromeProvider>
          <ShellFooterHost />
          {showA ? (
            <PageFooter>
              <span data-testid="footer-a">A</span>
            </PageFooter>
          ) : null}
          {showB ? (
            <PageFooter>
              <span data-testid="footer-b">B</span>
            </PageFooter>
          ) : null}
        </PageChromeProvider>
      );
    }
    const { rerender, container } = render(<Harness showA showB={false} />);
    expect(screen.getByTestId("footer-a")).toBeInTheDocument();
    rerender(<Harness showA showB />);
    expect(screen.queryByTestId("footer-a")).toBeNull();
    expect(screen.getByTestId("footer-b")).toBeInTheDocument();
    rerender(<Harness showA={false} showB={false} />);
    const host = container.querySelector('[data-slot="app-footer-probe"]');
    expect(host?.textContent).toBe("");
    expect(screen.queryByTestId("footer-b")).toBeNull();
  });

  it("页脚内容随页面本地状态更新不重渲染壳层", () => {
    let shellRenders = 0;
    function Shell() {
      shellRenders += 1;
      return <ShellFooterHost />;
    }
    function PageWithDirtyToggle() {
      const [dirty, setDirty] = useState(false);
      return (
        <>
          <button type="button" onClick={() => setDirty((value) => !value)}>
            切换
          </button>
          <PageFooter>
            <span>{dirty ? "有未保存的修改" : "所有修改已保存"}</span>
          </PageFooter>
        </>
      );
    }
    render(
      <PageChromeProvider>
        <Shell />
        <PageWithDirtyToggle />
      </PageChromeProvider>,
    );
    const before = shellRenders;
    act(() => {
      screen.getByRole("button", { name: "切换" }).click();
    });
    expect(screen.getByText("有未保存的修改")).toBeInTheDocument();
    /* 壳层只订阅存在性布尔/宿主；页脚内容更新不触发壳层重渲染。 */
    expect(shellRenders).toBe(before);
    expect(screen.getByText("有未保存的修改").closest('[data-slot="page-footer"]')).not.toBeNull();
  });
});
