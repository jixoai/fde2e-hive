// FDE2E Hive web —— 创建隧道向导（Sheet 内 3 步：模式 → 目标 → 命名与额度）
//
// 步骤工作流（change feat-hive-tunnels-steps）：复用共享 `Steps`（variant="sheet" 纵向紧凑步骤条 +
// 内容区独立滚动 + 页脚走 SheetFooter）；不再手写 Progress 条与「第 N 步 / 共 M 步」文案。
// 步骤状态机仍由本组件持有（step 0/1/2 + wizardStepIssues）；已完成步可点击回跳且不丢草稿。
//
// 设计约束（change hive-tunnel-unify W2）：
// - 规则全部读 `GET /api/tunnels/options`（label 正则/保留字、带宽上下限与剩余、头上限、
//   隧道默认目标、frps）——不硬编码；TCP 隧道字段暂缺时只提供 HTTP 并明确说明。
// - 可后退、移动端全屏；最后一步先给回顾摘要再提交。
// - 成功后凭据由父组件立即展示一次；此后可在详情「连接配置」受控回显（每次查看写审计）。
import { useEffect, useState } from "react";
import {
  ArrowLeftIcon,
  ArrowRightIcon,
  CableIcon,
  CheckIcon,
  GlobeIcon,
  InfoIcon,
} from "lucide-react";

import { ErrorState } from "@/components/blocks/error-state";
import { Steps, type StepItem } from "@/components/blocks/steps";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import type {
  CreateTunnelResponse,
  TunnelMode,
  TunnelPathMode,
  TunnelProtocol,
  TunnelsOptions,
} from "@/lib/api";
import { ApiError } from "@/lib/api";
import {
  buildCreateInput,
  createBandwidthMax,
  TUNNEL_BANDWIDTH_MODE_LABEL,
  TUNNEL_MODE_LABEL,
  TUNNEL_MODE_PURPOSE,
  tunnelErrorInfo,
  formatBandwidth,
  initialWizardDraft,
  labelIssue,
  normalizeLabel,
  PATH_MODE_OPTIONS,
  poolFromOptions,
  previewFqdn,
  projectedElasticShare,
  tunnelProtocols,
  WIZARD_STEP_COUNT,
  WIZARD_STEP_TITLES,
  wizardStepIssues,
  type TunnelWizardDraft,
} from "@/lib/tunnels";
import { useCreateTunnel } from "@/lib/hooks";
import {
  BandwidthImpactPreview,
  BandwidthModePicker,
  ElasticWeightField,
  FixedBandwidthField,
} from "@/routes/tunnels/tunnel-bandwidth";
import { HeaderRowsEditor } from "@/routes/tunnels/tunnel-shared";

const MODE_SCENARIOS: Record<TunnelMode, string> = {
  proxy: "典型场景：把已在公网运行的站点/API 挂到专属地址，或在转发时统一附加内部请求头。",
  tunnel: "典型场景：Omni 等只在本机运行的服务，要临时给外部同事或设备访问。",
};

const MODE_ICON: Record<TunnelMode, typeof GlobeIcon> = {
  proxy: GlobeIcon,
  tunnel: CableIcon,
};

const WIZARD_STEPS: readonly StepItem[] = [
  { id: "mode", title: WIZARD_STEP_TITLES[0] },
  { id: "target", title: WIZARD_STEP_TITLES[1] },
  { id: "name", title: WIZARD_STEP_TITLES[2] },
];

const WIZARD_LAST_STEP = WIZARD_STEP_COUNT - 1;

/** 窄屏（<md）与指针粗触控的 44px 触控目标（与 Steps/官方控件同口径）。 */
const TOUCH = "max-md:h-11 pointer-coarse:h-11";

function todayLocalInputMin(): string {
  const now = new Date();
  const pad = (value: number) => String(value).padStart(2, "0");
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}T${pad(now.getHours())}:${pad(now.getMinutes())}`;
}

export function TunnelCreateSheet({
  open,
  onOpenChange,
  options,
  optionsPending,
  optionsError,
  onRetryOptions,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  options: TunnelsOptions | undefined;
  optionsPending: boolean;
  optionsError: unknown;
  onRetryOptions: () => void;
  onCreated: (result: CreateTunnelResponse) => void;
}) {
  const create = useCreateTunnel();
  const [step, setStep] = useState(0);
  const [draft, setDraft] = useState<TunnelWizardDraft | null>(null);
  const [showIssues, setShowIssues] = useState(false);
  const [serverError, setServerError] = useState<unknown>(null);

  /* 打开且选项首次就绪时重置一份干净草稿（默认值全部来自服务端 options）。
   * 依赖用「是否就绪」而不是 options 对象本身：后台重取 options 不会清掉用户已填内容。 */
  const optionsReady = options !== undefined;
  useEffect(() => {
    if (!open || !optionsReady || !options) return;
    setStep(0);
    setDraft(initialWizardDraft(options));
    setShowIssues(false);
    setServerError(null);
    create.reset();
    // create.reset 身份稳定（useMutation）；只在打开/选项首次就绪时重置草稿。
  }, [open, optionsReady]);

  const current = draft && options ? draft : null;
  const issues = current && options ? wizardStepIssues(step, current, options) : null;
  const errorView = serverError ? tunnelErrorInfo(serverError) : null;

  const update = (patch: Partial<TunnelWizardDraft>) => {
    setDraft((previous) => (previous ? { ...previous, ...patch } : previous));
  };

  const next = () => {
    if (!issues?.ok) {
      setShowIssues(true);
      return;
    }
    setShowIssues(false);
    setStep((previous) => Math.min(WIZARD_STEP_COUNT - 1, previous + 1));
  };

  const back = () => {
    setShowIssues(false);
    setServerError(null);
    setStep((previous) => Math.max(0, previous - 1));
  };

  /* Steps 只对已完成步触发回跳（index < 当前步）；提交在途时步骤条不可回跳（onStepChange=undefined）。 */
  const jumpToStep = (id: string) => {
    if (create.isPending) return;
    const index = WIZARD_STEPS.findIndex((item) => item.id === id);
    if (index < 0 || index >= step) return;
    setShowIssues(false);
    setServerError(null);
    setStep(index);
  };

  const submit = () => {
    if (!current || !options) return;
    const verdict = wizardStepIssues(2, current, options);
    if (!verdict.ok) {
      setShowIssues(true);
      return;
    }
    setShowIssues(false);
    setServerError(null);
    create.mutate(buildCreateInput(current, options), {
      onSuccess: (result) => onCreated(result),
      onError: (error) => setServerError(error),
    });
  };

  const quotaMax = options ? createBandwidthMax(options) : 0;
  /* 只有固定模式受「剩余可预留」约束；弹性模式不占额度，池被固定预留占满也能创建。 */
  const quotaBlocked = options !== undefined && quotaMax === 0 && current?.bandwidthMode === "fixed";

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        className="w-full data-[side=right]:w-full data-[side=right]:sm:max-w-xl"
      >
        <SheetHeader className="flex-row items-start justify-between gap-2 pr-12 max-md:pr-16">
          <div className="flex min-w-0 flex-col gap-0.5">
            <SheetTitle>创建隧道</SheetTitle>
            <SheetDescription className="sr-only">
              3 步：选择模式、填写目标、命名与额度。
            </SheetDescription>
          </div>
          {current ? (
            <Badge variant="outline" className="shrink-0 font-normal">
              {TUNNEL_MODE_LABEL[current.mode]}
            </Badge>
          ) : null}
        </SheetHeader>

        {optionsError ? (
          <div className="px-4">
            <ErrorState
              title="隧道选项暂时无法加载"
              message="创建需要服务端下发名称规则、带宽额度与隧道参数。"
              hint="重试不会创建任何对象；持续失败请联系管理员。"
              code={optionsError instanceof ApiError ? optionsError.code : null}
              onRetry={onRetryOptions}
            />
          </div>
        ) : optionsPending || !options || !current ? (
          <div className="flex items-center gap-2 px-4 text-sm text-muted-foreground">
            <Spinner /> 加载隧道选项…
          </div>
        ) : (
          <Steps
            steps={WIZARD_STEPS}
            current={WIZARD_STEPS[step]?.id ?? WIZARD_STEPS[0].id}
            /* 提交在途时步骤条不可回跳（已完成步触发器降级为非按钮标签）。 */
            onStepChange={create.isPending ? undefined : jumpToStep}
            ariaLabel="创建隧道步骤"
            variant="sheet"
            footer={
              <SheetFooter className="flex-row justify-between border-t">
                <Button
                  variant="ghost"
                  onClick={back}
                  disabled={step === 0 || create.isPending}
                  className={TOUCH}
                >
                  <ArrowLeftIcon data-icon="inline-start" />
                  上一步
                </Button>
                {step < WIZARD_LAST_STEP ? (
                  <Button onClick={next} className={TOUCH}>
                    下一步
                    <ArrowRightIcon data-icon="inline-end" />
                  </Button>
                ) : (
                  <Button
                    onClick={submit}
                    disabled={create.isPending || quotaBlocked}
                    aria-describedby={quotaBlocked ? "tunnel-quota-blocked" : undefined}
                    className={TOUCH}
                  >
                    {create.isPending ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <CheckIcon data-icon="inline-start" />
                    )}
                    创建隧道
                  </Button>
                )}
              </SheetFooter>
            }
          >
            {errorView ? (
              <Alert variant="destructive">
                <AlertTitle>{errorView.title}</AlertTitle>
                <AlertDescription>
                  <p>{errorView.message}</p>
                  {errorView.action ? <p className="mt-1">{errorView.action}</p> : null}
                </AlertDescription>
              </Alert>
            ) : null}

            {step === 0 ? (
              <ModeStep draft={current} options={options} onChange={update} />
            ) : null}
            {step === 1 ? (
              <TargetStep draft={current} options={options} onChange={update} />
            ) : null}
            {step === 2 ? (
              <NameStep
                draft={current}
                options={options}
                onChange={update}
                quotaBlocked={quotaBlocked}
                quotaMax={quotaMax}
              />
            ) : null}

            {showIssues && issues && !issues.ok ? (
              <Alert variant="destructive">
                <AlertTitle>还有 {issues.issues.length} 项需要处理</AlertTitle>
                <AlertDescription>
                  <ul className="flex list-disc flex-col gap-1 pl-4">
                    {issues.issues.map((issue) => (
                      <li key={issue}>{issue}</li>
                    ))}
                  </ul>
                </AlertDescription>
              </Alert>
            ) : null}
          </Steps>
        )}
      </SheetContent>
    </Sheet>
  );
}

function ModeStep({
  draft,
  options,
  onChange,
}: {
  draft: TunnelWizardDraft;
  options: TunnelsOptions;
  onChange: (patch: Partial<TunnelWizardDraft>) => void;
}) {
  const modes = options.modes.filter((mode): mode is TunnelMode => mode === "proxy" || mode === "tunnel");
  return (
    <FieldSet>
      <FieldLegend>选择接入模式</FieldLegend>
      <FieldDescription>
        模式决定「谁连接谁」：代理是 Hive 主动连上游；隧道是你本机的 frpc 主动连 Hive。
      </FieldDescription>
      <RadioGroup
        value={draft.mode}
        onValueChange={(value) => onChange({ mode: value as TunnelMode })}
        className="gap-2"
      >
        {modes.map((mode) => {
          const Icon = MODE_ICON[mode];
          return (
            <Field
              key={mode}
              orientation="horizontal"
              className="items-start gap-3 rounded-lg border bg-muted/30 p-3 transition-colors has-data-[state=checked]:bg-muted/60"
            >
              <RadioGroupItem id={`tunnel-mode-${mode}`} value={mode} className="mt-0.5" />
              <FieldLabel
                htmlFor={`tunnel-mode-${mode}`}
                className="flex min-w-0 flex-1 items-start gap-3 font-normal"
              >
                <Icon className="mt-0.5 text-muted-foreground" aria-hidden="true" />
                <span className="flex flex-col gap-1">
                  <span className="font-medium">{TUNNEL_MODE_LABEL[mode]}</span>
                  <span className="text-sm text-muted-foreground">{TUNNEL_MODE_PURPOSE[mode]}</span>
                  <span className="text-xs text-muted-foreground">{MODE_SCENARIOS[mode]}</span>
                </span>
              </FieldLabel>
            </Field>
          );
        })}
      </RadioGroup>
    </FieldSet>
  );
}

function TargetStep({
  draft,
  options,
  onChange,
}: {
  draft: TunnelWizardDraft;
  options: TunnelsOptions;
  onChange: (patch: Partial<TunnelWizardDraft>) => void;
}) {
  if (draft.mode === "proxy") {
    return <ProxyTargetFields draft={draft} options={options} onChange={onChange} />;
  }
  return <TunnelTargetFields draft={draft} options={options} onChange={onChange} />;
}

function ProxyTargetFields({
  draft,
  options,
  onChange,
}: {
  draft: TunnelWizardDraft;
  options: TunnelsOptions;
  onChange: (patch: Partial<TunnelWizardDraft>) => void;
}) {
  return (
    <FieldGroup>
      <Field>
        <FieldLabel htmlFor="tunnel-target-url">上游服务地址</FieldLabel>
        <Input
          id="tunnel-target-url"
          className="font-mono"
          placeholder="https://api.example.com/app"
          autoComplete="off"
          spellCheck={false}
          value={draft.targetUrl}
          onChange={(event) => onChange({ targetUrl: event.target.value })}
        />
        <FieldDescription>
          必须是公网可访问的 http(s) 地址，可带路径；不能带 ? 查询参数、# 片段或账号密码。
          内网/本机服务请改用隧道模式。
        </FieldDescription>
      </Field>

      <FieldSet>
        <FieldLegend variant="label">路径拼接</FieldLegend>
        <RadioGroup
          value={draft.pathMode}
          onValueChange={(value) => onChange({ pathMode: value as TunnelPathMode })}
          className="gap-2"
        >
          {PATH_MODE_OPTIONS.filter((option) => options.pathModes.includes(option.value)).map(
            (option) => (
              <Field key={option.value} orientation="horizontal" className="items-start gap-3">
                <RadioGroupItem
                  id={`tunnel-path-${option.value}`}
                  value={option.value}
                  className="mt-0.5"
                />
                <FieldLabel
                  htmlFor={`tunnel-path-${option.value}`}
                  className="flex min-w-0 flex-1 flex-col items-start gap-0.5 font-normal"
                >
                  <span className="font-medium">{option.label}</span>
                  <span className="text-sm text-muted-foreground">{option.description}</span>
                </FieldLabel>
              </Field>
            ),
          )}
        </RadioGroup>
      </FieldSet>

      <Field>
        <FieldLabel>自定义请求头</FieldLabel>
        <HeaderRowsEditor
          rows={draft.headerRows}
          maxHeaders={options.maxHeaders}
          maxHeaderValueBytes={options.maxHeaderValueBytes}
          onChange={(rows) => onChange({ headerRows: rows })}
        />
      </Field>
    </FieldGroup>
  );
}

function TunnelTargetFields({
  draft,
  options,
  onChange,
}: {
  draft: TunnelWizardDraft;
  options: TunnelsOptions;
  onChange: (patch: Partial<TunnelWizardDraft>) => void;
}) {
  const protocols = tunnelProtocols(options);
  const supportsTcp = protocols.includes("tcp");
  return (
    <FieldGroup>
      {supportsTcp ? (
        <Field>
          <FieldLabel htmlFor="tunnel-tunnel-protocol">隧道协议</FieldLabel>
          <Select
            value={draft.protocol}
            onValueChange={(value) => onChange({ protocol: value as TunnelProtocol })}
            items={protocols.map((protocol) => ({
              label: protocol === "tcp" ? "TCP（任意 TCP 服务）" : "HTTP（网页/API）",
              value: protocol,
            }))}
          >
            <SelectTrigger id="tunnel-tunnel-protocol" className="w-full">
              <SelectValue placeholder="选择隧道协议" />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {protocols.map((protocol) => (
                  <SelectItem key={protocol} value={protocol}>
                    {protocol === "tcp" ? "TCP（任意 TCP 服务）" : "HTTP（网页/API）"}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          {draft.protocol === "tcp" && options.tcpPortRange ? (
            <FieldDescription>
              TCP 隧道会分配公网端口（{options.tcpPortRange.min}–{options.tcpPortRange.max}），
              创建后在凭据里给出 tcp:// 地址。
            </FieldDescription>
          ) : null}
        </Field>
      ) : (
        <Alert>
          <InfoIcon />
          <AlertTitle>当前部署仅支持 HTTP 隧道</AlertTitle>
          <AlertDescription>
            TCP 隧道将在后续版本开放；现在需要 TCP 的场景可先使用 HTTP 隧道（代理）或自建 frp。
          </AlertDescription>
        </Alert>
      )}

      <div className="grid gap-4 sm:grid-cols-3">
        <Field className="sm:col-span-2">
          <FieldLabel htmlFor="tunnel-tunnel-host">本机服务地址</FieldLabel>
          <Input
            id="tunnel-tunnel-host"
            className="font-mono"
            placeholder={options.defaultTarget.host}
            autoComplete="off"
            spellCheck={false}
            value={draft.targetHost}
            onChange={(event) => onChange({ targetHost: event.target.value })}
          />
          <FieldDescription>
            frpc 运行在哪台机器就填哪台的地址；服务与本机同机时保持默认 {options.defaultTarget.host}。
          </FieldDescription>
        </Field>
        <Field>
          <FieldLabel htmlFor="tunnel-tunnel-port">本机服务端口</FieldLabel>
          <Input
            id="tunnel-tunnel-port"
            inputMode="numeric"
            className="font-mono"
            placeholder={String(options.defaultTarget.port)}
            value={draft.targetPort}
            onChange={(event) => onChange({ targetPort: event.target.value })}
          />
          <FieldDescription>填服务实际监听的端口（默认 {options.defaultTarget.port}）。</FieldDescription>
        </Field>
      </div>

      <Alert>
        <CableIcon />
        <AlertTitle>需要在本机运行 frpc</AlertTitle>
        <AlertDescription>
          frps 为 {options.frps.serverAddr}:{options.frps.serverPort}
          {options.frps.tls ? "（TLS 加密）" : ""}。创建后会立即给出令牌与一份可粘贴的
          frpc.toml；之后可在详情「连接配置」再次查看（每次查看都会记录审计）。
        </AlertDescription>
      </Alert>
    </FieldGroup>
  );
}

function NameStep({
  draft,
  options,
  onChange,
  quotaBlocked,
  quotaMax,
}: {
  draft: TunnelWizardDraft;
  options: TunnelsOptions;
  onChange: (patch: Partial<TunnelWizardDraft>) => void;
  quotaBlocked: boolean;
  quotaMax: number;
}) {
  const label = normalizeLabel(draft.label);
  const labelErrorText = label.length > 0 ? labelIssue(draft.label, options) : null;
  const fqdn = previewFqdn(draft.label, options);
  const pool = poolFromOptions(options);
  const reservedPreview = options.reservedLabels.slice(0, 6).join("、");
  const elastic = draft.bandwidthMode === "elastic";
  const estimatedShare = projectedElasticShare(pool, draft.bandwidthWeight);
  const bandwidthSummary = elastic
    ? `弹性 ×${draft.bandwidthWeight} · 预计约 ${formatBandwidth(estimatedShare)}`
    : `固定 ${formatBandwidth(draft.bandwidthKbps)}`;
  const clientSummary =
    draft.mode === "tunnel"
      ? "FRPC"
      : /^http:\/\//i.test(draft.targetUrl.trim())
        ? "HTTP"
        : "HTTPS";

  return (
    <FieldGroup>
      <Field data-invalid={labelErrorText ? true : undefined}>
        <FieldLabel htmlFor="tunnel-label">地址前缀（label）</FieldLabel>
        <InputGroup>
          <InputGroupInput
            id="tunnel-label"
            className="font-mono"
            placeholder="my-app"
            autoComplete="off"
            spellCheck={false}
            value={draft.label}
            aria-invalid={labelErrorText ? true : undefined}
            onChange={(event) => onChange({ label: event.target.value })}
          />
          <InputGroupAddon align="inline-end" className="min-w-0 max-w-48 font-mono">
            <span
              className="truncate text-xs text-muted-foreground"
              title={`${options.labelSuffix}.${options.siteDomain}`}
            >
              {options.labelSuffix}
              {`.${options.siteDomain}`}
            </span>
          </InputGroupAddon>
        </InputGroup>
        <FieldDescription>
          小写字母/数字/连字符，最多 {options.maxLabelLength} 位；规则{" "}
          <span className="font-mono">{options.labelPattern}</span>
          {reservedPreview ? `；保留名称：${reservedPreview} 等` : ""}。地址会自动拼接账号名{" "}
          <span className="font-mono">{options.labelSuffix || "（无后缀）"}</span>，避免与他人撞名。
        </FieldDescription>
        <div className="flex flex-col gap-1 text-sm text-muted-foreground">
          <span>完整地址预览</span>
          <span className="overflow-x-auto font-mono whitespace-nowrap text-foreground">{fqdn}</span>
        </div>
        {labelErrorText ? <FieldError>{labelErrorText}</FieldError> : null}
      </Field>

      <BandwidthModePicker
        value={draft.bandwidthMode}
        onChange={(mode) => onChange({ bandwidthMode: mode })}
        options={options}
        pool={pool}
        fixedKbps={draft.bandwidthKbps}
        weight={draft.bandwidthWeight}
      />

      {elastic ? (
        <ElasticWeightField
          weight={draft.bandwidthWeight}
          onChange={(weight) => onChange({ bandwidthWeight: weight })}
          options={options}
          pool={pool}
        />
      ) : quotaBlocked ? (
        <div id="tunnel-quota-blocked">
          <Alert variant="destructive">
            <AlertTitle>固定带宽已无余量</AlertTitle>
            <AlertDescription>
              剩余可固定预留 {formatBandwidth(options.availableKbps)}，低于单隧道下限{" "}
              {formatBandwidth(options.minBandwidthKbps)}。可以直接改用弹性带宽（不占固定额度），
              或先降低其它固定隧道、调小 TURN 预留。
            </AlertDescription>
          </Alert>
        </div>
      ) : (
        <FixedBandwidthField
          valueKbps={draft.bandwidthKbps}
          onChange={(kbps) => onChange({ bandwidthKbps: kbps })}
          options={options}
          pool={pool}
          maxKbps={quotaMax}
        />
      )}

      <BandwidthImpactPreview
        pool={pool}
        next={{
          mode: draft.bandwidthMode,
          fixedKbps: draft.bandwidthKbps,
          weight: draft.bandwidthWeight,
        }}
      />

      <Field>
        <div className="flex items-center justify-between gap-3">
          <div className="flex flex-col gap-0.5">
            <FieldLabel htmlFor="tunnel-never-expires">永不过期</FieldLabel>
            <FieldDescription>默认不设到期时间；需要临时地址时关闭开关并选择时间。</FieldDescription>
          </div>
          <Switch
            id="tunnel-never-expires"
            checked={draft.expiryMode === "never"}
            onCheckedChange={(checked) =>
              onChange({ expiryMode: checked ? "never" : "at", expiresAtLocal: "" })
            }
          />
        </div>
        {draft.expiryMode === "at" ? (
          <Field data-invalid={draft.expiresAtLocal === "" ? true : undefined}>
            <FieldLabel htmlFor="tunnel-expires-at">到期时间</FieldLabel>
            <Input
              id="tunnel-expires-at"
              type="datetime-local"
              min={todayLocalInputMin()}
              value={draft.expiresAtLocal}
              aria-invalid={draft.expiresAtLocal === "" ? true : undefined}
              onChange={(event) => onChange({ expiresAtLocal: event.target.value })}
            />
            <FieldDescription>到期后公网路由与隧道令牌自动失效；过去时间不可选。</FieldDescription>
          </Field>
        ) : null}
      </Field>

      <div className="flex flex-col gap-3 rounded-lg bg-muted/40 p-3">
        <span className="text-sm font-medium">创建前回顾</span>
        <dl className="grid gap-x-4 gap-y-2 text-sm sm:grid-cols-[6rem_minmax(0,1fr)]">
          <dt className="text-muted-foreground">模式</dt>
          <dd>{TUNNEL_MODE_LABEL[draft.mode]}</dd>
          <dt className="text-muted-foreground">客户端</dt>
          <dd className="font-mono text-xs">{clientSummary}</dd>
          <dt className="text-muted-foreground">目标</dt>
          <dd className="break-all font-mono text-xs">
            {draft.mode === "proxy"
              ? draft.targetUrl.trim() || "—"
              : `${draft.targetHost.trim() || "—"}:${draft.targetPort.trim() || "—"}`}
          </dd>
          <dt className="text-muted-foreground">公网地址</dt>
          <dd className="break-all font-mono text-xs">{fqdn}</dd>
          <dt className="text-muted-foreground">带宽</dt>
          <dd className="tabular-nums">
            {bandwidthSummary}（{TUNNEL_BANDWIDTH_MODE_LABEL[draft.bandwidthMode]}）
          </dd>
          <dt className="text-muted-foreground">到期</dt>
          <dd>{draft.expiryMode === "never" ? "永不过期" : draft.expiresAtLocal || "—"}</dd>
          {draft.mode === "proxy" ? (
            <>
              <dt className="text-muted-foreground">请求头</dt>
              <dd>{draft.headerRows.length === 0 ? "无" : `${draft.headerRows.length} 个`}</dd>
            </>
          ) : null}
        </dl>
      </div>

      {draft.mode === "tunnel" ? (
        <p className="flex items-start gap-2 text-xs text-muted-foreground">
          <InfoIcon className="mt-0.5" aria-hidden="true" />
          创建后会立即给出令牌与 frpc 配置；之后可在详情「连接配置」再次查看（每次查看都会记录审计）。
          STUN/TURN 凭证在「WebRTC」页单独领取，不写进 frpc 配置。
        </p>
      ) : null}
    </FieldGroup>
  );
}
