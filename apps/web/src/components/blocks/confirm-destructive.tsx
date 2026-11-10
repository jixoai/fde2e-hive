// FDE2E Hive web —— ConfirmDestructive（分级危险操作确认，design §3.1 / spec console-ux）
//
// 合成官方件（非新造）：AlertDialog + Field/Input。不可逆操作（吊销通道 / 释放域名 /
// 吊销 API 令牌 / 重置密码）用 **type-to-confirm**——键入目标资源标识方可启用确认键；
// 可逆操作（禁用账户 / 回收能力）不传 `confirmWord`，只给含影响面说明的确认对话框。
// 确认键文案＝「动词 + 对象」（禁「确定 / 提交」）；危险钮 destructive。
import { useEffect, useId, useState } from "react";
import { CopyIcon } from "lucide-react";
import { toast } from "sonner";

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
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

export function ConfirmDestructive({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel,
  /** 需键入的资源标识（不传＝无需键入的可逆操作确认） */
  confirmWord,
  confirmWordHint,
  pending = false,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: React.ReactNode;
  confirmLabel: string;
  confirmWord?: string;
  confirmWordHint?: string;
  pending?: boolean;
  onConfirm: () => void;
}) {
  const inputId = useId();
  const [value, setValue] = useState("");

  /* 每次打开重置输入，避免上一次的键入残留误放行 */
  useEffect(() => {
    if (open) setValue("");
  }, [open]);

  const needsTyping = confirmWord !== undefined;
  const confirmed = !needsTyping || value.trim() === confirmWord;

  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        {needsTyping ? (
          <Field>
            <FieldLabel htmlFor={inputId}>
              键入
              <span className="font-mono font-medium text-foreground">{confirmWord}</span>
              以确认
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={`复制 ${confirmWord}`}
                onClick={() => {
                  void navigator.clipboard
                    .writeText(confirmWord)
                    .then(() => toast.success("已复制"))
                    .catch(() => toast.error("复制失败，请手动选择复制"));
                }}
              >
                <CopyIcon />
              </Button>
            </FieldLabel>
            <Input
              id={inputId}
              value={value}
              autoComplete="off"
              spellCheck={false}
              className="font-mono"
              onChange={(event) => setValue(event.target.value)}
            />
            <FieldDescription>
              {confirmWordHint ?? "标识区分大小写；确认后不可撤销。"}
            </FieldDescription>
          </Field>
        ) : null}
        <AlertDialogFooter>
          <AlertDialogCancel>取消</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={!confirmed || pending}
            onClick={onConfirm}
          >
            {confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
