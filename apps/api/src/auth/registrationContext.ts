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
   * 邀请注册：「码不可用」四态拒绝事实（复核 N2：**仅** `isInviteRejection` 命中时置位；
   * 基础设施故障——行锁超时/核销池耗尽/DB 不可用——一律不置位，交给路由错误分类 503/500）。
   * 路由据此回 400 统一文案，并落 `invite.reject` 审计（F7-7）。
   */
  inviteRejection?: unknown;
};

export const registrationContext = new AsyncLocalStorage<RegistrationContextStore>();
