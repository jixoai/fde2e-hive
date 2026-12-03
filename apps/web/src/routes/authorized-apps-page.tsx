// FDE2E Hive web —— 账户 · 已授权应用（change feat-hive-oidc-admin-ui）
//
// 用户视角的 OIDC 授权台账：列出本人授权过的第三方应用，支持逐条撤销。
// 只读本人数据（GET /api/oauth/consents），撤销后应用下次授权需重新同意。
import { useState } from "react";
import { formatDistanceToNow } from "date-fns";
import { zhCN } from "date-fns/locale";
import { Link2Icon, ShieldCheckIcon } from "lucide-react";
import { Link } from "react-router";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Item, ItemActions, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useIsMobile } from "@/hooks/use-mobile";
import { useOIDCConsents, useRevokeOIDCConsent } from "@/lib/hooks";
import { errorMessage } from "@/lib/errors";
import type { OIDCConsent } from "@/lib/api";

function formatTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return formatDistanceToNow(date, { addSuffix: true, locale: zhCN });
}

function scopeLabel(scope: string): string {
  switch (scope) {
    case "openid":
      return "身份";
    case "profile":
      return "资料";
    case "email":
      return "邮箱";
    case "offline_access":
      return "离线访问";
    default:
      return scope;
  }
}

export function AuthorizedAppsPage() {
  const isMobile = useIsMobile();
  const consents = useOIDCConsents();
  const revoke = useRevokeOIDCConsent();
  const [selected, setSelected] = useState<OIDCConsent | null>(null);

  const items = consents.data?.items ?? [];

  const confirmRevoke = async () => {
    if (!selected) return;
    try {
      await revoke.mutateAsync(selected.clientId);
      toast.success(`已撤销 ${selected.clientName} 的授权`);
      setSelected(null);
    } catch (error) {
      toast.error(errorMessage(error));
    }
  };

  return (
    <ListPageLayout
      header={
        <PageHeader
          eyebrow="账户 · 安全"
          title="已授权应用"
          description="这些应用可以用你的 Hive 账号登录。撤销后，应用需要重新发起授权。"
          actions={
            <Button variant="outline" render={<Link to="/account" />} nativeButton={false}>
              账户安全
            </Button>
          }
        />
      }
      isEmpty={(consents.data?.items.length ?? 0) === 0}
    >
      {consents.isPending ? (
        isMobile ? (
          <MobileCardSkeleton rows={3} />
        ) : (
          <div className="rounded-lg border">
            <Table>
              <TableBody>
                <TableSkeletonRows rows={3} columns={4} />
              </TableBody>
            </Table>
          </div>
        )
      ) : consents.isError ? (
        <ErrorState
          title="授权列表暂时不可用"
          message={errorMessage(consents.error)}
          hint="检查网络或稍后重试。"
          onRetry={() => void consents.refetch()}
        />
      ) : items.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <Link2Icon />
            </EmptyMedia>
            <EmptyTitle>还没有授权过应用</EmptyTitle>
            <EmptyDescription>
              当你在第三方应用里选择「使用 Hive 登录」并同意后，授权记录会出现在这里。
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : isMobile ? (
        <MobileCardList>
          {items.map((consent) => (
            <Item key={consent.clientId} variant="outline">
              <ItemContent className="min-w-0">
                <ItemTitle>{consent.clientName}</ItemTitle>
                <ItemDescription className="break-all font-mono">
                  {consent.clientId}
                </ItemDescription>
                <ItemDescription>
                  {consent.scopes.map(scopeLabel).join(" · ")} · {formatTime(consent.grantedAt)}
                </ItemDescription>
              </ItemContent>
              <ItemActions>
                <Button variant="outline" size="sm" onClick={() => setSelected(consent)}>
                  撤销
                </Button>
              </ItemActions>
            </Item>
          ))}
        </MobileCardList>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>应用</TableHead>
                <TableHead>授权范围</TableHead>
                <TableHead>授权时间</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((consent) => (
                <TableRow key={consent.clientId}>
                  <TableCell>
                    <div className="flex flex-col gap-0.5">
                      <span className="font-medium">{consent.clientName}</span>
                      <span className="font-mono text-xs text-muted-foreground">
                        {consent.clientId}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-wrap gap-1">
                      {consent.scopes.map((scope) => (
                        <Badge key={scope} variant="outline">
                          {scopeLabel(scope)}
                        </Badge>
                      ))}
                    </div>
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {formatTime(consent.grantedAt)}
                  </TableCell>
                  <TableCell className="text-right">
                    <Button variant="outline" size="sm" onClick={() => setSelected(consent)}>
                      撤销授权
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}


      <div className="flex items-start gap-2 rounded-lg border bg-muted/30 p-3 text-xs text-muted-foreground">
        <ShieldCheckIcon className="mt-0.5 size-4 shrink-0" />
        <p>
          撤销授权不会删除应用里的数据，只会让 Hive 不再为该应用签发新令牌；已签发的访问令牌会在到期后失效。
        </p>
      </div>

      <ConfirmDestructive
        open={selected !== null}
        onOpenChange={(open) => !open && setSelected(null)}
        title="撤销应用授权"
        description={
          selected
            ? `撤销后「${selected.clientName}」需要重新发起授权才能继续使用 Hive 登录。`
            : ""
        }
        confirmLabel="撤销授权"
        pending={revoke.isPending}
        onConfirm={() => void confirmRevoke()}
      />
    </ListPageLayout>
  );
}
