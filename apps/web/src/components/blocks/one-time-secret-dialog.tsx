// FDE2E Hive web —— 一次性凭据对话框（design §6 `OneTimeSecretDialog`，tasks B4）
//
// 收编 5 套现有一次性对话框（frpc 配置 / 内部开号初始密码 / 子账号初始密码 /
// 重置密码 / 令牌明文；邀请注册创建可复用同形态）。统一结构：
//   DialogHeader（标题/说明）→ Alert「仅显示一次」→ 只读字段列表（每个字段带复制）
//   → 可选附加内容（如令牌 verify 面板）→ Footer「完成」。
//
// 纪律：Dialog/Alert/Field/InputGroup/Textarea/Button 全部官方件组合；不覆盖官方几何，
// 不硬编码颜色。字段值只读展示，关闭后不可再查看（服务端不再返回明文）。
import type * as React from "react";
import { useId } from "react";
import { TriangleAlertIcon } from "lucide-react";

import { CopyButton } from "@/components/blocks/copy-button";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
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
import { Field, FieldLabel } from "@/components/ui/field";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Textarea } from "@/components/ui/textarea";
import { cn } from "@/lib/utils";

/** 一次性明文里的单个字段。 */
export type OneTimeSecretField = {
  /** 字段名（如「初始密码」「frpc 配置」）。 */
  label: string;
  /** 完整值（复制目标；不截断）。 */
  value: string;
  /** 等宽展示，默认 true（凭据/配置/标识）。 */
  mono?: boolean;
  /** 多行长文本（frpc 配置等）：用 Textarea 而不是单行输入。 */
  multiline?: boolean;
  /** 复制按钮读屏名；默认「复制{label}」。例如 label=「令牌明文」而 copyLabel=「复制令牌」。 */
  copyLabel?: string;
};

/** 警示默认文案（可通过 `note` 覆盖）。 */
export const ONE_TIME_SECRET_DEFAULT_NOTE =
  "关闭后无法再次查看，请复制并通过安全渠道妥善保存；遗失后只能重新创建或重置。";

export type OneTimeSecretDialogProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: React.ReactNode;
  description?: React.ReactNode;
  fields: ReadonlyArray<OneTimeSecretField>;
  /** 「仅显示一次」Alert 的标题（默认「仅显示一次」；邀请注册等可改为「请安全送达」）。 */
  alertTitle?: React.ReactNode;
  /** 「仅显示一次」Alert 的说明文案（默认见 ONE_TIME_SECRET_DEFAULT_NOTE）。 */
  note?: React.ReactNode;
  /** 「仅显示一次」Alert 下方的附加内容（如令牌 verify 面板、操作提示）。 */
  children?: React.ReactNode;
  /** Footer 主按钮文案（默认「完成」）。 */
  confirmLabel?: string;
  /** Dialog 宽度等覆盖（如 frpc 配置需要更宽）；仍受官方 `sm:max-w-*` 令牌约束。 */
  contentClassName?: string;
};

/**
 * 一次性凭据对话框：所有字段只读 + 每字段独立复制 + 「仅显示一次」警示。
 * 不持有数据副本：`open=false` 时由调用方清空结果，组件不缓存明文。
 */
export function OneTimeSecretDialog({
  open,
  onOpenChange,
  title,
  description,
  fields,
  alertTitle = "仅显示一次",
  note,
  children,
  confirmLabel = "完成",
  contentClassName,
}: OneTimeSecretDialogProps) {
  const baseId = useId();

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {/* 长 frpc 配置（含 200+ 字符令牌行）会把弹窗撑出视口：三段布局（header/body/footer），
          仅 body 滚动，底部按钮始终固定可达（change feat-hive-dialog-layout-standard）。 */}
      <DialogContent
        layout="split"
        className={cn("sm:max-w-xl", contentClassName)}
      >
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {description ? <DialogDescription>{description}</DialogDescription> : null}
        </DialogHeader>

        <DialogBody className="flex flex-col gap-4">
          <Alert>
            <TriangleAlertIcon />
            <AlertTitle>{alertTitle}</AlertTitle>
            <AlertDescription>{note ?? ONE_TIME_SECRET_DEFAULT_NOTE}</AlertDescription>
          </Alert>

          {fields.length > 0 ? (
            <div className="flex flex-col gap-4">
              {fields.map((field, index) => {
                const id = `${baseId}-${index}`;
                const mono = field.mono ?? true;
                const copyLabel = field.copyLabel ?? `复制${field.label}`;

                if (field.multiline) {
                  return (
                    <Field key={id}>
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <FieldLabel htmlFor={id}>{field.label}</FieldLabel>
                        <CopyButton
                          value={field.value}
                          label={copyLabel}
                          size="xs"
                          variant="ghost"
                          showLabel
                          className="max-md:min-h-11 pointer-coarse:min-h-11"
                        />
                      </div>
                      <Textarea
                        id={id}
                        readOnly
                        value={field.value}
                        aria-label={field.label}
                        className={
                          mono
                            ? "max-h-64 overflow-y-auto font-mono"
                            : "max-h-64 overflow-y-auto"
                        }
                      />
                    </Field>
                  );
                }

                return (
                  <Field key={id}>
                    <FieldLabel htmlFor={id}>{field.label}</FieldLabel>
                    <InputGroup>
                      <InputGroupInput
                        id={id}
                        readOnly
                        value={field.value}
                        aria-label={field.label}
                        className={mono ? "font-mono" : undefined}
                        /* 长凭据失焦后重新聚焦时不要滚到尾部（从开头读前缀更安全）。 */
                        onFocus={(event) => {
                          event.currentTarget.setSelectionRange(0, 0);
                          event.currentTarget.scrollLeft = 0;
                        }}
                      />
                      <InputGroupAddon align="inline-end">
                        <CopyButton
                          value={field.value}
                          label={copyLabel}
                          size="xs"
                          variant="ghost"
                          showLabel
                          className="max-md:min-h-11 pointer-coarse:min-h-11"
                        />
                      </InputGroupAddon>
                    </InputGroup>
                  </Field>
                );
              })}
            </div>
          ) : null}

          {children ? <div className="flex flex-col gap-3">{children}</div> : null}
        </DialogBody>

        <DialogFooter>
          <Button className="max-md:min-h-11 pointer-coarse:min-h-11" onClick={() => onOpenChange(false)}>
            {confirmLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
