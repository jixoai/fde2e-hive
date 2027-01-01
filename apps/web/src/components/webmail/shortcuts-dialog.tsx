// FDE2E Hive web —— Webmail 键盘快捷键帮助
//
// 快捷键是渐进披露能力：侧栏入口 + `?` 打开同一面板，只读展示，不改变任何
// 邮件状态。输入框/弹窗内的按键仍由控件自己处理（工作区 keydown 已排除）。
import { KeyboardIcon } from "lucide-react";

import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Kbd, KbdGroup } from "@/components/ui/kbd";

export type WebmailShortcut = {
  keys: string[];
  description: string;
};

export const WEBMAIL_SHORTCUTS: WebmailShortcut[] = [
  { keys: ["c"], description: "写邮件" },
  { keys: ["r"], description: "回复当前邮件" },
  { keys: ["f"], description: "转发当前邮件" },
  { keys: ["j"], description: "下一封" },
  { keys: ["k"], description: "上一封" },
  { keys: ["e"], description: "归档当前邮件" },
  { keys: ["#"], description: "移入垃圾箱" },
  { keys: ["/"], description: "聚焦搜索" },
  { keys: ["?"], description: "打开全局快捷键说明" },
  { keys: ["Esc"], description: "关闭写信或帮助" },
];

export function KeyboardShortcutsDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent layout="split" className="max-w-md">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2 text-base">
            <KeyboardIcon className="size-4 text-muted-foreground" />
            键盘快捷键
          </DialogTitle>
          <DialogDescription>
            列表聚焦时可用；输入框和写信弹窗内不会劫持按键。按 ? 可打开全局快捷键说明。
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
        <dl className="grid gap-1" aria-label="快捷键列表">
          {WEBMAIL_SHORTCUTS.map((shortcut) => (
            <div
              key={shortcut.keys.join("+")}
              className="flex items-center justify-between gap-4 rounded-md px-2 py-1.5 odd:bg-muted/40"
            >
              <dt className="text-sm text-muted-foreground">{shortcut.description}</dt>
              <dd>
                <KbdGroup>
                  {shortcut.keys.map((key) => (
                    <Kbd key={key}>{key}</Kbd>
                  ))}
                </KbdGroup>
              </dd>
            </div>
          ))}
        </dl>
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}
