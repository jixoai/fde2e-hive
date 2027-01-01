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
  const dataScrollable = body?.getAttribute("data-scrollable") ?? null;
  const scrollable = dataScrollable === "true";
  const bodyHasClass = (name: string) => Boolean(body?.classList.contains(name));
  return {
    content,
    header,
    body,
    footer,
    isSplit: content?.getAttribute("data-layout") === "split",
    dataScrollable,
    scrollable,
    headerHasPadding: Boolean(
      header?.classList.contains("px-4") &&
        header?.classList.contains("pt-4") &&
        header?.classList.contains("pb-2"),
    ),
    headerShrink0: Boolean(header?.classList.contains("shrink-0")),
    bodyIsScrollContainer: Boolean(
      bodyHasClass("min-h-0") &&
        bodyHasClass("flex-1") &&
        (scrollable
          ? bodyHasClass("overflow-y-auto") && !bodyHasClass("overflow-hidden")
          : bodyHasClass("overflow-hidden") && !bodyHasClass("overflow-y-auto")),
    ),
    bodyNoOverflowHidden: Boolean(scrollable && body && !bodyHasClass("overflow-hidden")),
    bodyHasPadding: Boolean(bodyHasClass("px-4") && bodyHasClass("py-2")),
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
      info.dataScrollable === "true" &&
      Boolean(info.header) &&
      Boolean(info.body) &&
      Boolean(info.footer) &&
      info.scrollable &&
      info.headerHasPadding &&
      info.headerShrink0 &&
      info.bodyIsScrollContainer &&
      info.bodyNoOverflowHidden &&
      info.bodyHasPadding &&
      info.footerFixed &&
      info.footerNoNegativeMargin,
  };
}
