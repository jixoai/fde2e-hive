// FDE2E Hive web —— Dialog 三段标准布局单测（change feat-hive-dialog-layout-standard）
//
// 锁定：
//   1. 默认 `layout="default"` 仍是官方 base-nova `grid gap-4 p-4` 路径（既有小确认框不回归）：
//      DialogContent 无 split 类、Footer 保留官方 `-mx-4 -mb-4 border-t bg-muted/50 p-4`；
//   2. `layout="split"`：DialogContent 为 `flex flex-col max-h-* gap-0 overflow-hidden p-0`，
//      DialogHeader 固定（`shrink-0 px-4 pt-4 pb-2` + 关闭钮避让）、DialogBody 唯一滚动区
//      （`min-h-0 flex-1 overflow-y-auto px-4 py-2`）、DialogFooter 固定（官方 border-t/bg-muted
//      但没有负 margin：`shrink-0 mx-0 mb-0`）；
//   3. 只有 DialogBody 是可滚动区（header/footer 无 overflow）；`scrollable={false}` 留给 Steps
//      内嵌（此时 body 不滚、由内部 steps-content 滚动）；
//   4. 390 触控：关闭钮带 `max-md:size-11 pointer-coarse:size-11`；
//   5. 官方类命名纪律：Footer 三段下无 `mx-0 mb-0 p-0` 人工抵消（由组件按 layout 输出）。
import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

function renderDialog(
  layout?: "default" | "split",
  extra?: { scrollable?: boolean; padded?: boolean },
) {
  return render(
    <Dialog open onOpenChange={() => undefined}>
      <DialogContent {...(layout ? { layout } : {})}>
        <DialogHeader>
          <DialogTitle>测试对话框</DialogTitle>
          <DialogDescription>描述</DialogDescription>
        </DialogHeader>
        {layout === "split" ? (
          <DialogBody scrollable={extra?.scrollable} padded={extra?.padded}>
            <p>内容</p>
          </DialogBody>
        ) : (
          <div>内容</div>
        )}
        <DialogFooter>
          <Button>确认</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>,
  );
}

describe("Dialog 默认布局（官方 base-nova 路径不回归）", () => {
  it("默认 DialogContent 保持官方 grid gap-4 p-4，不注入 split 类；Footer 保留官方负 margin", () => {
    renderDialog();
    const content = document.querySelector('[data-slot="dialog-content"]') as HTMLElement;
    expect(content).toHaveAttribute("data-layout", "default");
    expect(content).toHaveClass("grid", "gap-4", "p-4", "sm:max-w-sm");
    expect(content.className).not.toContain("flex-col");
    expect(content.className).not.toContain("overflow-hidden");

    const footer = document.querySelector('[data-slot="dialog-footer"]') as HTMLElement;
    expect(footer).toHaveClass("-mx-4", "-mb-4", "border-t", "bg-muted/50", "p-4", "rounded-b-xl");
    expect(footer.className).not.toContain("shrink-0");

    const header = document.querySelector('[data-slot="dialog-header"]') as HTMLElement;
    expect(header).toHaveClass("flex", "flex-col", "gap-2");
    expect(header.className).not.toContain("px-4");
    /* 默认布局下不渲染 DialogBody。 */
    expect(document.querySelector('[data-slot="dialog-body"]')).toBeNull();
  });
});

describe("Dialog 三段标准布局（layout=split）", () => {
  it("DialogContent 是 flex-col 限高框（gap-0 p-0 overflow-hidden max-h-[calc(100dvh-2rem)]）", () => {
    renderDialog("split");
    const content = document.querySelector('[data-slot="dialog-content"]') as HTMLElement;
    expect(content).toHaveAttribute("data-layout", "split");
    expect(content).toHaveClass("flex", "flex-col", "gap-0", "overflow-hidden", "p-0");
    expect(content.className).toContain("max-h-[calc(100dvh-2rem)]");
    expect(content.className).not.toContain("grid ");
  });

  it("DialogHeader 固定顶部：shrink-0 + px-4 pt-4 pb-2；有关闭钮时为关闭钮留避让位", () => {
    renderDialog("split");
    const header = document.querySelector('[data-slot="dialog-header"]') as HTMLElement;
    expect(header).toHaveClass("shrink-0", "px-4", "pt-4", "pb-2");
    expect(header.className).toContain("pr-12");
    expect(header.className).toContain("max-md:pr-16");
    expect(header.className).not.toContain("overflow-y-auto");
  });

  it("DialogBody 是唯一滚动区：min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 py-2 gap-4", () => {
    renderDialog("split");
    const body = document.querySelector('[data-slot="dialog-body"]') as HTMLElement;
    expect(body).toHaveAttribute("data-scrollable", "true");
    expect(body).toHaveClass(
      "min-h-0",
      "flex-1",
      "overflow-y-auto",
      "overscroll-contain",
      "px-4",
      "py-2",
      "gap-4",
    );
    /* 全屏唯一滚动容器：对话框内只有 dialog-body 带 overflow-y-auto。 */
    const scrollables = Array.from(
      document.querySelectorAll('[data-slot="dialog-content"] *'),
    ).filter((el) => el.className.includes && String(el.className).includes("overflow-y-auto"));
    expect(scrollables).toEqual([body]);
  });

  it("DialogFooter 固定底部：官方 border-t/bg-muted/50/p-4，去掉负 margin（shrink-0 mx-0 mb-0）", () => {
    renderDialog("split");
    const footer = document.querySelector('[data-slot="dialog-footer"]') as HTMLElement;
    expect(footer).toHaveClass("shrink-0", "border-t", "bg-muted/50", "p-4", "rounded-b-xl");
    expect(footer.className).toContain("sm:flex-row");
    expect(footer.className).toContain("sm:justify-end");
    expect(footer.className).not.toContain("-mx-4");
    expect(footer.className).not.toContain("-mb-4");
    expect(footer.className).not.toContain("overflow-y-auto");
  });

  it("scrollable=false（Steps 内嵌）：body 不滚动、交给内部内容区", () => {
    renderDialog("split", { scrollable: false });
    const body = document.querySelector('[data-slot="dialog-body"]') as HTMLElement;
    expect(body).toHaveAttribute("data-scrollable", "false");
    expect(body.className).not.toContain("overflow-y-auto");
    expect(body).toHaveClass("min-h-0", "flex-1", "flex", "flex-col", "overflow-hidden");
    /* 未显式 padded=false 时仍带三段内距（默认 padded=true）。 */
    expect(body).toHaveClass("px-4", "py-2", "gap-4");
  });

  it("scrollable=false + padded=false（Steps 内嵌）：不加三段内距，交由 Steps 自带内距", () => {
    renderDialog("split", { scrollable: false, padded: false });
    const body = document.querySelector('[data-slot="dialog-body"]') as HTMLElement;
    expect(body).toHaveAttribute("data-scrollable", "false");
    expect(body).toHaveClass("min-h-0", "flex-1", "flex", "flex-col", "overflow-hidden");
    expect(body.className).not.toContain("overflow-y-auto");
    expect(body).not.toHaveClass("px-4");
    expect(body).not.toHaveClass("py-2");
    expect(body).not.toHaveClass("gap-4");
  });

  it("关闭按钮保留 390 触控类（max-md:size-11 pointer-coarse:size-11）与 aria-label", () => {
    renderDialog("split");
    const close = document.querySelector('[data-slot="dialog-close"]') as HTMLElement;
    expect(close).toHaveAttribute("aria-label", "关闭");
    expect(close.className).toContain("max-md:size-11");
    expect(close.className).toContain("pointer-coarse:size-11");
    expect(screen.getByRole("button", { name: /关闭/ })).toBeInTheDocument();
  });

  it("showCloseButton=false 时 header 不再留关闭钮避让位", () => {
    render(
      <Dialog open onOpenChange={() => undefined}>
        <DialogContent layout="split" showCloseButton={false}>
          <DialogHeader>
            <DialogTitle>无关闭钮</DialogTitle>
          </DialogHeader>
          <DialogBody>
            <p>内容</p>
          </DialogBody>
          <DialogFooter>
            <Button>关闭</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>,
    );
    const header = document.querySelector('[data-slot="dialog-header"]') as HTMLElement;
    expect(header.className).not.toContain("pr-12");
    expect(header.className).not.toContain("max-md:pr-16");
  });
});
