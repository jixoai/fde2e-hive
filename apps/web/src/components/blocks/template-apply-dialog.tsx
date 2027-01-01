// FDE2E Hive web —— 权限模板套用流程（Steps Dialog 内嵌形态，change feat-hive-permission-templates-steps）
//
// 三处套用入口共用同一套三步工作流（step id：select → preview → confirm）与布局壳：
// 1) 权限模板页「套用模板」对话框（页面内联；模板固定，选目标与方式 → 预览差异 → 确认写入）；
// 2) 权限模板页「批量套用」对话框（页面内联；选模板与目标 → 预览全部差异 → 确认写入）；
// 3) 本文件 `TemplateApplyDialog`（客户详情 / 组织详情共用；选模板与方式 → 预览变更 → 确认套用）。
// 步骤状态机由各对话框持有（参考 oidc-clients-page）；本文件只提供 Steps 壳、差异列表、步骤常量与
// 错误/失效提示等共用积木。不再手写步骤标题里的「· N/M」与说明句（DialogDescription 改 sr-only）。
//
// 契约：POST /api/admin/orgs/:id/grants/apply-template、/api/admin/customers/:id/template、
//   /api/admin/permission-templates/:id/apply 与 /:id/batch-apply（dryRun 预览 + confirmed 写入）。
// 五态：模板加载骨架 / 无可用模板空态 / 预览与套用错误 / 提交中 / 成功关闭 + toast（由调用方回调）。
import { useEffect, useState } from "react";
import type * as React from "react";
import {
  ArrowLeftIcon,
  ArrowRightIcon,
  CheckIcon,
  RefreshCcwIcon,
  TriangleAlertIcon,
} from "lucide-react";

import { StatusBadge } from "@/components/blocks/status-badge";
import { Steps, type StepItem } from "@/components/blocks/steps";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import type {
  PermissionTemplate,
  TemplateApplyResponse,
  TemplateApplyResultItem,
} from "@/lib/api";
import { errorMessage } from "@/lib/errors";

export const MODE_LABEL: Record<"replace" | "append", string> = {
  append: "合并追加",
  replace: "整套替换",
};

export const SCOPE_LABEL: Record<PermissionTemplate["scope"], string> = {
  internal: "内部",
  external: "外部",
  both: "通用",
};

/** 三步套用流程的稳定 step id（三处入口共用；标题随对话框语义传入）。 */
export const TEMPLATE_APPLY_STEP = {
  select: "select",
  preview: "preview",
  confirm: "confirm",
} as const;

export type TemplateApplyStepId =
  (typeof TEMPLATE_APPLY_STEP)[keyof typeof TEMPLATE_APPLY_STEP];

/** 窄屏（<md）与指针粗触控的 44px 触控目标（与 Steps/官方控件同口径）。 */
export const TOUCH_TARGET = "max-md:h-11 pointer-coarse:h-11";

/** 三步定义构建器：step id 稳定，标题按各入口语义传入。 */
export function buildTemplateApplySteps(
  selectTitle: string,
  previewTitle: string,
  confirmTitle: string,
): readonly StepItem[] {
  return [
    { id: TEMPLATE_APPLY_STEP.select, title: selectTitle },
    { id: TEMPLATE_APPLY_STEP.preview, title: previewTitle },
    { id: TEMPLATE_APPLY_STEP.confirm, title: confirmTitle },
  ];
}

/** 已完成步回跳：仅允许跳到当前步之前（index < 当前步）；在途由调用方传 onStepChange=undefined 禁回跳。 */
export function completedTemplateApplyStep(
  steps: readonly StepItem[],
  current: string,
  targetId: string,
): TemplateApplyStepId | null {
  const currentIndex = steps.findIndex((item) => item.id === current);
  const targetIndex = steps.findIndex((item) => item.id === targetId);
  if (currentIndex < 0 || targetIndex < 0 || targetIndex >= currentIndex) return null;
  return steps[targetIndex]?.id as TemplateApplyStepId;
}

/** 套用流程 Steps 对话框壳（variant="dialog"）：三段标准布局（固定 header / 步骤区 / 固定 footer）。
 *  Steps 放在 DialogBody 内（scrollable=false、padded=false）：步骤条固定、步骤内容区（steps-content）
 *  自身为唯一滚动区，footer 走官方 DialogFooter 三段样式。 */
export function TemplateApplyStepsDialog({
  open,
  onOpenChange,
  pending = false,
  title,
  description,
  steps,
  current,
  onStepChange,
  ariaLabel,
  contentClassName = "sm:max-w-2xl",
  children,
  footer,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** 请求在途：禁止通过遮罩 / Esc / 关闭按钮关闭。 */
  pending?: boolean;
  title: React.ReactNode;
  /** 读屏描述（sr-only，不渲染可见说明句）。 */
  description: React.ReactNode;
  steps: readonly StepItem[];
  current: string;
  onStepChange?: (id: string) => void;
  ariaLabel: string;
  contentClassName?: string;
  children: React.ReactNode;
  footer: React.ReactNode;
}) {
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && pending) return;
        onOpenChange(next);
      }}
    >
      <DialogContent layout="split" className={contentClassName}>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription className="sr-only">{description}</DialogDescription>
        </DialogHeader>
        <DialogBody scrollable={false} padded={false} className="pt-2">
          <Steps
            steps={steps}
            current={current}
            /* 在途时步骤条不可回跳（已完成步触发器降级为非按钮标签）。 */
            onStepChange={onStepChange}
            ariaLabel={ariaLabel}
            variant="dialog"
            footer={
              <DialogFooter className="flex-row items-center justify-between gap-2 sm:justify-between">
                {footer}
              </DialogFooter>
            }
          >
            {children}
          </Steps>
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}

/** 套用差异列表（三处入口共用：added / removed / skipped / unchanged 徽章 + 逐项 slug + previewHash + 行内错误）。 */
export function TemplateApplyDiffList({ result }: { result: TemplateApplyResultItem }) {
  const added = result.added ?? [];
  const removed = result.removed ?? [];
  const skipped = result.skipped ?? [];
  const unchanged = result.unchanged ?? [];
  const rows: Array<{ key: string; sign: string; label: string; slug: string }> = [
    ...added.map((slug) => ({ key: `add-${slug}`, sign: "+", label: "新增", slug })),
    ...removed.map((slug) => ({ key: `rem-${slug}`, sign: "−", label: "回收", slug })),
    ...skipped.map((slug) => ({ key: `skip-${slug}`, sign: "⊘", label: "跳过", slug })),
    ...unchanged.map((slug) => ({ key: `keep-${slug}`, sign: "=", label: "不变", slug })),
  ];
  if (result.error && rows.length === 0) {
    return <FieldError>{result.error}</FieldError>;
  }
  return (
    <div className="flex flex-col gap-1">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <StatusBadge tone="success" label={`新增 ${added.length}`} />
        <StatusBadge tone="warning" label={`回收 ${removed.length}`} />
        <StatusBadge tone="neutral" label={`不变 ${unchanged.length}`} />
        {skipped.length > 0 ? <StatusBadge tone="danger" label={`跳过 ${skipped.length}`} /> : null}
        {result.applied === true ? <StatusBadge tone="success" label="已写入" /> : null}
      </div>
      {rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">与当前授权一致，没有变化。</p>
      ) : (
        <ul className="flex max-h-40 flex-col gap-1 overflow-y-auto rounded-md border p-2 text-sm">
          {rows.map((row) => (
            <li key={row.key} className="flex items-baseline gap-2">
              <span className="w-4 shrink-0 font-mono">{row.sign}</span>
              <span className="w-10 shrink-0 text-muted-foreground">{row.label}</span>
              <span className="min-w-0 flex-1 truncate font-mono">{row.slug}</span>
            </li>
          ))}
        </ul>
      )}
      {result.previewHash ? (
        <p className="text-sm text-muted-foreground">
          预览标识：<span className="font-mono break-all">{result.previewHash}</span>
        </p>
      ) : null}
      {result.error ? <FieldError>{result.error}</FieldError> : null}
    </div>
  );
}

/** 预览步骤加载骨架（dryRun 在途且尚无预览结果）。 */
export function TemplateApplyPreviewSkeleton() {
  return (
    <div className="flex flex-col gap-2" aria-busy="true">
      <Skeleton className="h-24 w-full rounded-lg" />
      <Skeleton className="h-16 w-full rounded-lg" />
    </div>
  );
}

/** 逐目标结果列表（预览步与确认步共用：目标标题 + 元信息 + 差异）。 */
export function TemplateApplyResultList({
  results,
  labelOf,
  metaOf,
}: {
  results: readonly TemplateApplyResultItem[];
  labelOf: (result: TemplateApplyResultItem) => React.ReactNode;
  metaOf?: (result: TemplateApplyResultItem) => React.ReactNode;
}) {
  return (
    <div className="flex flex-col gap-3">
      {results.map((result) => (
        <div
          key={`${result.targetType}:${result.targetId}`}
          className="flex flex-col gap-2 rounded-lg border p-3"
        >
          <div className="flex flex-wrap items-center gap-2 text-sm font-medium">
            <span>{labelOf(result)}</span>
            {metaOf ? <span className="text-muted-foreground">{metaOf(result)}</span> : null}
          </div>
          <TemplateApplyDiffList result={result} />
        </div>
      ))}
    </div>
  );
}

/** 预览/确认步骤标题行：标题 + 重新预览（stale 或预览失败后就地恢复）。 */
export function TemplateApplyPreviewHeading({
  title,
  onRepreview,
  disabled,
  pending = false,
}: {
  title: string;
  onRepreview: () => void;
  disabled: boolean;
  pending?: boolean;
}) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-2">
      <h3 className="text-sm font-semibold">{title}</h3>
      <Button
        type="button"
        variant="outline"
        size="sm"
        className={TOUCH_TARGET}
        disabled={disabled}
        onClick={onRepreview}
      >
        {pending ? (
          <Spinner data-icon="inline-start" />
        ) : (
          <RefreshCcwIcon data-icon="inline-start" />
        )}
        重新预览
      </Button>
    </div>
  );
}

/** 套用流程错误 Alert（标题随入口语义：套用失败 / 批量套用失败）。 */
export function TemplateApplyErrorAlert({ title, message }: { title: string; message: string }) {
  return (
    <Alert variant="destructive">
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription>{message}</AlertDescription>
    </Alert>
  );
}

/** 预览失效提示（确认时服务端重算差异不一致 409）。 */
export function TemplateApplyStaleAlert() {
  return (
    <Alert>
      <AlertTitle>授权已变化，需要重新预览</AlertTitle>
      <AlertDescription>
        确认时服务端重算的差异与预览不一致，请重新预览后再写入。
      </AlertDescription>
    </Alert>
  );
}

/** 上一步（ghost + 左箭头，窄屏 44px）。 */
export function TemplateApplyBackButton({
  onClick,
  disabled,
  children = "上一步",
}: {
  onClick: () => void;
  disabled?: boolean;
  children?: React.ReactNode;
}) {
  return (
    <Button
      type="button"
      variant="ghost"
      className={TOUCH_TARGET}
      onClick={onClick}
      disabled={disabled}
    >
      <ArrowLeftIcon data-icon="inline-start" />
      {children}
    </Button>
  );
}

/** 下一步（主按钮 + 右箭头，窄屏 44px）。 */
export function TemplateApplyNextButton({
  onClick,
  disabled,
  children,
}: {
  onClick: () => void;
  disabled?: boolean;
  children: React.ReactNode;
}) {
  return (
    <Button type="button" className={TOUCH_TARGET} onClick={onClick} disabled={disabled}>
      {children}
      <ArrowRightIcon data-icon="inline-end" />
    </Button>
  );
}

const APPLY_STEPS = buildTemplateApplySteps("选择模板与方式", "预览变更", "确认套用");

type ApplyInput = {
  templateId: string;
  mode: "replace" | "append";
  dryRun?: boolean;
  confirmed?: boolean;
  previewHash?: string;
};

export function TemplateApplyDialog({
  open,
  onOpenChange,
  targetLabel,
  templates,
  templatesLoading = false,
  templatesError = null,
  apply,
  onApplied,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  targetLabel: string;
  templates: PermissionTemplate[];
  templatesLoading?: boolean;
  templatesError?: string | null;
  apply: (input: ApplyInput) => Promise<TemplateApplyResponse>;
  onApplied: (response: TemplateApplyResponse) => void;
}) {
  const usable = templates.filter((template) => template.scope !== "internal");
  const [step, setStep] = useState<TemplateApplyStepId>(TEMPLATE_APPLY_STEP.select);
  const [templateId, setTemplateId] = useState("");
  const [mode, setMode] = useState<"replace" | "append">("append");
  const [preview, setPreview] = useState<TemplateApplyResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [pendingAction, setPendingAction] = useState<"preview" | "apply" | null>(null);
  const pending = pendingAction !== null;

  /* 每次打开重置向导（步骤回到 select、模板/方式/预览/错误清空）。 */
  useEffect(() => {
    if (!open) return;
    setStep(TEMPLATE_APPLY_STEP.select);
    setTemplateId("");
    setMode("append");
    setPreview(null);
    setError(null);
    setPendingAction(null);
  }, [open]);

  const resetPreview = () => {
    setPreview(null);
    setError(null);
  };

  const runPreview = async () => {
    if (!templateId) {
      setError("请选择模板");
      return;
    }
    if (pending) return;
    setError(null);
    setPendingAction("preview");
    try {
      const response = await apply({ templateId, mode, dryRun: true });
      setPreview(response);
      setStep(TEMPLATE_APPLY_STEP.preview);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setPendingAction(null);
    }
  };

  const runApply = async () => {
    if (!templateId || !preview || pending) return;
    const previewHash = preview.results.find((item) => item.previewHash)?.previewHash;
    setPendingAction("apply");
    setError(null);
    try {
      const response = await apply({
        templateId,
        mode,
        confirmed: true,
        previewHash,
      });
      onApplied(response);
    } catch (err) {
      /* 预览已失效（含 previewHash 不一致 409）：清掉旧预览并退回预览步，需重新预览后才能再确认。 */
      setError(errorMessage(err));
      setPreview(null);
      setStep(TEMPLATE_APPLY_STEP.preview);
    } finally {
      setPendingAction(null);
    }
  };

  /* Steps 只对已完成步触发回跳；在途时由 onStepChange=undefined 禁用回跳。 */
  const jumpToStep = (id: string) => {
    if (pending) return;
    const target = completedTemplateApplyStep(APPLY_STEPS, step, id);
    if (!target) return;
    setError(null);
    setStep(target);
  };

  const results = preview?.results ?? [];
  const hasBlockingError = results.some((item) => Boolean(item.error));
  const selectedTemplate = usable.find((template) => template.id === templateId) ?? null;
  const selectBlocked =
    pending || !templateId || templatesLoading || Boolean(templatesError) || usable.length === 0;
  const confirmBlocked = pending || !preview || hasBlockingError;

  let content: React.ReactNode;
  if (step === TEMPLATE_APPLY_STEP.select) {
    content = (
      <>
        {templatesLoading ? (
          <Skeleton className="h-24 w-full" />
        ) : templatesError ? (
          <Alert variant="destructive">
            <TriangleAlertIcon />
            <AlertTitle>模板暂时无法加载</AlertTitle>
            <AlertDescription>{templatesError}</AlertDescription>
          </Alert>
        ) : usable.length === 0 ? (
          <p className="text-sm text-muted-foreground">还没有可套用的外部/通用模板。</p>
        ) : (
          <div className="flex flex-col gap-3">
            <p className="text-sm text-muted-foreground">{targetLabel}</p>
            <Field>
              <FieldLabel htmlFor="template-apply-id">模板</FieldLabel>
              <Select
                value={templateId}
                onValueChange={(value) => {
                  setTemplateId(value ?? "");
                  resetPreview();
                }}
                items={usable.map((template) => ({
                  value: template.id,
                  label: `${template.name}（${SCOPE_LABEL[template.scope]}）`,
                }))}
              >
                <SelectTrigger id="template-apply-id" className="w-full" disabled={pending}>
                  <SelectValue placeholder="选择模板" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {usable.map((template) => (
                      <SelectItem key={template.id} value={template.id}>
                        {template.name}（{SCOPE_LABEL[template.scope]}）
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel>套用方式</FieldLabel>
              <Select
                value={mode}
                onValueChange={(value) => {
                  setMode(value === "replace" ? "replace" : "append");
                  resetPreview();
                }}
                items={[
                  { value: "append", label: MODE_LABEL.append },
                  { value: "replace", label: MODE_LABEL.replace },
                ]}
              >
                <SelectTrigger aria-label="套用方式" className="w-full" disabled={pending}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="append">{MODE_LABEL.append}</SelectItem>
                    <SelectItem value="replace">{MODE_LABEL.replace}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
          </div>
        )}
        {error ? <FieldError>{error}</FieldError> : null}
      </>
    );
  } else if (step === TEMPLATE_APPLY_STEP.preview) {
    content =
      pendingAction === "preview" && !preview ? (
        <TemplateApplyPreviewSkeleton />
      ) : (
        <>
          <TemplateApplyPreviewHeading
            title={preview ? `预览结果 · ${MODE_LABEL[preview.mode] ?? preview.mode}` : "预览变更"}
            onRepreview={() => void runPreview()}
            disabled={pending || !templateId}
            pending={pendingAction === "preview"}
          />
          <p className="text-sm text-muted-foreground">{targetLabel}</p>
          {error ? <FieldError>{error}</FieldError> : null}
          {preview ? (
            <div className="flex flex-col gap-3">
              {results.map((result) => (
                <div
                  key={`${result.targetType}-${result.targetId}`}
                  className="rounded-lg border p-3"
                >
                  <TemplateApplyDiffList result={result} />
                </div>
              ))}
            </div>
          ) : null}
        </>
      );
  } else {
    content = (
      <>
        <h3 className="text-sm font-semibold">
          确认套用「{selectedTemplate?.name ?? templateId}」
        </h3>
        <dl className="flex flex-col gap-1 text-sm">
          <div className="flex gap-2">
            <dt className="shrink-0 text-muted-foreground">目标</dt>
            <dd className="min-w-0">{targetLabel}</dd>
          </div>
          <div className="flex gap-2">
            <dt className="shrink-0 text-muted-foreground">模板</dt>
            <dd className="min-w-0">
              {selectedTemplate
                ? `${selectedTemplate.name}（${SCOPE_LABEL[selectedTemplate.scope]}）`
                : templateId}
            </dd>
          </div>
          <div className="flex gap-2">
            <dt className="shrink-0 text-muted-foreground">套用方式</dt>
            <dd className="min-w-0">{MODE_LABEL[mode]}</dd>
          </div>
        </dl>
        {preview ? (
          <div className="flex flex-col gap-3">
            {results.map((result) => (
              <div
                key={`${result.targetType}-${result.targetId}`}
                className="rounded-lg border p-3"
              >
                <TemplateApplyDiffList result={result} />
              </div>
            ))}
          </div>
        ) : null}
      </>
    );
  }

  let footer: React.ReactNode;
  if (step === TEMPLATE_APPLY_STEP.select) {
    footer = (
      <>
        <Button
          type="button"
          variant="outline"
          className={TOUCH_TARGET}
          disabled={pending}
          onClick={() => onOpenChange(false)}
        >
          取消
        </Button>
        <Button
          type="button"
          className={TOUCH_TARGET}
          disabled={selectBlocked}
          onClick={() => void runPreview()}
        >
          {pendingAction === "preview" ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <RefreshCcwIcon data-icon="inline-start" />
          )}
          预览变更
        </Button>
      </>
    );
  } else if (step === TEMPLATE_APPLY_STEP.preview) {
    footer = (
      <>
        <TemplateApplyBackButton
          disabled={pending}
          onClick={() => {
            setError(null);
            setStep(TEMPLATE_APPLY_STEP.select);
          }}
        />
        <TemplateApplyNextButton
          disabled={confirmBlocked}
          onClick={() => {
            setError(null);
            setStep(TEMPLATE_APPLY_STEP.confirm);
          }}
        >
          下一步：确认套用
        </TemplateApplyNextButton>
      </>
    );
  } else {
    footer = (
      <>
        <TemplateApplyBackButton
          disabled={pending}
          onClick={() => {
            setError(null);
            setStep(TEMPLATE_APPLY_STEP.preview);
          }}
        />
        <Button
          type="button"
          className={TOUCH_TARGET}
          disabled={confirmBlocked}
          onClick={() => void runApply()}
        >
          {pendingAction === "apply" ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <CheckIcon data-icon="inline-start" />
          )}
          确认套用
        </Button>
      </>
    );
  }

  return (
    <TemplateApplyStepsDialog
      open={open}
      onOpenChange={onOpenChange}
      pending={pending}
      title="套用权限模板"
      description={`分步套用权限模板到${targetLabel}：选择模板与方式，预览变更，确认套用。`}
      steps={APPLY_STEPS}
      current={step}
      onStepChange={pending ? undefined : jumpToStep}
      ariaLabel="套用权限模板步骤"
      contentClassName="sm:max-w-lg"
      footer={footer}
    >
      {content}
    </TemplateApplyStepsDialog>
  );
}
