// FDE2E Hive web —— ConfirmDestructive（分级危险操作确认，design §3.1 / spec console-ux）
//
// 合成官方件（非新造）：AlertDialog + Field/Input。不可逆操作（吊销通道 / 释放域名 /
// 吊销 API 令牌 / 重置密码）用 **type-to-confirm**——键入目标资源标识方可启用确认键；
// 可逆操作（禁用账户 / 回收能力）不传 `confirmWord`，只给含影响面说明的确认对话框。
// 禁用账户另需录入**原因**：传 `requireReason` 即渲染官方 Textarea 且必填（trim 非空），
// 确认时原因随 onConfirm 回传（design §3.1 / spec console-ux「可逆操作不施加键入摩擦」）。
// 确认键文案＝「动词 + 对象」（禁「确定 / 提交」）；危险钮 destructive。
import { useEffect, useId, useState } from "react";

import { CopyButton } from "@/components/blocks/copy-button";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";

export function ConfirmDestructive({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  /** 需键入的资源标识（不传＝无需键入的可逆操作确认） */
  confirmWord,
  confirmWordHint,
  /** 原因录入（可选能力）：为真时渲染原因输入且必填（trim 非空） */
  requireReason = false,
  reasonLabel = "禁用原因",
  reasonHint = "必填；将记入审计日志，供后续追溯。",
  reasonPlaceholder = "请说明禁用该账户的原因",
  pending = false,
  confirmDisabled = false,
  cancelClassName,
  confirmClassName,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: React.ReactNode;
  confirmLabel: string;
  confirmWord?: string;
  confirmWordHint?: string;
  requireReason?: boolean;
  reasonLabel?: string;
  reasonHint?: string;
  reasonPlaceholder?: string;
  pending?: boolean;
  /** 业务前置条件不满足（如仍被服务绑定）时禁用确认键；描述里说明原因 */
  confirmDisabled?: boolean;
  /** 原因仅在 requireReason 为真时回传（已 trim 非空） */
  onConfirm: (reason?: string) => void;
  /** 取消键额外类（如 390 触控 `max-md:h-11 pointer-coarse:h-11`）。 */
  cancelClassName?: string;
  /** 确认键额外类（如 390 触控 `max-md:h-11 pointer-coarse:h-11`）。 */
  confirmClassName?: string;
}) {
  const inputId = useId();
  const reasonId = useId();
  const [value, setValue] = useState("");
  const [reason, setReason] = useState("");
  const [reasonTouched, setReasonTouched] = useState(false);

  /* 每次打开重置输入，避免上一次的键入残留误放行 */
  useEffect(() => {
    if (open) {
      setValue("");
      setReason("");
      setReasonTouched(false);
    }
  }, [open]);

  const needsTyping = confirmWord !== undefined;
  const typingConfirmed = !needsTyping || value.trim() === confirmWord;
  const trimmedReason = reason.trim();
  const reasonMissing = requireReason && trimmedReason.length === 0;
  const confirmed = typingConfirmed && !reasonMissing;

  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        {needsTyping ? (
          <Field>
            <FieldLabel htmlFor={inputId} className="flex-wrap items-start gap-y-1">
              <span>键入</span>
              <span className="max-w-full font-mono font-medium break-all text-foreground">
                {confirmWord}
              </span>
              <span>以确认</span>
              <CopyButton value={confirmWord} label={`复制 ${confirmWord}`} size="icon-sm" className="max-md:size-11 pointer-coarse:size-11" />
            </FieldLabel>
            <Input
              id={inputId}
              value={value}
              autoComplete="off"
              spellCheck={false}
              className="font-mono"
              aria-describedby={`${inputId}-hint`}
              onChange={(event) => setValue(event.target.value)}
            />
            <FieldDescription id={`${inputId}-hint`}>
              {confirmWordHint ?? "标识区分大小写；确认后不可撤销。"}
            </FieldDescription>
          </Field>
        ) : null}
        {requireReason ? (
          <Field data-invalid={reasonMissing && reasonTouched ? true : undefined}>
            <FieldLabel htmlFor={reasonId}>{reasonLabel}</FieldLabel>
            <Textarea
              id={reasonId}
              value={reason}
              placeholder={reasonPlaceholder}
              aria-invalid={reasonMissing && reasonTouched ? true : undefined}
              onChange={(event) => setReason(event.target.value)}
              onBlur={() => setReasonTouched(true)}
            />
            {reasonMissing && reasonTouched ? (
              <FieldError>请填写{reasonLabel}</FieldError>
            ) : (
              <FieldDescription>{reasonHint}</FieldDescription>
            )}
          </Field>
        ) : null}
        <AlertDialogFooter>
          <AlertDialogCancel className={cancelClassName ?? "max-md:h-11 pointer-coarse:h-11"}>
            取消
          </AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            className={confirmClassName ?? "max-md:h-11 pointer-coarse:h-11"}
            disabled={!confirmed || pending || confirmDisabled}
            onClick={() => onConfirm(requireReason ? trimmedReason : undefined)}
          >
            {confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
