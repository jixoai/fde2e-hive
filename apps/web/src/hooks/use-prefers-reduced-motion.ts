// FDE2E Hive web —— prefers-reduced-motion 偏好（SSR/测试环境缺 matchMedia 时返回 false）
import { useEffect, useState } from "react";

export const REDUCED_MOTION_QUERY = "(prefers-reduced-motion: reduce)";

function readMedia(query: string): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  return window.matchMedia(query).matches;
}

function subscribeMedia(query: string, onChange: (matches: boolean) => void): () => void {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return () => undefined;
  const mql = window.matchMedia(query);
  const listener = () => onChange(mql.matches);
  if (typeof mql.addEventListener === "function") {
    mql.addEventListener("change", listener);
    return () => mql.removeEventListener("change", listener);
  }
  /* 旧版 Safari 的 MediaQueryList 只有 addListener/removeListener。 */
  mql.addListener?.(listener);
  return () => mql.removeListener?.(listener);
}

export function usePrefersReducedMotion(): boolean {
  const [reducedMotion, setReducedMotion] = useState<boolean>(() => readMedia(REDUCED_MOTION_QUERY));
  useEffect(() => {
    setReducedMotion(readMedia(REDUCED_MOTION_QUERY));
    return subscribeMedia(REDUCED_MOTION_QUERY, setReducedMotion);
  }, []);
  return reducedMotion;
}
