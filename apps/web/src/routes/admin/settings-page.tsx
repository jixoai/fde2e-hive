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
import { RotateCcwIcon } from "lucide-react";
import { toast } from "sonner";
import { useBeforeUnload, useBlocker } from "react-router";

import { ErrorState } from "@/components/blocks/error-state";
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
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import type { RegistrationMode } from "@/lib/api";
import { errorInfo, errorMessage } from "@/lib/errors";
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
    impact: "注册页要求填写邀请码；请先到「邀请注册」页发起。",
  },
  {
    value: "closed",
    label: "关闭注册",
    description: "停止一切自助注册入口。",
    impact: "注册页停用；新账户只能由管理员在「账户管理」代开。",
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
        <PageHeader title={PAGE_TITLE} description={PAGE_DESC} />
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
        <PageHeader title={PAGE_TITLE} description={PAGE_DESC} />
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
      <PageHeader
        title={PAGE_TITLE}
        description={PAGE_DESC}
        actions={<Badge variant="outline">仅管理员可见</Badge>}
      />

      {/* 吸底保存栏（sticky bottom-4）悬浮在内容之上：内容区必须预留 ≥ 栏高 + 16px 的
          底部留白，滚动到底时最后一张卡可完整露出、不被栏体压住（视觉契约 §3.3 / X2）。
          栏高实测：≥sm 单行 64px → pb-20（80 = 64 + 16）；<sm 脏态换行 108px → pb-32（128）。 */}
      <div className="grid items-start gap-4 pb-32 sm:pb-20 xl:grid-cols-[minmax(0,1fr)_22rem]">
        <div className="flex flex-col gap-4">
          <Card>
            <CardHeader>
              <CardTitle>注册模式</CardTitle>
              <CardDescription>当前生效：{modeLabel(currentMode)}</CardDescription>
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
                        <span className="text-sm font-normal text-muted-foreground">
                          {entry.description}
                        </span>
                        <span className="text-xs font-normal text-muted-foreground">
                          影响：{entry.impact}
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
              <CardDescription>内部账号首次登录强改密的时限（小时）。</CardDescription>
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
                <FieldDescription>
                  范围 1-720 小时，超期未改密将无法登录。当前设置 ={" "}
                  {ttlInvalid ? "—" : describeHours(ttlHours)}。
                </FieldDescription>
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
            <CardDescription>保存后立即对新注册生效。</CardDescription>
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
            <p className="text-xs text-muted-foreground">
              此页仅管理员可见；每次保存都会记录到审计日志（更新注册策略）。
            </p>
          </CardContent>
        </Card>
      </div>

      {/* 吸底栏浮在滚动内容之上：底色用不透明等价色（surface-card），不叠 /95 透明度、
          不自加 backdrop-blur（契约 §4 材质规则 / §8 透明度禁令）。 */}
      <div className="sticky bottom-4 z-10 flex flex-wrap items-center gap-3 rounded-xl border bg-surface-card p-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-sm font-medium" aria-live="polite">
            {dirty ? "有未保存的修改" : "所有修改已保存"}
          </span>
          <span className="text-xs text-muted-foreground">
            {dirty ? "保存后立即对新注册生效；离开前请先保存。" : "当前表单与已生效配置一致。"}
          </span>
        </div>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="outline" disabled={!dirty || update.isPending} onClick={reset}>
            <RotateCcwIcon data-icon="inline-start" />
            还原
          </Button>
          <Button
            disabled={!dirty || ttlInvalid || update.isPending}
            onClick={save}
          >
            {update.isPending && <Spinner data-icon="inline-start" />}
            保存修改
          </Button>
        </div>
      </div>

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
