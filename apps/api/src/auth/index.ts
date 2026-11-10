import { apiKey } from "@better-auth/api-key";
import { runWithTransaction } from "@better-auth/core/context";
import { betterAuth } from "better-auth";
import { admin, username } from "better-auth/plugins";
import type { Pool } from "pg";
import type { AppConfig } from "../config.ts";
import { hashPassword, PASSWORD_MAX_LENGTH, PASSWORD_MIN_LENGTH, verifyPassword } from "./password.ts";
import {
  beginInviteRedemption,
  InviteInfrastructureError,
  InviteRejection,
  isInviteRejection,
} from "./inviteRedemption.ts";
import { registrationContext } from "./registrationContext.ts";
import {
  USERNAME_MAX_LENGTH,
  USERNAME_MIN_LENGTH,
  usernameValidator,
} from "./username.ts";

/** 合成占位邮箱（design §1.5/§8-7：`.internal` 特殊用途 TLD、不可投递、不验证） */
export const USERS_EMAIL_DOMAIN = "users.hive.internal";

export function synthesizeEmail(username: string): string {
  return `${username}@${USERS_EMAIL_DOMAIN}`;
}

export function createAuth(config: AppConfig, pool: Pool, invitePool: Pool = pool) {
  return betterAuth({
    secret: config.secret,
    basePath: "/api/auth",
    // 动态 baseURL：按请求 Host 解析（白名单防注入）；无匹配走 fallback（生产 hive.fde2e.com）
    baseURL: {
      allowedHosts: config.allowedHosts,
      fallback: config.baseUrlFallback,
      protocol: config.isProduction ? "https" : "http",
    },
    // 引擎与域查询共用同一连接池（Kysely/pg 适配器，支持事务）
    database: pool,
    trustedOrigins: config.webOrigins,
    telemetry: { enabled: false, debug: false },
    emailAndPassword: {
      enabled: true,
      autoSignIn: true, // 注册即建立会话（design §3.1）
      requireEmailVerification: false, // 一期合成邮箱不验证
      minPasswordLength: PASSWORD_MIN_LENGTH,
      maxPasswordLength: PASSWORD_MAX_LENGTH,
      password: { hash: hashPassword, verify: verifyPassword }, // Argon2id 接回（design §5）
    },
    user: {
      additionalFields: {
        // 全部服务端写入（input:false）；列名与 db/migrations/0001_ba_core.sql 一致
        kind: { type: "string", required: false, defaultValue: "personal", input: false },
        parentAccountId: { type: "string", required: false, input: false },
        createdVia: { type: "string", required: false, input: false },
        createdBy: { type: "string", required: false, input: false },
        mustChangePassword: { type: "boolean", required: false, defaultValue: false, input: false },
        initialPasswordExpiresAt: { type: "date", required: false, input: false },
      },
    },
    session: {
      expiresIn: 30 * 24 * 60 * 60, // 绝对 30 天（design §3.5）
      updateAge: 7 * 24 * 60 * 60, // 滑动 7 天
      // 禁 cookieCache：官方 advisory（GHSA-fvxx-76fc-893x）下缓存会延迟吊销，与「改密全吊销」冲突
      cookieCache: { enabled: false },
    },
    advanced: {
      cookiePrefix: "hive",
      useSecureCookies: config.isProduction, // 本地 http 开发允许非 Secure；生产强制 Secure
      defaultCookieAttributes: { httpOnly: true, sameSite: "lax", path: "/" },
    },
    plugins: [
      username({
        minUsernameLength: USERNAME_MIN_LENGTH,
        maxUsernameLength: USERNAME_MAX_LENGTH,
        usernameValidator,
        usernameNormalization: (value) => value.toLowerCase(), // 存储小写
        validationOrder: { username: "post-normalization" }, // 校验发生在归一之后
        immutableUsername: true, // 域名体系安定：创建后不可改
      }),
      admin({ defaultRole: "user" }),
      /**
       * 个人 API 令牌（change hive-cli §A；design §5.2 选型 A＝@better-auth/api-key 1.7.18 锁版）：
       * - 默认哈希存储（`disableKeyHashing` 保持 false；库内只存哈希，明文仅 create 一次性回显）；
       * - `defaultPrefix: "hive_"`：与 CLI 凭据识别约定一致；
       * - 过期：`expiresIn`（create 入参）**运行期口径为秒**（1.7.18 实现 `getDate(x, "sec")`）；
       *   `defaultExpiresIn` 同口径（秒）——30 天＝2_592_000；`maxExpiresIn` 按插件口径为天（90）；
       * - `rateLimit`：每把钥匙默认 60s/120 次（验key 时消费；超限 verify 返回 RATE_LIMIT_EXCEEDED）；
       * - `enableMetadata: false`（v1 不开放 metadata）；scope 以 `permissions` statements 承载
       *   （`tunnels:write` → `{tunnels:["write"]}`，见 auth/tokenScopes.ts）。
       * 核心表 SQL 经 `auth generate` 人工审读固化为 db/migrations/0005_apikey.sql。
       */
      apiKey({
        defaultPrefix: "hive_",
        keyExpiration: {
          defaultExpiresIn: 30 * 24 * 60 * 60, // 秒（运行期语义）；缺省 30 天
          maxExpiresIn: 90, // 天（插件口径）——与 spec「expiresInDays ≤ 90」一致
          disableCustomExpiresTime: false,
        },
        requireName: true,
        enableMetadata: false,
        rateLimit: { enabled: true, timeWindow: 60_000, maxRequests: 120 },
      }),
    ],
    databaseHooks: {
      user: {
        create: {
          /**
           * 注册域旗标 + 邀请核销统一挂点（design §3.1/§3.2/§3.3）：
           * - 旗标经返回 `{data}` 并入建号 INSERT（同一语句，无中间态）；
           * - 邀请模式下建立行锁核销事务（句柄交路由收尾）；抛错 = 中断建号。
           */
          before: async () => {
            const store = registrationContext.getStore();
            if (!store) return; // 非本应用注册路径（bootstrap 等）：不注入域旗标
            const data: Record<string, unknown> = {
              kind: store.kind ?? "personal",
              parentAccountId: store.parentAccountId ?? null,
              createdVia: store.mode,
              createdBy: store.createdBy ?? null,
              mustChangePassword: store.mustChangePassword === true,
              initialPasswordExpiresAt: store.mustChangePassword === true
                ? (store.initialPasswordExpiresAt ?? null)
                : null,
            };
            if (store.mode === "invite") {
              if (!store.inviteCode || store.inviteHandle) throw new InviteRejection();
              try {
                // 核销走专用小池（复核 F6）：与引擎事务连接分离，防并发互等打满共享池
                store.inviteHandle = await beginInviteRedemption(invitePool, store.inviteCode);
              } catch (err) {
                // 仅「码不可用」类拒绝标记（复核 N2）：路由据此回 400 统一文案 + invite.reject 审计
                if (isInviteRejection(err)) {
                  store.inviteRejection = err;
                  throw err;
                }
                // 其余一律是基础设施/数据库故障：引擎对非 APIError 会吞掉原始错误
                // （sign-up.mjs → FAILED_TO_CREATE_USER，无 cause），必须包成 APIError 形态
                // 透传，路由据此回 503 E_UNAVAILABLE（绝不伪装成 400「邀请码无效」）。
                throw new InviteInfrastructureError(err);
              }
            }
            return { data };
          },
        },
      },
    },
  });
}

export type HiveAuth = ReturnType<typeof createAuth>;

/**
 * 把引擎调用包进引擎适配器事务（Kysely）：user 与 credential account 一次提交，
 * 且 `databaseHooks.user.create.before` 在事务内执行——钩子/入库任一失败整体回滚。
 */
export async function withAuthTransaction<T>(auth: HiveAuth, fn: () => Promise<T>): Promise<T> {
  const ctx = await auth.$context;
  const result = await runWithTransaction(ctx.adapter, fn);
  // runWithTransaction 的返回类型声明为 Promise<R>（R=Promise<T>）而运行时已展开为 T；
  // 双重 await 对具体值无副作用，此转换仅为抹平声明偏差。
  return (await result) as T;
}
