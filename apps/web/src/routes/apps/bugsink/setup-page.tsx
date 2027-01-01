// FDE2E Hive web —— 错误监控 · 接入向导（/apps/bugsink/setup，hive-app-integrations B5）
//
// 步骤工作流（change feat-hive-bugsink-setup-steps）：页面级共享 `Steps`（variant="default"）三步：
//   project（选择项目）→ dsn（复制 DSN，`GET /api/apps/bugsink/setup/{project}`，仅 `bugtracker:manage`）
//   → sdk（把 DSN 写进 Sentry 兼容 SDK 的初始化配置）。
// 步骤状态机由本组件持有（step + 已选项目/语言）；已完成步经 Steps 回跳且保留状态；每步只聚焦一个动作，
// 不再手写编号圆圈与平铺三张 Card。`?project=` 仍是唯一 URL 状态（默认选第一项、切换写 URL）。
//
// 边界（不编造）：
// - BFF 没有「创建项目」接口（上游只有网页会话），所以本页**只选已有项目**，并说明项目在上游建；
// - 不显示第三方彩色 logo（只用 lucide 单色图标）；不编造安装命令（只给官方 SDK 的 init 片段，
//   安装方式指向各 SDK 官方文档）；
// - 不再造「发送测试事件 / 验证成功」链路（BFF 未提供测试摄入接口），改为说明首个事件的观察方式。
import { useEffect, useState, type ReactNode } from "react";
import {
  ArrowLeftIcon,
  ArrowRightIcon,
  ChevronRightIcon,
  FileCodeIcon,
  GlobeIcon,
  KeyRoundIcon,
  PackageIcon,
  RefreshCcwIcon,
  ServerIcon,
  ShieldAlertIcon,
  WaypointsIcon,
} from "lucide-react";
import { Link, useSearchParams } from "react-router";

import { CopyButton } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorBlock } from "@/components/blocks/error-block";
import { PageHeader } from "@/components/blocks/page-header";
import { Steps, type StepItem } from "@/components/blocks/steps";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useBugsinkProjects, useBugsinkSetup } from "@/lib/bugsink-hooks";
import { CapabilityDenied, CapabilityGate } from "@/lib/capability-gate";
import { cn } from "@/lib/utils";
import { PlainTextBlock } from "@/routes/apps/bugsink/bugsink-shared";

const MANAGE_NEED = "bugtracker:manage";

/** 窄屏（<md）与粗指针触控的 44px 触控目标（与 Steps 迁移口径一致）。 */
const TOUCH = "max-md:h-11 pointer-coarse:h-11";

const STEP_PROJECT = "project";
const STEP_DSN = "dsn";
const STEP_SDK = "sdk";
type StepId = typeof STEP_PROJECT | typeof STEP_DSN | typeof STEP_SDK;

const STEPS: readonly StepItem[] = [
  { id: STEP_PROJECT, title: "选择项目" },
  { id: STEP_DSN, title: "复制 DSN" },
  { id: STEP_SDK, title: "写进 SDK 初始化配置" },
];

function resolveStep(raw: string): StepId {
  if (raw === STEP_DSN || raw === STEP_SDK) return raw;
  return STEP_PROJECT;
}

type SdkLanguage = "browser" | "node" | "python" | "go";

const SDK_LANGUAGES: ReadonlyArray<{
  id: SdkLanguage;
  label: string;
  title: string;
  description: string;
  icon: typeof GlobeIcon;
}> = [
  {
    id: "browser",
    label: "浏览器",
    title: "浏览器 JavaScript",
    description: "浏览器端脚本与单页应用",
    icon: GlobeIcon,
  },
  {
    id: "node",
    label: "Node.js",
    title: "Node.js",
    description: "服务端渲染与 BFF 运行时",
    icon: ServerIcon,
  },
  {
    id: "python",
    label: "Python",
    title: "Python",
    description: "脚本、任务与服务",
    icon: FileCodeIcon,
  },
  {
    id: "go",
    label: "Go",
    title: "Go",
    description: "网关与高并发服务",
    icon: PackageIcon,
  },
];

/** 只给「初始化片段」：安装命令一律指向官方文档，不在页面上编造。 */
function snippetFor(language: SdkLanguage, dsn: string): string {
  switch (language) {
    case "browser":
      return `import * as Sentry from "@sentry/browser";

Sentry.init({
  dsn: "${dsn}",
  environment: "production",
});`;
    case "node":
      return `import * as Sentry from "@sentry/node";

Sentry.init({
  dsn: "${dsn}",
  environment: "production",
});`;
    case "python":
      return `import sentry_sdk

sentry_sdk.init(
    dsn="${dsn}",
    environment="production",
)`;
    case "go":
      return `import "github.com/getsentry/sentry-go"

sentry.Init(sentry.ClientOptions{
    Dsn:         "${dsn}",
    Environment: "production",
})`;
  }
}

export function BugsinkSetupPage() {
  return (
    <div className="flex flex-col gap-4" data-app="bugsink" data-screen="setup">
      <CapabilityGate
        need="bugtracker:read"
        fallback={
          <CapabilityDenied
            need="bugtracker:read"
            title="当前账号没有错误监控权限"
            description="接入向导需要「读取错误监控」能力，请联系管理员为你的账号开通后重试。"
          />
        }
      >
        <CapabilityGate
          need={MANAGE_NEED}
          fallback={
            <CapabilityDenied
              need={MANAGE_NEED}
              title="接入信息仅管理员可见"
              description="DSN 属于应用接入凭据：需要「管理错误监控」能力（且账号为管理员）。请联系管理员在 Hive 侧完成接入配置。"
              action={
                <Button
                  variant="outline"
                  className={TOUCH}
                  render={<Link to="/apps/bugsink" />}
                  nativeButton={false}
                >
                  <ArrowLeftIcon data-icon="inline-start" />
                  返回项目列表
                </Button>
              }
            />
          }
        >
          <BugsinkSetupView />
        </CapabilityGate>
      </CapabilityGate>
    </div>
  );
}

/** 向导主体：项目/DSN 查询只在本组件挂载（无 manage 能力时不发 setup 请求）。 */
function BugsinkSetupView() {
  const [params, setParams] = useSearchParams();
  const projects = useBugsinkProjects();
  const projectList = projects.data?.items ?? [];

  const queryProject = params.get("project") ?? "";
  const [project, setProject] = useState(queryProject);
  const [language, setLanguage] = useState<SdkLanguage>("browser");
  const [step, setStep] = useState<StepId>(STEP_PROJECT);

  /* 默认选第一个项目（只在本页状态里；写 URL 便于把向导链接发给同事）。 */
  useEffect(() => {
    if (project || projectList.length === 0) return;
    setProject(String(projectList[0].id));
  }, [project, projectList]);

  useEffect(() => {
    if (!project) return;
    if ((params.get("project") ?? "") === project) return;
    const next = new URLSearchParams(params);
    next.set("project", project);
    setParams(next, { replace: true });
  }, [project, params, setParams]);

  const setup = useBugsinkSetup(project || null, true);
  const snippets = setup.data
    ? SDK_LANGUAGES.map((item) => ({ ...item, code: snippetFor(item.id, setup.data.dsn) }))
    : [];

  /* 可达性：项目必须已加载且命中列表；DSN 成功加载后才允许进入 SDK 步。
     步内状态与页脚按钮用同一判据（disabled + goStep 双保险），也防了异步回落。 */
  const selectedProject = projectList.find((item) => String(item.id) === project);
  const projectReady = !projects.isPending && !projects.isError && Boolean(selectedProject);
  const dsnReady = !setup.isPending && !setup.isError && setup.data !== undefined;
  const canEnterDsn = projectReady;
  const canEnterSdk = canEnterDsn && dsnReady;

  let currentStep: StepId = step;
  if (currentStep !== STEP_PROJECT && !canEnterDsn) currentStep = STEP_PROJECT;
  if (currentStep === STEP_SDK && !canEnterSdk) currentStep = STEP_DSN;

  const goStep = (raw: string) => {
    const next = resolveStep(raw);
    if (next === STEP_PROJECT) {
      setStep(STEP_PROJECT);
      return;
    }
    if (next === STEP_DSN) {
      if (canEnterDsn) setStep(STEP_DSN);
      return;
    }
    if (canEnterSdk) setStep(STEP_SDK);
  };

  let footer: ReactNode;
  if (currentStep === STEP_PROJECT) {
    footer = (
      <Button
        onClick={() => goStep(STEP_DSN)}
        disabled={!canEnterDsn}
        className={cn(TOUCH, "sm:ml-auto")}
      >
        下一步
        <ArrowRightIcon data-icon="inline-end" aria-hidden />
      </Button>
    );
  } else if (currentStep === STEP_DSN) {
    footer = (
      <>
        <Button variant="ghost" onClick={() => goStep(STEP_PROJECT)} className={TOUCH}>
          <ArrowLeftIcon data-icon="inline-start" aria-hidden />
          上一步
        </Button>
        <Button onClick={() => goStep(STEP_SDK)} disabled={!canEnterSdk} className={TOUCH}>
          下一步
          <ArrowRightIcon data-icon="inline-end" aria-hidden />
        </Button>
      </>
    );
  } else {
    footer = (
      <>
        <Button variant="ghost" onClick={() => goStep(STEP_DSN)} className={TOUCH}>
          <ArrowLeftIcon data-icon="inline-start" aria-hidden />
          上一步
        </Button>
        <Button
          className={TOUCH}
          render={
            <Link
              to={
                project
                  ? `/apps/bugsink/issues?project=${encodeURIComponent(project)}`
                  : "/apps/bugsink/issues"
              }
            />
          }
          nativeButton={false}
        >
          去问题列表看看
          <ChevronRightIcon data-icon="inline-end" aria-hidden />
        </Button>
      </>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="接入向导"
        actions={
          <Button
            variant="outline"
            className={TOUCH}
            render={<Link to="/apps/bugsink" />}
            nativeButton={false}
          >
            <ArrowLeftIcon data-icon="inline-start" />
            返回项目列表
          </Button>
        }
      />

      <Steps
        steps={STEPS}
        current={currentStep}
        onStepChange={goStep}
        ariaLabel="接入向导步骤"
        footer={footer}
      >
        {currentStep === STEP_PROJECT ? (
          projects.isError ? (
            <ErrorBlock
              error={projects.error}
              title="项目列表暂时无法加载"
              message="读取项目失败，无法确定可接入的项目；可重试后继续。"
              actions={
                <Button className={TOUCH} onClick={() => void projects.refetch()}>
                  <RefreshCcwIcon data-icon="inline-start" />
                  重试
                </Button>
              }
            />
          ) : projects.isPending ? (
            <div
              role="status"
              aria-label="项目加载中"
              className="flex flex-wrap items-center gap-2"
            >
              <Skeleton className="h-10 w-full rounded-lg sm:w-72" />
              <Skeleton className="h-4 w-24" />
            </div>
          ) : projectList.length === 0 ? (
            <EmptyState
              icon={<WaypointsIcon />}
              title="还没有可接入的项目"
              description="项目在上游错误监控里创建（Hive 不代建项目）；创建完成后回到这里取 DSN。"
              action={
                <Button variant="outline" className={TOUCH} onClick={() => void projects.refetch()}>
                  <RefreshCcwIcon data-icon="inline-start" />
                  刷新项目
                </Button>
              }
              secondaryAction={
                <Button
                  className={TOUCH}
                  render={<Link to="/apps/bugsink" />}
                  nativeButton={false}
                >
                  查看项目列表
                </Button>
              }
            />
          ) : (
            <div className="flex flex-wrap items-center gap-2">
              <Select
                value={project}
                onValueChange={(value) => setProject(String(value))}
                items={projectList.map((item) => ({ label: item.name, value: String(item.id) }))}
              >
                <SelectTrigger className="w-full sm:w-72" aria-label="选择要接入的项目">
                  <SelectValue placeholder="选择项目" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {projectList.map((item) => (
                      <SelectItem key={item.id} value={String(item.id)}>
                        {item.name}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
              <span className="font-mono text-xs text-muted-foreground">
                {selectedProject?.slug ?? ""}
              </span>
            </div>
          )
        ) : currentStep === STEP_DSN ? (
          setup.isError ? (
            <ErrorBlock
              error={setup.error}
              title="DSN 暂时读不到"
              message="接入信息读取失败；项目本身不受影响，可重试。"
              actions={
                <Button className={TOUCH} onClick={() => void setup.refetch()}>
                  <RefreshCcwIcon data-icon="inline-start" />
                  重试
                </Button>
              }
            />
          ) : setup.isPending || !setup.data ? (
            <div className="flex flex-col gap-2" role="status" aria-label="DSN 加载中">
              <Skeleton className="h-10 w-full rounded-lg" />
              <Skeleton className="h-4 w-48" />
            </div>
          ) : (
            <div className="flex flex-col gap-2">
              <div className="flex flex-wrap items-center gap-2 rounded-lg bg-muted/50 px-3 py-2">
                <KeyRoundIcon className="size-4 shrink-0 text-muted-foreground" />
                <code className="min-w-0 flex-1 break-all font-mono text-xs">
                  {setup.data.dsn}
                </code>
                <CopyButton
                  value={setup.data.dsn}
                  label="复制 DSN"
                  showLabel
                  size="sm"
                  variant="outline"
                  className={TOUCH}
                />
              </div>
              <p className="text-xs text-muted-foreground">
                项目 slug：<span className="font-mono">{setup.data.slug}</span>
                {" · "}
                DSN 会出现在客户端代码里，这是上报端点的正常形态；请勿把它当成写入凭据。
              </p>
            </div>
          )
        ) : setup.data ? (
          <>
            <p className="text-xs text-muted-foreground">
              安装方式见各 SDK 官方文档；本页不提供安装命令。
            </p>

            <Tabs
              value={language}
              onValueChange={(value) => setLanguage(String(value) as SdkLanguage)}
            >
              <TabsList
                variant="line"
                aria-label="SDK 语言"
                className="max-md:h-12 max-md:w-full max-md:justify-start"
              >
                {SDK_LANGUAGES.map((item) => (
                  <TabsTrigger key={item.id} value={item.id} className={TOUCH}>
                    {item.label}
                  </TabsTrigger>
                ))}
              </TabsList>
              {snippets.map((item) => {
                const Icon = item.icon;
                return (
                  <TabsContent
                    key={item.id}
                    value={item.id}
                    className="flex flex-col gap-2 pt-3"
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="flex items-center gap-1.5 text-sm font-medium">
                        <Icon className="size-4 text-muted-foreground" />
                        {item.title}
                      </span>
                      <span className="text-xs text-muted-foreground">{item.description}</span>
                      <CopyButton
                        value={item.code}
                        label="复制初始化片段"
                        showLabel
                        size="sm"
                        variant="outline"
                        className={cn("ml-auto", TOUCH)}
                      />
                    </div>
                    <PlainTextBlock maxHeight="md">{item.code}</PlainTextBlock>
                  </TabsContent>
                );
              })}
            </Tabs>

            <Alert>
              <ShieldAlertIcon />
              <AlertTitle>如何确认接入成功</AlertTitle>
              <AlertDescription>
                SDK 重新部署后，应用的下一个异常会出现在该项目的「未处理」列表里；Hive 没有
                「发送测试事件」接口，请不要用假事件验证链路。
              </AlertDescription>
            </Alert>
          </>
        ) : null}
      </Steps>
    </div>
  );
}
