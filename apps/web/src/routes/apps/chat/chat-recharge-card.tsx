// FDE2E Hive web —— Chat 应用 /apps/chat 的「积分充值」卡片（feat-pay-products-recharge-queue）
//
// 契约：
//   GET  /api/apps/chat/recharge-config   读取积分充值配置（是否启用、收款交易应用 id）
//   PUT  /api/apps/chat/recharge-config   整体保存（启用时服务端校验应用 active + 回调域/回跳域 + 已绑定启用渠道）
//   GET  /api/pay/apps                    选择收款交易应用（管理员可读）
// 商品（积分包）改在 `/pay/products?category=chat-points` 维护；本卡只保留启用开关、
// 收款交易应用选择、保存/还原与脏态页脚。
// 自包含卡片：独立的脏态与保存按钮，不混入主配置表单的脏态/离开确认。
import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { CircleHelpIcon, RotateCcwIcon, ShoppingBagIcon, WalletIcon } from "lucide-react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
import { errorMessage } from "@/lib/errors";
import type { ChatRechargeConfig } from "@/lib/api";
import { useChatRechargeConfig, useSaveChatRechargeConfig } from "@/routes/apps/chat/chat-hooks";
import { usePayApps } from "@/routes/pay/pay-hooks";
import { PAY_TOUCH_BUTTON } from "@/routes/pay/pay-shared";

const PRODUCTS_LINK = "/pay/products?category=chat-points";

export function ChatRechargeCard() {
  const configQuery = useChatRechargeConfig();
  const appsQuery = usePayApps();
  const save = useSaveChatRechargeConfig();

  const [enabled, setEnabled] = useState(false);
  const [payAppId, setPayAppId] = useState("");
  const [error, setError] = useState<string | null>(null);

  const sync = (data: ChatRechargeConfig) => {
    setEnabled(data.enabled);
    setPayAppId(data.payAppId ?? "");
    setError(null);
  };

  useEffect(() => {
    if (configQuery.data) sync(configQuery.data);
  }, [configQuery.data]);

  const saved = configQuery.data;
  const savedSignature = useMemo(
    () => (saved ? JSON.stringify({ enabled: saved.enabled, payAppId: saved.payAppId ?? "" }) : ""),
    [saved],
  );
  const formSignature = useMemo(
    () => JSON.stringify({ enabled, payAppId }),
    [enabled, payAppId],
  );
  const dirty = Boolean(saved) && formSignature !== savedSignature;

  const apps = useMemo(() => appsQuery.data?.items ?? [], [appsQuery.data]);
  const appOptions = useMemo(
    () => apps.map((app) => ({ value: app.id, label: `${app.name}（${app.appid}）` })),
    [apps],
  );
  const selectedApp = apps.find((app) => app.id === payAppId) ?? null;

  const formError =
    error ||
    (enabled && !payAppId ? "启用积分充值需要选择收款交易应用" : null) ||
    (payAppId && appsQuery.isSuccess && !selectedApp ? "所选收款交易应用不存在，请重新选择" : null);

  if (configQuery.isPending) {
    return <Skeleton className="h-48 w-full rounded-xl" />;
  }
  if (configQuery.isError) {
    return (
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <WalletIcon className="size-4 text-muted-foreground" />
            积分充值
          </CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-2">
          <Alert variant="destructive">
            <AlertTitle>积分充值配置暂时无法加载</AlertTitle>
            <AlertDescription>{errorMessage(configQuery.error)}</AlertDescription>
          </Alert>
          <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} onClick={() => void configQuery.refetch()}>
            重试
          </Button>
        </CardContent>
      </Card>
    );
  }

  const submit = () => {
    if (!dirty || formError || save.isPending) return;
    save.mutate(
      {
        enabled,
        payAppId: payAppId.trim(),
      },
      {
        onSuccess: () => toast.success("积分充值配置已保存"),
        onError: (err) => {
          setError(errorMessage(err));
          toast.error(errorMessage(err));
        },
      },
    );
  };

  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-2">
          <CardTitle className="flex items-center gap-2">
            <WalletIcon className="size-4 text-muted-foreground" />
            积分充值
          </CardTitle>
          <div className="flex flex-wrap items-center gap-2">
            {saved?.updatedBy ? (
              <span className="text-xs text-muted-foreground">最近保存：{saved.updatedBy}</span>
            ) : null}
            <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} disabled={!dirty || save.isPending} onClick={() => saved && sync(saved)}>
              <RotateCcwIcon data-icon="inline-start" />
              还原
            </Button>
            <Button size="sm" className={PAY_TOUCH_BUTTON} disabled={!dirty || Boolean(formError) || save.isPending} onClick={submit}>
              {save.isPending ? <Spinner data-icon="inline-start" /> : null}
              保存积分充值
            </Button>
          </div>
        </div>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <Field orientation="horizontal">
          <Switch
            id="chat-recharge-enabled"
            checked={enabled}
            onCheckedChange={setEnabled}
            aria-label="启用积分充值"
          />
          <FieldLabel htmlFor="chat-recharge-enabled" className="whitespace-nowrap">
            启用积分充值
          </FieldLabel>
        </Field>

        <Field>
          <FieldLabel htmlFor="chat-recharge-app">收款交易应用</FieldLabel>
          {appsQuery.isError ? (
            <Alert variant="destructive">
              <AlertTitle>交易应用列表无法加载</AlertTitle>
              <AlertDescription>{errorMessage(appsQuery.error)}</AlertDescription>
            </Alert>
          ) : (
            <Select
              value={payAppId}
              onValueChange={(next) => setPayAppId(next ?? "")}
              items={appOptions}
            >
              <SelectTrigger id="chat-recharge-app" aria-label="收款交易应用" className={`w-full max-w-xl ${PAY_TOUCH_BUTTON}`}>
                <SelectValue placeholder="选择收款交易应用" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {apps.map((app) => (
                    <SelectItem key={app.id} value={app.id}>
                      {app.name}（{app.appid}）
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          )}
        </Field>

        <div className="flex items-center gap-1.5">
          <Button
            variant="outline"
            size="sm"
            className={PAY_TOUCH_BUTTON}
            render={<Link to={PRODUCTS_LINK} />}
            nativeButton={false}
          >
            <ShoppingBagIcon data-icon="inline-start" />
            管理商品
          </Button>
          <Tooltip>
            <TooltipTrigger
              render={
                <span
                  tabIndex={0}
                  aria-label="商品说明"
                  className="inline-flex text-muted-foreground"
                >
                  <CircleHelpIcon className="size-4" aria-hidden="true" />
                </span>
              }
            />
            <TooltipContent>积分包在「商品」页按分类 chat-points 维护（原价 −0.01..−0.10 元「幸运红包」或 +0.01..+0.10 元「手续费」由渠道收款码自动匹配）</TooltipContent>
          </Tooltip>
        </div>

        {formError ? <FieldError>{formError}</FieldError> : null}
      </CardContent>
      <CardFooter className="text-xs text-muted-foreground" data-testid="chat-recharge-status">
        {dirty ? "积分充值有未保存的修改" : "积分充值配置已保存"}
      </CardFooter>
    </Card>
  );
}
