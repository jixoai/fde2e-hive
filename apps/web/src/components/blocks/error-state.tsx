// FDE2E Hive web —— ErrorState（错误呈现通用件，design §3.3 / §5 文案表）
//
// 「{资源}暂时无法加载」+ 错误人话 + 「重试」；错误码以弱化样式附在末尾（排障用）。
// 组合官方 Alert（destructive）+ AlertAction，不自造容器。
import { RefreshCcwIcon } from "lucide-react";

import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

export function ErrorState({
  title = "加载失败",
  message,
  code,
  onRetry,
  className,
}: {
  title?: string;
  message: string;
  code?: string | null;
  onRetry?: () => void;
  className?: string;
}) {
  return (
    <Alert variant="destructive" className={cn(className)}>
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription>
        <span>{message}</span>
        {code ? <span className="ml-2 font-mono text-xs opacity-70">{code}</span> : null}
      </AlertDescription>
      {onRetry ? (
        <AlertAction>
          <Button variant="outline" size="sm" onClick={onRetry}>
            <RefreshCcwIcon />
            重试
          </Button>
        </AlertAction>
      ) : null}
    </Alert>
  );
}
