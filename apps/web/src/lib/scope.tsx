// FDE2E Hive web —— 作用域（Scope）状态（spec console-ux「作用域切换器与真源唯一」）
//
// 作用域是**一个维度，不是一套页面**：域名/通道/子账号/令牌/审计各只有一个 canonical
// 页，页面数据按顶栏切换器取值（`我的资产` = 本人对象 / `全站` = 全库，后者仅 admin）。
// 切换**不换页**——同一路径换数据来源（避免「换作用域=换页面」的认知断层）。
//
// 默认值＝按账号角色推导：admin **从未手动选择**时默认 `全站`（Wave 1 P4：admin 进入即看
// 全站；顶栏仍是唯一真源，只是初始值不同），非 admin 恒为 `mine`（切换器不提供 `全站`）。
// 只有用户**显式**切换才写 localStorage（跨会话保留偏好，此后以偏好为准——含 admin 选回
// `我的资产`）。默认值本身不落盘，否则「未选择」会被固化成一次选择。
import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  type ReactNode,
} from "react";

import type { Account } from "@/lib/api";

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

/**
 * 能否进入 Hive 管理端：协议事实＝账号 realm 为 internal（所有 internal 账号（human 与 agent）
 * 均可建立 hive 会话；external 不能换取 hive 会话）。页面只调用此语义化 helper，不散落 realm 比较；
 * realm 缺省（未知）保守返回 false。隐藏入口只是 UX，服务端强制。
 */
export function canAccessHive(account: Pick<Account, "realm"> | null | undefined): boolean {
  return account?.realm === "internal";
}

/** 读取用户的**显式偏好**；从未选择（或存储不可用/值非法）返回 null，交给角色默认值。 */
function readStoredPreference(): Scope | null {
  try {
    const stored = window.localStorage.getItem(STORAGE_KEY);
    return stored === "all" || stored === "mine" ? stored : null;
  } catch {
    /* 隐私模式等禁用存储：视作从未选择，不阻断渲染 */
    return null;
  }
}

export function ScopeProvider({ isAdmin, children }: { isAdmin: boolean; children: ReactNode }) {
  // 只保存「用户显式选择」：null＝从未手动切换，此时有效作用域由 isAdmin 推导。
  const [preference, setPreference] = useState<Scope | null>(readStoredPreference);

  const setScope = useCallback((next: Scope) => {
    setPreference(next);
    try {
      window.localStorage.setItem(STORAGE_KEY, next);
    } catch {
      /* 存储失败不阻断会话内切换 */
    }
  }, []);

  // 派生而非用 effect 回写状态：`me` 异步到达时前端先拿到 isAdmin=false，随后变 true；
  // 若把期间的 `mine` 写进 state/存储就会把「默认」固化成显式偏好。派生值让它在
  // isAdmin 翻真的同一帧直接变为 `all`——无额外渲染、无闪变，且 hook 语义不变。
  const scope: Scope = isAdmin ? (preference ?? "all") : "mine";

  const value = useMemo<ScopeContextValue>(
    () => ({
      scope,
      setScope,
      isAdmin,
      canSwitch: isAdmin,
    }),
    [scope, isAdmin, setScope],
  );

  return <ScopeContext.Provider value={value}>{children}</ScopeContext.Provider>;
}

export function useScope(): ScopeContextValue {
  return useContext(ScopeContext);
}
