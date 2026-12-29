// FDE2E Hive web —— 权限模板套用对话框（管理端组织 / 客户共用）
//
// 流程：选模板与方式 → 预览差异（dryRun）→ 确认写入（confirmed；支持 previewHash 的目标带上）。
// 契约：POST /api/admin/orgs/:id/grants/apply-template 与 /api/admin/customers/:id/template。
// 五态：模板加载骨架 / 无可用模板空态 / 预览失败错误 / 成功关闭 + toast（由调用方回调）。
import { useEffect, useState } from "react";
import { CheckIcon, RefreshCcwIcon, TriangleAlertIcon } from "lucide-react";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Dialog,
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
import type { PermissionTemplate, TemplateApplyResponse, TemplateApplyResultItem } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

const MODE_LABEL: Record<"replace" | "append", string> = {
  append: "合并追加",
  replace: "整套替换",
};

const SCOPE_LABEL: Record<PermissionTemplate["scope"], string> = {
  internal: "内部",
  external: "外部",
  both: "通用",
};

type ApplyInput = {
  templateId: string;
  mode: "replace" | "append";
  dryRun?: boolean;
  confirmed?: boolean;
  previewHash?: string;
};

function DiffList({ result }: { result: TemplateApplyResultItem }) {
  const added = result.added ?? [];
  const removed = result.removed ?? [];
  const unchanged = result.unchanged ?? [];
  const skipped = result.skipped ?? [];
  if (result.error) {
    return <p className="text-sm text-destructive">{result.error}</p>;
  }
  if (added.length + removed.length + unchanged.length + skipped.length === 0) {
    return <p className="text-sm text-muted-foreground">没有变化。</p>;
  }
  return (
    <dl className="flex flex-col gap-1 text-sm">
      {added.length > 0 ? (
        <div className="flex gap-2">
          <dt className="shrink-0 text-muted-foreground">新增</dt>
          <dd className="min-w-0 font-mono break-words">{added.join("、")}</dd>
        </div>
      ) : null}
      {removed.length > 0 ? (
        <div className="flex gap-2">
          <dt className="shrink-0 text-muted-foreground">回收</dt>
          <dd className="min-w-0 font-mono break-words">{removed.join("、")}</dd>
        </div>
      ) : null}
      {skipped.length > 0 ? (
        <div className="flex gap-2">
          <dt className="shrink-0 text-muted-foreground">跳过</dt>
          <dd className="min-w-0 font-mono break-words">{skipped.join("、")}</dd>
        </div>
      ) : null}
      {unchanged.length > 0 ? (
        <div className="flex gap-2">
          <dt className="shrink-0 text-muted-foreground">不变</dt>
          <dd className="min-w-0 font-mono break-words">{unchanged.join("、")}</dd>
        </div>
      ) : null}
    </dl>
  );
}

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
  const [templateId, setTemplateId] = useState("");
  const [mode, setMode] = useState<"replace" | "append">("append");
  const [preview, setPreview] = useState<TemplateApplyResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState(false);

  useEffect(() => {
    if (!open) return;
    setTemplateId("");
    setMode("append");
    setPreview(null);
    setError(null);
    setPending(false);
  }, [open]);

  const runPreview = async () => {
    if (!templateId) {
      setError("请选择模板");
      return;
    }
    setPending(true);
    setError(null);
    try {
      const response = await apply({ templateId, mode, dryRun: true });
      setPreview(response);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setPending(false);
    }
  };

  const runApply = async () => {
    if (!templateId || !preview) return;
    const previewHash = preview.results.find((item) => item.previewHash)?.previewHash;
    setPending(true);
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
      setError(errorMessage(err));
      setPreview(null);
    } finally {
      setPending(false);
    }
  };

  const results = preview?.results ?? [];
  const hasBlockingError = results.some((item) => Boolean(item.error));

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && pending) return;
        onOpenChange(next);
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>套用权限模板</DialogTitle>
          <DialogDescription>{targetLabel}；先预览变更，确认后写入。</DialogDescription>
        </DialogHeader>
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
            <Field>
              <FieldLabel htmlFor="template-apply-id">模板</FieldLabel>
              <Select
                value={templateId}
                onValueChange={(value) => {
                  setTemplateId(value ?? "");
                  setPreview(null);
                }}
                items={usable.map((template) => ({
                  value: template.id,
                  label: `${template.name}（${SCOPE_LABEL[template.scope]}）`,
                }))}
              >
                <SelectTrigger id="template-apply-id" className="w-full">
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
                  setPreview(null);
                }}
                items={[
                  { value: "append", label: MODE_LABEL.append },
                  { value: "replace", label: MODE_LABEL.replace },
                ]}
              >
                <SelectTrigger aria-label="套用方式" className="w-full">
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
            <Button
              type="button"
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              disabled={pending || !templateId}
              onClick={() => void runPreview()}
            >
              <RefreshCcwIcon data-icon="inline-start" />
              {pending ? "预览中…" : "预览变更"}
            </Button>
            {preview ? (
              <div className="flex flex-col gap-2 rounded-lg border p-3">
                <p className="text-sm font-medium">
                  {preview.preview ? "预览结果" : "已写入"} · {MODE_LABEL[preview.mode] ?? preview.mode}
                </p>
                {results.map((result) => (
                  <DiffList key={`${result.targetType}-${result.targetId}`} result={result} />
                ))}
              </div>
            ) : null}
          </div>
        )}
        {error ? <FieldError>{error}</FieldError> : null}
        <DialogFooter>
          <Button
            variant="outline"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => onOpenChange(false)}
          >
            取消
          </Button>
          <Button
            className="max-md:h-11 pointer-coarse:h-11"
            disabled={pending || !preview || hasBlockingError}
            onClick={() => void runApply()}
          >
            <CheckIcon data-icon="inline-start" />
            {pending ? "写入中…" : "确认套用"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
