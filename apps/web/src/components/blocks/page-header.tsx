// FDE2E Hive web —— PageHeader（页面身份注册 + 内容区操作条）
//
// 形态（change feat-hive-topbar-page-header）：
// - 页面身份（分组面包屑 + h1 页面标题 + 动态事实 meta）统一渲染在 topbar；本组件通过
//   `PageChromeProvider` 注册标题/meta，卸载时只清理自己的注册 id（回落到 ROUTE_META 标题）；
// - 内容区不再有标题行/说明句/眉标：本组件只渲染可选动作条（`data-slot="page-header"`）；
//   有 Toolbar 的列表页应把动作并入 Toolbar，无 Toolbar 页面才用动作条；
// - 无 Provider（独立挂载/单测）时只渲染动作条，不报错、不复制标题。
import { useId, useLayoutEffect, type ReactNode } from "react";

import { flattenText, usePageChrome } from "@/components/blocks/page-chrome";
import { cn } from "@/lib/utils";

export type PageHeaderProps = {
  /** 页面主标题（进入顶栏 `<h1 id="page-title">`）。 */
  title: ReactNode;
  /** 标题纯文本覆盖（非字符串标题自动 flatten，复杂拼装时可显式给全名用于 title 提示）。 */
  titleText?: string;
  /** 动态事实（数量统计、作用域、appid/角色等）；不接受静态功能说明句。 */
  meta?: ReactNode;
  /** meta 纯文本覆盖（用于 title 提示与窄屏截断后的可读全文）。 */
  metaText?: string;
  /** 页面操作动作（留在内容区；列表页优先并入 Toolbar）。 */
  actions?: ReactNode;
  className?: string;
};

export function PageHeader({ title, titleText, meta, metaText, actions, className }: PageHeaderProps) {
  const chrome = usePageChrome();
  const id = useId();
  const resolvedTitleText = titleText ?? flattenText(title);
  const resolvedMetaText = metaText ?? flattenText(meta);

  /* 拆成两个 effect：身份更新随渲染依赖走；清理只在卸载/id 变化时执行，保证注册次序稳定。 */
  useLayoutEffect(() => {
    chrome?.register(id, {
      title,
      titleText: resolvedTitleText,
      meta,
      metaText: resolvedMetaText,
    });
  }, [chrome, id, title, resolvedTitleText, meta, resolvedMetaText]);
  useLayoutEffect(() => {
    return () => chrome?.unregister(id);
  }, [chrome, id]);

  if (!actions) return null;
  return (
    <div
      data-slot="page-header"
      className={cn("flex flex-wrap items-center justify-end gap-2 max-sm:*:flex-1", className)}
    >
      {actions}
    </div>
  );
}
