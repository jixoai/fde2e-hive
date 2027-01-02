// FDE2E Hive web —— 外部应用目录标准件单测（target/rel/44px 触控/图标/空 href 不渲染）
// 注：官方 Button + nativeButton={false} 渲染的 <a> 带 role="button"（Base UI 标准语义，
// 与 accounts 侧 app-entry-action「打开」一致），故按 button 角色查询并断言 tagName=A。
import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";

import { AppDirectoryCard, ExternalAppLink, EXTERNAL_LINK_REL } from "@/components/blocks/external-app-link";

describe("ExternalAppLink", () => {
  it("渲染官方 Button 为 <a>，带 href/target=_blank/rel=noopener noreferrer 与 44px 触控类", () => {
    render(<ExternalAppLink href="https://chat.fde2e.com/" ariaLabel="打开 Chat" />);
    const link = screen.getByRole("button", { name: "打开 Chat" });
    expect(link.tagName).toBe("A");
    expect(link.getAttribute("href")).toBe("https://chat.fde2e.com/");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
    expect(link.getAttribute("rel")).toContain("noopener");
    expect(link.className).toContain("max-md:h-11");
    expect(link.className).toContain("pointer-coarse:h-11");
    expect(link.getAttribute("data-slot")).toBe("button");
  });

  it("href 为 null（非法/非 https）时不渲染任何链接（不产生死链）", () => {
    const { container } = render(<ExternalAppLink href={null} ariaLabel="打开 TokenAPI" />);
    expect(container.querySelector("a")).toBeNull();
    expect(screen.queryByRole("button", { name: "打开 TokenAPI" })).toBeNull();
  });

  it("rel 常量固定为 noopener noreferrer", () => {
    expect(EXTERNAL_LINK_REL).toBe("noopener noreferrer");
  });
});

describe("AppDirectoryCard", () => {
  it("图标在标题前（aria-hidden）、名称/分类/描述/外链打开按钮齐全，无管理按钮", () => {
    const { container } = render(
      <AppDirectoryCard
        appKey="chat"
        name="Chat"
        description="团队对话与编程助手"
        categoryLabel="产品应用"
        href="https://chat.fde2e.com/"
      />,
    );
    const card = container.querySelector('[data-slot="card"]');
    expect(card).not.toBeNull();
    expect(card?.getAttribute("data-app-key")).toBe("chat");
    const icon = card?.querySelector('[data-slot="card-header"] [data-slot="app-icon"]');
    const title = card?.querySelector('[data-slot="card-title"]');
    expect(icon?.getAttribute("aria-hidden")).toBe("true");
    expect(title?.textContent).toBe("Chat");
    expect(icon && title ? icon.compareDocumentPosition(title) & Node.DOCUMENT_POSITION_FOLLOWING : 0).toBeTruthy();
    expect(screen.getByText("产品应用")).toBeInTheDocument();
    expect(screen.getByText("团队对话与编程助手")).toBeInTheDocument();
    const link = screen.getByRole("button", { name: "打开 Chat" });
    expect(link.getAttribute("href")).toBe("https://chat.fde2e.com/");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
    expect(screen.queryByRole("button", { name: /管理应用/ })).toBeNull();
    expect(screen.queryByText("管理应用")).toBeNull();
  });

  it("无母图 key 走 lucide 字形兜底且同样渲染外链", () => {
    const { container } = render(
      <AppDirectoryCard
        appKey="unknown-external"
        name="未知站点"
        description="描述"
        categoryLabel="集成服务"
        href="https://example.fde2e.com/"
      />,
    );
    const icon = container.querySelector('[data-slot="app-icon"]');
    expect(icon?.querySelector("img")).toBeNull();
    expect(icon?.querySelector("svg")).not.toBeNull();
    expect(screen.getByRole("button", { name: "打开 未知站点" }).getAttribute("target")).toBe("_blank");
  });
});
