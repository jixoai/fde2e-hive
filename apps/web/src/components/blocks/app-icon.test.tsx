// FDE2E Hive web —— AppIcon 单测（超椭圆母图不叠圆角/任何路径不画圆角底片 / inline 形态）
import { describe, expect, it } from "vitest";
import { fireEvent, render } from "@testing-library/react";

import { AppIcon } from "@/components/blocks/app-icon";

const ROUNDED_RE = /\brounded(-[a-z0-9]+)?\b/;

describe("AppIcon", () => {
  it("有母图：外层无 overflow-hidden/rounded-*，img 无 rounded-* 且 object-contain", () => {
    const { container } = render(<AppIcon appKey="chat" iconSize={128} className="size-12" />);
    const tile = container.querySelector('[data-slot="app-icon"]');
    const img = tile?.querySelector("img");
    expect(tile).not.toBeNull();
    expect(img).not.toBeNull();
    expect(tile?.getAttribute("data-image")).toBe("true");
    expect(tile?.className).not.toContain("overflow-hidden");
    expect(tile?.className).not.toMatch(ROUNDED_RE);
    expect(tile?.className).not.toContain("glass-control");
    expect(tile?.className).toContain("size-12");
    expect(img?.className).not.toMatch(ROUNDED_RE);
    expect(img?.className).toContain("object-contain");
    expect(img?.className).not.toContain("object-cover");
    /* 语义：img 到直接图标壳层 [data-slot=app-icon] 之间无 overflow-hidden（Card 等布局容器不计）。 */
    for (let node = img?.parentElement ?? null; node && node !== tile; node = node.parentElement) {
      expect(node.className).not.toContain("overflow-hidden");
    }
    expect(img?.getAttribute("src")).toBe("https://center.fde2e.com/icons/chat/128.png");
  });

  it("无母图 key：仅渲染裸 lucide 字形（无底片、无圆角、无内距）", () => {
    const { container } = render(<AppIcon appKey="bugsink" />);
    const tile = container.querySelector('[data-slot="app-icon"]');
    expect(tile?.querySelector("img")).toBeNull();
    expect(tile?.querySelector("svg")).not.toBeNull();
    expect(tile?.getAttribute("data-image")).toBe("false");
    /* 超椭圆规范：字形兜底也不画圆角底片。 */
    expect(tile?.className).not.toMatch(ROUNDED_RE);
    expect(tile?.className).not.toContain("glass-control");
    expect(tile?.className).not.toContain("bg-(");
    expect(tile?.className).not.toContain("overflow-hidden");
    expect(tile?.querySelector("svg")?.getAttribute("class")).toContain("size-1/2");
  });

  it("有母图但加载失败：切回裸字形（img 卸载、无圆角/底片）", () => {
    const { container } = render(<AppIcon appKey="chat" />);
    const img = container.querySelector('[data-slot="app-icon"] img');
    expect(img).not.toBeNull();
    fireEvent.error(img as Element);
    const tile = container.querySelector('[data-slot="app-icon"]');
    expect(tile?.querySelector("img")).toBeNull();
    expect(tile?.querySelector("svg")).not.toBeNull();
    expect(tile?.getAttribute("data-image")).toBe("false");
    expect(tile?.className).not.toMatch(ROUNDED_RE);
    expect(tile?.className).not.toContain("glass-control");
  });

  it("inline 形态：容器 size-4（可被 className 覆盖）、图片走 32 档、无底无内距", () => {
    const { container } = render(<AppIcon appKey="chat" inline />);
    const tile = container.querySelector('[data-slot="app-icon"]');
    const img = tile?.querySelector("img");
    expect(tile?.className).toContain("size-4");
    expect(tile?.className).not.toContain("size-10");
    expect(tile?.className).not.toContain("p-");
    expect(tile?.className).not.toContain("glass-control");
    expect(tile?.className).not.toMatch(ROUNDED_RE);
    expect(img?.getAttribute("src")).toBe("https://center.fde2e.com/icons/chat/32.png");
    expect(img?.className).toContain("object-contain");
  });

  it("inline 无母图：字形 size-full；className 可覆盖容器尺寸", () => {
    const { container } = render(<AppIcon appKey="bugsink" inline className="size-5" />);
    const tile = container.querySelector('[data-slot="app-icon"]');
    const svg = tile?.querySelector("svg");
    expect(tile?.className).toContain("size-5");
    expect(tile?.className).not.toContain("size-4");
    expect(svg?.getAttribute("class")).toContain("size-full");
    expect(tile?.className).not.toMatch(ROUNDED_RE);
    expect(tile?.className).not.toContain("glass-control");
  });

  it("显式 src（应用中心本地预览/中心母图）：走同一无裁剪图片路径，失败回退字形", () => {
    const { container } = render(
      <AppIcon appKey="custom" src="https://center.fde2e.com/icons/custom/64.png" />,
    );
    const tile = container.querySelector('[data-slot="app-icon"]');
    const img = tile?.querySelector("img");
    expect(img?.getAttribute("src")).toBe("https://center.fde2e.com/icons/custom/64.png");
    expect(tile?.getAttribute("data-image")).toBe("true");
    expect(tile?.className).not.toMatch(ROUNDED_RE);
    expect(tile?.className).not.toContain("overflow-hidden");
    fireEvent.error(img as Element);
    expect(container.querySelector('[data-slot="app-icon"] img')).toBeNull();
    expect(container.querySelector('[data-slot="app-icon"] svg')).not.toBeNull();
  });
});
