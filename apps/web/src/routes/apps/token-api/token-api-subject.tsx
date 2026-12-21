// FDE2E Hive web —— Token API 主体共用件（身份头 / 参数 chips；访客授权码与企业成员账号共用）
import { KeySquareIcon, UserRoundIcon } from "lucide-react";

import { StatusBadge } from "@/components/blocks/status-badge";
import { Badge } from "@/components/ui/badge";
import { CardHeader, CardTitle } from "@/components/ui/card";
import type { TokenAPICode } from "@/lib/api";

import {
  tokenApiSubjectDisplayName,
  tokenApiSubjectIsMember,
  tokenApiSubjectTitle,
  tokenApiSubjectUsername,
} from "./token-api-model";

/** 主体类型图标容器（圆角方形，颜色走中性令牌，不使用 emoji）。 */
export function TokenApiSubjectIcon({ subject }: { subject: TokenAPICode }) {
  const member = tokenApiSubjectIsMember(subject);
  return (
    <span
      aria-hidden="true"
      className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted text-foreground"
    >
      {member ? (
        <UserRoundIcon className="size-4" />
      ) : (
        <KeySquareIcon className="size-4" />
      )}
    </span>
  );
}

/** 卡片身份头：类型图标 + 标题 + 副标识（访客掩码 / 成员 @username 与显示名）+ 状态徽章。 */
export function TokenApiSubjectHeader({
  subject,
  className,
}: {
  subject: TokenAPICode;
  className?: string;
}) {
  const member = tokenApiSubjectIsMember(subject);
  const title = tokenApiSubjectTitle(subject);
  const username = tokenApiSubjectUsername(subject);
  const displayName = tokenApiSubjectDisplayName(subject);
  const active = subject.status === "active";

  return (
    <CardHeader className={className}>
      <div className="flex items-start gap-3">
        <TokenApiSubjectIcon subject={subject} />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <CardTitle role="heading" aria-level={3} className="break-words">
            {title}
          </CardTitle>
          {member && username ? (
            <p className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-sm text-muted-foreground">
              <span className="font-mono break-all text-foreground/90">{`@${username}`}</span>
              {displayName && displayName !== username && displayName !== title ? (
                <span className="break-words">{`显示名 ${displayName}`}</span>
              ) : null}
            </p>
          ) : (
            <p className="font-mono text-sm break-all text-muted-foreground">
              {subject.codeMasked}
            </p>
          )}
        </div>
        <StatusBadge
          tone={active ? "success" : "neutral"}
          label={active ? "有效" : "已注销"}
          className="shrink-0"
        />
      </div>
    </CardHeader>
  );
}

/** 已应用模板的参数（key + 后端掩码值）；无参数时不渲染。 */
export function TokenApiSubjectParams({ subject }: { subject: TokenAPICode }) {
  const entries = Object.entries(subject.params ?? {});
  if (!subject.template || entries.length === 0) return null;
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-xs">
      <span className="text-muted-foreground">应用参数</span>
      {entries.map(([key, value]) => (
        <Badge
          key={key}
          variant="outline"
          className="max-w-full min-w-0 font-mono font-normal"
          title={`${key}: ${value}`}
        >
          <span className="truncate">{`${key}: ${value}`}</span>
        </Badge>
      ))}
    </div>
  );
}
