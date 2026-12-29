// FDE2E Hive web —— accounts 用户端「关联的应用」/account/authorized-apps（消费级扁平导航）
//
// 使用 FDE2E 账号登录过的应用（GET /api/oauth/consents）；可搜索、可移除关联（DELETE）。
// 文案不用内部术语（OIDC 授权 / 授权范围 / scope）。
import { useMemo, useState } from "react";
import { formatDistanceToNow } from "date-fns";
import { zhCN } from "date-fns/locale";
import { FingerprintIcon, RefreshCcwIcon, SearchIcon } from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { PageHeader } from "@/components/blocks/page-header";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Button } from "@/components/ui/button";
import {
  Empty,
  EmptyContent,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useIsMobile } from "@/hooks/use-mobile";
import { Link } from "react-router";
import { useOIDCConsents, useRevokeOIDCConsent } from "@/lib/hooks";
import { errorMessage } from "@/lib/errors";
import type { OIDCConsent } from "@/lib/api";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { Item, ItemActions, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

function formatTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return formatDistanceToNow(date, { addSuffix: true, locale: zhCN });
}

export function AuthorizedAppsPage() {
  const isMobile = useIsMobile();
  const consents = useOIDCConsents();
  const revoke = useRevokeOIDCConsent();
  const [selected, setSelected] = useState<OIDCConsent | null>(null);
  const [search, setSearch] = useState("");

  const items = consents.data?.items ?? [];
  const filtered = useMemo(() => {
    const needle = search.trim().toLowerCase();
    if (!needle) return items;
    return items.filter((consent) =>
      `${consent.clientName} ${consent.clientId}`.toLowerCase().includes(needle),
    );
  }, [items, search]);

  const confirmRevoke = async () => {
    if (!selected) return;
    try {
      await revoke.mutateAsync(selected.clientId);
      toast.success(`已移除 ${selected.clientName} 的关联`);
      setSelected(null);
    } catch (error) {
      toast.error(errorMessage(error));
    }
  };

  return (
    <ListPageLayout
      header={<PageHeader title="关联的应用" />}
      toolbar={
        <Toolbar>
          <InputGroup className="max-w-xs">
            <InputGroupAddon>
              <SearchIcon />
            </InputGroupAddon>
            <InputGroupInput
              placeholder="搜索应用"
              aria-label="搜索应用"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </InputGroup>
        </Toolbar>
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
                <TableSkeletonRows rows={3} columns={3} />
              </TableBody>
            </Table>
          </div>
        )
      ) : consents.isError ? (
        <ErrorState
          title="应用列表暂时不可用"
          message={errorMessage(consents.error)}
          onRetry={() => void consents.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<FingerprintIcon />}
          title="还没有关联的应用"
          description="使用 FDE2E 账号登录过的应用会出现在这里。"
          action={
            <Button
              className={TOUCH_BUTTON}
              render={<Link to="/" />}
              nativeButton={false}
            >
              返回首页
            </Button>
          }
          secondaryAction={
            <Button
              variant="outline"
              className={TOUCH_BUTTON}
              onClick={() => void consents.refetch()}
            >
              <RefreshCcwIcon data-icon="inline-start" />
              刷新
            </Button>
          }
        />
      ) : filtered.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyTitle>没有匹配的应用</EmptyTitle>
          </EmptyHeader>
          <EmptyContent>
            <Button
              variant="outline"
              size="sm"
              className={TOUCH_BUTTON}
              onClick={() => setSearch("")}
            >
              清除搜索
            </Button>
          </EmptyContent>
        </Empty>
      ) : isMobile ? (
        <MobileCardList>
          {filtered.map((consent) => (
            <Item key={consent.clientId} variant="outline">
              <ItemContent className="min-w-0">
                <ItemTitle>{consent.clientName}</ItemTitle>
                <ItemDescription className="break-all font-mono">
                  {consent.clientId}
                </ItemDescription>
                <ItemDescription>{formatTime(consent.grantedAt)}</ItemDescription>
              </ItemContent>
              <ItemActions>
                <Button
                  variant="outline"
                  size="sm"
                  className={TOUCH_BUTTON}
                  onClick={() => setSelected(consent)}
                >
                  移除关联
                </Button>
              </ItemActions>
            </Item>
          ))}
        </MobileCardList>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader className="bg-muted">
              <TableRow>
                <TableHead>应用</TableHead>
                <TableHead>关联时间</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filtered.map((consent) => (
                <TableRow key={consent.clientId}>
                  <TableCell>
                    <div className="flex flex-col gap-0.5">
                      <span className="font-medium">{consent.clientName}</span>
                      <span className="font-mono text-xs text-muted-foreground">
                        {consent.clientId}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {formatTime(consent.grantedAt)}
                  </TableCell>
                  <TableCell className="text-right">
                    <Button
                      variant="outline"
                      size="sm"
                      className={TOUCH_BUTTON}
                      onClick={() => setSelected(consent)}
                    >
                      移除关联
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      <ConfirmDestructive
        open={selected !== null}
        onOpenChange={(open) => !open && setSelected(null)}
        title="移除关联"
        description={
          selected ? `移除后「${selected.clientName}」需要重新请求授权才能使用 FDE2E 账号登录。` : ""
        }
        confirmLabel="移除关联"
        pending={revoke.isPending}
        onConfirm={() => void confirmRevoke()}
      />
    </ListPageLayout>
  );
}
