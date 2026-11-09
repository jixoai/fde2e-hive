// FDE2E Hive web —— 管理台 · 注册策略（open/invite/closed + 初始密码有效期；T5.5）
//
// 组合层：官方 Card/Field/RadioGroup/Input/Alert 族；契约 GET/PUT /api/admin/settings/auth。
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import { Field, FieldDescription, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import type { RegistrationMode } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { useAdminSettings, useAdminUpdateSettings } from "@/lib/hooks";

const MODES: Array<{ value: RegistrationMode; label: string; description: string }> = [
  {
    value: "open",
    label: "开放注册",
    description: "任何人都可以直接注册（开发/预览期默认）。",
  },
  {
    value: "invite",
    label: "邀请注册",
    description: "仅持有效邀请码的用户可以注册（正式运营推荐）。",
  },
  {
    value: "closed",
    label: "关闭注册",
    description: "停止一切注册入口；账号只能由管理员代开。",
  },
];

export function AdminSettingsPage() {
  const settings = useAdminSettings();
  const update = useAdminUpdateSettings();
  const [mode, setMode] = useState<RegistrationMode>("open");
  const [ttlHours, setTtlHours] = useState(72);

  useEffect(() => {
    if (settings.data) {
      setMode(settings.data.registrationMode);
      setTtlHours(settings.data.initialPasswordTtlHours);
    }
  }, [settings.data]);

  if (settings.isPending) {
    return (
      <div className="flex max-w-xl flex-col gap-4">
        <Skeleton className="h-7 w-32" />
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }

  if (settings.isError) {
    return (
      <Alert variant="destructive">
        <AlertTitle>注册策略加载失败</AlertTitle>
        <AlertDescription>
          {errorMessage(settings.error)}
          <Button variant="outline" size="sm" className="ml-2" onClick={() => void settings.refetch()}>
            重试
          </Button>
        </AlertDescription>
      </Alert>
    );
  }

  const dirty =
    mode !== settings.data.registrationMode || ttlHours !== settings.data.initialPasswordTtlHours;
  const ttlInvalid = !Number.isInteger(ttlHours) || ttlHours < 1 || ttlHours > 720;

  const save = () => {
    if (ttlInvalid) return;
    update.mutate(
      { registrationMode: mode, initialPasswordTtlHours: ttlHours },
      {
        onSuccess: () => toast.success("注册策略已更新"),
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  return (
    <div className="flex max-w-xl flex-col gap-4">
      <div>
        <h1 className="cn-font-heading text-lg font-semibold">注册策略</h1>
        <p className="text-sm text-muted-foreground">
          修改实时生效；注册事实（createdVia）不受策略变化影响，可审计。
        </p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">注册模式</CardTitle>
          <CardDescription>
            当前生效：{MODES.find((entry) => entry.value === settings.data.registrationMode)?.label}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <FieldSet>
            <FieldLegend variant="label">选择注册方式</FieldLegend>
            <RadioGroup
              value={mode}
              onValueChange={(value) => setMode(value as RegistrationMode)}
              className="flex flex-col gap-3"
            >
              {MODES.map((entry) => (
                <Field key={entry.value} orientation="horizontal">
                  <RadioGroupItem id={`mode-${entry.value}`} value={entry.value} />
                  <Label htmlFor={`mode-${entry.value}`} className="flex flex-col items-start gap-0.5">
                    <span>{entry.label}</span>
                    <span className="text-sm font-normal text-muted-foreground">
                      {entry.description}
                    </span>
                  </Label>
                </Field>
              ))}
            </RadioGroup>
          </FieldSet>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">初始密码有效期</CardTitle>
          <CardDescription>内部账号首次登录强改密的时限（小时）。</CardDescription>
        </CardHeader>
        <CardContent>
          <Field data-invalid={ttlInvalid ? true : undefined}>
            <FieldLabel htmlFor="ttl-hours">有效期（小时）</FieldLabel>
            <Input
              id="ttl-hours"
              type="number"
              min={1}
              max={720}
              className="max-w-40"
              value={ttlHours}
              aria-invalid={ttlInvalid ? true : undefined}
              onChange={(event) => setTtlHours(Number(event.target.value))}
            />
            <FieldDescription>范围 1-720 小时（默认 72 小时 = 3 天）</FieldDescription>
          </Field>
        </CardContent>
      </Card>

      <div className="flex items-center gap-2">
        <Button onClick={save} disabled={!dirty || ttlInvalid || update.isPending}>
          {update.isPending && <Spinner />}
          保存修改
        </Button>
        <Button
          variant="outline"
          disabled={!dirty}
          onClick={() => {
            setMode(settings.data.registrationMode);
            setTtlHours(settings.data.initialPasswordTtlHours);
          }}
        >
          还原
        </Button>
      </div>
    </div>
  );
}
