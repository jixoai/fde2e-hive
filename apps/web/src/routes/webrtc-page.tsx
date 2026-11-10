// FDE2E Hive web —— 我的 WebRTC（公共 TURN 自助凭证，change feat-hive-turn-selfservice）
//
// 组合层（shadcn 官方底座件）：Card/Button/Alert/Empty/Progress/Textarea/Badge/Spinner。
// 契约：GET /api/webrtc/ice（登录会话）→ iceServers/ttl/expiresAt/quota；凭证只存组件内存。
import { useEffect, useState } from "react";
import { format } from "date-fns";
import {
  CopyIcon,
  RadioTowerIcon,
  RefreshCcwIcon,
  ShieldCheckIcon,
  TriangleAlertIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Progress } from "@/components/ui/progress";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { ApiError, type WebrtcIceResponse } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { useWebrtcIce } from "@/lib/hooks";

async function copyText(text: string, label = "已复制") {
  try {
    await navigator.clipboard.writeText(text);
    toast.success(label);
  } catch {
    toast.error("复制失败，请手动选择并复制");
  }
}

function formatDuration(totalSeconds: number): string {
  const hours = Math.floor(totalSeconds / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  if (hours > 0) return `${hours} 小时 ${minutes} 分 ${seconds} 秒`;
  return `${minutes} 分 ${seconds} 秒`;
}

function formatWait(seconds: number): string {
  if (seconds >= 60) return `约 ${Math.ceil(seconds / 60)} 分钟`;
  return `约 ${seconds} 秒`;
}

/** 以服务端 expiresAt 为准的秒级倒计时（到期归零，不再展示为可用凭证） */
function useCredentialCountdown(expiresAt: string | null) {
  const [nowMs, setNowMs] = useState(() => Date.now());
  useEffect(() => {
    setNowMs(Date.now());
    if (!expiresAt) return;
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [expiresAt]);
  if (!expiresAt) return { remaining: 0, expired: false };
  const remaining = Math.max(0, Math.ceil((new Date(expiresAt).getTime() - nowMs) / 1000));
  return { remaining, expired: remaining <= 0 };
}

function IssueErrorAlert({
  error,
  pending,
  onRetry,
}: {
  error: Error;
  pending: boolean;
  onRetry: () => void;
}) {
  const code = error instanceof ApiError ? error.code : null;
  const retryAfterSec = error instanceof ApiError ? error.retryAfterSec : null;

  const title =
    code === "E_TURN_DAILY_QUOTA"
      ? "今日 TURN 凭证配额已用尽"
      : code === "E_TURN_CONCURRENT_QUOTA"
        ? "并发 TURN 凭证数已达上限"
        : code === "E_TURN_BANNED"
          ? "该账号已被禁用 WebRTC 凭证"
          : code === "E_UNAVAILABLE"
            ? "WebRTC 服务暂时不可用"
            : "凭证获取失败";

  const description =
    code === "E_TURN_BANNED"
      ? `${error.message}；如有疑问请联系管理员。`
      : retryAfterSec && retryAfterSec > 0
        ? `${error.message}（${formatWait(retryAfterSec)}后可重试）`
        : code === "E_UNAVAILABLE"
          ? `${error.message}；请稍后重试，若持续失败请联系管理员。`
          : errorMessage(error);

  return (
    <Alert variant="destructive">
      <TriangleAlertIcon />
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription>
        <div className="flex flex-col gap-2">
          <span>{description}</span>
          <Button variant="outline" size="sm" className="w-fit" onClick={onRetry} disabled={pending}>
            {pending ? <Spinner /> : <RefreshCcwIcon data-icon="inline-start" />}
            重试
          </Button>
        </div>
      </AlertDescription>
    </Alert>
  );
}

function CredentialPanel({
  result,
  pending,
  onReissue,
}: {
  result: WebrtcIceResponse;
  pending: boolean;
  onReissue: () => void;
}) {
  const { remaining, expired } = useCredentialCountdown(result.expiresAt);
  const percentage =
    result.quota.limit > 0
      ? Math.min(100, Math.round((result.quota.used / result.quota.limit) * 100))
      : 0;
  const json = JSON.stringify(result.iceServers, null, 2);

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        {expired ? (
          <Badge variant="destructive">已过期</Badge>
        ) : (
          <Badge variant="secondary">有效</Badge>
        )}
        <span className="text-sm font-medium">
          {expired ? "凭证已过期，请重新获取" : `剩余有效期 ${formatDuration(remaining)}`}
        </span>
        <span className="text-xs text-muted-foreground">
          到期 {format(new Date(result.expiresAt), "yyyy-MM-dd HH:mm:ss")}
        </span>
      </div>

      {expired && (
        <Alert variant="destructive">
          <TriangleAlertIcon />
          <AlertTitle>凭证已过期</AlertTitle>
          <AlertDescription>
            该 username/credential 不再被 TURN 服务接受；请点击「重新获取」领取新凭证。
          </AlertDescription>
        </Alert>
      )}

      <Separator />

      <div className="flex flex-col gap-2">
        <div className="flex items-center justify-between gap-2 text-sm">
          <span className="font-medium">今日配额</span>
          <span className="text-muted-foreground tabular-nums">
            {result.quota.used} / {result.quota.limit}
          </span>
        </div>
        <Progress value={percentage} aria-label="今日配额使用进度" />
        <p className="text-xs text-muted-foreground">
          24 小时内已签发 {result.quota.used} 次（上限 {result.quota.limit}）；
          当前活跃凭证 {result.quota.concurrentUsed} / {result.quota.concurrentLimit}。
        </p>
      </div>

      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-sm font-medium">iceServers（可直接粘贴到客户端）</span>
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={() => void copyText(json, "已复制 iceServers JSON")}
              disabled={expired}
            >
              <CopyIcon data-icon="inline-start" />
              复制 JSON
            </Button>
            <Button size="sm" onClick={onReissue} disabled={pending}>
              {pending ? <Spinner /> : <RefreshCcwIcon data-icon="inline-start" />}
              重新获取
            </Button>
          </div>
        </div>
        <Textarea
          readOnly
          value={json}
          aria-label="iceServers JSON"
          className="min-h-56 font-mono"
        />
      </div>
    </div>
  );
}

export function WebrtcPage() {
  const issue = useWebrtcIce();
  const request = () => issue.mutate();

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="cn-font-heading text-lg font-semibold">我的 WebRTC</h1>
          <p className="text-sm text-muted-foreground">
            自助领取公共 TURN 的临时凭证，供本机 omni 等 WebRTC 客户端使用。
          </p>
        </div>
        {issue.data && (
          <Button variant="outline" size="sm" onClick={request} disabled={issue.isPending}>
            {issue.isPending ? <Spinner /> : <RefreshCcwIcon data-icon="inline-start" />}
            重新获取
          </Button>
        )}
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <RadioTowerIcon className="size-4" />
            临时 TURN 凭证
          </CardTitle>
          <CardDescription>
            STUN 恒定可用；TURN 使用短期 username/credential（默认 1 小时），到期后重新领取即可。
          </CardDescription>
        </CardHeader>
        <CardContent>
          {issue.isPending && !issue.data ? (
            <div className="flex flex-col gap-3">
              <div className="flex items-center gap-2 text-sm text-muted-foreground">
                <Spinner />
                正在向 Hive 申请临时凭证…
              </div>
              <Skeleton className="h-24 w-full" />
              <Skeleton className="h-40 w-full" />
            </div>
          ) : issue.error ? (
            <IssueErrorAlert error={issue.error} pending={issue.isPending} onRetry={request} />
          ) : issue.data ? (
            <CredentialPanel result={issue.data} pending={issue.isPending} onReissue={request} />
          ) : (
            <Empty className="border border-dashed">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <RadioTowerIcon />
                </EmptyMedia>
                <EmptyTitle>还没有临时凭证</EmptyTitle>
                <EmptyDescription>
                  点击下方按钮后，将生成仅属于当前账号的短期 TURN 凭证与 iceServers JSON。
                  每次领取会计入 24 小时配额。
                </EmptyDescription>
              </EmptyHeader>
              <Button onClick={request} disabled={issue.isPending}>
                {issue.isPending ? <Spinner /> : <RadioTowerIcon data-icon="inline-start" />}
                获取临时凭证
              </Button>
            </Empty>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <ShieldCheckIcon className="size-4" />
            使用说明与安全边界
          </CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-3 text-sm text-muted-foreground">
          <ol className="flex list-decimal flex-col gap-2 pl-5">
            <li>点击「获取临时凭证」，得到 iceServers JSON（含 STUN 与带临时凭证的 TURN）。</li>
            <li>把 JSON 粘贴到本机 omni 或其他 WebRTC 客户端的 ICE/TURN 配置中并使用。</li>
            <li>凭证只在本页内存中展示，不写入浏览器存储；关闭页面后重新领取即可。</li>
          </ol>
          <Separator />
          <p>
            凭证由 webrtc-worker 统一签发并计入配额；Hive 只代为申请，不保存或转发你的 TURN
            密码。共享密钥只存在于服务端环境，页面与审计日志中均无明文。
          </p>
        </CardContent>
      </Card>
    </div>
  );
}
