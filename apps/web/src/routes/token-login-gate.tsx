// FDE2E Hive web —— 令牌快速登录门（change feat-agent-attachment-token-login W2）
//
// 入口：account.fde2e.com?token=xxx / hive.fde2e.com?token=xxx / /mail?token=xxx
// （`#token=` 同样接受）。挂在两入口路由树的最外层（任何守卫/登录页/受保护页之前）：
//   1. 模块/首渲染时同步读取 token（search 优先，其次 hash）并立即 history.replaceState
//      剥离 token（在任何 fetch 之前）；
//   2. 仅在内存里持有 token（ref），POST /api/auth/token/exchange body {token}；
//   3. 状态机：loading（正在以 <AI 员工> 登录…）/ error（登录链接已失效或已过期 +
//      重新登录）/ rate-limited（尝试过于频繁）/ success（清缓存 + 重取 me 后渲染子路由，
//      或整页进入目标地址）。
// 令牌绝不进 URL、localStorage/sessionStorage、日志；错误文案不回显令牌。
import { useEffect, useRef, useState } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { ShieldAlertIcon, TriangleAlertIcon } from "lucide-react";

import { BrandMark } from "@/components/blocks/brand-mark";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import { ApiError, type AuthResult } from "@/lib/api";
import { accountsLoginUrl, currentAbsoluteUrl, readTokenLoginToken, stripTokenParam } from "@/lib/entry";
import { useEntry } from "@/lib/entry-context";
import { replaceExternal } from "@/lib/external-nav";
import { useTokenExchange } from "@/lib/hooks";

type GateState =
  | { kind: "idle" }
  | { kind: "loading" }
  | { kind: "error"; error: unknown }
  | { kind: "success"; account: { displayName?: string; username?: string | null } };

// Module-level memory: the gate reads the token from the URL on first render
// (before any fetch) and clears the URL immediately. Keeping the token in a
// module-scoped variable (not state/localStorage) lets the component survive
// re-renders without ever writing it to storage or history.
let pendingToken: string | null = null;

/** Test hook: reset the module-level pending token. */
export function resetTokenLoginGateForTests(): void {
  pendingToken = null;
}

function readAndStrip(): string | null {
  if (typeof window === "undefined") return null;
  if (pendingToken !== null) return pendingToken;
  const token = readTokenLoginToken(window.location.search, window.location.hash);
  if (token === null) return null;
  pendingToken = token;
  const stripped = stripTokenParam(
    `${window.location.pathname}${window.location.search}${window.location.hash}`,
  );
  const target = stripped === "" ? "/" : stripped;
  try {
    window.history.replaceState(window.history.state, "", target);
  } catch {
    /* history 不可写（极端环境）：仍继续兑换，token 不进任何存储 */
  }
  return token;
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

export function TokenLoginGate({ children }: { children: React.ReactNode }) {
  const location = useLocation();
  const navigate = useNavigate();
  const entry = useEntry();
  const exchange = useTokenExchange();

  // Read + strip synchronously during the first render (before effects/fetches).
  const [token] = useState<string | null>(() => readAndStrip());
  const attempted = useRef(false);
  const [state, setState] = useState<GateState>(() =>
    token ? { kind: "loading" } : { kind: "idle" },
  );


  const runExchange = () => {
    if (!token) return;
    setState({ kind: "loading" });
    void exchange
      .mutateAsync(token)
      .then((result: AuthResult) => {
        pendingToken = null;
        setState({ kind: "success", account: { displayName: result.account.displayName, username: result.account.username } });
        // Drop the token from the module memory; navigate to the current
        // (already stripped) URL so guards re-evaluate with the new session.
        const stripped = stripTokenParam(
          `${location.pathname}${location.search}${location.hash}`,
        );
        navigate(stripped === "" ? "/" : stripped, { replace: true });
      })
      .catch((err: unknown) => {
        pendingToken = null;
        setState({ kind: "error", error: err });
      });
  };

  // 首渲染读取的 token 只兑换一次；runExchange 内部持有最新 exchange/location 闭包。
  const runRef = useRef(runExchange);
  runRef.current = runExchange;
  useEffect(() => {
    if (!token || attempted.current) return;
    attempted.current = true;
    runRef.current();
  }, [token]);

  if (!token) return <>{children}</>;

  const loginHref =
    entry === "accounts"
      ? "/login"
      : accountsLoginUrl(currentAbsoluteUrl(location));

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
    // The exchange succeeded and cleared the query cache; render children so
    // the destination guards fetch /api/auth/me with the new session.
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
  const forbiddenTitle = "当前账号不能进入 Hive 管理端";
  const forbidden = invalid && entry === "hive" && error instanceof ApiError && error.status === 403;

  return shell(
    <Card className="w-full max-w-sm">
      <CardHeader>
        <CardTitle className="text-xl">{forbidden ? forbiddenTitle : title}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <Alert variant="destructive">
          {forbidden ? <ShieldAlertIcon /> : <TriangleAlertIcon />}
          <AlertTitle>{forbidden ? forbiddenTitle : title}</AlertTitle>
          <AlertDescription>
            {forbidden ? "该 AI 员工没有 Hive 管理端权限。" : description}
          </AlertDescription>
        </Alert>
        <div className="flex flex-col gap-2 sm:flex-row">
          {rateLimited ? (
            <Button variant="outline" onClick={runExchange}>
              重试
            </Button>
          ) : null}
          <Button
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => {
              if (entry === "accounts") {
                navigate(loginHref);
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
