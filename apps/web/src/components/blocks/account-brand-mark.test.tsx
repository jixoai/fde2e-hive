// FDE2E Hive web —— AccountBrandMark 单测（img 渲染 + onError 回退 BrandMark）
import { describe, expect, it } from "vitest";
import { fireEvent, render } from "@testing-library/react";

import {
  ACCOUNT_ICON_SMALL_SRC,
  ACCOUNT_ICON_SRC,
  AccountBrandMark,
} from "@/components/blocks/account-brand-mark";

describe("AccountBrandMark", () => {
  it("渲染账号站点图标 img（alt 属性存在，默认装饰性）", () => {
    const { container } = render(<AccountBrandMark />);
    const img = container.querySelector('img[data-slot="account-brand-mark"]');
    expect(img).not.toBeNull();
    expect(img?.getAttribute("src")).toBe(ACCOUNT_ICON_SRC);
    expect(img?.getAttribute("src")).toBe("/account-icon/icon-256.png");
    expect(img?.getAttribute("alt")).toBe("");
    expect(container.querySelector('[data-slot="brand-mark"]')).toBeNull();
    /* 小档通过 srcset 下发（icon-64 有引用，2x 32px 位不拉 256 档）；sizes 声明 32px 逻辑宽。 */
    expect(img?.getAttribute("srcset")).toBe(`${ACCOUNT_ICON_SMALL_SRC} 64w, ${ACCOUNT_ICON_SRC} 256w`);
    expect(img?.getAttribute("srcset")).toContain("/account-icon/icon-64.png");
    expect(img?.getAttribute("sizes")).toBe("32px");
  });

  it("img 不叠圆角裁剪：无 rounded-*、object-contain、显式宽高（资产自带超椭圆）", () => {
    const { container } = render(<AccountBrandMark className="size-9" />);
    const img = container.querySelector('img[data-slot="account-brand-mark"]');
    expect(img).not.toBeNull();
    /* 预成型超椭圆资产：不得 rounded-* / overflow-hidden 二次裁剪，形状交给资产自身透明角。 */
    expect(img?.className).not.toMatch(/\brounded(-[a-z0-9]+)?\b/);
    expect(img?.className).toContain("object-contain");
    expect(img?.className).not.toContain("object-cover");
    expect(img?.className).toContain("size-9");
    expect(img?.getAttribute("width")).toBe("256");
    expect(img?.getAttribute("height")).toBe("256");
    /* 语义：从 img 到直接品牌壳层（header/链接/tile 祖先）之间无 overflow-hidden 裁剪容器
       （Card 等页面布局容器不计；侧栏品牌按钮另行在 app-sidebar.test 断言）。 */
    for (let node = img?.parentElement ?? null; node; node = node.parentElement) {
      expect(node.className).not.toContain("overflow-hidden");
      if (node.tagName === "HEADER" || node.tagName === "A") break;
    }
    /* 类名不含任何裁剪 token，computed border-radius 为 0（jsdom 不解析 Tailwind，直接查类）。 */
    expect(img?.getAttribute("class")).not.toContain("overflow-hidden");
  });

  it("传入 alt 时透传给 img", () => {
    const { container } = render(<AccountBrandMark alt="FDE2E 账号" />);
    expect(container.querySelector('img[data-slot="account-brand-mark"]')?.getAttribute("alt")).toBe(
      "FDE2E 账号",
    );
  });

  it("图片加载失败 onError → 回退 BrandMark（ShapesIcon tile），不显示破图", () => {
    const { container } = render(<AccountBrandMark />);
    const img = container.querySelector('img[data-slot="account-brand-mark"]');
    expect(img).not.toBeNull();
    fireEvent.error(img as Element);
    expect(container.querySelector('img[data-slot="account-brand-mark"]')).toBeNull();
    const fallback = container.querySelector('[data-slot="brand-mark"]');
    expect(fallback).not.toBeNull();
    expect(fallback?.querySelector("svg")).not.toBeNull();
  });
});
