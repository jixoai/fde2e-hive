// FDE2E Hive web —— 模型管理 /apps/models（模型配置档 + 设备）
import { useState } from "react";
import { PlusIcon } from "lucide-react";

import { PageHeader } from "@/components/blocks/page-header";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ModelsDevicesPanel } from "@/routes/apps/models/models-devices-panel";
import { ModelsProfilesPanel } from "@/routes/apps/models/models-profiles-panel";

type ModelsTab = "profiles" | "devices";

export function ModelsApp() {
  const [tab, setTab] = useState<ModelsTab>("profiles");
  const [createOpen, setCreateOpen] = useState(false);

  return (
    <div className="flex flex-col gap-4" data-app="models">
      <PageHeader
        title="模型管理"
        description="管理 app 无关的模型组合（Keel Provider 体系）：V1 先配置带视觉的文本模型，用它模拟图片/视频生成；模型配置同步给 Void / Dive 设备。"
        actions={
          <Button
            onClick={() => {
              setTab("profiles");
              setCreateOpen(true);
            }}
          >
            <PlusIcon data-icon="inline-start" />
            新建配置档
          </Button>
        }
      />

      <Tabs
        value={tab}
        onValueChange={(value) => setTab(value === "devices" ? "devices" : "profiles")}
      >
        <TabsList variant="line" aria-label="模型管理视图" className="max-w-full">
          <TabsTrigger value="profiles">配置档</TabsTrigger>
          <TabsTrigger value="devices">设备</TabsTrigger>
        </TabsList>

        <TabsContent value="profiles" className="mt-1 flex flex-col gap-3">
          <ModelsProfilesPanel createOpen={createOpen} onCreateOpenChange={setCreateOpen} />
        </TabsContent>
        <TabsContent value="devices" className="mt-1 flex flex-col gap-3">
          <ModelsDevicesPanel />
        </TabsContent>
      </Tabs>
    </div>
  );
}
