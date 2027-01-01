// FDE2E Hive web —— Steps 步骤组件单测（change feat-hive-capabilities-steps）
// 覆盖：步骤状态（done/current/upcoming）与 aria-current、已完成步点击回跳、无可回跳时不渲染按钮、
// 内容区 aria-labelledby 指向当前步标题、页脚按需渲染、描述行。
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";

import { Steps } from "@/components/blocks/steps";

const STEPS = [
  { id: "select", title: "选择账户" },
  { id: "configure", title: "配置能力", description: "勾选后进入确认" },
  { id: "confirm", title: "确认并保存" },
];

function stepOf(id: string): HTMLElement {
  const el = document.querySelector(`[data-slot="step"][data-step="${id}"]`);
  if (!el) throw new Error(`step ${id} not found`);
  return el as HTMLElement;
}

describe("Steps", () => {
  it("当前步 aria-current=step，前步 done，后步 upcoming", () => {
    render(
      <Steps steps={STEPS} current="configure">
        <p>内容</p>
      </Steps>,
    );
    expect(stepOf("select")).toHaveAttribute("data-status", "done");
    expect(stepOf("configure")).toHaveAttribute("data-status", "current");
    expect(stepOf("configure")).toHaveAttribute("aria-current", "step");
    expect(stepOf("confirm")).toHaveAttribute("data-status", "upcoming");
    expect(stepOf("select")).not.toHaveAttribute("aria-current");
    /* 无 onStepChange：步骤只读，不渲染回跳按钮。 */
    expect(within(stepOf("select")).queryByRole("button")).toBeNull();
    expect(within(stepOf("configure")).queryByRole("button")).toBeNull();
    expect(within(stepOf("configure")).queryByText(/（当前步骤）/)).toBeNull();
    expect(within(stepOf("select")).getByText("（已完成）")).toBeInTheDocument();
    expect(within(stepOf("confirm")).getByText("（未开始）")).toBeInTheDocument();
    /* 描述行可选渲染。 */
    expect(screen.getByText("勾选后进入确认")).toBeInTheDocument();
  });

  it("已完成步骤触发器是原生 <button type=button>（浏览器保证 Enter/Space 激活），当前/未开始步骤不可点击", () => {
    const onStepChange = vi.fn();
    render(
      <Steps steps={STEPS} current="confirm" onStepChange={onStepChange}>
        <p>内容</p>
      </Steps>,
    );
    const triggers = screen.getAllByRole("button");
    expect(triggers).toHaveLength(2);
    expect(within(stepOf("confirm")).queryByRole("button")).toBeNull();
    const configureButton = within(stepOf("configure")).getByRole("button");
    /* 键盘可达的根据：触发器是原生 <button type="button"> 且可 Tab 聚焦（tabIndex 0），
       不是 role="button" 的手写 div——jsdom 不合成 Enter/Space→click，故断言原生语义本身。 */
    expect(configureButton.tagName).toBe("BUTTON");
    expect(configureButton).toHaveAttribute("type", "button");
    expect(configureButton).toHaveAttribute("tabindex", "0");
    expect(configureButton).toBeEnabled();
    fireEvent.click(configureButton);
    expect(onStepChange).toHaveBeenLastCalledWith("configure");
    fireEvent.click(within(stepOf("select")).getByRole("button"));
    expect(onStepChange).toHaveBeenLastCalledWith("select");
  });

  it("内容区由当前步标题命名（role=region + aria-labelledby）", () => {
    const view = render(
      <Steps steps={STEPS} current="select">
        <p>第一步内容</p>
      </Steps>,
    );
    const region = screen.getByRole("region", { name: "选择账户" });
    expect(region).toHaveTextContent("第一步内容");
    expect(region).toHaveAttribute("data-slot", "steps-content");

    view.rerender(
      <Steps steps={STEPS} current="confirm">
        <p>第三步内容</p>
      </Steps>,
    );
    expect(screen.getByRole("region", { name: "确认并保存" })).toHaveTextContent("第三步内容");
  });

  it("页脚按需渲染（不给则不渲染）", () => {
    const view = render(
      <Steps steps={STEPS} current="select">
        <p>内容</p>
      </Steps>,
    );
    expect(document.querySelector('[data-slot="steps-footer"]')).toBeNull();

    view.rerender(
      <Steps
        steps={STEPS}
        current="select"
        footer={<button type="button">下一步</button>}
      >
        <p>内容</p>
      </Steps>,
    );
    const footer = document.querySelector('[data-slot="steps-footer"]');
    expect(footer).not.toBeNull();
    expect(within(footer as HTMLElement).getByRole("button", { name: "下一步" })).toBeInTheDocument();
  });

  it("点击已完成步骤回跳后把焦点交给当前步标签（不落回 body）", () => {
    const onStepChange = vi.fn();
    const view = render(
      <Steps steps={STEPS} current="confirm" onStepChange={onStepChange}>
        <p>内容</p>
      </Steps>,
    );
    const trigger = within(stepOf("configure")).getByRole("button");
    trigger.focus();
    fireEvent.click(trigger);
    expect(onStepChange).toHaveBeenLastCalledWith("configure");
    /* 受控切换（parent 更新 current）→ 原按钮卸载，焦点转移到当前步标签。 */
    view.rerender(
      <Steps steps={STEPS} current="configure" onStepChange={onStepChange}>
        <p>内容</p>
      </Steps>,
    );
    const label = stepOf("configure").querySelector('[data-slot="step-label"]');
    expect(label).toHaveAttribute("tabindex", "-1");
    expect(document.activeElement).toBe(label);
  });

  it("步骤标记＝官方 Badge（非 span.bg-primary 手工圆点，避免被 solid-glass 方块化）", () => {
    render(
      <Steps steps={STEPS} current="configure">
        <p>内容</p>
      </Steps>,
    );
    const markers = document.querySelectorAll('[data-slot="badge"]');
    expect(markers.length).toBeGreaterThanOrEqual(3);
    /* 当前步标记是实心主色；已完成步为软底 success。 */
    const currentMarker = within(stepOf("configure")).getByText("2").closest('[data-slot="badge"]');
    expect(currentMarker).toHaveClass("bg-primary");
    const doneMarker = stepOf("select").querySelector('[data-slot="badge"]');
    expect(doneMarker).toHaveClass("bg-success-soft");
    expect(doneMarker?.querySelector("svg.lucide-check")).not.toBeNull();
    /* 不再有未带 data-slot 的 span.bg-primary 命中 vendor 方块化规则
       （vendor 规则是 :is(div,span):not([data-slot]).bg-primary[class*="size-"]）。 */
    expect(document.querySelector('span.bg-primary:not([data-slot])[class*="size-"]')).toBeNull();
  });

  it("已完成步骤触发器是官方 Button（ghost/sm），窄屏 44px 触控类齐备", () => {
    render(
      <Steps steps={STEPS} current="confirm" onStepChange={() => undefined}>
        <p>内容</p>
      </Steps>,
    );
    const trigger = within(stepOf("select")).getByRole("button");
    expect(trigger).toHaveAttribute("data-slot", "button");
    expect(trigger).toHaveAttribute("data-variant", "ghost");
    expect(trigger.className).toContain("max-md:min-h-11");
    expect(trigger.className).toContain("pointer-coarse:min-h-11");
    /* 当前/未开始步不是按钮（不可点击）。 */
    expect(within(stepOf("confirm")).queryByRole("button")).toBeNull();
  });

  it("步骤条以 ol/li 语义呈现，窄屏纵向布局类齐备", () => {
    render(
      <Steps steps={STEPS} current="select" ariaLabel="能力分配步骤">
        <p>内容</p>
      </Steps>,
    );
    expect(screen.getByRole("navigation", { name: "能力分配步骤" })).toBeInTheDocument();
    const list = screen.getByRole("list");
    expect(list.tagName).toBe("OL");
    expect(list).toHaveClass("flex-col", "sm:flex-row");
    expect(within(list).getAllByRole("listitem")).toHaveLength(3);
  });

  it("默认形态：data-variant=default，根/内容区/页脚保持页面级布局（/capabilities 不回归）", () => {
    render(
      <Steps steps={STEPS} current="configure" footer={<button type="button">下一步</button>}>
        <p>内容</p>
      </Steps>,
    );
    const root = document.querySelector('[data-slot="steps"]') as HTMLElement;
    expect(root).toHaveAttribute("data-variant", "default");
    expect(root).toHaveClass("flex-col", "gap-4");
    expect(root.className).not.toContain("min-h-0");
    const content = document.querySelector('[data-slot="steps-content"]') as HTMLElement;
    expect(content.className).not.toContain("overflow-y-auto");
    const footer = document.querySelector('[data-slot="steps-footer"]') as HTMLElement;
    expect(footer).toHaveClass("flex-col-reverse", "border-t", "pt-3", "sm:flex-row");
    /* 默认形态保留桌面横排连接线（Separator）。 */
    expect(document.querySelectorAll('[data-slot="separator"]')).toHaveLength(2);
  });

  it("Sheet 内嵌形态（variant=sheet）：纵向紧凑步骤条、内容独立滚动、页脚交由调用方", () => {
    render(
      <Steps
        steps={STEPS}
        current="configure"
        variant="sheet"
        onStepChange={() => undefined}
        ariaLabel="创建隧道步骤"
        footer={<div>SheetFooter</div>}
      >
        <p>内容</p>
      </Steps>,
    );
    const root = document.querySelector('[data-slot="steps"]') as HTMLElement;
    expect(root).toHaveAttribute("data-variant", "sheet");
    expect(root.className).toContain("min-h-0");
    expect(root.className).toContain("flex-1");
    expect(root.className).toContain("gap-0");
    /* 步骤条纵向（无 sm:flex-row 横排）且不渲染桌面连接线。 */
    const list = screen.getByRole("list");
    expect(list).toHaveClass("flex-col", "gap-1");
    expect(list.className).not.toContain("sm:flex-row");
    expect(document.querySelectorAll('[data-slot="separator"]')).toHaveLength(0);
    /* Sheet 步骤条不套桌面页面的 sm:flex-none/分隔线；已完成步仍是按钮可回跳。 */
    expect(within(stepOf("select")).getByRole("button")).toBeInTheDocument();
    /* 内容区独立滚动（min-h-0 flex-1 overflow-y-auto px-4）。 */
    const content = document.querySelector('[data-slot="steps-content"]') as HTMLElement;
    expect(content.className).toContain("min-h-0");
    expect(content.className).toContain("flex-1");
    expect(content.className).toContain("overflow-y-auto");
    expect(content.className).toContain("px-4");
    /* 页脚容器不额外叠加页面级边框/反序（边框与内距由调用方 SheetFooter 承担）。 */
    const footer = document.querySelector('[data-slot="steps-footer"]') as HTMLElement;
    expect(footer.className).not.toContain("flex-col-reverse");
    expect(footer.className).not.toContain("border-t");
    /* 语义不变：当前步 aria-current、内容区 aria-labelledby 指向当前步标题。 */
    expect(stepOf("configure")).toHaveAttribute("aria-current", "step");
    expect(screen.getByRole("region", { name: "配置能力" })).toHaveTextContent("内容");
  });

  it("Sheet 内嵌形态同样支持已完成步回跳与焦点转移", () => {
    const onStepChange = vi.fn();
    const view = render(
      <Steps
        steps={STEPS}
        current="confirm"
        variant="sheet"
        onStepChange={onStepChange}
      >
        <p>内容</p>
      </Steps>,
    );
    const trigger = within(stepOf("configure")).getByRole("button");
    trigger.focus();
    fireEvent.click(trigger);
    expect(onStepChange).toHaveBeenLastCalledWith("configure");
    view.rerender(
      <Steps
        steps={STEPS}
        current="configure"
        variant="sheet"
        onStepChange={onStepChange}
      >
        <p>内容</p>
      </Steps>,
    );
    const label = stepOf("configure").querySelector('[data-slot="step-label"]');
    expect(label).toHaveAttribute("tabindex", "-1");
    expect(document.activeElement).toBe(label);
  });

  it("Dialog 内嵌形态（variant=dialog）：纵向紧凑步骤条、内容独立滚动、页脚交由 Dialog 页脚（change feat-hive-oidc-clients-steps）", () => {
    render(
      <Steps
        steps={STEPS}
        current="configure"
        variant="dialog"
        onStepChange={() => undefined}
        ariaLabel="注册步骤"
        footer={<div>DialogFooter</div>}
      >
        <p>内容</p>
      </Steps>,
    );
    const root = document.querySelector('[data-slot="steps"]') as HTMLElement;
    expect(root).toHaveAttribute("data-variant", "dialog");
    expect(root).toHaveClass("min-h-0", "flex-1", "flex-col", "gap-0");
    /* 纵向紧凑步骤条，不渲染页面级横排连接线；已完成步仍是回跳按钮。 */
    const list = screen.getByRole("list");
    expect(list).toHaveClass("flex-col", "gap-1");
    expect(list.className).not.toContain("sm:flex-row");
    expect(document.querySelectorAll('[data-slot="separator"]')).toHaveLength(0);
    expect(within(stepOf("select")).getByRole("button")).toBeInTheDocument();
    /* 内容区自带滚动与内距（Dialog 页脚 py-3 承接 → pb-4 与 sheet 的 pb-6 区分）。 */
    const content = document.querySelector('[data-slot="steps-content"]') as HTMLElement;
    expect(content.className).toContain("min-h-0");
    expect(content.className).toContain("flex-1");
    expect(content.className).toContain("overflow-y-auto");
    expect(content.className).toContain("px-4");
    expect(content.className).toContain("pb-4");
    expect(content.className).not.toContain("pb-6");
    /* 页脚容器只 shrink-0（边框/内距由调用方 DialogFooter 承担）。 */
    const footer = document.querySelector('[data-slot="steps-footer"]') as HTMLElement;
    expect(footer.className).toBe("shrink-0");
    /* 语义不变：当前步 aria-current、内容区 aria-labelledby 指向当前步标题。 */
    expect(stepOf("configure")).toHaveAttribute("aria-current", "step");
    expect(screen.getByRole("region", { name: "配置能力" })).toHaveTextContent("内容");
    expect(screen.getByRole("navigation", { name: "注册步骤" })).toBeInTheDocument();
  });

  it("Dialog 内嵌形态同样支持已完成步回跳与焦点转移", () => {
    const onStepChange = vi.fn();
    const view = render(
      <Steps
        steps={STEPS}
        current="confirm"
        variant="dialog"
        onStepChange={onStepChange}
      >
        <p>内容</p>
      </Steps>,
    );
    const trigger = within(stepOf("configure")).getByRole("button");
    trigger.focus();
    fireEvent.click(trigger);
    expect(onStepChange).toHaveBeenLastCalledWith("configure");
    view.rerender(
      <Steps
        steps={STEPS}
        current="configure"
        variant="dialog"
        onStepChange={onStepChange}
      >
        <p>内容</p>
      </Steps>,
    );
    const label = stepOf("configure").querySelector('[data-slot="step-label"]');
    expect(label).toHaveAttribute("tabindex", "-1");
    expect(document.activeElement).toBe(label);
    /* 已完成步触发器仍是官方 Button 且窄屏 44px 触控类齐备。 */
    const doneTrigger = within(stepOf("select")).getByRole("button");
    expect(doneTrigger).toHaveAttribute("data-slot", "button");
    expect(doneTrigger.className).toContain("max-md:min-h-11");
    expect(doneTrigger.className).toContain("pointer-coarse:min-h-11");
  });

  it("默认形态与 Sheet 形态在 dialog 变体加入后仍保持原有输出（回归）", () => {
    const view = render(
      <Steps steps={STEPS} current="configure">
        <p>内容</p>
      </Steps>,
    );
    const defaultRoot = document.querySelector('[data-slot="steps"]') as HTMLElement;
    expect(defaultRoot).toHaveAttribute("data-variant", "default");
    expect(document.querySelectorAll('[data-slot="separator"]')).toHaveLength(2);
    view.unmount();

    render(
      <Steps steps={STEPS} current="configure" variant="sheet">
        <p>内容</p>
      </Steps>,
    );
    const sheetRoot = document.querySelector('[data-slot="steps"]') as HTMLElement;
    expect(sheetRoot).toHaveAttribute("data-variant", "sheet");
    const sheetContent = document.querySelector('[data-slot="steps-content"]') as HTMLElement;
    expect(sheetContent.className).toContain("pb-6");
    expect(sheetContent.className).not.toContain("pb-4");
  });
});

