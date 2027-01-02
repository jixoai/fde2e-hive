// FDE2E Hive web —— accounts 站点图标（AccountBrandMark）
//
// accounts 入口（account.fde2e.com）的品牌标识：账号站点图标（需求 4）。
// 图源＝`/account-icon/icon-256.png`（`srcset` 同时引用 `icon-64.png` 小档；assets 由
// `apps/web/public/account-icon/` 提供：`icon-256.png` 主标、`icon-64.png`、`icon-32.png`
// favicon、`apple-touch-icon.png`）。
// 资产本身已是 FDE2E 企业 LOGO 的预成型超椭圆瓦片（透明角）：img MUST NOT 叠 rounded-*/
// overflow-hidden 二次裁剪，形状交给资产自身，object-contain 保持完整轮廓。
// 资源缺失或加载失败时回退既有 BrandMark（lucide ShapesIcon tile，保留自身 tile 圆角），不出现破图。
// hive 入口（hive.fde2e.com）继续使用 BrandMark（Hive 管理端品牌），不走本组件。
import { useState } from "react";

import { BrandMark } from "@/components/blocks/brand-mark";
import { cn } from "@/lib/utils";

/** 账号站点图标主标（256px，供 32–56px 展示与 DPR 2 清晰度）。 */
export const ACCOUNT_ICON_SRC = "/account-icon/icon-256.png";
/** 账号站点图标小档（64px，2x 屏的 32 逻辑像素位；随 srcset 下发，避免大档浪费）。 */
export const ACCOUNT_ICON_SMALL_SRC = "/account-icon/icon-64.png";
/** 品牌位默认渲染宽（32px 逻辑）→ 由 srcset 选 64 档；更大尺寸自然取 256 档。
 *  width 描述子＝图像固有像素宽（icon-64.png=64w、icon-256.png=256w）。 */
export const ACCOUNT_ICON_SRCSET = `${ACCOUNT_ICON_SMALL_SRC} 64w, ${ACCOUNT_ICON_SRC} 256w`;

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
      srcSet={ACCOUNT_ICON_SRCSET}
      sizes="32px"
      alt={alt}
      width={256}
      height={256}
      decoding="async"
      draggable={false}
      className={cn("size-8 shrink-0 object-contain", className)}
      onError={() => setFailed(true)}
    />
  );
}
