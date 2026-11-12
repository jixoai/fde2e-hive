// FDE2E Hive web —— 错误监控 · 项目列表（/apps/bugsink，hive-app-integrations B4）
//
// 形态：PageHeader（标题/目的/主操作「查看全部问题」）→ Toolbar（搜索/刷新）→
// 官方 Table（桌面，行高 53）或 390 卡片列表 → 页脚计数。
// 五态：加载骨架同形、空态带主操作、错误可重试、无权限就地说明、成功行内跳转。
//
// 数据契约：`GET /api/apps/bugsink/projects`（id/slug/name/visibility/事件计数）。
// 计数口径由 BFF 原样给出：`digestedEventCount`＝归并后次数，`storedEventCount`＝仍落库的
// 事件数（可能被驱逐）；两者含义不同，不合并成一个「事件数」。
import { useState } from "react";
import { BugIcon, ChevronRightIcon, RefreshCcwIcon, SearchIcon, WaypointsIcon } from "lucide-react";
import { Link, useNavigate, useSearchParams } from "react-router";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorBlock } from "@/components/blocks/error-block";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Item, ItemActions, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useIsMobile } from "@/hooks/use-mobile";
import type { BugsinkProject } from "@/lib/bugsink-api";
import { useBugsinkProjects } from "@/lib/bugsink-hooks";
import { CapabilityDenied, CapabilityGate } from "@/lib/capability-gate";
import { formatCount, visibilityLabel } from "@/routes/apps/bugsink/bugsink-shared";

const READ_NEED = "bugtracker:read";

/** 项目 → issue 列表（project 用 id，BFF 同时接受 id 与 slug）。 */
export function issuesPathForProject(project: BugsinkProject): string {
  return `/apps/bugsink/issues?project=${project.id}`;
}

function matches(project: BugsinkProject, keyword: string): boolean {
  if (!keyword) return true;
  const haystack = `${project.name} ${project.slug} ${project.visibility}`.toLowerCase();
  return haystack.includes(keyword.toLowerCase());
}

export function BugsinkProjectsPage() {
  return (
    <div className="flex flex-col gap-4" data-app="bugsink" data-screen="projects">
      <CapabilityGate
        need={READ_NEED}
        fallback={
          <CapabilityDenied
            need={READ_NEED}
            title="当前账号没有错误监控权限"
            description="错误监控按能力开放：需要「读取错误监控」能力，请联系管理员为你的账号开通后重试。"
          />
        }
      >
        <ProjectsView />
      </CapabilityGate>
    </div>
  );
}

/** 项目列表主体：查询只在本组件挂载（无读权限时不发项目请求）。 */
function ProjectsView() {
  const isMobile = useIsMobile();
  const navigate = useNavigate();
  const [params, setParams] = useSearchParams();
  const query = params.get("q") ?? "";
  const [searchInput, setSearchInput] = useState(query);

  const projects = useBugsinkProjects();
  const items = projects.data?.items ?? [];
  const rows = items.filter((project) => matches(project, query));

  const commitSearch = (value: string) => {
    setSearchInput(value);
    const next = new URLSearchParams(params);
    if (value.trim()) next.set("q", value.trim());
    else next.delete("q");
    setParams(next, { replace: true });
  };

  const emptyView = (
    <EmptyState
      className="border-0"
      icon={<BugIcon />}
      title={query ? "没有匹配的项目" : "还没有错误监控项目"}
      description={
        query
          ? "调整搜索词，或清空后查看全部项目。"
          : "项目在上游错误监控里创建；Hive 只读取并分诊。若刚完成接入，稍后刷新即可看到项目。"
      }
      action={
        query ? (
          <Button variant="outline" onClick={() => commitSearch("")}>
            清空搜索
          </Button>
        ) : (
          <Button
            render={<Link to="/apps/bugsink/setup" />}
            nativeButton={false}
          >
            <WaypointsIcon data-icon="inline-start" />
            查看接入指引
          </Button>
        )
      }
      secondaryAction={
        query ? undefined : (
          <Button variant="outline" onClick={() => void projects.refetch()}>
            刷新项目
          </Button>
        )
      }
    />
  );

  const content = (
    <>
      <PageHeader
        title="错误监控"
        description="接入点上报的异常按项目归档：先看最近的项目，再进入问题列表按状态分诊。"
        actions={
          <>
            <Button render={<Link to="/apps/bugsink/issues" />} nativeButton={false}>
              查看全部问题
            </Button>
            <Button
              variant="outline"
              render={<Link to="/apps/bugsink/setup" />}
              nativeButton={false}
            >
              接入指引
            </Button>
          </>
        }
      />
      <ListPageLayout
        toolbar={
          <Toolbar>
            <InputGroup className="w-full sm:w-72">
              <InputGroupAddon>
                <SearchIcon />
              </InputGroupAddon>
              <InputGroupInput
                aria-label="搜索项目"
                placeholder="搜索项目名、slug 或可见性"
                value={searchInput}
                onChange={(event) => commitSearch(event.target.value)}
              />
            </InputGroup>
            <Button
              variant="outline"
              className="ml-auto"
              onClick={() => void projects.refetch()}
              disabled={projects.isFetching}
            >
              {projects.isFetching ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <RefreshCcwIcon data-icon="inline-start" />
              )}
              刷新
            </Button>
          </Toolbar>
        }
        isEmpty={items.length === 0}
        footer={
          <p className="text-xs text-muted-foreground">
            共 {formatCount(items.length)} 个项目
            {query ? ` · 匹配 ${formatCount(rows.length)} 个` : ""} · 数据来自 Bugsink
          </p>
        }
      >
        {projects.isError ? (
          <ErrorBlock
            error={projects.error}
            title="错误监控暂时无法加载"
            message="项目列表读取失败；不影响 Hive 其它功能，可稍后重试。"
            actions={
              <>
                <Button onClick={() => void projects.refetch()}>
                  <RefreshCcwIcon data-icon="inline-start" />
                  重试
                </Button>
                <Button variant="outline" render={<Link to="/apps/bugsink/setup" />} nativeButton={false}>
                  查看接入指引
                </Button>
              </>
            }
          />
        ) : isMobile ? (
          projects.isPending ? (
            <MobileCardSkeleton />
          ) : rows.length === 0 ? (
            emptyView
          ) : (
            <MobileCardList>
              {rows.map((project) => (
                <Item variant="outline" key={project.id}>
                  <ItemContent className="min-w-0">
                    <ItemTitle className="min-w-0 truncate">
                      <Link
                        to={issuesPathForProject(project)}
                        className="underline-offset-4 hover:underline"
                      >
                        {project.name}
                      </Link>
                    </ItemTitle>
                    <ItemDescription>
                      <span className="font-mono text-xs">{project.slug}</span>
                      {" · "}
                      {visibilityLabel(project.visibility)}
                    </ItemDescription>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                      <span className="tabular-nums">
                        归并 {formatCount(project.digestedEventCount)} 次
                      </span>
                      <span className="tabular-nums">
                        落库 {formatCount(project.storedEventCount)} 条
                      </span>
                    </div>
                  </ItemContent>
                  <ItemActions>
                    <Button
                      variant="ghost"
                      size="icon-lg"
                      aria-label={`查看 ${project.name} 的问题`}
                      render={<Link to={issuesPathForProject(project)} />}
                      nativeButton={false}
                    >
                      <ChevronRightIcon />
                    </Button>
                  </ItemActions>
                </Item>
              ))}
            </MobileCardList>
          )
        ) : (
          <div className="overflow-hidden rounded-lg border">
            <Table className="table-fixed">
              <TableCaption className="sr-only">错误监控项目列表</TableCaption>
              <TableHeader className="bg-muted">
                <TableRow>
                  <TableHead scope="col">项目</TableHead>
                  <TableHead scope="col" className="w-24 max-xl:hidden">
                    可见性
                  </TableHead>
                  <TableHead scope="col" className="w-28 text-right">
                    归并事件
                  </TableHead>
                  <TableHead scope="col" className="w-28 max-xl:hidden text-right">
                    落库事件
                  </TableHead>
                  <TableHead scope="col" className="w-12">
                    <span className="sr-only">操作</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {projects.isPending ? (
                  <TableSkeletonRows columns={5} twoLineFirstCell />
                ) : rows.length === 0 ? (
                  <TableStateRow columns={5}>{emptyView}</TableStateRow>
                ) : (
                  rows.map((project) => (
                    <TableRow
                      key={project.id}
                      className="group cursor-pointer"
                      onClick={() => navigate(issuesPathForProject(project))}
                    >
                      <TableCell>
                        {/* 两行主标识（名称 + slug）：单行 53 密度与问题列表同节奏（VISUAL-CONTRACT §3.2）。 */}
                        <div className="flex min-w-0 flex-col">
                          <Link
                            to={issuesPathForProject(project)}
                            className="truncate font-medium underline-offset-4 hover:underline"
                            onClick={(event) => event.stopPropagation()}
                          >
                            {project.name}
                          </Link>
                          <span className="truncate font-mono text-xs text-muted-foreground">
                            {project.slug}
                          </span>
                        </div>
                      </TableCell>
                      <TableCell className="max-xl:hidden">
                        <Badge variant="outline" className="font-normal">
                          {visibilityLabel(project.visibility)}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatCount(project.digestedEventCount)}
                      </TableCell>
                      <TableCell
                        className="max-xl:hidden text-right tabular-nums text-muted-foreground"
                        title="仍可点开的事件数；上游可能已驱逐旧事件"
                      >
                        {formatCount(project.storedEventCount)}
                      </TableCell>
                      <TableCell>
                        <div className="flex justify-end">
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            aria-label={`查看 ${project.name} 的问题`}
                            render={<Link to={issuesPathForProject(project)} />}
                            nativeButton={false}
                            onClick={(event) => event.stopPropagation()}
                          >
                            <ChevronRightIcon />
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>
        )}
      </ListPageLayout>
    </>
  );

  return content;
}
