// FDE2E Hive web —— 技能库目录（/apps/skills，hive-app-integrations S4）
//
// 形态：搜索（防抖 400ms，服务端）+ 标签（服务端，BFF 透传上游 tag）+ 分类/投递方式/
// 排序（**当前页内**，服务端目录接口只提供 q/tag/page 三个参数）+ 分页（服务端）。
//
// 事实纪律：单位是「技能包」不是商品——卡片只展示 name/description/version/
// deliveryClass/tags/license/state/updatedAt；不显示评分、下载量排行、安装命令。
// 筛选口径在 UI 上如实标注（「作用于当前页」），不把页内筛选伪装成全量筛选。
import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { EraserIcon, PackageIcon, PackageSearchIcon, SearchIcon } from "lucide-react";

import { PaginationFooter } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { Toolbar } from "@/components/blocks/toolbar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useDebouncedValue } from "@/lib/hooks";
import { DEFAULT_PAGE_SIZE, PAGE_SIZE_OPTIONS } from "@/lib/list-params";
import { useSkillsCatalog } from "@/lib/skills-hooks";
import {
  deliveryClassLabel,
  skillCategory,
  skillTagValues,
  type SkillCard,
} from "@/lib/skills-api";
import {
  CatalogSkeleton,
  DeliveryBadge,
  SkillStateBadge,
  SkillsErrorBlock,
} from "@/routes/apps/skills/skills-shared";

const SORT_ITEMS = [
  { value: "updated", label: "最近更新" },
  { value: "name", label: "名称 A→Z" },
] as const;

const DELIVERY_ITEMS = ["t1-push", "t2-contextual"] as const;

function parsePage(raw: string | null): number {
  const value = Number(raw);
  return Number.isInteger(value) && value > 0 ? value : 1;
}

function parsePageSize(raw: string | null): number {
  const value = Number(raw);
  return (PAGE_SIZE_OPTIONS as readonly number[]).includes(value) ? value : DEFAULT_PAGE_SIZE;
}

/** 目录查询态：URL 单一真相（可分享 / 可回退）。默认值不写进 URL。 */
export function useCatalogState() {
  const [params, setParams] = useSearchParams();

  const q = params.get("q") ?? "";
  const tag = params.get("tag") ?? "";
  const category = params.get("category") ?? "";
  const delivery = params.get("delivery") ?? "";
  const sort = params.get("sort") === "name" ? "name" : "updated";
  const page = parsePage(params.get("page"));
  const pageSize = parsePageSize(params.get("pageSize"));

  const commit = (patch: Record<string, string | null>, options: { replace?: boolean } = {}) => {
    const next = new URLSearchParams(params);
    for (const [key, value] of Object.entries(patch)) {
      if (value === null || value === "") next.delete(key);
      else next.set(key, value);
    }
    // 任何筛选变化都回到第一页（旧页码属于旧结果集）。
    if (!("page" in patch)) next.delete("page");
    setParams(next, { replace: options.replace ?? false });
  };

  // 搜索框：即时值在本地，防抖后回写 URL（replace，不污染历史）。
  const [searchInput, setSearchInput] = useState(q);
  const debounced = useDebouncedValue(searchInput.trim(), 400);
  const lastDebounced = useRef(debounced);

  useEffect(() => {
    setSearchInput((current) => (current.trim() === q ? current : q));
  }, [q]);

  useEffect(() => {
    // 只响应「输入框的防抖结果」；URL 外部变化（回退/分享链接）由上一个 effect 对齐输入框。
    if (debounced === lastDebounced.current) return;
    lastDebounced.current = debounced;
    if (debounced === q) return;
    const next = new URLSearchParams(params);
    if (debounced) next.set("q", debounced);
    else next.delete("q");
    next.delete("page");
    setParams(next, { replace: true });
  }, [debounced, q, params, setParams]);

  return {
    q,
    tag,
    category,
    delivery,
    sort: sort as "updated" | "name",
    page,
    pageSize,
    searchInput,
    setSearchInput,
    setTag: (value: string) => commit({ tag: value === "" ? null : value }),
    setCategory: (value: string) => commit({ category: value === "all" ? null : value }),
    setDelivery: (value: string) => commit({ delivery: value === "all" ? null : value }),
    setSort: (value: string) => commit({ sort: value === "updated" ? null : value }),
    setPage: (value: number) =>
      commit({ page: value <= 1 ? null : String(value) }, { replace: true }),
    setPageSize: (value: number) =>
      commit({ pageSize: value === DEFAULT_PAGE_SIZE ? null : String(value) }, { replace: true }),
    resetFilters: () => {
      setSearchInput("");
      lastDebounced.current = "";
      commit({ q: null, tag: null, category: null, delivery: null, sort: null });
    },
    hrefFor: (nextPage: number, nextPageSize: number) => {
      const next = new URLSearchParams(params);
      if (nextPage <= 1) next.delete("page");
      else next.set("page", String(nextPage));
      if (nextPageSize === DEFAULT_PAGE_SIZE) next.delete("pageSize");
      else next.set("pageSize", String(nextPageSize));
      const query = next.toString();
      return query ? `/apps/skills?${query}` : "/apps/skills";
    },
    pageLocalFiltered: Boolean(category || delivery || sort === "name"),
  };
}

function SkillCardTile({ card }: { card: SkillCard }) {
  const tags = skillTagValues(card.tags);
  const visibleTags = tags.slice(0, 2);
  return (
    <Link
      to={`/apps/skills/${encodeURIComponent(card.name)}`}
      className="block min-w-0 rounded-xl outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      aria-label={`查看技能 ${card.name}`}
    >
      <div
        className="flex h-full min-w-0 flex-col gap-3 rounded-xl bg-card p-4 ring-1 ring-foreground/10 transition-colors hover:bg-muted/40"
        data-skill-card={card.name}
      >
        <div className="flex items-start justify-between gap-2">
          <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted text-muted-foreground">
            <PackageIcon className="size-4" aria-hidden />
          </span>
          <div className="flex min-w-0 flex-wrap items-center justify-end gap-1.5">
            <Badge variant="outline" className="font-mono">
              v{card.version}
            </Badge>
            <SkillStateBadge card={card} />
          </div>
        </div>

        <div className="flex min-w-0 flex-col gap-1">
          <span className="font-mono text-sm font-medium break-all text-foreground">
            {card.name}
          </span>
          <span className="line-clamp-2 min-h-10 text-sm text-muted-foreground">
            {card.description || "该技能没有填写简介。"}
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {visibleTags.map((value) => (
            <Badge key={value} variant="secondary" className="max-w-40 truncate">
              {value}
            </Badge>
          ))}
          {tags.length > visibleTags.length ? (
            <Badge variant="ghost">+{tags.length - visibleTags.length}</Badge>
          ) : null}
          <Badge variant="outline" className="font-mono">
            {card.license || "未标注许可"}
          </Badge>
        </div>

        <div className="mt-auto flex flex-wrap items-center justify-between gap-2 border-t pt-2 text-xs text-muted-foreground">
          <span className="font-mono">{skillCategory(card.name)}</span>
          <span className="flex items-center gap-1.5">
            <DeliveryBadge value={card.deliveryClass} />
            <span title={formatDateTime(card.updatedAt)}>{formatRelative(card.updatedAt)}</span>
          </span>
        </div>
      </div>
    </Link>
  );
}

export function CatalogPanel() {
  const state = useCatalogState();

  const query = useSkillsCatalog({
    q: state.q || undefined,
    tag: state.tag || undefined,
    page: state.page,
    pageSize: state.pageSize,
  });

  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;

  // 分类/投递方式选项在已加载的页面数据上聚合，并在会话内累积，
  // 避免「选了某个分类后该选项从下拉里消失」。
  const [categories, setCategories] = useState<string[]>([]);
  const [deliveries, setDeliveries] = useState<string[]>([]);
  useEffect(() => {
    if (items.length === 0) return;
    setCategories((current) => {
      const next = new Set(current);
      for (const card of items) next.add(skillCategory(card.name));
      return next.size === current.length ? current : [...next].sort();
    });
    setDeliveries((current) => {
      const next = new Set(current);
      for (const card of items) if (card.deliveryClass) next.add(card.deliveryClass);
      return next.size === current.length ? current : [...next].sort();
    });
  }, [items]);

  const tags = useMemo(() => {
    const seen = new Set<string>();
    for (const card of items) for (const value of skillTagValues(card.tags)) seen.add(value);
    if (state.tag) seen.add(state.tag);
    return [...seen].slice(0, 12);
  }, [items, state.tag]);

  // 页内筛选与排序（服务端只给 q/tag）。
  const visible = useMemo(() => {
    let rows = items;
    if (state.category) rows = rows.filter((card) => skillCategory(card.name) === state.category);
    if (state.delivery) rows = rows.filter((card) => card.deliveryClass === state.delivery);
    if (state.sort === "name") {
      rows = [...rows].sort((left, right) => left.name.localeCompare(right.name));
    }
    return rows;
  }, [items, state.category, state.delivery, state.sort]);

  const serverFiltered = state.q !== "" || state.tag !== "";
  const anyFilter =
    serverFiltered || state.category !== "" || state.delivery !== "" || state.sort !== "updated";

  const deliveryOptions = useMemo(() => {
    const extra = deliveries.filter(
      (value) => !(DELIVERY_ITEMS as readonly string[]).includes(value),
    );
    return [
      { value: "all", label: "全部投递方式" },
      ...DELIVERY_ITEMS.map((value) => ({ value, label: deliveryClassLabel(value) })),
      ...extra.map((value) => ({ value, label: deliveryClassLabel(value) })),
    ];
  }, [deliveries]);

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <p className="text-xs text-muted-foreground">
        目录只展示元数据与获取路径：不展示评分、下载量排行或安装命令。
      </p>

      <Toolbar>
        <InputGroup className="w-full sm:w-72">
          <InputGroupAddon>
            <SearchIcon aria-hidden />
          </InputGroupAddon>
          <InputGroupInput
            type="search"
            value={state.searchInput}
            placeholder="搜索技能名、描述或标签"
            aria-label="搜索技能"
            onChange={(event) => state.setSearchInput(event.target.value)}
          />
        </InputGroup>

        <Select
          value={state.category || "all"}
          onValueChange={(value) => state.setCategory(value ?? "all")}
          items={[
            { value: "all", label: "全部分类" },
            ...categories.map((value) => ({ value, label: value })),
          ]}
        >
          <SelectTrigger className="w-36" aria-label="按分类筛选">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value="all">全部分类</SelectItem>
              {categories.map((value) => (
                <SelectItem key={value} value={value}>
                  {value}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>

        <Select
          value={state.delivery || "all"}
          onValueChange={(value) => state.setDelivery(value ?? "all")}
          items={deliveryOptions}
        >
          <SelectTrigger className="w-44" aria-label="按投递方式筛选">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {deliveryOptions.map((entry) => (
                <SelectItem key={entry.value} value={entry.value}>
                  {entry.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>

        <Select
          value={state.sort}
          onValueChange={(value) => state.setSort(value ?? "updated")}
          items={SORT_ITEMS.map((entry) => ({ value: entry.value, label: entry.label }))}
        >
          <SelectTrigger className="w-32" aria-label="排序">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {SORT_ITEMS.map((entry) => (
                <SelectItem key={entry.value} value={entry.value}>
                  {entry.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>

        <Button
          variant="ghost"
          size="sm"
          className="ml-auto"
          onClick={state.resetFilters}
          disabled={!anyFilter}
        >
          <EraserIcon data-icon="inline-start" />
          清除筛选
        </Button>
      </Toolbar>

      {tags.length > 0 || state.tag ? (
        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            variant={state.tag ? "ghost" : "secondary"}
            size="xs"
            aria-pressed={state.tag === ""}
            onClick={() => state.setTag("")}
          >
            全部标签
          </Button>
          {tags.map((value) => (
            <Button
              key={value}
              variant={state.tag === value ? "secondary" : "ghost"}
              size="xs"
              aria-pressed={state.tag === value}
              onClick={() => state.setTag(state.tag === value ? "" : value)}
            >
              {value}
            </Button>
          ))}
        </div>
      ) : null}

      {state.pageLocalFiltered ? (
        <p className="text-xs text-muted-foreground">
          分类、投递方式与排序作用于当前页（技能目录接口目前只支持搜索与标签过滤）。
        </p>
      ) : null}

      {query.isPending && items.length === 0 ? (
        <CatalogSkeleton />
      ) : query.isError ? (
        <SkillsErrorBlock error={query.error} onRetry={() => void query.refetch()} />
      ) : total === 0 ? (
        <EmptyState
          icon={<PackageSearchIcon />}
          title={serverFiltered ? "没有匹配的技能" : "技能库还没有已发布的技能"}
          description={
            serverFiltered
              ? "当前搜索词或标签下没有技能；清空筛选后查看全部。"
              : "技能由工作区节点同步；管理员接入技能库并完成发布后，这里会出现可取得的技能包。"
          }
          action={
            serverFiltered ? (
              <Button variant="outline" onClick={state.resetFilters}>
                清除筛选
              </Button>
            ) : (
              <Button variant="outline" onClick={() => void query.refetch()}>
                刷新目录
              </Button>
            )
          }
        />
      ) : visible.length === 0 ? (
        <EmptyState
          icon={<PackageSearchIcon />}
          title="本页没有符合分类或投递方式的技能"
          description="这些筛选只作用于当前页；可清空页内筛选，或翻到其他页继续查找。"
          action={
            <Button
              variant="outline"
              onClick={() => {
                state.setCategory("all");
                state.setDelivery("all");
                state.setSort("updated");
              }}
            >
              清空页内筛选
            </Button>
          }
        />
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
            <span className="tabular-nums">
              共 {total} 个技能
              {state.pageLocalFiltered ? ` · 本页符合 ${visible.length} 个` : ""}
            </span>
            {query.isFetching ? <span role="status">刷新中…</span> : null}
          </div>

          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
            {visible.map((card) => (
              <SkillCardTile key={card.name} card={card} />
            ))}
          </div>

          <PaginationFooter
            page={state.page}
            pageSize={state.pageSize}
            total={total}
            hrefFor={state.hrefFor}
            onPageChange={state.setPage}
            onPageSizeChange={state.setPageSize}
          />
        </>
      )}
    </div>
  );
}
