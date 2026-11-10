/**
 * 凭据文件 `~/.config/hive/credentials.json`（design §5.4；目录 0700、文件 0600、原子写）。
 *
 * 解析优先级（日志卫生纪律）：`HIVE_API_TOKEN`（env）＞ 存储凭据 ＞ 无。
 * 无效/过期凭据 MUST 报错并指路重新登录，MUST NOT 静默降级为匿名。
 */
import { rmSync } from "node:fs";
import { CliError } from "./errors.ts";
import { credentialsPath } from "./paths.ts";
import { fileModeOf, readFileOptional, writeFilePrivateAtomic, PRIVATE_FILE_MODE } from "./store.ts";

export type StoredCredentials = {
  schemaVersion: 1;
  /** 令牌明文（0600 文件；绝不出现在日志/错误） */
  token: string;
  tokenId?: string | null;
  name?: string | null;
  scopes?: string[];
  expiresAt?: string | null;
  apiBase?: string;
  createdAt: string;
};

export type AuthSource = "env-token" | "stored-token" | "none";

const RELOGIN_HINT = "运行 `hive auth login` 重新登录。";

export function credentialsFileMode(env: Record<string, string | undefined>): number | null {
  return fileModeOf(credentialsPath(env));
}

/** 读取存储凭据；文件缺失 → null；损坏 → CliError（不静默降级） */
export function readCredentials(env: Record<string, string | undefined>): StoredCredentials | null {
  const path = credentialsPath(env);
  const text = readFileOptional(path);
  if (text === null) return null;
  const fail = (reason: string): never => {
    throw new CliError(`凭据文件无效（${reason}）：${path}`, { hint: RELOGIN_HINT });
  };
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return fail("不是合法 JSON");
  }
  if (parsed === null || typeof parsed !== "object") return fail("不是 JSON 对象");
  const record = parsed as Record<string, unknown>;
  if (record.schemaVersion !== 1) return fail(`schemaVersion 非法（${String(record.schemaVersion)}）`);
  if (typeof record.token !== "string" || record.token.length === 0) return fail("缺少 token 字段");
  const credentials: StoredCredentials = {
    schemaVersion: 1,
    token: record.token,
    createdAt: typeof record.createdAt === "string" ? record.createdAt : new Date().toISOString(),
  };
  if (typeof record.tokenId === "string") credentials.tokenId = record.tokenId;
  if (typeof record.name === "string") credentials.name = record.name;
  if (Array.isArray(record.scopes) && record.scopes.every((item) => typeof item === "string")) {
    credentials.scopes = record.scopes as string[];
  }
  if (typeof record.expiresAt === "string") credentials.expiresAt = record.expiresAt;
  if (typeof record.apiBase === "string") credentials.apiBase = record.apiBase;
  return credentials;
}

export function writeCredentials(
  env: Record<string, string | undefined>,
  credentials: Omit<StoredCredentials, "createdAt"> & { createdAt?: string },
): void {
  const payload: StoredCredentials = {
    ...credentials,
    createdAt: credentials.createdAt ?? new Date().toISOString(),
  };
  writeFilePrivateAtomic(credentialsPath(env), `${JSON.stringify(payload, null, 2)}\n`);
}

export function clearCredentials(env: Record<string, string | undefined>): boolean {
  const path = credentialsPath(env);
  const exists = readFileOptional(path) !== null;
  if (exists) {
    rmSync(path, { force: true });
  }
  return exists;
}

export type TokenResolution = {
  token: string | undefined;
  source: AuthSource;
  credentials: StoredCredentials | null;
};

/** 令牌解析（env 优先）；过期存储凭据 → CliError 指路重登 */
export function resolveToken(
  env: Record<string, string | undefined>,
  now: Date = new Date(),
): TokenResolution {
  const envToken = env.HIVE_API_TOKEN?.trim();
  if (envToken !== undefined && envToken.length > 0) {
    return { token: envToken, source: "env-token", credentials: null };
  }
  const credentials = readCredentials(env);
  if (credentials === null) return { token: undefined, source: "none", credentials: null };
  if (typeof credentials.expiresAt === "string" && credentials.expiresAt.length > 0) {
    const expiresAt = new Date(credentials.expiresAt);
    if (!Number.isNaN(expiresAt.getTime()) && expiresAt.getTime() <= now.getTime()) {
      throw new CliError(`存储凭据已过期（${credentials.expiresAt}）`, { hint: RELOGIN_HINT });
    }
  }
  return { token: credentials.token, source: "stored-token", credentials };
}

export { PRIVATE_FILE_MODE };
