// FDE2E Hive web —— accounts 「打开应用」入口动作（我的应用/首页共用）
//
// 按 app-entry 解析结果渲染真实可达入口：外部产品 origin / accounts 路由 / hive 管理端 /
// 停止服务状态页；不可用或未知 key 不渲染按钮，避免 404 死链。
import { Link } from "react-router";

import { Button } from "@/components/ui/button";
import { resolveAppEntry, safeExternalHref } from "@/lib/app-entry";
import type { MyApp } from "@/lib/api";
import type { Entry } from "@/lib/entry";

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

export function AppEntryAction({
  app,
  entry,
  isInternalAdmin,
  isInternal,
  touchClassName = TOUCH_BUTTON,
}: {
  app: Pick<MyApp, "key" | "state" | "entryUrl">;
  entry?: Entry;
  isInternalAdmin?: boolean;
  isInternal?: boolean;
  touchClassName?: string;
}) {
  const resolution = resolveAppEntry(app, {
    ...(entry ? { entry } : {}),
    ...(isInternalAdmin !== undefined ? { isInternalAdmin } : {}),
    ...(isInternal !== undefined ? { isInternal } : {}),
  });
  if (resolution.kind === "external") {
    const href = safeExternalHref(resolution.href);
    if (!href) return null;
    return (
      <Button
        variant="outline"
        size="sm"
        className={touchClassName}
        render={<a href={href} />}
        nativeButton={false}
      >
        打开
      </Button>
    );
  }
  if (resolution.kind === "hive") {
    const href = safeExternalHref(resolution.href);
    if (!href) return null;
    return (
      <Button
        variant="outline"
        size="sm"
        className={touchClassName}
        render={<a href={href} />}
        nativeButton={false}
      >
        打开
      </Button>
    );
  }
  if (resolution.kind === "route") {
    return (
      <Button
        variant="outline"
        size="sm"
        className={touchClassName}
        render={<Link to={resolution.to} />}
        nativeButton={false}
      >
        打开
      </Button>
    );
  }
  if (resolution.kind === "stopped") {
    return (
      <Button
        variant="outline"
        size="sm"
        className={touchClassName}
        render={<Link to={resolution.to} />}
        nativeButton={false}
      >
        查看状态
      </Button>
    );
  }
  /* unavailable / unknown：不渲染按钮或链接。 */
  return null;
}
