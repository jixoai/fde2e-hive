// FDE2E Hive web —— Token API 应用模板弹窗（批量/单个主体：访客授权码或企业成员账号 + 逐主体填写参数）
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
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
import { TokenApiSubjectIcon } from "./token-api-subject";

export function TokenApiApplyDialog({
  open,
  onOpenChange,
  templates,
  codes,
  initialTemplateId = null,
  initialCodeIds = [],
  lockSelection = false,
  title,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  templates: TokenAPITemplate[];
  codes: TokenAPICode[];
  initialTemplateId?: string | null;
  initialCodeIds?: readonly string[];
  /** true＝单主体定向应用（成员卡片入口）：只展示唯一目标，不提供勾选列表。 */
  lockSelection?: boolean;
  /** 覆盖弹窗标题（如成员单对象入口用「应用模板」）。 */
  title?: string;
}) {
  const apply = useApplyTokenApiTemplate();
  const [templateId, setTemplateId] = useState("");
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [values, setValues] = useState<ApplyFormValues>({});
  const [attempted, setAttempted] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);

  const template = templates.find((item) => item.id === templateId) ?? null;
  const dialogTitle = title ?? (lockSelection ? "应用模板" : "批量应用模板");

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
  }, [open]);

  /** 打开时模板/主体列表可能尚未加载完：数据到达后补齐默认模板与初始值。 */
  useEffect(() => {
    if (!open || templateId) return;
    const preferred = templates.find((item) => item.id === initialTemplateId) ?? templates[0] ?? null;
    if (!preferred) return;
    setTemplateId(preferred.id);
    setValues(applyValuesForCodes(codes, selectedIds, preferred));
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
      // oxlint-disable-next-line unicorn/no-useless-fallback-in-spread -- 兼容旧版 TS 对可选索引展开的推断
      [codeId]: { ...(current[codeId] ?? {}), [key]: value },
    }));
  };

  const selectedCodes = codes.filter((code) => selectedIds.has(code.id));
  const pending = apply.isPending;
  const hasMembers = codes.some((code) => code.kind === "member");

  const submit = () => {
    setAttempted(true);
    setFormError(null);
    setServerError(null);
    if (!template) {
      setFormError("请先选择模板");
      return;
    }
    if (selectedCodes.length === 0) {
      setFormError(lockSelection ? "未找到目标成员" : "请至少选择一个授权码或成员账号");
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
          const count = result.count ?? items.length;
          const onlyMembers = selectedCodes.every((code) => code.kind === "member");
          const onlyGuests = selectedCodes.every((code) => code.kind !== "member");
          const noun = onlyMembers ? "成员账号" : onlyGuests ? "授权码" : "授权主体";
          toast.success(`已向 ${count} 个${noun}应用模板「${template.name}」`);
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
      {/* oxlint-disable-next-line agent-ui/no-raw-arbitrary-value -- 保留迁移前 max-h-[90vh] 高度上限（原与 w-[calc(100vw-2rem)] 同串被 computed-arbitrary 豁免；split 已内置宽度上限，不再带该串） */}
      <DialogContent layout="split" className="sm:max-w-2xl max-h-[90vh]">
        <DialogHeader>
          <DialogTitle>{dialogTitle}</DialogTitle>
          <DialogDescription>
            {lockSelection
              ? "选择模板并为该成员填写模板参数；所有参数字段填写完整后一次性应用。"
              : "选择授权码或成员账号并为每个主体填写模板参数；所有选中的主体填写完整后一次性应用。"}
          </DialogDescription>
        </DialogHeader>

        <DialogBody>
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

          {lockSelection ? (
            <div className="flex flex-col gap-2">
              <span className="text-sm font-medium">应用对象</span>
              {selectedCodes.length === 0 ? (
                <p className="text-sm text-muted-foreground">未找到目标成员。</p>
              ) : (
                selectedCodes.map((code) => (
                  <div
                    key={code.id}
                    className="flex items-center gap-2.5 rounded-lg border border-border px-2.5 py-2"
                  >
                    <TokenApiSubjectIcon subject={code} />
                    <span className="min-w-0 flex-1">
                      <span className="block text-sm font-medium break-words text-foreground">
                        {code.name}
                      </span>
                      <span className="block font-mono text-xs break-all text-muted-foreground">
                        {code.kind === "member" && code.member
                          ? `@${code.member.username}`
                          : code.codeMasked}
                      </span>
                    </span>
                  </div>
                ))
              )}
            </div>
          ) : (
            <div className="flex flex-col gap-2">
              <div className="flex items-center justify-between gap-2">
                <span className="text-sm font-medium">
                  {hasMembers ? "选择授权码或成员账号" : "选择授权码"}
                </span>
                <span className="text-xs text-muted-foreground tabular-nums">
                  已选 {selectedCodes.length} / {codes.length}
                </span>
              </div>
              {codes.length === 0 ? (
                <p className="text-sm text-muted-foreground">
                  还没有授权码或成员账号，请先生成授权码或启用成员账号。
                </p>
              ) : (
                <div className="flex max-h-48 flex-col gap-1 overflow-y-auto rounded-lg border border-border p-1.5">
                  {codes.map((code) => {
                    const member = code.kind === "member";
                    const secondary =
                      member && code.member ? `@${code.member.username}` : code.codeMasked;
                    return (
                      <Label
                        key={code.id}
                        className="flex cursor-pointer items-center gap-2.5 rounded-md px-1.5 py-1.5 font-normal hover:bg-muted/50"
                      >
                        <Checkbox
                          checked={selectedIds.has(code.id)}
                          onCheckedChange={(checked) => handleToggleCode(code.id, checked === true)}
                          aria-label={
                            member
                              ? `选择成员 ${code.name}`
                              : `选择授权码 ${code.name}`
                          }
                        />
                        <span className="min-w-0 flex-1">
                          <span className="flex flex-wrap items-center gap-1.5">
                            <span className="text-sm font-medium break-words text-foreground">
                              {code.name}
                            </span>
                            <span className="font-mono text-xs break-all text-muted-foreground">
                              {secondary}
                            </span>
                          </span>
                          <span className="block text-xs text-muted-foreground">
                            {code.template
                              ? `当前模板：${code.template.name} v${code.template.version}`
                              : "未应用模板"}
                          </span>
                        </span>
                      </Label>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {selectedCodes.length > 0 ? (
            <div className="flex flex-col gap-2">
              <span className="text-sm font-medium">模板参数</span>
              {template && template.params.length === 0 ? (
                <p className="text-sm text-muted-foreground">此模板没有可填写的参数。</p>
              ) : null}
              {template
                ? selectedCodes.map((code) => {
                    const headingId = `token-api-apply-code-${code.id}`;
                    const secondary =
                      code.kind === "member" && code.member
                        ? `@${code.member.username}`
                        : code.codeMasked;
                    return (
                      <Card key={code.id} size="sm">
                        <CardHeader className="gap-1">
                          <CardTitle id={headingId} className="flex flex-wrap items-center gap-1.5 text-sm">
                            <span className="break-words">{code.name}</span>
                            <code className="font-mono text-xs font-normal break-all text-muted-foreground">
                              {secondary}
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
                                  {param.description ? (
                                    <FieldDescription>{param.description}</FieldDescription>
                                  ) : null}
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
        </DialogBody>

        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => onOpenChange(false)}
            disabled={pending}
          >
            取消
          </Button>
          <Button
            type="button"
            className="max-md:h-11 pointer-coarse:h-11"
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
