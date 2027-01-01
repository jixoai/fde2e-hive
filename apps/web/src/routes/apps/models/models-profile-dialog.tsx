// FDE2E Hive web —— 模型配置档新建/编辑弹窗（V1 快速表单：带视觉文本模型 + 可选图片/视频/语音）
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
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
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import type { ModelsProfile } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

import {
  buildModelsProfilePayload,
  MODELS_SECRET_MASK,
  modelsFormValuesFromProfile,
  emptyModelsFormValues,
  ROUTE_ROLES,
  type ModelFormField,
  type ModelsFormValues,
} from "./models-config";
import { useCreateModelsProfile, useUpdateModelsProfile } from "./models-hooks";

export function ModelsProfileDialog({
  open,
  profile,
  onOpenChange,
}: {
  open: boolean;
  /** null＝新建；否则编辑该配置档。 */
  profile: ModelsProfile | null;
  onOpenChange: (open: boolean) => void;
}) {
  const editing = profile !== null;
  const create = useCreateModelsProfile();
  const update = useUpdateModelsProfile();
  const [values, setValues] = useState<ModelsFormValues>(() => emptyModelsFormValues());
  const [errors, setErrors] = useState<Partial<Record<ModelFormField, string>>>({});
  const [serverError, setServerError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setValues(modelsFormValuesFromProfile(profile));
    setErrors({});
    setServerError(null);
  }, [open, profile]);

  const pending = create.isPending || update.isPending;

  const setField = <K extends ModelFormField>(field: K, value: ModelsFormValues[K]) => {
    setValues((current) => ({ ...current, [field]: value }));
  };

  const submit = () => {
    const parsed = buildModelsProfilePayload(values, profile);
    if (!parsed.ok) {
      setErrors(parsed.errors);
      setServerError(null);
      return;
    }
    setErrors({});
    setServerError(null);
    const payload = {
      name: parsed.name,
      description: parsed.description,
      config: parsed.config,
    };
    if (profile) {
      update.mutate(
        { id: profile.id, patch: payload },
        {
          onSuccess: () => {
            toast.success(`已保存配置档「${parsed.name}」`);
            onOpenChange(false);
          },
          onError: (error) => setServerError(errorMessage(error)),
        },
      );
    } else {
      create.mutate(payload, {
        onSuccess: () => {
          toast.success(`已创建配置档「${parsed.name}」`);
          onOpenChange(false);
        },
        onError: (error) => setServerError(errorMessage(error)),
      });
    }
  };

  const modelField = (
    field: ModelFormField,
    label: string,
    placeholder: string,
    hint: string,
  ) => (
    <Field data-invalid={errors[field] ? true : undefined}>
      <FieldLabel htmlFor={`models-profile-${field}`}>{label}</FieldLabel>
      <Textarea
        id={`models-profile-${field}`}
        rows={2}
        className="font-mono"
        spellCheck={false}
        value={values[field] as string}
        placeholder={placeholder}
        aria-invalid={errors[field] ? true : undefined}
        onChange={(event) => setField(field, event.target.value as never)}
      />
      {errors[field] ? <FieldError>{errors[field]}</FieldError> : <FieldDescription>{hint}</FieldDescription>}
    </Field>
  );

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
      <DialogContent layout="split" className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{editing ? "编辑模型配置档" : "新建模型配置档"}</DialogTitle>
          <DialogDescription>
            {editing
              ? "修改供应商端点、凭据或模型组合；当前使用该配置档的设备（activeProfileId 指向它）下次同步生效。"
              : "V1 建议只配置带视觉的文本模型，由应用侧用它经 skills 模拟图片/视频生成；图片/视频/语音模型可选填。"}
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
          <div className="grid min-w-0 gap-3 sm:grid-cols-2">
            <Field data-invalid={errors.name ? true : undefined}>
              <FieldLabel htmlFor="models-profile-name">名称</FieldLabel>
              <Input
                id="models-profile-name"
                value={values.name}
                maxLength={64}
                placeholder="例如：V1 视觉文本模型"
                aria-invalid={errors.name ? true : undefined}
                onChange={(event) => setField("name", event.target.value)}
              />
              {errors.name ? (
                <FieldError>{errors.name}</FieldError>
              ) : (
                <FieldDescription>1–64 个字符，用于在配置档与设备列表中辨识。</FieldDescription>
              )}
            </Field>

            <Field data-invalid={errors.description ? true : undefined}>
              <FieldLabel htmlFor="models-profile-description">描述</FieldLabel>
              <Input
                id="models-profile-description"
                value={values.description}
                maxLength={500}
                placeholder="可选：说明这组模型组合的用途"
                aria-invalid={errors.description ? true : undefined}
                onChange={(event) => setField("description", event.target.value)}
              />
              {errors.description ? <FieldError>{errors.description}</FieldError> : null}
            </Field>
          </div>

          <div className="grid min-w-0 gap-3 sm:grid-cols-2">
            <Field data-invalid={errors.providerId ? true : undefined}>
              <FieldLabel htmlFor="models-profile-provider-id">供应商 ID</FieldLabel>
              <Input
                id="models-profile-provider-id"
                value={values.providerId}
                maxLength={64}
                placeholder="例如 a6api"
                aria-invalid={errors.providerId ? true : undefined}
                onChange={(event) => setField("providerId", event.target.value)}
              />
              {errors.providerId ? (
                <FieldError>{errors.providerId}</FieldError>
              ) : (
                <FieldDescription>小写标识，字母数字 . _ -；路由值形如 a6api/模型ID。</FieldDescription>
              )}
            </Field>

            <Field>
              <FieldLabel htmlFor="models-profile-provider-name">供应商名称</FieldLabel>
              <Input
                id="models-profile-provider-name"
                value={values.providerName}
                maxLength={64}
                placeholder="例如 A6API（可选）"
                onChange={(event) => setField("providerName", event.target.value)}
              />
            </Field>
          </div>

          <div className="grid min-w-0 gap-3 sm:grid-cols-2">
            <Field data-invalid={errors.baseUrl ? true : undefined}>
              <FieldLabel htmlFor="models-profile-base-url">Base URL</FieldLabel>
              <Input
                id="models-profile-base-url"
                value={values.baseUrl}
                placeholder="https://api.a6api.com/v1"
                aria-invalid={errors.baseUrl ? true : undefined}
                onChange={(event) => setField("baseUrl", event.target.value)}
              />
              {errors.baseUrl ? (
                <FieldError>{errors.baseUrl}</FieldError>
              ) : (
                <FieldDescription>各已声明模型类型的 wire 共用此端点。</FieldDescription>
              )}
            </Field>

            <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)] gap-2">
              <Field data-invalid={errors.credentialName ? true : undefined}>
                <FieldLabel htmlFor="models-profile-credential-name">凭据名</FieldLabel>
                <Input
                  id="models-profile-credential-name"
                  value={values.credentialName}
                  maxLength={64}
                  placeholder="API_KEY"
                  aria-invalid={errors.credentialName ? true : undefined}
                  onChange={(event) => setField("credentialName", event.target.value)}
                />
                {errors.credentialName ? <FieldError>{errors.credentialName}</FieldError> : null}
              </Field>

              <Field data-invalid={errors.credentialValue ? true : undefined}>
                <FieldLabel htmlFor="models-profile-credential-value">API Key</FieldLabel>
                <Input
                  id="models-profile-credential-value"
                  type="password"
                  autoComplete="off"
                  value={values.credentialValue}
                  placeholder={editing ? "保持掩码＝不修改" : "sk-..."}
                  aria-invalid={errors.credentialValue ? true : undefined}
                  onChange={(event) => setField("credentialValue", event.target.value)}
                />
                {errors.credentialValue ? (
                  <FieldError>{errors.credentialValue}</FieldError>
                ) : (
                  <FieldDescription>
                    已有 key 显示为 {MODELS_SECRET_MASK}：保持或留空＝不改，填新值＝覆盖；仅加密存储于服务端，只有设备同步快照给明文。
                  </FieldDescription>
                )}
              </Field>
            </div>
          </div>

          <div className="grid min-w-0 gap-3 sm:grid-cols-2">
            {modelField(
              "textModels",
              "文本模型（每行一个 ID）",
              "deepseek-v4.1-flash",
              "V1 必填：带视觉的文本模型。",
            )}
            <div className="flex min-w-0 flex-col gap-3">
              <Field orientation="horizontal">
                <Checkbox
                  id="models-profile-vision"
                  checked={values.vision}
                  onCheckedChange={(checked) => setField("vision", checked === true)}
                />
                <div className="flex min-w-0 flex-col gap-1">
                  <FieldLabel htmlFor="models-profile-vision">文本模型支持视觉输入</FieldLabel>
                  <FieldDescription>
                    勾选后 capabilities.input 含 image，并自动填入 text / vision 路由。
                  </FieldDescription>
                </div>
              </Field>
              {modelField(
                "imageModels",
                "图片模型（可选，每行一个）",
                "gpt-image-2",
                "留空时由视觉文本模型经 skills 模拟。",
              )}
            </div>
          </div>

          <div className="grid min-w-0 gap-3 sm:grid-cols-3">
            {modelField("videoModels", "视频模型（可选）", "MiniMax-H3-Max", "留空不建路由。")}
            {modelField("ttsModels", "语音合成（可选）", "tts-1", "对应 tts 路由。")}
            {modelField("asrModels", "语音识别（可选）", "whisper-1", "对应 asr 路由。")}
          </div>

          <div className="grid min-w-0 gap-3 sm:grid-cols-2">
            {ROUTE_ROLES.map(({ key, label }) => {
              const field = `route_${key}` as ModelFormField;
              return (
                <Field key={key} data-invalid={errors[field] ? true : undefined}>
                  <FieldLabel htmlFor={`models-profile-route-${key}`}>能力路由 · {label}</FieldLabel>
                  <Input
                    id={`models-profile-route-${key}`}
                    className="font-mono"
                    value={values[field] as string}
                    placeholder={
                      key === "text" || key === "vision"
                        ? `${values.providerId || "a6api"}/${values.textModels.split(/\r?\n/)[0]?.trim() || "model-id"}`
                        : "留空＝按模型自动填充"
                    }
                    aria-invalid={errors[field] ? true : undefined}
                    onChange={(event) => setField(field, event.target.value as never)}
                  />
                  {errors[field] ? <FieldError>{errors[field]}</FieldError> : null}
                </Field>
              );
            })}
          </div>

          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" className="max-md:h-11 pointer-coarse:h-11" onClick={() => onOpenChange(false)} disabled={pending}>
              取消
            </Button>
            <Button type="submit" className="max-md:h-11 pointer-coarse:h-11" disabled={pending}>
              {pending ? <Spinner data-icon="inline-start" /> : null}
              {editing ? "保存配置档" : "创建配置档"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
