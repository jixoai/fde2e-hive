// FDE2E Hive web —— 管理组 · 注册策略（design §2.3 /settings；spec console-ux）
//
// 组合层：PageHeader + 官方 Card/Field/RadioGroup/Input。契约 GET/PUT
//   /api/admin/settings/auth：注册模式三态（open 开放 / invite 邀请 / closed 关闭）
//   + 初始密码有效期（TTL 小时，1-720）。dirty 追踪、保存成功 Toast、范围校验就地提示。
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import type { RegistrationMode } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { useAdminSettings, useAdminUpdateSettings } from "@/lib/hooks";

const PAGE_TITLE = "注册策略";
const PAGE_DESC = "控制新账户的注册方式与初始密码有效期；保存后立即生效。";

const MODES: Array<{
  value: RegistrationMode;
  label: string;
  description: string;
  impact: string;
}> = [
  {
    value: "open",
    label: "开放注册",
    description: "任何人都可以自助创建账户。",
    impact: "注册页直接开放，无需邀请码；适合内测或公开运营期。",
  },
  {
    value: "invite",
    label: "邀请注册",
    description: "仅持有效邀请码的人可以注册。",
    impact: "注册页要求填写邀请码；请先到「邀请码」页签发。",
  },
  {
    value: "closed",
    label: "关闭注册",
    description: "停止一切自助注册入口。",
    impact: "注册页停用；新账户只能由管理员在「账户管理」代开。",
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
      <>
        <PageHeader title={PAGE_TITLE} description={PAGE_DESC} />
        <div className="flex max-w-3xl flex-col gap-4">
          <Skeleton className="h-56 w-full rounded-xl" />
          <Skeleton className="h-32 w-full rounded-xl" />
        </div>
      </>
    );
  }

  if (settings.isError) {
    return (
      <>
        <PageHeader title={PAGE_TITLE} description={PAGE_DESC} />
        <ErrorState
          title="注册策略暂时无法加载"
          message={errorMessage(settings.error)}
          onRetry={() => void settings.refetch()}
        />
      </>
    );
  }

  const dirty =
    mode !== settings.data.registrationMode || ttlHours !== settings.data.initialPasswordTtlHours;
  const ttlInvalid = !Number.isInteger(ttlHours) || ttlHours < 1 || ttlHours > 720;
  const activeMode = MODES.find((entry) => entry.value === mode) ?? MODES[0];

  const save = () => {
    if (ttlInvalid) return;
    update.mutate(
      { registrationMode: mode, initialPasswordTtlHours: ttlHours },
      {
        onSuccess: () => toast.success("注册策略已保存"),
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  return (
    <>
      <PageHeader title={PAGE_TITLE} description={PAGE_DESC} />
      <div className="flex max-w-3xl flex-col gap-4">
        <Card>
          <CardHeader>
            <CardTitle>注册模式</CardTitle>
            <CardDescription>
              当前生效：
              {MODES.find((entry) => entry.value === settings.data.registrationMode)?.label}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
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
                    <FieldLabel
                      htmlFor={`mode-${entry.value}`}
                      className="flex flex-col items-start gap-0.5"
                    >
                      <span>{entry.label}</span>
                      <span className="text-sm font-normal text-muted-foreground">
                        {entry.description}
                      </span>
                    </FieldLabel>
                  </Field>
                ))}
              </RadioGroup>
            </FieldSet>
            <div className="rounded-lg border bg-muted/40 p-3 text-sm">
              <span className="font-medium">影响：</span>
              <span className="text-muted-foreground">{activeMode.impact}</span>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>初始密码有效期</CardTitle>
            <CardDescription>内部账号首次登录强改密的时限（小时）。</CardDescription>
          </CardHeader>
          <CardContent>
            <Field data-invalid={ttlInvalid ? true : undefined} className="max-w-64">
              <FieldLabel htmlFor="ttl-hours">有效期（小时）</FieldLabel>
              <Input
                id="ttl-hours"
                type="number"
                min={1}
                max={720}
                value={ttlHours}
                aria-invalid={ttlInvalid ? true : undefined}
                onChange={(event) => setTtlHours(Number(event.target.value))}
              />
              <FieldDescription>范围 1-720 小时（默认 72 小时 = 3 天），超期未改密将无法登录。</FieldDescription>
              <FieldError>
                {ttlInvalid ? "请输入 1-720 之间的整数（小时）" : null}
              </FieldError>
            </Field>
          </CardContent>
        </Card>

        <div className="flex flex-wrap items-center gap-2">
          <Button onClick={save} disabled={!dirty || ttlInvalid || update.isPending}>
            {update.isPending && <Spinner data-icon="inline-start" />}
            保存修改
          </Button>
          <Button
            variant="outline"
            disabled={!dirty || update.isPending}
            onClick={() => {
              setMode(settings.data.registrationMode);
              setTtlHours(settings.data.initialPasswordTtlHours);
            }}
          >
            还原
          </Button>
          {dirty ? (
            <span className="text-xs text-muted-foreground">有未保存的修改</span>
          ) : null}
        </div>
      </div>
    </>
  );
}
