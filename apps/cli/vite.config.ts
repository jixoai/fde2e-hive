import { defineConfig } from "vite";

/**
 * 打包（`pnpm --filter @fde2e-hive/cli build`）：单入口 ESM bundle → dist/index.js。
 * 只外置 node: 内建（本包零第三方运行时依赖）；开发态直跑 TS 源（Node ≥24 type stripping），
 * bin/hive 优先 dist 产物、缺失时回落 src/index.ts。
 */
export default defineConfig({
  build: {
    outDir: "dist",
    emptyOutDir: true,
    target: "node24",
    minify: false,
    sourcemap: true,
    lib: {
      entry: "src/index.ts",
      formats: ["es"],
      fileName: () => "index.js",
    },
    rollupOptions: {
      external: (id: string) => id.startsWith("node:"),
    },
  },
});
