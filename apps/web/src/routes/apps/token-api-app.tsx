// FDE2E Hive web —— Token API 应用 /apps/token-api（双入口：企业成员账号 + 访客授权码；配置模板）
//
// 信息架构：
//   PageHeader（按 Tab 切换主操作）→ 启用概览（真实列表计算的 KPI + 双入口叙事）
//   → Tabs（成员账号 / 访客授权码 / 配置模板）
// 选择逻辑放在页内 view 状态（不写到全局壳层），权限态/加载/空/错/成功在各自面板内渲染。
import { useState } from "react";
import { PlusIcon } from "lucide-react";

import { PageHeader } from "@/components/blocks/page-header";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { TokenApiCodesPanel } from "@/routes/apps/token-api/token-api-codes-panel";
import type { TokenApiTab } from "@/routes/apps/token-api/token-api-model";
import { TokenApiMembersPanel } from "@/routes/apps/token-api/token-api-members-panel";
import { TokenApiOverview } from "@/routes/apps/token-api/token-api-overview";
import { TokenApiTemplatesPanel } from "@/routes/apps/token-api/token-api-templates-panel";

function parseTokenApiTab(value: string): TokenApiTab {
  return value === "codes" || value === "templates" ? value : "members";
}

const TAB_LABELS: Record<TokenApiTab, string> = {
  members: "成员账号",
  codes: "访客授权码",
  templates: "配置模板",
};

export function TokenApiApp() {
  const [tab, setTab] = useState<TokenApiTab>("members");
  const [createMemberOpen, setCreateMemberOpen] = useState(false);
  const [createCodeOpen, setCreateCodeOpen] = useState(false);
  const [createTemplateOpen, setCreateTemplateOpen] = useState(false);

  const action =
    tab === "members" ? (
      <Button onClick={() => setCreateMemberOpen(true)}>
        <PlusIcon data-icon="inline-start" />
        启用成员账号
      </Button>
    ) : tab === "codes" ? (
      <Button onClick={() => setCreateCodeOpen(true)}>
        <PlusIcon data-icon="inline-start" />
        生成授权码
      </Button>
    ) : (
      <Button onClick={() => setCreateTemplateOpen(true)}>
        <PlusIcon data-icon="inline-start" />
        新建模板
      </Button>
    );

  return (
    <div className="flex flex-col gap-4" data-app="token-api">
      <PageHeader
        eyebrow="应用 · Token API"
        title="Token API"
        description="两种启用方式共用设备席位与配置模板：企业成员使用 Hive 账号密码直接登录，访客使用 TK 授权码登录并绑定设备。"
        actions={action}
      />

      <TokenApiOverview activeTab={tab} onSelectTab={setTab} />

      <Tabs value={tab} onValueChange={(value) => setTab(parseTokenApiTab(value))}>
        <TabsList variant="line" aria-label="Token API 视图" className="max-w-full">
          {(["members", "codes", "templates"] as const).map((value) => (
            <TabsTrigger key={value} value={value}>
              {TAB_LABELS[value]}
            </TabsTrigger>
          ))}
        </TabsList>

        <TabsContent value="members" className="mt-1 flex flex-col gap-3">
          <TokenApiMembersPanel
            createOpen={createMemberOpen}
            onCreateOpenChange={setCreateMemberOpen}
          />
        </TabsContent>
        <TabsContent value="codes" className="mt-1 flex flex-col gap-3">
          <TokenApiCodesPanel
            createOpen={createCodeOpen}
            onCreateOpenChange={setCreateCodeOpen}
          />
        </TabsContent>
        <TabsContent value="templates" className="mt-1 flex flex-col gap-3">
          <TokenApiTemplatesPanel
            createOpen={createTemplateOpen}
            onCreateOpenChange={setCreateTemplateOpen}
          />
        </TabsContent>
      </Tabs>
    </div>
  );
}
