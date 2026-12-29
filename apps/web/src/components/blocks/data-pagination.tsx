// FDE2E Hive web —— 服务端分页页脚（design §3.2「分页」）
//
// 0 行时整件返回 null（空表不渲染分页噪声）。
// 左＝范围计数（弱化）；右＝每页大小（官方 Select）+ 页导航（官方 Pagination 容器）。
// 页码是**真实链接**（可中键新开 / 复制），左键点击拦截为客户端切换；「首/末页」在 <lg
// 隐藏（design：≤lg 隐藏首页/末页）。上一页 / 下一页用官方 Button（含真实 disabled 语义）。
import { useId } from "react";
import { ChevronLeftIcon, ChevronRightIcon } from "lucide-react";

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
  const pageCount = Math.max(1, Math.ceil(total / pageSize));
  const current = Math.min(page, pageCount);
  const from = total === 0 ? 0 : (current - 1) * pageSize + 1;
  const to = Math.min(current * pageSize, total);
  const go = (next: number) => onPageChange(Math.min(Math.max(1, next), pageCount));

  return (
    <div className="flex flex-col gap-3 px-1 sm:flex-row sm:items-center sm:justify-between">
      <p className="text-sm text-muted-foreground" aria-live="polite">
        {total === 0 ? "共 0 条" : `第 ${from}–${to} 条，共 ${total} 条`}
      </p>
      <div className="flex flex-wrap items-center gap-3">
        <div className="flex items-center gap-2">
          <label htmlFor={pageSizeId} className="text-sm text-muted-foreground">
            每页
          </label>
          <Select
            value={String(pageSize)}
            onValueChange={(value) => onPageSizeChange(Number(value))}
            items={PAGE_SIZE_OPTIONS.map((size) => ({ label: String(size), value: String(size) }))}
          >
            <SelectTrigger
              id={pageSizeId}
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

        <Pagination className="mx-0 w-auto" aria-label="分页">
          <PaginationContent>
            <PaginationItem>
              <Button
                variant="ghost"
                size="icon-sm"
                className="max-md:size-11 pointer-coarse:size-11"
                aria-label="上一页"
                disabled={current <= 1}
                onClick={() => go(current - 1)}
              >
                <ChevronLeftIcon />
              </Button>
            </PaginationItem>
            {pageWindow(current, pageCount).map((entry, index) =>
              entry === "ellipsis" ? (
                <PaginationItem key={`ellipsis-${index}`}>
                  <PaginationEllipsis />
                </PaginationItem>
              ) : (
                <PaginationItem key={entry}>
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
                </PaginationItem>
              ),
            )}
            <PaginationItem>
              <Button
                variant="ghost"
                size="icon-sm"
                className="max-md:size-11 pointer-coarse:size-11"
                aria-label="下一页"
                disabled={current >= pageCount}
                onClick={() => go(current + 1)}
              >
                <ChevronRightIcon />
              </Button>
            </PaginationItem>
          </PaginationContent>
        </Pagination>
      </div>
    </div>
  );
}
