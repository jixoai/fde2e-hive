// FDE2E Hive web —— 管理端「应用中心（Center）」/apps/center
//
// change feat-hive-center-management（Owner 需求 6）：center.fde2e.com 是 FDE2E 应用中心
// （应用公开信息 + 图标库）的静态注册表。本页是它的 Hive 管理面：
//   - 总览：合并 center /api/v1/manifest、/icons/index.json 与 Hive 本地登记；
//   - 编辑应用公开信息（名称/简介/描述/分类/类型/发布者/关键词）并发布到 center 静态根；
//   - 上传图标母图（8-bit PNG，非隔行，正方形 512..1536）并发布七档阶梯（16..1024）与 icons/index.json。
// 契约：GET /api/admin/center/apps、GET /api/admin/center/icons、PUT /api/admin/center/apps/{key}、
//   POST /api/admin/center/apps/{key}/publish、POST /api/admin/center/icons/{key}、
//   POST /api/admin/center/icons/{key}/publish、GET /api/admin/center/icons/{key}/preview。
// 五态：加载骨架 / 空态 / 可重试错误 / 权限不足由路由 AdminOnly 兜底 / 成功 Toast。
// 枚举一律中文映射；不渲染英文状态值。
import { useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  CloudUploadIcon,
  ImageUpIcon,
  PackageIcon,
  PlusIcon,
  RefreshCcwIcon,
  SendIcon,
  StoreIcon,
  UploadIcon,
} from "lucide-react";
import { toast } from "sonner";

import { AppIcon } from "@/components/blocks/app-icon";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import {
  api,
  type CenterApp,
  type CenterAppCategory,
  type CenterAppKind,
  type CenterIcon,
  type CenterPublishState,
} from "@/lib/api";
import { centerOrigin } from "@/lib/entry";
import { errorMessage } from "@/lib/errors";
import type { StatusTone } from "@/lib/status";

const MAX_ICON_BYTES = 8 * 1024 * 1024;

const CATEGORY_LABEL: Record<CenterAppCategory, string> = {
  hub: "中心",
  automation: "自动化",
  browser: "浏览器",
  desktop: "桌面",
  "dev-tools": "开发工具",
  voice: "语音",
};

const CATEGORY_OPTIONS: CenterAppCategory[] = [
  "hub",
  "automation",
  "browser",
  "desktop",
  "dev-tools",
  "voice",
];

const KIND_LABEL: Record<CenterAppKind, string> = {
  app: "应用",
  plugin: "插件",
  tool: "工具",
  extension: "扩展",
};

const KIND_OPTIONS: CenterAppKind[] = ["app", "plugin", "tool", "extension"];

const PUBLISH_LABEL: Record<CenterPublishState, string> = {
  none: "未登记",
  unpublished: "待发布",
  published: "已发布",
  stale: "有更新待发布",
};

const PUBLISH_TONE: Record<CenterPublishState, StatusTone> = {
  none: "neutral",
  unpublished: "info",
  published: "success",
  stale: "warning",
};

const PUBLISH_DESCRIPTION: Record<CenterPublishState, string> = {
  none: "Hive 里还没有这条登记；可从 center 线上内容或手工填写。",
  unpublished: "已在 Hive 登记但尚未写入 center 静态目录。",
  published: "已发布到 center，线上内容与 Hive 登记一致。",
  stale: "Hive 登记在上次发布后有改动，需要再次发布才会同步到 center。",
};

function categoryLabel(value: string): string {
  return CATEGORY_LABEL[value as CenterAppCategory] ?? "未分类";
}

function kindLabel(value: string): string {
  return KIND_LABEL[value as CenterAppKind] ?? "应用";
}

function publishLabel(value: CenterPublishState): string {
  return PUBLISH_LABEL[value] ?? "未登记";
}

function publishTone(value: CenterPublishState): StatusTone {
  return PUBLISH_TONE[value] ?? "neutral";
}

/** 预览地址：本地登记图标走 Hive 预览（需图标条目确认原地有预览）；中心图标库走 center 名称路由 64px。 */
function iconSource(app: CenterApp, icon?: CenterIcon): string | null {
  if (icon?.hasLocal && icon.previewUrl) return icon.previewUrl;
  if (icon?.inCenter) return `${centerOrigin()}/icons/${encodeURIComponent(app.key)}/64.png`;
  if (app.inIconLibrary) return `${centerOrigin()}/icons/${encodeURIComponent(app.key)}/64.png`;
  return null;
}

/** 图标库卡片图片来源：本地登记走预览；否则 center 名称路由 64px（仅 inCenter 时才发起请求）。 */
function iconLibrarySource(icon: CenterIcon): string | null {
  if (icon.hasLocal && icon.previewUrl) return icon.previewUrl;
  if (icon.inCenter) return `${centerOrigin()}/icons/${encodeURIComponent(icon.key)}/64.png`;
  return null;
}

/** 隐藏文件输入 + 官方 Button（Base UI 用 render 组合，不用 asChild）。 */
function IconUploadButton({
  label,
  uploading,
  disabled,
  onFile,
}: {
  label: string;
  uploading: boolean;
  disabled: boolean;
  onFile: (file: File | undefined, input: HTMLInputElement) => void;
}) {
  const inputRef = useRef<HTMLInputElement>(null);
  return (
    <>
      <input
        ref={inputRef}
        type="file"
        accept="image/png"
        className="sr-only"
        aria-label={label}
        onChange={(event) => onFile(event.target.files?.[0], event.target)}
        disabled={disabled}
      />
      <Button
        variant="outline"
        className="max-md:h-11 pointer-coarse:h-11"
        disabled={disabled}
        onClick={() => inputRef.current?.click()}
      >
        {uploading ? (
          <ImageUpIcon data-icon="inline-start" />
        ) : (
          <UploadIcon data-icon="inline-start" />
        )}
        {uploading ? "上传中…" : "上传图标"}
      </Button>
    </>
  );
}

export function AdminCenterPage() {
  const queryClient = useQueryClient();
  const [tab, setTab] = useState<"apps" | "icons">("apps");
  const [editing, setEditing] = useState<CenterApp | null>(null);
  const [creating, setCreating] = useState(false);
  const [uploading, setUploading] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const appsQuery = useQuery({
    queryKey: ["admin", "center", "apps"],
    queryFn: () => api.adminCenterApps(),
    retry: false,
  });
  const iconsQuery = useQuery({
    queryKey: ["admin", "center", "icons"],
    queryFn: () => api.adminCenterIcons(),
    retry: false,
  });

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ["admin", "center"] });
  };

  const publishApp = useMutation({
    mutationFn: (key: string) => api.adminCenterPublishApp(key),
    onSuccess: (result) => {
      toast.success(`已发布「${result.key}」公开信息到应用中心`);
      setActionError(null);
      refresh();
    },
    onError: (error) => {
      const message = errorMessage(error);
      setActionError(message);
      toast.error(message);
    },
  });

  const publishIcon = useMutation({
    mutationFn: (key: string) => api.adminCenterPublishIcon(key),
    onSuccess: (result) => {
      toast.success(`已发布「${result.key}」图标到应用中心`);
      setActionError(null);
      refresh();
    },
    onError: (error) => {
      const message = errorMessage(error);
      setActionError(message);
      toast.error(message);
    },
  });

  const uploadIcon = useMutation({
    mutationFn: ({ key, file }: { key: string; file: File }) =>
      api.adminCenterUploadIcon(key, file),
    onSuccess: (_result, vars) => {
      toast.success(`已登记「${vars.key}」图标母图`);
      setActionError(null);
      setUploading(null);
      refresh();
    },
    onError: (error) => {
      const message = errorMessage(error);
      setActionError(message);
      setUploading(null);
    },
  });

  const apps = appsQuery.data?.items ?? [];
  const icons = iconsQuery.data?.items ?? [];
  const degraded = Array.from(
    new Set([...(appsQuery.data?.degraded ?? []), ...(iconsQuery.data?.degraded ?? [])]),
  );
  // publishConfigured is per-tab: apps list and icons list each report it, so a
  // failed apps query must not disable icon publishing (and vice versa).
  const appsPublishConfigured = appsQuery.data?.publishConfigured ?? false;
  const iconsPublishConfigured = iconsQuery.data?.publishConfigured ?? false;
  const iconByKey = new Map(icons.map((icon) => [icon.key, icon]));

  const handleUpload = (key: string, file: File | undefined, input: HTMLInputElement) => {
    input.value = "";
    if (!file) return;
    setActionError(null);
    if (file.size > MAX_ICON_BYTES) {
      const message = "图标母图超过 8 MiB，请压缩或缩小后重试";
      setActionError(message);
      toast.error(message);
      return;
    }
    setUploading(key);
    uploadIcon.mutate({ key, file });
  };

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="应用中心"
        actions={
          <>
            <Button
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => setCreating(true)}
            >
              <PlusIcon data-icon="inline-start" />
              登记新应用
            </Button>
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => {
                void appsQuery.refetch();
                void iconsQuery.refetch();
              }}
              disabled={appsQuery.isFetching || iconsQuery.isFetching}
            >
              <RefreshCcwIcon data-icon="inline-start" />
              刷新
            </Button>
          </>
        }
      />

      {!appsPublishConfigured &&
      !iconsPublishConfigured &&
      !appsQuery.isPending &&
      !appsQuery.isError &&
      !iconsQuery.isPending &&
      !iconsQuery.isError ? (
        <Alert>
          <AlertTitle>当前部署只读：未挂载应用中心发布目录</AlertTitle>
          <AlertDescription>
            可以在 Hive 登记应用公开信息和图标母图，但发布到 center.fde2e.com 需要运维配置 CENTER_PUBLISH_DIR。
          </AlertDescription>
        </Alert>
      ) : null}

      {degraded.length > 0 ? (
        <Alert variant="destructive">
          <AlertTitle>部分中心数据读取失败</AlertTitle>
          <AlertDescription>
            {degraded.includes("manifest") ? "应用目录清单" : null}
            {degraded.includes("manifest") && degraded.includes("icons") ? "、" : null}
            {degraded.includes("icons") ? "图标库索引" : null}
            {" "}暂时无法从 center.fde2e.com 获取，页面显示的是 Hive 本地登记；可稍后刷新重试。
          </AlertDescription>
        </Alert>
      ) : null}

      {actionError ? (
        <Alert variant="destructive">
          <AlertTitle>操作失败</AlertTitle>
          <AlertDescription>{actionError}</AlertDescription>
        </Alert>
      ) : null}

      <Tabs value={tab} onValueChange={(value) => setTab(value as "apps" | "icons")}>
        <TabsList aria-label="应用中心视图">
          <TabsTrigger value="apps" className="max-md:min-h-11 pointer-coarse:min-h-11">
            应用目录
          </TabsTrigger>
          <TabsTrigger value="icons" className="max-md:min-h-11 pointer-coarse:min-h-11">
            图标库
          </TabsTrigger>
        </TabsList>

        <TabsContent value="apps" className="flex flex-col gap-3">
          {appsQuery.isPending ? (
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3" aria-busy="true">
              <Skeleton className="h-40 w-full rounded-xl" />
              <Skeleton className="h-40 w-full rounded-xl" />
              <Skeleton className="h-40 w-full rounded-xl" />
            </div>
          ) : appsQuery.isError ? (
            <ErrorState
              title="应用中心暂时无法加载"
              message={errorMessage(appsQuery.error)}
              onRetry={() => void appsQuery.refetch()}
            />
          ) : apps.length === 0 ? (
            <EmptyState
              icon={<StoreIcon />}
              title="应用中心还没有应用"
              description="先在 Hive 登记一个应用公开信息，再发布到 center.fde2e.com。"
              action={
                <Button
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={() => setCreating(true)}
                >
                  <PlusIcon data-icon="inline-start" />
                  登记新应用
                </Button>
              }
              secondaryAction={
                <Button
                  variant="outline"
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={() => void appsQuery.refetch()}
                >
                  重新检查
                </Button>
              }
            />
          ) : (
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
              {apps.map((app) => {
                const icon = iconByKey.get(app.key);
                const source = iconSource(app, icon);
                return (
                  <Card key={app.key} size="sm" data-glass="flat">
                    <CardHeader>
                      <div className="flex items-center gap-3">
                        {source ? (
                          /* 图标库母图已是预成型瓦片（自带超椭圆/圆角轮廓）：不叠 rounded-* 或 overflow-hidden，
                             形状交给资产自身，object-contain 保持完整轮廓。 */
                          <span
                            aria-hidden="true"
                            className="flex size-10 shrink-0 items-center justify-center"
                          >
                            <img
                              src={source}
                              alt=""
                              aria-hidden="true"
                              loading="lazy"
                              decoding="async"
                              className="size-full object-contain"
                            />
                          </span>
                        ) : (
                          <AppIcon appKey={app.key} />
                        )}
                        <div className="flex min-w-0 flex-col gap-1">
                          <CardTitle className="truncate">{app.name || app.key}</CardTitle>
                          <span className="font-mono text-xs text-muted-foreground">{app.key}</span>
                        </div>
                      </div>
                    </CardHeader>
                    <CardContent className="flex flex-col gap-2">
                      <div className="flex flex-wrap items-center gap-2">
                        <StatusBadge
                          tone={publishTone(app.publishState)}
                          label={publishLabel(app.publishState)}
                          description={PUBLISH_DESCRIPTION[app.publishState]}
                        />
                        <StatusBadge tone="neutral" label={categoryLabel(app.category)} />
                        <StatusBadge tone="neutral" label={kindLabel(app.kind)} />
                      </div>
                      {app.summary ? (
                        <p className="text-sm text-muted-foreground">{app.summary}</p>
                      ) : null}
                      <p className="text-xs text-muted-foreground">
                        {app.inCenter ? "已在中心目录" : "未在中心目录"}
                        {" · "}
                        {app.inIconLibrary ? "已在图标库" : "未在图标库"}
                        {app.iconOwnedByCi ? "（图标由中心 CI 生成）" : ""}
                        {app.latestVersion ? ` · 最新版本 ${app.latestVersion}` : ""}
                      </p>
                    </CardContent>
                    <CardFooter className="flex flex-wrap gap-2">
                      <Button
                        variant="outline"
                        className="max-md:h-11 pointer-coarse:h-11"
                        onClick={() => setEditing(app)}
                      >
                        <CloudUploadIcon data-icon="inline-start" />
                        编辑信息
                      </Button>
                      <Button
                        variant="outline"
                        className="max-md:h-11 pointer-coarse:h-11"
                        disabled={!appsPublishConfigured || !app.hasLocal || publishApp.isPending}
                        onClick={() => publishApp.mutate(app.key)}
                      >
                        <SendIcon data-icon="inline-start" />
                        发布信息
                      </Button>
                      <IconUploadButton
                        label={`上传「${app.name || app.key}」图标`}
                        uploading={uploading === app.key}
                        disabled={uploadIcon.isPending || app.iconOwnedByCi}
                        onFile={(file, input) => handleUpload(app.key, file, input)}
                      />
                      <Button
                        variant="outline"
                        className="max-md:h-11 pointer-coarse:h-11"
                        disabled={
                          !iconsPublishConfigured ||
                          !icon?.hasLocal ||
                          icon?.iconOwnedByCi ||
                          publishIcon.isPending
                        }
                        title={icon?.iconOwnedByCi ? "该应用图标由中心 CI 生成，请在主仓 apps-catalog 更新" : undefined}
                        onClick={() => publishIcon.mutate(app.key)}
                      >
                        <SendIcon data-icon="inline-start" />
                        发布图标
                      </Button>
                    </CardFooter>
                  </Card>
                );
              })}
            </div>
          )}
        </TabsContent>

        <TabsContent value="icons" className="flex flex-col gap-3">
          {iconsQuery.isPending ? (
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3" aria-busy="true">
              <Skeleton className="h-32 w-full rounded-xl" />
              <Skeleton className="h-32 w-full rounded-xl" />
              <Skeleton className="h-32 w-full rounded-xl" />
            </div>
          ) : iconsQuery.isError ? (
            <ErrorState
              title="图标库暂时无法加载"
              message={errorMessage(iconsQuery.error)}
              onRetry={() => void iconsQuery.refetch()}
            />
          ) : icons.length === 0 ? (
            <EmptyState
              icon={<PackageIcon />}
              title="图标库还没有条目"
              description="在「应用目录」里为应用上传图标母图，即可在图标库看到条目。"
              action={
                <Button
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={() => setTab("apps")}
                >
                  去应用目录
                </Button>
              }
            />
          ) : (
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
              {icons.map((icon) => (
                <Card key={icon.key} size="sm" data-glass="flat">
                  <CardHeader>
                    <div className="flex items-center gap-3">
                      {iconLibrarySource(icon) ? (
                        /* 同上：有母图时不套裁剪壳，交给预成型资产自身轮廓。 */
                        <span
                          aria-hidden="true"
                          className="flex size-10 shrink-0 items-center justify-center"
                        >
                          <img
                            src={iconLibrarySource(icon) ?? undefined}
                            alt=""
                            aria-hidden="true"
                            loading="lazy"
                            decoding="async"
                            className="size-full object-contain"
                          />
                        </span>
                      ) : (
                        <AppIcon appKey={icon.key} />
                      )}
                      <div className="flex min-w-0 flex-col gap-1">
                        <CardTitle className="truncate">{icon.name || icon.key}</CardTitle>
                        <span className="font-mono text-xs text-muted-foreground">{icon.key}</span>
                      </div>
                    </div>
                  </CardHeader>
                  <CardContent className="flex flex-col gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <StatusBadge
                        tone={publishTone(icon.publishState)}
                        label={publishLabel(icon.publishState)}
                        description={PUBLISH_DESCRIPTION[icon.publishState]}
                      />
                      <StatusBadge
                        tone={icon.inCenter ? "success" : "neutral"}
                        label={icon.inCenter ? "中心已收录" : "中心未收录"}
                      />
                      {icon.iconOwnedByCi ? (
                        <StatusBadge
                          tone="info"
                          label="中心 CI 生成"
                          description="该图标由主仓 apps-catalog CI 生成；Hive 不在本地覆盖，更新请改主仓母图"
                        />
                      ) : null}
                    </div>
                    <p className="text-xs text-muted-foreground">
                      尺寸档：{icon.sizes.map((size) => `${size}`).join(" / ")}
                    </p>
                    <p className="truncate font-mono text-xs text-muted-foreground">
                      哈希：{(icon.hasLocal ? icon.localSha256 : icon.sha256).slice(0, 16) || "—"}
                    </p>
                  </CardContent>
                  <CardFooter className="flex flex-wrap gap-2">
                    {icon.hasLocal ? (
                      <Button
                        variant="outline"
                        className="max-md:h-11 pointer-coarse:h-11"
                        disabled={!iconsPublishConfigured || icon.iconOwnedByCi || publishIcon.isPending}
                        onClick={() => publishIcon.mutate(icon.key)}
                      >
                        <SendIcon data-icon="inline-start" />
                        发布图标
                      </Button>
                    ) : null}
                  </CardFooter>
                </Card>
              ))}
            </div>
          )}
        </TabsContent>
      </Tabs>

      {editing ? (
        <CenterAppEditDialog
          app={editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            setActionError(null);
            refresh();
          }}
        />
      ) : null}

      {creating ? (
        <CenterAppCreateDialog
          existingKeys={new Set(apps.map((app) => app.key))}
          onClose={() => setCreating(false)}
          onSaved={(key) => {
            setCreating(false);
            setActionError(null);
            refresh();
            // Open the editor for the freshly registered row so "登记 → 编辑 →
            // 发布" is one continuous path; find the row in the refreshed list
            // by key (query invalidation is async, so open with a minimal row).
            setEditing({
              key,
              name: "",
              summary: "",
              description: "",
              category: "hub",
              kind: "app",
              publisherId: "fde2e",
              keywords: [],
              inCenter: false,
              inIconLibrary: false,
              iconOwnedByCi: false,
              latestVersion: "",
              availability: "",
              iconSha256: "",
              iconMasterSha256: "",
              iconSizes: [],
              hasLocal: true,
              localUpdatedBy: "",
              publishState: "unpublished",
            });
          }}
        />
      ) : null}
    </div>
  );
}

/** 登记新应用：输入 key（slug）→ PUT /api/admin/center/apps/{key} 保存初始公开信息行。 */
function CenterAppCreateDialog({
  existingKeys,
  onClose,
  onSaved,
}: {
  existingKeys: Set<string>;
  onClose: () => void;
  onSaved: (key: string) => void;
}) {
  const [key, setKey] = useState("");
  const [error, setError] = useState<string | null>(null);

  const create = useMutation({
    mutationFn: (appKey: string) =>
      api.adminCenterPutApp(appKey, {
        name: appKey,
        summary: "待补充简介",
        description: "待补充描述",
        category: "hub",
        kind: "app",
        publisherId: "fde2e",
        keywords: ["待补充"],
      }),
    onSuccess: (_result, appKey) => {
      toast.success(`已登记「${appKey}」，请继续编辑公开信息`);
      onSaved(appKey);
    },
    onError: (err) => setError(errorMessage(err)),
  });

  const normalized = key.trim().toLowerCase();
  const keyInvalid = normalized !== "" && !/^[a-z0-9][a-z0-9-]{0,63}$/.test(normalized);

  const submit = () => {
    if (!normalized) return setError("请填写应用标识");
    if (keyInvalid) return setError("应用标识须为小写字母/数字/连字符（1-64 位）");
    if (existingKeys.has(normalized)) return setError("该应用已存在，请直接编辑或在列表中查找");
    setError(null);
    create.mutate(normalized);
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && create.isPending) return;
        if (!open) onClose();
      }}
    >
      <DialogContent layout="split" className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>登记新应用</DialogTitle>
          <DialogDescription>
            输入应用标识（slug，如 account / hive），随后在编辑里补全公开信息并发布到 center.fde2e.com。
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="center-new-key">应用标识（key）</FieldLabel>
            <Input
              id="center-new-key"
              value={key}
              placeholder="account"
              maxLength={64}
              onChange={(event) => {
                setKey(event.target.value);
                setError(null);
              }}
            />
            {keyInvalid ? <FieldError>须为小写字母/数字/连字符（1-64 位）</FieldError> : null}
          </Field>
          {error ? <FieldError>{error}</FieldError> : null}
        </FieldGroup>
        </DialogBody>
        <DialogFooter>
          <Button
            variant="outline"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={onClose}
            disabled={create.isPending}
          >
            取消
          </Button>
          <Button
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={submit}
            disabled={create.isPending}
          >
            {create.isPending ? "登记中…" : "登记并编辑"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function CenterAppEditDialog({
  app,
  onClose,
  onSaved,
}: {
  app: CenterApp;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [name, setName] = useState(app.local?.name ?? app.name);
  const [summary, setSummary] = useState(app.local?.summary ?? app.summary);
  const [description, setDescription] = useState(app.local?.description ?? app.description);
  const [category, setCategory] = useState<CenterAppCategory>(
    (app.local?.category ?? app.category ?? "hub") as CenterAppCategory,
  );
  const [kind, setKind] = useState<CenterAppKind>(
    (app.local?.kind ?? app.kind ?? "app") as CenterAppKind,
  );
  const [publisherId, setPublisherId] = useState(app.local?.publisherId ?? app.publisherId ?? "fde2e");
  const [keywords, setKeywords] = useState((app.local?.keywords ?? app.keywords ?? []).join(", "));
  const [error, setError] = useState<string | null>(null);

  const save = useMutation({
    mutationFn: () =>
      api.adminCenterPutApp(app.key, {
        name: name.trim(),
        summary: summary.trim(),
        description: description.trim(),
        category,
        kind,
        publisherId: publisherId.trim(),
        keywords: keywords
          .split(/[,，]/)
          .map((item) => item.trim())
          .filter(Boolean),
      }),
    onSuccess: () => {
      toast.success(`已保存「${name.trim() || app.key}」公开信息`);
      onSaved();
    },
    onError: (err) => setError(errorMessage(err)),
  });

  const submit = () => {
    if (!name.trim()) return setError("请填写应用名称");
    if (!summary.trim()) return setError("请填写一句话简介");
    if (!description.trim()) return setError("请填写应用描述");
    setError(null);
    save.mutate();
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && save.isPending) return;
        if (!open) onClose();
      }}
    >
      {/* oxlint-disable-next-line agent-ui/no-raw-arbitrary-value -- 保留迁移前 max-h-[90vh] 高度上限（原与 w-[calc(100vw-2rem)] 同串被 computed-arbitrary 豁免；split 已内置宽度上限，不再带该串） */}
      <DialogContent layout="split" className="sm:max-w-2xl max-h-[90vh]">
        <DialogHeader>
          <DialogTitle>编辑「{app.name || app.key}」公开信息</DialogTitle>
          <DialogDescription>
            保存写入 Hive 登记；随后「发布信息」才会同步到 center.fde2e.com。
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor={`center-name-${app.key}`}>应用名称</FieldLabel>
            <Input
              id={`center-name-${app.key}`}
              value={name}
              maxLength={64}
              onChange={(event) => setName(event.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor={`center-summary-${app.key}`}>一句话简介</FieldLabel>
            <Input
              id={`center-summary-${app.key}`}
              value={summary}
              maxLength={40}
              onChange={(event) => setSummary(event.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor={`center-desc-${app.key}`}>描述</FieldLabel>
            <Textarea
              id={`center-desc-${app.key}`}
              value={description}
              maxLength={800}
              rows={5}
              onChange={(event) => setDescription(event.target.value)}
            />
          </Field>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor={`center-category-${app.key}`}>分类</FieldLabel>
              <Select
                value={category}
                onValueChange={(value) => setCategory((value ?? "hub") as CenterAppCategory)}
                items={CATEGORY_OPTIONS.map((value) => ({ value, label: categoryLabel(value) }))}
              >
                <SelectTrigger
                  id={`center-category-${app.key}`}
                  aria-label="应用分类"
                  className="w-full max-md:h-11 pointer-coarse:min-h-11"
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {CATEGORY_OPTIONS.map((value) => (
                      <SelectItem key={value} value={value}>
                        {categoryLabel(value)}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor={`center-kind-${app.key}`}>类型</FieldLabel>
              <Select
                value={kind}
                onValueChange={(value) => setKind((value ?? "app") as CenterAppKind)}
                items={KIND_OPTIONS.map((value) => ({ value, label: kindLabel(value) }))}
              >
                <SelectTrigger
                  id={`center-kind-${app.key}`}
                  aria-label="应用类型"
                  className="w-full max-md:h-11 pointer-coarse:min-h-11"
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {KIND_OPTIONS.map((value) => (
                      <SelectItem key={value} value={value}>
                        {kindLabel(value)}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
          </div>
          <Field>
            <FieldLabel htmlFor={`center-keywords-${app.key}`}>关键词</FieldLabel>
            <Input
              id={`center-keywords-${app.key}`}
              value={keywords}
              placeholder="用逗号分隔，最多 16 个"
              onChange={(event) => setKeywords(event.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor={`center-publisher-${app.key}`}>发布者标识</FieldLabel>
            <Input
              id={`center-publisher-${app.key}`}
              value={publisherId}
              maxLength={64}
              onChange={(event) => setPublisherId(event.target.value)}
            />
          </Field>
          {error ? <FieldError>{error}</FieldError> : null}
        </FieldGroup>
        </DialogBody>
        <DialogFooter>
          <Button
            variant="outline"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={onClose}
            disabled={save.isPending}
          >
            取消
          </Button>
          <Button
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={submit}
            disabled={save.isPending}
          >
            {save.isPending ? "保存中…" : "保存登记"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
