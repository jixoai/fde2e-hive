// FDE2E Hive web —— 管理端「应用目录」/apps（外部应用链接目录）
//
// Owner 2027-01-02：「我们自己 hive 的子应用不应该列出来吧。这里应该只提供外部的应用链接。
// 比如 chat.fde2e.com，token-api.fde2e.com，应用目录主要是提供外部跳转链接，而不是提供路由到
// 『管理应用』」。
//
// 数据来自本地单源 `lib/app-directory.ts`（5 个外部产品站点：chat / tokenapi / center / omni /
// skills），不请求 `/api/admin/apps`、不展示任何内部 Hive 子应用；卡片只用 `AppDirectoryCard`
// （AppIcon + 名称 + 分类 + 描述 + 外链「打开」target=_blank/rel=noopener noreferrer）。
// 发布状态 / 灰度名单 / 授权等管理能力迁至 `/apps/manage`（`apps-manage-page.tsx`），本页不再
// 出现「管理应用」按钮或 AppManageDialog。
// 五态：本地注册表无加载/错误态；空态（全部外链非法时引导）与权限不足由路由 AdminOnly 兜底。
import { ExternalLinkIcon } from "lucide-react";

import { AppDirectoryCard } from "@/components/blocks/external-app-link";
import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";
import {
  EXTERNAL_APP_DIRECTORY,
  appDirectoryCategoryLabel,
  externalUrl,
} from "@/lib/app-directory";

export function AdminAppsPage() {
  const items = EXTERNAL_APP_DIRECTORY.map((entry) => ({
    entry,
    href: externalUrl(entry),
  })).filter((item) => item.href !== null);

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="应用目录" meta={`${items.length} 个外部应用`} />
      {items.length === 0 ? (
        <EmptyState
          icon={<ExternalLinkIcon />}
          title="还没有可跳转的外部应用"
          description="外部应用站点配置后即可从这里一键打开。"
        />
      ) : (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3" data-slot="external-app-directory">
          {items.map(({ entry, href }) => (
            <AppDirectoryCard
              key={entry.key}
              appKey={entry.key}
              name={entry.name}
              description={entry.description}
              categoryLabel={appDirectoryCategoryLabel(entry.category)}
              href={href}
            />
          ))}
        </div>
      )}
    </div>
  );
}
