// FDE2E Hive web —— Steps 步骤工作流组件（change feat-hive-capabilities-steps；Sheet 内嵌形态见 feat-hive-tunnels-steps；
// Dialog 内嵌形态见 feat-hive-oidc-clients-steps）
//
// 官方 registry 没有现成 steps/stepper 件：按 fde2e-frontend-standards/shadcn-first「官方件缺失时
// 用官方底座件组合」收编——官方 Button（已完成步骤的回跳触发器，ghost/sm，不覆盖官方几何）、
// 官方 Badge（步骤序号/完成勾；带 data-slot="badge" 天然避开 solid-glass 的方块化规则）、
// 官方 Separator（步骤连接线）与 lucide 单色图标；不引入第三方 stepper 依赖，不自造玻璃/动画。
//
// 职责：只做步骤导航（当前步 / 已完成可回跳 / 未开始）与内容区/页脚的布局骨架；步骤状态机由
// 调用方持有（current 受控），不锁焦点、不新增 z-index、不接管键盘快捷键（Button 原生可 Tab/Enter）。
// 形态：`variant="default"` 页面级（桌面横排步骤条）；`variant="sheet"` / `variant="dialog"` 面板内嵌
// （纵向紧凑步骤条、内容区独立滚动、页脚交由调用方的 SheetFooter / Dialog 页脚容器承接），既有默认形态/API 不变。
import * as React from "react";
import { CheckIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { cn } from "@/lib/utils";

export type StepItem = {
  id: string;
  title: string;
  description?: string;
};

export type StepStatus = "done" | "current" | "upcoming";

/** 布局形态：`default`＝页面级；`sheet`＝Sheet 内嵌；`dialog`＝Dialog 内嵌（纵向紧凑步骤条、内容独立滚动、页脚由调用方承接）。 */
export type StepsVariant = "default" | "sheet" | "dialog";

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
  /** 布局形态（默认 `default`；`sheet`/`dialog` 只加布局类，不改变语义/交互）。 */
  variant?: StepsVariant;
  className?: string;
};

function stepStatus(index: number, currentIndex: number): StepStatus {
  if (index < currentIndex) return "done";
  if (index === currentIndex) return "current";
  return "upcoming";
}

function StepMarker({ index, status }: { index: number; status: StepStatus }) {
  return (
    <Badge
      variant="outline"
      className={cn(
        "shrink-0 tabular-nums",
        status === "done" && "border-success-line bg-success-soft text-success-soft-foreground",
        status === "current" && "border-primary bg-primary text-primary-foreground",
        status === "upcoming" && "text-muted-foreground",
      )}
    >
      {status === "done" ? <CheckIcon aria-hidden /> : index + 1}
    </Badge>
  );
}

function StepInner({
  step,
  index,
  status,
  isCurrent,
  currentTitleId,
}: {
  step: StepItem;
  index: number;
  status: StepStatus;
  isCurrent: boolean;
  currentTitleId: string;
}) {
  return (
    <>
      <StepMarker index={index} status={status} />
      <span className="flex min-w-0 flex-col gap-0.5">
        <span
          id={isCurrent ? currentTitleId : undefined}
          className={cn(
            "truncate text-sm font-medium",
            status === "upcoming" ? "text-muted-foreground" : "text-foreground",
          )}
        >
          {step.title}
          {status === "done" ? <span className="sr-only">（已完成）</span> : null}
          {status === "upcoming" ? <span className="sr-only">（未开始）</span> : null}
        </span>
        {step.description ? (
          <span className="truncate text-xs text-muted-foreground">{step.description}</span>
        ) : null}
      </span>
    </>
  );
}

export function Steps({
  steps,
  current,
  onStepChange,
  ariaLabel = "步骤",
  children,
  footer,
  variant = "default",
  className,
}: StepsProps) {
  const sheet = variant === "sheet";
  /* 面板内嵌（Sheet / Dialog）：共用同一套纵向紧凑布局；仅内容区底部内距不同
   * （Sheet 由 SheetFooter p-4 承接 → pb-6；Dialog 由 Dialog 页脚 py-3 承接 → pb-4）。 */
  const embedded = sheet || variant === "dialog";
  const baseId = React.useId().replace(/[^a-zA-Z0-9_-]/g, "");
  const resolvedIndex = steps.findIndex((step) => step.id === current);
  const currentIndex = resolvedIndex >= 0 ? resolvedIndex : 0;
  const currentId = steps[currentIndex]?.id ?? "step";
  const currentTitleId = `${baseId}-title-${currentId}`;
  const labelRef = React.useRef<HTMLDivElement>(null);
  const previousCurrent = React.useRef(current);
  /* 点击已完成步骤回跳时，原 Button 随状态切换卸载——把焦点交给新的当前步标签，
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
    <div
      data-slot="steps"
      data-variant={variant}
      className={cn(
        embedded ? "flex min-h-0 flex-1 flex-col gap-0" : "flex flex-col gap-4",
        className,
      )}
    >
      <nav aria-label={ariaLabel} className={embedded ? "px-4 pb-2" : undefined}>
        <ol
          className={cn(
            embedded
              ? "flex flex-col gap-1"
              : "flex flex-col gap-2 sm:flex-row sm:items-start sm:gap-0",
          )}
        >
          {steps.map((step, index) => {
            const status = stepStatus(index, currentIndex);
            const clickable = onStepChange !== undefined && status === "done";
            return (
              <li
                key={step.id}
                data-slot="step"
                data-step={step.id}
                data-status={status}
                aria-current={status === "current" ? "step" : undefined}
                className={cn(
                  "flex min-w-0 items-center gap-2",
                  embedded ? undefined : "sm:flex-1 sm:gap-0",
                )}
              >
                {clickable ? (
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => onStepChange(step.id)}
                    className={cn(
                      "min-w-0 flex-1 justify-start max-md:min-h-11 pointer-coarse:min-h-11",
                      embedded ? undefined : "sm:flex-none",
                    )}
                  >
                    <StepInner
                      step={step}
                      index={index}
                      status={status}
                      isCurrent={index === currentIndex}
                      currentTitleId={currentTitleId}
                    />
                  </Button>
                ) : (
                  <div
                    ref={status === "current" ? labelRef : undefined}
                    data-slot="step-label"
                    tabIndex={status === "current" ? -1 : undefined}
                    className={cn(
                      "flex min-w-0 flex-1 items-center gap-1 px-2.5 py-1 outline-none focus-visible:ring-2 focus-visible:ring-ring max-md:min-h-11 pointer-coarse:min-h-11",
                      embedded ? undefined : "sm:flex-none",
                    )}
                  >
                    <StepInner
                      step={step}
                      index={index}
                      status={status}
                      isCurrent={index === currentIndex}
                      currentTitleId={currentTitleId}
                    />
                  </div>
                )}
                {!embedded && index < steps.length - 1 ? (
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
        className={cn(
          "flex min-w-0 flex-col gap-4",
          sheet && "min-h-0 flex-1 overflow-y-auto px-4 pt-2 pb-6",
          variant === "dialog" && "min-h-0 flex-1 overflow-y-auto px-4 pt-2 pb-4",
        )}
      >
        {children}
      </div>

      {footer ? (
        <div
          data-slot="steps-footer"
          className={cn(
            embedded
              ? "shrink-0"
              : "flex flex-col-reverse gap-2 border-t pt-3 sm:flex-row sm:items-center sm:justify-between",
          )}
        >
          {footer}
        </div>
      ) : null}
    </div>
  );
}
