// FDE2E Hive web —— AppIcon 单测（有母图不二次圆角裁剪 / 无母图与失败回退字形 tile）
import { describe, expect, it } from "vitest";
import { fireEvent, render } from "@testing-library/react";

import { AppIcon } from "@/components/blocks/app-icon";

describe("AppIcon", () => {
  it("有母图：外层无 overflow-hidden/rounded-*，img 无 rounded-* 且 object-contain", () => {
    const { container } = render(<AppIcon appKey="chat" iconSize={128} className="size-12" />);
    const tile = container.querySelector('[data-slot="app-icon"]');
    const img = tile?.querySelector("img");
    expect(tile).not.toBeNull();
    expect(img).not.toBeNull();
    expect(tile?.getAttribute("data-image")).toBe("true");
    /* 旧代码：外层 glass-control overflow-hidden rounded-xl、img rounded-xl object-cover。 */
    expect(tile?.className).not.toContain("overflow-hidden");
    expect(tile?.className).not.toMatch(/\brounded(-[a-z0-9]+)?\b/);
    expect(tile?.className).not.toContain("glass-control");
    expect(tile?.className).toContain("size-12");
    expect(img?.className).not.toMatch(/\brounded(-[a-z0-9]+)?\b/);
    expect(img?.className).toContain("object-contain");
    expect(img?.className).not.toContain("object-cover");
    /* 语义：img 到直接图标壳层 [data-slot=app-icon] 之间无 overflow-hidden（Card 等布局容器不计）。 */
    for (let node = img?.parentElement ?? null; node && node !== tile; node = node.parentElement) {
      expect(node.className).not.toContain("overflow-hidden");
    }
    expect(img?.getAttribute("src")).toBe("https://center.fde2e.com/icons/chat/128.png");
  });

  it("无母图 key：渲染 lucide 字形 tile 并保留圆角与玻璃底", () => {
    const { container } = render(<AppIcon appKey="bugsink" />);
    const tile = container.querySelector('[data-slot="app-icon"]');
    expect(tile?.querySelector("img")).toBeNull();
    expect(tile?.querySelector("svg")).not.toBeNull();
    expect(tile?.getAttribute("data-image")).toBe("false");
    expect(tile?.className).toContain("rounded-xl");
    expect(tile?.className).toContain("glass-control");
  });

  it("有母图但加载失败：切回字形 tile（img 卸载、tile 恢复圆角与玻璃底）", () => {
    const { container } = render(<AppIcon appKey="chat" />);
    const img = container.querySelector('[data-slot="app-icon"] img');
    expect(img).not.toBeNull();
    fireEvent.error(img as Element);
    const tile = container.querySelector('[data-slot="app-icon"]');
    expect(tile?.querySelector("img")).toBeNull();
    expect(tile?.querySelector("svg")).not.toBeNull();
    expect(tile?.getAttribute("data-image")).toBe("false");
    expect(tile?.className).toContain("rounded-xl");
  });
});
