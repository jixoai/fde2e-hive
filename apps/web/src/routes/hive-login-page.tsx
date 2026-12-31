// FDE2E Hive web —— hive 域独立登录页（Hive 管理端品牌 + 「使用 FDE2E 账户登录」）
//
// 登录仍由 accounts（account.fde2e.com）统一完成；本页只做品牌入口与回跳携带：
// 点击主按钮整页前往 accounts 登录页，`redirectTo` 为目标 hive 地址（校验后绝对化），
// 用户选账户并在授权确认页点「允许」后 accounts 签发一次性 sso_code 并回跳 hive
// （SsoExchangeGate 换会话）。`?auth=denied` 显示「已取消授权，未授予访问」。
// 已登录访问本页则直接归位（强改密优先 → /change-password）。
// hive 域残留的跨入口（accounts 受众）会话不视为已登录：继续展示登录卡，
// 用户经「使用 FDE2E 账户登录」→ accounts 登录 → 授权确认 → SSO exchange 换取
// hive 受众会话（避免与 RequireAuth 互相弹跳的循环）。
import { useEffect } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { TriangleAlertIcon } from "lucide-react";

import { BrandMark } from "@/components/blocks/brand-mark";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader } from "@/components/ui/card";
import { FullPageLoading } from "@/routes/guards";
import {
  absoluteHiveRedirect,
  hiveLoginUrlFor,
  hiveOrigin,
  resolveRedirectTo,
  safeRedirectTo,
} from "@/lib/entry";
import { useEntry } from "@/lib/entry-context";
import { assignExternal } from "@/lib/external-nav";
import { useMe } from "@/lib/hooks";
import { isMismatchedSession } from "@/lib/session-audience";

export function HiveLoginPage() {
  const location = useLocation();
  const navigate = useNavigate();
  const entry = useEntry();
  const me = useMe();
  const resolved = resolveRedirectTo(location.search);
  const target = resolved !== null ? absoluteHiveRedirect(resolved) : `${hiveOrigin()}/`;
  const denied = new URLSearchParams(location.search).get("auth") === "denied";
  // 只有「已登录且会话受众匹配本入口」才归位；受众不匹配（如 hive 域上残留的
  // accounts 受众会话）视为未登录，展示登录卡重新换取 hive 会话。
  const loggedIn = !!me.data && !isMismatchedSession(me.data, entry);

  useEffect(() => {
    if (!loggedIn || !me.data) return;
    if (me.data.mustChangePassword) {
      /* 强改密保留回跳目标（仅当显式带合法 redirectTo）：改密成功后 accounts 域经授权确认页回到 hive。 */
      const query =
        resolved !== null ? `?redirectTo=${encodeURIComponent(absoluteHiveRedirect(resolved))}` : "";
      navigate(`/change-password${query}`, { replace: true });
      return;
    }
    /* 已登录分支在导航前再校验一次（归一化后 // 或反斜杠一律拒绝）。 */
    const safe = resolved !== null ? safeRedirectTo(resolved) : null;
    if (safe === null) {
      navigate("/", { replace: true });
      return;
    }
    if (safe.startsWith("/")) {
      navigate(safe, { replace: true });
      return;
    }
    try {
      const url = new URL(safe);
      if (typeof window !== "undefined" && url.origin === window.location.origin) {
        assignExternal(url.toString());
        return;
      }
    } catch {
      /* 已在 safeRedirectTo 校验过；这里保守回首页 */
    }
    navigate("/", { replace: true });
  }, [loggedIn, me.data, resolved, navigate]);

  if (me.isPending) return <FullPageLoading />;
  if (loggedIn) return <FullPageLoading />;

  return (
    <div className="flex min-h-svh flex-col bg-muted">
      <header className="flex h-16 shrink-0 items-center border-b px-4 lg:px-6">
        <Link to="/" className="flex items-center gap-2 font-medium">
          <BrandMark />
          <span>Hive 管理端</span>
        </Link>
      </header>
      <main className="flex flex-1 flex-col items-center justify-center p-6 md:p-10">
        <Card className="w-full max-w-sm">
          <CardHeader>
            <h1 className="text-2xl font-semibold">登录 Hive 管理端</h1>
            <CardDescription>登录在 FDE2E 账号完成，成功后自动返回 Hive 管理端。</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            {denied ? (
              <Alert>
                <TriangleAlertIcon />
                <AlertDescription>已取消授权，未授予访问</AlertDescription>
              </Alert>
            ) : null}
            <Button
              className="w-full"
              onClick={() => {
                assignExternal(hiveLoginUrlFor(target));
              }}
            >
              使用 FDE2E 账户登录
            </Button>
          </CardContent>
        </Card>
      </main>
    </div>
  );
}
