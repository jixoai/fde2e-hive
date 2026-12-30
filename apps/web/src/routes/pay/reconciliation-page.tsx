// FDE2E Hive web —— 对账中心 `/pay/reconciliation`（feat-hive-pay W5）
//
// 结构：PageHeader → 视图切换（Tabs：待认款候选 / 对账异常）→ 流水列表（桌面 Table /
// 移动卡片）→ 每条流水提供「用此流水认款」快捷入口：选择订单（/api/pay/orders 未结算
// 订单）后跳转到订单详情的人工认款对话框（带 entryId 预填）。人工认款/撤销入口在订单
// 详情页（需 pay:reconcile + operate+，带 operation_id 幂等键与确认对话框）。
// 数据源：`/api/pay/reconciliation/candidates`、`/api/pay/reconciliation/exceptions`
// 与 `/api/pay/entries?state=...`（均要求 pay:reconcile；无该能力时后端 403 → 权限态）。
// 五态：骨架 / 空 / 错 / 权限不足 / 成功。
import { useState } from "react";
import { Link } from "react-router";
import { ScaleIcon, RefreshCcwIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Button } from "@/components/ui/button";
import { Item, ItemActions, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useIsMobile } from "@/hooks/use-mobile";
import { formatDateTime } from "@/lib/format";
import type { PayChannelEntry, PayEntryState } from "@/lib/pay-api";
import {
  usePayChannels,
  usePayEntries,
  usePayReconCandidates,
  usePayReconExceptions,
} from "@/routes/pay/pay-hooks";
import {
  PAY_TABLE_SECONDARY,
  PAY_TABLE_TH,
  PAY_TABLE_WRAP,
  PAY_TOUCH_BUTTON,
  PayForbidden,
  PayPanelError,
  PayStatusBadge,
  isPayForbidden,
} from "@/routes/pay/pay-shared";
import {
  formatCents,
  PAY_ENTRY_STATE,
  PAY_ENTRY_STATE_VALUES,
} from "@/routes/pay/pay-format";

type ReconTab = "candidates" | "exceptions" | "ledger";

const TAB_LABELS: Record<ReconTab, string> = {
  candidates: "待认款候选",
  exceptions: "对账异常",
  ledger: "全部流水",
};

function channelLabelOf(channels: Array<{ id: string; label: string }>, id: string): string {
  return channels.find((ch) => ch.id === id)?.label ?? id;
}

function EntryCard({
  entry,
  channelLabel,
}: {
  entry: PayChannelEntry;
  channelLabel: string;
}) {
  const meta = PAY_ENTRY_STATE[entry.state as PayEntryState] ?? { tone: "neutral" as const, label: entry.state };
  return (
    <Item variant="outline" role="listitem">
      <ItemContent className="min-w-0">
        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <ItemTitle className="min-w-0 max-w-full truncate font-mono">
            <span className="block min-w-0 truncate" title={entry.externalTxnId}>{entry.externalTxnId}</span>
          </ItemTitle>
          <PayStatusBadge meta={meta} raw={entry.state} />
        </div>
        <ItemDescription>
          {channelLabel} · {formatCents(entry.amountCents)}
          {entry.payer ? ` · 付款方 ${entry.payer}` : ""}
          {entry.memo ? ` · ${entry.memo}` : ""}
        </ItemDescription>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
          <span>发生 {formatDateTime(entry.occurredAt)}</span>
          <span>首次发现 {formatDateTime(entry.firstSeenAt)}</span>
        </div>
      </ItemContent>
      <ItemActions>
        <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} render={<Link to={`/pay/orders?channelId=${entry.channelId}`} />} nativeButton={false}>
          查看订单
        </Button>
      </ItemActions>
    </Item>
  );
}

function EntriesTable({
  entries,
  channels,
  isMobile,
}: {
  entries: PayChannelEntry[];
  channels: Array<{ id: string; label: string }>;
  isMobile: boolean;
}) {
  if (isMobile) {
    return (
      <MobileCardList>
        {entries.map((entry) => (
          <EntryCard key={entry.id} entry={entry} channelLabel={channelLabelOf(channels, entry.channelId)} />
        ))}
      </MobileCardList>
    );
  }
  return (
    <div className={PAY_TABLE_WRAP}>
      <Table className="xl:min-w-3xl">
        <TableCaption className="sr-only">渠道流水列表</TableCaption>
        <TableHeader className={PAY_TABLE_TH}>
          <TableRow>
            <TableHead scope="col">外部流水号</TableHead>
            <TableHead scope="col">渠道</TableHead>
            <TableHead scope="col">金额</TableHead>
            <TableHead scope="col">状态</TableHead>
            <TableHead scope="col" className={PAY_TABLE_SECONDARY}>发生时间</TableHead>
            <TableHead scope="col" className={PAY_TABLE_SECONDARY}>付款方 / 摘要</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {entries.map((entry) => {
            const meta = PAY_ENTRY_STATE[entry.state as PayEntryState] ?? { tone: "neutral" as const, label: entry.state };
            return (
              <TableRow key={entry.id}>
                <TableCell className="font-mono text-xs max-w-56 truncate" title={entry.externalTxnId}>{entry.externalTxnId}</TableCell>
                <TableCell>{channelLabelOf(channels, entry.channelId)}</TableCell>
                <TableCell className="tabular-nums">{formatCents(entry.amountCents)}</TableCell>
                <TableCell>
                  <PayStatusBadge meta={meta} raw={entry.state} />
                </TableCell>
                <TableCell className={`${PAY_TABLE_SECONDARY} tabular-nums text-muted-foreground`}>
                  {formatDateTime(entry.occurredAt)}
                </TableCell>
                <TableCell className={`${PAY_TABLE_SECONDARY} text-sm max-w-56 truncate`} title={[entry.payer, entry.memo].filter(Boolean).join(" · ")}>
                  {[entry.payer, entry.memo].filter(Boolean).join(" · ") || "—"}
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
    </div>
  );
}

export function ReconciliationPage() {
  const isMobile = useIsMobile(1024);
  const [tab, setTab] = useState<ReconTab>("candidates");
  const [stateFilter, setStateFilter] = useState<PayEntryState | "">("");

  const candidatesQuery = usePayReconCandidates(tab === "candidates");
  const exceptionsQuery = usePayReconExceptions(tab === "exceptions");
  const ledgerQuery = usePayEntries(
    { state: stateFilter || undefined, limit: 200 },
    tab === "ledger",
  );
  const channelsQuery = usePayChannels();
  const channels = channelsQuery.data?.items ?? [];

  const activeQuery = tab === "candidates" ? candidatesQuery : tab === "exceptions" ? exceptionsQuery : ledgerQuery;
  const forbidden = isPayForbidden(activeQuery.error);
  const items = activeQuery.data?.items ?? [];

  const header = (
    <PageHeader
      eyebrow="业务 · 交易"
      title="对账中心"
      description="无法自动确认的流水进入待认款候选；金额或时间冲突进入对账异常。人工认款与撤销在订单详情页完成。"
      actions={
        <Button
          variant="outline"
          className={PAY_TOUCH_BUTTON}
          onClick={() => {
            void candidatesQuery.refetch();
            void exceptionsQuery.refetch();
            void ledgerQuery.refetch();
          }}
        >
          <RefreshCcwIcon data-icon="inline-start" />
          刷新
        </Button>
      }
    />
  );

  if (forbidden) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="reconciliation">
        <PageHeader eyebrow="业务 · 交易" title="对账中心" description="自动匹配无法确认的流水与对账异常。" />
        <PayForbidden description="对账队列需要「人工对账」能力；请联系管理员授予。" />
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-4" data-app="pay" data-screen="reconciliation">
      <ListPageLayout header={header} isEmpty={!activeQuery.isPending && !activeQuery.isError && items.length === 0}>
        <Tabs value={tab} onValueChange={(next) => setTab(next as ReconTab)}>
          <TabsList variant="line" aria-label="对账视图" className="max-w-full">
            {(Object.keys(TAB_LABELS) as ReconTab[]).map((value) => (
              <TabsTrigger key={value} value={value} className={PAY_TOUCH_BUTTON}>{TAB_LABELS[value]}</TabsTrigger>
            ))}
          </TabsList>

          {(["candidates", "exceptions", "ledger"] as ReconTab[]).map((value) => {
            const query = value === "candidates" ? candidatesQuery : value === "exceptions" ? exceptionsQuery : ledgerQuery;
            const data = query.data?.items ?? [];
            return (
              <TabsContent key={value} value={value} className="mt-1 flex flex-col gap-3">
                {value === "ledger" ? (
                  <Toolbar>
                    <Select
                      value={stateFilter || "__all__"}
                      onValueChange={(next) => setStateFilter(next === "__all__" ? "" : (next as PayEntryState))}
                      items={[
                        { value: "__all__", label: "全部状态" },
                        ...PAY_ENTRY_STATE_VALUES.map((state) => ({
                          value: state,
                          label: PAY_ENTRY_STATE[state].label,
                        })),
                      ]}
                    >
                      <SelectTrigger aria-label="按流水状态筛选" className={`w-40 ${PAY_TOUCH_BUTTON}`}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="__all__">全部状态</SelectItem>
                          {PAY_ENTRY_STATE_VALUES.map((state) => (
                            <SelectItem key={state} value={state}>{PAY_ENTRY_STATE[state].label}</SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Toolbar>
                ) : null}

                {query.isPending ? (
                  isMobile ? (
                    <MobileCardSkeleton rows={3} />
                  ) : (
                    <div className={PAY_TABLE_WRAP}>
                      <Table>
                        <TableCaption className="sr-only">渠道流水列表加载中</TableCaption>
                        <TableHeader className={PAY_TABLE_TH}>
                          <TableRow>
                            <TableHead scope="col">外部流水号</TableHead>
                            <TableHead scope="col">渠道</TableHead>
                            <TableHead scope="col">金额</TableHead>
                            <TableHead scope="col">状态</TableHead>
                            <TableHead scope="col" className={PAY_TABLE_SECONDARY}>发生时间</TableHead>
                            <TableHead scope="col" className={PAY_TABLE_SECONDARY}>付款方 / 摘要</TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          <TableSkeletonRows
                            rows={3}
                            columns={6}
                            columnClassName={(index) => (index === 4 || index === 5 ? PAY_TABLE_SECONDARY : undefined)}
                          />
                        </TableBody>
                      </Table>
                    </div>
                  )
                ) : query.isError ? (
                  <PayPanelError
                    title={value === "candidates" ? "待认款候选暂时无法加载" : value === "exceptions" ? "对账异常暂时无法加载" : "渠道流水暂时无法加载"}
                    error={query.error}
                    onRetry={() => void query.refetch()}
                  />
                ) : data.length === 0 ? (
                  <EmptyState
                    icon={<ScaleIcon />}
                    title={
                      value === "candidates"
                        ? "没有待认款的候选流水"
                        : value === "exceptions"
                          ? "没有对账异常"
                          : stateFilter
                            ? "没有匹配该状态的流水"
                            : "还没有渠道流水"
                    }
                    description={
                      value === "candidates"
                        ? "自动匹配已处理全部候选；新流水由查账任务持续入库。"
                        : value === "exceptions"
                          ? "金额/时间冲突的流水会出现在这里，需要人工核对。"
                          : "查账任务从支付宝账务 API 拉取流水后会出现在这里；也可先创建渠道并等待扫描。"
                    }
                    action={
                      value === "ledger" ? (
                        <Button className={PAY_TOUCH_BUTTON} render={<Link to="/pay/channels" />} nativeButton={false}>查看交易渠道</Button>
                      ) : (
                        <Button className={PAY_TOUCH_BUTTON} render={<Link to="/pay/orders?status=UNPAID" />} nativeButton={false}>查看待支付订单</Button>
                      )
                    }
                  />
                ) : (
                  <EntriesTable entries={data} channels={channels} isMobile={isMobile} />
                )}
              </TabsContent>
            );
          })}
        </Tabs>
        {items.length > 0 && tab !== "ledger" ? (
          <p className="text-xs text-muted-foreground">
            共 {items.length} 条流水；认款请进入对应应用的订单详情操作。
          </p>
        ) : null}
      </ListPageLayout>
    </div>
  );
}
