// FDE2E Hive web —— 交易商品货架 `/pay/products`（feat-pay-products-recharge-queue）
//
// 结构：PageHeader「商品」+ 主操作「新建商品」（需 pay:operate）→ 筛选（交易应用/分类/状态，
// 回写 URL）→ 桌面 Table / 移动卡片 → 空态引导。列表字段：缩略图+名称 / 分类 / 原价
// （formatCents）/ 到账积分 / 状态 / 二维码池 qrPoolAvailable/qrPoolCount（池为 0 用
// Tooltip 提示回退手输金额）/ 操作（编辑、删除）。
// 新建/编辑 Dialog：应用、分类、名称、描述、缩略图 URL、原价（分）、到账积分（可选）、状态、排序。
// 删除确认 Dialog：被充值订单引用时后端 409，提示可改为下架。
// 五态：骨架 / 空态 / 错误可重试 / 权限不足（403）/ 成功。
import { useMemo, useState } from "react";
import { useSearchParams } from "react-router";
import { CircleHelpIcon, PencilIcon, PlusIcon, RefreshCcwIcon, ShoppingBagIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { RowActions } from "@/components/blocks/row-actions";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemActions, ItemContent, ItemDescription, ItemMedia, ItemTitle } from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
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
import { Textarea } from "@/components/ui/textarea";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
import { useIsMobile } from "@/hooks/use-mobile";
import { useCapabilities } from "@/lib/capability-gate";
import { errorMessage } from "@/lib/errors";
import type {
  PayProduct,
  PayProductCreateInput,
  PayProductStatus,
  PayProductUpdateInput,
} from "@/lib/pay-api";
import {
  useCreatePayProduct,
  useDeletePayProduct,
  usePayApps,
  usePayProducts,
  useUpdatePayProduct,
} from "@/routes/pay/pay-hooks";
import {
  PAY_TABLE_SECONDARY,
  PAY_TABLE_TH,
  PAY_TABLE_WRAP,
  PAY_TOUCH_BUTTON,
  PayForbidden,
  PayPanelError,
  PayStatusBadge,
  isPayForbidden,
} from "@/routes/pay/pay-shared";
import { formatCents, PAY_PRODUCT_STATUS } from "@/routes/pay/pay-format";

const PAGE_SIZE = 50;
const ALL = "__all__";
const PRODUCT_STATUS_VALUES: readonly PayProductStatus[] = ["listed", "unlisted"];
const CATEGORY_PATTERN = /^[a-z0-9][a-z0-9_-]{0,39}$/;
const THUMBNAIL_PATTERN = /^https:\/\/[^\s]+$/;
const MAX_PRICE_CENTS = 9_999_999_998; // matches backend kitamount.MaxCents
const MAX_CREDITS = 100_000_000;

export type ProductFormValues = {
  appId: string;
  category: string;
  name: string;
  description: string;
  thumbnailUrl: string;
  priceCents: string;
  creditsCents: string;
  status: PayProductStatus;
  sortOrder: string;
};

export function emptyProductForm(): ProductFormValues {
  return {
    appId: "",
    category: "",
    name: "",
    description: "",
    thumbnailUrl: "",
    priceCents: "",
    creditsCents: "",
    status: "listed",
    sortOrder: "0",
  };
}

/** 编辑态：把商品投影回表单字符串。 */
export function productFormFrom(product: PayProduct): ProductFormValues {
  return {
    appId: product.appId,
    category: product.category,
    name: product.name,
    description: product.description ?? "",
    thumbnailUrl: product.thumbnailUrl ?? "",
    priceCents: String(product.priceCents),
    creditsCents: product.creditsCents == null ? "" : String(product.creditsCents),
    status: product.status,
    sortOrder: String(product.sortOrder),
  };
}

function parseInteger(raw: string): number | null {
  const trimmed = raw.trim();
  if (!/^-?\d+$/.test(trimmed)) return null;
  const value = Number(trimmed);
  return Number.isSafeInteger(value) ? value : null;
}

/** 校验并产出创建载荷（对齐后端 validateProductInput）。 */
export function buildProductCreateInput(values: ProductFormValues): {
  ok: true;
  input: PayProductCreateInput;
} | { ok: false; errors: Record<string, string> } {
  const errors: Record<string, string> = {};
  const appId = values.appId.trim();
  if (!appId) errors.appId = "请选择归属应用";
  const category = values.category.trim().toLowerCase();
  if (!category) errors.category = "请输入商品分类";
  else if (!CATEGORY_PATTERN.test(category)) {
    errors.category = "商品分类须为 1..40 位小写字母、数字、_ 或 -";
  }
  const name = values.name.trim();
  if (!name) errors.name = "请输入商品名称";
  else if (name.length > 80) errors.name = "商品名称最多 80 个字符";
  const description = values.description.trim();
  if (description.length > 500) errors.description = "商品描述不能超过 500 字";
  const thumbnailUrl = values.thumbnailUrl.trim();
  if (thumbnailUrl && !THUMBNAIL_PATTERN.test(thumbnailUrl)) {
    errors.thumbnailUrl = "缩略图须为 https 地址";
  }
  const priceCents = parseInteger(values.priceCents);
  if (priceCents === null) errors.priceCents = "原价（分）须为整数";
  else if (priceCents < 11 || priceCents > MAX_PRICE_CENTS) {
    errors.priceCents = `原价（分）须在 11 到 ${MAX_PRICE_CENTS} 之间`;
  }
  const creditsRaw = values.creditsCents.trim();
  let creditsCents: number | undefined;
  if (creditsRaw) {
    const parsed = parseInteger(creditsRaw);
    if (parsed === null) errors.creditsCents = "到账积分须为整数";
    else if (parsed < 1 || parsed > MAX_CREDITS) {
      errors.creditsCents = `到账积分须在 1 到 ${MAX_CREDITS} 之间`;
    } else {
      creditsCents = parsed;
    }
  }
  const sortOrder = parseInteger(values.sortOrder || "0");
  if (sortOrder === null || sortOrder < -1_000_000 || sortOrder > 1_000_000) {
    errors.sortOrder = "排序须为 -1000000 到 1000000 之间的整数";
  }
  if (Object.keys(errors).length > 0) return { ok: false, errors };
  const input: PayProductCreateInput = {
    appId,
    category,
    name,
    priceCents: priceCents as number,
    status: values.status,
    sortOrder: sortOrder as number,
    ...(description ? { description } : {}),
    ...(thumbnailUrl ? { thumbnailUrl } : {}),
    ...(creditsCents !== undefined ? { creditsCents } : {}),
  };
  return { ok: true, input };
}

/** 编辑载荷：含需要清空的字段（thumbnailUrl:"" / creditsCents:-1）。 */
export function buildProductUpdateInput(values: ProductFormValues): {
  ok: true;
  patch: PayProductUpdateInput;
} | { ok: false; errors: Record<string, string> } {
  const parsed = buildProductCreateInput({ ...values, appId: values.appId || "_" });
  if (!parsed.ok) return parsed;
  const { input } = parsed;
  const patch: PayProductUpdateInput = {
    category: input.category,
    name: input.name,
    description: values.description.trim(),
    priceCents: input.priceCents,
    status: input.status,
    sortOrder: input.sortOrder,
    thumbnailUrl: values.thumbnailUrl.trim(),
    creditsCents: input.creditsCents ?? -1,
  };
  return { ok: true, patch };
}

function ProductPoolCell({ product }: { product: PayProduct }) {
  const empty = product.qrPoolCount === 0;
  const text = `${product.qrPoolAvailable}/${product.qrPoolCount}`;
  if (!empty) {
    return <span className="text-sm tabular-nums text-muted-foreground">{text}</span>;
  }
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            tabIndex={0}
            aria-label="二维码池为空"
            className="inline-flex items-center gap-1 text-sm tabular-nums text-muted-foreground"
          >
            {text}
            <CircleHelpIcon className="size-3.5" aria-hidden="true" />
          </span>
        }
      />
      <TooltipContent>二维码池为空：购买时回退为手输金额（原价 ±0.10 元）</TooltipContent>
    </Tooltip>
  );
}

type ProductFormDialogProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** null＝新建。 */
  product: PayProduct | null;
  onSaved: () => void;
};

function ProductFormDialog({ open, onOpenChange, product, onSaved }: ProductFormDialogProps) {
  const appsQuery = usePayApps();
  const create = useCreatePayProduct();
  const update = useUpdatePayProduct();
  const editing = product !== null;
  const [values, setValues] = useState<ProductFormValues>(() =>
    product ? productFormFrom(product) : emptyProductForm(),
  );
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [serverError, setServerError] = useState<string | null>(null);

  const apps = useMemo(() => appsQuery.data?.items ?? [], [appsQuery.data]);
  const pending = create.isPending || update.isPending;

  const setField = <K extends keyof ProductFormValues>(key: K, value: ProductFormValues[K]) => {
    setValues((current) => ({ ...current, [key]: value }));
  };

  const reset = () => {
    setValues(product ? productFormFrom(product) : emptyProductForm());
    setErrors({});
    setServerError(null);
  };

  const submit = () => {
    setServerError(null);
    if (editing) {
      const parsed = buildProductUpdateInput(values);
      if (!parsed.ok) {
        setErrors(parsed.errors);
        return;
      }
      setErrors({});
      update.mutate(
        { id: product.id, patch: parsed.patch },
        {
          onSuccess: () => {
            toast.success(`已保存商品 ${parsed.patch.name ?? product.name}`);
            onSaved();
          },
          onError: (error) => setServerError(errorMessage(error)),
        },
      );
      return;
    }
    const parsed = buildProductCreateInput(values);
    if (!parsed.ok) {
      setErrors(parsed.errors);
      return;
    }
    setErrors({});
    create.mutate(parsed.input, {
      onSuccess: (result) => {
        toast.success(`已创建商品 ${result.product.name}`);
        onSaved();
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
      <DialogContent layout="split" className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{editing ? "编辑商品" : "新建商品"}</DialogTitle>
          <DialogDescription className="sr-only">
            商品归属交易应用；二维码池按原价 ±0.10 元从渠道按金额收款码动态过滤，只展示计数。
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
        <div className="flex flex-col gap-3">
          <Field data-invalid={errors.appId ? true : undefined}>
            <FieldLabel htmlFor="pay-prod-app">交易应用</FieldLabel>
            <Select
              value={values.appId}
              onValueChange={(next) => setField("appId", typeof next === "string" ? next : "")}
              items={apps.map((app) => ({ value: app.id, label: `${app.name}（${app.appid}）` }))}
              disabled={editing}
            >
              <SelectTrigger id="pay-prod-app" aria-label="交易应用" className={`w-full ${PAY_TOUCH_BUTTON}`}>
                <SelectValue placeholder="选择交易应用" />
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
            {errors.appId ? <FieldError>{errors.appId}</FieldError> : null}
          </Field>

          <div className="grid gap-3 sm:grid-cols-2">
            <Field data-invalid={errors.category ? true : undefined}>
              <FieldLabel htmlFor="pay-prod-category">分类</FieldLabel>
              <Input
                id="pay-prod-category"
                className={`font-mono ${PAY_TOUCH_BUTTON}`}
                value={values.category}
                placeholder="chat-points"
                aria-invalid={errors.category ? true : undefined}
                onChange={(event) => setField("category", event.target.value)}
              />
              {errors.category ? <FieldError>{errors.category}</FieldError> : null}
            </Field>
            <Field data-invalid={errors.sortOrder ? true : undefined}>
              <FieldLabel htmlFor="pay-prod-sort">排序</FieldLabel>
              <Input
                id="pay-prod-sort"
                className={PAY_TOUCH_BUTTON}
                type="number"
                inputMode="numeric"
                value={values.sortOrder}
                aria-invalid={errors.sortOrder ? true : undefined}
                onChange={(event) => setField("sortOrder", event.target.value)}
              />
              {errors.sortOrder ? <FieldError>{errors.sortOrder}</FieldError> : null}
            </Field>
          </div>

          <Field data-invalid={errors.name ? true : undefined}>
            <FieldLabel htmlFor="pay-prod-name">名称</FieldLabel>
            <Input
              id="pay-prod-name"
              className={PAY_TOUCH_BUTTON}
              value={values.name}
              placeholder="100 积分"
              aria-invalid={errors.name ? true : undefined}
              onChange={(event) => setField("name", event.target.value)}
            />
            {errors.name ? <FieldError>{errors.name}</FieldError> : null}
          </Field>

          <Field data-invalid={errors.description ? true : undefined}>
            <FieldLabel htmlFor="pay-prod-desc">描述（可选）</FieldLabel>
            <Textarea
              id="pay-prod-desc"
              className={PAY_TOUCH_BUTTON}
              rows={2}
              value={values.description}
              aria-invalid={errors.description ? true : undefined}
              onChange={(event) => setField("description", event.target.value)}
            />
            {errors.description ? <FieldError>{errors.description}</FieldError> : null}
          </Field>

          <Field data-invalid={errors.thumbnailUrl ? true : undefined}>
            <FieldLabel htmlFor="pay-prod-thumb">缩略图 URL（可选）</FieldLabel>
            <Input
              id="pay-prod-thumb"
              className={`font-mono ${PAY_TOUCH_BUTTON}`}
              value={values.thumbnailUrl}
              placeholder="https://example.com/thumb.png"
              aria-invalid={errors.thumbnailUrl ? true : undefined}
              onChange={(event) => setField("thumbnailUrl", event.target.value)}
            />
            {errors.thumbnailUrl ? <FieldError>{errors.thumbnailUrl}</FieldError> : null}
          </Field>

          <div className="grid gap-3 sm:grid-cols-2">
            <Field data-invalid={errors.priceCents ? true : undefined}>
              <FieldLabel htmlFor="pay-prod-price">原价（分）</FieldLabel>
              <Input
                id="pay-prod-price"
                className={PAY_TOUCH_BUTTON}
                type="number"
                min={11}
                inputMode="numeric"
                value={values.priceCents}
                placeholder="1000"
                aria-invalid={errors.priceCents ? true : undefined}
                onChange={(event) => setField("priceCents", event.target.value)}
              />
              {errors.priceCents ? <FieldError>{errors.priceCents}</FieldError> : null}
            </Field>
            <Field data-invalid={errors.creditsCents ? true : undefined}>
              <FieldLabel htmlFor="pay-prod-credits">到账积分（可选）</FieldLabel>
              <Input
                id="pay-prod-credits"
                className={PAY_TOUCH_BUTTON}
                type="number"
                min={1}
                inputMode="numeric"
                value={values.creditsCents}
                placeholder="100"
                aria-invalid={errors.creditsCents ? true : undefined}
                onChange={(event) => setField("creditsCents", event.target.value)}
              />
              {errors.creditsCents ? <FieldError>{errors.creditsCents}</FieldError> : null}
            </Field>
          </div>

          <Field>
            <FieldLabel htmlFor="pay-prod-status">状态</FieldLabel>
            <Select
              value={values.status}
              onValueChange={(next) => {
                if (typeof next === "string" && (PRODUCT_STATUS_VALUES as readonly string[]).includes(next)) {
                  setField("status", next as PayProductStatus);
                }
              }}
              items={PRODUCT_STATUS_VALUES.map((value) => ({
                value,
                label: PAY_PRODUCT_STATUS[value].label,
              }))}
            >
              <SelectTrigger id="pay-prod-status" aria-label="状态" className={`w-full ${PAY_TOUCH_BUTTON}`}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {PRODUCT_STATUS_VALUES.map((value) => (
                    <SelectItem key={value} value={value}>
                      {PAY_PRODUCT_STATUS[value].label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>

          {serverError ? (
            <p role="alert" className="text-sm text-danger">{serverError}</p>
          ) : null}
        </div>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => onOpenChange(false)} disabled={pending}>
            取消
          </Button>
          <Button className={PAY_TOUCH_BUTTON} onClick={submit} disabled={pending}>
            {pending ? <Spinner data-icon="inline-start" /> : null}
            {editing ? "保存商品" : "创建商品"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function ProductsPage() {
  const isMobile = useIsMobile(1024);
  const [params, setParams] = useSearchParams();
  const { can } = useCapabilities();
  const canOperate = can("pay:operate");

  const appId = params.get("appId") ?? "";
  const category = params.get("category") ?? "";
  const status = (() => {
    const raw = params.get("status") ?? "";
    return (PRODUCT_STATUS_VALUES as readonly string[]).includes(raw) ? (raw as PayProductStatus) : "";
  })();

  const appsQuery = usePayApps();
  const productsQuery = usePayProducts({
    appId: appId || undefined,
    category: category || undefined,
    status: status || undefined,
    limit: PAGE_SIZE,
    offset: 0,
  });

  const [formOpen, setFormOpen] = useState(false);
  const [formProduct, setFormProduct] = useState<PayProduct | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<PayProduct | null>(null);
  const remove = useDeletePayProduct();

  const apps = useMemo(() => appsQuery.data?.items ?? [], [appsQuery.data]);
  const items = productsQuery.data?.items ?? [];
  const forbidden = isPayForbidden(productsQuery.error);

  const commit = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params);
    for (const [key, value] of Object.entries(patch)) {
      if (value === null || value === "") next.delete(key);
      else next.set(key, value);
    }
    setParams(next, { replace: true });
  };

  const hasFilter = Boolean(appId || category || status);
  const clearFilters = () => commit({ appId: null, category: null, status: null });

  const openCreate = () => {
    setFormProduct(null);
    setFormOpen(true);
  };
  const openEdit = (product: PayProduct) => {
    setFormProduct(product);
    setFormOpen(true);
  };

  const createButton = canOperate ? (
    <Button className={PAY_TOUCH_BUTTON} onClick={openCreate}>
      <PlusIcon data-icon="inline-start" />
      新建商品
    </Button>
  ) : undefined;

  const header = <PageHeader title="商品" />;

  if (forbidden) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="products">
        <PageHeader title="商品" />
        <PayForbidden description="查看商品需要「查看交易」能力，或被分配到商品所属应用。" />
      </div>
    );
  }

  const renderRowActions = (product: PayProduct, size: "icon-sm" | "icon-lg" = "icon-sm") => (
    <RowActions label={`商品 ${product.name} 的更多操作`} size={size}>
      <DropdownMenuItem onClick={() => openEdit(product)}>
        <PencilIcon />
        编辑
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      <DropdownMenuItem variant="destructive" onClick={() => setDeleteTarget(product)}>
        <Trash2Icon />
        删除
      </DropdownMenuItem>
    </RowActions>
  );

  const emptyView = (
    <EmptyState
      icon={<ShoppingBagIcon />}
      title={
        productsQuery.isPending
          ? "加载商品…"
          : hasFilter
            ? "没有匹配的商品"
            : "还没有商品"
      }
      description={
        hasFilter
          ? "调整筛选条件，或清除后查看全部商品。"
          : "上架商品供 Chat 等应用内购买；二维码池按原价 ±0.10 元从渠道按金额收款码动态过滤。"
      }
      action={
        hasFilter ? (
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={clearFilters}>
            清除筛选
          </Button>
        ) : (
          createButton
        )
      }
      secondaryAction={
        !canOperate && !hasFilter ? (
          <span className="text-xs text-muted-foreground">创建商品需要「操作交易」能力。</span>
        ) : undefined
      }
    />
  );

  const toolbar = (
    <Toolbar>
      <Select
        value={appId || ALL}
        onValueChange={(next) => commit({ appId: next === ALL ? null : next })}
        items={[
          { value: ALL, label: "全部应用" },
          ...apps.map((app) => ({ value: app.id, label: app.name })),
        ]}
      >
        <SelectTrigger aria-label="按交易应用筛选" className={`w-44 ${PAY_TOUCH_BUTTON}`}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value={ALL}>全部应用</SelectItem>
            {apps.map((app) => (
              <SelectItem key={app.id} value={app.id}>{app.name}</SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>

      <Input
        aria-label="按分类筛选"
        className={`w-40 ${PAY_TOUCH_BUTTON}`}
        value={category}
        placeholder="分类"
        onChange={(event) => commit({ category: event.target.value.trim().toLowerCase() || null })}
      />

      <Select
        value={status || ALL}
        onValueChange={(next) =>
          commit({ status: next === ALL ? null : (next as PayProductStatus) })
        }
        items={[
          { value: ALL, label: "全部状态" },
          ...PRODUCT_STATUS_VALUES.map((value) => ({ value, label: PAY_PRODUCT_STATUS[value].label })),
        ]}
      >
        <SelectTrigger aria-label="按状态筛选" className={`w-32 ${PAY_TOUCH_BUTTON}`}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value={ALL}>全部状态</SelectItem>
            {PRODUCT_STATUS_VALUES.map((value) => (
              <SelectItem key={value} value={value}>{PAY_PRODUCT_STATUS[value].label}</SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>

      {hasFilter ? (
        <Button variant="ghost" size="sm" className={PAY_TOUCH_BUTTON} onClick={clearFilters}>
          清除筛选
        </Button>
      ) : null}
      <div className="ml-auto flex flex-wrap items-center gap-2">
    <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => void productsQuery.refetch()}>
      <RefreshCcwIcon data-icon="inline-start" />
      刷新
    </Button>
    {createButton}
  </div>
</Toolbar>
  );

  return (
    <div className="flex flex-col gap-4" data-app="pay" data-screen="products">
      <ListPageLayout
        header={header}
        toolbar={toolbar}
        isEmpty={!productsQuery.isPending && !productsQuery.isError && items.length === 0}
      >
        <TooltipProvider>
          {productsQuery.isPending ? (
            isMobile ? (
              <MobileCardSkeleton rows={3} />
            ) : (
              <div className={PAY_TABLE_WRAP}>
                <Table>
                  <TableCaption className="sr-only">商品列表加载中</TableCaption>
                  <TableHeader className={PAY_TABLE_TH}>
                    <TableRow>
                      <TableHead scope="col">名称</TableHead>
                      <TableHead scope="col">分类</TableHead>
                      <TableHead scope="col">原价</TableHead>
                      <TableHead scope="col" className={PAY_TABLE_SECONDARY}>到账积分</TableHead>
                      <TableHead scope="col">状态</TableHead>
                      <TableHead scope="col">二维码池</TableHead>
                      <TableHead scope="col" className="text-right">操作</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    <TableSkeletonRows
                      rows={3}
                      columns={7}
                      columnClassName={(index) => (index === 3 ? PAY_TABLE_SECONDARY : undefined)}
                    />
                  </TableBody>
                </Table>
              </div>
            )
          ) : productsQuery.isError ? (
            <PayPanelError
              title="商品暂时无法加载"
              error={productsQuery.error}
              onRetry={() => void productsQuery.refetch()}
            />
          ) : items.length === 0 ? (
            emptyView
          ) : isMobile ? (
            <MobileCardList>
              {items.map((product) => (
                <Item key={product.id} variant="outline" role="listitem">
                  <ItemMedia variant="image">
                    {product.thumbnailUrl ? (
                      <img src={product.thumbnailUrl} alt="" />
                    ) : (
                      <ShoppingBagIcon className="text-muted-foreground" aria-hidden="true" />
                    )}
                  </ItemMedia>
                  <ItemContent className="min-w-0">
                    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                      <ItemTitle className="min-w-0 max-w-full truncate">{product.name}</ItemTitle>
                      <PayStatusBadge
                        meta={PAY_PRODUCT_STATUS[product.status as PayProductStatus] ?? { tone: "neutral", label: product.status }}
                        raw={product.status}
                      />
                    </div>
                    <ItemDescription>{product.category}</ItemDescription>
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                      <span className="tabular-nums">{formatCents(product.priceCents)}</span>
                      {product.creditsCents != null ? <span>到账积分 {product.creditsCents}</span> : null}
                      <ProductPoolCell product={product} />
                    </div>
                  </ItemContent>
                  <ItemActions>{renderRowActions(product, "icon-lg")}</ItemActions>
                </Item>
              ))}
            </MobileCardList>
          ) : (
            <div className={PAY_TABLE_WRAP}>
              <Table className="min-w-0">
                <TableCaption className="sr-only">商品列表</TableCaption>
                <TableHeader className={PAY_TABLE_TH}>
                  <TableRow>
                    <TableHead scope="col">名称</TableHead>
                    <TableHead scope="col">分类</TableHead>
                    <TableHead scope="col">原价</TableHead>
                    <TableHead scope="col" className={PAY_TABLE_SECONDARY}>到账积分</TableHead>
                    <TableHead scope="col">状态</TableHead>
                    <TableHead scope="col">二维码池</TableHead>
                    <TableHead scope="col" className="text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((product) => (
                    <TableRow key={product.id} className="group">
                      <TableCell className="font-medium max-w-64">
                        <div className="flex min-w-0 items-center gap-2">
                          <div className="flex size-8 shrink-0 items-center justify-center overflow-hidden rounded border bg-muted">
                            {product.thumbnailUrl ? (
                              <img src={product.thumbnailUrl} alt="" className="size-full object-cover" />
                            ) : (
                              <ShoppingBagIcon className="size-4 text-muted-foreground" aria-hidden="true" />
                            )}
                          </div>
                          <span className="min-w-0 truncate" title={product.name}>{product.name}</span>
                        </div>
                      </TableCell>
                      <TableCell>
                        <span className="font-mono text-xs text-muted-foreground">{product.category}</span>
                      </TableCell>
                      <TableCell className="tabular-nums">{formatCents(product.priceCents)}</TableCell>
                      <TableCell className={`${PAY_TABLE_SECONDARY} tabular-nums`}>
                        {product.creditsCents != null ? product.creditsCents : "—"}
                      </TableCell>
                      <TableCell>
                        <PayStatusBadge
                          meta={PAY_PRODUCT_STATUS[product.status as PayProductStatus] ?? { tone: "neutral", label: product.status }}
                          raw={product.status}
                        />
                      </TableCell>
                      <TableCell>
                        <ProductPoolCell product={product} />
                      </TableCell>
                      <TableCell className="text-right">
                        <div className="flex justify-end">{renderRowActions(product)}</div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </TooltipProvider>
      </ListPageLayout>

      {formOpen ? (
        <ProductFormDialog
          key={formProduct?.id ?? "new"}
          open={formOpen}
          onOpenChange={(open) => {
            setFormOpen(open);
            if (!open) setFormProduct(null);
          }}
          product={formProduct}
          onSaved={() => {
            setFormOpen(false);
            setFormProduct(null);
            void productsQuery.refetch();
          }}
        />
      ) : null}

      <ConfirmDestructive
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
        title="删除商品？"
        description={
          deleteTarget
            ? `商品「${deleteTarget.name}」将被删除且不可恢复；已有充值订单引用时无法删除，可改为下架。`
            : ""
        }
        confirmLabel="删除商品"
        pending={remove.isPending}
        onConfirm={() => {
          if (!deleteTarget) return;
          const target = deleteTarget;
          remove.mutate(target.id, {
            onSuccess: () => {
              setDeleteTarget(null);
              toast.success(`已删除商品 ${target.name}`);
              void productsQuery.refetch();
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
      {productsQuery.data ? (
        <p className="text-xs text-muted-foreground">共 {productsQuery.data.total} 个商品</p>
      ) : null}
    </div>
  );
}
