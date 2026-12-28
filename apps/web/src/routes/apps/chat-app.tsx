// FDE2E Hive web —— Chat 应用 /apps/chat（chat.fde2e.com 运行时配置：Magpie 服务 / 模型 / 提示词）
//
// 组合层：PageHeader + 官方 Card/Field/Switch/Input/Textarea/Select/Button/Alert。
// 契约：
//   GET  /api/apps/chat/config   读取配置（不含任何 API Key）
//   PUT  /api/apps/chat/config   保存运行时配置（按启用 Magpie 服务 id 绑定默认网关）
//   POST /api/apps/chat/test     用所选 Magpie 服务地址探测网关 /v1/models（管理员临时提供 Key）
//
// 登录用户的 API Key 由 Hive 按账号下发专属 Magpie Key（/api/chat/key/ensure），
// 本页不再保存或公开共享 API Key，也不再接受自定义网关 URL。
import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { PlugZapIcon, RotateCcwIcon } from "lucide-react";
import { toast } from "sonner";
import { useBeforeUnload, useBlocker } from "react-router";

import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import type { ChatAppConfig, MagpieService } from "@/lib/api";
import { errorInfo, errorMessage } from "@/lib/errors";
import {
  useChatAppConfig,
  useChatMagpieServices,
  useSaveChatAppConfig,
  useTestChatGateway,
} from "@/routes/apps/chat/chat-hooks";

const PAGE_TITLE = "Chat 应用";
const PAGE_DESC =
  "配置 chat.fde2e.com（纯前端聊天站）绑定的 Magpie 服务、默认模型、模型选择器开关与系统提示词；登录用户由 Hive 下发其本人专属的 Magpie Key，不再公开共享 API Key。";
const MODELS_PLACEHOLDER = "每行一个模型 id\n例如：\nauto/deepseek-v4.1-flash";

function parseModelsText(text: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const line of text.split(/\r?\n/)) {
    const item = line.trim();
    if (!item || seen.has(item)) continue;
    seen.add(item);
    out.push(item);
  }
  return out;
}

function modelsToText(models: string[]): string {
  return models.join("\n");
}

function validateModel(raw: string): string | null {
  const value = raw.trim();
  if (!value) return "默认模型不能为空";
  if (value.length > 128) return "默认模型过长（上限 128）";
  if (!/^[A-Za-z0-9][A-Za-z0-9._:/-]*$/.test(value)) {
    return "默认模型只能包含字母、数字与 . _ : / -";
  }
  return null;
}

function serviceLabel(service: MagpieService): string {
  const suffix = service.isDefault ? "（默认）" : "";
  return `${service.name}${suffix} · ${service.baseUrl}`;
}

export function ChatApp() {
  const config = useChatAppConfig();
  const services = useChatMagpieServices();
  const save = useSaveChatAppConfig();
  const test = useTestChatGateway();

  const [enabled, setEnabled] = useState(false);
  const [magpieServiceId, setMagpieServiceId] = useState("");
  const [showModelSelector, setShowModelSelector] = useState(true);
  const [testApiKey, setTestApiKey] = useState("");
  const [model, setModel] = useState("");
  const [modelsText, setModelsText] = useState("");
  const [systemPrompt, setSystemPrompt] = useState("");

  const syncForm = useCallback((data: ChatAppConfig) => {
    setEnabled(data.enabled);
    setMagpieServiceId(data.magpieServiceId ?? "");
    setShowModelSelector(data.showModelSelector ?? true);
    setTestApiKey("");
    setModel(data.model);
    setModelsText(modelsToText(data.models));
    setSystemPrompt(data.systemPrompt);
  }, []);

  useEffect(() => {
    if (config.data) syncForm(config.data);
  }, [config.data, syncForm]);

  const saved = config.data;
  const allServices = useMemo(() => services.data?.items ?? [], [services.data]);
  const enabledServices = useMemo(
    () => allServices.filter((item) => item.enabled),
    [allServices],
  );
  const selectedService = enabledServices.find((item) => item.id === magpieServiceId) ?? null;

  const modelError = model.trim() ? validateModel(model) : null;
  const serviceError =
    magpieServiceId && !selectedService
      ? "所选 Magpie 服务已停用或不存在，请重新选择已启用的服务"
      : !magpieServiceId
        ? "请选择已启用的 Magpie 服务"
        : null;

  const serversModels = useMemo(() => parseModelsText(modelsText), [modelsText]);

  const derivedBaseUrl = selectedService?.baseUrl ?? saved?.baseUrl ?? "";

  const dirty = saved
    ? enabled !== saved.enabled ||
      magpieServiceId !== (saved.magpieServiceId ?? "") ||
      showModelSelector !== saved.showModelSelector ||
      model.trim() !== saved.model ||
      modelsToText(serversModels) !== modelsToText(saved.models) ||
      systemPrompt !== saved.systemPrompt
    : false;

  const invalid = Boolean(
    modelError ||
      (magpieServiceId && !selectedService) ||
      (services.isSuccess && !selectedService),
  );

  const blocker = useBlocker(dirty);
  const warnBeforeUnload = useCallback(
    (event: BeforeUnloadEvent) => {
      if (!dirty) return;
      event.preventDefault();
      event.returnValue = "";
    },
    [dirty],
  );
  useBeforeUnload(warnBeforeUnload);

  if (config.isPending) {
    return (
      <>
        <PageHeader title={PAGE_TITLE} description={PAGE_DESC} />
        <div className="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_22rem]">
          <div className="flex flex-col gap-4">
            <Skeleton className="h-48 w-full rounded-xl" />
            <Skeleton className="h-72 w-full rounded-xl" />
          </div>
          <Skeleton className="h-56 w-full rounded-xl" />
        </div>
      </>
    );
  }

  if (config.isError || !saved) {
    const info = errorInfo(config.error);
    return (
      <>
        <PageHeader title={PAGE_TITLE} description={PAGE_DESC} />
        <ErrorState
          title="Chat 应用配置暂时无法加载"
          message={info.message}
          hint={info.hint}
          code={info.code}
          onRetry={() => void config.refetch()}
        />
      </>
    );
  }

  const reset = () => {
    syncForm(saved);
    test.reset();
  };

  const runTest = () => {
    if (!selectedService) {
      toast.error("请先选择已启用的 Magpie 服务");
      return;
    }
    if (!testApiKey.trim()) {
      toast.error("测试连接需要填写一个可用网关 API Key（不会保存）");
      return;
    }
    test.mutate(
      { magpieServiceId: selectedService.id, apiKey: testApiKey.trim() },
      {
        onSuccess: (result) => {
          toast.success(`连接成功：可用模型 ${result.count} 个（${result.latencyMs} ms）`);
        },
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  const submit = () => {
    if (invalid || !dirty || !selectedService) return;
    save.mutate(
      {
        enabled,
        magpieServiceId: selectedService.id,
        showModelSelector,
        model: model.trim(),
        models: serversModels,
        systemPrompt,
      },
      {
        onSuccess: () => toast.success("Chat 应用配置已保存"),
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  const testResult = test.data;
  const availableModels = testResult?.models ?? [];

  return (
    <>
      <PageHeader
        title={PAGE_TITLE}
        description={PAGE_DESC}
        actions={<Badge variant="outline">仅管理员可见</Badge>}
      />

      <div className="grid items-start gap-4 pb-32 sm:pb-20 xl:grid-cols-[minmax(0,1fr)_22rem]">
        <div className="flex flex-col gap-4">
          <Card>
            <CardHeader>
              <CardTitle>公开运行时配置</CardTitle>
              <CardDescription>
                chat.fde2e.com 启动时读取 <code>/api/chat/public-config</code>；启用后只下发由所选 Magpie 服务派生的网关地址、模型选择器开关、模型与提示词，不下发任何共享 API Key。
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              <Field orientation="horizontal">
                <Switch
                  id="chat-enabled"
                  checked={enabled}
                  onCheckedChange={setEnabled}
                  aria-label="启用公开聊天配置"
                />
                <FieldLabel htmlFor="chat-enabled">启用公开聊天配置</FieldLabel>
                <FieldDescription>
                  关闭时 public-config 返回 {"{enabled:false}"}，聊天页提示先登录 Hive 账号或在设置中填写本地 Key。
                </FieldDescription>
              </Field>

              <Alert>
                <AlertTitle>Key 按登录用户下发</AlertTitle>
                <AlertDescription>
                  用户登录 chat.fde2e.com 后，Hive 首次使用时会为其创建专属 Magpie Key（绑定到下方所选的服务，未选时回退默认启用服务）；
                  公开配置接口绝不返回任何共享 Key。
                </AlertDescription>
              </Alert>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>默认网关（Magpie 服务）</CardTitle>
              <CardDescription>
                chat 运行时网关地址不再手填，而是绑定到已启用的 Magpie 服务；派生 baseUrl 来自该服务。
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              {services.isError ? (
                <Alert variant="destructive">
                  <AlertTitle>Magpie 服务列表暂时无法加载</AlertTitle>
                  <AlertDescription>
                    {errorInfo(services.error).message}
                  </AlertDescription>
                </Alert>
              ) : null}

              {!services.isPending && !services.isError && enabledServices.length === 0 ? (
                <Alert>
                  <AlertTitle>还没有可用的 Magpie 服务</AlertTitle>
                  <AlertDescription>
                    请先前往 <Link to="/apps/magpie" className="underline">Magpie 服务页</Link> 新增并启用实例，再回来选择默认网关。
                  </AlertDescription>
                </Alert>
              ) : null}

              <Field data-invalid={magpieServiceId && !selectedService ? true : undefined}>
                <FieldLabel htmlFor="chat-magpie-service">默认网关绑定的 Magpie 服务</FieldLabel>
                <Select
                  value={selectedService ? selectedService.id : ""}
                  onValueChange={(value) => {
                    if (typeof value === "string") setMagpieServiceId(value);
                  }}
                  items={enabledServices.map((item) => ({
                    label: serviceLabel(item),
                    value: item.id,
                  }))}
                  disabled={enabledServices.length === 0}
                >
                  <SelectTrigger id="chat-magpie-service" className="w-full">
                    <SelectValue placeholder="选择已启用的 Magpie 服务" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {enabledServices.map((item) => (
                        <SelectItem key={item.id} value={item.id}>
                          {serviceLabel(item)}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
                <FieldDescription>
                  保存时校验服务存在且已启用；绑定中的服务被停用或删除会被服务端拒绝，避免留下悬空配置。
                </FieldDescription>
                <FieldError>{magpieServiceId && !selectedService ? serviceError : null}</FieldError>
              </Field>

              <Field>
                <FieldLabel htmlFor="chat-derived-base-url">派生网关地址（只读）</FieldLabel>
                <Input
                  id="chat-derived-base-url"
                  value={derivedBaseUrl}
                  placeholder="由所选 Magpie 服务决定"
                  readOnly
                  aria-readonly="true"
                  className="font-mono text-xs"
                />
                <FieldDescription>
                  只读派生值：来自所选服务的 baseUrl（未绑定时回退默认启用服务）。不再支持自定义网关地址。
                </FieldDescription>
              </Field>

              <Field>
                <FieldLabel htmlFor="chat-test-api-key">测试用 API Key</FieldLabel>
                <Input
                  id="chat-test-api-key"
                  type="password"
                  value={testApiKey}
                  autoComplete="new-password"
                  placeholder="点击测试连接时临时使用的网关 Key（不会保存或回显）"
                  onChange={(event) => setTestApiKey(event.target.value)}
                />
                <FieldDescription>仅用于测试连接与拉取模型列表，不写入配置、不进入审计。</FieldDescription>
              </Field>

              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  variant="outline"
                  disabled={!selectedService || test.isPending}
                  onClick={runTest}
                >
                  {test.isPending ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <PlugZapIcon data-icon="inline-start" />
                  )}
                  测试连接并获取模型
                </Button>
                <span className="text-xs text-muted-foreground">
                  使用所选服务的 baseUrl 与上方临时 Key 测试；不会保存任何修改。
                </span>
              </div>

              {testResult ? (
                <Alert>
                  <AlertTitle>
                    连接成功：{testResult.count} 个可用模型（{testResult.latencyMs} ms）
                  </AlertTitle>
                  <AlertDescription>
                    <div className="flex flex-col gap-2">
                      <span className="break-all text-xs">
                        {availableModels.length > 0
                          ? availableModels.map((item) => item.id).join("、")
                          : "网关未返回任何模型"}
                      </span>
                      {availableModels.length > 0 ? (
                        <div>
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() =>
                              setModelsText(
                                modelsToText(availableModels.map((item) => item.id)),
                              )
                            }
                          >
                            填入可选模型
                          </Button>
                        </div>
                      ) : null}
                    </div>
                  </AlertDescription>
                </Alert>
              ) : null}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>模型与提示词</CardTitle>
              <CardDescription>控制聊天页模型选择器、默认模型、模型下拉列表与附加系统提示词。</CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              <Field orientation="horizontal">
                <Switch
                  id="chat-show-model-selector"
                  checked={showModelSelector}
                  onCheckedChange={setShowModelSelector}
                  aria-label="显示模型选择器"
                />
                <FieldLabel htmlFor="chat-show-model-selector">显示模型选择器</FieldLabel>
                <FieldDescription>
                  关闭后聊天页隐藏模型选择器（固定使用默认模型）。
                </FieldDescription>
              </Field>

              <Field data-invalid={modelError ? true : undefined}>
                <FieldLabel htmlFor="chat-model">默认模型</FieldLabel>
                <Input
                  id="chat-model"
                  value={model}
                  list="chat-available-models"
                  placeholder="auto/deepseek-v4.1-flash"
                  autoComplete="off"
                  aria-invalid={modelError ? true : undefined}
                  onChange={(event) => setModel(event.target.value)}
                />
                <datalist id="chat-available-models">
                  {[...new Set([...serversModels, ...availableModels.map((item) => item.id)])].map(
                    (id) => (
                      <option key={id} value={id} />
                    ),
                  )}
                </datalist>
                <FieldDescription>
                  访客仍可在聊天页手动切换模型（模型选择器显示时）；此处是默认值。点击「测试连接」后可从此处直接选择网关模型。
                </FieldDescription>
                <FieldError>{modelError}</FieldError>
              </Field>

              <Field>
                <FieldLabel htmlFor="chat-models">可选模型列表</FieldLabel>
                <Textarea
                  id="chat-models"
                  value={modelsText}
                  placeholder={MODELS_PLACEHOLDER}
                  aria-label="可选模型列表"
                  onChange={(event) => setModelsText(event.target.value)}
                />
                <FieldDescription>
                  每行一个模型 id（最多 200 个）；留空时聊天页展示网关 <code>/v1/models</code> 返回的全部模型。
                </FieldDescription>
              </Field>

              <Field>
                <FieldLabel htmlFor="chat-system-prompt">附加系统提示词</FieldLabel>
                <Textarea
                  id="chat-system-prompt"
                  value={systemPrompt}
                  placeholder="可选；会附加到聊天页每次请求的系统提示词末尾"
                  aria-label="附加系统提示词"
                  onChange={(event) => setSystemPrompt(event.target.value)}
                />
                <FieldDescription>上限 8000 字；留空使用聊天页内置默认提示词。</FieldDescription>
              </Field>
            </CardContent>
          </Card>
        </div>

        <Card className="xl:sticky xl:top-[calc(var(--header-height)+1rem)]">
          <CardHeader>
            <CardTitle>生效方式与状态</CardTitle>
            <CardDescription>保存后立即对 chat.fde2e.com 生效（前端刷新配置）。</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-3 text-sm">
            <div className="flex flex-col gap-1">
              <span className="text-muted-foreground">当前保存的状态</span>
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant={saved.enabled ? "default" : "secondary"}>
                  {saved.enabled ? "已启用" : "未启用"}
                </Badge>
                <Badge variant="outline">Key 按登录用户专属下发</Badge>
                <Badge variant="outline">
                  {saved.showModelSelector ? "模型选择器显示" : "模型选择器隐藏"}
                </Badge>
              </div>
              <span className="text-xs text-muted-foreground">
                默认网关：{saved.magpieServiceName || saved.magpieServiceId || "未绑定"}（{saved.baseUrl || "无派生地址"}）
              </span>
              <span className="text-xs text-muted-foreground">
                默认模型：{saved.model}
                {saved.updatedAt
                  ? ` · 最近保存：${new Date(saved.updatedAt).toLocaleString("zh-CN")}`
                  : " · 尚未保存过"}
                {saved.updatedBy ? `（${saved.updatedBy}）` : ""}
              </span>
            </div>
            <Separator />
            <div className="flex flex-col gap-1">
              <span className="font-medium">公共配置接口</span>
              <code className="break-all text-xs">GET https://hive.fde2e.com/api/chat/public-config</code>
              <span className="text-xs text-muted-foreground">
                匿名只读，CORS 仅放行白名单来源（chat.fde2e.com 等）；只含派生网关地址/模型选择器开关/模型/提示词，不含任何 Key；关闭时返回 {"{enabled:false}"}。
              </span>
            </div>
            <Separator />
            <div className="flex flex-col gap-1">
              <span className="text-muted-foreground">保存影响</span>
              <span className="text-xs text-muted-foreground">
                每次保存都会写入审计日志。用户专属 Key 与余额管理请前往「Magpie 服务」页。
              </span>
            </div>
          </CardContent>
        </Card>
      </div>

      <div className="sticky bottom-4 z-10 flex flex-wrap items-center gap-3 rounded-xl border bg-surface-card p-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-sm font-medium" aria-live="polite">
            {dirty ? "有未保存的修改" : "所有修改已保存"}
          </span>
          <span className="text-xs text-muted-foreground">
            {dirty
              ? invalid
                ? "请先修正表单中的错误再保存。"
                : "保存后 chat.fde2e.com 刷新即可使用新配置。"
              : "当前表单与已生效配置一致。"}
          </span>
        </div>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="outline" disabled={!dirty || save.isPending} onClick={reset}>
            <RotateCcwIcon data-icon="inline-start" />
            还原
          </Button>
          <Button disabled={!dirty || invalid || save.isPending} onClick={submit}>
            {save.isPending && <Spinner data-icon="inline-start" />}
            保存修改
          </Button>
        </div>
      </div>

      <AlertDialog
        open={blocker.state === "blocked"}
        onOpenChange={(open) => {
          if (!open && blocker.state === "blocked") blocker.reset();
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>放弃未保存的修改？</AlertDialogTitle>
            <AlertDialogDescription>
              Chat 应用配置尚未保存，离开后这些修改将丢失。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>继续编辑</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (blocker.state === "blocked") blocker.proceed();
              }}
            >
              放弃修改并离开
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
