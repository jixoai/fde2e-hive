/**
 * 私有存储原语（目录 0700、文件 0600、原子写）——config.json 与 credentials.json 共用。
 *
 * 原子写：同目录临时文件（0600）→ rename 覆盖；失败清理临时文件。rename 在同一文件系统
 * 内是原子的，读侧永远看到完整旧值或完整新值。
 */
import { chmodSync, mkdirSync, readFileSync, renameSync, rmSync, statSync, writeFileSync } from "node:fs";
import path from "node:path";

export const PRIVATE_DIR_MODE = 0o700;
export const PRIVATE_FILE_MODE = 0o600;

/** 建目录（递归）并确保权限 0700（mkdir 结果受 umask 影响，显式 chmod） */
export function ensurePrivateDir(dir: string): void {
  mkdirSync(dir, { recursive: true, mode: PRIVATE_DIR_MODE });
  try {
    chmodSync(dir, PRIVATE_DIR_MODE);
  } catch {
    // 目录可能位于不支持 chmod 的文件系统（如 Windows）；权限门以平台能力为准
  }
}

/** 读文件；不存在返回 null；其它 IO 错误照抛 */
export function readFileOptional(file: string): string | null {
  try {
    return readFileSync(file, "utf8");
  } catch (err) {
    if (err instanceof Error && (err as NodeJS.ErrnoException).code === "ENOENT") return null;
    throw err;
  }
}

/** 原子写私有文件（0600）：tmp + rename */
export function writeFilePrivateAtomic(file: string, content: string): void {
  ensurePrivateDir(path.dirname(file));
  const tmp = `${file}.tmp-${process.pid}-${Date.now().toString(36)}`;
  try {
    writeFileSync(tmp, content, { encoding: "utf8", mode: PRIVATE_FILE_MODE });
    try {
      chmodSync(tmp, PRIVATE_FILE_MODE);
    } catch {
      // 同上：平台不支持时以既有能力为准
    }
    renameSync(tmp, file);
  } catch (err) {
    rmSync(tmp, { force: true });
    throw err;
  }
}

/** 文件权限位（测试断言 0600 用）；不存在返回 null */
export function fileModeOf(file: string): number | null {
  try {
    return statSync(file).mode & 0o777;
  } catch {
    return null;
  }
}
