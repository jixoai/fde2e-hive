// FDE2E Hive web —— 管理组 · 注册策略（design §2.3 /settings；spec console-ux）
//
// 组合层：PageHeader + 官方 Card/Field/RadioGroup/Input/AlertDialog。契约 GET/PUT
//   /api/admin/settings/auth：注册模式三态（open 开放 / invite 邀请 / closed 关闭）
//   + 初始密码有效期（TTL 小时，1-720）。
//
// 产品骨架（console-ux-v2 §D11）：
//   - 全宽栅格：左侧表单、右侧「变更摘要」，与宽表页同一内容宽度（不再独用 max-w-3xl 窄栏）。
//   - 三种注册模式的「影响」全部就地可见，选择前即可对比。
//   - 吸底保存栏：dirty 提示 + 保存/还原紧贴表单；SPA 内导航与浏览器关闭均有离开确认。
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";
import { useBeforeUnload, useBlocker } from "react-router";

import { ErrorState } from "@/components/blocks/error-state";
import { SaveBar } from "@/components/blocks/page-footer";
import { PageHeader } from "@/components/blocks/page-header";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Field,
  FieldError,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import type { RegistrationMode } from "@/lib/api";
import { errorInfo, errorMessage } from "@/lib/errors";
import { useAdminSettings, useAdminUpdateSettings } from "@/lib/hooks";

const PAGE_TITLE = "注册策略";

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
    impact: "注册页要求填写邀请码；请先到「邀请注册」页发起。",
  },
  {
    value: "closed",
    label: "关闭注册",
    description: "停止一切自助注册入口。",
    impact: "注册页停用；新员工只能由管理员在「员工列表」代开。",
  },
];

const TTL_PRESETS = [24, 72, 168] as const;

/** 小时 → 人话（72 → 3 天；36 → 1.5 天）。 */
function describeHours(hours: number): string {
  if (!Number.isFinite(hours) || hours < 1) return "—";
  const days = hours / 24;
  return `${Number.isInteger(days) ? days : days.toFixed(1)} 天`;
}

function modeLabel(mode: RegistrationMode): string {
  return MODES.find((entry) => entry.value === mode)?.label ?? mode;
}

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

  const dirty = settings.data
    ? mode !== settings.data.registrationMode || ttlHours !== settings.data.initialPasswordTtlHours
    : false;
  const ttlInvalid = !Number.isInteger(ttlHours) || ttlHours < 1 || ttlHours > 720;

  /* 离开确认：SPA 内导航（useBlocker）+ 浏览器刷新/关闭（useBeforeUnload）。 */
  const blocker = useBlocker(dirty);
  const warnBeforeUnload = useCallback(
    (event: BeforeUnloadEvent) => {
      if (!dirty) return;
      event.preventDefault();
      event.returnValue = "";
    },
    [dirty],
  );
  useBeforeUnload(warnBeforeUnload);

  if (settings.isPending) {
    return (
      <>
        <PageHeader title={PAGE_TITLE} />
        <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_22rem]">
          <div className="flex flex-col gap-4">
            <Skeleton className="h-72 w-full rounded-xl" />
            <Skeleton className="h-48 w-full rounded-xl" />
          </div>
          <Skeleton className="h-56 w-full rounded-xl" />
        </div>
      </>
    );
  }

  if (settings.isError) {
    const info = errorInfo(settings.error);
    return (
      <>
        <PageHeader title={PAGE_TITLE} />
        <ErrorState
          title="注册策略暂时无法加载"
          message={info.message}
          hint={info.hint}
          code={info.code}
          onRetry={() => void settings.refetch()}
        />
      </>
    );
  }

  const activeMode = MODES.find((entry) => entry.value === mode) ?? MODES[0];
  const currentMode = settings.data.registrationMode;
  const currentTtl = settings.data.initialPasswordTtlHours;

  const pendingChanges: string[] = [];
  if (mode !== currentMode) {
    pendingChanges.push(`注册模式：${modeLabel(currentMode)} → ${activeMode.label}`);
  }
  if (ttlHours !== currentTtl) {
    pendingChanges.push(
      `初始密码有效期：${currentTtl} 小时（${describeHours(currentTtl)}） → ${ttlHours} 小时（${describeHours(ttlHours)}）`,
    );
  }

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

  const reset = () => {
    setMode(currentMode);
    setTtlHours(currentTtl);
  };

  return (
    <>
      <PageHeader title={PAGE_TITLE} />

      {/* 主操作条由 SaveBar 承载（壳层 `.app-content-safe` 按 `--footer-height` 统一预留底部安全区，
          dirty 时才出现、无改动不占位；页面不再自写 sticky / pb-* 留白）。 */}
      <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_22rem]">
        <div className="flex flex-col gap-4">
          <Card>
            <CardHeader>
              <CardTitle>注册模式</CardTitle>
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
                    <Field
                      key={entry.value}
                      orientation="horizontal"
                      className="items-start rounded-lg border p-3 transition-colors hover:bg-muted/30"
                    >
                      <RadioGroupItem id={`mode-${entry.value}`} value={entry.value} className="mt-0.5" />
                      <FieldLabel
                        htmlFor={`mode-${entry.value}`}
                        className="flex flex-col items-start gap-1"
                      >
                        <span>{entry.label}</span>
                        <span className="text-xs font-normal text-muted-foreground">
                          {entry.impact}
                        </span>
                      </FieldLabel>
                    </Field>
                  ))}
                </RadioGroup>
              </FieldSet>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>初始密码有效期</CardTitle>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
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
                <FieldError>
                  {ttlInvalid ? "请输入 1-720 之间的整数（小时）" : null}
                </FieldError>
              </Field>
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-xs text-muted-foreground">常用值</span>
                {TTL_PRESETS.map((hours) => (
                  <Button
                    key={hours}
                    type="button"
                    size="xs"
                    variant={ttlHours === hours ? "secondary" : "outline"}
                    aria-pressed={ttlHours === hours}
                    onClick={() => setTtlHours(hours)}
                  >
                    {hours} 小时（{describeHours(hours)}）
                  </Button>
                ))}
              </div>
            </CardContent>
          </Card>
        </div>

        {/* 吸顶摘要必须让开全站 sticky 顶栏（--header-height 56px）；top-4 会把卡片
            塞进顶栏下方被遮住（视觉契约 §3.1 壳层 + §3.3 吸顶）。 */}
        <Card className="xl:sticky xl:top-[calc(var(--header-height)+1rem)]">
          <CardHeader>
            <CardTitle>变更摘要</CardTitle>
                      </CardHeader>
          <CardContent className="flex flex-col gap-3 text-sm">
            <div className="flex flex-col gap-1">
              <span className="text-muted-foreground">当前生效</span>
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant="secondary">{modeLabel(currentMode)}</Badge>
                <span className="text-muted-foreground">
                  初始密码 {currentTtl} 小时（{describeHours(currentTtl)}）
                </span>
              </div>
            </div>
            <Separator />
            {pendingChanges.length > 0 ? (
              <div className="flex flex-col gap-1">
                <span className="font-medium">待保存的修改</span>
                <ul className="flex list-disc flex-col gap-1 pl-4 text-muted-foreground">
                  {pendingChanges.map((change) => (
                    <li key={change}>{change}</li>
                  ))}
                </ul>
              </div>
            ) : (
              <p className="text-muted-foreground">没有待保存的修改。</p>
            )}
            <Separator />
          </CardContent>
        </Card>
      </div>

      {/* 统一 SaveBar（沉浸式保存页脚）：只在 dirty 时出现（slideInUp 进场）；无改动时
          不渲染页脚、底部安全区归零（保存成功由 toast 承担）。 */}
      <SaveBar
        dirty={dirty}
        invalid={ttlInvalid}
        description={ttlInvalid ? undefined : "保存后立即对新注册生效；离开前请先保存。"}
        pending={update.isPending}
        onSave={save}
        onRevert={reset}
      />

      <AlertDialog
        open={blocker.state === "blocked"}
        onOpenChange={(open) => {
          if (!open && blocker.state === "blocked") blocker.reset();
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>放弃未保存的修改？</AlertDialogTitle>
            <AlertDialogDescription>
              注册策略的修改尚未保存，离开后这些修改将丢失。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>继续编辑</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (blocker.state === "blocked") blocker.proceed();
              }}
            >
              放弃修改并离开
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
