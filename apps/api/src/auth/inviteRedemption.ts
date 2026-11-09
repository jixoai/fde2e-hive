import { APIError } from "better-auth/api";
import type { Pool, PoolClient } from "pg";
import { sanitizeIp } from "../domain/audit.ts";
import { grantCapability } from "../domain/capabilities.ts";
import type { InviteRow } from "../domain/invites.ts";
import { normalizeInviteCode } from "./tokens.ts";

/**
 * 邀请核销（design §3.2）：
 * - 核销动作挂在引擎 `databaseHooks.user.create.before`（本文件的 begin 由该钩子调用），
 *   钩子抛错即中断建号；
 * - `SELECT … FOR UPDATE` 锁 invites 行 → 四态校验（不存在/已吊销/已过期/用尽，统一文案防枚举）
 *   → 预占 `used_count+1`，同一事务；
 * - 建号成功后由路由调用 `settleInviteRedemption`：核销记录 + 预置 grants 写入 → COMMIT
 *   （与预占同事务）；建号失败 → ROLLBACK（预占撤销）。
 * - 并发双击：行锁串行化 + `invite_redemptions (invite_id, user_id)` 唯一索引双保险，
 *   只有先到者能通过校验（后来者在锁释放后重读见 used_count 已满 → 拒）。
 * - **连接与事务预算（复核 F6）**：核销用调用方传入的**专用小池**（与引擎共享池分离），
 *   避免「引擎事务连接 + 核销行锁连接」同时占用时并发 ≥6 路互等打满共享池；
 *   行锁等待设 `lock_timeout` 有界——绝不无限期持有连接。
 * - **失败语义（复核 F1，fail-closed）**：核销收尾失败时本函数回滚预占并抛出；调用方
 *   （路由）必须撤销本次刚建的账号并返回 5xx——**不存在「建号成功但核销未记」的 2xx 路径**。
 *   残余窗口仅剩「核销已提交而响应未达」（客户端不知情，重试被 used_count 拦住且不产生新号）。
 */
export const INVITE_INVALID_CODE = "E_INVITE_INVALID";
export const INVITE_INVALID_MESSAGE = "邀请码无效或不可用";

/** 行锁等待上限：超时即失败（路由按失败补偿），绝不无限期持有连接 */
export const INVITE_LOCK_TIMEOUT = "10s";
/** 核销事务语句上限：兜底防止单语句挂死占用池连接 */
export const INVITE_STATEMENT_TIMEOUT = "30s";

/**
 * 统一文案的拒用错误：以引擎 APIError 形态抛出——引擎原样透传（不会折叠为
 * FAILED_TO_CREATE_USER，也不打 ERROR 日志），路由按 code 映射回 400 E_INVITE_INVALID。
 */
export class InviteRejection extends APIError {
  constructor() {
    super("BAD_REQUEST", { code: INVITE_INVALID_CODE, message: INVITE_INVALID_MESSAGE });
    this.name = "InviteRejection";
  }
}

export type InviteRedemptionHandle = {
  client: PoolClient;
  invite: InviteRow;
  settled: boolean;
};

const INVITE_COLUMNS = `id, code, created_by AS "createdBy", note, max_uses AS "maxUses",
  used_count AS "usedCount", grants, expires_at AS "expiresAt", revoked_at AS "revokedAt",
  created_at AS "createdAt"`;

export function isInviteRedeemable(invite: InviteRow, now: Date = new Date()): boolean {
  if (invite.revokedAt !== null) return false;
  if (invite.expiresAt !== null && invite.expiresAt.getTime() <= now.getTime()) return false;
  return invite.usedCount < invite.maxUses;
}

/**
 * 预占（建号前）：从**核销专用池**取连接，行锁 + 有界等待，四态校验通过后预占 used_count。
 */
export async function beginInviteRedemption(pool: Pool, rawCode: string): Promise<InviteRedemptionHandle> {
  const code = normalizeInviteCode(rawCode);
  const client = await pool.connect();
  try {
    await client.query("BEGIN");
    await client.query(`SET LOCAL lock_timeout = '${INVITE_LOCK_TIMEOUT}'`);
    await client.query(`SET LOCAL statement_timeout = '${INVITE_STATEMENT_TIMEOUT}'`);
    const { rows } = await client.query<InviteRow>(
      `SELECT ${INVITE_COLUMNS} FROM invites WHERE code = $1 FOR UPDATE`,
      [code],
    );
    const invite = rows[0];
    if (!invite || !isInviteRedeemable(invite)) {
      throw new InviteRejection();
    }
    await client.query("UPDATE invites SET used_count = used_count + 1 WHERE id = $1", [invite.id]);
    return { client, invite, settled: false };
  } catch (err) {
    await client.query("ROLLBACK").catch(() => undefined);
    client.release();
    throw err;
  }
}

/**
 * 收尾：outcome 为 null → 回滚（建号失败路径）；否则写核销记录 + grants（source='invite'）后提交。
 * 失败（含 grants 写入失败）→ 回滚预占并**抛出**（fail-closed：调用方须撤销刚建账号并回 5xx，
 * 见 routes/auth.ts 的补偿逻辑）——核销记录与 grants 属同一事务，不会出现「记了核销没记 grants」。
 */
export async function settleInviteRedemption(
  handle: InviteRedemptionHandle,
  outcome: { userId: string; ip?: string | null } | null,
): Promise<void> {
  if (handle.settled) return;
  handle.settled = true;
  try {
    if (!outcome) {
      await handle.client.query("ROLLBACK");
      return;
    }
    await handle.client.query(
      `INSERT INTO invite_redemptions (invite_id, user_id, ip) VALUES ($1, $2, $3)
       ON CONFLICT (invite_id, user_id) DO NOTHING`,
      [handle.invite.id, outcome.userId, sanitizeIp(outcome.ip)],
    );
    const grants = Array.isArray(handle.invite.grants)
      ? handle.invite.grants.filter((g): g is string => typeof g === "string")
      : [];
    for (const capability of grants) {
      await grantCapability(handle.client, {
        userId: outcome.userId,
        capability,
        source: "invite",
        grantedBy: handle.invite.createdBy,
      });
    }
    await handle.client.query("COMMIT");
  } catch (err) {
    await handle.client.query("ROLLBACK").catch(() => undefined);
    throw err;
  } finally {
    handle.client.release();
  }
}
