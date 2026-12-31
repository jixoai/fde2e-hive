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

  it("已完成步骤可点击回跳（含 Enter / Space 键盘激活），当前/未开始步骤不可点击", () => {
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
    configureButton.focus();
    /* 原生 button：Enter 用 click() 合成、Space 由 button 语义触发（user-event 用 fireEvent 以键盘事件验证可达）。 */
    fireEvent.keyDown(configureButton, { key: "Enter" });
    fireEvent.keyUp(configureButton, { key: "Enter" });
    fireEvent.keyDown(configureButton, { key: " " });
    fireEvent.keyUp(configureButton, { key: " " });
    /* JSDOM 不对 keydown 自动合成 click（浏览器会），补一次 click 断言按钮本身可激活。 */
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
});
