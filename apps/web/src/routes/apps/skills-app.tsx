// FDE2E Hive web —— 技能库 /apps/skills（hive-app-integrations S4）
//
// 容器职责（路由契约不变：router.tsx 以 `apps/skills/*` 通配承接）：
// - 能力门 `skills:read`（与 BFF `requireCapability` 一致；直连 URL 也给权限态）；
// - 应用内视图切换：目录 / 治理收件箱 / 使用记录 / 网络与同步（`?view=` 深链可分享）；
// - 详情：`/apps/skills/<name>`，name 是类别树（含斜杠），用通配参数承接。
//
// 治理三视图另外需要 `skills:manage`（BFF 还要求管理员；前端不枚举身份，只认能力）。
import type { ReactNode } from "react";
import { Link, useLocation, useSearchParams } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { PageHeader } from "@/components/blocks/page-header";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { CapabilityDenied, CapabilityGate } from "@/lib/capability-gate";
import { skillsQueryKeys } from "@/lib/skills-hooks";
import { ActivityPanel } from "@/routes/apps/skills/skills-activity";
import { CatalogPanel } from "@/routes/apps/skills/skills-catalog";
import { SkillDetailPanel } from "@/routes/apps/skills/skills-detail";
import { InboxPanel } from "@/routes/apps/skills/skills-inbox";
import { NetworkPanel } from "@/routes/apps/skills/skills-network";
import { RefreshButton } from "@/routes/apps/skills/skills-shared";

const VIEWS = ["catalog", "inbox", "activity", "network"] as const;
type SkillsView = (typeof VIEWS)[number];

const VIEW_META: Record<SkillsView, { title: string; eyebrow: string; refresh: string }> = {
  catalog: { title: "技能库", eyebrow: "应用", refresh: "刷新目录" },
  inbox: { title: "治理收件箱", eyebrow: "应用", refresh: "刷新收件箱" },
  activity: { title: "使用记录", eyebrow: "应用", refresh: "刷新记录" },
  network: { title: "网络与同步", eyebrow: "应用", refresh: "刷新节点" },
};

function parseView(raw: string | null): SkillsView {
  return raw === "inbox" || raw === "activity" || raw === "network" ? raw : "catalog";
}

/** 类别树技能名（可能含 `/`）；通配参数可能已被解码，再解一次是幂等的。 */
function parseSkillName(raw: string | undefined): string {
  if (!raw) return "";
  const trimmed = raw.replace(/^\/+|\/+$/g, "");
  if (!trimmed) return "";
  try {
    return decodeURIComponent(trimmed);
  } catch {
    return trimmed;
  }
}

function SkillsIndex() {
  const [params, setParams] = useSearchParams();
  const view = parseView(params.get("view"));
  const queryClient = useQueryClient();
  const meta = VIEW_META[view];

  const switchView = (next: string) => {
    const target = parseView(next);
    if (target === view) return;
    // 目录是默认视图：清空查询串，而不是写 `?view=catalog`。
    const search = new URLSearchParams();
    if (target !== "catalog") search.set("view", target);
    setParams(search, { replace: false });
  };

  return (
    <div className="flex flex-col gap-4" data-skills-view={view}>
      <PageHeader
        title={meta.title}
        description={
          view === "catalog"
            ? "企业能力资产库：查找、判断与取得技能包，并查看它的来源、指纹与扫描结论。"
            : view === "inbox"
              ? "待发布、反馈与缺口三块治理事实；写操作尚未接入，当前只读。"
              : view === "activity"
                ? "账本事件流：谁在什么时间取得了什么技能，以及消费计数。"
                : "节点身份与对等节点关系；指纹用于校验节点身份。"
        }
        actions={
          <RefreshButton
            label={meta.refresh}
            onClick={() => void queryClient.invalidateQueries({ queryKey: skillsQueryKeys.all })}
          />
        }
      />

      <Tabs value={view} onValueChange={switchView}>
        <TabsList variant="line" aria-label="技能库视图" className="max-w-full">
          <TabsTrigger value="catalog">目录</TabsTrigger>
          <TabsTrigger value="inbox">治理收件箱</TabsTrigger>
          <TabsTrigger value="activity">使用记录</TabsTrigger>
          <TabsTrigger value="network">网络与同步</TabsTrigger>
        </TabsList>

        <TabsContent value="catalog">
          <CatalogPanel />
        </TabsContent>

        <TabsContent value="inbox">
          <CapabilityGate
            need="skills:manage"
            fallback={
              <CapabilityDenied
                need="skills:manage"
                title="治理收件箱需要治理能力"
                description="查看待发布、反馈与缺口需要「技能治理」能力；请联系管理员为你的账号开通。目录浏览不受影响。"
                action={
                  <Button variant="outline" render={<Link to="/apps/skills" />} nativeButton={false}>
                    返回技能目录
                  </Button>
                }
              />
            }
          >
            <InboxPanel />
          </CapabilityGate>
        </TabsContent>

        <TabsContent value="activity">
          <CapabilityGate
            need="skills:manage"
            fallback={
              <CapabilityDenied
                need="skills:manage"
                title="使用记录需要治理能力"
                description="账本事件包含消费与治理事实，需要「技能治理」能力；请联系管理员开通。"
                action={
                  <Button variant="outline" render={<Link to="/apps/skills" />} nativeButton={false}>
                    返回技能目录
                  </Button>
                }
              />
            }
          >
            <ActivityPanel />
          </CapabilityGate>
        </TabsContent>

        <TabsContent value="network">
          <CapabilityGate
            need="skills:manage"
            fallback={
              <CapabilityDenied
                need="skills:manage"
                title="网络与同步需要治理能力"
                description="节点身份与 peer 关系属于治理面，需要「技能治理」能力；请联系管理员开通。"
                action={
                  <Button variant="outline" render={<Link to="/apps/skills" />} nativeButton={false}>
                    返回技能目录
                  </Button>
                }
              />
            }
          >
            <NetworkPanel />
          </CapabilityGate>
        </TabsContent>
      </Tabs>
    </div>
  );
}

/**
 * 容器内部承接子路径：`/apps/skills` → 五视图；`/apps/skills/<name>` → 详情。
 * 直接解析 pathname 而非嵌套 `<Routes>`：通配路由的 base 由外层 `router.tsx` 提供，
 * 解析相对路径能把「类别树名字含斜杠」「独立挂载（测试）」两种情况收敛到同一逻辑。
 */
function SkillsSurface() {
  const location = useLocation();
  const base = "/apps/skills";
  const rest = location.pathname.startsWith(base) ? location.pathname.slice(base.length) : "";
  const name = parseSkillName(rest);
  return name ? <SkillDetailPanel name={name} /> : <SkillsIndex />;
}

/** 能力门外的壳：保留页头，让「权限不足/加载中」也有页面身份（不白屏、不跳走）。 */
function SkillsGateShell({ children }: { children?: ReactNode }) {
  return (
    <div className="flex flex-col gap-4" data-app="skills">
      <PageHeader
        title="技能库"
        description="企业能力资产库：查找、判断与取得技能包，并查看它的来源、指纹与扫描结论。"
      />
      {children}
    </div>
  );
}

function SkillsLoadingShell() {
  return (
    <SkillsGateShell>
      <div className="flex flex-col gap-3" role="status" aria-label="技能库加载中">
        <Skeleton className="h-8 w-64" />
        <Skeleton className="h-40 w-full rounded-xl" />
      </div>
    </SkillsGateShell>
  );
}

export function SkillsApp() {
  return (
    <CapabilityGate
      need="skills:read"
      pendingFallback={<SkillsLoadingShell />}
      fallback={
        <SkillsGateShell>
          <CapabilityDenied need="skills:read" />
        </SkillsGateShell>
      }
    >
      <div className="flex flex-col gap-4" data-app="skills">
        <SkillsSurface />
      </div>
    </CapabilityGate>
  );
}
