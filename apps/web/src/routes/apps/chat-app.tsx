// FDE2E Hive web —— Chat 应用 /apps/chat（chat.fde2e.com 运行时配置：网关 / API Key / 模型 / 提示词）
//
// 组合层：PageHeader + 官方 Card/Field/Switch/Input/Textarea/Button/Alert。
// 契约：
//   GET  /api/apps/chat/config   读取配置（API Key 只回显掩码）
//   PUT  /api/apps/chat/config   保存配置（apiKey 留空保持，clearApiKey 清除）
//   POST /api/apps/chat/test     用表单或已保存配置探测网关 /v1/models
//
// 仅管理员可见（router 的 AdminOnly 兜底）；API Key 会下发到公开聊天站点，
// 页面上明确提示风险，避免误用高额度 Key。
import { useCallback, useEffect, useMemo, useState } from "react";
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
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import type { ChatAppConfig } from "@/lib/api";
import { errorInfo, errorMessage } from "@/lib/errors";
import {
  useChatAppConfig,
  useSaveChatAppConfig,
  useTestChatGateway,
} from "@/routes/apps/chat/chat-hooks";

const PAGE_TITLE = "Chat 应用";
const PAGE_DESC =
  "配置 chat.fde2e.com（纯前端聊天站）使用的网关地址、API Key、默认模型与系统提示词；保存后访客打开聊天页即可直接对话，无需自行填写 Key。";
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

function isLoopbackHttp(baseUrl: string): boolean {
  try {
    const url = new URL(baseUrl);
    if (url.protocol !== "http:") return false;
    return url.hostname === "localhost" || url.hostname === "127.0.0.1";
  } catch {
    return false;
  }
}

function validateBaseUrl(raw: string): string | null {
  const value = raw.trim();
  if (!value) return "网关地址不能为空";
  if (value.length > 512) return "网关地址过长";
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return "网关地址必须是合法的 URL";
  }
  if (url.protocol === "https:") return null;
  if (isLoopbackHttp(value)) return null;
  return "网关地址必须使用 https（仅本机回环允许 http）";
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

export function ChatApp() {
  const config = useChatAppConfig();
  const save = useSaveChatAppConfig();
  const test = useTestChatGateway();

  const [enabled, setEnabled] = useState(false);
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [clearApiKey, setClearApiKey] = useState(false);
  const [model, setModel] = useState("");
  const [modelsText, setModelsText] = useState("");
  const [systemPrompt, setSystemPrompt] = useState("");

  const syncForm = useCallback((data: ChatAppConfig) => {
    setEnabled(data.enabled);
    setBaseUrl(data.baseUrl);
    setApiKey("");
    setClearApiKey(false);
    setModel(data.model);
    setModelsText(modelsToText(data.models));
    setSystemPrompt(data.systemPrompt);
  }, []);

  useEffect(() => {
    if (config.data) syncForm(config.data);
  }, [config.data, syncForm]);

  const saved = config.data;

  const baseUrlError = baseUrl.trim() ? validateBaseUrl(baseUrl) : null;
  const modelError = model.trim() ? validateModel(model) : null;

  const hasUsableKey = saved
    ? (saved.apiKeyConfigured && !clearApiKey) || apiKey.trim().length > 0
    : false;
  const keyError =
    enabled && !hasUsableKey ? "启用前需要填写 API Key（或保留已保存的 Key）" : null;

  const serversModels = useMemo(() => parseModelsText(modelsText), [modelsText]);

  const dirty = saved
    ? enabled !== saved.enabled ||
      baseUrl.trim() !== saved.baseUrl ||
      apiKey.trim().length > 0 ||
      clearApiKey ||
      model.trim() !== saved.model ||
      modelsToText(serversModels) !== modelsToText(saved.models) ||
      systemPrompt !== saved.systemPrompt
    : false;

  const invalid = Boolean(baseUrlError || modelError || keyError);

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
    const baseErr = validateBaseUrl(baseUrl);
    if (baseErr) {
      toast.error(baseErr);
      return;
    }
    test.mutate(
      { baseUrl: baseUrl.trim(), apiKey: apiKey.trim() || undefined },
      {
        onSuccess: (result) => {
          toast.success(`连接成功：可用模型 ${result.count} 个（${result.latencyMs} ms）`);
        },
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  const submit = () => {
    if (invalid || !dirty) return;
    const trimmedKey = apiKey.trim();
    save.mutate(
      {
        enabled,
        baseUrl: baseUrl.trim(),
        ...(trimmedKey ? { apiKey: trimmedKey } : {}),
        ...(clearApiKey && !trimmedKey ? { clearApiKey: true } : {}),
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
  const keyStateLabel = !saved.apiKeyConfigured
    ? "未配置"
    : clearApiKey
      ? "保存后清除"
      : "已配置";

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
                chat.fde2e.com 启动时读取 <code>/api/chat/public-config</code>；启用后未配置的访客会自动使用这里的 Key。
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
                  关闭时 public-config 返回 {"{enabled:false}"}，聊天页回退到访客自己填写的本地 Key。
                </FieldDescription>
              </Field>

              <Alert>
                <AlertTitle>API Key 会下发给公开聊天站点</AlertTitle>
                <AlertDescription>
                  纯前端直连网关必须在浏览器里持有 Key：任何访问 chat.fde2e.com 的人都能看到并使用它。
                  请使用仅用于公开聊天、带额度或限流限制的 Key，不要填高权限主 Key。
                </AlertDescription>
              </Alert>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>网关与凭据</CardTitle>
              <CardDescription>Anthropic 兼容网关（/v1/messages 与 /v1/models）。</CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              <Field data-invalid={baseUrlError ? true : undefined}>
                <FieldLabel htmlFor="chat-base-url">网关地址</FieldLabel>
                <Input
                  id="chat-base-url"
                  value={baseUrl}
                  placeholder="https://fde2e.aiweb.xin"
                  autoComplete="off"
                  aria-invalid={baseUrlError ? true : undefined}
                  onChange={(event) => setBaseUrl(event.target.value)}
                />
                <FieldDescription>
                  不带尾部斜杠与查询串；必须 https（仅 localhost / 127.0.0.1 允许 http 调试）。
                </FieldDescription>
                <FieldError>{baseUrlError}</FieldError>
              </Field>

              <Field data-invalid={keyError ? true : undefined}>
                <FieldLabel htmlFor="chat-api-key">API Key</FieldLabel>
                <Input
                  id="chat-api-key"
                  type="password"
                  value={apiKey}
                  autoComplete="new-password"
                  placeholder={
                    saved.apiKeyConfigured && !clearApiKey
                      ? "已保存（留空保持不变）"
                      : "填写网关 API Key"
                  }
                  aria-invalid={keyError ? true : undefined}
                  onChange={(event) => {
                    setApiKey(event.target.value);
                    if (event.target.value.trim()) setClearApiKey(false);
                  }}
                />
                <FieldDescription>
                  当前状态：{keyStateLabel}
                  {saved.apiKeyConfigured && !clearApiKey ? `（${saved.apiKeyMask}）` : ""}；保存后服务端只回显掩码，明文加密存储。
                </FieldDescription>
                <FieldError>{keyError}</FieldError>
                {saved.apiKeyConfigured && !clearApiKey ? (
                  <div>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setClearApiKey(true);
                        setApiKey("");
                      }}
                    >
                      清除已保存的 Key
                    </Button>
                  </div>
                ) : null}
                {clearApiKey ? (
                  <FieldDescription>
                    保存后将清除已保存的 Key（同时会关闭公开配置，除非本次填写新 Key）。
                  </FieldDescription>
                ) : null}
              </Field>

              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  variant="outline"
                  disabled={Boolean(validateBaseUrl(baseUrl)) || test.isPending}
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
                  Key 留空时使用已保存的 Key 测试；不会保存任何修改。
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
              <CardDescription>控制聊天页默认模型、模型下拉列表与附加系统提示词。</CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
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
                  访客仍可在聊天页手动切换模型；此处是默认值。点击「测试连接」后可从此处直接选择网关模型。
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
                <Badge variant="outline">
                  Key {saved.apiKeyConfigured ? "已配置" : "未配置"}
                </Badge>
              </div>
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
                匿名只读，CORS 仅放行白名单来源（chat.fde2e.com 等）；关闭或未配置 Key 时返回 {"{enabled:false}"}。
              </span>
            </div>
            <Separator />
            <div className="flex flex-col gap-1">
              <span className="text-muted-foreground">保存影响</span>
              <span className="text-xs text-muted-foreground">
                每次保存都会写入审计日志（记录是否变更 Key，不记录 Key 明文）。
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
