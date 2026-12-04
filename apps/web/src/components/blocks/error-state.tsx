// FDE2E Hive web —— ErrorState（错误呈现通用件，design §8「错误分型」）
//
// 结构：人话标题 + 一句原因/建议动作 + 「技术详情」折叠（原始错误码只在这里）
// + 重试主操作。组合官方 Alert（destructive）/ Button / Collapsible，不自造容器。
// 分型来源＝lib/errors.ts 的 errorInfo()；页面把 title/hint/code 传进来即可。
import type * as React from "react";
import { ChevronDownIcon } from "lucide-react";

import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { cn } from "@/lib/utils";

export function ErrorState({
  title = "加载失败",
  message,
  hint,
  code,
  details,
  onRetry,
  retryLabel = "重试",
  className,
}: {
  /** 人话标题（如「通道服务暂时不可用」），不要放错误码。 */
  title?: string;
  /** 一句原因（服务端人话或分型文案）。 */
  message: string;
  /** 建议动作（如「请稍后重试；持续出现请联系管理员」）。 */
  hint?: React.ReactNode;
  /** 原始错误码：只进「技术详情」折叠区。 */
  code?: string | null;
  /** 附加技术详情（原始 message、请求路径等），只进折叠区。 */
  details?: React.ReactNode;
  onRetry?: () => void;
  retryLabel?: string;
  className?: string;
}) {
  const hasDetails = Boolean(code || details);

  return (
    <Alert variant="destructive" className={cn(className)}>
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription>
        <p>{message}</p>
        {hint ? <p className="mt-1">{hint}</p> : null}
        {hasDetails ? (
          <Collapsible className="mt-1.5">
            <CollapsibleTrigger className="inline-flex min-h-5 items-center gap-1 text-xs underline-offset-4 hover:underline max-md:min-h-11 pointer-coarse:min-h-11">
              技术详情
              <ChevronDownIcon className="size-3 transition-transform data-[panel-open]:rotate-180" />
            </CollapsibleTrigger>
            <CollapsibleContent className="mt-1 flex flex-col gap-1 text-xs">
              {code ? <span className="font-mono">错误码：{code}</span> : null}
              {details}
            </CollapsibleContent>
          </Collapsible>
        ) : null}
      </AlertDescription>
      {onRetry ? (
        <AlertAction>
          <Button
            variant="outline"
            size="sm"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={onRetry}
          >
            {retryLabel}
          </Button>
        </AlertAction>
      ) : null}
    </Alert>
  );
}
