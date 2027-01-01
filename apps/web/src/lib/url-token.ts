// FDE2E Hive web —— URL 令牌（标签页级凭证）内存态
//
// 设计（Owner 2026-12-31）：带 token 的链接打开后，令牌一直保留在地址栏（?token= / #token=）
// 作为当前标签页的凭证；它只存在于当前标签页的内存（模块级变量，随标签页 JS 域存亡），
// 绝不写入 localStorage/sessionStorage/Cookie/history state，也不写入 DB 会话。
// 同一浏览器多个标签页各持各的令牌 → 同时打开多个 AI 员工链接互不冲突；普通 API 请求
// 带 X-Hive-Token 头（优先于浏览器属主 Cookie），无法自定义头的资源/SSE/附件通道用
// withUrlTokenQuery 追加 token 查询参数。
import { readTokenLoginToken } from "@/lib/entry";

const URL_TOKEN_HEADER = "X-Hive-Token";

/** 当前标签页的 URL 令牌（仅内存；null ＝非令牌标签页，走普通 Cookie 流程）。 */
let activeToken: string | null = null;

/** 读取当前 URL（search 优先，其次 hash）中的令牌；空值返回 null。 */
export function readUrlTokenFromLocation(): string | null {
  if (typeof window === "undefined") return null;
  return readTokenLoginToken(window.location.search, window.location.hash);
}

/** 设置当前标签页的活动令牌（模块内存；不触碰任何浏览器存储）。 */
export function setActiveUrlToken(token: string): void {
  const trimmed = token.trim();
  activeToken = trimmed === "" ? null : trimmed;
}

/** 当前标签页的活动令牌（无则 null）。 */
export function getActiveUrlToken(): string | null {
  return activeToken;
}

/** 清除当前标签页的活动令牌（退出/失效后调用；不影响其它标签页或 Cookie）。 */
export function clearActiveUrlToken(): void {
  activeToken = null;
}

/** 测试复位钩子：清空模块级活动令牌。 */
export function resetUrlTokenForTests(): void {
  activeToken = null;
}

/**
 * 向请求头注入 X-Hive-Token（仅当存在活动令牌；调用方已显式设置时保留调用方值）。
 * 返回新的 Headers 实例，不修改入参。
 */
export function urlTokenHeaders(headers?: HeadersInit): Headers {
  const merged = new Headers(headers);
  if (activeToken && !merged.has(URL_TOKEN_HEADER)) {
    merged.set(URL_TOKEN_HEADER, activeToken);
  }
  return merged;
}

/**
 * URL 是否已自带 token（query `?token=`/`&token=`，或 hash `#token=`/`&token=`）。
 * hash 形式的 `#token=` 链接已把令牌放在地址栏，不能再补一份 query 造成双份。
 */
function urlHasTokenParam(url: string): boolean {
  const hashIndex = url.indexOf("#");
  const beforeHash = hashIndex >= 0 ? url.slice(0, hashIndex) : url;
  if (/[?&]token=/.test(beforeHash)) return true;
  if (hashIndex < 0) return false;
  const rawHash = url.slice(hashIndex + 1);
  if (/^(hive_|hvt_)/.test(rawHash)) return true;
  const hashParams = new URLSearchParams(rawHash);
  return hashParams.get("token")?.trim() ? true : false;
}

/**
 * 给同源 URL 追加 token 查询参数（供 <img src>、SSE EventSource、附件 <a href> 等
 * 无法设置自定义头的通道）。保留 path、其它 query 与 hash；已带 token（query 或
 * hash）或当前标签页无令牌时原样返回。
 */
export function withUrlTokenQuery(url: string): string {
  if (!activeToken) return url;
  if (urlHasTokenParam(url)) return url;
  const hashIndex = url.indexOf("#");
  const beforeHash = hashIndex >= 0 ? url.slice(0, hashIndex) : url;
  const hash = hashIndex >= 0 ? url.slice(hashIndex) : "";
  const separator = beforeHash.includes("?") ? "&" : "?";
  return `${beforeHash}${separator}token=${encodeURIComponent(activeToken)}${hash}`;
}

/**
 * 把活动令牌补回一个同源路径/URL 的查询串（SPA 内部导航后保持地址栏带 ?token=）。
 * 与 withUrlTokenQuery 同一语义；已带 token 或无活动令牌时原样返回。
 */
export function urlWithTokenPreserved(currentHref: string): string {
  return withUrlTokenQuery(currentHref);
}
