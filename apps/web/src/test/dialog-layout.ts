// FDE2E Hive web —— Dialog 三段标准布局测试辅助（change feat-hive-dialog-layout-standard）
//
// 供受影响页面断言：split 对话框的 header 固定 / DialogBody 唯一滚动 / footer 固定 /
// 三段内距齐备 / 官方类名（无人工抵消负 margin）。返回结构便于按需断言细节。
export function inspectSplitDialog(dialog: HTMLElement) {
  const content = (
    dialog.matches('[data-slot="dialog-content"]')
      ? dialog
      : dialog.closest('[data-slot="dialog-content"]')
  ) as HTMLElement | null;
  const header = content?.querySelector('[data-slot="dialog-header"]') as HTMLElement | null;
  const body = content?.querySelector('[data-slot="dialog-body"]') as HTMLElement | null;
  const footer = content?.querySelector('[data-slot="dialog-footer"]') as HTMLElement | null;
  const scrollable = body?.getAttribute("data-scrollable") === "true";
  return {
    content,
    header,
    body,
    footer,
    isSplit: content?.getAttribute("data-layout") === "split",
    scrollable,
    headerHasPadding: Boolean(
      header?.classList.contains("px-4") &&
        header?.classList.contains("pt-4") &&
        header?.classList.contains("pb-2"),
    ),
    headerShrink0: Boolean(header?.classList.contains("shrink-0")),
    bodyIsScrollContainer: Boolean(
      body?.classList.contains("min-h-0") &&
        body?.classList.contains("flex-1") &&
        (scrollable
          ? body?.classList.contains("overflow-y-auto") ||
            (body?.className.includes("overflow-y-auto") ?? false) ||
            (body?.className.includes("overflow-hidden") ?? false)
          : true),
    ),
    bodyHasPadding: Boolean(
      body?.classList.contains("px-4") && body?.classList.contains("py-2"),
    ),
    footerFixed: Boolean(
      footer?.classList.contains("shrink-0") &&
        footer?.classList.contains("border-t") &&
        footer?.classList.contains("bg-muted/50") &&
        footer?.classList.contains("p-4"),
    ),
    footerNoNegativeMargin: Boolean(
      footer && !footer.className.includes("-mx-4") && !footer.className.includes("-mb-4"),
    ),
  };
}

/** 对标准三段对话框做统一断言（预期全部为 true）。 */
export function splitDialogSummary(dialog: HTMLElement) {
  const info = inspectSplitDialog(dialog);
  return {
    ...info,
    allOk:
      info.isSplit &&
      Boolean(info.header) &&
      Boolean(info.body) &&
      Boolean(info.footer) &&
      info.scrollable &&
      info.headerHasPadding &&
      info.headerShrink0 &&
      info.bodyIsScrollContainer &&
      info.bodyHasPadding &&
      info.footerFixed &&
      info.footerNoNegativeMargin,
  };
}
