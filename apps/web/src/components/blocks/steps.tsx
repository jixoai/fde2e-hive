// FDE2E Hive web —— Steps 步骤工作流组件（change feat-hive-capabilities-steps）
//
// 官方 registry 没有现成 steps/stepper 件：按 fde2e-frontend-standards/shadcn-first「官方件缺失时
// 用官方底座件组合」收编——语义化 ol/li + 官方 Separator + 令牌类 + lucide 单色图标，不自造
// 玻璃/动画/第三方 stepper 依赖，也不覆盖官方组件几何。
//
// 职责：只做步骤导航（当前步 / 已完成可回跳 / 未开始）与内容区/页脚的布局骨架；步骤状态机由
// 调用方持有（current 受控），不锁焦点、不新增 z-index、不接管键盘快捷键（原生 button 可 Tab/Enter）。
import * as React from "react";
import { CheckIcon } from "lucide-react";

import { Separator } from "@/components/ui/separator";
import { cn } from "@/lib/utils";

export type StepItem = {
  id: string;
  title: string;
  description?: string;
};

export type StepStatus = "done" | "current" | "upcoming";

export type StepsProps = {
  steps: readonly StepItem[];
  /** 当前步骤 id（受控）。 */
  current: string;
  /** 点击已完成步骤时回调（不给则步骤条只读）。 */
  onStepChange?: (id: string) => void;
  ariaLabel?: string;
  /** 当前步骤内容。 */
  children: React.ReactNode;
  /** 页脚（上一步 / 下一步 / 主操作）；不给则不渲染页脚。 */
  footer?: React.ReactNode;
  className?: string;
};

function stepStatus(index: number, currentIndex: number): StepStatus {
  if (index < currentIndex) return "done";
  if (index === currentIndex) return "current";
  return "upcoming";
}

const STATUS_SR_LABEL: Readonly<Record<StepStatus, string>> = {
  done: "已完成",
  current: "当前步骤",
  upcoming: "未开始",
};

export function Steps({
  steps,
  current,
  onStepChange,
  ariaLabel = "步骤",
  children,
  footer,
  className,
}: StepsProps) {
  const baseId = React.useId().replace(/[^a-zA-Z0-9_-]/g, "");
  const resolvedIndex = steps.findIndex((step) => step.id === current);
  const currentIndex = resolvedIndex >= 0 ? resolvedIndex : 0;
  const currentId = steps[currentIndex]?.id ?? "step";
  const currentTitleId = `${baseId}-title-${currentId}`;
  const labelRef = React.useRef<HTMLDivElement>(null);
  const previousCurrent = React.useRef(current);
  /* 点击已完成步骤回跳时，原按钮随状态切换卸载——把焦点交给新的当前步标签，
   * 键盘用户不会掉回 body（不锁焦点：用户仍可继续 Tab）。 */
  React.useEffect(() => {
    if (previousCurrent.current === current) return;
    previousCurrent.current = current;
    const active = document.activeElement;
    const lostFocus =
      active === null ||
      active === document.body ||
      active.closest('[data-slot="step"]') !== null;
    if (lostFocus) labelRef.current?.focus({ preventScroll: true });
  }, [current]);

  return (
    <div data-slot="steps" className={cn("flex flex-col gap-4", className)}>
      <nav aria-label={ariaLabel}>
        <ol className="flex flex-col gap-2 sm:flex-row sm:items-start sm:gap-0">
          {steps.map((step, index) => {
            const status = stepStatus(index, currentIndex);
            const clickable = onStepChange !== undefined && status === "done";
            const content = (
              <>
                <span
                  aria-hidden
                  className={cn(
                    "flex size-6 shrink-0 items-center justify-center rounded-full border text-xs font-medium tabular-nums",
                    status === "done" && "border-primary bg-primary text-primary-foreground",
                    status === "current" && "border-primary bg-primary/10 text-primary",
                    status === "upcoming" && "border-border bg-muted text-muted-foreground",
                  )}
                >
                  {status === "done" ? <CheckIcon /> : index + 1}
                </span>
                <span className="flex min-w-0 flex-col gap-0.5">
                  <span
                    id={index === currentIndex ? currentTitleId : undefined}
                    className={cn(
                      "truncate text-sm font-medium",
                      status === "upcoming" ? "text-muted-foreground" : "text-foreground",
                    )}
                  >
                    {step.title}
                    <span className="sr-only">（{STATUS_SR_LABEL[status]}）</span>
                  </span>
                  {step.description ? (
                    <span className="truncate text-xs text-muted-foreground">
                      {step.description}
                    </span>
                  ) : null}
                </span>
              </>
            );

            return (
              <li
                key={step.id}
                data-slot="step"
                data-step={step.id}
                data-status={status}
                aria-current={status === "current" ? "step" : undefined}
                className="flex min-w-0 items-center gap-2 sm:flex-1 sm:gap-0"
              >
                {clickable ? (
                  <button
                    type="button"
                    data-slot="step-trigger"
                    onClick={() => onStepChange(step.id)}
                    className="flex min-w-0 flex-1 items-center gap-2 rounded-md px-1 py-1 text-left outline-none hover:bg-muted/60 focus-visible:ring-2 focus-visible:ring-ring max-md:min-h-11 pointer-coarse:min-h-11 sm:flex-none"
                  >
                    {content}
                  </button>
                ) : (
                  <div
                    ref={status === "current" ? labelRef : undefined}
                    data-slot="step-label"
                    tabIndex={status === "current" ? -1 : undefined}
                    className="flex min-w-0 items-center gap-2 px-1 py-1 outline-none focus-visible:ring-2 focus-visible:ring-ring max-md:min-h-11 pointer-coarse:min-h-11"
                  >
                    {content}
                  </div>
                )}
                {index < steps.length - 1 ? (
                  <Separator
                    aria-hidden
                    className={cn(
                      "hidden sm:mx-2 sm:my-auto sm:block sm:h-px sm:flex-1",
                      status === "done" ? "bg-primary/60" : "bg-border",
                    )}
                  />
                ) : null}
              </li>
            );
          })}
        </ol>
      </nav>

      <div
        data-slot="steps-content"
        role="region"
        aria-labelledby={currentTitleId}
        className="flex min-w-0 flex-col gap-4"
      >
        {children}
      </div>

      {footer ? (
        <div
          data-slot="steps-footer"
          className="flex flex-col-reverse gap-2 border-t pt-3 sm:flex-row sm:items-center sm:justify-between"
        >
          {footer}
        </div>
      ) : null}
    </div>
  );
}
