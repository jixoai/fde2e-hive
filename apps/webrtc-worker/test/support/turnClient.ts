import { createHmac, createHash, randomBytes } from "node:crypto";
import { createSocket, type Socket } from "node:dgram";

/**
 * 最小 TURN 客户端（仅测试用）：匿名 Allocate 取 401 挑战 → HMAC 认证 Allocate →
 * 解析 XOR-RELAYED-ADDRESS → Refresh(LIFETIME=0) 释放。
 *
 * 关键：整个流程复用**同一个 UDP socket**（与 coturn 探针一致）——coturn 的
 * stateless nonce 与客户端传输五元组绑定，换源端口会 438 Stale Nonce。
 */
const MAGIC_COOKIE = 0x2112a442;
const MSG_ALLOCATE = 0x0003;
const MSG_REFRESH = 0x0004;

const ATTR_USERNAME = 0x0006;
const ATTR_ERROR_CODE = 0x0009;
const ATTR_LIFETIME = 0x000d;
const ATTR_REALM = 0x0014;
const ATTR_NONCE = 0x0015;
const ATTR_XOR_RELAYED = 0x0016;
const ATTR_REQUESTED_TRANSPORT = 0x0019;

type Attr = { type: number; value: Buffer };
type ParsedMessage = { type: number; attrs: Map<number, Buffer> };

function encode(txid: Buffer, messageType: number, attrs: Attr[]): Buffer {
  const chunks: Buffer[] = [];
  for (const attr of attrs) {
    const head = Buffer.alloc(4);
    head.writeUInt16BE(attr.type, 0);
    head.writeUInt16BE(attr.value.length, 2);
    chunks.push(head, attr.value);
    const padding = (4 - (attr.value.length % 4)) % 4;
    if (padding > 0) chunks.push(Buffer.alloc(padding));
  }
  const body = Buffer.concat(chunks);
  const header = Buffer.alloc(20);
  header.writeUInt16BE(messageType, 0);
  header.writeUInt16BE(body.length, 2);
  header.writeUInt32BE(MAGIC_COOKIE, 4);
  txid.copy(header, 8);
  return Buffer.concat([header, body]);
}

function classOf(messageType: number): number {
  const c1 = (messageType >> 7) & 0x2;
  const c0 = (messageType >> 4) & 0x1;
  return c1 | c0;
}

function parse(response: Buffer, txid: Buffer): ParsedMessage {
  if (response.length < 20) throw new Error("响应短于 STUN 头");
  if (response.readUInt32BE(4) !== MAGIC_COOKIE) throw new Error("magic cookie 不匹配");
  if (!response.subarray(8, 20).equals(txid)) throw new Error("事务 id 不匹配");
  const type = response.readUInt16BE(0);
  const declared = response.readUInt16BE(2);
  if (declared + 20 > response.length) throw new Error("声明的体长越界");
  const attrs = new Map<number, Buffer>();
  let offset = 20;
  while (offset + 4 <= 20 + declared) {
    const attrType = response.readUInt16BE(offset);
    const length = response.readUInt16BE(offset + 2);
    if (offset + 4 + length > 20 + declared) throw new Error("属性长度越界");
    attrs.set(attrType, response.subarray(offset + 4, offset + 4 + length));
    offset += 4 + length;
    while (offset % 4 !== 0) offset += 1;
  }
  return { type, attrs };
}

function errorCode(value: Buffer | undefined): number {
  if (!value || value.length < 4) return -1;
  return (value[2]! & 0x7) * 100 + value[3]!;
}

function withIntegrity(message: Buffer, key: Buffer): Buffer {
  const full = Buffer.from(message);
  full.writeUInt16BE(full.length + 4, 2);
  const mac = createHmac("sha1", key).update(full).digest();
  const header = Buffer.from([0x00, 0x08, 0x00, 0x14]);
  return Buffer.concat([full, header, mac]);
}

function longTermKey(username: string, realm: string, password: string): Buffer {
  return createHash("md5").update(`${username}:${realm}:${password}`).digest();
}

function decodeXorAddress(value: Buffer): { address: string; port: number } {
  if (value.length < 8 || value[1] !== 0x01) throw new Error("非 IPv4 XOR 地址");
  const port = value.readUInt16BE(2) ^ (MAGIC_COOKIE >>> 16);
  const ip = Buffer.alloc(4);
  for (let i = 0; i < 4; i += 1) {
    ip[i] = value[4 + i]! ^ ((MAGIC_COOKIE >>> (24 - i * 8)) & 0xff);
  }
  return { address: [...ip].join("."), port };
}

class TurnSession {
  private readonly socket: Socket;
  private readonly host: string;
  private readonly port: number;
  private pending:
    | { txid: Buffer; resolve: (value: ParsedMessage) => void; reject: (err: Error) => void; timer: NodeJS.Timeout }
    | null = null;

  constructor(host: string, port: number) {
    this.host = host;
    this.port = port;
    this.socket = createSocket("udp4");
    this.socket.on("message", (message) => {
      const pending = this.pending;
      if (!pending) return;
      if (message.length >= 20 && !message.subarray(8, 20).equals(pending.txid)) return;
      this.pending = null;
      clearTimeout(pending.timer);
      try {
        pending.resolve(parse(message, pending.txid));
      } catch (err) {
        pending.reject(err instanceof Error ? err : new Error(String(err)));
      }
    });
    this.socket.on("error", (err) => {
      const pending = this.pending;
      if (!pending) return;
      this.pending = null;
      clearTimeout(pending.timer);
      pending.reject(err);
    });
  }

  roundtrip(request: Buffer, txid: Buffer, timeoutMs: number): Promise<ParsedMessage> {
    if (this.pending !== null) return Promise.reject(new Error("TURN 客户端并发请求"));
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        if (this.pending?.txid !== txid) return;
        this.pending = null;
        reject(new Error("TURN 响应超时"));
      }, timeoutMs);
      this.pending = { txid, resolve, reject, timer };
      this.socket.send(request, this.port, this.host, (err) => {
        if (!err) return;
        const pending = this.pending;
        if (pending?.txid !== txid) return;
        this.pending = null;
        clearTimeout(pending.timer);
        pending.reject(err);
      });
    });
  }

  close(): void {
    const pending = this.pending;
    if (pending) {
      this.pending = null;
      clearTimeout(pending.timer);
      pending.reject(new Error("TURN 会话关闭"));
    }
    try {
      this.socket.close();
    } catch {
      // 已关闭
    }
  }
}

export type TurnAllocation = {
  relayAddress: string;
  relayPort: number;
  realm: string;
};

async function authenticatedAllocate(
  session: TurnSession,
  input: {
    username: string;
    realm: string;
    nonce: Buffer;
    key: Buffer;
    transport: Buffer;
    timeoutMs: number;
    retried: boolean;
  },
): Promise<{ relayAddress: string; relayPort: number; nonce: Buffer }> {
  const txid = randomBytes(12);
  const base = encode(txid, MSG_ALLOCATE, [
    { type: ATTR_REQUESTED_TRANSPORT, value: input.transport },
    { type: ATTR_USERNAME, value: Buffer.from(input.username) },
    { type: ATTR_REALM, value: Buffer.from(input.realm) },
    { type: ATTR_NONCE, value: input.nonce },
  ]);
  const response = await session.roundtrip(
    withIntegrity(base, input.key),
    txid,
    input.timeoutMs,
  );
  if (classOf(response.type) === 2) {
    const relayed = response.attrs.get(ATTR_XOR_RELAYED);
    if (!relayed) throw new Error("Allocate 成功但无 XOR-RELAYED-ADDRESS");
    const decoded = decodeXorAddress(relayed);
    return { relayAddress: decoded.address, relayPort: decoded.port, nonce: input.nonce };
  }
  const code = errorCode(response.attrs.get(ATTR_ERROR_CODE));
  if (code === 438 && !input.retried) {
    const newNonce = response.attrs.get(ATTR_NONCE);
    if (newNonce && newNonce.length > 0) {
      return authenticatedAllocate(session, { ...input, nonce: newNonce, retried: true });
    }
  }
  throw new Error(`认证 Allocate 失败：class=${classOf(response.type)} code=${code}`);
}

export async function allocateTurn(input: {
  host: string;
  port: number;
  username: string;
  credential: string;
  timeoutMs?: number;
}): Promise<TurnAllocation> {
  const timeoutMs = input.timeoutMs ?? 3_000;
  const session = new TurnSession(input.host, input.port);
  try {
    const transport = Buffer.from([17, 0, 0, 0]); // UDP relay
    const txid1 = randomBytes(12);
    const anonymous = encode(txid1, MSG_ALLOCATE, [
      { type: ATTR_REQUESTED_TRANSPORT, value: transport },
    ]);
    const challenge = await session.roundtrip(anonymous, txid1, timeoutMs);
    if (classOf(challenge.type) !== 3 || errorCode(challenge.attrs.get(ATTR_ERROR_CODE)) !== 401) {
      throw new Error(
        `匿名 Allocate 期望 401，实际 class=${classOf(challenge.type)} code=${errorCode(
          challenge.attrs.get(ATTR_ERROR_CODE),
        )}`,
      );
    }
    const realm = challenge.attrs.get(ATTR_REALM)?.toString("utf8") ?? "";
    const nonce = challenge.attrs.get(ATTR_NONCE);
    if (realm === "" || !nonce || nonce.length === 0) {
      throw new Error("401 挑战缺 REALM/NONCE");
    }

    const key = longTermKey(input.username, realm, input.credential);
    const allocation = await authenticatedAllocate(session, {
      username: input.username,
      realm,
      nonce,
      key,
      transport,
      timeoutMs,
      retried: false,
    });

    // 释放分配（LIFETIME=0），不让探针/E2E 留下 relay 资源
    const txid3 = randomBytes(12);
    const lifetime = Buffer.alloc(4);
    lifetime.writeUInt32BE(0, 0);
    const baseRefresh = encode(txid3, MSG_REFRESH, [
      { type: ATTR_LIFETIME, value: lifetime },
      { type: ATTR_USERNAME, value: Buffer.from(input.username) },
      { type: ATTR_REALM, value: Buffer.from(realm) },
      { type: ATTR_NONCE, value: allocation.nonce },
    ]);
    try {
      await session.roundtrip(withIntegrity(baseRefresh, key), txid3, timeoutMs);
    } catch {
      // 释放失败不影响分配成功断言（TTL 自动过期兜底）
    }

    return { relayAddress: allocation.relayAddress, relayPort: allocation.relayPort, realm };
  } finally {
    session.close();
  }
}
