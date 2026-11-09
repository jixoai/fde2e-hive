import { AsyncLocalStorage } from "node:async_hooks";
import type { InviteRedemptionHandle } from "./inviteRedemption.ts";

/**
 * 注册上下文（AsyncLocalStorage）：路由 → 引擎调用栈穿透，
 * 供 `databaseHooks.user.create.before` 读取注册模式与域旗标，并在邀请注册时携带核销句柄。
 */
export type RegistrationMode3 = "open" | "invite" | "internal";

export type RegistrationContextStore = {
  mode: RegistrationMode3;
  /** 操作者（内部开号 = 管理员 id） */
  createdBy?: string | null;
  mustChangePassword?: boolean;
  initialPasswordExpiresAt?: Date | null;
  /** 账号类型（design §1.3：sub = 子账号容器，本期建列 + 管理员可建） */
  kind?: "personal" | "sub";
  parentAccountId?: string | null;
  /** 邀请注册：待核销邀请码 */
  inviteCode?: string;
  /** 邀请注册：before 钩子内建立的核销事务句柄（由路由收尾提交/回滚） */
  inviteHandle?: InviteRedemptionHandle;
  /**
   * 邀请注册：钩子内的拒绝事实（不存在/已吊销/已过期/用尽）兜底标记。
   * 主判定走 InviteRejection（APIError 形态，code=E_INVITE_INVALID 透传到路由）。
   */
  inviteRejection?: unknown;
};

export const registrationContext = new AsyncLocalStorage<RegistrationContextStore>();
