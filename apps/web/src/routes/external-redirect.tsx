// FDE2E Hive web —— hive 域旧认证/授权路径折叠到 accounts 域（change hive-account-domains §1/§3）
//
// /register、/forgot-password、/oauth/authorize/consent、/cli/authorize 在 hive 域
// 不再渲染独立页面；SPA 直访时整页替换到 accounts 域对应路径（nginx 层另有 302/410）。
// hive /login 为本地独立登录页（Hive 管理端品牌 + 「使用 FDE2E 账户登录」），不走本组件。
import { useEffect } from "react";
import { useLocation } from "react-router";

import { BrandMark } from "@/components/blocks/brand-mark";
import { FullPageLoading } from "@/routes/guards";
import {
  absoluteHiveRedirect,
  accountsOrigin,
  accountsTargetForLegacyPath,
  resolveRedirectTo,
} from "@/lib/entry";
import { replaceExternal } from "@/lib/external-nav";

export function ExternalRedirect({ target }: { target: string }) {
  useEffect(() => {
    replaceExternal(target);
  }, [target]);
  return (
    <div className="flex min-h-svh flex-col">
      <header className="flex h-16 shrink-0 items-center border-b px-4 lg:px-6">
        <span className="flex items-center gap-2 font-medium">
          <BrandMark />
          <span>FDE2E</span>
        </span>
      </header>
      <FullPageLoading chrome={false} />
    </div>
  );
}

/** 按当前 pathname/search 解析 accounts 目标并替换跳转。 */
export function HiveLegacyRedirect() {
  const location = useLocation();
  const target = accountsTargetForLegacyPath(location.pathname, location.search) ?? "/";
  return <ExternalRedirect target={target} />;
}

/** hive 域 /change-password：折叠到 accounts 改密页，并保留合法 hive redirectTo（改密成功后回跳）。 */
export function HiveChangePasswordRedirect() {
  const location = useLocation();
  const redirectTo = resolveRedirectTo(location.search);
  const query =
    redirectTo !== null
      ? `?redirectTo=${encodeURIComponent(absoluteHiveRedirect(redirectTo))}`
      : "";
  return <ExternalRedirect target={`${accountsOrigin()}/change-password${query}`} />;
}
