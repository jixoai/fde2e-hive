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
    proxy: {
      "/api": "http://127.0.0.1:15433",
    },
  },
});
