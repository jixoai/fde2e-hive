// FDE2E Hive web —— 管理端「权限模板」/permission-templates（hive-account-domains）
//
// 契约：GET/POST /api/admin/permission-templates、PUT/DELETE .../{id}、
//   POST .../{id}/apply（dryRun 预览 + confirmed 写入 + previewHash 校验）、
//   POST .../{id}/batch-apply（多目标 dry-run 与逐项结果）、GET /api/capabilities/catalog。
// 五态：加载骨架 / 空态 / 可重试错误 / 权限不足由路由 AdminOnly 兜底 / 成功 Toast。
import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  BadgeCheckIcon,
  ListChecksIcon,
  PencilIcon,
  PlusIcon,
  RefreshCcwIcon,
  SearchIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { PageHeader } from "@/components/blocks/page-header";
import { Toolbar } from "@/components/blocks/toolbar";
import { RowActions } from "@/components/blocks/row-actions";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { DropdownMenuItem } from "@/components/ui/dropdown-menu";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemTitle,
} from "@/components/ui/item";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import {
  ApiError,
  api,
  type CapabilityCatalog,
  type CapabilityCatalogEntry,
  type PermissionTemplate,
  type PermissionTemplateApplyItem,
  type PermissionTemplateApplyMode,
  type PermissionTemplateApplyResult,
  type PermissionTemplateInput,
} from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import {
  adminAccountOptionsKey,
  adminOrgOptionsKey,
  loadAdminAccountOptions,
  loadAdminOrgOptions,
  type AdminAccountOption,
  type AdminOrgOption,
} from "@/routes/admin/admin-subject-options";

const SCOPE_LABEL: Record<PermissionTemplate["scope"], string> = {
  internal: "内部",
  external: "外部",
  both: "通用",
};

const SCOPE_OPTIONS: PermissionTemplate["scope"][] = ["internal", "external", "both"];

const MODE_LABEL: Record<PermissionTemplateApplyMode, string> = {
  replace: "整套替换",
  append: "合并追加",
};

const TARGET_TYPE_LABEL: Record<PermissionTemplateApplyItem["targetType"], string> = {
  account: "账号",
  org: "组织",
};

const catalogQueryKey = ["admin", "capability-catalog"] as const;
const templatesQueryKey = ["admin", "permission-templates"] as const;

function readableError(error: unknown): string {
  if (error instanceof ApiError && error.status === 409) {
    return error.message || "操作发生冲突，请刷新后重试";
  }
  return errorMessage(error);
}

function isConflict(error: unknown): boolean {
  return error instanceof ApiError && error.status === 409;
}

/** 目录项按 group 聚合（目录接口已按分组顺序返回，保持出现顺序）。 */
function groupCatalog(catalog: CapabilityCatalog): Array<{ id: string; name: string; items: CapabilityCatalogEntry[] }> {
  const nameOf = new Map(catalog.groups.map((group) => [group.id, group.name]));
  const order: Array<{ id: string; name: string; items: CapabilityCatalogEntry[] }> = [];
  const byGroup = new Map<string, { id: string; name: string; items: CapabilityCatalogEntry[] }>();
  for (const item of catalog.items) {
    let group = byGroup.get(item.group);
    if (!group) {
      group = { id: item.group, name: nameOf.get(item.group) ?? item.group, items: [] };
      byGroup.set(item.group, group);
      order.push(group);
    }
    group.items.push(item);
  }
  return order;
}

function accountOptionLabel(option: AdminAccountOption): string {
  return option.label;
}

export function AdminPermissionTemplatesPage() {
  const queryClient = useQueryClient();
  const [formState, setFormState] = useState<{ template: PermissionTemplate | null } | null>(null);
  const [applyTemplate, setApplyTemplate] = useState<PermissionTemplate | null>(null);
  const [batchOpen, setBatchOpen] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<PermissionTemplate | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);

  const query = useQuery({
    queryKey: templatesQueryKey,
    queryFn: () => api.adminPermissionTemplates(),
    retry: false,
  });
  const items = query.data?.items ?? [];

  const remove = useMutation({
    mutationFn: (id: string) => api.adminDeletePermissionTemplate(id),
    onSuccess: () => {
      toast.success("模板已删除");
      setDeleteTarget(null);
      setDeleteError(null);
      void queryClient.invalidateQueries({ queryKey: templatesQueryKey });
    },
    onError: (error) => setDeleteError(readableError(error)),
  });

  const openDelete = (template: PermissionTemplate) => {
    setDeleteError(null);
    setDeleteTarget(template);
  };

  return (
    <>
      <ListPageLayout
        header={<PageHeader title="权限模板" />}
        toolbar={
          <Toolbar>
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => void query.refetch()}
              disabled={query.isFetching}
            >
              <RefreshCcwIcon data-icon="inline-start" />
              刷新
            </Button>
            {items.length > 0 ? (
              <div className="ml-auto flex flex-wrap items-center gap-2">
                <Button
                  variant="outline"
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={() => setBatchOpen(true)}
                >
                  <ListChecksIcon data-icon="inline-start" />
                  批量套用
                </Button>
                <Button
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={() => setFormState({ template: null })}
                >
                  <PlusIcon data-icon="inline-start" />
                  创建模板
                </Button>
              </div>
            ) : null}
          </Toolbar>
        }
        isEmpty={items.length === 0}
      >
        {query.isPending ? (
          <div className="flex flex-col gap-2" aria-busy="true">
            <Skeleton className="h-16 w-full rounded-xl" />
            <Skeleton className="h-16 w-full rounded-xl" />
          </div>
        ) : query.isError ? (
          <ErrorState
            title="权限模板暂时无法加载"
            message={errorMessage(query.error)}
            onRetry={() => void query.refetch()}
          />
        ) : items.length === 0 ? (
          <EmptyState
            icon={<BadgeCheckIcon />}
            title="还没有权限模板"
            description="种子模板或新建模板会出现在这里。"
            action={
              <Button
                className="max-md:h-11 pointer-coarse:h-11"
                onClick={() => setFormState({ template: null })}
              >
                <PlusIcon data-icon="inline-start" />
                创建模板
              </Button>
            }
          />
        ) : (
          <div role="list" className="flex flex-col gap-2">
            {items.map((template) => (
              <Item key={template.id} variant="outline" size="sm" role="listitem">
                <BadgeCheckIcon aria-hidden className="text-muted-foreground" />
                <ItemContent className="min-w-0">
                  <ItemTitle>
                    <span>{template.name}</span>
                    {template.builtin ? <StatusBadge tone="neutral" label="种子" /> : null}
                  </ItemTitle>
                  <ItemDescription>
                    {template.description ? (
                      <span>
                        {template.description}，{SCOPE_LABEL[template.scope]}，{template.slugs.length}{" "}
                        项能力
                      </span>
                    ) : (
                      <span>
                        {SCOPE_LABEL[template.scope]}，{template.slugs.length} 项能力
                      </span>
                    )}
                  </ItemDescription>
                </ItemContent>
                <ItemActions>
                  <RowActions
                    label={`模板 ${template.name} 的更多操作`}
                    className="max-md:size-11 pointer-coarse:size-11"
                  >
                    <DropdownMenuItem
                      className="max-md:min-h-11 pointer-coarse:min-h-11"
                      onClick={() => setApplyTemplate(template)}
                    >
                      <BadgeCheckIcon />
                      套用模板
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      className="max-md:min-h-11 pointer-coarse:min-h-11"
                      disabled={template.builtin}
                      onClick={() => setFormState({ template })}
                    >
                      <PencilIcon />
                      编辑模板
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      className="max-md:min-h-11 pointer-coarse:min-h-11"
                      variant="destructive"
                      disabled={template.builtin}
                      onClick={() => openDelete(template)}
                    >
                      <Trash2Icon />
                      删除模板
                    </DropdownMenuItem>
                  </RowActions>
                </ItemActions>
              </Item>
            ))}
          </div>
        )}
      </ListPageLayout>

      {formState ? (
        <TemplateFormDialog
          template={formState.template}
          onClose={() => setFormState(null)}
        />
      ) : null}

      {applyTemplate ? (
        <TemplateApplyDialog
          template={applyTemplate}
          onClose={() => setApplyTemplate(null)}
        />
      ) : null}

      {batchOpen ? (
        <TemplateBatchApplyDialog
          templates={items}
          onClose={() => setBatchOpen(false)}
        />
      ) : null}

      <Dialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open && remove.isPending) return;
          if (!open) {
            setDeleteTarget(null);
            setDeleteError(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>删除权限模板？</DialogTitle>
            <DialogDescription>
              将永久删除「{deleteTarget?.name}」；已套用的授权不会受影响。种子模板或被应用、邀请引用的模板不可删除。
            </DialogDescription>
          </DialogHeader>
          {deleteError ? (
            <Alert variant="destructive">
              <AlertTitle>删除失败</AlertTitle>
              <AlertDescription>{deleteError}</AlertDescription>
            </Alert>
          ) : null}
          <DialogFooter>
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => {
                setDeleteTarget(null);
                setDeleteError(null);
              }}
              disabled={remove.isPending}
            >
              取消
            </Button>
            <Button
              variant="destructive"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => {
                if (!deleteTarget) return;
                setDeleteError(null);
                remove.mutate(deleteTarget.id);
              }}
              disabled={remove.isPending}
            >
              <Trash2Icon data-icon="inline-start" />
              删除模板
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

function TemplateFormDialog({
  template,
  onClose,
}: {
  template: PermissionTemplate | null;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const editing = template !== null;
  const [name, setName] = useState(template?.name ?? "");
  const [description, setDescription] = useState(template?.description ?? "");
  const [scope, setScope] = useState<PermissionTemplate["scope"]>(template?.scope ?? "both");
  const [slugs, setSlugs] = useState<string[]>(template?.slugs ?? []);
  const [formError, setFormError] = useState<string | null>(null);
  const [nameError, setNameError] = useState<string | null>(null);
  const [slugError, setSlugError] = useState<string | null>(null);
  const [search, setSearch] = useState("");

  const catalogQuery = useQuery({
    queryKey: catalogQueryKey,
    queryFn: () => api.capabilitiesCatalog(),
    retry: false,
  });
  const catalog = catalogQuery.data;
  const groups = useMemo(() => (catalog ? groupCatalog(catalog) : []), [catalog]);
  const slugSet = useMemo(() => new Set(slugs), [slugs]);

  const filteredGroups = useMemo(() => {
    const needle = search.trim().toLowerCase();
    if (!needle) return groups;
    return groups
      .map((group) => ({
        ...group,
        items: group.items.filter(
          (item) =>
            item.name.toLowerCase().includes(needle) ||
            item.slug.toLowerCase().includes(needle) ||
            item.description.toLowerCase().includes(needle),
        ),
      }))
      .filter((group) => group.items.length > 0);
  }, [groups, search]);

  const save = useMutation({
    mutationFn: (input: PermissionTemplateInput) =>
      editing && template
        ? api.adminUpdatePermissionTemplate(template.id, input)
        : api.adminCreatePermissionTemplate(input),
    onSuccess: () => {
      toast.success(editing ? "模板已更新" : "模板已创建");
      void queryClient.invalidateQueries({ queryKey: templatesQueryKey });
      onClose();
    },
    onError: (error) => {
      if (isConflict(error)) {
        setFormError(readableError(error));
      } else {
        setFormError(errorMessage(error));
      }
    },
  });

  const toggleSlug = (slug: string, checked: boolean) => {
    setSlugError(null);
    setSlugs((current) =>
      checked ? (current.includes(slug) ? current : [...current, slug]) : current.filter((s) => s !== slug),
    );
  };

  const submit = () => {
    const trimmedName = name.trim();
    if (trimmedName.length === 0) {
      setNameError("请填写模板名称");
      return;
    }
    if (trimmedName.length > 64) {
      setNameError("模板名称最多 64 个字");
      return;
    }
    if (description.trim().length > 500) {
      setFormError("说明最多 500 个字");
      return;
    }
    if (!catalog) {
      setSlugError("能力目录尚未加载，暂不能保存模板");
      return;
    }
    const unknown = slugs.filter((slug) => !catalog.items.some((item) => item.slug === slug));
    if (unknown.length > 0) {
      setSlugError(`能力不存在：${unknown.join("、")}`);
      return;
    }
    setNameError(null);
    setSlugError(null);
    setFormError(null);
    save.mutate({
      name: trimmedName,
      description: description.trim(),
      scope,
      slugs: [...slugs].sort(),
    });
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && save.isPending) return;
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[90vh] w-[calc(100vw-2rem)] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{editing ? `编辑模板「${template?.name}」` : "创建权限模板"}</DialogTitle>
          <DialogDescription>
            修改模板不会影响已经套用的账号或组织；只有之后的套用使用新内容。
          </DialogDescription>
        </DialogHeader>
        <FieldGroup>
          <Field data-invalid={nameError ? true : undefined}>
            <FieldLabel htmlFor="tpl-name">模板名称</FieldLabel>
            <Input
              id="tpl-name"
              value={name}
              maxLength={64}
              placeholder="例如：客户默认"
              onChange={(event) => {
                setName(event.target.value);
                setNameError(null);
              }}
            />
            {nameError ? <FieldError>{nameError}</FieldError> : null}
          </Field>

          <Field>
            <FieldLabel htmlFor="tpl-description">说明</FieldLabel>
            <Textarea
              id="tpl-description"
              value={description}
              maxLength={500}
              placeholder="可选，说明该模板适用场景"
              onChange={(event) => setDescription(event.target.value)}
            />
          </Field>

          <Field>
            <FieldLabel>可授予范围</FieldLabel>
            <RadioGroup
              value={scope}
              onValueChange={(value) => setScope(value as PermissionTemplate["scope"])}
              aria-label="可授予范围"
            >
              {SCOPE_OPTIONS.map((option) => (
                <div key={option} className="flex items-center gap-2 rounded-lg border p-3 text-sm">
                  <RadioGroupItem id={`tpl-scope-${option}`} value={option} />
                  <FieldLabel htmlFor={`tpl-scope-${option}`} className="font-normal">
                    {SCOPE_LABEL[option]}
                  </FieldLabel>
                </div>
              ))}
            </RadioGroup>
          </Field>

          <Field data-invalid={slugError ? true : undefined}>
            <FieldLabel>能力</FieldLabel>
            {catalogQuery.isPending ? (
              <Skeleton className="h-24 w-full rounded-lg" />
            ) : catalogQuery.isError ? (
              <Alert variant="destructive">
                <AlertTitle>能力目录暂时无法加载</AlertTitle>
                <AlertDescription>
                  {errorMessage(catalogQuery.error)}；为避免误保存，模板暂不可提交。
                </AlertDescription>
              </Alert>
            ) : (
              <div className="flex flex-col gap-2">
                <div className="flex items-center gap-2 text-sm text-muted-foreground">
                  <span>已选 {slugs.length} 项能力</span>
                  {slugs.length > 0 ? (
                    <span className="break-all">{slugs.join("、")}</span>
                  ) : null}
                </div>
                <InputGroup>
                  <InputGroupAddon>
                    <SearchIcon />
                  </InputGroupAddon>
                  <InputGroupInput
                    value={search}
                    placeholder="搜索能力名称或标识"
                    aria-label="搜索能力"
                    onChange={(event) => setSearch(event.target.value)}
                  />
                </InputGroup>
                <div className="flex max-h-72 flex-col gap-3 overflow-y-auto rounded-lg border p-3">
                  {filteredGroups.length === 0 ? (
                    <p className="text-sm text-muted-foreground">没有匹配的能力。</p>
                  ) : (
                    filteredGroups.map((group) => (
                      <div key={group.id} className="flex flex-col gap-1.5">
                        <span className="text-sm font-medium">{group.name}</span>
                        {group.items.map((item) => (
                          <Label
                            key={item.slug}
                            className="flex items-start gap-2 rounded-md px-1 py-1 font-normal hover:bg-muted/50"
                          >
                            <Checkbox
                              checked={slugSet.has(item.slug)}
                              aria-label={`${item.name} ${item.slug}`}
                              onCheckedChange={(checked) => toggleSlug(item.slug, checked === true)}
                            />
                            <span className="flex min-w-0 flex-col">
                              <span className="text-sm">{item.name}</span>
                              <span className="font-mono text-sm text-muted-foreground">{item.slug}</span>
                            </span>
                          </Label>
                        ))}
                      </div>
                    ))
                  )}
                </div>
              </div>
            )}
            {slugError ? <FieldError>{slugError}</FieldError> : null}
          </Field>

          {formError ? <FieldError>{formError}</FieldError> : null}
        </FieldGroup>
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
            disabled={save.isPending || catalogQuery.isPending || catalogQuery.isError}
          >
            {editing ? "保存模板" : "创建模板"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function targetLabel(
  targetType: PermissionTemplateApplyItem["targetType"],
  targetId: string,
  accounts: AdminAccountOption[],
  orgs: AdminOrgOption[],
): string {
  if (targetType === "org") {
    return orgs.find((org) => org.id === targetId)?.label ?? targetId;
  }
  return accounts.find((account) => account.id === targetId)?.label ?? targetId;
}

function DiffList({ result }: { result: PermissionTemplateApplyItem }) {
  const rows: Array<{ key: string; sign: string; label: string; slug: string }> = [
    ...result.added.map((slug) => ({ key: `add-${slug}`, sign: "+", label: "新增", slug })),
    ...result.removed.map((slug) => ({ key: `rem-${slug}`, sign: "−", label: "回收", slug })),
    ...(result.skipped ?? []).map((slug) => ({ key: `skip-${slug}`, sign: "⊘", label: "跳过", slug })),
    ...result.unchanged.map((slug) => ({ key: `keep-${slug}`, sign: "=", label: "不变", slug })),
  ];
  return (
    <div className="flex flex-col gap-1">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <StatusBadge tone="success" label={`新增 ${result.added.length}`} />
        <StatusBadge tone="warning" label={`回收 ${result.removed.length}`} />
        <StatusBadge tone="neutral" label={`不变 ${result.unchanged.length}`} />
        {(result.skipped?.length ?? 0) > 0 ? (
          <StatusBadge tone="danger" label={`跳过 ${result.skipped?.length ?? 0}`} />
        ) : null}
        {result.applied === true ? <StatusBadge tone="success" label="已写入" /> : null}
      </div>
      {rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">与当前授权一致，没有变化。</p>
      ) : (
        <ul className="flex max-h-40 flex-col gap-1 overflow-y-auto rounded-md border p-2 text-sm">
          {rows.map((row) => (
            <li key={row.key} className="flex items-baseline gap-2">
              <span className="w-4 shrink-0 font-mono">{row.sign}</span>
              <span className="w-10 shrink-0 text-muted-foreground">{row.label}</span>
              <span className="min-w-0 flex-1 truncate font-mono">{row.slug}</span>
            </li>
          ))}
        </ul>
      )}
      {result.previewHash ? (
        <p className="text-sm text-muted-foreground">
          预览标识：<span className="font-mono break-all">{result.previewHash}</span>
        </p>
      ) : null}
      {result.error ? <FieldError>{result.error}</FieldError> : null}
    </div>
  );
}

function TemplateApplyDialog({
  template,
  onClose,
}: {
  template: PermissionTemplate;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const [targetType, setTargetType] = useState<"account" | "org">("account");
  const [selectedAccounts, setSelectedAccounts] = useState<string[]>([]);
  const [selectedOrg, setSelectedOrg] = useState("");
  const [mode, setMode] = useState<PermissionTemplateApplyMode>("replace");
  const [preview, setPreview] = useState<PermissionTemplateApplyResult | null>(null);
  const [stale, setStale] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [search, setSearch] = useState("");

  const accountsQuery = useQuery({
    queryKey: adminAccountOptionsKey,
    queryFn: loadAdminAccountOptions,
    retry: false,
  });
  const orgsQuery = useQuery({
    queryKey: adminOrgOptionsKey,
    queryFn: loadAdminOrgOptions,
    retry: false,
  });
  const accounts = accountsQuery.data ?? [];
  const orgs = orgsQuery.data ?? [];

  const filteredAccounts = useMemo(() => {
    const needle = search.trim().toLowerCase();
    if (!needle) return accounts;
    return accounts.filter((account) =>
      account.label.toLowerCase().includes(needle),
    );
  }, [accounts, search]);

  const targetsPayload = () =>
    targetType === "account"
      ? { accountIds: selectedAccounts }
      : { orgId: selectedOrg };

  const hasTarget = targetType === "account" ? selectedAccounts.length > 0 : selectedOrg.length > 0;

  const resetPreview = () => {
    setPreview(null);
    setStale(false);
    setError(null);
  };

  const previewMutation = useMutation({
    mutationFn: () =>
      api.adminApplyPermissionTemplate(template.id, {
        dryRun: true,
        mode,
        ...targetsPayload(),
      }),
    onSuccess: (result) => {
      setPreview(result);
      setStale(false);
      setError(null);
    },
    onError: (err) => {
      setPreview(null);
      setError(readableError(err));
    },
  });

  const confirmMutation = useMutation({
    mutationFn: () => {
      const valid = preview?.results.filter((item) => !item.error) ?? [];
      const previewHash =
        valid.length === 1 && valid[0].previewHash ? valid[0].previewHash : undefined;
      return api.adminApplyPermissionTemplate(template.id, {
        mode,
        ...targetsPayload(),
        confirmed: true,
        ...(previewHash ? { previewHash } : {}),
      });
    },
    onSuccess: (result) => {
      const applied = result.applied ?? result.results.filter((item) => item.applied).length;
      toast.success(`已套用到 ${applied} 个目标`);
      void queryClient.invalidateQueries({ queryKey: templatesQueryKey });
      void queryClient.invalidateQueries({ queryKey: ["admin", "accounts"] });
      onClose();
    },
    onError: (err) => {
      if (isConflict(err)) {
        setStale(true);
        setError("预览已变化，请重新预览后再确认。");
      } else {
        setError(readableError(err));
      }
    },
  });

  const confirmable = preview?.results.filter((item) => !item.error).length ?? 0;

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && confirmMutation.isPending) return;
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[90vh] w-[calc(100vw-2rem)] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>套用模板「{template.name}」</DialogTitle>
          <DialogDescription>
            先预览差异，确认后再写入。整套替换会回收模板之外的能力，合并追加保留已有能力。
          </DialogDescription>
        </DialogHeader>

        <FieldGroup>
          <Field>
            <FieldLabel>目标类型</FieldLabel>
            <RadioGroup
              value={targetType}
              onValueChange={(value) => {
                setTargetType(value as "account" | "org");
                resetPreview();
              }}
              aria-label="目标类型"
            >
              <div className="flex flex-wrap gap-2">
                {(["account", "org"] as const).map((type) => (
                  <div key={type} className="flex items-center gap-2 rounded-lg border p-3 text-sm">
                    <RadioGroupItem id={`tpl-apply-target-${type}`} value={type} />
                    <FieldLabel htmlFor={`tpl-apply-target-${type}`} className="font-normal">
                      {TARGET_TYPE_LABEL[type]}
                    </FieldLabel>
                  </div>
                ))}
              </div>
            </RadioGroup>
          </Field>

          {targetType === "account" ? (
            <Field>
              <FieldLabel htmlFor="tpl-apply-search">选择账号</FieldLabel>
              <Input
                id="tpl-apply-search"
                value={search}
                placeholder="搜索账号名称或用户名"
                className="max-md:h-11 pointer-coarse:h-11"
                onChange={(event) => setSearch(event.target.value)}
              />
              {accountsQuery.isPending ? (
                <Skeleton className="h-24 w-full rounded-lg" />
              ) : accountsQuery.isError ? (
                <Alert variant="destructive">
                  <AlertTitle>账号列表暂时无法加载</AlertTitle>
                  <AlertDescription>
                    {errorMessage(accountsQuery.error)}
                    <Button
                      variant="outline"
                      size="sm"
                      className="ml-2 max-md:h-11 pointer-coarse:h-11"
                      onClick={() => void accountsQuery.refetch()}
                    >
                      重试
                    </Button>
                  </AlertDescription>
                </Alert>
              ) : filteredAccounts.length === 0 ? (
                <p className="text-sm text-muted-foreground">没有匹配的账号。</p>
              ) : (
                <div className="flex max-h-56 flex-col gap-1.5 overflow-y-auto rounded-lg border p-3">
                  {filteredAccounts.map((account) => (
                    <Label key={account.id} className="flex items-start gap-2 font-normal">
                      <Checkbox
                        checked={selectedAccounts.includes(account.id)}
                        aria-label={`选择 ${accountOptionLabel(account)}`}
                        onCheckedChange={(checked) => {
                          resetPreview();
                          setSelectedAccounts((current) =>
                            checked === true
                              ? current.includes(account.id)
                                ? current
                                : [...current, account.id]
                              : current.filter((id) => id !== account.id),
                          );
                        }}
                      />
                      <span className="text-sm">{accountOptionLabel(account)}</span>
                    </Label>
                  ))}
                </div>
              )}
            </Field>
          ) : (
            <Field>
              <FieldLabel htmlFor="tpl-apply-org">选择组织</FieldLabel>
              {orgsQuery.isPending ? (
                <Skeleton className="h-10 w-full rounded-lg" />
              ) : orgsQuery.isError ? (
                <Alert variant="destructive">
                  <AlertTitle>组织列表暂时无法加载</AlertTitle>
                  <AlertDescription>{errorMessage(orgsQuery.error)}</AlertDescription>
                </Alert>
              ) : (
                <Select
                  value={selectedOrg}
                  onValueChange={(value) => {
                    setSelectedOrg(value ?? "");
                    resetPreview();
                  }}
                  items={orgs.map((org) => ({ value: org.id, label: org.label }))}
                >
                  <SelectTrigger
                    id="tpl-apply-org"
                    aria-label="选择组织"
                    className="w-full max-md:h-11 pointer-coarse:h-11"
                  >
                    <SelectValue placeholder="选择组织" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {orgs.map((org) => (
                        <SelectItem key={org.id} value={org.id}>
                          {org.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              )}
            </Field>
          )}

          <Field>
            <FieldLabel>套用方式</FieldLabel>
            <RadioGroup
              value={mode}
              onValueChange={(value) => {
                setMode(value as PermissionTemplateApplyMode);
                resetPreview();
              }}
              aria-label="套用方式"
            >
              <div className="flex flex-wrap gap-2">
                {(["replace", "append"] as const).map((option) => (
                  <div key={option} className="flex items-center gap-2 rounded-lg border p-3 text-sm">
                    <RadioGroupItem id={`tpl-apply-mode-${option}`} value={option} />
                    <FieldLabel htmlFor={`tpl-apply-mode-${option}`} className="font-normal">
                      {MODE_LABEL[option]}
                    </FieldLabel>
                  </div>
                ))}
              </div>
            </RadioGroup>
          </Field>

          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => {
                setError(null);
                previewMutation.mutate();
              }}
              disabled={!hasTarget || previewMutation.isPending}
            >
              <ListChecksIcon data-icon="inline-start" />
              预览差异
            </Button>
            <Button
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => confirmMutation.mutate()}
              disabled={!preview || stale || confirmable === 0 || confirmMutation.isPending}
            >
              确认写入（{confirmable}）
            </Button>
          </div>

          {error ? (
            <Alert variant="destructive">
              <AlertTitle>套用失败</AlertTitle>
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          ) : null}

          {stale ? (
            <Alert>
              <AlertTitle>授权已变化，需要重新预览</AlertTitle>
              <AlertDescription>
                确认时服务端重算的差异与预览不一致，请重新预览后再写入。
              </AlertDescription>
            </Alert>
          ) : null}

          {preview ? (
            <div className="flex flex-col gap-3">
              <h3 className="text-sm font-semibold">差异预览</h3>
              {preview.results.map((result) => (
                <div
                  key={`${result.targetType}:${result.targetId}`}
                  className="flex flex-col gap-2 rounded-lg border p-3"
                >
                  <div className="flex flex-wrap items-center gap-2 text-sm font-medium">
                    <span>{targetLabel(result.targetType, result.targetId, accounts, orgs)}</span>
                    <span className="text-muted-foreground">
                      {TARGET_TYPE_LABEL[result.targetType]}，{MODE_LABEL[mode]}
                    </span>
                  </div>
                  <DiffList result={result} />
                </div>
              ))}
            </div>
          ) : null}
        </FieldGroup>

        <DialogFooter>
          <Button
            variant="outline"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={onClose}
            disabled={confirmMutation.isPending}
          >
            关闭
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function TemplateBatchApplyDialog({
  templates,
  onClose,
}: {
  templates: PermissionTemplate[];
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const [templateId, setTemplateId] = useState(templates[0]?.id ?? "");
  const [mode, setMode] = useState<PermissionTemplateApplyMode>("replace");
  const [selectedAccounts, setSelectedAccounts] = useState<string[]>([]);
  const [selectedOrgs, setSelectedOrgs] = useState<string[]>([]);
  const [preview, setPreview] = useState<PermissionTemplateApplyResult | null>(null);
  const [stale, setStale] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const accountsQuery = useQuery({
    queryKey: adminAccountOptionsKey,
    queryFn: loadAdminAccountOptions,
    retry: false,
  });
  const orgsQuery = useQuery({
    queryKey: adminOrgOptionsKey,
    queryFn: loadAdminOrgOptions,
    retry: false,
  });
  const accounts = accountsQuery.data ?? [];
  const orgs = orgsQuery.data ?? [];
  const template = templates.find((item) => item.id === templateId) ?? null;
  const hasTarget = selectedAccounts.length > 0 || selectedOrgs.length > 0;

  const resetPreview = () => {
    setPreview(null);
    setStale(false);
    setError(null);
  };

  const previewMutation = useMutation({
    mutationFn: () =>
      api.adminBatchApplyPermissionTemplate(templateId, {
        dryRun: true,
        mode,
        accountIds: selectedAccounts,
        orgIds: selectedOrgs,
      }),
    onSuccess: (result) => {
      setPreview(result);
      setStale(false);
      setError(null);
    },
    onError: (err) => {
      setPreview(null);
      setError(readableError(err));
    },
  });

  const confirmMutation = useMutation({
    mutationFn: () =>
      api.adminBatchApplyPermissionTemplate(templateId, {
        mode,
        accountIds: selectedAccounts,
        orgIds: selectedOrgs,
        confirmed: true,
      }),
    onSuccess: (result) => {
      const applied = result.applied ?? result.results.filter((item) => item.applied).length;
      toast.success(`已套用到 ${applied} 个目标`);
      void queryClient.invalidateQueries({ queryKey: templatesQueryKey });
      void queryClient.invalidateQueries({ queryKey: ["admin", "accounts"] });
      onClose();
    },
    onError: (err) => {
      if (isConflict(err)) {
        setStale(true);
        setError("预览已变化，请重新预览后再确认。");
      } else {
        setError(readableError(err));
      }
    },
  });

  const confirmable = preview?.results.filter((item) => !item.error).length ?? 0;

  const toggle = (
    current: string[],
    id: string,
    checked: boolean,
    setter: (next: string[]) => void,
  ) => {
    resetPreview();
    setter(checked ? (current.includes(id) ? current : [...current, id]) : current.filter((x) => x !== id));
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && confirmMutation.isPending) return;
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[90vh] w-[calc(100vw-2rem)] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>批量套用权限模板</DialogTitle>
          <DialogDescription>
            选择模板与账号、组织，先预览全部目标的差异，再确认写入；每个目标独立生效。
          </DialogDescription>
        </DialogHeader>

        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="tpl-batch-template">权限模板</FieldLabel>
            <Select
              value={templateId}
              onValueChange={(value) => {
                setTemplateId(value ?? "");
                resetPreview();
              }}
              items={templates.map((item) => ({ value: item.id, label: item.name }))}
            >
              <SelectTrigger
                id="tpl-batch-template"
                aria-label="权限模板"
                className="w-full max-md:h-11 pointer-coarse:h-11"
              >
                <SelectValue placeholder="选择模板" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {templates.map((item) => (
                    <SelectItem key={item.id} value={item.id}>
                      {item.name}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            {template ? (
              <p className="text-sm text-muted-foreground">
                {SCOPE_LABEL[template.scope]}，{template.slugs.length} 项能力
              </p>
            ) : null}
          </Field>

          <Field>
            <FieldLabel>套用方式</FieldLabel>
            <RadioGroup
              value={mode}
              onValueChange={(value) => {
                setMode(value as PermissionTemplateApplyMode);
                resetPreview();
              }}
              aria-label="套用方式"
            >
              <div className="flex flex-wrap gap-2">
                {(["replace", "append"] as const).map((option) => (
                  <div key={option} className="flex items-center gap-2 rounded-lg border p-3 text-sm">
                    <RadioGroupItem id={`tpl-batch-mode-${option}`} value={option} />
                    <FieldLabel htmlFor={`tpl-batch-mode-${option}`} className="font-normal">
                      {MODE_LABEL[option]}
                    </FieldLabel>
                  </div>
                ))}
              </div>
            </RadioGroup>
          </Field>

          <Field>
            <FieldLabel>选择账号（{selectedAccounts.length}）</FieldLabel>
            {accountsQuery.isPending ? (
              <Skeleton className="h-24 w-full rounded-lg" />
            ) : accountsQuery.isError ? (
              <Alert variant="destructive">
                <AlertTitle>账号列表暂时无法加载</AlertTitle>
                <AlertDescription>{errorMessage(accountsQuery.error)}</AlertDescription>
              </Alert>
            ) : (
              <div className="flex max-h-44 flex-col gap-1.5 overflow-y-auto rounded-lg border p-3">
                {accounts.length === 0 ? (
                  <p className="text-sm text-muted-foreground">还没有可选账号。</p>
                ) : (
                  accounts.map((account) => (
                    <Label key={account.id} className="flex items-start gap-2 font-normal">
                      <Checkbox
                        checked={selectedAccounts.includes(account.id)}
                        aria-label={`账号 ${accountOptionLabel(account)}`}
                        onCheckedChange={(checked) =>
                          toggle(selectedAccounts, account.id, checked === true, setSelectedAccounts)
                        }
                      />
                      <span className="text-sm">{accountOptionLabel(account)}</span>
                    </Label>
                  ))
                )}
              </div>
            )}
          </Field>

          <Field>
            <FieldLabel>选择组织（{selectedOrgs.length}）</FieldLabel>
            {orgsQuery.isPending ? (
              <Skeleton className="h-24 w-full rounded-lg" />
            ) : orgsQuery.isError ? (
              <Alert variant="destructive">
                <AlertTitle>组织列表暂时无法加载</AlertTitle>
                <AlertDescription>{errorMessage(orgsQuery.error)}</AlertDescription>
              </Alert>
            ) : (
              <div className="flex max-h-44 flex-col gap-1.5 overflow-y-auto rounded-lg border p-3">
                {orgs.length === 0 ? (
                  <p className="text-sm text-muted-foreground">还没有可选组织。</p>
                ) : (
                  orgs.map((org) => (
                    <Label key={org.id} className="flex items-start gap-2 font-normal">
                      <Checkbox
                        checked={selectedOrgs.includes(org.id)}
                        aria-label={`组织 ${org.label}`}
                        onCheckedChange={(checked) =>
                          toggle(selectedOrgs, org.id, checked === true, setSelectedOrgs)
                        }
                      />
                      <span className="text-sm">{org.label}</span>
                    </Label>
                  ))
                )}
              </div>
            )}
          </Field>

          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => {
                setError(null);
                previewMutation.mutate();
              }}
              disabled={!templateId || !hasTarget || previewMutation.isPending}
            >
              <ListChecksIcon data-icon="inline-start" />
              预览差异
            </Button>
            <Button
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => confirmMutation.mutate()}
              disabled={!preview || stale || confirmable === 0 || confirmMutation.isPending}
            >
              确认写入（{confirmable}）
            </Button>
          </div>

          {error ? (
            <Alert variant="destructive">
              <AlertTitle>批量套用失败</AlertTitle>
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          ) : null}

          {stale ? (
            <Alert>
              <AlertTitle>授权已变化，需要重新预览</AlertTitle>
              <AlertDescription>
                确认时服务端重算的差异与预览不一致，请重新预览后再写入。
              </AlertDescription>
            </Alert>
          ) : null}

          {preview ? (
            <div className="flex flex-col gap-3">
              <h3 className="text-sm font-semibold">逐项结果</h3>
              {preview.results.map((result) => (
                <div
                  key={`${result.targetType}:${result.targetId}`}
                  className="flex flex-col gap-2 rounded-lg border p-3"
                >
                  <div className="flex flex-wrap items-center gap-2 text-sm font-medium">
                    <span>{targetLabel(result.targetType, result.targetId, accounts, orgs)}</span>
                    <span className="text-muted-foreground">
                      {TARGET_TYPE_LABEL[result.targetType]}
                    </span>
                    {result.applied === false ? (
                      <StatusBadge tone="danger" label="未写入" />
                    ) : null}
                  </div>
                  <DiffList result={result} />
                </div>
              ))}
            </div>
          ) : null}
        </FieldGroup>

        <DialogFooter>
          <Button
            variant="outline"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={onClose}
            disabled={confirmMutation.isPending}
          >
            关闭
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export { MODE_LABEL, SCOPE_LABEL };
