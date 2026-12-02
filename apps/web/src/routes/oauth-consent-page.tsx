// FDE2E Hive web —— /oauth/authorize/consent 第三方 OIDC 授权同意页
// （change feat-hive-oidc-provider）
//
// 流程：外部应用（Echo 等）发起 /oauth/authorize → 服务端校验收据并 302 到本页
// （?request=<id>）→ 已登录用户核对客户端/回调/scopes → 批准（签发单次 code 并回跳）
// 或拒绝（error=access_denied&state 回跳）。
//
// 安全：真正校验在服务端（redirect 精确匹配 / consent 记录 / 单次 code）；
// 本页只负责呈现与触发。未登录由 RequireAuth 带 from 跳到 /login?next=，登录后回本页。
import { useEffect, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { GlobeIcon, MailIcon, ShieldCheckIcon, TriangleAlertIcon, UserIcon } from "lucide-react";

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
import { api, type OAuthConsentScope } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

const SCOPE_ICONS: Record<string, React.ReactNode> = {
  openid: <ShieldCheckIcon />,
  profile: <UserIcon />,
  email: <MailIcon />,
  offline_access: <GlobeIcon />,
};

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
            <CardDescription>无法完成第三方应用授权。</CardDescription>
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

export function OAuthConsentPage() {
  const navigate = useNavigate();
  const [search] = useSearchParams();
  const requestId = (search.get("request") ?? "").trim();
  const [view, setView] = useState<{
    clientName: string;
    clientId: string;
    redirectUri: string;
    scopes: OAuthConsentScope[];
  } | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [busy, setBusy] = useState<"approve" | "deny" | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  useEffect(() => {
    if (requestId === "") {
      setLoadError("缺少授权请求参数，请回到原应用重新发起登录。");
      return;
    }
    let active = true;
    api
      .oauthConsentGet(requestId)
      .then((result) => {
        if (active) {
          setView({
            clientName: result.clientName,
            clientId: result.clientId,
            redirectUri: result.redirectUri,
            scopes: result.scopes,
          });
        }
      })
      .catch((error: unknown) => {
        if (active) setLoadError(errorMessage(error));
      });
    return () => {
      active = false;
    };
  }, [requestId, navigate]);

  if (loadError !== null) return <InvalidRequest message={loadError} />;

  const redirectHost = (() => {
    if (view === null) return "";
    try {
      return new URL(view.redirectUri).host;
    } catch {
      return view.redirectUri;
    }
  })();

  const submit = async (decision: "approve" | "deny") => {
    if (busy !== null || view === null) return;
    setBusy(decision);
    setActionError(null);
    try {
      const result = await api.oauthConsentDecide(requestId, decision);
      // The server built the final callback (code+state or access_denied+state).
      window.location.assign(result.redirectUrl);
    } catch (error) {
      setActionError(errorMessage(error));
      setBusy(null);
    }
  };

  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6 md:p-10">
      <div className="flex w-full max-w-md flex-col gap-6">
        <BrandHeader />
        <Card>
          <CardHeader>
            <CardTitle>授权第三方应用</CardTitle>
            <CardDescription>
              {view === null ? "正在读取授权请求…" : `「${view.clientName}」请求以你的 Hive 账号登录。`}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            {view === null ? (
              <div className="flex items-center justify-center py-6 text-muted-foreground">
                <Spinner />
              </div>
            ) : (
              <>
                <ItemGroup>
                  <Item variant="muted">
                    <ItemMedia variant="icon">
                      <GlobeIcon />
                    </ItemMedia>
                    <ItemContent>
                      <ItemTitle>{view.clientName}</ItemTitle>
                      <ItemDescription>
                        客户端 <span className="font-mono">{view.clientId}</span>
                      </ItemDescription>
                    </ItemContent>
                  </Item>
                  <Item variant="muted">
                    <ItemMedia variant="icon">
                      <ShieldCheckIcon />
                    </ItemMedia>
                    <ItemContent>
                      <ItemTitle>授权后回跳</ItemTitle>
                      <ItemDescription>
                        <span className="font-mono">{redirectHost}</span>
                      </ItemDescription>
                    </ItemContent>
                  </Item>
                </ItemGroup>

                <div className="flex flex-col gap-2">
                  <p className="text-sm font-medium">将向该应用提供</p>
                  <ItemGroup>
                    {view.scopes.map((scope) => (
                      <Item key={scope.scope} variant="outline" size="sm">
                        <ItemMedia variant="icon">
                          {SCOPE_ICONS[scope.scope] ?? <ShieldCheckIcon />}
                        </ItemMedia>
                        <ItemContent>
                          <ItemTitle>{scope.title}</ItemTitle>
                          {scope.description !== "" && (
                            <ItemDescription>{scope.description}</ItemDescription>
                          )}
                        </ItemContent>
                      </Item>
                    ))}
                  </ItemGroup>
                </div>

                <Alert>
                  <ShieldCheckIcon />
                  <AlertTitle>只提供身份，不提供密码</AlertTitle>
                  <AlertDescription>
                    应用无法读取你的密码，也无法访问其它数据；授权可随时在账户中心撤销。
                  </AlertDescription>
                </Alert>
              </>
            )}

            {actionError !== null && (
              <Alert variant="destructive">
                <TriangleAlertIcon />
                <AlertTitle>授权失败</AlertTitle>
                <AlertDescription>{actionError}</AlertDescription>
              </Alert>
            )}

            <div className="flex flex-col gap-2 sm:flex-row sm:justify-end">
              <Button
                variant="outline"
                disabled={busy !== null || view === null}
                onClick={() => {
                  void submit("deny");
                }}
              >
                {busy === "deny" && <Spinner />}
                拒绝
              </Button>
              <Button
                disabled={busy !== null || view === null}
                onClick={() => {
                  void submit("approve");
                }}
              >
                {busy === "approve" && <Spinner />}
                同意授权
              </Button>
            </div>
          </CardContent>
        </Card>
        <p className="px-6 text-center text-sm text-muted-foreground">
          不是你发起的授权？直接拒绝，或关闭本页并回到原应用。
        </p>
      </div>
    </div>
  );
}
