// FDE2E Hive web —— 作用域（Scope）状态（spec console-ux「作用域切换器与真源唯一」）
//
// 作用域是**一个维度，不是一套页面**：域名/通道/子账号/令牌/审计各只有一个 canonical
// 页，页面数据按顶栏切换器取值（`我的资产` = 本人对象 / `全站` = 全库，后者仅 admin）。
// 切换**不换页**——同一路径换数据来源（避免「换作用域=换页面」的认知断层）。
//
// 选择存 localStorage（跨会话保留偏好）；非 admin 恒为 `mine`（切换器不提供 `全站`）。
import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  type ReactNode,
} from "react";

export type Scope = "mine" | "all";

const STORAGE_KEY = "hive.console.scope";

type ScopeContextValue = {
  /** 有效作用域（非 admin 恒为 mine） */
  scope: Scope;
  setScope: (scope: Scope) => void;
  isAdmin: boolean;
  /** 是否允许切换（仅 admin） */
  canSwitch: boolean;
};

const ScopeContext = createContext<ScopeContextValue>({
  scope: "mine",
  setScope: () => undefined,
  isAdmin: false,
  canSwitch: false,
});

/** admin 判定单源：账户 role 为逗号分隔列表，含 `admin` 即管理员。 */
export function isAdminAccount(role: string | null | undefined): boolean {
  return String(role ?? "")
    .split(",")
    .map((part) => part.trim())
    .includes("admin");
}

function readStoredScope(): Scope {
  try {
    return window.localStorage.getItem(STORAGE_KEY) === "all" ? "all" : "mine";
  } catch {
    /* 隐私模式等禁用存储：回落默认作用域，不阻断渲染 */
    return "mine";
  }
}

export function ScopeProvider({ isAdmin, children }: { isAdmin: boolean; children: ReactNode }) {
  const [stored, setStored] = useState<Scope>(readStoredScope);

  const setScope = useCallback((next: Scope) => {
    setStored(next);
    try {
      window.localStorage.setItem(STORAGE_KEY, next);
    } catch {
      /* 存储失败不阻断会话内切换 */
    }
  }, []);

  const value = useMemo<ScopeContextValue>(
    () => ({
      scope: isAdmin ? stored : "mine",
      setScope,
      isAdmin,
      canSwitch: isAdmin,
    }),
    [stored, isAdmin, setScope],
  );

  return <ScopeContext.Provider value={value}>{children}</ScopeContext.Provider>;
}

export function useScope(): ScopeContextValue {
  return useContext(ScopeContext);
}
