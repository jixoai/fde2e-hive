// FDE2E Hive web —— Dive 配置档新建/编辑弹窗
import { useEffect, useState } from "react";
import { toast } from "sonner";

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
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import type { DiveProfile } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

import {
  buildDiveProfilePayload,
  DIVE_SECRET_MASK,
  diveFormValuesFromProfile,
  emptyDiveFormValues,
  PROFILE_SCALAR_FIELDS,
  type DiveFormField,
  type DiveFormValues,
} from "./dive-config";
import { useCreateDiveProfile, useUpdateDiveProfile } from "./dive-hooks";

export function DiveProfileDialog({
  open,
  profile,
  onOpenChange,
}: {
  open: boolean;
  /** null＝新建；否则编辑该配置档。 */
  profile: DiveProfile | null;
  onOpenChange: (open: boolean) => void;
}) {
  const editing = profile !== null;
  const create = useCreateDiveProfile();
  const update = useUpdateDiveProfile();
  const [values, setValues] = useState<DiveFormValues>(() => emptyDiveFormValues());
  const [errors, setErrors] = useState<Partial<Record<DiveFormField, string>>>({});
  const [serverError, setServerError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setValues(diveFormValuesFromProfile(profile));
    setErrors({});
    setServerError(null);
  }, [open, profile]);

  const pending = create.isPending || update.isPending;

  const setField = (field: DiveFormField, value: string) => {
    setValues((current) => ({ ...current, [field]: value }));
  };

  const submit = () => {
    const parsed = buildDiveProfilePayload(values, profile);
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
      return;
    }
    create.mutate(payload, {
      onSuccess: () => {
        toast.success(`已创建配置档「${parsed.name}」`);
        onOpenChange(false);
      },
      onError: (error) => setServerError(errorMessage(error)),
    });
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
          <DialogTitle>{editing ? "编辑配置档" : "新建配置档"}</DialogTitle>
          <DialogDescription>
            {editing
              ? "保存后版本号递增，所有使用该配置档的设备会在下次同步时拿到新配置。"
              : "创建账号共享配置档；所有设备可见，也可作为模板另存为设备私有副本。"}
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
              <FieldLabel htmlFor="dive-profile-name">名称</FieldLabel>
              <Input
                id="dive-profile-name"
                value={values.name}
                maxLength={64}
                placeholder="例如：默认模型"
                aria-invalid={errors.name ? true : undefined}
                onChange={(event) => setField("name", event.target.value)}
              />
              {errors.name ? (
                <FieldError>{errors.name}</FieldError>
              ) : (
                <FieldDescription>1–64 个字符，用于在设备和配置档列表中辨识。</FieldDescription>
              )}
            </Field>

            <Field data-invalid={errors.description ? true : undefined}>
              <FieldLabel htmlFor="dive-profile-description">描述</FieldLabel>
              <Input
                id="dive-profile-description"
                value={values.description}
                maxLength={500}
                placeholder="可选：说明这组配置的用途"
                aria-invalid={errors.description ? true : undefined}
                onChange={(event) => setField("description", event.target.value)}
              />
              {errors.description ? <FieldError>{errors.description}</FieldError> : null}
            </Field>

            {PROFILE_SCALAR_FIELDS.map((field) => (
              <Field key={field} data-invalid={errors[field] ? true : undefined}>
                <FieldLabel htmlFor={`dive-profile-${field}`}>{field}</FieldLabel>
                <Input
                  id={`dive-profile-${field}`}
                  value={values[field]}
                  placeholder={
                    {
                      provider: "例如 deepseek:deepseek-v4.1-flash",
                      decider: "例如 openai:gpt-6-luna 或 local",
                      live_provider: "例如 gemini-live:gemini-live-1",
                      stt: "例如 openai:gpt-4o-mini-transcribe 或 whisper-local",
                      grounder: "例如 gemini-computer-use:gemini-3.5-flash-lite",
                    }[field]
                  }
                  aria-invalid={errors[field] ? true : undefined}
                  onChange={(event) => setField(field, event.target.value)}
                />
                {errors[field] ? <FieldError>{errors[field]}</FieldError> : null}
              </Field>
            ))}
          </div>

          <Field data-invalid={errors.base_urls ? true : undefined}>
            <FieldLabel htmlFor="dive-profile-base-urls">
              base_urls（供应商=URL，每行一项）
            </FieldLabel>
            <Textarea
              id="dive-profile-base-urls"
              rows={3}
              className="font-mono"
              spellCheck={false}
              value={values.base_urls}
              placeholder={"openai=https://api.openai.com/v1\ndeepseek=https://api.deepseek.com/v1"}
              aria-invalid={errors.base_urls ? true : undefined}
              onChange={(event) => setField("base_urls", event.target.value)}
            />
            {errors.base_urls ? (
              <FieldError>{errors.base_urls}</FieldError>
            ) : (
              <FieldDescription>按首个「=」切分；URL 需以 http:// 或 https:// 开头。</FieldDescription>
            )}
          </Field>

          <Field data-invalid={errors.api_keys ? true : undefined}>
            <FieldLabel htmlFor="dive-profile-api-keys">
              api_keys（供应商=API Key，每行一项）
            </FieldLabel>
            <Textarea
              id="dive-profile-api-keys"
              rows={3}
              className="font-mono"
              spellCheck={false}
              autoComplete="off"
              value={values.api_keys}
              placeholder="openai=sk-..."
              aria-invalid={errors.api_keys ? true : undefined}
              onChange={(event) => setField("api_keys", event.target.value)}
            />
            {errors.api_keys ? (
              <FieldError>{errors.api_keys}</FieldError>
            ) : (
              <FieldDescription>
                已有 key 以 {DIVE_SECRET_MASK} 掩码显示：保持掩码或留空＝不修改，填新值＝覆盖，填
                null＝删除；删除整行同样不会改动已有 key。API Key 仅加密存储在服务端。
              </FieldDescription>
            )}
          </Field>

          <Field data-invalid={errors.settings ? true : undefined}>
            <FieldLabel htmlFor="dive-profile-settings">settings（JSON 对象，可选）</FieldLabel>
            <Textarea
              id="dive-profile-settings"
              rows={3}
              className="font-mono"
              spellCheck={false}
              value={values.settings}
              placeholder={'{"temperature": 0.2}'}
              aria-invalid={errors.settings ? true : undefined}
              onChange={(event) => setField("settings", event.target.value)}
            />
            {errors.settings ? <FieldError>{errors.settings}</FieldError> : null}
          </Field>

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
              {editing ? "保存配置档" : "创建配置档"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
