// FDE2E Hive web —— 我的 WebRTC / TURN 自助（G2.3 产品级重做，change hive-console-redesign）
//
// 行为契约（不变，spec webrtc-turn-selfservice「我的 WebRTC 页面」）：登录会话
// `GET /api/webrtc/ice` → iceServers/ttl/expiresAt/quota；凭证只存组件内存，`no-store`
// 语义在 UI 上体现为「临时凭证」提示；**不自动签发**（点击才请求）。
//
// 页面分区（design §2.3 WebRTC 行）：①临时凭证卡（状态 / 倒计时 / 到期 + iceServers JSON）
// ②配额与用量（日额度 ＋ 并发，配口径定义）③使用说明与安全边界（omni 与通用客户端片段）。
// 状态矩阵：待领取（空）/ 加载（同形骨架）/ 成功 / 已过期 / 错误（403 封禁、429 两码 ＋
// Retry-After 倒计时按钮禁用、503、网络）。
//
// 组合层＝shadcn 官方底座件（Card/Button/Alert/Badge/Progress/Textarea/Separator/Skeleton/
// Spinner/Empty）＋共享件（PageHeader/EmptyState/ErrorState）；不自造容器、不用硬编码色。
import { useEffect, useMemo, useState } from "react";
import {
  RadioTowerIcon,
  RefreshCcwIcon,
  ShieldCheckIcon,
  TriangleAlertIcon,
} from "lucide-react";

import { CopyButton } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Progress, ProgressLabel } from "@/components/ui/progress";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { ApiError, type WebrtcIceResponse } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { useWebrtcIce } from "@/lib/hooks";

/** 用法片段为**说明性占位**，绝不包含真实凭据（真实值由上方领取结果提供）。 */
const OMNI_SNIPPET = `// omni：设置 → 网络 → ICE/TURN 服务器
// 直接粘贴上方“复制 iceServers JSON”的结果——它已包含 STUN 与 TURN（同端口）。
// 下面只是结构示意，不是要手动填的值：
[
  { "urls": ["stun:<TURN 同一地址与端口>"] },
  {
    "urls": ["turn:<TURN 地址>?transport=udp", "turn:<TURN 地址>?transport=tcp"],
    "username": "<你的 TURN username>",
    "credential": "<你的 TURN credential>"
  }
]`;

const WEBRTC_SNIPPET = `const iceServers = /* 粘贴上方复制的 iceServers JSON 数组 */;

const pc = new RTCPeerConnection({ iceServers });
const offer = await pc.createOffer();
await pc.setLocalDescription(offer);
// 与对端交换 offer/answer 后即可建立连接`;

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

/** 以绝对 deadline 为准的秒级倒计时（到期归零；deadline ≤ 0 恒为 0）。 */
function useCountdown(deadlineMs: number): number {
  const [remaining, setRemaining] = useState(() =>
    deadlineMs > 0 ? Math.max(0, Math.ceil((deadlineMs - Date.now()) / 1000)) : 0,
  );
  useEffect(() => {
    if (deadlineMs <= 0) {
      setRemaining(0);
      return;
    }
    const tick = () => setRemaining(Math.max(0, Math.ceil((deadlineMs - Date.now()) / 1000)));
    tick();
    const timer = window.setInterval(tick, 1000);
    return () => window.clearInterval(timer);
  }, [deadlineMs]);
  return remaining;
}

/** 领取失败的呈现分型（何因/何改三段式；文案表见 design §5）。 */
type ErrorView = {
  title: string;
  description: string;
  /** none＝不可重试（封禁）；now＝立即可重试；wait＝Retry-After 退避中。 */
  retry: "none" | "now" | "wait";
};

function claimErrorView(error: Error, retryAfterSec: number | null): ErrorView {
  const code = error instanceof ApiError ? error.code : null;
  const wait = retryAfterSec && retryAfterSec > 0 ? `（${formatWait(retryAfterSec)}后可重试）` : "";
  switch (code) {
    case "E_TURN_DAILY_QUOTA":
      return {
        title: "今日 TURN 凭证配额已用尽",
        description: `${error.message}${wait}`,
        retry: "wait",
      };
    case "E_TURN_CONCURRENT_QUOTA":
      return {
        title: "并发 TURN 凭证数已达上限",
        description: `${error.message}${wait}`,
        retry: "wait",
      };
    case "E_RATE_LIMITED":
      return { title: "请求过于频繁", description: errorMessage(error), retry: "wait" };
    case "E_TURN_BANNED":
      return {
        title: "该账号已被禁用 WebRTC 凭证",
        description: `${error.message}；如有疑问请联系管理员。`,
        retry: "none",
      };
    case "E_UNAVAILABLE":
      return {
        title: "WebRTC 服务暂时不可用",
        description: `${error.message}；请稍后重试，若持续失败请联系管理员。`,
        retry: "now",
      };
    default:
      return { title: "凭证获取失败", description: errorMessage(error), retry: "now" };
  }
}

function ClaimError({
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
  const view = claimErrorView(error, retryAfterSec);

  /* 退避 deadline 以「本次失败」为界（error 身份变化即重置），Retry-After 秒内按钮禁用。 */
  const deadline = useMemo(
    () => (view.retry === "wait" && retryAfterSec ? Date.now() + retryAfterSec * 1000 : 0),
    [error, retryAfterSec, view.retry],
  );
  const wait = useCountdown(deadline);
  const blocked = wait > 0;

  if (view.retry === "none") {
    return <ErrorState title={view.title} message={view.description} code={code} />;
  }

  return (
    <Alert variant="destructive">
      <TriangleAlertIcon />
      <AlertTitle>{view.title}</AlertTitle>
      <AlertDescription>{view.description}</AlertDescription>
      <AlertAction>
        <Button variant="outline" size="sm" onClick={onRetry} disabled={pending || blocked}>
          {pending ? <Spinner /> : <RefreshCcwIcon />}
          {blocked ? `重试（${wait} 秒）` : "重试"}
        </Button>
      </AlertAction>
    </Alert>
  );
}

function LoadingBlock() {
  return (
    <div role="status" aria-live="polite" className="flex flex-col gap-4">
      <span className="sr-only">正在申请临时凭证…</span>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Skeleton className="h-6 w-16 rounded-full" />
        <Skeleton className="h-6 w-40" />
      </div>
      <Skeleton className="h-56 w-full" />
    </div>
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
  const expiresAtMs = useMemo(() => new Date(result.expiresAt).getTime(), [result.expiresAt]);
  const remaining = useCountdown(expiresAtMs);
  /* long＝产品默认：不展示倒计时，避免把 2100 演成“一小时过期”；ttl 仅兼容显式短 TTL。 */
  const isLong = result.mode !== "ttl";
  const expired = !isLong && remaining <= 0;
  const json = useMemo(() => JSON.stringify(result.iceServers, null, 2), [result.iceServers]);

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Badge variant={expired ? "destructive" : "secondary"}>
          {expired ? "已过期" : isLong ? "长期有效" : "有效"}
        </Badge>
        <span className="text-sm font-medium">
          {expired
            ? "凭证已过期，请重新获取"
            : isLong
              ? "默认长期有效；吊销或管理员封禁后需重新获取"
              : `剩余有效期 ${formatDuration(remaining)}`}
        </span>
        <span className="text-xs text-muted-foreground">
          到期 {formatDateTime(result.expiresAt, { seconds: true })}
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
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-sm font-medium">iceServers（可直接粘贴到 WebRTC 客户端）</span>
          <div className="flex items-center gap-2">
            <CopyButton
              value={json}
              label="复制 iceServers JSON"
              showLabel
              variant="outline"
              size="sm"
              disabled={expired}
            />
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
        <p className="flex items-start gap-1.5 text-xs text-muted-foreground">
          <ShieldCheckIcon className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
          <span>
            这是长期 TURN 凭证，只在本页内存中展示、不写入浏览器存储；Hive 不保存或转发你的 TURN 密码。
          </span>
        </p>
      </div>
    </div>
  );
}

function QuotaPanel({ result }: { result: WebrtcIceResponse | undefined }) {
  if (!result) {
    return (
      <p className="text-sm text-muted-foreground">
        领取凭证后，这里会显示今日签发额度与并发占用的实时用量。
      </p>
    );
  }
  const { used, limit, concurrentUsed, concurrentLimit } = result.quota;
  const dailyPercent = limit > 0 ? Math.min(100, Math.round((used / limit) * 100)) : 0;
  const concurrentPercent =
    concurrentLimit > 0 ? Math.min(100, Math.round((concurrentUsed / concurrentLimit) * 100)) : 0;

  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-col gap-1.5">
        <Progress value={dailyPercent} aria-label="今日签发额度使用进度">
          <ProgressLabel>今日签发额度</ProgressLabel>
          <span className="ml-auto text-sm text-muted-foreground tabular-nums">
            {used} / {limit}
          </span>
        </Progress>
        <p className="text-xs text-muted-foreground">
          24 小时内已签发 {used} 次，上限 {limit} 次。
        </p>
      </div>
      <div className="flex flex-col gap-1.5">
        <Progress value={concurrentPercent} aria-label="并发凭证使用进度">
          <ProgressLabel>并发凭证</ProgressLabel>
          <span className="ml-auto text-sm text-muted-foreground tabular-nums">
            {concurrentUsed} / {concurrentLimit}
          </span>
        </Progress>
        <p className="text-xs text-muted-foreground">
          当前活跃凭证 {concurrentUsed} 个，上限 {concurrentLimit} 个。
        </p>
      </div>
      {typeof result.quota.bandwidthKbps === "number" ? (
        <div className="flex flex-col gap-1.5">
          <Progress
            value={
              result.quota.accountBandwidthKbps
                ? Math.min(
                    100,
                    Math.round(
                      (result.quota.bandwidthKbps / result.quota.accountBandwidthKbps) * 100,
                    ),
                  )
                : 0
            }
            aria-label="TURN 带宽预留使用进度"
          >
            <ProgressLabel>TURN 带宽预留</ProgressLabel>
            <span className="ml-auto text-sm text-muted-foreground tabular-nums">
              {(result.quota.bandwidthKbps / 1000).toFixed(1)} Mbps
            </span>
          </Progress>
          <p className="text-xs text-muted-foreground">
            从账号 {(result.quota.accountBandwidthKbps ?? 0) / 1000} Mbps 总带宽中预留，接入点与
            TURN 共用同一额度。
          </p>
        </div>
      ) : null}
    </div>
  );
}

function SnippetBlock({ label, code }: { label: string; code: string }) {
  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-sm font-medium">{label}</span>
        <CopyButton value={code} label="复制配置片段" showLabel variant="outline" size="sm" />
      </div>
      <Textarea readOnly value={code} aria-label={label} className="min-h-32 font-mono" />
    </div>
  );
}

export function WebrtcPage() {
  /* 解构出字段：react-query 的 mutation 结果是联合类型，直接链式取字段会窄化成 never。 */
  const { data, error, isPending, mutate } = useWebrtcIce();
  const [claimOpen, setClaimOpen] = useState(false);
  /* 领取按钮只打开确认：每次签发都消耗 24h 配额，先说明成本再请求。 */
  const request = () => setClaimOpen(true);
  const confirmClaim = () => {
    mutate(undefined, {
      onSuccess: () => setClaimOpen(false),
      onError: () => setClaimOpen(false),
    });
  };

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="我的 WebRTC"
        description="领取公共 TURN 的长期凭证（默认不过期），供本机 omni 等 WebRTC 客户端使用。"
        actions={
          data ? (
            <Button variant="outline" onClick={request} disabled={isPending}>
              {isPending ? <Spinner /> : <RefreshCcwIcon data-icon="inline-start" />}
              重新获取
            </Button>
          ) : undefined
        }
      />

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <RadioTowerIcon aria-hidden="true" />
            长期 TURN 凭证
          </CardTitle>
          <CardDescription>
            STUN 与 TURN 同地址同端口，已一并写入下方 iceServers；TURN 凭证默认长期有效，可随时吊销。
          </CardDescription>
        </CardHeader>
        <CardContent>
          {isPending && !data ? (
            <LoadingBlock />
          ) : error && !data ? (
            <ClaimError error={error} pending={isPending} onRetry={request} />
          ) : data ? (
            <div className="flex flex-col gap-4">
              {error ? <ClaimError error={error} pending={isPending} onRetry={request} /> : null}
              <CredentialPanel result={data} pending={isPending} onReissue={request} />
            </div>
          ) : (
            <EmptyState
              icon={<RadioTowerIcon />}
              title="还没有 TURN 凭证"
              description="点击「获取凭证」，将生成仅属于当前账号的长期 TURN 凭证与含 STUN 的 iceServers JSON。每次领取会计入 24 小时配额。"
              action={
                <Button onClick={request} disabled={isPending}>
                  {isPending ? <Spinner /> : <RadioTowerIcon data-icon="inline-start" />}
                  获取凭证
                </Button>
              }
            />
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>配额与用量</CardTitle>
          <CardDescription>
            日额度＝24 小时滚动窗口内的签发次数上限；并发额度＝同一时刻活跃凭证数上限。
          </CardDescription>
        </CardHeader>
        <CardContent>
          <QuotaPanel result={data} />
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>使用说明与安全边界</CardTitle>
          <CardDescription>
            领取后把 iceServers JSON 配置到客户端即可；下面给出两种最小接入方式。
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-5">
          <SnippetBlock label="omni：设置 → 网络" code={OMNI_SNIPPET} />
          <Separator />
          <SnippetBlock label="通用 WebRTC 客户端" code={WEBRTC_SNIPPET} />
          <Separator />
          <p className="text-sm text-muted-foreground">
            凭证由 webrtc-worker 统一签发并计入配额；Hive 只代为申请，不保存或转发你的 TURN
            密码。共享密钥只存在于服务端环境，页面与审计日志中均无明文。
          </p>
        </CardContent>
      </Card>

      {/* 领取确认：签发计入 24 小时滚动配额，先说明消耗再请求（凭证页倒计时/错误分型不变）。 */}
      <AlertDialog
        open={claimOpen}
        onOpenChange={(open) => {
          if (!open && isPending) return;
          setClaimOpen(open);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>获取 TURN 凭证？</AlertDialogTitle>
            <AlertDialogDescription>
              领取会计入 24 小时签发额度（消耗 1 次）；凭证默认长期有效，可随时吊销或由管理员封禁。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction disabled={isPending} onClick={confirmClaim}>
              {isPending && <Spinner data-icon="inline-start" />}
              获取凭证
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
