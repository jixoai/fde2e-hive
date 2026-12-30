// FDE2E Hive web —— Chat 应用 /apps/chat（chat.fde2e.com 运行时配置：Magpie 服务 / 模型 / 分组覆盖 / 提示词）
//
// 组合层：PageHeader + 官方 Card/Field/Switch/Input/Textarea/Select/Button/Table/Alert。
// 契约：
//   GET  /api/apps/chat/config   读取配置（不含任何 API Key；models 为对象数组，groupOverrides 为 vip/svip 覆盖）
//   PUT  /api/apps/chat/config   保存运行时配置（按启用 Magpie 服务 id 绑定默认网关；顶层 model/models 即 normal 组）
//   POST /api/apps/chat/test     用所选 Magpie 服务地址探测网关 /v1/models（管理员临时提供 Key）
//
// 登录用户的 API Key 由 Hive 按账号下发专属 Magpie Key（/api/chat/key/ensure），
// 本页不再保存或公开共享 API Key，也不再接受自定义网关 URL。
// 分组继承链：normal ← vip ← svip；每组 mode=inherit/append/overwrite。
import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { PlusIcon, PlugZapIcon, RotateCcwIcon, Trash2Icon } from "lucide-react";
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import type {
  ChatAppConfig,
  ChatAppConfigInput,
  ChatGroupOverride,
  ChatGroupOverrideMode,
  ChatModelConfig,
  MagpieService,
  ThinkingEffort,
} from "@/lib/api";
import { errorInfo, errorMessage } from "@/lib/errors";
import {
  useChatAppConfig,
  useChatMagpieServices,
  useSaveChatAppConfig,
  useTestChatGateway,
} from "@/routes/apps/chat/chat-hooks";
import { ChatRechargeCard } from "@/routes/apps/chat/chat-recharge-card";

const PAGE_TITLE = "Chat 应用";
const PAGE_DESC =
  "配置 chat.fde2e.com（纯前端聊天站）绑定的 Magpie 服务、默认模型与模型元数据、VIP/SVIP 分组覆盖、模型选择器开关与系统提示词；登录用户由 Hive 下发其本人专属的 Magpie Key，不再公开共享 API Key。";

const THINKING_EFFORTS: ThinkingEffort[] = ["low", "medium", "high", "xhigh", "max"];
const UN_SET = "unset";
const EFFORT_OPTIONS: { label: string; value: string }[] = [
  { label: "未设置", value: UN_SET },
  ...THINKING_EFFORTS.map((item) => ({ label: item, value: item })),
];

const OVERRIDE_GROUPS: { key: "vip" | "svip"; label: string; parent: string }[] = [
  { key: "vip", label: "VIP 组", parent: "normal" },
  { key: "svip", label: "SVIP 组", parent: "vip" },
];

const MODE_OPTIONS: { label: string; value: ChatGroupOverrideMode }[] = [
  { label: "继承父组（inherit）", value: "inherit" },
  { label: "按 id 覆盖/追加（append）", value: "append" },
  { label: "完全覆盖（overwrite）", value: "overwrite" },
];

const MODEL_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$/;
const MAX_CONTEXT_TOKENS_MAX = 10000000;
const THINKING_BUDGET_MIN = 1024;
const THINKING_BUDGET_MAX = 1000000;

type ModelRow = {
  id: string;
  displayName: string;
  thinkingEffort: ThinkingEffort | "";
  maxContextTokens: string;
  temperature: string;
  thinkingBudgetTokens: string;
};

const emptyModelRow = (): ModelRow => ({
  id: "",
  displayName: "",
  thinkingEffort: "",
  maxContextTokens: "",
  temperature: "",
  thinkingBudgetTokens: "",
});

type OverrideRow = {
  mode: ChatGroupOverrideMode;
  model: string;
  models: ModelRow[];
};

type OverrideRows = { vip: OverrideRow; svip: OverrideRow };

function rowsFromModels(models: ChatModelConfig[] | undefined): ModelRow[] {
  return (models ?? []).map((item) => ({
    id: item.id,
    displayName: item.displayName ?? item.id,
    thinkingEffort: item.thinkingEffort ?? "",
    maxContextTokens:
      item.maxContextTokens === null || item.maxContextTokens === undefined
        ? ""
        : String(item.maxContextTokens),
    temperature:
      item.temperature === null || item.temperature === undefined ? "" : String(item.temperature),
    thinkingBudgetTokens:
      item.thinkingBudgetTokens === null || item.thinkingBudgetTokens === undefined
        ? ""
        : String(item.thinkingBudgetTokens),
  }));
}

function emptyOverrideRow(): OverrideRow {
  return { mode: "inherit", model: "", models: [] };
}

function overrideRowsFromConfig(config: ChatAppConfig): OverrideRows {
  const read = (key: "vip" | "svip"): OverrideRow => {
    const raw = config.groupOverrides?.[key];
    if (!raw) return emptyOverrideRow();
    const mode = raw.mode ?? "inherit";
    if (mode === "inherit") return emptyOverrideRow();
    return {
      mode,
      model: raw.model ?? "",
      models: rowsFromModels(raw.models),
    };
  };
  return { vip: read("vip"), svip: read("svip") };
}

function validateModelId(raw: string): string | null {
  const value = raw.trim();
  if (!value) return "模型 ID 不能为空";
  if (value.length > 128) return "模型 ID 过长（上限 128）";
  if (!MODEL_PATTERN.test(value)) return "模型 ID 只能包含字母、数字与 . _ : / -";
  return null;
}

function validateDisplayName(raw: string): string | null {
  const value = raw.trim();
  if (!value) return null;
  if (value.length > 64) return "展示名过长（上限 64 字）";
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f]/.test(value)) return "展示名不能包含控制字符";
  return null;
}

function parseMaxContextTokens(raw: string): { value: number | null; error: string | null } {
  const value = raw.trim();
  if (!value) return { value: null, error: null };
  if (!/^\d+$/.test(value)) {
    return { value: null, error: "最大上下文 token 必须是正整数（空＝未设置）" };
  }
  const parsed = Number(value);
  if (parsed === 0) return { value: null, error: null };
  if (parsed < 1 || parsed > MAX_CONTEXT_TOKENS_MAX) {
    return { value: null, error: `最大上下文 token 必须在 1 到 ${MAX_CONTEXT_TOKENS_MAX} 之间` };
  }
  return { value: parsed, error: null };
}

function parseTemperature(raw: string): { value: number | null; error: string | null } {
  const value = raw.trim();
  if (!value) return { value: null, error: null };
  if (!/^(?:0(?:\.\d+)?|1(?:\.0+)?)$/.test(value)) {
    return { value: null, error: "采样温度必须是 0 到 1 之间的数值（空＝未设置）" };
  }
  const parsed = Number(value);
  if (!Number.isFinite(parsed) || parsed < 0 || parsed > 1) {
    return { value: null, error: "采样温度必须是 0 到 1 之间的数值（空＝未设置）" };
  }
  return { value: parsed, error: null };
}

function parseThinkingBudgetTokens(raw: string): { value: number | null; error: string | null } {
  const value = raw.trim();
  if (!value) return { value: null, error: null };
  if (!/^\d+$/.test(value)) {
    return { value: null, error: "最大思考量必须是整数（空＝未设置）" };
  }
  const parsed = Number(value);
  if (parsed === 0) return { value: null, error: null };
  if (parsed < THINKING_BUDGET_MIN || parsed > THINKING_BUDGET_MAX) {
    return {
      value: null,
      error: `最大思考量必须在 ${THINKING_BUDGET_MIN} 到 ${THINKING_BUDGET_MAX} 之间`,
    };
  }
  return { value: parsed, error: null };
}

type ModelsResult = { models: ChatModelConfig[]; error: string | null };

function buildModelsPayload(rows: ModelRow[], scope: string): ModelsResult {
  const seen = new Set<string>();
  const models: ChatModelConfig[] = [];
  for (let index = 0; index < rows.length; index += 1) {
    const row = rows[index];
    const id = row.id.trim();
    const idError = validateModelId(id);
    if (idError) {
      return { models: [], error: `${scope}第 ${index + 1} 行：${idError}` };
    }
    if (seen.has(id)) {
      return { models: [], error: `${scope}第 ${index + 1} 行：模型 ID 重复（${id}）` };
    }
    seen.add(id);
    const nameError = validateDisplayName(row.displayName);
    if (nameError) {
      return { models: [], error: `${scope}第 ${index + 1} 行：${nameError}` };
    }
    const name = row.displayName.trim() || id;
    const maxTokens = parseMaxContextTokens(row.maxContextTokens);
    if (maxTokens.error) {
      return { models: [], error: `${scope}第 ${index + 1} 行：${maxTokens.error}` };
    }
    const temperature = parseTemperature(row.temperature);
    if (temperature.error) {
      return { models: [], error: `${scope}第 ${index + 1} 行：${temperature.error}` };
    }
    const thinkingBudget = parseThinkingBudgetTokens(row.thinkingBudgetTokens);
    if (thinkingBudget.error) {
      return { models: [], error: `${scope}第 ${index + 1} 行：${thinkingBudget.error}` };
    }
    models.push({
      id,
      displayName: name,
      thinkingEffort: row.thinkingEffort === "" ? null : row.thinkingEffort,
      maxContextTokens: maxTokens.value,
      temperature: temperature.value,
      thinkingBudgetTokens: thinkingBudget.value,
    });
  }
  return { models, error: null };
}

function upsertModels(base: ChatModelConfig[], extra: ChatModelConfig[]): ChatModelConfig[] {
  const out = base.map((item) => ({ ...item }));
  const index = new Map(out.map((item, position) => [item.id, position]));
  for (const item of extra) {
    const existing = index.get(item.id);
    if (existing !== undefined) {
      out[existing] = { ...item };
      continue;
    }
    index.set(item.id, out.length);
    out.push({ ...item });
  }
  return out;
}

// buildGroupPayload turns UI rows into the PUT groupOverrides payload. A
// group in inherit mode sends an explicit {mode:"inherit"} and nothing else.
type OverridePayload = Record<string, ChatGroupOverride>;
type GroupBuild =
  | { payload: ChatGroupOverride; nextModel: string; nextModels: ChatModelConfig[]; error: null }
  | { payload: null; nextModel: string; nextModels: ChatModelConfig[]; error: string };

function buildOneGroupOverride(
  group: { key: "vip" | "svip"; label: string },
  row: OverrideRow,
  parentModel: string,
  parentModels: ChatModelConfig[],
): GroupBuild {
  if (row.mode === "inherit") {
    return {
      payload: { mode: "inherit" },
      nextModel: parentModel,
      nextModels: parentModels,
      error: null,
    };
  }
  const built = buildModelsPayload(row.models, `${group.label} `);
  if (built.error) {
    return { payload: null, nextModel: parentModel, nextModels: parentModels, error: built.error };
  }
  let models = built.models;
  if (row.mode === "append") {
    models = upsertModels(parentModels, models);
  } else if (models.length === 0) {
    return {
      payload: null,
      nextModel: parentModel,
      nextModels: parentModels,
      error: `${group.label}：完全覆盖模式至少需要一个模型`,
    };
  }
  const error = checkOverrideModel(group.label, row.model, models, parentModel);
  if (error) {
    return { payload: null, nextModel: parentModel, nextModels: parentModels, error };
  }
  const explicitModel = row.model.trim() || null;
  return {
    payload: {
      mode: row.mode,
      model: explicitModel,
      // append sends only the group's own upsert entries; the server merges
      // them onto the parent result. overwrite sends the full replacement.
      models: built.models.map((item) => ({ ...item })),
    },
    nextModel: explicitModel ?? parentModel,
    nextModels: models,
    error: null,
  };
}

function buildGroupPayload(
  baseModelRaw: string,
  baseModels: ChatModelConfig[],
  overrides: OverrideRows,
): { overrides: OverridePayload; errors: Partial<Record<"vip" | "svip", string>> } {
  const payload: OverridePayload = {};
  const errors: Partial<Record<"vip" | "svip", string>> = {};
  let resolvedModel = baseModelRaw.trim();
  let resolvedModels = baseModels.map((item) => ({ ...item }));
  for (const group of OVERRIDE_GROUPS) {
    // Once the chain is broken (parent had an error), later groups cannot be
    // evaluated reliably; stop and report nothing further.
    if (Object.keys(errors).length > 0) break;
    const build = buildOneGroupOverride(group, overrides[group.key], resolvedModel, resolvedModels);
    if (build.error !== null) {
      errors[group.key] = build.error;
      break;
    }
    payload[group.key] = build.payload;
    resolvedModel = build.nextModel;
    resolvedModels = build.nextModels;
  }
  return { overrides: payload, errors };
}

function checkOverrideModel(
  label: string,
  rawModel: string,
  models: ChatModelConfig[],
  parentModel: string,
): string | null {
  const value = rawModel.trim();
  if (value) {
    const idError = validateModelId(value);
    if (idError) return `${label}：${idError}`;
    if (models.length > 0 && !models.some((item) => item.id === value)) {
      return `${label}：默认模型必须是本组可选模型之一`;
    }
    return null;
  }
  if (models.length > 0 && !models.some((item) => item.id === parentModel)) {
    return `${label}：继承的默认模型（${parentModel}）不在本组可选模型中，请填写本组默认模型`;
  }
  return null;
}

function serviceLabel(service: MagpieService): string {
  const suffix = service.isDefault ? "（默认）" : "";
  return `${service.name}${suffix} · ${service.baseUrl}`;
}

type ModelTableProps = {
  scope: string;
  rows: ModelRow[];
  onChange: (rows: ModelRow[]) => void;
};

function ModelTable({ scope, rows, onChange }: ModelTableProps) {
  const rowName = (index: number) => (scope ? `${scope} 模型 ${index + 1}` : `模型 ${index + 1}`);
  const update = (index: number, patch: Partial<ModelRow>) => {
    onChange(rows.map((row, position) => (position === index ? { ...row, ...patch } : row)));
  };
  const remove = (index: number) => {
    onChange(rows.filter((_, position) => position !== index));
  };
  const add = () => {
    onChange([...rows, emptyModelRow()]);
  };

  return (
    <div className="flex flex-col gap-2">
      {rows.length === 0 ? (
        <div className="rounded-lg border border-dashed p-3 text-sm text-muted-foreground">
          尚未配置模型；留空表示使用网关 <code>/v1/models</code> 返回的全部模型。
        </div>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>模型 ID</TableHead>
                <TableHead>展示名</TableHead>
                <TableHead>推理强度</TableHead>
                <TableHead>最大上下文</TableHead>
                <TableHead>温度</TableHead>
                <TableHead>最大思考量</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row, index) => (
                <TableRow key={`${scope}-${index}`}>
                  <TableCell className="min-w-44">
                    <Input
                      value={row.id}
                      placeholder="auto/deepseek-v4.1-flash"
                      autoComplete="off"
                      aria-label={`${rowName(index)} ID`}
                      onChange={(event) => update(index, { id: event.target.value })}
                    />
                  </TableCell>
                  <TableCell className="min-w-36">
                    <Input
                      value={row.displayName}
                      placeholder={row.id.trim() || "未设置＝模型 ID"}
                      autoComplete="off"
                      aria-label={`${rowName(index)} 展示名`}
                      onChange={(event) => update(index, { displayName: event.target.value })}
                    />
                  </TableCell>
                  <TableCell className="min-w-32">
                    <Select
                      value={row.thinkingEffort || UN_SET}
                      onValueChange={(value) => {
                        const next = typeof value === "string" && value !== UN_SET ? (value as ThinkingEffort) : "";
                        update(index, { thinkingEffort: next });
                      }}
                      items={EFFORT_OPTIONS}
                    >
                      <SelectTrigger
                        className="w-full"
                        aria-label={`${rowName(index)} 推理强度`}
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {EFFORT_OPTIONS.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </TableCell>
                  <TableCell className="min-w-32">
                    <Input
                      value={row.maxContextTokens}
                      inputMode="numeric"
                      placeholder="未设置"
                      autoComplete="off"
                      aria-label={`${rowName(index)} 最大上下文`}
                      onChange={(event) => update(index, { maxContextTokens: event.target.value })}
                    />
                  </TableCell>
                  <TableCell className="min-w-24">
                    <Input
                      value={row.temperature}
                      inputMode="decimal"
                      placeholder="未设置"
                      autoComplete="off"
                      aria-label={`${rowName(index)} 温度`}
                      onChange={(event) => update(index, { temperature: event.target.value })}
                    />
                  </TableCell>
                  <TableCell className="min-w-32">
                    <Input
                      value={row.thinkingBudgetTokens}
                      inputMode="numeric"
                      placeholder="未设置"
                      autoComplete="off"
                      aria-label={`${rowName(index)} 最大思考量`}
                      onChange={(event) =>
                        update(index, { thinkingBudgetTokens: event.target.value })
                      }
                    />
                  </TableCell>
                  <TableCell className="text-right">
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      aria-label={`删除${rowName(index)}`}
                      onClick={() => remove(index)}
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
      <div>
        <Button type="button" variant="outline" size="sm" onClick={add}>
          <PlusIcon data-icon="inline-start" />
          添加模型
        </Button>
      </div>
    </div>
  );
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
  const [modelRows, setModelRows] = useState<ModelRow[]>([]);
  const [overrides, setOverrides] = useState<OverrideRows>(() => ({
    vip: emptyOverrideRow(),
    svip: emptyOverrideRow(),
  }));
  const [systemPrompt, setSystemPrompt] = useState("");
  const [formError, setFormError] = useState<string | null>(null);

  const syncForm = useCallback((data: ChatAppConfig) => {
    setEnabled(data.enabled);
    setMagpieServiceId(data.magpieServiceId ?? "");
    setShowModelSelector(data.showModelSelector ?? true);
    setTestApiKey("");
    setModel(data.model);
    setModelRows(rowsFromModels(data.models));
    setOverrides(overrideRowsFromConfig(data));
    setSystemPrompt(data.systemPrompt);
    setFormError(null);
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

  const baseModelsResult = useMemo(() => buildModelsPayload(modelRows, ""), [modelRows]);
  const modelError = useMemo(() => {
    const value = model.trim();
    if (!value) return "默认模型不能为空";
    const idError = validateModelId(value);
    if (idError) return idError;
    if (
      baseModelsResult.models.length > 0 &&
      !baseModelsResult.models.some((item) => item.id === value)
    ) {
      return "默认模型必须是可选模型之一";
    }
    return null;
  }, [model, baseModelsResult]);

  const groupResult = useMemo(() => {
    if (baseModelsResult.error) {
      return { overrides: {}, errors: {} as Partial<Record<"vip" | "svip", string>> };
    }
    return buildGroupPayload(model, baseModelsResult.models, overrides);
  }, [model, baseModelsResult, overrides]);

  const groupErrors = groupResult.errors;
  const groupErrorMessages = Object.values(groupErrors).filter((item): item is string =>
    Boolean(item),
  );
  const modelsError = baseModelsResult.error ?? groupErrorMessages[0] ?? formError;

  const serviceError =
    magpieServiceId && !selectedService
      ? "所选 Magpie 服务已停用或不存在，请重新选择已启用的服务"
      : !magpieServiceId
        ? "请选择已启用的 Magpie 服务"
        : null;

  const derivedBaseUrl = selectedService?.baseUrl ?? saved?.baseUrl ?? "";

  const savedSignature = useMemo(() => {
    if (!saved) return "";
    const savedBase = buildModelsPayload(rowsFromModels(saved.models), "");
    const savedOverrides = overrideRowsFromConfig(saved);
    return JSON.stringify({
      enabled: saved.enabled,
      magpieServiceId: saved.magpieServiceId ?? "",
      showModelSelector: saved.showModelSelector ?? true,
      model: saved.model.trim(),
      models: savedBase.models,
      overrides: savedOverrides,
      prompt: saved.systemPrompt,
    });
  }, [saved]);

  const formSignature = useMemo(
    () =>
      JSON.stringify({
        enabled,
        magpieServiceId,
        showModelSelector,
        model: model.trim(),
        models: baseModelsResult.models,
        overrides,
        prompt: systemPrompt,
      }),
    [enabled, magpieServiceId, showModelSelector, model, baseModelsResult, overrides, systemPrompt],
  );

  const dirty = Boolean(saved) && formSignature !== savedSignature;

  const invalid = Boolean(
    modelError ||
      modelsError ||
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

  const setOverride = (key: "vip" | "svip", next: OverrideRow) => {
    setOverrides((prev) => ({ ...prev, [key]: next }));
  };

  const changeOverrideMode = (key: "vip" | "svip", mode: ChatGroupOverrideMode) => {
    setOverrides((prev) => {
      const current = prev[key];
      if (mode === "inherit") {
        return { ...prev, [key]: emptyOverrideRow() };
      }
      if (mode === "append") {
        return { ...prev, [key]: { mode, model: current.model, models: [] } };
      }
      // overwrite: seed with the current normal models so the group keeps a
      // usable non-empty list until the admin edits it.
      const seeded = current.models.length > 0 ? current.models : modelRows;
      return { ...prev, [key]: { mode, model: current.model, models: seeded } };
    });
  };

  const submit = () => {
    if (invalid || !dirty || !selectedService) return;
    const rebuilt = buildGroupPayload(model, baseModelsResult.models, overrides);
    if (Object.keys(rebuilt.errors).length > 0) {
      setFormError(Object.values(rebuilt.errors)[0] ?? "分组覆盖配置有误");
      return;
    }
    setFormError(null);
    const payload: ChatAppConfigInput = {
      enabled,
      magpieServiceId: selectedService.id,
      showModelSelector,
      model: model.trim(),
      models: baseModelsResult.models,
      systemPrompt,
      groupOverrides: rebuilt.overrides,
    };
    save.mutate(payload, {
      onSuccess: () => {
        setFormError(null);
        toast.success("Chat 应用配置已保存");
      },
      onError: (error) => toast.error(errorMessage(error)),
    });
  };

  const testResult = test.data;
  const availableModels = testResult?.models ?? [];

  const fillModelsFromGateway = () => {
    const existing = new Map(modelRows.map((row) => [row.id.trim(), row]));
    const next: ModelRow[] = availableModels.map((item) => {
      const found = existing.get(item.id);
      if (found) return found;
      return {
        ...emptyModelRow(),
        id: item.id,
        displayName: item.displayName || item.id,
      };
    });
    setModelRows(next);
  };

  return (
    <>
      <PageHeader
        title={PAGE_TITLE}
        description={PAGE_DESC}
        actions={<Badge variant="outline">仅管理员可见</Badge>}
      />

      {/* 吸底保存栏悬浮在内容之上：底部预留 ≥ 栏高 + 16px，避免最后一张卡被压住（与 settings-page 同约定）。 */}
      <div className="grid items-start gap-4 pb-44 sm:pb-28 xl:grid-cols-[minmax(0,1fr)_22rem]">
        <div className="flex flex-col gap-4">
          <Card>
            <CardHeader>
              <CardTitle>公开运行时配置</CardTitle>
              <CardDescription>
                chat.fde2e.com 启动时读取 <code>/api/chat/public-config</code>；启用后只下发由所选 Magpie 服务派生的网关地址、模型选择器开关、normal 组模型与提示词，不下发任何共享 API Key。
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              <div className="flex flex-col gap-1.5">
                <Field orientation="horizontal">
                  <Switch
                    id="chat-enabled"
                    checked={enabled}
                    onCheckedChange={setEnabled}
                    aria-label="启用公开聊天配置"
                  />
                  <FieldLabel htmlFor="chat-enabled" className="whitespace-nowrap">
                    启用公开聊天配置
                  </FieldLabel>
                </Field>
                <FieldDescription>
                  关闭时 public-config 返回 {"{enabled:false}"}，聊天页提示先登录 FDE2E 账号或在设置中填写本地 Key。
                </FieldDescription>
              </div>

              <Alert>
                <AlertTitle>Key 按登录用户下发</AlertTitle>
                <AlertDescription>
                  用户登录 chat.fde2e.com 后，Hive 首次使用时会为其创建专属 Magpie Key（绑定到下方所选的服务，未选时回退默认启用服务）；
                  公开配置接口绝不返回任何共享 Key。登录用户的模型列表按其 Magpie 分组（normal/vip/svip）解析。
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
                            onClick={fillModelsFromGateway}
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
              <CardTitle>模型与提示词（normal 基础组）</CardTitle>
              <CardDescription>
                控制聊天页模型选择器、默认模型、模型元数据（展示名 / 推理强度 / 最大上下文）与附加系统提示词；顶层配置即 normal 组，VIP/SVIP 可在下方覆盖。
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              <div className="flex flex-col gap-1.5">
                <Field orientation="horizontal">
                  <Switch
                    id="chat-show-model-selector"
                    checked={showModelSelector}
                    onCheckedChange={setShowModelSelector}
                    aria-label="显示模型选择器"
                  />
                  <FieldLabel htmlFor="chat-show-model-selector" className="whitespace-nowrap">
                    显示模型选择器
                  </FieldLabel>
                </Field>
                <FieldDescription>
                  关闭后聊天页隐藏模型选择器（固定使用默认模型）。
                </FieldDescription>
              </div>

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
                  {[
                    ...new Set([
                      ...modelRows.map((row) => row.id.trim()).filter(Boolean),
                      ...availableModels.map((item) => item.id),
                    ]),
                  ].map((id) => (
                    <option key={id} value={id} />
                  ))}
                </datalist>
                <FieldDescription>
                  访客仍可在聊天页手动切换模型（模型选择器显示时）；此处是 normal 组的默认值，必须属于下方可选模型列表（列表为空时不限制）。
                </FieldDescription>
                <FieldError>{modelError}</FieldError>
              </Field>

              <Field data-invalid={baseModelsResult.error ? true : undefined}>
                <FieldLabel htmlFor="chat-models">可选模型列表</FieldLabel>
                <div id="chat-models">
                  <ModelTable scope="" rows={modelRows} onChange={setModelRows} />
                </div>
                <FieldDescription>
                  可配置模型 ID、展示名、推理强度（low/medium/high/xhigh/max）与最大上下文 token（1..10000000）；留空列表时聊天页展示网关 <code>/v1/models</code> 返回的全部模型。
                </FieldDescription>
                <FieldError>{baseModelsResult.error}</FieldError>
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

          <Card>
            <CardHeader>
              <CardTitle>VIP / SVIP 分组模型覆盖</CardTitle>
              <CardDescription>
                继承链：normal ← vip ← svip。append 按 id 覆盖/追加（已有 id 整条替换，新 id 追加末尾）；overwrite 用本组列表完全替代父组；inherit 直接沿用父组解析结果。
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-5">
              {OVERRIDE_GROUPS.map((group) => {
                const row = overrides[group.key];
                const groupModelError = groupErrors[group.key];
                return (
                  <div key={group.key} className="flex flex-col gap-3 rounded-lg border p-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-col">
                        <span className="text-sm font-medium">{group.label}</span>
                        <span className="text-xs text-muted-foreground">
                          父组：{group.parent === "normal" ? "normal（普通组基础配置）" : "vip（VIP 组解析结果）"}
                        </span>
                      </div>
                      <Select
                        value={row.mode}
                        onValueChange={(value) => {
                          if (typeof value === "string") {
                            changeOverrideMode(group.key, value as ChatGroupOverrideMode);
                          }
                        }}
                        items={MODE_OPTIONS}
                      >
                        <SelectTrigger
                          className="w-full sm:w-56"
                          aria-label={`${group.label} 模型覆盖模式`}
                        >
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            {MODE_OPTIONS.map((item) => (
                              <SelectItem key={item.value} value={item.value}>
                                {item.label}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    </div>

                    {row.mode === "inherit" ? (
                      <p className="text-sm text-muted-foreground">
                        继承父组：模型列表与默认模型原样沿用 {group.parent} 的解析结果，本组不发送覆盖内容。
                      </p>
                    ) : (
                      <>
                        <Field>
                          <FieldLabel htmlFor={`chat-${group.key}-default-model`}>
                            {group.label}默认模型（留空继承父组）
                          </FieldLabel>
                          <Input
                            id={`chat-${group.key}-default-model`}
                            value={row.model}
                            placeholder={
                              group.key === "vip"
                                ? "留空继承 normal 默认模型"
                                : "留空继承 vip 解析后的默认模型"
                            }
                            autoComplete="off"
                            aria-label={`${group.label}默认模型`}
                            onChange={(event) =>
                              setOverride(group.key, { ...row, model: event.target.value })
                            }
                          />
                          <FieldDescription>
                            显式填写时必须是本组最终解析模型列表中的 id（列表为空时不限制）。
                          </FieldDescription>
                        </Field>
                        <div className="flex flex-col gap-2">
                          <span className="text-sm font-medium">
                            {row.mode === "append"
                              ? `${group.label}追加/覆盖模型（按 id 覆盖已有、新 id 追加）`
                              : `${group.label}覆盖模型列表（完全替代父组）`}
                          </span>
                          <ModelTable
                            scope={group.label}
                            rows={row.models}
                            onChange={(rows) => setOverride(group.key, { ...row, models: rows })}
                          />
                          <FieldDescription>
                            {row.mode === "append"
                              ? "按 id 覆盖/追加：id 与父组结果相同时整条替换为这里提供的对象（需填写完整对象），新 id 追加到末尾。"
                              : "完全覆盖：本组模型列表必须非空，将完全替代父组列表。"}
                          </FieldDescription>
                        </div>
                      </>
                    )}

                    {groupModelError ? (
                      <FieldError>{groupModelError}</FieldError>
                    ) : null}
                  </div>
                );
              })}
              {formError ? <FieldError>{formError}</FieldError> : null}
            </CardContent>
          </Card>

          <ChatRechargeCard />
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
              <span className="text-xs text-muted-foreground">
                normal 模型数：{(saved.models ?? []).length} · 分组覆盖：
                {OVERRIDE_GROUPS.map((group) => {
                  const override = saved.groupOverrides?.[group.key];
                  return `${group.key}:${override?.mode ?? "inherit"}`;
                }).join(" / ")}
              </span>
            </div>
            <Separator />
            <div className="flex flex-col gap-1">
              <span className="font-medium">公共配置接口</span>
              <code className="block text-xs leading-relaxed whitespace-pre-line">
                {"GET https://hive.fde2e.com\n/api/chat/public-config"}
              </code>
              <span className="text-xs text-muted-foreground">
                匿名只读，CORS 仅放行白名单来源（chat.fde2e.com 等）；只含派生网关地址/模型选择器开关/normal 组模型/提示词/groupKey=normal，不含任何 Key；关闭时返回 {"{enabled:false}"}。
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
