// FDE2E Hive web —— Token API 批量应用模板弹窗（多选授权码 + 逐授权码填写参数）
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import type { TokenAPICode, TokenAPITemplate } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

import { useApplyTokenApiTemplate } from "./token-api-hooks";
import {
  applyInputPlaceholder,
  applyValuesForCodes,
  initialApplyValues,
  type ApplyFormValues,
} from "./token-api-model";

export function TokenApiApplyDialog({
  open,
  onOpenChange,
  templates,
  codes,
  initialTemplateId = null,
  initialCodeIds = [],
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  templates: TokenAPITemplate[];
  codes: TokenAPICode[];
  initialTemplateId?: string | null;
  initialCodeIds?: readonly string[];
}) {
  const apply = useApplyTokenApiTemplate();
  const [templateId, setTemplateId] = useState("");
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [values, setValues] = useState<ApplyFormValues>({});
  const [attempted, setAttempted] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);

  const template = templates.find((item) => item.id === templateId) ?? null;

  useEffect(() => {
    if (!open) return;
    const preferred = templates.find((item) => item.id === initialTemplateId) ?? templates[0] ?? null;
    const ids = new Set(initialCodeIds);
    setTemplateId(preferred?.id ?? "");
    setSelectedIds(ids);
    setValues(preferred ? applyValuesForCodes(codes, ids, preferred) : {});
    setAttempted(false);
    setFormError(null);
    setServerError(null);
    // 仅在弹窗打开时按初始值初始化一次；弹窗打开期间列表刷新不重置已填内容。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  /** 打开时模板/授权码列表可能尚未加载完：数据到达后补齐默认模板与初始值。 */
  useEffect(() => {
    if (!open || templateId) return;
    const preferred = templates.find((item) => item.id === initialTemplateId) ?? templates[0] ?? null;
    if (!preferred) return;
    setTemplateId(preferred.id);
    setValues(applyValuesForCodes(codes, selectedIds, preferred));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, templateId, templates, codes]);

  const handleTemplateChange = (nextId: string) => {
    const next = templates.find((item) => item.id === nextId) ?? null;
    setTemplateId(nextId);
    setValues(next ? applyValuesForCodes(codes, selectedIds, next) : {});
    setAttempted(false);
    setFormError(null);
    setServerError(null);
  };

  const handleToggleCode = (codeId: string, checked: boolean) => {
    const nextIds = new Set(selectedIds);
    if (checked) nextIds.add(codeId);
    else nextIds.delete(codeId);
    setSelectedIds(nextIds);
    setValues((current) => {
      if (!checked) {
        const next = { ...current };
        delete next[codeId];
        return next;
      }
      const code = codes.find((item) => item.id === codeId);
      if (!code || !template) return current;
      return { ...current, [codeId]: initialApplyValues(code, template) };
    });
    setAttempted(false);
    setFormError(null);
    setServerError(null);
  };

  const setParamValue = (codeId: string, key: string, value: string) => {
    setValues((current) => ({
      ...current,
      [codeId]: { ...(current[codeId] ?? {}), [key]: value },
    }));
  };

  const selectedCodes = codes.filter((code) => selectedIds.has(code.id));
  const pending = apply.isPending;

  const submit = () => {
    setAttempted(true);
    setFormError(null);
    setServerError(null);
    if (!template) {
      setFormError("请先选择模板");
      return;
    }
    if (selectedCodes.length === 0) {
      setFormError("请至少选择一个授权码");
      return;
    }
    const items = selectedCodes.map((code) => {
      const params: Record<string, string> = {};
      for (const param of template.params) {
        params[param.key] = (values[code.id]?.[param.key] ?? "").trim();
      }
      return { codeId: code.id, params };
    });
    apply.mutate(
      { templateId: template.id, payload: { items } },
      {
        onSuccess: (result) => {
          toast.success(`已向 ${result.count} 个授权码应用模板「${template.name}」`);
          onOpenChange(false);
        },
        onError: (error) => setServerError(errorMessage(error)),
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          setAttempted(false);
          setFormError(null);
          setServerError(null);
        }
        onOpenChange(next);
      }}
    >
      <DialogContent className="max-h-[90vh] w-[calc(100vw-2rem)] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>批量应用模板</DialogTitle>
          <DialogDescription>
            选择授权码并为每个授权码填写模板参数；所有选中的授权码必须填写完整后才会一次性应用。
          </DialogDescription>
        </DialogHeader>

        {serverError ? (
          <Alert variant="destructive">
            <AlertTitle>应用失败</AlertTitle>
            <AlertDescription>{serverError}</AlertDescription>
          </Alert>
        ) : null}
        {formError ? (
          <Alert variant="destructive">
            <AlertTitle>无法应用</AlertTitle>
            <AlertDescription>{formError}</AlertDescription>
          </Alert>
        ) : null}

        <div className="flex flex-col gap-3">
          <Field>
            <FieldLabel htmlFor="token-api-apply-template">模板</FieldLabel>
            {templates.length === 0 ? (
              <p className="text-sm text-muted-foreground">还没有可用的配置模板。</p>
            ) : (
              <Select
                value={templateId || null}
                onValueChange={(value) => {
                  if (typeof value === "string") handleTemplateChange(value);
                }}
                items={templates.map((item) => ({
                  label: `${item.name} v${item.version}`,
                  value: item.id,
                }))}
              >
                <SelectTrigger id="token-api-apply-template" className="w-full">
                  <SelectValue placeholder="选择模板" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {templates.map((item) => (
                      <SelectItem key={item.id} value={item.id}>
                        {item.name} v{item.version}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            )}
          </Field>

          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-sm font-medium">选择授权码</span>
              <span className="text-xs text-muted-foreground tabular-nums">
                已选 {selectedCodes.length} / {codes.length}
              </span>
            </div>
            {codes.length === 0 ? (
              <p className="text-sm text-muted-foreground">还没有授权码，请先生成授权码。</p>
            ) : (
              <div className="flex max-h-48 flex-col gap-1 overflow-y-auto rounded-lg border border-border p-1.5">
                {codes.map((code) => (
                  <Label
                    key={code.id}
                    className="flex cursor-pointer items-center gap-2.5 rounded-md px-1.5 py-1.5 font-normal hover:bg-muted/50"
                  >
                    <Checkbox
                      checked={selectedIds.has(code.id)}
                      onCheckedChange={(checked) => handleToggleCode(code.id, checked === true)}
                      aria-label={`选择授权码 ${code.name}`}
                    />
                    <span className="min-w-0 flex-1">
                      <span className="flex flex-wrap items-center gap-1.5">
                        <span className="text-sm font-medium text-foreground">{code.name}</span>
                        <span className="font-mono text-xs text-muted-foreground">
                          {code.codeMasked}
                        </span>
                      </span>
                      <span className="block text-xs text-muted-foreground">
                        {code.template
                          ? `当前模板：${code.template.name} v${code.template.version}`
                          : "未应用模板"}
                      </span>
                    </span>
                  </Label>
                ))}
              </div>
            )}
          </div>

          {selectedCodes.length > 0 ? (
            <div className="flex flex-col gap-2">
              <span className="text-sm font-medium">模板参数</span>
              {template && template.params.length === 0 ? (
                <p className="text-sm text-muted-foreground">此模板没有可填写的参数。</p>
              ) : null}
              {template
                ? selectedCodes.map((code) => {
                    const headingId = `token-api-apply-code-${code.id}`;
                    return (
                      <Card key={code.id} size="sm">
                        <CardHeader className="gap-1">
                          <CardTitle id={headingId} className="flex flex-wrap items-center gap-1.5 text-sm">
                            <span>{code.name}</span>
                            <code className="font-mono text-xs font-normal text-muted-foreground">
                              {code.codeMasked}
                            </code>
                          </CardTitle>
                        </CardHeader>
                        <CardContent className="flex flex-col gap-2">
                          {template.params.length === 0 ? (
                            <p className="text-sm text-muted-foreground">无需填写参数</p>
                          ) : (
                            template.params.map((param) => {
                              const inputId = `token-api-apply-${code.id}-${param.key}`;
                              const value = values[code.id]?.[param.key] ?? "";
                              const missing = attempted && value.trim().length === 0;
                              const label = param.label || param.key;
                              return (
                                <Field
                                  key={param.key}
                                  data-invalid={missing ? true : undefined}
                                >
                                  <FieldLabel htmlFor={inputId}>{label}</FieldLabel>
                                  <Input
                                    id={inputId}
                                    type={param.secret ? "password" : "text"}
                                    value={value}
                                    placeholder={applyInputPlaceholder(code, param)}
                                    autoComplete="off"
                                    aria-invalid={missing ? true : undefined}
                                    onChange={(event) =>
                                      setParamValue(code.id, param.key, event.target.value)
                                    }
                                  />
                                  {missing ? (
                                    <FieldError>请填写{label}</FieldError>
                                  ) : null}
                                </Field>
                              );
                            })
                          )}
                        </CardContent>
                      </Card>
                    );
                  })
                : null}
            </div>
          ) : null}
        </div>

        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            onClick={() => onOpenChange(false)}
            disabled={pending}
          >
            取消
          </Button>
          <Button
            type="button"
            onClick={submit}
            disabled={pending || templates.length === 0 || codes.length === 0}
          >
            {pending ? <Spinner data-icon="inline-start" /> : null}
            应用模板
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
