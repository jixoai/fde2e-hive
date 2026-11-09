// FDE2E Hive web —— 主题 Provider（shadcn 官方 Vite 暗色模式方案：next-themes，attribute=class）
// 官方出处：https://ui.shadcn.com/docs/dark-mode/vite（指导性接线，无 registry 件）
import { ThemeProvider as NextThemesProvider } from "next-themes";
import type * as React from "react";

export function ThemeProvider({
  children,
  ...props
}: React.ComponentProps<typeof NextThemesProvider>) {
  return (
    <NextThemesProvider
      attribute="class"
      defaultTheme="system"
      enableSystem
      disableTransitionOnChange
      {...props}
    >
      {children}
    </NextThemesProvider>
  );
}
