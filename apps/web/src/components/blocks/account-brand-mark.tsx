// FDE2E Hive web —— accounts 站点图标（AccountBrandMark）
//
// accounts 入口（account.fde2e.com）的品牌标识：账号站点图标（需求 4）。
// 图源＝`/account-icon/icon-256.png`（构建时由 `apps/web/public/account-icon/` 提供：
// `icon-256.png` 主标、`icon-64.png`、`icon-32.png` favicon、`apple-touch-icon.png`）。
// 资源缺失或加载失败时回退既有 BrandMark（lucide ShapesIcon tile），不出现破图。
// hive 入口（hive.fde2e.com）继续使用 BrandMark（Hive 管理端品牌），不走本组件。
import { useState } from "react";

import { BrandMark } from "@/components/blocks/brand-mark";
import { cn } from "@/lib/utils";

/** 账号站点图标主标（256px，供 32–56px 展示与 DPR 2 清晰度）。 */
export const ACCOUNT_ICON_SRC = "/account-icon/icon-256.png";

export function AccountBrandMark({
  className,
  alt = "",
}: {
  className?: string;
  /** 默认装饰性（相邻文本承担品牌名称）；独立展示时传「FDE2E 账号」。 */
  alt?: string;
}) {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return <BrandMark className={cn("size-8", className)} />;
  }
  return (
    <img
      data-slot="account-brand-mark"
      src={ACCOUNT_ICON_SRC}
      alt={alt}
      width={256}
      height={256}
      decoding="async"
      draggable={false}
      className={cn("size-8 shrink-0 rounded-lg object-cover", className)}
      onError={() => setFailed(true)}
    />
  );
}
