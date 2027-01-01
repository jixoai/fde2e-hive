import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { KeyboardShortcutsDialog, WEBMAIL_SHORTCUTS } from "./shortcuts-dialog";
import { splitDialogSummary } from "@/test/dialog-layout";

describe("KeyboardShortcutsDialog", () => {
  it("列出全部快捷键且唯一", () => {
    expect(new Set(WEBMAIL_SHORTCUTS.map((shortcut) => shortcut.keys.join("+"))).size).toBe(
      WEBMAIL_SHORTCUTS.length,
    );
    for (const key of ["c", "r", "f", "j", "k", "e", "#", "/", "?"]) {
      expect(WEBMAIL_SHORTCUTS.some((shortcut) => shortcut.keys.includes(key))).toBe(true);
    }
  });

  it("打开时渲染每条说明与按键", () => {
    render(<KeyboardShortcutsDialog open onOpenChange={() => {}} />);
    expect(screen.getByRole("heading", { name: "键盘快捷键" })).toBeInTheDocument();
    for (const shortcut of WEBMAIL_SHORTCUTS) {
      expect(screen.getByText(shortcut.description)).toBeInTheDocument();
      for (const key of shortcut.keys) {
        expect(screen.getAllByText(key).length).toBeGreaterThan(0);
      }
    }
  });

describe("KeyboardShortcutsDialog · 三段标准布局", () => {
  it("为 split 布局：header 固定、DialogBody 可滚动（无 footer）", () => {
    render(<KeyboardShortcutsDialog open onOpenChange={() => {}} />);
    const dialog = screen.getByRole("dialog");
    const info = splitDialogSummary(dialog);
    expect(info.isSplit).toBe(true);
    expect(info.headerHasPadding).toBe(true);
    expect(info.bodyIsScrollContainer).toBe(true);
    expect(info.bodyHasPadding).toBe(true);
    expect(info.footer).toBeNull();
  });
});

});
