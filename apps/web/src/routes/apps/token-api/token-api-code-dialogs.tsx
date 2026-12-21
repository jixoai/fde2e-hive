// FDE2E Hive web —— Token API 授权码新建 / 修改席位弹窗
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { CopyButton } from "@/components/blocks/copy-button";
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
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Spinner } from "@/components/ui/spinner";
import type { TokenAPICode, TokenAPICodeCreateResult } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

import { useCreateTokenApiCode, useUpdateTokenApiCode } from "./token-api-hooks";

type CodeFormField = "name" | "maxDevices";

function validateCodeForm(
  name: string,
  maxDevicesRaw: string,
): {
  errors: Partial<Record<CodeFormField, string>>;
  name: string;
  maxDevices: number;
} {
  const errors: Partial<Record<CodeFormField, string>> = {};
  const trimmedName = name.trim();
  if (trimmedName.length < 1 || trimmedName.length > 64) {
    errors.name = "授权码名称须为 1–64 个字符";
  }
  const parsed = Number(maxDevicesRaw.trim());
  if (
    maxDevicesRaw.trim() === "" ||
    !Number.isInteger(parsed) ||
    parsed < 1 ||
    parsed > 100
  ) {
    errors.maxDevices = "设备席位上限须为 1–100 的整数";
  }
  return { errors, name: trimmedName, maxDevices: parsed };
}

export function TokenApiCreateCodeDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (result: TokenAPICodeCreateResult) => void;
}) {
  const create = useCreateTokenApiCode();
  const [name, setName] = useState("");
  const [maxDevices, setMaxDevices] = useState("3");
  const [errors, setErrors] = useState<Partial<Record<CodeFormField, string>>>({});
  const [serverError, setServerError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setName("");
    setMaxDevices("3");
    setErrors({});
    setServerError(null);
  }, [open]);

  const submit = () => {
    const validated = validateCodeForm(name, maxDevices);
    if (Object.keys(validated.errors).length > 0) {
      setErrors(validated.errors);
      setServerError(null);
      return;
    }
    setErrors({});
    setServerError(null);
    create.mutate(
      { name: validated.name, maxDevices: validated.maxDevices },
      {
        onSuccess: (result) => {
          onOpenChange(false);
          onCreated(result);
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
      <DialogContent className="w-[calc(100vw-2rem)] sm:max-w-md">
        <DialogHeader>
          <DialogTitle>生成授权码</DialogTitle>
          <DialogDescription>
            创建后将显示授权码明文，可立即复制；之后也可在授权码列表随时再次查看。
          </DialogDescription>
        </DialogHeader>

        {serverError ? (
          <Alert variant="destructive">
            <AlertTitle>创建失败</AlertTitle>
            <AlertDescription>{serverError}</AlertDescription>
          </Alert>
        ) : null}

        <form
          className="flex flex-col gap-3"
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            submit();
          }}
        >
          <Field data-invalid={errors.name ? true : undefined}>
            <FieldLabel htmlFor="token-api-code-name">名称</FieldLabel>
            <Input
              id="token-api-code-name"
              value={name}
              maxLength={64}
              placeholder="例如：设计部 Mac"
              aria-invalid={errors.name ? true : undefined}
              onChange={(event) => setName(event.target.value)}
            />
            {errors.name ? (
              <FieldError>{errors.name}</FieldError>
            ) : (
              <FieldDescription>1–64 个字符，用于辨识授权码。</FieldDescription>
            )}
          </Field>

          <Field data-invalid={errors.maxDevices ? true : undefined}>
            <FieldLabel htmlFor="token-api-code-max-devices">最大设备数</FieldLabel>
            <Input
              id="token-api-code-max-devices"
              type="number"
              min={1}
              max={100}
              value={maxDevices}
              aria-invalid={errors.maxDevices ? true : undefined}
              onChange={(event) => setMaxDevices(event.target.value)}
            />
            {errors.maxDevices ? (
              <FieldError>{errors.maxDevices}</FieldError>
            ) : (
              <FieldDescription>默认 3 台；范围 1–100。</FieldDescription>
            )}
          </Field>

          <DialogFooter className="mt-1">
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
              disabled={create.isPending}
            >
              取消
            </Button>
            <Button type="submit" disabled={create.isPending}>
              {create.isPending ? <Spinner data-icon="inline-start" /> : null}
              生成授权码
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function TokenApiEditCodeDialog({
  open,
  code,
  onOpenChange,
}: {
  open: boolean;
  code: TokenAPICode | null;
  onOpenChange: (open: boolean) => void;
}) {
  const update = useUpdateTokenApiCode();
  const [name, setName] = useState("");
  const [maxDevices, setMaxDevices] = useState("3");
  const [errors, setErrors] = useState<Partial<Record<CodeFormField, string>>>({});
  const [serverError, setServerError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setName(code?.name ?? "");
    setMaxDevices(String(code?.maxDevices ?? 3));
    setErrors({});
    setServerError(null);
  }, [open, code]);

  const submit = () => {
    if (!code) return;
    const validated = validateCodeForm(name, maxDevices);
    if (Object.keys(validated.errors).length > 0) {
      setErrors(validated.errors);
      setServerError(null);
      return;
    }
    setErrors({});
    setServerError(null);
    update.mutate(
      {
        id: code.id,
        patch: { name: validated.name, maxDevices: validated.maxDevices },
      },
      {
        onSuccess: () => {
          toast.success(`已保存授权码「${validated.name}」`);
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
      <DialogContent className="w-[calc(100vw-2rem)] sm:max-w-md">
        <DialogHeader>
          <DialogTitle>修改席位</DialogTitle>
          <DialogDescription>
            {code ? `更新授权码「${code.name}」的名称与最大设备席位。` : "更新授权码的名称与席位。"}
          </DialogDescription>
        </DialogHeader>

        {serverError ? (
          <Alert variant="destructive">
            <AlertTitle>保存失败</AlertTitle>
            <AlertDescription>{serverError}</AlertDescription>
          </Alert>
        ) : null}

        <form
          className="flex flex-col gap-3"
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            submit();
          }}
        >
          <Field data-invalid={errors.name ? true : undefined}>
            <FieldLabel htmlFor="token-api-edit-code-name">名称</FieldLabel>
            <Input
              id="token-api-edit-code-name"
              value={name}
              maxLength={64}
              aria-invalid={errors.name ? true : undefined}
              onChange={(event) => setName(event.target.value)}
            />
            {errors.name ? <FieldError>{errors.name}</FieldError> : null}
          </Field>

          <Field data-invalid={errors.maxDevices ? true : undefined}>
            <FieldLabel htmlFor="token-api-edit-code-max-devices">最大设备数</FieldLabel>
            <Input
              id="token-api-edit-code-max-devices"
              type="number"
              min={1}
              max={100}
              value={maxDevices}
              aria-invalid={errors.maxDevices ? true : undefined}
              onChange={(event) => setMaxDevices(event.target.value)}
            />
            {errors.maxDevices ? (
              <FieldError>{errors.maxDevices}</FieldError>
            ) : (
              <FieldDescription>
                {code
                  ? `当前已绑定 ${code.deviceCount} 台设备；席位上限不能低于已绑定设备数。`
                  : "范围 1–100。"}
              </FieldDescription>
            )}
          </Field>

          <DialogFooter className="mt-1">
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
              disabled={update.isPending}
            >
              取消
            </Button>
            <Button type="submit" disabled={update.isPending}>
              {update.isPending ? <Spinner data-icon="inline-start" /> : null}
              保存席位
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** 查看授权码明文弹窗：加载/错误/明文三态，关闭后可再次打开重新查看。 */
export function TokenApiRevealCodeDialog({
  open,
  code,
  plaintext,
  pending,
  error,
  onOpenChange,
}: {
  open: boolean;
  code: TokenAPICode | null;
  plaintext: string | null;
  pending: boolean;
  error: string | null;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="w-[calc(100vw-2rem)] sm:max-w-md" showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>查看授权码</DialogTitle>
          <DialogDescription>
            {code
              ? `授权码「${code.name}」的完整明文；关闭后仍可在列表再次点击「查看授权码」重新查看。`
              : "授权码的完整明文；关闭后仍可再次查看。"}
          </DialogDescription>
        </DialogHeader>

        {error ? (
          <Alert variant="destructive">
            <AlertTitle>查看授权码失败</AlertTitle>
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}

        {pending && !plaintext ? (
          <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
            <Spinner />
            正在解密授权码…
          </div>
        ) : null}

        {plaintext ? (
          <Field>
            <FieldLabel htmlFor="token-api-revealed-code">授权码</FieldLabel>
            <InputGroup>
              <InputGroupInput
                id="token-api-revealed-code"
                readOnly
                value={plaintext}
                aria-label="授权码"
                className="font-mono"
                onFocus={(event) => {
                  event.currentTarget.setSelectionRange(0, 0);
                  event.currentTarget.scrollLeft = 0;
                }}
              />
              <InputGroupAddon align="inline-end">
                <CopyButton
                  value={plaintext}
                  label="复制授权码"
                  size="xs"
                  variant="ghost"
                  showLabel
                />
              </InputGroupAddon>
            </InputGroup>
          </Field>
        ) : null}

        <DialogFooter className="mt-1">
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            关闭
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
