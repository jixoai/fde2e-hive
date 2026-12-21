// FDE2E Hive web —— 模型配置档另存副本弹窗（选择目标设备）
import { useEffect, useState } from "react";
import { toast } from "sonner";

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
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import type { ModelsDevice, ModelsProfile } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

import { useCopyModelsProfile } from "./models-hooks";

export function ModelsCopyDialog({
  profile,
  devices,
  open,
  onOpenChange,
}: {
  profile: ModelsProfile | null;
  devices: ModelsDevice[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const copy = useCopyModelsProfile();
  const [deviceId, setDeviceId] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setDeviceId("");
    setName("");
    setError(null);
    setServerError(null);
  }, [open, profile]);

  const submit = () => {
    if (!profile) return;
    if (!deviceId) {
      setError("请选择目标设备");
      return;
    }
    setError(null);
    setServerError(null);
    const trimmedName = name.trim();
    const target = devices.find((device) => device.deviceId === deviceId);
    copy.mutate(
      {
        id: profile.id,
        payload: {
          deviceId,
          ...(trimmedName ? { name: trimmedName } : {}),
        },
      },
      {
        onSuccess: () => {
          toast.success(`已另存副本到「${target?.name || deviceId}」`);
          onOpenChange(false);
        },
        onError: (err) => setServerError(errorMessage(err)),
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) {
          setError(null);
          setServerError(null);
        }
        onOpenChange(next);
      }}
    >
      <DialogContent className="w-[calc(100vw-2rem)] sm:max-w-md">
        <DialogHeader>
          <DialogTitle>另存为设备私有副本</DialogTitle>
          <DialogDescription>
            复制「{profile?.name ?? "该配置档"}」为绑定目标设备的私有模型配置档，并立即设为该设备当前档；其他设备不受影响。
          </DialogDescription>
        </DialogHeader>

        {serverError ? (
          <Alert variant="destructive">
            <AlertTitle>另存副本失败</AlertTitle>
            <AlertDescription>{serverError}</AlertDescription>
          </Alert>
        ) : null}

        <div className="flex flex-col gap-3">
          <Field data-invalid={error ? true : undefined}>
            <FieldLabel htmlFor="models-copy-device">目标设备</FieldLabel>
            {devices.length === 0 ? (
              <FieldDescription>
                还没有已注册的设备。请先在设备端运行
                <code className="mx-1 font-mono">hive models devices register</code>
                注册后再另存副本。
              </FieldDescription>
            ) : (
              <Select
                value={deviceId || null}
                onValueChange={(value) => {
                  setDeviceId(typeof value === "string" ? value : "");
                  setError(null);
                }}
                items={devices.map((device) => ({
                  label: device.name || device.deviceId,
                  value: device.deviceId,
                }))}
              >
                <SelectTrigger
                  id="models-copy-device"
                  className="w-full"
                  aria-invalid={error ? true : undefined}
                >
                  <SelectValue placeholder="选择目标设备" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {devices.map((device) => (
                      <SelectItem key={device.deviceId} value={device.deviceId}>
                        {device.name || device.deviceId}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            )}
            {error ? <FieldError>{error}</FieldError> : null}
          </Field>

          <Field>
            <FieldLabel htmlFor="models-copy-name">副本名称（可选）</FieldLabel>
            <Input
              id="models-copy-name"
              value={name}
              maxLength={64}
              placeholder={profile ? `${profile.name} 副本` : "副本名称"}
              onChange={(event) => setName(event.target.value)}
            />
            <FieldDescription>留空时使用「原名 副本」。</FieldDescription>
          </Field>
        </div>

        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            onClick={() => onOpenChange(false)}
            disabled={copy.isPending}
          >
            取消
          </Button>
          <Button type="button" onClick={submit} disabled={copy.isPending || devices.length === 0}>
            {copy.isPending ? <Spinner data-icon="inline-start" /> : null}
            另存副本
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
