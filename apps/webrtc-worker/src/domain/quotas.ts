import type { Pool, PoolClient } from "pg";
import type { WorkerConfig } from "../config.ts";
import { dbQuery, type Db } from "../db/pool.ts";
import { buildIceServers, mintTurnCredential, type IceServer } from "../turn/credential.ts";
import {
  insertWebrtcEvent,
  sanitizeIp,
  writeWebrtcEventBestEffort,
} from "./audit.ts";

export type QuotaRow = {
  accountId: string;
  concurrentLimit: number;
  dailyLimit: number;
  bannedAt: Date | null;
  banReason: string | null;
};

export type QuotaSnapshot = QuotaRow & { concurrentUsed: number; dailyUsed: number };

export type QuotaErrorCode = "E_TURN_BANNED" | "E_TURN_CONCURRENT_QUOTA" | "E_TURN_DAILY_QUOTA";

/** 配额/封禁拒绝（路由层映射为 403 / 429 + Retry-After） */
export class QuotaError extends Error {
  readonly status: number;
  readonly code: QuotaErrorCode;
  readonly retryAfterSec: number;

  constructor(status: number, code: QuotaErrorCode, message: string, retryAfterSec = 0) {
    super(message);
    this.name = "QuotaError";
    this.status = status;
    this.code = code;
    this.retryAfterSec = retryAfterSec;
  }
}

const QUOTA_COLUMNS = `account_id AS "accountId", concurrent_limit AS "concurrentLimit",
  daily_limit AS "dailyLimit", banned_at AS "bannedAt", ban_reason AS "banReason"`;

function toQuotaRow(row: Record<string, unknown>): QuotaRow {
  return {
    accountId: String(row.accountId),
    concurrentLimit: Number(row.concurrentLimit),
    dailyLimit: Number(row.dailyLimit),
    bannedAt: row.bannedAt instanceof Date ? row.bannedAt : null,
    banReason: typeof row.banReason === "string" ? row.banReason : null,
  };
}

export async function ensureQuotaRow(
  db: Db,
  accountId: string,
  config: Pick<WorkerConfig, "defaultConcurrentLimit" | "defaultDailyLimit">,
): Promise<void> {
  await dbQuery(
    db,
    `INSERT INTO usage_quotas (account_id, concurrent_limit, daily_limit)
     VALUES ($1, $2, $3)
     ON CONFLICT (account_id) DO NOTHING`,
    [accountId, config.defaultConcurrentLimit, config.defaultDailyLimit],
  );
}

export async function getQuotaSnapshot(
  db: Db,
  accountId: string,
  config: Pick<WorkerConfig, "defaultConcurrentLimit" | "defaultDailyLimit">,
): Promise<QuotaSnapshot> {
  await ensureQuotaRow(db, accountId, config);
  const rows = await dbQuery<QuotaRow & { concurrentUsed: number; dailyUsed: number }>(
    db,
    `SELECT ${QUOTA_COLUMNS},
       (SELECT count(*)::int FROM turn_credentials c
          WHERE c.account_id = $1 AND c.expires_at > now()) AS "concurrentUsed",
       (SELECT count(*)::int FROM turn_credentials c
          WHERE c.account_id = $1 AND c.issued_at > now() - interval '24 hours') AS "dailyUsed"
     FROM usage_quotas q WHERE q.account_id = $1`,
    [accountId],
  );
  const row = rows[0];
  if (!row) throw new Error("usage_quotas 行缺失");
  return {
    ...toQuotaRow(row),
    concurrentUsed: Number(row.concurrentUsed),
    dailyUsed: Number(row.dailyUsed),
  };
}

export type IssueCredentialInput = {
  accountId: string;
  sub: string;
  ttlSeconds: number;
  via: string;
  service: string;
  ip: string | null;
};

export type IssuedCredential = {
  username: string;
  credential: string;
  expiresAt: Date;
  ttlSeconds: number;
  iceServers: IceServer[];
  quota: QuotaSnapshot;
};

function secondsUntil(date: Date | null, fallback: number): number {
  if (date === null) return fallback;
  return Math.max(1, Math.ceil((date.getTime() - Date.now()) / 1000));
}

async function recordDenied(
  pool: Pool,
  input: IssueCredentialInput,
  reason: "banned" | "concurrent_quota" | "daily_quota",
): Promise<void> {
  await writeWebrtcEventBestEffort(pool, {
    type: "turn.credential.denied",
    accountId: input.accountId,
    service: input.service,
    ip: input.ip,
    meta: { reason, sub: input.sub, via: input.via },
  });
}

/**
 * 事务化签发（design §4.3）：
 * 同账号行锁串行 → 封禁/并发/日额度 → 铸造 → 凭证行 + 审计同事务提交。
 * 拒绝路径回滚后另写 best-effort `turn.credential.denied`。
 */
export async function issueCredential(
  pool: Pool,
  config: WorkerConfig,
  input: IssueCredentialInput,
): Promise<IssuedCredential> {
  const client: PoolClient = await pool.connect();
  let settled = false;
  const rollback = async (): Promise<void> => {
    if (settled) return;
    settled = true;
    await client.query("ROLLBACK").catch(() => undefined);
  };

  try {
    await client.query("BEGIN");
    await ensureQuotaRow(client, input.accountId, config);
    const quotaRows = await dbQuery<QuotaRow>(
      client,
      `SELECT ${QUOTA_COLUMNS} FROM usage_quotas WHERE account_id = $1 FOR UPDATE`,
      [input.accountId],
    );
    const quota = quotaRows[0];
    if (!quota) throw new Error("usage_quotas 行缺失");

    if (quota.bannedAt !== null) {
      await rollback();
      await recordDenied(pool, input, "banned");
      throw new QuotaError(403, "E_TURN_BANNED", "该账号已被封禁，无法签发 TURN 凭证");
    }

    // 保留策略：顺带清理该账号 30 天前的过期行（走 expires 索引，工作量有界）
    await client.query(
      `DELETE FROM turn_credentials
        WHERE account_id = $1 AND expires_at < now() - interval '30 days'`,
      [input.accountId],
    );

    const usageRows = await dbQuery<{
      active: number;
      daily: number;
      nearestExpiry: Date | null;
      oldestDaily: Date | null;
    }>(
      client,
      `SELECT
         (SELECT count(*)::int FROM turn_credentials
            WHERE account_id = $1 AND expires_at > now()) AS active,
         (SELECT count(*)::int FROM turn_credentials
            WHERE account_id = $1 AND issued_at > now() - interval '24 hours') AS daily,
         (SELECT min(expires_at) FROM turn_credentials
            WHERE account_id = $1 AND expires_at > now()) AS "nearestExpiry",
         (SELECT min(issued_at) FROM turn_credentials
            WHERE account_id = $1 AND issued_at > now() - interval '24 hours') AS "oldestDaily"`,
      [input.accountId],
    );
    const usage = usageRows[0];
    if (!usage) throw new Error("用量查询失败");

    if (usage.active >= quota.concurrentLimit) {
      await rollback();
      await recordDenied(pool, input, "concurrent_quota");
      throw new QuotaError(
        429,
        "E_TURN_CONCURRENT_QUOTA",
        "并发 TURN 凭证数已达上限，请等待现有凭证过期",
        secondsUntil(usage.nearestExpiry, 60),
      );
    }
    if (usage.daily >= quota.dailyLimit) {
      await rollback();
      await recordDenied(pool, input, "daily_quota");
      throw new QuotaError(
        429,
        "E_TURN_DAILY_QUOTA",
        "24 小时 TURN 凭证签发额度已用尽",
        secondsUntil(
          usage.oldestDaily === null
            ? null
            : new Date(usage.oldestDaily.getTime() + 24 * 60 * 60 * 1000),
          60,
        ),
      );
    }

    const minted = mintTurnCredential({
      turnSecret: config.turnSecret,
      sub: input.sub,
      ttlSeconds: input.ttlSeconds,
    });
    await client.query(
      `INSERT INTO turn_credentials
         (account_id, sub, username, expires_at, issued_by, via, ip)
       VALUES ($1, $2, $3, $4, $5, $6, $7)`,
      [
        input.accountId,
        input.sub,
        minted.username,
        minted.expiresAt,
        input.service,
        input.via,
        sanitizeIp(input.ip),
      ],
    );
    // 审计与凭证同事务：写不进去则整体回滚（fail-closed）
    await insertWebrtcEvent(
      client,
      {
        type: "turn.credential.issue",
        accountId: input.accountId,
        service: input.service,
        meta: {
          sub: input.sub,
          expiresAt: minted.expiresAt.toISOString(),
          ttlSeconds: input.ttlSeconds,
          via: input.via,
        },
      },
      sanitizeIp(input.ip),
    );
    await client.query("COMMIT");
    settled = true;

    return {
      username: minted.username,
      credential: minted.credential,
      expiresAt: minted.expiresAt,
      ttlSeconds: input.ttlSeconds,
      iceServers: buildIceServers({
        stunUrl: config.stunUrl,
        turnHost: config.turnHost,
        turnPort: config.turnPort,
        username: minted.username,
        credential: minted.credential,
      }),
      quota: {
        ...quota,
        concurrentUsed: usage.active + 1,
        dailyUsed: usage.daily + 1,
      },
    };
  } catch (err) {
    await rollback();
    throw err;
  } finally {
    client.release();
  }
}

export async function setQuota(
  pool: Pool,
  config: WorkerConfig,
  input: {
    accountId: string;
    concurrentLimit?: number;
    dailyLimit?: number;
    service: string;
    ip: string | null;
  },
): Promise<QuotaSnapshot> {
  const client = await pool.connect();
  try {
    await client.query("BEGIN");
    await ensureQuotaRow(client, input.accountId, config);
    const rows = await dbQuery<QuotaRow>(
      client,
      `UPDATE usage_quotas
          SET concurrent_limit = COALESCE($2, concurrent_limit),
              daily_limit = COALESCE($3, daily_limit),
              updated_at = now()
        WHERE account_id = $1
        RETURNING ${QUOTA_COLUMNS}`,
      [input.accountId, input.concurrentLimit ?? null, input.dailyLimit ?? null],
    );
    const row = rows[0];
    if (!row) throw new Error("配额更新失败");
    await insertWebrtcEvent(
      client,
      {
        type: "turn.quota.update",
        accountId: input.accountId,
        service: input.service,
        meta: {
          concurrentLimit: row.concurrentLimit,
          dailyLimit: row.dailyLimit,
        },
      },
      sanitizeIp(input.ip),
    );
    await client.query("COMMIT");
  } catch (err) {
    await client.query("ROLLBACK").catch(() => undefined);
    throw err;
  } finally {
    client.release();
  }
  return getQuotaSnapshot(pool, input.accountId, config);
}

export async function banAccount(
  pool: Pool,
  config: WorkerConfig,
  input: { accountId: string; reason?: string; service: string; ip: string | null },
): Promise<QuotaSnapshot> {
  const client = await pool.connect();
  try {
    await client.query("BEGIN");
    await ensureQuotaRow(client, input.accountId, config);
    await client.query(
      `UPDATE usage_quotas
          SET banned_at = now(), ban_reason = $2, updated_at = now()
        WHERE account_id = $1`,
      [input.accountId, input.reason ?? null],
    );
    await insertWebrtcEvent(
      client,
      {
        type: "turn.account.ban",
        accountId: input.accountId,
        service: input.service,
        meta: { reason: input.reason ?? null },
      },
      sanitizeIp(input.ip),
    );
    await client.query("COMMIT");
  } catch (err) {
    await client.query("ROLLBACK").catch(() => undefined);
    throw err;
  } finally {
    client.release();
  }
  return getQuotaSnapshot(pool, input.accountId, config);
}

export async function unbanAccount(
  pool: Pool,
  config: WorkerConfig,
  input: { accountId: string; service: string; ip: string | null },
): Promise<QuotaSnapshot> {
  const client = await pool.connect();
  try {
    await client.query("BEGIN");
    await ensureQuotaRow(client, input.accountId, config);
    await client.query(
      `UPDATE usage_quotas
          SET banned_at = NULL, ban_reason = NULL, updated_at = now()
        WHERE account_id = $1`,
      [input.accountId],
    );
    await insertWebrtcEvent(
      client,
      {
        type: "turn.account.unban",
        accountId: input.accountId,
        service: input.service,
        meta: {},
      },
      sanitizeIp(input.ip),
    );
    await client.query("COMMIT");
  } catch (err) {
    await client.query("ROLLBACK").catch(() => undefined);
    throw err;
  } finally {
    client.release();
  }
  return getQuotaSnapshot(pool, input.accountId, config);
}

export type UsageStats = {
  totals: { issued: number; denied: number; activeCredentials: number; accounts: number };
  byDay: Array<{ day: string; issued: number; denied: number }>;
  recent: Array<{
    type: string;
    accountId: string | null;
    service: string | null;
    createdAt: string;
    meta: Record<string, unknown>;
  }>;
};

export async function usageStats(
  db: Db,
  input: { accountId?: string; since: Date; until: Date },
): Promise<UsageStats> {
  const filter = `created_at >= $1 AND created_at <= $2 AND ($3::text IS NULL OR account_id = $3)`;
  const params = [input.since, input.until, input.accountId ?? null];
  const totalsRows = await dbQuery<{
    issued: number;
    denied: number;
    accounts: number;
  }>(
    db,
    `SELECT
       count(*) FILTER (WHERE type = 'turn.credential.issue')::int AS issued,
       count(*) FILTER (WHERE type = 'turn.credential.denied')::int AS denied,
       count(DISTINCT account_id)::int AS accounts
     FROM webrtc_events WHERE ${filter}`,
    params,
  );
  const totals = totalsRows[0] ?? { issued: 0, denied: 0, accounts: 0 };
  const activeRows = await dbQuery<{ active: number }>(
    db,
    `SELECT count(*)::int AS active FROM turn_credentials
      WHERE expires_at > now() AND ($1::text IS NULL OR account_id = $1)`,
    [input.accountId ?? null],
  );
  const byDay = await dbQuery<{ day: string; issued: number; denied: number }>(
    db,
    `SELECT to_char(date_trunc('day', created_at), 'YYYY-MM-DD') AS day,
       count(*) FILTER (WHERE type = 'turn.credential.issue')::int AS issued,
       count(*) FILTER (WHERE type = 'turn.credential.denied')::int AS denied
     FROM webrtc_events WHERE ${filter}
     GROUP BY 1 ORDER BY 1`,
    params,
  );
  const recentRows = await dbQuery<{
    type: string;
    accountId: string | null;
    service: string | null;
    createdAt: Date;
    meta: Record<string, unknown>;
  }>(
    db,
    `SELECT type, account_id AS "accountId", service, created_at AS "createdAt", meta
     FROM webrtc_events WHERE ${filter}
     ORDER BY id DESC LIMIT 50`,
    params,
  );
  return {
    totals: {
      issued: Number(totals.issued),
      denied: Number(totals.denied),
      activeCredentials: Number(activeRows[0]?.active ?? 0),
      accounts: Number(totals.accounts),
    },
    byDay: byDay.map((row) => ({
      day: row.day,
      issued: Number(row.issued),
      denied: Number(row.denied),
    })),
    recent: recentRows.map((row) => ({
      type: row.type,
      accountId: row.accountId,
      service: row.service,
      createdAt: row.createdAt.toISOString(),
      meta: row.meta,
    })),
  };
}

export type ActiveCredential = {
  accountId: string;
  sub: string;
  username: string;
  expiresAt: string;
  issuedAt: string;
  issuedBy: string;
  via: string;
};

export async function listActiveCredentials(
  db: Db,
  accountId?: string,
): Promise<ActiveCredential[]> {
  const rows = await dbQuery<{
    accountId: string;
    sub: string;
    username: string;
    expiresAt: Date;
    issuedAt: Date;
    issuedBy: string;
    via: string;
  }>(
    db,
    `SELECT account_id AS "accountId", sub, username,
       expires_at AS "expiresAt", issued_at AS "issuedAt",
       issued_by AS "issuedBy", via
     FROM turn_credentials
     WHERE expires_at > now() AND ($1::text IS NULL OR account_id = $1)
     ORDER BY expires_at ASC LIMIT 200`,
    [accountId ?? null],
  );
  return rows.map((row) => ({
    accountId: row.accountId,
    sub: row.sub,
    username: row.username,
    expiresAt: row.expiresAt.toISOString(),
    issuedAt: row.issuedAt.toISOString(),
    issuedBy: row.issuedBy,
    via: row.via,
  }));
}
