import { createInterface } from "node:readline/promises";
import { synthesizeEmail, createAuth } from "../auth/index.ts";
import { PASSWORD_MAX_LENGTH, PASSWORD_MIN_LENGTH } from "../auth/password.ts";
import { usernameErrorMessages, validateUsernameFormat } from "../auth/username.ts";
import { loadConfig } from "../config.ts";
import { getAccountByUsername, updateAccountFlags } from "../domain/accounts.ts";
import { createPool } from "../db/pool.ts";

/**
 * bootstrap admin（design §1.3 / T1.4）：
 * 一次性环境变量（ADMIN_USERNAME / ADMIN_PASSWORD / ADMIN_DISPLAY_NAME）或交互输入；
 * 重复执行幂等：同名 admin 存在即跳过；同名账号存在但非 admin → 提升为 admin。
 * 密码只入 Argon2id 哈希，本体不落任何日志。
 */
async function questionHidden(prompt: string): Promise<string> {
  return await new Promise<string>((resolve) => {
    const stdin = process.stdin;
    const wasRaw = Boolean(stdin.isRaw);
    const originalWrite = process.stdout.write.bind(process.stdout);
    let muted = true;
    process.stdout.write = ((chunk: unknown, enc?: unknown, cb?: unknown) => {
      if (!muted) {
        return (originalWrite as unknown as (c: unknown, e?: unknown, b?: unknown) => boolean)(chunk, enc, cb);
      }
      return true;
    }) as typeof process.stdout.write;
    stdin.setRawMode?.(true);
    stdin.resume();
    let value = "";
    const cleanup = () => {
      stdin.removeListener("data", onData);
      stdin.setRawMode?.(wasRaw);
      stdin.pause();
      process.stdout.write = originalWrite;
    };
    const onData = (chunk: Buffer) => {
      for (const char of chunk.toString("utf8")) {
        if (char === "\r" || char === "\n") {
          cleanup();
          process.stdout.write("\n");
          resolve(value);
          return;
        }
        if (char === "\u0003") {
          cleanup();
          process.stdout.write("\n");
          process.exit(130);
        }
        if (char === "\u007f") {
          value = value.slice(0, -1);
          continue;
        }
        if (char >= " ") value += char;
      }
    };
    originalWrite(prompt);
    stdin.on("data", onData);
  });
}

async function main(): Promise<number> {
  const config = loadConfig();
  const pool = createPool(config.databaseUrl);
  try {
    const auth = createAuth(config, pool);

    let username = process.env.ADMIN_USERNAME?.trim() ?? "";
    let password = process.env.ADMIN_PASSWORD ?? "";
    const displayName = process.env.ADMIN_DISPLAY_NAME?.trim() ?? "";

    if ((!username || !password) && process.stdin.isTTY) {
      const rl = createInterface({ input: process.stdin, output: process.stdout });
      if (!username) {
        username = (await rl.question("admin 用户名（3-30 位小写字母/数字）: ")).trim();
      }
      rl.close();
      if (!password) {
        password = await questionHidden("admin 密码（输入不回显）: ");
      }
    }

    if (!username || !password) {
      console.error("用法：ADMIN_USERNAME=... ADMIN_PASSWORD=... pnpm bootstrap:admin（或在 TTY 交互输入）");
      return 2;
    }
    const check = validateUsernameFormat(username);
    if (!check.ok) {
      console.error(`admin 用户名不合法：${usernameErrorMessages(check.reason)}`);
      return 2;
    }
    if (password.length < PASSWORD_MIN_LENGTH || password.length > PASSWORD_MAX_LENGTH) {
      console.error(`admin 密码长度须为 ${PASSWORD_MIN_LENGTH}-${PASSWORD_MAX_LENGTH} 位`);
      return 2;
    }

    const existing = await getAccountByUsername(pool, check.username);
    if (existing) {
      if (existing.role === "admin") {
        console.log(`[bootstrap] 幂等跳过：admin「${check.username}」已存在（id ${existing.id}）`);
        return 0;
      }
      await updateAccountFlags(pool, existing.id, { role: "admin" });
      console.log(`[bootstrap] 幂等：账号「${check.username}」已存在，已提升为 admin（id ${existing.id}）`);
      return 0;
    }

    const created = await auth.api.signUpEmail({
      body: {
        email: synthesizeEmail(check.username),
        password,
        name: displayName || check.username,
        username: check.username,
      },
    });
    const userId = created.user.id;
    await updateAccountFlags(pool, userId, {
      role: "admin",
      createdVia: "internal",
      createdBy: "bootstrap",
      mustChangePassword: false,
      initialPasswordExpiresAt: null,
    });
    console.log(`[bootstrap] 已创建 admin「${check.username}」（id ${userId}），可直接登录管理面`);
    return 0;
  } finally {
    await pool.end();
  }
}

const code = await main();
process.exit(code);
