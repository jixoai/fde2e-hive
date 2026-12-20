// FDE2E Hive web —— Token API 应用 /apps/token-api（授权码 + 配置模板）
import { useState } from "react";
import { PlusIcon } from "lucide-react";

import { PageHeader } from "@/components/blocks/page-header";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { TokenApiCodesPanel } from "@/routes/apps/token-api/token-api-codes-panel";
import { TokenApiTemplatesPanel } from "@/routes/apps/token-api/token-api-templates-panel";

type TokenApiTab = "codes" | "templates";

export function TokenApiApp() {
  const [tab, setTab] = useState<TokenApiTab>("codes");
  const [createCodeOpen, setCreateCodeOpen] = useState(false);
  const [createTemplateOpen, setCreateTemplateOpen] = useState(false);

  return (
    <div className="flex flex-col gap-4" data-app="token-api">
      <PageHeader
        title="Token API"
        description="管理 Token API 授权码与配置模板，控制设备席位并批量下发线路配置。"
        actions={
          tab === "codes" ? (
            <Button onClick={() => setCreateCodeOpen(true)}>
              <PlusIcon data-icon="inline-start" />
              生成授权码
            </Button>
          ) : (
            <Button onClick={() => setCreateTemplateOpen(true)}>
              <PlusIcon data-icon="inline-start" />
              新建模板
            </Button>
          )
        }
      />

      <Tabs
        value={tab}
        onValueChange={(value) => setTab(value === "templates" ? "templates" : "codes")}
      >
        <TabsList variant="line" aria-label="Token API 视图" className="max-w-full">
          <TabsTrigger value="codes">授权码</TabsTrigger>
          <TabsTrigger value="templates">配置模板</TabsTrigger>
        </TabsList>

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
