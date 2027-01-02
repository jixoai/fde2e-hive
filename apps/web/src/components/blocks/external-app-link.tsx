// FDE2E Hive web —— 外部应用目录标准件（外链跳转 + 卡片布局）
//
// Owner 2027-01-02：「应用目录主要是提供外部跳转链接」。所有外部应用入口统一经本组件渲染：
// - 外链 `a` MUST 带 `target="_blank"` 与 `rel="noopener noreferrer"`（lint `agent-ui/external-link-rel`
//   要求；业务页面不得裸写 `<a target="_blank">`）；
// - 主操作使用官方 Button（`nativeButton={false}` + `render={<a/>}`），触控面
//   `max-md:h-11 pointer-coarse:h-11`（44px）；
// - 卡片头部 `AppIcon appKey`（装饰性 aria-hidden）位于名称前，名称可收缩换行，390 不溢出；
// - 只用 shadcn 官方 Card/Button 与主题令牌，不手写仿制容器/按钮/图标。
import { ExternalLinkIcon } from "lucide-react";

import { AppIcon } from "@/components/blocks/app-icon";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";

/** 外链 rel 标准值：新标签打开不得把 opener 交给目标站点。 */
export const EXTERNAL_LINK_REL = "noopener noreferrer";

/** 触控面标准类（<md 与 pointer:coarse 高度 44px）。 */
export const EXTERNAL_LINK_TOUCH = "max-md:h-11 pointer-coarse:h-11";

/**
 * 标准外链按钮：官方 Button 渲染为 `<a href target="_blank" rel="noopener noreferrer">`。
 * href 为空（非法/非 https）时返回 null，不产生死链。
 */
export function ExternalAppLink({
  href,
  label = "打开",
  ariaLabel,
  variant = "default",
  className,
}: {
  /** 已校验的 https 外部地址；null 时不渲染。 */
  href: string | null;
  /** 可见按钮文本。 */
  label?: string;
  /** 可访问名（如「打开 Chat」），缺省回退可见文本。 */
  ariaLabel?: string;
  variant?: "default" | "outline";
  className?: string;
}) {
  if (!href) return null;
  return (
    <Button
      variant={variant}
      className={cn(EXTERNAL_LINK_TOUCH, className)}
      render={<a href={href} target="_blank" rel={EXTERNAL_LINK_REL} />}
      nativeButton={false}
      aria-label={ariaLabel ?? label}
    >
      <ExternalLinkIcon data-icon="inline-start" />
      {label}
    </Button>
  );
}

/**
 * 外部应用目录卡片：图标 + 名称 + 分类 + 描述 + 外链「打开」。
 * 不渲染任何内部 Hive 应用管理入口（管理迁至 /apps/manage）。
 */
export function AppDirectoryCard({
  appKey,
  name,
  description,
  categoryLabel,
  href,
}: {
  appKey: string;
  name: string;
  description: string;
  categoryLabel: string;
  href: string | null;
}) {
  return (
    <Card size="sm" data-glass="flat" data-app-key={appKey}>
      <CardHeader>
        <div className="flex items-start gap-3">
          <AppIcon appKey={appKey} />
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <CardTitle className="min-w-0 break-words">{name}</CardTitle>
            <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
              <span>{categoryLabel}</span>
            </div>
          </div>
        </div>
      </CardHeader>
      <CardContent>
        <p className="text-sm text-muted-foreground">{description}</p>
      </CardContent>
      <CardFooter>
        <ExternalAppLink href={href} ariaLabel={`打开 ${name}`} />
      </CardFooter>
    </Card>
  );
}
