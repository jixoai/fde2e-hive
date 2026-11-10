import { createHash, randomBytes } from "node:crypto";
import { dbQuery, type Db } from "../db/pool.ts";

/**
 * CLI 浏览器授权一次性 code 的域访问（change hive-cli §5.3 路径 A）。
 *
 * 安全构造（与 domain/tokens.ts 同款纪律）：
 * - 明文 code **绝不入库**：主键为 sha256(code) 十六进制；
 * - 一次性：`consumeCliAuthCode` 以 `UPDATE … WHERE consumed_at IS NULL` 原子裁决，
 *   重放（并发或重试）只有第一个请求拿到 true；
 * - 短 TTL：签发时写入 `expires_at`（默认 5 分钟），查询面恒定带 `expires_at > now()`；
 * - scope 以 text[] 快照保存（签发时由服务端白名单决定，不接受客户端指定）。
 */
export type CliAuthCodeRow = {
  codeHash: string;
  userId: string;
  redirectUri: string;
  state: string;
  codeChallenge: string;
  codeChallengeMethod: "S256";
  deviceName: string | null;
  scopes: string[];
  expiresAt: Date;
  createdAt: Date;
};

const CODE_COLUMNS = `code_hash AS "codeHash", user_id AS "userId", redirect_uri AS "redirectUri",
  state, code_challenge AS "codeChallenge", code_challenge_method AS "codeChallengeMethod",
  device_name AS "deviceName", scopes, expires_at AS "expiresAt", created_at AS "createdAt"`;

/** code 明文 → 存储哈希（sha256 hex；与引擎 apiKey 的哈希口径同为单向摘要） */
export function hashCliAuthCode(code: string): string {
  return createHash("sha256").update(code).digest("hex");
}

/** 生成一次性 code 明文（32 字节 base64url＝43 字符，256 位熵） */
export function generateCliAuthCode(): string {
  return randomBytes(32).toString("base64url");
}

export async function createCliAuthCode(
  db: Db,
  input: {
    userId: string;
    redirectUri: string;
    state: string;
    codeChallenge: string;
    deviceName: string | null;
    scopes: readonly string[];
    ttlMs: number;
  },
): Promise<{ code: string; expiresAt: Date }> {
  const code = generateCliAuthCode();
  const codeHash = hashCliAuthCode(code);
  const rows = await dbQuery<{ expiresAt: Date }>(
    db,
    `INSERT INTO cli_auth_codes
       (code_hash, user_id, redirect_uri, state, code_challenge, code_challenge_method,
        device_name, scopes, expires_at)
     VALUES ($1, $2, $3, $4, $5, 'S256', $6, $7::text[], now() + ($8::bigint * interval '1 millisecond'))
     RETURNING expires_at AS "expiresAt"`,
    [
      codeHash,
      input.userId,
      input.redirectUri,
      input.state,
      input.codeChallenge,
      input.deviceName,
      [...input.scopes],
      String(Math.max(1_000, Math.floor(input.ttlMs))),
    ],
  );
  const row = rows[0];
  if (!row) throw new Error("cli_auth_codes 写入失败");
  return { code, expiresAt: row.expiresAt };
}

/** 查找**未消费且未过期**的授权码行（不做消费；PKCE 校验通过后再原子消费） */
export async function findActiveCliAuthCode(db: Db, codeHash: string): Promise<CliAuthCodeRow | null> {
  const rows = await dbQuery<CliAuthCodeRow>(
    db,
    `SELECT ${CODE_COLUMNS} FROM cli_auth_codes
     WHERE code_hash = $1 AND consumed_at IS NULL AND expires_at > now()`,
    [codeHash],
  );
  return rows[0] ?? null;
}

/** 原子消费：返回 true＝本次请求赢得该 code（只有赢家可创建令牌） */
export async function consumeCliAuthCode(db: Db, codeHash: string): Promise<boolean> {
  const rows = await dbQuery<{ codeHash: string }>(
    db,
    `UPDATE cli_auth_codes SET consumed_at = now()
     WHERE code_hash = $1 AND consumed_at IS NULL AND expires_at > now()
     RETURNING code_hash AS "codeHash"`,
    [codeHash],
  );
  return rows.length > 0;
}

/** 撤销刚签发的 code（审计 fail-closed：审计写不出时不留下可用授权码） */
export async function deleteCliAuthCode(db: Db, codeHash: string): Promise<void> {
  await dbQuery(db, `DELETE FROM cli_auth_codes WHERE code_hash = $1`, [codeHash]);
}

/** 机会性清理（签发路径调用；只清一天前已过期的行，索引命中且幂等） */
export async function pruneCliAuthCodes(db: Db): Promise<void> {
  await dbQuery(db, `DELETE FROM cli_auth_codes WHERE expires_at < now() - interval '1 day'`);
}
