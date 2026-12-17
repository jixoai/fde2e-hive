// FDE2E Hive web —— Dive 远程配置 /apps/dive（配置档 + 设备）
import { useState } from "react";
import { PlusIcon } from "lucide-react";

import { PageHeader } from "@/components/blocks/page-header";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { DiveDevicesPanel } from "@/routes/apps/dive/dive-devices-panel";
import { DiveProfilesPanel } from "@/routes/apps/dive/dive-profiles-panel";

type DiveTab = "profiles" | "devices";

export function DiveApp() {
  const [tab, setTab] = useState<DiveTab>("profiles");
  const [createOpen, setCreateOpen] = useState(false);

  return (
    <div className="flex flex-col gap-4" data-app="dive">
      <PageHeader
        title="Dive 远程配置"
        description="管理 Dive 设备的模型与服务配置档：共享配置下发到所有设备，设备私有副本只影响单台设备。"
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
        <TabsList variant="line" aria-label="Dive 远程配置视图" className="max-w-full">
          <TabsTrigger value="profiles">配置档</TabsTrigger>
          <TabsTrigger value="devices">设备</TabsTrigger>
        </TabsList>

        <TabsContent value="profiles" className="mt-1 flex flex-col gap-3">
          <DiveProfilesPanel createOpen={createOpen} onCreateOpenChange={setCreateOpen} />
        </TabsContent>
        <TabsContent value="devices" className="mt-1 flex flex-col gap-3">
          <DiveDevicesPanel />
        </TabsContent>
      </Tabs>
    </div>
  );
}
