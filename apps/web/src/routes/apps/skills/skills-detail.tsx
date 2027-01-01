// FDE2E Hive web —— 技能详情（/apps/skills/:name，hive-app-integrations S4）
//
// 只有真实对象：元数据 / SKILL.md 原文 / 文件树 / 内容指纹 / 出身履历 / 扫描结论 /
// 获取路径三条。**不显示**版本历史、评分、下载量排行、安装命令，也没有 Agent/MCP/对话/任务入口。
//
// 取数三路独立降级：详情（元数据）失败不拖累正文与文件；文件树凭据不足时给
// 「需申请文件浏览能力」而不是空白；下载走浏览器原生导航（BFF 流式、不落盘）。
import { Link } from "react-router";
import {
  ArrowLeftIcon,
  DownloadIcon,
  FileArchiveIcon,
  FileCodeIcon,
  FileIcon,
  FileTextIcon,
  FolderIcon,
  RadioTowerIcon,
  ShieldAlertIcon,
  ZapIcon,
} from "lucide-react";

import { CopyButton } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useSkillContent, useSkillDetail, useSkillFiles } from "@/lib/skills-hooks";
import {
  deliveryClassLabel,
  fileTreeRows,
  formatBytes,
  isSkillsCredentialError,
  lineageLines,
  scanMeta,
  skillCategory,
  skillsApi,
  skillsErrorInfo,
  type SkillCard,
  type SkillFileEntry,
} from "@/lib/skills-api";
import { toneFor } from "@/lib/status";
import {
  DeliveryBadge,
  FilesCredentialNotice,
  LinesSkeleton,
  MetaRow,
  ScanStatusBadge,
  SkillStateBadge,
  SkillsErrorBlock,
} from "@/routes/apps/skills/skills-shared";

function fileIcon(entry: SkillFileEntry) {
  if (entry.type === "directory") return <FolderIcon aria-hidden />;
  const name = entry.path.toLowerCase();
  if (name.endsWith(".md")) return <FileTextIcon aria-hidden />;
  if (/\.(ts|tsx|js|mjs|cjs|py|sh|go|rs)$/.test(name)) return <FileCodeIcon aria-hidden />;
  return <FileIcon aria-hidden />;
}

function ContentCard({ name }: { name: string }) {
  const query = useSkillContent(name);
  return (
    <Card>
      <CardHeader>
        <CardTitle>SKILL.md</CardTitle>
        <CardDescription>
          技能正文原文。按等宽文本呈现，不做 Markdown 渲染或语法高亮——内容就是它本身。
        </CardDescription>
        <CardAction>
          <Badge variant="outline">只读</Badge>
        </CardAction>
      </CardHeader>
      <CardContent>
        {query.isPending ? (
          <LinesSkeleton rows={10} />
        ) : query.isError ? (
          <ErrorState
            title={skillsErrorInfo(query.error).title}
            message={skillsErrorInfo(query.error).message}
            hint={skillsErrorInfo(query.error).hint}
            code={skillsErrorInfo(query.error).code}
            onRetry={() => void query.refetch()}
          />
        ) : (
          <div className="flex min-w-0 flex-col gap-2">
            <pre className="max-h-128 overflow-auto rounded-lg bg-muted/40 p-3 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap">
              {query.data.content || "（正文为空）"}
            </pre>
            <p className="flex items-center gap-2 text-xs text-muted-foreground">
              <span className="font-mono">
                {query.data.contentHash.slice(0, 24)}
                {query.data.contentHash.length > 24 ? "…" : ""}
              </span>
              <CopyButton value={query.data.contentHash} label="复制正文内容指纹" />
              <span>· {query.data.content.length} 字符</span>
            </p>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

function FilesCard({ name }: { name: string }) {
  const query = useSkillFiles(name);

  if (query.isPending) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>文件</CardTitle>
          <CardDescription>随技能包分发的文件清单（只读）。</CardDescription>
        </CardHeader>
        <CardContent>
          <LinesSkeleton rows={6} />
        </CardContent>
      </Card>
    );
  }

  if (query.isError) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>文件</CardTitle>
          <CardDescription>随技能包分发的文件清单（只读）。</CardDescription>
        </CardHeader>
        <CardContent>
          {isSkillsCredentialError(query.error) ? (
            <FilesCredentialNotice />
          ) : (
            <SkillsErrorBlock error={query.error} onRetry={() => void query.refetch()} />
          )}
        </CardContent>
      </Card>
    );
  }

  const rows = fileTreeRows(query.data.entries);
  return (
    <Card>
      <CardHeader>
        <CardTitle>文件</CardTitle>
        <CardDescription>随技能包分发的文件清单（只读）。</CardDescription>
        <CardAction>
          <span className="text-xs text-muted-foreground tabular-nums">{rows.length} 项</span>
        </CardAction>
      </CardHeader>
      <CardContent>
        {rows.length === 0 ? (
          <EmptyState
            icon={<FolderIcon />}
            title="该技能没有附加文件"
            description="上游只登记了 SKILL.md 之外的零个文件；正文仍可在上方读取。"
          />
        ) : (
          <ul className="flex flex-col gap-0.5">
            {rows.map((entry) => (
              <li
                key={entry.path}
                className="flex min-w-0 items-center gap-2 rounded-md px-1.5 py-1 text-sm hover:bg-muted/40"
                style={{ paddingLeft: `${entry.depth * 12 + 6}px` }}
              >
                <span className="shrink-0 text-muted-foreground [&_svg]:size-3.5">
                  {fileIcon(entry)}
                </span>
                <span className="min-w-0 truncate font-mono text-xs" title={entry.path}>
                  {entry.name}
                </span>
                <span className="ml-auto shrink-0 text-xs text-muted-foreground tabular-nums">
                  {entry.type === "directory" ? "目录" : formatBytes(entry.size)}
                </span>
              </li>
            ))}
          </ul>
        )}
        <p className="mt-2 text-xs text-muted-foreground">
          文件读取使用 Hive 侧只读服务凭据；Hive 不代存技能内容，暂不提供单文件预览。
        </p>
      </CardContent>
    </Card>
  );
}

function MetadataCard({ card }: { card: SkillCard }) {
  const lineage = lineageLines(card.lineage);
  const state = toneFor("skill", card.revokedAt ? "revoked" : card.state);
  const scan = scanMeta(card.exec?.scanned);
  const deps = card.exec?.deps ?? [];

  return (
    <Card>
      <CardHeader>
        <CardTitle>元数据</CardTitle>
        <CardDescription>来自技能包 manifest 的事实，不加工。</CardDescription>
      </CardHeader>
      <CardContent>
        <dl className="flex flex-col gap-2.5">
          <MetaRow label="版本">
            <span className="font-mono">{card.version}</span>
          </MetaRow>
          <MetaRow label="分类">
            <span className="font-mono">{skillCategory(card.name)}</span>
          </MetaRow>
          <MetaRow label="投递方式">
            <DeliveryBadge value={card.deliveryClass} />
          </MetaRow>
          <MetaRow label="许可">{card.license || "未标注"}</MetaRow>
          <MetaRow label="状态">
            <span className="flex flex-wrap items-center gap-1.5">
              <SkillStateBadge card={card} />
              <span className="text-xs text-muted-foreground">{state.description}</span>
            </span>
          </MetaRow>
          <MetaRow label="更新时间">
            <span title={formatDateTime(card.updatedAt, { seconds: true })}>
              {formatDateTime(card.updatedAt)}
              <span className="ml-2 text-xs text-muted-foreground">
                （{formatRelative(card.updatedAt)}）
              </span>
            </span>
          </MetaRow>
          {card.revokedAt ? (
            <>
              <MetaRow label="撤回时间">{formatDateTime(card.revokedAt)}</MetaRow>
              <MetaRow label="撤回原因">{card.revokeReason || "未记录原因"}</MetaRow>
            </>
          ) : null}
          <MetaRow label="内容指纹">
            <span className="flex min-w-0 items-center gap-1.5">
              <span className="min-w-0 truncate font-mono text-xs" title={card.contentHash}>
                {card.contentHash || "未记录"}
              </span>
              {card.contentHash ? (
                <CopyButton value={card.contentHash} label="复制内容指纹" />
              ) : null}
            </span>
          </MetaRow>
          <MetaRow label="可执行物">
            {card.exec?.has_scripts ? (
              <span>
                含脚本
                {deps.length > 0 ? `（依赖 ${deps.length} 项：${deps.join("、")}）` : "（无外部依赖）"}
              </span>
            ) : (
              "纯知识包（不含可执行脚本）"
            )}
          </MetaRow>
          <MetaRow label="扫描结论">
            <span className="flex flex-wrap items-center gap-1.5">
              <ScanStatusBadge exec={card.exec} />
              {card.exec?.scanned?.critical_secrets ? (
                <Badge variant="destructive">含疑似密钥</Badge>
              ) : null}
              {card.exec?.scanned?.ts ? (
                <span className="text-xs text-muted-foreground">
                  {formatDateTime(card.exec.scanned.ts)}
                </span>
              ) : null}
            </span>
          </MetaRow>
          {card.scanFindings && card.scanFindings.length > 0 ? (
            <MetaRow label="扫描发现">
              <span className="text-[var(--color-warning-soft-foreground)]">
                {card.scanFindings.length} 项（治理面可见）
              </span>
            </MetaRow>
          ) : null}
        </dl>

        <Separator className="my-3" />

        <div className="flex flex-col gap-1.5">
          <span className="text-xs text-muted-foreground">出身履历</span>
          {lineage.length === 0 ? (
            <p className="text-sm text-muted-foreground">未记录出身信息（lineage 为空）。</p>
          ) : (
            <ul className="flex flex-col gap-1 text-sm">
              {lineage.map((line) => (
                <li key={line} className="break-words">
                  {line}
                </li>
              ))}
            </ul>
          )}
        </div>

        {scan.tone !== "success" ? (
          <p className="mt-3 flex items-start gap-1.5 text-xs text-muted-foreground">
            <ShieldAlertIcon className="mt-0.5 size-3.5 shrink-0" aria-hidden />
            扫描结论如实展示：{scan.label}。发布门禁以治理面为准，本页不代替治理判断。
          </p>
        ) : null}
      </CardContent>
    </Card>
  );
}

function AcquisitionCard({ card, downloadBlocked }: { card: SkillCard; downloadBlocked: boolean }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>获取路径</CardTitle>
        <CardDescription>技能只有三种取得方式；没有「安装」原语。</CardDescription>
        <CardAction>
          <Badge variant="outline">3 种</Badge>
        </CardAction>
      </CardHeader>
      <CardContent>
        <ol className="flex flex-col gap-3">
          <li className="flex gap-3">
            <span className="mt-0.5 text-muted-foreground">
              <RadioTowerIcon className="size-4" aria-hidden />
            </span>
            <div className="flex min-w-0 flex-col gap-1">
              <span className="text-sm font-medium">订阅同步</span>
              <span className="text-xs text-muted-foreground">
                投递方式为 {deliveryClassLabel(card.deliveryClass)}：由工作区节点按订阅清单同步落盘，
                跟随节点节奏更新，不需要命令行安装步骤。
              </span>
            </div>
          </li>
          <li className="flex gap-3">
            <span className="mt-0.5 text-muted-foreground">
              <FileArchiveIcon className="size-4" aria-hidden />
            </span>
            <div className="flex min-w-0 flex-col gap-1.5">
              <span className="text-sm font-medium">tar.gz 下载</span>
              <span className="text-xs text-muted-foreground">
                整包离线下载：BFF 流式转发、不落盘；下载后可用内容指纹校验完整性。
              </span>
              {downloadBlocked ? (
                <div className="flex flex-col gap-1">
                  <Button variant="outline" size="sm" disabled>
                    <DownloadIcon data-icon="inline-start" />
                    下载 tar.gz
                  </Button>
                  <span className="text-xs text-muted-foreground">
                    需申请文件浏览能力后才能下载（Hive 凭据缺少文件读取权限）。
                  </span>
                </div>
              ) : (
                <div>
                  {/* 下载是浏览器原生导航：用官方 buttonVariants 挂在锚点上，
                      保留 link 语义与 download 属性（Base UI Button 会把锚点变成 role=button）。 */}
                  <a
                    href={skillsApi.downloadUrl(card.name)}
                    download
                    className={buttonVariants({ variant: "outline", size: "sm" })}
                    aria-label={`下载 ${card.name} 的 tar.gz`}
                  >
                    <DownloadIcon data-icon="inline-start" />
                    下载 tar.gz
                  </a>
                </div>
              )}
            </div>
          </li>
          <li className="flex gap-3">
            <span className="mt-0.5 text-muted-foreground">
              <ZapIcon className="size-4" aria-hidden />
            </span>
            <div className="flex min-w-0 flex-col gap-1">
              <span className="text-sm font-medium">按需注入</span>
              <span className="text-xs text-muted-foreground">
                任务引用时把技能内容注入当前环境，不写入全局目录；适合低频或临时场景。
              </span>
            </div>
          </li>
        </ol>
        <p className="mt-3 border-t pt-3 text-xs text-muted-foreground">
          没有安装命令：技能由工作区节点管理，获取路径以上述三条为准。
        </p>
      </CardContent>
    </Card>
  );
}

export function SkillDetailPanel({ name }: { name: string }) {
  const detail = useSkillDetail(name);
  const files = useSkillFiles(name);

  const card = detail.data;
  const filesCredentialBlocked = files.isError && isSkillsCredentialError(files.error);

  return (
    <div className="flex flex-col gap-4" data-skill-detail={name}>
      <PageHeader
        title={<span className="font-mono break-all">{name}</span>}
        meta={
          card
            ? `v${card.version} · ${deliveryClassLabel(card.deliveryClass)}`
            : undefined
        }
        actions={
          <Button variant="outline" render={<Link to="/apps/skills" />} nativeButton={false}>
            <ArrowLeftIcon data-icon="inline-start" />
            返回目录
          </Button>
        }
      />
      {card?.description ? (
        <p className="text-sm leading-relaxed text-pretty break-words text-muted-foreground" data-slot="skill-description">
          {card.description}
        </p>
      ) : null}

      {detail.isPending ? (
        <div className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_20rem]">
          <div className="flex flex-col gap-4">
            <Card>
              <CardContent>
                <LinesSkeleton rows={8} />
              </CardContent>
            </Card>
            <Card>
              <CardContent>
                <LinesSkeleton rows={5} />
              </CardContent>
            </Card>
          </div>
          <Card>
            <CardContent>
              <LinesSkeleton rows={7} />
            </CardContent>
          </Card>
        </div>
      ) : detail.isError ? (
        <SkillsErrorBlock
          error={detail.error}
          onRetry={() => void detail.refetch()}
          actions={
            <Button variant="outline" render={<Link to="/apps/skills" />} nativeButton={false}>
              <ArrowLeftIcon data-icon="inline-start" />
              返回目录
            </Button>
          }
        />
      ) : !card ? null : (
        <>
          <div className="flex flex-wrap items-center gap-1.5">
            <SkillStateBadge card={card} />
            <Badge variant="outline" className="font-mono">
              v{card.version}
            </Badge>
            <DeliveryBadge value={card.deliveryClass} />
            <Badge variant="outline" className="font-mono">
              {card.license || "未标注许可"}
            </Badge>
          </div>

          <div className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_20rem]">
            <div className="flex min-w-0 flex-col gap-4">
              <ContentCard name={name} />
              <FilesCard name={name} />
            </div>
            <div className="flex min-w-0 flex-col gap-4">
              <MetadataCard card={card} />
              <AcquisitionCard card={card} downloadBlocked={filesCredentialBlocked} />
            </div>
          </div>
        </>
      )}
    </div>
  );
}
