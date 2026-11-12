// FDE2E Hive web —— 网络与同步（/apps/skills?view=network，hive-app-integrations S4）
//
// 只读：节点身份（node-info 指纹/公钥/算法/时间）＋ peers（peerKey / 策略 / 最后握手）。
// 不返回也不展示任何私钥；缺失与降级（nodeDegraded / peersDegraded）如实显示，不填充假值。
import { FingerprintIcon, LockIcon, NetworkIcon } from "lucide-react";

import { CopyButton } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useSkillsNetwork } from "@/lib/skills-hooks";
import type { SkillPeer } from "@/lib/skills-api";
import { MetaRow, SkillsErrorBlock } from "@/routes/apps/skills/skills-shared";

function NetworkSkeleton() {
  return (
    <div className="flex flex-col gap-3">
      <div className="grid gap-3 sm:grid-cols-2">
        {Array.from({ length: 2 }, (_, index) => (
          <Card key={index}>
            <CardContent className="flex flex-col gap-2">
              <Skeleton className="h-4 w-24" />
              <Skeleton className="h-4 w-full" />
              <Skeleton className="h-4 w-3/4" />
              <Skeleton className="h-4 w-2/3" />
            </CardContent>
          </Card>
        ))}
      </div>
      <Card>
        <CardContent>
          <Skeleton className="h-24 w-full" />
        </CardContent>
      </Card>
    </div>
  );
}

function PeerTable({ peers }: { peers: SkillPeer[] }) {
  if (peers.length === 0) {
    return (
      <EmptyState
        icon={<NetworkIcon />}
        title="还没有对等节点"
        description="节点之间完成握手后，peer 会出现在这里；Hive 不在此处配置信任策略。"
      />
    );
  }
  return (
    <>
      <div className="hidden md:block">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>节点</TableHead>
              <TableHead className="w-40">策略</TableHead>
              <TableHead className="w-48">最后握手</TableHead>
              <TableHead className="w-16 text-right">复制</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {peers.map((peer) => (
              <TableRow key={peer.peerKey}>
                <TableCell>
                  <span className="font-mono text-xs break-all">{peer.peerKey}</span>
                </TableCell>
                <TableCell>
                  <StatusBadge
                    tone={peer.policyConfigured ? "success" : "warning"}
                    label={peer.policyConfigured ? "已配置" : "未配置"}
                  />
                </TableCell>
                <TableCell className="text-xs text-muted-foreground">
                  {peer.lastSeenAt ? (
                    <span title={formatDateTime(peer.lastSeenAt, { seconds: true })}>
                      {formatRelative(peer.lastSeenAt)}
                    </span>
                  ) : (
                    "未记录"
                  )}
                </TableCell>
                <TableCell className="text-right">
                  <CopyButton value={peer.peerKey} label="复制 peer_key" />
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>

      <div className="flex flex-col gap-2 md:hidden">
        {peers.map((peer) => (
          <div key={`m-${peer.peerKey}`} className="flex flex-col gap-1.5 rounded-lg border p-3">
            <span className="font-mono text-xs break-all">{peer.peerKey}</span>
            <span className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
              <StatusBadge
                tone={peer.policyConfigured ? "success" : "warning"}
                label={peer.policyConfigured ? "已配置" : "未配置"}
              />
              <span>{peer.lastSeenAt ? formatDateTime(peer.lastSeenAt) : "未记录握手时间"}</span>
              <CopyButton value={peer.peerKey} label="复制 peer_key" />
            </span>
          </div>
        ))}
      </div>
    </>
  );
}

export function NetworkPanel() {
  const query = useSkillsNetwork();

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <p className="flex items-start gap-2 rounded-lg bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
        <LockIcon className="mt-0.5 size-3.5 shrink-0" aria-hidden />
        <span>此页面只读。信任策略与 peer 配置由节点握手维护，Hive 不在此处修改。</span>
      </p>

      {query.isPending ? (
        <NetworkSkeleton />
      ) : query.isError ? (
        <SkillsErrorBlock error={query.error} onRetry={() => void query.refetch()} />
      ) : (
        (() => {
          const data = query.data;
          if (!data) return null;
          const configured = data.peers.filter((peer) => peer.policyConfigured).length;
          const lastSeen = data.peers
            .map((peer) => peer.lastSeenAt)
            .filter((value): value is string => Boolean(value))
            .sort()
            .at(-1);
          return (
            <div className="flex flex-col gap-3">
              <div className="grid gap-3 sm:grid-cols-2">
                <Card>
                  <CardHeader>
                    <CardTitle>本节点</CardTitle>
                    <CardDescription>公开 node-info（不含私钥）。</CardDescription>
                    <CardAction>
                      {data.nodeDegraded ? (
                        <StatusBadge tone="warning" label="未读取" />
                      ) : (
                        <StatusBadge tone={data.node.ok ? "success" : "warning"} label={data.node.ok ? "在线" : "不可用"} />
                      )}
                    </CardAction>
                  </CardHeader>
                  <CardContent>
                    {data.nodeDegraded ? (
                      <ErrorState
                        title="节点身份未读取"
                        message="node-info 暂时不可用；peers 列表不受影响。"
                        onRetry={() => void query.refetch()}
                      />
                    ) : (
                      <div className="flex flex-col gap-2.5">
                        <dl className="flex flex-col gap-2">
                          <MetaRow label="服务名">
                            <span className="font-mono">{data.node.service || "未记录"}</span>
                          </MetaRow>
                          <MetaRow label="出身节点">
                            <span className="font-mono">{data.node.originPeer || "未记录"}</span>
                          </MetaRow>
                          <MetaRow label="签名算法">
                            <span className="font-mono">{data.node.algorithm || "未记录"}</span>
                          </MetaRow>
                          <MetaRow label="节点时间">
                            {data.node.ts ? formatDateTime(data.node.ts, { seconds: true }) : "未记录"}
                          </MetaRow>
                          <MetaRow label="公钥">
                            {data.node.publicKey ? (
                              <span className="flex items-start gap-1.5">
                                <span className="min-w-0 font-mono text-xs break-all">
                                  {data.node.publicKey}
                                </span>
                                <CopyButton value={data.node.publicKey} label="复制节点公钥" />
                              </span>
                            ) : (
                              "未记录"
                            )}
                          </MetaRow>
                          <MetaRow label="指纹">
                            {data.node.keyFingerprint ? (
                              <span className="flex min-w-0 items-center gap-1.5">
                                <span
                                  className="min-w-0 truncate font-mono text-xs"
                                  title={data.node.keyFingerprint}
                                >
                                  {data.node.keyFingerprint.length > 28
                                    ? `${data.node.keyFingerprint.slice(0, 20)}…${data.node.keyFingerprint.slice(-8)}`
                                    : data.node.keyFingerprint}
                                </span>
                                <CopyButton
                                  value={data.node.keyFingerprint}
                                  label="复制 node-info 指纹"
                                />
                              </span>
                            ) : (
                              "未记录"
                            )}
                          </MetaRow>
                        </dl>
                      </div>
                    )}
                  </CardContent>
                </Card>

                <Card>
                  <CardHeader>
                    <CardTitle>同步概览</CardTitle>
                    <CardDescription>peer 关系由握手刷新。</CardDescription>
                    <CardAction>
                      <Badge variant="outline">只读</Badge>
                    </CardAction>
                  </CardHeader>
                  <CardContent>
                    {data.peersDegraded ? (
                      <ErrorState
                        title="peer 列表未读取"
                        message="peer 读取失败；本节点身份不受影响。"
                        onRetry={() => void query.refetch()}
                      />
                    ) : (
                      <dl className="flex flex-col gap-2">
                        <MetaRow label="peer 总数">
                          <span className="tabular-nums">{data.peers.length} 个</span>
                        </MetaRow>
                        <MetaRow label="已配置策略">
                          <span className="tabular-nums">{configured} 个</span>
                        </MetaRow>
                        <MetaRow label="未配置">
                          <span className="tabular-nums">{data.peers.length - configured} 个</span>
                        </MetaRow>
                        <MetaRow label="最后握手">
                          {lastSeen ? formatDateTime(lastSeen, { seconds: true }) : "未记录"}
                        </MetaRow>
                      </dl>
                    )}
                    <p className="mt-3 flex items-start gap-1.5 border-t pt-3 text-xs text-muted-foreground">
                      <FingerprintIcon className="mt-0.5 size-3.5 shrink-0" aria-hidden />
                      指纹用于校验节点身份；复制后可在本地策略中比对。Hive 不保存任何私钥。
                    </p>
                  </CardContent>
                </Card>
              </div>

              <Card>
                <CardHeader>
                  <CardTitle>Peer 节点</CardTitle>
                  <CardDescription>对等节点只读清单；策略列表示是否已配置共享策略。</CardDescription>
                  <CardAction>
                    <span className="text-xs text-muted-foreground tabular-nums">
                      {data.peers.length} 个节点
                    </span>
                  </CardAction>
                </CardHeader>
                <CardContent>
                  {data.peersDegraded ? (
                    <EmptyState
                      icon={<NetworkIcon />}
                      title="peer 列表未读取"
                      description="peers 聚合读取失败（上游可能不可用）；本节点身份不受影响。"
                      action={
                        <Button variant="outline" onClick={() => void query.refetch()}>
                          重试
                        </Button>
                      }
                    />
                  ) : (
                    <PeerTable peers={data.peers} />
                  )}
                </CardContent>
              </Card>
            </div>
          );
        })()
      )}
    </div>
  );
}
