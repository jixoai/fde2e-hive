// FDE2E Hive web —— 键盘快捷键说明（design §3.4 / spec console-ux「键盘可达与焦点管理」）
//
// 全局 `?` 打开（输入态不触发）；面板本身是官方 Dialog（focus trap、Esc 关闭、焦点归还）。
// 命令面板（⌘K）里也有入口，保证鼠标用户可发现。快捷键清单只列真实实现的键位。
import { useEffect } from "react";
import { KeyboardIcon } from "lucide-react";

import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Kbd, KbdGroup } from "@/components/ui/kbd";

const SHORTCUTS: ReadonlyArray<{ keys: string[]; label: string }> = [
  { keys: ["⌘", "K"], label: "打开命令面板（Windows / Linux 用 Ctrl+K）" },
  { keys: ["?"], label: "打开本快捷键说明" },
  { keys: ["Esc"], label: "关闭浮层，并把焦点归还触发元素" },
  { keys: ["Tab"], label: "移动到下一个可聚焦元素（Shift+Tab 反向）" },
  { keys: ["↑", "↓"], label: "在菜单与命令面板结果中移动" },
  { keys: ["Enter"], label: "激活选中项或提交表单" },
];

/** 在非输入态按下 `?` 时打开快捷键说明。 */
export function useShortcutHelpHotkey(onOpen: () => void) {
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
      if (event.key !== "?") return;
      const target = event.target;
      if (
        target instanceof HTMLElement &&
        target.closest("input, textarea, select, [contenteditable='true']")
      ) {
        return;
      }
      event.preventDefault();
      onOpen();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [onOpen]);
}

export function ShortcutHelp({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <KeyboardIcon aria-hidden />
            键盘快捷键
          </DialogTitle>
          <DialogDescription>
            控制台全部操作都可用键盘完成；下表是可直接使用的全局键位。
          </DialogDescription>
        </DialogHeader>
        <dl className="flex flex-col gap-2">
          {SHORTCUTS.map((shortcut) => (
            <div
              key={shortcut.label}
              className="flex items-center justify-between gap-4 rounded-md border px-3 py-2 text-sm"
            >
              <dt className="text-muted-foreground">{shortcut.label}</dt>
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
      </DialogContent>
    </Dialog>
  );
}
