/**
 * 测试 fixture：api.baseUrl 用 getter 读进程环境（真实 hive.config.ts 无需如此；
 * 这里规避「模块只求值一次」对测试内多轮注入端点的干扰）。
 */
export default {
  api: {
    get baseUrl(): string {
      return process.env.HIVE_TEST_PROJECT_BASE_URL ?? "http://127.0.0.1:9";
    },
  },
  products: { omni: { bin: "./node_modules/.bin/omni" } },
};
