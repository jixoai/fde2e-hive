// FDE2E Hive web —— 主题 Provider（shadcn 官方 Vite 暗色模式方案：next-themes，attribute=class）
// 官方出处：https://ui.shadcn.com/docs/dark-mode/vite（指导性接线，无 registry 件）
// 默认主题＝**dark**（design hive-console-redesign §4.1.6 — solid-glass「Dark is the material
// as designed」：暗色是材质设计原态）；亮色＝「日光」变体，仍可经主题菜单切换或跟随系统。
import { ThemeProvider as NextThemesProvider } from "next-themes";
import type * as React from "react";

export function ThemeProvider({
  children,
  ...props
}: React.ComponentProps<typeof NextThemesProvider>) {
  return (
    <NextThemesProvider
      attribute="class"
      defaultTheme="dark"
      enableSystem
      disableTransitionOnChange
      {...props}
    >
      {children}
    </NextThemesProvider>
  );
}
