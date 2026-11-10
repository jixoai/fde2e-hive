/**
 * 惰性校验用例：products 节非法（字符串），api 节合法——使用 api 的命令不受影响。
 */
export default {
  api: {
    get baseUrl(): string {
      return process.env.HIVE_TEST_PROJECT_BASE_URL ?? "http://127.0.0.1:9";
    },
  },
  products: "this-should-not-block-api-commands",
};
