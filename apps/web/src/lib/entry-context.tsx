// FDE2E Hive web —— 入口上下文（宿主路由/壳层读取真实 entry；单测可覆盖）
import { createContext, useContext, type ReactNode } from "react";

import { currentEntry, type Entry } from "@/lib/entry";

const EntryContext = createContext<Entry | null>(null);

export function EntryProvider({ entry, children }: { entry: Entry; children: ReactNode }) {
  return <EntryContext.Provider value={entry}>{children}</EntryContext.Provider>;
}

export function useEntry(): Entry {
  return useContext(EntryContext) ?? currentEntry();
}
