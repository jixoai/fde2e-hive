import { createSocket, type Socket } from "node:dgram";
import { afterEach, describe, expect, it } from "vitest";
import { probeCoturn } from "../src/turn/probe.ts";

const servers: Socket[] = [];

afterEach(() => {
  for (const server of servers.splice(0)) {
    try {
      server.close();
    } catch {
      // 已关闭
    }
  }
});

async function startFakeStun(): Promise<number> {
  const server = createSocket("udp4");
  servers.push(server);
  server.on("message", (message, rinfo) => {
    if (message.length < 20) return;
    const response = Buffer.from(message.subarray(0, 20));
    response.writeUInt16BE(0x0101, 0); // Binding success response
    response.writeUInt16BE(0, 2);
    server.send(response, rinfo.port, rinfo.address);
  });
  await new Promise<void>((resolve) => server.bind(0, "127.0.0.1", resolve));
  return server.address().port;
}

async function freeUdpPort(): Promise<number> {
  const socket = createSocket("udp4");
  await new Promise<void>((resolve) => socket.bind(0, "127.0.0.1", resolve));
  const port = socket.address().port;
  await new Promise<void>((resolve) => socket.close(resolve));
  return port;
}

describe("T3.3 coturn 可达探针（STUN Binding）", () => {
  it("收到 Binding 成功响应 → reachable true", async () => {
    const port = await startFakeStun();
    const result = await probeCoturn("127.0.0.1", port, 1_000);
    expect(result.reachable).toBe(true);
    if (result.reachable) expect(result.rttMs).toBeGreaterThanOrEqual(0);
  });

  it("无响应 → reachable false（超时/连接错误）", async () => {
    const port = await freeUdpPort();
    const result = await probeCoturn("127.0.0.1", port, 200);
    expect(result.reachable).toBe(false);
    if (!result.reachable) expect(result.error.length).toBeGreaterThan(0);
  });

  it("非 STUN 回包（broken cookie）→ reachable false", async () => {
    const server = createSocket("udp4");
    servers.push(server);
    server.on("message", (_message, rinfo) => {
      const response = Buffer.alloc(20);
      response.writeUInt16BE(0x0101, 0);
      response.writeUInt32BE(0xdeadbeef, 4);
      server.send(response, rinfo.port, rinfo.address);
    });
    await new Promise<void>((resolve) => server.bind(0, "127.0.0.1", resolve));
    const result = await probeCoturn("127.0.0.1", server.address().port, 500);
    expect(result).toEqual({ reachable: false, error: "bad magic cookie" });
  });
});
