// FDE2E Hive web —— Chat 应用 /apps/chat 的「积分充值」卡片（feat-chat-points-recharge）
//
// 契约：
//   GET  /api/apps/chat/recharge-config   读取积分充值配置（是否启用、收款交易应用 id、积分包）
//   PUT  /api/apps/chat/recharge-config   整体保存（启用时服务端校验应用 active + 回调域/回跳域 + 已绑定启用渠道）
//   GET  /api/pay/apps                    选择收款交易应用（管理员可读）
//
// 自包含卡片：独立的脏态与保存按钮，不混入主配置表单的脏态/离开确认。
import { useEffect, useMemo, useState } from "react";
import { PlusIcon, RotateCcwIcon, Trash2Icon, WalletIcon } from "lucide-react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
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
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { errorMessage } from "@/lib/errors";
import type { ChatRechargeConfig, ChatRechargePack } from "@/lib/api";
import { useChatRechargeConfig, useSaveChatRechargeConfig } from "@/routes/apps/chat/chat-hooks";
import { usePayApps } from "@/routes/pay/pay-hooks";
import { PAY_TOUCH_BUTTON } from "@/routes/pay/pay-shared";

const PACK_ID_PATTERN = /^[a-z0-9][a-z0-9_-]{1,31}$/;
const MAX_CREDITS = 100000000;
const MAX_PRICE = 9_999_999_998; // matches pay_orders.requested_cents / chat_recharge_orders.price_cents bigint CHECK

type PackRow = { id: string; title: string; creditsCents: string; priceCents: string };

function rowsFromConfig(packs: ChatRechargePack[] | undefined): PackRow[] {
  return (packs ?? []).map((pack) => ({
    id: pack.id,
    title: pack.title,
    creditsCents: String(pack.creditsCents),
    priceCents: String(pack.priceCents),
  }));
}

function parsePositiveInt(raw: string, max: number): { value: number | null; error: string | null } {
  const value = raw.trim();
  if (!/^\d+$/.test(value)) return { value: null, error: "必须是正整数" };
  const parsed = Number(value);
  if (!Number.isSafeInteger(parsed) || parsed < 1 || parsed > max) {
    return { value: null, error: `必须在 1 到 ${max} 之间` };
  }
  return { value: parsed, error: null };
}

function packRowsSignature(rows: PackRow[]): string {
  return JSON.stringify(
    rows.map((row) => ({
      id: row.id.trim(),
      title: row.title.trim(),
      creditsCents: row.creditsCents.trim(),
      priceCents: row.priceCents.trim(),
    })),
  );
}

export function ChatRechargeCard() {
  const configQuery = useChatRechargeConfig();
  const appsQuery = usePayApps();
  const save = useSaveChatRechargeConfig();

  const [enabled, setEnabled] = useState(false);
  const [payAppId, setPayAppId] = useState("");
  const [rows, setRows] = useState<PackRow[]>([]);
  const [error, setError] = useState<string | null>(null);

  const sync = (data: ChatRechargeConfig) => {
    setEnabled(data.enabled);
    setPayAppId(data.payAppId ?? "");
    setRows(rowsFromConfig(data.packs));
    setError(null);
  };

  useEffect(() => {
    if (configQuery.data) sync(configQuery.data);
  }, [configQuery.data]);

  const saved = configQuery.data;
  const savedSignature = useMemo(
    () =>
      saved
        ? JSON.stringify({ enabled: saved.enabled, payAppId: saved.payAppId ?? "", packs: packRowsSignature(rowsFromConfig(saved.packs)) })
        : "",
    [saved],
  );
  const formSignature = useMemo(
    () =>
      JSON.stringify({
        enabled,
        payAppId,
        packs: packRowsSignature(rows),
      }),
    [enabled, payAppId, rows],
  );
  const dirty = Boolean(saved) && formSignature !== savedSignature;

  const apps = useMemo(() => appsQuery.data?.items ?? [], [appsQuery.data]);
  const appOptions = useMemo(
    () => apps.map((app) => ({ value: app.id, label: `${app.name}（${app.appid}）` })),
    [apps],
  );
  const selectedApp = apps.find((app) => app.id === payAppId) ?? null;

  const packResult = useMemo(() => {
    const out: ChatRechargePack[] = [];
    const seen = new Set<string>();
    for (let index = 0; index < rows.length; index += 1) {
      const row = rows[index];
      const id = row.id.trim();
      if (!PACK_ID_PATTERN.test(id)) {
        return { packs: [], error: `第 ${index + 1} 行：积分包 id 须为 2..32 位小写字母/数字/_/-` };
      }
      if (seen.has(id)) return { packs: [], error: `第 ${index + 1} 行：积分包 id 重复（${id}）` };
      seen.add(id);
      const title = row.title.trim();
      if (!title || title.length > 80) return { packs: [], error: `第 ${index + 1} 行：名称须为 1..80 个字符` };
      const credits = parsePositiveInt(row.creditsCents, MAX_CREDITS);
      if (credits.error) return { packs: [], error: `第 ${index + 1} 行：到账积分${credits.error}` };
      const price = parsePositiveInt(row.priceCents, MAX_PRICE);
      if (price.error) return { packs: [], error: `第 ${index + 1} 行：售价（分）${price.error}` };
      out.push({ id, title, creditsCents: credits.value as number, priceCents: price.value as number });
    }
    return { packs: out, error: null as string | null };
  }, [rows]);

  const formError =
    error ||
    packResult.error ||
    (enabled && packResult.packs.length === 0 ? "启用积分充值至少需要 1 个积分包" : null) ||
    (enabled && !payAppId ? "启用积分充值需要选择收款交易应用" : null) ||
    (payAppId && appsQuery.isSuccess && !selectedApp ? "所选收款交易应用不存在，请重新选择" : null);

  const updateRow = (index: number, patch: Partial<PackRow>) => {
    setRows((prev) => prev.map((row, position) => (position === index ? { ...row, ...patch } : row)));
  };
  const addRow = () => {
    setRows((prev) => [...prev, { id: `p${prev.length + 1}`, title: "", creditsCents: "", priceCents: "" }]);
  };
  const removeRow = (index: number) => {
    setRows((prev) => prev.filter((_, position) => position !== index));
  };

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
        packs: packResult.packs,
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
          <div className="flex flex-col gap-1">
            <CardTitle className="flex items-center gap-2">
              <WalletIcon className="size-4 text-muted-foreground" />
              积分充值
            </CardTitle>
            <CardDescription>
              chat.fde2e.com 登录用户的「我的账号」弹窗购买积分包：下单创建 PAY 订单并跳转收银台，支付确认回调后自动提高该用户积分上限（Magpie cost 上限）并入账。收款应用须为启用状态、通知回调域与 Hive 同主机（如 https://hive.fde2e.com）、配置回跳域（如 https://chat.fde2e.com）并绑定至少一个启用渠道。
            </CardDescription>
          </div>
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
              <AlertDescription>{errorMessage(appsQuery.error)}（仍需具备交易模块权限；可先只编辑积分包，稍后再选择应用）</AlertDescription>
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
          <FieldDescription>
            在 /pay/apps 创建与配置；应用详情 URL 中的 id 即此处选项值。未配置通知回调域 / 回跳域或未绑定启用渠道会保存失败并提示。
          </FieldDescription>
        </Field>

        <div className="flex flex-col gap-2">
          <div className="flex items-center justify-between gap-2">
            <span className="text-sm font-medium">积分包</span>
            <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} onClick={addRow}>
              <PlusIcon data-icon="inline-start" />
              添加积分包
            </Button>
          </div>
          {rows.length === 0 ? (
            <p className="text-sm text-muted-foreground">尚未配置积分包；启用积分充值至少需要 1 个积分包。</p>
          ) : (
            <div className="overflow-x-auto rounded-lg border">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>id</TableHead>
                    <TableHead>名称</TableHead>
                    <TableHead>到账积分</TableHead>
                    <TableHead>售价（分）</TableHead>
                    <TableHead className="w-px" />
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {rows.map((row, index) => (
                    <TableRow key={index}>
                      <TableCell className="min-w-32">
                        <Input
                          aria-label={`积分包 ${index + 1} id`}
                          className={`font-mono ${PAY_TOUCH_BUTTON}`}
                          value={row.id}
                          placeholder="p100"
                          onChange={(event) => updateRow(index, { id: event.target.value })}
                        />
                      </TableCell>
                      <TableCell className="min-w-40">
                        <Input
                          aria-label={`积分包 ${index + 1} 名称`}
                          className={PAY_TOUCH_BUTTON}
                          value={row.title}
                          placeholder="100 积分"
                          onChange={(event) => updateRow(index, { title: event.target.value })}
                        />
                      </TableCell>
                      <TableCell className="min-w-28">
                        <Input
                          aria-label={`积分包 ${index + 1} 到账积分`}
                          className={PAY_TOUCH_BUTTON}
                          type="number"
                          min={1}
                          inputMode="numeric"
                          value={row.creditsCents}
                          onChange={(event) => updateRow(index, { creditsCents: event.target.value })}
                        />
                      </TableCell>
                      <TableCell className="min-w-28">
                        <Input
                          aria-label={`积分包 ${index + 1} 售价（分）`}
                          className={PAY_TOUCH_BUTTON}
                          type="number"
                          min={1}
                          inputMode="numeric"
                          value={row.priceCents}
                          onChange={(event) => updateRow(index, { priceCents: event.target.value })}
                        />
                      </TableCell>
                      <TableCell>
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          className="max-md:size-11 pointer-coarse:size-11"
                          aria-label={`移除积分包 ${index + 1}`}
                          onClick={() => removeRow(index)}
                        >
                          <Trash2Icon />
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
          <FieldDescription>
            售价单位为人民币分（1000 = ¥10.00）；用户实付会附加 0.01–0.99 元唯一尾数用于自动对账，到账积分按此处固定值。
          </FieldDescription>
        </div>

        {formError ? <FieldError>{formError}</FieldError> : null}
      </CardContent>
      <CardFooter className="text-xs text-muted-foreground" data-testid="chat-recharge-status">
        {dirty ? "积分充值有未保存的修改" : "积分充值配置已保存"}
      </CardFooter>
    </Card>
  );
}
