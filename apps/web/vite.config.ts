import path from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// Hive web（Wave 1 = 空骨架；页面/Wave 2 收编 shadcn base-nova 官方 blocks）
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": path.resolve(import.meta.dirname, "src"),
    },
  },
  server: {
    // 本地开发端口（<13600 留出隧道段；避开 13689/13690/13691/13696/13697）
    port: 15434,
    strictPort: true,
    // 经 frp 隧道以 `local-<host>-<service>.fde2e.com` 访问 dev server（本项目网页开发命名法）；
    // 缺省只放行 localhost → 裸域访问被 Vite 403「Blocked request」拦下。
    allowedHosts: ["localhost", "127.0.0.1", ".fde2e.com"],
    proxy: {
      // E2E 取证：`HIVE_API_TARGET` 指向只读 mock BFF（默认保持本地后端 15433）。
      "/api": process.env.HIVE_API_TARGET ?? "http://127.0.0.1:15433",
    },
  },
});
