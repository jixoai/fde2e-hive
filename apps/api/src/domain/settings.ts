import { dbQuery, type Db } from "../db/pool.ts";

export const REGISTRATION_MODES = ["open", "invite", "closed"] as const;
export type RegistrationMode = (typeof REGISTRATION_MODES)[number];

export function isRegistrationMode(value: unknown): value is RegistrationMode {
  return typeof value === "string" && (REGISTRATION_MODES as readonly string[]).includes(value);
}

export const SETTING_KEYS = {
  registrationMode: "auth.registration_mode",
  initialPasswordTtlHours: "auth.initial_password_ttl_hours",
} as const;

export async function getSetting<T>(db: Db, key: string): Promise<T | null> {
  const rows = await dbQuery<{ value: T }>(db, "SELECT value FROM settings WHERE key = $1", [key]);
  return rows[0]?.value ?? null;
}

export async function setSetting(db: Db, key: string, value: unknown): Promise<void> {
  await dbQuery(
    db,
    `INSERT INTO settings (key, value, updated_at) VALUES ($1, $2::jsonb, now())
     ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`,
    [key, JSON.stringify(value)],
  );
}

/** 注册策略：默认 open（design §8-2：开发/预览期默认开放，正式上线切 invite 属配置操作） */
export async function getRegistrationMode(db: Db): Promise<RegistrationMode> {
  const value = await getSetting<unknown>(db, SETTING_KEYS.registrationMode);
  return isRegistrationMode(value) ? value : "open";
}

export async function getInitialPasswordTtlHours(db: Db): Promise<number> {
  const value = await getSetting<unknown>(db, SETTING_KEYS.initialPasswordTtlHours);
  const n = typeof value === "number" ? value : Number(value);
  return Number.isFinite(n) && n > 0 ? n : 72;
}
