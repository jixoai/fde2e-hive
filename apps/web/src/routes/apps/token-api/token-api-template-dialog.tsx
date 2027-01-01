// FDE2E Hive web —— Token API 配置模板新建/编辑弹窗（实时识别 {{param}} 占位符）
import { useEffect, useMemo, useState } from "react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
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
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import type { TokenAPITemplate } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

import { useCreateTokenApiTemplate, useUpdateTokenApiTemplate } from "./token-api-hooks";
import {
  buildTemplateParamsPayload,
  DEFAULT_TEMPLATE_BODY,
  defaultParamMeta,
  detectTemplateParamKeys,
  initialParamMeta,
  TEMPLATE_PRESETS,
  type TemplateParamMeta,
} from "./token-api-model";

type TemplateFormField = "name" | "description" | "body";

export function TokenApiTemplateDialog({
  open,
  template,
  onOpenChange,
}: {
  open: boolean;
  /** null＝新建；否则编辑该模板。 */
  template: TokenAPITemplate | null;
  onOpenChange: (open: boolean) => void;
}) {
  const editing = template !== null;
  const create = useCreateTokenApiTemplate();
  const update = useUpdateTokenApiTemplate();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [body, setBody] = useState(DEFAULT_TEMPLATE_BODY);
  const [presetId, setPresetId] = useState<string>("fde2e");
  const [meta, setMeta] = useState<Record<string, TemplateParamMeta>>({});
  const [errors, setErrors] = useState<Partial<Record<TemplateFormField, string>>>({});
  const [serverError, setServerError] = useState<string | null>(null);

  const detectedKeys = useMemo(() => detectTemplateParamKeys(body), [body]);

  useEffect(() => {
    if (!open) return;
    const initialBody = template ? template.body : DEFAULT_TEMPLATE_BODY;
    setName(template?.name ?? "");
    setDescription(template?.description ?? "");
    setBody(initialBody);
    setPresetId("fde2e");
    setMeta(initialParamMeta(detectTemplateParamKeys(initialBody), template?.params ?? []));
    setErrors({});
    setServerError(null);
  }, [open, template]);

  const pending = create.isPending || update.isPending;

  const metaFor = (key: string): TemplateParamMeta => meta[key] ?? defaultParamMeta(key);

  const updateMeta = (key: string, patch: Partial<TemplateParamMeta>) => {
    setMeta((current) => ({ ...current, [key]: { ...(current[key] ?? defaultParamMeta(key)), ...patch } }));
  };

  const submit = () => {
    const nextErrors: Partial<Record<TemplateFormField, string>> = {};
    const trimmedName = name.trim();
    if (trimmedName.length < 1 || trimmedName.length > 64) {
      nextErrors.name = "模板名称须为 1–64 个字符";
    }
    const trimmedBody = body.trim();
    if (trimmedBody.length === 0) {
      nextErrors.body = "模板内容不能为空";
    } else {
      try {
        const parsed: unknown = JSON.parse(trimmedBody);
        if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) {
          nextErrors.body = "模板内容必须是合法的 JSON 对象";
        }
      } catch {
        nextErrors.body = "模板内容不是合法 JSON";
      }
    }
    if (Object.keys(nextErrors).length > 0) {
      setErrors(nextErrors);
      setServerError(null);
      return;
    }
    setErrors({});
    setServerError(null);
    const params = buildTemplateParamsPayload(detectedKeys, meta);
    if (template) {
      update.mutate(
        {
          id: template.id,
          patch: {
            name: trimmedName,
            description: description.trim(),
            body: trimmedBody,
            params,
          },
        },
        {
          onSuccess: () => {
            toast.success(`已保存模板「${trimmedName}」`);
            onOpenChange(false);
          },
          onError: (error) => setServerError(errorMessage(error)),
        },
      );
      return;
    }
    create.mutate(
      {
        name: trimmedName,
        description: description.trim(),
        body: trimmedBody,
        params,
      },
      {
        onSuccess: () => {
          toast.success(`已创建模板「${trimmedName}」`);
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
          setErrors({});
          setServerError(null);
        }
        onOpenChange(next);
      }}
    >
      {/* oxlint-disable-next-line agent-ui/no-raw-arbitrary-value -- 保留迁移前 max-h-[90vh] 高度上限（原与 w-[calc(100vw-2rem)] 同串被 computed-arbitrary 豁免；split 已内置宽度上限，不再带该串） */}
      <DialogContent layout="split" className="sm:max-w-2xl max-h-[90vh]">
        <DialogHeader>
          <DialogTitle>{editing ? "编辑模板" : "新建模板"}</DialogTitle>
          <DialogDescription>
            {editing
              ? "保存后模板版本号递增，并推送到已应用该模板的授权码。"
              : "填写模板 JSON 内容（client 为客户端内核配置，server 为服务端用量查询的 Magpie 地址与 Web Key），使用 {{参数名}} 占位符声明每个授权码需要填写的字段。"}
          </DialogDescription>
        </DialogHeader>

        <form
          className="flex min-h-0 min-w-0 flex-1 flex-col"
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            submit();
          }}
        >
        <DialogBody>
        {serverError ? (
          <Alert variant="destructive">
            <AlertTitle>{editing ? "保存失败" : "创建失败"}</AlertTitle>
            <AlertDescription>{serverError}</AlertDescription>
          </Alert>
        ) : null}
          <div className="grid gap-3 sm:grid-cols-2">
            <Field data-invalid={errors.name ? true : undefined}>
              <FieldLabel htmlFor="token-api-template-name">名称</FieldLabel>
              <Input
                id="token-api-template-name"
                value={name}
                maxLength={64}
                placeholder="例如：FDE2E 默认线路"
                aria-invalid={errors.name ? true : undefined}
                onChange={(event) => setName(event.target.value)}
              />
              {errors.name ? (
                <FieldError>{errors.name}</FieldError>
              ) : (
                <FieldDescription>1–64 个字符。</FieldDescription>
              )}
            </Field>

            <Field data-invalid={errors.description ? true : undefined}>
              <FieldLabel htmlFor="token-api-template-description">描述</FieldLabel>
              <Input
                id="token-api-template-description"
                value={description}
                maxLength={500}
                placeholder="可选：说明模板用途"
                aria-invalid={errors.description ? true : undefined}
                onChange={(event) => setDescription(event.target.value)}
              />
              {errors.description ? <FieldError>{errors.description}</FieldError> : null}
            </Field>
          </div>

          {!editing ? (
            <Field>
              <FieldLabel>模板预设</FieldLabel>
              <div className="flex flex-wrap gap-2" role="group" aria-label="模板预设">
                {TEMPLATE_PRESETS.map((preset) => {
                  const active = presetId === preset.id;
                  return (
                    <Button
                      key={preset.id}
                      type="button"
                      size="sm"
                      variant={active ? "default" : "outline"}
                      aria-pressed={active}
                      title={preset.description}
                      onClick={() => {
                        setPresetId(preset.id);
                        setBody(preset.body);
                        setMeta(initialParamMeta(detectTemplateParamKeys(preset.body)));
                      }}
                    >
                      {preset.name}
                    </Button>
                  );
                })}
              </div>
              <FieldDescription>
                {TEMPLATE_PRESETS.find((preset) => preset.id === presetId)?.description ?? "选择预填的线路模板，仍可继续编辑 JSON。"}
              </FieldDescription>
            </Field>
          ) : null}

          <Field data-invalid={errors.body ? true : undefined}>
            <FieldLabel htmlFor="token-api-template-body">模板内容（JSON）</FieldLabel>
            <Textarea
              id="token-api-template-body"
              rows={10}
              className="font-mono"
              spellCheck={false}
              value={body}
              aria-invalid={errors.body ? true : undefined}
              onChange={(event) => setBody(event.target.value)}
            />
            {errors.body ? (
              <FieldError>{errors.body}</FieldError>
            ) : (
              <FieldDescription>必须是 JSON 对象，包含 client（含非空 routes 数组）与 server（url 与 apiKey，可选 webKey）两段。</FieldDescription>
            )}
          </Field>

          <div className="flex flex-col gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-sm font-medium">识别到的参数</span>
              <Badge variant="outline" className="font-mono font-normal tabular-nums">
                {detectedKeys.length}
              </Badge>
            </div>
            {detectedKeys.length === 0 ? (
              <p className="text-sm text-muted-foreground">
                在模板内容中使用 {"{{参数名}}"} 占位符可声明需要填写的参数。
              </p>
            ) : (
              <div className="flex flex-col gap-2">
                {detectedKeys.map((key) => {
                  const item = metaFor(key);
                  const labelId = `token-api-param-label-${key}`;
                  const placeholderId = `token-api-param-placeholder-${key}`;
                  const secretId = `token-api-param-secret-${key}`;
                  return (
                    <div
                      key={key}
                      data-param-key={key}
                      className="flex flex-col gap-2 rounded-lg border border-border p-2.5"
                    >
                      <div className="flex items-center gap-2">
                        <code className="font-mono text-xs text-foreground">{`{{${key}}}`}</code>
                        {item.secret ? (
                          <Badge variant="outline" className="font-normal">
                            敏感
                          </Badge>
                        ) : null}
                      </div>
                      <div className="grid gap-2 sm:grid-cols-2">
                        <Field>
                          <FieldLabel htmlFor={labelId}>{key} 展示名</FieldLabel>
                          <Input
                            id={labelId}
                            value={item.label}
                            maxLength={64}
                            placeholder={key}
                            aria-label={`${key} 展示名`}
                            onChange={(event) => updateMeta(key, { label: event.target.value })}
                          />
                        </Field>
                        <Field>
                          <FieldLabel htmlFor={placeholderId}>{key} 输入提示</FieldLabel>
                          <Input
                            id={placeholderId}
                            value={item.placeholder}
                            maxLength={120}
                            placeholder="可选"
                            aria-label={`${key} 输入提示`}
                            onChange={(event) =>
                              updateMeta(key, { placeholder: event.target.value })
                            }
                          />
                        </Field>
                      </div>
                      <div className="flex items-center justify-between gap-2">
                        <label
                          htmlFor={secretId}
                          className="text-sm font-medium text-foreground"
                        >
                          敏感字段（密文存储、掩码展示）
                        </label>
                        <Switch
                          id={secretId}
                          checked={item.secret}
                          aria-label={`${key} 敏感字段`}
                          onCheckedChange={(checked) => updateMeta(key, { secret: checked })}
                        />
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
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
            <Button type="submit" className="max-md:h-11 pointer-coarse:h-11" disabled={pending}>
              {pending ? <Spinner data-icon="inline-start" /> : null}
              {editing ? "保存模板" : "创建模板"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
