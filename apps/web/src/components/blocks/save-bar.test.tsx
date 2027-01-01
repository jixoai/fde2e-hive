// FDE2E Hive web —— 标准 SaveBar（SafeFooter）单测（change feat-hive-mobile-header-autohide）
//
// 覆盖：dirty/invalid/saved 状态与 aria-live、还原/保存按钮禁用逻辑、Spinner、
// !dirty 不渲染（无 PageFooter 注册）、slideInUp 进场类、reduced-motion 禁用动画、
// 无 Provider 原位降级、触控 ≥44px 类与窄屏布局类。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { PageChromeProvider, useHasPageFooter, usePageChrome } from "@/components/blocks/page-chrome";
import { SaveBar } from "@/components/blocks/page-footer";

function ShellFooterHost() {
  const chrome = usePageChrome();
  const hasFooter = useHasPageFooter();
  return (
    <>
      <span data-testid="has-footer">{hasFooter ? "yes" : "no"}</span>
      {hasFooter ? (
        <footer data-slot="app-footer">
          <div
            data-slot="page-footer-slot"
            ref={(el) => {
              chrome?.setFooterHost(el);
            }}
          />
        </footer>
      ) : null}
    </>
  );
}

function stubMedia({ reducedMotion }: { reducedMotion: boolean }) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query.includes("prefers-reduced-motion") ? reducedMotion : false,
    media: query,
    onchange: null,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    addListener: () => undefined,
    removeListener: () => undefined,
    dispatchEvent: () => false,
  }));
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("SaveBar（沉浸式保存页脚 / SafeFooter）", () => {
  it("!dirty：完全不渲染（无 app-footer、无 PageFooter 注册、无保存/还原按钮、无已保存文案）", () => {
    stubMedia({ reducedMotion: false });
    const onSave = vi.fn();
    const onRevert = vi.fn();
    render(
      <PageChromeProvider>
        <ShellFooterHost />
        <SaveBar dirty={false} onSave={onSave} onRevert={onRevert} />
      </PageChromeProvider>,
    );
    expect(screen.getByTestId("has-footer")).toHaveTextContent("no");
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="page-footer"]')).toBeNull();
    expect(screen.queryByRole("button", { name: "保存修改" })).toBeNull();
    expect(screen.queryByRole("button", { name: "还原" })).toBeNull();
    expect(screen.queryByText("所有修改已保存")).toBeNull();
  });

  it("dirty：经 portal 出现在 app-footer 内，带 slide-in 进场类和 aria-live 状态文案；按钮可用并回调", () => {
    stubMedia({ reducedMotion: false });
    const onSave = vi.fn();
    const onRevert = vi.fn();
    render(
      <PageChromeProvider>
        <ShellFooterHost />
        <SaveBar dirty description="保存后立即生效。" onSave={onSave} onRevert={onRevert} />
      </PageChromeProvider>,
    );
    expect(screen.getByTestId("has-footer")).toHaveTextContent("yes");
    const footer = document.querySelector('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const bar = footer?.querySelector('[data-slot="page-footer"]') as HTMLElement;
    expect(bar).not.toBeNull();
    expect(bar.className).toContain("animate-in");
    expect(bar.className).toContain("slide-in-from-bottom-2");
    expect(bar.className).toContain("fade-in-0");
    const status = footer?.querySelector('[data-slot="save-bar-status"]');
    expect(status).toHaveTextContent("有未保存的修改");
    expect(status).toHaveAttribute("aria-live", "polite");
    expect(footer?.textContent).toContain("保存后立即生效。");
    /* 触控 ≥44px 类与窄屏布局（状态文案 truncate、按钮 shrink-0）。 */
    for (const name of ["还原", "保存修改"]) {
      const button = screen.getByRole("button", { name });
      expect(button.className).toContain("max-md:h-11");
      expect(button.className).toContain("pointer-coarse:h-11");
    }
    expect(status?.className).toContain("truncate");

    fireEvent.click(screen.getByRole("button", { name: "还原" }));
    fireEvent.click(screen.getByRole("button", { name: "保存修改" }));
    expect(onRevert).toHaveBeenCalledTimes(1);
    expect(onSave).toHaveBeenCalledTimes(1);
  });

  it("dirty + invalid：仍显示但保存禁用，状态文案切到修正提示；还原仍可用", () => {
    stubMedia({ reducedMotion: false });
    const onSave = vi.fn();
    render(
      <PageChromeProvider>
        <ShellFooterHost />
        <SaveBar dirty invalid onSave={onSave} onRevert={vi.fn()} />
      </PageChromeProvider>,
    );
    expect(screen.getByText("有未保存的修改，请先修正错误")).toBeInTheDocument();
    const save = screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    fireEvent.click(save);
    expect(onSave).not.toHaveBeenCalled();
    expect((screen.getByRole("button", { name: "还原" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("pending：保存按钮禁用并显示 Spinner，还原禁用", () => {
    stubMedia({ reducedMotion: false });
    render(
      <PageChromeProvider>
        <ShellFooterHost />
        <SaveBar dirty pending onSave={vi.fn()} onRevert={vi.fn()} />
      </PageChromeProvider>,
    );
    const save = screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    expect(save.querySelector('[data-slot="spinner"]')).not.toBeNull();
    expect((screen.getByRole("button", { name: "还原" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("saveDisabled（额外业务门）禁用保存但不影响还原；自定义文案生效", () => {
    stubMedia({ reducedMotion: false });
    render(
      <PageChromeProvider>
        <ShellFooterHost />
        <SaveBar
          dirty
          saveDisabled
          saveLabel="保存签名"
          label="签名有未保存的修改"
          onSave={vi.fn()}
          onRevert={vi.fn()}
        />
      </PageChromeProvider>,
    );
    expect(screen.getByText("签名有未保存的修改")).toBeInTheDocument();
    expect((screen.getByRole("button", { name: "保存签名" }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole("button", { name: "还原" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("prefers-reduced-motion：禁用 slide-in 进场类（功能不变）", () => {
    stubMedia({ reducedMotion: true });
    render(
      <PageChromeProvider>
        <ShellFooterHost />
        <SaveBar dirty onSave={vi.fn()} onRevert={vi.fn()} />
      </PageChromeProvider>,
    );
    const bar = document.querySelector('[data-slot="page-footer"]') as HTMLElement;
    expect(bar).not.toBeNull();
    expect(bar.className).not.toContain("animate-in");
    expect(bar.className).not.toContain("slide-in-from-bottom-2");
    expect(bar).toHaveAttribute("data-motion", "reduced");
    expect(screen.getByRole("button", { name: "保存修改" })).toBeInTheDocument();
  });

  it("无 Provider：原位降级渲染（无 portal），!dirty 仍不渲染", () => {
    stubMedia({ reducedMotion: false });
    const { rerender } = render(
      <SaveBar dirty={false} onSave={vi.fn()} onRevert={vi.fn()} />,
    );
    expect(document.querySelector('[data-slot="page-footer"]')).toBeNull();
    rerender(<SaveBar dirty onSave={vi.fn()} onRevert={vi.fn()} />);
    const bar = document.querySelector('[data-slot="page-footer"]');
    expect(bar).not.toBeNull();
    expect(screen.getByRole("button", { name: "保存修改" })).toBeInTheDocument();
  });
});
