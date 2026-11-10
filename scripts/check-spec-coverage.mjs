#!/usr/bin/env node
/**
 * 完整性门（change `hive-cli` tasks B3 ③）：操作目录 ↔ 实际注册路由 双向一致。
 *
 * 判真值方式：**运行时**装配真实 Hono app（`createApp(注册期桩)`）并读取 `app.routes`
 * ——这是路由注册的唯一事实（含各路由文件的挂载前缀与 Hono 路径合并语义），
 * 不做正则静态扫描（对挂载/中间件差异不敏感）。`app.use(...)` 的中间件条目
 * （method=ALL）与同一 method+path 的重复注册（zValidator 中间件）会计入集合去重。
 *
 * 两侧任一多出即红：新增路由未登记目录、或目录登记了不存在的路由，都打印差异清单并退出 1。
 * 用法（仓根）：node scripts/check-spec-coverage.mjs
 */
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

export const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
export const REPO_ROOT = path.resolve(SCRIPT_DIR, "..");
export const APP_MODULE_PATH = path.join(REPO_ROOT, "apps/api/src/http/app.ts");
export const CATALOGUE_MODULE_PATH = path.join(REPO_ROOT, "apps/api/src/spec/operations.ts");

/** 路由身份键：`METHOD path`（path 为 Hono 风格 `:param`，与目录逐字一致） */
export function routeKey(method, routePath) {
  return `${String(method).toUpperCase()} ${routePath}`;
}

/**
 * createApp 注册期桩：路由装配只读取各 deps 引用（中间件/处理器在请求期才使用），
 * 因此空对象即可完成注册表枚举；不建立任何连接、不读 env。
 */
function registrationStub() {
  const inert = Object.freeze({});
  return {
    config: { webOrigins: [] },
    pool: inert,
    invitePool: inert,
    auth: inert,
    limiter: inert,
    registrationGate: inert,
    siteWorker: inert,
    tunnelWorker: inert,
    webrtcWorker: inert,
  };
}

/** 实际注册路由集合（去重；排除 app.use 中间件条目） */
export function collectRouteKeys(appRoutes) {
  const keys = new Set();
  for (const route of appRoutes) {
    if (route === null || typeof route !== "object") continue;
    const { method, path: routePath } = route;
    if (typeof method !== "string" || typeof routePath !== "string") continue;
    if (method.toUpperCase() === "ALL") continue; // app.use(...) 中间件，不是操作
    keys.add(routeKey(method, routePath));
  }
  return keys;
}

/** 目录声明的路由集合（method+path；与路由集合同构比较） */
export function collectCatalogueKeys(operations) {
  const keys = new Set();
  for (const op of operations) {
    keys.add(routeKey(op.method, op.path));
  }
  return keys;
}

/**
 * 纯函数：双向比对（测试注入假操作/假路由即红）。
 * @returns {{ok: boolean, missingFromCatalogue: Array<{key: string}>, missingFromRoutes: Array<{key: string, operationId?: string}>}}
 */
export function diffRouteSets(operations, appRoutes) {
  const catalogueKeys = new Set(operations.map((op) => routeKey(op.method, op.path)));
  const routeKeys = collectRouteKeys(appRoutes);
  const missingFromCatalogue = [...routeKeys]
    .filter((key) => !catalogueKeys.has(key))
    .sort()
    .map((key) => ({ key }));
  const missingFromRoutes = [...catalogueKeys]
    .filter((key) => !routeKeys.has(key))
    .sort()
    .map((key) => {
      const owner = operations.find((op) => routeKey(op.method, op.path) === key);
      return { key, operationId: owner?.operationId };
    });
  return {
    ok: missingFromCatalogue.length === 0 && missingFromRoutes.length === 0,
    missingFromCatalogue,
    missingFromRoutes,
  };
}

export async function loadCatalogueOperations(modulePath = CATALOGUE_MODULE_PATH) {
  const module = await import(pathToFileURL(modulePath).href);
  return module.OPERATIONS;
}

export async function loadAppRoutes(modulePath = APP_MODULE_PATH) {
  const module = await import(pathToFileURL(modulePath).href);
  const app = module.createApp(registrationStub());
  return app.routes;
}

export async function runCoverageCheck(options = {}) {
  const operations = options.operations ?? (await loadCatalogueOperations());
  const appRoutes = options.appRoutes ?? (await loadAppRoutes());
  return {
    ...diffRouteSets(operations, appRoutes),
    catalogueCount: operations.length,
    routeCount: collectRouteKeys(appRoutes).size,
  };
}

function reportAndExit(result) {
  if (result.ok) {
    console.log(`[spec] 完整性门通过：目录 ${result.catalogueCount} 操作 ↔ 实际注册路由一致`);
    process.exit(0);
  }
  console.error("[spec] 完整性门失败：操作目录与实际注册路由不一致");
  if (result.missingFromCatalogue.length > 0) {
    console.error("  以下路由已注册但未登记操作目录（新增路由须登记 apps/api/src/spec/operations.ts）：");
    for (const entry of result.missingFromCatalogue) console.error(`    - ${entry.key}`);
  }
  if (result.missingFromRoutes.length > 0) {
    console.error("  以下目录操作没有对应注册路由（登记了不存在的路由或路径不一致）：");
    for (const entry of result.missingFromRoutes) {
      console.error(`    - ${entry.key}（operationId: ${entry.operationId ?? "?"}）`);
    }
  }
  process.exit(1);
}

if (process.argv[1] !== undefined && import.meta.url === pathToFileURL(process.argv[1]).href) {
  reportAndExit(await runCoverageCheck());
}
