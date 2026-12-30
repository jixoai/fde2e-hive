// FDE2E Hive web —— 交易渠道详情 `/pay/channels/:id`（feat-hive-pay W4）
//
// 分区：基本信息与编辑（名称、状态、查账间隔、冷却、支付时间窗）→ 渠道配置
// （只写不回显：appId / 应用私钥 / 支付宝公钥 / 收款码内容 / 网关/证书 SN）→
// 连通性测试（POST .../check，五态：空闲/执行中/成功/失败/超时兜底）→ 停用渠道。
// 敏感输入一律 type="password" 或只写 Textarea，保存后不回显明文。
// 最近扫描健康只读展示（lastScanAt / lastScanOk / lastScanError）。
import { useEffect, useState } from "react";
import { Link, useParams } from "react-router";
import {
  ArrowLeftIcon,
  PlugZapIcon,
  RefreshCcwIcon,
  ShieldCheckIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { useCapabilities } from "@/lib/capability-gate";
import { useMe } from "@/lib/hooks";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { parseAmountQrCodesText } from "@/routes/pay/channels-page";
import { safeMetaText } from "@/routes/pay/pay-format";
import type { PayChannel, PayChannelConfigInput, PayChannelUpdateInput } from "@/lib/pay-api";
import {
  useCheckPayChannel,
  useDeletePayChannel,
  usePayChannel,
  useUpdatePayChannel,
} from "@/routes/pay/pay-hooks";
import {
  PAY_TOUCH_BUTTON,
  PayCardsSkeleton,
  PayForbidden,
  PayPanelError,
  PayStatusBadge,
  isPayForbidden,
} from "@/routes/pay/pay-shared";
import { PAY_CHANNEL_KIND, PAY_CHANNEL_STATUS } from "@/routes/pay/pay-format";

type CheckState =
  | { state: "idle" }
  | { state: "pending" }
  | { state: "ok"; latencyMs: number; sampleRows: number; traceId?: string }
  | { state: "failed"; errorKind?: string; error: string; latencyMs?: number };

export function ChannelDetailPage() {
  const { id } = useParams<{ id: string }>();
  if (!id) {
    return (
      <EmptyState
        icon={<PlugZapIcon />}
        title="缺少渠道标识"
        description="请从交易渠道列表进入渠道详情。"
        action={<Button render={<Link to="/pay/channels" />} nativeButton={false}>返回列表</Button>}
      />
    );
  }
  return <ChannelDetailView id={id} />;
}

function ChannelDetailView({ id }: { id: string }) {
  const query = usePayChannel(id);
  const { can } = useCapabilities();
  const me = useMe();
  const canOperate = can("pay:operate");
  const canAdmin = can("pay:admin");
  const update = useUpdatePayChannel();
  const remove = useDeletePayChannel();
  const check = useCheckPayChannel();

  const [label, setLabel] = useState("");
  const [status, setStatus] = useState<PayChannel["status"]>("active");
  const [scanInterval, setScanInterval] = useState("60");
  const [cooldown, setCooldown] = useState("300000");
  const [payWindow, setPayWindow] = useState("600");
  const [error, setError] = useState<string | null>(null);
  const [synced, setSynced] = useState(false);

  // 只写配置输入（保存后清空，不回显）
  const [configOpen, setConfigOpen] = useState(false);
  const [alipayAppId, setAlipayAppId] = useState("");
  const [privateKeyPem, setPrivateKeyPem] = useState("");
  const [alipayPublicKeyPem, setAlipayPublicKeyPem] = useState("");
  const [qrCodePayload, setQrCodePayload] = useState("");
  const [amountQrCodesText, setAmountQrCodesText] = useState("");
  const [clearAmountQrCodes, setClearAmountQrCodes] = useState(false);
  const [endpoint, setEndpoint] = useState("");
  const [configError, setConfigError] = useState<string | null>(null);

  const [checkState, setCheckState] = useState<CheckState>({ state: "idle" });
  const [deleteOpen, setDeleteOpen] = useState(false);

  useEffect(() => {
    if (synced || !query.data) return;
    const channel = query.data.channel;
    setLabel(channel.label);
    setStatus(channel.status);
    setScanInterval(String(channel.scanIntervalSeconds));
    setCooldown(String(channel.cooldownMs));
    setPayWindow(String(channel.payWindowSeconds));
    setSynced(true);
  }, [query.data, synced]);

  if (query.isPending) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="channel-detail">
        <PageHeader eyebrow="业务 · 交易 · 渠道" title="渠道详情" description="加载中…" />
        <PayCardsSkeleton label="渠道详情加载中" count={2} />
      </div>
    );
  }
  if (isPayForbidden(query.error)) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="channel-detail">
        <PageHeader eyebrow="业务 · 交易 · 渠道" title="渠道详情" description="渠道对归属账号、被分配应用的成员与管理员可见；修改仅归属账号可操作。" />
        <PayForbidden description="渠道对归属账号、被分配应用的成员与管理员可见。" />
      </div>
    );
  }
  if (query.isError || !query.data) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="channel-detail">
        <PageHeader eyebrow="业务 · 交易 · 渠道" title="渠道详情" description="无法加载渠道。" />
        <PayPanelError title="渠道详情暂时无法加载" error={query.error} onRetry={() => void query.refetch()} />
      </div>
    );
  }

  const channel = query.data.channel;
  // Channel mutations are owner/admin only (server requirePayChannelRole
  // operate); global pay:operate alone on another owner's channel is read-only.
  const editable = canAdmin || (canOperate && channel.ownerAccountId === me.data?.account.id);
  const meta = channel.configMeta ?? {};

  const saveBasics = () => {
    const interval = Number(scanInterval);
    const cd = Number(cooldown);
    const pw = Number(payWindow);
    if (!Number.isInteger(interval) || interval < 1 || interval > 3600) {
      setError("查账间隔需为 1–3600 的整数秒");
      return;
    }
    if (!Number.isFinite(cd) || cd < 0) {
      setError("冷却时间不能为负");
      return;
    }
    if (!Number.isFinite(pw) || pw < 0) {
      setError("支付时间窗不能为负");
      return;
    }
    const trimmed = label.trim();
    if (!trimmed || trimmed.length > 80) {
      setError("渠道名称需为 1–80 个字符");
      return;
    }
    setError(null);
    const patch: PayChannelUpdateInput = {
      label: trimmed,
      status,
      scanIntervalSeconds: interval,
      cooldownMs: cd,
      payWindowSeconds: pw,
    };
    update.mutate(
      { id: channel.id, patch },
      {
        onSuccess: () => toast.success("渠道设置已保存"),
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };

  const saveConfig = () => {
    let amountQrCodes: Record<string, string> | undefined;
    if (clearAmountQrCodes) {
      amountQrCodes = {};
    } else {
      const parsedAmount = parseAmountQrCodesText(amountQrCodesText);
      if (!parsedAmount.ok) {
        setConfigError(parsedAmount.error);
        return;
      }
      amountQrCodes = parsedAmount.value;
    }
    // 局部更新：只提交本次填写的字段，留空项由服务端保持已存密文（amountQrCodes 省略保留、{} 清空）。
    const config: Partial<PayChannelConfigInput> = {
      ...(alipayAppId.trim() ? { alipayAppId: alipayAppId.trim() } : {}),
      ...(privateKeyPem.trim() ? { privateKeyPem: privateKeyPem.trim() } : {}),
      ...(alipayPublicKeyPem.trim() ? { alipayPublicKeyPem: alipayPublicKeyPem.trim() } : {}),
      ...(qrCodePayload.trim() ? { qrCodePayload: qrCodePayload.trim() } : {}),
      ...(amountQrCodes !== undefined ? { amountQrCodes } : {}),
      ...(endpoint.trim() ? { endpoint: endpoint.trim() } : {}),
    };
    if (Object.keys(config).length === 0) {
      setConfigError("请至少填写一项要修改的配置；留空的项保持不变");
      return;
    }
    setConfigError(null);
    update.mutate(
      { id: channel.id, patch: { config } },
      {
        onSuccess: () => {
          toast.success("渠道配置已更新（敏感字段加密存储，不回显）");
          setAlipayAppId("");
          setPrivateKeyPem("");
          setAlipayPublicKeyPem("");
          setQrCodePayload("");
          setAmountQrCodesText("");
          setClearAmountQrCodes(false);
          setEndpoint("");
          setConfigOpen(false);
        },
        onError: (err) => setConfigError(errorMessage(err)),
      },
    );
  };

  const runCheck = () => {
    setCheckState({ state: "pending" });
    check.mutate(channel.id, {
      onSuccess: (result) => {
        if (result.result.ok) {
          setCheckState({
            state: "ok",
            latencyMs: result.result.latencyMs,
            sampleRows: result.result.sampleRows,
            traceId: result.result.traceId,
          });
          toast.success(`连通性正常（${result.result.latencyMs}ms）`);
        } else {
          setCheckState({
            state: "failed",
            errorKind: result.result.errorKind,
            error: result.result.error || "支付宝返回失败",
            latencyMs: result.result.latencyMs,
          });
        }
      },
      onError: (err) => {
        setCheckState({ state: "failed", error: errorMessage(err) });
      },
    });
  };

  return (
    <div className="flex flex-col gap-4" data-app="pay" data-screen="channel-detail">
      <PageHeader
        eyebrow="业务 · 交易 · 渠道"
        title={channel.label}
        description={`${PAY_CHANNEL_KIND[channel.kind as keyof typeof PAY_CHANNEL_KIND]?.label ?? channel.kind} · 归属账号 ${channel.ownerAccountId}`}
        actions={
          <>
            <Button variant="outline" className={PAY_TOUCH_BUTTON} render={<Link to="/pay/channels" />} nativeButton={false}>
              <ArrowLeftIcon data-icon="inline-start" />
              返回列表
            </Button>
            <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => void query.refetch()}>
              <RefreshCcwIcon data-icon="inline-start" />
              刷新
            </Button>
          </>
        }
      />

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="flex flex-col gap-1">
              <CardTitle>渠道状态与查账节奏</CardTitle>
              <CardDescription>最近扫描健康与查账节奏。</CardDescription>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <PayStatusBadge meta={PAY_CHANNEL_STATUS[channel.status as keyof typeof PAY_CHANNEL_STATUS] ?? { tone: "neutral", label: channel.status }} raw={channel.status} />
              {channel.lastScanOk === true ? <StatusBadge tone="success" label="扫描正常" /> : null}
              {channel.lastScanOk === false ? <StatusBadge tone="danger" label="扫描失败" description={channel.lastScanError ?? undefined} /> : null}
              {channel.lastScanOk === null || channel.lastScanOk === undefined ? <StatusBadge tone="neutral" label="尚未扫描" /> : null}
            </div>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="grid gap-3 sm:grid-cols-3">
            <div className="flex flex-col gap-1 text-sm">
              <span className="text-xs text-muted-foreground">最近扫描时间</span>
              <span>{formatDateTime(channel.lastScanAt)}</span>
            </div>
            <div className="flex flex-col gap-1 text-sm">
              <span className="text-xs text-muted-foreground">最近扫描尝试</span>
              <span>{formatDateTime(channel.lastScanAttemptAt)}</span>
            </div>
            <div className="flex flex-col gap-1 text-sm">
              <span className="text-xs text-muted-foreground">最近扫描错误</span>
              <span className="break-words">{channel.lastScanError || "—"}</span>
            </div>
          </div>

          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <Field data-invalid={error && !label.trim() ? true : undefined}>
              <FieldLabel htmlFor="pay-ch-detail-label">渠道名称</FieldLabel>
              <Input
                id="pay-ch-detail-label"
                className={PAY_TOUCH_BUTTON}
                value={label}
                disabled={!editable}
                onChange={(event) => setLabel(event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="pay-ch-detail-status">状态</FieldLabel>
              <Select
                value={status}
                onValueChange={(next) => setStatus(next as PayChannel["status"])}
                items={[
                  { value: "active", label: PAY_CHANNEL_STATUS.active.label },
                  { value: "paused", label: PAY_CHANNEL_STATUS.paused.label },
                  { value: "disabled", label: PAY_CHANNEL_STATUS.disabled.label },
                ]}
                disabled={!editable}
              >
                <SelectTrigger id="pay-ch-detail-status" aria-label="渠道状态" className={`w-full ${PAY_TOUCH_BUTTON}`}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {(["active", "paused", "disabled"] as const).map((value) => (
                      <SelectItem key={value} value={value}>{PAY_CHANNEL_STATUS[value].label}</SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor="pay-ch-detail-interval">查账间隔（秒）</FieldLabel>
              <Input
                id="pay-ch-detail-interval"
                className={PAY_TOUCH_BUTTON}
                type="number"
                min={1}
                max={3600}
                inputMode="numeric"
                value={scanInterval}
                disabled={!editable}
                onChange={(event) => setScanInterval(event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="pay-ch-detail-cooldown">冷却（毫秒）</FieldLabel>
              <Input
                id="pay-ch-detail-cooldown"
                className={PAY_TOUCH_BUTTON}
                type="number"
                min={0}
                inputMode="numeric"
                value={cooldown}
                disabled={!editable}
                onChange={(event) => setCooldown(event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="pay-ch-detail-window">支付时间窗（秒）</FieldLabel>
              <Input
                id="pay-ch-detail-window"
                className={PAY_TOUCH_BUTTON}
                type="number"
                min={0}
                inputMode="numeric"
                value={payWindow}
                disabled={!editable}
                onChange={(event) => setPayWindow(event.target.value)}
              />
            </Field>
          </div>
          {error ? <FieldError>{error}</FieldError> : null}
        </CardContent>
        {editable ? (
          <CardFooter>
            <Button className={PAY_TOUCH_BUTTON} onClick={saveBasics} disabled={update.isPending}>
              {update.isPending ? <Spinner data-icon="inline-start" /> : null}
              保存设置
            </Button>
          </CardFooter>
        ) : (
          <CardFooter>
            <p className="text-xs text-muted-foreground">当前账号只能查看渠道设置。</p>
          </CardFooter>
        )}
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>渠道配置</CardTitle>
          <CardDescription>私钥、公钥与收款码内容只写不回显。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <div className="flex flex-col gap-1 text-sm">
              <span className="text-xs text-muted-foreground">支付宝应用 ID</span>
              <span className="font-mono break-all">{safeMetaText(meta.appId)}</span>
            </div>
            <div className="flex flex-col gap-1 text-sm">
              <span className="text-xs text-muted-foreground">网关地址</span>
              <span className="font-mono break-all">{safeMetaText(meta.endpoint)}</span>
            </div>
            <div className="flex flex-col gap-1 text-sm">
              <span className="text-xs text-muted-foreground">收款码 ID</span>
              <span className="font-mono break-all">{safeMetaText(meta.qrCodeId)}</span>
            </div>
            <div className="flex flex-col gap-1 text-sm">
              <span className="text-xs text-muted-foreground">收款码指纹</span>
              <span className="font-mono break-all">{safeMetaText(meta.qrFingerprint)}</span>
            </div>
            <div className="flex flex-col gap-1 text-sm">
              <span className="text-xs text-muted-foreground">密钥就绪</span>
              <span>{meta.alipayKeyReady === true ? "已配置" : "未配置"}</span>
            </div>
            <div className="flex flex-col gap-1 text-sm">
              <span className="text-xs text-muted-foreground">收款码内容</span>
              <span>{meta.qrPayloadPresent === true ? "已配置" : "未配置"}</span>
            </div>
            <div className="flex flex-col gap-1 text-sm">
              <span className="text-xs text-muted-foreground">按金额收款码</span>
              <span>{typeof meta.amountQrCount === "number" && meta.amountQrCount > 0 ? `${meta.amountQrCount} 条` : "未配置"}</span>
            </div>
          </div>

          {editable ? (
            configOpen ? (
              <div className="flex flex-col gap-3 border-t border-border pt-3">
                <Field>
                  <FieldLabel htmlFor="pay-ch-edit-appid">支付宝应用 ID</FieldLabel>
                  <Input
                    id="pay-ch-edit-appid"
                    className={`font-mono ${PAY_TOUCH_BUTTON}`}
                    value={alipayAppId}
                    placeholder={safeMetaText(meta.appId, "")}
                    onChange={(event) => setAlipayAppId(event.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="pay-ch-edit-priv">应用私钥（PEM）</FieldLabel>
                  <Textarea
                    id="pay-ch-edit-priv"
                    className="font-mono"
                    autoComplete="off"
                    spellCheck={false}
                    value={privateKeyPem}
                    placeholder="粘贴新的应用私钥 PEM（只写）"
                    onChange={(event) => setPrivateKeyPem(event.target.value)}
                  />
                  <FieldDescription>已存私钥不回显；留空保持不变，填写则替换该项。</FieldDescription>
                </Field>
                <Field>
                  <FieldLabel htmlFor="pay-ch-edit-pub">支付宝公钥（PEM）</FieldLabel>
                  <Textarea
                    id="pay-ch-edit-pub"
                    className="font-mono"
                    autoComplete="off"
                    spellCheck={false}
                    value={alipayPublicKeyPem}
                    placeholder="粘贴支付宝公钥 PEM（只写）"
                    onChange={(event) => setAlipayPublicKeyPem(event.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="pay-ch-edit-qr">收款码内容（payload）</FieldLabel>
                  <Textarea
                    id="pay-ch-edit-qr"
                    className="font-mono"
                    value={qrCodePayload}
                    placeholder="https://qr.alipay.com/… 或 alipays://…"
                    onChange={(event) => setQrCodePayload(event.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="pay-ch-edit-amount-qr">按金额收款码（可选）</FieldLabel>
                  <Textarea
                    id="pay-ch-edit-amount-qr"
                    className="font-mono"
                    rows={3}
                    value={amountQrCodesText}
                    disabled={clearAmountQrCodes}
                    placeholder={"10.03=https://qr.alipay.com/…"}
                    onChange={(event) => setAmountQrCodesText(event.target.value)}
                  />
                  <FieldDescription>
                    {typeof meta.amountQrCount === "number" && meta.amountQrCount > 0
                      ? `已配 ${meta.amountQrCount} 条；留空保持不变，填写则整体替换，勾选下方可清空`
                      : "每行「金额=二维码链接」；保存后不回显；只改金额码时其余四项留空即可"}
                  </FieldDescription>
                  {typeof meta.amountQrCount === "number" && meta.amountQrCount > 0 ? (
                    <label htmlFor="pay-ch-edit-clear-amount-qr" className="flex cursor-pointer items-center gap-2 text-sm text-muted-foreground">
                      <Checkbox
                        id="pay-ch-edit-clear-amount-qr"
                        checked={clearAmountQrCodes}
                        onCheckedChange={(checked) => setClearAmountQrCodes(checked === true)}
                      />
                      清空现有按金额收款码
                    </label>
                  ) : null}
                </Field>
                <Field>
                  <FieldLabel htmlFor="pay-ch-edit-endpoint">支付宝网关地址（可选）</FieldLabel>
                  <Input
                    id="pay-ch-edit-endpoint"
                    className={`font-mono ${PAY_TOUCH_BUTTON}`}
                    value={endpoint}
                    placeholder={safeMetaText(meta.endpoint, "https://openapi.alipay.com")}
                    onChange={(event) => setEndpoint(event.target.value)}
                  />
                </Field>
                {configError ? <FieldError>{configError}</FieldError> : null}
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" className={PAY_TOUCH_BUTTON} onClick={saveConfig} disabled={update.isPending}>
                    {update.isPending ? <Spinner data-icon="inline-start" /> : null}
                    保存配置
                  </Button>
                  <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} onClick={() => setConfigOpen(false)} disabled={update.isPending}>
                    取消
                  </Button>
                </div>
              </div>
            ) : (
              <div>
                <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} onClick={() => setConfigOpen(true)}>
                  更新渠道配置
                </Button>
              </div>
            )
          ) : null}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <PlugZapIcon className="size-4 text-muted-foreground" />
            连通性测试
          </CardTitle>
          <CardDescription>调用支付宝账务 API 做一次只读查询。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="outline"
              className={PAY_TOUCH_BUTTON}
              onClick={runCheck}
              disabled={!editable || check.isPending || checkState.state === "pending"}
            >
              {check.isPending || checkState.state === "pending" ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <ShieldCheckIcon data-icon="inline-start" />
              )}
              测试连通性
            </Button>
            {!editable ? (
              <span className="text-xs text-muted-foreground">测试连通性需要「操作交易」能力且仅渠道归属账号可操作。</span>
            ) : null}
          </div>

          {checkState.state === "pending" ? (
            <p role="status" className="text-sm text-muted-foreground">正在请求支付宝网关…</p>
          ) : checkState.state === "ok" ? (
            <Alert>
              <ShieldCheckIcon />
              <AlertTitle>连通性正常</AlertTitle>
              <AlertDescription>
                响应 {checkState.latencyMs}ms，返回样例流水 {checkState.sampleRows} 条
                {checkState.traceId ? `（traceId ${checkState.traceId}）` : ""}。
              </AlertDescription>
            </Alert>
          ) : checkState.state === "failed" ? (
            <Alert variant="destructive">
              <AlertTitle>连通性测试失败</AlertTitle>
              <AlertDescription className="flex flex-col gap-1">
                <span>{checkState.error}</span>
                {checkState.errorKind ? (
                  <span className="text-xs">错误类型：{checkState.errorKind}</span>
                ) : null}
                {typeof checkState.latencyMs === "number" ? (
                  <span className="text-xs">耗时 {checkState.latencyMs}ms</span>
                ) : null}
              </AlertDescription>
            </Alert>
          ) : (
            <p className="text-sm text-muted-foreground">尚未测试；点击上方按钮检查凭据与网关。</p>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>停用渠道</CardTitle>
          <CardDescription>停用后该渠道不再参与新的订单分配；历史订单与流水保留。</CardDescription>
        </CardHeader>
        <CardContent>
          <Button
            variant="destructive"
            size="sm"
            className={PAY_TOUCH_BUTTON}
            disabled={!editable || channel.status === "disabled"}
            onClick={() => setDeleteOpen(true)}
          >
            <Trash2Icon data-icon="inline-start" />
            停用渠道
          </Button>
        </CardContent>
      </Card>

      <ConfirmDestructive
        open={deleteOpen}
        onOpenChange={setDeleteOpen}
        title="停用交易渠道？"
        description={`渠道「${channel.label}」将变为已停用，不再参与新订单分配；历史订单与流水保留。`}
        confirmLabel="停用渠道"
        confirmWord={channel.label}
        pending={remove.isPending}
        onConfirm={() => {
          remove.mutate(channel.id, {
            onSuccess: () => {
              setDeleteOpen(false);
              toast.success("渠道已停用");
              void query.refetch();
            },
            onError: (err) => toast.error(errorMessage(err)),
          });
        }}
      />
    </div>
  );
}
