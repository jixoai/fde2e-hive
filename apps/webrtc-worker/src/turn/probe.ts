import { randomBytes } from "node:crypto";
import { createSocket } from "node:dgram";

/**
 * coturn 可达探针：一次 RFC 5389 STUN Binding（UDP）。
 * 只验证监听与 STUN 栈活性，不读凭据、不做 Allocate、不占 relay 资源。
 */
const MAGIC_COOKIE = 0x2112a442;
const BINDING_REQUEST = 0x0001;

export type CoturnProbeResult =
  | { reachable: true; rttMs: number }
  | { reachable: false; error: string };

export function probeCoturn(host: string, port: number, timeoutMs: number): Promise<CoturnProbeResult> {
  return new Promise((resolve) => {
    const startedAt = performance.now();
    const transactionId = randomBytes(12);
    const request = Buffer.alloc(20);
    request.writeUInt16BE(BINDING_REQUEST, 0);
    request.writeUInt16BE(0, 2);
    request.writeUInt32BE(MAGIC_COOKIE, 4);
    transactionId.copy(request, 8);

    const socket = createSocket("udp4");
    let settled = false;
    let timer: NodeJS.Timeout | undefined;

    const finish = (result: CoturnProbeResult): void => {
      if (settled) return;
      settled = true;
      if (timer !== undefined) clearTimeout(timer);
      socket.removeAllListeners();
      try {
        socket.close();
      } catch {
        // 已关闭
      }
      resolve(result);
    };

    timer = setTimeout(() => finish({ reachable: false, error: "timeout" }), timeoutMs);
    socket.once("error", (err) => finish({ reachable: false, error: err.message }));
    socket.on("message", (response) => {
      if (response.length < 20) {
        finish({ reachable: false, error: "short response" });
        return;
      }
      if (response.readUInt32BE(4) !== MAGIC_COOKIE) {
        finish({ reachable: false, error: "bad magic cookie" });
        return;
      }
      if (!response.subarray(8, 20).equals(transactionId)) return; // 非本事务回包，忽略
      const messageType = response.readUInt16BE(0);
      // 类别位：bit8(C1) / bit4(C0)；2＝成功响应
      const classBits = ((messageType >> 7) & 0x2) | ((messageType >> 4) & 0x1);
      if (classBits !== 2) {
        finish({ reachable: false, error: `unexpected stun class ${classBits}` });
        return;
      }
      finish({ reachable: true, rttMs: Math.max(0, Math.round(performance.now() - startedAt)) });
    });
    socket.send(request, port, host, (err) => {
      if (err) finish({ reachable: false, error: err.message });
    });
  });
}
