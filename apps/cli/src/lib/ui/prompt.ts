/**
 * 交互输入（design §6.3）：TTY 缺参补全（text/枚举选择/掩码）＋确认提问。
 *
 * 非 TTY 纪律（spec「交互式补全与 stdin 约定」）：
 * - 必填参数缺失且非 TTY → 调用方直接以 UsageError 结束（exit 2），MUST NOT 等待；
 * - 敏感字段在非 TTY 时接受 stdin 管道读一行（`--token -` 语义，见 readLineFromStdin）。
 */
import { createInterface } from "node:readline/promises";
import type { Ask, InputStreamLike, OutputStreamLike } from "../runtime/types.ts";
import { UsageError } from "../errors.ts";

export type PromptIo = { stdin: InputStreamLike; stderr: OutputStreamLike };

function toText(chunk: unknown): string {
  if (typeof chunk === "string") return chunk;
  if (chunk instanceof Uint8Array) return Buffer.from(chunk).toString("utf8");
  return "";
}

/** 从 stdin 读一行（到首个 \n 为止）；stdin 结束且无内容返回 null */
export async function readLineFromStdin(stdin: InputStreamLike): Promise<string | null> {
  return new Promise<string | null>((resolve) => {
    let buffer = "";
    let settled = false;
    const finish = (value: string | null): void => {
      if (settled) return;
      settled = true;
      stdin.removeListener?.("data", onData);
      stdin.removeListener?.("end", onEnd);
      resolve(value);
    };
    const onData = (chunk?: unknown): void => {
      const text = toText(chunk);
      const index = text.indexOf("\n");
      if (index >= 0) {
        buffer += text.slice(0, index);
        finish(buffer);
      } else {
        buffer += text;
      }
    };
    const onEnd = (): void => finish(buffer.length > 0 ? buffer : null);
    stdin.setEncoding?.("utf8");
    stdin.on("data", onData);
    stdin.on("end", onEnd);
    stdin.resume?.();
  });
}

/** 掩码输入（逐字符读、零回显；仅 TTY 可用） */
export async function readMaskedFromTty(io: PromptIo, message: string): Promise<string> {
  const stdin = io.stdin;
  if (stdin.isTTY !== true || typeof stdin.setRawMode !== "function") {
    throw new UsageError("当前环境不支持掩码输入", {
      hint: "改用 `--token -`（stdin 管道）或设置 HIVE_API_TOKEN。",
    });
  }
  io.stderr.write(message);
  stdin.setRawMode(true);
  stdin.resume?.();
  return new Promise<string>((resolve, reject) => {
    let buffer = "";
    let settled = false;
    const cleanup = (): void => {
      if (settled) return;
      settled = true;
      stdin.setRawMode?.(false);
      stdin.removeListener?.("data", onData);
      stdin.pause?.();
    };
    const onData = (chunk?: unknown): void => {
      const text = toText(chunk);
      for (const ch of text) {
        if (ch === "\r" || ch === "\n") {
          io.stderr.write("\n");
          cleanup();
          resolve(buffer);
          return;
        }
        if (ch === "\u0003") {
          io.stderr.write("\n");
          cleanup();
          reject(new UsageError("已取消输入（^C）"));
          return;
        }
        if (ch === "\u007f" || ch === "\b") {
          buffer = buffer.slice(0, -1);
          continue;
        }
        if (ch >= " ") buffer += ch;
      }
    };
    stdin.on("data", onData);
  });
}

/** 普通文本问答（readline；仅 TTY 调用） */
export async function askText(io: PromptIo, message: string): Promise<string> {
  const rl = createInterface({
    input: io.stdin as unknown as NodeJS.ReadableStream,
    output: io.stderr as unknown as NodeJS.WritableStream,
    terminal: io.stdin.isTTY === true,
  });
  try {
    const answer = await rl.question(`${message} `);
    return answer.trim();
  } finally {
    rl.close();
  }
}

export function createAsk(io: PromptIo): Ask {
  return {
    text: (options) => askText(io, options.message),
    masked: (options) => readMaskedFromTty(io, options.message),
    async select(options) {
      const choices = options.choices;
      const lines = choices.map((choice, index) => `  ${index + 1}) ${choice}`).join("\n");
      io.stderr.write(`${lines}\n`);
      for (;;) {
        const answer = await askText(io, `${options.message}（1-${choices.length}）`);
        if (/^\d+$/.test(answer)) {
          const index = Number(answer) - 1;
          const picked = choices[index];
          if (picked !== undefined) return picked;
        } else if (choices.includes(answer)) {
          return answer;
        }
        io.stderr.write(`无效选择：请从 ${choices.join(" | ")} 中选择\n`);
      }
    },
    async confirm(options) {
      const suffix = options.default === true ? " [Y/n]" : " [y/N]";
      const answer = (await askText(io, `${options.message}${suffix}`)).toLowerCase();
      if (answer.length === 0) return options.default === true;
      return answer === "y" || answer === "yes";
    },
  };
}
