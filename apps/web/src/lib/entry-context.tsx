// FDE2E Hive web —— 入口上下文（宿主路由/壳层读取真实 entry；单测可覆盖）
import { createContext, useContext, useEffect, type ReactNode } from "react";

import { currentEntry, entryDocumentTitle, type Entry } from "@/lib/entry";

const EntryContext = createContext<Entry | null>(null);

export function EntryProvider({ entry, children }: { entry: Entry; children: ReactNode }) {
  /* 浏览器标签标题按入口区分（accounts＝FDE2E 账号；hive＝Hive 管理端）。 */
  useEffect(() => {
    document.title = entryDocumentTitle(entry);
  }, [entry]);
  return <EntryContext.Provider value={entry}>{children}</EntryContext.Provider>;
}

export function useEntry(): Entry {
  return useContext(EntryContext) ?? currentEntry();
}
