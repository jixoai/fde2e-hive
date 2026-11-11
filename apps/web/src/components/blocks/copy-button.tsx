// FDE2E Hive web —— 复制交互共享件（design §6 `CopyButton` / `CopyableId`，tasks B3）
//
// 收编 Wave 1 的 7 份 `copyText()`：成功/失败 toast 文案单源、图标状态反馈、
// 可复制标识默认打码且读屏名不朗读完整值。
//
// 纪律：官方 Button 底座（size/variant 走官方 cva），不覆盖圆角/内距/高度/字号；
// 图标用官方 `data-icon` 约定；不硬编码颜色（颜色走语义令牌类）。
import { useCallback, useEffect, useRef, useState } from "react";
import type { VariantProps } from "class-variance-authority";
import { CheckIcon, CopyIcon } from "lucide-react";
import { toast } from "sonner";

import { Button, buttonVariants } from "@/components/ui/button";
import { cn } from "@/lib/utils";

/** 成功回执统一文案（所有复制入口共用；A2 不再各写「已复制令牌」之类分叉）。 */
export const COPY_SUCCESS_MESSAGE = "已复制到剪贴板";
/** 失败兜底统一文案（剪贴板不可用/权限被拒时仍可手动选择复制）。 */
export const COPY_FAILURE_MESSAGE = "复制失败，请手动选择并复制";

/** 图标状态回退时长：足够看清「已复制」勾选，又不长期抢占用户注意力。 */
const COPIED_RESET_MS = 2000;

/**
 * 写入剪贴板并给出统一回执（成功/失败 toast 文案单源）。
 *
 * 供按钮件（`CopyButton` / `CopyableId`）与非按钮入口（命令面板动作、危险操作键入复制）
 * 共用：任何复制入口都走这里，页面/组件不再各写一份 try/catch 与 toast 文案。
 * `navigator.clipboard` 不可用（非安全上下文/旧浏览器）走失败兜底，不抛未处理异常。
 *
 * @returns 是否写入成功；回执已由本函数负责，调用方一般无需再分支提示。
 */
export async function copyToClipboard(value: string): Promise<boolean> {
  try {
    const clipboard = typeof navigator === "undefined" ? null : navigator.clipboard;
    if (!clipboard?.writeText) throw new Error("clipboard-unavailable");
    await clipboard.writeText(value);
    toast.success(COPY_SUCCESS_MESSAGE);
    return true;
  } catch {
    toast.error(COPY_FAILURE_MESSAGE);
    return false;
  }
}

type CopyFeedback = {
  copied: boolean;
  copy: () => Promise<boolean>;
};

/**
 * 复制 + 图标状态反馈（两个复制件共用，避免各写一份剪贴板逻辑与 toast）。
 */
function useCopyFeedback(value: string): CopyFeedback {
  const [copied, setCopied] = useState(false);
  const timer = useRef<number | null>(null);

  useEffect(
    () => () => {
      if (timer.current !== null) window.clearTimeout(timer.current);
    },
    [],
  );

  const copy = useCallback(async (): Promise<boolean> => {
    const ok = await copyToClipboard(value);
    if (!ok) {
      setCopied(false);
      return false;
    }
    setCopied(true);
    if (timer.current !== null) window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setCopied(false), COPIED_RESET_MS);
    return true;
  }, [value]);

  return { copied, copy };
}

export type CopyButtonProps = {
  /** 要写入剪贴板的完整值（不受展示形态影响——图标态也就复制全文）。 */
  value: string;
  /** 读屏名/悬停提示（如「复制令牌」）；默认「复制」。不含完整值。 */
  label?: string;
  /** 是否在图标旁显示「复制」文字（默认仅图标）。 */
  showLabel?: boolean;
  size?: VariantProps<typeof buttonVariants>["size"];
  variant?: VariantProps<typeof buttonVariants>["variant"];
  className?: string;
  disabled?: boolean;
};

/**
 * 复制按钮：点击写入剪贴板 + toast 回执 + Copy→Check 图标反馈。
 * 原生 `<button>`（Base UI Button）天然键盘可达；读屏名稳定，不随状态改名，
 * 状态变化另用 `role="status"` 的 sr-only 区域播报。
 */
export function CopyButton({
  value,
  label = "复制",
  showLabel = false,
  size,
  variant = "ghost",
  className,
  disabled = false,
}: CopyButtonProps) {
  const { copied, copy } = useCopyFeedback(value);
  const resolvedSize = size ?? (showLabel ? "sm" : "icon-sm");

  return (
    <Button
      type="button"
      variant={variant}
      size={resolvedSize}
      className={className}
      aria-label={label}
      title={label}
      data-copied={copied ? "true" : undefined}
      disabled={disabled}
      onClick={() => {
        void copy();
      }}
    >
      {copied ? (
        <CheckIcon data-icon={showLabel ? "inline-start" : undefined} />
      ) : (
        <CopyIcon data-icon={showLabel ? "inline-start" : undefined} />
      )}
      {/* 可见文案保持「复制」：与 aria-label 的可见标签一致（WCAG label-in-name）；
          状态变化由图标 + role=status 播报承担，不靠改名。 */}
      {showLabel ? <span>复制</span> : null}
      <span className="sr-only" role="status">
        {copied ? COPY_SUCCESS_MESSAGE : ""}
      </span>
    </Button>
  );
}

/**
 * 标识打码：长标识保留前 4 后 4（`abcd…wxyz`）。
 * ≤8 位时打码没有遮蔽意义（前后缀已覆盖全文），原样显示；完整值仍在 `title`。
 */
export function maskId(value: string): string {
  if (value.length <= 8) return value;
  return `${value.slice(0, 4)}…${value.slice(-4)}`;
}

export type CopyableIdProps = {
  value: string;
  /** 默认打码；`false` 时直接显示全文（如调用方已确认非敏感）。 */
  masked?: boolean;
  /** 读屏名（如「复制域名」）；默认「复制标识」。不朗读完整值。 */
  label?: string;
  className?: string;
};

/**
 * 可复制标识：一级视图默认打码，`title` 悬停给全文，点击复制全文。
 * 适合表格/详情里的域名、通道 id、令牌前缀等——完整值不进正文，也不进读屏名。
 */
export function CopyableId({ value, masked = true, label = "复制标识", className }: CopyableIdProps) {
  const { copied, copy } = useCopyFeedback(value);
  const display = masked ? maskId(value) : value;

  return (
    <Button
      type="button"
      variant="ghost"
      size="xs"
      className={cn("max-w-full justify-start font-mono text-muted-foreground", className)}
      aria-label={label}
      title={value}
      data-copied={copied ? "true" : undefined}
      onClick={() => {
        void copy();
      }}
    >
      <span className="min-w-0 truncate">{display}</span>
      {copied ? (
        <CheckIcon data-icon="inline-end" />
      ) : (
        <CopyIcon data-icon="inline-end" className="opacity-60" />
      )}
      <span className="sr-only" role="status">
        {copied ? COPY_SUCCESS_MESSAGE : ""}
      </span>
    </Button>
  );
}
