// FDE2E Hive web —— 错误监控 · 接入向导（/apps/bugsink/setup，hive-app-integrations B5）
//
// 三步：选项目 → 取 DSN（`GET /api/apps/bugsink/setup/{project}`，仅 `bugtracker:manage`）
// → 把 DSN 写进 Sentry 兼容 SDK 的初始化配置。
//
// 边界（不编造）：
// - BFF 没有「创建项目」接口（上游只有网页会话），所以本页**只选已有项目**，并说明项目在上游建；
// - 不显示第三方彩色 logo（只用 lucide 单色图标）；不编造安装命令（只给官方 SDK 的 init 片段，
//   安装方式指向各 SDK 官方文档）；
// - 不再造「发送测试事件 / 验证成功」链路（BFF 未提供测试摄入接口），改为说明首个事件的观察方式。
import { useEffect, useState } from "react";
import {
  ArrowLeftIcon,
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
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
import { PlainTextBlock } from "@/routes/apps/bugsink/bugsink-shared";

const MANAGE_NEED = "bugtracker:manage";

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
                <Button variant="outline" render={<Link to="/apps/bugsink" />} nativeButton={false}>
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

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
                title="接入向导"
            description="选一个项目，把 DSN 写进 Sentry 兼容 SDK 的初始化配置，应用启动后异常就会归入该项目。"
            actions={
              <Button variant="outline" render={<Link to="/apps/bugsink" />} nativeButton={false}>
                <ArrowLeftIcon data-icon="inline-start" />
                返回项目列表
              </Button>
            }
          />

          {projects.isError ? (
            <ErrorBlock
              error={projects.error}
              title="项目列表暂时无法加载"
              message="读取项目失败，无法确定可接入的项目；可重试后继续。"
              actions={
                <Button onClick={() => void projects.refetch()}>
                  <RefreshCcwIcon data-icon="inline-start" />
                  重试
                </Button>
              }
            />
          ) : projects.isPending ? (
            <div className="flex flex-col gap-4">
              <Skeleton className="h-40 w-full rounded-xl" />
              <Skeleton className="h-56 w-full rounded-xl" />
            </div>
          ) : projectList.length === 0 ? (
            <EmptyState
              icon={<WaypointsIcon />}
              title="还没有可接入的项目"
              description="项目在上游错误监控里创建（Hive 不代建项目）；创建完成后回到这里取 DSN。"
              action={
                <Button variant="outline" onClick={() => void projects.refetch()}>
                  <RefreshCcwIcon data-icon="inline-start" />
                  刷新项目
                </Button>
              }
              secondaryAction={
                <Button render={<Link to="/apps/bugsink" />} nativeButton={false}>
                  查看项目列表
                </Button>
              }
            />
          ) : (
            <div className="flex flex-col gap-4">
              <Card>
                <CardHeader>
                  <CardTitle className="flex items-center gap-2">
                    <span className="flex size-6 items-center justify-center rounded-full bg-muted text-xs font-medium text-muted-foreground">
                      1
                    </span>
                    选择项目
                  </CardTitle>
                  <CardDescription>
                    事件按项目归档；一个项目对应一份 DSN，多个应用建议分开建项目。
                  </CardDescription>
                </CardHeader>
                <CardContent className="flex flex-wrap items-center gap-2">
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
                    {projectList.find((item) => String(item.id) === project)?.slug ?? ""}
                  </span>
                </CardContent>
              </Card>

              <Card>
                <CardHeader>
                  <CardTitle className="flex items-center gap-2">
                    <span className="flex size-6 items-center justify-center rounded-full bg-muted text-xs font-medium text-muted-foreground">
                      2
                    </span>
                    复制 DSN
                  </CardTitle>
                  <CardDescription>
                    DSN 只用于事件上报，不含其它凭据；Hive 不写日志、不在列表接口返回。
                  </CardDescription>
                </CardHeader>
                <CardContent>
                  {setup.isError ? (
                    <ErrorBlock
                      error={setup.error}
                      title="DSN 暂时读不到"
                      message="接入信息读取失败；项目本身不受影响，可重试。"
                      actions={
                        <Button onClick={() => void setup.refetch()}>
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
                        />
                      </div>
                      <p className="text-xs text-muted-foreground">
                        项目 slug：<span className="font-mono">{setup.data.slug}</span>
                        {" · "}
                        DSN 会出现在客户端代码里，这是上报端点的正常形态；请勿把它当成写入凭据。
                      </p>
                    </div>
                  )}
                </CardContent>
              </Card>

              <Card>
                <CardHeader>
                  <CardTitle className="flex items-center gap-2">
                    <span className="flex size-6 items-center justify-center rounded-full bg-muted text-xs font-medium text-muted-foreground">
                      3
                    </span>
                    写进 SDK 初始化配置
                  </CardTitle>
                  <CardDescription>
                    Bugsink 兼容 Sentry 协议：用你项目语言的官方 Sentry SDK 即可。下面只有
                    init 片段，安装方式见各 SDK 官方文档（本页不提供安装命令）。
                  </CardDescription>
                </CardHeader>
                <CardContent>
                  {setup.isError ? (
                    <p className="text-sm text-muted-foreground">
                      DSN 还没有取到，先在上一步重试；片段会带上真实 DSN，这里不展示占位值。
                    </p>
                  ) : setup.isPending || !setup.data ? (
                    <Skeleton className="h-64 w-full rounded-xl" />
                  ) : (
                    <Tabs
                      value={language}
                      onValueChange={(value) => setLanguage(String(value) as SdkLanguage)}
                    >
                      <TabsList variant="line" aria-label="SDK 语言">
                        {SDK_LANGUAGES.map((item) => (
                          <TabsTrigger key={item.id} value={item.id}>
                            {item.label}
                          </TabsTrigger>
                        ))}
                      </TabsList>
                      {snippets.map((item) => {
                        const Icon = item.icon;
                        return (
                          <TabsContent key={item.id} value={item.id} className="flex flex-col gap-2 pt-3">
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
                                className="ml-auto"
                              />
                            </div>
                            <PlainTextBlock maxHeight="md">{item.code}</PlainTextBlock>
                          </TabsContent>
                        );
                      })}
                    </Tabs>
                  )}

                  <Alert className="mt-4">
                    <ShieldAlertIcon />
                    <AlertTitle>如何确认接入成功</AlertTitle>
                    <AlertDescription>
                      SDK 重新部署后，应用的下一个异常会出现在该项目的「未处理」列表里；Hive 没有
                      「发送测试事件」接口，请不要用假事件验证链路。
                    </AlertDescription>
                  </Alert>

                  <div className="mt-4 flex flex-wrap items-center gap-2">
                    <Button
                      variant="outline"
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
                      <ChevronRightIcon data-icon="inline-end" />
                    </Button>
                  </div>
                </CardContent>
              </Card>
            </div>
          )}
    </div>
  );
}
