// FDE2E Hive web —— 应用根（Wave 2：Wave 1 占位页就此替换）
// QueryClient（TanStack Query 5）+ ThemeProvider（next-themes class 策略）+ 路由 + Toaster。
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "react-router";

import { Toaster } from "@/components/ui/sonner";
import { TooltipProvider } from "@/components/ui/tooltip";
import { ThemeProvider } from "@/components/theme-provider";
import { router } from "@/router";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: 1,
      refetchOnWindowFocus: false,
      staleTime: 10_000,
    },
  },
});

export default function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <ThemeProvider>
        <TooltipProvider>
          <RouterProvider router={router} />
          {/* Toast 回执经 aria-live 播报（sonner 的 polite 区域＝role=status 语义）；
              容器与关闭钮文案本地化，避免读屏出现英文。 */}
          <Toaster position="top-center" containerAriaLabel="通知" />
        </TooltipProvider>
      </ThemeProvider>
    </QueryClientProvider>
  );
}
