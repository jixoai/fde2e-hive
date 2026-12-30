// FDE2E Hive web —— 交易渠道列表 `/pay/channels`（feat-hive-pay W4）
//
// 结构：PageHeader（主操作「新建渠道」，需全局 pay:operate）→ 桌面 Table / 移动卡片
// → 空态引导。列表字段：名称 / 类型 / 归属账号 / 状态 / 最近扫描健康 / 创建时间。
// 新建对话框：类型（alipay_merchant 禁用并标注「后续支持」）、名称、支付宝配置
// （appId、应用私钥密码框、支付宝公钥密码框、收款码 payload 文本）、查账间隔/冷却/支付时间窗。
// 五态：骨架 / 空态 / 错误可重试 / 权限不足 / 成功。
import { useState } from "react";
import { Link } from "react-router";
import { AlertTriangleIcon, PlusIcon, QrCodeIcon, RefreshCcwIcon } from "lucide-react";
import { toast } from "sonner";

import { EmptyState } from "@/components/blocks/empty-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemActions, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { useIsMobile } from "@/hooks/use-mobile";
import { useCapabilities } from "@/lib/capability-gate";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import type { PayChannel, PayChannelCreateInput, PayChannelKind } from "@/lib/pay-api";
import { useCreatePayChannel, usePayChannels } from "@/routes/pay/pay-hooks";
import {
  PAY_TABLE_SECONDARY,
  PAY_TABLE_TERTIARY,
  PAY_TABLE_TH,
  PAY_TABLE_WRAP,
  PAY_TOUCH_BUTTON,
  PAY_TOUCH_LINK,
  PayForbidden,
  PayPanelError,
  PayStatusBadge,
  isPayForbidden,
} from "@/routes/pay/pay-shared";
import { PAY_CHANNEL_KIND, PAY_CHANNEL_STATUS } from "@/routes/pay/pay-format";

export type ChannelCreateFormValues = {
  kind: PayChannelKind;
  label: string;
  alipayAppId: string;
  privateKeyPem: string;
  alipayPublicKeyPem: string;
  qrCodePayload: string;
  /** 按金额收款码文本：每行「金额元=二维码链接」，可选。 */
  amountQrCodesText: string;
  endpoint: string;
  scanIntervalSeconds: string;
  cooldownMs: string;
  payWindowSeconds: string;
};

export function emptyChannelForm(): ChannelCreateFormValues {
  return {
    kind: "static_qr_alipay",
    label: "",
    alipayAppId: "",
    privateKeyPem: "",
    alipayPublicKeyPem: "",
    qrCodePayload: "",
    amountQrCodesText: "",
    endpoint: "",
    scanIntervalSeconds: "60",
    cooldownMs: "300000",
    payWindowSeconds: "600",
  };
}

/** 解析按金额收款码文本（每行「金额元=二维码链接」，如 10.03=https://qr.alipay.com/...；换算为金额分键）。 */
export function parseAmountQrCodesText(text: string): {
  ok: true;
  value: Record<string, string> | undefined;
} | {
  ok: false;
  error: string;
} {
  const trimmed = text.trim();
  if (!trimmed) return { ok: true, value: undefined };
  const out: Record<string, string> = {};
  const lines = trimmed.split(/\r?\n/);
  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line) continue;
    const idx = line.indexOf("=");
    if (idx <= 0) return { ok: false, error: "按金额收款码每行格式：金额=二维码链接（如 10.03=https://qr.alipay.com/...）" };
    const amountText = line.slice(0, idx).trim();
    const payload = line.slice(idx + 1).trim();
    if (!/^(?:\d+)(?:\.\d{1,2})?$/.test(amountText)) {
      return { ok: false, error: `按金额收款码的金额无效：${amountText}` };
    }
    const yuan = Number(amountText);
    const cents = Math.round(yuan * 100);
    if (!Number.isInteger(cents) || cents < 1 || cents > 9999999999) {
      return { ok: false, error: `按金额收款码的金额超出范围：${amountText}` };
    }
    if (!payload) return { ok: false, error: "按金额收款码缺少二维码链接" };
    const key = String(cents);
    if (out[key] !== undefined) return { ok: false, error: `按金额收款码金额重复：${amountText}` };
    out[key] = payload;
  }
  return { ok: true, value: out };
}

/** 将金额分映射序列化为编辑文本（每行「元=链接」）。 */
export function formatAmountQrCodesText(codes: Record<string, string> | undefined): string {
  if (!codes) return "";
  return Object.entries(codes)
    .map(([cents, payload]) => {
      const n = Number(cents);
      const yuan = Number.isFinite(n) && n > 0 ? (n / 100).toFixed(2).replace(/\.?0+$/, "") || "0" : cents;
      return `${yuan}=${payload}`;
    })
    .sort((a, b) => Number(a.split("=")[0]) - Number(b.split("=")[0]))
    .join("\n");
}

/** 表单校验：返回字段错误或可提交的 PayChannelCreateInput。 */
export function buildChannelCreateInput(values: ChannelCreateFormValues): {
  ok: true;
  input: PayChannelCreateInput;
} | { ok: false; errors: Record<string, string> } {
  const errors: Record<string, string> = {};
  const label = values.label.trim();
  if (!label) errors.label = "请输入渠道名称";
  else if (label.length > 80) errors.label = "渠道名称最多 80 个字符";
  if (values.kind === "alipay_merchant") {
    errors.kind = "企业支付宝渠道后续支持，首期请使用支付宝个人收款码";
  }
  if (values.kind === "static_qr_alipay") {
    if (!values.alipayAppId.trim()) errors.alipayAppId = "请输入支付宝应用 ID";
    if (!values.privateKeyPem.trim()) errors.privateKeyPem = "请粘贴应用私钥 PEM";
    if (!values.alipayPublicKeyPem.trim()) errors.alipayPublicKeyPem = "请粘贴支付宝公钥 PEM";
    if (!values.qrCodePayload.trim()) errors.qrCodePayload = "请输入收款码内容（qr.alipay.com 链接或 alipays://）";
    const amountCodes = parseAmountQrCodesText(values.amountQrCodesText);
    if (!amountCodes.ok) errors.amountQrCodesText = amountCodes.error;
    if (amountCodes.ok && amountCodes.value && Object.keys(amountCodes.value).length > 1000) {
      errors.amountQrCodesText = "按金额收款码最多 1000 条";
    }
  }
  const scanInterval = Number(values.scanIntervalSeconds);
  if (!Number.isInteger(scanInterval) || scanInterval < 1 || scanInterval > 3600) {
    errors.scanIntervalSeconds = "查账间隔需为 1–3600 的整数秒";
  }
  const cooldown = Number(values.cooldownMs);
  if (!Number.isFinite(cooldown) || cooldown < 0) errors.cooldownMs = "冷却时间不能为负";
  const payWindow = Number(values.payWindowSeconds);
  if (!Number.isFinite(payWindow) || payWindow < 0) errors.payWindowSeconds = "支付时间窗不能为负";
  if (Object.keys(errors).length > 0) return { ok: false, errors };
  const parsedAmountCodes = parseAmountQrCodesText(values.amountQrCodesText);
  const amountValue = parsedAmountCodes.ok ? parsedAmountCodes.value : undefined;
  const input: PayChannelCreateInput = {
    kind: values.kind,
    label,
    config: {
      alipayAppId: values.alipayAppId.trim(),
      privateKeyPem: values.privateKeyPem.trim(),
      alipayPublicKeyPem: values.alipayPublicKeyPem.trim(),
      qrCodePayload: values.qrCodePayload.trim(),
      ...(amountValue ? { amountQrCodes: amountValue } : {}),
      ...(values.endpoint.trim() ? { endpoint: values.endpoint.trim() } : {}),
    },
    scanIntervalSeconds: scanInterval,
    cooldownMs: cooldown,
    payWindowSeconds: payWindow,
  };
  return { ok: true, input };
}

function scanHealth(channel: PayChannel): { tone: "success" | "danger" | "neutral"; label: string } {
  if (channel.lastScanOk === true) return { tone: "success", label: "扫描正常" };
  if (channel.lastScanOk === false) return { tone: "danger", label: "扫描失败" };
  return { tone: "neutral", label: "尚未扫描" };
}

function CreateChannelDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (channel: PayChannel) => void;
}) {
  const create = useCreatePayChannel();
  const [values, setValues] = useState<ChannelCreateFormValues>(() => emptyChannelForm());
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [serverError, setServerError] = useState<string | null>(null);

  const setField = <K extends keyof ChannelCreateFormValues>(key: K, value: ChannelCreateFormValues[K]) => {
    setValues((current) => ({ ...current, [key]: value }));
  };

  const reset = () => {
    setValues(emptyChannelForm());
    setErrors({});
    setServerError(null);
  };

  const submit = () => {
    const parsed = buildChannelCreateInput(values);
    if (!parsed.ok) {
      setErrors(parsed.errors);
      return;
    }
    setErrors({});
    setServerError(null);
    create.mutate(parsed.input, {
      onSuccess: (result) => {
        toast.success(`已创建交易渠道 ${result.channel.label}`);
        reset();
        onCreated(result.channel);
      },
      onError: (error) => setServerError(errorMessage(error)),
    });
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) reset();
        onOpenChange(next);
      }}
    >
      <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>新建交易渠道</DialogTitle>
          <DialogDescription>
            支付宝个人收款码渠道：保存后经支付宝账务 API 查账并按应付金额尾数自动匹配订单。敏感字段（私钥）只写不回显。
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <Field>
            <FieldLabel htmlFor="pay-ch-kind">渠道类型</FieldLabel>
            <Select
              value={values.kind}
              onValueChange={(next) => setField("kind", next as PayChannelKind)}
              items={[
                { value: "static_qr_alipay", label: PAY_CHANNEL_KIND.static_qr_alipay.label },
                { value: "alipay_merchant", label: `${PAY_CHANNEL_KIND.alipay_merchant.label}（后续支持）` },
              ]}
            >
              <SelectTrigger id="pay-ch-kind" aria-label="渠道类型" className={`w-full ${PAY_TOUCH_BUTTON}`}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="static_qr_alipay">{PAY_CHANNEL_KIND.static_qr_alipay.label}</SelectItem>
                  <SelectItem value="alipay_merchant" disabled>
                    {PAY_CHANNEL_KIND.alipay_merchant.label}（后续支持）
                  </SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
            {errors.kind ? <FieldError>{errors.kind}</FieldError> : (
              <FieldDescription>{PAY_CHANNEL_KIND[values.kind].description}</FieldDescription>
            )}
          </Field>

          <Field data-invalid={errors.label ? true : undefined}>
            <FieldLabel htmlFor="pay-ch-label">渠道名称</FieldLabel>
            <Input
              id="pay-ch-label"
              className={PAY_TOUCH_BUTTON}
              value={values.label}
              placeholder="例如：小满的支付宝收款码"
              aria-invalid={errors.label ? true : undefined}
              onChange={(event) => setField("label", event.target.value)}
            />
            {errors.label ? <FieldError>{errors.label}</FieldError> : (
              <FieldDescription>1–80 个字符；同一归属账号下同类渠道的活跃名称不可重复。</FieldDescription>
            )}
          </Field>

          <Field data-invalid={errors.alipayAppId ? true : undefined}>
            <FieldLabel htmlFor="pay-ch-appid">支付宝应用 ID</FieldLabel>
            <Input
              id="pay-ch-appid"
              className={`font-mono ${PAY_TOUCH_BUTTON}`}
              value={values.alipayAppId}
              placeholder="2021000000000000"
              aria-invalid={errors.alipayAppId ? true : undefined}
              onChange={(event) => setField("alipayAppId", event.target.value)}
            />
            {errors.alipayAppId ? <FieldError>{errors.alipayAppId}</FieldError> : null}
          </Field>

          <Field data-invalid={errors.privateKeyPem ? true : undefined}>
            <FieldLabel htmlFor="pay-ch-priv">应用私钥（PEM）</FieldLabel>
            <Textarea
              id="pay-ch-priv"
              className={`font-mono ${PAY_TOUCH_BUTTON}`}
              autoComplete="off"
              spellCheck={false}
              value={values.privateKeyPem}
              placeholder="-----BEGIN PRIVATE KEY-----"
              aria-invalid={errors.privateKeyPem ? true : undefined}
              onChange={(event) => setField("privateKeyPem", event.target.value)}
            />
            {errors.privateKeyPem ? <FieldError>{errors.privateKeyPem}</FieldError> : (
              <FieldDescription>RSA ≥2048 位 PEM；只写，密封存储，保存后不回显。</FieldDescription>
            )}
          </Field>

          <Field data-invalid={errors.alipayPublicKeyPem ? true : undefined}>
            <FieldLabel htmlFor="pay-ch-pub">支付宝公钥（PEM）</FieldLabel>
            <Textarea
              id="pay-ch-pub"
              className={`font-mono ${PAY_TOUCH_BUTTON}`}
              autoComplete="off"
              spellCheck={false}
              value={values.alipayPublicKeyPem}
              placeholder="-----BEGIN PUBLIC KEY-----"
              aria-invalid={errors.alipayPublicKeyPem ? true : undefined}
              onChange={(event) => setField("alipayPublicKeyPem", event.target.value)}
            />
            {errors.alipayPublicKeyPem ? <FieldError>{errors.alipayPublicKeyPem}</FieldError> : null}
          </Field>

          <Field data-invalid={errors.qrCodePayload ? true : undefined}>
            <FieldLabel htmlFor="pay-ch-qr">收款码内容（payload）</FieldLabel>
            <Textarea
              id="pay-ch-qr"
              className={`font-mono ${PAY_TOUCH_BUTTON}`}
              value={values.qrCodePayload}
              placeholder="https://qr.alipay.com/… 或 alipays://…"
              aria-invalid={errors.qrCodePayload ? true : undefined}
              onChange={(event) => setField("qrCodePayload", event.target.value)}
            />
            {errors.qrCodePayload ? <FieldError>{errors.qrCodePayload}</FieldError> : (
              <FieldDescription>支付宝收款码二维码内容文本（非图片上传）；收银台据此渲染二维码。</FieldDescription>
            )}
          </Field>

          <Field data-invalid={errors.amountQrCodesText ? true : undefined}>
            <FieldLabel htmlFor="pay-ch-amount-qr">按金额收款码（可选）</FieldLabel>
            <Textarea
              id="pay-ch-amount-qr"
              className={`font-mono ${PAY_TOUCH_BUTTON}`}
              rows={3}
              autoComplete="off"
              spellCheck={false}
              value={values.amountQrCodesText}
              placeholder={"10.03=https://qr.alipay.com/…"}
              aria-invalid={errors.amountQrCodesText ? true : undefined}
              onChange={(event) => setField("amountQrCodesText", event.target.value)}
            />
            {errors.amountQrCodesText ? <FieldError>{errors.amountQrCodesText}</FieldError> : (
              <FieldDescription>每行「金额=二维码链接」；命中订单应付金额时收银台使用该码。</FieldDescription>
            )}
          </Field>

          <Field>
            <FieldLabel htmlFor="pay-ch-endpoint">支付宝网关地址（可选）</FieldLabel>
            <Input
              id="pay-ch-endpoint"
              className={`font-mono ${PAY_TOUCH_BUTTON}`}
              value={values.endpoint}
              placeholder="https://openapi.alipay.com"
              onChange={(event) => setField("endpoint", event.target.value)}
            />
            <FieldDescription>缺省使用官方生产网关；仅开发/测试环境可指向本机回环地址。</FieldDescription>
          </Field>

          <div className="grid gap-3 sm:grid-cols-3">
            <Field data-invalid={errors.scanIntervalSeconds ? true : undefined}>
              <FieldLabel htmlFor="pay-ch-interval">查账间隔（秒）</FieldLabel>
              <Input
                id="pay-ch-interval"
                className={PAY_TOUCH_BUTTON}
                type="number"
                min={1}
                max={3600}
                inputMode="numeric"
                value={values.scanIntervalSeconds}
                aria-invalid={errors.scanIntervalSeconds ? true : undefined}
                onChange={(event) => setField("scanIntervalSeconds", event.target.value)}
              />
              {errors.scanIntervalSeconds ? <FieldError>{errors.scanIntervalSeconds}</FieldError> : null}
            </Field>
            <Field data-invalid={errors.cooldownMs ? true : undefined}>
              <FieldLabel htmlFor="pay-ch-cooldown">冷却（毫秒）</FieldLabel>
              <Input
                id="pay-ch-cooldown"
                className={PAY_TOUCH_BUTTON}
                type="number"
                min={0}
                inputMode="numeric"
                value={values.cooldownMs}
                aria-invalid={errors.cooldownMs ? true : undefined}
                onChange={(event) => setField("cooldownMs", event.target.value)}
              />
              {errors.cooldownMs ? <FieldError>{errors.cooldownMs}</FieldError> : null}
            </Field>
            <Field data-invalid={errors.payWindowSeconds ? true : undefined}>
              <FieldLabel htmlFor="pay-ch-window">支付时间窗（秒）</FieldLabel>
              <Input
                id="pay-ch-window"
                className={PAY_TOUCH_BUTTON}
                type="number"
                min={0}
                inputMode="numeric"
                value={values.payWindowSeconds}
                aria-invalid={errors.payWindowSeconds ? true : undefined}
                onChange={(event) => setField("payWindowSeconds", event.target.value)}
              />
              {errors.payWindowSeconds ? <FieldError>{errors.payWindowSeconds}</FieldError> : null}
            </Field>
          </div>

          {serverError ? (
            <p role="alert" className="text-sm text-danger">{serverError}</p>
          ) : null}
        </div>
        <DialogFooter>
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => onOpenChange(false)} disabled={create.isPending}>
            取消
          </Button>
          <Button className={PAY_TOUCH_BUTTON} onClick={submit} disabled={create.isPending}>
            {create.isPending ? <Spinner data-icon="inline-start" /> : null}
            创建渠道
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function ChannelsPage() {
  const isMobile = useIsMobile(1024);
  const { can } = useCapabilities();
  const canOperate = can("pay:operate");
  const channelsQuery = usePayChannels();
  const [createOpen, setCreateOpen] = useState(false);

  const items = channelsQuery.data?.items ?? [];
  const forbidden = isPayForbidden(channelsQuery.error);

  const createButton = canOperate ? (
    <Button className={PAY_TOUCH_BUTTON} onClick={() => setCreateOpen(true)}>
      <PlusIcon data-icon="inline-start" />
      新建渠道
    </Button>
  ) : undefined;

  const header = (
    <PageHeader
      eyebrow="业务 · 交易"
      title="交易渠道"
      description="支付宝个人收款码渠道；渠道对归属账号、被分配应用的成员与管理员可见。"
      actions={
        <>
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => void channelsQuery.refetch()}>
            <RefreshCcwIcon data-icon="inline-start" />
            刷新
          </Button>
          {createButton}
        </>
      }
    />
  );

  if (forbidden) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="channels">
        <PageHeader eyebrow="业务 · 交易" title="交易渠道" description="支付宝个人收款码渠道：配置查账凭据、收款码内容与查账节奏。" />
        <PayForbidden description="查看交易渠道需要「查看交易」能力；渠道对归属账号、被分配应用的成员与管理员可见。" />
      </div>
    );
  }

  const emptyView = (
    <EmptyState
      icon={<QrCodeIcon />}
      title={channelsQuery.isPending ? "加载交易渠道…" : "还没有交易渠道"}
      description="创建支付宝个人收款码渠道：填写应用 ID、应用私钥、支付宝公钥与收款码内容，保存后即可在应用中绑定并自动查账。"
      action={createButton}
      secondaryAction={
        !canOperate ? (
          <span className="text-xs text-muted-foreground">
            创建渠道需要「操作交易」能力；请联系管理员开通。
          </span>
        ) : undefined
      }
    />
  );

  return (
    <div className="flex flex-col gap-4" data-app="pay" data-screen="channels">
      <ListPageLayout header={header} isEmpty={!channelsQuery.isPending && !channelsQuery.isError && items.length === 0}>
        {channelsQuery.isPending ? (
          isMobile ? (
            <MobileCardSkeleton rows={3} />
          ) : (
            <div className={PAY_TABLE_WRAP}>
              <Table>
                <TableCaption className="sr-only">交易渠道列表加载中</TableCaption>
                <TableHeader className={PAY_TABLE_TH}>
                  <TableRow>
                    <TableHead scope="col">名称</TableHead>
                    <TableHead scope="col">类型</TableHead>
                    <TableHead scope="col" className={PAY_TABLE_SECONDARY}>归属账号</TableHead>
                    <TableHead scope="col">状态</TableHead>
                    <TableHead scope="col">最近扫描</TableHead>
                    <TableHead scope="col" className={PAY_TABLE_TERTIARY}>创建时间</TableHead>
                    <TableHead scope="col" className="text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <TableSkeletonRows
                    rows={3}
                    columns={7}
                    columnClassName={(index) => (index === 2 ? PAY_TABLE_SECONDARY : index === 5 ? PAY_TABLE_TERTIARY : undefined)}
                  />
                </TableBody>
              </Table>
            </div>
          )
        ) : channelsQuery.isError ? (
          <PayPanelError
            title="交易渠道暂时无法加载"
            error={channelsQuery.error}
            onRetry={() => void channelsQuery.refetch()}
          />
        ) : items.length === 0 ? (
          emptyView
        ) : isMobile ? (
          <MobileCardList>
            {items.map((channel) => {
              const health = scanHealth(channel);
              return (
                <Item key={channel.id} variant="outline" role="listitem">
                  <ItemContent className="min-w-0">
                    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                      <ItemTitle className="min-w-0 max-w-full truncate">
                        <Link to={`/pay/channels/${channel.id}`} className={`block min-w-0 truncate hover:underline ${PAY_TOUCH_LINK}`}>
                          {channel.label}
                        </Link>
                      </ItemTitle>
                      <PayStatusBadge meta={PAY_CHANNEL_STATUS[channel.status as keyof typeof PAY_CHANNEL_STATUS] ?? { tone: "neutral", label: channel.status }} raw={channel.status} />
                      <StatusBadge tone={health.tone} label={health.label} description={channel.lastScanError ?? undefined} />
                    </div>
                    <ItemDescription>
                      {PAY_CHANNEL_KIND[channel.kind as PayChannelKind]?.label ?? channel.kind}
                    </ItemDescription>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                      <span>最近扫描 {formatDateTime(channel.lastScanAt)}</span>
                      <span>创建于 {formatDateTime(channel.createdAt)}</span>
                    </div>
                    {channel.lastScanError ? (
                      <span className="text-xs text-danger break-words">{channel.lastScanError}</span>
                    ) : null}
                  </ItemContent>
                  <ItemActions>
                    <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} render={<Link to={`/pay/channels/${channel.id}`} />} nativeButton={false}>
                      详情
                    </Button>
                  </ItemActions>
                </Item>
              );
            })}
          </MobileCardList>
        ) : (
          <div className={PAY_TABLE_WRAP}>
            <Table className="min-w-0">
              <TableCaption className="sr-only">交易渠道列表</TableCaption>
              <TableHeader className={PAY_TABLE_TH}>
                <TableRow>
                  <TableHead scope="col">名称</TableHead>
                  <TableHead scope="col">类型</TableHead>
                  <TableHead scope="col" className={PAY_TABLE_SECONDARY}>归属账号</TableHead>
                  <TableHead scope="col">状态</TableHead>
                  <TableHead scope="col">最近扫描</TableHead>
                  <TableHead scope="col" className={PAY_TABLE_TERTIARY}>创建时间</TableHead>
                  <TableHead scope="col" className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((channel) => {
                  const health = scanHealth(channel);
                  return (
                    <TableRow key={channel.id} className="group">
                      <TableCell className="font-medium max-w-56">
                        <Link to={`/pay/channels/${channel.id}`} className="block max-w-48 truncate hover:underline" title={channel.label}>
                          {channel.label}
                        </Link>
                      </TableCell>
                      <TableCell>{PAY_CHANNEL_KIND[channel.kind as PayChannelKind]?.label ?? channel.kind}</TableCell>
                      <TableCell className={PAY_TABLE_SECONDARY}>
                        <span className="block max-w-20 truncate font-mono text-xs text-muted-foreground" title={channel.ownerAccountId}>{channel.ownerAccountId}</span>
                      </TableCell>
                      <TableCell>
                        <PayStatusBadge meta={PAY_CHANNEL_STATUS[channel.status as keyof typeof PAY_CHANNEL_STATUS] ?? { tone: "neutral", label: channel.status }} raw={channel.status} />
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-col gap-0.5">
                          <StatusBadge tone={health.tone} label={health.label} />
                          {channel.lastScanError ? (
                            <span className="block max-w-32 truncate text-xs text-muted-foreground" title={channel.lastScanError}>
                              {channel.lastScanError}
                            </span>
                          ) : (
                            <span className="block max-w-32 truncate text-xs text-muted-foreground">{formatDateTime(channel.lastScanAt)}</span>
                          )}
                        </div>
                      </TableCell>
                      <TableCell className={`${PAY_TABLE_TERTIARY} tabular-nums text-muted-foreground`}>
                        {formatDateTime(channel.createdAt)}
                      </TableCell>
                      <TableCell className="text-right">
                        <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} render={<Link to={`/pay/channels/${channel.id}`} />} nativeButton={false}>
                          详情
                        </Button>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </div>
        )}
      </ListPageLayout>

      <CreateChannelDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={() => setCreateOpen(false)}
      />
      {channelsQuery.data ? (
        <p className="text-xs text-muted-foreground">共 {channelsQuery.data.total} 个渠道</p>
      ) : null}
      <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
        <AlertTriangleIcon className="size-3.5" />
        企业支付宝渠道暂未开放，当前仅支持支付宝个人收款码。
      </p>
    </div>
  );
}
