// FDE2E Hive web —— URL 令牌登录门（change feat-token-in-url-auth）
//
// 入口：account.fde2e.com?token=xxx / hive.fde2e.com?token=xxx / /mail?token=xxx
// （`#token=` 同样接受）。挂在两入口路由树的最外层（任何守卫/登录页/受保护页之前）：
//   1. 首渲染同步读取 token（search 优先，其次 hash）并存入当前标签页内存
//      （lib/url-token.ts，绝不写 storage/cookie/history state），地址栏保留 ?token=；
//   2. GET /api/auth/token/validate（X-Hive-Token 头自动注入；不建会话、不发 Cookie）；
//   3. 校验通过后，SPA 内导航/重定向由 effect 用 history.replaceState 把 ?token= 补回
//      地址栏（保留其它 query/hash），刷新/复制/书签都保留身份；
//   4. 状态机：loading（正在验证登录链接…）/ error（登录链接已失效或已过期 + 重新登录）/
//      rate-limited（尝试过于频繁 + 重试）/ success（渲染子路由，令牌标签页独立于属主 Cookie）。
// 令牌绝不进 localStorage/sessionStorage/Cookie/日志；错误文案不回显令牌。
import { useEffect, useRef, useState } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { TriangleAlertIcon } from "lucide-react";

import { BrandMark } from "@/components/blocks/brand-mark";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import { ApiError, api } from "@/lib/api";
import { accountsLoginUrl, currentAbsoluteUrl } from "@/lib/entry";
import { useEntry } from "@/lib/entry-context";
import { replaceExternal } from "@/lib/external-nav";
import {
  clearActiveUrlToken,
  getActiveUrlToken,
  readUrlTokenFromLocation,
  setActiveUrlToken,
  urlWithTokenPreserved,
} from "@/lib/url-token";

type GateState =
  | { kind: "idle" }
  | { kind: "loading" }
  | { kind: "error"; error: unknown }
  | { kind: "success"; account: { displayName?: string; username?: string | null } };

/** Test hook: reset module memory between tests (also clears the active token). */
export function resetTokenLoginGateForTests(): void {
  clearActiveUrlToken();
}

function isRateLimited(error: unknown): boolean {
  return error instanceof ApiError && (error.status === 429 || error.code === "E_RATE_LIMITED");
}

function isInvalidLink(error: unknown): boolean {
  if (error instanceof ApiError) {
    return error.status === 401 || error.status === 403 || error.code === "E_INVALID_CREDENTIALS";
  }
  return false;
}

/** 仅用于构造去 token 的登录回跳地址（不修改当前地址栏；令牌保留在标签页内存）。 */
function stripTokenFromHref(href: string): string {
  const [beforeHash, rawHash = ""] = href.split("#");
  const [pathname, rawSearch = ""] = beforeHash.split("?");
  const params = new URLSearchParams(rawSearch);
  params.delete("token");
  let search = params.toString();
  search = search ? `?${search}` : "";
  let hash = "";
  if (rawHash) {
    const hashParams = new URLSearchParams(rawHash);
    if (hashParams.has("token")) {
      hashParams.delete("token");
      const rest = hashParams.toString();
      hash = rest ? `#${rest}` : "";
    } else {
      hash = `#${rawHash}`;
    }
  }
  return `${pathname}${search}${hash}`;
}

function splitHref(href: string): { pathname: string; search: string; hash: string } {
  const hashIndex = href.indexOf("#");
  const beforeHash = hashIndex >= 0 ? href.slice(0, hashIndex) : href;
  const hash = hashIndex >= 0 ? href.slice(hashIndex) : "";
  const queryIndex = beforeHash.indexOf("?");
  const pathname = queryIndex >= 0 ? beforeHash.slice(0, queryIndex) : beforeHash;
  const search = queryIndex >= 0 ? beforeHash.slice(queryIndex) : "";
  return { pathname, search, hash };
}

/** Ensures the address bar keeps ?token= after SPA navigation/redirects (never strips it). */
function keepTokenInAddressBar() {
  if (typeof window === "undefined") return;
  if (getActiveUrlToken() === null) return;
  const current = `${window.location.pathname}${window.location.search}${window.location.hash}`;
  const next = urlWithTokenPreserved(current);
  if (next === null || next === current) return;
  try {
    window.history.replaceState(window.history.state, "", next);
  } catch {
    /* history 不可写（极端环境）：令牌仍在内存与本轮 URL 中 */
  }
}

function readTokenSync(): string | null {
  if (typeof window === "undefined") return null;
  const existing = getActiveUrlToken();
  if (existing !== null) return existing;
  const token = readUrlTokenFromLocation();
  if (token === null) return null;
  setActiveUrlToken(token);
  return token;
}

export function TokenLoginGate({ children }: { children: React.ReactNode }) {
  const location = useLocation();
  const navigate = useNavigate();
  const entry = useEntry();

  // Read synchronously during the first render (before effects/fetches); the
  // token stays in the address bar and in tab memory (never storage/cookie).
  const [token, setTokenState] = useState<string | null>(() => readTokenSync());
  // Once the user chooses 「重新登录」 the gate exits token mode for this tab
  // and renders the destination login route (no token in its URL).
  const [dismissed, setDismissed] = useState(false);
  const attempted = useRef(false);
  const [state, setState] = useState<GateState>(() =>
    token ? { kind: "loading" } : { kind: "idle" },
  );

  // Keep ?token= in the address bar across internal SPA navigation/redirects.
  useEffect(() => {
    if (token) keepTokenInAddressBar();
  }, [token, location.pathname, location.search, location.hash]);

  const runValidate = () => {
    if (!token) return;
    setState({ kind: "loading" });
    void api
      .tokenValidate()
      .then((result) => {
        setState({
          kind: "success",
          account: { displayName: result.account.displayName, username: result.account.username },
        });
        keepTokenInAddressBar();
      })
      .catch((err: unknown) => {
        setState({ kind: "error", error: err });
      });
  };

  const runRef = useRef(runValidate);
  runRef.current = runValidate;
  useEffect(() => {
    if (!token || attempted.current) return;
    attempted.current = true;
    runRef.current();
  }, [token]);

  if (!token || dismissed) return <>{children}</>;

  // 登录地址不得携带 token：hive 回跳地址先剥离 token 查询/hash 再组 redirectTo。
  const locationWithoutToken = stripTokenFromHref(
    `${location.pathname}${location.search}${location.hash}`,
  );
  const loginHref =
    entry === "accounts"
      ? "/login"
      : accountsLoginUrl(currentAbsoluteUrl(splitHref(locationWithoutToken)));

  const shell = (content: React.ReactNode) => (
    <div className="flex min-h-svh flex-col bg-muted">
      <header className="flex h-16 shrink-0 items-center border-b px-4 lg:px-6">
        <Link to="/" className="flex items-center gap-2 font-medium">
          <BrandMark />
          <span>{entry === "accounts" ? "FDE2E 账号" : "Hive 管理端"}</span>
        </Link>
      </header>
      <main className="flex flex-1 flex-col items-center justify-center p-6 md:p-10">
        {content}
      </main>
    </div>
  );

  if (state.kind === "success") {
    // Validation passed; render children so the destination guards fetch
    // /api/auth/me with X-Hive-Token injected by apiFetch.
    return <>{children}</>;
  }

  if (state.kind === "loading" || state.kind === "idle") {
    return shell(
      <Card className="w-full max-w-sm">
        <CardHeader>
          <h1 className="text-xl font-semibold">正在登录</h1>
          <CardDescription>正在通过登录链接验证 AI 员工身份…</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col items-center gap-3 py-2 text-sm text-muted-foreground">
          <Spinner />
          <span role="status">正在验证登录链接…</span>
        </CardContent>
      </Card>,
    );
  }

  // Error states: invalid/expired (uniform), rate limited, network error.
  const error = state.error;
  const rateLimited = isRateLimited(error);
  const invalid = isInvalidLink(error);
  const title = rateLimited
    ? "尝试过于频繁，请稍后再试"
    : invalid
      ? "登录链接已失效或已过期"
      : "登录失败";
  const description = rateLimited
    ? "请稍等片刻后重试，或重新打开登录链接。"
    : invalid
      ? "请向受托方重新生成登录链接，或使用 FDE2E 账号登录。"
      : "网络异常或服务暂时不可用，请稍后重试。";
  return shell(
    <Card className="w-full max-w-sm">
      <CardHeader>
        <CardTitle className="text-xl">{title}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <Alert variant="destructive">
          <TriangleAlertIcon />
          <AlertTitle>{title}</AlertTitle>
          <AlertDescription>{description}</AlertDescription>
        </Alert>
        <div className="flex flex-col gap-2 sm:flex-row">
          {rateLimited ? (
            <Button variant="outline" onClick={runValidate}>
              重试
            </Button>
          ) : null}
          <Button
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => {
              clearActiveUrlToken();
              setTokenState(null);
              setDismissed(true);
              if (entry === "accounts") {
                navigate("/login", { replace: true });
              } else {
                replaceExternal(loginHref);
              }
            }}
          >
            重新登录
          </Button>
        </div>
      </CardContent>
    </Card>,
  );
}
