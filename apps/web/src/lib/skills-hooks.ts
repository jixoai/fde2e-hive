// FDE2E Hive web —— 技能库服务端状态（TanStack Query）
//
// 与 `lib/hooks.ts` 平级独立：不改共享 hooks（应用组自有命名空间 `["apps","skills"]`）。
// 契约：全部只读；4xx 不重试（错误态由页面呈现 + 手动重试），429/5xx 也交给页面
// 用「重试」按钮处理——技能库是外部应用，自动重试会在凭据/上游故障时放大噪声。
import { useQuery } from "@tanstack/react-query";

import {
  skillsApi,
  type SkillActivityQuery,
  type SkillCatalogQuery,
} from "@/lib/skills-api";

export const skillsQueryKeys = {
  all: ["apps", "skills"] as const,
  catalog: (query: SkillCatalogQuery) => ["apps", "skills", "catalog", query] as const,
  detail: (name: string) => ["apps", "skills", "detail", name] as const,
  content: (name: string) => ["apps", "skills", "content", name] as const,
  files: (name: string) => ["apps", "skills", "files", name] as const,
  inbox: ["apps", "skills", "inbox"] as const,
  activity: (query: SkillActivityQuery) => ["apps", "skills", "activity", query] as const,
  network: ["apps", "skills", "network"] as const,
};

/** 目录：保留上一页数据做占位，翻页/搜索时骨架不闪整页。 */
export function useSkillsCatalog(query: SkillCatalogQuery) {
  return useQuery({
    queryKey: skillsQueryKeys.catalog(query),
    queryFn: () => skillsApi.catalog(query),
    placeholderData: (previous) => previous,
    staleTime: 15_000,
    retry: false,
  });
}

export function useSkillDetail(name: string) {
  return useQuery({
    queryKey: skillsQueryKeys.detail(name),
    queryFn: () => skillsApi.detail(name),
    enabled: name.length > 0,
    staleTime: 15_000,
    retry: false,
  });
}

export function useSkillContent(name: string) {
  return useQuery({
    queryKey: skillsQueryKeys.content(name),
    queryFn: () => skillsApi.content(name),
    enabled: name.length > 0,
    staleTime: 60_000,
    retry: false,
  });
}

export function useSkillFiles(name: string) {
  return useQuery({
    queryKey: skillsQueryKeys.files(name),
    queryFn: () => skillsApi.files(name),
    enabled: name.length > 0,
    staleTime: 30_000,
    retry: false,
  });
}

export function useSkillsInbox() {
  return useQuery({
    queryKey: skillsQueryKeys.inbox,
    queryFn: () => skillsApi.inbox(),
    staleTime: 10_000,
    retry: false,
  });
}

export function useSkillsActivity(query: SkillActivityQuery) {
  return useQuery({
    queryKey: skillsQueryKeys.activity(query),
    queryFn: () => skillsApi.activity(query),
    placeholderData: (previous) => previous,
    staleTime: 10_000,
    retry: false,
  });
}

export function useSkillsNetwork() {
  return useQuery({
    queryKey: skillsQueryKeys.network,
    queryFn: () => skillsApi.network(),
    staleTime: 15_000,
    retry: false,
  });
}
