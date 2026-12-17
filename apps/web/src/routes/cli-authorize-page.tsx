// FDE2E Hive web —— /cli/authorize 命令行授权页（change hive-cli §5.3 路径 A）
//
// 流程：CLI 打开本页（?port&state&challenge&method=S256）→ 用户在已登录会话中核对设备/能力
// → 批准（调 POST /api/cli/token 签发一次性 code）→ 回跳 http://127.0.0.1:<port>/callback?code&state；
// 取消 → 回跳 ?error=access_denied&state。
//
// 安全：回跳地址只允许本机回环（127.0.0.1 / localhost，任意端口）；最终校验在服务端
// （单一信源），本页的同名校验只为即时呈现错误、不发请求。state 原样透传。
// 视觉：独立页（与 /login 同构），官方 Card/Item/Alert/Button 组合，不挂 AuthedShell。
import { useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { LaptopIcon, ShieldCheckIcon, TerminalIcon, TriangleAlertIcon } from "lucide-react";

import { BrandMark } from "@/components/blocks/brand-mark";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Item,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Spinner } from "@/components/ui/spinner";
import { api } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { useMe } from "@/lib/hooks";

const CHALLENGE_PATTERN = /^[A-Za-z0-9_-]{43,128}$/;

/** 与后端 parseLoopbackRedirectUri 同构的呈现前校验（服务端仍是最终裁决者） */
export function isLoopbackRedirectUri(raw: string): boolean {
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return false;
  }
  if (url.protocol !== "http:") return false;
  if (url.username !== "" || url.password !== "") return false;
  if (url.search !== "" || url.hash !== "") return false;
  const host = url.hostname.toLowerCase();
  if (host !== "127.0.0.1" && host !== "localhost") return false;
  const port = Number(url.port);
  return Number.isInteger(port) && port >= 1 && port <= 65_535;
}

export type CliAuthorizeParams = {
  state: string;
  codeChallenge: string;
  redirectUri: string;
  deviceName: string | null;
};

export type ParseCliAuthorizeResult =
  | { ok: true; value: CliAuthorizeParams }
  | { ok: false; message: string };

/** 解析 CLI 授权 query（port / redirect_uri / state / challenge / method / device_name） */
export function parseCliAuthorizeParams(search: URLSearchParams): ParseCliAuthorizeResult {
  const state = (search.get("state") ?? "").trim();
  if (state.length === 0 || state.length > 512) {
    return { ok: false, message: "授权请求缺少有效的 state 参数，请回到终端重新执行 `hive auth login`。" };
  }
  const challenge = (search.get("challenge") ?? search.get("code_challenge") ?? "").trim();
  if (!CHALLENGE_PATTERN.test(challenge)) {
    return { ok: false, message: "授权请求缺少有效的 PKCE challenge，请回到终端重新执行 `hive auth login`。" };
  }
  const method = (search.get("method") ?? "S256").trim().toUpperCase();
  if (method !== "S256") {
    return { ok: false, message: "本页仅支持 PKCE S256 授权，请升级命令行后重试。" };
  }
  const explicitRedirect = (search.get("redirect_uri") ?? "").trim();
  let redirectUri: string;
  if (explicitRedirect.length > 0) {
    if (!isLoopbackRedirectUri(explicitRedirect)) {
      return {
        ok: false,
        message: "回调地址不是本机回环地址（仅允许 http://127.0.0.1:<端口> 或 http://localhost:<端口>）。",
      };
    }
    redirectUri = explicitRedirect;
  } else {
    const portRaw = (search.get("port") ?? "").trim();
    const port = Number(portRaw);
    if (!/^\d+$/.test(portRaw) || !Number.isInteger(port) || port < 1 || port > 65_535) {
      return { ok: false, message: "授权请求缺少有效的回环端口（port），请回到终端重新执行 `hive auth login`。" };
    }
    redirectUri = `http://127.0.0.1:${port}/callback`;
  }
  const deviceName = (search.get("device_name") ?? "").trim().slice(0, 64) || null;
  return { ok: true, value: { state, codeChallenge: challenge, redirectUri, deviceName } };
}

/** 回跳 URL 组装（批准带 code+state；拒绝带 error=access_denied+state） */
export function buildCliCallbackUrl(
  redirectUri: string,
  result: { decision: "approve" | "deny"; code?: string | null; state: string },
): string {
  const url = new URL(redirectUri);
  if (result.decision === "approve" && typeof result.code === "string" && result.code.length > 0) {
    url.searchParams.set("code", result.code);
    url.searchParams.set("state", result.state);
  } else {
    url.searchParams.set("error", "access_denied");
    url.searchParams.set("state", result.state);
  }
  return url.toString();
}

/** 请求能力的中文说明（与后端 tokenScopeOrder 白名单一一对应） */
const SCOPE_LABELS: Record<string, { title: string; description: string }> = {
  "account:read": { title: "账号信息", description: "读取当前账号与有效能力" },
  "dive:read": { title: "Dive 配置同步", description: "读取 Dive 配置档/设备并拉取远程配置" },
  "dive:write": { title: "Dive 配置管理", description: "修改 Dive 配置档、选档与保存" },
  "audit:read": { title: "审计日志", description: "读取本人审计事件" },
  "mail:read": { title: "读取邮箱", description: "读取本人邮箱、邮件、附件与通讯录" },
  "mail:write": { title: "管理邮箱数据", description: "草稿、标签、已读/星标、通讯录与附件" },
  "mail:send": { title: "发送邮件", description: "以本人邮箱外发邮件（不可撤回）" },
  "mail:admin": { title: "邮箱控制面", description: "管理员：邮箱与别名管理、密码重置" },
  "tunnels:read": { title: "查看隧道", description: "列出与查看隧道" },
  "tunnels:write": { title: "管理隧道", description: "创建与吊销隧道" },
  "services:use": { title: "调用内部服务", description: "用已绑定设备调用服务并领取结果" },
  "services:manage": { title: "管理设备、服务与签名密钥", description: "绑定或撤销设备、注册服务并管理提供端签名密钥" },
  "turn:read": { title: "TURN 凭证", description: "领取 WebRTC 临时凭证" },
  "tokens:read": { title: "查看令牌", description: "列出本人 API 令牌" },
  "tokens:write": { title: "管理令牌", description: "创建与吊销 API 令牌" },
};

const SCOPE_ORDER = Object.keys(SCOPE_LABELS);

function BrandHeader() {
  return (
    <Link to="/" className="flex items-center gap-2 self-center font-medium">
      <BrandMark />
      FDE2E Hive
    </Link>
  );
}

function InvalidRequest({ message }: { message: string }) {
  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6 md:p-10">
      <div className="flex w-full max-w-md flex-col gap-6">
        <BrandHeader />
        <Card>
          <CardHeader>
            <CardTitle>授权请求无效</CardTitle>
            <CardDescription>无法完成命令行登录授权。</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <Alert variant="destructive">
              <TriangleAlertIcon />
              <AlertTitle>请重新发起登录</AlertTitle>
              <AlertDescription>{message}</AlertDescription>
            </Alert>
            <Button variant="outline" render={<Link to="/" />} nativeButton={false}>
              返回账户中心
            </Button>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

export function CliAuthorizePage() {
  const me = useMe();
  const [search] = useSearchParams();
  const parsed = useMemo(() => parseCliAuthorizeParams(search), [search]);
  const [busy, setBusy] = useState<"approve" | "deny" | null>(null);
  const [error, setError] = useState<string | null>(null);

  if (!parsed.ok) return <InvalidRequest message={parsed.message} />;
  const params = parsed.value;
  const redirectHost = (() => {
    try {
      return new URL(params.redirectUri).host;
    } catch {
      return params.redirectUri;
    }
  })();
  const account = me.data?.account;
  const requestedScopes = SCOPE_ORDER;

  const submit = async (decision: "approve" | "deny") => {
    if (busy !== null) return;
    setBusy(decision);
    setError(null);
    try {
      const result = await api.cliAuthorize({
        state: params.state,
        codeChallenge: params.codeChallenge,
        method: "S256",
        redirectUri: params.redirectUri,
        ...(params.deviceName === null ? {} : { deviceName: params.deviceName }),
        decision,
      });
      // 回跳由浏览器执行（CLI 回环端收 code）；此处保持 busy 直到导航发生
      window.location.assign(buildCliCallbackUrl(result.redirectUri, result));
    } catch (err) {
      setError(errorMessage(err));
      setBusy(null);
    }
  };

  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6 md:p-10">
      <div className="flex w-full max-w-md flex-col gap-6">
        <BrandHeader />
        <Card>
          <CardHeader>
            <CardTitle>授权命令行登录</CardTitle>
            <CardDescription>一台设备请求以你的账号登录 FDE2E Hive CLI。</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <ItemGroup>
              <Item variant="muted">
                <ItemMedia variant="icon">
                  <LaptopIcon />
                </ItemMedia>
                <ItemContent>
                  <ItemTitle>{params.deviceName ?? "命令行设备"}</ItemTitle>
                  <ItemDescription>
                    回调地址 <span className="font-mono">{redirectHost}</span>
                  </ItemDescription>
                </ItemContent>
              </Item>
              <Item variant="muted">
                <ItemMedia variant="icon">
                  <TerminalIcon />
                </ItemMedia>
                <ItemContent>
                  <ItemTitle>{account?.displayName ?? account?.username ?? "当前账号"}</ItemTitle>
                  <ItemDescription>
                    {account?.username ? `@${account.username}` : "已登录的 Hive 账号"}
                  </ItemDescription>
                </ItemContent>
              </Item>
            </ItemGroup>

            <div className="flex flex-col gap-2">
              <p className="text-sm font-medium">请求的能力</p>
              <ItemGroup>
                {requestedScopes.map((scope) => {
                  const label = SCOPE_LABELS[scope] ?? { title: scope, description: "" };
                  return (
                    <Item key={scope} variant="outline" size="sm">
                      <ItemMedia variant="icon">
                        <ShieldCheckIcon />
                      </ItemMedia>
                      <ItemContent>
                        <ItemTitle>{label.title}</ItemTitle>
                        <ItemDescription>{label.description}</ItemDescription>
                      </ItemContent>
                    </Item>
                  );
                })}
              </ItemGroup>
            </div>

            <Alert>
              <ShieldCheckIcon />
              <AlertTitle>仅授权给这台设备</AlertTitle>
              <AlertDescription>
                批准后将签发一个 30 天有效、可随时在网页撤销的 API 令牌；令牌不会在网页展示。
              </AlertDescription>
            </Alert>

            {error !== null && (
              <Alert variant="destructive">
                <TriangleAlertIcon />
                <AlertTitle>授权失败</AlertTitle>
                <AlertDescription>{error}</AlertDescription>
              </Alert>
            )}

            <div className="flex flex-col gap-2 sm:flex-row sm:justify-end">
              <Button
                variant="outline"
                disabled={busy !== null}
                onClick={() => {
                  void submit("deny");
                }}
              >
                {busy === "deny" && <Spinner />}
                取消
              </Button>
              <Button
                disabled={busy !== null}
                onClick={() => {
                  void submit("approve");
                }}
              >
                {busy === "approve" && <Spinner />}
                授权
              </Button>
            </div>
          </CardContent>
        </Card>
        <p className="px-6 text-center text-sm text-muted-foreground">
          不是你发起的登录？直接关闭本页，并在账户中心撤销可疑令牌。
        </p>
      </div>
    </div>
  );
}
