// FDE2E Hive web —— 通知中心（顶栏 Popover + Badge，design §2.1 / §6 对齐点 4）
//
// 语义分级（系统横幅 > 页面级 Alert > 行内校验 > Toast 回执）中，这里是**收件箱**：
// 域名 fail-closed 回滚、初始密码到期、配额告警等系统事件的汇聚点。
//
// 数据来源：G1 阶段后端尚无通知读取面（见 design §8 与 G3 新后端面），故呈现
// 静态空态；G3 接线后换数据源、补 Badge 未读数与已读语义。
import { BellIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover";

export function NotificationMenu() {
  /* TODO(G3)：接后端通知读面后以 useQuery 取列表与未读数，替换下面的静态空态。 */
  return (
    <Popover>
      <PopoverTrigger
        render={<Button variant="ghost" size="icon" aria-label="通知" className="max-md:size-11 pointer-coarse:size-11" />}
      >
        <BellIcon />
      </PopoverTrigger>
      <PopoverContent align="end" className="w-80 gap-2">
        <PopoverHeader>
          <PopoverTitle>通知</PopoverTitle>
          <PopoverDescription>
            域名回滚、密码到期与配额告警会出现在这里。
          </PopoverDescription>
        </PopoverHeader>
        <p className="rounded-md border px-3 py-6 text-center text-sm text-muted-foreground">
          暂无通知
        </p>
      </PopoverContent>
    </Popover>
  );
}
