// FDE2E Hive web —— Webmail 五态（加载/空/错误/权限/成功在页面与写信里）
//
// 这里只放「整页级」状态：骨架、无邮箱、pending/停用/删除。列表空态与读信空态在
// 各自组件里（更贴近上下文）。状态文案必须说清「发生了什么、能否恢复、下一步」。
import { BanIcon, Clock3Icon, MailIcon, RefreshCwIcon, SettingsIcon, Trash2Icon } from "lucide-react";
import { Link } from "react-router";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import type { WebmailAccountStatus } from "@/lib/webmail-api";

export function WebmailSkeleton() {
  return (
    <div
      className="flex h-full min-h-0 overflow-hidden"
      aria-busy="true"
      aria-label="正在加载邮件"
    >
      <aside className="hidden w-56 shrink-0 flex-col gap-3 border-r p-3 lg:flex">
        <div className="flex items-center gap-2 px-1">
          <Skeleton className="size-7 rounded-full" />
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <Skeleton className="h-3.5 w-20" />
            <Skeleton className="h-3 w-28" />
          </div>
        </div>
        <Skeleton className="h-8 w-full" />
        <div className="flex flex-col gap-2">
          <Skeleton className="h-3 w-10" />
          {Array.from({ length: 6 }, (_, index) => (
            <Skeleton key={index} className="h-9 w-full" />
          ))}
        </div>
        <div className="mt-auto flex flex-col gap-1.5">
          <div className="flex items-center justify-between gap-2">
            <Skeleton className="h-3 w-14" />
            <Skeleton className="h-3 w-24" />
          </div>
          <Skeleton className="h-1 w-full rounded-full" />
          <Skeleton className="h-7 w-full" />
          <Skeleton className="h-7 w-full" />
        </div>
      </aside>
      <section className="flex w-full min-w-0 flex-col gap-2.5 border-r p-3 md:w-90 md:shrink-0">
        <div className="flex items-center gap-2">
          <Skeleton className="h-6 w-24" />
          <Skeleton className="h-5 w-12 rounded-full" />
          <Skeleton className="ml-auto size-7" />
        </div>
        <Skeleton className="h-9 w-full" />
        <div className="flex items-center gap-2">
          <Skeleton className="h-6 w-24" />
          <Skeleton className="ml-auto h-3 w-20" />
        </div>
        <Skeleton className="h-8 w-40" />
        {Array.from({ length: 6 }, (_, index) => (
          <div key={index} className="flex items-start gap-2.5 border-b border-border/60 py-2.5">
            <Skeleton className="size-4 shrink-0 rounded-sm" />
            <Skeleton className="size-8 shrink-0 rounded-full" />
            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
              <div className="flex items-center gap-2">
                <Skeleton className="h-3.5 w-24" />
                <Skeleton className="ml-auto h-3 w-10" />
              </div>
              <Skeleton className="h-4 w-4/5" />
              <Skeleton className="h-3 w-full" />
            </div>
            <Skeleton className="size-7 shrink-0 rounded-md" />
          </div>
        ))}
      </section>
      <section className="hidden min-w-0 flex-1 flex-col gap-4 p-6 md:flex">
        <div className="flex items-center gap-0.5 border-b pb-1.5">
          {Array.from({ length: 5 }, (_, index) => (
            <Skeleton key={index} className="size-7" />
          ))}
          <div className="ml-auto flex items-center gap-1">
            <Skeleton className="mr-1 h-3 w-9" />
            <Skeleton className="size-7" />
            <Skeleton className="size-7" />
          </div>
        </div>
        <Skeleton className="h-7 w-3/4" />
        <div className="flex items-center gap-3">
          <Skeleton className="size-10 rounded-full" />
          <div className="flex flex-1 flex-col gap-1.5">
            <Skeleton className="h-4 w-32" />
            <Skeleton className="h-3 w-48" />
          </div>
          <div className="flex flex-col items-end gap-1">
            <Skeleton className="h-3 w-16" />
            <Skeleton className="h-3 w-12" />
          </div>
        </div>
        <Separator />
        <div className="flex flex-col gap-2.5">
          {Array.from({ length: 7 }, (_, index) => (
            <Skeleton key={index} className={index === 6 ? "h-3 w-2/3" : "h-3.5 w-full"} />
          ))}
        </div>
        <div className="flex gap-2 border-t pt-4">
          <Skeleton className="h-8 w-16" />
          <Skeleton className="h-8 w-16" />
        </div>
      </section>
      <span className="sr-only">正在同步邮箱与最近邮件…</span>
    </div>
  );
}

export function WebmailNoMailbox({ onRetry }: { onRetry?: () => void }) {
  return (
    <div className="flex h-full items-center justify-center p-6">
      <EmptyState
        icon={<MailIcon />}
        title="还没有工作邮箱"
        description="管理员开通后会自动出现在这里，通常只需几秒。你的 FDE2E 账号与其它功能不受影响。"
        className="w-full max-w-xl"
        action={
          onRetry ? (
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={onRetry}
            >
              <RefreshCwIcon data-icon="inline-start" />
              重新检查
            </Button>
          ) : undefined
        }
        secondaryAction={
          <Button variant="ghost" render={<Link to="/mail/settings" />} nativeButton={false}>
            <SettingsIcon data-icon="inline-start" />
            邮箱设置
          </Button>
        }
      />
    </div>
  );
}

const STATUS_COPY: Record<
  Exclude<WebmailAccountStatus, "active">,
  { icon: typeof Clock3Icon; title: string; description: string }
> = {
  pending: {
    icon: Clock3Icon,
    title: "邮箱正在开通",
    description:
      "邮件引擎正在创建你的邮箱，通常几秒内完成。页面收到实时事件后会自动更新，无需手动刷新。",
  },
  suspended: {
    icon: BanIcon,
    title: "邮箱已停用",
    description:
      "当前无法收发邮件，已收到的邮件仍然保留。如需恢复使用，请联系管理员处理；FDE2E 其它功能不受影响。",
  },
  deleted: {
    icon: Trash2Icon,
    title: "邮箱已删除",
    description: "这个邮箱地址已被释放，无法继续收发邮件。如属误操作，请联系管理员确认是否可以恢复。",
  },
};

export function WebmailStatusScreen({
  status,
  address,
  onRetry,
}: {
  status: Exclude<WebmailAccountStatus, "active">;
  address?: string | null;
  onRetry?: () => void;
}) {
  const copy = STATUS_COPY[status];
  const Icon = copy.icon;
  return (
    <div className="flex h-full items-center justify-center p-6">
      <EmptyState
        icon={<Icon />}
        title={copy.title}
        className="w-full max-w-xl"
        description={
          <>
            {copy.description}
            {address ? (
              <span className="mt-1 block font-mono text-xs text-muted-foreground">{address}</span>
            ) : null}
          </>
        }
        action={
          status === "pending" && onRetry ? (
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={onRetry}
            >
              <RefreshCwIcon data-icon="inline-start" />
              重新检查
            </Button>
          ) : undefined
        }
        secondaryAction={
          <Button variant="ghost" render={<Link to="/mail/settings" />} nativeButton={false}>
            <SettingsIcon data-icon="inline-start" />
            邮箱设置
          </Button>
        }
      />
    </div>
  );
}

export function WebmailLoadError({
  message,
  code,
  onRetry,
}: {
  message: string;
  code?: string | null;
  onRetry?: () => void;
}) {
  return (
    <div className="flex h-full items-center justify-center p-6">
      <ErrorState
        title="邮件加载失败"
        message={message}
        hint="你的邮件没有丢失；可以重试，或先到邮箱设置确认邮箱状态。"
        code={code}
        onRetry={onRetry}
        className="w-full max-w-xl"
      />
    </div>
  );
}
