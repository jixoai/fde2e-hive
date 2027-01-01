// FDE2E Hive web —— /oauth/authorize/consent 第三方 OIDC 授权同意页
// （change feat-hive-oidc-provider；企业级版式 change feat-accounts-consent-ux）
//
// 流程：外部应用（Echo 等）发起 /oauth/authorize → 服务端校验收据并 302 到本页
// （?request=<id>）→ 已登录用户核对应用/账号/回跳域名/权限项 → 允许（签发单次 code 并回跳）
// 或拒绝（error=access_denied&state 回跳）。
//
// 安全：真正校验在服务端（redirect 精确匹配 / consent 记录 / 单次 code）；
// 本页只负责呈现与触发。未登录由 RequireAuth 带 from 跳到 /login?next=，登录后回本页。
//
// 版式（Google / Cloudflare 式第三方授权）：应用图标（图标库母图，未知 client 走 lucide 字形
// tile）+ 应用名与回跳域名 + 当前账号行 + 带图标的权限项 + 吸底动作区（拒绝 outline / 允许
// 主按钮，移动端 44px 满宽）+ 安全脚注。五态：加载同形骨架 / 可重试错误 / 无效请求 /
// 已允许过提示（alreadyApproved）/ 成功回执（已允许·已拒绝，正在返回）。
// 文案消费级白话：不出现 client_id、OIDC、scope 等内部术语（console-ux「用户端边界与内部术语排他」）。
import { useEffect, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import {
  AppWindowIcon,
  CircleCheckIcon,
  GlobeIcon,
  InfoIcon,
  MailIcon,
  RefreshCcwIcon,
  ShieldCheckIcon,
  TriangleAlertIcon,
  UserIcon,
} from "lucide-react";

import { AccountBrandMark } from "@/components/blocks/account-brand-mark";
import { AppIcon } from "@/components/blocks/app-icon";
import { ErrorState } from "@/components/blocks/error-state";
import { PageFooter } from "@/components/blocks/page-footer";
import {
  PageChromeProvider,
  useHasPageFooter,
  usePageChrome,
} from "@/components/blocks/page-chrome";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardHeader,
} from "@/components/ui/card";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { ApiError, api, type Account, type OAuthConsentView } from "@/lib/api";
import { appKeyForClientId } from "@/lib/app-icon";
import { errorInfo, errorMessage } from "@/lib/errors";
import { assignExternal } from "@/lib/external-nav";
import { useMe } from "@/lib/hooks";

const SCOPE_ICONS: Record<string, React.ReactNode> = {
  openid: <ShieldCheckIcon />,
  profile: <UserIcon />,
  email: <MailIcon />,
  offline_access: <RefreshCcwIcon />,
};

const TOUCH_BUTTON = "w-full max-md:h-11 pointer-coarse:h-11 sm:w-auto";

function BrandHeader() {
  return (
    <Link to="/" className="flex items-center gap-2 font-medium">
      <AccountBrandMark />
      <span>FDE2E</span>
    </Link>
  );
}

function InvalidRequest({ message }: { message: string }) {
  return (
    <div className="flex min-h-svh flex-col bg-muted">
      <header className="flex h-16 shrink-0 items-center px-4 lg:px-6">
        <BrandHeader />
      </header>
      <main className="flex flex-1 flex-col items-center justify-center p-4 md:p-10">
        <div className="flex w-full max-w-lg flex-col gap-4">
          <Card>
            <CardHeader>
              <h1 className="cn-font-heading text-xl leading-snug font-semibold">授权请求无效</h1>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              <Alert variant="destructive">
                <TriangleAlertIcon />
                <AlertTitle>无法继续这次授权</AlertTitle>
                <AlertDescription>{message}</AlertDescription>
              </Alert>
              <Button
                variant="outline"
                className="max-md:h-11 pointer-coarse:h-11"
                render={<Link to="/" />}
                nativeButton={false}
              >
                返回我的账号
              </Button>
            </CardContent>
          </Card>
        </div>
      </main>
    </div>
  );
}

/** 加载态：与最终卡片同形（应用图标 + 标题 + 账号行 + 权限项），高度稳定不跳动。 */
function ConsentSkeleton() {
  return (
    <div role="status" aria-live="polite" aria-label="正在读取授权请求">
      <Card aria-busy="true">
        <CardHeader>
          <div className="flex items-start gap-4">
            <Skeleton className="size-12 shrink-0 rounded-xl" />
            <div className="flex min-w-0 flex-1 flex-col gap-2">
              <Skeleton className="h-6 w-4/5" />
              <Skeleton className="h-4 w-1/2" />
            </div>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <Skeleton className="h-16 w-full rounded-lg" />
          <div className="flex flex-col gap-2">
            <Skeleton className="h-4 w-24" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

function initialOf(name: string): string {
  return Array.from(name.trim())[0]?.toUpperCase() ?? "?";
}

/** 当前账号行：让用户在允许前确认「是谁在授权」（Google / Cloudflare 式账号行）。 */
function AccountRow({ account, email }: { account: Account; email: string | null }) {
  const name = account.displayName || account.username || "当前账号";
  return (
    <Item variant="outline">
      <ItemMedia>
        <Avatar size="lg">
          <AvatarFallback className="font-medium">{initialOf(name)}</AvatarFallback>
        </Avatar>
      </ItemMedia>
      <ItemContent className="min-w-0">
        <ItemTitle>{name}</ItemTitle>
        {email ? <ItemDescription>{email}</ItemDescription> : null}
      </ItemContent>
      <ItemActions>
        <Badge variant="secondary">当前账号</Badge>
      </ItemActions>
    </Item>
  );
}

type LoadFailure = { message: string; code: string | null; retryable: boolean };

/** 不可重试的授权请求失败（请求参数缺失 / 4xx：请求不存在、已处理、属于其它账号）。 */
function isTerminalConsentError(error: unknown): boolean {
  if (!(error instanceof ApiError)) return false;
  return error.status === 400 || error.status === 403 || error.status === 404 || error.status === 409 || error.status === 410;
}

export function OAuthConsentPage() {
  return (
    <PageChromeProvider>
      <OAuthConsentInner />
    </PageChromeProvider>
  );
}

/** 沉浸式页面壳（本页不挂 AppShell）：flex 列 `min-h-svh`，内容区 `flex-1`；决策栏是列内
    最后一个 `shrink-0 sticky bottom-0` 页脚，按实际内容撑高（390 下两按钮与安全脚注可折多行，
    不写死 `--footer-panel-height` 占位、不写死底部 padding、不套负 margin），因此页脚与内容
    参与同一文档流：首屏不被遮挡、无多余滚动，内容较长时仍可滚到粘底页脚下方。 */
function ConsentFooterShell({ children }: { children: ReactNode }) {
  const chrome = usePageChrome();
  const hasFooter = useHasPageFooter();
  return (
    <div className="flex min-h-svh flex-col bg-muted">
      <header className="flex h-16 shrink-0 items-center px-4 lg:px-6">
        <BrandHeader />
      </header>
      <main className="flex flex-1 flex-col items-center justify-center p-4 md:p-10">
        <div className="flex w-full max-w-lg flex-col gap-4">{children}</div>
      </main>
      {hasFooter ? (
        <footer
          data-slot="app-footer"
          className="glass-panel sticky bottom-0 z-10 flex w-full shrink-0 items-center overflow-hidden"
        >
          <div
            data-slot="page-footer-slot"
            ref={chrome?.setFooterHost}
            className="flex w-full min-w-0 items-center px-4 py-3"
          />
        </footer>
      ) : null}
    </div>
  );
}

function OAuthConsentInner() {
  const [search] = useSearchParams();
  const requestId = (search.get("request") ?? "").trim();
  const me = useMe();
  const [view, setView] = useState<OAuthConsentView | null>(null);
  const [loadFailure, setLoadFailure] = useState<LoadFailure | null>(null);
  const [reloadTick, setReloadTick] = useState(0);
  const [busy, setBusy] = useState<"approve" | "deny" | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<{ decision: "approve" | "deny"; redirectUrl: string } | null>(null);

  useEffect(() => {
    if (requestId === "") {
      setLoadFailure({
        message: "缺少授权请求参数，请回到原应用重新发起登录。",
        code: null,
        retryable: false,
      });
      return;
    }
    let active = true;
    setView(null);
    setLoadFailure(null);
    api
      .oauthConsentGet(requestId)
      .then((result) => {
        if (active) setView(result);
      })
      .catch((error: unknown) => {
        if (!active) return;
        setLoadFailure({
          message: errorMessage(error),
          code: errorInfo(error).code,
          retryable: !isTerminalConsentError(error),
        });
      });
    return () => {
      active = false;
    };
  }, [requestId, reloadTick]);

  if (loadFailure !== null && !loadFailure.retryable) return <InvalidRequest message={loadFailure.message} />;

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
      setOutcome({ decision, redirectUrl: result.redirectUrl });
      setBusy(null);
      assignExternal(result.redirectUrl);
    } catch (error) {
      setBusy(null);
      /* 请求已死（过期/被处理/不存在/属于其它账号）：不再允许重试，转入无效请求态。 */
      if (isTerminalConsentError(error)) {
        setLoadFailure({
          message: errorMessage(error),
          code: errorInfo(error).code,
          retryable: false,
        });
        return;
      }
      setActionError(errorMessage(error));
    }
  };

  const appKey = view === null ? null : appKeyForClientId(view.clientId);
  const account = me.data?.account ?? null;
  const email = me.data?.primaryEmail ?? account?.email ?? null;
  const actionsDisabled = busy !== null || view === null || outcome !== null;

  return (
    <ConsentFooterShell>
          {loadFailure !== null ? (
            <Card>
              <CardHeader>
                <h1 className="cn-font-heading text-xl leading-snug font-semibold">授权请求未能加载</h1>
              </CardHeader>
              <CardContent className="flex flex-col gap-4">
                <ErrorState
                  title="暂时无法读取授权请求"
                  message={loadFailure.message}
                  code={loadFailure.code}
                  onRetry={() => {
                    setReloadTick((tick) => tick + 1);
                  }}
                />
                <Button
                  variant="outline"
                  className="max-md:h-11 pointer-coarse:h-11"
                  render={<Link to="/" />}
                  nativeButton={false}
                >
                  返回我的账号
                </Button>
              </CardContent>
            </Card>
          ) : view === null ? (
            <ConsentSkeleton />
          ) : (
            <Card>
              <CardHeader>
                <div className="flex items-start gap-4">
                  {appKey !== null ? (
                    <AppIcon appKey={appKey} iconSize={128} className="size-12 rounded-xl" />
                  ) : (
                    <AppIcon appKey="" glyph={AppWindowIcon} className="size-12 rounded-xl" />
                  )}
                  <div className="flex min-w-0 flex-col gap-1">
                    <h1 className="cn-font-heading text-xl leading-snug font-semibold break-words">
                      允许「{view.clientName}」使用你的 FDE2E 账号？
                    </h1>
                    <p className="flex flex-wrap items-center gap-1.5 text-sm text-muted-foreground">
                      <GlobeIcon className="size-3.5 shrink-0" aria-hidden="true" />
                      <span>完成后返回</span>
                      <span className="font-mono break-all text-foreground">{redirectHost}</span>
                    </p>
                  </div>
                </div>
              </CardHeader>
              <CardContent className="flex flex-col gap-4">
                {account !== null ? <AccountRow account={account} email={email} /> : null}

                <div className="flex flex-col gap-2">
                  <h2 className="text-sm font-medium">该应用将获得</h2>
                  <ItemGroup aria-label="权限项">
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

                {view.alreadyApproved ? (
                  <Alert role="status" aria-live="polite">
                    <InfoIcon />
                    <AlertTitle>你之前已允许过该应用</AlertTitle>
                    <AlertDescription>本次仍需你确认；确认后会记录一次新的授权。</AlertDescription>
                  </Alert>
                ) : null}

                {actionError !== null ? (
                  <Alert variant="destructive">
                    <TriangleAlertIcon />
                    <AlertTitle>授权失败</AlertTitle>
                    <AlertDescription>{actionError}</AlertDescription>
                  </Alert>
                ) : null}

                <p
                  role="status"
                  aria-live="polite"
                  className={
                    outcome !== null
                      ? "flex flex-wrap items-center gap-1.5 text-sm text-success"
                      : "sr-only"
                  }
                >
                  {outcome !== null ? (
                    <>
                      <CircleCheckIcon className="size-4 shrink-0" aria-hidden="true" />
                      <span>
                        {outcome.decision === "approve" ? "已允许" : "已拒绝"}
                        ，正在返回 {redirectHost}…
                      </span>
                      <a
                        href={outcome.redirectUrl}
                        className="text-foreground underline underline-offset-4 hover:text-primary"
                      >
                        未自动跳转？继续
                      </a>
                    </>
                  ) : null}
                </p>
              </CardContent>
            </Card>
          )}

          {loadFailure === null ? (
            <PageFooter className="flex-col items-stretch gap-2">
              <div className="flex flex-col gap-2 sm:flex-row sm:justify-end">
                <Button
                  variant="outline"
                  className={TOUCH_BUTTON}
                  disabled={actionsDisabled}
                  onClick={() => {
                    void submit("deny");
                  }}
                >
                  {busy === "deny" && <Spinner data-icon="inline-start" />}
                  拒绝
                </Button>
                <Button
                  className={TOUCH_BUTTON}
                  disabled={actionsDisabled}
                  onClick={() => {
                    void submit("approve");
                  }}
                >
                  {busy === "approve" && <Spinner data-icon="inline-start" />}
                  允许
                </Button>
              </div>
              <p className="flex items-start gap-1.5 text-sm text-muted-foreground">
                <ShieldCheckIcon className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
                <span>你的密码不会提供给该应用。若不是你发起的操作，请点击「拒绝」。</span>
              </p>
            </PageFooter>
          ) : null}
    </ConsentFooterShell>
  );
}
