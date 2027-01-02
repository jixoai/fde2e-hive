// FDE2E Hive web —— PageFooter / SaveBar（按需壳层页脚：步骤主操作 / 保存类主操作条）
//
// 形态（change feat-hive-mobile-header-autohide）：
// - 页面挂 `<PageFooter>` 即向 `PageChromeProvider` 注册页脚；壳层据此渲染
//   `<footer data-slot="app-footer">`（sticky bottom-0 覆盖在滚动内容之上 + glass-panel 材质），
//   内容区底部安全区随之预留 `--footer-height`；不挂则 footer 不渲染、不占位；
// - 内容经 portal 渲染进壳层页脚宿主（`[data-slot="page-footer-slot"]`），页脚随页面状态更新
//   不会重渲染壳层（壳层只订阅「是否存在页脚」稳定布尔与宿主元素）；
// - 无 Provider（独立挂载 / 单测）时原位降级为 `[data-slot="page-footer"]`，不报错；
// - 进场动画：`animate-in slide-in-from-bottom-2 fade-in-0 duration-200`（tw-animate-css）；
//   `prefers-reduced-motion: reduce`（媒体查询 + 壳层 `data-motion="reduced"`）禁用动画类。
//
// SaveBar（Owner 口中的「SafeFooter」）＝ 沉浸式保存页脚（页面级 dirty 保存栏的统一标准件）：
// - 只在「有可保存内容」（dirty）时渲染；`!dirty` 时完全不渲染 `PageFooter` → 壳层不渲染
//   `app-footer`、`--footer-height` 归零、底部安全区不留空；不再显示「所有修改已保存」文案
//   （保存成功反馈由 toast 承担）；dirty 且 invalid 时仍显示（保存按钮禁用 + 修正提示）；
// - 标准形态：左侧状态文案（`aria-live="polite"`，可选描述行）+ 右侧「还原」（outline）与
//   「保存修改」（含 Spinner，dirty/invalid/pending 时禁用）；窄屏文案一行 + 按钮右对齐
//   （按钮 `max-md:h-11 pointer-coarse:h-11` 触控 ≥44px），长文案 truncate 不换行不溢出；
// - 复用 `PageFooter` 的 portal/宿主/降级机制，不重复第二套底部条样式。
//
// 与 `PaginationFooter`（data-pagination.tsx）不共存：同一页若同时挂 `SaveBar` 与
// `PaginationFooter`，按本文件 `registerFooter` 的既有顺序「后注册者为准」，只渲染一个页脚
// （当前无此页面；本轮不新增仲裁机制）。
import { useId, useLayoutEffect, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { RotateCcwIcon, SaveIcon } from "lucide-react";

import {
  useActiveFooterId,
  usePageChrome,
  usePageFooterHost,
} from "@/components/blocks/page-chrome";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { usePrefersReducedMotion } from "@/hooks/use-prefers-reduced-motion";
import { cn } from "@/lib/utils";

/** 页脚进场动画（tw-animate-css；与壳层 `data-motion="reduced"` 双重门控）。 */
const FOOTER_SLIDE_IN = "animate-in fade-in-0 slide-in-from-bottom-2 duration-200";

export type PageFooterProps = {
  children: ReactNode;
  className?: string;
  /** 进场动画：默认启用（首次挂载时从底部滑入）；`animate={false}` 关闭。 */
  animate?: boolean;
};

export function PageFooter({ children, className, animate = true }: PageFooterProps) {
  const chrome = usePageChrome();
  const id = useId();
  const activeId = useActiveFooterId();
  const host = usePageFooterHost();
  const reducedMotion = usePrefersReducedMotion();

  useLayoutEffect(() => {
    if (!chrome) return;
    chrome.registerFooter(id);
    return () => chrome.unregisterFooter(id);
  }, [chrome, id]);

  const content = (
    <div
      data-slot="page-footer"
      data-motion={reducedMotion ? "reduced" : undefined}
      className={cn(
        "flex w-full min-w-0 items-center gap-3",
        animate && !reducedMotion && FOOTER_SLIDE_IN,
        className,
      )}
    >
      {children}
    </div>
  );

  /* 无 Provider：原位降级（页面独立挂载/单测仍能点按钮）。 */
  if (!chrome) return content;
  /* 有 Provider：只让当前活动页脚经 portal 进入壳层宿主；宿主挂载前不渲染。 */
  if (activeId !== id || host === null) return null;
  return createPortal(content, host);
}

export type SaveBarProps = {
  /** 是否有可保存的改动：false 时整个 SaveBar（含 PageFooter 注册）不渲染。 */
  dirty: boolean;
  /** 校验未通过：仍显示（提示修正），保存按钮禁用。 */
  invalid?: boolean;
  /** 状态文案主行（默认「有未保存的修改」）。 */
  label?: string;
  /** 校验失败时的文案（默认「有未保存的修改，请先修正错误」）。 */
  invalidLabel?: string;
  /** 可选描述行（窄屏隐藏，桌面显示在状态文案下方）。 */
  description?: string;
  /** 保存在途（Spinner + 保存/还原禁用）。 */
  pending?: boolean;
  /** 保存按钮禁用（额外业务门，如保存前需满足确认门）。默认仅 dirty/invalid/pending 禁用。 */
  saveDisabled?: boolean;
  /** 保存按钮文案。 */
  saveLabel?: string;
  /** 还原按钮禁用（默认同 pending）。 */
  revertDisabled?: boolean;
  onSave: () => void;
  onRevert: () => void;
  /** 测试标识（挂在外层 `[data-testid]` 包裹上）。 */
  testId?: string;
  className?: string;
};

/** 标准沉浸式保存页脚（SafeFooter）：仅 dirty 时出现，进场 slideInUp。 */
export function SaveBar({
  dirty,
  invalid = false,
  label = "有未保存的修改",
  invalidLabel = "有未保存的修改，请先修正错误",
  description,
  pending = false,
  saveDisabled = false,
  saveLabel = "保存修改",
  revertDisabled = false,
  onSave,
  onRevert,
  testId,
  className,
}: SaveBarProps) {
  if (!dirty) return null;
  const statusText = invalid ? invalidLabel : label;
  const saveBlocked = invalid || pending || saveDisabled;
  const revertBlocked = pending || revertDisabled;
  return (
    <PageFooter className={className}>
      <div data-testid={testId} className="flex min-w-0 flex-1 items-center gap-3">
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span data-slot="save-bar-status" aria-live="polite" className="min-w-0 truncate text-sm font-medium">
            {statusText}
          </span>
          {description ? (
            <span className="hidden min-w-0 truncate text-xs text-muted-foreground sm:block">
              {description}
            </span>
          ) : null}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Button
            variant="outline"
            disabled={revertBlocked}
            onClick={onRevert}
            className="max-md:h-11 pointer-coarse:h-11"
          >
            <RotateCcwIcon data-icon="inline-start" />
            还原
          </Button>
          <Button
            disabled={saveBlocked}
            onClick={onSave}
            className="max-md:h-11 pointer-coarse:h-11"
          >
            {pending ? (
              <Spinner data-icon="inline-start" aria-hidden />
            ) : (
              <SaveIcon data-icon="inline-start" aria-hidden />
            )}
            {saveLabel}
          </Button>
        </div>
      </div>
    </PageFooter>
  );
}
