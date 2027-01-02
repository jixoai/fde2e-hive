// FDE2E Hive web —— 服务端分页页脚（design §3.2「分页」）
//
// 0 行时整件返回 null（空表不渲染分页噪声）。
// 左＝范围计数（弱化）；右＝每页大小（官方 Select）+ 页导航（官方 Pagination 容器）。
// 页码是**真实链接**（可中键新开 / 复制），左键点击拦截为客户端切换；上一页 / 下一页
// 用官方 Button（含真实 disabled 语义）；页码窗口只含数字页码与省略号。
//
// `PaginationFooter`（change feat-hive-pagination-footer）：列表分页统一迁到沉浸式壳层页脚，
// 底层复用 `PageFooter`（portal 进 `[data-slot="app-footer"]`，无 Provider 时原位降级，进场沿用
// slideInUp + reduced-motion 门控），不新建第二套底部条样式。桌面（≥md）：左范围计数 +
// 右每页大小/页码窗口/上下页；窄屏（<md）：紧凑单行（范围计数 + 页数 + 上下页 44px），隐藏
// 每页 Select 与数字页码窗口。`total <= 0` 时整件不渲染、不注册页脚（不留底部安全区）。
import { useId, type ReactNode } from "react";
import { ChevronLeftIcon, ChevronRightIcon } from "lucide-react";

import { PageFooter } from "@/components/blocks/page-footer";
import { Button } from "@/components/ui/button";
import {
  Pagination,
  PaginationContent,
  PaginationEllipsis,
  PaginationItem,
  PaginationLink,
} from "@/components/ui/pagination";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { PAGE_SIZE_OPTIONS } from "@/lib/list-params";
import { cn } from "@/lib/utils";

function pageWindow(page: number, pageCount: number): Array<number | "ellipsis"> {
  const out: Array<number | "ellipsis"> = [];
  for (let candidate = 1; candidate <= pageCount; candidate += 1) {
    if (candidate === 1 || candidate === pageCount || Math.abs(candidate - page) <= 1) {
      out.push(candidate);
    } else if (out.at(-1) !== "ellipsis") {
      out.push("ellipsis");
    }
  }
  return out;
}

/** 分页数值模型（DataPagination 与 PaginationFooter 共用；pageCount 可覆盖无全局总数契约）。 */
function paginationModel(
  page: number,
  pageSize: number,
  total: number,
  pageCountOverride?: number,
) {
  const pageCount = Math.max(1, pageCountOverride ?? Math.ceil(total / pageSize));
  const current = Math.min(Math.max(1, page), pageCount);
  const fromRaw = (current - 1) * pageSize + 1;
  /* 仅传 pageCount（无全局总数）时 total 可能小于 from（如末页越界/每页大小变动），
     范围防倒挂：from 不超过 total，to 不小于 from。 */
  const from = Math.min(fromRaw, Math.max(1, total));
  const to = Math.max(from, Math.min(current * pageSize, total));
  return { pageCount, current, from, to };
}

function rangeText(from: number, to: number, total: number): string {
  return total === 0 ? "共 0 条" : `第 ${from}–${to} 条，共 ${total} 条`;
}

function PageSizeSelect({
  id,
  pageSize,
  onPageSizeChange,
}: {
  id: string;
  pageSize: number;
  onPageSizeChange: (pageSize: number) => void;
}) {
  return (
    <div className="flex items-center gap-2">
      <label htmlFor={id} className="text-sm text-muted-foreground">
        每页
      </label>
      <Select
        value={String(pageSize)}
        onValueChange={(value) => onPageSizeChange(Number(value))}
        items={PAGE_SIZE_OPTIONS.map((size) => ({ label: String(size), value: String(size) }))}
      >
        <SelectTrigger
          id={id}
          size="sm"
          className="w-16 max-md:min-h-11 pointer-coarse:min-h-11"
          aria-label="每页条数"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {PAGE_SIZE_OPTIONS.map((size) => (
              <SelectItem key={size} value={String(size)}>
                {size}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    </div>
  );
}

/** 页导航（官方 Pagination + Button；真实链接 + 左键拦截为客户端切换）。 */
function PaginationNav({
  current,
  pageCount,
  pageSize,
  hrefFor,
  onPageChange,
  prevDisabled,
  nextDisabled,
  busy = false,
  hidePagesOnNarrow = false,
  compactLabel,
}: {
  current: number;
  pageCount: number;
  pageSize: number;
  hrefFor?: (page: number, pageSize: number) => string;
  onPageChange: (page: number) => void;
  prevDisabled: boolean;
  nextDisabled: boolean;
  /** 翻页在途：数字页码同样不可点（去掉 href，真实禁用语义）。 */
  busy?: boolean;
  /** 窄屏隐藏数字页码窗口（PaginationFooter 紧凑形态）；首尾导航按钮保留。 */
  hidePagesOnNarrow?: boolean;
  compactLabel?: ReactNode;
}) {
  const go = (next: number) => onPageChange(Math.min(Math.max(1, next), pageCount));
  const pageItemClass = hidePagesOnNarrow ? "hidden md:block" : undefined;

  return (
    <Pagination className="mx-0 w-auto" aria-label="分页">
      <PaginationContent>
        <PaginationItem>
          <Button
            variant="ghost"
            size="icon-sm"
            className="max-md:size-11 pointer-coarse:size-11"
            aria-label="上一页"
            disabled={prevDisabled}
            onClick={() => go(current - 1)}
          >
            <ChevronLeftIcon />
          </Button>
        </PaginationItem>
        {hidePagesOnNarrow && compactLabel !== undefined ? (
          <PaginationItem className="md:hidden">
            <span
              data-slot="pagination-compact"
              className="px-1 text-xs text-muted-foreground tabular-nums"
            >
              {compactLabel}
            </span>
          </PaginationItem>
        ) : null}
        {pageWindow(current, pageCount).map((entry, index) =>
          entry === "ellipsis" ? (
            <PaginationItem key={`ellipsis-${index}`} className={pageItemClass}>
              <PaginationEllipsis />
            </PaginationItem>
          ) : (
            <PaginationItem key={entry} className={pageItemClass}>
              {busy ? (
                <Button
                  variant={entry === current ? "outline" : "ghost"}
                  size="icon-sm"
                  className={cn(
                    "max-md:size-11 pointer-coarse:size-11",
                    "pointer-events-none opacity-50",
                  )}
                  aria-label={`第 ${entry} 页`}
                  aria-current={entry === current ? "page" : undefined}
                  aria-disabled={true}
                  tabIndex={-1}
                  disabled
                  onClick={() => undefined}
                >
                  {entry}
                </Button>
              ) : hrefFor ? (
                <PaginationLink
                  href={hrefFor(entry, pageSize)}
                  isActive={entry === current}
                  className="max-md:size-11 pointer-coarse:size-11"
                  aria-label={`第 ${entry} 页`}
                  onClick={(event) => {
                    event.preventDefault();
                    go(entry);
                  }}
                >
                  {entry}
                </PaginationLink>
              ) : (
                <Button
                  variant={entry === current ? "outline" : "ghost"}
                  size="icon-sm"
                  className={cn(
                    "max-md:size-11 pointer-coarse:size-11",
                    busy && "pointer-events-none opacity-50",
                  )}
                  aria-label={`第 ${entry} 页`}
                  aria-current={entry === current ? "page" : undefined}
                  onClick={() => go(entry)}
                >
                  {entry}
                </Button>
              )}
            </PaginationItem>
          ),
        )}
        <PaginationItem>
          <Button
            variant="ghost"
            size="icon-sm"
            className="max-md:size-11 pointer-coarse:size-11"
            aria-label="下一页"
            disabled={nextDisabled}
            onClick={() => go(current + 1)}
          >
            <ChevronRightIcon />
          </Button>
        </PaginationItem>
      </PaginationContent>
    </Pagination>
  );
}

export function DataPagination({
  page,
  pageSize,
  total,
  hrefFor,
  onPageChange,
  onPageSizeChange,
}: {
  page: number;
  pageSize: number;
  total: number;
  /** 页码 → 可分享 URL（用于真实链接） */
  hrefFor: (page: number, pageSize: number) => string;
  onPageChange: (page: number) => void;
  onPageSizeChange: (pageSize: number) => void;
}) {
  const pageSizeId = useId();
  /* 0 行不渲染（基线 §10：空表还渲染「共 0 条 / 每页 20 / ‹ 1 ›」＝纯噪声）。
   * useId 必须在早退之前调用，保证 hook 顺序稳定。 */
  if (total <= 0) return null;
  const { pageCount, current, from, to } = paginationModel(page, pageSize, total);

  return (
    <div className="flex flex-col gap-3 px-1 sm:flex-row sm:items-center sm:justify-between">
      <p className="text-sm text-muted-foreground" aria-live="polite">
        {rangeText(from, to, total)}
      </p>
      <div className="flex flex-wrap items-center gap-3">
        <PageSizeSelect id={pageSizeId} pageSize={pageSize} onPageSizeChange={onPageSizeChange} />
        <PaginationNav
          current={current}
          pageCount={pageCount}
          pageSize={pageSize}
          hrefFor={hrefFor}
          onPageChange={onPageChange}
          prevDisabled={current <= 1}
          nextDisabled={current >= pageCount}
        />
      </div>
    </div>
  );
}

export type PaginationFooterProps = {
  page: number;
  pageSize: number;
  total: number;
  /** 页码 → 可分享 URL（真实链接；左键点击拦截为客户端切换）。
   * 缺省时退化为按钮形态（不渲染 href）；**不得**为不可 URL 化的页面提供假链接。 */
  hrefFor?: (page: number, pageSize: number) => string;
  onPageChange: (page: number) => void;
  /** 每页大小选择；缺省时（固定每页大小的数据契约）不渲染每页 Select */
  onPageSizeChange?: (pageSize: number) => void;
  /** 无全局总数契约：页数（覆盖按 total/pageSize 推算；如 limit/offset 列表） */
  pageCount?: number;
  /** 无全局总数契约：是否有下一页（覆盖下一页禁用态） */
  hasNext?: boolean;
  /** 范围计数文案覆盖（如「第 1–20 条（本页）」或客户端筛选注记） */
  rangeLabel?: ReactNode;
  /** 窄屏页数指示文案覆盖（默认「第 current / pageCount 页」） */
  compactLabel?: ReactNode;
  /** 翻页在途：禁用上一页/下一页（防重复请求） */
  busy?: boolean;
  /** 测试标识（内层 `[data-testid]`） */
  testId?: string;
  className?: string;
};

/**
 * 标准分页页脚（列表分页统一件）：经 `PageFooter` 进壳层 footer，`total <= 0` 不渲染、不注册。
 * 与 `SaveBar` 不共存：同页若同时出现，按 `PageFooter` 既有注册顺序「后注册者为准」（无新增仲裁机制）。
 */
export function PaginationFooter({
  page,
  pageSize,
  total,
  hrefFor,
  onPageChange,
  onPageSizeChange,
  pageCount: pageCountOverride,
  hasNext,
  rangeLabel,
  compactLabel,
  busy = false,
  testId,
  className,
}: PaginationFooterProps) {
  const pageSizeId = useId();
  if (total <= 0) return null;
  const { pageCount, current, from, to } = paginationModel(
    page,
    pageSize,
    total,
    pageCountOverride,
  );
  const range = rangeLabel ?? rangeText(from, to, total);
  const compact = compactLabel ?? `第 ${current} / ${pageCount} 页`;
  const prevDisabled = busy || current <= 1;
  const nextDisabled = busy || (hasNext !== undefined ? !hasNext : current >= pageCount);

  return (
    <PageFooter className={className}>
      <div
        data-slot="pagination-footer"
        data-testid={testId}
        className="flex w-full min-w-0 items-center justify-between gap-2"
      >
        <p
          data-slot="pagination-range"
          className="min-w-0 flex-1 truncate text-sm text-muted-foreground tabular-nums"
          aria-live="polite"
        >
          {range}
        </p>
        <div className="flex shrink-0 items-center gap-2 md:gap-3">
          {onPageSizeChange ? (
            <div data-slot="pagination-page-size" className="hidden md:flex">
              <PageSizeSelect
                id={pageSizeId}
                pageSize={pageSize}
                onPageSizeChange={onPageSizeChange}
              />
            </div>
          ) : null}
          <PaginationNav
            current={current}
            pageCount={pageCount}
            pageSize={pageSize}
            hrefFor={hrefFor}
            onPageChange={onPageChange}
            prevDisabled={prevDisabled}
            nextDisabled={nextDisabled}
            busy={busy}
            hidePagesOnNarrow
            compactLabel={compact}
          />
        </div>
      </div>
    </PageFooter>
  );
}
