// FDE2E Hive web —— AccountBrandMark 单测（img 渲染 + onError 回退 BrandMark）
import { describe, expect, it } from "vitest";
import { fireEvent, render } from "@testing-library/react";

import { AccountBrandMark, ACCOUNT_ICON_SRC } from "@/components/blocks/account-brand-mark";

describe("AccountBrandMark", () => {
  it("渲染账号站点图标 img（alt 属性存在，默认装饰性）", () => {
    const { container } = render(<AccountBrandMark />);
    const img = container.querySelector('img[data-slot="account-brand-mark"]');
    expect(img).not.toBeNull();
    expect(img?.getAttribute("src")).toBe(ACCOUNT_ICON_SRC);
    expect(img?.getAttribute("src")).toBe("/account-icon/icon-256.png");
    expect(img?.getAttribute("alt")).toBe("");
    expect(container.querySelector('[data-slot="brand-mark"]')).toBeNull();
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
