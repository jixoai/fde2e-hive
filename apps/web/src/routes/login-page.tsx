// FDE2E Hive web —— /login 页（收编 shadcn 官方 block login-03 的 page 壳）
//
// 官方出处：https://ui.shadcn.com/r/styles/base-nova/login-03.json（page.tsx）
// 机械适配：IconPlaceholder → 本仓品牌标识单源 BrandMark（lucide ShapesIcon 单色）；import 路径改本仓别名。
// 业务接线：登录表单（统一失败文案/限流提示/强改密跳转）＋按注册策略显隐注册入口。
//
// 产品语境（console-ux-v2 §D13）：左侧品牌栏给一句话定位 + 3 条能力要点；窄屏折叠到卡片上方。
// 环境标识：构建期 `import.meta.env.DEV` 优先，其次按 Host 判定（hive/www=正式 / alpha-*=预交付 /
// local-*=开发）。无法判定时不显示，避免误标；若后续需要更强的环境来源，建议由部署注入
// `VITE_APP_ENV`（dev|alpha|prod）并在本文件读取，Host 判定保留为兜底。
import type * as React from "react";
import { GlobeIcon, ScrollTextIcon, UsersIcon } from "lucide-react";
import { Link } from "react-router";

import { BrandMark } from "@/components/blocks/brand-mark";
import { LoginForm } from "@/components/blocks/login-form";
import { Badge } from "@/components/ui/badge";
import { useRegistrationPolicy } from "@/lib/hooks";

type EnvironmentTag = { label: string } | null;

function resolveEnvironment(): EnvironmentTag {
  if (import.meta.env.DEV) return { label: "开发环境" };
  if (typeof window === "undefined") return null;
  const host = window.location.hostname;
  if (host === "hive.fde2e.com" || host === "www.fde2e.com") return { label: "正式环境" };
  if (host.startsWith("alpha-")) return { label: "预交付环境" };
  if (host.startsWith("local-")) return { label: "开发环境" };
  return null;
}

const FEATURES: Array<{ icon: React.ReactNode; title: string; description: string }> = [
  {
    icon: <GlobeIcon aria-hidden="true" />,
    title: "域名与通道",
    description: "为服务申请专属子域名，把本机服务安全接入公网。",
  },
  {
    icon: <UsersIcon aria-hidden="true" />,
    title: "团队与能力",
    description: "开通子账号并按能力授权，职责边界清晰。",
  },
  {
    icon: <ScrollTextIcon aria-hidden="true" />,
    title: "令牌与审计",
    description: "API 令牌供脚本接入，关键操作全程留痕可追溯。",
  },
];

export function LoginPage() {
  const policy = useRegistrationPolicy();
  const showRegisterLink = !policy.isSuccess || policy.data.mode !== "closed";
  const environment = resolveEnvironment();

  return (
    <div className="grid min-h-svh bg-muted lg:grid-cols-[minmax(0,1fr)_28rem]">
      {/* 品牌与产品语境（桌面侧栏；窄屏收进卡片上方） */}
      <aside className="hidden flex-col justify-between gap-10 border-r p-10 lg:flex">
        <div className="flex items-center gap-2 font-medium">
          <BrandMark />
          <span>FDE2E Hive</span>
          {environment ? <Badge variant="outline">{environment.label}</Badge> : null}
        </div>

        <div className="flex max-w-md flex-col gap-8">
          <div className="flex flex-col gap-2">
            <h1 className="text-2xl font-semibold tracking-tight">
              把一群 Agent 与一群人，组织成一家能运转的企业
            </h1>
            <p className="text-sm text-muted-foreground">
              FDE2E Hive 是企业 AI 员工集群的控制中枢：管理域名、通道、账号与 API
              访问，让服务与团队在同一处协作。
            </p>
          </div>
          <ul className="flex flex-col gap-4">
            {FEATURES.map((feature) => (
              <li key={feature.title} className="flex items-start gap-3">
                <span className="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground [&_svg]:size-4">
                  {feature.icon}
                </span>
                <div className="flex flex-col gap-0.5">
                  <span className="text-sm font-medium">{feature.title}</span>
                  <span className="text-sm text-muted-foreground">{feature.description}</span>
                </div>
              </li>
            ))}
          </ul>
        </div>

        <p className="text-xs text-muted-foreground">昭智羽名（厦门）科技有限公司</p>
      </aside>

      <main className="flex flex-col items-center justify-center gap-6 p-6 md:p-10">
        <div className="flex w-full max-w-sm flex-col gap-6">
          <div className="flex flex-wrap items-center justify-center gap-2 font-medium lg:hidden">
            <BrandMark />
            <span>FDE2E Hive</span>
            {environment ? <Badge variant="outline">{environment.label}</Badge> : null}
          </div>
          <LoginForm />
          {showRegisterLink ? (
            <p className="px-6 text-center text-sm text-muted-foreground">
              还没有账号？{" "}
              <Link
                to="/register"
                className="text-foreground underline underline-offset-4 hover:text-primary"
              >
                注册新账号
              </Link>
            </p>
          ) : (
            <p className="px-6 text-center text-sm text-muted-foreground">
              当前平台未开放注册，如需账号请联系管理员。
            </p>
          )}
        </div>
      </main>
    </div>
  );
}
