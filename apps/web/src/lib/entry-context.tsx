// FDE2E Hive web —— 入口上下文（宿主路由/壳层读取真实 entry；单测可覆盖）
import { createContext, useContext, useEffect, type ReactNode } from "react";

import { currentEntry, entryDocumentTitle, type Entry } from "@/lib/entry";

const EntryContext = createContext<Entry | null>(null);

/**
 * 按入口切换浏览器标签图标：accounts 入口用账号站点图标（设计稿 web 资产复制到
 * `public/account-icon/`），hive 入口沿用 `public/favicon.svg`（BrandMark 同构几何）。
 */
function applyEntryIcon(entry: Entry): void {
  if (typeof document === "undefined") return;
  const head = document.head;
  let icon = head.querySelector<HTMLLinkElement>('link[rel="icon"]');
  if (!icon) {
    icon = document.createElement("link");
    icon.rel = "icon";
    head.appendChild(icon);
  }
  let touch = head.querySelector<HTMLLinkElement>('link[rel="apple-touch-icon"]');
  if (entry === "accounts") {
    icon.type = "image/png";
    icon.setAttribute("href", "/account-icon/icon-32.png");
    if (!touch) {
      touch = document.createElement("link");
      touch.rel = "apple-touch-icon";
      head.appendChild(touch);
    }
    touch.setAttribute("href", "/account-icon/apple-touch-icon.png");
    return;
  }
  icon.type = "image/svg+xml";
  icon.setAttribute("href", "/favicon.svg");
  touch?.remove();
}

export function EntryProvider({ entry, children }: { entry: Entry; children: ReactNode }) {
  /* 浏览器标签标题与图标按入口区分（accounts＝FDE2E 账号；hive＝Hive 管理端）。 */
  useEffect(() => {
    document.title = entryDocumentTitle(entry);
    applyEntryIcon(entry);
  }, [entry]);
  return <EntryContext.Provider value={entry}>{children}</EntryContext.Provider>;
}

export function useEntry(): Entry {
  return useContext(EntryContext) ?? currentEntry();
}
