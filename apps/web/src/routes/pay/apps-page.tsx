// FDE2E Hive web —— 交易应用列表 `/pay/apps`（feat-hive-pay W4）
//
// 结构：PageHeader（主操作「新建应用」，需全局 pay:operate）→ 桌面 Table / 移动卡片
// → 空态引导（还没有应用 → 新建入口）。列表字段：名称/appid/归属/角色/状态/创建时间。
// 五态：骨架 / 空态 / 错误可重试 / 权限不足（403）/ 成功。
// 创建成功弹 OneTimeSecretDialog 展示 appid + API 密钥 + 通知签名密钥（此后可在详情页按需查看）。
import { useState } from "react";
import { Link } from "react-router";
import { PlusIcon, RefreshCcwIcon, WalletIcon } from "lucide-react";
import { toast } from "sonner";

import { CopyButton } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { PageHeader } from "@/components/blocks/page-header";
import { Toolbar } from "@/components/blocks/toolbar";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemActions, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useIsMobile } from "@/hooks/use-mobile";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { useCapabilities } from "@/lib/capability-gate";
import type { PayApp, PayAppCreated, PayAppCreateInput } from "@/lib/pay-api";
import { useCreatePayApp, usePayApps } from "@/routes/pay/pay-hooks";
import {
  PAY_TABLE_SECONDARY,
  PAY_TABLE_TERTIARY,
  PAY_TABLE_TH,
  PAY_TABLE_WRAP,
  PAY_TOUCH_BUTTON,
  PAY_TOUCH_LINK,
  PAY_TOUCH_ICON,
  PayForbidden,
  PayPanelError,
  PayStatusBadge,
  isPayForbidden,
} from "@/routes/pay/pay-shared";
import { PAY_APP_STATUS, PAY_ROLE } from "@/routes/pay/pay-format";

function roleLabel(role: string): string {
  return PAY_ROLE[role as keyof typeof PAY_ROLE]?.label ?? role;
}

function CreateAppDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (result: PayAppCreated) => void;
}) {
  const create = useCreatePayApp();
  const [name, setName] = useState("");
  const [notificationOrigin, setNotificationOrigin] = useState("");
  const [returnOrigin, setReturnOrigin] = useState("");
  const [nameError, setNameError] = useState<string | null>(null);
  const [originError, setOriginError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);

  const reset = () => {
    setName("");
    setNotificationOrigin("");
    setReturnOrigin("");
    setNameError(null);
    setOriginError(null);
    setServerError(null);
  };

  const submit = () => {
    const trimmed = name.trim();
    let valid = true;
    if (!trimmed) {
      setNameError("请输入应用名称");
      valid = false;
    } else if (trimmed.length > 80) {
      setNameError("应用名称最多 80 个字符");
      valid = false;
    } else {
      setNameError(null);
    }
    const badOrigin = (value: string) =>
      value.trim() !== "" && !value.trim().startsWith("https://") && !value.trim().startsWith("http://localhost") && !value.trim().startsWith("http://127.0.0.1");
    if (badOrigin(notificationOrigin) || badOrigin(returnOrigin)) {
      setOriginError("回调域/回跳域须以 https:// 开头（开发环境允许 localhost）");
      valid = false;
    } else {
      setOriginError(null);
    }
    if (!valid) return;
    setServerError(null);
    const input: PayAppCreateInput = { name: trimmed };
    if (notificationOrigin.trim()) input.notificationOrigin = notificationOrigin.trim();
    if (returnOrigin.trim()) input.returnOrigin = returnOrigin.trim();
    create.mutate(input, {
      onSuccess: (result) => {
        toast.success(`已创建交易应用 ${result.app.name}`);
        reset();
        onCreated(result);
      },
      onError: (error) => setServerError(errorMessage(error)),
    });
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) reset();
        onOpenChange(next);
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>新建交易应用</DialogTitle>
          <DialogDescription>
            创建后返回 appid、API 密钥与通知签名密钥；密钥之后也可在应用详情页按需查看（需要「查看交易密钥」能力）。
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <Field data-invalid={nameError ? true : undefined}>
            <FieldLabel htmlFor="pay-app-name">应用名称</FieldLabel>
            <Input
              id="pay-app-name"
              className={PAY_TOUCH_BUTTON}
              value={name}
              placeholder="例如：小满的空间"
              aria-invalid={nameError ? true : undefined}
              onChange={(event) => setName(event.target.value)}
            />
            {nameError ? <FieldError>{nameError}</FieldError> : (
              <FieldDescription>1–80 个字符，在交易列表中识别该应用。</FieldDescription>
            )}
          </Field>
          <Field data-invalid={originError ? true : undefined}>
            <FieldLabel htmlFor="pay-app-notify">通知回调域（可选）</FieldLabel>
            <Input
              id="pay-app-notify"
              value={notificationOrigin}
              placeholder="https://example.com"
              className={`font-mono ${PAY_TOUCH_BUTTON}`}
              aria-invalid={originError ? true : undefined}
              onChange={(event) => setNotificationOrigin(event.target.value)}
            />
            <FieldDescription>应用接收签名回调的域名；https（开发环境允许 localhost）。</FieldDescription>
          </Field>
          <Field>
            <FieldLabel htmlFor="pay-app-return">回跳域（可选）</FieldLabel>
            <Input
              id="pay-app-return"
              value={returnOrigin}
              placeholder="https://example.com"
              className={`font-mono ${PAY_TOUCH_BUTTON}`}
              onChange={(event) => setReturnOrigin(event.target.value)}
            />
            <FieldDescription>买家支付完成后回跳的域名；https（开发环境允许 localhost）。</FieldDescription>
          </Field>
          {originError ? <FieldError>{originError}</FieldError> : null}
          {serverError ? (
            <p role="alert" className="text-sm text-danger">{serverError}</p>
          ) : null}
        </div>
        <DialogFooter>
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => onOpenChange(false)} disabled={create.isPending}>
            取消
          </Button>
          <Button className={PAY_TOUCH_BUTTON} onClick={submit} disabled={create.isPending}>
            {create.isPending ? <Spinner data-icon="inline-start" /> : null}
            创建应用
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function CreatedSecretsDialog({
  created,
  onClose,
}: {
  created: PayAppCreated | null;
  onClose: () => void;
}) {
  return (
    <OneTimeSecretDialog
      open={created !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title="交易应用已创建"
      description={`应用「${created?.app.name ?? ""}」已创建；以下凭据之后可在应用详情页按需再次查看。`}
      alertTitle="请妥善保存"
      note="关闭后仍可在应用详情页「密钥」区按需查看明文（需要「查看交易密钥」能力；明文短时展示后自动清除）。"
      fields={
        created
          ? [
              { label: "appid", value: created.app.appid },
              { label: "API 密钥", value: created.apiSecret },
              { label: "通知签名密钥标识", value: created.webhookKeyId },
              { label: "通知签名密钥", value: created.webhookSecret },
            ]
          : []
      }
    />
  );
}

export function AppsPage() {
  const isMobile = useIsMobile(1024);
  const { can } = useCapabilities();
  const canOperate = can("pay:operate");
  const appsQuery = usePayApps();
  const [createOpen, setCreateOpen] = useState(false);
  const [created, setCreated] = useState<PayAppCreated | null>(null);

  const items = appsQuery.data?.items ?? [];
  const forbidden = isPayForbidden(appsQuery.error);

  const createButton = canOperate ? (
    <Button className={PAY_TOUCH_BUTTON} onClick={() => setCreateOpen(true)}>
      <PlusIcon data-icon="inline-start" />
      新建应用
    </Button>
  ) : undefined;

  const header = <PageHeader title="交易应用" />;

  if (forbidden) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="apps">
        <PageHeader title="交易应用" />
        <PayForbidden description="查看交易应用需要「查看交易」能力，或被分配到某个交易应用。" />
      </div>
    );
  }

  const emptyView = (
    <EmptyState
      icon={<WalletIcon />}
      title={appsQuery.isPending ? "加载交易应用…" : "还没有交易应用"}
      description="创建交易应用后获得 appid 与密钥；应用对接网关下单，买家付款后自动对账并回调通知。"
      action={createButton}
      secondaryAction={
        !canOperate ? <span className="text-xs text-muted-foreground">创建应用需要「操作交易」能力。</span> : undefined
      }
    />
  );

  return (
    <div className="flex flex-col gap-4" data-app="pay" data-screen="apps">
      <ListPageLayout
        header={header}
        toolbar={
          <Toolbar>
            <div className="ml-auto flex flex-wrap items-center gap-2">
              <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => void appsQuery.refetch()}>
                <RefreshCcwIcon data-icon="inline-start" />
                刷新
              </Button>
              {createButton}
            </div>
          </Toolbar>
        }
        isEmpty={!appsQuery.isPending && !appsQuery.isError && items.length === 0}
      >
        {appsQuery.isPending ? (
          isMobile ? (
            <MobileCardSkeleton rows={3} />
          ) : (
            <div className={PAY_TABLE_WRAP}>
              <Table>
                <TableCaption className="sr-only">交易应用列表加载中</TableCaption>
                <TableHeader className={PAY_TABLE_TH}>
                  <TableRow>
                    <TableHead scope="col">名称</TableHead>
                    <TableHead scope="col">appid</TableHead>
                    <TableHead scope="col" className={PAY_TABLE_SECONDARY}>归属账号</TableHead>
                    <TableHead scope="col">我的角色</TableHead>
                    <TableHead scope="col">状态</TableHead>
                    <TableHead scope="col" className={PAY_TABLE_TERTIARY}>创建时间</TableHead>
                    <TableHead scope="col" className="text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <TableSkeletonRows
                    rows={3}
                    columns={7}
                    columnClassName={(index) => (index === 2 ? PAY_TABLE_SECONDARY : index === 5 ? PAY_TABLE_TERTIARY : undefined)}
                  />
                </TableBody>
              </Table>
            </div>
          )
        ) : appsQuery.isError ? (
          <PayPanelError
            title="交易应用暂时无法加载"
            error={appsQuery.error}
            onRetry={() => void appsQuery.refetch()}
          />
        ) : items.length === 0 ? (
          emptyView
        ) : isMobile ? (
          <MobileCardList>
            {items.map((app) => (
              <Item key={app.id} variant="outline" role="listitem">
                <ItemContent className="min-w-0">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <ItemTitle className="min-w-0 max-w-full truncate">
                      <Link to={`/pay/apps/${app.id}`} className={`block min-w-0 truncate hover:underline ${PAY_TOUCH_LINK}`}>
                        {app.name}
                      </Link>
                    </ItemTitle>
                    <PayStatusBadge meta={PAY_APP_STATUS[app.status as keyof typeof PAY_APP_STATUS] ?? { tone: "neutral", label: app.status }} raw={app.status} />
                  </div>
                  <ItemDescription>
                    <span className="inline-flex items-center gap-1">
                      <span className="font-mono break-all">{app.appid}</span>
                      <CopyButton value={app.appid} label="复制 appid" size="icon-sm" className={PAY_TOUCH_ICON} />
                    </span>
                  </ItemDescription>
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                    <span>角色 {roleLabel(app.myRole)}</span>
                    <span>归属 {app.ownerAccountId.slice(0, 8)}…</span>
                    <span>创建于 {formatDateTime(app.createdAt)}</span>
                  </div>
                </ItemContent>
                <ItemActions>
                  <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} render={<Link to={`/pay/apps/${app.id}`} />} nativeButton={false}>
                    详情
                  </Button>
                </ItemActions>
              </Item>
            ))}
          </MobileCardList>
        ) : (
          <div className={PAY_TABLE_WRAP}>
            <Table className="min-w-0">
              <TableCaption className="sr-only">交易应用列表</TableCaption>
              <TableHeader className={PAY_TABLE_TH}>
                <TableRow>
                  <TableHead scope="col">名称</TableHead>
                  <TableHead scope="col">appid</TableHead>
                  <TableHead scope="col" className={PAY_TABLE_SECONDARY}>归属账号</TableHead>
                  <TableHead scope="col">我的角色</TableHead>
                  <TableHead scope="col">状态</TableHead>
                  <TableHead scope="col" className={PAY_TABLE_TERTIARY}>创建时间</TableHead>
                  <TableHead scope="col" className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((app: PayApp) => (
                  <TableRow key={app.id} className="group">
                    <TableCell className="font-medium max-w-56">
                      <Link to={`/pay/apps/${app.id}`} className="block truncate hover:underline" title={app.name}>
                        {app.name}
                      </Link>
                    </TableCell>
                    <TableCell>
                      <span className="inline-flex max-w-40 items-center gap-1">
                        <span className="min-w-0 truncate font-mono text-xs" title={app.appid}>{app.appid}</span>
                        <CopyButton value={app.appid} label="复制 appid" size="icon-sm" className={PAY_TOUCH_ICON} />
                      </span>
                    </TableCell>
                    <TableCell className={PAY_TABLE_SECONDARY}>
                      <span className="block max-w-20 truncate font-mono text-xs text-muted-foreground" title={app.ownerAccountId}>{app.ownerAccountId}</span>
                    </TableCell>
                    <TableCell>{roleLabel(app.myRole)}</TableCell>
                    <TableCell>
                      <PayStatusBadge meta={PAY_APP_STATUS[app.status as keyof typeof PAY_APP_STATUS] ?? { tone: "neutral", label: app.status }} raw={app.status} />
                    </TableCell>
                    <TableCell className={`${PAY_TABLE_TERTIARY} tabular-nums text-muted-foreground`}>
                      {formatDateTime(app.createdAt)}
                    </TableCell>
                    <TableCell className="text-right">
                      <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} render={<Link to={`/pay/apps/${app.id}`} />} nativeButton={false}>
                        详情
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </ListPageLayout>

      <CreateAppDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={(result) => {
          setCreateOpen(false);
          setCreated(result);
        }}
      />
      <CreatedSecretsDialog created={created} onClose={() => setCreated(null)} />
      {appsQuery.data ? (
        <p className="text-xs text-muted-foreground">共 {appsQuery.data.total} 个应用</p>
      ) : null}
    </div>
  );
}
