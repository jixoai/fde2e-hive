// FDE2E Hive web —— 总览 `/`（G1 占位：完整面板见 tasks.md G2.1）
//
// 设计口径（design §2.3）：身份条 + 指标卡组 + 配额用量 + 最近活动 + 快捷动作。
// G1 阶段先把 canonical 路由与壳层立起来：给身份条 + 快捷动作 + 「建设中」空态
// （官方 Empty，不留白）；指标/配额/最近活动在 G2.1 落位（依赖审计读面 G3）。
import { Link } from "react-router";
import { CableIcon, GlobeIcon, LayoutDashboardIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useMe } from "@/lib/hooks";
import { useScope } from "@/lib/scope";

const KIND_LABEL: Record<string, string> = {
  personal: "个人账号",
  sub: "子账号",
};

export function DashboardPage() {
  const me = useMe();
  const { scope } = useScope();
  const account = me.data?.account;

  return (
    <>
      <PageHeader
        title={`欢迎回来，${account?.displayName ?? "朋友"}`}
        description="在这里管理你的域名、通道、身份与配额。"
        actions={
          <>
            <Button render={<Link to="/domains" />} nativeButton={false}>
              <GlobeIcon />
              申请域名
            </Button>
            <Button variant="outline" render={<Link to="/tunnels" />} nativeButton={false}>
              <CableIcon />
              创建通道
            </Button>
          </>
        }
      />
      <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
        <span>当前身份</span>
        <Badge variant="secondary">{account?.username ?? "—"}</Badge>
        <Badge variant="outline">{KIND_LABEL[account?.kind ?? ""] ?? "账号"}</Badge>
        <span>·</span>
        <span>数据作用域：{scope === "all" ? "全站" : "我的资产"}</span>
      </div>
      <EmptyState
        icon={<LayoutDashboardIcon />}
        title="总览面板建设中"
        description="账户概况、配额用量与最近活动正在开发中；先从上方的常用入口开始。"
        action={
          <Button render={<Link to="/domains" />} nativeButton={false}>
            去管理域名
          </Button>
        }
      />
    </>
  );
}
