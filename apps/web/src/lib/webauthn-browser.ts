// FDE2E Hive web —— 浏览器 WebAuthn 适配层（纯函数，可单测）
//
// 职责：把服务端下发的 WebAuthn options JSON 转成 navigator.credentials
// 需要的二进制结构，再把浏览器返回的凭据序列化为服务端可校验的 JSON。
// 不直接触碰 React / hooks，便于在 jsdom 下用假的 navigator.credentials 单测。

/* -------------------------------------------------------------------------- */
/* base64url <-> ArrayBuffer                                                   */
/* -------------------------------------------------------------------------- */

export function base64UrlToBytes(value: string): Uint8Array<ArrayBuffer> {
  const normalized = value.replace(/-/g, "+").replace(/_/g, "/");
  const padded = normalized + "=".repeat((4 - (normalized.length % 4)) % 4);
  const binary = atob(padded);
  const bytes = new Uint8Array(new ArrayBuffer(binary.length));
  for (let i = 0; i < binary.length; i += 1) bytes[i] = binary.charCodeAt(i);
  return bytes;
}

export function bytesToBase64Url(bytes: ArrayBuffer | Uint8Array): string {
  const view = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  let binary = "";
  for (let i = 0; i < view.length; i += 1) binary += String.fromCharCode(view[i]);
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
}

/** 服务端 challenge 是 base64url 字符串，浏览器要求 BufferSource。 */
export function decodeChallenge(challenge: string): Uint8Array<ArrayBuffer> {
  return base64UrlToBytes(challenge);
}

/* -------------------------------------------------------------------------- */
/* Options 反序列化                                                            */
/* -------------------------------------------------------------------------- */

export type PublicKeyCredentialDescriptorJSON = {
  id: string;
  type: string;
  transports?: string[];
};

export type CredentialAssertionOptionsJSON = {
  publicKey?: {
    challenge: string;
    rpId?: string;
    allowCredentials?: PublicKeyCredentialDescriptorJSON[];
    userVerification?: UserVerificationRequirement;
    timeout?: number;
  };
  challenge?: string;
  rpId?: string;
  allowCredentials?: PublicKeyCredentialDescriptorJSON[];
  userVerification?: UserVerificationRequirement;
  timeout?: number;
};

export type CredentialCreationOptionsJSON = {
  publicKey?: {
    challenge: string;
    rp: { id?: string; name: string };
    user: { id: string; name: string; displayName: string };
    pubKeyCredParams: Array<{ type: string; alg: number }>;
    excludeCredentials?: PublicKeyCredentialDescriptorJSON[];
    authenticatorSelection?: AuthenticatorSelectionCriteria;
    timeout?: number;
    attestation?: AttestationConveyancePreference;
  };
  challenge?: string;
  rp?: { id?: string; name: string };
  user?: { id: string; name: string; displayName: string };
  pubKeyCredParams?: Array<{ type: string; alg: number }>;
  excludeCredentials?: PublicKeyCredentialDescriptorJSON[];
  authenticatorSelection?: AuthenticatorSelectionCriteria;
  timeout?: number;
  attestation?: AttestationConveyancePreference;
};

function descriptorToRaw(desc: PublicKeyCredentialDescriptorJSON): PublicKeyCredentialDescriptor {
  const raw: PublicKeyCredentialDescriptor = {
    id: base64UrlToBytes(desc.id),
    type: desc.type as PublicKeyCredentialType,
  };
  if (desc.transports && desc.transports.length > 0) {
    raw.transports = desc.transports as AuthenticatorTransport[];
  }
  return raw;
}

/** 把服务端 CredentialAssertion JSON 转成 navigator.credentials.get() 参数。 */
export function assertionOptionsFromJSON(
  options: CredentialAssertionOptionsJSON,
): PublicKeyCredentialRequestOptions {
  const pk = options.publicKey ?? options;
  const challenge = pk.challenge;
  if (!challenge) throw new Error("挑战缺失");
  const request: PublicKeyCredentialRequestOptions = {
    challenge: decodeChallenge(challenge),
  };
  if (pk.rpId) request.rpId = pk.rpId;
  if (pk.timeout) request.timeout = pk.timeout;
  if (pk.userVerification) request.userVerification = pk.userVerification;
  if (pk.allowCredentials && pk.allowCredentials.length > 0) {
    request.allowCredentials = pk.allowCredentials.map(descriptorToRaw);
  }
  return request;
}

/** 把服务端 CredentialCreation JSON 转成 navigator.credentials.create() 参数。 */
export function creationOptionsFromJSON(
  options: CredentialCreationOptionsJSON,
): PublicKeyCredentialCreationOptions {
  const pk = options.publicKey ?? options;
  if (!pk.challenge) throw new Error("挑战缺失");
  if (!pk.rp || !pk.user || !pk.pubKeyCredParams) throw new Error("注册参数不完整");
  const creation: PublicKeyCredentialCreationOptions = {
    challenge: decodeChallenge(pk.challenge),
    rp: { name: pk.rp.name, ...(pk.rp.id ? { id: pk.rp.id } : {}) },
    user: {
      id: base64UrlToBytes(pk.user.id),
      name: pk.user.name,
      displayName: pk.user.displayName,
    },
    pubKeyCredParams: pk.pubKeyCredParams.map((p) => ({
      type: p.type as PublicKeyCredentialType,
      alg: p.alg,
    })),
  };
  if (pk.timeout) creation.timeout = pk.timeout;
  if (pk.attestation) creation.attestation = pk.attestation;
  if (pk.authenticatorSelection) creation.authenticatorSelection = pk.authenticatorSelection;
  if (pk.excludeCredentials && pk.excludeCredentials.length > 0) {
    creation.excludeCredentials = pk.excludeCredentials.map(descriptorToRaw);
  }
  return creation;
}

/* -------------------------------------------------------------------------- */
/* 凭据序列化（浏览器 → JSON）                                                 */
/* -------------------------------------------------------------------------- */

function bufferToBase64Url(value: ArrayBuffer | null | undefined): string {
  if (!value) return "";
  return bytesToBase64Url(value);
}

/** 序列化断言响应（登录），字段对齐服务端 protocol.CredentialAssertionResponse。 */
export function serializeAssertionCredential(credential: PublicKeyCredential): Record<string, unknown> {
  const response = credential.response as AuthenticatorAssertionResponse;
  return {
    id: credential.id,
    rawId: bufferToBase64Url(credential.rawId),
    type: credential.type,
    clientExtensionResults: credential.getClientExtensionResults?.() ?? {},
    response: {
      clientDataJSON: bufferToBase64Url(response.clientDataJSON),
      authenticatorData: bufferToBase64Url(response.authenticatorData),
      signature: bufferToBase64Url(response.signature),
      ...(response.userHandle
        ? { userHandle: bufferToBase64Url(response.userHandle) }
        : {}),
    },
  };
}

/** 序列化证明响应（注册），字段对齐服务端 protocol.CredentialCreationResponse。 */
export function serializeAttestationCredential(credential: PublicKeyCredential): Record<string, unknown> {
  const response = credential.response as AuthenticatorAttestationResponse;
  const transports =
    typeof response.getTransports === "function" ? response.getTransports() : undefined;
  return {
    id: credential.id,
    rawId: bufferToBase64Url(credential.rawId),
    type: credential.type,
    clientExtensionResults: credential.getClientExtensionResults?.() ?? {},
    response: {
      clientDataJSON: bufferToBase64Url(response.clientDataJSON),
      attestationObject: bufferToBase64Url(response.attestationObject),
      ...(transports && transports.length > 0 ? { transports } : {}),
    },
  };
}

/* -------------------------------------------------------------------------- */
/* 能力检测 + navigator.credentials 调用                                       */
/* -------------------------------------------------------------------------- */

export type PasskeySupport =
  | { supported: true }
  | { supported: false; reason: string };

/** 检测当前浏览器/上下文是否可用 Passkey。 */
export function detectPasskeySupport(): PasskeySupport {
  if (typeof window === "undefined") {
    return { supported: false, reason: "当前环境不支持通行密钥（缺少浏览器窗口）" };
  }
  if (typeof window.PublicKeyCredential === "undefined") {
    return { supported: false, reason: "当前浏览器不支持通行密钥（WebAuthn）" };
  }
  if (typeof navigator === "undefined" || !navigator.credentials) {
    return { supported: false, reason: "当前浏览器不支持凭据管理（Credentials API）" };
  }
  if (typeof window.isSecureContext === "boolean" && !window.isSecureContext) {
    return { supported: false, reason: "通行密钥需要 HTTPS 或 localhost 安全上下文" };
  }
  return { supported: true };
}

export type CredentialGetter = {
  get: (options?: CredentialRequestOptions) => Promise<Credential | null>;
  create: (options?: CredentialCreationOptions) => Promise<Credential | null>;
};

/** 读取 navigator.credentials；测试可注入假实现。 */
export function credentialsApi(): CredentialGetter | null {
  if (typeof navigator === "undefined" || !navigator.credentials) return null;
  return navigator.credentials as unknown as CredentialGetter;
}

export class PasskeyUserCancelledError extends Error {
  constructor() {
    super("已取消通行密钥操作");
    this.name = "PasskeyUserCancelledError";
  }
}

/** getUser() 的标准封装：区分用户取消（NotAllowedError）与其他错误。 */
export async function getAssertionCredential(
  options: CredentialAssertionOptionsJSON,
  api: CredentialGetter | null = credentialsApi(),
): Promise<Record<string, unknown>> {
  if (!api) throw new Error("当前浏览器不支持凭据管理（Credentials API）");
  let credential: Credential | null;
  try {
    credential = await api.get({ publicKey: assertionOptionsFromJSON(options) });
  } catch (error) {
    if (isUserCancellation(error)) throw new PasskeyUserCancelledError();
    throw error;
  }
  if (!credential) throw new PasskeyUserCancelledError();
  return serializeAssertionCredential(credential as PublicKeyCredential);
}

/** create() 的标准封装：区分用户取消与其他错误。 */
export async function createAttestationCredential(
  options: CredentialCreationOptionsJSON,
  api: CredentialGetter | null = credentialsApi(),
): Promise<Record<string, unknown>> {
  if (!api) throw new Error("当前浏览器不支持凭据管理（Credentials API）");
  let credential: Credential | null;
  try {
    credential = await api.create({ publicKey: creationOptionsFromJSON(options) });
  } catch (error) {
    if (isUserCancellation(error)) throw new PasskeyUserCancelledError();
    throw error;
  }
  if (!credential) throw new PasskeyUserCancelledError();
  return serializeAttestationCredential(credential as PublicKeyCredential);
}

function isUserCancellation(error: unknown): boolean {
  const name = (error as { name?: string } | null)?.name;
  return name === "NotAllowedError" || name === "AbortError";
}
